package editor

// Path returns the target file path.
func (e *Editor) Path() string { return e.file.Path() }

// Read returns the entire file content ("" if missing).
func (e *Editor) Read() (string, error) { return e.file.Read() }

// ReadLines returns the file as lines.
func (e *Editor) ReadLines() ([]string, error) { return e.file.ReadLines() }

// WriteLines replaces the file content with the given lines.
func (e *Editor) WriteLines(lines []string) error { return e.file.WriteLines(lines) }

// Replace overwrites the entire file content.
func (e *Editor) Replace(content string) error { return e.file.Replace(content) }

// Append adds content at the end of the file.
func (e *Editor) Append(content string) error { return e.file.Append(content) }

// Remove removes all lines matching the regex pattern.
func (e *Editor) Remove(pattern string) error { return e.file.Remove(pattern) }

// Ensure ensures a line exists; appends if not found.
func (e *Editor) Ensure(line string) error { return e.file.Ensure(line) }

// Upsert removes lines matching pattern, then appends value.
func (e *Editor) Upsert(pattern, value string) error { return e.file.Upsert(pattern, value) }

// InsertBefore inserts content before the first line matching pattern.
func (e *Editor) InsertBefore(pattern, content string) error {
	return e.file.InsertBefore(pattern, content)
}

// InsertAfter inserts content after the first line matching pattern.
func (e *Editor) InsertAfter(pattern, content string) error {
	return e.file.InsertAfter(pattern, content)
}

// ReplaceBlock replaces the block from startPattern to endPattern with value.
func (e *Editor) ReplaceBlock(startPattern, endPattern, value string) error {
	return e.file.ReplaceBlock(startPattern, endPattern, value)
}

// SetBlock removes the block (start→end) if present, then inserts value before
// marker (or appends if marker not found).
func (e *Editor) SetBlock(startPattern, endPattern, marker, value string) error {
	return e.file.SetBlock(startPattern, endPattern, marker, value)
}
