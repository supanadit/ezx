package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func TestTypesCommand(t *testing.T) {
	root := NewRootCmd()
	NewTypesHandler(root, "declare module \"ezx\" {\n  export const env: unknown;\n}\n")

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"types"})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(types): %v", err)
	}
	if !strings.Contains(out.String(), `declare module "ezx"`) {
		t.Fatalf("output = %q, want declare module \"ezx\"", out.String())
	}
}
