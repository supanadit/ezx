import { config, crypto, env, fs, log, shell, yaml } from "ezx";

export interface AppSettings {
  workDir: string;
  appName: string;
  port: number;
  debug: boolean;
  features: string[];
  configPath: string;
  yamlPath: string;
  secretPath: string;
}

export function loadSettings(): AppSettings {
  const workDir = env.get("EZX_EXAMPLE_DIR", fs.tempDir("", "ezx-ts-app-*"));
  return {
    workDir,
    appName: env.get("APP_NAME", "demo-service"),
    port: env.int("APP_PORT", 8080),
    debug: env.bool("APP_DEBUG", false),
    features: env.list("APP_FEATURES", ",", ["metrics", "health"]),
    configPath: `${workDir}/app.ini`,
    yamlPath: `${workDir}/runtime.yaml`,
    secretPath: `${workDir}/session.key`,
  };
}

export function provisionConfigs(s: AppSettings): void {
  fs.ensureDir(s.workDir, { mode: 0o750 });

  // Generate a persistent secret on first boot (idempotent across restarts).
  if (!fs.exists(s.secretPath)) {
    const token = crypto.randomHex(24);
    fs.write(s.secretPath, `${token}\n`, { mode: 0o600 });
    log.info("generated session key at %s (sha256=%s)", s.secretPath, crypto.sha256File(s.secretPath).slice(0, 12));
  }

  // Fluent INI configuration builder.
  const b = config.builder({ separator: " = ", valueFormat: "auto" });
  b.comment(`Generated for ${s.appName}`);
  b.section("server")
    .set("name", s.appName)
    .set("port", s.port)
    .setFlag("debug", s.debug);
  b.section("features").set("enabled", s.features.join(","));
  fs.write(s.configPath, b.build(), { mode: 0o640 });

  // Declarative YAML output for sidecars / observability agents.
  const runtimeYaml = yaml.build({
    service: {
      name: s.appName,
      port: s.port,
      debug: s.debug,
      features: s.features,
      reloadCommand: `kill -HUP $(cat ${shell.quote(s.workDir + "/app.pid")})`,
    },
  });
  fs.write(s.yamlPath, runtimeYaml, { mode: 0o644 });
}
