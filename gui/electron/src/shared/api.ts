import type {
  AgentSnapshot,
  AgentReply,
  AgentRequest,
  AgentIdentityRequest,
  AgentPermission,
} from "./agents";
import type { AgentHandoffReply, AgentHandoffRequest } from "./agent-handoff";
import type { ChannelGrantIntent, ChannelGrantView } from "./channel-grants";
import type {
  SavedChannelBinding,
  SavedChannelTarget,
  SavedChannelSummary,
} from "./saved-channels";
import type { DebugPayload, CommandSnippet, SnippetChange } from "./debug-send";
import type { UBootRequest, UBootJob } from "./uboot";
import type {
  DeviceSelection,
  DeviceDecision,
  DiscoverySnapshot,
  SerialPort,
} from "./devices";
import type { DebugOverview } from "./debug";
import type { RecordingRequest, RecordingStatus } from "./logging";
import type { MCPSetupRequest, MCPSetupResult } from "./mcp-setup";
import type { ActivitySnapshot } from "./activity";
import type {
  AgentActivityRequest,
  AgentActivitySnapshot,
} from "./agent-activity";
import type { DiagnosticRequest, DiagnosticSaved } from "./diagnostics";
import type {
  SSHBrowseRequest,
  SSHBrowseResult,
  SSHManageRequest,
  SSHManageResult,
} from "./ssh-browser";
import type { SSHTrustPrompt } from "./ssh-trust";
import type { SerialProfiles, SerialProfileChange } from "./serial-profiles";
import type {
  LocalSelection,
  RemoteDirectory,
  TransferRequest,
  TransferStatus,
  TransferCheckpoint,
  SSHTransferRequest,
} from "./transfers";
import type {
  Action,
  MenuState,
  LanguagePreference,
  MenuLocale,
} from "./menus";
import type { ConnectionRequest, OpenedConnection } from "./connections";
import type { TerminalSettings } from "./terminal-settings";
import type { ControlSnapshot, ControlRequest, ControlReply } from "./control";

export const projectHomepage = "https://github.com/akira-init1/ChannelTerm";
export const projectDocumentation = `${projectHomepage}/blob/main/docs/README.md`;

/** Display-only snapshots. The Host remains authoritative for lifecycle and leases. */
export interface SessionSummary {
  retentionReason?: string;
  control?: ControlSnapshot;
  session_id: string;
  session_ref: string;
  registration_generation?: string;
  transport: string;
  endpoint: string;
  label: string;
  state: string;
  lease?: { type: string; state: string };
}

export type ErrorCode =
  | "input_queue"
  | "control_stale"
  | "host_identity_missing"
  | "host_credential_missing"
  | "host_credential_invalid"
  | "host_credential_unreadable"
  | "host_companion_outdated"
  | "configuration"
  | "disconnected"
  | "unauthorized"
  | "incompatible"
  | "busy"
  | "closed"
  | "cancelled"
  | "invalid_input"
  | "tool_error";

export interface ClientError {
  code: ErrorCode;
  message: string;
  /** Fixed safe reason supplied by Main; never inferred from diagnostic text. */
  reason?:
    | "ssh_host_key"
    | "ssh_authentication"
    | "connection_failed"
    | "connection_uncertain"
    | "diagnostic_unavailable"
    | "discovery_unavailable"
    | "discovery_stale"
    | "device_changed"
    | "serial_not_found"
    | "serial_permission_denied"
    | "serial_busy"
    | "serial_busy_or_denied"
    | "serial_open_failed"
    | "profile_exists";
}
export type Result<T> =
  { ok: true; value: T } | { ok: false; error: ClientError };
export interface ReleaseTarget {
  id: string;
  reference: string;
  endpoint: string;
  transport: string;
  reason: string;
}
/** A window attachment selects its original registration; null previews all connections. */
export type ReleaseSelector = string | null | { attachmentId: string };

export interface ReleasePreview {
  ticket: string;
  targets: ReleaseTarget[];
}
export type ReleaseOutcome = "released" | "ended" | "rejected" | "unknown";

export interface HostInfo {
  management?: boolean;
  releaseAvailable?: boolean;
  endpoint: string;
  hostVersion?: string;
  remoteSize?: boolean;
  managedTransfers?: boolean;
  savedChannels?: boolean;
  ubootAvailable?: boolean;
  lifetime: "persistent" | "attachment" | "unknown";
  sshAvailable?: boolean;
  sshAdvanced?: boolean;
  autoConnect?: boolean;
  idlePolicy?: {
    backgroundSwitch?: boolean;
    mode: "keep" | "release" | "exit";
    origin: "manual" | "desktop";
    sessionTimeoutMs: number;
    exitTimeoutMs: number;
  };
}
/** Sanitized Main-owned connection diagnostics; no credential or filesystem paths. */
export interface HostSettingsInfo {
  host: HostInfo;
  connected: boolean;
  environmentOverride: boolean;
  desktopVersion?: string;
  electronVersion?: string;
  cliVersion?: string;
}
export interface Attachment {
  id: string;
  sessionId: string;
  /** Display capabilities only; the private resize owner stays in Main. */
  remoteSize?: boolean;
  ownsRemoteSize?: boolean;
}
export interface Output {
  data: number[];
  /** Retained snapshot/gap recovery: terminal queries must not produce new device input. */
  replay?: boolean;
  /** Optional client-decoded text; raw bytes remain available for hex inspection. */
  text?: string;
  dropped: boolean;
}

/** Window-local bootstrap data, never credentials or permission to close a shared Session. */
export interface OpenTabRow {
  transport: string;
  connectionLabel: string;
  id: string;
  label: string;
  reference: string;
  endpoint: string;
}
export interface SavedPolicyTarget {
  transport: "serial" | "ssh";
  endpoint: string;
}
export interface PeerSessions {
  id: string;
  label: string;
  sessions: SessionSummary[];
  error?: ErrorCode;
}
export interface WindowInfo {
  peer?: boolean;
  initialSession?: string;
  /** Bounded local persistence slot; never a Host identifier or capability. */
  workspaceSlot: number;
  count: number;
  connected: boolean;
  autoConnect: boolean;
  languagePreference?: LanguagePreference;
  incoming?: {
    alias?: string;
    moveId: string;
    attachment: Attachment;
    settings: TerminalSettings;
    inputPaused: boolean;
  };
}

/** One method per IPC channel; no arbitrary tool, URL, file, or process access. */
export interface DesktopAPI {
  connectionPolicies(
    change?: SavedPolicyTarget & { enabled: boolean },
  ): Promise<Result<SavedPolicyTarget[]>>;
  publishTabs(rows: OpenTabRow[]): Promise<Result<void>>;
  openedTabs(): Promise<Result<OpenTabRow[]>>;
  focusTab(id: string): Promise<Result<void>>;
  peers(): Promise<Result<PeerSessions[]>>;
  attachPeer(peer: string, session: string): Promise<Result<void>>;
  startUBoot(
    id: string,
    request: UBootRequest,
  ): Promise<Result<UBootJob | undefined>>;
  ubootStatus(): Promise<Result<UBootJob | undefined>>;
  cancelUBoot(id: string): Promise<Result<void>>;
  debugSend(
    id: string,
    payload: DebugPayload,
  ): Promise<Result<{ sent: boolean; bytes: number }>>;
  snippets(): Promise<Result<CommandSnippet[]>>;
  changeSnippet(change: SnippetChange): Promise<Result<CommandSnippet[]>>;
  recordings(): Promise<Result<RecordingStatus[]>>;
  detectAgents(): Promise<Result<AgentSnapshot>>;
  changeAgent(request: AgentRequest): Promise<Result<AgentReply>>;
  agentPermissions(endpoint: string): Promise<Result<AgentPermission[]>>;
  agentIdentity(request: {
    endpoint: string;
    request: AgentIdentityRequest;
  }): Promise<Result<string | null>>;
  agentHandoff(
    request: AgentHandoffRequest,
  ): Promise<Result<AgentHandoffReply>>;
  agentRepair(request: MCPSetupRequest): Promise<Result<MCPSetupResult>>;
  startRecording(request: RecordingRequest): Promise<Result<void>>;
  stopRecording(id: string): Promise<Result<void>>;
  deleteRecordingFile(): Promise<Result<boolean>>;
  hostSettings(): Promise<Result<HostSettingsInfo>>;
  setBackgroundMCP(enabled: boolean): Promise<Result<HostInfo>>;
  saveHostEndpoint(endpoint: string): Promise<Result<HostInfo>>;
  control(request: ControlRequest): Promise<Result<ControlReply>>;
  /** File objects are consumed in Preload; only opaque selections return to Renderer. */
  selectDroppedFiles(
    sessionId: string,
    files: File[],
  ): Promise<Result<LocalSelection[]>>;
  transferPreference(): Promise<
    Result<import("./transfers").DirectoryPreference>
  >;
  saveTransferPreference(
    mode: import("./transfers").DirectoryPreference,
  ): Promise<Result<void>>;
  debugOverview(): Promise<Result<DebugOverview>>;
  savedChannels(): Promise<Result<SavedChannelSummary[]>>;
  connectSavedChannel(request: SavedChannelTarget): Promise<Result<void>>;
  bindSavedChannel(request: SavedChannelBinding): Promise<Result<void>>;
  channelGrants(request: ChannelGrantIntent): Promise<Result<ChannelGrantView>>;
  windowInfo(): Promise<Result<WindowInfo>>;
  openProjectHomepage(): Promise<Result<void>>;
  openProjectDocumentation(): Promise<Result<void>>;
  newWindow(): Promise<Result<void>>;
  closeWindow(): Promise<Result<void>>;
  focusWindow(direction: "next" | "previous"): Promise<Result<void>>;
  moveTab(
    attachmentId: string,
    inputPaused: boolean,
    alias?: string,
  ): Promise<Result<void>>;
  acceptMovedTab(moveId: string, attachmentId: string): Promise<Result<void>>;
  onWindowCount(listener: (count: number) => void): () => void;
  readClipboard(attachmentId: string): Promise<Result<string>>;
  writeClipboard(attachmentId: string, text: string): Promise<Result<void>>;
  copyAITarget(attachmentId: string, locale: MenuLocale): Promise<Result<void>>;
  chooseTransferPath(
    sessionId: string,
    direction: "send" | "receive",
    kind: "file" | "directory",
  ): Promise<Result<LocalSelection | undefined>>;
  browseDirectory(
    sessionId: string,
    path: string,
  ): Promise<Result<RemoteDirectory>>;
  startTransfer(request: TransferRequest): Promise<Result<void>>;
  startSSHTransfer(request: SSHTransferRequest): Promise<Result<void>>;
  sshTransfers(): Promise<Result<TransferStatus[]>>;
  interruptSSHTransfer(id: string): Promise<Result<void>>;
  managedTransfers(): Promise<Result<TransferStatus[]>>;
  cancelSSHTransfer(id: string): Promise<Result<void>>;
  transferCheckpoints(sessionId: string): Promise<Result<TransferCheckpoint[]>>;
  resumeTransfer(
    sessionId: string,
    checkpointId: string,
  ): Promise<Result<void>>;
  transfers(sessionId: string): Promise<Result<TransferStatus[]>>;
  cancelTransfer(
    sessionId: string,
    transferId: string,
  ): Promise<Result<string>>;
  resolveTransferCancel(
    confirmationId: string,
    confirm: boolean,
  ): Promise<Result<void>>;
  info(): Promise<Result<HostInfo>>;
  connect(): Promise<Result<HostInfo>>;
  disconnect(): Promise<Result<void>>;
  list(): Promise<Result<SessionSummary[]>>;
  serialProfiles(): Promise<Result<SerialProfiles>>;
  changeSerialProfile(request: SerialProfileChange): Promise<Result<void>>;
  serialPorts(): Promise<Result<SerialPort[]>>;
  devices(): Promise<Result<DiscoverySnapshot>>;
  deviceDecision(selection: DeviceSelection): Promise<Result<DeviceDecision>>;
  sshTrustPrompt(): Promise<Result<SSHTrustPrompt | undefined>>;
  resolveSSHTrust(id: string, accept: boolean): Promise<Result<void>>;
  openConnection(request: ConnectionRequest): Promise<Result<OpenedConnection>>;
  attach(
    sessionId: string,
    settings?: TerminalSettings,
    sourceAttachmentId?: string,
  ): Promise<Result<Attachment>>;
  attach(
    target: SavedChannelTarget,
    settings?: TerminalSettings,
  ): Promise<Result<Attachment & { session: SessionSummary }>>;
  detach(attachmentId: string): Promise<Result<void>>;
  /** Explicit shared close, separate from attachment cleanup. */
  previewRelease(target: ReleaseSelector): Promise<Result<ReleasePreview>>;
  discardRelease(ticket: string): Promise<Result<void>>;
  confirmRelease(ticket: string): Promise<Result<ReleaseOutcome[]>>;
  closeSession(attachmentId: string): Promise<Result<void>>;
  activity(attachmentId: string): Promise<Result<ActivitySnapshot>>;
  agentActivity(
    request: AgentActivityRequest,
  ): Promise<Result<AgentActivitySnapshot>>;
  cancelAgentActivity(requestId: string): Promise<Result<void>>;
  saveDiagnostics(
    request: DiagnosticRequest,
  ): Promise<Result<DiagnosticSaved | undefined>>;
  cancelDiagnostics(): Promise<Result<void>>;
  browseSSH(request: SSHBrowseRequest): Promise<Result<SSHBrowseResult>>;
  manageSSH(request: SSHManageRequest): Promise<Result<SSHManageResult>>;
  cancelSSHBrowse(): Promise<Result<void>>;
  read(attachmentId: string): Promise<Result<Output>>;
  write(attachmentId: string, data: string): Promise<Result<void>>;
  resize(
    attachmentId: string,
    size: { columns: number; rows: number },
  ): Promise<Result<boolean>>;
  resizeControl(
    attachmentId: string,
    action: "status" | "take" | "release",
  ): Promise<Result<boolean>>;
  syncMenu(state: MenuState): Promise<Result<void>>;
  onMenuAction(listener: (action: Action) => void): () => void;
  onFileCloseBlocked(listener: () => void): () => void;
  quit(): Promise<Result<void>>;
}

export const channels = {
  startUBoot: "uboot:start",
  ubootStatus: "uboot:status",
  cancelUBoot: "uboot:cancel",
  debugSend: "debug-input:send",
  snippets: "debug-input:snippets",
  changeSnippet: "debug-input:save",
  recordings: "logs:list",
  detectAgents: "agents:detect",
  changeAgent: "agents:change",
  agentPermissions: "agents:permissions",
  agentIdentity: "agents:identity",
  agentHandoff: "agents:handoff",
  agentRepair: "agents:repair",
  startRecording: "logs:start",
  stopRecording: "logs:stop",
  deleteRecordingFile: "logs:delete-file",
  hostSettings: "host:settings",
  setBackgroundMCP: "host:background-mcp",
  saveHostEndpoint: "host:save-endpoint",
  control: "host:control",
  selectDroppedFiles: "files:drop",
  transferPreference: "files:preference",
  saveTransferPreference: "files:preference-save",
  connectionPolicies: "host:connection-policies",
  publishTabs: "window:publish-tabs",
  openedTabs: "window:opened-tabs",
  focusTab: "window:focus-tab",
  peers: "host:peers",
  attachPeer: "host:attach-peer",
  windowInfo: "window:info",
  openProjectHomepage: "help:open-project-homepage",
  openProjectDocumentation: "help:open-project-documentation",
  newWindow: "window:new",
  closeWindow: "window:close",
  focusWindow: "window:focus",
  moveTab: "window:move-tab",
  acceptMovedTab: "window:accept-tab",
  windowCount: "window:count",
  readClipboard: "terminal:clipboard-read",
  writeClipboard: "terminal:clipboard-write",
  copyAITarget: "session:copy-ai-target",
  chooseTransferPath: "files:choose",
  browseDirectory: "files:browse",
  startTransfer: "files:transfer",
  startSSHTransfer: "files:ssh-start",
  sshTransfers: "files:ssh-status",
  interruptSSHTransfer: "files:managed-interrupt",
  managedTransfers: "files:managed-status",
  cancelSSHTransfer: "files:ssh-cancel",
  transferCheckpoints: "files:checkpoints",
  resumeTransfer: "files:resume",
  transfers: "files:status",
  cancelTransfer: "files:cancel",
  resolveTransferCancel: "files:cancel-answer",
  info: "host:info",
  connect: "host:connect",
  disconnect: "host:disconnect",
  list: "host:list",
  debugOverview: "host:debug-overview",
  savedChannels: "host:saved-channels",
  bindSavedChannel: "host:bind-saved-channel",
  channelGrants: "host:channel-grants",
  connectSavedChannel: "host:connect-saved-channel",
  serialProfiles: "host:serial-profiles",
  changeSerialProfile: "host:change-serial-profile",
  serialPorts: "host:serial-ports",
  devices: "host:devices",
  deviceDecision: "host:device-decision",
  sshTrustPrompt: "host:ssh-trust-prompt",
  resolveSSHTrust: "host:resolve-ssh-trust",
  openConnection: "host:open-connection",
  attach: "host:attach",
  detach: "host:detach",
  previewRelease: "host:preview-release",
  discardRelease: "host:discard-release",
  confirmRelease: "host:confirm-release",
  closeSession: "host:close-session",
  activity: "host:activity",
  agentActivity: "host:agent-activity",
  cancelAgentActivity: "host:cancel-agent-activity",
  saveDiagnostics: "diagnostics:save",
  cancelDiagnostics: "diagnostics:cancel",
  browseSSH: "ssh:browse",
  manageSSH: "ssh:manage",
  cancelSSHBrowse: "ssh:cancel-browse",
  read: "host:read",
  write: "host:write",
  resize: "host:resize",
  resizeControl: "host:resize-control",
  menuState: "menu:state",
  menuAction: "menu:action",
  fileCloseBlocked: "files:close-blocked",
  quit: "app:quit",
} as const;
