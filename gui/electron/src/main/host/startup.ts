import { spawn } from "node:child_process";
import { connect } from "node:net";
import { setTimeout as delay } from "node:timers/promises";
import { dirname, join } from "node:path";
import { homedir } from "node:os";
import { constants } from "node:fs";
import { mkdir, open } from "node:fs/promises";
import { hostIdentityPath } from "./config";
import { HostError } from "./errors";

// Only the isolated desktop acceptance bundle defines a different canonical
// port at build time. Runtime configuration cannot enable arbitrary spawning.
declare const __DESKTOP_FIXTURE_PORT__: number;
const companionPort =
  typeof __DESKTOP_FIXTURE_PORT__ === "undefined"
    ? 37099
    : __DESKTOP_FIXTURE_PORT__;
export const defaultHostEndpoint = `http://127.0.0.1:${companionPort}/mcp`;

/** Only the canonical local endpoint permits process creation; no PATH search. */
export function companionPath(
  root: string,
  platform = process.platform,
): string {
  return join(
    root,
    "host",
    platform === "win32" ? "channelterm.exe" : "channelterm",
  );
}

/** Refusal proves absence. Timeouts and other errors must never trigger a spawn. */
export function localListener(signal: AbortSignal): Promise<boolean> {
  return new Promise((resolve, reject) => {
    const socket = connect({ host: "127.0.0.1", port: companionPort, signal });
    const finish = (error?: Error, listening = false) => {
      socket.destroy();
      if (error) reject(error);
      else resolve(listening);
    };
    socket.once("connect", () => finish(undefined, true));
    socket.once("error", (error: NodeJS.ErrnoException) => {
      if (error.code === "ECONNREFUSED") finish();
      else
        finish(
          new HostError(
            signal.aborted ? "cancelled" : "disconnected",
            "Cannot check the local Host listener. Retry the connection.",
          ),
        );
    });
    socket.setTimeout(1000, () =>
      finish(
        new HostError(
          "disconnected",
          "Local Host listener check timed out. Retry the connection.",
        ),
      ),
    );
  });
}

/** Save the latest observed child status without inferring a Host shutdown reason.
 * The Host independently owns its rotating lifecycle journal after Main exits.
 */
export async function recordCompanionExit(
  directory: string,
  pid: number,
  code: number | null,
  signal: NodeJS.Signals | null,
): Promise<void> {
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const file = await open(
    join(directory, "companion-exit.json"),
    constants.O_CREAT | constants.O_WRONLY | (constants.O_NOFOLLOW ?? 0),
    0o600,
  );
  try {
    const json = JSON.stringify({
      time: new Date().toISOString(),
      pid,
      event: "child_exit_observed",
      code,
      signal,
    });
    // One fixed-size positional write keeps concurrent observers within the same bound.
    await file.write(Buffer.from(json.padEnd(255, " ") + "\n"), 0, 256, 0);
  } finally {
    await file.close();
  }
}

/** Start only the app-owned executable with fixed arguments and no shell/stdio. */
export function launchCompanion(
  executable: string,
  onExit: (code: number | null, signal: NodeJS.Signals | null) => void,
): Promise<void> {
  if (process.env.CHANNELTERM_INTERNAL_GUI_COMPANION_STATE === "outdated")
    return Promise.reject(
      new HostError(
        "host_companion_outdated",
        "The companion Host is outdated or could not be rebuilt. Finish shared Session work, stop its Host, run npm run host:build, then restart the GUI.",
      ),
    );
  return new Promise((resolve, reject) => {
    const env = { ...process.env };
    delete env.ELECTRON_RUN_AS_NODE;
    // A persistent standalone Host must not inherit the CLI's temporary-owner flag.
    delete env.CHANNELTERM_INTERNAL_TEMPORARY_HOST;
    const child = spawn(
      executable,
      [
        "mcp",
        "--transport",
        "http",
        "--listen",
        `127.0.0.1:${companionPort}`,
        "--path",
        "/mcp",
        "--host-origin",
        "desktop",
      ],
      {
        shell: false,
        detached: true,
        windowsHide: true,
        stdio: "ignore",
        env,
      },
    );
    child.once("exit", (code, signal) => {
      onExit(code, signal);
      const pid = child.pid;
      if (pid !== undefined) {
        // No pipes or IPC lifeline. Losing the observer cannot affect the child.
        void (async () => {
          const identity = hostIdentityPath(process.platform, env, homedir());
          await recordCompanionExit(
            join(dirname(identity), "diagnostics"),
            pid,
            code,
            signal,
          );
        })().catch(() =>
          console.error("Could not save companion exit diagnostics."),
        );
      }
    });
    child.once("error", (error: NodeJS.ErrnoException) =>
      reject(
        new HostError(
          "configuration",
          error.code === "ENOENT"
            ? "Bundled Host executable was not found. Rebuild the companion with npm run host:build, then retry."
            : "Could not start the bundled Host. Check executable permissions and the companion installation.",
        ),
      ),
    );
    child.once("spawn", () => {
      // The Host enforces idle exit independently of the window that started it.
      child.unref();
      resolve();
    });
  });
}

interface StartupDependencies {
  listening(signal: AbortSignal): Promise<boolean>;
  launch(
    onExit: (code: number | null, signal: NodeJS.Signals | null) => void,
  ): Promise<void>;
  pause(signal: AbortSignal): Promise<void>;
}

/** Readiness only; the caller must still authenticate and verify Host identity. */
export class LocalHostStartup {
  private attempt?: {
    spawned: Promise<void>;
    exit?: HostError;
    failed?: boolean;
  };
  constructor(private readonly dependencies: StartupDependencies) {}

  private start() {
    let exit: HostError | undefined;
    const spawned = this.dependencies.launch((code, signal) => {
      const status =
        signal ?? (code === null ? "unknown status" : `exit code ${code}`);
      exit = new HostError(
        "disconnected",
        `Local Host exited during startup (${status}). Check the Host lifecycle diagnostics for port 37099 and configuration errors.`,
      );
    });
    return {
      spawned,
      get exit() {
        return exit;
      },
    };
  }

  async ensure(endpoint: string, signal: AbortSignal): Promise<void> {
    if (endpoint !== defaultHostEndpoint) return;
    signal.throwIfAborted();
    // Only a probe begun after an observed failure can authorize a retry.
    // A delayed refusal belongs to the launch its concurrent caller started.
    const previous = this.attempt;
    const retry = previous?.exit || previous?.failed ? previous : undefined;
    if (await this.dependencies.listening(signal)) return;
    signal.throwIfAborted();
    if (!this.attempt || this.attempt === retry) this.attempt = this.start();
    const attempt = this.attempt;
    try {
      await attempt.spawned;
    } catch (error) {
      attempt.failed = true;
      throw error;
    }
    // A timeout must not launch a second copy while the previous process is alive.
    for (let probe = 0; probe < 40; probe++) {
      await this.dependencies.pause(signal);
      signal.throwIfAborted();
      if (await this.dependencies.listening(signal)) return;
      if (attempt.exit) throw attempt.exit;
    }
    throw new HostError(
      "disconnected",
      "Local Host did not become ready. Check the companion installation and port 37099, then retry. Restart the GUI if the Host exited during startup.",
    );
  }
}

export function localHostStartup(executable: string): LocalHostStartup {
  return new LocalHostStartup({
    listening: localListener,
    launch: (onExit) => launchCompanion(executable, onExit),
    pause: (signal) => delay(250, undefined, { signal }),
  });
}
