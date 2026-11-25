// Package workers implements the supervisor use-case: it walks a
// ProcessChain graph and drives each node through its lifecycle (provision →
// probe-gated start → supervise → graceful drain) by composing the process,
// logger, and its own driven-side Ports. It imports no adapter types.
package workers

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/logging"
	"github.com/supanadit/ezx/pkg/logrotate"
)

// HealthService is the readiness port the supervisor drives (consumer-owned).
type HealthService interface {
	Live() bool
	Ready() bool
	SetReady(ready bool)
}

// ProcessFactory constructs a NodeProcess handle for a ProcessNode. It is
// injected so the supervisor never imports a concrete driver.
// NodeProcess is the consumer-owned port for one node's process handle.
// Any process adapter with this method set satisfies it structurally.
type NodeProcess interface {
	Start(ctx context.Context, env []string, lc domain.LogConfig) error
	Wait() (int, error)
	Signal(sig os.Signal) error
	Kill() error
	PID() int
	Done() <-chan struct{}
	Output() (stdout, stderr string)
}

// ProcessFactory constructs the process handle for a node.
type ProcessFactory func(node domain.ProcessNode) NodeProcess

// RotationSession supervises the app-owned log files of one node.
type RotationSession interface {
	Run(ctx context.Context, cfg domain.LogRotateConfig, target logrotate.Target) error
}

// RotatorFactory constructs a RotationSession.
type RotatorFactory func() RotationSession

// Service is the supervisor. It composes the module Ports to run a ProcessChain.
type Service struct {
	proc   ProcessFactory
	log    logging.Logger
	health HealthService

	// deps holds the driven-side ports the supervisor consumes (file
	// provisioning, argument building, exec, probes, signal forwarding, cron).
	deps Deps

	// rotatorFactory builds a per-node log-rotation session for nodes that set
	// LogRotate. Nil disables the feature (the default; set via SetRotator).
	rotatorFactory RotatorFactory

	// now returns the current time. It is injectable so tests can drive the
	// scheduler deterministically (e.g. jump to the next cron boundary)
	// instead of sleeping on the real wall clock. Defaults to time.Now.
	now func() time.Time
	// sleep returns a channel that fires after d. It is injectable so tests
	// can advance the fake clock and fire the timer without blocking on the
	// real wall clock. Defaults to time.After.
	sleep func(d time.Duration) <-chan time.Time

	mu        sync.Mutex
	active    int
	triggers  map[string]*trigger
	schedules map[string]func(time.Time) time.Time
}

// NewService builds a supervisor from the injected Ports. health is optional
// (nil means health/readiness is not surfaced to the delivery layer). deps
// carries the driven-side OS capabilities the supervisor consumes.
func NewService(
	proc ProcessFactory,
	log logging.Logger,
	health HealthService,
	deps Deps,
) *Service {
	return &Service{
		proc:      proc,
		log:       log,
		health:    health,
		deps:      deps,
		now:       time.Now,
		sleep:     time.After,
		triggers:  make(map[string]*trigger),
		schedules: make(map[string]func(time.Time) time.Time),
	}
}

// SetClock overrides the scheduler's time source and sleep. It is intended for
// tests; passing nil for either restores the real wall clock / time.After.
func (s *Service) SetClock(now func() time.Time, sleep func(d time.Duration) <-chan time.Time) {
	if now != nil {
		s.now = now
	}
	if sleep != nil {
		s.sleep = sleep
	}
}

// SetRotator installs the factory used to rotate log files that nodes write
// themselves (node.LogRotate). It is optional: when unset (or passed nil), a
// node's LogRotate config is ignored. It is a setter rather than a constructor
// parameter so existing construction sites stay unchanged.
func (s *Service) SetRotator(f RotatorFactory) {
	s.rotatorFactory = f
}

// liveTarget is the logrotate.Target handed to a node's rotation session. It
// tracks the current process handle so a restart is reflected without
// restarting the watcher, and reports PID 0 once the process has exited so a
// pass never signals a reaped (and possibly reused) PID.
type liveTarget struct {
	mu   sync.Mutex
	proc NodeProcess
}

func (t *liveTarget) set(p NodeProcess) {
	t.mu.Lock()
	t.proc = p
	t.mu.Unlock()
}

func (t *liveTarget) PID() int {
	t.mu.Lock()
	p := t.proc
	t.mu.Unlock()
	if p == nil {
		return 0
	}
	select {
	case <-p.Done():
		return 0
	default:
	}
	return p.PID()
}

func (t *liveTarget) Signal(sig os.Signal) error {
	t.mu.Lock()
	p := t.proc
	t.mu.Unlock()
	if p == nil {
		return nil
	}
	return p.Signal(sig)
}
