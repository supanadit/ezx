package sobek

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	esbuild "github.com/evanw/esbuild/pkg/api"
	"github.com/grafana/sobek"
	"github.com/ohayocorp/sobek_nodejs/require"
	"github.com/supanadit/ezx/pkg/scriptengine"
)

// Engine implements the scriptengine.Engine Port using sobek. It binds host modules
// from the registry into each fresh JS runtime and exposes callback support
// to them via scriptengine.Binder.
type Engine struct {
	registry *scriptengine.Registry
}

// NewEngine returns an Engine backed by the given module registry.
func NewEngine(registry *scriptengine.Registry) *Engine {
	return &Engine{registry: registry}
}

// RunFile loads and executes the JavaScript file at path. The file is
// compiled with its absolute path as the program name so relative
// require("./x.js") calls from the entry script resolve against its directory
// (sobek_nodejs/require requires the initial script name to be absolute).
func (e *Engine) RunFile(ctx context.Context, path string) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read script %q: %w", path, err)
	}
	src, err = transpile(path, src)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return e.runSource(ctx, abs, string(src))
}

var tsExtensions = []string{".ts", ".mts", ".cts", ".tsx"}

func isTypeScript(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts", ".mts", ".cts", ".tsx":
		return true
	default:
		return false
	}
}

func isRegularFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// resolveModulePath extends require.DefaultPathResolver with TypeScript module
// resolution: extensionless imports (`./helper`), NodeNext `.js` specifiers
// (`./helper.js` → `./helper.ts`), and directory `index.ts` fallbacks.
func resolveModulePath(base, name string) string {
	p := require.DefaultPathResolver(base, name)
	if isRegularFile(p) {
		return p
	}
	if strings.HasSuffix(p, ".js") {
		stem := strings.TrimSuffix(p, ".js")
		for _, ext := range tsExtensions {
			if isRegularFile(stem + ext) {
				return stem + ext
			}
		}
		return p
	}
	if filepath.Ext(p) == "" && !isRegularFile(p+".js") && !isRegularFile(p+".json") {
		for _, ext := range tsExtensions {
			if isRegularFile(p + ext) {
				return p + ext
			}
		}
	}
	return p
}

// loadModuleSource reads a required module from disk and transpiles TypeScript
// files to CommonJS so multi-file .ts bootstrap scripts work via require/import.
func loadModuleSource(filename string) ([]byte, error) {
	src, err := require.DefaultSourceLoader(filename)
	if err != nil {
		return nil, err
	}
	return transpile(filename, src)
}

// transpile strips TypeScript syntax and converts ESM import/export statements
// to CommonJS for .ts/.tsx entrypoints and imported modules. Plain JS passes
// through untouched. esbuild strips types without type-checking; type errors
// are checked out-of-band with tsc against ezx.d.ts.
func transpile(path string, src []byte) ([]byte, error) {
	var loader esbuild.Loader
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts", ".mts", ".cts":
		loader = esbuild.LoaderTS
	case ".tsx":
		loader = esbuild.LoaderTSX
	default:
		return src, nil
	}
	out := esbuild.Transform(string(src), esbuild.TransformOptions{
		Loader:     loader,
		Format:     esbuild.FormatCommonJS,
		Target:     esbuild.ES2022,
		Sourcefile: path,
		Sourcemap:  esbuild.SourceMapInline,
	})
	if len(out.Errors) > 0 {
		return nil, fmt.Errorf("transpile %q: %s", path,
			strings.Join(esbuild.FormatMessages(out.Errors, esbuild.FormatMessagesOptions{}), "; "))
	}
	return out.Code, nil
}

// RunString loads and executes JavaScript source from a string. Imports of
// registered host modules resolve via the sobek_nodejs require registry. The
// source name is empty, so relative require() from a RunString entry resolves
// against the current directory; use RunFile for multi-file scripts.
func (e *Engine) RunString(ctx context.Context, source string) error {
	return e.runSource(ctx, "", source)
}

// vmBinder is the scriptengine.Binder implementation handed to ModuleLoaders while
// host modules are bound into a fresh VM. gate is shared by every binder of
// that VM, so all callback paths (lifecycle callbacks, scheduler ticks, HTTP
// routes, streaming handlers) serialize through one gate.
type vmBinder struct {
	vm   *sobek.Runtime
	gate *vmGate
}

// Invoker returns a callback invoker bound to this VM.
func (b vmBinder) Invoker() scriptengine.Invoker { return b.gate }

// Gate returns the script-entry gate bound to this VM. Host modules park
// through it around blocking calls so callbacks can be admitted safely.
func (b vmBinder) Gate() scriptengine.Gate { return b.gate }

// vmGate is the sobek adapter's scriptengine.Gate: it admits a callback only
// while the script is parked in a blocking host call (when lifecycle and
// scheduler callbacks fire) and refuses it while the script frame is live.
// entry serializes admitted callbacks; it is deliberately non-reentrant, so
// callbacks must stay short (best-effort deliveries use TryCall).
type vmGate struct {
	vm *sobek.Runtime

	gateCh chan struct{} // closed while parked (callbacks admitted)
	entry  sync.Mutex    // admits one callback at a time

	mu       sync.Mutex
	parkN    int // nesting depth of Park/Unpark
	inFlight int // callbacks currently inside the VM
	idle     *sync.Cond
}

func newVMGate(vm *sobek.Runtime) *vmGate {
	g := &vmGate{
		vm:     vm,
		gateCh: make(chan struct{}),
	}
	g.idle = sync.NewCond(&g.mu)
	return g
}

// Park declares the script suspended in a blocking host call, opening the
// callback window. It is called by the script goroutine only, and nests with
// Unpark.
func (g *vmGate) Park() {
	g.mu.Lock()
	g.parkN++
	if g.parkN == 1 {
		close(g.gateCh)
	}
	g.mu.Unlock()
}

// Unpark resumes the script. The outermost Unpark closes the callback window,
// then waits for any in-flight callback to leave the VM before returning, so a
// script frame never resumes while a callback is still executing.
func (g *vmGate) Unpark() {
	g.mu.Lock()
	if g.parkN == 0 {
		g.mu.Unlock()
		return
	}
	g.parkN--
	if g.parkN == 0 {
		g.gateCh = make(chan struct{})
		for g.inFlight > 0 {
			g.idle.Wait()
		}
	}
	g.mu.Unlock()
}

// Parked returns a channel closed while the script is parked, i.e. while
// callbacks are admitted.
func (g *vmGate) Parked() <-chan struct{} {
	g.mu.Lock()
	ch := g.gateCh
	g.mu.Unlock()
	return ch
}

// Call invokes fn inside the VM. It refuses with scriptengine.ErrNotParked when the
// script is not parked (entering then would race a live script frame), and
// otherwise serializes with any other callback.
func (g *vmGate) Call(fn any, args ...any) (any, error) {
	if !g.isParked() {
		return nil, scriptengine.ErrNotParked
	}
	g.entry.Lock()
	defer g.entry.Unlock()

	// Unpark may have resumed the script while we waited for entry.
	if !g.isParked() {
		return nil, scriptengine.ErrNotParked
	}
	return g.enter(fn, args...)
}

// TryCall is the non-blocking variant of Call: it returns scriptengine.ErrNotParked
// when the script is not parked or another callback is currently inside the
// VM, instead of waiting. Best-effort deliveries (process.run's onStdout/
// onStderr lines) use it so they never block or re-enter the VM.
func (g *vmGate) TryCall(fn any, args ...any) (any, error) {
	if !g.isParked() {
		return nil, scriptengine.ErrNotParked
	}
	if !g.entry.TryLock() {
		return nil, scriptengine.ErrNotParked
	}
	defer g.entry.Unlock()
	if !g.isParked() {
		return nil, scriptengine.ErrNotParked
	}
	return g.enter(fn, args...)
}

// enter runs fn inside the VM, tracked so Unpark can wait for it to finish.
func (g *vmGate) enter(fn any, args ...any) (any, error) {
	g.mu.Lock()
	g.inFlight++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.idle.Broadcast()
		g.mu.Unlock()
	}()
	return invoke(g.vm, fn, args...)
}

// Do runs fn inside the callback window, serialized with other callbacks, and
// reports whether it ran. It returns false instead of blocking when the script
// is running.
func (g *vmGate) Do(fn func()) bool {
	if fn == nil {
		return false
	}
	if !g.isParked() {
		return false
	}
	// Bounded wait: an admitted callback never waits on the script goroutine.
	g.entry.Lock()
	defer g.entry.Unlock()

	// Unpark may have resumed the script while we waited for entry.
	if !g.isParked() {
		return false
	}
	g.mu.Lock()
	g.inFlight++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.idle.Broadcast()
		g.mu.Unlock()
	}()
	fn()
	return true
}

// isParked reports whether the script is currently suspended.
func (g *vmGate) isParked() bool {
	g.mu.Lock()
	parked := g.parkN > 0
	g.mu.Unlock()
	return parked
}

// runSource executes source on a fresh sobek runtime named name, registering
// the host modules and wiring context cancellation. Callbacks are admitted only
// while the script parks inside a blocking host call (see scriptengine.Gate).
func (e *Engine) runSource(ctx context.Context, name, source string) error {
	vm := sobek.New()
	vm.SetFieldNameMapper(newFieldNameMapper())

	// require("ezx") resolves to the registered host modules, and relative
	// require()/import calls resolve and transpile .ts/.tsx files too.
	registry := require.NewRegistry(
		require.WithGlobalFolders(),
		require.WithPathResolver(resolveModulePath),
		require.WithLoader(loadModuleSource),
	)
	registry.Enable(vm)
	if isTypeScript(name) {
		exports := vm.NewObject()
		mod := vm.NewObject()
		_ = mod.Set("exports", exports)
		_ = vm.Set("module", mod)
		_ = vm.Set("exports", exports)
	}
	gate := newVMGate(vm)
	binder := vmBinder{vm: vm, gate: gate}
	for name, loader := range e.registry.Modules() {
		n := name
		l := loader
		registry.RegisterNativeModule(n, func(rt *sobek.Runtime, mod *sobek.Object) {
			mod.Set("exports", l(binder))
		})
	}

	// Interrupt a runaway script on context cancellation, but never while it is
	// parked in a blocking host call: sobek's Interrupt is not park-aware, so it
	// would unwind that call and turn a clean SIGTERM chain drain into "run
	// script: context cancelled" (exit 1). A parked script hands cancellation
	// to the host call; only a genuinely running script is interrupted.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if gate.isParked() {
				return
			}
			vm.Interrupt("context cancelled")
		case <-done:
		}
	}()
	defer close(done)

	prg, err := sobek.Compile(name, source, false)
	if err != nil {
		return fmt.Errorf("compile script: %w", err)
	}
	if _, err := vm.RunProgram(prg); err != nil {
		return fmt.Errorf("run script: %w", err)
	}
	return nil
}
