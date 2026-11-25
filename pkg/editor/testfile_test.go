package editor

import (
	"errors"
	"os"
	"strings"
)

// diskFile is the test File: the fluent verbs need only Read and Replace, so
// the block/insert methods are inert here. The real File is the posix adapter,
// whose tests cover every method.
type diskFile struct{ path string }

func (f diskFile) Path() string { return f.path }

func (f diskFile) Read() (string, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

func (f diskFile) ReadLines() ([]string, error) {
	s, err := f.Read()
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(strings.TrimRight(s, "\n"), "\n"), nil
}

func (f diskFile) WriteLines(lines []string) error {
	s := strings.Join(lines, "\n")
	if s != "" {
		s += "\n"
	}
	return f.Replace(s)
}

func (f diskFile) Replace(content string) error {
	return os.WriteFile(f.path, []byte(content), 0o644)
}

func (f diskFile) Append(string) error                           { return nil }
func (f diskFile) Remove(string) error                           { return nil }
func (f diskFile) Ensure(string) error                           { return nil }
func (f diskFile) Upsert(string, string) error                   { return nil }
func (f diskFile) InsertBefore(string, string) error             { return nil }
func (f diskFile) InsertAfter(string, string) error              { return nil }
func (f diskFile) ReplaceBlock(string, string, string) error     { return nil }
func (f diskFile) SetBlock(string, string, string, string) error { return nil }
