package posix

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/fsx"
	"github.com/supanadit/ezx/pkg/logrotate"
	"github.com/supanadit/ezx/pkg/signals"
)

// matchedFile pairs a log file with the entry that selected it; the first
// matching entry in declaration order wins its overrides.
type matchedFile struct {
	path  string
	entry domain.LogRotateFile
}

// crossedFile is a file past its threshold this pass, with its archive.
type crossedFile struct {
	path    string
	entry   domain.LogRotateFile
	size    int64
	archive string
}

// matches expands the include patterns, drops excluded paths, dedupes by
// resolved path, and skips non-regular files. Declaration order determines
// which entry's overrides apply when several patterns match one file.
func (r *Rotator) matches(cfg domain.LogRotateConfig, exclude pathMatcher) []matchedFile {
	entries := includeEntries(cfg)
	seen := map[string]bool{}
	var out []matchedFile
	for _, e := range entries {
		glob, err := fsx.Glob(e.Include)
		if err != nil {
			r.log.Warn("logRotate: bad include pattern %q: %v", e.Include, err)
			continue
		}
		for _, p := range glob {
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if exclude.match(p) {
				continue
			}
			key := resolveKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, matchedFile{path: p, entry: e})
		}
	}
	return out
}

// includeEntries returns the configured include entries; the single-file
// shorthand becomes one entry with no overrides.
func includeEntries(cfg domain.LogRotateConfig) []domain.LogRotateFile {
	if len(cfg.Files) > 0 {
		out := make([]domain.LogRotateFile, 0, len(cfg.Files))
		for _, f := range cfg.Files {
			if f.Include != "" {
				out = append(out, f)
			}
		}
		return out
	}
	if cfg.FilePath != "" {
		return []domain.LogRotateFile{{Include: cfg.FilePath}}
	}
	return nil
}

// resolveKey returns a stable identity for a file (symlink-resolved when
// possible) so the same file listed by two patterns is rotated once.
func resolveKey(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// compiledPattern is one path pattern interpreted once: separator-free patterns
// match basenames, every pattern matches the path, and the absolute form is
// resolved up front so matching never calls filepath.Abs on the pattern again.
type compiledPattern struct {
	base string
	raw  string
	abs  string
}

func compilePattern(pattern string) compiledPattern {
	c := compiledPattern{raw: pattern}
	if !strings.ContainsRune(pattern, os.PathSeparator) {
		c.base = pattern
	}
	if abs, err := filepath.Abs(pattern); err == nil {
		c.abs = abs
	}
	return c
}

// pathMatcher matches paths against a compiled pattern set.
type pathMatcher struct {
	pats []compiledPattern
}

func compileMatchers(patterns []string) pathMatcher {
	m := pathMatcher{pats: make([]compiledPattern, 0, len(patterns))}
	for _, p := range patterns {
		if p != "" {
			m.pats = append(m.pats, compilePattern(p))
		}
	}
	return m
}

// match applies filepath.Match as the include/exclude lists are interpreted:
// separator-free patterns match basenames, and absolute forms are compared too
// so relative patterns match fsnotify's absolute paths. The path's absolute
// form is computed at most once per call.
func (m pathMatcher) match(path string) bool {
	if len(m.pats) == 0 {
		return false
	}
	var base, abs string
	var absErr error
	baseDone, absDone := false, false
	for _, p := range m.pats {
		if p.base != "" {
			if !baseDone {
				base = filepath.Base(path)
				baseDone = true
			}
			if ok, _ := filepath.Match(p.base, base); ok {
				return true
			}
		}
		if ok, _ := filepath.Match(p.raw, path); ok {
			return true
		}
		if p.abs != "" {
			if !absDone {
				abs, absErr = filepath.Abs(path)
				absDone = true
			}
			if absErr == nil {
				if ok, _ := filepath.Match(p.abs, abs); ok {
					return true
				}
			}
		}
	}
	return false
}

// relevant reports whether a changed path is one of the configured log files
// (or a candidate for one), so unrelated activity in a watched directory does
// not trigger a pass.
func relevant(include, exclude pathMatcher, name string) bool {
	if exclude.match(name) {
		return false
	}
	return include.match(name)
}

// effectiveMaxBytes resolves the rotation threshold for a matched file.
func effectiveMaxBytes(cfg domain.LogRotateConfig, e domain.LogRotateFile) int64 {
	if e.MaxBytes > 0 {
		return e.MaxBytes
	}
	if cfg.MaxBytes > 0 {
		return cfg.MaxBytes
	}
	return defaultMaxBytes
}

// effectiveMaxBackups resolves the backup count (<0 = unlimited).
func effectiveMaxBackups(cfg domain.LogRotateConfig, e domain.LogRotateFile) int {
	if e.MaxBackups != 0 {
		return e.MaxBackups
	}
	if cfg.MaxBackups != 0 {
		return cfg.MaxBackups
	}
	return defaultMaxBackups
}

// effectiveSignal resolves the reopen signal for a matched file.
func effectiveSignal(cfg domain.LogRotateConfig, e domain.LogRotateFile) string {
	if e.Signal != "" {
		return e.Signal
	}
	return cfg.Signal
}

// rotateThreshold is the size at which a file rotates. An oversized trigger
// (when configured) also rotates, so an already-oversized file is handled on
// the first pass even if the normal threshold is larger.
func rotateThreshold(cfg domain.LogRotateConfig, e domain.LogRotateFile) int64 {
	limit := effectiveMaxBytes(cfg, e)
	if o := cfg.Oversized; o != nil && o.MaxBytes < limit {
		limit = o.MaxBytes
	}
	return limit
}

// isOversized reports whether a file takes the tail-only path.
func isOversized(cfg domain.LogRotateConfig, size int64) bool {
	return cfg.Oversized != nil && size >= cfg.Oversized.MaxBytes
}

// targetAvailable reports whether a reopen signal can be delivered.
func targetAvailable(target logrotate.Target) bool {
	return target != nil && target.PID() > 0
}

// rotatePass evaluates and rotates every matched file. Order is deliberate:
// target check, rename/copy+truncate, one reopen signal per distinct signal,
// then compress and prune — so compression never archives bytes the app writes
// before it reopens.
func (r *Rotator) rotatePass(cfg domain.LogRotateConfig, target logrotate.Target) {
	r.rotatePassWith(cfg, target, compileMatchers(cfg.Exclude))
}

// rotatePassWith is rotatePass with a precompiled exclude matcher.
func (r *Rotator) rotatePassWith(cfg domain.LogRotateConfig, target logrotate.Target, exclude pathMatcher) {
	reopen := reopenModeOrDefault(cfg)
	if reopen == domain.ReopenSignal && !targetAvailable(target) {
		if onMissingPidOrDefault(cfg) == domain.OnMissingPidFail {
			r.log.Error("logRotate: no reopen target (process not running); aborting pass without touching files")
		} else {
			r.log.Warn("logRotate: no reopen target (process not running); skipping pass")
		}
		return
	}

	var crossed []crossedFile
	for _, m := range r.matches(cfg, exclude) {
		st, err := os.Lstat(m.path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if st.Size() < rotateThreshold(cfg, m.entry) {
			continue
		}
		crossed = append(crossed, crossedFile{path: m.path, entry: m.entry, size: st.Size()})
	}
	if len(crossed) == 0 {
		return
	}

	// Phase 1: rename / copy+truncate every crossed file.
	for i := range crossed {
		cf := &crossed[i]
		var archive string
		var err error
		if reopen == domain.ReopenCopyTruncate {
			var keep int64
			if isOversized(cfg, cf.size) {
				keep = cfg.Oversized.KeepTailBytes
			}
			archive, err = copyTruncate(cf.path, keep)
		} else {
			archive, err = shiftAndRename(cf.path)
		}
		if err != nil {
			r.log.Warn("logRotate: rotate %q: %v", cf.path, err)
			continue
		}
		cf.archive = archive
		r.log.Info("logRotate: rotated %q -> %q (%d bytes)", cf.path, archive, cf.size)
	}

	// Phase 2: one signal per distinct signal, only once something rotated.
	if reopen == domain.ReopenSignal {
		r.signalOnce(cfg, crossed, target)
	}

	// Phase 3: compress and prune, after the signal.
	for i := range crossed {
		cf := &crossed[i]
		if cf.archive == "" {
			continue
		}
		if isOversized(cfg, cf.size) {
			if err := keepTail(cf.archive, cfg.Oversized.KeepTailBytes); err != nil {
				r.log.Warn("logRotate: keep tail of %q: %v", cf.archive, err)
			}
			if cfg.Oversized.Compress {
				r.compress(cf.archive)
			}
		} else if cfg.Compress {
			r.compress(cf.archive)
		}
		if err := pruneBackups(cf.path, effectiveMaxBackups(cfg, cf.entry)); err != nil {
			r.log.Warn("logRotate: prune %q: %v", cf.path, err)
		}
	}
}

// signalOnce sends each distinct reopen signal once: several logs usually
// belong to the same process.
func (r *Rotator) signalOnce(cfg domain.LogRotateConfig, crossed []crossedFile, target logrotate.Target) {
	sent := map[string]bool{}
	for _, cf := range crossed {
		if cf.archive == "" {
			continue
		}
		sig := effectiveSignal(cfg, cf.entry)
		if sig == "" || sent[sig] {
			continue
		}
		sent[sig] = true
		osig, ok := signals.Parse(sig)
		if !ok {
			r.log.Warn("logRotate: unknown signal %q", sig)
			continue
		}
		if err := target.Signal(osig); err != nil {
			r.log.Warn("logRotate: signal %s to pid %d failed: %v", sig, target.PID(), err)
			continue
		}
		r.log.Info("logRotate: sent %s to pid %d to reopen logs", sig, target.PID())
	}
}

// compress gzips an archive, logging (but not failing) on error.
func (r *Rotator) compress(path string) {
	gz, err := compressArchive(path)
	if err != nil {
		r.log.Warn("logRotate: compress %q: %v", path, err)
		return
	}
	r.log.Info("logRotate: compressed %q", gz)
}

// reopenModeOrDefault returns the configured reopen mode, defaulting to signal.
func reopenModeOrDefault(cfg domain.LogRotateConfig) domain.ReopenMode {
	if cfg.Reopen == "" {
		return domain.ReopenSignal
	}
	return cfg.Reopen
}

// onMissingPidOrDefault returns the configured policy, defaulting to skip.
func onMissingPidOrDefault(cfg domain.LogRotateConfig) domain.OnMissingPidMode {
	if cfg.OnMissingPid == "" {
		return domain.OnMissingPidSkip
	}
	return cfg.OnMissingPid
}

// includePatterns returns the effective include list derived from the single
// include normalizer (includeEntries).
func includePatterns(cfg domain.LogRotateConfig) []string {
	entries := includeEntries(cfg)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Include)
	}
	return out
}
