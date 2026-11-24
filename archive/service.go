// Package archive creates and extracts archives. It is the application's
// archive use case: format detection, defaulting and entry policy on top of
// the archive library.
package archive

import (
	"github.com/supanadit/ezx/pkg/archive"
)

// Service creates and extracts archives.
type Service struct{}

// NewService returns an archive Service.
func NewService() *Service { return &Service{} }

// Extract unpacks the archive at path into dest, detecting the format from the
// filename extension. Entries escaping dest are rejected.
func (s *Service) Extract(path, dest string, opts archive.ExtractOptions) error {
	return archive.ArchiveExtract(path, dest, opts)
}

// Create writes an archive at path from the given entries, detecting the
// format from the destination extension.
func (s *Service) Create(path string, sources []archive.ArchiveSource, opts archive.CreateOptions) error {
	return archive.ArchiveCreate(path, sources, opts)
}
