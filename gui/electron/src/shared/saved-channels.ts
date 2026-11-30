/** Directory metadata returned to the renderer by the authenticated Host client. */
export interface SavedChannelSummary {
  id: string;
  name: string;
  backend: "serial" | "ssh";
  state: "unbound" | "connected";
  filePermissions: {
    protocol: "serial" | "sftp" | "scp";
    direction: "send" | "receive";
  }[];
}

export function isSavedChannelID(value: unknown): value is string {
  return typeof value === "string" && /^CH-[0-9a-f]{32}$/.test(value);
}
