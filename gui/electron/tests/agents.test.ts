import assert from "node:assert/strict";
import test from "node:test";
import {
  cp,
  mkdir,
  mkdtemp,
  rm,
  writeFile,
  readFile,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { AgentManager, type AgentDefinition } from "../src/main/agents";
import {
  registration,
  configRegistration,
  configurationDifferences,
  connectionStatus,
  argumentsFor,
} from "../src/main/agent-status";
import { findAgent, mergeAgentPath, runAgent } from "../src/main/agent-cli";
import { persistentToken, tokenVariable } from "../src/main/agent-environment";
import {
  agentPrimaryAction,
  isAgentRequest,
  type AgentRow,
} from "../src/shared/agents";
import { agentGuide } from "../src/main/agent-guides";
import { AgentCredentialImages } from "../src/main/agent-credential-image";

const moduleURL = new URL("../scripts/agent-registry.mjs", import.meta.url);
const {
  loadRegistry,
  safeLogo,
}: {
  loadRegistry: (
    root: string,
  ) => Promise<{ agents: AgentDefinition[]; defaultLogo: string }>;
  safeLogo: (svg: string) => boolean;
} = await import(moduleURL.href);
const registry = await loadRegistry("agents");
const spec = registry.agents.find((row) => row.id === "codex")!;
const target = {
  endpoint: "http://127.0.0.1:37099/mcp",
  token: "test-only-secret",
  valid: () => true,
};
const vars = {
  name: "channelterm",
  url: target.endpoint,
  token_env: tokenVariable(target.endpoint),
  token: target.token,
};
const match = {
  name: vars.name,
  enabled: true,
  transport: {
    type: "streamable_http",
    url: vars.url,
    bearer_token_env_var: vars.token_env,
  },
};
const binary = { file: "unused", prefix: [] };
const claude = registry.agents.find((row) => row.id === "claude-code")!;
const pi = registry.agents.find((row) => row.id === "pi")!;
const opencode = registry.agents.find((row) => row.id === "opencode")!;

test("every agent state exposes an actionable primary control", () => {
  const row: AgentRow = {
    id: "codex",
    name: "Codex",
    executable: "codex",
    logo: "",
    installed: true,
    manualSelection: false,
    registered: false,
    canRegister: true,
    canRemove: true,
    canCheck: true,
    state: "available",
  };
  const actions = {
    absent: "choose",
    available: "prepareRegister",
    registered: "prepareRemove",
    conflict: "conflict",
    manual: "guide",
    detectionFailed: "retry",
    unknown: "retry",
    failed: "details",
    connected: "prepareRemove",
    authFailed: "prepareCheck",
    connectionFailed: "prepareCheck",
    connectionUnknown: "prepareCheck",
    incompatible: "choose",
    credential: "prepareRegister",
  } as const;
  for (const [state, action] of Object.entries(actions))
    assert.equal(
      agentPrimaryAction({ ...row, state: state as AgentRow["state"] }).action,
      action,
    );
  assert.equal(
    agentPrimaryAction({ ...row, state: "credential", canRegister: false })
      .action,
    "host",
  );
});

test("conflict previews project known fields without exposing credentials, commands or URL secrets", () => {
  const entry = {
    ...match,
    enabled: false,
    transport: {
      type: "streamable_http",
      url: "http://user:password@127.0.0.1:9876/path-secret?key=query-secret",
      http_headers: { Authorization: "Bearer header-secret" },
    },
  };
  const diff = configurationDifferences(entry, spec.status!, vars)!;
  assert.equal(
    diff.find((field) => field.field === "endpoint")?.current,
    "http://127.0.0.1:9876/…",
  );
  assert.equal(
    diff.find((field) => field.field === "auth")?.current,
    "bearer-header",
  );
  assert.equal(
    diff.find((field) => field.field === "variable")?.target,
    vars.token_env,
  );
  assert.ok(diff.some((field) => field.field === "enabled" && field.changed));
  assert.doesNotMatch(
    JSON.stringify(diff),
    /password|path-secret|query-secret|header-secret/,
  );
  assert.equal(
    registration(
      JSON.stringify([{ name: vars.name, transport: [] }]),
      spec.status!,
      vars,
    ),
    "unknown",
  );
});

test("conflict updates only use a reviewed in-place CLI and stop if the saved entry changed", async () => {
  let existing = {
    ...match,
    transport: { ...match.transport, url: "http://127.0.0.1:31337/mcp" },
  };
  const writes: string[][] = [];
  const manager = new AgentManager(
    [spec],
    async () => binary,
    async (_binary, args) => {
      if (args.includes("--version")) return "1.2.3";
      if (args.includes("--help")) return spec.capabilityIncludes!.join(" ");
      if (args.includes("list")) return JSON.stringify([existing]);
      writes.push(args);
      existing = match;
      return "";
    },
    async () => true,
    undefined,
    async () => "",
  );
  const review = await manager.conflict(spec, target);
  assert.ok(review?.fingerprint);
  const stale = await manager.change(
    spec,
    "replace",
    target,
    async () => {
      existing = { ...existing, enabled: false };
      return true;
    },
    review.fingerprint,
  );
  assert.equal(stale.failure, "changed");
  assert.deepEqual(writes, []);
  assert.equal(
    (await manager.conflict({ ...spec, replaceInPlace: false }, target))
      ?.fingerprint,
    undefined,
  );
  const current = await manager.conflict(spec, target);
  assert.equal(
    (
      await manager.change(
        spec,
        "replace",
        target,
        async () => true,
        current?.fingerprint,
      )
    ).state,
    "registered",
  );
  assert.deepEqual(writes, [argumentsFor(spec.commands.registerBearer!, vars)]);
});

test("manual guide uses the known config shape for the installed version and keeps tokens out", async () => {
  const file = join(tmpdir(), "ct-opencode-fixture.jsonc");
  const guide = opencode.guide!;
  const v1 = await agentGuide(guide, "1.15.1", vars, { OPENCODE_CONFIG: file });
  const v2 = await agentGuide(
    guide,
    "2.0.0",
    { ...vars, token_env: "" },
    { OPENCODE_CONFIG: file },
  );
  assert.equal(v1.display.file, file);
  assert.equal(v1.display.reason, "interactive");
  assert.match(v1.docs, /\/v1\//);
  assert.equal(
    JSON.parse(v1.display.config!).mcp.channelterm.headers.Authorization,
    `Bearer {env:${vars.token_env}}`,
  );
  assert.ok(!JSON.stringify(v1).includes(vars.token));
  assert.deepEqual(JSON.parse(v2.display.config!).mcp.servers.channelterm, {
    type: "remote",
    url: vars.url,
    oauth: false,
  });
  assert.equal(
    (await agentGuide(guide, "3.0.0", vars)).display.config,
    undefined,
  );
});

test("credential images are single-use and only served as an image for a valid window", async () => {
  const images = new AgentCredentialImages();
  let valid = true;
  const secret = "sample<&>token";
  const url = images.reveal(4, secret, () => valid);
  assert.ok(!url.includes(secret));
  assert.equal(images.response(new Request(url)).status, 403);
  const image = (address: string) =>
    images.response(
      new Request(address, { headers: { "sec-fetch-dest": "image" } }),
    );
  const response = image(url);
  assert.equal(response.headers.get("Cache-Control"), "no-store");
  assert.equal(response.headers.get("Access-Control-Allow-Origin"), null);
  assert.match(await response.text(), /sample&lt;&amp;&gt;token/);
  assert.equal(image(url).status, 404);
  const cancelled = images.reveal(4, secret, () => valid);
  valid = false;
  assert.equal(image(cancelled).status, 404);
  const closed = images.reveal(4, secret, () => true);
  images.hide(4);
  assert.equal(image(closed).status, 404);
});

test("registry validates directory manifests, embeds safe SVG and falls back for missing or active artwork", async (t) => {
  const root = await mkdtemp(join(tmpdir(), "ct-registry-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp("agents", root, { recursive: true });
  const other = join(root, "example");
  await cp(join(root, "codex"), other, { recursive: true });
  const path = join(other, "agent.json");
  const entry = {
    ...JSON.parse(await readFile(path, "utf8")),
    id: "example",
    logo: "logo.svg",
  };
  const update = (edits: Record<string, unknown>) =>
    writeFile(path, JSON.stringify({ ...entry, ...edits }));
  await update({});
  const logo = async () =>
    (await loadRegistry(root)).agents.find((agent) => agent.id === "example")!
      .logo;
  assert.equal(await logo(), registry.defaultLogo);
  for (const svg of [
    '<svg onload="alert(1)"></svg>',
    '<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>',
    '<svg xmlns="http://www.w3.org/2000/svg"><image href="file:///secret"/></svg>',
  ]) {
    assert.equal(safeLogo(svg), false);
    await writeFile(join(other, "logo.svg"), svg);
    assert.equal(await logo(), registry.defaultLogo);
  }
  await writeFile(
    join(other, "logo.svg"),
    '<svg viewBox="0 0 1 1"><circle r="1" fill="#fff"/></svg>',
  );
  assert.notEqual(await logo(), registry.defaultLogo);
  for (const invalid of [
    { logo: "../default.svg" },
    { id: "codex" },
    { executable: "../other" },
    { commands: { ...entry.commands, version: "codex --version" } },
    { commands: { ...entry.commands, status: ["{{other}}"] } },
    { commands: { ...entry.commands, version: ["{{token}}"] } },
  ]) {
    await update(invalid);
    await assert.rejects(() => loadRegistry(root));
  }
});

test("IPC admits only a known action and ID, and command templates preserve one argument", () => {
  const request = {
    id: "codex",
    action: "register",
    endpoint: target.endpoint,
  };
  assert.ok(isAgentRequest(request));
  assert.ok(isAgentRequest({ ...request, action: "viewPath" }));
  assert.ok(isAgentRequest({ ...request, action: "restorePath" }));
  for (const value of [
    { ...request, path: "x" },
    { ...request, action: ["remove"] },
    { ...request, id: "../codex" },
    { ...request, action: "spawn" },
  ])
    assert.equal(isAgentRequest(value), false);
  assert.deepEqual(
    argumentsFor(["{{name}}", "{{url}}", "Bearer {{token}}", "{{token_env}}"], {
      ...vars,
      token: "a b&c",
    }),
    ["channelterm", vars.url, "Bearer a b&c", vars.token_env],
  );
});

test("a rescan uses the current PATH and preserves a manual selection until it is restored", async () => {
  let path = "";
  let manualAvailable = true;
  let reads = 0;
  const selected = "/chosen/codex";
  const entry = "/new/bin/codex";
  const manager = new AgentManager(
    [spec],
    async (_name, selection, searchPath) => {
      if (selection)
        return manualAvailable ? { ...binary, entry: selection } : undefined;
      return searchPath === "/new/bin" ? { ...binary, entry } : undefined;
    },
    async (_binary, args) => {
      if (args.includes("--version")) return "1.2.3";
      if (args.includes("--help")) return spec.capabilityIncludes!.join(" ");
      if (args.includes("list")) return "[]";
      assert.fail("Unexpected agent mutation");
    },
    undefined,
    undefined,
    async () => {
      reads++;
      return path;
    },
  );
  assert.equal((await manager.detect(target))[0]?.state, "absent");
  path = "/new/bin";
  const [automatic] = await manager.detect(target);
  assert.equal(automatic?.state, "available");
  assert.equal(automatic?.manualSelection, false);
  assert.ok(!JSON.stringify(automatic).includes(entry));
  assert.equal(reads, 2);
  assert.equal(await manager.executablePath(spec), entry);
  await assert.rejects(() => manager.select(spec, selected, () => false));
  assert.equal(await manager.executablePath(spec), entry);
  await manager.select(spec, selected);
  assert.equal((await manager.detect(target))[0]?.manualSelection, true);
  manualAvailable = false;
  assert.equal((await manager.detect(target))[0]?.state, "absent");
  assert.equal(await manager.executablePath(spec), selected);
  manager.restorePath(spec);
  assert.equal(await manager.executablePath(spec), entry);
  assert.equal((await manager.detect(target))[0]?.manualSelection, false);
});

test("PATH refresh prefers configured paths and retains unique process paths", () => {
  const system = join(tmpdir(), "ct-system-bin");
  const user = join(tmpdir(), "ct-new-user-bin");
  const inherited = join(tmpdir(), "ct-session-bin");
  assert.equal(
    mergeAgentPath(
      [`"${system}"`, user].join(delimiter),
      [inherited, system, "relative"].join(delimiter),
    ),
    [system, user, inherited].join(delimiter),
  );
});
test("registration distinguishes a missing entry, a matching HTTP entry, malformed lists and conflicting authentication", () => {
  const state = (rows: unknown) =>
    registration(JSON.stringify(rows), spec.status!, vars);
  assert.equal(state([]), "available");
  assert.equal(state([match]), "registered");
  assert.equal(state([{}]), "unknown");
  assert.equal(state({}), "unknown");
  assert.equal(state([match, match]), "unknown");
  for (const change of [
    { url: "http://127.0.0.1:9/mcp" },
    { bearer_token_env_var: "OTHER" },
    { http_headers: { Authorization: "private" } },
  ])
    assert.equal(
      state([{ ...match, transport: { ...match.transport, ...change } }]),
      "conflict",
    );
  assert.equal(
    state([{ ...match, transport: { type: "stdio", command: "fixture" } }]),
    "conflict",
  );
  assert.equal(state([{ ...match, transport: { type: "stdio" } }]), "unknown");
});

test("built-in agent templates keep authentication references literal and mutate only user scope", () => {
  assert.deepEqual(registry.agents.map((agent) => agent.id).sort(), [
    "claude-code",
    "codex",
    "opencode",
    "pi",
  ]);
  assert.deepEqual(argumentsFor(claude.commands.registerBearer!, vars), [
    "mcp",
    "add",
    "--transport",
    "http",
    "--scope",
    "user",
    "--header",
    `Authorization: Bearer \${${vars.token_env}}`,
    "--",
    vars.name,
    vars.url,
  ]);
  assert.deepEqual(argumentsFor(claude.commands.remove!, vars), [
    "mcp",
    "remove",
    "--scope",
    "user",
    vars.name,
  ]);
  assert.deepEqual(argumentsFor(pi.commands.registerBearer!, vars), [
    "mcp",
    "add",
    vars.name,
    "--url",
    vars.url,
    "--bearer-token-env-var",
    vars.token_env,
  ]);
  assert.deepEqual(argumentsFor(pi.commands.remove!, vars), [
    "mcp",
    "remove",
    vars.name,
  ]);
  assert.deepEqual(opencode.operations, []);
  assert.notEqual(opencode.logo, registry.defaultLogo);
  assert.notEqual(pi.logo, registry.defaultLogo);
});

test("user configuration inspection detects conflicts without launching health probes or exposing headers", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "ct-agent-config-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  for (const agent of [claude, pi]) {
    const status = agent.status!;
    const { directoryEnv, file } = status.config!;
    const env = { [directoryEnv]: dir };
    const path = join(dir, file);
    const read = () => configRegistration(status, vars, env);
    assert.equal(await read(), "available");
    const entry = {
      ...(agent === claude ? { type: "http" } : {}),
      url: vars.url,
      headers: { Authorization: `Bearer \${${vars.token_env}}` },
    };
    const write = (value: unknown) =>
      writeFile(path, JSON.stringify({ mcpServers: value }));
    await write({ other: { command: "unused" } });
    assert.equal(await read(), "available");
    await write({ [vars.name]: entry });
    assert.equal(await read(), "registered");
    await write({
      [vars.name]: {
        ...entry,
        headers: { ...entry.headers, "X-Other": target.token },
      },
    });
    assert.equal(await read(), "conflict");
    await write({ [vars.name]: null });
    assert.equal(await read(), "unknown");
    await write(null);
    assert.equal(await read(), "unknown");
    await writeFile(path, "{");
    await assert.rejects(read);
    assert.equal(
      await configRegistration(status, vars, { [directoryEnv]: "relative" }),
      "unknown",
    );
  }
});

test("explicit health checks distinguish connection, authentication, failure and unknown status", async () => {
  const claudeOutput = (state: string, issue = "", url = vars.url) =>
    `channelterm:\n  Scope: User config (available in all your projects)\n  Status: ${state}\n${issue}  Type: http\n  URL: ${url}\n`;
  assert.equal(
    connectionStatus(claudeOutput("✔ Connected"), claude.probe!, vars),
    "connected",
  );
  assert.equal(
    connectionStatus(
      claudeOutput("✘ Failed to connect", "  Issue: HTTP 401 Unauthorized\n"),
      claude.probe!,
      vars,
    ),
    "authFailed",
  );
  assert.equal(
    connectionStatus(claudeOutput("✘ Failed to connect"), claude.probe!, vars),
    "connectionFailed",
  );
  assert.equal(
    connectionStatus(
      claudeOutput("✔ Connected", "", "http://localhost:1/mcp"),
      claude.probe!,
      vars,
    ),
    "connectionUnknown",
  );
  const statuses = (state: string, error?: string) =>
    JSON.stringify({
      servers: [
        { name: "other", state: "failed" },
        {
          name: vars.name,
          transport: vars.url,
          scope: "global",
          enabled: true,
          state,
          error,
        },
      ],
      errors: [],
    });
  assert.equal(
    connectionStatus(statuses("connected"), pi.probe!, vars),
    "connected",
  );
  assert.equal(
    connectionStatus(statuses("needs-auth"), pi.probe!, vars),
    "authFailed",
  );
  assert.equal(
    connectionStatus(
      statuses("failed", "MCP server requires authentication"),
      pi.probe!,
      vars,
    ),
    "authFailed",
  );
  assert.equal(
    connectionStatus(statuses("unrecognized"), pi.probe!, vars),
    "connectionUnknown",
  );
  const executables: string[][] = [];
  const manager = new AgentManager(
    [pi, opencode],
    async () => binary,
    async (_bin, args, _signal, _env, probe) => {
      if (args.includes("--version")) return "1.7.0";
      if (args.includes("--help"))
        return [
          ...pi.capabilityIncludes!,
          ...opencode.capabilityIncludes!,
        ].join("\n");
      executables.push(args);
      assert.deepEqual(probe, {
        credential: { name: vars.token_env, token: vars.token },
        exitCode: 1,
      });
      return statuses("connected");
    },
    async () => true,
    async () => "registered",
  );
  const rows = await manager.detect(target);
  assert.equal(rows.find((row) => row.id === pi.id)?.state, "registered");
  assert.equal(rows.find((row) => row.id === opencode.id)?.state, "manual");
  await manager.change(pi, "check", target, async () => false);
  assert.deepEqual(executables, []);
  const checked = await manager.change(
    pi,
    "check",
    target,
    async (detail) => detail.startsOtherServers === true,
  );
  assert.deepEqual(executables, [["mcp", "list", "--json"]]);
  assert.equal(checked.state, "connected");
  assert.equal(checked.registered, true);
  assert.ok(!JSON.stringify(checked).includes(vars.token));
});

function fixture() {
  let rows: unknown[] = [];
  let persisted = false;
  let fail = false;
  let help = "--url --bearer-token-env-var";
  const writes: string[][] = [];
  const manager = new AgentManager(
    [spec],
    async () => binary,
    async (_binary, args) => {
      if (args.includes("--version")) return "example-cli 1.2.3";
      if (args.includes("--help")) return help;
      if (args.includes("list")) return JSON.stringify(rows);
      writes.push(args);
      if (fail) throw Error(target.token);
      rows = args.includes("remove") ? [] : [match];
      return "";
    },
    async (_name, _token, save) => {
      if (save) persisted = true;
      return persisted;
    },
  );
  return {
    manager,
    writes,
    setRows: (value: unknown[]) => {
      rows = value;
    },
    expire: () => {
      persisted = false;
    },
    fail: () => {
      fail = true;
    },
    older: () => {
      help = "--url";
    },
    persisted: () => persisted,
  };
}
test("detect and cancelled registration are read only; consent uses environment reference; duplicates, conflicts and stale requests are preserved", async () => {
  const f = fixture();
  assert.equal((await f.manager.detect(target))[0]?.state, "available");
  await f.manager.change(spec, "register", target, async () => false);
  assert.deepEqual(f.writes, []);
  assert.equal(f.persisted(), false);
  const registered = await f.manager.change(
    spec,
    "register",
    target,
    async (detail) => detail.persist && !detail.header,
  );
  assert.equal(registered.state, "registered");
  assert.equal(f.writes.length, 1);
  assert.ok(!JSON.stringify([registered, f.writes]).includes(target.token));
  await f.manager.change(spec, "register", target, async () => assert.fail());
  f.expire();
  assert.equal((await f.manager.detect(target))[0]?.state, "credential");
  await f.manager.change(spec, "register", target, async () => true);
  assert.equal(f.writes.length, 1);
  assert.equal(
    (await f.manager.change(spec, "remove", target, async () => true)).state,
    "available",
  );
  let valid = true;
  await assert.rejects(() =>
    f.manager.change(
      spec,
      "register",
      { ...target, valid: () => valid },
      async () => {
        valid = false;
        return true;
      },
    ),
  );
  const conflict = await f.manager.change(
    spec,
    "register",
    target,
    async () => {
      f.setRows([{ ...match, enabled: false }]);
      return true;
    },
  );
  assert.equal(conflict.state, "conflict");
  assert.equal(f.writes.length, 2);
  assert.equal(
    (await f.manager.change(spec, "remove", target, async () => assert.fail()))
      .canRemove,
    false,
  );
});
test("unsupported, offline, absent and failed CLI operations give safe actionable states", async () => {
  const f = fixture();
  const [offline] = await f.manager.detect({ ...target, token: undefined });
  assert.equal(offline?.state, "credential");
  assert.equal(offline?.canRegister, false);
  f.fail();
  const failed = await f.manager.change(
    spec,
    "register",
    target,
    async () => true,
  );
  assert.equal(failed.state, "failed");
  assert.ok(!JSON.stringify(failed).includes(target.token));
  f.older();
  assert.equal((await f.manager.detect(target))[0]?.state, "incompatible");
  const missing = new AgentManager([spec], async () => undefined);
  assert.equal((await missing.detect(target))[0]?.state, "absent");
  await assert.rejects(() => missing.select(spec, "unavailable"));
  assert.throws(() => missing.definition("outside"));
});
test("plain and header registration follow the declared authentication contract", async () => {
  for (const plain of [true, false]) {
    const agent: AgentDefinition = plain
      ? spec
      : {
          ...spec,
          auth: ["bearer-header"],
          commands: {
            ...spec.commands,
            registerBearer: ["add", "{{name}}", "{{url}}", "Bearer {{token}}"],
          },
          status: {
            nameField: "name",
            match: { url: "{{url}}", header: "Bearer {{token}}" },
          },
        };
    let rows: unknown[] = [];
    let mutation: string[] = [];
    const manager = new AgentManager(
      [agent],
      async () => binary,
      async (_binary, args) => {
        if (args.includes("--version")) return "1.2.3";
        if (args.includes("--help")) return "--url --bearer-token-env-var";
        if (args.includes("list")) return JSON.stringify(rows);
        mutation = args;
        rows = plain
          ? [
              {
                ...match,
                transport: { ...match.transport, bearer_token_env_var: null },
              },
            ]
          : [
              {
                name: "channelterm",
                url: target.endpoint,
                header: "Bearer " + target.token,
              },
            ];
        return "";
      },
      async () => assert.fail("unexpected persistence"),
    );
    const row = await manager.change(
      agent,
      "register",
      plain ? { ...target, token: undefined, authentication: "none" } : target,
      async (detail) => !detail.persist && detail.header === !plain,
    );
    assert.equal(row.state, "registered");
    assert.deepEqual(
      mutation,
      plain
        ? ["mcp", "add", "channelterm", "--url", target.endpoint]
        : ["add", "channelterm", target.endpoint, "Bearer " + target.token],
    );
    assert.ok(!JSON.stringify(row).includes(target.token));
  }
});
test("discovery limits parallel probes and puts installed agents first", async () => {
  const definitions = ["missing", "zeta", "alpha", "beta"].map((id) => ({
    ...spec,
    id,
    name: id,
    executable: id,
  }));
  let active = 0,
    peak = 0;
  const manager = new AgentManager(
    definitions,
    async (name) => (name === "missing" ? undefined : binary),
    async (_binary, args) => {
      active++;
      peak = Math.max(peak, active);
      await new Promise((resolve) => setTimeout(resolve, 5));
      active--;
      if (args.includes("--version")) return "1.2.3";
      if (args.includes("--help")) return "--url --bearer-token-env-var";
      return "[]";
    },
  );
  const rows = await manager.detect(target);
  assert.deepEqual(
    rows.map((row) => row.id),
    ["alpha", "beta", "zeta", "missing"],
  );
  assert.equal(peak, 2);
});
test(
  "shell persistence preserves the selected login profile, rotates the private file and is idempotent",
  { skip: process.platform === "win32" },
  async (t) => {
    const home = await mkdtemp(join(tmpdir(), "ct-agent-env-"));
    t.after(() => rm(home, { force: true, recursive: true }));
    const env = { SHELL: "/bin/bash" };
    const name = vars.token_env;
    await writeFile(join(home, ".profile"), "# existing profile\n");
    assert.equal(
      await persistentToken(name, target.token, false, home, env),
      false,
    );
    assert.equal(
      await persistentToken(name, target.token, true, home, env),
      true,
    );
    assert.equal(
      await persistentToken(name, "rotated-test-value", true, home, env),
      true,
    );
    const profile = await readFile(join(home, ".profile"), "utf8");
    assert.ok(profile.startsWith("# existing profile\n"));
    assert.ok(!profile.includes(target.token));
    assert.equal(profile.split("export ").length, 2);
    assert.equal(
      await persistentToken(name, target.token, false, home, env),
      false,
    );
    assert.ok(
      await persistentToken(name, "rotated-test-value", false, home, env),
    );
  },
);
test(
  "Windows reads durable user environment without installing a credential",
  { skip: process.platform !== "win32" },
  async () => {
    assert.equal(
      await persistentToken(
        tokenVariable("http://127.0.0.1:1/disposable-test"),
        "test-only-sentinel",
        false,
      ),
      false,
    );
  },
);
test("command output errors are sanitized and agent probes never inherit Host credentials", async () => {
  const node = { file: process.execPath, prefix: [] };
  const abort = new AbortController();
  const pending = runAgent(
    node,
    ["-e", "setInterval(()=>{},1000)"],
    abort.signal,
  );
  abort.abort();
  await assert.rejects(pending, { message: "Agent command failed." });
  await assert.rejects(
    () => runAgent(node, ["-e", "process.stdout.write('x'.repeat(300000))"]),
    { message: "Agent command failed." },
  );
  const env = {
    ...process.env,
    CHANNELTERM_HTTP_AUTH_TOKEN: target.token,
    [vars.token_env]: target.token,
  };
  assert.equal(
    await runAgent(
      node,
      [
        "-e",
        "process.stdout.write(String(Object.keys(process.env).some(k=>/^CHANNELTERM_(HTTP_AUTH_TOKEN|AGENT_)/i.test(k))))",
      ],
      undefined,
      env,
    ),
    "false",
  );
  await assert.rejects(
    () => runAgent(node, ["-e", "console.error('private');process.exit(1)"]),
    { message: "Agent command failed." },
  );
  assert.equal(
    await runAgent(
      node,
      [
        "-e",
        `process.stdout.write(String(process.env.${vars.token_env} === 'fixture-credential' && !process.env.CHANNELTERM_HTTP_AUTH_TOKEN && !process.env.CHANNELTERM_AGENT_OTHER)); process.exitCode = 1;`,
      ],
      undefined,
      { ...env, CHANNELTERM_AGENT_OTHER: "unrelated" },
      {
        credential: { name: vars.token_env, token: "fixture-credential" },
        exitCode: 1,
      },
    ),
    "true",
  );
});

test(
  "Windows discovers local Node shims and global native shims without invoking cmd.exe",
  { skip: process.platform !== "win32" },
  async (t) => {
    const root = await mkdtemp(join(tmpdir(), "ct-agent-shim-"));
    t.after(() => rm(root, { recursive: true, force: true }));
    const modules = join(root, "node_modules");
    const local = join(modules, ".bin");
    const pkg = join(modules, "example");
    await mkdir(local, { recursive: true });
    await mkdir(pkg);
    const script = join(pkg, "cli.js");
    const native = join(pkg, "example.exe");
    await writeFile(script, "");
    await writeFile(native, "");
    const localShim = join(local, "example.cmd");
    const globalShim = join(root, "example.cmd");
    await writeFile(localShim, '"%_prog%" "%dp0%\\..\\example\\cli.js" %*\n');
    await writeFile(
      globalShim,
      '"%dp0%\\node_modules\\example\\example.exe" %*\n',
    );
    assert.deepEqual((await findAgent("example", localShim))?.prefix, [script]);
    assert.deepEqual(await findAgent("example", globalShim), {
      file: native,
      prefix: [],
      entry: globalShim,
      searchPath: process.env.PATH ?? "",
    });
    assert.equal(
      (await findAgent("example", undefined, root))?.entry,
      globalShim,
    );
    await writeFile(globalShim, '"%dp0%\\..\\example\\cli.js" %*\n');
    assert.equal(await findAgent("example", globalShim), undefined);
  },
);

test(
  "POSIX PATH finds executable npm symlinks with the registry name",
  { skip: process.platform === "win32" },
  async (t) => {
    const root = await mkdtemp(join(tmpdir(), "ct-agent-posix-"));
    t.after(() => rm(root, { recursive: true, force: true }));
    const bin = join(root, "node_modules", ".bin");
    await mkdir(bin, { recursive: true });
    const js = join(root, "cli.js");
    await writeFile(js, "#!/usr/bin/env node\nconsole.log('1.2.3')\n", {
      mode: 0o755,
    });
    const entry = join(bin, "example");
    await symlink(js, entry);
    const found = await findAgent(
      "example",
      undefined,
      [bin, process.env.PATH].join(delimiter),
    );
    assert.equal(found?.entry, entry);
    assert.equal((await runAgent(found!, [])).trim(), "1.2.3");
    assert.equal(await findAgent("../cli.js", undefined, bin), undefined);
  },
);
