package workers

import (
	"context"
	"sync"

	"github.com/supanadit/ezx/domain"
)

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
