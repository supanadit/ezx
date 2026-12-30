// Multi-file TypeScript entrypoint demonstrating:
//   - ESM imports from "ezx" and local .ts modules (./config, ./probes)
//   - Strongly-typed ProcessChain / ProcessNode DAG
//   - Oneshot init step -> supervised main process + optional sidecar
//   - Declarative readiness probes + lifecycle callbacks (onStart/onReady/onExit)
//
// Run:
//   ezx bootstrap examples/typescript/main.ts
//
// Type-check:
//   ezx types > ezx.d.ts && tsc -p examples/typescript/tsconfig.json --noEmit

import { chain, fs, log, type ProcessChain } from "ezx";
import { loadSettings, provisionConfigs } from "./config";
import { checkHostPreflight, fileExistsProbe, markReady } from "./probes";

const settings = loadSettings();
const readyMarker = `${settings.workDir}/app.ready`;

log.info("bootstrapping %s in %s", settings.appName, settings.workDir);

const graph: ProcessChain = {
  nodes: [
    // 1. Callback-only oneshot init: runs preflight + config provisioning.
    //    Dependents wait until this finishes cleanly before starting.
    {
      name: "init",
      oneshot: true,
      process: {},
      onStart: () => {
        checkHostPreflight(settings.workDir);
        provisionConfigs(settings);
      },
    },
    // 2. Main service: starts only after `init` exits 0.
    {
      name: "app",
      dependsOnEdges: [{ name: "init", waitFor: "exit" }],
      process: {
        binaryPath: "/bin/sh",
        arguments: [
          "-c",
          `echo "app listening on :${settings.port}"; touch "${readyMarker}"; sleep 0.4; echo "app exiting cleanly"`,
        ],
        environment: [`APP_CONFIG=${settings.configPath}`],
        filterEnvPattern: ["^AWS_SECRET_.*$"],
      },
      readiness: fileExistsProbe(readyMarker),
      onReady: () => markReady(true),
      onExit: (code: number) => {
        markReady(false);
        log.info("app exited with code %d", code);
      },
    },
    // 3. Optional sidecar: starts once `app` is ready; non-fatal if it exits.
    {
      name: "metrics-sidecar",
      optional: true,
      dependsOnEdges: [{ name: "app", waitFor: "ready" }],
      process: {
        binaryPath: "/bin/sh",
        arguments: ["-c", `echo "sidecar reading ${settings.yamlPath}"; sleep 0.2`],
      },
    },
  ],
};

chain.run(graph);

// Clean up temporary directory if we created one.
if (fs.exists(settings.workDir) && settings.workDir.includes("ezx-ts-app-")) {
  fs.removeAll(settings.workDir);
}
log.info("multi-file TypeScript bootstrap finished");
