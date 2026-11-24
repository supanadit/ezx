package domain

// orchestrator always works on the normalized flat form.
type ProcessChain struct {
	// Nodes is the canonical flat form: every node, in declaration order.
	// Edges are name references; the graph must be acyclic.
	Nodes []ProcessNode `goja:"nodes"`

	// Gate, when set, routes this chain's script callbacks (onStart, onReady,
	// onExit, readinessFunc) through the delivery layer's admission control, so
	// a single-threaded scripting engine is entered only while the script is
	// parked inside the chain call. Go-only (not script-visible): the delivery
	// layer injects it, scripts cannot set it.
	Gate func(fn func()) bool `goja:"-"`

	// ExecDefault, when explicitly false, disables the implicit exec of a lone
	// chain node: a single node with no Restart/Scheduler/Health would
	// otherwise be exec'd as PID 1, dropping ezx's supervision duties
	// (zombie reaping, signal forwarding, health). Set it to keep ezx as PID 1
	// without having to add a restart policy that is not actually wanted.
	// nil (unset) and true both preserve the implicit-exec default — a pointer
	// so "explicitly false" is distinguishable from "unset".
	ExecDefault *bool `goja:"execDefault"`

	// Roots is the legacy tree form. Deprecated for direct construction:
	// Normalized flattens Roots/Children into Nodes. The script delivery layer
	// always normalizes before handing the chain to the orchestrator.
	Roots []ProcessNode
}
