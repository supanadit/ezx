// Package exit carries a process exit code as an error value.
package exit

import "fmt"

// Error reports the exit code of a supervised process.
type Error struct {
	Code int
}

func (e *Error) Error() string {
	return fmt.Sprintf("process exited with code %d", e.Code)
}
