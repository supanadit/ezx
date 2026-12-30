# `ezx` Examples

Runnable JavaScript and TypeScript bootstrap scripts demonstrating `ezx`'s process supervision, file/config management, HTTP control plane, scheduling, and native container toolbox.

Run any example with:

```sh
ezx bootstrap <path-to-script>
# or from source:
go run ./app bootstrap <path-to-script>
```

## TypeScript Authoring & Type Checking

`ezx` transpiles `.ts`/`.tsx` entrypoints and imported `.ts` modules automatically (using embedded `esbuild` + `sobek`) with ESM `import`/`export` support.

Generate `ezx.d.ts` from your pinned `ezx` binary for IDE autocomplete and `tsc --noEmit` checks:

```sh
ezx types > ezx.d.ts
tsc -p examples/typescript/tsconfig.json --noEmit
```

## Catalog

### Quick Start & TypeScript
| Example | What it demonstrates |
|---|---|
| [bootstrap/demo.js](bootstrap/demo.js) | Minimal JS entrypoint: `env`, `editor`, `chain`, `log` |
| [bootstrap/demo.ts](bootstrap/demo.ts) | Minimal TS entrypoint with `import { env, log } from "ezx"` |
| [typescript/main.ts](typescript/main.ts) | Full multi-file TypeScript project (`./config`, `./probes`, `tsconfig.json`), typed `ProcessChain` DAG, oneshot init, probes, and optional sidecar |
| [bootstrap/api-surface.js](bootstrap/api-surface.js) | Tour of the full `require("ezx")` API surface |

### Process Supervision, DAGs & Lifecycle
| Example | What it demonstrates |
|---|---|
| [bootstrap/dag.js](bootstrap/dag.js) | Flat dependency graph (`nodes` + `dependsOn`) with fan-in and shared deps |
| [bootstrap/edge-wait.js](bootstrap/edge-wait.js) | Per-edge wait modes (`dependsOnEdges`: `"started"`, `"ready"`, `"exit"`) |
| [bootstrap/oneshot-init.js](bootstrap/oneshot-init.js) | Init DAG (`oneshot: true`) → `exec: true` PID 1 handoff |
| [bootstrap/process-tree.js](bootstrap/process-tree.js) | Legacy nested `roots`/`children` tree with `needParentReady` |
| [bootstrap/restart.js](bootstrap/restart.js) | Restart policies (`on-failure`, `maxRetries`, `backoff`) & graceful shutdown |
| [bootstrap/env-filtering.js](bootstrap/env-filtering.js) | Stripping secrets/config vars (`filterEnv`, `filterEnvPattern`) before spawn |
| [bootstrap/arg-building.js](bootstrap/arg-building.js) | Declarative env-to-CLI-arg rules (`argOperations`) |

### Control Plane, Scheduling & Log Rotation
| Example | What it demonstrates |
|---|---|
| [bootstrap/control-plane.ts](bootstrap/control-plane.ts) | Custom HTTP routes (`ezx.api`), cron callbacks (`scheduler.every`/`trigger`/`status`), `/readyz` (`health.setReady`), and host probes (`probe.disk`/`zombies`) |
| [bootstrap/log-rotation.js](bootstrap/log-rotation.js) | `ezx`-owned stdout/stderr file logging with size-based rotation & gzip |
| [bootstrap/log-rotation-app.js](bootstrap/log-rotation-app.js) | App-owned log rotation (`logRotate`) with fsnotify + reopen signals (`USR1`) |

### Config Generation, File Editing & Native Toolbox
| Example | What it demonstrates |
|---|---|
| [bootstrap/toolbox-pipeline.ts](bootstrap/toolbox-pipeline.ts) | End-to-end zero-shell TS pipeline: `config`, `editor`, `yaml`, `crypto`, `archive`, `fs`, `shell.quote`, and `process.capture` |
| [bootstrap/config-builder.js](bootstrap/config-builder.js) | Declarative `config.build` & fluent `config.builder` (KV, INI, tables) |
| [bootstrap/fluent-editor.js](bootstrap/fluent-editor.js) | Idempotent structural editing (`property`, `section`, `wrap`, `fragment`, `define`) |
| [bootstrap/imperative-editor.js](bootstrap/imperative-editor.js) | Imperative line/block editing with `editor.open` |
| [bootstrap/file-provisioning.js](bootstrap/file-provisioning.js) | Declarative `files` (`FileProvision` / `FileOperation`) attached to nodes |
| [bootstrap/native-ops.js](bootstrap/native-ops.js) | Stdlib replacements for `curl`, `cp`, `sha256sum`, `tar`, `sleep`, `timeout` |

### Real-World Container Entrypoint
| Example | What it demonstrates |
|---|---|
| [bootstrap/postgres.js](bootstrap/postgres.js) | Full PostgreSQL `docker-entrypoint.sh` ported to `ezx` (first-run `initdb`, init scripts, `postgresql.conf`/`pg_hba.conf`, privilege drop) |
