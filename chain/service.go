// Package chain normalizes and validates process dependency graphs.
package chain

import (
	"fmt"

	"github.com/supanadit/ezx/domain"
)

// Service owns chain normalization and validation.
type Service struct{}

func NewService() *Service { return &Service{} }

func (s *Service) Validate(chain domain.ProcessChain) error {
	nodes := chain.Nodes
	if len(nodes) == 0 {
		return nil
	}

	// Names must be non-empty and unique; flag the Children+DependsOn mix.
	index := make(map[string]int, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		if n.Name == "" {
			return fmt.Errorf("node at index %d has an empty name", i)
		}
		if _, dup := index[n.Name]; dup {
			return fmt.Errorf("duplicate node name %q", n.Name)
		}
		index[n.Name] = i
		if len(n.Children) > 0 && len(n.DependsOn) > 0 {
			return fmt.Errorf("node %q sets both Children and DependsOn", n.Name)
		}
		if len(n.Children) > 0 && len(n.DependsOnEdges) > 0 {
			return fmt.Errorf("node %q sets both Children and DependsOnEdges", n.Name)
		}
		// A file-backed log destination requires a target path (fail-fast).
		if lg := n.Process.Log; lg != nil {
			if (lg.Stdout == domain.LogDestFile || lg.Stderr == domain.LogDestFile) && lg.FilePath == "" {
				return fmt.Errorf("node %q: log destination %q requires filePath", n.Name, domain.LogDestFile)
			}
		}
		if err := validateLogRotate(n); err != nil {
			return err
		}
	}

	// domain.Oneshot restrictions: a oneshot runs to completion, so it cannot combine
	// with Exec (exec replaces PID 1 and never returns), Scheduler (a scheduled
	// node is by definition not a one-shot), Health (no long-running process to
	// probe), or needParentReady (a oneshot is "ready" only when it exits 0).
	for i := range nodes {
		n := &nodes[i]
		if !n.Oneshot {
			continue
		}
		if n.Exec {
			return fmt.Errorf("oneshot node %q cannot combine domain.Oneshot with Exec", n.Name)
		}
		if n.Scheduler != nil {
			return fmt.Errorf("oneshot node %q cannot combine domain.Oneshot with Scheduler", n.Name)
		}
		if n.Health != nil {
			return fmt.Errorf("oneshot node %q cannot combine domain.Oneshot with Health", n.Name)
		}
		if n.NeedParentReady {
			return fmt.Errorf("oneshot node %q cannot set needParentReady", n.Name)
		}
	}

	// domain.Edge references must resolve, be non-self, and never point at an exec node.
	// These checks run over each node's canonical edges (from either DependsOn+
	// NeedParentReady or DependsOnEdges); canonicalEdges also rejects the
	// DependsOn+DependsOnEdges mix and unknown waitFor values.
	for i := range nodes {
		edges, err := canonicalEdges(nodes[i])
		if err != nil {
			return err
		}
		for _, dep := range edges {
			j, ok := index[dep.Name]
			if !ok {
				return fmt.Errorf("node %q depends on unknown node %q", nodes[i].Name, dep.Name)
			}
			if i == j {
				return fmt.Errorf("node %q depends on itself", nodes[i].Name)
			}
			if nodes[j].Exec {
				return fmt.Errorf("node %q depends on exec node %q", nodes[i].Name, dep.Name)
			}
		}
	}

	// Exec restrictions: at most one exec node. An exec node may have DependsOn,
	// but only on oneshot nodes (the "init DAG → exec main" pattern): a oneshot
	// dep exits 0 before the exec fires, so the exec becomes PID 1 only after
	// init completes. Deps are guaranteed to resolve (edge loop above).
	execCount := 0
	for i := range nodes {
		if !nodes[i].Exec {
			continue
		}
		execCount++
		edges, err := canonicalEdges(nodes[i])
		if err != nil {
			return err
		}
		for _, dep := range edges {
			j := index[dep.Name]
			if !nodes[j].Oneshot {
				return fmt.Errorf("exec node %q may only depend on oneshot nodes, but %q is not oneshot", nodes[i].Name, dep.Name)
			}
		}
	}
	if execCount > 1 {
		return fmt.Errorf("at most one exec node allowed, found %d", execCount)
	}

	// DFS cycle detection; on a back edge, name the cycle.
	const (
		visitNone = 0
		visitIn   = 1
		visitDone = 2
	)
	visit := make([]int, len(nodes))
	stack := make([]string, 0, len(nodes))
	var dfs func(i int) error
	dfs = func(i int) error {
		visit[i] = visitIn
		stack = append(stack, nodes[i].Name)
		edges, err := canonicalEdges(nodes[i])
		if err != nil {
			return err
		}
		for _, dep := range edges {
			j := index[dep.Name]
			switch visit[j] {
			case visitNone:
				if err := dfs(j); err != nil {
					return err
				}
			case visitIn:
				// Back edge: a cycle from nodes[j] through stack back to it.
				cycle := []string{nodes[j].Name}
				for k := len(stack) - 1; k >= 0 && stack[k] != nodes[j].Name; k-- {
					cycle = append(cycle, stack[k])
				}
				cycle = append(cycle, nodes[j].Name)
				return fmt.Errorf("dependency cycle detected: %v", cycle)
			}
		}
		stack = stack[:len(stack)-1]
		visit[i] = visitDone
		return nil
	}
	for i := range nodes {
		if visit[i] == visitNone {
			if err := dfs(i); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) Normalize(c domain.ProcessChain) (domain.ProcessChain, error) {
	var nodes []domain.ProcessNode
	if len(c.Nodes) > 0 {
		nodes = make([]domain.ProcessNode, len(c.Nodes))
		copy(nodes, c.Nodes)
	} else {
		var walk func(n domain.ProcessNode, parentName string) error
		walk = func(n domain.ProcessNode, parentName string) error {
			if len(n.Children) > 0 && len(n.DependsOn) > 0 {
				return fmt.Errorf("node %q sets both Children and DependsOn", n.Name)
			}
			if len(n.Children) > 0 && len(n.DependsOnEdges) > 0 {
				return fmt.Errorf("node %q sets both Children and DependsOnEdges", n.Name)
			}
			children := n.Children
			if parentName != "" {
				if len(n.DependsOnEdges) > 0 {
					w := domain.WaitStarted
					if n.NeedParentReady {
						w = domain.WaitReady
					}
					n.DependsOnEdges = append(n.DependsOnEdges, domain.Dependency{Name: parentName, WaitFor: w})
				} else {
					n.DependsOn = append(n.DependsOn, parentName)
				}
			}
			n.Children = nil // flat form carries edges only via DependsOn/DependsOnEdges
			nodes = append(nodes, n)
			for _, child := range children {
				if err := walk(child, n.Name); err != nil {
					return err
				}
			}
			return nil
		}
		for _, root := range c.Roots {
			if err := walk(root, ""); err != nil {
				return domain.ProcessChain{}, err
			}
		}
	}
	// Derive the canonical edges for every node from its dependency form.
	for i := range nodes {
		edges, err := canonicalEdges(nodes[i])
		if err != nil {
			return domain.ProcessChain{}, err
		}
		nodes[i].Edges = edges
	}
	// ExecDefault is a chain-level policy, not a per-node one: carry it
	// through normalization so the orchestrator can honour an explicit opt-out
	// of the implicit lone-node exec.
	return domain.ProcessChain{Nodes: nodes, ExecDefault: c.ExecDefault, Gate: c.Gate}, nil
}

func canonicalEdges(n domain.ProcessNode) ([]domain.Edge, error) {
	if len(n.DependsOn) > 0 && len(n.DependsOnEdges) > 0 {
		return nil, fmt.Errorf("node %q sets both dependsOn and dependsOnEdges", n.Name)
	}
	if len(n.DependsOnEdges) > 0 {
		edges := make([]domain.Edge, 0, len(n.DependsOnEdges))
		for _, d := range n.DependsOnEdges {
			w := d.WaitFor
			if w == "" {
				w = domain.WaitStarted
			}
			if !isValidWaitMode(w) {
				return nil, fmt.Errorf("node %q: edge %q has unknown waitFor %q", n.Name, d.Name, d.WaitFor)
			}
			edges = append(edges, domain.Edge{Name: d.Name, WaitFor: w})
		}
		return edges, nil
	}
	edges := make([]domain.Edge, 0, len(n.DependsOn))
	for _, name := range n.DependsOn {
		w := domain.WaitStarted
		if n.NeedParentReady {
			w = domain.WaitReady
		}
		edges = append(edges, domain.Edge{Name: name, WaitFor: w})
	}
	return edges, nil
}

func isValidWaitMode(w domain.WaitMode) bool {
	switch w {
	case domain.WaitStarted, domain.WaitReady, domain.WaitExit:
		return true
	}
	return false
}

func validateLogRotate(n *domain.ProcessNode) error {
	cfg := n.LogRotate
	if cfg == nil {
		return nil
	}
	if n.Exec {
		return fmt.Errorf("node %q: logRotate cannot combine with Exec (ezx gives up supervision and cannot signal the app to reopen)", n.Name)
	}
	if n.Oneshot {
		return fmt.Errorf("node %q: logRotate cannot combine with domain.Oneshot (no long-running process to reopen)", n.Name)
	}
	if n.Scheduler != nil {
		return fmt.Errorf("node %q: logRotate cannot combine with Scheduler (each tick is a separate process)", n.Name)
	}
	if cfg.FilePath != "" && len(cfg.Files) > 0 {
		return fmt.Errorf("node %q: logRotate sets both filePath and files; use one or the other", n.Name)
	}
	if cfg.FilePath == "" && len(cfg.Files) == 0 {
		return fmt.Errorf("node %q: logRotate requires filePath or files", n.Name)
	}
	for i, f := range cfg.Files {
		if f.Include == "" {
			return fmt.Errorf("node %q: logRotate files[%d] has an empty include pattern", n.Name, i)
		}
	}
	switch reopenModeOrDefault(cfg) {
	case domain.ReopenSignal, domain.ReopenCopyTruncate:
	default:
		return fmt.Errorf("node %q: logRotate has unknown reopen %q (want %q or %q)", n.Name, cfg.Reopen, domain.ReopenSignal, domain.ReopenCopyTruncate)
	}
	switch onMissingPidOrDefault(cfg) {
	case domain.OnMissingPidSkip, domain.OnMissingPidFail:
	default:
		return fmt.Errorf("node %q: logRotate has unknown onMissingPid %q (want %q or %q)", n.Name, cfg.OnMissingPid, domain.OnMissingPidSkip, domain.OnMissingPidFail)
	}
	if cfg.Interval < 0 {
		return fmt.Errorf("node %q: logRotate interval must not be negative", n.Name)
	}
	if reopenModeOrDefault(cfg) == domain.ReopenSignal && cfg.Signal == "" {
		// A group signal is optional only when every file carries its own;
		// the single-file shorthand has no per-file slot, so it must set it.
		if len(cfg.Files) == 0 {
			return fmt.Errorf("node %q: logRotate reopen %q requires a signal", n.Name, domain.ReopenSignal)
		}
		for i, f := range cfg.Files {
			if f.Signal == "" {
				return fmt.Errorf("node %q: logRotate reopen %q requires a signal (group value or files[%d].signal)", n.Name, domain.ReopenSignal, i)
			}
		}
	}
	if o := cfg.Oversized; o != nil {
		if o.MaxBytes <= 0 {
			return fmt.Errorf("node %q: logRotate oversized.maxBytes must be positive", n.Name)
		}
		if o.KeepTailBytes <= 0 {
			return fmt.Errorf("node %q: logRotate oversized.keepTailBytes must be positive", n.Name)
		}
		if o.KeepTailBytes >= o.MaxBytes {
			return fmt.Errorf("node %q: logRotate oversized.keepTailBytes (%d) must be less than oversized.maxBytes (%d)", n.Name, o.KeepTailBytes, o.MaxBytes)
		}
	}
	return nil
}

func reopenModeOrDefault(cfg *domain.LogRotateConfig) domain.ReopenMode {
	if cfg.Reopen == "" {
		return domain.ReopenSignal
	}
	return cfg.Reopen
}
func onMissingPidOrDefault(cfg *domain.LogRotateConfig) domain.OnMissingPidMode {
	if cfg.OnMissingPid == "" {
		return domain.OnMissingPidSkip
	}
	return cfg.OnMissingPid
}
