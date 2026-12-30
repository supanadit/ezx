package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteOwnedCreatesFileWithMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "file.txt")

	got, err := WriteOwned(path, "content", 0o600, "")
	if err != nil {
		t.Fatalf("WriteOwned: %v", err)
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

func TestEnsureDirOwned(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "c")

	if err := EnsureDirOwned(path, 0o700, "", true); err != nil {
		t.Fatalf("EnsureDirOwned: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("EnsureDirOwned did not create a directory")
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %v, want 0700", info.Mode().Perm())
	}
}

func TestWhich(t *testing.T) {
	if !Which("sh") {
		t.Fatal("Which(sh) = false, want true")
	}
	if Which("ezx-definitely-not-a-real-binary-xyz") {
		t.Fatal("Which(bogus) = true, want false")
	}
}
