//go:build !linux

package posix

// diskFreePercent is unsupported on non-Linux platforms.
func diskFreePercent(path string) (int, error) { return 0, nil }

// diskFreeMB is unsupported on non-Linux platforms.
func diskFreeMB(path string) (int, error) { return 0, nil }

// processRunning is unsupported on non-Linux platforms.
func processRunning(name string) bool { return false }

// zombieCount is unsupported on non-Linux platforms.
func zombieCount() int { return 0 }
