package workers

// trigger coordinates manual/on-demand execution of a scheduled node.
type trigger struct {
	fire     chan struct{}
	done     chan struct{}
	inflight chan struct{}
}

// newTrigger returns a trigger that is live until done is closed. inflight is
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
