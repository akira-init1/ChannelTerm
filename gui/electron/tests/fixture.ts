import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { resolve } from "node:path";
import { randomBytes } from "node:crypto";

/** Run the real Go protocol stack with a disposable token and in-memory terminal. */
export async function startFixture(
  options: { idle?: boolean; executor?: boolean } = {},
) {
  const agentToken = randomBytes(32).toString("base64url");
  const token = "ctm_" + randomBytes(32).toString("hex");
  const process = spawn(
    resolve(
      "test-results",
      globalThis.process.platform === "win32" ? "host.exe" : "host",
    ),
    [],
    {
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
      env: {
        ...globalThis.process.env,
        CHANNELTERM_HTTP_AUTH_TOKEN: token,
        CHANNELTERM_FIXTURE_AGENT: agentToken,
        CHANNELTERM_FIXTURE_IDLE_TEST: options.idle ? "1" : "0",
        CHANNELTERM_FIXTURE_EXECUTOR: options.executor ? "1" : "0",
      },
    },
  );
  // Drain stderr without retaining potentially sensitive Host diagnostics.
  process.stderr.resume();
  const lines = createInterface({ input: process.stdout });
  type Reply = Record<string, string>;
  const pending: { accept(value: Reply): void; reject(error: Error): void }[] =
    [];
  let failure: Error | undefined;
  const trace = globalThis.process.env.CHANNELTERM_DESKTOP_GATE === "1";
  function fail(error: Error) {
    failure ??= error;
    for (const reader of pending.splice(0)) reader.reject(failure);
  }
  const closed = new Promise<void>((done) =>
    process.once("close", () => {
      if (trace)
        console.log(
          `Fixture exited pid=${process.pid} code=${process.exitCode} signal=${process.signalCode}`,
        );
      fail(
        new Error(
          `Fixture closed (pid=${process.pid}, code=${process.exitCode}, signal=${process.signalCode})`,
        ),
      );
      done();
    }),
  );
  process.once("error", fail);
  process.stdin.on("error", fail);
  lines.on("line", (line) => {
    const reader = pending.shift();
    if (!reader) return;
    try {
      reader.accept(JSON.parse(line) as Reply);
    } catch {
      const error = new Error("Invalid fixture response");
      reader.reject(error);
      fail(error);
    }
  });
  function next(action: string): Promise<Reply> {
    if (failure) return Promise.reject(failure);
    return new Promise((accept, reject) => {
      // The Go scanner replies in request order. A timeout loses correlation
      // for the whole stream; a late reply must never satisfy another action.
      const timer = setTimeout(() => {
        fail(
          new Error(`Fixture timeout during ${action} (pid=${process.pid})`),
        );
      }, 15000);
      pending.push({
        accept(value) {
          clearTimeout(timer);
          accept(value);
        },
        reject(error) {
          clearTimeout(timer);
          reject(error);
        },
      });
    });
  }
  async function stop() {
    process.stdin.end();
    const timer = setTimeout(() => process.kill(), 3000);
    try {
      await closed;
      if (process.exitCode !== 0)
        throw failure ?? new Error("Fixture did not exit normally");
    } finally {
      clearTimeout(timer);
    }
  }
  let ready: Reply;
  try {
    ready = await next("startup");
    if (!ready.endpoint)
      throw new Error("Fixture did not publish its endpoint");
    if (trace)
      console.log(
        `Fixture ready pid=${process.pid} port=${new URL(ready.endpoint).port}`,
      );
  } catch (error) {
    try {
      await stop();
    } catch (cleanup) {
      throw new AggregateError([error, cleanup], "Fixture startup failed");
    }
    throw error;
  }
  return {
    endpoint: ready.endpoint,
    token,
    agentToken,
    sshPort: Number(ready.ssh_port),
    knownHosts: ready.known_hosts!,
    taskRecords: ready.task_records!,
    process,
    async openMasterValve() {
      const reply = await fetch(new URL("/gui/v1/valve", ready.endpoint), {
        method: "POST",
        headers: {
          Authorization: "Bearer " + token,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({ action: "open" }),
      });
      if (!reply.ok || (await reply.json()).open !== true)
        throw new Error("Fixture operator could not open the Master Valve");
    },
    async grantSessionAccess(
      row: { session_id: string; registration_generation?: string },
      operation: "read" | "write",
      clientId?: string,
    ) {
      if (!row.registration_generation)
        throw new Error("Missing fixture registration generation");
      await this.command(
        "grant-session-access",
        JSON.stringify({
          id: row.session_id,
          generation: row.registration_generation,
          operation,
          clientId,
        }),
      );
    },
    async command(action: string, data?: string) {
      if (failure) throw failure;
      const response = next(action);
      process.stdin.write(JSON.stringify({ action, data }) + "\n");
      const reply = await response;
      if (reply.error) throw new Error(reply.error);
      return reply;
    },
    stop,
  };
}
