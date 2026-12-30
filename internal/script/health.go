package script

import (
	"context"

	"github.com/supanadit/ezx/domain"
)

// ProbeChecker runs health and readiness checks (consumer-owned port).
type ProbeChecker interface {
	Check(ctx context.Context, p domain.Probe) (bool, error)
	DiskFreePercent(path string) (int, error)
	DiskFreeMB(path string) (int, error)
	ProcessRunning(name string) bool
	ZombieCount() int
}

// Readiness is the local Port for flipping the process readiness state. It is
// satisfied structurally by *health.Service; declared here so delivery never
// depends on a concrete service type.
type Readiness interface {
	// SetReady flips the readiness state.
	SetReady(ready bool)
	// Ready reports the current readiness state.
	Ready() bool
}

// HealthModule exposes ezx.health: setReady(true/false) drives the readiness
// state surfaced by the process-wide /readyz and /healthz endpoints. The HTTP
// server itself is owned by the app (DI), not by scripts.
type HealthModule struct {
	svc Readiness
}

// NewHealthModule returns a HealthModule backed by the given readiness port.
func NewHealthModule(svc Readiness) *HealthModule {
	return &HealthModule{svc: svc}
}

// SetReady flips the readiness state exposed by /readyz and /healthz.
func (m *HealthModule) SetReady(ready bool) {
	m.svc.SetReady(ready)
}

// Ready reports the current readiness state.
func (m *HealthModule) Ready() bool {
	return m.svc.Ready()
}

// ProbeModule exposes ezx.probe: generic health-check primitives backed by the
// Go probe engine. Scripts compose these for comprehensive container readiness
// checks (TCP/HTTP/exec connectivity, disk space, process presence, zombies).
type ProbeModule struct {
	ctx    context.Context
	probes ProbeChecker
}

// NewProbeModule returns a ProbeModule using the given context and probe port.
func NewProbeModule(ctx context.Context, probes ProbeChecker) *ProbeModule {
	return &ProbeModule{ctx: ctx, probes: probes}
}

// TCP reports whether a TCP connection to host:port succeeds.
func (m *ProbeModule) TCP(host string, port int) bool {
	ok, _ := m.probes.Check(m.ctx, domain.Probe{
		Type: domain.ProbeTypeTCP,
		TCP:  domain.TCPProbe{Host: host, Port: port},
	})
	return ok
}

// HTTP reports whether an HTTP GET to url returns an acceptable status.
// expectStatus, when non-zero, is the required status; zero accepts any 2xx.
func (m *ProbeModule) HTTP(url string, expectStatus int) bool {
	ok, _ := m.probes.Check(m.ctx, domain.Probe{
		Type: domain.ProbeTypeHTTP,
		HTTP: domain.HTTPProbe{URL: url, ExpectStatus: expectStatus},
	})
	return ok
}

// Exec reports whether the command exits 0.
func (m *ProbeModule) Exec(cmd ...string) bool {
	ok, _ := m.probes.Check(m.ctx, domain.Probe{
		Type: domain.ProbeTypeExec,
		Exec: cmd,
	})
	return ok
}

// DiskOK reports whether the mount containing path has at least minFreeMB
// free and minFreePercent free (both checked).
func (m *ProbeModule) Disk(path string, minFreePercent, minFreeMB int) bool {
	percent, err1 := m.probes.DiskFreePercent(path)
	mb, err2 := m.probes.DiskFreeMB(path)
	if err1 != nil || err2 != nil {
		return false
	}
	return percent >= minFreePercent && mb >= minFreeMB
}

// Process reports whether a process matching name is running.
func (m *ProbeModule) Process(name string) bool {
	return m.probes.ProcessRunning(name)
}

// Zombies returns the number of zombie processes.
func (m *ProbeModule) Zombies() int {
	return m.probes.ZombieCount()
}
