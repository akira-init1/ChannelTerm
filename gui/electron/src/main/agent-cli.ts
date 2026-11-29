import { isManagementToken } from "./host/config";
import { execFile } from "node:child_process";
import { constants } from "node:fs";
import { access, readFile, stat } from "node:fs/promises";
import { homedir } from "node:os";
import {
  basename,
  delimiter,
  dirname,
  isAbsolute,
  join,
  resolve,
  sep,
} from "node:path";

export interface AgentBinary {
  file: string;
  prefix: string[];
  entry?: string;
  searchPath?: string;
}
async function executable(path: string) {
  try {
    await access(path, constants.X_OK);
    return (await stat(path)).isFile();
  } catch {
    return false;
  }
}
function directories(path: string) {
  return path
    .split(delimiter)
    .map((p) => p.trim().replace(/^"(.*)"$/, "$1"))
    .filter(isAbsolute);
}

// Prefer current Windows PATH entries while retaining launch-specific additions.
export function mergeAgentPath(current: string, inherited: string) {
  const paths = new Map<string, string>();
  for (const dir of [...directories(current), ...directories(inherited)]) {
    const key =
      process.platform === "win32" ? resolve(dir).toLowerCase() : resolve(dir);
    if (!paths.has(key)) paths.set(key, dir);
  }
  return [...paths.values()].join(delimiter);
}

export async function agentSearchPath(signal?: AbortSignal) {
  const inherited = mergeAgentPath("", process.env.PATH ?? "");
  const root = process.env.SystemRoot;
  if (process.platform !== "win32" || !root || !isAbsolute(root))
    return inherited;
  try {
    const current = await runAgent(
      {
        file: join(
          root,
          "System32",
          "WindowsPowerShell",
          "v1.0",
          "powershell.exe",
        ),
        prefix: [],
      },
      [
        "-NoProfile",
        "-NonInteractive",
        "-Command",
        "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); [Console]::Write([string]::Join(';', @([Environment]::GetEnvironmentVariable('Path', 'Machine'), [Environment]::GetEnvironmentVariable('Path', 'User'))))",
      ],
      signal,
    );
    return mergeAgentPath(current, inherited);
  } catch {
    signal?.throwIfAborted();
    return inherited;
  }
}

// Windows shims identify a package entry point. Launch it directly without a shell.
async function resolveBinary(
  path: string,
  searchPath: string,
): Promise<AgentBinary | undefined> {
  if (!(await executable(path))) return;
  if (process.platform !== "win32" || /\.exe$/i.test(path))
    return { file: path, prefix: [], entry: path, searchPath };
  if (!/\.cmd$/i.test(path)) return;
  // The entry can disappear during a PATH refresh or a package update.
  let shim: string;
  try {
    if ((await stat(path)).size > 8192) return;
    shim = await readFile(path, "utf8");
  } catch {
    return;
  }
  const dir = dirname(path);
  const entry =
    /"%dp0%[\\/](node_modules|\.\.)[\\/]((?:@[a-z0-9_-]+[\\/])?[a-z0-9._-]+(?:[\\/][a-z0-9._-]+)*\.(exe|c?js|mjs))"\s+%\*/i.exec(
      shim,
    );
  if (!entry) return;
  const [, prefix, target, extension] = entry;
  if (
    !target ||
    !extension ||
    target.split(/[\\/]/).some((s) => s === "." || s === "..")
  )
    return;
  if (
    prefix === ".." &&
    (basename(dir) !== ".bin" || basename(dirname(dir)) !== "node_modules")
  )
    return;
  const root = prefix === ".." ? dirname(dir) : join(dir, "node_modules");
  const script = resolve(root, target);
  if (!script.startsWith(root + sep) || !(await executable(script))) return;
  if (extension.toLowerCase() === "exe") {
    if (
      basename(script).toLowerCase() ===
      basename(path).slice(0, -4).toLowerCase() + ".exe"
    )
      return { file: script, prefix: [], entry: path, searchPath };
    return;
  }
  for (const nodeDir of [dir, ...directories(searchPath)]) {
    const file = join(nodeDir, "node.exe");
    if (await executable(file))
      return { file, prefix: [script], entry: path, searchPath };
  }
}
export async function findAgent(
  name: string,
  selected?: string,
  searchPath = process.env.PATH ?? "",
) {
  if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(name)) return;
  if (selected) {
    const allowed =
      process.platform === "win32"
        ? [name.toLowerCase() + ".exe", name.toLowerCase() + ".cmd"].includes(
            basename(selected).toLowerCase(),
          )
        : basename(selected) === name;
    return isAbsolute(selected) && allowed
      ? resolveBinary(selected, searchPath)
      : undefined;
  }
  for (const dir of directories(searchPath)) {
    for (const suffix of process.platform === "win32"
      ? [".exe", ".cmd"]
      : [""]) {
      const binary = await resolveBinary(join(dir, name + suffix), searchPath);
      if (binary) return binary;
    }
  }
}
export function runAgent(
  binary: AgentBinary,
  args: string[],
  signal?: AbortSignal,
  env: NodeJS.ProcessEnv = process.env,
  options?: {
    credential?: { name: string; token: string };
    exitCode?: number;
    help?: boolean;
  },
): Promise<string> {
  if (options?.credential && isManagementToken(options.credential.token))
    return Promise.reject(
      new Error("Agent command requires an Agent credential."),
    );
  const clean = { ...env };
  for (const key of Object.keys(clean)) {
    if (
      /^(CHANNELTERM_HTTP_AUTH_TOKEN$|CHANNELTERM_AGENT_)/i.test(key) ||
      (binary.searchPath !== undefined &&
        (key === "PATH" ||
          (process.platform === "win32" && key.toUpperCase() === "PATH")))
    )
      delete clean[key];
  }
  if (binary.searchPath !== undefined) clean.PATH = binary.searchPath;
  if (
    options?.credential &&
    /^CHANNELTERM_AGENT_[0-9A-F]{16}$/.test(options.credential.name)
  )
    clean[options.credential.name] = options.credential.token;
  return new Promise((resolve, reject) => {
    execFile(
      binary.file,
      [...binary.prefix, ...args],
      {
        cwd: homedir(),
        env: clean,
        encoding: "utf8",
        windowsHide: true,
        shell: false,
        signal,
        timeout: 6000,
        killSignal: "SIGKILL",
        maxBuffer: 256 * 1024,
      },
      (error, stdout, stderr) => {
        if (
          error &&
          (typeof error.code !== "number" ||
            error.code !== options?.exitCode ||
            error.killed ||
            error.signal)
        )
          reject(new Error("Agent command failed."));
        else resolve(options?.help ? stdout + "\n" + stderr : stdout);
      },
    ).stdin?.end();
  });
}
