// Package signals maps signal names ("SIGUSR1", "USR1", "10") to os.Signal.
package signals

import (
	"os"
	"syscall"
)

// ForwardSet is the default set of signals relayed to a child process group
// when a node opts into full forwarding. It mirrors dumb-init/tini semantics.
var ForwardSet = []os.Signal{
	syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP,
	syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH,
}

// Parse resolves a signal name or numeric string to an os.Signal.
func Parse(name string) (os.Signal, bool) {
	switch name {
	case "SIGTERM", "TERM", "15":
		return syscall.SIGTERM, true
	case "SIGINT", "INT", "2":
		return syscall.SIGINT, true
	case "SIGHUP", "HUP", "1":
		return syscall.SIGHUP, true
	case "SIGQUIT", "QUIT", "3":
		return syscall.SIGQUIT, true
	case "SIGKILL", "KILL", "9":
		return syscall.SIGKILL, true
	case "SIGUSR1", "USR1", "10":
		return syscall.SIGUSR1, true
	case "SIGUSR2", "USR2", "12":
		return syscall.SIGUSR2, true
	case "SIGWINCH", "WINCH", "28":
		return syscall.SIGWINCH, true
	default:
		return nil, false
	}
}
