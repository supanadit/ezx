package repository

// FileEditor exposes file operations to content callbacks.
type FileEditor interface {
	Path() string
	Read() (string, error)
	ReadLines() ([]string, error)
	WriteLines(lines []string) error
	Replace(content string) error
	Append(content string) error
	Remove(pattern string) error
	Ensure(line string) error
	Upsert(pattern, value string) error
	InsertBefore(pattern, content string) error
	InsertAfter(pattern, content string) error
	ReplaceBlock(startPattern, endPattern, value string) error
	SetBlock(startPattern, endPattern, marker, value string) error
}
