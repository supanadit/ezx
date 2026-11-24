package domain

import "time"

// CronSchedule is a 5-field cron expression ("minute hour day month weekday")
// with an optional timezone. Empty Timezone means the process's local time.
// Field grammar matches the shell backup-scheduler conventions: "*", "*/N",
// "N", "N-M", "N,M,K", and "N-M/S".
type CronSchedule struct {
	// Expression is the 5-field cron expression, e.g. "0 2 * * *".
	Expression string
	// Timezone is an IANA name (e.g. "UTC", "Asia/Jakarta") applied when
	// evaluating the expression. Empty means the process's local time.
	Timezone string
}

// SchedulerConfig turns a ProcessNode into a scheduled (cron-driven) process:
// the orchestrator runs the node's Process on each tick instead of once at
// start. It is generic — any process can be scheduled. The optional Gate is a
// readiness probe consulted each tick; while it fails, the tick is skipped
// (e.g. postgres scripts gate backups on primary-role).
type SchedulerConfig struct {
	// Schedule is the cron expression driving ticks.
	Schedule CronSchedule
	// InitialDelay is how long to wait before the first tick evaluation.
	// Zero means start evaluating immediately.
	InitialDelay time.Duration
	// MinInterval dedupes ticks: a job never runs twice within this window.
	// Zero defaults to one minute, matching the per-minute dedup of the shell
	// scheduler it replaces.
	MinInterval time.Duration
	// Gate, when set, is checked before each tick. A failing probe skips the
	// tick (but the loop continues). Nil means the tick always runs.
	Gate *Probe
	// MaxRetries caps consecutive per-tick restarts of the tick process;
	// <=0 means unlimited (the tick process is restarted on failure).
	MaxRetries int
	// Tick, when set, runs a Go callback on each tick instead of spawning the
	// node's Process. Go-only (not serializable); the script delivery layer
	// binds it from a JS function via the runtime invoker. Used by
	// scheduler.every. It must be short and non-blocking.
	Tick func()
}

// Trigger is a handle to fire a scheduled node's tick action immediately,
// outside its cron schedule (e.g. from a user-defined API route). It is safe
// to call concurrently with the node's ticker loop; calls are serialized
// per-node so at most one tick is in-flight at a time.
