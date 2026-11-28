import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  appendFile,
  lstat,
  mkdir,
  readFile,
  stat,
  open,
  rename,
  unlink,
} from "node:fs/promises";
import { homedir } from "node:os";
import { basename, dirname, isAbsolute, join } from "node:path";

export function tokenVariable(endpoint: string) {
  return (
    "CHANNELTERM_AGENT_" +
    createHash("sha256")
      .update(endpoint)
      .digest("hex")
      .slice(0, 16)
      .toUpperCase()
  );
}

// PowerShell receives only a fixed program on argv. The credential travels over stdin.
function windowsVariable(
  name: string,
  token: string,
  save: boolean,
): Promise<boolean> {
  const program = [
    "[Console]::InputEncoding=[Text.UTF8Encoding]::new($false)",
    "$ErrorActionPreference='Stop'",
    "$r=([Console]::In.ReadToEnd() | ConvertFrom-Json)",
    save
      ? "[Environment]::SetEnvironmentVariable($r.name,$r.token,'User')"
      : "",
    "if ([Environment]::GetEnvironmentVariable($r.name,'User') -ceq $r.token) { exit 0 } else { exit 3 }",
  ]
    .filter(Boolean)
    .join("\n");
  return new Promise((resolve, reject) => {
    const root = process.env.SystemRoot;
    if (!root || !isAbsolute(root))
      return reject(Error("Windows environment unavailable"));
    const child = spawn(
      join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
      ["-NoProfile", "-NonInteractive", "-Command", program],
      {
        windowsHide: true,
        stdio: ["pipe", "ignore", "ignore"],
        timeout: 6000,
        killSignal: "SIGKILL",
      },
    );
    child.on("error", () => reject(Error("Environment unavailable")));
    child.on("close", (code) =>
      code === 0 || code === 3
        ? resolve(code === 0)
        : reject(Error("Environment unavailable")),
    );
    child.stdin.on("error", () => reject(Error("Environment unavailable")));
    child.stdin.end(JSON.stringify({ name, token }));
  });
}
function shellFiles(name: string, home: string, env: NodeJS.ProcessEnv) {
  const dir = join(home, ".channelterm-agent-env");
  const shell = basename(env.SHELL || "");
  const literal = '"$HOME/.channelterm-agent-env/' + name + '"';
  if (shell === "fish") {
    const config = env.XDG_CONFIG_HOME || join(home, ".config");
    if (!isAbsolute(config)) throw Error("Invalid fish config");
    return {
      dir,
      profiles: [join(config, "fish", "config.fish")],
      line: "set -gx " + name + " (cat " + literal + ")",
    };
  }
  if (shell === "zsh" || shell === "bash") {
    const zdir = env.ZDOTDIR || home;
    if (!isAbsolute(zdir)) throw Error("Invalid zsh config");
    return {
      dir,
      profiles:
        shell === "bash"
          ? [join(home, ".bashrc"), join(home, ".bash_profile")]
          : [join(zdir, ".zshenv")],
      line: "export " + name + '="$(cat ' + literal + ')"',
    };
  }
  throw Error("Unsupported login shell");
}
async function readOptional(file: string) {
  try {
    const meta = await stat(file);
    if (!meta.isFile() || meta.size > 1024 * 1024)
      throw Error("Invalid shell profile");
    return await readFile(file, "utf8");
  } catch (error) {
    if (error instanceof Error && "code" in error && error.code === "ENOENT")
      return "";
    throw error;
  }
}
export async function persistentToken(
  name: string,
  token: string,
  save: boolean,
  home = homedir(),
  env = process.env,
): Promise<boolean> {
  if (!/^CHANNELTERM_AGENT_[0-9A-F]{16}$/.test(name))
    throw Error("Invalid variable");
  if (process.platform === "win32") return windowsVariable(name, token, save);
  const { dir, profiles, line } = shellFiles(name, home, env);
  // Bash reads only the first existing login profile. Preserve its normal choice.
  if (profiles.length === 2) {
    for (const file of [".bash_profile", ".bash_login", ".profile"]) {
      try {
        await lstat(join(home, file));
        profiles[1] = join(home, file);
        break;
      } catch (error) {
        if (!(
          error instanceof Error &&
          "code" in error &&
          error.code === "ENOENT"
        ))
          throw error;
      }
    }
  }
  const file = join(dir, name);
  if (save) await mkdir(dir, { mode: 0o700, recursive: true });
  try {
    const meta = await lstat(dir);
    if (
      !meta.isDirectory() ||
      (meta.mode & 0o077) !== 0 ||
      meta.uid !== process.getuid?.()
    )
      throw Error("Unsafe credential directory");
  } catch (error) {
    if (
      !save &&
      error instanceof Error &&
      "code" in error &&
      error.code === "ENOENT"
    )
      return false;
    throw error;
  }
  if (save) {
    const temp = file + "." + randomUUID();
    const handle = await open(temp, "wx", 0o600);
    try {
      try {
        await handle.writeFile(token);
      } finally {
        await handle.close();
      }
      await rename(temp, file);
    } finally {
      await unlink(temp).catch(() => {});
    }
  }
  if ((await readOptional(file)) !== token) return false;
  for (const profile of profiles) {
    if ((await readOptional(profile)).split(/\r?\n/).includes(line)) continue;
    if (!save) return false;
    await mkdir(dirname(profile), { recursive: true, mode: 0o700 });
    await appendFile(profile, "\n" + line + "\n", { mode: 0o600 });
  }
  return true;
}
