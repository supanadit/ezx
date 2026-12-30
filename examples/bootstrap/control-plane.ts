// Control-plane example (TypeScript): HTTP API routes + cron scheduler + health/probes.
//
// Demonstrates:
//   - ezx.api       — custom HTTP endpoints alongside /livez, /readyz, /healthz
//   - ezx.scheduler — cron-driven callback jobs + manual trigger + status inspection
//   - ezx.health    — toggling readiness state
//   - ezx.probe     — disk & zombie host checks
//
// Run live (serves HTTP on :8081):
//   EZX_HEALTH_ADDR=:8081 ezx bootstrap examples/bootstrap/control-plane.ts
//   curl http://localhost:8081/readyz
//   curl http://localhost:8081/ops/status
//   curl -X POST http://localhost:8081/ops/backup
//
// Quick self-terminating smoke run:
//   EZX_DEMO_SECONDS=1 ezx bootstrap examples/bootstrap/control-plane.ts

import { api, chain, env, health, log, probe, scheduler, type ProcessNode } from "ezx";

let backupCount = 0;
const demoSeconds = env.int("EZX_DEMO_SECONDS", 0);

// Register user-defined HTTP endpoints on ezx's shared HTTP server.
api.get("/ops/status", () => ({
  ready: health.ready(),
  backupsCompleted: backupCount,
  scheduler: scheduler.status("backup-job"),
  diskOk: probe.disk("/", 1, 10),
  zombies: probe.zombies(),
}));

api.post("/ops/backup", () => {
  const triggered = scheduler.trigger("backup-job");
  return { triggered, status: scheduler.status("backup-job") };
});

api.post("/ops/drain", () => {
  health.setReady(false);
  return { ready: health.ready() };
});

// Cron job executed inside the parked VM (every minute, or on manual trigger).
const backupSchedule = scheduler.every(
  "* * * * *",
  () => {
    backupCount++;
    log.info("backup-job tick #%d completed", backupCount);
  },
  { timezone: "UTC", minInterval: 1e9 },
);

const appCmd =
  demoSeconds > 0
    ? `echo "control-plane demo running for ${demoSeconds}s"; sleep ${demoSeconds}`
    : `echo "control-plane running (Ctrl+C / SIGTERM to stop)"; trap 'exit 0' TERM INT; while :; do sleep 1; done`;

const nodes: ProcessNode[] = [
  {
    name: "service",
    process: {
      binaryPath: "/bin/sh",
      arguments: ["-c", appCmd],
    },
    onStart: () => {
      health.setReady(true);
      log.info("control plane ready (endpoints: GET /ops/status, POST /ops/backup, POST /ops/drain)");
    },
    onExit: () => {
      health.setReady(false);
    },
  },
  // Runs only while `service` is up; automatically drains when `service` exits.
  {
    name: "backup-job",
    dependsOn: ["service"],
    process: {},
    scheduler: backupSchedule,
  },
];

if (demoSeconds > 0) {
  nodes.push({
    name: "demo-trigger",
    oneshot: true,
    optional: true,
    dependsOn: ["backup-job"],
    process: { binaryPath: "/bin/sleep", arguments: ["0.1"] },
    onExit: () => {
      log.info("manual trigger -> %v (status=%v)", scheduler.trigger("backup-job"), scheduler.status("backup-job"));
    },
  });
}

chain.run({ nodes });
