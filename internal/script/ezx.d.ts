// TypeScript definitions for the ezx container bootstrap runtime.
// Generate this file from your pinned binary with: ezx types > ezx.d.ts

declare module "ezx" {
  export type LogLevel = "DEBUG" | "INFO" | "WARN" | "ERROR";
  export type LogDest = "stdout" | "stderr" | "discard" | "capture" | "file";
  export type WaitMode = "started" | "ready" | "exit";
  export type RestartMode = "never" | "always" | "on-failure";
  export type ProbeType = "exec" | "tcp" | "http";
  export type ReopenMode = "signal" | "copytruncate";
  export type OnMissingPidMode = "skip" | "fail";
  export type ValueFormat = "" | "raw" | "quote" | "auto";
  export type ArgFormat = "" | "flag-value" | "flag-space" | "bare-flag" | "raw";
  export type NameTransform = "" | "lower" | "upper" | "snake-to-dot" | "snake-to-camel" | "snake-to-kebab";

  export interface LogConfig {
    stdout?: LogDest;
    stderr?: LogDest;
    filePath?: string;
    maxBytes?: number;
    maxBackups?: number;
    compress?: boolean;
  }

  export interface TCPProbe {
    host: string;
    port: number;
  }

  export interface HTTPProbe {
    url: string;
    method?: string;
    expectStatus?: number;
  }

  export interface Probe {
    type?: ProbeType;
    any?: Probe[];
    all?: Probe[];
    exec?: string[];
    user?: string;
    group?: string;
    env?: string[];
    execExpect?: string;
    execExpectExact?: boolean;
    tcp?: TCPProbe;
    http?: HTTPProbe;
    interval?: number;
    timeout?: number;
    maxAttempts?: number;
  }

  export interface RestartPolicy {
    mode?: RestartMode;
    maxRetries?: number;
    backoff?: number;
  }

  export interface ShutdownConfig {
    signal?: number;
    timeout?: number;
    forceKill?: boolean;
  }

  export interface LogRotateFile {
    include: string;
    maxBytes?: number;
    maxBackups?: number;
    signal?: string;
  }

  export interface OversizedConfig {
    maxBytes: number;
    keepTailBytes: number;
    compress?: boolean;
  }

  export interface LogRotateConfig {
    filePath?: string;
    files?: LogRotateFile[];
    exclude?: string[];
    maxBytes?: number;
    maxBackups?: number;
    compress?: boolean;
    signal?: string;
    reopen?: ReopenMode;
    interval?: number;
    onMissingPid?: OnMissingPidMode;
    oversized?: OversizedConfig;
  }

  export interface CronSchedule {
    expression: string;
    timezone?: string;
  }

  export interface SchedulerConfig {
    schedule: CronSchedule;
    initialDelay?: number;
    minInterval?: number;
    gate?: Probe;
    maxRetries?: number;
    tick?: () => void;
  }

  export interface HealthConfig {
    readyProbe?: Probe;
  }

  export interface EnvCondition {
    name?: string;
    value?: string;
  }

  export interface ArgOperation {
    flag?: string;
    format?: ArgFormat;
    value?: string;
    fromEnv?: string;
    fromEnvPattern?: string;
    split?: string;
    when?: EnvCondition;
    nameTransform?: NameTransform;
  }

  export interface FileOperation {
    type: string;
    pattern?: string;
    blockEnd?: string;
    marker?: string;
    value?: string;
    fromEnv?: string;
    fromEnvPattern?: string;
    source?: string;
    nameTransform?: NameTransform;
    valueFormat?: ValueFormat;
    when?: EnvCondition;
  }

  export interface FileProvision {
    path: string;
    operations?: FileOperation[];
    permission?: number;
    owner?: string;
    when?: EnvCondition;
    createOnly?: boolean;
  }

  export interface Process {
    binaryPath?: string;
    arguments?: string[];
    argOperations?: ArgOperation[];
    environment?: string[];
    filterEnv?: string[];
    filterEnvPattern?: string[];
    workingDir?: string;
    user?: string;
    group?: string;
    log?: LogConfig;
  }

  export interface Dependency {
    name: string;
    waitFor?: WaitMode;
  }

  export interface ProcessNode {
    name: string;
    optional?: boolean;
    process: Process;
    files?: FileProvision[];
    needParentReady?: boolean;
    readiness?: Probe;
    readinessFunc?: () => boolean;
    restart?: RestartPolicy;
    shutdown?: ShutdownConfig;
    logRotate?: LogRotateConfig;
    exec?: boolean;
    oneshot?: boolean;
    scheduler?: SchedulerConfig;
    forwardSignals?: string[];
    health?: HealthConfig;
    onStart?: () => void;
    onReady?: () => void;
    onExit?: (code: number) => void;
    children?: ProcessNode[];
    dependsOn?: string[];
    dependsOnEdges?: Dependency[];
  }

  export interface ProcessChain {
    nodes?: ProcessNode[];
    roots?: ProcessNode[];
    execDefault?: boolean;
  }

  export interface EnvModule {
    get(name: string, def?: string): string;
    has(name: string): boolean;
    isTruthy(name: string, def?: string): boolean;
    normalizeBool(value: string): string;
    all(): Record<string, string>;
    int(name: string, def?: number): number;
    bool(name: string, def?: boolean): boolean;
    list(name: string, sep: string, def?: string[]): string[];
  }

  export interface EditorOptions {
    separator?: string;
    comment?: string;
  }

  export interface FragmentOptions {
    after?: string;
  }

  export interface FileEditor {
    path(): string;
    read(): string;
    readLines(): string[];
    writeLines(lines: string[]): void;
    replace(content: string): void;
    append(content: string): void;
    remove(pattern: string): void;
    ensure(line: string): void;
    upsert(pattern: string, value: string): void;
    insertBefore(pattern: string, content: string): void;
    insertAfter(pattern: string, content: string): void;
    replaceBlock(startPattern: string, endPattern: string, value: string): void;
    setBlock(startPattern: string, endPattern: string, marker: string, value: string): void;
    property(key: string, value: string): void;
    line(pattern: string, replacement: string): void;
    add(key: string, value: string): void;
    addAll(key: string, values: string[]): void;
    repeat(key: string, value: string): void;
    raw(text: string): void;
    wrap(open: string, close: string): FileEditor;
    section(name: string): FileEditor;
    sectionNamed(name: string, begin: string, end: string): FileEditor;
    reset(): void;
    removeScope(pattern: string): void;
    fragment(name: string, path: string, opts?: FragmentOptions): void;
    define(name: string, value: string): void;
  }

  export interface EditorModule {
    open(path: string, opts?: EditorOptions): FileEditor;
  }

  export interface SpawnedProcess {
    start(env?: string[]): void;
    wait(): number;
    signal(name: string): void;
    kill(): void;
    pid(): number;
  }

  export interface RunProcessOptions {
    name?: string;
    process: Process;
    onStdout?: (line: string) => void;
    onStderr?: (line: string) => void;
    timeout?: number;
    check?: boolean;
  }

  export interface CaptureResult {
    code: number;
    stdout: string;
    stderr: string;
  }

  export interface ShellProcessOptions {
    name?: string;
    user?: string;
    group?: string;
    workingDir?: string;
    env?: string[];
    filterEnv?: string[];
    filterEnvPattern?: string[];
    check?: boolean;
  }

  export interface ProcessModule {
    spawn(node: ProcessNode): SpawnedProcess;
    exec(node: ProcessNode): void;
    dropPrivileges(user: string, group?: string): void;
    run(opts: RunProcessOptions): number;
    capture(opts: RunProcessOptions): CaptureResult;
    shell(cmd: string, opts?: ShellProcessOptions): number;
    sleep(ns: number): void;
  }

  export interface LogModule {
    debug(format: string, ...args: unknown[]): void;
    info(format: string, ...args: unknown[]): void;
    warn(format: string, ...args: unknown[]): void;
    error(format: string, ...args: unknown[]): void;
    enabled(level: LogLevel): boolean;
  }

  export interface ChainModule {
    run(chain: ProcessChain): void;
  }

  export interface FSInfo {
    name: string;
    size: number;
    mode: number;
    isDir: boolean;
    modTime: Date | string;
  }

  export interface WriteFileOptions {
    mode?: number;
    owner?: string;
    recursive?: boolean;
  }

  export interface CopyOptions {
    overwrite?: boolean;
    dereference?: boolean;
    preserveOwner?: boolean;
  }

  export interface FSModule {
    stat(path: string): FSInfo;
    exists(path: string): boolean;
    mkdir(path: string, perm: number): void;
    mkdirAll(path: string, perm: number): void;
    chmod(path: string, perm: number): void;
    chmodRecursive(path: string, perm: number): void;
    chown(path: string, owner: string): void;
    chownRecursive(path: string, owner: string): void;
    readDir(path: string): string[];
    glob(pattern: string): string[];
    remove(path: string): void;
    removeAll(path: string): void;
    symlink(target: string, newpath: string): void;
    realpath(path: string): string;
    tempFile(dir: string, pattern: string): string;
    tempDir(dir: string, pattern: string): string;
    umask(mask: number): number;
    rename(oldPath: string, newPath: string): void;
    write(path: string, content: string, opts?: WriteFileOptions): string;
    ensureDir(path: string, opts?: WriteFileOptions): void;
    which(cmd: string): boolean;
    copy(src: string, dest: string, opts?: CopyOptions): void;
    copyTree(src: string, dest: string, opts?: CopyOptions): void;
  }

  export interface HTTPOptions {
    url: string;
    method?: string;
    headers?: Record<string, string>;
    query?: Record<string, string>;
    body?: string;
    json?: unknown;
    timeout?: number;
    followRedirects?: boolean;
    expectStatus?: number[];
    check?: boolean;
  }

  export interface HTTPResult {
    ok: boolean;
    status: number;
    statusText: string;
    headers: Record<string, string>;
    body: string;
  }

  export interface DownloadOptions {
    timeout?: number;
    mode?: number;
    overwrite?: boolean;
    verifySha256?: string;
    headers?: Record<string, string>;
  }

  export interface DownloadResult {
    bytes: number;
    sha256: string;
    dest: string;
  }

  export interface NetModule {
    http(opts: HTTPOptions): HTTPResult;
    download(url: string, dest: string, opts?: DownloadOptions): DownloadResult;
  }

  export interface CryptoModule {
    sha256(value: string): string;
    sha256File(path: string): string;
    base64Encode(value: string): string;
    base64Decode(value: string): string;
    randomHex(n: number): string;
  }

  export interface ExtractOptions {
    mode?: number;
    stripComponents?: number;
  }

  export interface ArchiveSource {
    source: string;
    dest?: string;
  }

  export interface CreateArchiveOptions {
    baseDir?: string;
  }

  export interface ArchiveModule {
    extract(path: string, dest: string, opts?: ExtractOptions): void;
    create(path: string, entries: Array<string | ArchiveSource>, opts?: CreateArchiveOptions): void;
  }

  export interface HealthModule {
    setReady(ready: boolean): void;
    ready(): boolean;
  }

  export interface ProbeModule {
    tcp(host: string, port: number): boolean;
    http(url: string, expectStatus?: number): boolean;
    exec(...cmd: string[]): boolean;
    disk(path: string, minFreePercent: number, minFreeMB: number): boolean;
    process(name: string): boolean;
    zombies(): number;
  }

  export interface SchedulerStatus {
    exists: boolean;
    inflight: boolean;
  }

  export interface SchedulerEveryOptions {
    timezone?: string;
    initialDelay?: number;
    minInterval?: number;
    gate?: Probe;
  }

  export interface SchedulerModule {
    build(cfg: SchedulerConfig): SchedulerConfig;
    parse(expr: string): string;
    trigger(name: string): boolean;
    status(name: string): SchedulerStatus;
    every(expr: string, fn: () => void, opts?: SchedulerEveryOptions): SchedulerConfig;
  }

  export type RouteHandler = () => unknown;

  export interface RouteModule {
    get(path: string, handler: RouteHandler): void;
    post(path: string, handler: RouteHandler): void;
    put(path: string, handler: RouteHandler): void;
    delete(path: string, handler: RouteHandler): void;
  }

  export interface YamlOptions {
    indent?: number;
  }

  export interface YamlModule {
    build(obj: Record<string, unknown>, opts?: YamlOptions): string;
  }

  export interface ConfigOptions {
    separator?: string;
    valueFormat?: "none" | "quote" | "auto" | string;
  }

  export interface ConfigSection {
    set(key: string, value: unknown): ConfigSection;
    setIf(key: string, value: string): ConfigSection;
    setFlag(key: string, truthy: boolean): ConfigSection;
    setFromEnv(envName: string, key: string): ConfigSection;
  }

  export interface ConfigBuilder {
    withSeparator(sep: string): ConfigBuilder;
    withValueFormat(vf: string): ConfigBuilder;
    withOptions(o: ConfigOptions): ConfigBuilder;
    comment(text: string): ConfigBuilder;
    blank(): ConfigBuilder;
    set(key: string, value: unknown): ConfigBuilder;
    setIf(key: string, value: string): ConfigBuilder;
    setFlag(key: string, truthy: boolean): ConfigBuilder;
    setFromEnv(envName: string, key: string): ConfigBuilder;
    section(name: string): ConfigSection;
    rows(rows: string[][]): ConfigBuilder;
    build(): string;
  }

  export interface ConfigModule {
    build(spec: Record<string, unknown>): string;
    builder(opts?: ConfigOptions): ConfigBuilder;
  }

  export interface ShellModule {
    quote(value: string): string;
  }

  export interface Ezx {
    env: EnvModule;
    editor: EditorModule;
    process: ProcessModule;
    log: LogModule;
    chain: ChainModule;
    fs: FSModule;
    net: NetModule;
    crypto: CryptoModule;
    archive: ArchiveModule;
    health: HealthModule;
    probe: ProbeModule;
    scheduler: SchedulerModule;
    api: RouteModule;
    yaml: YamlModule;
    config: ConfigModule;
    shell: ShellModule;
  }

  export const env: EnvModule;
  export const editor: EditorModule;
  export const process: ProcessModule;
  export const log: LogModule;
  export const chain: ChainModule;
  export const fs: FSModule;
  export const net: NetModule;
  export const crypto: CryptoModule;
  export const archive: ArchiveModule;
  export const health: HealthModule;
  export const probe: ProbeModule;
  export const scheduler: SchedulerModule;
  export const api: RouteModule;
  export const yaml: YamlModule;
  export const config: ConfigModule;
  export const shell: ShellModule;

  const ezx: Ezx;
  export default ezx;
}
