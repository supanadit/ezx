package posix

import "github.com/supanadit/ezx/domain"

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

// includePatterns returns the effective include list.
func includePatterns(cfg domain.LogRotateConfig) []string {
	if len(cfg.Files) > 0 {
		out := make([]string, 0, len(cfg.Files))
		for _, f := range cfg.Files {
			if f.Include != "" {
				out = append(out, f.Include)
			}
		}
		return out
	}
	if cfg.FilePath != "" {
		return []string{cfg.FilePath}
	}
	return nil
}
