// Package orchestrator implements the supervisor use-case: it walks a
// ProcessChain graph and drives each node through its lifecycle (provision →
// probe-gated start → supervise → graceful drain) by composing the process,
// logger, and its own driven-side Ports. It contains no OS specifics and
// imports no adapter types.
package orchestrator

import (
	"context"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/exit"
	"github.com/supanadit/ezx/pkg/logging"
	"github.com/supanadit/ezx/pkg/logrotate"
)

// HealthService is the readiness port the supervisor drives (consumer-owned).
type HealthService interface {
	Live() bool
	Ready() bool
	SetReady(ready bool)
}

// ProcessFactory constructs a ProcessRepository handle for a ProcessNode. It is
// injected so the orchestrator never imports a concrete driver.
// ProcessRepository is the consumer-owned port for one node's process handle.
// Any process adapter with this method set satisfies it structurally.
type ProcessRepository interface {
	Start(ctx context.Context, env []string, lc domain.LogConfig) error
	Wait() (int, error)
	Signal(sig os.Signal) error
	Kill() error
	PID() int
	Done() <-chan struct{}
	Output() (stdout, stderr string)
}

// ProcessFactory constructs the process handle for a node.
type ProcessFactory func(node domain.ProcessNode) ProcessRepository

// Rotator supervises the app-owned log files of one node.
type Rotator interface {
	Run(ctx context.Context, cfg domain.LogRotateConfig, target logrotate.Target) error
}

// RotatorFactory constructs a Rotator.
type RotatorFactory func() Rotator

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
	proc ProcessRepository
}

func (t *liveTarget) set(p ProcessRepository) {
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

// Run executes a ProcessChain. It normalizes and validates the chain, then
// drives the resulting flat DAG through a coordinator: every node whose
// dependencies are satisfied starts concurrently, and an event router applies
// the edge semantics (§5 of the DAG design) as nodes transition through their
// lifecycle. Multi-root (no-dependency) nodes start together; a lone chain
// keeps the exec default. The first fatal (non-Optional) node failure cancels
// the whole chain and is returned as the Run error.
func (s *Service) Run(ctx context.Context, chain domain.ProcessChain) error {
	norm, err := s.deps.Chain.Normalize(chain)
	if err != nil {
		return err
	}
	if err := s.deps.Chain.Validate(norm); err != nil {
		return err
	}
	return s.runDAG(ctx, norm)
}

// nodeState tracks a node's progress through the DAG. pending nodes wait on
// their deps; running nodes are in their lifecycle; exited/skipped are
// terminal (permanently left the graph).
type nodeState int

const (
	statePending nodeState = iota
	stateRunning
	stateExited
	stateSkipped
)

// nodeEntry is the per-node bookkeeping used by the coordinator's event router.
// Transitions are signaled by closing the corresponding channel exactly once,
// under coordinator.mu.
type nodeEntry struct {
	node       domain.ProcessNode
	deps       []*nodeEntry
	dependents []*nodeEntry
	edges      []domain.Edge // canonical per-edge wait modes
	pending    int           // deps not yet satisfied (started/ready/exited), pre-start

	goCh    chan struct{} // closed when the node may start
	started chan struct{} // closed when the process (or scheduler) has started
	ready   chan struct{} // closed when the readiness phase is done
	exited  chan struct{} // closed when the node permanently exits (or is skipped)

	state       nodeState
	goClosed    bool
	startedC    bool
	readyC      bool
	exitedC     bool
	drainCancel context.CancelFunc
	optional    bool
}

// coordinator owns the flat DAG run: it routes dep transitions to dependents
// and propagates the chain context and first fatal error.
type coordinator struct {
	s           *Service
	chainCtx    context.Context
	cancel      context.CancelFunc
	execDefault bool
	// gate admits script callbacks (onStart/onReady/onExit/readinessFunc) for
	// this chain. Nil when the chain carries none, in which case callbacks run
	// directly (see runCallback).
	gate func(fn func()) bool

	mu      sync.Mutex
	entries []*nodeEntry
	byName  map[string]*nodeEntry
	errOnce sync.Once
	errCh   chan error
}

// runCallback runs a script lifecycle callback through the chain's gate, so a
// single-threaded scripting engine is entered only while the script is parked
// (it is, for the whole chain call). It reports whether the callback ran: false
// means the engine refused admission (e.g. the script resumed and is executing
// again), and the callback is skipped rather than raced. A chain without a gate
// runs the callback unconditionally.
//
// A JS callback that throws crosses the sobek boundary as a panic, and ezx has no
// other recover on a node goroutine. runCallback recovers it and returns an
// error instead, so a broken init callback fails its node (or is logged) rather
// than crashing the whole entrypoint while the node still reports code=0.
func (co *coordinator) runCallback(name string, fn func()) (err error) {
	if fn == nil {
		return nil
	}
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("script callback panicked: %v", r)
			}
		}()
		fn()
	}
	if co.gate == nil {
		run()
		return err
	}
	if !co.gate(run) {
		co.s.log.Warn("[%s] script callback skipped: script engine is busy with the running script", name)
	}
	return err
}

// runDAG drives a normalized, validated flat chain. Every node runs in its own
// goroutine; a node whose deps are all satisfied starts immediately, and the
// event router handles started/ready/permanent-exit/failure routing. It blocks
// until every node has exited, skipped, or been drained, then returns the first
// fatal error (if any).
func (s *Service) runDAG(ctx context.Context, chain domain.ProcessChain) error {
	if len(chain.Nodes) == 0 {
		return nil
	}
	co := &coordinator{
		s:      s,
		errCh:  make(chan error, 1),
		byName: make(map[string]*nodeEntry, len(chain.Nodes)),
		gate:   chain.Gate,
	}
	co.chainCtx, co.cancel = context.WithCancel(ctx)
	defer co.cancel()

	for i := range chain.Nodes {
		n := &chain.Nodes[i]
		e := &nodeEntry{
			node:     *n,
			goCh:     make(chan struct{}),
			started:  make(chan struct{}),
			ready:    make(chan struct{}),
			exited:   make(chan struct{}),
			optional: n.Optional,
		}
		co.byName[n.Name] = e
		co.entries = append(co.entries, e)
	}
	for _, e := range co.entries {
		e.edges = e.node.Edges
		for _, ed := range e.edges {
			dep := co.byName[ed.Name]
			e.deps = append(e.deps, dep)
			dep.dependents = append(dep.dependents, e)
		}
		e.pending = len(e.edges)
	}

	// SAFE DEFAULT: a lone node is supervised, not exec'd. Replacing PID 1 is
	// an explicit, deliberate choice (`exec: true`); assuming it silently
	// discarded supervision duties (zombie reaping, signal forwarding, health,
	// readiness, log rotation) and ran the application as root regardless of
	// `user:`. `execDefault: true` restores the old implicit behaviour for
	// callers that relied on it.
	co.execDefault = len(co.entries) == 1 &&
		explicitlyYesExecDefault(chain.ExecDefault)

	var wg sync.WaitGroup
	for _, e := range co.entries {
		wg.Add(1)
		go co.runNode(e, &wg)
	}

	// Unblock nodes with no pending dependencies (the DAG's initial frontier).
	co.mu.Lock()
	for _, e := range co.entries {
		if e.pending == 0 {
			co.closeGo(e)
		}
	}
	co.mu.Unlock()

	wg.Wait()
	select {
	case err := <-co.errCh:
		return err
	default:
		return nil
	}
}

// runNode is each node's goroutine: it waits for its deps to be satisfied,
// then drives the lifecycle and reports the outcome to the router.
func (co *coordinator) runNode(e *nodeEntry, wg *sync.WaitGroup) {
	defer wg.Done()

	select {
	case <-e.goCh:
	case <-co.chainCtx.Done():
		// A frontier node (deps already satisfied) still runs so guard-like
		// validations (e.g. the exec node with active siblings) fire; a node
		// still waiting on deps bails on shutdown.
		select {
		case <-e.goCh:
		default:
			return
		}
	}

	co.mu.Lock()
	if e.state == stateSkipped {
		co.mu.Unlock()
		co.nodeExited(e, nil) // cascade the skip to e's own dependents
		return
	}
	if e.state != statePending {
		co.mu.Unlock()
		return
	}
	e.state = stateRunning
	nodeCtx, nodeCancel := context.WithCancel(co.chainCtx)
	e.drainCancel = nodeCancel
	co.mu.Unlock()
	defer nodeCancel()

	// If a dep permanently exited after satisfying us but before we started,
	// drain immediately (the dep-exit router also cancels us via drainCancel).
	err := co.s.runSingleNode(nodeCtx, e, co)
	co.nodeExited(e, err)
}

// nodeExited reports a node's permanent exit (or skip) and routes the outcome
// to its dependents: running dependents drain, not-yet-started dependents are
// skipped. A fatal (non-Optional) error cancels the whole chain and records it.
func (co *coordinator) nodeExited(e *nodeEntry, err error) {
	co.mu.Lock()
	if e.exitedC {
		co.mu.Unlock()
		return
	}
	e.exitedC = true
	close(e.exited)
	e.state = stateExited

	// A node that permanently exits 0 is a success gate for dependents waiting
	// on its `exit` edge (a oneshot's success, or a long-running dep that has
	// stopped). Unblock them before any skip/drain routing below.
	if err == nil {
		co.signalExited(e)
	}

	if err != nil && !e.optional {
		co.mu.Unlock()
		co.failChain(err)
		return
	}
	if err != nil && e.optional {
		co.s.log.Warn("[%s] optional node failed (non-fatal): %v", e.node.Name, err)
	}
	// A oneshot that exits 0 is a success gate: its dependents were already
	// unblocked (started+ready signaled at exit-0), so do NOT drain them. Only
	// a failed oneshot (err != nil) routes the skip/drain to dependents.
	if e.node.Oneshot && err == nil {
		co.mu.Unlock()
		return
	}
	for _, d := range e.dependents {
		switch d.state {
		case statePending:
			if d.goClosed {
				// The dependent's deps were already satisfied (this node
				// signaled started/ready), so it will start on its own. Do not
				// skip it — this preserves the legacy tree desugar guarantee,
				// where a child starts once its parent's readiness phase
				// completes even if the parent's process exits around then.
				continue
			}
			d.state = stateSkipped
			co.closeGo(d) // wake the dependent so it cascades the skip
			co.s.log.Warn("[%s] skipped: dependency %q did not become ready",
				d.node.Name, e.node.Name)
		case stateRunning:
			if d.drainCancel != nil {
				d.drainCancel()
			}
		}
	}
	co.mu.Unlock()
}

// failChain records the first fatal error and cancels the chain context so all
// running nodes drain; Run returns the recorded error after the drain.
func (co *coordinator) failChain(err error) {
	co.errOnce.Do(func() {
		co.errCh <- err
		co.cancel()
	})
}

// signalStarted is invoked by a node once its process (or scheduler) has
// started; it unblocks dependents that wait for this dep to start (WaitStarted).
func (co *coordinator) signalStarted(e *nodeEntry) {
	co.mu.Lock()
	if !e.startedC {
		e.startedC = true
		close(e.started)
		for _, d := range e.dependents {
			if d.hasEdgeWaiting(e.node.Name, domain.WaitStarted) {
				co.decrementPending(d)
			}
		}
	}
	co.mu.Unlock()
}

// signalReady is invoked by a node once its readiness phase completes; it
// unblocks dependents that wait for this dep to be ready (WaitReady).
func (co *coordinator) signalReady(e *nodeEntry) {
	co.mu.Lock()
	if !e.readyC {
		e.readyC = true
		close(e.ready)
		for _, d := range e.dependents {
			if d.hasEdgeWaiting(e.node.Name, domain.WaitReady) {
				co.decrementPending(d)
			}
		}
	}
	co.mu.Unlock()
}

// signalExited unblocks dependents that wait for this dep to permanently exit 0
// (WaitExit). Called from nodeExited when the node exited cleanly. Must be
// called with co.mu held.
func (co *coordinator) signalExited(e *nodeEntry) {
	for _, d := range e.dependents {
		if d.hasEdgeWaiting(e.node.Name, domain.WaitExit) {
			co.decrementPending(d)
		}
	}
}

// hasEdgeWaiting reports whether d waits on the given dep via the given wait
// mode. Must be called with co.mu held.
func (d *nodeEntry) hasEdgeWaiting(depName string, mode domain.WaitMode) bool {
	for _, ed := range d.edges {
		if ed.Name == depName && ed.WaitFor == mode {
			return true
		}
	}
	return false
}

// decrementPending tracks one satisfied dependency of a not-yet-started
// dependent; when the last dep is satisfied the dependent's goCh is closed.
// Must be called with co.mu held.
func (co *coordinator) decrementPending(d *nodeEntry) {
	if d.state == statePending {
		d.pending--
		if d.pending <= 0 {
			co.closeGo(d)
		}
	}
}

// closeGo closes a node's goCh exactly once. Must be called with co.mu held.
func (co *coordinator) closeGo(e *nodeEntry) {
	if e.goClosed {
		return
	}
	e.goClosed = true
	close(e.goCh)
}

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
	// Mutually exclusive with Exec/Scheduler/Health (validated in ValidateChain,
	// re-checked here defensively).
	if node.Oneshot {
		if node.Exec || node.Scheduler != nil || node.Health != nil {
			return fmt.Errorf("node %q cannot combine Oneshot with Exec/Scheduler/Health", node.Name)
		}
		return s.runOneshot(ctx, e, co)
	}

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

	lc := domain.LogConfig{Stdout: domain.LogDestStdout, Stderr: domain.LogDestStderr}
	if node.Process.Log != nil {
		lc = *node.Process.Log
	}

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
	if node.LogRotate != nil && s.rotatorFactory != nil {
		rotate = &liveTarget{proc: proc}
		go func() {
			r := s.rotatorFactory()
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
		go s.pollReadiness(pollCtx, probe)
		defer pollCancel()
	}

	// Wait for readiness before signaling ready to dependents that may need it.
	// A JS-driven ReadinessFunc overrides the declarative Readiness probe; both
	// then set the health/readiness state and fire OnReady identically.
	if node.ReadinessFunc != nil {
		ready := s.pollReadinessFunc(ctx, node, co)
		s.reportReadiness(node, ready)
		if node.Health != nil && s.health != nil {
			s.health.SetReady(ready)
		}
		if ready {
			if err := co.runCallback(node.Name, node.OnReady); err != nil {
				s.log.Error("[%s] onReady failed: %v", node.Name, err)
			}
		}
	} else if node.Readiness != nil {
		ready := s.awaitReadiness(ctx, node)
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

// awaitReadiness runs the node's declarative readiness probe, returning whether
// the node became ready. A single-attempt probe runs first so that the
// "waiting for readiness" line is only printed when the app is genuinely not
// ready yet (an app that is ready immediately never sees it).
func (s *Service) awaitReadiness(ctx context.Context, node domain.ProcessNode) bool {
	quick := *node.Readiness
	quick.MaxAttempts = 1
	if ready, err := s.deps.Probes.Check(ctx, quick); ready {
		return true
	} else if err != nil && ctx.Err() == nil {
		s.log.Warn("[%s] readiness probe error: %v", node.Name, err)
	}
	s.log.Info("[%s] waiting for readiness", node.Name)
	ready, err := s.deps.Probes.Check(ctx, *node.Readiness)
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
func (s *Service) pollReadiness(ctx context.Context, probe *domain.Probe) {
	if probe == nil {
		return
	}
	interval := probe.Interval
	if interval <= 0 {
		interval = time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		ready, err := s.deps.Probes.Check(ctx, *probe)
		if err != nil {
			s.log.Warn("health probe error: %v", err)
		}
		s.health.SetReady(ready)
	}
}

// supervise waits for the process, applying the restart policy and handling
// graceful drain on context cancellation. rotate, when non-nil, is the live
// target of the node's log-rotation session; it is updated to each restarted
// handle so rotation keeps signalling the current spawn.
type superviseDeps struct {
	ctx    context.Context
	node   domain.ProcessNode
	proc   ProcessRepository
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
			// Build a fresh handle: a ProcessRepository is single-use (its Start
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
// registered ProcessRepository, so they are zombie-safe and drainable.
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
	case <-time.After(cfg.InitialDelay):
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
			if time.Since(lastRun) < minInterval {
				continue
			}
			if err := s.runTick(tickDeps{ctx: ctx, node: node, shutdown: shutdown, env: env, lc: lc}); err != nil {
				return err
			}
			lastRun = s.now()
		case <-trigger.C():
			if time.Since(lastRun) < minInterval {
				continue
			}
			if err := s.runTick(tickDeps{ctx: ctx, node: node, shutdown: shutdown, env: env, lc: lc}); err != nil {
				return err
			}
			lastRun = s.now()
		}
	}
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
		ok, err := s.deps.Probes.Check(ctx, *node.Scheduler.Gate)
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
	s.log.Info("[%s] tick starting (pid=%d)", node.Name, proc.PID())
	if err := proc.Start(ctx, env, lc); err != nil {
		s.log.Error("[%s] tick start failed: %v", node.Name, err)
		return err
	}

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
			case <-time.After(backoff):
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

// drain gracefully stops the process: sends the shutdown signal, waits for the
// timeout, then force-kills if enabled. It always waits for the process after
// signaling — even when ctx is already cancelled (e.g. a parent process exited
// and cancelled the node context, so its supervised children must still drain
// cleanly) — rather than returning ctx.Err() immediately.
func (s *Service) drain(ctx context.Context, proc ProcessRepository, cfg domain.ShutdownConfig) error {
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

// Driven-side ports the supervisor consumes (folded from ports.go).
// The ports below are the driven-side capabilities the supervisor consumes,
// declared here (the consuming side, R2) so the module depends on interfaces,
// never on the adapter package. The composition root satisfies them with the OS
// adapter. Their signatures use only stdlib and domain types.

// FileProvisioner applies a node's declarative file-provision rules.
type FileProvisioner interface {
	Provision(files []domain.FileProvision) error
}

// ArgBuilder assembles a process's CLI arguments from its environment.
type ArgBuilder interface {
	Build(p domain.Process, environ []string) ([]string, error)
}

// ProcessExecer replaces the current process image with a node's spawn.
type ProcessExecer interface {
	Exec(p domain.Process, env []string) error
}

// ProbeChecker runs a readiness/health probe.
type ProbeChecker interface {
	Check(ctx context.Context, p domain.Probe) (bool, error)
}

// SignalForwarder resolves signal names and relays signals to a process group.
type SignalForwarder interface {
	Resolve(names []string) ([]os.Signal, error)
	StartForwarder(ctx context.Context, pgid int, sigs []os.Signal) func()
}

// CronParser compiles a cron expression into a next-time function.
type CronParser interface {
	Parse(expr string) (next func(after time.Time) time.Time, err error)
}

// ChainService normalizes and validates a chain before the supervisor runs it.
type ChainService interface {
	Normalize(c domain.ProcessChain) (domain.ProcessChain, error)
	Validate(c domain.ProcessChain) error
}

// Deps bundles the driven-side ports the supervisor needs.
type Deps struct {
	Files   FileProvisioner
	Args    ArgBuilder
	Exec    ProcessExecer
	Probes  ProbeChecker
	Signals SignalForwarder
	Cron    CronParser
	Chain   ChainService
}

// Trigger machinery for scheduled nodes (moved from domain).
type trigger struct {
	fire     chan struct{}
	done     chan struct{}
	inflight chan struct{}
}

// NewTrigger returns a Trigger that is live until done is closed. inflight is
// a 1-slot semaphore held while a tick runs; fire requests are dropped while
// it is held (fire-and-forget, skip-if-in-flight).
func newTrigger(done chan struct{}) *trigger {
	return &trigger{
		fire:     make(chan struct{}, 1),
		done:     done,
		inflight: make(chan struct{}, 1),
	}
}

// Fire requests an immediate tick. It is non-blocking: if a tick is already
// running, the request is dropped (skip-if-in-flight); otherwise it is queued
// for the next loop iteration (at most one pending request). Returns false if
// the scheduler has been drained.
func (t *trigger) Fire() bool {
	select {
	case <-t.done:
		return false
	default:
	}
	if t.InFlight() {
		return false
	}
	select {
	case t.fire <- struct{}{}:
		return true
	default:
		return false
	}
}

// C returns a channel that receives when an immediate tick is requested.
// It is consumed by the ticker loop.
func (t *trigger) C() <-chan struct{} { return t.fire }

// Acquire claims the in-flight slot. Returns false if a tick is already
// running. The caller must Release when the tick completes.
func (t *trigger) Acquire() bool {
	select {
	case t.inflight <- struct{}{}:
		return true
	default:
		return false
	}
}

// Release frees the in-flight slot.
func (t *trigger) Release() { <-t.inflight }

// InFlight reports whether a tick is currently running.
func (t *trigger) InFlight() bool {
	return len(t.inflight) > 0
}
