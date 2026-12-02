/** Directory metadata returned to the renderer by the authenticated Host client. */
export interface SavedChannelSummary {
  id: string;
  name: string;
  canConnect?: true;
  backend: "serial" | "ssh";
  state: "unbound" | "connected";
  terminalPermissions: ("read" | "write" | "exec" | "uboot" | "rsp")[];
  filePermissions: {
    protocol: "serial" | "sftp" | "scp";
    direction: "send" | "receive";
  }[];
}

export function isSavedChannelID(value: unknown): value is string {
  return typeof value === "string" && /^CH-[0-9a-f]{32}$/.test(value);
}

/** The catalog row selected by nickname carries its immutable ID and originating Host. */
export interface SavedChannelTarget {
  endpoint: string;
  channelID: string;
}

export function isSavedChannelTarget(
  value: unknown,
): value is SavedChannelTarget {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const q = value as Record<string, unknown>;
  return (
    Object.keys(q).length === 2 &&
    typeof q.endpoint === "string" &&
    isSavedChannelID(q.channelID)
  );
}

/** Pins the selected Host and the registration observed by the operator. */
export interface SavedChannelBinding {
  endpoint: string;
  channelID: string;
  sessionID: string;
  generation: string;
}

export function isRegistrationGeneration(value: unknown): value is string {
  return typeof value === "string" && /^[A-Za-z0-9_-]{16,128}$/.test(value);
}

export function isSavedChannelBinding(
  value: unknown,
): value is SavedChannelBinding {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const q = value as Record<string, unknown>;
  return (
    Object.keys(q).length === 4 &&
    typeof q.endpoint === "string" &&
    isSavedChannelID(q.channelID) &&
    typeof q.sessionID === "string" &&
    q.sessionID.length > 0 &&
    q.sessionID.length <= 512 &&
    !/\p{Cc}/u.test(q.sessionID) &&
    isRegistrationGeneration(q.generation)
  );
}
