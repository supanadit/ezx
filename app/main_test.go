package main

import (
	"testing"
	"time"

	"github.com/supanadit/ezx/chain"
	"github.com/supanadit/ezx/internal/repository/posix"
	"github.com/supanadit/ezx/internal/workers"
)

func TestProvideSupervisorDeps(t *testing.T) {
	rotator := func() workers.RotationSession { return nil }
	deps := provideSupervisorDeps(posix.NewAdapter(), chain.NewService(), rotator)

	if deps.Files == nil {
		t.Error("deps.Files is nil")
	}
	if deps.Args == nil {
		t.Error("deps.Args is nil")
	}
	if deps.Exec == nil {
		t.Error("deps.Exec is nil")
	}
	if deps.Probes == nil {
		t.Error("deps.Probes is nil")
	}
	if deps.Signals == nil {
		t.Error("deps.Signals is nil")
	}
	if deps.Cron == nil {
		t.Fatal("deps.Cron is nil")
	}
	if deps.Chain == nil {
		t.Error("deps.Chain is nil")
	}
	if deps.Rotator == nil {
		t.Error("deps.Rotator is nil")
	}

	next, err := deps.Cron.Parse("* * * * *")
	if err != nil {
		t.Fatalf("deps.Cron.Parse returned error: %v", err)
	}
	if got := next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); got.IsZero() {
		t.Fatal("deps.Cron.Parse returned zero next time")
	}
}
