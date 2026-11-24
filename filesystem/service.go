// Package filesystem provides filesystem operations for the application:
// inspection, directory setup, ownership and tree copying.
package filesystem

import (
	"os"

	"github.com/supanadit/ezx/pkg/fsx"
)

// Service performs filesystem operations.
type Service struct{}

// NewService returns a filesystem Service.
func NewService() *Service { return &Service{} }

// Stat returns info about the file or directory at path.
func (s *Service) Stat(path string) (*fsx.FSInfo, error) { return fsx.Stat(path) }

// Exists reports whether the path exists.
func (s *Service) Exists(path string) bool { return fsx.Exists(path) }

// Mkdir creates a directory with the given permission bits.
func (s *Service) Mkdir(path string, perm os.FileMode) error { return fsx.Mkdir(path, perm) }

// MkdirAll creates a directory and any missing parents.
func (s *Service) MkdirAll(path string, perm os.FileMode) error { return fsx.MkdirAll(path, perm) }

// Chmod changes the permission bits of a path.
func (s *Service) Chmod(path string, perm os.FileMode) error { return fsx.Chmod(path, perm) }

// ChmodRecursive recursively changes permission bits beneath path.
func (s *Service) ChmodRecursive(path string, perm os.FileMode) error {
	return fsx.ChmodRecursive(path, perm)
}

// Chown changes the ownership of a path from "user:group" or "user".
func (s *Service) Chown(path, owner string) error { return fsx.Chown(path, owner) }

// ChownRecursive recursively changes ownership beneath path.
func (s *Service) ChownRecursive(path, owner string) error { return fsx.ChownRecursive(path, owner) }

// ReadDir returns the sorted names of entries directly under path.
func (s *Service) ReadDir(path string) ([]string, error) { return fsx.ReadDir(path) }

// Glob returns the names of paths matching pattern, sorted.
func (s *Service) Glob(pattern string) ([]string, error) { return fsx.Glob(pattern) }

// Remove removes a single file or empty directory.
func (s *Service) Remove(path string) error { return fsx.Remove(path) }

// RemoveAll removes path and everything beneath it.
func (s *Service) RemoveAll(path string) error { return fsx.RemoveAll(path) }

// Symlink creates a symbolic link named newpath pointing to target.
func (s *Service) Symlink(target, newpath string) error { return fsx.Symlink(target, newpath) }

// Realpath resolves symlinks and returns the canonical absolute path.
func (s *Service) Realpath(path string) (string, error) { return fsx.Realpath(path) }

// TempFile creates a temporary file with the given pattern.
func (s *Service) TempFile(dir, pattern string) (string, error) { return fsx.TempFile(dir, pattern) }

// TempDir creates a temporary directory with the given pattern.
func (s *Service) TempDir(dir, pattern string) (string, error) { return fsx.TempDir(dir, pattern) }

// Umask sets the process umask and returns the previous value.
func (s *Service) Umask(mask int) int { return fsx.Umask(mask) }

// Rename renames (or moves) a path.
func (s *Service) Rename(oldPath, newPath string) error { return fsx.Rename(oldPath, newPath) }

// Which reports whether cmd resolves on PATH.
func (s *Service) Which(cmd string) bool { return fsx.Which(cmd) }

// Write writes content to path, creating missing parents, then applies perm and
// the optional owner.
func (s *Service) Write(path, content string, perm os.FileMode, owner string) (string, error) {
	p, err := fsx.WriteFile(path, []byte(content), perm)
	if err != nil {
		return "", err
	}
	if err := fsx.Chmod(p, perm); err != nil {
		return "", err
	}
	if owner != "" {
		if err := fsx.Chown(p, owner); err != nil {
			return "", err
		}
	}
	return p, nil
}

// EnsureDir creates a directory with parents, applies perm, and optionally
// chowns it (recursively when recursive is true).
func (s *Service) EnsureDir(path string, perm os.FileMode, owner string, recursive bool) error {
	if err := fsx.MkdirAll(path, perm); err != nil {
		return err
	}
	if err := fsx.Chmod(path, perm); err != nil {
		return err
	}
	if owner == "" {
		return nil
	}
	if recursive {
		return fsx.ChownRecursive(path, owner)
	}
	return fsx.Chown(path, owner)
}

// Copy copies src (file or directory) to dest.
func (s *Service) Copy(src, dest string, opts fsx.CopyOptions) error {
	return fsx.Copy(src, dest, opts)
}

// CopyTree copies the directory src into dest recursively.
func (s *Service) CopyTree(src, dest string, opts fsx.CopyOptions) error {
	return fsx.CopyTree(src, dest, opts)
}
