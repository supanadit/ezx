package workers

import (
	"context"
	"fmt"
	"sync"

	"github.com/supanadit/ezx/domain"
)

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
// A script callback that throws crosses the engine boundary as a panic, and ezx has no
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
