//go:build unix

package posix

import (
	"fmt"
	"os"
	"syscall"
)

// openNoFollow opens path without following a trailing symlink, preventing
// symlink-swap escalation when root ezx rotates logs inside an app-writable dir.
func openNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("refusing to operate on non-regular file %q", path)
	}
	return f, nil
}
