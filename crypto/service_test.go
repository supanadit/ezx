package crypto

import (
	"os"
	"path/filepath"
	"testing"
)

const abcSHA256 = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestSha256KnownVector(t *testing.T) {
	got, err := NewService().Sha256("abc")
	if err != nil {
		t.Fatal(err)
	}
	if got != abcSHA256 {
		t.Fatalf("sha256(abc) = %s", got)
	}
}

func TestSha256File(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(p, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := NewService().Sha256File(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != abcSHA256 {
		t.Fatalf("sha256File = %s", got)
	}
}

func TestBase64Roundtrip(t *testing.T) {
	const orig = "postgres:secret"
	svc := NewService()
	enc, err := svc.Base64Encode(orig)
	if err != nil {
		t.Fatal(err)
	}
	if enc != "cG9zdGdyZXM6c2VjcmV0" {
		t.Fatalf("base64 = %q", enc)
	}
	dec, err := svc.Base64Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	if dec != orig {
		t.Fatalf("roundtrip = %q", dec)
	}
	if _, err := svc.Base64Decode("!!!not-base64!!!"); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestRandomHex(t *testing.T) {
	svc := NewService()
	a, err := svc.RandomHex(16)
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.RandomHex(16)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || len(b) != 32 {
		t.Fatalf("lengths = %d, %d", len(a), len(b))
	}
	if a == b {
		t.Fatal("two random values collided")
	}
	if _, err := svc.RandomHex(0); err == nil {
		t.Fatal("expected error for n=0")
	}
}
