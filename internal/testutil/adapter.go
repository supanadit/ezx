// Package testutil exposes the OS adapter to channel and driver tests without
// making those tests import the repository layer directly.
package testutil

import (
	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/internal/repository/posix"
)

// NewAdapter returns the local OS adapter.
func NewAdapter() *posix.Adapter { return posix.NewAdapter() }

// NewProcessRepository returns a process handle for a node.
func NewProcessRepository(node domain.ProcessNode) *posix.ProcessRepository {
	return posix.NewProcessRepository(node, nil)
}
