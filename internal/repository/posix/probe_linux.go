//go:build linux

package posix

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// diskFree returns the free-space percentage and free megabytes for the mount
// containing path from a single statfs call.
func diskFree(path string) (percent, mb int, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	if st.Blocks != 0 {
		percent = int(st.Bavail * 100 / st.Blocks)
	}
	mb = int(st.Bavail * uint64(st.Bsize) / (1024 * 1024))
	return percent, mb, nil
}

// ProcessRunning reports whether a process whose comm equals name (or contains
// it) is currently running. It scans /proc — a dependency-free ps/pgrep
// alternative for container health checks.
func processRunning(name string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() || !isNumeric(e.Name()) {
			continue
		}
		comm := readProcComm(e.Name())
		if comm == name || strings.Contains(comm, name) {
			return true
		}
	}
	return false
}

// ZombieCount returns the number of processes currently in zombie (Z) state.
func zombieCount() int {
	count := 0
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if !e.IsDir() || !isNumeric(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// Field 3 (after the comm in parens) is the process state.
		idx := bytes.LastIndexByte(data, ')')
		if idx < 0 || idx+2 >= len(data) {
			continue
		}
		state := bytes.TrimLeft(data[idx+1:], " ")
		if len(state) > 0 && state[0] == 'Z' {
			count++
		}
	}
	return count
}

// readProcComm reads the comm (executable name) of a process by PID.
func readProcComm(pid string) string {
	data, err := os.ReadFile(filepath.Join("/proc", pid, "comm"))
	if err != nil {
		return ""
	}
	line := string(data)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSuffix(line, "\r")
}

// isNumeric reports whether s is a non-empty decimal process id.
func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
