// Package archive creates and extracts tar, tar.gz, tar.zst and zip archives
// using only the Go standard library.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CreateOptions controls ArchiveCreate.
type CreateOptions struct {
	// BaseDir, when set, is stripped from source paths when computing entry
	// names (paths below baseDir become relative to it).
	BaseDir string
}

// ArchiveSource is one entry added to an archive: either a plain path (entry
// name derived from the path) or { Source, Dest } for an explicit entry name.
type ArchiveSource struct {
	// Source is the filesystem path to archive.
	Source string
	// Dest is the entry name inside the archive; empty derives it from Source
	// (relative to CreateOptions.BaseDir when set).
	Dest string
}

// ArchiveCreate creates an archive at path from sources. Format is detected
// from the destination extension. Directories are added recursively.
func ArchiveCreate(path string, sources []ArchiveSource, opts CreateOptions) error {
	format := DetectFormat(path)
	if format == ArchiveUnknown || format == ArchiveGz {
		return fmt.Errorf("archive: unsupported create format for %q (want .tar, .tar.gz/.tgz, .zip)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}

	// tar writer owns the stream it wraps (closed via explicit Close).
	switch format {
	case ArchiveTarGz:
		gw := gzip.NewWriter(out)
		if err := writeTarStream(gw, sources, opts); err != nil {
			_ = out.Close()
			return err
		}
		if err := gw.Close(); err != nil {
			_ = out.Close()
			return err
		}
	case ArchiveTar:
		if err := writeTarStream(out, sources, opts); err != nil {
			_ = out.Close()
			return err
		}
	case ArchiveZip:
		zw := zip.NewWriter(out)
		if err := writeZipStream(zw, sources, opts); err != nil {
			_ = out.Close()
			return err
		}
		if err := zw.Close(); err != nil {
			_ = out.Close()
			return err
		}
	}
	return out.Close()
}

func writeTarStream(w io.Writer, sources []ArchiveSource, opts CreateOptions) error {
	tw := tar.NewWriter(w)
	for _, src := range sources {
		if src.Source == "" {
			return fmt.Errorf("archive: entry requires source")
		}
		name := src.Dest
		if name == "" {
			name = deriveEntryName(src.Source, opts.BaseDir)
		}
		if err := addTarEntry(tw, src.Source, name); err != nil {
			return err
		}
	}
	return tw.Close()
}

func writeZipStream(zw *zip.Writer, sources []ArchiveSource, opts CreateOptions) error {
	for _, src := range sources {
		if src.Source == "" {
			return fmt.Errorf("archive: entry requires source")
		}
		name := src.Dest
		if name == "" {
			name = deriveEntryName(src.Source, opts.BaseDir)
		}
		if err := addZipEntry(zw, src.Source, name); err != nil {
			return err
		}
	}
	return nil
}

// deriveEntryName computes the archive entry name for a source path: relative
// to BaseDir when set, otherwise the cleaned path.
func deriveEntryName(source, baseDir string) string {
	if baseDir != "" {
		if rel, err := filepath.Rel(baseDir, source); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Clean(source))
}

func addTarEntry(tw *tar.Writer, source, name string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return addTarDir(tw, source, name)
	}
	return addTarFile(tw, source, name, info)
}

func addTarDir(tw *tar.Writer, source, name string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(source, path)
		if relErr != nil {
			return relErr
		}
		entryName := name
		if rel != "." {
			entryName = filepath.ToSlash(filepath.Join(name, rel))
		}
		if info.IsDir() {
			return tw.WriteHeader(&tar.Header{
				Name:     entryName,
				Mode:     int64(info.Mode().Perm()),
				Typeflag: tar.TypeDir,
				ModTime:  info.ModTime(),
			})
		}
		return addTarFile(tw, path, entryName, info)
	})
}

func addTarFile(tw *tar.Writer, source, name string, info os.FileInfo) error {
	hdr := &tar.Header{
		Name:     name,
		Mode:     int64(info.Mode().Perm()),
		Size:     info.Size(),
		ModTime:  info.ModTime(),
		Typeflag: tar.TypeReg,
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		hdr.Typeflag = tar.TypeSymlink
		hdr.Linkname = target
		hdr.Size = 0
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if hdr.Typeflag != tar.TypeReg {
		return nil
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

func addZipEntry(zw *zip.Writer, source, name string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return addZipDir(zw, source, name)
	}
	return addZipFile(zw, source, name)
}

func addZipDir(zw *zip.Writer, source, name string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(source, path)
		if relErr != nil {
			return relErr
		}
		entryName := name
		if rel != "." {
			entryName = filepath.ToSlash(filepath.Join(name, rel))
		}
		if info.IsDir() {
			if !strings.HasSuffix(entryName, "/") {
				entryName += "/"
			}
			_, err := zw.Create(entryName)
			return err
		}
		return addZipFile(zw, path, entryName)
	})
}

func addZipFile(zw *zip.Writer, source, name string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(target))
		return err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = name
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}
