import { health, log, probe, type Probe } from "ezx";

export function checkHostPreflight(workDir: string): void {
  const diskOk = probe.disk(workDir, 1, 10);
  const zombies = probe.zombies();
  log.info("preflight: diskOk=%v zombies=%d", diskOk, zombies);
}

export function markReady(ready: boolean): void {
  health.setReady(ready);
  log.info("service readiness -> %v", health.ready());
}

export function fileExistsProbe(path: string): Probe {
  return {
    type: "exec",
    exec: ["/bin/test", "-f", path],
    interval: 100e6, // 100ms
    timeout: 1e9,
    maxAttempts: 20,
  };
}
