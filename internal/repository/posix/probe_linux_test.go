//go:build linux

package posix

import (
	"os"
	"os/exec"
	"testing"
)

func TestProcessRunningAndZombies(t *testing.T) {
	// Spawn a known long-running process and assert processRunning detects it
	// by its comm. Deterministic — does not depend on the test binary's name.
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	if !processRunning("sleep") {
		t.Fatalf("processRunning should detect the spawned sleep process")
	}

	// /proc must be mounted on Linux.
	if os.Getpid() <= 0 {
		t.Fatal("bad pid")
	}
	_ = zombieCount() // must not panic
}

func TestDiskFree(t *testing.T) {
	dir := t.TempDir()
	pct, mb, err := diskFree(dir)
	if err != nil {
		t.Fatalf("diskFree: %v", err)
	}
	if pct < 0 || pct > 100 {
		t.Fatalf("free percent = %d, want 0-100", pct)
	}
	if mb < 0 {
		t.Fatalf("free MB = %d, want >= 0", mb)
	}
}

func TestIsNumeric(t *testing.T) {
	for _, s := range []string{"1", "12345", "999999"} {
		if !isNumeric(s) {
			t.Errorf("isNumeric(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "self", "12a", "a12", "12.4", " 12"} {
		if isNumeric(s) {
			t.Errorf("isNumeric(%q) = true, want false", s)
		}
	}
}
