import assert from "node:assert/strict";
import test from "node:test";
import { cp, mkdtemp, rm, writeFile, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { AgentManager, type AgentDefinition } from "../src/main/agents";
import { connectionStatus, argumentsFor } from "../src/main/agent-status";
import { mergeAgentPath, runAgent } from "../src/main/agent-cli";
import { persistentToken, tokenVariable } from "../src/main/agent-environment";
import {
  agentPrimaryAction,
  isAgentRequest,
  type AgentRow,
} from "../src/shared/agents";
import { agentGuide } from "../src/main/agent-guides";
import { isIdentityRequest } from "../src/shared/agents";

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
const registry = await loadRegistry("../../internal/init/mcp/registry");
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

test("manual guide uses the known config shape for the installed version and keeps tokens out", async () => {
  const file = join(tmpdir(), "ct-opencode-fixture.jsonc");
  const guide = opencode.guide!;
  const v1 = await agentGuide(
    guide,
    "1.15.1",
    async () => "v1 example",
    vars.token_env,
    { OPENCODE_CONFIG: file },
  );
  const v2 = await agentGuide(
    guide,
    "2.0.0",
    async () => "v2 example",
    undefined,
    { OPENCODE_CONFIG: file },
  );
  assert.equal(v1.display.file, file);
  assert.equal(v1.display.reason, "interactive");
  assert.match(v1.docs, /\/v1\//);
  assert.equal(v1.display.config, "v1 example");
  assert.equal(v2.display.config, "v2 example");
  assert.equal(v1.display.variable, vars.token_env);
  assert.equal(
    (await agentGuide(guide, "3.0.0", async () => assert.fail())).display
      .config,
    undefined,
  );
});

test("identity IPC only accepts structured identity operations", () => {
  assert.equal(
    isIdentityRequest({
      action: "add",
      agent_type: "private",
      display_name: "Remote",
    }),
    true,
  );
  for (const value of [
    { action: "copy" },
    { action: "reveal" },
    {
      action: "add",
      agent_type: "private",
      display_name: "Remote",
      kind: "user",
    },
    { action: "rotate", agent_id: "forged" },
  ])
    assert.equal(isIdentityRequest(value), false);
});

test("registry validates directory manifests, embeds safe SVG and falls back for missing or active artwork", async (t) => {
  const root = await mkdtemp(join(tmpdir(), "ct-registry-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  await cp("../../internal/init/mcp/registry", root, { recursive: true });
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
    {
      product: async (
        _action,
        _product,
        _endpoint,
        { executable },
        searchPath,
      ) => {
        const path = executable
          ? manualAvailable
            ? executable
            : undefined
          : searchPath === "/new/bin"
            ? entry
            : undefined;
        return path
          ? {
              installed: true,
              compatible: true,
              version: "1.2.3",
              executable: path,
            }
          : { installed: false };
      },
    },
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
  assert.equal(await manager.executablePath(spec), undefined);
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
});

test("registration requires live management, explicit consent and identity-scoped operations", async () => {
  const id = "CL-" + "a".repeat(32);
  const identity = {
    agent_id: id,
    display_name: "test",
    agent_type: "codex",
    credential_status: "active" as const,
    created_at: "today",
  };
  let registered = false,
    valid = true;
  const calls: string[] = [];
  const scoped = {
    ...target,
    identity: id,
    active: true,
    manage: async () => ({ agents: [{ ...identity, write_allowed: false }] }),
    valid: () => valid,
  };
  const manager = new AgentManager(
    [spec],
    {
      product: async (action, _agent, _url, options) => {
        if (action === "detect")
          return { installed: true, compatible: true, version: "1.2.3" };
        assert.equal(options.identity, id);
        if (action === "inspect-cli")
          return { state: registered ? "registered" : "available" };
        calls.push(action);
        registered = action === "register-cli";
      },
    },
    async () => true,
    async () => "",
  );
  await assert.rejects(
    manager.change(
      spec,
      "register",
      { ...scoped, manage: undefined },
      async () => true,
    ),
    { code: "unauthorized" },
  );
  await manager.change(spec, "register", scoped, async () => false);
  assert.deepEqual(calls, []);
  await assert.rejects(
    manager.change(spec, "register", scoped, async () => {
      valid = false;
      return true;
    }),
    { code: "cancelled" },
  );
  valid = true;
  assert.equal(
    (await manager.change(spec, "register", scoped, async () => true)).state,
    "registered",
  );
  await manager.change(spec, "register", scoped, async () => assert.fail());
  assert.equal(
    (await manager.change(spec, "remove", scoped, async () => true)).state,
    "available",
  );
  assert.deepEqual(calls, ["register-cli", "remove-cli"]);
});
test("discovery preserves unsupported and absent states and limits concurrent probes", async () => {
  let running = 0,
    peak = 0;
  const manager = new AgentManager(
    registry.agents,
    {
      product: async (_action, product) => {
        running++;
        peak = Math.max(running, peak);
        await new Promise((resolve) => setTimeout(resolve, 5));
        running--;
        if (product === "codex") return { installed: false };
        return {
          installed: true,
          compatible: product !== "pi",
          version: "1.0.0",
        };
      },
    },
    undefined,
    async () => "",
  );
  const rows = await manager.detect(target);
  assert.equal(peak, 2);
  assert.equal(rows.at(-1)?.id, "codex");
  assert.equal(rows.find((r) => r.id === "pi")?.state, "incompatible");
  assert.equal(rows.find((r) => r.id === "opencode")?.state, "manual");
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
    runAgent(
      node,
      ["--version"],
      undefined,
      {},
      {
        credential: {
          name: "CHANNELTERM_AGENT_1234567890ABCDEF",
          token: "ctm_fixture",
        },
      },
    ),
    { message: "Agent command requires an Agent credential." },
  );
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
