import { open, unlink } from "node:fs/promises";
import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { clipboard, dialog, shell, type BrowserWindow } from "electron";
import {
  agentConfig,
  isAgentHandoffRequest,
  type AgentHandoffReply,
} from "../shared/agent-handoff";
import {
  isAgentRequest,
  isIdentityRequest,
  type AgentIdentity,
  type AgentMutation,
  type AgentReply,
  type AgentRow,
  type AgentSnapshot,
} from "../shared/agents";
import { agentGuide, existingDirectory } from "./agent-guides";
import { AgentManager, variables, type AgentTarget } from "./agents";
import { HostError } from "./host/errors";

type Review = {
  id: string;
  agentId: string;
  action: AgentMutation;
  target: AgentTarget;
  fingerprint?: string;
  expires: number;
};

export class AgentDialogs {
  private scan?: Promise<AgentSnapshot>;
  private scanning?: AbortController;
  private scanTarget?: AgentTarget;
  private identities: AgentIdentity[] = [];
  private managementAvailable = false;
  private readonly selected = new Map<string, string>();
  private readonly results = new Map<string, AgentRow>();
  private displayPath?: { id: string; path: string; target: AgentTarget };
  private review?: Review;
  private handoff?: {
    id: string;
    identity: string;
    target: AgentTarget;
    token: string;
    expires: number;
  };
  private handoffTimer?: ReturnType<typeof setTimeout>;

  clearHandoff(identity?: string) {
    if (identity && this.handoff?.identity !== identity) return;
    clearTimeout(this.handoffTimer);
    this.handoff = undefined;
  }

  busy = false;
  constructor(
    private readonly manager: AgentManager,
    private readonly defaultLogo: string,
    private readonly window: BrowserWindow,
    private readonly target: () => AgentTarget,
    private readonly invalidateCredential: (
      endpoint: string,
      identity: string,
    ) => void,
  ) {}

  cancelScan() {
    this.scanTarget = undefined;
    this.scanning?.abort();
    this.scan = undefined;
    this.results.clear();
    this.displayPath = undefined;
    this.review = undefined;
    this.identities = [];
    this.selected.clear();
    this.managementAvailable = false;
    this.clearHandoff();
  }

  detect() {
    const target = this.target();
    if (this.scan && this.sameTarget(this.scanTarget, target)) return this.scan;
    this.scanning?.abort();
    this.scanTarget = target;
    const controller = new AbortController();
    this.scanning = controller;
    this.scan = (async () => {
      let identities: AgentIdentity[] = [];
      let available = false;
      if (target.manage) {
        try {
          identities = (await target.manage({ action: "list" })).agents;
          available = true;
        } catch {
          // Discovery is local and still works for read-only or older Hosts.
        }
      }
      controller.signal.throwIfAborted();
      this.ensureTarget(target);
      this.identities = identities;
      this.managementAvailable = available;
      return this.manager.detect(
        target,
        controller.signal,
        this.manager.definitions,
        (agent) => this.forProduct(target, agent.id),
      );
    })()
      .then((agents) => {
        controller.signal.throwIfAborted();
        this.ensureTarget(target);
        for (const row of agents) this.results.set(row.id, row);
        return {
          agents,
          defaultLogo: this.defaultLogo,
          endpoint: target.endpoint,
          authenticated: !!target.manage,
          identities: this.identities,
          canManage: this.managementAvailable,
        };
      })
      .finally(() => {
        if (this.scanning === controller) {
          this.scan = undefined;
          this.scanning = undefined;
          this.scanTarget = undefined;
        }
      });
    return this.scan;
  }

  private sameTarget(previous: AgentTarget | undefined, current: AgentTarget) {
    return (
      previous?.valid() &&
      current.valid() &&
      previous.endpoint === current.endpoint &&
      !!previous.manage === !!current.manage
    );
  }

  private forProduct(target: AgentTarget, product: string): AgentTarget {
    const matches = this.identities.filter((a) => a.agent_type === product);
    const chosen =
      matches.find((a) => a.agent_id === this.selected.get(product)) ??
      (matches.length === 1 ? matches[0] : undefined);
    return {
      ...target,
      product,
      identity: chosen?.agent_id,
      active: chosen?.credential_status === "active",
      canIssue: this.managementAvailable && !!target.manage && !matches.length,
    };
  }

  repairTarget(product: string, endpoint: string, identity?: string) {
    const target = this.forProduct(this.target(), product);
    if (
      endpoint !== target.endpoint ||
      identity !== target.identity ||
      !target.valid()
    )
      throw new HostError("cancelled", "Agent selection changed.");
    return {
      executable: this.manager.selectedPath(product),
      authorize: async (write: boolean) => {
        this.ensureTarget(target);
        if (this.forProduct(this.target(), product).identity !== identity)
          throw new HostError("cancelled", "Agent selection changed.");
        if (!write) return;
        if (!identity || !target.manage)
          throw new HostError(
            "unauthorized",
            "Select a managed Agent identity.",
          );
        const result = await target.manage({ action: "list" });
        this.ensureTarget(target);
        if (
          this.forProduct(this.target(), product).identity !== identity ||
          !result.agents.some(
            (a) =>
              a.agent_id === identity &&
              a.agent_type === product &&
              a.credential_status === "active",
          )
        )
          throw new HostError(
            "unauthorized",
            "Active Agent identity required.",
          );
      },
    };
  }

  private ensureTarget(target: AgentTarget) {
    if (!this.sameTarget(target, this.target()))
      throw new HostError("cancelled", "Host selection changed.");
  }

  private beginReview(
    agentId: string,
    action: AgentMutation,
    target: AgentTarget,
    fingerprint?: string,
  ) {
    const id = randomUUID();
    this.review = {
      id,
      agentId,
      action,
      target,
      fingerprint,
      expires: Date.now() + 120_000,
    };
    return id;
  }

  async change(input: unknown): Promise<AgentReply> {
    if (!isAgentRequest(input))
      throw new HostError("invalid_input", "Invalid agent request.");
    const target = this.forProduct(this.target(), input.id);
    if (input.endpoint !== target.endpoint || !target.valid())
      throw new HostError("cancelled", "Host selection changed.");
    const agent = this.manager.definition(input.id);
    if (this.busy) throw new HostError("busy", "Agent operation in progress.");
    this.busy = true;
    const refresh = async () => {
      const row = await this.manager.detectOne(agent, target);
      this.ensureTarget(target);
      this.results.set(row.id, row);
      return row;
    };
    try {
      switch (input.action) {
        case "inspectConfig": {
          const state = await this.manager.inspectConfig(agent, target);
          this.ensureTarget(target);
          return { kind: "inspection", state };
        }
        case "retry":
          return await refresh();
        case "choose": {
          const picked = await dialog.showOpenDialog(this.window, {
            properties: ["openFile"],
            title: agent.name + " · " + agent.executable,
          });
          if (picked.canceled || !picked.filePaths[0]) return null;
          this.ensureTarget(target);
          await this.manager.select(agent, picked.filePaths[0], target.valid);
          return await refresh();
        }
        case "restorePath":
          this.manager.restorePath(agent);
          return await refresh();
        case "viewPath": {
          const path = await this.manager.executablePath(agent);
          this.ensureTarget(target);
          this.displayPath = path ? { id: agent.id, path, target } : undefined;
          return { kind: "path", path };
        }
        case "copyPath":
        case "openPath": {
          const displayed = this.displayPath;
          if (
            !displayed ||
            displayed.id !== agent.id ||
            !this.sameTarget(displayed.target, target)
          )
            throw new HostError(
              "invalid_input",
              "Executable path preview expired.",
            );
          if (input.action === "copyPath") clipboard.writeText(displayed.path);
          else if (await shell.openPath(dirname(displayed.path)))
            throw new HostError(
              "invalid_input",
              "Cannot open executable directory.",
            );
          return null;
        }
        case "guide":
        case "copyGuide":
        case "openGuide":
        case "guideDocs": {
          if (!agent.guide)
            throw new HostError("invalid_input", "Agent guide unavailable.");
          const { display, docs } = await agentGuide(
            agent.guide,
            this.results.get(agent.id)?.version,
            () =>
              this.manager.template(
                agent,
                target,
                this.results.get(agent.id)?.version,
              ),
            variables(target).token_env || undefined,
          );
          this.ensureTarget(target);
          if (input.action === "guide") return display;
          if (input.action === "guideDocs") await shell.openExternal(docs);
          else if (input.action === "copyGuide" && display.config)
            clipboard.writeText(display.config);
          else if (input.action === "openGuide" && display.file) {
            const dir = await existingDirectory(display.file);
            this.ensureTarget(target);
            if (!dir || (await shell.openPath(dir)))
              throw new HostError(
                "invalid_input",
                "Cannot open configuration directory.",
              );
          } else
            throw new HostError(
              "invalid_input",
              "Agent guide data unavailable.",
            );
          return null;
        }
        case "conflict": {
          const result = await this.manager.conflict(agent, target);
          this.ensureTarget(target);
          if (!result)
            return {
              kind: "conflict",
              differences: [],
              requiresCredential: false,
            };
          return {
            kind: "conflict",
            differences: result.differences,
            requiresCredential: result.requiresCredential,
            review: result.fingerprint
              ? this.beginReview(
                  agent.id,
                  "replace",
                  target,
                  result.fingerprint,
                )
              : undefined,
          };
        }
        case "prepareRegister":
        case "prepareRemove":
        case "prepareCheck": {
          const action =
            input.action === "prepareRegister"
              ? "register"
              : input.action === "prepareRemove"
                ? "remove"
                : "check";
          const bearer = action === "register";
          return {
            kind: "confirm",
            action,
            review: this.beginReview(agent.id, action, target),
            variable:
              bearer && target.identity && agent.auth.includes("bearer-env")
                ? variables(target).token_env
                : undefined,
            header: bearer && !agent.auth.includes("bearer-env"),
            startsOtherServers:
              action === "check" && agent.probe?.startsOtherServers,
          };
        }
        case "register":
        case "remove":
        case "check":
        case "replace": {
          const review = this.review;
          if (
            !review ||
            review.id !== input.review ||
            review.action !== input.action ||
            review.agentId !== agent.id ||
            review.expires <= Date.now() ||
            review.target.identity !== target.identity ||
            !this.sameTarget(review.target, target)
          )
            throw new HostError("cancelled", "Agent review expired.");
          this.review = undefined;
          let scoped = target;
          let created: AgentIdentity | undefined;
          if (
            input.action === "register" &&
            !target.identity &&
            target.canIssue &&
            target.manage
          ) {
            const current = await target.manage({ action: "list" });
            this.ensureTarget(target);
            if (
              current.agents.some(
                (identity) => identity.agent_type === agent.id,
              )
            )
              throw new HostError(
                "cancelled",
                "Select an existing identity and refresh registration.",
              );
            const result = await target.manage({
              action: "add",
              agent_type: agent.id,
              display_name: agent.name,
            });
            created = result.identity;
            if (!created || !result.credential)
              throw new HostError("tool_error", "Agent issuance failed.");
            scoped = {
              ...target,
              identity: created.agent_id,
              active: true,
              token: result.credential,
            };
          }
          let row: AgentRow;
          try {
            this.ensureTarget(target);
            row = await this.manager.change(
              agent,
              input.action,
              scoped,
              async (detail) => {
                if (!this.sameTarget(review.target, this.target()))
                  return false;
                if (created && detail.persist) {
                  const answer = await dialog.showMessageBox(this.window, {
                    type: "question",
                    buttons: ["Save", "Cancel"],
                    defaultId: 1,
                    cancelId: 1,
                    message:
                      "Save the new Agent credential in the user environment?",
                    detail: detail.variable,
                  });
                  return answer.response === 0 && target.valid();
                }
                return true;
              },
              review.fingerprint,
            );
            if (created && row.state !== "registered")
              throw new HostError(
                "tool_error",
                "Registration was not verified.",
              );
          } catch (error) {
            if (created)
              await target.manage!({
                action: "remove",
                agent_id: created.agent_id,
              });
            throw error;
          }
          if (created) {
            this.identities.push(created);
            this.selected.set(agent.id, created.agent_id);
          }
          this.ensureTarget(target);
          this.results.set(row.id, row);
          return row;
        }
      }
    } finally {
      this.busy = false;
    }
  }

  async handOff(input: unknown): Promise<AgentHandoffReply> {
    if (!isAgentHandoffRequest(input))
      throw new HostError("invalid_input", "Invalid Agent handoff request.");
    const target = this.target();
    if (this.handoff && Date.now() >= this.handoff.expires) this.clearHandoff();
    if (this.busy && input.action !== "dismiss")
      throw new HostError("busy", "Agent operation in progress.");
    if ("endpoint" in input) {
      if (!target.valid() || input.endpoint !== target.endpoint)
        throw new HostError("cancelled", "Host selection changed.");
      if (input.action === "copyEndpoint") {
        clipboard.writeText(target.endpoint);
        return { kind: "complete", completed: true };
      }
      if (!target.manage)
        throw new HostError(
          "unauthorized",
          "Connect to the target Host first.",
        );
      if (this.handoff)
        throw new HostError(
          "busy",
          "An Agent credential is awaiting delivery.",
        );
      this.busy = true;
      try {
        const issued = await target.manage({
          action: "add",
          agent_type: "private",
          display_name: input.name.trim(),
        });
        this.ensureTarget(target);
        if (
          issued.identity?.agent_type !== "private" ||
          issued.identity.credential_status !== "active" ||
          !issued.credential
        )
          throw new HostError("tool_error", "Agent issuance failed.");
        const {
          agent_id,
          agent_type,
          display_name,
          credential_status,
          created_at,
        } = issued.identity;
        const identity = {
          agent_id,
          agent_type,
          display_name,
          credential_status,
          created_at,
        };
        const id = randomUUID();
        this.handoff = {
          id,
          identity: identity.agent_id,
          target,
          token: issued.credential,
          expires: Date.now() + 300_000,
        };
        this.handoffTimer = setTimeout(() => this.clearHandoff(), 300_000);
        this.identities = [...this.identities, identity];
        return { kind: "issued", identity, handoff: id };
      } finally {
        this.busy = false;
      }
    }
    const handoff = this.handoff;
    if (!handoff || handoff.id !== input.handoff)
      throw new HostError("cancelled", "Agent credential delivery expired.");
    if (input.action === "dismiss") {
      this.clearHandoff();
      return { kind: "complete", completed: true };
    }
    this.ensureTarget(handoff.target);
    switch (input.action) {
      case "copyToken":
        clipboard.writeText(handoff.token);
        break;
      case "copyConfig":
        clipboard.writeText(
          agentConfig(handoff.target.endpoint, input.format, handoff.token),
        );
        break;
      case "saveConfig": {
        this.busy = true;
        try {
          const choice = await dialog.showSaveDialog(this.window, {
            defaultPath: "channelterm-mcp." + input.format.toLowerCase(),
          });
          if (choice.canceled || !choice.filePath)
            return { kind: "complete", completed: false };
          if (this.handoff !== handoff || Date.now() >= handoff.expires)
            throw new HostError(
              "cancelled",
              "Agent credential delivery expired.",
            );
          this.ensureTarget(handoff.target);
          const file = await open(choice.filePath, "wx", 0o600);
          try {
            try {
              if (this.handoff !== handoff || Date.now() >= handoff.expires)
                throw new HostError(
                  "cancelled",
                  "Agent credential delivery expired.",
                );
              this.ensureTarget(handoff.target);
              await file.writeFile(
                agentConfig(
                  handoff.target.endpoint,
                  input.format,
                  handoff.token,
                ),
              );
              await file.sync();
              if (this.handoff !== handoff || Date.now() >= handoff.expires)
                throw new HostError(
                  "cancelled",
                  "Agent credential delivery expired.",
                );
              this.ensureTarget(handoff.target);
            } finally {
              await file.close();
            }
          } catch (error) {
            await unlink(choice.filePath);
            throw error;
          }
        } catch {
          throw new HostError(
            "tool_error",
            "Could not save Agent configuration.",
          );
        } finally {
          this.busy = false;
        }
        break;
      }
    }
    return { kind: "complete", completed: true };
  }

  async permissions(endpoint: unknown) {
    const target = this.target();
    if (!target.manage || endpoint !== target.endpoint || !target.valid())
      throw new HostError("cancelled", "Host selection changed.");
    const result = await target.manage({ action: "list_permissions" });
    this.ensureTarget(target);
    if (!result.permissions)
      throw new HostError(
        "incompatible",
        "Host did not return Agent permissions.",
      );
    return result.permissions;
  }

  async identity(input: unknown): Promise<string | null> {
    if (
      !input ||
      typeof input !== "object" ||
      !("endpoint" in input) ||
      !("request" in input) ||
      Object.keys(input).length !== 2 ||
      !isIdentityRequest(input.request)
    )
      throw new HostError("invalid_input", "Invalid Agent identity request.");
    const target = this.target();
    const q = input.request;
    if (q.action === "add" && q.agent_type === "private")
      throw new HostError("invalid_input", "Use third-party Agent handoff.");
    if (q.action === "add") this.manager.definition(q.agent_type);
    if (
      this.busy ||
      !target.manage ||
      !target.valid() ||
      target.endpoint !== input.endpoint
    )
      throw new HostError("cancelled", "Host selection changed.");
    this.busy = true;
    try {
      if (q.action === "select" || q.action === "template") {
        const identity = this.identities.find((a) => a.agent_id === q.agent_id);
        if (!identity)
          throw new HostError("invalid_input", "Unknown Agent identity.");
        if (q.action === "select") {
          this.selected.set(identity.agent_type, identity.agent_id);
          return null;
        }
        if (identity.agent_type === "private")
          return agentConfig(target.endpoint, "JSON");
        const product = this.manager.definitions.find(
          (a) => a.id === identity.agent_type,
        );
        if (!product) return agentConfig(target.endpoint, "JSON");
        return await this.manager.template(
          product,
          { ...target, identity: identity.agent_id },
          this.results.get(product.id)?.version,
        );
      }
      if (q.action === "add" || q.action === "rotate") {
        await target.manage({ action: "list" });
        this.ensureTarget(target);
        const choice = await dialog.showSaveDialog(this.window, {
          title: "Save one-time Agent credential to a new private file",
        });
        if (choice.canceled || !choice.filePath) return "";
        this.ensureTarget(target);
        const file = await open(choice.filePath, "wx", 0o600);
        let createdID: string | undefined;
        try {
          try {
            const issued = await target.manage(q);
            if (q.action === "rotate")
              this.invalidateCredential(target.endpoint, q.agent_id);
            if (q.action === "add") createdID = issued.identity?.agent_id;
            this.ensureTarget(target);
            if (!issued.credential)
              throw new HostError("tool_error", "Credential delivery failed.");
            await file.writeFile(issued.credential + "\n");
            await file.sync();
            this.ensureTarget(target);
          } finally {
            await file.close();
          }
        } catch (err) {
          try {
            await unlink(choice.filePath);
          } finally {
            if (createdID)
              await target.manage({ action: "remove", agent_id: createdID });
          }
          throw err;
        }
      } else {
        await target.manage(q);
        if (q.action === "remove" || q.action === "revoke")
          this.invalidateCredential(target.endpoint, q.agent_id);
      }
      this.ensureTarget(target);
      return null;
    } finally {
      this.busy = false;
    }
  }
}
