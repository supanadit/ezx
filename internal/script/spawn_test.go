package script

import (
	"context"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/supanadit/ezx/domain"
)

// fakeHandle is a ProcessHandle double: it reports a fixed exit code/output and
// records signal/kill calls. Real process mechanics (spawn, exit codes, signal
// delivery) are the posix adapter's tests; this locks the channel wrapper.
type fakeHandle struct {
	code           int
	stdout, stderr string
	block          bool // Wait blocks until finish is closed

	mu       sync.Mutex
	signaled bool
	sig      os.Signal
	killed   bool

	finish chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newFakeHandle(code int, stdout, stderr string) *fakeHandle {
	return &fakeHandle{code: code, stdout: stdout, stderr: stderr, finish: make(chan struct{}), done: make(chan struct{})}
}

func (h *fakeHandle) Start(context.Context, []string, domain.LogConfig) error { return nil }

func (h *fakeHandle) Wait() (int, error) {
	if h.block {
		<-h.finish
	}
	h.once.Do(func() { close(h.done) })
	return h.code, nil
}

func (h *fakeHandle) Signal(sig os.Signal) error {
	h.mu.Lock()
	h.signaled, h.sig = true, sig
	h.mu.Unlock()
	if h.block {
		h.stop()
	}
	return nil
}

func (h *fakeHandle) Kill() error {
	h.mu.Lock()
	h.killed = true
	h.mu.Unlock()
	h.stop()
	return nil
}

func (h *fakeHandle) stop() { h.onceStop() }

func (h *fakeHandle) onceStop() {
	select {
	case <-h.finish:
	default:
		close(h.finish)
	}
}

func (h *fakeHandle) PID() int                 { return 4242 }
func (h *fakeHandle) Done() <-chan struct{}    { return h.done }
func (h *fakeHandle) Output() (string, string) { return h.stdout, h.stderr }

// fakeExec records Exec calls.
func fakeExec(domain.Process, []string) error { return nil }

func fakeModule(h *fakeHandle) *ProcessModule {
	return NewProcessModule(processModuleDeps{
		ctx:     context.Background(),
		factory: func(domain.ProcessNode) ProcessHandle { return h },
		exec:    fakeExec,
	})
}

func TestProcessRunReturnsExitCode(t *testing.T) {
	m := fakeModule(newFakeHandle(3, "", ""))

	code, err := m.Run(runOpts{Process: domain.Process{BinaryPath: "/bin/sh"}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if code != 3 {
		t.Fatalf("code = %d, want 3", code)
	}
}

func TestProcessRunCheckThrowsOnNonZero(t *testing.T) {
	m := fakeModule(newFakeHandle(4, "", ""))

	_, err := m.Run(runOpts{Process: domain.Process{BinaryPath: "/bin/sh"}, Check: true})
	if err == nil {
		t.Fatal("expected error on non-zero exit with check=true")
	}
	if !strings.Contains(err.Error(), "exit") {
		t.Fatalf("error = %v, want it to mention exit", err)
	}
}

// TestProcessRunCheckOkOnZero verifies check=true on a clean exit returns 0.
func TestProcessRunCheckOkOnZero(t *testing.T) {
	m := fakeModule(newFakeHandle(0, "", ""))

	code, err := m.Run(runOpts{Process: domain.Process{BinaryPath: "/bin/true"}, Check: true})
	if err != nil {
		t.Fatalf("Run check=true on exit 0: %v", err)
	}
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
}

// TestProcessRunTimeoutKillsAndReports pins the timeout contract: an
// opts.Timeout that elapses must kill the process and surface a "timed out"
// error.
func TestProcessRunTimeoutKillsAndReports(t *testing.T) {
	h := newFakeHandle(1, "", "")
	h.block = true
	m := fakeModule(h)

	code, err := m.Run(runOpts{
		Process: domain.Process{BinaryPath: "/bin/sleep"},
		Timeout: int64(20 * time.Millisecond),
	})
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want it to report the timeout", err)
	}
	h.mu.Lock()
	killed := h.killed
	h.mu.Unlock()
	if !killed {
		t.Fatal("timed-out process was not killed")
	}
	if code == 0 {
		t.Fatalf("killed process reported exit code 0")
	}
}

// TestProcessHandleCancelSignalsNotKills pins the spawn cancellation contract:
// cancelling the module context interrupts a spawned process with a catchable
// signal, never SIGKILL.
func TestProcessHandleCancelSignalsNotKills(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := newFakeHandle(0, "", "")
	h.block = true
	m := NewProcessModule(processModuleDeps{
		ctx:     ctx,
		factory: func(domain.ProcessNode) ProcessHandle { return h },
		exec:    fakeExec,
	})

	spawned := m.Spawn(domain.ProcessNode{Name: "trapper"})
	if err := spawned.Start(nil); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cancel()

	waitErr := make(chan error, 1)
	go func() {
		_, err := spawned.Wait()
		waitErr <- err
	}()
	select {
	case err := <-waitErr:
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit after cancellation")
	}
	h.mu.Lock()
	signaled, killed, sig := h.signaled, h.killed, h.sig
	h.mu.Unlock()
	if !signaled || sig != syscall.SIGTERM {
		t.Fatalf("cancellation signaled = %v (%v), want SIGTERM", signaled, sig)
	}
	if killed {
		t.Fatal("cancellation must not SIGKILL")
	}
}

func TestProcessCaptureStdout(t *testing.T) {
	m := fakeModule(newFakeHandle(0, "hello\n", ""))

	res, err := m.Capture(runOpts{Process: domain.Process{BinaryPath: "/bin/echo"}})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if res["code"] != 0 {
		t.Fatalf("code = %v, want 0", res["code"])
	}
	if res["stdout"] != "hello\n" {
		t.Fatalf("stdout = %q, want %q", res["stdout"], "hello\n")
	}
}

func TestProcessCaptureCheckThrowsWithStderr(t *testing.T) {
	m := fakeModule(newFakeHandle(2, "", "oops\n"))

	_, err := m.Capture(runOpts{
		Process: domain.Process{BinaryPath: "/bin/sh"},
		Check:   true,
	})
	if err == nil {
		t.Fatal("expected error on non-zero capture, got nil")
	}
	if !strings.Contains(err.Error(), "oops") {
		t.Fatalf("err = %v, want it to include stderr", err)
	}
}

func TestProcessShell(t *testing.T) {
	h := newFakeHandle(0, "", "")
	m := NewProcessModule(processModuleDeps{
		ctx: context.Background(),
		factory: func(n domain.ProcessNode) ProcessHandle {
			if len(n.Process.Arguments) == 2 && strings.Contains(n.Process.Arguments[1], "exit 5") {
				return newFakeHandle(5, "", "")
			}
			return h
		},
		exec: fakeExec,
	})

	code, err := m.Shell("exit 0", shellOpts{})
	if err != nil {
		t.Fatalf("Shell: %v", err)
	}
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}

	_, err = m.Shell("exit 5", shellOpts{Check: true})
	if err == nil {
		t.Fatal("Shell with check on non-zero should error")
	}
}

func TestShellQuote(t *testing.T) {
	m := NewShellModule()
	if got := m.Quote("it's a value"); got != "'it'\\''s a value'" {
		t.Fatalf("Quote = %q, want %q", got, "'it'\\''s a value'")
	}
	if got := m.Quote("plain"); got != "'plain'" {
		t.Fatalf("Quote(plain) = %q, want 'plain'", got)
	}
}

func TestProcessCaptureStreamingCallback(t *testing.T) {
	var lines []string
	m := NewProcessModule(processModuleDeps{
		ctx:     context.Background(),
		factory: func(domain.ProcessNode) ProcessHandle { return newFakeHandle(0, "a\nb", "") },
		exec:    fakeExec,
		inv:     &collectInvoker{fn: func(arg any) { lines = append(lines, arg.(string)) }},
	})

	_, err := m.Capture(runOpts{
		Process:  domain.Process{BinaryPath: "/bin/echo"},
		OnStdout: "callback",
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if len(lines) != 2 || lines[0] != "a" || lines[1] != "b" {
		t.Fatalf("callback lines = %v, want [a b]", lines)
	}
}

// collectInvoker is a minimal scriptengine.Invoker that records each arg string.
type collectInvoker struct {
	fn func(any)
}

func (c *collectInvoker) Call(fn any, args ...any) (any, error) {
	for _, a := range args {
		c.fn(a)
	}
	return nil, nil
}
