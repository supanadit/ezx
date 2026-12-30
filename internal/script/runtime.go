package script

import (
	"context"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/logging"
	"github.com/supanadit/ezx/pkg/scriptengine"
)

// Deps bundles the services the aggregate ezx host module exposes to scripts.
// All fields are language-neutral Ports declared by this package (or by the
// owning modules); no scripting-engine type appears here, so the same
// delivery code serves any engine implementing scriptengine.Engine.
type Deps struct {
	// Ctx is the app-level cancellation context for the running script; it
	// interrupts spawned processes and running chains on SIGTERM.
	Ctx context.Context
	// Env is the environment-variable service exposed as ezx.env.
	Env EnvService
	// Crypto hashes/encodes for ezx.crypto.
	Crypto CryptoService
	// Route registers user-defined HTTP routes for ezx.api.
	Route RouteService
	// Net performs outbound HTTP work for ezx.net.
	Net NetService
	// Archive creates and extracts archives for ezx.archive.
	Archive ArchiveService
	// Filesystem performs filesystem work for ezx.fs.
	Filesystem FilesystemService
	// Config builds config text and YAML for ezx.config and ezx.yaml.
	Config ConfigService
	// Log is the structured logger exposed as ezx.log.
	Log logging.Logger
	// Proc spawns per-node process handles for ezx.process.
	Proc func(node domain.ProcessNode) ProcessHandle
	// Execer replaces the process image for ezx.process.exec.
	Execer func(p domain.Process, env []string) error
	// DropPrivs drops ezx's own privileges for ezx.process.dropPrivileges.
	DropPrivs func(user, group string) error
	// Editors opens file editors for ezx.editor.
	Editors EditorService
	// Probes runs readiness/health checks for ezx.probe.
	Probes ProbeChecker
	// Chain runs declarative process trees for ezx.chain (may be nil).
	Chain ChainRunner
	// ChainService normalizes/validates chains before running them.
	ChainService ChainService
	// Ready flips the readiness state surfaced by /readyz (may be nil).
	Ready Readiness
	// Sched triggers and observes scheduled nodes (may be nil).
	Sched SchedulerControl
	// Callbacks invokes script-provided functions for ezx.api handlers
	// (nil = engine without callback support).
	Callbacks scriptengine.Invoker
	// Gate is the scripting engine's entry gate (nil = engine without
	// callback support). Blocking host calls park through it, which is what
	// admits lifecycle and scheduler callbacks while the script is suspended.
	Gate scriptengine.Gate
}

// EzxModule is the aggregate module exposed to scripts as require("ezx"). It
// bundles the individual host modules under one namespace:
//
//	const { env, editor, process, log, chain, fs } = require("ezx");
type EzxModule struct {
	Env       *EnvModule       `goja:"env"`
	Editor    *EditorModule    `goja:"editor"`
	Process   *ProcessModule   `goja:"process"`
	Log       *LogModule       `goja:"log"`
	Chain     *ChainModule     `goja:"chain"`
	FS        *FSModule        `goja:"fs"`
	Net       *NetModule       `goja:"net"`
	Crypto    *CryptoModule    `goja:"crypto"`
	Archive   *ArchiveModule   `goja:"archive"`
	Health    *HealthModule    `goja:"health"`
	Probe     *ProbeModule     `goja:"probe"`
	Scheduler *SchedulerModule `goja:"scheduler"`
	Route     *RouteModule     `goja:"api"`
	YAML      *YamlModule      `goja:"yaml"`
	Config    *ConfigModule    `goja:"config"`
	Shell     *ShellModule     `goja:"shell"`
}

// NewEzxModule builds the aggregate ezx module from the given dependencies.
func NewEzxModule(d Deps) *EzxModule {
	return &EzxModule{
		Env:       NewEnvModule(d.Env),
		Crypto:    NewCryptoModule(d.Crypto),
		Route:     NewRouteModule(d.Route),
		Editor:    NewEditorModule(d.Editors),
		Process:   NewProcessModule(processModuleDeps{ctx: d.Ctx, factory: d.Proc, exec: d.Execer, dropPrivs: d.DropPrivs, inv: d.Callbacks, gate: d.Gate}),
		Log:       NewLogModule(d.Log),
		Chain:     NewChainModule(d.Ctx, d.Chain, d.Gate, d.ChainService),
		FS:        NewFSModule(d.Filesystem),
		Net:       NewNetModule(d.Net),
		Archive:   NewArchiveModule(d.Archive),
		Health:    NewHealthModule(d.Ready),
		Probe:     NewProbeModule(d.Ctx, d.Probes),
		Scheduler: NewSchedulerModule(d.Sched, d.Callbacks),

		YAML:   NewYamlModule(d.Config),
		Config: NewConfigModule(d.Config),
		Shell:  NewShellModule(),
	}
}
