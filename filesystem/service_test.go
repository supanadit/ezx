package filesystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFSWriteCreatesFileWithMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "file.txt")
	m := NewService()

	got, err := m.Write(path, "content", 0o600, "")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "content" {
		t.Fatalf("content = %q, want %q", string(data), "content")
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestFSEnsureDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "c")
	m := NewService()

	if err := m.EnsureDir(path, 0o700, "", true); err != nil {
		t.Fatalf("EnsureDir: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("EnsureDir did not create a directory")
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %v, want 0700", info.Mode().Perm())
	}
}

func TestFSWhich(t *testing.T) {
	m := NewService()
	if !m.Which("sh") {
		t.Fatal("Which(sh) = false, want true")
	}
	if m.Which("ezx-definitely-not-a-real-binary-xyz") {
		t.Fatal("Which(bogus) = true, want false")
	}
}
