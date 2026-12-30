package signals

import (
	"syscall"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		want syscall.Signal
		ok   bool
	}{
		{"SIGTERM", syscall.SIGTERM, true},
		{"TERM", syscall.SIGTERM, true},
		{"15", syscall.SIGTERM, true},
		{"SIGINT", syscall.SIGINT, true},
		{"INT", syscall.SIGINT, true},
		{"2", syscall.SIGINT, true},
		{"SIGHUP", syscall.SIGHUP, true},
		{"HUP", syscall.SIGHUP, true},
		{"1", syscall.SIGHUP, true},
		{"SIGQUIT", syscall.SIGQUIT, true},
		{"QUIT", syscall.SIGQUIT, true},
		{"3", syscall.SIGQUIT, true},
		{"SIGKILL", syscall.SIGKILL, true},
		{"KILL", syscall.SIGKILL, true},
		{"9", syscall.SIGKILL, true},
		{"SIGUSR1", syscall.SIGUSR1, true},
		{"USR1", syscall.SIGUSR1, true},
		{"10", syscall.SIGUSR1, true},
		{"SIGUSR2", syscall.SIGUSR2, true},
		{"USR2", syscall.SIGUSR2, true},
		{"12", syscall.SIGUSR2, true},
		{"SIGWINCH", syscall.SIGWINCH, true},
		{"WINCH", syscall.SIGWINCH, true},
		{"28", syscall.SIGWINCH, true},
		{"BOGUS", 0, false},
	}
	for _, tc := range tests {
		got, ok := Parse(tc.name)
		if ok != tc.ok {
			t.Errorf("Parse(%q) ok = %v, want %v", tc.name, ok, tc.ok)
			continue
		}
		if ok && got != tc.want {
			t.Errorf("Parse(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
