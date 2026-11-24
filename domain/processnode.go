package domain

// ProcessNode is a node in the process dependency graph: a process config plus
// its dependencies. In canonical (normalized) form edges are DependsOn name
// references; Children is legacy tree sugar desugared by Normalized.
type ProcessNode struct {
	// Name is a unique identifier for the process (e.g., "postgresql").
	Name string
	// Optional marks a non-fatal child: its failure is logged but does not
	// cancel the tree or exit the container. For sidecars (pgbouncer, sshd).
	// Default false (fatal).
	Optional bool
	// Process holds the configuration for the executable.
	Process Process
	// Files is a slice of FileProvision rules applied before this process starts
	// (optional; nil means no file provisioning). Env-to-file conversions run in order.
	Files []FileProvision
	// NeedParentReady indicates if this process requires its parent in the tree to be fully ready before starting (optional; defaults to false).
	NeedParentReady bool
	// Readiness is an optional readiness probe checked after Start. When
	// NeedParentReady is true, children wait until this probe passes (or Start
	// returns if no probe is set).
	Readiness *Probe
	// ReadinessFunc overrides Readiness with a Go callback reporting readiness.
	// Go-only; the delivery layer binds it from a JS function. Short and
	// non-blocking, called until true or the node's context is cancelled.
	ReadinessFunc func() bool `goja:"readinessFunc"`
	// Restart controls whether and how this process is restarted on failure
	// (optional; nil means never restart).
	Restart *RestartPolicy
	// Shutdown controls graceful shutdown of this process (optional; nil means
	// SIGTERM, 30s timeout, force-kill enabled).
	Shutdown *ShutdownConfig
	// LogRotate rotates log files the process writes itself (ezx does not own
	// their descriptors). Size-driven and event-based: watches log dirs and
	// rotates on write. Rejected on Exec, Oneshot and Scheduler nodes.
	LogRotate *LogRotateConfig
	// Exec replaces the process image (PID 1) with this node's process via
	// syscall.Exec, so the long-running entrypoint handles signals natively.
	// Must be a leaf with no supervised siblings; mutually exclusive with
	// Health. May depend on oneshots (the "init DAG → exec main" pattern).
	Exec bool
	// Oneshot runs the Process to completion instead of supervising it. Exit 0
	// signals started+ready+exited; non-zero fails (unless Optional). Mutually
	// exclusive with Exec, Scheduler and Health; may combine with Restart.
	Oneshot bool
	// Scheduler makes this a cron-driven node: the orchestrator runs its
	// Process on each tick of Schedule instead of once at start. Mutually
	// exclusive with Exec and Health.
	Scheduler *SchedulerConfig
	// ForwardSignals lists the signal names to relay from ezx (PID 1) to this
	// process's process group while it is supervised, e.g. ["SIGTERM",
	// "SIGINT", "SIGHUP", "SIGUSR1", "SIGUSR2", "SIGWINCH"]. Empty means only
	// the shutdown signal (from Shutdown) is sent on drain.
	ForwardSignals []string
	// Health, when set, starts a health/readiness HTTP server (e.g. /readyz)
	// for the duration of this node's supervision, gated on Health.ReadyProbe.
	// Mutually exclusive with Exec.
	Health *HealthConfig
	// OnStart is an optional callback invoked after the process has started.
	// Go-only (not serializable); the script delivery layer binds it from a JS
	// function. It must be short and non-blocking.
	OnStart func()
	// OnReady is an optional callback invoked after the node's readiness probe
	// passes. Go-only; see OnStart for the binding and concurrency notes.
	OnReady func()
	// OnExit is an optional callback invoked with the exit code after the
	// process exits. Go-only; see OnStart for the binding and concurrency notes.
	OnExit func(code int)
	// Children is legacy recursive-tree sugar, desugared into DependsOn edges
	// by Normalized. Must not be set together with DependsOn.
	Children []ProcessNode
	// DependsOn lists the names of nodes this node depends on (canonical DAG
	// edges). Empty means it starts with the chain. It starts after all deps
	// have started (or are ready when NeedParentReady); a permanently exited
	// dep drains running dependents and skips unstarted ones. Acyclic.
	DependsOn []string `goja:"dependsOn"`

	// DependsOnEdges lists dependencies with per-edge wait modes. Mutually
	// exclusive with DependsOn (a node sets one or the other; validated in
	// ValidateChain). Each edge's WaitFor may be "started" (default), "ready",
	// or "exit".
	DependsOnEdges []Dependency `goja:"dependsOnEdges"`

	// Edges is the canonical derived form of this node's dependency edges,
	// computed by Normalized from DependsOn+NeedParentReady or DependsOnEdges.
	// The orchestrator consumes only Edges. Internal derived field; hidden from
	// the script binding (goja:"-"), so scripts cannot bypass validation by
	// setting `edges` directly.
	Edges []Edge `goja:"-"`
}
