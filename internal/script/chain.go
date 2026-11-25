package script

import (
	"context"
	"fmt"
	"time"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/cron"
	"github.com/supanadit/ezx/pkg/scriptengine"
)

// ChainRunner is the local Port for running a process chain (R10). It is
// satisfied structurally by *workers.Service; delivery never imports the
// concrete service type.
type ChainRunner interface {
	// Run executes the chain, supervising its full dependency graph.
	Run(ctx context.Context, chain domain.ProcessChain) error
}

// ChainService normalizes and validates a process chain (consumer-owned port).
type ChainService interface {
	Normalize(c domain.ProcessChain) (domain.ProcessChain, error)
	Validate(c domain.ProcessChain) error
}

// ChainModule exposes ezx.chain: run(chain) runs a declarative process graph via
// the supervisor supervisor. It is the optional high-level helper — scripts
// may use it instead of manually orchestrating with process.spawn. It carries
// the script's cancellation context so a running chain is drained when the app
// shuts down (e.g. SIGTERM).
//
// chain.run is the main "park window": it blocks for as long as the chain is
// supervised, which is exactly when node lifecycle callbacks (onStart,
// onReady, onExit, readinessFunc) and scheduler ticks fire. It therefore parks
// the scripting engine for its whole duration, so those callbacks are admitted
// to the single-threaded VM while the script is suspended instead of racing a
// live script frame.
type ChainModule struct {
	ctx      context.Context
	svc      ChainRunner
	gate     scriptengine.Gate
	chainSvc ChainService
}

// NewChainModule returns a ChainModule backed by the given runner,
// cancelling the running chain when ctx is cancelled. gate is the scripting
// engine's callback gate; it may be nil when the engine cannot call back.
func NewChainModule(ctx context.Context, svc ChainRunner, gate scriptengine.Gate, chainSvc ChainService) *ChainModule {
	return &ChainModule{ctx: ctx, svc: svc, gate: gate, chainSvc: chainSvc}
}

// Run executes the given ProcessChain, supervising its full dependency graph.
// It first normalizes the chain (desugaring the legacy Roots/Children tree into
// the canonical flat Nodes/DependsOn form) and validates it, so the
// supervisor always receives a valid flat DAG and can focus purely on
// coordination. Validation errors (cycles, unknown deps, exec restrictions, …)
// surface to the script.
func (m *ChainModule) Run(chain domain.ProcessChain) error {
	norm, err := m.chainSvc.Normalize(chain)
	if err != nil {
		return err
	}
	if err := m.chainSvc.Validate(norm); err != nil {
		return err
	}
	if m.gate != nil {
		m.gate.Park()
		defer m.gate.Unpark()
		// Route the chain's script callbacks through the engine's admission
		// control, so a single-threaded VM is entered only while this call is
		// parked (the whole supervised duration below).
		norm.Gate = m.gate.Do
	}
	return m.svc.Run(m.ctx, norm)
}

// SchedulerControl is the local Port for triggering and observing scheduled
// nodes (R10). It is satisfied structurally by *workers.Service.
type SchedulerControl interface {
	// Trigger fires a scheduled node's tick immediately.
	Trigger(name string) bool
	// InFlight reports whether the node currently has a tick running.
	InFlight(name string) bool
	// Scheduled reports whether a scheduled node with the name exists.
	Scheduled(name string) bool
}

// SchedulerModule exposes ezx.scheduler: a generic cron-driven scheduler.
// Scripts attach a scheduler to a ProcessNode (node.scheduler = {...}) so the
// supervisor runs that node's Process on each cron tick; they can also fire
// a tick manually by name, e.g. from a user-defined API route.
//
//	const { scheduler } = require("ezx");
//	node.scheduler = scheduler.build({
//	  schedule: { expression: "0 2 * * *", timezone: "UTC" },
//	  initialDelay: 120e9,   // nanoseconds (120s)
//	  minInterval: 60e9,
//	  gate: { type: "http", http: { url: "http://localhost:8008/master" } },
//	});
//	scheduler.trigger("backup-full");   // manual fire-and-forget
//	scheduler.status("backup-full");    // { exists, inflight }
type SchedulerModule struct {
	svc SchedulerControl
	inv scriptengine.Invoker
}

// NewSchedulerModule returns a SchedulerModule backed by the given control
// port, so trigger/status reach the running scheduled nodes. svc may be nil
// in tests. inv delivers JS callbacks for scheduler.every; it may be nil when
// the engine cannot call back.
func NewSchedulerModule(svc SchedulerControl, inv scriptengine.Invoker) *SchedulerModule {
	return &SchedulerModule{svc: svc, inv: inv}
}

// Build validates the cron expression and returns the SchedulerConfig. It is
// a convenience constructor for assigning to ProcessNode.Scheduler.
func (m *SchedulerModule) Build(cfg domain.SchedulerConfig) (*domain.SchedulerConfig, error) {
	if _, err := cron.ParseCron(cfg.Schedule.Expression); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Parse validates a 5-field cron expression, returning it unchanged on success.
func (m *SchedulerModule) Parse(expr string) (string, error) {
	if _, err := cron.ParseCron(expr); err != nil {
		return "", err
	}
	return expr, nil
}

// Trigger fires a scheduled node's tick immediately (fire-and-forget, skip if
// a tick is already running). Returns false if no such node exists or it has
// been drained.
func (m *SchedulerModule) Trigger(name string) bool {
	if m.svc == nil {
		return false
	}
	return m.svc.Trigger(name)
}

// Status reports whether a scheduled node exists and whether it has a tick in
// flight.
func (m *SchedulerModule) Status(name string) map[string]any {
	if m.svc == nil {
		return map[string]any{"exists": false, "inflight": false}
	}
	return map[string]any{
		"exists":   m.svc.Scheduled(name),
		"inflight": m.svc.InFlight(name),
	}
}

// everyOpts holds the options for scheduler.every.
type everyOpts struct {
	// Timezone is an IANA name applied when evaluating the cron expression.
	Timezone string
	// InitialDelay is how long (ns) before the first tick evaluation.
	InitialDelay int64
	// MinInterval dedupes ticks (ns); <=0 defaults to one minute.
	MinInterval int64
	// Gate is a readiness probe consulted each tick; a failing probe skips it.
	Gate *domain.Probe
}

// Every registers a JS callback to run on each cron tick. It returns the
// SchedulerConfig to assign to a node's scheduler field. expr is a 5-field cron
// expression. The callback is invoked from the supervisor's scheduled-tick
// path while the script is blocked in chain.run — sobek is single-threaded, so
// the callback must only fire while the script is idle. Keep it short and
// non-blocking. This replaces the curl→HTTP→handler hack.
func (m *SchedulerModule) Every(expr string, fn any, opts ...everyOpts) (*domain.SchedulerConfig, error) {
	if _, err := cron.ParseCron(expr); err != nil {
		return nil, err
	}
	if m.inv == nil || fn == nil {
		return nil, fmt.Errorf("scheduler.every requires a scripting engine with callback support")
	}
	var o everyOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	cfg := &domain.SchedulerConfig{
		Schedule: domain.CronSchedule{Expression: expr, Timezone: o.Timezone},
		Gate:     o.Gate,
		Tick: func() {
			_, _ = m.inv.Call(fn)
		},
	}
	if o.InitialDelay > 0 {
		cfg.InitialDelay = int64ToDuration(o.InitialDelay)
	}
	if o.MinInterval > 0 {
		cfg.MinInterval = int64ToDuration(o.MinInterval)
	}
	return cfg, nil
}

func int64ToDuration(ns int64) time.Duration {
	return time.Duration(ns)
}
