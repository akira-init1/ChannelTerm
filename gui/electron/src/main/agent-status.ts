import type { AgentState } from "../shared/agents";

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
