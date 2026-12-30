package workers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/cron"
	"github.com/supanadit/ezx/pkg/exit"
	"github.com/supanadit/ezx/pkg/logging"
	"github.com/supanadit/ezx/pkg/logrotate"
)

// fakeProc implements NodeProcess for testing. It records start
// order and exit codes, and never actually spawns a spawn.
type fakeProc struct {
	name     string
	mu       sync.Mutex
	started  []string
	start    bool
	exitCode int
	delay    time.Duration
	startC   chan string
	done     chan struct{}
	killed   bool
}

func newFakeProc(name string, exitCode int, startC chan string) *fakeProc {
	return &fakeProc{name: name, exitCode: exitCode, startC: startC, done: make(chan struct{})}
}

func (f *fakeProc) Start(_ context.Context, _ []string, _ domain.LogConfig) error {
	f.mu.Lock()
	if f.start {
		f.mu.Unlock()
		return nil
	}
	f.start = true
	f.mu.Unlock()
	if f.startC != nil {
		f.startC <- f.name
	}
	f.mu.Lock()
	f.started = append(f.started, f.name)
	f.mu.Unlock()
	go func() {
		if f.delay > 0 {
			time.Sleep(f.delay)
		}
		close(f.done)
	}()
	return nil
}

func (f *fakeProc) Wait() (int, error)     { <-f.done; return f.exitCode, nil }
func (f *fakeProc) Signal(os.Signal) error { return nil }
func (f *fakeProc) Kill() error {
	f.mu.Lock()
	f.killed = true
	f.mu.Unlock()
	return nil
}
func (f *fakeProc) PID() int              { return 1 }
func (f *fakeProc) Done() <-chan struct{} { return f.done }
func (f *fakeProc) Output() (string, string) {
	return "", ""
}

// fakeLogger implements logging.Logger.
type fakeLogger struct{}

func (f *fakeLogger) Debug(string, ...any)       {}
func (f *fakeLogger) Info(string, ...any)        {}
func (f *fakeLogger) Warn(string, ...any)        {}
func (f *fakeLogger) Error(string, ...any)       {}
func (f *fakeLogger) Enabled(logging.Level) bool { return false }

// recordingLogger captures formatted log lines so tests can assert on them.
type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (r *recordingLogger) log(level, msg string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, level+":"+fmt.Sprintf(msg, args...))
}

func (r *recordingLogger) Debug(m string, a ...any)   { r.log("DEBUG", m, a...) }
func (r *recordingLogger) Info(m string, a ...any)    { r.log("INFO", m, a...) }
func (r *recordingLogger) Warn(m string, a ...any)    { r.log("WARN", m, a...) }
func (r *recordingLogger) Error(m string, a ...any)   { r.log("ERROR", m, a...) }
func (r *recordingLogger) Enabled(logging.Level) bool { return true }

// contains reports whether any recorded line contains substr.
func (r *recordingLogger) contains(substr string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.lines {
		if strings.Contains(l, substr) {
			return true
		}
	}
	return false
}

// newTestService wires fakes into a Service.
func newTestService(procs map[string]*fakeProc) *Service {
	return NewService(
		func(node domain.ProcessNode) NodeProcess {
			return procs[node.Name]
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)
}

// fakeExec records Exec calls instead of replacing the test spawn. A real
// syscall.Exec would terminate the test binary, so the exec path is only
// observable through this port.
type fakeExec struct {
	mu     sync.Mutex
	called int
	last   domain.Process
}

func (f *fakeExec) Exec(p domain.Process, _ []string) error {
	f.mu.Lock()
	f.called++
	f.last = p
	f.mu.Unlock()
	return nil
}

func (f *fakeExec) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.called
}

// newTestServiceWithExec wires a fake exec port alongside the real provisioning
// and arg-building adapters, so exec-mode decisions can be asserted without
// replacing the test spawn.
func newTestServiceWithExec(procs map[string]*fakeProc) (*Service, *fakeExec) {
	ex := &fakeExec{}
	d := testDeps()
	d.Exec = ex
	return NewService(
		func(node domain.ProcessNode) NodeProcess {
			return procs[node.Name]
		},
		&fakeLogger{},
		nil,
		d,
	), ex
}

var _ ProcessExecer = (*fakeExec)(nil)

// testDeps supplies the supervisor's driven-side ports with test doubles. The
// worker must never import a concrete module or the repository layer, so the
// chain normalizer and the OS capabilities are local fakes here; their real
// implementations are covered by chain's and posix's own tests.
func testDeps() Deps {
	p := fakePlatform{}
	return Deps{Files: p, Args: p, Exec: p, Probes: p, Signals: p, Cron: p, Chain: fakeChain{}}
}

// fakeChain mirrors chain.Service's canonical form (tree desugar + edge
// derivation) so the supervisor tests can keep using the declarative shapes.
type fakeChain struct{}

func (fakeChain) Validate(domain.ProcessChain) error { return nil }

func (fakeChain) Normalize(c domain.ProcessChain) (domain.ProcessChain, error) {
	var nodes []domain.ProcessNode
	if len(c.Nodes) > 0 {
		nodes = append(nodes, c.Nodes...)
	} else {
		var walk func(n domain.ProcessNode, parent string) error
		walk = func(n domain.ProcessNode, parent string) error {
			if len(n.Children) > 0 && len(n.DependsOn) > 0 {
				return fmt.Errorf("node %q sets both Children and DependsOn", n.Name)
			}
			if len(n.Children) > 0 && len(n.DependsOnEdges) > 0 {
				return fmt.Errorf("node %q sets both Children and DependsOnEdges", n.Name)
			}
			children := n.Children
			if parent != "" {
				if len(n.DependsOnEdges) > 0 {
					w := domain.WaitStarted
					if n.NeedParentReady {
						w = domain.WaitReady
					}
					n.DependsOnEdges = append(n.DependsOnEdges, domain.Dependency{Name: parent, WaitFor: w})
				} else {
					n.DependsOn = append(n.DependsOn, parent)
				}
			}
			n.Children = nil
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
	for i := range nodes {
		edges, err := fakeEdges(nodes[i])
		if err != nil {
			return domain.ProcessChain{}, err
		}
		nodes[i].Edges = edges
	}
	return domain.ProcessChain{Nodes: nodes, ExecDefault: c.ExecDefault, Gate: c.Gate}, nil
}

func fakeEdges(n domain.ProcessNode) ([]domain.Edge, error) {
	if len(n.DependsOnEdges) > 0 {
		edges := make([]domain.Edge, 0, len(n.DependsOnEdges))
		for _, d := range n.DependsOnEdges {
			w := d.WaitFor
			if w == "" {
				w = domain.WaitStarted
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

// fakePlatform stands in for the OS adapter's driven-side ports.
type fakePlatform struct{}

func (fakePlatform) Provision([]domain.FileProvision) error { return nil }

func (fakePlatform) Build(domain.Process, []string) ([]string, error) { return nil, nil }

func (fakePlatform) Exec(domain.Process, []string) error { return nil }

func (fakePlatform) Check(ctx context.Context, p domain.Probe) (bool, error) {
	switch p.Type {
	case domain.ProbeTypeTCP:
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(p.TCP.Host, strconv.Itoa(p.TCP.Port)), time.Second)
		if err != nil {
			return false, nil
		}
		_ = conn.Close()
		return true, nil
	case domain.ProbeTypeExec:
		if len(p.Exec) == 0 {
			return false, nil
		}
		return exec.CommandContext(ctx, p.Exec[0], p.Exec[1:]...).Run() == nil, nil
	}
	return false, nil
}

func (fakePlatform) Resolve([]string) ([]os.Signal, error) { return nil, nil }

func (fakePlatform) StartForwarder(context.Context, int, []os.Signal) func() { return func() {} }

func (fakePlatform) Parse(expr string) (func(time.Time) time.Time, error) {
	c, err := cron.ParseCron(expr)
	if err != nil {
		return nil, err
	}
	return c.Next, nil
}

var _ logging.Logger = (*fakeLogger)(nil)
var _ logging.Logger = (*recordingLogger)(nil)
var _ NodeProcess = (*fakeProc)(nil)

// TestRunOptionalChildNonFatal verifies that an Optional child that exits
// non-zero does NOT cancel the parent tree and does not surface an error from
// chain.Run. The parent keeps running to completion; the child's failure is
// swallowed (logged only).
func TestRunOptionalChildNonFatal(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("sidecar", 1, startC)
	parent.delay = 200 * time.Millisecond
	child.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "sidecar": child}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "parent",
				Children: []domain.ProcessNode{
					{Name: "sidecar", Optional: true},
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The optional child exits non-zero but Run must NOT propagate an error.
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run returned error for non-fatal optional child: %v", err)
	}
}

// TestRunNonOptionalChildFatal verifies the existing behavior is preserved: a
// child that is NOT Optional and exits non-zero still cancels the tree and
// surfaces an error from chain.Run.
func TestRunNonOptionalChildFatal(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("child", 5, startC)
	parent.delay = 500 * time.Millisecond
	child.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "child": child}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "parent",
				Children: []domain.ProcessNode{
					{Name: "child"},
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err == nil {
		t.Fatal("Run returned nil, want *exit.Error from non-optional child")
	}
}

// TestRunOptionalChildAfterNeedReady verifies an Optional needParentReady child
// that exits non-zero does not cancel the parent, mirroring the sidecar
// topology (postgres + optional pgbouncer/sshd).
func TestRunOptionalChildAfterNeedReady(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("sidecar", 3, startC)
	parent.delay = 300 * time.Millisecond
	child.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "sidecar": child}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "parent",
				Children: []domain.ProcessNode{
					{Name: "sidecar", NeedParentReady: true, Optional: true},
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run returned error for non-fatal optional child: %v", err)
	}
}

func TestLifecycleCallbacks(t *testing.T) {
	startC := make(chan string, 10)
	var mu sync.Mutex
	onStart := 0
	onExit := []int{}
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 3, startC)}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "svc",
				Restart: &domain.RestartPolicy{
					Mode:       domain.RestartNever,
					MaxRetries: 1,
				},
				OnStart: func() {
					mu.Lock()
					onStart++
					mu.Unlock()
				},
				OnExit: func(code int) {
					mu.Lock()
					onExit = append(onExit, code)
					mu.Unlock()
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := svc.Run(ctx, chain)
	// The supervised process exits non-zero (3) with RestartNever, so Run must
	// propagate it as an ExitError (the container should exit with that code).
	var ee *exit.Error
	if !errors.As(err, &ee) {
		t.Fatalf("Run: %v, want *exit.Error", err)
	}
	if ee.Code != 3 {
		t.Fatalf("ExitError.Code = %d, want 3", ee.Code)
	}

	mu.Lock()
	defer mu.Unlock()
	if onStart != 1 {
		t.Fatalf("onStart fired %d times, want 1", onStart)
	}
	if len(onExit) != 1 || onExit[0] != 3 {
		t.Fatalf("onExit = %v, want [3]", onExit)
	}
}

func TestScheduledNodeCallbackTick(t *testing.T) {
	procs := map[string]*fakeProc{}
	svc := newTestService(procs)

	var mu sync.Mutex
	ticks := 0
	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name:    "job",
				Process: domain.Process{BinaryPath: "/bin/true"},
				Scheduler: &domain.SchedulerConfig{
					Schedule:    domain.CronSchedule{Expression: "0 0 1 1 *"},
					MinInterval: time.Nanosecond,
					Tick: func() {
						mu.Lock()
						ticks++
						mu.Unlock()
					},
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()
	waitScheduled(t, svc, "job")

	if !svc.Trigger("job") {
		t.Fatal("Trigger(job) returned false")
	}
	// A callback tick must not spawn a process; wait for it to run.
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := ticks
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	mu.Lock()
	if ticks == 0 {
		t.Fatal("callback tick never ran")
	}
	mu.Unlock()

	cancel()
	<-runDone
}

func TestScheduledNodeAutonomousCronTickFires(t *testing.T) {
	procs := map[string]*fakeProc{}
	svc := newTestService(procs)

	// Drive the scheduler with a fake clock: now() returns a mutable time,
	// and sleep(d) advances the clock by d and fires immediately. This lets
	// the autonomous cron tick fire on the next minute boundary without
	// waiting up to 60s on the real wall clock.
	base := time.Date(2026, 8, 29, 14, 5, 30, 0, time.UTC)
	clock := base
	svc.SetClock(
		func() time.Time { return clock },
		func(d time.Duration) <-chan time.Time {
			clock = clock.Add(d)
			ch := make(chan time.Time, 1)
			ch <- clock
			return ch
		},
	)

	var mu sync.Mutex
	ticks := 0
	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name:    "job",
				Process: domain.Process{BinaryPath: "/bin/true"},
				Scheduler: &domain.SchedulerConfig{
					Schedule:    domain.CronSchedule{Expression: "* * * * *"},
					MinInterval: time.Nanosecond,
					Tick: func() {
						mu.Lock()
						ticks++
						mu.Unlock()
					},
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()
	waitScheduled(t, svc, "job")

	// The autonomous cron tick fires on the next minute boundary. With the
	// fake clock, the scheduler's sleep advances the clock to 14:06:00 and
	// fires immediately, so the tick should fire within a short real-time
	// window (no 60s wall-clock wait).
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := ticks
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("autonomous cron tick never fired")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	<-runDone
}

func TestRunStartsNeedReadyChildAfterParent(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("child", 0, startC)
	// The parent must stay "running" (not exit immediately) so the supervised
	// child can start before the parent's supervision ends and drains it.
	parent.delay = 500 * time.Millisecond
	child.delay = 500 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "child": child}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{Name: "parent", Children: []domain.ProcessNode{{Name: "child", NeedParentReady: true}}},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var order []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			order = append(order, n)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for starts")
		}
	}
	if len(order) != 2 || order[0] != "parent" || order[1] != "child" {
		t.Fatalf("start order = %v, want [parent child]", order)
	}
}

// TestRunNeedReadyChildrenConcurrent verifies that multiple needParentReady
// children supervise concurrently with each other and with the parent — the
// single-chain sidecar topology (postgres + pgbouncer + sshd + backups).
func TestRunNeedReadyChildrenConcurrent(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	a := newFakeProc("sidecar-a", 0, startC)
	b := newFakeProc("sidecar-b", 0, startC)
	parent.delay = 400 * time.Millisecond
	a.delay = 400 * time.Millisecond
	b.delay = 400 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "sidecar-a": a, "sidecar-b": b}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "parent",
				Children: []domain.ProcessNode{
					{Name: "sidecar-a", NeedParentReady: true},
					{Name: "sidecar-b", NeedParentReady: true},
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// All three must have started before the parent supervision ends.
	// Sequential children would only start one long-running child.
	got := map[string]bool{}
	for i := 0; i < 3; i++ {
		select {
		case n := <-startC:
			got[n] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for starts, got %v", got)
		}
	}
	for _, n := range []string{"parent", "sidecar-a", "sidecar-b"} {
		if !got[n] {
			t.Errorf("process %q never started", n)
		}
	}
}

func TestRunRestartsOnFailure(t *testing.T) {
	// The orchestrator builds a fresh handle per restart, so track how many
	// handles it requests (initial + each restart) via the factory.
	var mu sync.Mutex
	handles := 0
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess {
			mu.Lock()
			handles++
			mu.Unlock()
			return newFakeProc(node.Name, 1, nil)
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{Name: "svc", Restart: &domain.RestartPolicy{Mode: domain.RestartOnFailure, MaxRetries: 1, Backoff: time.Millisecond}},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = svc.Run(ctx, chain)

	mu.Lock()
	defer mu.Unlock()
	if handles < 2 {
		t.Fatalf("handles requested %d times, want at least 2 (initial + 1 restart)", handles)
	}
}

func TestExecNodeRejectsActiveSiblings(t *testing.T) {
	// The orchestrator is sequential, so a prior root's supervise has returned
	// (active=0) by the time an exec root runs. The guard is defensive: it must
	// reject when any process is still being supervised. Simulate that state
	// directly and assert the runNode path errors before exec'ing.
	procs := map[string]*fakeProc{}
	svc := newTestService(procs)
	svc.beginActive() // pretend a sibling is still being supervised

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := svc.Run(ctx, domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "postgres",
				Exec: true,
				Process: domain.Process{
					BinaryPath: "/bin/true",
				},
			},
		},
	})
	if err == nil {
		t.Fatal("expected error for exec node with active sibling, got nil")
	}
}

func TestExecAndHealthConflict(t *testing.T) {
	procs := map[string]*fakeProc{}
	svc := newTestService(procs)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := svc.Run(ctx, domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name:   "postgres",
				Exec:   true,
				Health: &domain.HealthConfig{},
				Process: domain.Process{
					BinaryPath: "/bin/true",
				},
			},
		},
	})
	if err == nil {
		t.Fatal("expected error for node with both Exec and Health, got nil")
	}
}

func TestLoneLeafRootDefaultsToExecSupervisesOnHealth(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	svc := newTestService(procs)

	// A lone leaf root with Health set must NOT exec — it stays supervised, so
	// the handle is started. (Exec would replace the test process; testing the
	// actual exec is done via the exec integration test.)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := svc.Run(ctx, domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{Name: "svc", Health: &domain.HealthConfig{}},
		},
	})
	if err != nil {
		t.Fatalf("health lone leaf should be supervised, got error: %v", err)
	}
	procs["svc"].mu.Lock()
	started := len(procs["svc"].started)
	procs["svc"].mu.Unlock()
	if started < 1 {
		t.Fatalf("health lone leaf started %d times, want >=1 (supervised, not exec'd)", started)
	}
}

// TestLoneLeafSupervisedByDefault verifies the SAFE DEFAULT: a lone leaf node
// with no exec opt-in is supervised (not exec'd), so ezx stays PID 1 and keeps
// its init duties (zombie reaping, signal forwarding, health). This guards the
// regression where a lone node was silently exec'd and its `user:`/readiness
// declarations were discarded.
func TestLoneLeafSupervisedByDefault(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	svc := newTestService(procs)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := svc.Run(ctx, domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{Name: "svc", Process: domain.Process{BinaryPath: "/bin/true"}},
		},
	})
	if err != nil {
		t.Fatalf("lone leaf should be supervised by default, got error: %v", err)
	}
	procs["svc"].mu.Lock()
	started := len(procs["svc"].started)
	procs["svc"].mu.Unlock()
	if started < 1 {
		t.Fatalf("lone leaf started %d times, want >=1 (supervised, not exec'd)", started)
	}
}

// TestLoneLeafExecDefaultOptIn verifies the explicit escape hatch: a chain that
// really wants the app as PID 1 sets execDefault: true, and a node with no
// supervision features is then exec'd (the test Exec fake records the call
// instead of replacing the test process).
func TestLoneLeafExecDefaultOptIn(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	svc, ex := newTestServiceWithExec(procs)

	yes := true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = svc.Run(ctx, domain.ProcessChain{
		ExecDefault: &yes,
		Roots: []domain.ProcessNode{
			{Name: "svc", Process: domain.Process{BinaryPath: "/bin/true"}},
		},
	})
	// The fake Exec records the call instead of replacing the test spawn.
	if ex.count() == 0 {
		t.Fatalf("execDefault:true lone leaf should have been exec'd")
	}
}

// TestLoneLeafSupervisionRequestBeatsExecDefault guards the second half of the
// fix: even with execDefault: true, a node that declares a supervision feature
// must not be implicitly exec'd, because the feature would be silently
// discarded (this is the exact shape that broke a readiness-probing container).
func TestLoneLeafSupervisionRequestBeatsExecDefault(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	svc, ex := newTestServiceWithExec(procs)

	yes := true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := svc.Run(ctx, domain.ProcessChain{
		ExecDefault: &yes,
		Roots: []domain.ProcessNode{
			{
				Name:    "svc",
				Process: domain.Process{BinaryPath: "/bin/true"},
				// A readiness probe means "supervise and probe me".
				Readiness: &domain.Probe{Type: domain.ProbeTypeTCP, TCP: domain.TCPProbe{Host: "127.0.0.1", Port: 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("node with readiness must be supervised, got error: %v", err)
	}
	if ex.count() != 0 {
		t.Fatalf("node declaring readiness must not be exec'd")
	}
	procs["svc"].mu.Lock()
	started := len(procs["svc"].started)
	procs["svc"].mu.Unlock()
	if started < 1 {
		t.Fatalf("node declaring readiness started %d times, want >=1 (supervised)", started)
	}
}

// TestRequestsSupervision locks the supervision-intent predicate.
func TestRequestsSupervision(t *testing.T) {
	cases := []struct {
		name string
		node domain.ProcessNode
		want bool
	}{
		{"bare node", domain.ProcessNode{}, false},
		{"restart", domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: "always"}}, true},
		{"readiness", domain.ProcessNode{Readiness: &domain.Probe{}}, true},
		{"forward signals", domain.ProcessNode{ForwardSignals: []string{"SIGTERM"}}, true},
		{"oneshot", domain.ProcessNode{Oneshot: true}, true},
		{"log rotate", domain.ProcessNode{LogRotate: &domain.LogRotateConfig{}}, true},
	}
	for _, tc := range cases {
		if got := requestsSupervision(tc.node); got != tc.want {
			t.Errorf("%s: requestsSupervision = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestExplicitlyYesExecDefault locks the opt-in semantics: only an explicit
// true enables the implicit exec; unset (nil) and false keep the safe default.
func TestExplicitlyYesExecDefault(t *testing.T) {
	no := false
	yes := true
	cases := []struct {
		name string
		in   *bool
		want bool
	}{
		{"unset keeps safe default", nil, false},
		{"false keeps safe default", &no, false},
		{"true enables implicit exec", &yes, true},
	}
	for _, tc := range cases {
		if got := explicitlyYesExecDefault(tc.in); got != tc.want {
			t.Errorf("%s: explicitlyYesExecDefault = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// waitScheduled polls until the named scheduled node's trigger is registered.
func waitScheduled(t *testing.T, svc *Service, name string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if svc.Scheduled(name) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("scheduled node %q never registered", name)
}

func TestScheduledNodeManualTriggerFiresTick(t *testing.T) {
	startC := make(chan string, 10)
	procs := map[string]*fakeProc{"job": newFakeProc("job", 0, startC)}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "job",
				Process: domain.Process{
					BinaryPath: "/bin/true",
				},
				Scheduler: &domain.SchedulerConfig{
					// A yearly cron that never naturally matches during the test.
					Schedule:    domain.CronSchedule{Expression: "0 0 1 1 *"},
					MinInterval: time.Nanosecond,
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()

	waitScheduled(t, svc, "job")

	if !svc.Trigger("job") {
		t.Fatal("Trigger(job) returned false, want true (registered and idle)")
	}

	select {
	case n := <-startC:
		if n != "job" {
			t.Fatalf("started %q, want %q", n, "job")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for manual-trigger tick to start")
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestScheduledNodeUnknownTriggerAndGateSkip(t *testing.T) {
	startC := make(chan string, 10)
	procs := map[string]*fakeProc{"job": newFakeProc("job", 0, startC)}
	svc := newTestService(procs)

	if svc.Trigger("missing") {
		t.Fatal("Trigger(missing) returned true, want false")
	}
	if svc.Scheduled("missing") {
		t.Fatal("Scheduled(missing) returned true, want false")
	}

	// A gate that always fails must skip every tick.
	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{
			{
				Name: "job",
				Process: domain.Process{
					BinaryPath: "/bin/true",
				},
				Scheduler: &domain.SchedulerConfig{
					Schedule:    domain.CronSchedule{Expression: "0 0 1 1 *"},
					MinInterval: time.Nanosecond,
					Gate: &domain.Probe{
						Type: domain.ProbeTypeExec,
						Exec: []string{"/bin/false"},
					},
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()
	waitScheduled(t, svc, "job")

	svc.Trigger("job")
	time.Sleep(50 * time.Millisecond) // give the gate a chance to reject
	select {
	case n := <-startC:
		t.Fatalf("gate should have skipped tick, but %q started", n)
	default:
	}

	cancel()
	<-runDone
}

// TestRunNonZeroExitPropagates verifies that a node with no restart policy
// whose process exits non-zero makes chain.Run return an error that
// errors.As-matches *exit.Error with the right code.
func TestRunNonZeroExitPropagates(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 7, nil)}
	svc := newTestService(procs)

	// A non-nil Restart policy keeps the lone leaf root supervised instead of
	// exec'ing; RestartNever means the process is not restarted on exit.
	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{{
			Name:    "svc",
			Restart: &domain.RestartPolicy{Mode: domain.RestartNever},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := svc.Run(ctx, chain)
	if err == nil {
		t.Fatal("Run returned nil, want *exit.Error")
	}
	var ee *exit.Error
	if !errors.As(err, &ee) {
		t.Fatalf("Run error %v does not match *exit.Error", err)
	}
	if ee.Code != 7 {
		t.Fatalf("ExitError.Code = %d, want 7", ee.Code)
	}
}

// TestRunZeroExitNoError verifies that a process exiting 0 returns nil from
// Run (no ExitError).
func TestRunZeroExitNoError(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	svc := newTestService(procs)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, domain.ProcessChain{
		Roots: []domain.ProcessNode{{
			Name:    "svc",
			Restart: &domain.RestartPolicy{Mode: domain.RestartNever},
		}},
	}); err != nil {
		t.Fatalf("Run returned error for exit-0 process: %v", err)
	}
}

// TestRunReadinessFuncBecomesReady verifies that a node with a ReadinessFunc
// that returns false a few times and then true starts its process and fires
// OnReady once the callback reports ready.
func TestRunReadinessFuncBecomesReady(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("child", 0, startC)
	parent.delay = 300 * time.Millisecond
	child.delay = 300 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "child": child}
	svc := newTestService(procs)

	var mu sync.Mutex
	readyCalls := 0
	onReady := 0
	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{{
			Name:      "parent",
			Children:  []domain.ProcessNode{{Name: "child", NeedParentReady: true}},
			Readiness: &domain.Probe{Interval: time.Millisecond, MaxAttempts: 100},
			ReadinessFunc: func() bool {
				mu.Lock()
				defer mu.Unlock()
				readyCalls++
				return readyCalls >= 3
			},
			OnReady: func() {
				mu.Lock()
				onReady++
				mu.Unlock()
			},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	if onReady != 1 {
		mu.Unlock()
		t.Fatalf("OnReady fired %d times, want 1", onReady)
	}
	mu.Unlock()

	// The child must have started only after the parent became ready.
	var order []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			order = append(order, n)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for starts")
		}
	}
	if len(order) != 2 || order[0] != "parent" || order[1] != "child" {
		t.Fatalf("start order = %v, want [parent child]", order)
	}
}

// TestRunReadinessFuncNeverReadySpawnsChildren verifies that a ReadinessFunc
// that always returns false with a bounded MaxAttempts hits the "never became
// ready" path yet still spawns needParentReady children, matching the probe
// path's behavior.
func TestRunReadinessFuncNeverReadySpawnsChildren(t *testing.T) {
	startC := make(chan string, 10)
	parent := newFakeProc("parent", 0, startC)
	child := newFakeProc("child", 0, startC)
	parent.delay = 200 * time.Millisecond
	child.delay = 200 * time.Millisecond
	procs := map[string]*fakeProc{"parent": parent, "child": child}
	svc := newTestService(procs)

	chain := domain.ProcessChain{
		Roots: []domain.ProcessNode{{
			Name:      "parent",
			Children:  []domain.ProcessNode{{Name: "child", NeedParentReady: true}},
			Readiness: &domain.Probe{Interval: time.Millisecond, MaxAttempts: 2},
			ReadinessFunc: func() bool {
				return false
			},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var order []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			order = append(order, n)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for starts")
		}
	}
	if len(order) != 2 || order[0] != "parent" || order[1] != "child" {
		t.Fatalf("start order = %v, want [parent child]", order)
	}
}

// TestDrainNegativeTimeoutUnbounded verifies that a ShutdownConfig with a
// negative Timeout waits indefinitely for the process to exit and never
// force-kills it, even when ForceKill is true.
func TestDrainNegativeTimeoutUnbounded(t *testing.T) {
	// A process that never exits: its Done channel stays open for the duration
	// of the test (simulating postgres ignoring SIGTERM while it flushes WAL).
	proc := newFakeProc("postgres", 0, nil)
	proc.delay = 10 * time.Minute // effectively "keeps running"
	svc := newTestService(map[string]*fakeProc{"postgres": proc})

	cfg := domain.ShutdownConfig{
		Signal:    syscall.SIGTERM,
		Timeout:   -1,
		ForceKill: true,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- svc.drain(ctx, proc, cfg) }()

	// A negative Timeout must skip the force-kill timer: within a short window
	// the process must NOT be killed.
	select {
	case err := <-drained:
		t.Fatalf("drain returned early (%v); negative timeout must wait indefinitely", err)
	case <-time.After(200 * time.Millisecond):
	}

	proc.mu.Lock()
	killed := proc.killed
	proc.mu.Unlock()
	if killed {
		t.Fatal("process was force-killed despite negative (unbounded) timeout")
	}

	// End the wait by letting the process exit; drain must return nil.
	proc.mu.Lock()
	close(proc.done)
	proc.mu.Unlock()
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("drain returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("drain did not return after process exited")
	}
}

// drainStarts reads every name from startC until it has been quiet for the
// given idle window, returning the recorded start order.
func drainStarts(t *testing.T, startC chan string, idle time.Duration) []string {
	t.Helper()
	var order []string
	deadline := time.Now().Add(idle)
	for {
		select {
		case n := <-startC:
			order = append(order, n)
			deadline = time.Now().Add(idle)
		default:
			if time.Now().After(deadline) {
				return order
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
}

// TestLoneOneshotRunsToCompletion verifies a lone oneshot node (which would
// otherwise hit the exec-default path) runs to completion instead of exec'ing:
// its process is started and the chain completes.
func TestLoneOneshotRunsToCompletion(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 0, startC)
	procs := map[string]*fakeProc{"init": init}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}
	select {
	case n := <-startC:
		if n != "init" {
			t.Fatalf("started %q, want init", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lone oneshot never started")
	}
}

// TestOneshotFiresOnStart verifies a oneshot node fires OnStart after its
// process starts, mirroring runSingleNode. Regression: runOneshot originally
// fired only OnExit, so a callback-only oneshot (empty BinaryPath, the form a
// JS init node uses) silently did nothing yet still reported code=0.
func TestOneshotFiresOnStart(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 0, startC)
	procs := map[string]*fakeProc{"init": init}
	svc := newTestService(procs)

	var mu sync.Mutex
	onStart, onExit := 0, 0
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{
			Name:    "init",
			Oneshot: true,
			OnStart: func() { mu.Lock(); onStart++; mu.Unlock() },
			OnExit:  func(code int) { mu.Lock(); onExit++; mu.Unlock() },
		},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if onStart != 1 {
		t.Fatalf("oneshot onStart fired %d times, want 1", onStart)
	}
	if onExit != 1 {
		t.Fatalf("oneshot onExit fired %d times, want 1", onExit)
	}
}

// TestOneshotExitZeroStartsDependents verifies D2: a oneshot that exits 0
// signals started+ready, so its dependents start only after it completes.
func TestOneshotExitZeroStartsDependents(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 0, startC)
	app := newFakeProc("app", 0, startC)
	init.delay = 50 * time.Millisecond
	app.delay = 200 * time.Millisecond
	procs := map[string]*fakeProc{"init": init, "app": app}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true},
		{Name: "app", DependsOn: []string{"init"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	order := drainStarts(t, startC, 100*time.Millisecond)
	if len(order) != 2 || order[0] != "init" || order[1] != "app" {
		t.Fatalf("start order = %v, want [init app]", order)
	}
}

// TestOneshotNonZeroFailsChain verifies a fatal (non-Optional) oneshot that
// exits non-zero fails the chain and skips its dependents.
func TestOneshotNonZeroFailsChain(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 3, startC)
	app := newFakeProc("app", 0, startC)
	init.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"init": init, "app": app}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true},
		{Name: "app", DependsOn: []string{"init"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := svc.Run(ctx, chain)
	var ee *exit.Error
	if !errors.As(err, &ee) {
		t.Fatalf("Run error = %v, want *exit.Error", err)
	}
	if ee.Code != 3 {
		t.Fatalf("ExitError.Code = %d, want 3", ee.Code)
	}
	// Only init starts; app is skipped.
	order := drainStarts(t, startC, 100*time.Millisecond)
	if len(order) != 1 || order[0] != "init" {
		t.Fatalf("start order = %v, want [init] (app skipped)", order)
	}
}

// TestOneshotNonZeroOptionalContinues verifies an Optional oneshot that exits
// non-zero does NOT fail the chain; its dependents are skipped and Run returns
// nil.
func TestOneshotNonZeroOptionalContinues(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 3, startC)
	app := newFakeProc("app", 0, startC)
	init.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"init": init, "app": app}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true, Optional: true},
		{Name: "app", DependsOn: []string{"init"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run returned error for optional oneshot failure: %v", err)
	}
	order := drainStarts(t, startC, 100*time.Millisecond)
	if len(order) != 1 || order[0] != "init" {
		t.Fatalf("start order = %v, want [init] (app skipped)", order)
	}
}

// TestOneshotRestartRetriesThenSucceeds verifies D4: a oneshot with
// Restart.MaxRetries retries on failure and, on a successful retry, unblocks
// its dependents.
func TestOneshotRestartRetriesThenSucceeds(t *testing.T) {
	startC := make(chan string, 10)
	var mu sync.Mutex
	attempts := 0
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess {
			mu.Lock()
			attempts++
			code := 0
			if attempts == 1 {
				code = 1 // first attempt fails
			}
			mu.Unlock()
			return newFakeProc(node.Name, code, startC)
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true, Restart: &domain.RestartPolicy{Mode: domain.RestartOnFailure, MaxRetries: 2, Backoff: time.Millisecond}},
		{Name: "app", DependsOn: []string{"init"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The oneshot is retried (init appears twice) and app starts after the
	// successful retry.
	order := drainStarts(t, startC, 100*time.Millisecond)
	initCount := 0
	appSeen := false
	for _, n := range order {
		if n == "init" {
			initCount++
		}
		if n == "app" {
			appSeen = true
		}
	}
	if initCount < 2 {
		t.Fatalf("oneshot started %d times, want >=2 (initial + retry); order=%v", initCount, order)
	}
	if !appSeen {
		t.Fatalf("app never started after oneshot retry succeeded; order=%v", order)
	}
	// app must come after the last init attempt.
	lastInit := -1
	appIdx := -1
	for i, n := range order {
		if n == "init" {
			lastInit = i
		}
		if n == "app" {
			appIdx = i
		}
	}
	if appIdx < lastInit {
		t.Fatalf("app started before the oneshot's final successful attempt; order=%v", order)
	}
}

// TestOneshotCtxCancelDrains verifies a oneshot mid-run drains on context
// cancellation (force-killed by its short shutdown config).
func TestOneshotCtxCancelDrains(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 0, startC)
	init.delay = 10 * time.Minute // never exits on its own
	procs := map[string]*fakeProc{"init": init}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true, Shutdown: &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}},
	}}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()

	select {
	case n := <-startC:
		if n != "init" {
			t.Fatalf("started %q, want init", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for oneshot to start")
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Run returned error after cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	init.mu.Lock()
	killed := init.killed
	init.mu.Unlock()
	if !killed {
		t.Fatal("oneshot was not force-killed on drain")
	}
}

// TestOneshotInitDAGExecFiresAfterOneshots verifies D6/D7: an exec node with
// oneshot deps fires only after all its oneshot deps exit 0. A simulated
// still-supervised long-running sibling makes the exec node error (hasActiveSiblings
// guard) instead of actually exec'ing the test process; the oneshots must have
// completed (done channels closed) before that error.
func TestOneshotInitDAGExecFiresAfterOneshots(t *testing.T) {
	startC := make(chan string, 10)
	initdb := newFakeProc("initdb", 0, startC)
	stanza := newFakeProc("stanza-create", 0, startC)
	initdb.delay = 50 * time.Millisecond
	stanza.delay = 50 * time.Millisecond
	procs := map[string]*fakeProc{"initdb": initdb, "stanza-create": stanza}
	svc := newTestService(procs)

	// Simulate a still-supervised long-running sibling so the exec node errors
	// (hasActiveSiblings guard) instead of replacing the test spawn.
	svc.beginActive()

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "initdb", Oneshot: true},
		{Name: "stanza-create", Oneshot: true, DependsOn: []string{"initdb"}},
		{Name: "postgres", Exec: true, DependsOn: []string{"initdb", "stanza-create"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := svc.Run(ctx, chain)
	if err == nil || !strings.Contains(err.Error(), "active siblings") {
		t.Fatalf("Run error = %v, want exec active-siblings error", err)
	}

	// Both oneshots must have exited 0 (done closed) before the exec node fired.
	select {
	case <-initdb.done:
	case <-time.After(2 * time.Second):
		t.Fatal("initdb oneshot never completed before exec fired")
	}
	select {
	case <-stanza.done:
	case <-time.After(2 * time.Second):
		t.Fatal("stanza-create oneshot never completed before exec fired")
	}
}

// TestReadinessSuccessIsLogged guards the UX fix: a successful readiness phase
// must announce itself. Without it, a healthy boot prints "waiting for
// readiness" and then goes silent, which is indistinguishable from a hang.
func TestReadinessSuccessIsLogged(t *testing.T) {
	procs := map[string]*fakeProc{"svc": newFakeProc("svc", 0, nil)}
	log := &recordingLogger{}
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess { return procs[node.Name] },
		log, nil, testDeps(),
	)

	// A TCP listener that is definitely open, so the readiness probe passes.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_ = svc.Run(ctx, domain.ProcessChain{Roots: []domain.ProcessNode{
		{
			Name:    "svc",
			Process: domain.Process{BinaryPath: "/bin/true"},
			Readiness: &domain.Probe{
				Type: domain.ProbeTypeTCP, TCP: domain.TCPProbe{Host: "127.0.0.1", Port: port},
				Interval: 10 * time.Millisecond, Timeout: 10 * time.Millisecond, MaxAttempts: 1,
			},
		},
	}})

	if !log.contains("started successfully") {
		t.Fatalf("readiness success not logged; got lines: %v", log.lines)
	}
}

// failingStartProc is a fake process whose Start always fails — used to make a
// node fail before it signals started/ready, so its dependents get skipped.
type failingStartProc struct {
	name string
}

func (f *failingStartProc) Start(_ context.Context, _ []string, _ domain.LogConfig) error {
	return errors.New("start failed")
}
func (f *failingStartProc) Wait() (int, error)       { return 0, nil }
func (f *failingStartProc) Signal(os.Signal) error   { return nil }
func (f *failingStartProc) Kill() error              { return nil }
func (f *failingStartProc) PID() int                 { return 0 }
func (f *failingStartProc) Done() <-chan struct{}    { return make(chan struct{}) }
func (f *failingStartProc) Output() (string, string) { return "", "" }

// blockingProc is a fake process that starts (recording to startC) and then
// blocks forever until killed — used to model a long-running dep that never
// exits on its own.
type blockingProc struct {
	name   string
	startC chan string
	done   chan struct{}
}

func (p *blockingProc) Start(_ context.Context, _ []string, _ domain.LogConfig) error {
	if p.startC != nil {
		p.startC <- p.name
	}
	return nil
}
func (p *blockingProc) Wait() (int, error)       { <-p.done; return 0, nil }
func (p *blockingProc) Signal(os.Signal) error   { return nil }
func (p *blockingProc) Kill() error              { close(p.done); return nil }
func (p *blockingProc) PID() int                 { return 1 }
func (p *blockingProc) Done() <-chan struct{}    { return p.done }
func (p *blockingProc) Output() (string, string) { return "", "" }

// TestDAGFanIn verifies fan-in: a node that depends on two parents (both
// needParentReady) starts only after BOTH are ready — not after the first.
func TestDAGFanIn(t *testing.T) {
	startC := make(chan string, 10)
	a := newFakeProc("a", 0, startC)
	b := newFakeProc("b", 0, startC)
	c := newFakeProc("c", 0, startC)
	a.delay = 300 * time.Millisecond
	b.delay = 300 * time.Millisecond
	c.delay = 300 * time.Millisecond
	procs := map[string]*fakeProc{"a": a, "b": b, "c": c}
	svc := newTestService(procs)

	var mu sync.Mutex
	aCalls, bCalls := 0, 0
	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a",
			Readiness:     &domain.Probe{Interval: time.Millisecond, MaxAttempts: 100},
			ReadinessFunc: func() bool { mu.Lock(); aCalls++; n := aCalls; mu.Unlock(); return n >= 2 }},
		{Name: "b",
			Readiness:     &domain.Probe{Interval: time.Millisecond, MaxAttempts: 100},
			ReadinessFunc: func() bool { mu.Lock(); bCalls++; n := bCalls; mu.Unlock(); return n >= 4 }},
		{Name: "c", DependsOn: []string{"a", "b"}, NeedParentReady: true},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var started []string
	for i := 0; i < 3; i++ {
		select {
		case n := <-startC:
			started = append(started, n)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for starts, got %v", started)
		}
	}
	// c waits on BOTH a (ready ~2ms) and b (ready ~4ms), so c must be last.
	if started[2] != "c" {
		t.Fatalf("fan-in: c must start last (after a and b ready), got %v", started)
	}
}

// TestDAGSharedDependency verifies shared-dependency reverse-lifetime: A is a
// shared dep of B and C. B exits early and cleanly (siblings and A unaffected);
// when A exits permanently, its running dependent C is drained. B's early exit
// must not fail the chain nor kill A or C.
func TestDAGSharedDependency(t *testing.T) {
	startC := make(chan string, 10)
	a := newFakeProc("a", 0, startC)
	b := newFakeProc("b", 0, startC)
	c := newFakeProc("c", 0, startC)
	a.delay = 150 * time.Millisecond
	b.delay = 30 * time.Millisecond
	c.delay = 500 * time.Millisecond
	procs := map[string]*fakeProc{"a": a, "b": b, "c": c}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}},
		{Name: "c", DependsOn: []string{"a"},
			Shutdown: &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// C outlives A (500ms vs 150ms), so when A exits C must be drained
	// (force-killed by its short-drain shutdown config).
	if !c.killed {
		t.Fatal("C should have been force-killed when its shared dependency A exited")
	}
	// A and B exit cleanly on their own (B before A); neither is drained/killed.
	if a.killed {
		t.Fatal("A should exit cleanly, not be killed")
	}
	if b.killed {
		t.Fatal("B should exit cleanly, not be killed by its sibling's/other node's exit")
	}
}

// TestDAGDiamond verifies the diamond topology A→(B,C)→D with needParentReady
// on every edge: D starts only after both B and C are ready.
func TestDAGDiamond(t *testing.T) {
	startC := make(chan string, 10)
	a := newFakeProc("a", 0, startC)
	b := newFakeProc("b", 0, startC)
	c := newFakeProc("c", 0, startC)
	d := newFakeProc("d", 0, startC)
	a.delay = 300 * time.Millisecond
	b.delay = 300 * time.Millisecond
	c.delay = 300 * time.Millisecond
	d.delay = 300 * time.Millisecond
	procs := map[string]*fakeProc{"a": a, "b": b, "c": c, "d": d}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}, NeedParentReady: true},
		{Name: "c", DependsOn: []string{"a"}, NeedParentReady: true},
		{Name: "d", DependsOn: []string{"b", "c"}, NeedParentReady: true},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var started []string
	for i := 0; i < 4; i++ {
		select {
		case n := <-startC:
			started = append(started, n)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for starts, got %v", started)
		}
	}
	if started[0] != "a" {
		t.Fatalf("diamond: a must start first, got %v", started)
	}
	if started[3] != "d" {
		t.Fatalf("diamond: d must start last (after both b and c ready), got %v", started)
	}
}

// TestDAGOptionalDepFailureSkipsDependents verifies an Optional node that fails
// at start (before becoming ready) causes its dependents to be skipped and the
// chain to continue (Run returns nil).
func TestDAGOptionalDepFailureSkipsDependents(t *testing.T) {
	startC := make(chan string, 10)
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess {
			if node.Name == "b" {
				return &failingStartProc{name: node.Name}
			}
			return newFakeProc(node.Name, 0, startC)
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", Optional: true, DependsOn: []string{"a"}},
		{Name: "c", DependsOn: []string{"b"}, NeedParentReady: true},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run returned error for optional failure: %v", err)
	}

	// Only a starts; b fails at start (optional) and c is skipped.
	select {
	case n := <-startC:
		if n != "a" {
			t.Fatalf("first start = %q, want a", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a to start")
	}
	select {
	case n := <-startC:
		t.Fatalf("c should be skipped after optional b failed, but %q started", n)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestDAGFatalFailureFailFast verifies a fatal (non-Optional) node failure
// fails the whole chain fast and propagates its ExitError.
func TestDAGFatalFailureFailFast(t *testing.T) {
	startC := make(chan string, 10)
	a := newFakeProc("a", 0, startC)
	b := newFakeProc("b", 5, startC)
	a.delay = 500 * time.Millisecond
	b.delay = 30 * time.Millisecond
	procs := map[string]*fakeProc{"a": a, "b": b}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := svc.Run(ctx, chain)
	var ee *exit.Error
	if !errors.As(err, &ee) {
		t.Fatalf("Run error = %v, want *exit.Error", err)
	}
	if ee.Code != 5 {
		t.Fatalf("ExitError.Code = %d, want 5", ee.Code)
	}
}

// TestDAGMultiRootConcurrent verifies D7: multi-root (no-dependency) nodes start
// concurrently, not sequentially.
func TestDAGMultiRootConcurrent(t *testing.T) {
	startC := make(chan string, 10)
	a := newFakeProc("a", 0, startC)
	b := newFakeProc("b", 0, startC)
	// Long-lived: a sequential runner would block on the first and never start
	// the second; concurrent starts both immediately.
	a.delay = 10 * time.Minute
	b.delay = 10 * time.Minute
	procs := map[string]*fakeProc{"a": a, "b": b}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a", Shutdown: &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}},
		{Name: "b", Shutdown: &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}},
	}}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()

	var started []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			started = append(started, n)
		case <-time.After(2 * time.Second):
			t.Fatalf("multi-root: only %v started; roots must start concurrently", started)
		}
	}
	cancel()
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestDAGRunRejectsExecMisconfig verifies the orchestrator surfaces exec
// restriction validation errors (exec + DependsOn, and a node depending on an
// exec node).

// TestDAGTreeDesugarEquivalent verifies the desugar compatibility guarantee: a
// legacy children tree and its flattened dependsOn form produce identical
// orchestration (start order).
func TestDAGTreeDesugarEquivalent(t *testing.T) {
	run := func(chain domain.ProcessChain) []string {
		startC := make(chan string, 10)
		postgres := newFakeProc("postgres", 0, startC)
		sidecar := newFakeProc("sidecar", 0, startC)
		postgres.delay = 200 * time.Millisecond
		sidecar.delay = 200 * time.Millisecond
		svc := newTestService(map[string]*fakeProc{"postgres": postgres, "sidecar": sidecar})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := svc.Run(ctx, chain); err != nil {
			t.Fatalf("Run: %v", err)
		}
		var order []string
		for i := 0; i < 2; i++ {
			select {
			case n := <-startC:
				order = append(order, n)
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for starts, got %v", order)
			}
		}
		return order
	}

	tree := domain.ProcessChain{Roots: []domain.ProcessNode{{
		Name:     "postgres",
		Children: []domain.ProcessNode{{Name: "sidecar", NeedParentReady: true}},
	}}}
	flat := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "postgres"},
		{Name: "sidecar", NeedParentReady: true, DependsOn: []string{"postgres"}},
	}}

	orderTree := run(tree)
	orderFlat := run(flat)
	if len(orderTree) != 2 || orderTree[0] != "postgres" || orderTree[1] != "sidecar" {
		t.Fatalf("tree form start order = %v, want [postgres sidecar]", orderTree)
	}
	if len(orderFlat) != 2 || orderFlat[0] != "postgres" || orderFlat[1] != "sidecar" {
		t.Fatalf("flat form start order = %v, want [postgres sidecar]", orderFlat)
	}
	if orderTree[0] != orderFlat[0] || orderTree[1] != orderFlat[1] {
		t.Fatalf("desugar mismatch: tree %v vs flat %v", orderTree, orderFlat)
	}
}

// TestDAGMixedEdgeWaitModes verifies per-edge wait modes: a dependent that
// waits for A to be ready but only for B to start starts only after BOTH
// conditions are met (A ready, B started).
func TestDAGMixedEdgeWaitModes(t *testing.T) {
	startC := make(chan string, 10)
	a := &blockingProc{name: "a", startC: startC, done: make(chan struct{})}
	b := &blockingProc{name: "b", startC: startC, done: make(chan struct{})}
	c := &blockingProc{name: "c", startC: startC, done: make(chan struct{})}
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess {
			switch node.Name {
			case "a":
				return a
			case "b":
				return b
			default:
				return c
			}
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)
	shutdown := &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a", Shutdown: shutdown,
			Readiness:     &domain.Probe{Interval: time.Millisecond, MaxAttempts: 100},
			ReadinessFunc: func() bool { return true }},
		{Name: "b", Shutdown: shutdown},
		{Name: "c", Shutdown: shutdown, DependsOnEdges: []domain.Dependency{
			{Name: "a", WaitFor: domain.WaitReady},   // wait for a's readiness
			{Name: "b", WaitFor: domain.WaitStarted}, // only wait for b to start
		}},
	}}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()

	var started []string
	for i := 0; i < 3; i++ {
		select {
		case n := <-startC:
			started = append(started, n)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for starts, got %v", started)
		}
	}
	// c waits on a (ready) AND b (started); both roots start together, so c must
	// be last.
	if started[2] != "c" {
		t.Fatalf("mixed edges: c must start last (after a ready and b started), got %v", started)
	}
	cancel()
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestDAGExitEdgeOneshotSuccess verifies an `exit` edge: a dependent that waits
// for a oneshot dep to exit starts only after the oneshot exits 0.
func TestDAGExitEdgeOneshotSuccess(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 0, startC) // exit code 0
	app := newFakeProc("app", 0, startC)
	procs := map[string]*fakeProc{"init": init, "app": app}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true},
		{Name: "app", DependsOnEdges: []domain.Dependency{{Name: "init", WaitFor: domain.WaitExit}}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var started []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			started = append(started, n)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for starts, got %v", started)
		}
	}
	if len(started) != 2 || started[0] != "init" || started[1] != "app" {
		t.Fatalf("exit-edge oneshot start order = %v, want [init app]", started)
	}
}

// TestDAGExitEdgeOneshotFailureSkipsDependent verifies an `exit` edge where the
// oneshot dep exits non-zero: the optional dep fails non-fatally and the
// dependent is skipped (never starts).
func TestDAGExitEdgeOneshotFailureSkipsDependent(t *testing.T) {
	startC := make(chan string, 10)
	init := newFakeProc("init", 5, startC) // exit code 5 (failure)
	app := newFakeProc("app", 0, startC)
	procs := map[string]*fakeProc{"init": init, "app": app}
	svc := newTestService(procs)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "init", Oneshot: true, Optional: true},
		{Name: "app", DependsOnEdges: []domain.Dependency{{Name: "init", WaitFor: domain.WaitExit}}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run returned error for optional oneshot failure: %v", err)
	}

	select {
	case n := <-startC:
		if n != "init" {
			t.Fatalf("first start = %q, want init", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for init to start")
	}
	select {
	case n := <-startC:
		t.Fatalf("app should be skipped after failed oneshot, but %q started", n)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestDAGExitEdgeLongRunningNeverExits verifies an `exit` edge on a long-running
// dep that never exits: the dependent must NOT start while the dep is alive.
func TestDAGExitEdgeLongRunningNeverExits(t *testing.T) {
	startC := make(chan string, 10)
	blocking := &blockingProc{name: "svc", startC: startC, done: make(chan struct{})}
	app := newFakeProc("app", 0, startC)
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess {
			if node.Name == "svc" {
				return blocking
			}
			return app
		},
		&fakeLogger{},
		nil,
		testDeps(),
	)

	chain := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "svc",
			Shutdown: &domain.ShutdownConfig{Signal: syscall.SIGTERM, Timeout: 5 * time.Millisecond, ForceKill: true}},
		{Name: "app", DependsOnEdges: []domain.Dependency{{Name: "svc", WaitFor: domain.WaitExit}}},
	}}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- svc.Run(ctx, chain) }()

	// svc starts; app must NOT start while svc (an exit-edge dep) never exits.
	select {
	case n := <-startC:
		if n != "svc" {
			t.Fatalf("first start = %q, want svc", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for svc to start")
	}
	select {
	case n := <-startC:
		t.Fatalf("app must not start while exit-edge dep svc is alive, but %q started", n)
	case <-time.After(200 * time.Millisecond):
	}

	// Cancelling drains svc and lets Run return.
	cancel()
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestDAGLegacyEqualsPerEdgeReady verifies the backward-compat equivalence:
// dependsOn:["a"] + needParentReady:true ≡ dependsOnEdges:[{name:"a",waitFor:"ready"}],
// producing identical start order.
func TestDAGLegacyEqualsPerEdgeReady(t *testing.T) {
	run := func(chain domain.ProcessChain) []string {
		startC := make(chan string, 10)
		a := newFakeProc("a", 0, startC)
		b := newFakeProc("b", 0, startC)
		a.delay = 200 * time.Millisecond
		b.delay = 200 * time.Millisecond
		procs := map[string]*fakeProc{"a": a, "b": b}
		svc := newTestService(procs)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := svc.Run(ctx, chain); err != nil {
			t.Fatalf("Run: %v", err)
		}
		var order []string
		for i := 0; i < 2; i++ {
			select {
			case n := <-startC:
				order = append(order, n)
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for starts, got %v", order)
			}
		}
		return order
	}

	legacy := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOn: []string{"a"}, NeedParentReady: true},
	}}
	perEdge := domain.ProcessChain{Nodes: []domain.ProcessNode{
		{Name: "a"},
		{Name: "b", DependsOnEdges: []domain.Dependency{{Name: "a", WaitFor: domain.WaitReady}}},
	}}
	legacyOrder := run(legacy)
	perEdgeOrder := run(perEdge)
	if !reflect.DeepEqual(legacyOrder, perEdgeOrder) {
		t.Fatalf("legacy needParentReady order %v != dependsOnEdges ready order %v", legacyOrder, perEdgeOrder)
	}
	if len(legacyOrder) != 2 || legacyOrder[0] != "a" || legacyOrder[1] != "b" {
		t.Fatalf("legacy order = %v, want [a b]", legacyOrder)
	}
}

// fakeRotator records the config it was started with and blocks until its
// context is cancelled, so the test can assert the session was started and
// still observe its target.
type fakeRotator struct {
	called     chan domain.LogRotateConfig
	target     logrotate.Target
	pidAtStart int
}

func (f *fakeRotator) Run(ctx context.Context, cfg domain.LogRotateConfig, target logrotate.Target) error {
	f.target = target
	f.pidAtStart = target.PID()
	f.called <- cfg
	<-ctx.Done()
	return nil
}

// TestLogRotateSessionStarted verifies a node with logRotate starts a rotation
// session bound to its supervised process, and that the target resolves to the
// running PID and forwards signals.
func TestLogRotateSessionStarted(t *testing.T) {
	procs := map[string]*fakeProc{"app": newFakeProc("app", 0, nil)}
	procs["app"].delay = 200 * time.Millisecond
	svc := newTestService(procs)
	fr := &fakeRotator{called: make(chan domain.LogRotateConfig, 1)}
	svc.deps.Rotator = func() RotationSession { return fr }

	noExec := false
	chain := domain.ProcessChain{
		ExecDefault: &noExec,
		Nodes: []domain.ProcessNode{{
			Name:      "app",
			Process:   domain.Process{BinaryPath: "/bin/true"},
			LogRotate: &domain.LogRotateConfig{FilePath: "/tmp/ezx-test.log", MaxBytes: 1, Signal: "USR1"},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}

	select {
	case cfg := <-fr.called:
		if cfg.Signal != "USR1" {
			t.Fatalf("rotation config signal = %q, want USR1", cfg.Signal)
		}
	default:
		t.Fatalf("rotation session was not started")
	}
	if fr.target == nil {
		t.Fatalf("rotation target was not set")
	}
	if fr.pidAtStart != 1 {
		t.Fatalf("target PID at start = %d, want 1", fr.pidAtStart)
	}
	if err := fr.target.Signal(syscall.SIGUSR1); err != nil {
		t.Fatalf("target.Signal: %v", err)
	}
}

// TestNoLogRotateSessionWithoutConfig verifies a node without logRotate does not
// start a rotation session.
func TestNoLogRotateSessionWithoutConfig(t *testing.T) {
	procs := map[string]*fakeProc{"app": newFakeProc("app", 0, nil)}
	procs["app"].delay = 50 * time.Millisecond
	svc := newTestService(procs)
	fr := &fakeRotator{called: make(chan domain.LogRotateConfig, 1)}
	svc.deps.Rotator = func() RotationSession { return fr }

	noExec := false
	chain := domain.ProcessChain{
		ExecDefault: &noExec,
		Nodes:       []domain.ProcessNode{{Name: "app", Process: domain.Process{BinaryPath: "/bin/true"}}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Run(ctx, chain); err != nil {
		t.Fatalf("Run: %v", err)
	}
	select {
	case cfg := <-fr.called:
		t.Fatalf("unexpected rotation session for config %+v", cfg)
	default:
	}
}

func TestRestartPolicyDecisions(t *testing.T) {
	s := NewService(nil, &fakeLogger{}, nil, testDeps())

	cases := []struct {
		name string
		node domain.ProcessNode
		code int
		want bool
	}{
		{"no policy", domain.ProcessNode{}, 1, false},
		{"always zero", domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: domain.RestartAlways}}, 0, true},
		{"on-failure zero", domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: domain.RestartOnFailure}}, 0, false},
		{"on-failure nonzero", domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: domain.RestartOnFailure}}, 2, true},
		{"never", domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: domain.RestartNever}}, 1, false},
	}
	for _, c := range cases {
		if got := s.restartPolicy(c.node).shouldRestart(c.code); got != c.want {
			t.Errorf("%s: shouldRestart(%d) = %v, want %v", c.name, c.code, got, c.want)
		}
	}

	p := s.restartPolicy(domain.ProcessNode{Restart: &domain.RestartPolicy{
		Mode: domain.RestartNever, MaxRetries: 2, Backoff: 5 * time.Millisecond,
	}})
	if p.backoff != 5*time.Millisecond {
		t.Fatalf("backoff = %v, want 5ms", p.backoff)
	}
	if p.retriesExhausted(0) || p.retriesExhausted(1) || !p.retriesExhausted(2) {
		t.Fatal("retriesExhausted threshold mismatch for MaxRetries=2")
	}
	// A oneshot retries on any positive MaxRetries budget, regardless of Mode.
	if !p.oneshotRetry(0) || !p.oneshotRetry(1) || p.oneshotRetry(2) {
		t.Fatal("oneshotRetry mismatch for MaxRetries=2")
	}

	unlimited := s.restartPolicy(domain.ProcessNode{Restart: &domain.RestartPolicy{Mode: domain.RestartAlways}})
	if unlimited.retriesExhausted(1000) {
		t.Fatal("MaxRetries<=0 should never exhaust")
	}
	if s.restartPolicy(domain.ProcessNode{}).oneshotRetry(0) {
		t.Fatal("a node without a Restart policy must not retry")
	}
}

// orderPlatform records provisioning vs argument-building order.
type orderPlatform struct {
	fakePlatform
	order *[]string
}

func (p orderPlatform) Provision([]domain.FileProvision) error {
	*p.order = append(*p.order, "provision")
	return nil
}

func (p orderPlatform) Build(domain.Process, []string) ([]string, error) {
	*p.order = append(*p.order, "args")
	return []string{"--built"}, nil
}

func TestPrepareNodeProvisionsBeforeArgs(t *testing.T) {
	var order []string
	op := orderPlatform{order: &order}
	d := testDeps()
	d.Files = op
	d.Args = op
	s := NewService(nil, &fakeLogger{}, nil, d)

	node, _, err := s.prepareNode(domain.ProcessNode{
		Name:    "app",
		Files:   []domain.FileProvision{{Path: "/tmp/config"}},
		Process: domain.Process{BinaryPath: "/bin/true", Arguments: []string{"--static"}},
	})
	if err != nil {
		t.Fatalf("prepareNode: %v", err)
	}
	if got := strings.Join(order, ","); got != "provision,args" {
		t.Fatalf("call order = %q, want provision,args", got)
	}
	if len(node.Process.Arguments) != 1 || node.Process.Arguments[0] != "--built" {
		t.Fatalf("Arguments = %v, want [--built] (build output replaces raw args)", node.Process.Arguments)
	}
}
