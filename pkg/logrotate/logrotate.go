// Package logrotate holds the contract between the supervisor and a log-file
// rotator: the supervised target a rotation pass signals.
package logrotate

import "os"

// Target is the supervised process a rotation pass sends its reopen signal to.
// The supervisor wraps the live process handle so a restart is reflected
// without restarting the watcher.
type Target interface {
	// PID returns the process's PID, or 0 when it is not running.
	PID() int
	// Signal sends a signal (e.g. USR1) to the process.
	Signal(sig os.Signal) error
}
