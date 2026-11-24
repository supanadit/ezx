package domain

// WaitMode is how a dependent waits for a dependency edge.
type WaitMode string

const (
	// WaitStarted waits for the dependency to have started (the default).
	WaitStarted WaitMode = "started"
	// WaitReady waits for the dependency's readiness phase to complete.
	WaitReady WaitMode = "ready"
	// WaitExit waits for the dependency to permanently exit 0 — a oneshot's
	// success gate, or a long-running dep that has stopped (rare; mainly for
	// oneshots).
	WaitExit WaitMode = "exit"
)
