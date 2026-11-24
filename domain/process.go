package domain

// Process holds the configuration needed to run a program and spawn a process.
// It encapsulates the binary path, command-line arguments, environment variables, and optional working directory.
// Tradeoffs: Designed as a simple data model to avoid complexity (e.g., no validation methods here);
// extensibility is prioritized for future logic (e.g., spawning code can add checks or defaults).
// Fields are designed for optionality: slices can be nil/empty, strings default to empty (meaning "use system default" in logic).
type Process struct {
	// BinaryPath is the absolute or relative path to the executable binary.
	// Empty means "callback-only" node: no process is spawned; the node
	// completes immediately after OnStart (if set) returns. Used for oneshot
	// init tasks that are pure JS/Go callbacks, or for keepalive nodes that
	// hold the container open without running an external binary.
	BinaryPath string
	// Arguments is a slice of command-line arguments. Entries may contain ${VAR} and
	// ${VAR:-default} interpolation resolved from the environment at spawn time
	// (e.g., "--web.listen-address=:${PROMETHEUS_PORT:-9090}"). Conditional and
	// env-derived arguments belong in ArgOperations or ArgsFunc.
	Arguments []string
	// ArgOperations declaratively builds additional arguments from environment variables
	// (e.g., if-set flags, boolean toggles, comma-split lists, pattern enumeration).
	// Appended after Arguments, before ArgsFunc.
	ArgOperations []ArgOperation
	// ArgsFunc generates CLI arguments from the environment with full control. It overrides
	// ArgOperations when set and is concatenated after Arguments.
	ArgsFunc func(environ []string) ([]string, error)
	// Environment is a slice of environment variables in "KEY=VALUE" format (optional; nil or empty means inherit from parent process).
	Environment []string
	// FilterEnv removes matching environment variables by exact name from the spawned
	// process's environment (optional; nil or empty means no exact-name filtering).
	// Applied at spawn time only — file-provisioning callbacks still see the full
	// environment so they can consume vars into config files before they are stripped.
	// Entries in Environment are appended after filtering and survive.
	FilterEnv []string
	// FilterEnvPattern removes environment variables whose name matches any of the given
	// regex patterns from the spawned process's environment (optional; nil or empty means
	// no pattern filtering). An invalid pattern is a configuration error and fails the
	// spawn. Applied at spawn time only, same as FilterEnv.
	FilterEnvPattern []string
	// WorkingDir is the optional working directory (optional; empty string means use current directory).
	WorkingDir string
	// User is the user the process should run as: a name (e.g. "postgres") or a
	// numeric UID. Empty means inherit the parent process's user (the default).
	// Resolved to a syscall credential at spawn time.
	User string
	// Group is the group the process should run as: a name or numeric GID.
	// Empty means use the resolved user's primary group.
	Group string
	// Log controls how the process's stdout/stderr are routed (optional; nil means
	// inherit the parent's stdout/stderr).
	Log *LogConfig
}
