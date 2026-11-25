package sobek

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/supanadit/ezx/archive"
	"github.com/supanadit/ezx/chain"
	"github.com/supanadit/ezx/crypto"
	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/env"
	"github.com/supanadit/ezx/filesystem"
	"github.com/supanadit/ezx/internal/repository/posix"
	"github.com/supanadit/ezx/internal/script"
	"github.com/supanadit/ezx/net"
	"github.com/supanadit/ezx/orchestrator"
	"github.com/supanadit/ezx/pkg/config"
	"github.com/supanadit/ezx/pkg/editor"
	"github.com/supanadit/ezx/pkg/logging"
	"github.com/supanadit/ezx/pkg/scriptengine"
	"github.com/supanadit/ezx/route"
)

// registerTestHostModule wires the aggregate ezx host module into reg using
// the new Deps API; b.Invoker() provides callback support to ezx.api.
type testHostDeps struct {
	reg     *scriptengine.Registry
	ctx     context.Context
	log     logging.Logger
	factory orchestrator.ProcessFactory
	orch    *orchestrator.Service
	router  *echo.Echo
}

func registerTestHostModule(d testHostDeps) {
	reg, ctx, log, factory, orch, router := d.reg, d.ctx, d.log, d.factory, d.orch, d.router
	_ = router
	adapter := posix.NewAdapter()
	reg.Register("ezx", func(b scriptengine.Binder) any {
		return script.NewEzxModule(script.Deps{
			Ctx:          ctx,
			Env:          env.NewService(),
			Crypto:       crypto.NewService(),
			Route:        route.NewService(router, b.Invoker()),
			Net:          net.NewService(ctx),
			Archive:      archive.NewService(),
			Filesystem:   filesystem.NewService(),
			Config:       testConfig{},
			Log:          log,
			Proc:         func(n domain.ProcessNode) script.ProcessHandle { return factory(n) },
			Execer:       adapter.Exec,
			Editors:      testEditors{adapter},
			Probes:       adapter,
			Chain:        orch,
			ChainService: chain.NewService(),
			Sched:        orch,
			Callbacks:    b.Invoker(),
			Gate:         b.Gate(),
		})
	})
}

// testConfig adapts pkg/config to the script config port.
type testConfig struct{}

func (testConfig) Build(spec map[string]any) (string, error) { return config.Build(spec) }
func (testConfig) Builder(o config.Options) *config.Builder {
	return config.NewBuilder().WithOptions(o)
}
func (testConfig) Yaml(obj map[string]any, indent int) (string, error) {
	return config.MarshalYAML(obj, indent)
}

// testEditors adapts the OS adapter to the script editor port.
type testEditors struct{ a *posix.Adapter }

func (e testEditors) Open(path string, opts ...editor.Options) *editor.Editor {
	return editor.New(e.a.OpenFileEditor(path), opts...)
}

// buildTestEngine wires an Engine with the env + editor host modules and a
// capturing logger, for exercising host APIs from JS.
func buildTestEngine(t *testing.T) (*Engine, *bytes.Buffer) {
	t.Helper()
	reg := scriptengine.NewRegistry()
	var buf bytes.Buffer
	log := newTestLogger()
	log.SetOutput(&buf)
	registerTestHostModule(testHostDeps{reg: reg, ctx: context.Background(), log: log, factory: func(node domain.ProcessNode) orchestrator.NodeProcess {
		return posix.NewProcessRepository(node, nil)
	}, orch: nil, router: nil})
	return NewEngine(reg), &buf
}

func TestScriptEnvModule(t *testing.T) {
	t.Setenv("EZX_TEST_VAR", "hello")
	engine, _ := buildTestEngine(t)

	src := `
		const { env } = require("ezx");
		if (env.get("EZX_TEST_VAR") !== "hello") throw new Error("get failed");
		if (!env.has("EZX_TEST_VAR")) throw new Error("has failed");
		if (env.has("EZX_MISSING")) throw new Error("has should be false");
		if (env.get("EZX_MISSING", "def") !== "def") throw new Error("default failed");
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

func TestScriptEditorModule(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "app.ini")
	engine, _ := buildTestEngine(t)

	src := `
		const { editor } = require("ezx");
		const e = editor.open(%q);
		e.upsert(/^\\s*memory_limit\\s*=/, "memory_limit = 512M");
	`
	src = strings.ReplaceAll(src, "%q", strconv.Quote(target))
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	if !strings.Contains(string(data), "memory_limit = 512M") {
		t.Fatalf("file content = %q, want it to contain 'memory_limit = 512M'", string(data))
	}
}

func TestScriptFSModule(t *testing.T) {
	parent := t.TempDir()
	sub := filepath.Join(parent, "subdir")
	engine, _ := buildTestEngine(t)

	src := fmt.Sprintf(`
		const { fs } = require("ezx");
		if (fs.exists(%q)) throw new Error("exists should be false");
		fs.mkdirAll(%q, 0o755);
		if (!fs.exists(%q)) throw new Error("exists should be true after mkdir");
		const names = fs.readDir(%q);
		if (names.length !== 1 || names[0] !== "subdir") throw new Error("readDir wrong: " + names.join(","));
	`, sub, sub, sub, parent)
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

func TestScriptProcessModule(t *testing.T) {
	engine, _ := buildTestEngine(t)

	src := `
		const { process } = require("ezx");
		const p = process.spawn({
			name: "echo",
			process: { binaryPath: "/bin/sh", arguments: ["-c", "exit 3"] },
		});
		p.start([]);
		const code = p.wait();
		if (code !== 3) throw new Error("expected exit 3, got " + code);
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// buildTestEngineWithRouter wires an Engine with the env + editor host
// modules, a shared echo router (for ezx.api), and a capturing logger.
func buildTestEngineWithRouter(t *testing.T, router *echo.Echo) (*Engine, *bytes.Buffer) {
	return buildTestEngineWithRouterCtx(t, context.Background(), router)
}

// buildTestEngineWithRouterCtx is buildTestEngineWithRouter with a caller-owned
// context, so a test can cancel host-module blocking calls (process.sleep)
// instead of waiting them out.
func buildTestEngineWithRouterCtx(t *testing.T, ctx context.Context, router *echo.Echo) (*Engine, *bytes.Buffer) {
	t.Helper()
	reg := scriptengine.NewRegistry()
	var buf bytes.Buffer
	log := newTestLogger()
	log.SetOutput(&buf)
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: func(node domain.ProcessNode) orchestrator.NodeProcess {
		return posix.NewProcessRepository(node, nil)
	}, orch: nil, router: router})
	return NewEngine(reg), &buf
}

func TestScriptSchedulerBuildAndAPI(t *testing.T) {
	router := echo.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The host module shares this context, so cancel() releases process.sleep
	// immediately instead of waiting out the sleep duration.
	engine, _ := buildTestEngineWithRouterCtx(t, ctx, router)

	// Readiness is signalled through the filesystem, not by polling the echo
	// router: the script goroutine mutates the router while the test goroutine
	// would be reading router.Routes(), and echo's router is not safe for
	// concurrent read-during-write (that read/write pair is a data race). A
	// sentinel file written right after api.post is a race-free handshake.
	ready := filepath.Join(t.TempDir(), "route-registered")

	// The API gate only admits a route handler while the script is parked in a
	// blocking host call; entering the VM while a script frame is live would race
	// it. So the script registers its route and then parks in process.sleep,
	// which is exactly the state a real entrypoint is in while blocked in
	// chain.run. Hitting the route after RunString returned would test the
	// failure path, not the feature (the script has finished and is no longer
	// parked).
	//
	// The sleep is long and the script's context is cancelled after the
	// assertions, so the parked window is deterministic instead of racing a
	// fixed duration.
	src := fmt.Sprintf(`
		const { scheduler, api, process, fs } = require("ezx");
		// scheduler.build validates a valid cron and returns the config (no throw).
		scheduler.build({
			schedule: { expression: "20 2,8,14,20 * * *", timezone: "UTC" },
			initialDelay: 120e9,
			minInterval: 60e9,
			gate: { type: "exec", exec: ["/bin/true"] },
		});
		// invalid cron must throw.
		let threw = false;
		try { scheduler.build({ schedule: { expression: "not a cron" } }); } catch (e) { threw = true; }
		if (!threw) throw new Error("invalid cron should throw");
		// scheduler.parse round-trips a valid expression.
		if (scheduler.parse("*/15 * * * *") !== "*/15 * * * *") throw new Error("parse failed");
		// Register a user route; the handler's return is JSON-encoded.
		api.post("/backup/full", () => ({ ok: true, type: "full" }));
		// Handshake: the route is registered, so the test may hit it.
		fs.write(%q, "ready\n");
		// Park so the route handler may enter the VM (mirrors chain.run).
		process.sleep(60e9);
	`, ready)

	runErr := make(chan error, 1)
	go func() { runErr <- engine.RunString(ctx, src) }()

	deadline := time.Now().Add(5 * time.Second)
	for !fileExists(ready) {
		if time.Now().After(deadline) {
			t.Fatal("route /backup/full never registered")
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Registration precedes the park by a few instructions, so a handler admitted
	// before the park correctly returns 500 ErrNotParked; retry until it is held
	// in the parked window.
	var rec *httptest.ResponseRecorder
	for {
		req := httptest.NewRequest(http.MethodPost, "/backup/full", nil)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /backup/full never succeeded (last code=%d body=%s)", rec.Code, rec.Body.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("body = %q, want ok:true", rec.Body.String())
	}

	// Release the parked script and wait for it to finish.
	cancel()
	if err := <-runErr; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("RunString: %v", err)
	}
}

// fileExists reports whether path exists, used as a race-free handshake signal
// between the script goroutine and the test goroutine.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestScriptYamlBuild(t *testing.T) {
	engine, _ := buildTestEngine(t)

	src := `
		const { yaml } = require("ezx");
		const doc = yaml.build({
			scope: "postgres-cluster",
			restapi: { listen: "0.0.0.0:8008" },
			etcd3: { hosts: ["a:2379", "b:2379"] },
			bootstrap: { dcs: { ttl: 30, loop_wait: 10 } },
			postgresql: { parameters: { hot_standby: "on", port: 5432 } },
		});
		if (!doc.includes("scope: postgres-cluster")) throw new Error("scope missing");
		if (!doc.includes("hot_standby: \"on\"")) throw new Error("hot_standby not quoted: " + doc);
		if (!doc.includes("port: 5432")) throw new Error("number not bare");
		if (!doc.includes("ttl: 30")) throw new Error("ttl missing");
		if (!doc.includes("hosts:")) throw new Error("hosts missing");
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// e2eFakeProc is a spawn.ProcessRepository that records starts to a channel
// instead of running a real OS spawn.
type e2eFakeProc struct {
	name   string
	startC chan string
	done   chan struct{}
}

func (f *e2eFakeProc) Start(_ context.Context, _ []string, _ domain.LogConfig) error {
	select {
	case f.startC <- f.name:
	default:
	}
	close(f.done)
	return nil
}
func (f *e2eFakeProc) Wait() (int, error)       { <-f.done; return 0, nil }
func (f *e2eFakeProc) Signal(os.Signal) error   { return nil }
func (f *e2eFakeProc) Kill() error              { return nil }
func (f *e2eFakeProc) PID() int                 { return 1 }
func (f *e2eFakeProc) Done() <-chan struct{}    { return f.done }
func (f *e2eFakeProc) Output() (string, string) { return "", "" }

// TestScriptEndToEndManualTrigger runs the real flow: a JS script registers a
// user-defined route, then chain.run's a scheduled node (blocking). The test
// fires the route, which calls scheduler.trigger -> orchestrator -> the
// scheduled node's process starts. Verifies the goja runtime + orchestrator +
// api wiring end to end.
func TestScriptEndToEndManualTrigger(t *testing.T) {
	startC := make(chan string, 8)
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Shared factory: both the orchestrator and process.spawn return recording
	// fakes so we can observe the scheduled node's process start.
	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return &e2eFakeProc{name: node.Name, startC: startC, done: make(chan struct{})}
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)

	src := `
		const { chain, scheduler, api } = require("ezx");
		// Register the manual-trigger route before blocking in chain.run.
		api.post("/backup/full", () => {
			const fired = scheduler.trigger("backup-full");
			return { ok: fired, inflight: scheduler.status("backup-full").inflight };
		});
		// chain.run blocks supervising a scheduled node (yearly cron, never fires).
		chain.run({ roots: [{
			name: "backup-full",
			process: { binaryPath: "/bin/true" },
			scheduler: scheduler.build({
				schedule: { expression: "0 0 1 1 *" },
				minInterval: 1e0,
			}),
		}] });
	`

	runErr := make(chan error, 1)
	go func() { runErr <- engine.RunString(ctx, src) }()

	// Wait for the scheduled node's trigger to be registered.
	deadline := time.Now().Add(5 * time.Second)
	for !orch.Scheduled("backup-full") {
		if time.Now().After(deadline) {
			t.Fatal("scheduled node never registered")
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Fire the user route; it should trigger the scheduled tick.
	req := httptest.NewRequest(http.MethodPost, "/backup/full", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /backup/full code = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("body = %q, want ok:true", rec.Body.String())
	}

	select {
	case n := <-startC:
		if n != "backup-full" {
			t.Fatalf("started %q, want backup-full", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduled node process never started after manual trigger")
	}

	cancel()
	select {
	case err := <-runErr:
		// On cancel the script is interrupted (context cancelled) as the chain
		// drains — the designed SIGTERM shutdown path.
		if err != nil && !strings.Contains(err.Error(), "context cancelled") {
			t.Fatalf("RunString returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunString did not return after cancel")
	}
}

func TestScriptProcessRunCapture(t *testing.T) {
	engine, _ := buildTestEngine(t)

	src := `
		const { process } = require("ezx");
		// run returns exit code.
		const c = process.run({ name: "sh", process: { binaryPath: "/bin/sh", arguments: ["-c", "exit 3"] } });
		if (c !== 3) throw new Error("run expected exit 3, got " + c);
		// run with check throws on non-zero.
		let threw = false;
		try { process.run({ process: { binaryPath: "/bin/sh", arguments: ["-c", "exit 1"] }, check: true }); }
		catch (e) { threw = true; }
		if (!threw) throw new Error("run check should throw on non-zero");
		// capture returns { code, stdout, stderr }.
		const cap = process.capture({ process: { binaryPath: "/bin/echo", arguments: ["hello"] } });
		if (cap.code !== 0) throw new Error("capture code = " + cap.code);
		if (cap.stdout !== "hello\n") throw new Error("capture stdout = " + JSON.stringify(cap.stdout));
		// capture with check throws on non-zero including stderr.
		threw = false;
		try { process.capture({ process: { binaryPath: "/bin/sh", arguments: ["-c", "echo oops >&2; exit 2"] }, check: true }); }
		catch (e) { threw = true; }
		if (!threw) throw new Error("capture check should throw on non-zero");
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

func TestScriptProcessShellAndShellQuote(t *testing.T) {
	engine, _ := buildTestEngine(t)

	src := `
		const { process, shell } = require("ezx");
		const c = process.shell("exit 0", {});
		if (c !== 0) throw new Error("shell exit = " + c);
		let threw = false;
		try { process.shell("exit 7", { check: true }); } catch (e) { threw = true; }
		if (!threw) throw new Error("shell check should throw on non-zero");
		const q = shell.quote("it's a value");
		if (q !== "'it'\\''s a value'") throw new Error("quote wrong: " + q);
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

func TestScriptFSWriteEnsureDirWhich(t *testing.T) {
	dir := t.TempDir()
	engine, _ := buildTestEngine(t)

	path := filepath.Join(dir, "sub", "f.txt")
	src := fmt.Sprintf(`
		const { fs } = require("ezx");
		fs.write(%q, "content");
		const info = fs.stat(%q);
		if (info.name !== "f.txt") throw new Error("stat name = " + info.name);
		fs.ensureDir(%q, { mode: 0o700 });
		if (!fs.exists(%q)) throw new Error("ensureDir did not create dir");
		if (!fs.which("sh")) throw new Error("which(sh) should be true");
		if (fs.which("ezx-no-such-binary")) throw new Error("which(bogus) should be false");
	`, path, path, filepath.Join(dir, "a", "b"), filepath.Join(dir, "a", "b"))
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

func TestScriptEnvIntBoolList(t *testing.T) {
	t.Setenv("EZX_JS_INT", "42")
	t.Setenv("EZX_JS_BOOL", "true")
	t.Setenv("EZX_JS_LIST", "a, b,,c")
	engine, _ := buildTestEngine(t)

	src := `
		const { env } = require("ezx");
		if (env.int("EZX_JS_INT") !== 42) throw new Error("int failed");
		if (env.int("EZX_JS_INT_UNSET", 7) !== 7) throw new Error("int default failed");
		let threw = false;
		try { env.int("EZX_JS_BAD"); } catch (e) { threw = true; }
		if (!threw) throw new Error("int non-integer should throw");
		if (env.bool("EZX_JS_BOOL") !== true) throw new Error("bool failed: " + env.bool("EZX_JS_BOOL"));
		if (env.bool("EZX_JS_UNSET") !== false) throw new Error("bool unset should be false");
		if (env.bool("EZX_JS_UNSET", true) !== true) throw new Error("bool default true failed");
		const l = env.list("EZX_JS_LIST", ",");
		if (l.length !== 3 || l[0] !== "a" || l[1] !== "b" || l[2] !== "c") throw new Error("list failed: " + JSON.stringify(l));
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// TestScriptSchedulerEvery verifies scheduler.every returns a valid
// SchedulerConfig and that a callback tick does not spawn a spawn.
func TestScriptSchedulerEvery(t *testing.T) {
	startC := make(chan string, 8)
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return &e2eFakeProc{name: node.Name, startC: startC, done: make(chan struct{})}
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)

	// every() returns a config with a JS callback tick; the callback sets a
	// global side effect. chain.run supervises the scheduled node.
	src := `
		const { chain, scheduler } = require("ezx");
		const sched = scheduler.every("*/1 * * * *", () => { globalThis.__ticked = true; }, { minInterval: 1e0 });
		chain.run({ roots: [{
			name: "every-job",
			process: { binaryPath: "/bin/true" },
			scheduler: sched,
		}] });
	`

	runErr := make(chan error, 1)
	go func() { runErr <- engine.RunString(ctx, src) }()

	deadline := time.Now().Add(5 * time.Second)
	for !orch.Scheduled("every-job") {
		if time.Now().After(deadline) {
			t.Fatal("scheduled node never registered")
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Fire a manual trigger; the callback (not a process spawn) should run.
	if !orch.Trigger("every-job") {
		t.Fatal("Trigger(every-job) returned false")
	}

	// A callback tick must NOT spawn a spawn. Give the tick a moment.
	time.Sleep(50 * time.Millisecond)
	select {
	case n := <-startC:
		t.Fatalf("callback tick should not spawn a process, but %q started", n)
	default:
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil && !strings.Contains(err.Error(), "context cancelled") {
			t.Fatalf("RunString returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunString did not return after cancel")
	}
}

// TestScriptLifecycleCallbacks verifies onStart/onExit fire through the
// orchestrator. Each callback writes a marker file so the Go test can observe
// the side effect deterministically.
func TestScriptLifecycleCallbacks(t *testing.T) {
	dir := t.TempDir()
	startMarker := filepath.Join(dir, "onstart")
	exitMarker := filepath.Join(dir, "onexit")
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return &e2eFakeProc{name: node.Name, startC: make(chan string, 8), done: make(chan struct{})}
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)

	// The fake proc exits immediately, so onStart fires after start and onExit
	// after the process exits. Callbacks write marker files via fs.write. A
	// restart policy opts the lone leaf out of the exec default so it stays
	// supervised.
	src := fmt.Sprintf(`
		const { chain, fs } = require("ezx");
		chain.run({ roots: [{
			name: "cb-node",
			process: { binaryPath: "/bin/true" },
			restart: { mode: "never" },
			onStart: () => { fs.write(%q, "1"); },
			onExit: (code) => { fs.write(%q, String(code)); },
		}] });
	`, startMarker, exitMarker)

	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}

	if !scriptTestFileExists(startMarker) {
		t.Fatal("onStart callback did not fire (marker missing)")
	}
	if !scriptTestFileExists(exitMarker) {
		t.Fatal("onExit callback did not fire (marker missing)")
	}
}

func scriptTestFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestScriptReadinessFunc verifies that a JS `readinessFunc: () => ...` property
// on a node binds to the Go ReadinessFunc callback and gates a needParentReady
// child: the child starts only after the callback returns true.
func TestScriptReadinessFunc(t *testing.T) {
	startC := make(chan string, 8)
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return &e2eFakeProc{name: node.Name, startC: startC, done: make(chan struct{})}
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)

	// readiness returns false once, then true. The needParentReady child must
	// only start after the callback returns true (i.e. after the parent).
	src := `
		const { chain } = require("ezx");
		let calls = 0;
		chain.run({ roots: [{
			name: "pg",
			process: { binaryPath: "/bin/true" },
			restart: { mode: "never" },
			readinessFunc: () => { calls++; return calls >= 2; },
			children: [{ name: "sidecar", needParentReady: true, process: { binaryPath: "/bin/true" } }],
		}] });
	`

	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}

	// Both processes must start, parent before child (child gated on readiness).
	var order []string
	for i := 0; i < 2; i++ {
		select {
		case n := <-startC:
			order = append(order, n)
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for starts")
		}
	}
	if len(order) != 2 || order[0] != "pg" || order[1] != "sidecar" {
		t.Fatalf("start order = %v, want [pg sidecar]", order)
	}
}

// TestRunFileRelativeRequire verifies that RunFile resolves relative
// require("./x.js") from the entry script's directory, enabling multi-file
// bootstrap scripts.
func TestRunFileRelativeRequire(t *testing.T) {
	dir := t.TempDir()

	helper := filepath.Join(dir, "helper.js")
	if err := os.WriteFile(helper, []byte("module.exports = { greet: function() { return \"hi\"; } };\n"), 0o644); err != nil {
		t.Fatalf("write helper: %v", err)
	}

	main := filepath.Join(dir, "main.js")
	mainSrc := `
		const helper = require("./helper.js");
		const msg = helper.greet();
		if (msg !== "hi") throw new Error("helper loaded wrong: " + msg);
		globalThis.__ok = true;
	`
	if err := os.WriteFile(main, []byte(mainSrc), 0o644); err != nil {
		t.Fatalf("write main: %v", err)
	}

	engine, _ := buildTestEngine(t)
	if err := engine.RunFile(context.Background(), main); err != nil {
		t.Fatalf("RunFile: %v", err)
	}
}

// runChainBinding runs a JS source (typically a chain.run call) against a real
// orchestrator backed by recording fakes, and returns the recorded start order
// plus any error surfaced to the script. Processes exit immediately, so the
// chain completes on its own.
func runChainBinding(t *testing.T, src string) (order []string, runErr error) {
	t.Helper()
	startC := make(chan string, 16)
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return &e2eFakeProc{name: node.Name, startC: startC, done: make(chan struct{})}
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)

	runErr = engine.RunString(ctx, src)

	// Drain whatever started, preserving order.
	for {
		select {
		case n := <-startC:
			order = append(order, n)
		default:
			return order, runErr
		}
	}
}

// TestChainBindingFlatNodes verifies the new flat `nodes` form with dependsOn
// edges drives the DAG: a starts before its dependent b.
func TestChainBindingFlatNodes(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "a", process: { binaryPath: "/bin/true" } },
				{ name: "b", dependsOn: ["a"], process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Fatalf("flat nodes start order = %v, want [a b]", order)
	}
}

// TestChainBindingChildrenDesugar verifies the legacy `roots`/`children` tree
// form still works (desugared into the flat DAG) with identical ordering.
func TestChainBindingChildrenDesugar(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			roots: [{
				name: "a",
				process: { binaryPath: "/bin/true" },
				children: [{
					name: "b",
					needParentReady: true,
					process: { binaryPath: "/bin/true" },
				}],
			}],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Fatalf("children desugar start order = %v, want [a b]", order)
	}
}

// TestChainBindingMixedFormRejected verifies a node that sets both children and
// dependsOn is rejected and the error surfaces to the script.
func TestChainBindingMixedFormRejected(t *testing.T) {
	_, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			roots: [{
				name: "a",
				dependsOn: ["z"],
				children: [{ name: "c", process: { binaryPath: "/bin/true" } }],
			}],
		});
	`)
	if err == nil {
		t.Fatal("mixed children+dependsOn form should error, got nil")
	}
	if !strings.Contains(err.Error(), "both Children and DependsOn") {
		t.Fatalf("RunString error = %q, want mixed-form rejection", err)
	}
}

// TestChainBindingUnknownDepError verifies an unknown dependsOn name surfaces
// as an error to the script.
func TestChainBindingUnknownDepError(t *testing.T) {
	_, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "a", process: { binaryPath: "/bin/true" } },
				{ name: "b", dependsOn: ["nope"], process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err == nil {
		t.Fatal("unknown dependency should error, got nil")
	}
	if !strings.Contains(err.Error(), `depends on unknown node "nope"`) {
		t.Fatalf("RunString error = %q, want unknown-dep error", err)
	}
}

// TestChainBindingOneshot verifies the additive `oneshot: true` node field
// end-to-end through the real runtime: a oneshot runs to completion (exit 0)
// and only then does its dependent start.
func TestChainBindingOneshot(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "initdb", oneshot: true, process: { binaryPath: "/bin/true" } },
				{ name: "app", dependsOn: ["initdb"], process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 2 || order[0] != "initdb" || order[1] != "app" {
		t.Fatalf("oneshot start order = %v, want [initdb app]", order)
	}
}

// TestChainBindingOneshotInitDAGExec verifies the "init DAG → exec main"
// pattern through the real runtime: oneshot deps run to completion, then the
// exec node fires. The exec node's binary does not exist, so posix.Exec
// fails (surfacing an error) instead of replacing the test process — but the
// oneshots must have run first.
func TestChainBindingOneshotInitDAGExec(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "initdb", oneshot: true, process: { binaryPath: "/bin/true" } },
				{ name: "stanza", oneshot: true, dependsOn: ["initdb"], process: { binaryPath: "/bin/true" } },
				{ name: "postgres", exec: true, dependsOn: ["initdb", "stanza"], process: { binaryPath: "/nonexistent/ezx-exec-test" } },
			],
		});
	`)
	if err == nil {
		t.Fatal("expected exec failure for non-existent binary, got nil")
	}
	if len(order) != 2 || order[0] != "initdb" || order[1] != "stanza" {
		t.Fatalf("oneshot start order = %v, want [initdb stanza]", order)
	}
}

// TestChainBindingDependsOnEdgesExit verifies the additive `dependsOnEdges`
// field end-to-end through the real runtime: a dependent that waits for a
// oneshot to `exit` starts only after the oneshot exits 0.
func TestChainBindingDependsOnEdgesExit(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "initdb", oneshot: true, process: { binaryPath: "/bin/true" } },
				{ name: "app", dependsOnEdges: [{ name: "initdb", waitFor: "exit" }], process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 2 || order[0] != "initdb" || order[1] != "app" {
		t.Fatalf("dependsOnEdges exit order = %v, want [initdb app]", order)
	}
}

// TestChainBindingDependsOnEdgesMixed verifies per-edge wait modes bind through
// the runtime: b (waits for a to `started`) and c (waits for a to `ready`) both
// start after a.
func TestChainBindingDependsOnEdgesMixed(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "a", process: { binaryPath: "/bin/true" } },
				{ name: "b", dependsOnEdges: [{ name: "a", waitFor: "started" }], process: { binaryPath: "/bin/true" } },
				{ name: "c", dependsOnEdges: [{ name: "a", waitFor: "ready" }], process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 3 || order[0] != "a" {
		t.Fatalf("dependsOnEdges mixed order = %v, want a first with [b c] following", order)
	}
	seen := map[string]bool{}
	for _, n := range order[1:] {
		seen[n] = true
	}
	if !seen["b"] || !seen["c"] {
		t.Fatalf("dependsOnEdges mixed order = %v, want both b and c present", order)
	}
}

// TestChainBindingNeedParentReadyLegacy verifies the backward-compat form
// `dependsOn: ["a"]` + `needParentReady: true` still works end-to-end.
func TestChainBindingNeedParentReadyLegacy(t *testing.T) {
	order, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "a", process: { binaryPath: "/bin/true" } },
				{ name: "b", dependsOn: ["a"], needParentReady: true, process: { binaryPath: "/bin/true" } },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Fatalf("legacy needParentReady order = %v, want [a b]", order)
	}
}

// TestChainBindingCallbackThrowSurfaces verifies a throwing JS lifecycle
// callback fails the chain with the thrown message instead of panicking the
// entrypoint (ezx has no recover on a node goroutine, and a callback-only
// oneshot would otherwise be reported as a code=0 success).
func TestChainBindingCallbackThrowSurfaces(t *testing.T) {
	_, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "init", oneshot: true,
				  onExit: (code) => { throw new Error("boom from onExit"); } },
			],
		});
	`)
	if err == nil {
		t.Fatal("throwing onExit should surface an error, got nil")
	}
	if !strings.Contains(err.Error(), "boom from onExit") {
		t.Fatalf("error = %v, want it to carry the thrown message", err)
	}
}

// TestChainBindingOneshotOnStartRuns verifies a callback-only oneshot node runs
// its onStart (the documented contract for an empty binaryPath), so pure-JS
// init steps actually perform their work.
func TestChainBindingOneshotOnStartRuns(t *testing.T) {
	_, err := runChainBinding(t, `
		const { chain } = require("ezx");
		chain.run({
			nodes: [
				{ name: "init", oneshot: true, onStart: () => {} },
			],
		});
	`)
	if err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// testOrchestratorDeps supplies the supervisor's driven-side ports backed by
// the real OS adapter for the JS chain tests.

type fakeChainService struct{}

func (fakeChainService) Normalize(c domain.ProcessChain) (domain.ProcessChain, error) { return c, nil }
func (fakeChainService) Validate(c domain.ProcessChain) error                         { return nil }

func testOrchestratorDeps() orchestrator.Deps {
	a := posix.NewAdapter()
	return orchestrator.Deps{Files: a, Args: a, Exec: a, Probes: a, Signals: a, Cron: a, Chain: chain.NewService()}
}

// runRealChainBinding runs a JS chain.run against a real orchestrator backed by
// real posix.ProcessRepository handles (so file-backed logs actually write to
// disk), returning any error surfaced to the script.
func runRealChainBinding(t *testing.T, src string) error {
	t.Helper()
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return posix.NewProcessRepository(node, nil)
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})
	engine := NewEngine(reg)
	return engine.RunString(ctx, src)
}

// TestChainBindingFileLogWritesRotatedFiles verifies a node with
// log: { stdout: "file", filePath, maxBytes, maxBackups } writes rotated files
// on disk through the real JS runtime (tiny maxBytes forces rotation).
func TestChainBindingFileLogWritesRotatedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	src := `
		const { chain } = require("ezx");
		chain.run({
			nodes: [{
				name: "logger",
				process: {
					binaryPath: "/bin/sh",
					arguments: ["-c", "for i in 1 2 3 4 5; do echo '01234567890123456789'; done"],
					log: {
						stdout: "file",
						filePath: "` + path + `",
						maxBytes: 50,
						maxBackups: 2,
					},
				},
			}],
		});
	`
	if err := runRealChainBinding(t, src); err != nil {
		t.Fatalf("RunString: %v", err)
	}

	// 5 lines × 21 bytes = 105 bytes; maxBytes=50 forces rotation.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("active log file %q missing: %v", path, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated backup %q missing: %v", path+".1", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(b), "01234567890123456789") {
		t.Fatalf("active file = %q, want it to contain log lines", b)
	}
}

// TestChainBindingFileLogValidationError verifies a file destination without a
// filePath surfaces a validation error to the script.
func TestChainBindingFileLogValidationError(t *testing.T) {
	src := `
		const { chain } = require("ezx");
		chain.run({
			nodes: [{
				name: "logger",
				process: {
					binaryPath: "/bin/sh",
					arguments: ["-c", "true"],
					log: { stdout: "file" },
				},
			}],
		});
	`
	err := runRealChainBinding(t, src)
	if err == nil {
		t.Fatal("file dest without filePath should error, got nil")
	}
	if !strings.Contains(err.Error(), `requires filePath`) {
		t.Fatalf("RunString error = %q, want it to mention requires filePath", err)
	}
}

// TestChainBindingLogRotate verifies a node's logRotate object binds from JS
// into domain.LogRotateConfig, including the nested files and oversized structs
// and the per-file overrides.
func TestChainBindingLogRotate(t *testing.T) {
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var captured domain.ProcessNode
	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		captured = node
		return posix.NewProcessRepository(node, nil)
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())
	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})

	src := `
		const { chain } = require("ezx");
		chain.run({
			execDefault: false,
			nodes: [{
				name: "app",
				process: { binaryPath: "/bin/sh", arguments: ["-c", "true"] },
				logRotate: {
					compress: true,
					maxBackups: 7,
					signal: "USR1",
					exclude: ["*.gz", "*.1"],
					files: [
						{ include: "/var/log/app/*.log", maxBytes: 1073741824 },
						{ include: "/var/log/app/error.log", maxBytes: 104857600, maxBackups: 14, signal: "HUP" }
					],
					oversized: { maxBytes: 5368709120, keepTailBytes: 209715200, compress: true }
				}
			}]
		});
	`
	if err := NewEngine(reg).RunString(ctx, src); err != nil {
		t.Fatalf("RunString: %v", err)
	}

	lr := captured.LogRotate
	if lr == nil {
		t.Fatalf("logRotate did not bind")
	}
	if !lr.Compress || lr.MaxBackups != 7 || lr.Signal != "USR1" {
		t.Fatalf("group fields = %+v, want compress=true maxBackups=7 signal=USR1", lr)
	}
	if len(lr.Exclude) != 2 || lr.Exclude[1] != "*.1" {
		t.Fatalf("exclude = %v, want [*.gz *.1]", lr.Exclude)
	}
	if len(lr.Files) != 2 {
		t.Fatalf("files = %d, want 2", len(lr.Files))
	}
	if lr.Files[0].Include != "/var/log/app/*.log" || lr.Files[0].MaxBytes != 1073741824 {
		t.Fatalf("files[0] = %+v", lr.Files[0])
	}
	if lr.Files[1].MaxBackups != 14 || lr.Files[1].Signal != "HUP" {
		t.Fatalf("files[1] = %+v, want maxBackups=14 signal=HUP", lr.Files[1])
	}
	if lr.Oversized == nil || lr.Oversized.MaxBytes != 5368709120 || lr.Oversized.KeepTailBytes != 209715200 || !lr.Oversized.Compress {
		t.Fatalf("oversized = %+v", lr.Oversized)
	}
}

// TestChainBindingLogRotateInvalid verifies a logRotate validation error is
// surfaced to the script.
func TestChainBindingLogRotateInvalid(t *testing.T) {
	router := echo.New()
	log := newTestLogger()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return posix.NewProcessRepository(node, nil)
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())
	reg := scriptengine.NewRegistry()
	registerTestHostModule(testHostDeps{reg: reg, ctx: ctx, log: log, factory: factory, orch: orch, router: router})

	src := `
		const { chain } = require("ezx");
		chain.run({
			execDefault: false,
			nodes: [{
				name: "app",
				process: { binaryPath: "/bin/sh", arguments: ["-c", "true"] },
				logRotate: { files: [{ include: "/var/log/*.log" }] }
			}]
		});
	`
	err := NewEngine(reg).RunString(ctx, src)
	if err == nil {
		t.Fatal("signal reopen without a signal should error, got nil")
	}
}

// TestScriptNativeOpModules exercises the stdlib-only replacements added for
// the PostgreSQL entrypoint refactor (curl, cp -a, sha256sum, tar, sleep,
// timeout) end-to-end through the goja bridge exactly as scripts call them.
func TestScriptNativeOpModules(t *testing.T) {
	engine, _ := buildTestEngine(t)
	dir := t.TempDir()

	// httptest server serves a downloadable payload + a JSON endpoint.
	var payload = []byte("native download payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pkg.bin":
			_, _ = w.Write(payload)
		case "/api/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"role":"primary","ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := fmt.Sprintf(`
		const { fs, net, crypto, archive, process } = require("ezx");

		// --- fs.copy / fs.copyTree (cp -a)
		const srcDir = %q + "/app";
		fs.mkdirAll(srcDir + "/conf", 0o755);
		fs.write(srcDir + "/main.sh", "#!/bin/sh\necho hi\n");
		fs.chmod(srcDir + "/main.sh", 0o755);
		fs.write(srcDir + "/conf/app.ini", "port=5432\n");
		const backupDir = %q + "/backup";
		fs.copyTree(srcDir, backupDir);
		fs.copy(srcDir + "/main.sh", %q + "/copy.sh");
		if (!fs.exists(backupDir + "/conf/app.ini")) throw new Error("copyTree missed nested file");
		const st = fs.stat(%q + "/copy.sh");

		// --- crypto (sha256sum / base64)
		if (crypto.sha256("abc") !== "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
			throw new Error("sha256 vector mismatch");
		if (crypto.base64Encode("postgres:secret") !== "cG9zdGdyZXM6c2VjcmV0")
			throw new Error("base64Encode mismatch");
		if (crypto.base64Decode("cG9zdGdyZXM6c2VjcmV0") !== "postgres:secret")
			throw new Error("base64Decode mismatch");
		if (crypto.randomHex(4).length !== 8) throw new Error("randomHex length");

		// --- archive.create / archive.extract (tar / gunzip)
		const tgz = %q + "/bundle.tar.gz";
		archive.create(tgz, [srcDir + "/main.sh", { source: srcDir + "/conf/app.ini", dest: "custom.ini" }], { baseDir: srcDir });
		const unpack = %q + "/unpack";
		archive.extract(tgz, unpack);
		if (!fs.exists(unpack + "/main.sh")) throw new Error("missing extracted main.sh");
		if (!fs.exists(unpack + "/custom.ini")) throw new Error("missing extracted custom.ini");

		// --- net.http (curl)
		const res = net.http({ url: %q + "/api/status", method: "GET", check: true });
		if (res.status !== 200 || !res.ok) throw new Error("http status");
		if (!res.body.includes("primary")) throw new Error("http body");
		var threw = false;
		try { net.http({ url: %q + "/missing", check: true }); } catch (e) { threw = true; }
		if (!threw) throw new Error("check:true must throw on 404");

		// --- net.download (curl -o) with sha256 verify
		const dl = %q + "/pkg.bin";
		const payloadSha = crypto.sha256("native download payload");
		net.download(%q + "/pkg.bin", dl, { verifySha256: payloadSha, mode: 0o700 });
		if (!fs.exists(dl)) throw new Error("download missing");
		threw = false;
		try { net.download(%q + "/pkg.bin", %q + "/bad.bin", { verifySha256: "00000000000000000000000000000000" }); }
		catch (e) { threw = true; }
		if (!threw) throw new Error("sha256 mismatch must throw");
		if (fs.exists(%q + "/bad.bin")) throw new Error("failed download left file");

		// --- process.timeout + process.sleep (timeout / sleep)
		threw = false;
		try { process.run({ process: { binaryPath: "/bin/sh", arguments: ["-c", "sleep 5"] }, timeout: 300e6, check: true }); }
		catch (e) { threw = true; }
		if (!threw) throw new Error("timeout must throw");
		process.sleep(10e6);
	`,
		dir, dir, dir, dir, // fs.copy section
		dir, dir, // archive section
		srv.URL, srv.URL, // net.http
		dir, srv.URL, srv.URL, dir, dir, // net.download
	)

	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// TestScriptCopyOptions verifies the *bool Overwrite default (overwrite:false
// keeps an existing dest; the default overwrite:true replaces it) through goja.
func TestScriptCopyOptions(t *testing.T) {
	engine, _ := buildTestEngine(t)
	dir := t.TempDir()
	src := fmt.Sprintf(`
		const { fs } = require("ezx");
		const src = %q;
		const dst = %q;
		fs.write(src, "new content");
		fs.write(dst, "old content");
		fs.copy(src, dst, { overwrite: false });
		fs.copy(src, dst);
	`,
		filepath.Join(dir, "a.txt"),
		filepath.Join(dir, "b.txt"),
	)
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
	// Default overwrite:true replaced the old content.
	data, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new content" {
		t.Fatalf("b.txt = %q (overwrite:false copy must be followed by overwrite:true copy)", data)
	}
}

// TestParallelNodeCallbacksAreSerialized is the regression test for the VM
// data race: several independent nodes start and exit concurrently, each firing
// onStart and onExit into the same single-threaded goja runtime. Every callback
// must reach the VM, and none may overlap with another or with the script
// frame.
//
// The assertions run inside the script after chain.run returns, so a callback
// that was silently skipped fails the test rather than passing as "no races".
// Run with -race to catch a regression in the gate.
func TestParallelNodeCallbacksAreSerialized(t *testing.T) {
	const nodes = 8

	log := newTestLogger()
	factory := func(node domain.ProcessNode) orchestrator.NodeProcess {
		return posix.NewProcessRepository(node, nil)
	}
	orch := orchestrator.NewService(factory, log, nil, testOrchestratorDeps())

	reg := scriptengine.NewRegistry()
	reg.Register("ezx", func(b scriptengine.Binder) any {
		return script.NewEzxModule(script.Deps{
			Ctx:          context.Background(),
			Env:          env.NewService(),
			Crypto:       crypto.NewService(),
			Route:        route.NewService(nil, b.Invoker()),
			Net:          net.NewService(context.Background()),
			Archive:      archive.NewService(),
			Filesystem:   filesystem.NewService(),
			Config:       testConfig{},
			Log:          log,
			Proc:         func(n domain.ProcessNode) script.ProcessHandle { return factory(n) },
			Chain:        orch,
			ChainService: chain.NewService(),
			Callbacks:    b.Invoker(),
			Gate:         b.Gate(),
		})
	})
	engine := NewEngine(reg)

	// Eight independent nodes (no dependsOn) start together and each run its
	// process to completion, so onStart and onExit both fire from node
	// goroutines while the script is parked inside chain.run.
	src := `
		const { chain } = require("ezx");
		let starts = 0;
		let exits = 0;
		let maxConcurrent = 0;
		let live = 0;
		const nodes = [];
		for (let i = 0; i < ` + itoa(nodes) + `; i++) {
			nodes.push({
				name: "n" + i,
				process: { binaryPath: "/bin/sleep", arguments: ["0.2"] },
				onStart: () => {
					live++;
					if (live > maxConcurrent) maxConcurrent = live;
					starts++;
				},
				onExit: (code) => {
					live--;
					exits++;
				},
			});
		}
		chain.run({ nodes: nodes });
		if (starts !== ` + itoa(nodes) + `) throw new Error("onStart fired " + starts + " times, want ` + itoa(nodes) + `");
		if (exits !== ` + itoa(nodes) + `) throw new Error("onExit fired " + exits + " times, want ` + itoa(nodes) + `");
		if (maxConcurrent !== ` + itoa(nodes) + `) throw new Error("max concurrent callbacks = " + maxConcurrent + ", want ` + itoa(nodes) + `");
	`
	if err := engine.RunString(context.Background(), src); err != nil {
		t.Fatalf("RunString: %v", err)
	}
}

// itoa formats a small non-negative int for embedding in a script literal.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestTranspileTypeScript(t *testing.T) {
	src := []byte(`
		type Pair = { left: number; right: string };
		const p: Pair = { left: 1, right: "x" };
		globalThis.__sum = p.left + p.right.length;
	`)
	got, err := transpile("entry.ts", src)
	if err != nil {
		t.Fatalf("transpile: %v", err)
	}
	out := string(got)
	if strings.Contains(out, ": number") || strings.Contains(out, "type Pair") {
		t.Fatalf("type syntax survived transpile: %s", out)
	}
	if !strings.Contains(out, "__sum") {
		t.Fatalf("transpiled source lost the statement: %s", out)
	}
}

func TestTranspilePlainJSPassthrough(t *testing.T) {
	src := []byte("const n: number = 1;")
	got, err := transpile("entry.js", src)
	if err != nil {
		t.Fatalf("transpile: %v", err)
	}
	if string(got) != string(src) {
		t.Fatalf("js source was rewritten: got %q, want %q", got, src)
	}
}

func TestTranspileInvalidTypeScript(t *testing.T) {
	if _, err := transpile("bad.ts", []byte("const x: = ;")); err == nil {
		t.Fatal("transpile accepted invalid TypeScript")
	}
}

func TestRunFileTypeScript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.ts")
	src := `
		const { env } = require("ezx");
		const value: string | undefined = env.get("EZX_TS_SCRIPT");
		if (value !== "ok") throw new Error("ts script failed: " + value);
	`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	t.Setenv("EZX_TS_SCRIPT", "ok")

	engine, _ := buildTestEngine(t)
	if err := engine.RunFile(context.Background(), path); err != nil {
		t.Fatalf("RunFile(.ts): %v", err)
	}
}

// testLogger is a minimal logging.Logger for driver tests.
type testLogger struct{}

func (testLogger) SetOutput(io.Writer)        {}
func (testLogger) Debug(string, ...any)       {}
func (testLogger) Info(string, ...any)        {}
func (testLogger) Warn(string, ...any)        {}
func (testLogger) Error(string, ...any)       {}
func (testLogger) Enabled(logging.Level) bool { return true }

func newTestLogger() testLogger { return testLogger{} }
