import type { SessionSummary } from "../../shared/api";
import { HostError } from "./errors";
import {
  isRegistrationGeneration,
  isSavedChannelID,
  type SavedChannelSummary,
} from "../../shared/saved-channels";
import type { ControlSnapshot } from "../../shared/control";

export function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw incompatible();
  return value as Record<string, unknown>;
}
export function incompatible(): HostError {
  return new HostError(
    "incompatible",
    "Host returned an unsupported result. Update compatible Host and GUI versions.",
  );
}
export function text(value: unknown): string {
  if (typeof value !== "string") throw incompatible();
  return value;
}
export function integer(value: unknown): number {
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0)
    throw incompatible();
  return value;
}
// Match the Host catalog's maximum number of definitions before mapping the response.
export function savedChannelSummaries(value: unknown): SavedChannelSummary[] {
  const rows = object(value).channels;
  if (!Array.isArray(rows) || rows.length > 512) throw incompatible();
  const seen = new Set<string>();
  return rows.map((row) => {
    const { id, name, type, backend, state, permissions } = object(row);
    if (
      !isSavedChannelID(id) ||
      seen.has(id) ||
      type !== "terminal" ||
      typeof name !== "string" ||
      !name ||
      Buffer.byteLength(name, "utf8") > 128 ||
      /\p{Cc}/u.test(name) ||
      (backend !== "ssh" && backend !== "serial") ||
      (state !== "connected" && state !== "unbound") ||
      !Array.isArray(permissions) ||
      permissions.length > 9 ||
      !permissions.includes("channel.discover") ||
      new Set(permissions).size !== permissions.length
    )
      throw incompatible();
    seen.add(id);
    const filePermissions: SavedChannelSummary["filePermissions"] = [];
    const terminalPermissions: SavedChannelSummary["terminalPermissions"] = [];
    for (const permission of permissions) {
      if (permission === "channel.discover") continue;
      if (permission === "channel.connect" && backend === "ssh") continue;
      if (state === "connected") {
        if (permission === "terminal.read") {
          terminalPermissions.push("read");
          continue;
        }
        if (permission === "terminal.write") {
          terminalPermissions.push("write");
          continue;
        }
        if (permission === "terminal.uboot" && backend === "serial") {
          terminalPermissions.push("uboot");
          continue;
        }
        if (permission === "terminal.rsp" && backend === "serial") {
          terminalPermissions.push("rsp");
          continue;
        }
        if (permission === "terminal.exec") {
          terminalPermissions.push("exec");
          continue;
        }
      }
      if (typeof permission !== "string" || permission.length > 19)
        throw incompatible();
      const parts = permission.split(".");
      const [kind, protocol, direction] = parts;
      if (
        state !== "connected" ||
        parts.length !== 3 ||
        kind !== "file" ||
        (protocol !== "serial" && protocol !== "sftp" && protocol !== "scp") ||
        (backend === "serial") !== (protocol === "serial") ||
        (direction !== "send" && direction !== "receive")
      )
        throw incompatible();
      filePermissions.push({ protocol, direction });
    }
    return {
      id,
      name,
      backend,
      state,
      terminalPermissions,
      filePermissions,
      ...(permissions.includes("channel.connect")
        ? { canConnect: true as const }
        : {}),
    };
  });
}

export function sessions(
  value: unknown,
  parseControl?: (value: unknown) => ControlSnapshot,
): SessionSummary[] {
  const entries = object(value).sessions;
  if (!Array.isArray(entries) || entries.length > 10000) throw incompatible();
  return entries.map((entry) => {
    const item = object(entry);
    const lease = item.lease === undefined ? undefined : object(item.lease);
    const generation = item.registration_generation;
    if (generation !== undefined && !isRegistrationGeneration(generation))
      throw incompatible();
    return {
      ...(item.control === undefined || !parseControl
        ? {}
        : { control: parseControl(item.control) }),
      session_id: text(item.session_id),
      session_ref: text(item.session_ref),
      ...(generation === undefined
        ? {}
        : { registration_generation: generation }),
      transport: text(item.transport),
      endpoint: text(item.endpoint),
      label: text(item.label),
      state: text(item.state),
      ...(lease
        ? { lease: { type: text(lease.type), state: text(lease.state) } }
        : {}),
    };
  });
}

export function identifier(value: unknown): asserts value is string {
  if (
    typeof value !== "string" ||
    value.length === 0 ||
    value.length > 512 ||
    /[\x00-\x1f]/.test(value)
  ) {
    throw new HostError(
      "invalid_input",
      "Invalid Session or attachment identifier.",
    );
  }
}

export function input(value: unknown): asserts value is string {
  if (
    typeof value !== "string" ||
    value.length === 0 ||
    Buffer.byteLength(value, "utf8") > 65536
  ) {
    throw new HostError(
      "invalid_input",
      "Input must contain between 1 and 65536 UTF-8 bytes.",
    );
  }
}
