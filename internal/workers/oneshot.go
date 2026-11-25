package workers

import (
	"context"
	"os"
	"time"
)

// runOneshot drives a oneshot node: it provisions files, builds args, starts
// the process, and waits for it to run to completion. On exit code 0 it signals
// started+ready (unblocking dependents — a oneshot is "ready" only when it
// exits 0) and returns nil; on non-zero it retries up to Restart.MaxRetries,
// then fails (fatal unless Optional). It mirrors runSingleNode's
// provision/args/start, but instead of supervising a long-running process it
// waits for the oneshot to finish.
func (s *Service) runOneshot(ctx context.Context, e *nodeEntry, co *coordinator) error {
	node := e.node
	// Provision files before starting the spawn.
	if err := s.deps.Files.Provision(node.Files); err != nil {
		s.log.Error("[%s] file provisioning failed: %v", node.Name, err)
		return err
	}

	// Build arguments from the process environment, then create the handle so
	// the enriched arguments reach the spawned spawn.
	env := os.Environ()
	args, err := s.deps.Args.Build(node.Process, env)
	if err != nil {
		s.log.Error("[%s] argument build failed: %v", node.Name, err)
		return err
	}
	node.Process.Arguments = args

	proc := s.proc(node)
	s.beginActive()
	lc := s.logConfig(node)
	if err := proc.Start(ctx, env, lc); err != nil {
		s.endActive()
		s.log.Error("[%s] oneshot start failed: %v", node.Name, err)
		return err
	}
	s.log.Info("[%s] oneshot started (pid=%d)", node.Name, proc.PID())
	// OnStart is documented on Process as the callback a callback-only node
	// (empty BinaryPath) "completes immediately after … returns", and it is what
	// a runOneshot JS init node uses to do its work. runSingleNode fires it; this
	// path must too, or a callback-only oneshot silently does nothing and still
	// reports code=0.
	if cbErr := co.runCallback(node.Name, node.OnStart); cbErr != nil {
		// The callback-only process is already "done"; a throwing onStart must
		// fail the node so its dependents are skipped instead of proceeding
		// against unperformed init work.
		s.endActive()
		s.log.Error("[%s] onStart failed: %v", node.Name, cbErr)
		return cbErr
	}

	// On success, end the active window BEFORE signaling started+ready so the
	// exec guard (hasActiveSiblings) never sees this oneshot as still active
	// when its dependents (e.g. the exec node) fire. On failure, no signaling.
	success := false
	defer func() {
		s.endActive()
		if success {
			co.signalStarted(e)
			co.signalReady(e)
		}
	}()

	// Wait for completion, applying Restart.MaxRetries.
	retries := 0
	for {
		select {
		case <-ctx.Done():
			return s.drain(ctx, proc, s.resolveShutdown(node))
		case <-proc.Done():
			code, werr := proc.Wait()
			s.log.Info("[%s] oneshot finished (code=%d)", node.Name, code)
			if node.OnExit != nil {
				if exitErr := co.runCallback(node.Name, func() { node.OnExit(code) }); exitErr != nil {
					// onExit is the only work a callback-only oneshot may do (it runs
					// after the process exits), so a throw there must fail the node —
					// otherwise it is swallowed and reported as code=0 success.
					s.log.Error("[%s] onExit failed: %v", node.Name, exitErr)
					return exitErr
				}
			}
			if code == 0 {
				// Success: unblock dependents (a oneshot is "ready" only when
				// it exits 0).
				success = true
				return nil
			}
			// Failure: retry if allowed.
			if node.Restart != nil && node.Restart.MaxRetries > 0 && retries < node.Restart.MaxRetries {
				retries++
				backoff := s.backoff(node)
				s.log.Info("[%s] oneshot failed, retrying in %v", node.Name, backoff)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
				}
				proc = s.proc(node)
				if err := proc.Start(ctx, env, lc); err != nil {
					return err
				}
				continue
			}
			return s.exitCodeErr(code, werr) // fatal unless Optional
		}
	}
}
