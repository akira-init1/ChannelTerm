import { spawn } from "node:child_process";
import { isAbsolute } from "node:path";
import { type MCPSetupRequest, type MCPSetupResult } from "../shared/mcp-setup";
import { HostError } from "./host/errors";
import { hostEndpoint } from "./host/config";

type Reply = { ok: boolean; code?: string; value?: unknown };
type Preview = {
  path: string;
  before: string;
  after: string;
  existing: boolean;
  fingerprint: string;
  legacy: boolean;
  pending: boolean;
};

function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new HostError(
      "incompatible",
      "Client setup companion returned an invalid result.",
    );
  return value as Record<string, unknown>;
}

function result(reply: Reply): MCPSetupResult {
  const row = reply.value ? object(reply.value) : {};
  if (!reply.ok) {
    const code: MCPSetupResult["code"] =
      reply.code === "recovery_required"
        ? "recovery"
        : reply.code === "configuration_changed"
          ? "changed"
          : reply.code === "apply_failed"
            ? "apply"
            : "configuration";
    return { state: "failed", code };
  }
  const states = [
    "preserved",
    "applied",
    "recovered_applied",
    "rolled_back",
    "none",
  ] as const;
  const state = states.find((state) => state === row.state);
  if (!state)
    throw new HostError("incompatible", "Unknown client setup result.");
  return { state };
}

/** Main-only, window-owned local configuration workflow. No generic process IPC. */
export class DesktopMCPSetup {
  private running = false;
  get busy() {
    return this.running;
  }
  constructor(
    private readonly executable: string,
    private readonly invoke = (
      request: unknown,
      path?: string,
      signal?: AbortSignal,
    ) => this.command(request, path, signal),
  ) {}

  private async exclusive<T>(work: () => Promise<T>): Promise<T> {
    if (this.running)
      throw new HostError("busy", "Finish the current client setup first.");
    this.running = true;
    try {
      return await work();
    } finally {
      this.running = false;
    }
  }

  /** Only fixed registry operations can reach the bundled CLI. No child receives a Host credential. */
  async product(
    action:
      | "launcher"
      | "detect"
      | "template"
      | "inspect-cli"
      | "register-cli"
      | "remove-cli"
      | "replace-cli",
    product: string,
    endpoint: string,
    options: {
      identity?: string;
      executable?: string;
      version?: string;
      fingerprint?: string;
    },
    path?: string,
    signal?: AbortSignal,
  ) {
    const request = {
      action,
      agent_type: product,
      endpoint,
      agent_id: options.identity,
      executable: options.executable,
      version: options.version,
      fingerprint: options.fingerprint,
    };
    const reply = await this.invoke(request, path, signal);
    if (!reply.ok) throw new HostError("tool_error", "Agent operation failed.");
    return reply.value;
  }

  async perform(
    request: MCPSetupRequest,
    selection: {
      executable?: string;
      authorize: (write: boolean) => Promise<void>;
    },
    chooseProject: () => Promise<string | undefined>,
    confirm: (preview: Preview, inspect: boolean) => Promise<boolean>,
  ): Promise<MCPSetupResult> {
    const endpoint = request.endpoint;
    hostEndpoint(endpoint);
    return this.exclusive(async () => {
      const writing = request.action !== "inspect";
      await selection.authorize(writing);
      const project =
        request.scope === "project" ? await chooseProject() : undefined;
      if (request.scope === "project" && !project)
        return { state: "cancelled" };
      const target = {
        scope: request.scope,
        ...(project ? { project } : {}),
      };
      const base = {
        target,
        endpoint,
        agent_type: request.product,
        agent_id: request.identity,
        executable: selection.executable,
      };
      await selection.authorize(writing);
      const reply = await this.invoke({ action: "preview", ...base });
      if (!reply.ok) return result(reply);
      const response = object(reply.value),
        plan = object(response.plan);
      if (
        typeof plan.path !== "string" ||
        !isAbsolute(plan.path) ||
        plan.path.length > 32768 ||
        typeof plan.before !== "string" ||
        typeof plan.after !== "string" ||
        plan.before.length > 16384 ||
        plan.after.length > 16384 ||
        typeof plan.existing !== "boolean" ||
        typeof plan.fingerprint !== "string" ||
        !/^[a-f0-9]{64}$/.test(plan.fingerprint) ||
        typeof plan.legacy !== "boolean" ||
        typeof response.pending !== "boolean"
      )
        throw new HostError("incompatible", "Invalid configuration preview.");
      const preview: Preview = {
        path: plan.path,
        before: plan.before,
        after: plan.after,
        existing: plan.existing,
        fingerprint: plan.fingerprint,
        legacy: plan.legacy,
        pending: response.pending,
      };
      await selection.authorize(writing);
      if (request.action === "configure" && preview.pending)
        return { state: "failed", code: "recovery" };
      if (!(await confirm(preview, request.action === "inspect")))
        return { state: request.action === "inspect" ? "viewed" : "cancelled" };
      if (request.action === "inspect") return { state: "viewed" };
      await selection.authorize(true);
      return result(
        await this.invoke({
          action: request.action === "recover" ? "recover" : "apply",
          ...base,
          fingerprint: preview.fingerprint,
          replace: request.replace,
          file_fallback: true,
        }),
      );
    });
  }

  private command(
    request: unknown,
    path?: string,
    signal?: AbortSignal,
  ): Promise<Reply> {
    return new Promise((resolve, reject) => {
      const env = { ...process.env };
      // Configuration operations use public identity metadata only.
      for (const key of Object.keys(env))
        if (/^(CHANNELTERM_HTTP_AUTH_TOKEN$|CHANNELTERM_AGENT_)/i.test(key))
          delete env[key];
      if (path !== undefined) {
        for (const key of Object.keys(env))
          if (key.toUpperCase() === "PATH") delete env[key];
        env.PATH = path;
      }
      const child = spawn(this.executable, ["init", "--mcp-desktop"], {
        env,
        windowsHide: true,
        signal,
        stdio: ["pipe", "pipe", "ignore"],
      });
      let bytes = 0;
      const chunks: Buffer[] = [];
      let failed = false;
      const fail = () => {
        if (failed) return;
        failed = true;
        child.kill();
        reject(
          new HostError(
            "tool_error",
            "Client setup did not finish. Reopen setup to inspect recovery before trying another change.",
          ),
        );
      };
      const timer = setTimeout(fail, 55000);
      child.on("error", fail);
      child.stdin.on("error", fail);
      child.stdout.on("data", (chunk: Buffer) => {
        bytes += chunk.length;
        if (bytes > 65536) fail();
        else chunks.push(chunk);
      });
      child.on("close", (code) => {
        clearTimeout(timer);
        if (failed) return;
        if (code !== 0) {
          fail();
          return;
        }
        try {
          const value = object(
            JSON.parse(Buffer.concat(chunks).toString("utf8")),
          );
          if (
            typeof value.ok !== "boolean" ||
            (value.code !== undefined && typeof value.code !== "string")
          )
            throw new Error("invalid reply");
          resolve(value as Reply);
        } catch {
          fail();
        }
      });
      child.stdin.end(JSON.stringify(request));
    });
  }
}
