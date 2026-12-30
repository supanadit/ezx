package sobek

import (
	"testing"

	"github.com/grafana/sobek"
)

func TestLowerName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"TCP", "tcp"},   // all-caps name → fully lowercased
		{"HTTP", "http"}, // all-caps name → fully lowercased
		{"PID", "pid"},   // all-caps name → fully lowercased
		{"FS", "fs"},     // all-caps name → fully lowercased
		{"Exec", "exec"},
		{"Process", "process"},
		{"BinaryPath", "binaryPath"},
		{"TCPHost", "tCPHost"},           // acronym-boundary behavior preserved
		{"HTTPResponse", "hTTPResponse"}, // acronym-boundary behavior preserved
	}
	for _, c := range cases {
		if got := lowerName(c.in); got != c.want {
			t.Errorf("lowerName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestVMGateParked(t *testing.T) {
	g := newVMGate(sobek.New())

	isClosed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}

	// Initially executing (not parked): Parked() must be open.
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should be open before Park()")
	}

	// Extra Unpark while not parked must keep Parked() open.
	g.Unpark()
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should remain open after extra Unpark()")
	}

	// Park closes Parked() while suspended.
	g.Park()
	parkedCh := g.Parked()
	if !isClosed(parkedCh) {
		t.Fatal("Parked() should be closed while parked")
	}

	// Nested Park/Unpark keeps Parked() closed until outermost Unpark.
	g.Park()
	g.Unpark()
	if !isClosed(g.Parked()) {
		t.Fatal("Parked() should remain closed while nested park is active")
	}

	// Outermost Unpark opens a fresh Parked() channel.
	g.Unpark()
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should be open after outermost Unpark()")
	}
}
