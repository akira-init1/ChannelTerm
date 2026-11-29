import { isManagementToken } from "./host/config";
import { execFile } from "node:child_process";
import { homedir } from "node:os";
import { delimiter, isAbsolute, join, resolve } from "node:path";

export interface AgentBinary {
  file: string;
  prefix: string[];
  searchPath?: string;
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
