package chain

import (
	"reflect"
	"strings"
	"testing"

	"github.com/supanadit/ezx/domain"
)

func newTestService() *Service { return NewService() }

func TestValidateChain(t *testing.T) {
	tests := []struct {
		name    string
		chain   domain.ProcessChain
		wantErr string
	}{
		{
			name:  "empty chain is valid",
			chain: domain.ProcessChain{},
		},
		{
			name: "single node no deps",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
			}},
		},
		{
			name: "linear chain",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOn: []string{"a"}},
			}},
		},
		{
			name: "fan-in and shared deps",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOn: []string{"a"}},
				{Name: "c", DependsOn: []string{"a", "b"}},
				{Name: "d", DependsOn: []string{"a", "b"}},
			}},
		},
		{
			name:    "empty name",
			chain:   domain.ProcessChain{Nodes: []domain.ProcessNode{{Name: ""}}},
			wantErr: "empty name",
		},
		{
			name: "duplicate names",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"}, {Name: "a"},
			}},
			wantErr: `duplicate node name "a"`,
		},
		{
			name: "unknown dependency",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOn: []string{"nope"}},
			}},
			wantErr: `node "b" depends on unknown node "nope"`,
		},
		{
			name: "self dependency",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", DependsOn: []string{"a"}},
			}},
			wantErr: `node "a" depends on itself`,
		},
		{
			name: "direct cycle",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", DependsOn: []string{"b"}},
				{Name: "b", DependsOn: []string{"a"}},
			}},
			wantErr: "cycle",
		},
		{
			name: "three-node cycle",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", DependsOn: []string{"c"}},
				{Name: "b", DependsOn: []string{"a"}},
				{Name: "c", DependsOn: []string{"b"}},
			}},
			wantErr: "cycle",
		},
		{
			name: "two exec nodes rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Exec: true},
				{Name: "b", Exec: true},
			}},
			wantErr: "at most one exec node",
		},
		{
			name: "exec node with non-oneshot DependsOn rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", Exec: true, DependsOn: []string{"a"}},
			}},
			wantErr: `exec node "b" may only depend on oneshot nodes, but "a" is not oneshot`,
		},
		{
			name: "exec node with oneshot DependsOn allowed",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "init", Oneshot: true},
				{Name: "app", Exec: true, DependsOn: []string{"init"}},
			}},
		},
		{
			name: "oneshot + exec rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Oneshot: true, Exec: true},
			}},
			wantErr: `oneshot node "a" cannot combine domain.Oneshot with Exec`,
		},
		{
			name: "oneshot + scheduler rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Oneshot: true, Scheduler: &domain.SchedulerConfig{}},
			}},
			wantErr: `oneshot node "a" cannot combine domain.Oneshot with Scheduler`,
		},
		{
			name: "oneshot + health rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Oneshot: true, Health: &domain.HealthConfig{}},
			}},
			wantErr: `oneshot node "a" cannot combine domain.Oneshot with Health`,
		},
		{
			name: "oneshot + needParentReady rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Oneshot: true, NeedParentReady: true},
			}},
			wantErr: `oneshot node "a" cannot set needParentReady`,
		},
		{
			name: "oneshot with restart allowed",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Oneshot: true, Restart: &domain.RestartPolicy{Mode: domain.RestartOnFailure, MaxRetries: 2}},
			}},
		},
		{
			name: "node depending on exec rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Exec: true},
				{Name: "b", DependsOn: []string{"a"}},
			}},
			wantErr: `node "b" depends on exec node "a"`,
		},
		{
			name: "children + dependsOn mix rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", DependsOn: []string{"b"}, Children: []domain.ProcessNode{{Name: "c"}}},
				{Name: "b"},
			}},
			wantErr: "sets both Children and DependsOn",
		},
		{
			name: "file log dest without filePath rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Process: domain.Process{Log: &domain.LogConfig{Stdout: domain.LogDestFile}}},
			}},
			wantErr: `node "a": log destination "file" requires filePath`,
		},
		{
			name: "file log dest on stderr without filePath rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Process: domain.Process{Log: &domain.LogConfig{Stderr: domain.LogDestFile}}},
			}},
			wantErr: `node "a": log destination "file" requires filePath`,
		},
		{
			name: "file log dest with filePath valid",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Process: domain.Process{Log: &domain.LogConfig{
					Stdout:   domain.LogDestFile,
					FilePath: "/var/log/app.log",
				}}},
			}},
		},
		{
			name: "non-file log dest ignores empty filePath",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", Process: domain.Process{Log: &domain.LogConfig{Stdout: domain.LogDestStdout}}},
			}},
		},
		{
			name: "dependsOn + dependsOnEdges mix rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOn: []string{"a"}, DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitReady}}},
			}},
			wantErr: "sets both dependsOn and dependsOnEdges",
		},
		{
			name: "unknown waitFor rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: "redy"}}},
			}},
			wantErr: `node "b": edge "a" has unknown waitFor "redy"`,
		},
		{
			name: "dependsOnEdges valid with mixed modes",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitReady}}},
				{Name: "c", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitStarted}, {Name: "b", WaitFor: domain.WaitExit}}},
			}},
		},
		{
			name: "exit edge on oneshot dep valid",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "init", Oneshot: true},
				{Name: "app", DependsOnEdges: []domain.Dependency{{Name: "init", WaitFor: domain.WaitExit}}},
			}},
		},
		{
			name: "unknown dependency via dependsOnEdges rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a"},
				{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "nope", WaitFor: domain.WaitStarted}}},
			}},
			wantErr: `node "b" depends on unknown node "nope"`,
		},
		{
			name: "children + dependsOnEdges mix rejected",
			chain: domain.ProcessChain{Nodes: []domain.ProcessNode{
				{Name: "a", DependsOnEdges: []domain.Dependency{{Name: "b", WaitFor: domain.WaitReady}}, Children: []domain.ProcessNode{{Name: "c"}}},
				{Name: "b"},
			}},
			wantErr: "sets both Children and DependsOnEdges",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newTestService().Validate(tt.chain)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("newTestService().Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("newTestService().Validate() = nil, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("newTestService().Validate() error = %q, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateChainCycleNamesCycle(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a", DependsOn: []string{"c"}},
		{Name: "b", DependsOn: []string{"a"}},
		{Name: "c", DependsOn: []string{"b"}},
	}}
	err := newTestService().Validate(chain)
	if err == nil {
		t.Fatal("expected cycle error")
	}
	for _, n := range []string{"a", "b", "c"} {
		if !strings.Contains(err.Error(), n) {
			t.Fatalf("cycle error %q does not name node %q", err, n)
		}
	}
}

// TestValidateChainLogRotate covers the logRotate validation rules: shorthand
// vs pattern list exclusivity, reopen/signal requirements, unknown enums, the
// oversized escape hatch, and the node-type restrictions.
func TestValidateChainLogRotate(t *testing.T) {
	tests := []struct {
		name    string
		node    domain.ProcessNode
		wantErr string
	}{
		{
			name: "single file shorthand with signal",
			node: domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/var/log/a.log", Signal: "USR1"}},
		},
		{
			name: "files with per-file signals and no group signal",
			node: domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{
				Files: []domain.LogRotateFile{{Include: "/var/log/*.log", Signal: "USR1"}},
			}},
		},
		{
			name: "copytruncate needs no signal",
			node: domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{
				FilePath: "/var/log/a.log",
				Reopen:   domain.ReopenCopyTruncate,
			}},
		},
		{
			name: "oversized valid",
			node: domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{
				FilePath:  "/var/log/a.log",
				Signal:    "USR1",
				Oversized: &domain.OversizedConfig{MaxBytes: 100, KeepTailBytes: 10},
			}},
		},
		{
			name:    "both filePath and files",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Files: []domain.LogRotateFile{{Include: "/b.log"}}, Signal: "USR1"}},
			wantErr: "both filePath and files",
		},
		{
			name:    "neither filePath nor files",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{Signal: "USR1"}},
			wantErr: "requires filePath or files",
		},
		{
			name:    "empty include",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{Files: []domain.LogRotateFile{{MaxBytes: 1}}, Signal: "USR1"}},
			wantErr: "empty include",
		},
		{
			name:    "signal reopen without signal",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log"}},
			wantErr: "requires a signal",
		},
		{
			name:    "unknown reopen",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1", Reopen: "truncate"}},
			wantErr: "unknown reopen",
		},
		{
			name:    "unknown onMissingPid",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1", OnMissingPid: "explode"}},
			wantErr: "unknown onMissingPid",
		},
		{
			name:    "negative interval",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1", Interval: -1}},
			wantErr: "interval must not be negative",
		},
		{
			name:    "oversized keepTail >= maxBytes",
			node:    domain.ProcessNode{Name: "a", LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1", Oversized: &domain.OversizedConfig{MaxBytes: 10, KeepTailBytes: 10}}},
			wantErr: "must be less than",
		},
		{
			name:    "exec node rejected",
			node:    domain.ProcessNode{Name: "a", Exec: true, LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1"}},
			wantErr: "cannot combine with Exec",
		},
		{
			name:    "oneshot node rejected",
			node:    domain.ProcessNode{Name: "a", Oneshot: true, LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1"}},
			wantErr: "cannot combine with domain.Oneshot",
		},
		{
			name:    "scheduler node rejected",
			node:    domain.ProcessNode{Name: "a", Scheduler: &domain.SchedulerConfig{Schedule: domain.CronSchedule{Expression: "* * * * *"}}, LogRotate: &domain.LogRotateConfig{FilePath: "/a.log", Signal: "USR1"}},
			wantErr: "cannot combine with Scheduler",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newTestService().Validate(domain.ProcessChain{Nodes: []domain.ProcessNode{tc.node}})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestNormalizedTreeToFlat verifies that the legacy Roots/Children tree form
// desugars into the canonical flat Nodes/DependsOn form with correct edges.
func TestNormalizedTreeToFlat(t *testing.T) {
	chain := domain.ProcessChain{Roots: []domain.ProcessNode{
		{
			Name: "postgres",
			Children: []domain.ProcessNode{
				{Name: "pgbouncer", NeedParentReady: true, Children: []domain.ProcessNode{
					{Name: "pgpool", NeedParentReady: true},
				}},
				{Name: "etcd"},
			},
		},
	}}

	norm, err := newTestService().Normalize(chain)
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	if len(norm.Nodes) != 4 {
		t.Fatalf("Normalized() produced %d nodes, want 4", len(norm.Nodes))
	}

	// Declaration order: postgres, pgbouncer, pgpool, etcd.
	byName := map[string]domain.ProcessNode{}
	for _, n := range norm.Nodes {
		byName[n.Name] = n
	}
	if got := byName["postgres"].DependsOn; len(got) != 0 {
		t.Errorf("postgres DependsOn = %v, want empty", got)
	}
	if got := byName["pgbouncer"].DependsOn; !reflect.DeepEqual(got, []string{"postgres"}) {
		t.Errorf("pgbouncer DependsOn = %v, want [postgres]", got)
	}
	if !byName["pgbouncer"].NeedParentReady {
		t.Error("pgbouncer NeedParentReady lost after normalization")
	}
	if got := byName["pgpool"].DependsOn; !reflect.DeepEqual(got, []string{"pgbouncer"}) {
		t.Errorf("pgpool DependsOn = %v, want [pgbouncer]", got)
	}
	if !byName["pgpool"].NeedParentReady {
		t.Error("pgpool NeedParentReady lost after normalization")
	}
	if got := byName["etcd"].DependsOn; !reflect.DeepEqual(got, []string{"postgres"}) {
		t.Errorf("etcd DependsOn = %v, want [postgres]", got)
	}

	// Flat form must be a valid DAG.
	if err := newTestService().Validate(norm); err != nil {
		t.Fatalf("normalized chain fails validation: %v", err)
	}

	// Normalizing twice is idempotent.
	again, err := newTestService().Normalize(norm)
	if err != nil {
		t.Fatalf("second Normalized() error: %v", err)
	}
	if !reflect.DeepEqual(again, norm) {
		t.Error("Normalized() is not idempotent")
	}
}

// TestNormalizedFlatPassthrough verifies an already-flat Nodes chain is returned
// with its dependency fields unchanged, and gains the canonical derived edges
// (dependsOn+needParentReady → a `ready` edge).
func TestNormalizedFlatPassthrough(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}, NeedParentReady: true},
	}}
	norm, err := newTestService().Normalize(chain)
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	// domain.Dependency fields (and all other node fields) are preserved unchanged.
	if got := norm.Nodes[1].DependsOn; !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("DependsOn = %v, want [a]", got)
	}
	if !norm.Nodes[1].NeedParentReady {
		t.Error("NeedParentReady lost after normalization")
	}
	// The canonical edges are derived (ready, from needParentReady).
	if !reflect.DeepEqual(norm.Nodes[1].Edges, []domain.Edge{{Name: "a", WaitFor: domain.WaitReady}}) {
		t.Errorf("Edges = %v, want [a/ready]", norm.Nodes[1].Edges)
	}
	if len(norm.Nodes[0].Edges) != 0 {
		t.Errorf("a Edges = %v, want empty", norm.Nodes[0].Edges)
	}
	// The caller's chain is not mutated.
	if len(chain.Nodes[1].Edges) != 0 {
		t.Error("Normalized() mutated the input chain's Edges")
	}
}

// TestNormalizedEmpty verifies an empty chain normalizes to an empty chain.
func TestNormalizedEmpty(t *testing.T) {
	norm, err := newTestService().Normalize(domain.ProcessChain{})
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	if len(norm.Nodes) != 0 {
		t.Fatalf("Normalized() produced %d nodes, want 0", len(norm.Nodes))
	}
}

// TestNormalizedChildrenDependsOnMix verifies a node with both Children and
// DependsOn is rejected at desugar time.
func TestNormalizedChildrenDependsOnMix(t *testing.T) {
	chain := domain.ProcessChain{Roots: []domain.ProcessNode{
		{Name: "a", DependsOn: []string{"z"}, Children: []domain.ProcessNode{{Name: "c"}}},
	}}
	_, err := newTestService().Normalize(chain)
	if err == nil {
		t.Fatal("Normalized() = nil error, want rejection of Children+DependsOn mix")
	}
	if !strings.Contains(err.Error(), "both Children and DependsOn") {
		t.Fatalf("Normalized() error = %q, want mention of both Children and DependsOn", err)
	}
}

// TestNormalizedChildrenDependsOnEdgesMix verifies a node with both Children
// and DependsOnEdges is rejected at desugar time.
func TestNormalizedChildrenDependsOnEdgesMix(t *testing.T) {
	chain := domain.ProcessChain{Roots: []domain.ProcessNode{
		{Name: "a", DependsOnEdges: []domain.Dependency{{Name: "z", WaitFor: domain.WaitReady}}, Children: []domain.ProcessNode{{Name: "c"}}},
	}}
	_, err := newTestService().Normalize(chain)
	if err == nil {
		t.Fatal("Normalized() = nil error, want rejection of Children+DependsOnEdges mix")
	}
	if !strings.Contains(err.Error(), "both Children and DependsOnEdges") {
		t.Fatalf("Normalized() error = %q, want mention of both Children and DependsOnEdges", err)
	}
}

// TestNormalizedDependsOnEdgesPassthrough verifies the per-edge dependsOnEdges
// form derives canonical edges directly, preserving each waitFor.
func TestNormalizedDependsOnEdgesPassthrough(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitReady}}},
	}}
	norm, err := newTestService().Normalize(chain)
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	if !reflect.DeepEqual(norm.Nodes[1].Edges, []domain.Edge{{Name: "a", WaitFor: domain.WaitReady}}) {
		t.Errorf("Edges = %v, want [a/ready]", norm.Nodes[1].Edges)
	}
}

// TestNormalizedDependsOnEdgesDefaultStarted verifies an omitted waitFor on a
// dependsOnEdges entry defaults to started.
func TestNormalizedDependsOnEdgesDefaultStarted(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a"}}},
	}}
	norm, err := newTestService().Normalize(chain)
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	if !reflect.DeepEqual(norm.Nodes[1].Edges, []domain.Edge{{Name: "a", WaitFor: domain.WaitStarted}}) {
		t.Errorf("Edges = %v, want [a/started]", norm.Nodes[1].Edges)
	}
}

// TestNormalizedDependsOnEdgesUnknownWaitFor verifies an unknown waitFor is
// rejected, naming the node and edge.
func TestNormalizedDependsOnEdgesUnknownWaitFor(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: "redy"}}},
	}}
	_, err := newTestService().Normalize(chain)
	if err == nil {
		t.Fatal("Normalized() = nil error, want unknown waitFor rejection")
	}
	if !strings.Contains(err.Error(), `node "b"`) || !strings.Contains(err.Error(), `edge "a"`) {
		t.Fatalf("Normalized() error = %q, want it to name node b and edge a", err)
	}
}

// TestNormalizedDependsOnAndEdgesMixRejected verifies DependsOn and
// DependsOnEdges are mutually exclusive at normalize time.
func TestNormalizedDependsOnAndEdgesMixRejected(t *testing.T) {
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}, DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitReady}}},
	}}
	_, err := newTestService().Normalize(chain)
	if err == nil {
		t.Fatal("Normalized() = nil error, want DependsOn+DependsOnEdges mix rejection")
	}
	if !strings.Contains(err.Error(), "both dependsOn and dependsOnEdges") {
		t.Fatalf("Normalized() error = %q, want mention of both dependsOn and dependsOnEdges", err)
	}
}

// TestNormalizedTreeWithDependsOnEdges verifies the tree desugar appends the
// parent edge to a child's dependsOnEdges (preserving per-edge wait modes) when
// the child already uses the per-edge form.
func TestNormalizedTreeWithDependsOnEdges(t *testing.T) {
	chain := domain.ProcessChain{Roots: []domain.ProcessNode{
		{Name: "a", Children: []domain.ProcessNode{
			{Name: "b", NeedParentReady: true, DependsOnEdges: []domain.Dependency{{Name: "x", WaitFor: domain.WaitReady}}},
		}},
		{Name: "x"},
	}}
	norm, err := newTestService().Normalize(chain)
	if err != nil {
		t.Fatalf("Normalized() error: %v", err)
	}
	if err := newTestService().Validate(norm); err != nil {
		t.Fatalf("normalized chain fails validation: %v", err)
	}
	byName := map[string]domain.ProcessNode{}
	for _, n := range norm.Nodes {
		byName[n.Name] = n
	}
	want := []domain.Edge{{Name: "x", WaitFor: domain.WaitReady}, {Name: "a", WaitFor: domain.WaitReady}}
	if got := byName["b"].Edges; !reflect.DeepEqual(got, want) {
		t.Errorf("b Edges = %v, want %v", got, want)
	}
}
