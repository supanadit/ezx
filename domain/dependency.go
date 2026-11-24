package domain

// Dependency is a single DAG edge with an explicit wait mode (the
// `dependsOnEdges` script form). It is the backward-compatible per-edge
// replacement for a `dependsOn` name plus the node-level `needParentReady`
// bool.
type Dependency struct {
	// Name is the dependency node's name.
	Name string `goja:"name"`
	// WaitFor is how this dependent waits for the edge ("started", "ready", or
	// "exit"; omitted defaults to "started").
	WaitFor WaitMode `goja:"waitFor"`
}

// Edge is the canonical internal form of a dependency edge. Normalized derives
// one per node from either DependsOn+NeedParentReady or DependsOnEdges; the
// orchestrator consumes only canonical edges.
type Edge struct {
	Name    string
	WaitFor WaitMode
}
