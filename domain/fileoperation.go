package domain

// FileOperation represents a single transformation applied to a text file.
// Operations are line-level except for block ops (ReplaceBlock, SetBlock) and
// FileOpCopy, which handle multi-line content natively.
//
// Precedence within an operation: LineFunc overrides the Value template;
// NameTransformFunc overrides NameTransform; ValueTransformFunc runs before ValueFormat.
type FileOperation struct {
	// Type is the operation kind (see FileOperationType constants).
	Type FileOperationType
	// Pattern is a regex used by Remove, SetProperty, InsertBefore, InsertAfter,
	// ReplaceBlock (start marker), and SetBlock (start marker). Supports ${1}, ${name}
	// interpolation when FromEnvPattern is set.
	Pattern string
	// BlockEnd is the end regex for block ops (ReplaceBlock, SetBlock); empty means single-line.
	BlockEnd string
	// Marker is the fallback insertion point for SetBlock (InsertBefore this pattern);
	// empty means append to end of file when the block does not already exist.
	Marker string
	// Value is a literal string used by Replace, Append, Ensure, SetProperty, InsertBefore,
	// InsertAfter, ReplaceBlock, and SetBlock. Supports ${ENV_VAR}, ${1}, ${name}, and
	// ${value} interpolation resolved at execution time. Overridden by LineFunc when set.
	Value string
	// FromEnv is an env var name whose value is used as ${value} (mutually exclusive with FromEnvPattern).
	// Convenience for the simple "write env var to file" Docker pattern.
	FromEnv string
	// FromEnvPattern is a regex to enumerate env vars; the operation repeats once per match
	// (mutually exclusive with FromEnv). Capture groups are available as ${1}, ${2}, ...
	FromEnvPattern string
	// Source is the source file path for FileOpCopy; supports ${value}, ${1} interpolation.
	Source string
	// NameTransform transforms the captured name (from FromEnvPattern capture group 1)
	// before interpolation into Pattern/Value (e.g., lower to match shell ${VAR,,}).
	NameTransform NameTransform
	// NameTransformFunc overrides NameTransform for custom name transformation
	// (e.g., converting UPPER_SNAKE to PascalCase). Applied to the captured name.
	NameTransformFunc func(name string) string
	// ValueTransformFunc applies a custom transformation to the value before ValueFormat
	// (e.g., escaping, normalization, custom typing).
	ValueTransformFunc func(value string) string
	// LineFunc generates the config line from the resolved name and value, overriding the
	// Value template. Useful for type-aware output (e.g., PHP define() with array/boolean
	// detection) that cannot be expressed with ValueFormat alone.
	LineFunc func(name, value string) string
	// ValueFormat controls how ${value} is formatted during interpolation.
	ValueFormat ValueFormat
	// When is an optional per-operation env-var condition. If empty, always applies.
	When EnvCondition
}
