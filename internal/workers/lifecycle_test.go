package workers

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/supanadit/ezx/domain"
)

type errSignalForwarder struct{ err error }

func (e errSignalForwarder) Resolve([]string) ([]os.Signal, error) { return nil, e.err }
func (e errSignalForwarder) StartForwarder(context.Context, int, []os.Signal) func() {
	return func() {}
}

type signalTrackingProc struct {
	mu      sync.Mutex
	signals []os.Signal
	done    chan struct{}
	once    sync.Once
}

func (p *signalTrackingProc) Start(context.Context, []string, domain.LogConfig) error { return nil }
func (p *signalTrackingProc) Wait() (int, error)                                      { <-p.done; return 0, nil }
func (p *signalTrackingProc) Kill() error                                             { p.once.Do(func() { close(p.done) }); return nil }
func (p *signalTrackingProc) PID() int                                                { return 42 }
func (p *signalTrackingProc) Done() <-chan struct{}                                   { return p.done }
func (p *signalTrackingProc) Output() (string, string)                                { return "", "" }
func (p *signalTrackingProc) Signal(sig os.Signal) error {
	p.mu.Lock()
	p.signals = append(p.signals, sig)
	p.mu.Unlock()
	p.once.Do(func() { close(p.done) })
	return nil
}

func TestInvalidForwardSignalsDrainsProcess(t *testing.T) {
	tp := &signalTrackingProc{done: make(chan struct{})}

	d := testDeps()
	d.Signals = errSignalForwarder{err: errors.New("unknown signal name: NOPE")}
	svc := NewService(
		func(node domain.ProcessNode) NodeProcess { return tp },
		&fakeLogger{},
		nil,
		d,
	)

	noExec := false
	chain := domain.ProcessChain{
		ExecDefault: &noExec,
		Nodes: []domain.ProcessNode{{
			Name:           "app",
			Process:        domain.Process{BinaryPath: "/bin/sleep"},
			ForwardSignals: []string{"NOPE"},
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := svc.Run(ctx, chain)
	if err == nil {
		t.Fatal("expected error for invalid ForwardSignals")
	}
	tp.mu.Lock()
	sigCount := len(tp.signals)
	tp.mu.Unlock()
	if sigCount == 0 {
		t.Fatal("expected already-started process to be drained on invalid ForwardSignals")
	}
}
