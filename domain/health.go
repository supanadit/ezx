package domain

// HealthConfig declares the readiness gate for a ProcessNode. The HTTP server
// itself is process-wide (owned by the app), so this only carries the probe.
type HealthConfig struct {
	// ReadyProbe gates readiness: ready is true only while the probe passes.
	// If nil, readiness is driven by explicit SetReady calls.
	ReadyProbe *Probe
}
