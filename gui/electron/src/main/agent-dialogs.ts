import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { clipboard, dialog, shell, type BrowserWindow } from "electron";
import {
  isAgentRequest,
  type AgentMutation,
  type AgentReply,
  type AgentRow,
  type AgentSnapshot,
} from "../shared/agents";
import type { AgentCredentialImages } from "./agent-credential-image";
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
  private readonly results = new Map<string, AgentRow>();
  private displayPath?: { id: string; path: string; target: AgentTarget };
  private review?: Review;
  busy = false;
  constructor(
    private readonly manager: AgentManager,
    private readonly defaultLogo: string,
    private readonly window: BrowserWindow,
    private readonly target: () => AgentTarget,
    private readonly images: AgentCredentialImages,
  ) {}

  cancelScan() {
    this.scanTarget = undefined;
    this.scanning?.abort();
    this.scan = undefined;
    this.results.clear();
    this.displayPath = undefined;
    this.review = undefined;
    this.images.hide(this.window.id);
  }

  detect() {
    const target = this.target();
    if (this.scan && this.sameTarget(this.scanTarget, target)) return this.scan;
    this.scanning?.abort();
    this.scanTarget = target;
    const controller = new AbortController();
    this.scanning = controller;
    this.scan = this.manager
      .detect(target, controller.signal)
      .then((agents) => {
        controller.signal.throwIfAborted();
        this.ensureTarget(target);
        for (const row of agents) this.results.set(row.id, row);
        return {
          agents,
          defaultLogo: this.defaultLogo,
          endpoint: target.endpoint,
          authenticated: !!target.token,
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
      previous.token === current.token
    );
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
    const target = this.target();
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
            variables(target),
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
          const bearer =
            action === "register" && target.authentication !== "none";
          return {
            kind: "confirm",
            action,
            review: this.beginReview(agent.id, action, target),
            variable:
              bearer && agent.auth.includes("bearer-env")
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
            !this.sameTarget(review.target, target)
          )
            throw new HostError("cancelled", "Agent review expired.");
          this.review = undefined;
          const row = await this.manager.change(
            agent,
            input.action,
            target,
            async () => this.sameTarget(review.target, this.target()) === true,
            review.fingerprint,
          );
          this.ensureTarget(target);
          this.results.set(row.id, row);
          return row;
        }
      }
    } finally {
      this.busy = false;
    }
  }

  credential(input: unknown) {
    if (
      !input ||
      typeof input !== "object" ||
      Object.keys(input).length !== 2 ||
      !("action" in input) ||
      !("endpoint" in input)
    )
      throw new HostError("invalid_input", "Invalid credential request.");
    const target = this.target();
    if (input.endpoint !== target.endpoint || !target.valid())
      throw new HostError("cancelled", "Host selection changed.");
    if (input.action === "hide") {
      this.images.hide(this.window.id);
      return null;
    }
    if (!target.token)
      throw new HostError("unauthorized", "Host credential unavailable.");
    if (input.action === "reveal")
      return this.images.reveal(
        this.window.id,
        target.token,
        () => this.sameTarget(target, this.target()) === true,
      );
    if (input.action === "copy") {
      clipboard.writeText(target.token);
      return null;
    }
    throw new HostError("invalid_input", "Invalid credential request.");
  }
}
