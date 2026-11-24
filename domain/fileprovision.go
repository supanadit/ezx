package domain

import "os"

// FileProvision represents a declarative, env-driven file provisioning rule.
// It converts environment variables into file content or file operations, eliminating
// the need for shell scripts that manipulate config files based on runtime conditions
// (e.g., the pgBackRest primary/standby config rewrite, PostgreSQL settings injection,
// or WordPress wp-config.php defines).
//
// Precedence: ProcessFunc takes full control; otherwise ContentFunc generates the file
// content; otherwise Operations execute in slice order. This mirrors how shell pipelines
// chain (grep -v | grep -v | ensure) but is declarative and testable.
//
// Tradeoffs: Designed as a pure data model matching Process/ProcessNode conventions;
// execution logic (reading env, matching patterns, writing files) is deferred to a
// service/repository. Function fields (callbacks) make this struct unsuitable for
// serialization to YAML/JSON — it is intended to be constructed in Go code.
type FileProvision struct {
	// Path is the target file path (required). May reference env vars via ${VAR} syntax.
	Path string
	// Operations is an ordered list of transformations applied to the file content.
	// For the simple "env value → file" case, use a single Replace operation with FromEnv.
	Operations []FileOperation
	// ContentFunc generates the entire file content from the environment, optionally
	// reading existing content via FileEditor for merging. When set, Operations are
	// ignored. The returned string is written to Path, then Permission/Owner apply.
	ContentFunc func(editor interface {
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
	}, environ []string) (string, error)
	// ProcessFunc provides full custom file processing via FileEditor. When set,
	// Operations and ContentFunc are ignored. Permission/Owner apply after it runs.
	// Use for logic that cannot be expressed declaratively (PHP injection, stateful
	// config, block state machines, cross-file operations).
	ProcessFunc func(editor interface {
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
	}, environ []string) error
	// Permission is the file mode to set after writing (e.g., 0640); zero means preserve existing.
	Permission os.FileMode
	// Owner is the user:group to set (e.g., "postgres:postgres"); empty means preserve.
	Owner string
	// When is an optional env-var condition that gates whether this provision applies.
	// If empty, the provision always applies.
	When EnvCondition
	// CreateOnly, when true, skips the provision if the target file already
	// exists. Useful for generating default configs without clobbering
	// user-provided files (the `if [ ! -f "$file" ]` guard from entrypoint
	// scripts).
	CreateOnly bool
}
