import test from "node:test";
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { DesktopMCPSetup } from "../src/main/mcp-setup";
import {
  isMCPSetupRequest,
  type MCPSetupRequest,
} from "../src/shared/mcp-setup";

const request: MCPSetupRequest = {
  product: "codex",
  endpoint: "http://127.0.0.1:37099/mcp",
  identity: "CL-" + "a".repeat(32),
  scope: "user",
  action: "configure",
  replace: false,
};
const preview = {
  plan: {
    path: resolve("private-profile/config.toml"),
    before: "null",
    after: '{"url":"http://127.0.0.1:37099/mcp","http_headers":"[redacted]"}',
    existing: false,
    legacy: false,
    fingerprint: "a".repeat(64),
  },
  pending: false,
};
const selection = { authorize: async () => {} };
const endpoint = "http://127.0.0.1:37099/mcp";

test("setup IPC accepts only finite intent without paths, commands or credentials", () => {
  assert.equal(isMCPSetupRequest(request), true);
  for (const extra of [
    { path: "private" },
    { credential: "secret" },
    { client: {} },
    { client: "zoo" },
    { scope: "device" },
    { action: "spawn" },
    { replace: 1 },
  ])
    assert.equal(isMCPSetupRequest({ ...request, ...extra }), false);
});

test("native preview cancellation never applies; exact path and diff stay out of renderer results", async () => {
  const calls: Record<string, unknown>[] = [];
  const setup = new DesktopMCPSetup("unused", async (raw) => {
    const value = raw as Record<string, unknown>;
    calls.push(value);
    return value.action === "recover"
      ? { ok: true, value: { state: "none" } }
      : { ok: true, value: preview };
  });
  const result = await setup.perform(
    request,
    selection,
    async () => undefined,
    async (value) => {
      assert.equal(value.path, preview.plan.path);
      assert.equal(value.after, preview.plan.after);
      return false;
    },
  );
  assert.deepEqual(result, { state: "cancelled" });
  assert.deepEqual(
    calls.map((call) => call.action),
    ["preview"],
  );
  assert.equal(JSON.stringify(result).includes("private-profile"), false);
});

test("only confirmed native preview authorizes exact fingerprint and explicit file fallback", async () => {
  const calls: Record<string, unknown>[] = [];
  const setup = new DesktopMCPSetup("unused", async (raw) => {
    const value = raw as Record<string, unknown>;
    calls.push(value);
    if (value.action === "recover")
      return { ok: true, value: { state: "none" } };
    if (value.action === "preview") return { ok: true, value: preview };
    return {
      ok: true,
      value: {
        state: "applied",
        client_id: "CL-" + "b".repeat(32),
        permissions: "read_only",
      },
    };
  });
  const result = await setup.perform(
    { ...request, replace: true },
    selection,
    async () => undefined,
    async () => true,
  );
  assert.equal(result.state, "applied");
  assert.deepEqual(result, { state: "applied" });
  assert.deepEqual(calls.at(-1), {
    action: "apply",
    target: { scope: "user" },
    agent_type: "codex",
    agent_id: request.identity,
    executable: undefined,
    endpoint,
    fingerprint: "a".repeat(64),
    replace: true,
    file_fallback: true,
  });
  assert.equal(JSON.stringify(result).includes("fingerprint"), false);
});

test("interrupted recovery never silently starts a second mutation and project selection is explicit", async () => {
  let calls = 0;
  const recovery = new DesktopMCPSetup("unused", async () => {
    calls++;
    return { ok: true, value: { ...preview, pending: true } };
  });
  const result = await recovery.perform(
    request,
    selection,
    async () => undefined,
    async () => assert.fail(),
  );
  assert.equal(result.code, "recovery");
  assert.equal(calls, 1);
  const cancelled = new DesktopMCPSetup("unused", async () => ({
    ok: true,
    value: { state: "none" },
  }));
  assert.equal(
    (
      await cancelled.perform(
        { ...request, product: "claude-code", scope: "project" },
        selection,
        async () => undefined,
        async () => {
          assert.fail("must not preview");
        },
      )
    ).state,
    "cancelled",
  );
});

test("malformed preview and concurrent work fail closed without applying", async () => {
  let release = () => {};
  const waiting = new Promise<void>((resolve) => {
    release = resolve;
  });
  const setup = new DesktopMCPSetup("unused", async (raw) => {
    if ((raw as { action: string }).action === "recover")
      return { ok: true, value: { state: "none" } };
    await waiting;
    return {
      ok: true,
      value: { ...preview, plan: { ...preview.plan, path: "relative-unsafe" } },
    };
  });
  const running = setup.perform(
    request,
    selection,
    async () => undefined,
    async () => true,
  );
  await assert.rejects(
    setup.perform(
      request,
      selection,
      async () => undefined,
      async () => true,
    ),
    { code: "busy" },
  );
  release();
  await assert.rejects(running, { code: "incompatible" });
  assert.equal(setup.busy, false);
});

test("inspection and rejected management never apply or invoke recovery", async () => {
  const calls: string[] = [];
  const setup = new DesktopMCPSetup("unused", async (raw) => {
    calls.push((raw as { action: string }).action);
    return { ok: true, value: preview };
  });
  const selection = {
    authorize: async (write: boolean) => {
      if (write) throw Error("management required");
    },
  };
  await assert.rejects(
    setup.perform(
      request,
      selection,
      async () => undefined,
      async () => true,
    ),
  );
  await assert.rejects(
    setup.perform(
      { ...request, action: "recover" },
      selection,
      async () => undefined,
      async () => true,
    ),
  );
  assert.deepEqual(calls, []);
  const result = await setup.perform(
    { ...request, action: "inspect", identity: undefined },
    selection,
    async () => undefined,
    async () => true,
  );
  assert.equal(result.state, "viewed");
  assert.deepEqual(calls, ["preview"]);
});
