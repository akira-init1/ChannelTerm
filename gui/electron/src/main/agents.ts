import { createHash } from "node:crypto";
import type { AgentMutation, AgentRow } from "../shared/agents";
import {
  agentSearchPath,
  findAgent,
  runAgent,
  type AgentBinary,
} from "./agent-cli";
import { persistentToken, tokenVariable } from "./agent-environment";
import {
  argumentsFor,
  configRegistration,
  configurationDifferences,
  connectionStatus,
  registration,
  type ProbeSpec,
  type RegistrationSpec,
  type RegistrationEntry,
  type Variables,
} from "./agent-status";
import { HostError } from "./host/errors";
import type { AgentGuideDefinition } from "./agent-guides";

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
  replaceInPlace?: boolean;
  guide?: AgentGuideDefinition;
}
export interface AgentTarget {
  endpoint: string;
  identity?: string;
  active?: boolean;
  canIssue?: boolean;
  product?: string;
  registerCLI?: import("./mcp-setup").DesktopMCPSetup["registerAgent"];
  manage?: import("./host/client").HostClient["manageAgent"];
  token?: string;
  authentication?: "none" | "bearer";
  valid: () => boolean;
}
export function variables(target: AgentTarget): Variables {
  return {
    name: target.identity
      ? "channelterm-" + target.identity.toLowerCase()
      : "channelterm",
    url: target.endpoint,
    token_env:
      target.authentication === "none"
        ? ""
        : tokenVariable(
            target.identity
              ? target.endpoint + "\0" + target.identity
              : target.endpoint,
          ),
    token: target.token ?? "",
  };
}

function fingerprint(entry: RegistrationEntry) {
  return createHash("sha256").update(JSON.stringify(entry)).digest("hex");
}
export class AgentManager {
  private readonly selections = new Map<string, string>();
  private changing = false;
  private running = 0;
  constructor(
    readonly definitions: AgentDefinition[],
    private readonly lookup = findAgent,
    private readonly execute = runAgent,
    private readonly environment = persistentToken,
    private readonly readRegistration = configRegistration,
    private readonly readPath = agentSearchPath,
  ) {}
  get busy() {
    return this.changing;
  }
  definition(id: string) {
    const agent = this.definitions.find((item) => item.id === id);
    if (!agent) throw new HostError("invalid_input", "Unknown agent.");
    return agent;
  }
  async select(agent: AgentDefinition, path: string, valid = () => true) {
    if (
      this.busy ||
      !(await this.lookup(agent.executable, path, await this.readPath()))
    )
      throw new HostError(
        "invalid_input",
        "Choose the matching CLI executable.",
      );
    if (!valid()) throw new HostError("cancelled", "Host selection changed.");
    if (this.busy) throw new HostError("busy", "An agent operation is active.");
    this.selections.set(agent.id, path);
  }
  restorePath(agent: AgentDefinition) {
    if (this.busy) throw new HostError("busy", "An agent operation is active.");
    this.selections.delete(agent.id);
  }
  async executablePath(agent: AgentDefinition) {
    const selected = this.selections.get(agent.id);
    if (selected) return selected;
    const binary = await this.lookup(
      agent.executable,
      undefined,
      await this.readPath(),
    );
    return binary?.entry ?? binary?.file;
  }
  private async inspect(
    agent: AgentDefinition,
    target: AgentTarget,
    binary: AgentBinary | undefined,
    manualSelection: boolean,
    signal?: AbortSignal,
    inspectEntry?: (entry: RegistrationEntry) => void,
  ): Promise<AgentRow> {
    const row: AgentRow = {
      id: agent.id,
      identityID: target.identity,
      name: agent.name,
      executable: agent.executable,
      logo: agent.logo,
      installed: !!binary,
      manualSelection,
      hasGuide: !!agent.guide,
      registered: false,
      state: "absent",
      canRemove: false,
      canRegister: false,
    };
    if (!binary) return row;
    const vars = variables(target);
    try {
      row.state = "detectionFailed";
      row.failure = "version";
      const output = await this.execute(
        binary,
        argumentsFor(agent.commands.version, vars),
        signal,
      );
      const version = output
        .trim()
        .match(
          /^(?:[A-Za-z0-9_. -]+ )?v?(\d+\.\d+\.\d+(?:[-+][\w.-]+)?)(?: \([A-Za-z0-9_. -]+\))?$/,
        );
      if (!version?.[1] || version[1].length > 100) return row;
      row.version = version[1];
      row.failure = "capability";
      const help = await this.execute(
        binary,
        argumentsFor(agent.commands.capability, vars),
        signal,
        undefined,
        { help: true },
      );
      if (agent.capabilityIncludes?.some((arg) => !help.includes(arg)))
        return { ...row, state: "incompatible" };
      delete row.failure;
      if (!agent.status) return { ...row, state: "manual" };
      if (target.product && !target.identity) {
        return {
          ...row,
          state: "available",
          canRegister:
            !!target.canIssue && agent.operations.includes("register"),
        };
      }
      return this.status(agent, target, binary, row, signal, inspectEntry);
    } catch {
      return row;
    }
  }

  private async status(
    agent: AgentDefinition,
    target: AgentTarget,
    binary: AgentBinary,
    detected: AgentRow,
    signal?: AbortSignal,
    inspectEntry?: (entry: RegistrationEntry) => void,
  ): Promise<AgentRow> {
    const vars = variables(target);
    const row: AgentRow = {
      ...detected,
      state: "unknown",
      registered: false,
      canRegister: false,
      canRemove: false,
      canCheck: false,
    };
    try {
      if (!agent.status) return row;
      if (agent.status.config)
        row.state = await this.readRegistration(
          agent.status,
          vars,
          undefined,
          undefined,
          inspectEntry,
        );
      else if (agent.commands.status)
        row.state = registration(
          await this.execute(
            binary,
            argumentsFor(agent.commands.status, vars),
            signal,
          ),
          agent.status,
          vars,
          inspectEntry,
        );
      if (row.state === "unknown") row.failure = "status";
      row.registered = row.state === "registered";
      if (row.registered || row.state === "available") {
        row.canRemove = row.registered && agent.operations.includes("remove");
        const supportsBearer =
          agent.auth.includes("bearer-env") ||
          agent.auth.includes("bearer-header");
        const plain = target.authentication === "none";
        if (plain ? !agent.auth.includes("none") : !supportsBearer) {
          row.state = "incompatible";
          return row;
        }
        if (
          !plain &&
          ((!target.token && !target.active && !target.canIssue) ||
            (row.registered &&
              !!target.token &&
              agent.auth.includes("bearer-env") &&
              !(await this.environment(
                vars.token_env,
                target.token,
                false,
              ).catch(() => false))))
        )
          row.state = "credential";
        row.canRegister =
          (plain || !!target.token || !!target.canIssue || !!target.active) &&
          agent.operations.includes("register") &&
          (!row.registered || row.state === "credential");
        row.canCheck = row.state === "registered" && !!agent.probe;
      }
    } catch {
      // CLI output can contain credentials. Only the semantic state crosses IPC.
      row.failure = "status";
    }
    return row;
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
      const rows: AgentRow[] = [];
      const work = definitions.values();
      const worker = async () => {
        for (const agent of work) {
          signal?.throwIfAborted();
          const selected = this.selections.get(agent.id);
          rows.push(
            await this.inspect(
              agent,
              selectTarget(agent),
              await this.lookup(agent.executable, selected, path),
              !!selected,
              signal,
            ),
          );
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
    const [row] = await this.detect(target, undefined, [agent]);
    return row!;
  }
  async conflict(agent: AgentDefinition, target: AgentTarget) {
    if (!agent.status) return;
    const selected = this.selections.get(agent.id);
    const binary = await this.lookup(
      agent.executable,
      selected,
      await this.readPath(),
    );
    if (!binary) return;
    const vars = variables(target);
    let current: RegistrationEntry | undefined;
    // Opening the comparison only reads the configured registration.
    await this.status(
      agent,
      target,
      binary,
      {
        id: agent.id,
        name: agent.name,
        executable: agent.executable,
        logo: agent.logo,
        installed: true,
        manualSelection: !!selected,
        registered: false,
        state: "unknown",
        canRegister: false,
        canRemove: false,
      },
      undefined,
      (entry) => {
        current = entry;
      },
    );
    if (!current) return;
    const differences = configurationDifferences(current, agent.status, vars);
    if (!differences) return;
    const requiresCredential =
      target.authentication !== "none" && !target.token && !target.active;
    return {
      differences,
      requiresCredential,
      fingerprint:
        agent.replaceInPlace && (!requiresCredential || target.active)
          ? fingerprint(current)
          : undefined,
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
      throw new HostError("busy", "Another agent operation is active.");
    this.changing = true;
    const check = () => {
      if (!target.valid())
        throw new HostError("cancelled", "Host selection changed.");
    };
    try {
      const registering = action === "register" || action === "replace";
      let current: RegistrationEntry | undefined;
      const remember = (entry: RegistrationEntry) => {
        current = entry;
      };
      const selected = this.selections.get(agent.id);
      const binary = await this.lookup(
        agent.executable,
        selected,
        await this.readPath(),
      );
      let row = await this.inspect(
        agent,
        target,
        binary,
        !!selected,
        undefined,
        remember,
      );
      const replaceApproved = () =>
        !!agent.replaceInPlace &&
        !!current &&
        !!reviewed &&
        fingerprint(current) === reviewed;
      const allowed = () =>
        action === "register"
          ? row.canRegister
          : action === "replace"
            ? row.state === "conflict" && replaceApproved()
            : action === "remove"
              ? row.canRemove
              : row.canCheck;
      const skipped = () =>
        action === "replace" ? { ...row, failure: "changed" as const } : row;
      if (!binary || !allowed()) return skipped();
      const inspect = () => {
        current = undefined;
        return this.status(agent, target, binary, row, undefined, remember);
      };
      const vars = variables(target);
      const plain = target.authentication === "none";
      const header = !plain && !agent.auth.includes("bearer-env");
      const persist = registering && !plain && !header;
      check();
      if (
        !(await confirm({
          variable: vars.token_env,
          header: registering && header,
          persist,
          startsOtherServers:
            action === "check" && agent.probe?.startsOtherServers,
        }))
      )
        return row;
      check();
      row = await inspect();
      if (!allowed()) return skipped();
      if (action === "check") {
        const { probe, commands } = agent;
        if (!probe || !commands.probe) return row;
        check();
        try {
          const output = await this.execute(
            binary,
            argumentsFor(commands.probe, vars),
            undefined,
            undefined,
            {
              credential:
                plain || header
                  ? undefined
                  : {
                      name: vars.token_env,
                      token: vars.token || process.env[vars.token_env] || "",
                    },
              exitCode: probe.exitCode,
            },
          );
          check();
          row.state = connectionStatus(output, probe, vars);
        } catch {
          check();
          row.state = "connectionUnknown";
        }
        return row;
      }
      let failure: NonNullable<AgentRow["failure"]> = "credential";
      try {
        check();
        if (
          registering &&
          !plain &&
          !target.token &&
          !(target.active && !header)
        )
          return { ...row, state: "credential" };
        if (
          persist &&
          !!target.token &&
          !(await this.environment(vars.token_env, vars.token, false).catch(
            () => false,
          ))
        ) {
          check();
          if (!(await this.environment(vars.token_env, vars.token, true)))
            throw Error();
          row = await inspect();
        }
        check();
        if (!allowed()) return skipped();
        failure = "command";
        const args =
          agent.commands[
            action === "remove"
              ? "remove"
              : plain
                ? "register"
                : "registerBearer"
          ];
        if (!args) throw Error();
        if (action === "register" && target.registerCLI && target.identity) {
          await target.registerCLI(
            agent.id,
            target.identity,
            target.endpoint,
            binary.entry ?? binary.file,
          );
        } else await this.execute(binary, argumentsFor(args, vars));
        row = await inspect();
        if (
          (registering && row.state !== "registered") ||
          (action === "remove" &&
            !(
              row.state === "available" ||
              (row.state === "credential" && !row.registered)
            ))
        )
          row = { ...row, state: "failed", failure: "verification" };
      } catch {
        row = await inspect();
        row.state = "failed";
        row.failure = failure;
      }
      return row;
    } finally {
      this.changing = false;
    }
  }
}
