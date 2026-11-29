/** Window-scoped product and identity intent. Main owns paths, executable selection and host authority. */
export interface MCPSetupRequest {
  product: string;
  identity?: string;
  endpoint: string;
  scope: "user" | "project";
  action: "inspect" | "configure" | "recover";
  replace: boolean;
}

export interface MCPSetupResult {
  state:
    | "cancelled"
    | "viewed"
    | "preserved"
    | "applied"
    | "recovered_applied"
    | "rolled_back"
    | "none"
    | "failed";
  code?: "configuration" | "changed" | "apply" | "recovery" | "companion";
}

export function isMCPSetupRequest(value: unknown): value is MCPSetupRequest {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const row = value as Record<string, unknown>;
  return (
    Object.keys(row).every((k) =>
      [
        "product",
        "identity",
        "endpoint",
        "scope",
        "action",
        "replace",
      ].includes(k),
    ) &&
    typeof row.product === "string" &&
    /^[a-z0-9][a-z0-9_-]{0,63}$/.test(row.product) &&
    (row.identity === undefined ||
      (typeof row.identity === "string" &&
        /^CL-[a-f0-9]{32}$/.test(row.identity))) &&
    typeof row.endpoint === "string" &&
    row.endpoint.length <= 2048 &&
    (row.scope === "user" || row.scope === "project") &&
    typeof row.replace === "boolean" &&
    (row.action === "inspect" ||
      (!!row.identity &&
        (row.action === "configure" || row.action === "recover")))
  );
}
