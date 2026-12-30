package workers

import (
	"context"
	"time"

	"github.com/supanadit/ezx/domain"
)

// restartPolicy is a node's resolved restart behaviour.
type restartPolicy struct {
	configured bool
	mode       domain.RestartMode
	maxRetries int
	backoff    time.Duration
}

func (s *Service) restartPolicy(node domain.ProcessNode) restartPolicy {
	p := restartPolicy{mode: domain.RestartNever, backoff: time.Second}
	if node.Restart != nil {
		p.configured = true
		p.mode = node.Restart.Mode
		p.maxRetries = node.Restart.MaxRetries
		if node.Restart.Backoff > 0 {
			p.backoff = node.Restart.Backoff
		}
	}
	return p
}

// shouldRestart reports whether an exit code triggers a restart.
func (p restartPolicy) shouldRestart(code int) bool {
	switch p.mode {
	case domain.RestartAlways:
		return true
	case domain.RestartOnFailure:
		return code != 0
	default: // RestartNever
		return false
	}
}

// retriesExhausted reports whether retries consecutive restarts have been used
// up. MaxRetries <= 0 means unlimited.
func (p restartPolicy) retriesExhausted(retries int) bool {
	return p.maxRetries > 0 && retries >= p.maxRetries
}

// oneshotRetry reports whether a failed oneshot attempt should be retried: a
// oneshot retries whenever it declares a positive MaxRetries budget.
func (p restartPolicy) oneshotRetry(retries int) bool {
	return p.configured && p.maxRetries > 0 && retries < p.maxRetries
}

// freshProcess spawns a new handle for one supervision attempt. A NodeProcess
// is single-use (Start is idempotent), so restarts need a new one.
func (s *Service) freshProcess(ctx context.Context, node domain.ProcessNode, env []string, lc domain.LogConfig) (NodeProcess, error) {
	proc := s.proc(node)
	if err := proc.Start(ctx, env, lc); err != nil {
		return nil, err
	}
	return proc, nil
}

// waitBackoff waits for the restart delay or reports the context error.
func (s *Service) waitBackoff(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.sleep(d):
		return nil
	}
}
