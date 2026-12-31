package terminal

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/supanadit/ezx/domain"
)

type fakeProbeChecker struct {
	got domain.Probe
	ok  bool
	err error
}

func (f *fakeProbeChecker) Check(_ context.Context, probe domain.Probe) (bool, error) {
	f.got = probe
	return f.ok, f.err
}

func TestCheckHTTPCommand(t *testing.T) {
	t.Setenv("EZX_HEALTH_ADDR", "0.0.0.0:9090")

	checker := &fakeProbeChecker{ok: true}
	root := NewRootCmd()
	NewCheckHandler(root, checker)

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"check", "http", "/health/comprehensive",
		"--expect-status", "200",
		"--expect-body", `"healthy":true`,
		"--timeout", "3s",
	})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(check http): %v", err)
	}
	if checker.got.Type != domain.ProbeTypeHTTP {
		t.Fatalf("probe type = %q, want http", checker.got.Type)
	}
	if checker.got.HTTP.URL != "http://127.0.0.1:9090/health/comprehensive" {
		t.Fatalf("URL = %q, want http://127.0.0.1:9090/health/comprehensive", checker.got.HTTP.URL)
	}
	if checker.got.HTTP.ExpectStatus != 200 || checker.got.HTTP.ExpectBody != `"healthy":true` {
		t.Fatalf("HTTP probe = %+v", checker.got.HTTP)
	}
	if checker.got.Timeout != 3*time.Second {
		t.Fatalf("timeout = %v, want 3s", checker.got.Timeout)
	}
}

func TestCheckTCPCommand(t *testing.T) {
	checker := &fakeProbeChecker{ok: true}
	root := NewRootCmd()
	NewCheckHandler(root, checker)

	root.SetArgs([]string{"check", "tcp", "127.0.0.1:6432", "--timeout", "2s"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute(check tcp): %v", err)
	}
	if checker.got.Type != domain.ProbeTypeTCP || checker.got.TCP.Host != "127.0.0.1" || checker.got.TCP.Port != 6432 {
		t.Fatalf("TCP probe = %+v", checker.got)
	}
}

func TestCheckCommandFailure(t *testing.T) {
	checker := &fakeProbeChecker{ok: false, err: errors.New("connection refused")}
	root := NewRootCmd()
	NewCheckHandler(root, checker)

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"check", "http", "http://127.0.0.1:8080/healthz"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected error on failed probe")
	}
}

func TestResolveHTTPTarget(t *testing.T) {
	cases := []struct {
		raw, addr, want string
	}{
		{"http://example.com/ok", "127.0.0.1:8080", "http://example.com/ok"},
		{"/healthz", "", "http://127.0.0.1:8080/healthz"},
		{"/healthz", ":8081", "http://127.0.0.1:8081/healthz"},
		{"/healthz", "0.0.0.0:8082", "http://127.0.0.1:8082/healthz"},
		{"/healthz", "127.0.0.1:9000", "http://127.0.0.1:9000/healthz"},
	}
	for _, c := range cases {
		if got := resolveHTTPTarget(c.raw, c.addr); got != c.want {
			t.Errorf("resolveHTTPTarget(%q, %q) = %q, want %q", c.raw, c.addr, got, c.want)
		}
	}
}
