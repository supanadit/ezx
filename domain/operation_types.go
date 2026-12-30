package domain

// FileOperationType enumerates file transformation operations.
type FileOperationType string

// NameTransform transforms a captured env var name (e.g., SHARED_BUFFERS) before use.
type NameTransform string

// ValueFormat controls how ${value} is formatted during interpolation.
type ValueFormat string

// EnvCondition gates an operation or provision based on an environment variable's value.
type EnvCondition struct {
	// Name is the environment variable name to check (required).
	Name string
	// Value is the required value for the condition to pass.
	// Empty means "any non-empty value satisfies this condition".
	Value string
}

const (
	// FileOpReplace replaces the entire file content with Value/FromEnv. Creates file if missing.
	FileOpReplace FileOperationType = "replace"
	// FileOpAppend appends Value/FromEnv as new line(s) at end of file.
	FileOpAppend FileOperationType = "append"
	// FileOpRemove removes all lines matching Pattern (regex).
	FileOpRemove FileOperationType = "remove"
	// FileOpEnsure ensures a line equal to Value exists; appends if not found.
	FileOpEnsure FileOperationType = "ensure"
	// FileOpSetProperty removes lines matching Pattern, then appends Value.
	// Composite of Remove + Ensure — the most common config-file mutation.
	FileOpSetProperty FileOperationType = "set-property"
	// FileOpInsertBefore inserts Value before the first line matching Pattern.
	// Not idempotent — designed for run-once container-start scripts.
	FileOpInsertBefore FileOperationType = "insert-before"
	// FileOpInsertAfter inserts Value after the first line matching Pattern.
	// Not idempotent — designed for run-once container-start scripts.
	FileOpInsertAfter FileOperationType = "insert-after"
	// FileOpReplaceBlock replaces the block from Pattern to BlockEnd (regex, greedy to first match)
	// with Value. Idempotent. BlockEnd empty means single-line.
	FileOpReplaceBlock FileOperationType = "replace-block"
	// FileOpSetBlock removes the block from Pattern to BlockEnd if it exists, then inserts Value
	// before Marker (or appends if Marker not found). Idempotent — the core PHP config injection op.
	FileOpSetBlock FileOperationType = "set-block"
	// FileOpCopy copies a file from Source to the FileProvision.Path. Bypasses content
	// transformation; Permission and Owner still apply.
	FileOpCopy FileOperationType = "copy"
)

const (
	// NameTransformNone leaves the captured name unchanged (default).
	NameTransformNone NameTransform = ""
	// NameTransformLower lowercases the captured name (matches shell ${VAR,,}).
	NameTransformLower NameTransform = "lower"
	// NameTransformUpper uppercases the captured name (matches shell ${VAR^^}).
	NameTransformUpper NameTransform = "upper"
	// NameTransformSnakeToDot converts UPPER_SNAKE to lower.dot (e.g., Kafka/Flink config keys).
	NameTransformSnakeToDot NameTransform = "snake-to-dot"
	// NameTransformSnakeToCamel converts UPPER_SNAKE to camelCase (e.g., SHARED_BUFFERS → sharedBuffers).
	NameTransformSnakeToCamel NameTransform = "snake-to-camel"
	// NameTransformSnakeToKebab converts UPPER_SNAKE to kebab-case (e.g., SHARED_BUFFERS → shared-buffers).
	NameTransformSnakeToKebab NameTransform = "snake-to-kebab"
)

const (
	// ValueFormatRaw uses the value as-is, no formatting (default). Use for multi-line blocks
	// that are already in the target syntax (e.g., a PHP array literal).
	ValueFormatRaw ValueFormat = ""
	// ValueFormatQuote always single-quotes the value: 'value'.
	ValueFormatQuote ValueFormat = "quote"
	// ValueFormatAuto smart-formats: numbers, booleans (on|off|true|false), and unit-suffixed
	// values are left unquoted; everything else is single-quoted. Covers most config files.
	ValueFormatAuto ValueFormat = "auto"
)
