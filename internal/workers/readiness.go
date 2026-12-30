package workers

import (
	"context"
	"time"

	"github.com/supanadit/ezx/domain"
)

// inheritProbeCreds fills empty User/Group on p (and any nested Any/All
// sub-probes) from the owning node's process credentials so exec probes run
// unprivileged alongside their service rather than as root PID 1.
func inheritProbeCreds(p domain.Probe, user, group string) domain.Probe {
	if user == "" {
		return p
	}
	if p.User == "" {
		p.User = user
		if p.Group == "" {
			p.Group = group
		}
	}
	if len(p.Any) > 0 {
		anyCopy := make([]*domain.Probe, len(p.Any))
		for i, sub := range p.Any {
			if sub != nil {
				c := inheritProbeCreds(*sub, user, group)
				anyCopy[i] = &c
			}
		}
		p.Any = anyCopy
	}
	if len(p.All) > 0 {
		allCopy := make([]*domain.Probe, len(p.All))
		for i, sub := range p.All {
			if sub != nil {
				c := inheritProbeCreds(*sub, user, group)
				allCopy[i] = &c
			}
		}
		p.All = allCopy
	}
	return p
}

// awaitReadiness runs the node's declarative readiness probe, returning whether
// the node became ready. A single-attempt probe runs first so that the
// "waiting for readiness" line is only printed when the app is genuinely not
// ready yet (an app that is ready immediately never sees it).
func (s *Service) awaitReadiness(ctx context.Context, node domain.ProcessNode) bool {
	base := inheritProbeCreds(*node.Readiness, node.Process.User, node.Process.Group)
	quick := base
	quick.MaxAttempts = 1
	if ready, err := s.deps.Probes.Check(ctx, quick); ready {
		return true
	} else if err != nil && ctx.Err() == nil {
		s.log.Warn("[%s] readiness probe error: %v", node.Name, err)
	}
	s.log.Info("[%s] waiting for readiness", node.Name)
	ready, err := s.deps.Probes.Check(ctx, base)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("[%s] readiness probe error: %v", node.Name, err)
	}
	return ready
}

// reportReadiness logs the outcome of a node's readiness phase. Success is
// logged loudly on purpose: without it a healthy boot prints "waiting for
// readiness" and then goes silent, which is indistinguishable from a hang.
func (s *Service) reportReadiness(node domain.ProcessNode, ready bool) {
	if ready {
		s.log.Info("[%s] started successfully", node.Name)
		return
	}
	s.log.Error("[%s] never became ready", node.Name)
}

// pollReadinessFunc polls the node's ReadinessFunc callback until it returns
// true or ctx is cancelled. When node.Readiness is set its Interval/Timeout and
// MaxAttempts are honored (MaxAttempts <= 0 means poll until ctx is cancelled);
// otherwise it defaults to polling every second until ctx is cancelled.
func (s *Service) pollReadinessFunc(ctx context.Context, node domain.ProcessNode, co *coordinator) bool {
	interval := time.Second
	maxAttempts := 0
	if node.Readiness != nil {
		if node.Readiness.Interval > 0 {
			interval = node.Readiness.Interval
		}
		if node.Readiness.Timeout > 0 {
			maxAttempts = int(node.Readiness.Timeout / interval)
			if maxAttempts <= 0 {
				maxAttempts = 1
			}
		} else if node.Readiness.MaxAttempts > 0 {
			maxAttempts = node.Readiness.MaxAttempts
		}
	}
	for attempt := 0; maxAttempts <= 0 || attempt < maxAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return false
		default:
		}
		if s.callReadinessFunc(co, node) {
			return true
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	return false
}

// callReadinessFunc runs the node's readinessFunc through the chain's callback
// gate and reports its result. A refused admission (the engine is executing the
// script again, which happens once the chain call has returned) is "not ready"
// for this attempt, so the poll loop keeps waiting until its context ends
// rather than racing the script.
func (s *Service) callReadinessFunc(co *coordinator, node domain.ProcessNode) bool {
	if node.ReadinessFunc == nil {
		return false
	}
	ready := false
	if err := co.runCallback(node.Name, func() { ready = node.ReadinessFunc() }); err != nil {
		co.s.log.Error("[%s] readinessFunc failed: %v", node.Name, err)
		return false
	}
	return ready
}

// pollReadiness polls the probe and reports readiness on the health service
// until ctx is cancelled or the probe is nil.
func (s *Service) pollReadiness(ctx context.Context, probe *domain.Probe, user, group string) {
	if probe == nil {
		return
	}
	p := inheritProbeCreds(*probe, user, group)
	interval := p.Interval
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		ready, err := s.deps.Probes.Check(ctx, p)
		if err != nil {
			s.log.Warn("health probe error: %v", err)
		}
		s.health.SetReady(ready)
	}
}
