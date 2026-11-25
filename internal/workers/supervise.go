package workers

import (
	"context"
	"os"
	"syscall"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/exit"
)

// supervise waits for the process, applying the restart policy and handling
// graceful drain on context cancellation. rotate, when non-nil, is the live
// target of the node's log-rotation session; it is updated to each restarted
// handle so rotation keeps signalling the current spawn.
type superviseDeps struct {
	ctx    context.Context
	node   domain.ProcessNode
	proc   NodeProcess
	co     *coordinator
	rotate *liveTarget
}

func (s *Service) supervise(d superviseDeps) error {
	ctx, node, proc, co, rotate := d.ctx, d.node, d.proc, d.co, d.rotate

	shutdown := node.Shutdown
	if shutdown == nil {
		sig := syscall.SIGTERM
		shutdown = &domain.ShutdownConfig{Signal: sig, Timeout: 30 * time.Second, ForceKill: true}
	}
	if shutdown.Signal == 0 {
		shutdown.Signal = syscall.SIGTERM
	}
	if shutdown.Timeout == 0 {
		shutdown.Timeout = 30 * time.Second
	}

	retries := 0
	for {
		select {
		case <-ctx.Done():
			s.log.Info("[%s] context cancelled, draining", node.Name)
			return s.drain(ctx, proc, *shutdown)
		case <-proc.Done():
			code, err := proc.Wait()
			s.log.Info("[%s] process exited (code=%d)", node.Name, code)
			if node.OnExit != nil {
				if exitErr := co.runCallback(node.Name, func() { node.OnExit(code) }); exitErr != nil {
					s.log.Error("[%s] onExit failed: %v", node.Name, exitErr)
				}
			}

			shouldRestart := s.shouldRestart(node, code)
			if !shouldRestart {
				return s.exitCodeErr(code, err)
			}
			if node.Restart != nil && node.Restart.MaxRetries > 0 && retries >= node.Restart.MaxRetries {
				s.log.Warn("[%s] restart retries exhausted", node.Name)
				return s.exitCodeErr(code, err)
			}
			retries++
			backoff := s.backoff(node)
			s.log.Info("[%s] restarting in %v", node.Name, backoff)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			// Build a fresh handle: a NodeProcess is single-use (its Start
			// is idempotent), so restarting requires a new one per attempt.
			proc = s.proc(node)
			if err := proc.Start(ctx, os.Environ(), s.logConfig(node)); err != nil {
				return err
			}
			if rotate != nil {
				rotate.set(proc)
			}
			s.log.Info("[%s] restarted (pid=%d)", node.Name, proc.PID())
		}
	}
}

// exitCodeErr returns err unwrapped, or an *ExitError carrying the process
// exit code when the process exited non-zero and err does not already carry a
// meaningful code (reaper-backed Wait returns (code, nil)). This lets the app
// exit the container with the supervised main process's code.
func (s *Service) exitCodeErr(code int, err error) error {
	if code != 0 {
		return &exit.Error{Code: code}
	}
	return err
}

func (s *Service) shouldRestart(node domain.ProcessNode, code int) bool {
	if node.Restart == nil {
		return false
	}
	switch node.Restart.Mode {
	case domain.RestartAlways:
		return true
	case domain.RestartOnFailure:
		return code != 0
	default: // RestartNever
		return false
	}
}

func (s *Service) backoff(node domain.ProcessNode) time.Duration {
	if node.Restart != nil && node.Restart.Backoff > 0 {
		return node.Restart.Backoff
	}
	return time.Second
}

func (s *Service) logConfig(node domain.ProcessNode) domain.LogConfig {
	if node.Process.Log != nil {
		return *node.Process.Log
	}
	return domain.LogConfig{Stdout: domain.LogDestStdout, Stderr: domain.LogDestStderr}
}

// resolveShutdown returns the node's ShutdownConfig with sane defaults
// (SIGTERM, 30s timeout, force-kill enabled), mirroring supervise.
func (s *Service) resolveShutdown(node domain.ProcessNode) domain.ShutdownConfig {
	shutdown := node.Shutdown
	if shutdown == nil {
		sig := syscall.SIGTERM
		return domain.ShutdownConfig{Signal: sig, Timeout: 30 * time.Second, ForceKill: true}
	}
	if shutdown.Signal == 0 {
		shutdown.Signal = syscall.SIGTERM
	}
	if shutdown.Timeout == 0 {
		shutdown.Timeout = 30 * time.Second
	}
	return *shutdown
}

// drain gracefully stops the process: sends the shutdown signal, waits for the
// timeout, then force-kills if enabled. It always waits for the process after
// signaling — even when ctx is already cancelled (e.g. a parent process exited
// and cancelled the node context, so its supervised children must still drain
// cleanly) — rather than returning ctx.Err() immediately.
func (s *Service) drain(ctx context.Context, proc NodeProcess, cfg domain.ShutdownConfig) error {
	if err := proc.Signal(cfg.Signal); err != nil {
		s.log.Warn("signal failed: %v", err)
	}
	if cfg.Timeout < 0 {
		<-proc.Done()
		return nil
	}
	timer := time.NewTimer(cfg.Timeout)
	defer timer.Stop()
	select {
	case <-proc.Done():
		return nil
	case <-timer.C:
		if cfg.ForceKill {
			s.log.Warn("graceful shutdown timed out, force-killing")
			return proc.Kill()
		}
		return nil
	}
}
