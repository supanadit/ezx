package workers

import (
	"context"
	"fmt"
	"os"

	"github.com/supanadit/ezx/domain"
)

// beginActive records that a supervised process is starting.
func (s *Service) beginActive() {
	s.mu.Lock()
	s.active++
	s.mu.Unlock()
}

// endActive records that a supervised process has finished.
func (s *Service) endActive() {
	s.mu.Lock()
	if s.active > 0 {
		s.active--
	}
	s.mu.Unlock()
}

// hasActiveSiblings reports whether any supervised process is still running.
func (s *Service) hasActiveSiblings() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active > 0
}

// explicitlyYesExecDefault reports whether the chain opted IN to the implicit
// lone-node exec (execDefault: true). Only an explicit true enables it; unset
// and false both keep ezx as PID 1 (the safe default).
func explicitlyYesExecDefault(v *bool) bool {
	return v != nil && *v
}

// requestsSupervision reports whether a node declares anything that only makes
// sense while ezx supervises it. Any of these means the node must NOT be
// implicitly exec'd into: the feature would be silently discarded.
//
//   - Restart    — supervise and restart on failure
//   - Scheduler  — run on a cron ticker under supervision
//   - Health     — keep ezx alive to serve /readyz
//   - Readiness / ReadinessFunc — probe the node before signalling ready
//   - ForwardSignals — relay signals from PID 1 to the node's process group
//   - LogRotate  — watch and rotate logs the app writes itself
//   - Oneshot    — run to completion, then report
//
// Readiness, ForwardSignals and LogRotate were previously ignored here, so a
// lone node could ask to be probed or signalled and be exec'd anyway, with the
// probe never running.
func requestsSupervision(n domain.ProcessNode) bool {
	return n.Restart != nil ||
		n.Scheduler != nil ||
		n.Health != nil ||
		n.Readiness != nil ||
		n.ReadinessFunc != nil ||
		len(n.ForwardSignals) > 0 ||
		n.LogRotate != nil ||
		n.Oneshot
}

// prepareNode runs the provisioning and argument-building steps every launched
// node shares, returning the updated node and the environment snapshot.
func (s *Service) prepareNode(node domain.ProcessNode) (domain.ProcessNode, []string, error) {
	if err := s.deps.Files.Provision(node.Files); err != nil {
		s.log.Error("[%s] file provisioning failed: %v", node.Name, err)
		return node, nil, err
	}
	env := os.Environ()
	args, err := s.deps.Args.Build(node.Process, env)
	if err != nil {
		s.log.Error("[%s] argument build failed: %v", node.Name, err)
		return node, nil, err
	}
	node.Process.Arguments = args
	return node, env, nil
}

// runSingleNode drives a single node through its lifecycle: provision →
// probe-gated start → readiness → supervise → graceful drain. It is the flat
// DAG equivalent of the old recursive runNode minus the spawnChildren calls —
// child spawning/draining is now the coordinator's job via the event router.
// It signals the node's started/ready transitions to the coordinator and
// returns when the node permanently exits (process gone, no restart left) or is
// drained, so the caller reports the exit to the router.
func (s *Service) runSingleNode(ctx context.Context, e *nodeEntry, co *coordinator) error {
	node := e.node

	// A oneshot node runs its Process to completion instead of supervising it
	// as a long-running service. On exit code 0 it signals started+ready+exited
	// and its dependents start; on non-zero it fails (fatal unless Optional).
	// Mutually exclusive with Exec/Scheduler/Health (validated in chain.Service.Validate,
	// re-checked here defensively).
	if node.Oneshot {
		if node.Exec || node.Scheduler != nil || node.Health != nil {
			return fmt.Errorf("node %q cannot combine Oneshot with Exec/Scheduler/Health", node.Name)
		}
		return s.runOneshot(ctx, e, co)
	}

	// Provision files and build arguments before starting the spawn.
	node, env, err := s.prepareNode(node)
	if err != nil {
		return err
	}

	// exec and Health are mutually exclusive: exec replaces PID 1 (ezx
	// vanishes), health requires ezx to stay alive. A node is exec'd only when it
	// explicitly asked (`exec: true`) or the chain opted in via execDefault:
	// true. Even then, a node that declares supervision features is not exec'd
	// implicitly — those features would be silently discarded.
	implicitExec := co.execDefault && !requestsSupervision(node)
	execNode := node.Exec || implicitExec
	if node.Exec && node.Health != nil {
		return fmt.Errorf("node %q cannot have both Exec and Health set", node.Name)
	}

	// An Exec node replaces PID 1 with its process; ezx disappears, so there
	// must be no still-supervised siblings.
	if execNode {
		if s.hasActiveSiblings() {
			return fmt.Errorf("exec node %q cannot have active siblings being supervised", node.Name)
		}
		// Any exec node drops ezx's supervision duties (zombie reaping,
		// signal forwarding): say so for the explicit `exec: true` case too,
		// not only for the implicit lone-node default.
		if node.Exec {
			s.log.Warn("exec node %q — supervision disabled (no zombie reaping / signal forwarding); ezx is replaced by the app as PID 1", node.Name)
		} else {
			// The implicit (execDefault: true) exec fires: supervision is off, so
			// say so instead of letting one info line be the only hint.
			s.log.Warn("single-node chain: implicit exec mode for %q (execDefault: true) — supervision disabled (no zombie reaping / signal forwarding); pass execDefault: false to keep ezx as PID 1", node.Name)
		}
		// An exec node runs as PID 1 and cannot be reaped or signalled by ezx.
		// Report the credential that will be in effect, since this is the one
		// path where a wrong `user:` has the most severe consequences.
		if node.Process.User != "" {
			s.log.Info("[%s] exec with credentials: user=%s group=%s", node.Name, node.Process.User, node.Process.Group)
		} else {
			s.log.Warn("[%s] exec without user: the application will run with ezx's uid (%d) — set `user` to drop privileges", node.Name, os.Getuid())
		}
		s.log.Info("[%s] exec'ing to become PID 1", node.Name)
		if err := s.deps.Exec.Exec(node.Process, env); err != nil {
			// Exec only returns on failure; surface the wrapped, actionable error
			// instead of a bare ENOENT with no binary name.
			s.log.Error("[%s] exec failed: %v", node.Name, err)
			return err
		}
		return nil
	}

	// A scheduled node runs its Process on a cron ticker (with manual triggers)
	// instead of once. It is supervised and drained like a regular process and
	// participates in the graph as any node: started when the scheduler starts,
	// ready immediately (dependents of a scheduled node use start-gating).
	if node.Scheduler != nil {
		if node.Exec || node.Health != nil {
			return fmt.Errorf("node %q cannot combine Scheduler with Exec or Health", node.Name)
		}
		co.signalStarted(e)
		co.signalReady(e)
		return s.runScheduled(ctx, node)
	}

	proc := s.proc(node)
	s.log.Info("[%s] starting lifecycle", node.Name)
	s.beginActive()
	defer s.endActive()

	lc := s.logConfig(node)

	if err := proc.Start(ctx, env, lc); err != nil {
		s.log.Error("[%s] start failed: %v", node.Name, err)
		return err
	}
	s.log.Info("[%s] started (pid=%d)", node.Name, proc.PID())
	if err := co.runCallback(node.Name, node.OnStart); err != nil {
		// The process is already up; drain it before failing the node so a
		// throwing onStart does not leak a live child into the shutdown path.
		s.log.Error("[%s] onStart failed: %v", node.Name, err)
		_ = s.drain(ctx, proc, s.resolveShutdown(node))
		return err
	}
	co.signalStarted(e)

	// Start size-driven rotation for log files the process writes itself. The
	// watcher lives for the node's supervised lifetime (its ctx is this node's
	// context) and its target follows process restarts.
	var rotate *liveTarget
	if node.LogRotate != nil && s.deps.Rotator != nil {
		rotate = &liveTarget{proc: proc}
		go func() {
			r := s.deps.Rotator()
			if r == nil {
				return
			}
			if err := r.Run(ctx, *node.LogRotate, rotate); err != nil && ctx.Err() == nil {
				s.log.Warn("[%s] log rotation stopped: %v", node.Name, err)
			}
		}()
	}

	// Relay selected signals from ezx (PID 1) to the child process group.
	if len(node.ForwardSignals) > 0 {
		sigs, ferr := s.deps.Signals.Resolve(node.ForwardSignals)
		if ferr != nil {
			s.log.Error("[%s] invalid forward signal: %v", node.Name, ferr)
			_ = s.drain(ctx, proc, s.resolveShutdown(node))
			return ferr
		}
		stop := s.deps.Signals.StartForwarder(ctx, proc.PID(), sigs)
		s.log.Info("[%s] forwarding signals %v to pgid %d", node.Name, node.ForwardSignals, proc.PID())
		defer stop()
	}

	// Drive readiness for the node's lifetime: reset it, then poll the node's
	// probe (Health.ReadyProbe, falling back to Readiness) and report the
	// result on the injected health service so /readyz reflects it.
	var pollCancel context.CancelFunc
	if node.Health != nil && s.health != nil {
		s.health.SetReady(false)
		probe := node.Health.ReadyProbe
		if probe == nil {
			probe = node.Readiness
		}
		var pollCtx context.Context
		pollCtx, pollCancel = context.WithCancel(ctx)
		go s.pollReadiness(pollCtx, probe, node.Process.User, node.Process.Group)
		defer pollCancel()
	}

	// Wait for readiness before signaling ready to dependents that may need it.
	// A JS-driven ReadinessFunc overrides the declarative Readiness probe; both
	// then set the health/readiness state and fire OnReady identically.
	if node.ReadinessFunc != nil || node.Readiness != nil {
		var ready bool
		if node.ReadinessFunc != nil {
			ready = s.pollReadinessFunc(ctx, node, co)
		} else {
			ready = s.awaitReadiness(ctx, node)
		}
		s.reportReadiness(node, ready)
		if node.Health != nil && s.health != nil {
			s.health.SetReady(ready)
		}
		if ready {
			if err := co.runCallback(node.Name, node.OnReady); err != nil {
				s.log.Error("[%s] onReady failed: %v", node.Name, err)
			}
		}
	} else {
		// No readiness gate: the node is usable the moment it has started.
		s.reportReadiness(node, true)
	}
	co.signalReady(e)

	// Supervise the process until it exits or the node context is cancelled
	// (chain shutdown, a dependency permanently exited, or a fatal sibling).
	return s.supervise(superviseDeps{ctx: ctx, node: node, proc: proc, co: co, rotate: rotate})
}
