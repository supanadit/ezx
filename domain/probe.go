package domain

import "time"

// ProbeType enumerates the kind of readiness/health check to run.
type ProbeType string

// Probe describes a readiness or health check for a ProcessNode.
// It is the declarative counterpart of the bash wait_for_*_ready loops and
// healthcheck.sh checks.
type Probe struct {
	// Type selects which check runs (exec/tcp/http). Empty defaults to exec.
	Type ProbeType
	// Any, when non-empty, is a list of probes of which at least one must pass
	// for this probe to pass (OR composition). It composes with Type but takes
	// precedence: when Any is set, Type is ignored and this probe passes when
	// any single sub-probe passes. Used for "/master OR /leader" role gates.
	Any []*Probe
	// All, when non-empty, is a list of probes of which every one must pass for
	// this probe to pass (AND composition). When All is set, Type is ignored.
	All []*Probe
	// Exec is the command (and args) to run for ProbeTypeExec.
	Exec []string
	// User is the user name or numeric UID to run an exec probe as. When empty
	// on a node's readiness/health/gate probe, the supervisor inherits the
	// node's Process.User so probes do not run as root unnecessarily.
	User string
	// Group is the optional group name or numeric GID for an exec probe.
	Group string
	// Env is a slice of "KEY=VALUE" environment entries added to the exec
	// probe's process environment (e.g. "PGPASSWORD=secret" for a psql probe).
	// Entries are appended to the inherited environment at check time.
	Env []string
	// ExecExpect, when non-empty, requires the probe's stdout to contain the
	// substring for the probe to be ready (in addition to a zero exit code).
	// This lets a command whose exit code is always zero still gate readiness,
	// e.g. psql -c "select pg_is_in_recovery()" returning "f". When
	// ExecExpectExact is set, the trimmed stdout must equal ExecExpect.
	ExecExpect string
	// ExecExpectExact, when true, requires the trimmed stdout to equal
	// ExecExpect instead of merely containing it.
	ExecExpectExact bool
	// TCP holds the dial target for ProbeTypeTCP.
	TCP TCPProbe
	// HTTP holds the request target for ProbeTypeHTTP.
	HTTP HTTPProbe
	// Interval is how long to wait between attempts.
	Interval time.Duration
	// Timeout is the per-attempt timeout.
	Timeout time.Duration
	// MaxAttempts caps how many attempts before the probe fails.
	MaxAttempts int
}

const (
	// ProbeTypeExec runs a command and considers it ready when it exits 0.
	ProbeTypeExec ProbeType = "exec"
	// ProbeTypeTCP considers the probe ready when a TCP dial succeeds.
	ProbeTypeTCP ProbeType = "tcp"
	// ProbeTypeHTTP considers the probe ready when an HTTP request returns a
	// 2xx status (or a configured expected status).
	ProbeTypeHTTP ProbeType = "http"
)

// TCPProbe is the dial target for a TCP readiness check.
type TCPProbe struct {
	Host string
	Port int
}

// HTTPProbe is the request target for an HTTP readiness check.
type HTTPProbe struct {
	URL    string
	Method string
	// ExpectStatus, when non-zero, is the required status code. When zero, any
	// 2xx status is accepted.
	ExpectStatus int
	// ExpectBody, when non-empty, requires the response body to contain this
	// substring in addition to passing the status check.
	ExpectBody string
}
