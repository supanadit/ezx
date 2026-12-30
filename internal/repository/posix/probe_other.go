//go:build !linux

package posix

// diskFree is unsupported on non-Linux platforms.
func diskFree(path string) (percent, mb int, err error) { return 0, 0, nil }

// processRunning is unsupported on non-Linux platforms.
func processRunning(name string) bool { return false }

// zombieCount is unsupported on non-Linux platforms.
func zombieCount() int { return 0 }
