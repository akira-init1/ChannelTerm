import { isAgentIdentity, type AgentIdentity } from "./agents";

export const agentCallStatuses = [
  "running",
  "completed",
  "failed",
  "cancelled",
  "timeout",
] as const;
export type AgentCallStatus = (typeof agentCallStatuses)[number];

/** A tool without a catalog entry is always displayed by its MCP name. */
export function localizedActivityTool(
  name: string,
  t: (id: string) => string,
): string {
  const id = "activityMonitor.tool." + name;
  const value = t(id);
  return !value || value === id ? name : value;
}

export const activityTextDetails = [
  "action",
  "kind",
  "device",
  "transport",
  "direction",
] as const;
export const activityNumberDetails = [
  "baud",
  "timeout_ms",
  "requested_bytes",
  "bytes_read",
  "bytes_written",
  "size_bytes",
  "count",
  "exit_code",
] as const;

export type OperationDetails = Partial<
  Record<(typeof activityTextDetails)[number], string> &
    Record<(typeof activityNumberDetails)[number], number>
>;

export interface AgentActivityRequest {
  requestId: string;
  agent_id?: string;
  channel_id?: string;
  session_id?: string;
  status?: AgentCallStatus;
  running_before?: string;
  recent_before?: string;
  uses_before?: string;
}

interface AgentCallProgress {
  bytes: number;
  total_bytes?: number;
  job_state?: AgentCallStatus;
}

export interface AgentCall {
  call_id: string;
  agent_id: string;
  display_name: string;
  tool_name: string;
  channel_id?: string;
  session_id?: string;
  operation_details: OperationDetails;
  started_at: string;
  finished_at?: string;
  status: AgentCallStatus;
  duration_ms: number;
  progress?: AgentCallProgress;
}

interface AgentChannelUse {
  agent_id: string;
  channel_id?: string;
  session_id: string;
  last_active_at: string;
}

export interface AgentActivitySnapshot {
  agents: (AgentIdentity & { logo?: string })[];
  observed_at: string;
  running: AgentCall[];
  recent: AgentCall[];
  uses: AgentChannelUse[];
  running_next?: string;
  recent_next?: string;
  uses_next?: string;
}

const requestLengths: Readonly<Record<string, number>> = {
  agent_id: 128,
  channel_id: 512,
  session_id: 512,
  running_before: 700,
  recent_before: 700,
  uses_before: 768,
};

/** Restrict request handles to opaque, window-owned UUIDs. */
export function isAgentActivityRequestId(value: unknown): value is string {
  return (
    typeof value === "string" &&
    /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(value)
  );
}

/** Validate renderer input before making a management HTTP request. */
export function isAgentActivityRequest(
  value: unknown,
): value is AgentActivityRequest {
  return (
    isObject(value) &&
    isAgentActivityRequestId(value.requestId) &&
    Object.entries(value).every(([key, field]) => {
      if (key === "requestId") return true;
      if (key === "status") return isStatus(field);
      return (
        Object.hasOwn(requestLengths, key) &&
        isText(field, requestLengths[key]!)
      );
    })
  );
}

/** Validate the Host snapshot and every field accepted for display. */
export function isAgentActivitySnapshot(
  value: unknown,
): value is AgentActivitySnapshot {
  return (
    isObject(value) &&
    only(value, [
      "observed_at",
      "agents",
      "running",
      "recent",
      "uses",
      "running_next",
      "recent_next",
      "uses_next",
    ]) &&
    isTime(value.observed_at) &&
    isArray(
      value.agents,
      128,
      (entry) =>
        isObject(entry) &&
        isAgentIdentity(entry) &&
        only(entry, [
          "agent_id",
          "agent_type",
          "display_name",
          "credential_status",
          "created_at",
        ]) &&
        isText(entry.display_name, 128) &&
        isTime(entry.created_at),
    ) &&
    isArray(
      value.running,
      200,
      (entry) => isCall(entry) && entry.status === "running",
    ) &&
    isArray(
      value.recent,
      200,
      (entry) => isCall(entry) && entry.status !== "running",
    ) &&
    isArray(value.uses, 200, isChannelUse) &&
    optionalText(value.running_next, 700) &&
    optionalText(value.recent_next, 700) &&
    optionalText(value.uses_next, 768)
  );
}

function isCall(value: unknown): value is AgentCall {
  return (
    isObject(value) &&
    only(value, [
      "call_id",
      "agent_id",
      "display_name",
      "tool_name",
      "channel_id",
      "session_id",
      "operation_details",
      "started_at",
      "finished_at",
      "status",
      "duration_ms",
      "progress",
    ]) &&
    isText(value.call_id, 80) &&
    isText(value.agent_id, 128) &&
    isText(value.display_name, 128) &&
    isText(value.tool_name, 128) &&
    optionalText(value.session_id, 512) &&
    (value.channel_id === undefined ||
      (isText(value.session_id, 512) && isSavedChannelID(value.channel_id))) &&
    isObject(value.operation_details) &&
    Object.entries(value.operation_details).every(([key, v]) =>
      activityTextDetails.some((detail) => detail === key)
        ? isText(v, 128)
        : activityNumberDetails.some((detail) => detail === key) &&
          typeof v === "number" &&
          Number.isSafeInteger(v) &&
          (key === "exit_code" || v >= 0),
    ) &&
    isTime(value.started_at) &&
    isStatus(value.status) &&
    (value.status === "running"
      ? value.finished_at === undefined
      : isTime(value.finished_at)) &&
    isCount(value.duration_ms) &&
    (value.progress === undefined ||
      (isObject(value.progress) &&
        isCount(value.progress.bytes) &&
        only(value.progress, ["bytes", "total_bytes", "job_state"]) &&
        (value.progress.total_bytes === undefined ||
          isCount(value.progress.total_bytes)) &&
        (value.progress.job_state === undefined ||
          isStatus(value.progress.job_state))))
  );
}

function isSavedChannelID(value: unknown): boolean {
  return typeof value === "string" && /^CH-[0-9a-f]{32}$/.test(value);
}

function isChannelUse(value: unknown): value is AgentChannelUse {
  return (
    isObject(value) &&
    only(value, ["agent_id", "channel_id", "session_id", "last_active_at"]) &&
    isText(value.agent_id, 128) &&
    isText(value.session_id, 512) &&
    (value.channel_id === undefined || isSavedChannelID(value.channel_id)) &&
    isTime(value.last_active_at)
  );
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function only(value: Record<string, unknown>, names: readonly string[]) {
  return Object.keys(value).every((name) => names.includes(name));
}

function isText(value: unknown, max: number): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    value.length <= max &&
    !/\p{Cc}/u.test(value)
  );
}

function optionalText(value: unknown, max: number) {
  return value === undefined || isText(value, max);
}

function isTime(value: unknown) {
  return isText(value, 40) && Number.isFinite(Date.parse(value));
}

function isCount(value: unknown) {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isStatus(value: unknown): value is AgentCallStatus {
  return agentCallStatuses.some((status) => status === value);
}

function isArray(
  value: unknown,
  limit: number,
  predicate: (v: unknown) => boolean,
) {
  return (
    Array.isArray(value) && value.length <= limit && value.every(predicate)
  );
}
