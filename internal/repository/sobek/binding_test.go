package sobek

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/grafana/sobek"
)

func TestLowerName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"TCP", "tcp"},   // all-caps name → fully lowercased
		{"HTTP", "http"}, // all-caps name → fully lowercased
		{"PID", "pid"},   // all-caps name → fully lowercased
		{"FS", "fs"},     // all-caps name → fully lowercased
		{"Exec", "exec"},
		{"Process", "process"},
		{"BinaryPath", "binaryPath"},
		{"TCPHost", "tCPHost"},           // acronym-boundary behavior preserved
		{"HTTPResponse", "hTTPResponse"}, // acronym-boundary behavior preserved
	}
	for _, c := range cases {
		if got := lowerName(c.in); got != c.want {
			t.Errorf("lowerName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestVMGateParked(t *testing.T) {
	g := newVMGate(sobek.New())

	isClosed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}

	// Initially executing (not parked): Parked() must be open.
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should be open before Park()")
	}

	// Extra Unpark while not parked must keep Parked() open.
	g.Unpark()
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should remain open after extra Unpark()")
	}

	// Park closes Parked() while suspended.
	g.Park()
	parkedCh := g.Parked()
	if !isClosed(parkedCh) {
		t.Fatal("Parked() should be closed while parked")
	}

	// Nested Park/Unpark keeps Parked() closed until outermost Unpark.
	g.Park()
	g.Unpark()
	if !isClosed(g.Parked()) {
		t.Fatal("Parked() should remain closed while nested park is active")
	}

	// Outermost Unpark opens a fresh Parked() channel.
	g.Unpark()
	if isClosed(g.Parked()) {
		t.Fatal("Parked() should be open after outermost Unpark()")
	}
}

func TestRunFileTypeScriptESMAndMultiFile(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Extensionless .ts helper.
	if err := os.WriteFile(filepath.Join(dir, "helper.ts"), []byte(`
export interface Person { name: string; }
export function greet(p: Person): string { return "hi " + p.name; }
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Explicit .ts import target.
	if err := os.WriteFile(filepath.Join(dir, "explicit.ts"), []byte(`
export const tag: string = "explicit";
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// NodeNext .js -> .ts specifier target.
	if err := os.WriteFile(filepath.Join(dir, "nodenext.ts"), []byte(`
export const mode: string = "nodenext";
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Directory index.ts target.
	if err := os.WriteFile(filepath.Join(subDir, "index.ts"), []byte(`
export const fromIndex: number = 42;
`), 0o644); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(dir, "result.txt")
	entry := filepath.Join(dir, "entry.ts")
	entrySrc := fmt.Sprintf(`
import { fs } from "ezx";
import { greet } from "./helper";
import { tag } from "./explicit.ts";
import { mode } from "./nodenext.js";
import { fromIndex } from "./sub";

export const done: boolean = true;
fs.write(%q, greet({ name: "ezx" }) + "|" + tag + "|" + mode + "|" + String(fromIndex));
`, outPath)
	if err := os.WriteFile(entry, []byte(entrySrc), 0o644); err != nil {
		t.Fatal(err)
	}

	engine, _ := buildTestEngine(t)
	if err := engine.RunFile(context.Background(), entry); err != nil {
		t.Fatalf("RunFile(multi-file .ts): %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read result: %v", err)
	}
	if string(got) != "hi ezx|explicit|nodenext|42" {
		t.Fatalf("result = %q, want %q", string(got), "hi ezx|explicit|nodenext|42")
	}
}
