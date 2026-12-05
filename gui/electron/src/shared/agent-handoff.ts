import type { AgentIdentity } from "./agents";

export const agentConfigFormats = ["JSON", "YAML", "TOML", "HTTP"] as const;
export type AgentConfigFormat = (typeof agentConfigFormats)[number];

export type AgentHandoffRequest =
  | { action: "issue"; endpoint: string; name: string }
  | { action: "copyEndpoint"; endpoint: string }
  | { action: "copyToken" | "dismiss"; handoff: string }
  | {
      action: "copyConfig" | "saveConfig";
      handoff: string;
      format: AgentConfigFormat;
    };

export type AgentHandoffReply =
  | { kind: "issued"; identity: AgentIdentity; handoff: string }
  | { kind: "complete"; completed: boolean };

/** Match the Host's limit on registered display names in UTF-8 bytes. */
export function validAgentHandoffName(value: string): boolean {
  const name = value.trim();
  return (
    !!name &&
    name.length <= 128 &&
    new TextEncoder().encode(name).length <= 128 &&
    !/[\p{Cc}\p{Cs}]/u.test(name)
  );
}

export function isAgentHandoffRequest(
  value: unknown,
): value is AgentHandoffRequest {
  if (!value || typeof value !== "object" || !("action" in value)) return false;
  const size = Object.keys(value).length;
  if (value.action === "issue" || value.action === "copyEndpoint") {
    if (
      !("endpoint" in value) ||
      typeof value.endpoint !== "string" ||
      value.endpoint.length > 2048
    )
      return false;
    return value.action === "copyEndpoint"
      ? size === 2
      : size === 3 &&
          "name" in value &&
          typeof value.name === "string" &&
          value.name.length <= 128 &&
          validAgentHandoffName(value.name);
  }
  if (
    !("handoff" in value) ||
    typeof value.handoff !== "string" ||
    !/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(value.handoff)
  )
    return false;
  switch (value.action) {
    case "copyToken":
    case "dismiss":
      return size === 2;
    case "copyConfig":
    case "saveConfig":
      return (
        size === 3 &&
        "format" in value &&
        agentConfigFormats.some((format) => format === value.format)
      );
    default:
      return false;
  }
}

/** Generic Streamable HTTP settings with a placeholder for Renderer previews. */
export function agentConfig(
  endpoint: string,
  format: AgentConfigFormat,
  token = "<AGENT_CREDENTIAL>",
): string {
  const authorization = `Bearer ${token}`;
  switch (format) {
    case "JSON":
      return (
        JSON.stringify(
          { url: endpoint, headers: { Authorization: authorization } },
          null,
          2,
        ) + "\n"
      );
    case "YAML":
      return `url: ${JSON.stringify(endpoint)}\nheaders:\n  Authorization: ${JSON.stringify(authorization)}\n`;
    case "TOML":
      return `url = ${JSON.stringify(endpoint)}\n\n[headers]\nAuthorization = ${JSON.stringify(authorization)}\n`;
    case "HTTP":
      return `POST ${endpoint}\nAuthorization: ${authorization}\nContent-Type: application/json\nAccept: application/json, text/event-stream\n`;
  }
}
