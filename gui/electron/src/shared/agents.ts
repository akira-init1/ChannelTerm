export type AgentState =
  | "absent"
  | "available"
  | "registered"
  | "conflict"
  | "credential"
  | "incompatible"
  | "detectionFailed"
  | "failed"
  | "unknown"
  | "manual"
  | "connected"
  | "authFailed"
  | "connectionFailed"
  | "connectionUnknown";
export interface AgentRow {
  id: string;
  identityID?: string;
  name: string;
  executable: string;
  logo: string;
  installed: boolean;
  manualSelection: boolean;
  registered: boolean;
  version?: string;
  state: AgentState;
  canRegister: boolean;
  canRemove: boolean;
  canCheck?: boolean;
  hasGuide?: boolean;
  repairScopes?: ("user" | "project")[];
  passiveCheck?: boolean;
  failure?:
    | "version"
    | "capability"
    | "status"
    | "command"
    | "credential"
    | "verification"
    | "changed";
}
export interface AgentSnapshot {
  agents: AgentRow[];
  defaultLogo: string;
  endpoint: string;
  authenticated: boolean;
  identities?: AgentIdentity[];
  canManage?: boolean;
}
export const agentActions = [
  "choose",
  "viewPath",
  "copyPath",
  "openPath",
  "restorePath",
  "retry",
  "inspectConfig",
  "conflict",
  "guide",
  "copyGuide",
  "openGuide",
  "guideDocs",
  "prepareRegister",
  "prepareRemove",
  "prepareCheck",
  "register",
  "remove",
  "check",
  "replace",
] as const;
export type AgentAction = (typeof agentActions)[number];
export type AgentMutation = "register" | "remove" | "check" | "replace";
export interface AgentRequest {
  id: string;
  action: AgentAction;
  endpoint: string;
  review?: string;
}
export interface AgentDifference {
  field: string;
  current: string | null;
  target: string | null;
  changed: boolean;
}
export type AgentReply =
  | AgentRow
  | null
  | {
      kind: "inspection";
      state: "registered" | "conflict" | "available" | "unknown";
    }
  | { kind: "path"; path?: string }
  | {
      kind: "guide";
      reason: "interactive" | "manual" | "version";
      file?: string;
      config?: string;
      variable?: string;
      verify?: string;
    }
  | {
      kind: "conflict";
      differences: AgentDifference[];
      review?: string;
      requiresCredential: boolean;
    }
  | {
      kind: "confirm";
      action: AgentMutation;
      review: string;
      variable?: string;
      header?: boolean;
      startsOtherServers?: boolean;
    };

export interface AgentIdentity {
  agent_id: string;
  agent_type: string;
  display_name: string;
  credential_status: "active" | "revoked";
  created_at: string;
}

export interface AgentPermission extends AgentIdentity {
  write_allowed: boolean;
}

export function isAgentPermission(value: unknown): value is AgentPermission {
  if (!value || typeof value !== "object" || !("write_allowed" in value))
    return false;
  const { write_allowed, ...identity } = value;
  return typeof write_allowed === "boolean" && isAgentIdentity(identity);
}

export type AgentIdentityRequest =
  | { action: "add"; agent_type: string; display_name: string }
  | { action: "rename"; agent_id: string; display_name: string }
  | {
      action:
        | "select"
        | "rotate"
        | "revoke"
        | "remove"
        | "template"
        | "grant_write"
        | "revoke_write";
      agent_id: string;
    };

export function isAgentIdentity(value: unknown): value is AgentIdentity {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  return (
    Object.keys(v).length === 5 &&
    typeof v.agent_id === "string" &&
    /^CL-[a-f0-9]{32}$/.test(v.agent_id) &&
    typeof v.agent_type === "string" &&
    /^[a-z0-9][a-z0-9_-]{0,63}$/.test(v.agent_type) &&
    typeof v.display_name === "string" &&
    v.display_name.length > 0 &&
    v.display_name.length <= 128 &&
    (v.credential_status === "active" || v.credential_status === "revoked") &&
    typeof v.created_at === "string" &&
    v.created_at.length <= 40
  );
}

export function isIdentityRequest(v: unknown): v is AgentIdentityRequest {
  if (!v || typeof v !== "object" || !("action" in v)) return false;
  if (v.action === "add" || v.action === "rename") {
    if (
      Object.keys(v).length !== 3 ||
      !("display_name" in v) ||
      typeof v.display_name !== "string" ||
      !v.display_name.trim() ||
      v.display_name.length > 128
    )
      return false;
    if (v.action === "add")
      return (
        "agent_type" in v &&
        typeof v.agent_type === "string" &&
        /^[a-z0-9][a-z0-9_-]{0,63}$/.test(v.agent_type)
      );
  } else if (
    Object.keys(v).length !== 2 ||
    ![
      "rotate",
      "revoke",
      "remove",
      "select",
      "template",
      "grant_write",
      "revoke_write",
    ].includes(String(v.action))
  )
    return false;
  return (
    "agent_id" in v &&
    typeof v.agent_id === "string" &&
    /^CL-[a-f0-9]{32}$/.test(v.agent_id)
  );
}

/** Primary actions describe the available next step even if the last operation failed. */
export function agentPrimaryAction(row: AgentRow): {
  action: AgentAction | "details" | "host";
  label: string;
} {
  switch (row.state) {
    case "absent":
      return { action: "choose", label: "agent.choose" };
    case "conflict":
      return { action: "conflict", label: "agent.resolve" };
    case "manual":
      return { action: "guide", label: "agent.guide" };
    case "registered":
    case "connected":
      if (row.canRemove)
        return { action: "prepareRemove", label: "agent.remove" };
      break;
    case "available":
      if (row.canRegister)
        return { action: "prepareRegister", label: "agent.register" };
      if (row.hasGuide) return { action: "guide", label: "agent.guide" };
      break;
    case "credential":
      return row.canRegister
        ? { action: "prepareRegister", label: "agent.register" }
        : { action: "host", label: "host.settings" };
    case "authFailed":
    case "connectionFailed":
    case "connectionUnknown":
      if (row.canCheck) return { action: "prepareCheck", label: "agent.check" };
      break;
    case "incompatible":
      return row.hasGuide
        ? { action: "guide", label: "agent.guide" }
        : { action: "choose", label: "agent.changePath" };
    case "failed":
      return { action: "details", label: "activity.details" };
  }
  return { action: "retry", label: "agent.retry" };
}

export function isAgentRequest(value: unknown): value is AgentRequest {
  return (
    !!value &&
    typeof value === "object" &&
    "id" in value &&
    typeof value.id === "string" &&
    /^[a-z][a-z0-9-]{0,47}$/.test(value.id) &&
    "action" in value &&
    typeof value.action === "string" &&
    agentActions.some((action) => action === value.action) &&
    "endpoint" in value &&
    typeof value.endpoint === "string" &&
    value.endpoint.length <= 2048 &&
    ("review" in value
      ? Object.keys(value).length === 4 &&
        typeof value.review === "string" &&
        /^[a-f0-9-]{36}$/.test(value.review) &&
        ["register", "remove", "check", "replace"].includes(value.action)
      : Object.keys(value).length === 3)
  );
}
