package editor

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Wrap opens (creating if absent) a structural block delimited by the given
// open/close lines, and returns a child scope bounded by them. The block is
// appended at the end of the current scope when it does not yet exist; when it
// does, the existing block is reused as-is.
//
//	rewrite := conf.wrap("<IfModule mod_rewrite.c>", "</IfModule>")
//	rewrite.property("RewriteEngine", "on")
func (e *Editor) Wrap(open, close string) (*Editor, error) {
	lines, err := e.readLines()
	if err != nil {
		return nil, err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return nil, err
	}
	if indexOfLineFrom(lines, open, start) < 0 || indexOfLineFrom(lines, close, start) < 0 {
		block := []string{open, close}
		out := append([]string{}, lines[:end]...)
		out = append(out, block...)
		out = append(out, lines[end:]...)
		if err := e.writeLinesRaw(out); err != nil {
			return nil, err
		}
	}
	return e.child(open, close), nil
}

// Section opens (creating if absent) a comment-delimited managed section and
// returns a child scope bounded by its BEGIN/END markers. The markers default to
// "<comment> BEGIN <name>" / "<comment> END <name>" (comment defaults to "#"),
// matching the WordPress convention; pass EditorOptions via the parent's Open
// call to change the prefix, or use SectionNamed to set the exact markers.
//
//	wp := conf.section("wordpress")          // # BEGIN wordpress / # END wordpress
//	wp := conf.sectionNamed("wordpress", "# BEGIN WordPress", "# END WordPress")
func (e *Editor) Section(name string) (*Editor, error) {
	begin := e.opts.Comment + " BEGIN " + name
	end := e.opts.Comment + " END " + name
	return e.SectionNamed(name, begin, end)
}

// SectionNamed is Section with explicit markers.
func (e *Editor) SectionNamed(_ string, begin, end string) (*Editor, error) {
	lines, err := e.readLines()
	if err != nil {
		return nil, err
	}
	_, endIdx, err := e.scopeBounds(lines)
	if err != nil {
		return nil, err
	}
	if indexOfLineFrom(lines, begin, 0) < 0 || indexOfLineFrom(lines, end, 0) < 0 {
		block := []string{begin, end}
		out := append([]string{}, lines[:endIdx]...)
		out = append(out, block...)
		out = append(out, lines[endIdx:]...)
		if err := e.writeLinesRaw(out); err != nil {
			return nil, err
		}
	}
	return e.child(begin, end), nil
}

// FragmentOptions controls where a fragment is placed when it is first inserted
// (and re-inserted after removal).
//
// The zero value appends the fragment at the end of the current scope. Set After
// to insert it immediately after the first line matching a regex (e.g. after the
// opening "<?php" line of a PHP file).
//
// When both are empty the fragment is appended.
type FragmentOptions struct {
	// After is a regex; the fragment is inserted just after the first matching
	// line. Ignored when empty.
	After string
}

// Fragment inserts (or replaces) an include of a source file under a named,
// self-delimiting block, so PHP/other source never has to be written as a JS
// string. The source at path is read, fenced with
// "<comment> BEGIN ezx:<name>" / "<comment> END ezx:<name>", and placed at the
// anchor on first insert; on subsequent runs the existing fenced block is
// replaced in place. Calling Fragment with an empty path removes the block.
//
// This is the DX answer for shipping static application source (e.g. PHP) with a
// container: the code lives in a real .php file that the editor lints and
// highlights, and the script only says what to include and where.
//
//	wp.fragment("https", "/opt/container/php/https.php", { after: "^<\\?php" })
//	wp.fragment("loopback", "/opt/container/php/loopback.php")
//	wp.fragment("https", "")  // remove
func (e *Editor) Fragment(name, path string, opts ...FragmentOptions) error {
	begin := e.opts.Comment + " BEGIN ezx:" + name
	end := e.opts.Comment + " END ezx:" + name

	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, scopeEnd, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}

	// Locate and remove any existing fenced block (anywhere in the file).
	bIdx := indexOfLine(lines, begin)
	eIdx := indexOfLine(lines, end)
	if bIdx >= 0 && eIdx >= bIdx {
		lines = append(append([]string{}, lines[:bIdx]...), lines[eIdx+1:]...)
		// Re-derive scope bounds after removal.
		start, scopeEnd, err = e.scopeBounds(lines)
		if err != nil {
			return err
		}
	}

	// Empty path means "remove only".
	if path == "" {
		return e.writeLinesRaw(lines)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("editor fragment %q: read %q: %w", name, path, err)
	}

	block := []string{begin}
	block = append(block, fragmentBody(string(content))...)
	block = append(block, end)

	o := FragmentOptions{}
	if len(opts) > 0 {
		o = opts[0]
	}

	insertAt := scopeEnd
	if o.After != "" {
		re, err := regexp.Compile(o.After)
		if err != nil {
			return fmt.Errorf("editor fragment %q: invalid After %q: %w", name, o.After, err)
		}
		if i := findMatch(lines, re, start, scopeEnd); i >= 0 {
			insertAt = i + 1
		}
	}

	out := append([]string{}, lines[:insertAt]...)
	out = append(out, block...)
	out = append(out, lines[insertAt:]...)
	return e.writeLinesRaw(out)
}

// fragmentBody prepares a source file's content for inclusion: it drops a
// leading "<?php" open tag (the fragment is included inside an already-open PHP
// file) and trims trailing blank lines. The source file stays a valid,
// lintable .php file; only the redundant open tag is removed at include time.
func fragmentBody(content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(lines[0]), "<?php") {
		lines = lines[1:]
	}
	// Trim leading and trailing blank lines.
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// findMatch returns the first index in [start, end) matching re, or -1.
func findMatch(lines []string, re *regexp.Regexp, start, end int) int {
	for i := start; i < end; i++ {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}
