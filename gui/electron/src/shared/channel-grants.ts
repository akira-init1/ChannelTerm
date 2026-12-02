import { isRegistrationGeneration, isSavedChannelID } from "./saved-channels";

export interface GrantTarget {
  id: string;
  name: string;
  backend: "serial" | "ssh";
  endpoint: string;
  ssh_port?: number;
  ssh_host_key?: string;
}
export interface LoginSettings {
  endpoint: string;
  port: number;
  host_key: string;
  client_key: string;
  private_key: string;
  known_hosts: string;
}
export type LoginMode = "manual" | "on-demand" | "persistent";
export type GrantLifetime = "temporary" | "persistent" | "all";
export interface ChannelGrantView {
  channel: GrantTarget;
  agent_id: string;
  credential_generation: string;
  executor_id: string;
  registration_generation: string;
  root: string;
  persistent_root: string;
  persistent_executor?: string;
  login_mode: LoginMode;
  login?: LoginSettings;
  supported: string[];
  temporary: string[];
  persistent: string[];
  effective: string[];
  stopping_transfers: string[];
  fenced_terminal?: string[];
}
export interface GrantSubject {
  endpoint: string;
  channel_id: string;
  agent_id: string;
}
interface ReviewedSubject extends GrantSubject {
  executor_id: string;
  credential_generation: string;
}
export type ChannelGrantIntent =
  | (GrantSubject & { action: "inspect" })
  | (ReviewedSubject & {
      action: "login";
      mode: LoginMode;
      login?: LoginSettings;
    })
  | (ReviewedSubject & {
      action: "grant" | "revoke";
      lifetime: GrantLifetime;
      operation: string;
      target?: GrantTarget;
      root?: string;
      registration_generation?: string;
    });

function record(v: unknown): v is Record<string, unknown> {
  return !!v && typeof v === "object" && !Array.isArray(v);
}
function text(v: unknown, max = 1024): v is string {
  return typeof v === "string" && v.length <= max && !/\p{Cc}/u.test(v);
}
function only(v: Record<string, unknown>, keys: string[]) {
  return Object.keys(v).every((k) => keys.includes(k));
}
function target(v: unknown): v is GrantTarget {
  if (
    !record(v) ||
    !only(v, [
      "id",
      "name",
      "backend",
      "endpoint",
      "ssh_port",
      "ssh_host_key",
    ]) ||
    !isSavedChannelID(v.id) ||
    !text(v.name) ||
    !text(v.endpoint) ||
    !v.endpoint
  )
    return false;
  return v.backend === "serial"
    ? v.ssh_port === undefined && v.ssh_host_key === undefined
    : v.backend === "ssh" &&
        port(v.ssh_port) &&
        (v.ssh_host_key === undefined || fingerprint(v.ssh_host_key));
}
function fingerprint(v: unknown) {
  return typeof v === "string" && /^SHA256:[A-Za-z0-9+/]{43}$/.test(v);
}
function port(v: unknown) {
  return typeof v === "number" && Number.isInteger(v) && v >= 1 && v <= 65535;
}
function login(v: unknown): v is LoginSettings {
  return (
    record(v) &&
    only(v, [
      "endpoint",
      "port",
      "host_key",
      "client_key",
      "private_key",
      "known_hosts",
    ]) &&
    text(v.endpoint) &&
    !!v.endpoint &&
    port(v.port) &&
    fingerprint(v.host_key) &&
    fingerprint(v.client_key) &&
    text(v.private_key, 4096) &&
    !!v.private_key &&
    text(v.known_hosts, 4096) &&
    !!v.known_hosts
  );
}
function mode(v: unknown): v is LoginMode {
  return v === "manual" || v === "on-demand" || v === "persistent";
}
function agent(v: unknown) {
  return typeof v === "string" && /^CL-[a-f0-9]{32}$/.test(v);
}
function issuance(v: unknown) {
  return typeof v === "string" && /^[a-f0-9]{64}$/.test(v);
}
function operation(v: unknown): v is string {
  return (
    typeof v === "string" &&
    /^(terminal\.(read|write|exec|rsp|uboot)|file\.(serial|sftp|scp)\.(send|receive))$/.test(
      v,
    )
  );
}
function operations(v: unknown): v is string[] {
  return (
    Array.isArray(v) &&
    v.length <= 16 &&
    v.every(operation) &&
    new Set(v).size === v.length
  );
}

/** Validate the reviewed resource and bounded intent before privileged IPC dispatch. */
export function isChannelGrantIntent(v: unknown): v is ChannelGrantIntent {
  const base = ["endpoint", "channel_id", "agent_id", "action"];
  if (
    !record(v) ||
    !text(v.endpoint, 2048) ||
    !isSavedChannelID(v.channel_id) ||
    !agent(v.agent_id)
  )
    return false;
  if (v.action === "inspect") return only(v, base);
  base.push("executor_id", "credential_generation");
  if (!text(v.executor_id, 256) || !issuance(v.credential_generation))
    return false;
  if (v.action === "login")
    return (
      only(v, [...base, "mode", "login"]) &&
      mode(v.mode) &&
      (v.mode === "manual" ? v.login === undefined : login(v.login))
    );
  if (v.action !== "grant" && v.action !== "revoke") return false;
  if (
    !only(v, [
      ...base,
      "lifetime",
      "operation",
      "root",
      "target",
      "registration_generation",
    ])
  )
    return false;
  if (
    v.lifetime !== "temporary" &&
    v.lifetime !== "persistent" &&
    !(v.action === "revoke" && v.lifetime === "all")
  )
    return false;
  if (
    !operation(v.operation) &&
    !(v.action === "revoke" && v.operation === "all")
  )
    return false;
  if (v.action === "revoke")
    return (
      v.root === undefined &&
      v.target === undefined &&
      (v.registration_generation === undefined ||
        isRegistrationGeneration(v.registration_generation))
    );
  return (
    target(v.target) &&
    v.target.id === v.channel_id &&
    (v.lifetime === "temporary"
      ? isRegistrationGeneration(v.registration_generation)
      : v.registration_generation === undefined) &&
    (String(v.operation).startsWith("file.")
      ? text(v.root, 4096) && !!v.root
      : v.root === undefined)
  );
}

/** Only the Host supplies effective operations. An incomplete snapshot is unusable. */
export function isChannelGrantView(v: unknown): v is ChannelGrantView {
  return (
    record(v) &&
    target(v.channel) &&
    agent(v.agent_id) &&
    issuance(v.credential_generation) &&
    text(v.executor_id, 256) &&
    (v.registration_generation === "" ||
      isRegistrationGeneration(v.registration_generation)) &&
    text(v.root, 4096) &&
    text(v.persistent_root, 4096) &&
    (v.persistent_executor === undefined || text(v.persistent_executor, 256)) &&
    mode(v.login_mode) &&
    (v.login_mode === "manual" ? v.login === undefined : login(v.login)) &&
    operations(v.supported) &&
    operations(v.temporary) &&
    operations(v.persistent) &&
    operations(v.effective) &&
    (v.fenced_terminal === undefined || operations(v.fenced_terminal)) &&
    Array.isArray(v.stopping_transfers) &&
    v.stopping_transfers.length <= 4096 &&
    v.stopping_transfers.every((id) => text(id, 128))
  );
}
