import { lstat, stat, open } from "node:fs/promises";
import { homedir } from "node:os";
import { isAbsolute, join } from "node:path";
import type { AgentDifference, AgentState } from "../shared/agents";

export type Variables = {
  name: string;
  url: string;
  token_env: string;
  token: string;
};

export function argumentsFor(args: string[], vars: Variables) {
  const values = { ...vars, token_env_ref: "${" + vars.token_env + "}" };
  return args.map((arg) =>
    arg.replace(
      /\{\{(name|url|token_env|token_env_ref|token)\}\}/g,
      (_, key: keyof typeof values) => values[key],
    ),
  );
}

type Scalar = string | boolean | null;
type Match = Record<string, Scalar | Record<string, Scalar>>;

export interface RegistrationSpec {
  nameField: string;
  match: Match;
  bearerMatch?: Match;
  config?: {
    home: string[];
    directoryEnv: string;
    file: string;
    key: string;
  };
}

export type ProbeSpec = {
  format: "json" | "lines";
  rows?: string;
  match: Match;
  field: string;
  connected: string;
  authFailed: string;
  failed: string;
  errorField: string;
  exitCode?: number;
  startsOtherServers?: boolean;
};

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function field(value: unknown, path: string): unknown {
  for (const part of path.split("."))
    value =
      record(value) && Object.hasOwn(value, part) ? value[part] : undefined;
  return value;
}

function matchesScalar(value: unknown, expected: Scalar, vars: Variables) {
  const want =
    expected === "{{token_env}}" && !vars.token_env
      ? null
      : typeof expected === "string"
        ? argumentsFor([expected], vars)[0]
        : expected;
  return (value ?? null) === want;
}

function matches(value: unknown, expected: Match, vars: Variables) {
  return Object.entries(expected).every(([key, want]) => {
    const actual = field(value, key);
    if (!record(want)) return matchesScalar(actual, want, vars);
    return (
      record(actual) &&
      Object.keys(actual).length === Object.keys(want).length &&
      Object.entries(want).every(([name, item]) =>
        matchesScalar(field(actual, name), item, vars),
      )
    );
  });
}

type Registration = "available" | "registered" | "conflict" | "unknown";
export type RegistrationEntry = Record<string, unknown>;
type InspectEntry = (entry: RegistrationEntry) => void;

const transports = [
  "stdio",
  "http",
  "streamable-http",
  "streamable_http",
  "sse",
  "ws",
  "websocket",
];

function configTransport(entry: RegistrationEntry, spec: RegistrationSpec) {
  const nested = Object.hasOwn(spec.match, "transport.type");
  const source = nested ? field(entry, "transport") : entry;
  if (!record(source)) return;
  const { type, url, command } = source;
  if (
    (type !== undefined &&
      (typeof type !== "string" || !transports.includes(type))) ||
    (url !== undefined && typeof url !== "string") ||
    (command !== undefined && typeof command !== "string") ||
    (entry.enabled !== undefined && typeof entry.enabled !== "boolean")
  )
    return;
  if (
    type === "stdio" ||
    (type === undefined && typeof command === "string" && !url)
  )
    return typeof command === "string" && command.length > 0 && !url
      ? { type: "stdio", source }
      : undefined;
  if (typeof url !== "string" || !url || command !== undefined) return;
  for (const key of [
    "headers",
    "http_headers",
    "env_http_headers",
    "oauth",
    "auth",
  ]) {
    const value = source[key];
    if (value != null && !record(value)) return;
  }
  // Claude requires a type. Pi and configurable JSON clients can infer HTTP from the URL.
  if (type === undefined && (nested || typeof spec.match.type === "string"))
    return;
  return {
    type:
      type === undefined ||
      ["streamable-http", "streamable_http"].includes(type)
        ? "http"
        : String(type),
    source,
  };
}

function expectedMatch(spec: RegistrationSpec, vars: Variables) {
  return { ...spec.match, ...(vars.token_env ? spec.bearerMatch : undefined) };
}

function registrationEntry(
  entry: unknown,
  spec: RegistrationSpec,
  vars: Variables,
  inspect?: InspectEntry,
): Registration {
  if (!record(entry)) return "unknown";
  const expected = expectedMatch(spec, vars);
  if (matches(entry, expected, vars)) return "registered";
  if (
    (spec.config || Object.hasOwn(spec.match, "transport.type")) &&
    !configTransport(entry, spec)
  )
    return "unknown";
  inspect?.(entry);
  return "conflict";
}

export function registration(
  output: string,
  spec: RegistrationSpec,
  vars: Variables,
  inspect?: InspectEntry,
): Registration {
  const rows: unknown = JSON.parse(output);
  if (
    !Array.isArray(rows) ||
    !rows.every((row) => typeof field(row, spec.nameField) === "string")
  )
    return "unknown";
  const named = rows.filter((row) => field(row, spec.nameField) === vars.name);
  if (!named.length) return "available";
  return named.length === 1
    ? registrationEntry(named[0], spec, vars, inspect)
    : "unknown";
}

// Read the same user scope as the CLI mutation without running a health check.
export async function configRegistration(
  spec: RegistrationSpec,
  vars: Variables,
  env = process.env,
  home = homedir(),
  inspect?: InspectEntry,
): Promise<Registration> {
  const config = spec.config;
  if (!config) return "unknown";
  const directory = env[config.directoryEnv];
  if (directory && !isAbsolute(directory)) return "unknown";
  const path = directory
    ? join(directory, config.file)
    : join(home, ...config.home);
  const maxBytes = 4 * 1024 * 1024;
  const entry = await lstat(path).catch((error: unknown) => {
    if (record(error) && error.code === "ENOENT") return undefined;
    throw error;
  });
  if (!entry) return "available";
  const meta = entry.isSymbolicLink() ? await stat(path) : entry;
  if (!meta.isFile() || meta.size > maxBytes) return "unknown";
  const file = await open(path, "r");
  try {
    const buffer = Buffer.alloc(meta.size + 1);
    const { bytesRead } = await file.read(buffer);
    if (bytesRead !== meta.size) return "unknown";
    const value: unknown = JSON.parse(buffer.toString("utf8", 0, bytesRead));
    if (!record(value)) return "unknown";
    if (!Object.hasOwn(value, config.key)) return "available";
    const servers = value[config.key];
    if (!record(servers)) return "unknown";
    return Object.hasOwn(servers, vars.name)
      ? registrationEntry(servers[vars.name], spec, vars, inspect)
      : "available";
  } finally {
    await file.close();
  }
}

function displayEndpoint(value: unknown, token: string) {
  if (typeof value !== "string") return null;
  try {
    const url = new URL(value);
    if (
      !["http:", "https:", "ws:", "wss:"].includes(url.protocol) ||
      (token && url.origin.includes(token))
    )
      return "redacted";
    return (
      url.origin +
      (url.pathname === "/mcp" ? "/mcp" : url.pathname === "/" ? "/" : "/…")
    );
  } catch {
    return "redacted";
  }
}

function authentication(source: RegistrationEntry, token: string) {
  const headers = source.headers ?? source.http_headers;
  const authorization = record(headers)
    ? Object.entries(headers).find(
        ([key]) => key.toLowerCase() === "authorization",
      )?.[1]
    : undefined;
  const variable =
    source.bearer_token_env_var ??
    (typeof authorization === "string"
      ? /^Bearer \$\{([A-Za-z_][A-Za-z0-9_]{0,63})\}$/i.exec(authorization)?.[1]
      : undefined);
  if (variable !== undefined && variable !== null)
    return {
      mode: "bearer-env",
      variable:
        typeof variable === "string" &&
        /^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(variable) &&
        !(token && variable.includes(token))
          ? variable
          : "redacted",
    };
  if (authorization !== undefined)
    return {
      mode:
        typeof authorization === "string" && /^Bearer /i.test(authorization)
          ? "bearer-header"
          : "headers",
      variable: null,
    };
  if (headers || source.env_http_headers || source.http_headers_helper)
    return { mode: "headers", variable: null };
  if (source.oauth || source.auth)
    return { mode: "configured", variable: null };
  return { mode: "none", variable: null };
}

/** Project parsed configuration to public fields and compare the original values in Main. */
export function configurationDifferences(
  entry: RegistrationEntry,
  spec: RegistrationSpec,
  vars: Variables,
): AgentDifference[] | undefined {
  const current = configTransport(entry, spec);
  if (!current) return;
  const auth = authentication(current.source, vars.token);
  const expected = expectedMatch(spec, vars);
  const mode = !vars.token_env
    ? "none"
    : JSON.stringify(expected).includes("{{token}}")
      ? "bearer-header"
      : "bearer-env";
  const variable = mode === "bearer-env" ? vars.token_env : null;
  const rows = [
    { field: "name", current: vars.name, target: vars.name, changed: false },
    {
      field: "endpoint",
      current: displayEndpoint(current.source.url, vars.token),
      target: vars.url,
      changed: current.source.url !== vars.url,
    },
    {
      field: "transport",
      current: current.type,
      target: "http",
      changed: current.type !== "http",
    },
    {
      field: "auth",
      current: auth.mode,
      target: mode,
      changed: auth.mode !== mode,
    },
    {
      field: "variable",
      current: auth.variable,
      target: variable,
      changed: auth.variable !== variable,
    },
  ];
  for (const [key, want] of Object.entries(expected)) {
    if (key === "url" || key.endsWith(".url")) continue;
    if (current.type !== "http" && (key === "type" || key === "transport.type"))
      continue;
    if (matches(entry, { [key]: want }, vars)) continue;
    const actual = field(entry, key);
    const describe = (value: unknown) =>
      value == null
        ? null
        : value === true
          ? "enabled"
          : value === false
            ? "disabled"
            : "configured";
    rows.push({
      field: key,
      current: describe(actual),
      target: describe(want),
      changed: true,
    });
  }
  return rows;
}

export function connectionStatus(
  output: string,
  spec: ProbeSpec,
  vars: Variables,
): AgentState {
  let result: unknown;
  if (spec.format === "json") {
    const rows = spec.rows ? field(JSON.parse(output), spec.rows) : undefined;
    if (!Array.isArray(rows)) return "connectionUnknown";
    const named = rows.filter((row) => field(row, "name") === vars.name);
    if (named.length !== 1) return "connectionUnknown";
    result = named[0];
  } else {
    const [name, ...lines] = output.trim().split(/\r?\n/);
    if (name !== vars.name + ":") return "connectionUnknown";
    const fields = new Map<string, string>();
    for (const line of lines) {
      const pair = /^  ([A-Za-z]+): (.*)$/.exec(line);
      const [, key, value] = pair ?? [];
      if (!key || value === undefined) continue;
      if (fields.has(key)) return "connectionUnknown";
      fields.set(key, value);
    }
    result = Object.fromEntries(fields);
  }
  if (!matches(result, spec.match, vars)) return "connectionUnknown";
  const state = field(result, spec.field);
  if (typeof state !== "string") return "connectionUnknown";
  const status =
    spec.format === "lines" ? state.replace(/^[^\p{L}\p{N}]+/u, "") : state;
  if (status === spec.connected) return "connected";
  if (status === spec.authFailed) return "authFailed";
  if (status === spec.failed) {
    const detail = field(result, spec.errorField);
    if (
      typeof detail === "string" &&
      (detail === "MCP server requires authentication" ||
        /\b(?:HTTP\s+|status(?: code)?[ :]+)40[13]\b/i.test(detail))
    )
      return "authFailed";
    return "connectionFailed";
  }
  return "connectionUnknown";
}
