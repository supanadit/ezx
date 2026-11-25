package script

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/scriptengine"
)

// ProcessHandle is the consumer-owned port for one node's process handle.
type ProcessHandle interface {
	Start(ctx context.Context, env []string, lc domain.LogConfig) error
	Wait() (int, error)
	Signal(sig os.Signal) error
	Kill() error
	PID() int
	Done() <-chan struct{}
	Output() (stdout, stderr string)
}

// ProcessModule exposes ezx.process: spawn a process and get a handle, plus the
// run/capture/shell one-shot helpers.
type ProcessModule struct {
	ctx     context.Context
	factory func(node domain.ProcessNode) ProcessHandle
	exec    func(p domain.Process, env []string) error
	inv     scriptengine.Invoker
	gate    scriptengine.Gate
}

// NewProcessModule returns a ProcessModule; inv and gate may be nil.
type processModuleDeps struct {
	ctx     context.Context
	factory func(node domain.ProcessNode) ProcessHandle
	exec    func(p domain.Process, env []string) error
	inv     scriptengine.Invoker
	gate    scriptengine.Gate
}

func NewProcessModule(d processModuleDeps) *ProcessModule {
	return &ProcessModule{ctx: d.ctx, factory: d.factory, exec: d.exec, inv: d.inv, gate: d.gate}
}

// Spawn launches a process and returns a script-visible handle.
func (m *ProcessModule) Spawn(node domain.ProcessNode) *SpawnedProcess {
	repo := m.factory(node)
	return &SpawnedProcess{ctx: m.ctx, repo: repo}
}

// SpawnedProcess is the script-visible handle.
type SpawnedProcess struct {
	ctx        context.Context
	repo       ProcessHandle
	cancelOnce sync.Once
	cancelDone chan struct{}
}

// Exec replaces the current process image (PID 1); it never returns on success.
func (m *ProcessModule) Exec(node domain.ProcessNode) error {
	return m.exec(node.Process, os.Environ())
}

// Start launches the process (idempotent) and watches cancellation.
func (h *SpawnedProcess) Start(env []string) error {
	if err := h.repo.Start(h.ctx, env, domain.LogConfig{
		Stdout: domain.LogDestStdout,
		Stderr: domain.LogDestStderr,
	}); err != nil {
		return err
	}
	h.cancelOnce.Do(func() {
		h.cancelDone = make(chan struct{})
		go h.watchCancel()
	})
	return nil
}

// watchCancel signals the process on cancellation; it never escalates to SIGKILL.
func (h *SpawnedProcess) watchCancel() {
	defer close(h.cancelDone)
	select {
	case <-h.ctx.Done():
		_ = h.repo.Signal(syscall.SIGTERM)
	case <-h.repo.Done():
	}
}

// Wait blocks until the process exits and returns its exit code.
func (h *SpawnedProcess) Wait() (int, error) {
	code, err := h.repo.Wait()
	if h.cancelDone != nil {
		<-h.cancelDone
	}
	return code, err
}

// Signal sends a signal to the process by name (SIGTERM, SIGINT, SIGKILL...).
func (h *SpawnedProcess) Signal(name string) error {
	sig, ok := parseSignal(name)
	if !ok {
		return nil
	}
	return h.repo.Signal(sig)
}

// Kill force-terminates the process.
func (h *SpawnedProcess) Kill() error {
	return h.repo.Kill()
}

// PID returns the running process's PID, or 0 if not started.
func (h *SpawnedProcess) PID() int {
	return h.repo.PID()
}

func parseSignal(name string) (os.Signal, bool) {
	switch name {
	case "SIGTERM", "TERM", "15":
		return syscall.SIGTERM, true
	case "SIGINT", "INT", "2":
		return syscall.SIGINT, true
	case "SIGKILL", "KILL", "9":
		return syscall.SIGKILL, true
	case "SIGQUIT", "QUIT":
		return syscall.SIGQUIT, true
	case "SIGHUP", "HUP":
		return syscall.SIGHUP, true
	default:
		return nil, false
	}
}

// runOpts is the JS options shape for process.run/capture.
type runOpts struct {
	Name     string
	Process  domain.Process
	OnStdout any
	OnStderr any
	// Timeout bounds the process lifetime in nanoseconds (0 = no bound).
	Timeout int64
	Check   bool
}

// Run executes a one-shot process with inherited output; Check errors on non-zero.
func (m *ProcessModule) Run(opts runOpts) (int, error) {
	lc := domain.LogConfig{Stdout: domain.LogDestStdout, Stderr: domain.LogDestStderr}
	code, _, _, err := m.oneshot(opts, lc)
	if err != nil {
		return code, err
	}
	if opts.Check && code != 0 {
		return code, fmt.Errorf("process %q exited with code %d", opts.Process.BinaryPath, code)
	}
	return code, nil
}

// Capture executes a one-shot process and returns { code, stdout, stderr }.
func (m *ProcessModule) Capture(opts runOpts) (map[string]any, error) {
	lc := domain.LogConfig{Stdout: domain.LogDestCapture, Stderr: domain.LogDestCapture}
	code, stdout, stderr, err := m.oneshot(opts, lc)
	if err != nil {
		return nil, err
	}
	if opts.Check && code != 0 {
		return nil, fmt.Errorf("process %q exited with code %d: %s", opts.Process.BinaryPath, code, stderr)
	}
	return map[string]any{"code": code, "stdout": stdout, "stderr": stderr}, nil
}

// Shell runs an explicit /bin/sh -c command and returns its exit code.
func (m *ProcessModule) Shell(cmd string, opts shellOpts) (int, error) {
	p := domain.Process{
		BinaryPath:       "/bin/sh",
		Arguments:        []string{"-c", cmd},
		User:             opts.User,
		Group:            opts.Group,
		WorkingDir:       opts.WorkingDir,
		Environment:      opts.Env,
		FilterEnv:        opts.FilterEnv,
		FilterEnvPattern: opts.FilterEnvPattern,
	}
	lc := domain.LogConfig{Stdout: domain.LogDestStdout, Stderr: domain.LogDestStderr}
	code, _, _, err := m.oneshot(runOpts{Name: opts.Name, Process: p}, lc)
	if err != nil {
		return code, err
	}
	if opts.Check && code != 0 {
		return code, fmt.Errorf("shell command exited with code %d", code)
	}
	return code, nil
}

// shellOpts holds the options for process.shell.
type shellOpts struct {
	Name             string
	User             string
	Group            string
	WorkingDir       string
	Env              []string
	FilterEnv        []string
	FilterEnvPattern []string
	Check            bool
}

// oneshot spawns, waits, and returns the exit code plus captured output, then
// delivers streaming callbacks. A positive Timeout kills the process and fails
// with "timed out"; it is enforced here (not by the adapter) so a bounded
// one-shot never arms a ctx SIGKILL watcher that would pre-empt cooperative
// drain. While blocked it parks the engine so the callbacks may enter the VM.
func (m *ProcessModule) oneshot(opts runOpts, lc domain.LogConfig) (code int, stdout, stderr string, err error) {
	node := domain.ProcessNode{Name: opts.Name, Process: opts.Process}
	proc := m.factory(node)

	if err := proc.Start(m.ctx, os.Environ(), lc); err != nil {
		return -1, "", "", err
	}

	// Watchdog exits on Done() or after killing, so it never leaks; timedOut is
	// read only after the wait completes.
	timedOut := false
	var timedOutMu sync.Mutex
	if opts.Timeout > 0 {
		go func() {
			timer := time.NewTimer(time.Duration(opts.Timeout))
			defer timer.Stop()
			select {
			case <-timer.C:
				timedOutMu.Lock()
				timedOut = true
				timedOutMu.Unlock()
				_ = proc.Kill()
			case <-proc.Done():
			}
		}()
	}

	if m.gate != nil {
		m.gate.Park()
	}
	code, err = proc.Wait()
	if m.gate != nil {
		m.gate.Unpark()
	}
	timedOutMu.Lock()
	overtime := timedOut
	timedOutMu.Unlock()
	if overtime {
		return code, "", "", fmt.Errorf("process %q timed out", opts.Process.BinaryPath)
	}
	if err != nil {
		return code, "", "", err
	}
	if lc.Stdout == domain.LogDestCapture {
		stdout, stderr = proc.Output()
		scriptengine.DeliverLines(m.inv, opts.OnStdout, stdout)
		scriptengine.DeliverLines(m.inv, opts.OnStderr, stderr)
	}
	return code, stdout, stderr, nil
}

// Sleep blocks the script for the given nanoseconds, parking the engine.
func (m *ProcessModule) Sleep(ns int64) error {
	if ns < 0 {
		return fmt.Errorf("process.sleep: negative duration")
	}
	if m.gate != nil {
		m.gate.Park()
		defer m.gate.Unpark()
	}
	timer := time.NewTimer(time.Duration(ns))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
}

// ShellModule exposes ezx.shell: shell quoting helpers.
type ShellModule struct{}

// NewShellModule returns a ShellModule.
func NewShellModule() *ShellModule {
	return &ShellModule{}
}

// Quote single-quote-escapes a value for safe inclusion in a shell command. It
// wraps the value in single quotes and escapes any embedded single quote as
// '\” (the standard transform). Returns the quoted string.
func (m *ShellModule) Quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
