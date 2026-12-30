package workers

import (
	"context"
	"os"
	"time"

	"github.com/supanadit/ezx/domain"
)

// registerTrigger records the trigger for a scheduled node so scripts can fire
// it by name (scheduler.trigger("backup-full")).
func (s *Service) registerTrigger(name string, t *trigger) {
	s.mu.Lock()
	s.triggers[name] = t
	s.mu.Unlock()
}

// unregisterTrigger removes the trigger for a scheduled node on drain.
func (s *Service) unregisterTrigger(name string) {
	s.mu.Lock()
	delete(s.triggers, name)
	s.mu.Unlock()
}

// Trigger fires the scheduled node's tick action immediately (fire-and-forget,
// skip if a tick is already running). Returns false if no such node exists or
// it is drained.
func (s *Service) Trigger(name string) bool {
	s.mu.Lock()
	t, ok := s.triggers[name]
	s.mu.Unlock()
	if !ok {
		return false
	}
	return t.Fire()
}

// InFlight reports whether the scheduled node currently has a tick running.
// Returns false if no such node exists.
func (s *Service) InFlight(name string) bool {
	s.mu.Lock()
	t, ok := s.triggers[name]
	s.mu.Unlock()
	if !ok {
		return false
	}
	return t.InFlight()
}

// Scheduled reports whether a scheduled node with the given name exists.
func (s *Service) Scheduled(name string) bool {
	s.mu.Lock()
	_, ok := s.triggers[name]
	s.mu.Unlock()
	return ok
}

// runScheduled drives a scheduled node: it provisions files, registers a
// trigger for the node, and runs a serial loop that fires the node's Process
// on each cron tick or manual trigger. It blocks until ctx is cancelled, then
// drains any in-flight tick. All tick processes go through the same reaper-
// registered NodeProcess, so they are zombie-safe and drainable.
func (s *Service) runScheduled(ctx context.Context, node domain.ProcessNode) error {
	cfg := node.Scheduler
	loc := time.Local
	if cfg.Schedule.Timezone != "" {
		if l, err := time.LoadLocation(cfg.Schedule.Timezone); err == nil {
			loc = l
		} else {
			s.log.Warn("[%s] unknown timezone %q, using local", node.Name, cfg.Schedule.Timezone)
		}
	}
	nextAt, err := s.deps.Cron.Parse(cfg.Schedule.Expression)
	if err != nil {
		s.log.Error("[%s] invalid cron %q: %v", node.Name, cfg.Schedule.Expression, err)
		return err
	}
	s.mu.Lock()
	s.schedules[node.Name] = nextAt
	s.mu.Unlock()

	minInterval := cfg.MinInterval
	if minInterval <= 0 {
		minInterval = time.Minute
	}

	shutdown := s.resolveShutdown(node)
	env := os.Environ()
	lc := s.logConfig(node)

	done := make(chan struct{})
	trigger := newTrigger(done)
	s.registerTrigger(node.Name, trigger)
	defer s.unregisterTrigger(node.Name)
	defer close(done)

	s.log.Info("[%s] scheduler starting (cron=%q tz=%s minInterval=%v)",
		node.Name, cfg.Schedule.Expression, cfg.Schedule.Timezone, minInterval)

	// Initial delay before the first cron evaluation.
	select {
	case <-ctx.Done():
		return nil
	case <-s.sleep(cfg.InitialDelay):
	case <-trigger.C(): // a manual trigger during the initial delay fires early
		return s.runTick(tickDeps{ctx: ctx, node: node, shutdown: shutdown, env: env, lc: lc})
	}

	var lastRun time.Time
	for {
		now := s.now().In(loc)
		when := nextAt(now)
		var timer <-chan time.Time
		wait := when.Sub(now)
		if wait < 0 {
			wait = 0
		}
		timer = s.sleep(wait)

		select {
		case <-ctx.Done():
			s.log.Info("[%s] context cancelled, draining scheduler", node.Name)
			return nil
		case <-timer:
			if s.now().Before(when) {
				// timer fired slightly early (clock); recompute on next pass.
				continue
			}
			if !lastRun.IsZero() && s.now().Sub(lastRun) < minInterval {
				continue
			}
			if err := s.runTick(tickDeps{ctx: ctx, node: node, shutdown: shutdown, env: env, lc: lc}); err != nil {
				return err
			}
			lastRun = s.now()
		case <-trigger.C():
			if !lastRun.IsZero() && s.now().Sub(lastRun) < minInterval {
				continue
			}
			if err := s.runTick(tickDeps{ctx: ctx, node: node, shutdown: shutdown, env: env, lc: lc}); err != nil {
				return err
			}
			lastRun = s.now()
		}
	}
}

// runTick spawns the scheduled node's Process once, runs it to completion
// (with per-tick restart), and drains it on ctx cancellation. It is serialized
// via the trigger's in-flight slot so only one tick runs at a time.
type tickDeps struct {
	ctx      context.Context
	node     domain.ProcessNode
	shutdown domain.ShutdownConfig
	env      []string
	lc       domain.LogConfig
}

func (s *Service) runTick(d tickDeps) error {
	ctx, node, shutdown, env, lc := d.ctx, d.node, d.shutdown, d.env, d.lc
	// Gate: skip the tick while the probe fails (e.g. not-primary during a
	// backup). The loop continues, so the next schedule/trigger re-checks.
	if node.Scheduler.Gate != nil {
		gate := inheritProbeCreds(*node.Scheduler.Gate, node.Process.User, node.Process.Group)
		ok, err := s.deps.Probes.Check(ctx, gate)
		if err != nil {
			s.log.Warn("[%s] scheduler gate error: %v", node.Name, err)
		}
		if !ok {
			s.log.Debug("[%s] scheduler gate failed; skipping tick", node.Name)
			return nil
		}
	}

	// The trigger's in-flight slot guards concurrent ticks. We hold it for the
	// whole tick so Fire() drops requests while one is running.
	trigger := s.triggerFor(node.Name)
	if trigger == nil || !trigger.Acquire() {
		return nil
	}
	defer trigger.Release()

	s.beginActive()
	defer s.endActive()

	// A callback tick (scheduler.every) runs the Go/JS callback instead of
	// spawning the node's Process. It is short and non-blocking by contract.
	if node.Scheduler.Tick != nil {
		node.Scheduler.Tick()
		return nil
	}

	proc := s.proc(node)
	if err := proc.Start(ctx, env, lc); err != nil {
		s.log.Error("[%s] tick start failed: %v", node.Name, err)
		return err
	}
	s.log.Info("[%s] tick starting (pid=%d)", node.Name, proc.PID())

	// Run the tick to completion, applying per-tick restart.
	retries := 0
	for {
		select {
		case <-ctx.Done():
			s.log.Info("[%s] draining in-flight tick", node.Name)
			return s.drain(ctx, proc, shutdown)
		case <-proc.Done():
			code, werr := proc.Wait()
			s.log.Info("[%s] tick finished (code=%d)", node.Name, code)
			shouldRestart := s.shouldRestart(node, code)
			if !shouldRestart {
				return werr
			}
			if node.Restart != nil && node.Restart.MaxRetries > 0 && retries >= node.Restart.MaxRetries {
				s.log.Warn("[%s] tick restart retries exhausted", node.Name)
				return werr
			}
			retries++
			backoff := s.backoff(node)
			s.log.Info("[%s] restarting tick in %v", node.Name, backoff)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-s.sleep(backoff):
			}
			proc = s.proc(node)
			if err := proc.Start(ctx, env, lc); err != nil {
				return err
			}
		}
	}
}

// triggerFor returns the live trigger for a scheduled node, or nil.
func (s *Service) triggerFor(name string) *trigger {
	s.mu.Lock()
	t := s.triggers[name]
	s.mu.Unlock()
	return t
}
