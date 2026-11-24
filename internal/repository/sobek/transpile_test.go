package sobek

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTranspileTypeScript(t *testing.T) {
	src := []byte(`
		type Pair = { left: number; right: string };
		const p: Pair = { left: 1, right: "x" };
		globalThis.__sum = p.left + p.right.length;
	`)
	got, err := transpile("entry.ts", src)
	if err != nil {
		t.Fatalf("transpile: %v", err)
	}
	out := string(got)
	if strings.Contains(out, ": number") || strings.Contains(out, "type Pair") {
		t.Fatalf("type syntax survived transpile: %s", out)
	}
	if !strings.Contains(out, "__sum") {
		t.Fatalf("transpiled source lost the statement: %s", out)
	}
}

func TestTranspilePlainJSPassthrough(t *testing.T) {
	src := []byte("const n: number = 1;")
	got, err := transpile("entry.js", src)
	if err != nil {
		t.Fatalf("transpile: %v", err)
	}
	if string(got) != string(src) {
		t.Fatalf("js source was rewritten: got %q, want %q", got, src)
	}
}

func TestTranspileInvalidTypeScript(t *testing.T) {
	if _, err := transpile("bad.ts", []byte("const x: = ;")); err == nil {
		t.Fatal("transpile accepted invalid TypeScript")
	}
}

func TestRunFileTypeScript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.ts")
	src := `
		const { env } = require("ezx");
		const value: string | undefined = env.get("EZX_TS_SCRIPT");
		if (value !== "ok") throw new Error("ts script failed: " + value);
	`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	t.Setenv("EZX_TS_SCRIPT", "ok")

	engine, _ := buildTestEngine(t)
	if err := engine.RunFile(context.Background(), path); err != nil {
		t.Fatalf("RunFile(.ts): %v", err)
	}
}
