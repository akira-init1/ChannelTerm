import type {
  AgentMutation,
  AgentRow,
  AgentDifference,
} from "../shared/agents";
import { agentSearchPath, runAgent } from "./agent-cli";
import { persistentToken, tokenVariable } from "./agent-environment";
import {
  argumentsFor,
  connectionStatus,
  type ProbeSpec,
  type RegistrationSpec,
  type Variables,
} from "./agent-status";
import type { AgentGuideDefinition } from "./agent-guides";
import type { DesktopMCPSetup } from "./mcp-setup";
import { HostError } from "./host/errors";
import { isAbsolute } from "node:path";
type Operation =
  | "version"
  | "capability"
  | "status"
  | "register"
  | "registerBearer"
  | "remove"
  | "probe";
export interface AgentDefinition {
  id: string;
  name: string;
  executable: string;
  logo: string;
  capabilityIncludes?: string[];
  operations: ("register" | "remove")[];
  auth: ("none" | "bearer-env" | "bearer-header")[];
  commands: Partial<Record<Operation, string[]>> &
    Record<"version" | "capability", string[]>;
  status?: RegistrationSpec;
  probe?: ProbeSpec;
  repair?: { adapter: string; scopes: ("user" | "project")[] };
  replaceInPlace?: boolean;
  guide?: AgentGuideDefinition;
}
export interface AgentTarget {
  endpoint: string;
  identity?: string;
  active?: boolean;
  canIssue?: boolean;
  product?: string;
  manage?: import("./host/client").HostClient["manageAgent"];
  token?: string;
  valid: () => boolean;
}
export function variables(target: AgentTarget): Variables {
  return {
    name: target.identity
      ? "channelterm-" + target.identity.toLowerCase()
      : "channelterm-<agent-id>",
    url: target.endpoint,
    token_env: target.identity
      ? tokenVariable(target.endpoint + "\0" + target.identity)
      : "",
    token: target.token ?? "",
  };
}

function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new HostError("incompatible", "Invalid Agent helper response.");
  return value as Record<string, unknown>;
}

/** Owns desktop selections and consent. The bundled Go client performs product inspection and mutation. */
export class AgentManager {
  private readonly selections = new Map<string, string>();
  private changing = false;
  private running = 0;
  constructor(
    readonly definitions: AgentDefinition[],
    private readonly bridge: Pick<DesktopMCPSetup, "product">,
    private readonly environment = persistentToken,
    private readonly readPath = agentSearchPath,
  ) {}
  get busy() {
    return this.changing;
  }
  definition(id: string) {
    const agent = this.definitions.find((a) => a.id === id);
    if (!agent) throw new HostError("invalid_input", "Unknown agent.");
    return agent;
  }
  selectedPath(id: string) {
    return this.selections.get(id);
  }
  restorePath(agent: AgentDefinition) {
    if (this.busy) throw new HostError("busy", "Agent operation in progress.");
    this.selections.delete(agent.id);
  }
  async select(agent: AgentDefinition, path: string, valid = () => true) {
    if (this.busy || !isAbsolute(path))
      throw new HostError(
        "invalid_input",
        "Select a matching Agent executable.",
      );
    const detection = object(
      await this.bridge.product(
        "detect",
        agent.id,
        "http://127.0.0.1/mcp",
        { executable: path },
        await this.readPath(),
      ),
    );
    if (detection.installed !== true || this.busy || !valid())
      throw new HostError("invalid_input", "Invalid executable selection.");
    this.selections.set(agent.id, path);
  }
  async executablePath(agent: AgentDefinition) {
    const data = object(
      await this.bridge.product(
        "detect",
        agent.id,
        "http://127.0.0.1/mcp",
        { executable: this.selectedPath(agent.id) },
        await this.readPath(),
      ),
    );
    return typeof data.executable === "string" && isAbsolute(data.executable)
      ? data.executable
      : undefined;
  }
  async launcher(agent: AgentDefinition, endpoint: string, path: string) {
    const data = object(
      await this.bridge.product(
        "launcher",
        agent.id,
        endpoint,
        { executable: this.selectedPath(agent.id) },
        path,
      ),
    );
    if (
      typeof data.file !== "string" ||
      !isAbsolute(data.file) ||
      !Array.isArray(data.prefix) ||
      data.prefix.length > 1 ||
      !data.prefix.every((v: unknown) => typeof v === "string" && isAbsolute(v))
    )
      throw new HostError("incompatible", "Invalid Agent launcher.");
    return {
      file: data.file,
      prefix: data.prefix as string[],
      searchPath: path,
    };
  }
  async template(
    agent: AgentDefinition,
    target: AgentTarget,
    version?: string,
  ) {
    const value = await this.bridge.product(
      "template",
      agent.id,
      target.endpoint,
      { identity: target.identity, version },
    );
    if (typeof value !== "string" || value.length > 16384)
      throw new HostError("incompatible", "Invalid Agent template.");
    return value;
  }
  private async inspect(
    agent: AgentDefinition,
    target: AgentTarget,
    path: string,
    signal?: AbortSignal,
  ): Promise<AgentRow> {
    const exe = this.selectedPath(agent.id);
    const row: AgentRow = {
      id: agent.id,
      name: agent.name,
      executable: agent.executable,
      logo: agent.logo,
      manualSelection: !!exe,
      identityID: target.identity,
      hasGuide: !!agent.guide,
      repairScopes: agent.repair?.scopes,
      passiveCheck: !!agent.status || !!agent.repair,
      installed: false,
      registered: false,
      state: "absent",
      canRegister: false,
      canRemove: false,
    };
    try {
      const data = object(
        await this.bridge.product(
          "detect",
          agent.id,
          target.endpoint,
          { executable: exe },
          path,
          signal,
        ),
      );
      if (data.installed === false) return row;
      row.installed = true;
      if (
        typeof data.version !== "string" ||
        !data.version ||
        data.version.length > 100
      )
        return { ...row, state: "detectionFailed", failure: "version" };
      row.version = data.version;
      if (data.compatible !== true) return { ...row, state: "incompatible" };
      if (!agent.status) return { ...row, state: "manual" };
      if (!target.identity)
        return {
          ...row,
          state: "available",
          canRegister:
            !!target.canIssue && agent.operations.includes("register"),
        };
      const status = await this.status(agent, target, path, signal);
      const registered = status.state === "registered";
      const active = !!target.active;
      return {
        ...row,
        state: active ? status.state : "credential",
        registered,
        canRegister:
          active &&
          status.state === "available" &&
          agent.operations.includes("register"),
        canRemove: registered && active && agent.operations.includes("remove"),
        canCheck: registered && active && !!agent.probe,
      };
    } catch {
      signal?.throwIfAborted();
      return {
        ...row,
        state: "detectionFailed",
        failure: row.version ? "status" : "version",
      };
    }
  }
  private async status(
    agent: AgentDefinition,
    target: AgentTarget,
    path: string,
    signal?: AbortSignal,
  ) {
    const data = object(
      await this.bridge.product(
        "inspect-cli",
        agent.id,
        target.endpoint,
        { identity: target.identity, executable: this.selectedPath(agent.id) },
        path,
        signal,
      ),
    );
    const state = data.state;
    if (
      state !== "available" &&
      state !== "registered" &&
      state !== "conflict" &&
      state !== "unknown"
    )
      throw new HostError("incompatible", "Invalid Agent status.");
    const differences: AgentDifference[] = [];
    if (Array.isArray(data.differences))
      for (const value of data.differences) {
        const { field, current, target: expected } = object(value);
        if (
          typeof field !== "string" ||
          !Object.hasOwn(
            { ...agent.status?.match, ...agent.status?.bearerMatch },
            field,
          ) ||
          !(
            current === null ||
            current === "enabled" ||
            current === "disabled" ||
            current === "configured" ||
            ((field === "url" || field.endsWith(".url")) &&
              typeof current === "string" &&
              /^https?:\/\/(?:\[[0-9a-f:]+\]|[0-9.]+)(?::[0-9]+)?\/(?:mcp|…)?$/i.test(
                current,
              ))
          ) ||
          !(
            expected === null ||
            (typeof expected === "string" && expected.length <= 2048)
          )
        )
          throw new HostError(
            "incompatible",
            "Invalid registration difference.",
          );
        differences.push({ field, current, target: expected, changed: true });
      }
    return {
      state: state as "available" | "registered" | "conflict" | "unknown",
      differences,
      fingerprint:
        typeof data.fingerprint === "string" &&
        /^[a-f0-9]{64}$/.test(data.fingerprint)
          ? data.fingerprint
          : undefined,
    };
  }
  async detect(
    target: AgentTarget,
    signal?: AbortSignal,
    definitions = this.definitions,
    selectTarget = (_agent: AgentDefinition) => target,
  ) {
    if (this.running >= 4)
      throw new HostError("busy", "Agent detection is busy.");
    this.running++;
    try {
      const path = await this.readPath(signal);
      const jobs = definitions.values();
      const rows: AgentRow[] = [];
      const worker = async () => {
        for (const a of jobs) {
          signal?.throwIfAborted();
          rows.push(await this.inspect(a, selectTarget(a), path, signal));
        }
      };
      await Promise.all([worker(), worker()]);
      return rows.sort(
        (a, b) =>
          Number(b.installed) - Number(a.installed) ||
          a.name.localeCompare(b.name),
      );
    } finally {
      this.running--;
    }
  }
  async detectOne(agent: AgentDefinition, target: AgentTarget) {
    return this.inspect(agent, target, await this.readPath());
  }
  async inspectConfig(agent: AgentDefinition, target: AgentTarget) {
    if (!agent.status)
      throw new HostError(
        "invalid_input",
        "Configuration inspection unavailable.",
      );
    return (await this.status(agent, target, await this.readPath())).state;
  }
  async conflict(agent: AgentDefinition, target: AgentTarget) {
    if (!target.identity) return;
    const s = await this.status(agent, target, await this.readPath());
    if (s.state !== "conflict") return;
    return {
      ...s,
      requiresCredential: !target.active,
      fingerprint:
        target.active && agent.replaceInPlace ? s.fingerprint : undefined,
    };
  }
  async change(
    agent: AgentDefinition,
    action: AgentMutation,
    target: AgentTarget,
    confirm: (detail: {
      variable: string;
      header: boolean;
      persist: boolean;
      startsOtherServers?: boolean;
    }) => Promise<boolean>,
    reviewed?: string,
  ): Promise<AgentRow> {
    if (this.changing)
      throw new HostError("busy", "An Agent operation is active.");
    this.changing = true;
    const check = () => {
      if (!target.valid())
        throw new HostError("cancelled", "Host selection changed.");
    };
    try {
      check();
      if (!target.identity || !target.active || !target.manage)
        throw new HostError(
          "unauthorized",
          "Select an active managed Agent identity.",
        );
      const path = await this.readPath();
      const row = await this.inspect(agent, target, path);
      const vars = variables(target);
      const allowed =
        action === "replace"
          ? row.state === "conflict" && !!agent.replaceInPlace && !!reviewed
          : action === "register"
            ? row.canRegister
            : action === "remove"
              ? row.canRemove
              : row.canCheck;
      if (!allowed) return row;
      check();
      if (
        !(await confirm({
          variable: vars.token_env,
          persist: action === "register" && !!target.token,
          header: false,
          startsOtherServers:
            action === "check" && agent.probe?.startsOtherServers,
        }))
      )
        return row;
      check();
      const verified = await target.manage({ action: "list" });
      check();
      if (
        !verified.agents.some(
          (a) =>
            a.agent_type === agent.id &&
            a.agent_id === target.identity &&
            a.credential_status === "active",
        )
      )
        throw new HostError("unauthorized", "Active Agent identity required.");
      if (action === "check") {
        const probe = agent.probe,
          args = agent.commands.probe;
        if (!args || !probe) return row;
        try {
          const binary = await this.launcher(agent, target.endpoint, path);
          check();
          const output = await runAgent(
            binary,
            argumentsFor(args, vars),
            undefined,
            undefined,
            {
              credential: {
                name: vars.token_env,
                token: target.token || process.env[vars.token_env] || "",
              },
              exitCode: probe.exitCode,
            },
          );
          check();
          return { ...row, state: connectionStatus(output, probe, vars) };
        } catch {
          check();
          return { ...row, state: "connectionUnknown" };
        }
      }
      if (action === "register" && target.token) {
        if (!(await this.environment(vars.token_env, target.token, true)))
          return { ...row, state: "credential", failure: "credential" };
        check();
      }
      try {
        await this.bridge.product(
          action === "register"
            ? "register-cli"
            : action === "remove"
              ? "remove-cli"
              : "replace-cli",
          agent.id,
          target.endpoint,
          {
            executable: this.selectedPath(agent.id),
            identity: target.identity,
            fingerprint: reviewed,
          },
          path,
        );
      } catch {
        check();
        return {
          ...row,
          state: "failed",
          failure: action === "replace" ? "changed" : "command",
        };
      }
      check();
      return this.inspect(agent, target, path);
    } finally {
      this.changing = false;
    }
  }
}
