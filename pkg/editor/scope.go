package editor

import (
	"fmt"
	"regexp"
	"strings"
)

// view is the scope state carried by a (possibly nested) editor handle. The
// handle returned to callers shares the same File.
type view struct {
	// frame is the opening marker line of this scope ("" = whole file).
	frame string
	// closeMarker is the closing marker line for this scope ("" = none/root).
	closeMarker string
}

// readLines splits the file into lines (no trailing empty element).
func (e *Editor) readLines() ([]string, error) {
	content, err := e.file.Read()
	if err != nil {
		return nil, err
	}
	if content == "" {
		return nil, nil
	}
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// writeLines writes the lines with a single trailing newline.
func (e *Editor) writeLinesRaw(lines []string) error {
	content := strings.Join(lines, "\n")
	if content != "" {
		content += "\n"
	}
	return e.file.Replace(content)
}

// indexOfLine returns the first index whose trimmed line equals want, or -1.
func indexOfLine(lines []string, want string) int {
	for i, l := range lines {
		if strings.TrimSpace(l) == strings.TrimSpace(want) {
			return i
		}
	}
	return -1
}

// indexOfLineFrom is indexOfLine starting at from.
func indexOfLineFrom(lines []string, want string, from int) int {
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == strings.TrimSpace(want) {
			return i
		}
	}
	return -1
}

// scopeBounds returns the [start, end) line range of the current scope. start is
// the line after the scope's opening marker; end is the closing marker line.
// For the root scope start=0 and end=len(lines).
func (e *Editor) scopeBounds(lines []string) (int, int, error) {
	if e.view == nil || e.view.frame == "" {
		return 0, len(lines), nil
	}
	open := indexOfLine(lines, e.view.frame)
	if open < 0 {
		return 0, 0, fmt.Errorf("editor scope: opening marker %q not found", e.view.frame)
	}
	start := open + 1
	end := len(lines)
	if e.view.closeMarker != "" {
		closeIdx := indexOfLineFrom(lines, e.view.closeMarker, start)
		if closeIdx < 0 {
			return 0, 0, fmt.Errorf("editor scope: closing marker %q not found", e.view.closeMarker)
		}
		end = closeIdx
	}
	return start, end, nil
}

// child returns a new handle sharing this file's inner editor, scoped to the
// given frame.
func (e *Editor) child(frame, closeMarker string) *Editor {
	return &Editor{
		file: e.file,
		opts: e.opts,
		view: &view{frame: frame, closeMarker: closeMarker},
	}
}

// Line replaces every line in the current scope matching the regex `pattern`
// with `replacement`, preserving position (the true in-place `sed -i
// 's/pattern/replacement/'`). If no line matches, `replacement` is appended at
// the end of the scope. This is the general primitive; Property is sugar over
// it for `key<sep>value` lines.
//
// It deliberately does NOT use Upsert (set-property), which removes the matching
// line and appends at the end of the whole file — correct for key=value configs
// but corrupting for block-structured files such as httpd.conf, where it can
// hoist an opening <IfModule>/<Directory> after its closing tag.
func (e *Editor) Line(pattern, replacement string) error {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("editor: invalid pattern %q: %w", pattern, err)
	}
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	for i := start; i < end; i++ {
		if re.MatchString(lines[i]) {
			lines[i] = replacement
			return e.writeLinesRaw(lines)
		}
	}
	return e.appendInScope(lines, start, end, replacement)
}

// Property sets a "key<sep>value" directive. It replaces the first matching
// line in the current scope in place, preserving its position among siblings;
// if no line matches, it appends the directive at the end of the scope. The
// match is anchored on the leading key token so `User` does not match `UserDir`.
func (e *Editor) Property(key, value string) error {
	return e.Line(keyLineRegexp(key, e.opts.Separator).String(), e.render(key, value))
}

// Add appends a "key<sep>value" directive inside the current scope if an
// identical line is not already present there. It is idempotent, so re-running a
// bootstrap does not accumulate duplicates. Use Repeat for directives that
// legitimately appear more than once with the same text.
func (e *Editor) Add(key, value string) error {
	line := e.render(key, value)
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	for i := start; i < end; i++ {
		if strings.TrimSpace(lines[i]) == strings.TrimSpace(line) {
			return nil
		}
	}
	return e.appendInScope(lines, start, end, line)
}

// Repeat unconditionally appends a "key<sep>value" directive inside the current
// scope. Unlike Add it never dedupes, for the rare directive that must appear
// multiple times with identical text.
func (e *Editor) Repeat(key, value string) error {
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	return e.appendInScope(lines, start, end, e.render(key, value))
}

// AddAll appends one directive line per value for a repeatable key.
func (e *Editor) AddAll(key string, values []string) error {
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	changed := false
	for _, v := range values {
		line := e.render(key, v)
		dup := false
		for i := start; i < end; i++ {
			if strings.TrimSpace(lines[i]) == strings.TrimSpace(line) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		out := make([]string, 0, len(lines)+1)
		out = append(out, lines[:end]...)
		out = append(out, line)
		out = append(out, lines[end:]...)
		lines = out
		end++
		changed = true
	}
	if !changed {
		return nil
	}
	return e.writeLinesRaw(lines)
}

// Reset clears the body of the current scope, leaving the scope's own markers
// (or, for the root scope, the whole file) untouched. Use it to make a managed
// section or block fully owned by the script: call Reset() once, then build the
// body with property/add. This is what keeps a re-run idempotent when the body
// uses repeatable directives (e.g. Apache RewriteCond).
func (e *Editor) Reset() error {
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	out := append([]string{}, lines[:start]...)
	out = append(out, lines[end:]...)
	return e.writeLinesRaw(out)
}

// Remove deletes every line in the current scope matching the regex pattern.
func (e *Editor) RemoveScope(pattern string) error {
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("editor: invalid pattern %q: %w", pattern, err)
	}
	out := append([]string{}, lines[:start]...)
	for i := start; i < end; i++ {
		if !re.MatchString(lines[i]) {
			out = append(out, lines[i])
		}
	}
	out = append(out, lines[end:]...)
	return e.writeLinesRaw(out)
}

// Raw writes verbatim (possibly multi-line) text inside the current scope,
// replacing any previous content written by an earlier Raw call with the same
// marker. Used for content that has no key/value shape.
//
// Raw is idempotent per scope: on a bare handle it replaces the whole scope
// body; on a section()/wrap() handle it replaces that scope's body.
func (e *Editor) Raw(text string) error {
	lines, err := e.readLines()
	if err != nil {
		return err
	}
	start, end, err := e.scopeBounds(lines)
	if err != nil {
		return err
	}
	body := splitLines(text)
	out := append([]string{}, lines[:start]...)
	out = append(out, body...)
	out = append(out, lines[end:]...)
	return e.writeLinesRaw(out)
}

// render builds the "key<sep>value" directive line. A value containing the
// separator's leading character is quoted when it holds spaces? No — verbatim,
// matching the original container behavior (directives are written as passed).
func (e *Editor) render(key, value string) string {
	if value == "" {
		return key
	}
	return key + e.opts.Separator + value
}

// appendInScope inserts a line at position end (just before the scope's closing
// marker, or at EOF for the root scope).
func (e *Editor) appendInScope(lines []string, _, end int, line string) error {
	out := append([]string{}, lines[:end]...)
	out = append(out, line)
	out = append(out, lines[end:]...)
	return e.writeLinesRaw(out)
}

// keyLineRegexp compiles a regexp that matches a directive line whose leading
// token is exactly `key` (followed by the separator or end of line).
func keyLineRegexp(key, separator string) *regexp.Regexp {
	escapedKey := regexp.QuoteMeta(key)
	sepClass := separatorClass(separator)
	// ^\s*<key>(\s*<sep>|\s*$)
	return regexp.MustCompile(`^\s*` + escapedKey + `(?:` + sepClass + `|\s*$)`)
}

// separatorClass returns a regexp fragment matching the separator (or leading
// whitespace). " " becomes `\s+`; " = " becomes `\s*=\s*`; "=" becomes `\s*=`.
func separatorClass(separator string) string {
	sep := strings.TrimSpace(separator)
	if sep == "" {
		return `\s+`
	}
	return `\s*` + regexp.QuoteMeta(sep) + `\s*`
}

// splitLines splits text into non-empty-preserving lines without a trailing
// empty element.
func splitLines(text string) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
