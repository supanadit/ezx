package domain

import "time"

// RestartMode enumerates the restart policy for a process.
type RestartMode string

// RestartPolicy controls whether and how a failed process is restarted.
type RestartPolicy struct {
	// Mode selects the restart behavior.
	Mode RestartMode
	// MaxRetries caps consecutive restarts; <=0 means unlimited.
	MaxRetries int
	// Backoff is the initial delay between restarts.
	Backoff time.Duration
}

const (
	// RestartNever never restarts a failed process (default).
	RestartNever RestartMode = "never"
	// RestartAlways restarts regardless of exit code.
	RestartAlways RestartMode = "always"
	// RestartOnFailure restarts only when the exit code is non-zero.
	RestartOnFailure RestartMode = "on-failure"
)
