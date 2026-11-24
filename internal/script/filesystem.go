// filesystem.go — ezx.fs: filesystem helpers for scripts. It enables the
// container-entrypoint patterns the official docker entrypoints rely on —
// first-run detection (PG_VERSION exists), directory permission setup
// (chmod/chown -R), and init-script enumeration (readDir/glob).
package script

import (
	"os"

	"github.com/supanadit/ezx/pkg/fsx"
)

// FilesystemService is the consumer-owned port for filesystem work (R10).
type FilesystemService interface {
	Stat(path string) (*fsx.FSInfo, error)
	Exists(path string) bool
	Mkdir(path string, perm os.FileMode) error
	MkdirAll(path string, perm os.FileMode) error
	Chmod(path string, perm os.FileMode) error
	ChmodRecursive(path string, perm os.FileMode) error
	Chown(path, owner string) error
	ChownRecursive(path, owner string) error
	ReadDir(path string) ([]string, error)
	Glob(pattern string) ([]string, error)
	Remove(path string) error
	RemoveAll(path string) error
	Symlink(target, newpath string) error
	Realpath(path string) (string, error)
	TempFile(dir, pattern string) (string, error)
	TempDir(dir, pattern string) (string, error)
	Umask(mask int) int
	Rename(oldPath, newPath string) error
	Which(cmd string) bool
	Write(path, content string, perm os.FileMode, owner string) (string, error)
	EnsureDir(path string, perm os.FileMode, owner string, recursive bool) error
	Copy(src, dest string, opts fsx.CopyOptions) error
	CopyTree(src, dest string, opts fsx.CopyOptions) error
}

// FSModule exposes ezx.fs.
type FSModule struct{ svc FilesystemService }

// NewFSModule returns an FSModule backed by the given filesystem port.
func NewFSModule(svc FilesystemService) *FSModule { return &FSModule{svc: svc} }

// Stat returns info about the file or directory at path.
func (m *FSModule) Stat(path string) (*fsx.FSInfo, error) { return m.svc.Stat(path) }

// Exists reports whether the path exists (file or directory).
func (m *FSModule) Exists(path string) bool { return m.svc.Exists(path) }

// Mkdir creates a directory with the given permission bits (e.g. 0o700).
func (m *FSModule) Mkdir(path string, perm uint32) error {
	return m.svc.Mkdir(path, os.FileMode(perm))
}

// MkdirAll creates a directory and any missing parents with the given bits.
func (m *FSModule) MkdirAll(path string, perm uint32) error {
	return m.svc.MkdirAll(path, os.FileMode(perm))
}

// Chmod changes the permission bits of a path (e.g. 0o700).
func (m *FSModule) Chmod(path string, perm uint32) error {
	return m.svc.Chmod(path, os.FileMode(perm))
}

// ChmodRecursive recursively changes permission bits beneath path.
func (m *FSModule) ChmodRecursive(path string, perm uint32) error {
	return m.svc.ChmodRecursive(path, os.FileMode(perm))
}

// Chown changes the ownership of a path from "user:group" or "user".
func (m *FSModule) Chown(path, owner string) error { return m.svc.Chown(path, owner) }

// ChownRecursive recursively changes ownership beneath path.
func (m *FSModule) ChownRecursive(path, owner string) error { return m.svc.ChownRecursive(path, owner) }

// ReadDir returns the sorted names of entries directly under path.
func (m *FSModule) ReadDir(path string) ([]string, error) { return m.svc.ReadDir(path) }

// Glob returns the names of paths matching pattern, sorted.
func (m *FSModule) Glob(pattern string) ([]string, error) { return m.svc.Glob(pattern) }

// Remove removes a single file or empty directory.
func (m *FSModule) Remove(path string) error { return m.svc.Remove(path) }

// RemoveAll removes path and everything beneath it.
func (m *FSModule) RemoveAll(path string) error { return m.svc.RemoveAll(path) }

// Symlink creates a symbolic link named newpath pointing to target.
func (m *FSModule) Symlink(target, newpath string) error { return m.svc.Symlink(target, newpath) }

// Realpath resolves symlinks and returns the canonical absolute path.
func (m *FSModule) Realpath(path string) (string, error) { return m.svc.Realpath(path) }

// TempFile creates a temporary file with the given pattern (dir optional).
func (m *FSModule) TempFile(dir, pattern string) (string, error) {
	return m.svc.TempFile(dir, pattern)
}

// TempDir creates a temporary directory with the given pattern (dir optional).
func (m *FSModule) TempDir(dir, pattern string) (string, error) {
	return m.svc.TempDir(dir, pattern)
}

// Umask sets the process umask and returns the previous umask.
func (m *FSModule) Umask(mask int) int { return m.svc.Umask(mask) }

// Rename renames (or moves) a path.
func (m *FSModule) Rename(oldPath, newPath string) error { return m.svc.Rename(oldPath, newPath) }

// writeOpts holds optional mode/owner for fs.write and fs.ensureDir.
type writeOpts struct {
	// Mode is the permission bits to apply (e.g. 0o600).
	Mode uint32
	// Owner is a "user:group" or "user" chown target.
	Owner string
	// Recursive controls whether chown applies recursively (ensureDir only).
	Recursive *bool
}

// Write writes content to path, creating/overwriting it and any missing parent
// directories. With opts, it chmods to opts.Mode and chowns to opts.Owner after
// writing.
func (m *FSModule) Write(path, content string, opts ...writeOpts) (string, error) {
	perm := os.FileMode(0o644)
	var o writeOpts
	if len(opts) > 0 {
		o = opts[0]
		if o.Mode != 0 {
			perm = os.FileMode(o.Mode)
		}
	}
	return m.svc.Write(path, content, perm, o.Owner)
}

// EnsureDir creates a directory (with parents) at path, applies opts.Mode, and
// optionally chowns (recursively by default).
func (m *FSModule) EnsureDir(path string, opts ...writeOpts) error {
	perm := os.FileMode(0o755)
	var o writeOpts
	if len(opts) > 0 {
		o = opts[0]
		if o.Mode != 0 {
			perm = os.FileMode(o.Mode)
		}
	}
	recursive := true
	if o.Recursive != nil {
		recursive = *o.Recursive
	}
	return m.svc.EnsureDir(path, perm, o.Owner, recursive)
}

// copyOpts holds options for fs.copy and fs.copyTree. Overwrite is a *bool so
// the default (true, matching cp) applies when the option is omitted.
type copyOpts struct {
	// Overwrite replaces existing dest entries; default true.
	Overwrite *bool
	// Dereference copies the targets of symlinks instead of recreating them.
	Dereference bool
	// PreserveOwner copies uid/gid from source entries; best-effort.
	PreserveOwner bool
}

func (o copyOpts) options() fsx.CopyOptions {
	co := fsx.CopyOptions{Overwrite: true}
	if o.Overwrite != nil {
		co.Overwrite = *o.Overwrite
	}
	co.Dereference = o.Dereference
	co.PreserveOwner = o.PreserveOwner
	return co
}

// Copy copies src (file or directory) to dest. Directories are copied
// recursively with modes preserved (cp -a style). Symlinks are recreated by
// default; pass { dereference: true } to follow them. Existing dest entries
// are replaced unless { overwrite: false }.
func (m *FSModule) Copy(src, dest string, opts ...copyOpts) error {
	var o copyOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return m.svc.Copy(src, dest, o.options())
}

// CopyTree copies the directory src into dest recursively.
func (m *FSModule) CopyTree(src, dest string, opts ...copyOpts) error {
	var o copyOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	return m.svc.CopyTree(src, dest, o.options())
}

// Which reports whether cmd resolves on PATH (command -v).
func (m *FSModule) Which(cmd string) bool { return m.svc.Which(cmd) }
