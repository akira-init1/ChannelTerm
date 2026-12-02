import {
  isAgentIdentity,
  isAgentPermission,
  type AgentPermission,
  type AgentIdentity,
  type AgentIdentityRequest,
} from "../../shared/agents";
import type { SavedPolicyTarget } from "../../shared/api";
import { debugBytes } from "./debug-send";
import { HostReleases } from "./release";
import {
  isUBootRequest,
  type UBootRequest,
  type UBootOutcome,
} from "../../shared/uboot";
import {
  ubootArguments,
  ubootOutcome,
  UBootEventFeed,
  ubootHTTPCall,
  type UBootHTTPCall,
} from "./uboot";
import {
  isDeviceSelection,
  type DeviceSelection,
  type DeviceDecision,
  type DiscoverySnapshot,
  type SerialPort,
} from "../../shared/devices";
import { discoverySnapshot, deviceDecision } from "./devices";
import type { DebugPayload } from "../../shared/debug-send";
import { ClientPresence } from "./presence";
import { idlePolicy } from "./idle";
import type { ControlSnapshot, ControlReply } from "../../shared/control";
import { controlSnapshot, controlRequest, controlOutcome } from "./control";
import { managedTransferSummaries } from "./provenance";
import type { TransferStatus } from "../../shared/transfers";
import { debugOverview } from "./debug";
import {
  isSavedChannelBinding,
  isSavedChannelTarget,
  type SavedChannelTarget,
  isRegistrationGeneration,
  type SavedChannelSummary,
} from "../../shared/saved-channels";
import { RemoteSize } from "./resize";
import { ActivityFeed } from "./activity";
import { diagnosticMetadata, downloadDiagnostic } from "./diagnostics";
import {
  isDiagnosticRequest,
  type DiagnosticRequest,
} from "../../shared/diagnostics";
import type { ActivitySnapshot } from "../../shared/activity";
import { SSHTrustExchange } from "./ssh-trust";
import {
  isSerialProfileChange,
  isSerialProfiles,
  type SerialProfiles,
} from "../../shared/serial-profiles";
import { TransferEvents } from "./transfer-events";
import { TerminalCodec } from "./terminal-codec";
import {
  defaultTerminalSettings,
  isTerminalSettings,
  type TerminalSettings,
} from "../../shared/terminal-settings";
import { randomUUID } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { displayVersion } from "./information";
import { capturedOutput, type OutputCapture } from "./capture";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import type {
  Attachment,
  HostInfo,
  Output,
  SessionSummary,
} from "../../shared/api";
import { HostError } from "./errors";
import { hostEndpoint, isManagementToken } from "./config";
import {
  isChannelGrantIntent,
  isChannelGrantView,
  type ChannelGrantView,
} from "../../shared/channel-grants";
import {
  isConnectionRequest,
  type OpenedConnection,
} from "../../shared/connections";
import {
  identifier,
  incompatible,
  input,
  integer,
  object,
  savedChannelSummaries,
  sessions,
  text,
} from "./validation";

type ActiveAttachment = Attachment & {
  reference: string;
  generation?: string;
  sizeControl?: RemoteSize;
  feed: ActivityFeed;
  settings: TerminalSettings;
  codec: TerminalCodec;
  cursor?: number;
  replayUntil?: number;
  controller: AbortController;
  reading: boolean;
  queuedBytes: number;
  writeVersion: number;
  writes: Promise<void>;
};

class ToolFailure extends Error {
  constructor(readonly code: string) {
    super("Host tool failed");
  }
}

/** An MCP client only: owns cursors/cancellation, never Session or lease authority. */
export class HostClient {
  private agentActivityRequest?: { id: string; controller: AbortController };
  private captures = new Map<string, AbortController>();
  private hostVersion?: string;
  private controls = new Map<string, ControlSnapshot & { reference: string }>();
  private listSequence = 0;
  private controlChangedAfterList = 0;
  private publishedList?: { sequence: number; entries: SessionSummary[] };
  private client?: Client;
  private presence?: ClientPresence;
  private lifetime: HostInfo["lifetime"] = "unknown";
  private idle?: HostInfo["idlePolicy"];
  private connection = new AbortController();
  private attachments = new Map<string, ActiveAttachment>();
  private changing = false;
  private profilesBusy = false;
  private devicesReading?: Promise<DiscoverySnapshot>;
  private deviceDecisionReading = false;
  private activityReading = false;
  private ubootRunning = false;
  private ubootHTTP?: UBootHTTPCall;
  private closing = new Set<string>();
  readonly sshTrust = new SSHTrustExchange();
  private sshTrustAvailable = false;
  private lastDetachedSession?: string;
  private sshAvailable = false;
  private independentSSH = false;
  private sshAdvanced = false;
  private resizeAvailable = false;
  private pendingSizes = new Map<string, RemoteSize>();
  private transferEvents = new Map<string, TransferEvents>();
  private eventReads = new Map<string, Promise<TransferEvents>>();

  private async events(
    sessionId: string,
    reference: string,
    fresh = false,
  ): Promise<TransferEvents> {
    identifier(reference);
    if (reference === sessionId) throw incompatible();
    const existing = this.eventReads.get(reference);
    if (existing) {
      if (!fresh) return existing;
      await existing;
      return this.events(sessionId, reference, true);
    }
    let events = this.transferEvents.get(reference);
    if (!events) {
      if (this.transferEvents.size >= 64)
        throw new HostError(
          "busy",
          "Too many observed Sessions. Reconnect to reset observation.",
        );
      events = new TransferEvents(sessionId);
      this.transferEvents.set(reference, events);
    }
    const state = events;
    const pending = (async () => {
      // Read after raw output: the Host publishes the lease boundary before protocol writes.
      for (let page = 0; page < 4; page++) {
        let result: Record<string, unknown>;
        try {
          result = await this.call(
            "terminal_session_events",
            {
              session_id: reference,
              cursor: state.cursor,
              max_events: 1024,
              timeout_ms: 1,
            },
            this.connection.signal,
          );
        } catch (error) {
          if (error instanceof ToolFailure && error.code === "timeout")
            return state;
          throw error;
        }
        state.apply(result);
        if ((result.events as unknown[]).length < 1024) return state;
      }
      throw new HostError(
        "busy",
        "Session events are changing too quickly; output is held for safety.",
      );
    })();
    this.eventReads.set(reference, pending);
    try {
      return await pending;
    } finally {
      if (this.eventReads.get(reference) === pending)
        this.eventReads.delete(reference);
    }
  }

  private async transferSession(sessionId: string): Promise<SessionSummary> {
    identifier(sessionId);
    const entry = (await this.list()).find(
      (row) => row.session_id === sessionId,
    );
    if (!entry)
      throw new HostError("closed", "Transfer Session no longer exists.");
    return entry;
  }

  async transfers(sessionId: string) {
    // The transfer panel polls rows from the Session list. Reuse that registration
    // when available so each progress poll does not re-list every Session.
    const reference =
      this.controls.get(sessionId)?.reference ??
      (await this.transferSession(sessionId)).session_ref;
    const jobs = (await this.events(sessionId, reference)).snapshots();
    return this.decorateTransfers(jobs);
  }

  async managedTransfers(): Promise<TransferStatus[]> {
    if (!this.presence?.managedTransfersAvailable) return [];
    const result = await this.call("file_transfer_list", {});
    return this.decorateTransfers(managedTransferSummaries(result.transfers));
  }

  private interruptingTransfer = false;
  async interruptSSHTransfer(id: unknown): Promise<void> {
    if (typeof id !== "string" || !/^FT-[A-Za-z0-9]{16,64}$/.test(id))
      throw incompatible();
    if (this.interruptingTransfer)
      throw new HostError("busy", "A transfer interruption is pending.");
    this.interruptingTransfer = true;
    try {
      const result = await this.call("file_transfer", {
        action: "interrupt",
        transfer_id: id,
      });
      const row = managedTransferSummaries([result.transfer])[0];
      if (row?.managedId !== id) throw incompatible();
    } catch (error) {
      if (error instanceof ToolFailure)
        throw new HostError(
          "tool_error",
          "Transfer interruption was not confirmed. Refresh the original task; no request was retried.",
        );
      throw error;
    } finally {
      this.interruptingTransfer = false;
    }
  }

  async decorateTransfers(jobs: TransferStatus[]): Promise<TransferStatus[]> {
    const decorate = await this.presence?.sources();
    return jobs.map((job) => ({
      ...job,
      initiator: decorate?.(job.initiator) ?? job.initiator,
      originalSource: decorate?.(job.originalSource) ?? job.originalSource,
    }));
  }

  async validateSerial(sessionId: string): Promise<void> {
    identifier(sessionId);
    const entry = (await this.list()).find(
      (entry) => entry.session_id === sessionId,
    );
    if (!entry || entry.state !== "open" || entry.transport !== "serial")
      throw new HostError("closed", "An open serial Session is required.");
    if (entry.lease)
      throw new HostError(
        "busy",
        "Session is busy. Wait for the current operation.",
      );
  }

  /** Authorize one local file companion. Paths and SSH credentials stay off HTTP. */
  async runLocalSSHFiles(
    session: SessionSummary,
    id: string,
    nonce: string,
    signal: AbortSignal,
  ): Promise<void> {
    if (
      !this.client ||
      !isManagementToken(this.token) ||
      !isRegistrationGeneration(session.registration_generation)
    )
      throw new HostError(
        "unauthorized",
        "A local operator and a current SSH Session are required.",
      );
    const response = await fetch(
      new URL("/gui/v1/ssh/local-files", this.endpoint),
      {
        method: "POST",
        redirect: "error",
        headers: {
          Authorization: `Bearer ${this.token}`,
          "Content-Type": "application/json",
        },
        signal: AbortSignal.any([this.connection.signal, signal]),
        body: JSON.stringify({
          id,
          nonce,
          session_id: session.session_id,
          registration_generation: session.registration_generation,
        }),
      },
    );
    if (response.status !== 204) {
      await response.body?.cancel();
      throw new HostError(
        "tool_error",
        "Host rejected the local file request.",
      );
    }
  }

  /** File selection is bound to a live Session; dedicated SSH copies need no lease. */
  async validateFileSession(sessionId: string): Promise<SessionSummary> {
    identifier(sessionId);
    const entry = (await this.list()).find(
      (entry) => entry.session_id === sessionId,
    );
    if (
      !entry ||
      entry.state !== "open" ||
      !["serial", "ssh"].includes(entry.transport)
    )
      throw new HostError(
        "closed",
        "An open serial or SSH Session is required.",
      );
    if (entry.transport === "serial" && entry.lease)
      throw new HostError(
        "busy",
        "Session is busy. Wait for the current operation.",
      );
    return entry;
  }

  async beginTransferCancel(
    sessionId: string,
    transferId: string,
  ): Promise<string> {
    identifier(transferId);
    const { session_ref: reference, control } =
      await this.transferSession(sessionId);
    const jobs = (await this.events(sessionId, reference)).snapshots();
    if (!jobs.some((job) => job.id === transferId && !job.released))
      throw new HostError("closed", "Transfer is no longer active.");
    const result = await this.call(
      "terminal_begin_file_transfer_cancel",
      { session_id: reference },
      undefined,
      control,
    );
    if (result.active !== true)
      throw new HostError("closed", "Transfer is no longer active.");
    const requestId = text(result.request_id);
    try {
      if (
        (await this.events(sessionId, reference, true)).activeTransferId !==
        transferId
      )
        throw new HostError("closed", "Transfer changed before confirmation.");
    } catch (error) {
      await this.resolveTransferCancel(
        reference,
        requestId,
        false,
        control,
      ).catch(() => {});
      throw error;
    }
    // The Host binds request_id to the exact lease, so late confirmation cannot cancel its replacement.
    return requestId;
  }

  async resolveTransferCancel(
    sessionId: string,
    requestId: string,
    confirm: boolean,
    control?: ControlSnapshot,
  ): Promise<void> {
    identifier(sessionId);
    identifier(requestId);
    await this.call(
      "terminal_resolve_file_transfer_cancel",
      {
        session_id: sessionId,
        request_id: requestId,
        cancel: confirm,
      },
      undefined,
      control,
    );
  }

  readonly releases: HostReleases;
  private readonly endpoint: URL;

  constructor(
    endpoint: string,
    private readonly token: string,
  ) {
    this.endpoint = hostEndpoint(endpoint);
    this.releases = new HostReleases(
      this.endpoint,
      token,
      () => this.connection.signal,
    );
  }

  async manageAgent(q: AgentIdentityRequest | { action: "list" }): Promise<{
    agents: AgentPermission[];
    identity?: AgentIdentity;
    credential?: string;
  }> {
    if (!this.client)
      throw new HostError("unauthorized", "Connect to the target Host first.");
    const response = await fetch(new URL("/gui/v1/agents", this.endpoint), {
      method: "POST",
      headers: {
        Authorization: `Bearer ${this.token}`,
        "Content-Type": "application/json",
      },
      redirect: "error",
      signal: AbortSignal.any([
        this.connection.signal,
        AbortSignal.timeout(5000),
      ]),
      body: JSON.stringify(q),
    });
    if (!response.ok) {
      await response.body?.cancel();
      throw new HostError(
        response.status === 401 || response.status === 403
          ? "unauthorized"
          : "tool_error",
        "Host rejected Agent management.",
      );
    }
    const value = object(await boundedHostJSON(response));
    if (q.action === "list") {
      const rows = value.agents;
      if (
        Object.keys(value).length !== 1 ||
        !Array.isArray(rows) ||
        rows.length > 128 ||
        !rows.every(isAgentPermission) ||
        new Set(rows.map((row) => row.agent_id)).size !== rows.length
      )
        throw incompatible();
      return { agents: rows };
    }
    if (value.agents !== undefined) throw incompatible();
    if (q.action === "add" && !isAgentIdentity(value.identity))
      throw incompatible();
    if (
      (q.action === "add" || q.action === "rotate") &&
      (typeof value.credential !== "string" ||
        !/^[0-9a-f]{64}$/.test(value.credential))
    )
      throw incompatible();
    return {
      agents: [],
      identity: isAgentIdentity(value.identity) ? value.identity : undefined,
      credential:
        q.action === "add" || q.action === "rotate"
          ? (value.credential as string)
          : undefined,
    };
  }

  /** Read the same management snapshot used by the CLI, without an attachment. */
  async agentActivity(
    request: AgentActivityRequest,
  ): Promise<AgentActivitySnapshot> {
    if (!this.client)
      throw new HostError("disconnected", "Connect to a Host first.");
    if (!isManagementToken(this.token))
      throw new HostError(
        "unauthorized",
        "Agent activity requires a management credential.",
      );
    this.agentActivityRequest?.controller.abort();
    const controller = new AbortController();
    const { requestId, ...query } = request;
    const active = { id: requestId, controller };
    this.agentActivityRequest = active;
    const url = new URL("/gui/v1/agent-activity", this.endpoint);
    for (const [key, value] of Object.entries(query))
      url.searchParams.set(key, value);
    const timeout = AbortSignal.timeout(5000);
    const signal = AbortSignal.any([
      controller.signal,
      this.connection.signal,
      timeout,
    ]);
    try {
      const response = await fetch(url, {
        headers: { Authorization: `Bearer ${this.token}` },
        redirect: "error",
        signal,
      });
      if (!response.ok) {
        await response.body?.cancel();
        if (response.status === 401 || response.status === 403)
          throw new HostError(
            "unauthorized",
            "Agent activity requires a management credential.",
          );
        if (response.status === 404)
          throw new HostError(
            "tool_error",
            "This Host does not provide Agent activity.",
          );
        throw new HostError(
          "tool_error",
          "Host Agent activity is unavailable.",
        );
      }
      const value = await boundedHostJSON(response);
      if (!isAgentActivitySnapshot(value)) throw incompatible();
      return value;
    } catch (error) {
      if (timeout.aborted)
        throw new HostError("tool_error", "Agent activity query timed out.");
      if (signal.aborted)
        throw new HostError("cancelled", "Agent activity query cancelled.");
      if (error instanceof SyntaxError) throw incompatible();
      throw error;
    } finally {
      if (this.agentActivityRequest === active)
        this.agentActivityRequest = undefined;
    }
  }

  /** Cancel only the matching query issued by this client's owning window. */
  cancelAgentActivity(id: string) {
    if (this.agentActivityRequest?.id === id)
      this.agentActivityRequest.controller.abort();
  }

  info(): HostInfo {
    return {
      management: isManagementToken(this.token),
      releaseAvailable: this.releases.available,
      endpoint: this.endpoint.href,
      hostVersion: this.hostVersion,
      remoteSize: this.resizeAvailable,
      managedTransfers: this.presence?.managedTransfersAvailable,
      savedChannels: this.presence?.savedChannelsAvailable,
      ubootAvailable: this.presence?.ubootAvailable,
      lifetime: this.lifetime,
      sshAvailable: this.sshAvailable,
      sshAdvanced: this.sshAdvanced,
      ...(this.idle ? { idlePolicy: this.idle } : {}),
    };
  }

  async refreshIdlePolicy(): Promise<void> {
    if (!this.presence?.idlePolicyAvailable) return;
    const signal = this.connection.signal;
    const result = await this.call("host_idle_status", {}, signal);
    signal.throwIfAborted();
    this.idle = idlePolicy(result.policy);
  }

  async setBackgroundMCP(enabled: boolean): Promise<HostInfo> {
    if (!this.client || !this.idle?.backgroundSwitch)
      throw new HostError(
        "invalid_input",
        "Background MCP requires a connected desktop Host.",
      );
    const response = await fetch(
      new URL("/gui/v1/background-mcp", this.endpoint),
      {
        method: enabled ? "PUT" : "DELETE",
        headers: { Authorization: `Bearer ${this.token}` },
        redirect: "error",
        signal: AbortSignal.any([
          this.connection.signal,
          AbortSignal.timeout(5000),
        ]),
      },
    );
    await response.body?.cancel();
    if (response.status !== 204)
      throw new HostError(
        response.status === 403 ? "unauthorized" : "tool_error",
        "The Host rejected the background MCP setting.",
      );
    await this.refreshIdlePolicy();
    return this.info();
  }

  async connect(): Promise<HostInfo> {
    if (this.client || this.changing)
      throw new HostError(
        "invalid_input",
        "Disconnect before connecting again.",
      );
    this.changing = true;
    this.connection = new AbortController();
    const signal = this.connection.signal;
    const client = new Client({
      name: "channelterm-electron",
      version: "0.1.0",
    });
    this.client = client;
    const terminalURL = new URL(this.endpoint.href);
    const operator = isManagementToken(this.token);
    if (operator) terminalURL.pathname = "/operator" + terminalURL.pathname;
    const transport = new StreamableHTTPClientTransport(terminalURL, {
      // Never follow redirects with a credential or accept a renderer-supplied URL.
      fetch: async (url, init) => {
        const requested = new URL(url.toString());
        if (requested.href !== terminalURL.href)
          throw new HostError(
            "unauthorized",
            "Host attempted to redirect the client.",
          );
        const bootCall = ubootHTTPCall(init?.body, this.ubootHTTP);
        const response = await fetch(url, {
          ...init,
          redirect: "error",
          headers: {
            ...Object.fromEntries(new Headers(init?.headers)),
            Authorization: `${operator ? "ChannelTerm-Operator" : "Bearer"} ${this.token}`,
          },
          signal: AbortSignal.any([
            signal,
            AbortSignal.timeout(bootCall?.timeoutMS ?? 10000),
            ...(bootCall ? [bootCall.signal] : []),
            ...(init?.signal ? [init.signal] : []),
          ]),
        });
        if (response.status === 401 || response.status === 403) {
          await response.body?.cancel();
          throw new HostError(
            "unauthorized",
            "Host rejected authentication. Check the Main process credential and endpoint.",
          );
        }
        this.lifetime =
          response.headers.get("X-ChannelTerm-Host-Lifetime") === "attachment"
            ? "attachment"
            : "persistent";
        return response;
      },
    });
    try {
      await client.connect(transport);
      if (signal.aborted)
        throw new HostError("cancelled", "Connection cancelled.");
      if (client.getServerVersion()?.name !== "channelterm")
        throw incompatible();
      await this.releases.probe();
      this.hostVersion = displayVersion(client.getServerVersion()?.version);
      this.presence = new ClientPresence(client, signal);
      await this.presence.start();
      await this.refreshIdlePolicy();
      await this.list();
      // Older/foreground Hosts may expose MCP only. Probe a fixed same-origin
      // route; never derive a URL or credential from Renderer input.
      try {
        const response = await this.sshRequest("GET");
        const capabilities = response.ok ? object(await response.json()) : {};
        this.sshTrustAvailable = capabilities.trust_confirmation === true;
        this.sshAvailable = capabilities.available === true;
        this.independentSSH = capabilities.independent_shell === true;
        this.sshAdvanced = this.sshAvailable && capabilities.advanced === true;
      } catch {
        this.sshTrustAvailable = false;
        this.sshAvailable = false;
        this.sshAdvanced = false;
      }
      if (signal.aborted)
        throw new HostError("cancelled", "Connection cancelled.");
      try {
        const response = await fetch(new URL("/gui/v1/resize", this.endpoint), {
          redirect: "error",
          headers: { Authorization: `Bearer ${this.token}` },
          signal: AbortSignal.any([signal, AbortSignal.timeout(2000)]),
        });
        this.resizeAvailable =
          response.ok && object(await response.json()).available === true;
        if (!response.ok) await response.body?.cancel();
      } catch {
        this.resizeAvailable = false;
      }
      if (signal.aborted)
        throw new HostError("cancelled", "Connection cancelled.");
      return this.info();
    } catch (error) {
      await this.disconnect();
      throw error;
    } finally {
      this.changing = false;
    }
  }

  private attachmentControl(
    active: Pick<ActiveAttachment, "sessionId" | "reference">,
  ): ControlSnapshot | undefined {
    const control = this.controls.get(active.sessionId);
    return control?.reference === active.reference ? control : undefined;
  }

  private resizeMetadata(
    sessionId: string,
    reference: string,
  ): Record<string, unknown> {
    const control = this.attachmentControl({ sessionId, reference });
    return {
      instance: this.presence?.metadata()?.["io.channelterm/instance"],
      control: control
        ? { version: control.version, operation_id: control.operation_id }
        : undefined,
    };
  }

  private async call(
    name: string,
    args: Record<string, unknown>,
    signal?: AbortSignal,
    capturedControl?: ControlSnapshot,
  ): Promise<Record<string, unknown>> {
    const client = this.client;
    if (!client || this.connection.signal.aborted)
      throw new HostError("disconnected", "Connect to a Host first.");
    const control =
      capturedControl ??
      (typeof args.session_id === "string"
        ? this.controls.get(args.session_id)
        : undefined);
    const result = await client.callTool(
      {
        name,
        arguments: args,
        _meta: {
          ...this.presence?.metadata(),
          ...(control
            ? {
                "io.channelterm/control": {
                  version: control.version,
                  operation_id: control.operation_id,
                },
              }
            : {}),
        },
      },
      undefined,
      {
        signal,
        timeout: 10000,
      },
    );
    if (result.isError) {
      const details = object(object(result.structuredContent).error);
      if (details.code === "permission_denied")
        throw new HostError(
          "unauthorized",
          "Host permission denied. Ask the local operator to grant this client access. Input was not retried.",
        );
      throw new ToolFailure(text(details.code));
    }
    return object(result.structuredContent);
  }

  async connectionPolicies(raw: unknown): Promise<SavedPolicyTarget[]> {
    let args: Record<string, unknown> = { action: "policies" };
    if (raw !== undefined) {
      const q = object(raw);
      if (
        Object.keys(q).length !== 3 ||
        typeof q.enabled !== "boolean" ||
        !["serial", "ssh"].includes(String(q.transport)) ||
        typeof q.endpoint !== "string" ||
        !q.endpoint ||
        q.endpoint.length > 1024 ||
        /[\x00-\x1f\x7f]/.test(q.endpoint)
      )
        throw incompatible();
      args = {
        action: q.enabled ? "protect_saved" : "unprotect_saved",
        transport: q.transport,
        endpoint: q.endpoint,
      };
    }
    const response = await this.call(
      "terminal_control",
      args,
      this.connection.signal,
    );
    if (
      !Array.isArray(response.connections) ||
      response.connections.length > 256
    )
      throw incompatible();
    return response.connections.map((row) => {
      const r = object(row);
      if (
        (r.transport !== "ssh" && r.transport !== "serial") ||
        typeof r.endpoint !== "string" ||
        r.endpoint.length > 1024
      )
        throw incompatible();
      return { transport: r.transport, endpoint: r.endpoint };
    });
  }
  private controlPending = false;
  async control(value: unknown): Promise<ControlReply> {
    const request = controlRequest(value);
    if (this.controlPending)
      throw new HostError("busy", "A control request is pending.");
    this.controlPending = true;
    const connection = this.connection;
    const mutating = request.action !== "result";
    if (mutating) this.controlChangedAfterList = this.listSequence;
    const observed = this.controls.get(request.session_id);
    // Disable queued input immediately; only a fresh Host snapshot can enable it.
    if (request.action === "takeover") {
      if (observed)
        this.controls.set(request.session_id, { ...observed, writable: false });
      for (const active of this.attachments.values())
        if (active.sessionId === request.session_id) active.writeVersion++;
    }
    try {
      const response = await this.call(
        "terminal_control",
        { ...request },
        connection.signal,
      );
      if (connection.signal.aborted || connection !== this.connection)
        throw new HostError(
          "cancelled",
          "Control observation ended; query the original result.",
        );
      if (
        request.action === "allow" ||
        request.action === "protect" ||
        request.action === "unprotect"
      ) {
        const control = controlSnapshot(response.control);
        if (control.session_id !== request.session_id) throw incompatible();
        if (
          observed &&
          this.controls.get(control.session_id)?.reference ===
            observed.reference
        )
          this.controls.set(control.session_id, {
            ...control,
            reference: observed.reference,
          });
        return { control };
      }
      const result = controlOutcome(response.result);
      if (
        result.session_id !== request.session_id ||
        result.version !== request.version ||
        result.operation_id !== request.operation_id
      )
        throw incompatible();
      return { result };
    } catch (error) {
      if (error instanceof ToolFailure) {
        const code = error.code;
        if (code === "control_stale")
          throw new HostError(
            "control_stale",
            "The captured operation changed. Nothing was retried.",
          );
        if (code === "control_busy" || code === "ai_paused")
          throw new HostError(
            "busy",
            "Control is unavailable; input was not retried.",
          );
        throw new HostError(
          "tool_error",
          "Control result is unavailable. Query the original operation after reconnecting.",
        );
      }
      throw error;
    } finally {
      if (mutating && connection === this.connection)
        this.controlChangedAfterList = this.listSequence;
      this.controlPending = false;
    }
  }

  private catalogRead?: {
    connection: AbortController;
    result: Promise<SavedChannelSummary[]>;
  };

  async connectSavedChannel(request: unknown): Promise<void> {
    const connection = this.connection;
    if (!this.client || connection.signal.aborted)
      throw new HostError("disconnected", "Connect to a Host first.");
    if (
      !isSavedChannelTarget(request) ||
      request.endpoint !== this.endpoint.href
    )
      throw new HostError(
        "invalid_input",
        "Select a Channel on the connected Host.",
      );
    const reply = object(
      await this.call(
        "channel_connect",
        { channel_id: request.channelID },
        connection.signal,
      ),
    );
    if (connection !== this.connection || connection.signal.aborted)
      throw new HostError("cancelled", "The selected Host changed.");
    if (
      reply.channel_id !== request.channelID ||
      typeof reply.reused !== "boolean"
    )
      throw incompatible();
  }

  async bindSavedChannel(request: unknown): Promise<void> {
    const signal = this.connection.signal;
    if (!this.client || signal.aborted)
      throw new HostError("disconnected", "Connect to a Host first.");
    if (!isManagementToken(this.token))
      throw new HostError(
        "unauthorized",
        "Channel binding requires a management credential.",
      );
    if (
      !isSavedChannelBinding(request) ||
      request.endpoint !== this.endpoint.href
    )
      throw new HostError(
        "invalid_input",
        "Select a registration on the connected Host.",
      );
    try {
      const response = await fetch(
        new URL("/gui/v1/channels/bind", this.endpoint),
        {
          method: "POST",
          redirect: "error",
          headers: {
            Authorization: `Bearer ${this.token}`,
            "Content-Type": "application/json",
          },
          body: JSON.stringify({
            channel_id: request.channelID,
            session_id: request.sessionID,
            registration_generation: request.generation,
          }),
          signal: AbortSignal.any([signal, AbortSignal.timeout(5000)]),
        },
      );
      if (response.status === 204) return;
      await response.body?.cancel();
      if (response.status === 401 || response.status === 403)
        throw new HostError("unauthorized", "Host rejected Channel binding.");
      if (response.status === 409)
        throw new HostError(
          "invalid_input",
          "Verify the Channel and current device again.",
          "device_changed",
        );
      if (response.status === 404)
        throw new HostError(
          "incompatible",
          "Host does not support Channel binding.",
        );
      throw new HostError("tool_error", "Host could not confirm the binding.");
    } catch (error) {
      if (error instanceof HostError) throw error;
      throw new HostError(
        signal.aborted ? "cancelled" : "tool_error",
        "Refresh the directory to check the binding.",
      );
    }
  }

  async savedChannels(): Promise<SavedChannelSummary[]> {
    const connection = this.connection;
    if (this.catalogRead?.connection === connection)
      return this.catalogRead.result;
    const result = this.call("channel_list", {}, connection.signal).then(
      (value) => {
        if (connection.signal.aborted || connection !== this.connection)
          throw new HostError(
            "cancelled",
            "Channel directory observation ended.",
          );
        return savedChannelSummaries(value);
      },
    );
    this.catalogRead = { connection, result };
    try {
      return await result;
    } finally {
      if (this.catalogRead?.result === result) this.catalogRead = undefined;
    }
  }

  async channelGrants(request: unknown): Promise<ChannelGrantView> {
    const connection = this.connection;
    if (!this.client || connection.signal.aborted)
      throw new HostError("disconnected", "Connect to the Host first.");
    if (!isManagementToken(this.token))
      throw new HostError(
        "unauthorized",
        "Human management access is required.",
      );
    if (
      !isChannelGrantIntent(request) ||
      request.endpoint !== this.endpoint.href
    )
      throw new HostError("invalid_input", "Invalid Channel grant request.");
    const { endpoint: _endpoint, ...intent } = request;
    const post = async (path: string, data: unknown) => {
      const response = await fetch(new URL(path, this.endpoint), {
        method: "POST",
        headers: {
          Authorization: `Bearer ${this.token}`,
          "Content-Type": "application/json",
        },
        redirect: "error",
        body: JSON.stringify(data),
        signal: AbortSignal.any([
          connection.signal,
          AbortSignal.timeout(10000),
        ]),
      });
      if (!response.ok) {
        await response.body?.cancel();
        throw new HostError(
          response.status === 403 || response.status === 401
            ? "unauthorized"
            : "tool_error",
          "The executing Host rejected the reviewed grant request.",
        );
      }
      return response;
    };
    let body: unknown = intent;
    if (intent.action === "login") {
      const { action: _action, ...login } = intent;
      const ack = await post("/gui/v1/channels/login-policy", login);
      if (ack.status !== 204) {
        await ack.body?.cancel();
        throw incompatible();
      }
      body = {
        action: "inspect",
        channel_id: intent.channel_id,
        agent_id: intent.agent_id,
        credential_generation: intent.credential_generation,
      };
    }
    const response = await post("/gui/v1/grants", body);
    const view = await boundedHostJSON(response);
    if (
      connection.signal.aborted ||
      !isChannelGrantView(view) ||
      view.channel.id !== intent.channel_id ||
      view.agent_id !== intent.agent_id ||
      (intent.action !== "inspect" &&
        view.credential_generation !== intent.credential_generation)
    )
      throw incompatible();
    return view;
  }

  private debugPending = false;
  async debugOverview() {
    if (this.debugPending)
      throw new HostError("busy", "Debug observation is in progress.");
    this.debugPending = true;
    const connection = this.connection;
    try {
      const result = await this.call("debug_overview", {}, connection.signal);
      if (connection.signal.aborted || connection !== this.connection)
        throw new HostError("cancelled", "Debug observation ended.");
      return debugOverview(result);
    } finally {
      this.debugPending = false;
    }
  }

  async list(): Promise<SessionSummary[]> {
    const client = this.client;
    const connection = this.connection;
    const sequence = ++this.listSequence;
    const entries = sessions(
      await this.call("terminal_list_sessions", {}, connection.signal),
      controlSnapshot,
    );
    const detached = entries.find(
      (entry) => entry.session_ref === this.lastDetachedSession,
    );
    if (detached && this.presence?.idlePolicyAvailable) {
      try {
        const observed = object(
          (await this.call("host_idle_status", {}, connection.signal)).policy,
        ).sessions;
        if (Array.isArray(observed)) {
          const row = observed.find(
            (value) =>
              value?.session_id === detached.session_id &&
              value.reference === detached.session_ref,
          );
          if (
            typeof row?.reason === "string" &&
            /^[a-z_]{1,32}$/.test(row.reason)
          )
            detached.retentionReason = row.reason;
        }
      } catch {
        /* Retention is optional; listing still reports the actual registration. */
      }
    }
    if (
      client !== this.client ||
      connection.signal.aborted ||
      connection !== this.connection
    )
      throw new HostError("cancelled", "Session observation ended.");
    // Inventory, terminal views and post-control refreshes share this client.
    // An older response must not overwrite a newer accepted observation or
    // return stale writable controls to its waiting renderer.
    if (
      this.publishedList &&
      sequence < this.publishedList.sequence &&
      this.publishedList.sequence > this.controlChangedAfterList
    )
      return this.publishedList.entries;
    if (sequence <= this.controlChangedAfterList)
      throw new HostError(
        "cancelled",
        "Control changed during the Session list.",
      );
    this.publishedList = { sequence, entries };
    this.controls.clear();
    for (const entry of entries)
      if (entry.control)
        this.controls.set(entry.session_id, {
          ...entry.control,
          reference: entry.session_ref,
        });
    for (const active of this.attachments.values()) {
      const control = this.attachmentControl(active);
      if (control && !control.writable) active.writeVersion++;
    }
    return entries;
  }

  private sshRequest(
    method: "GET" | "POST",
    body?: string,
    timeout = 20000,
    signal?: AbortSignal,
  ): Promise<Response> {
    return fetch(new URL("/gui/v1/ssh", this.endpoint), {
      method,
      body,
      redirect: "error",
      headers: {
        Authorization: `Bearer ${this.token}`,
        "Content-Type": "application/json",
      },
      signal: AbortSignal.any([
        this.connection.signal,
        AbortSignal.timeout(method === "GET" ? 2000 : timeout),
        ...(signal ? [signal] : []),
      ]),
    });
  }

  private async profilesRequest(request?: unknown): Promise<unknown> {
    if (!this.client || this.connection.signal.aborted)
      throw new HostError("disconnected", "Connect to a Host first.");
    if (this.profilesBusy)
      throw new HostError("busy", "A profile operation is in progress.");
    this.profilesBusy = true;
    try {
      const response = await fetch(
        new URL("/gui/v1/serial-profiles", this.endpoint),
        {
          method: request === undefined ? "GET" : "POST",
          body: request === undefined ? undefined : JSON.stringify(request),
          redirect: "error",
          headers: {
            Authorization: `Bearer ${this.token}`,
            "Content-Type": "application/json",
          },
          signal: AbortSignal.any([
            this.connection.signal,
            AbortSignal.timeout(8000),
          ]),
        },
      );
      if (!response.ok) await response.body?.cancel();
      if (response.status === 401 || response.status === 403)
        throw new HostError("unauthorized", "Host rejected profile access.");
      if (response.status === 404 && request === undefined)
        throw new HostError(
          "incompatible",
          "This Host does not provide serial profiles. Update the standalone Host.",
        );
      if (response.status === 409)
        throw new HostError(
          "busy",
          "Profile already exists. Enable replacement explicitly to overwrite it.",
          "profile_exists",
        );
      if (!response.ok)
        throw new HostError(
          "tool_error",
          "Profile operation failed. Refresh profiles and check Host configuration before retrying.",
        );
      return await boundedHostJSON(response);
    } catch (error) {
      if (error instanceof HostError) throw error;
      throw new HostError(
        this.connection.signal.aborted ? "cancelled" : "tool_error",
        "Profile result is uncertain. Refresh profiles before retrying; the request was not replayed.",
      );
    } finally {
      this.profilesBusy = false;
    }
  }

  async serialProfiles(): Promise<SerialProfiles> {
    const result = await this.profilesRequest();
    if (!isSerialProfiles(result)) throw incompatible();
    return result;
  }

  async changeSerialProfile(request: unknown): Promise<void> {
    if (!isSerialProfileChange(request))
      throw new HostError("invalid_input", "Invalid serial profile settings.");
    if (object(await this.profilesRequest(request)).saved !== true)
      throw incompatible();
  }

  async serialPorts(): Promise<SerialPort[]> {
    const result = await this.call("terminal_list_serial_ports", {});
    if (!Array.isArray(result.ports) || result.ports.length > 10000)
      throw incompatible();
    return result.ports.map((port) => {
      const entry = object(port);
      const name = text(entry.name);
      identifier(name);
      // Missing or unusable display metadata must not hide a valid endpoint.
      const product = entry.product;
      return {
        name,
        product:
          typeof product === "string" &&
          product.length <= 512 &&
          !/[\x00-\x1f\x7f]/.test(product)
            ? product.trim()
            : "",
      };
    });
  }

  /** Share one bounded read per window; the Registry owns scanning and identity. */
  devices(): Promise<DiscoverySnapshot> {
    if (this.devicesReading) return this.devicesReading;
    const connection = this.connection;
    const pending = this.call("terminal_list_devices", {}, connection.signal)
      .then((result) => {
        if (connection !== this.connection || connection.signal.aborted)
          throw new HostError(
            "cancelled",
            "Device discovery belongs to an expired Host connection.",
          );
        return discoverySnapshot(result);
      })
      .catch((error: unknown) => {
        if (error instanceof HostError) throw error;
        throw new HostError(
          "tool_error",
          "Device discovery is unavailable. Manual port entry remains available.",
          "discovery_unavailable",
        );
      })
      .finally(() => {
        if (this.devicesReading === pending) this.devicesReading = undefined;
      });
    this.devicesReading = pending;
    return pending;
  }

  /** Selection is a snapshot fence, not proof that hardware cannot change after the check. */
  private async verifyDeviceSelection(
    selected: DeviceSelection,
  ): Promise<void> {
    const connection = this.connection;
    // A snapshot already in flight may predate this explicit selection/open.
    if (this.devicesReading) await this.devicesReading;
    if (connection !== this.connection || connection.signal.aborted)
      throw new HostError(
        "cancelled",
        "Device selection belongs to an expired Host connection.",
      );
    const snapshot = await this.devices();
    if (snapshot.state !== "current")
      throw new HostError(
        "tool_error",
        "Device discovery is not current. Refresh before selecting a device.",
        "discovery_stale",
      );
    const devices = snapshot.devices;
    if (
      !devices.some(
        (device) =>
          device.id === selected.deviceId &&
          device.endpoint === selected.endpoint &&
          device.transport === "serial",
      )
    )
      throw new HostError(
        "invalid_input",
        "The selected device disappeared or changed endpoints. Select it again.",
        "device_changed",
      );
  }

  /** Return policy and Host occupancy without opening, probing or automatically connecting. */
  async deviceDecision(value: unknown): Promise<DeviceDecision> {
    if (!isDeviceSelection(value))
      throw new HostError("invalid_input", "Invalid device selection.");
    if (this.deviceDecisionReading)
      throw new HostError("busy", "A device decision is already pending.");
    this.deviceDecisionReading = true;
    const connection = this.connection;
    try {
      await this.verifyDeviceSelection(value);
      const result = await this.call(
        "terminal_get_connection_decision",
        {
          transport: "serial",
          endpoint: value.endpoint,
        },
        connection.signal,
      );
      if (connection !== this.connection || connection.signal.aborted)
        throw new HostError(
          "cancelled",
          "Device decision belongs to an expired Host connection.",
        );
      return deviceDecision(result, value);
    } catch (error) {
      if (error instanceof HostError) throw error;
      throw new HostError(
        "tool_error",
        "The device decision is unavailable; no connection was attempted.",
        "discovery_unavailable",
      );
    } finally {
      this.deviceDecisionReading = false;
    }
  }

  /** Create through the authoritative Host once. An uncertain result is never replayed. */
  async openConnection(request: unknown): Promise<OpenedConnection> {
    if (!isConnectionRequest(request))
      throw new HostError("invalid_input", "Invalid connection settings.");
    if (!this.client || this.connection.signal.aborted)
      throw new HostError("disconnected", "Connect to a Host first.");
    if (this.attachments.size + this.pendingSizes.size >= 32)
      throw new HostError(
        "busy",
        "Close a terminal tab before opening a connection.",
      );
    if (this.changing)
      throw new HostError(
        "busy",
        "A connection change is already in progress.",
      );
    if (request.kind === "ssh" && !this.sshAvailable)
      throw new HostError(
        "incompatible",
        "This Host does not provide SSH creation. Start an updated standalone Host.",
      );
    if (request.kind === "ssh" && !this.independentSSH)
      throw new HostError(
        "incompatible",
        "Update the Host to create an independent SSH terminal.",
      );
    if (request.kind === "ssh" && request.advanced && !this.sshAdvanced)
      throw new HostError(
        "incompatible",
        "This Host does not support advanced SSH settings. Update the Host or use default settings.",
      );
    this.changing = true;
    const setup = new AbortController();
    const signal = AbortSignal.any([this.connection.signal, setup.signal]);
    try {
      let result: Record<string, unknown>;
      if (request.kind === "serial") {
        if (request.discovery)
          await this.verifyDeviceSelection(request.discovery);
        result = await this.call(
          "terminal_open_serial",
          {
            port: request.port,
            baud: request.baud,
            data_bits: request.dataBits,
            parity: request.parity,
            stop_bits: request.stopBits,
            flow_control: request.flowControl,
            label: request.label,
            wake: request.wake ?? false,
          },
          signal,
        );
      } else {
        const trust = !!request.confirmHostKey && this.sshTrustAvailable;
        const response = await this.sshRequest(
          "POST",
          JSON.stringify({
            independent: true,
            confirm_host_key: trust || undefined,
            host: request.host,
            user: request.user,
            port: request.port,
            label: request.label,
            identity_files: request.identityFiles,
            known_hosts_file: request.knownHostsFile,
            password: request.password,
            key_passphrase: request.keyPassphrase,
            advanced: request.advanced && {
              timeout_seconds: request.advanced.timeoutSeconds,
              keepalive_seconds: request.advanced.keepAliveSeconds,
              keepalive_count: request.advanced.keepAliveCount,
              write_timeout_seconds: request.advanced.writeTimeoutSeconds,
              term: request.advanced.term,
              columns: request.advanced.columns,
              rows: request.advanced.rows,
            },
          }),
          (request.advanced?.timeoutSeconds ?? 10) * 1000 +
            10000 +
            (trust ? 120000 : 0),
          signal,
        );
        if (response.status === 401 || response.status === 403)
          throw new HostError("unauthorized", "Host rejected SSH creation.");
        const payload =
          trust && response.ok
            ? await this.sshTrust.read(
                response,
                signal,
                async (challenge, accept) => {
                  const decision = await fetch(
                    new URL("/gui/v1/ssh/confirm", this.endpoint),
                    {
                      method: "POST",
                      redirect: "error",
                      headers: {
                        Authorization: `Bearer ${this.token}`,
                        "Content-Type": "application/json",
                      },
                      body: JSON.stringify({ challenge_id: challenge, accept }),
                      signal: AbortSignal.any([
                        signal,
                        AbortSignal.timeout(5000),
                      ]),
                    },
                  );
                  await decision.body?.cancel();
                  if (!decision.ok)
                    throw new HostError(
                      "cancelled",
                      "SSH confirmation has expired.",
                    );
                },
              )
            : object(await response.json());
        if (!response.ok || payload.event === "error") {
          const code = payload.error;
          const message =
            code === "host_key_rejected"
              ? "Host key rejected. Verify and install the server key in the Host known_hosts file before connecting."
              : code === "authentication_failed"
                ? "SSH authentication failed. Check the selected identity, password or passphrase."
                : "SSH creation failed. Check Host settings and refresh Sessions before trying again.";
          throw new HostError(
            "tool_error",
            message,
            code === "host_key_rejected"
              ? "ssh_host_key"
              : code === "authentication_failed"
                ? "ssh_authentication"
                : undefined,
          );
        }
        result = payload;
      }
      if (signal.aborted)
        throw new HostError(
          "cancelled",
          "Connection request cancelled; refresh Sessions to check its result.",
        );
      identifier(result.session_id);
      if (typeof result.reused !== "boolean") throw incompatible();
      if (request.kind === "ssh" && this.resizeAvailable && !result.reused) {
        const reference = result.session_ref;
        const sessionId = result.session_id;
        identifier(reference);
        if (reference === sessionId) throw incompatible();
        if (
          result.resize_owner !== "" &&
          !RemoteSize.validOwner(result.resize_owner)
        )
          throw incompatible();
        const previous = this.pendingSizes.get(sessionId);
        this.pendingSizes.set(
          sessionId,
          new RemoteSize(
            this.endpoint,
            this.token,
            reference,
            result.resize_owner,
            this.connection.signal,
            () => this.resizeMetadata(sessionId, reference),
          ),
        );
        if (previous) await previous.dispose();
      }
      return { sessionId: result.session_id, reused: result.reused };
    } catch (error) {
      if (error instanceof HostError) throw error;
      if (
        request.kind === "serial" &&
        error instanceof ToolFailure &&
        (error.code === "serial_not_found" ||
          error.code === "serial_permission_denied" ||
          error.code === "serial_busy" ||
          error.code === "serial_busy_or_denied" ||
          error.code === "serial_open_failed")
      )
        throw new HostError(
          "tool_error",
          "The explicit serial open failed. Refresh discovery before retrying.",
          error.code,
        );
      throw new HostError(
        "tool_error",
        error instanceof ToolFailure
          ? "Host could not open this connection. Check settings and refresh Sessions before trying again."
          : "Connection result is uncertain. Refresh Sessions before trying again; the request was not replayed.",
        error instanceof ToolFailure
          ? "connection_failed"
          : "connection_uncertain",
      );
    } finally {
      setup.abort();
      this.changing = false;
    }
  }

  attach(
    sessionId: string,
    settings?: unknown,
    expectedGeneration?: string,
  ): Promise<Attachment>;
  attach(
    target: SavedChannelTarget,
    settings?: unknown,
  ): Promise<Attachment & { session: SessionSummary }>;
  async attach(
    target: string | SavedChannelTarget,
    settings: unknown = defaultTerminalSettings,
    expectedGeneration?: string,
  ): Promise<Attachment & { session?: SessionSummary }> {
    if (typeof target === "string") identifier(target);
    else if (
      !isSavedChannelTarget(target) ||
      target.endpoint !== this.endpoint.href ||
      expectedGeneration !== undefined
    )
      throw new HostError("invalid_input", "Invalid saved Channel selection.");
    if (!isTerminalSettings(settings))
      throw new HostError("invalid_input", "Invalid terminal settings.");
    if (this.attachments.size >= 32)
      throw new HostError(
        "busy",
        "Close a terminal tab before attaching another.",
      );
    const preferences = { ...settings };
    if (this.changing)
      throw new HostError(
        "invalid_input",
        "An attachment change is already in progress.",
      );
    this.changing = true;
    const connection = this.connection;
    const presence = this.presence;
    let attachedRef: string | undefined;
    let acquiredSize: RemoteSize | undefined;
    try {
      const rows = await this.list();
      let entry: SessionSummary | undefined;
      let selector: Record<string, string>;
      if (typeof target === "string") {
        entry = rows.find(
          (row) => row.session_id === target && row.state === "open",
        );
        if (
          !entry ||
          (expectedGeneration !== undefined &&
            entry.registration_generation !== expectedGeneration)
        )
          throw new HostError(
            "closed",
            "Session is no longer open. Refresh the Session list.",
          );
        identifier(entry.session_ref);
        if (entry.session_ref === entry.session_id) throw incompatible();
        selector = { session_id: entry.session_ref };
      } else {
        selector = { channel_id: target.channelID };
      }
      if (connection.signal.aborted || !this.client)
        throw new HostError("cancelled", "Attachment cancelled.");
      const receipt = await this.call(
        "terminal_session_attach",
        selector,
        connection.signal,
      );
      if (
        receipt.attached !== true ||
        typeof receipt.session_ref !== "string" ||
        receipt.session_id === receipt.session_ref
      )
        throw incompatible();
      identifier(receipt.session_ref);
      if (entry) {
        if (
          receipt.session_ref !== entry.session_ref ||
          receipt.session_id !== entry.session_id
        )
          throw incompatible();
      } else {
        if (!isRegistrationGeneration(receipt.registration_generation))
          throw incompatible();
        // A catalog row carries no live handle. Only the Host receipt can link it
        // to terminal metadata. Never join rows by nickname or endpoint address.
        attachedRef = receipt.session_ref;
        entry = rows.find(
          (row) =>
            row.state === "open" &&
            row.session_id === receipt.session_id &&
            row.session_ref === receipt.session_ref &&
            row.registration_generation === receipt.registration_generation,
        );
        if (!entry)
          throw new HostError(
            "closed",
            "Registration changed. Refresh the Channel directory.",
          );
      }
      attachedRef = entry.session_ref;
      if (connection.signal.aborted || !this.client)
        throw new HostError("cancelled", "Attachment cancelled.");
      const sessionId = entry.session_id;
      const active: ActiveAttachment = {
        settings: preferences,
        codec: new TerminalCodec(preferences.encoding),
        id: randomUUID(),
        sessionId,
        reference: entry.session_ref,
        generation: entry.registration_generation,
        feed: new ActivityFeed(sessionId),
        controller: new AbortController(),
        reading: false,
        queuedBytes: 0,
        writeVersion: 0,
        writes: Promise.resolve(),
      };
      if (entry.transport === "ssh" && this.resizeAvailable) {
        const pending = this.pendingSizes.get(sessionId);
        this.pendingSizes.delete(sessionId);
        if (pending?.reference === active.reference) {
          active.sizeControl = pending;
        } else {
          if (pending) await pending.dispose();
          active.sizeControl = new RemoteSize(
            this.endpoint,
            this.token,
            active.reference,
            "",
            connection.signal,
            () => this.resizeMetadata(sessionId, active.reference),
          );
        }
      }
      acquiredSize = active.sizeControl;
      await presence?.use(active.id, active.reference, "monitor");
      if (
        connection.signal.aborted ||
        this.connection !== connection ||
        !this.client
      ) {
        await presence?.unuse(active.id);
        throw new HostError("cancelled", "Attachment cancelled.");
      }
      this.attachments.set(active.id, active);
      return {
        id: active.id,
        ...(typeof target === "string" ? {} : { session: entry }),
        sessionId,
        remoteSize: !!active.sizeControl,
        ownsRemoteSize: active.sizeControl?.owned,
      };
    } catch (error) {
      await acquiredSize?.dispose();
      if (
        attachedRef &&
        !connection.signal.aborted &&
        this.connection === connection
      ) {
        await this.call(
          "terminal_session_detach",
          { session_id: attachedRef },
          connection.signal,
        ).catch(() => undefined);
      }
      throw error;
    } finally {
      this.changing = false;
    }
  }

  async resize(id: string, size: unknown): Promise<boolean> {
    const active = this.attachment(id);
    const value = object(size);
    if (
      Object.keys(value).length !== 2 ||
      !Number.isInteger(value.columns) ||
      !Number.isInteger(value.rows) ||
      typeof value.columns !== "number" ||
      typeof value.rows !== "number" ||
      value.columns < 1 ||
      value.columns > 1000 ||
      value.rows < 1 ||
      value.rows > 1000
    )
      throw new HostError("invalid_input", "Invalid terminal dimensions.");
    return active.sizeControl
      ? active.sizeControl.request("resize", value.columns, value.rows)
      : false;
  }

  async resizeControl(id: string, action: unknown): Promise<boolean> {
    const active = this.attachment(id);
    if (action !== "status" && action !== "take" && action !== "release")
      throw new HostError("invalid_input", "Invalid size action.");
    if (!active.sizeControl)
      throw new HostError(
        "incompatible",
        "Remote size control is unavailable.",
      );
    return active.sizeControl.request(action);
  }

  private attachment(id: string): ActiveAttachment {
    identifier(id);
    const active = this.attachments.get(id);
    if (!active || active.controller.signal.aborted) {
      throw new HostError("cancelled", "This attachment has ended.");
    }
    return active;
  }

  /** Bind local clipboard operations to this client's still-live attachment. */
  validateAttachment(id: string): void {
    this.attachment(id);
  }

  /** Main-only transfer description; the destination must attach through the Host again. */
  describeAttachment(id: string): {
    attachment: Attachment;
    generation: string;
    settings: TerminalSettings;
  } {
    const active = this.attachment(id);
    if (!isRegistrationGeneration(active.generation)) throw incompatible();
    return {
      attachment: { id: active.id, sessionId: active.sessionId },
      generation: active.generation,
      settings: { ...active.settings },
    };
  }

  /** Drain already accepted writes before handing a view to another window. No replay. */
  async settleWrites(id: string): Promise<void> {
    const active = this.attachment(id);
    await active.writes;
    this.attachment(id);
  }

  async detach(id?: string): Promise<void> {
    if (id === undefined) {
      await Promise.all(
        [...this.attachments.keys()].map((key) => this.detach(key)),
      );
      return;
    }
    identifier(id);
    const active = this.attachments.get(id);
    this.attachments.delete(id);
    if (!active) return;
    active.controller.abort();
    await active.sizeControl?.dispose();
    const presence = this.presence;
    // Record the departure while this monitor still protects the registration.
    try {
      await this.call(
        "terminal_session_detach",
        { session_id: active.reference },
        AbortSignal.timeout(1000),
      );
    } catch {
      /* Best effort when the Host or Session has already gone away. */
    }
    await presence?.unuse(active.id);
    if (this.presence === presence) this.lastDetachedSession = active.reference;
  }

  /** Resolve a tab in its owning window before requesting a Host release ticket. */
  async previewRelease(target: unknown) {
    if (target === null || typeof target === "string")
      return this.releases.preview(target);
    const selected = object(target);
    if (Object.keys(selected).length !== 1)
      throw new HostError("invalid_input", "Invalid release selection.");
    identifier(selected.attachmentId);
    const active = this.attachment(selected.attachmentId);
    return this.releases.preview(active.sessionId, active.reference);
  }

  /** Close exactly the attached shared Session once; never retry an uncertain close. */
  async closeSession(id: string): Promise<void> {
    const active = this.attachment(id);
    if (this.closing.has(active.reference))
      throw new HostError("busy", "Session closure is already pending.");
    this.closing.add(active.reference);
    // Discard this client's queued input; Host lifecycle remains authoritative for in-flight writes.
    for (const attached of this.attachments.values())
      if (attached.reference === active.reference) attached.writeVersion++;
    try {
      const entry = (await this.list()).find(
        (entry) =>
          entry.session_ref === active.reference &&
          entry.session_id === active.sessionId,
      );
      this.attachment(id);
      if (!entry || entry.state !== "open")
        throw new HostError(
          "closed",
          "Session is already closed. Refresh Sessions.",
        );
      const result = await this.call(
        "terminal_close",
        {
          session_id: active.reference,
        },
        active.controller.signal,
        entry.control,
      );
      if (
        result.closed !== true ||
        result.session_id !== active.sessionId ||
        result.session_ref !== active.reference
      )
        throw incompatible();
    } catch (error) {
      if (!(error instanceof ToolFailure)) throw error;
      if (error.code === "session_not_found" || error.code === "session_closed")
        throw new HostError(
          "closed",
          "Session is already closed. Refresh Sessions.",
        );
      if (error.code === "session_busy")
        throw new HostError(
          "busy",
          "Host refused closure while an operation is active.",
        );
      throw new HostError(
        "tool_error",
        "Host did not confirm closure. Refresh Sessions before trying again.",
      );
    } finally {
      this.closing.delete(active.reference);
    }
  }

  async activity(id: string): Promise<ActivitySnapshot> {
    const active = this.attachment(id);
    if (this.activityReading)
      throw new HostError("busy", "An activity read is already pending.");
    this.activityReading = true;
    try {
      const read = async (name: string, kind: "activity" | "events") => {
        try {
          return await this.call(
            name,
            active.feed.parameters(kind, active.reference),
            active.controller.signal,
          );
        } catch (error) {
          if (error instanceof ToolFailure && error.code === "timeout")
            return undefined;
          throw error;
        }
      };
      // Join both bounded reads before freeing the window's single observation slot.
      const results = await Promise.allSettled([
        read("terminal_read_activity", "activity"),
        read("terminal_session_events", "events"),
      ]);
      this.attachment(id);
      for (const result of results)
        if (result.status === "rejected") throw result.reason;
      const first = results[0],
        second = results[1];
      if (first?.status !== "fulfilled" || second?.status !== "fulfilled")
        throw incompatible();
      const snapshot = active.feed.apply(first.value, second.value);
      const decorate = await this.presence?.sources();
      this.attachment(id);
      return {
        ...snapshot,
        rows: snapshot.rows.map((row) => ({
          ...row,
          source: decorate?.(row.source) ?? row.source,
        })),
      };
    } catch (error) {
      if (error instanceof HostError) throw error;
      throw new HostError(
        "tool_error",
        "Session activity is unavailable. Check the Host and Session state.",
      );
    } finally {
      this.activityReading = false;
    }
  }

  async downloadDiagnostic(
    request: DiagnosticRequest,
    signal: AbortSignal,
    write: (data: Buffer) => Promise<void>,
  ) {
    if (!isDiagnosticRequest(request))
      throw new HostError("invalid_input", "Invalid diagnostic request.");
    const active =
      request.kind === "snapshot"
        ? this.attachment(request.attachmentId)
        : undefined;
    const connection = this.connection;
    const abort = AbortSignal.any([
      signal,
      connection.signal,
      ...(active ? [active.controller.signal] : []),
    ]);
    const validate = () => {
      if (abort.aborted || connection !== this.connection)
        throw new HostError("cancelled", "Diagnostic save cancelled.");
      if (active) this.attachment(active.id);
    };
    try {
      validate();
      const exported =
        request.kind === "snapshot"
          ? await this.call(
              "terminal_export_diagnostics",
              {
                session_id: active!.reference,
                include_raw: request.includeRaw,
              },
              abort,
              this.attachmentControl(active!),
            )
          : undefined;
      validate();
      const expected = exported
        ? diagnosticMetadata(exported, exported.diagnostic_id)
        : undefined;
      const id =
        request.kind === "existing" ? request.diagnosticId : expected!.id;
      const result = await downloadDiagnostic(
        id,
        async (offset) => {
          validate();
          const chunk = await this.call(
            "terminal_read_diagnostic",
            { diagnostic_id: id, offset, max_bytes: 65536 },
            abort,
          );
          validate();
          return chunk;
        },
        write,
        abort,
        expected,
      );
      validate();
      return result;
    } catch (error) {
      validate();
      if (error instanceof HostError) throw error;
      throw new HostError(
        "tool_error",
        "Diagnostic archive is unavailable or the Host request failed. It may have expired or been evicted; create a new snapshot.",
        "diagnostic_unavailable",
      );
    }
  }

  /** Start at the current output tail, registering real background use without PTY size authority. */
  async captureOutput(id: string, signal: AbortSignal): Promise<OutputCapture> {
    const { sessionId, reference } = this.attachment(id);
    if (this.captures.size >= 4)
      throw new HostError("busy", "Stop a recording before starting another.");
    const key = randomUUID();
    const controller = new AbortController();
    const connection = this.connection;
    const presence = this.presence;
    const combined = AbortSignal.any([
      signal,
      controller.signal,
      connection.signal,
    ]);
    this.captures.set(key, controller);
    let attached = false,
      closed = false,
      reading = false;
    const close = async () => {
      if (closed) return;
      closed = true;
      controller.abort();
      this.captures.delete(key);
      await presence?.unuse(key);
      if (
        attached &&
        this.connection === connection &&
        !connection.signal.aborted
      ) {
        await this.call(
          "terminal_session_detach",
          { session_id: reference },
          AbortSignal.timeout(500),
        ).catch(() => {});
      }
    };
    try {
      await presence?.use(key, reference, "monitor");
      combined.throwIfAborted();
      const result = await this.call(
        "terminal_session_attach",
        { session_id: reference },
        combined,
      );
      if (result.attached !== true) throw incompatible();
      attached = true;
      // Capture is explicitly forward-only. This one-byte snapshot establishes the tail;
      // it is discarded, never described as recording pre-existing history.
      const tail = capturedOutput(
        await this.call(
          "terminal_read",
          { session_id: reference, encoding: "base64", max_bytes: 1 },
          combined,
        ),
      );
      combined.throwIfAborted();
      let cursor = tail.next;
      return {
        sessionId,
        start: cursor,
        close,
        read: async () => {
          if (reading)
            throw new HostError("busy", "A recording read is already pending.");
          combined.throwIfAborted();
          if (connection !== this.connection)
            throw new HostError("cancelled", "Recording connection changed.");
          reading = true;
          try {
            const result = await this.call(
              "terminal_read",
              {
                session_id: reference,
                encoding: "base64",
                max_bytes: 65536,
                cursor,
                timeout_ms: 1000,
              },
              combined,
            );
            combined.throwIfAborted();
            const output = capturedOutput(result, cursor);
            cursor = output.next;
            return output;
          } catch (error) {
            if (error instanceof ToolFailure && error.code === "timeout")
              return undefined;
            throw error;
          } finally {
            reading = false;
          }
        },
      };
    } catch (error) {
      await close();
      throw error;
    }
  }

  async read(id: string): Promise<Output> {
    const active = this.attachment(id);
    if (active.reading)
      throw new HostError(
        "invalid_input",
        "Only one output read may be outstanding.",
      );
    active.reading = true;
    try {
      const result = await this.call(
        "terminal_read",
        {
          session_id: active.reference,
          encoding: "base64",
          max_bytes: 65536,
          ...(active.cursor === undefined
            ? {}
            : { cursor: active.cursor, timeout_ms: 1000 }),
        },
        active.controller.signal,
      );
      this.attachment(id);
      const chunk = capturedOutput(result, active.cursor);
      const initialRead = active.cursor === undefined;
      const filtered = (
        await this.events(active.sessionId, active.reference, true)
      ).filter(
        chunk.data,
        chunk.next,
        initialRead || chunk.dropped || active.replayUntil !== undefined,
      );
      this.attachment(id);
      const replay =
        initialRead ||
        active.replayUntil !== undefined ||
        chunk.dropped ||
        filtered.dropped;
      if (initialRead || chunk.dropped) active.replayUntil = chunk.next;
      active.cursor = filtered.retryFrom ?? chunk.next;
      if (
        active.replayUntil !== undefined &&
        active.cursor >= active.replayUntil
      )
        active.replayUntil = undefined;
      if (filtered.retryFrom === chunk.start && chunk.data.length > 0) {
        // The retained Session buffer owns these bytes. Pace cursor rereads
        // while waiting for the matching event without queuing data in Main.
        await delay(50, undefined, { signal: active.controller.signal });
      }
      const dropped = chunk.dropped || filtered.dropped;
      if (dropped) active.codec.reset();
      return {
        data: filtered.data,
        replay,
        dropped,
        ...(active.settings.view === "text" &&
        active.settings.encoding !== "utf-8"
          ? { text: active.codec.decode(filtered.data) }
          : {}),
      };
    } catch (error) {
      if (error instanceof ToolFailure && error.code === "timeout")
        return { data: [], dropped: false };
      throw await this.classify(error, active);
    } finally {
      active.reading = false;
    }
  }

  /** Fence queued input before local endpoint persistence; accepted writes are never replayed. */
  discardQueuedInput(): void {
    for (const active of this.attachments.values()) active.writeVersion++;
  }

  /** Capture exact input and original attachment/control before native confirmation. */
  prepareUBoot(id: string, request: UBootRequest) {
    if (!isUBootRequest(request))
      throw new HostError(
        "invalid_input",
        "Provide verified board settings for one U-Boot attempt.",
      );
    if (!this.presence?.ubootAvailable)
      throw new HostError(
        "incompatible",
        "Update the Host for cancellable U-Boot operations.",
      );
    const active = this.attachment(id),
      control = this.attachmentControl(active);
    const version = active.writeVersion;
    const captured = { ...request, bootStarted: [...request.bootStarted] };
    let consumed = false;
    return {
      sessionId: active.sessionId,
      request: captured,
      run: async (
        signal: AbortSignal,
        ready: (operationId: string | undefined) => void,
      ): Promise<UBootOutcome> => {
        if (consumed)
          throw new HostError("cancelled", "U-Boot attempt already submitted.");
        consumed = true;
        if (this.ubootRunning)
          throw new HostError("busy", "A U-Boot attempt is already pending.");
        const validate = () => {
          if (
            this.attachment(id) !== active ||
            active.writeVersion !== version ||
            this.attachmentControl(active)?.version !== control?.version
          )
            throw new HostError(
              "cancelled",
              "U-Boot target or control changed; attempt discarded.",
            );
          signal.throwIfAborted();
        };
        validate();
        const client = this.client,
          presence = this.presence;
        if (!client || !presence)
          throw new HostError("disconnected", "Connect to a Host first.");
        this.ubootRunning = true;
        // One bounded observer and one managed call; no competing raw-output consumer.
        const observeController = new AbortController();
        const callController = new AbortController();
        const combined = AbortSignal.any([
          signal,
          this.connection.signal,
          active.controller.signal,
          callController.signal,
        ]);
        const observeSignal = AbortSignal.any([
          combined,
          observeController.signal,
        ]);
        let observing: Promise<void> | undefined;
        let observationError: unknown;
        let operation:
          Awaited<ReturnType<ClientPresence["operation"]>> | undefined;
        let observedId: string | undefined;
        try {
          const sessions = await this.list();
          validate();
          const session = sessions.find(
            (row) =>
              row.session_ref === active.reference &&
              row.session_id === active.sessionId,
          );
          if (
            !session ||
            session.transport !== "serial" ||
            session.state !== "open"
          )
            throw new HostError(
              "invalid_input",
              "U-Boot requires an open serial Session.",
            );
          if (
            session.lease ||
            session.control?.writable === false ||
            active.queuedBytes
          )
            throw new HostError(
              "busy",
              "Finish current input or managed work before U-Boot.",
            );
          operation = await presence.operation(active.reference, false);
          validate();
          const source = operation.source;
          if (!source?.instanceId || !source.operationId)
            throw new HostError(
              "incompatible",
              "U-Boot readiness requires registered operation provenance.",
            );
          const meta = {
            ...presence.metadata(source.operationId),
            ...(control
              ? {
                  "io.channelterm/control": {
                    version: control.version,
                    operation_id: control.operation_id,
                  },
                }
              : {}),
          };
          const tail = await this.call(
            "terminal_session_events",
            { session_id: active.reference, max_events: 1 },
            combined,
          );
          if (
            !Array.isArray(tail.events) ||
            tail.events.length > 1 ||
            typeof tail.dropped !== "boolean"
          )
            throw incompatible();
          const feed = new UBootEventFeed(
            active.sessionId,
            source.instanceId,
            source.operationId,
            integer(tail.next),
          );
          validate();
          observing = (async () => {
            while (!observeSignal.aborted) {
              try {
                const page = await this.call(
                  "terminal_session_events",
                  feed.parameters(active.reference),
                  observeSignal,
                );
                if (observeSignal.aborted) return;
                const state = feed.apply(page);
                observedId = state.operationId;
                ready(state.ready ? state.operationId : undefined);
                if (state.finished) return;
              } catch (error) {
                if (observeSignal.aborted) return;
                if (error instanceof ToolFailure && error.code === "timeout")
                  continue;
                throw error;
              }
            }
          })().catch((error) => {
            observationError = error;
            callController.abort();
          });
          this.ubootHTTP = {
            useId: source.operationId,
            signal: combined,
            timeoutMS: captured.timeoutMS + 5000,
          };
          const response = await client.callTool(
            {
              name: "terminal_enter_uboot",
              arguments: ubootArguments(active.reference, captured),
              _meta: meta,
            },
            undefined,
            { signal: combined, timeout: captured.timeoutMS + 5000 },
          );
          if (observationError) throw observationError;
          const data = object(response.structuredContent),
            failed = response.isError === true;
          const raw = failed
            ? data.result === undefined
              ? {}
              : object(data.result)
            : data;
          // Admission failures have no operation evidence; never manufacture an outcome.
          if (failed && !raw.operation_id) {
            const code = text(object(data.error).code);
            throw new HostError(
              code === "permission_denied"
                ? "unauthorized"
                : code === "session_busy" || code === "control_busy"
                  ? "busy"
                  : "tool_error",
              "Host rejected the U-Boot attempt; no automatic retry.",
            );
          }
          const result = ubootOutcome(raw, active.sessionId, failed);
          if (observedId && result.operationId !== observedId)
            throw incompatible();
          return result;
        } catch (error) {
          if (observationError instanceof HostError) throw observationError;
          if (error instanceof HostError) throw error;
          throw new HostError(
            combined.aborted ? "cancelled" : "tool_error",
            "U-Boot outcome was not confirmed. Do not repeat a reset automatically.",
          );
        } finally {
          this.ubootHTTP = undefined;
          observeController.abort();
          await observing;
          ready(undefined);
          await operation?.done();
          this.ubootRunning = false;
        }
      },
    };
  }

  /** Capture exact input and original attachment/control before native confirmation. */
  prepareDebugWrite(id: string, payload: DebugPayload) {
    const active = this.attachment(id);
    const control = this.attachmentControl(active);
    const version = active.writeVersion;
    const encoded = debugBytes(payload, active.codec);
    let consumed = false;
    const validate = () => {
      if (
        this.attachment(id) !== active ||
        active.writeVersion !== version ||
        this.attachmentControl(active)?.version !== control?.version
      )
        throw new HostError(
          "cancelled",
          "Debug input target or control changed; input discarded.",
        );
    };
    return {
      sessionId: active.sessionId,
      encoding: payload.mode === "hex" ? "hex" : active.settings.encoding,
      hex: encoded.toString("hex").match(/.{2}/g)!.join(" "),
      bytes: encoded.length,
      send: async () => {
        if (consumed)
          throw new HostError("cancelled", "Debug input already consumed.");
        consumed = true;
        validate();
        await this.writePayload(id, encoded, undefined, validate);
        return encoded.length;
      },
    };
  }

  async write(id: string, data: string): Promise<void> {
    input(data);
    const active = this.attachment(id);
    if (active.settings.view === "hex")
      throw new HostError("invalid_input", "Hex view is read-only.");
    return this.writePayload(
      id,
      active.codec.encode(data),
      active.settings.encoding === "utf-8" ? data : undefined,
    );
  }

  /** All input shares one bounded queue and Host authority, including explicit bytes. */
  private async writePayload(
    id: string,
    encoded: Buffer,
    utf8?: string,
    validate?: () => void,
  ): Promise<void> {
    const active = this.attachment(id);
    const control = this.attachmentControl(active);
    if (control && !control.writable)
      throw new HostError(
        "busy",
        "Host control blocks input; input was discarded.",
      );
    if (this.closing.has(active.reference))
      throw new HostError(
        "busy",
        "Session closure is pending; input was discarded.",
      );
    const bytes = encoded.length;
    if (active.queuedBytes + bytes > 65536)
      throw new HostError(
        "invalid_input",
        "Input queue is full; wait before sending more.",
      );
    active.queuedBytes += bytes;
    const version = active.writeVersion;
    const write = active.writes
      .then(async () => {
        this.attachment(id);
        validate?.();
        if (version !== active.writeVersion)
          throw new HostError(
            "cancelled",
            "Queued input discarded after a failed write.",
          );
        const result = await this.call(
          "terminal_write",
          {
            session_id: active.reference,
            data: utf8 ?? encoded.toString("base64"),
            encoding: utf8 === undefined ? "base64" : "utf8",
            actor: "user",
          },
          active.controller.signal,
          control,
        );
        if (integer(result.bytes_written) !== bytes)
          throw new HostError(
            "tool_error",
            "Incomplete write. Input was not retried; check the remote terminal.",
          );
      })
      .catch(async (error: unknown) => {
        active.writeVersion++;
        throw await this.classify(error, active);
      })
      .finally(() => {
        active.queuedBytes -= bytes;
      });
    active.writes = write.catch(() => {});
    return write;
  }

  private async classify(
    error: unknown,
    active: ActiveAttachment,
  ): Promise<unknown> {
    if (active.controller.signal.aborted || this.connection.signal.aborted)
      return new HostError("cancelled", "Attachment cancelled.");
    if (!(error instanceof ToolFailure)) return error;
    if (error.code === "session_closed" || error.code === "session_not_found")
      return new HostError(
        "closed",
        "Session closed. Refresh and select an open Session.",
      );
    if (error.code === "cancelled")
      return new HostError("cancelled", "Host cancelled this request.");
    // Ordinary terminal_write currently returns tool_error for contention. Query
    // authoritative structured state instead of parsing human-readable error text.
    const entry = (await this.list()).find(
      (entry) =>
        entry.session_ref === active.reference &&
        entry.session_id === active.sessionId,
    );
    if (!entry || entry.state !== "open")
      return new HostError(
        "closed",
        "Session closed. Refresh and select an open Session.",
      );
    if (entry.lease || error.code === "session_busy")
      return new HostError(
        "busy",
        "Host reports an active writer lease. Input was discarded; reading remains available.",
      );
    return new HostError(
      "tool_error",
      "Host rejected the operation. Input was not retried; check Session state before continuing.",
    );
  }

  /** Private Main-to-companion provenance, never a Renderer capability. */
  async fileOperation(sessionId: string, delegate = true) {
    return (
      this.presence?.operation(sessionId, delegate) ?? {
        delegation: "",
        source: undefined,
        done: async () => {},
      }
    );
  }

  async disconnect(): Promise<void> {
    this.releases.reset();
    this.publishedList = undefined;
    this.lastDetachedSession = undefined;
    for (const controller of this.captures.values()) controller.abort();
    this.captures.clear();
    this.controls.clear();
    // Abort immediately, including an in-progress handshake. Detach is advisory;
    // a disconnected MCP client never owns the underlying Session lifetime.
    const attachments = [...this.attachments.values()];
    this.attachments.clear();
    for (const active of attachments) active.controller.abort();
    const sizes = [
      ...this.pendingSizes.values(),
      ...attachments.flatMap((active) =>
        active.sizeControl ? [active.sizeControl] : [],
      ),
    ];
    this.pendingSizes.clear();
    const client = this.client;
    const presence = this.presence;
    this.presence = undefined;
    this.client = undefined;
    if (client && !this.connection.signal.aborted) {
      await Promise.all(
        attachments.map(async (active) => {
          try {
            await client.callTool(
              {
                name: "terminal_session_detach",
                _meta: presence?.metadata(),
                arguments: { session_id: active.reference },
              },
              undefined,
              { signal: AbortSignal.timeout(500), timeout: 500 },
            );
          } catch {
            /* Host may be unreachable. */
          }
        }),
      );
    }
    await presence?.close();
    this.connection.abort();
    // A setup may have returned during the bounded detach notifications. Revoke
    // those pending capabilities too, after disabling new attachment work.
    sizes.push(...this.pendingSizes.values());
    this.pendingSizes.clear();
    await Promise.all(sizes.map((size) => size.dispose()));
    await client?.close().catch(() => {});
    this.lifetime = "unknown";
    this.hostVersion = undefined;
    this.idle = undefined;
    this.sshAvailable = false;
    this.sshAdvanced = false;
    this.resizeAvailable = false;
    this.transferEvents.clear();
    this.eventReads.clear();
  }
}

async function boundedHostJSON(response: Response): Promise<unknown> {
  // A trusted endpoint still supplies untrusted data. Bound streamed bytes,
  // including chunked responses without Content-Length.
  const reader = response.body?.getReader();
  if (!reader) throw incompatible();
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      size += value.length;
      if (size > 524288) throw incompatible();
      chunks.push(value);
    }
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
  return JSON.parse(Buffer.concat(chunks).toString("utf8")) as unknown;
}
import {
  isAgentActivitySnapshot,
  type AgentActivityRequest,
  type AgentActivitySnapshot,
} from "../../shared/agent-activity";
