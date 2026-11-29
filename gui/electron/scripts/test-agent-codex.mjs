import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { loadRegistry } from "./agent-registry.mjs";
import { AgentManager } from "../src/main/agents.ts";
import { DesktopMCPSetup } from "../src/main/mcp-setup.ts";
import { HostClient } from "../src/main/host/client.ts";
import { resolve } from "node:path";
import { agentSearchPath } from "../src/main/agent-cli.ts";
import { variables } from "../src/main/agents.ts";
import { startFixture } from "../tests/fixture.ts";

// Opt-in acceptance uses a disposable Codex home, a fresh process and the real
// ChannelTerm protocol stack. No model turn, physical I/O or user environment edit.
const home = await mkdtemp(join(tmpdir(), "channelterm-agent-"));
const fixture = await startFixture();
const env = { ...process.env, CODEX_HOME: home };
delete env.CHANNELTERM_HTTP_AUTH_TOKEN;
const response = await fetch(new URL("/gui/v1/agents", fixture.endpoint), {
  method: "POST",
  redirect: "error",
  headers: {
    Authorization: "Bearer " + fixture.token,
    "Content-Type": "application/json",
  },
  body: JSON.stringify({
    action: "add",
    agent_type: "codex",
    display_name: "Codex acceptance",
  }),
});
assert.equal(response.status, 200);
const issued = await response.json();
assert.notEqual(issued.credential, fixture.token);
const operator = new HostClient(fixture.endpoint, fixture.token);
await operator.connect();
const target = {
  manage: operator.manageAgent.bind(operator),
  endpoint: fixture.endpoint,
  identity: issued.identity.agent_id,
  token: issued.credential,
  active: true,
  valid: () => true,
};
const vars = variables(target);
const spec = (
  await loadRegistry("../../internal/init/mcp/registry")
).agents.find((agent) => agent.id === "codex");
const manager = new AgentManager(
  [spec],
  new DesktopMCPSetup(
    resolve(
      "dist/files",
      process.platform === "win32" ? "channelterm.exe" : "channelterm",
    ),
  ),
  async (key, token, save) => {
    if (save) env[key] = token;
    return env[key] === token;
  },
);
const binary = await manager.launcher(
  spec,
  target.endpoint,
  await agentSearchPath(),
);
const previousHome = process.env.CODEX_HOME;
process.env.CODEX_HOME = home;
let server;
try {
  assert.equal((await manager.detect(target))[0].state, "available");
  const added = await manager.change(
    spec,
    "register",
    target,
    async () => true,
  );
  assert.equal(added.state, "registered");
  console.log("Codex", added.version, "registered with the disposable Host");
  assert.ok(env[vars.token_env] === issued.credential);
  server = spawn(binary.file, [...binary.prefix, "app-server", "--stdio"], {
    env,
    cwd: home,
    windowsHide: true,
    stdio: ["pipe", "pipe", "ignore"],
  });
  const lines = createInterface({ input: server.stdout });
  const send = (value) => server.stdin.write(JSON.stringify(value) + "\n");
  let id = 0;
  const rpc = async (method, params) => {
    const next = ++id;
    return new Promise((resolve, reject) => {
      const finish = (err, result) => {
        clearTimeout(timer);
        lines.off("line", receive);
        server.off("close", closed);
        err ? reject(err) : resolve(result);
      };
      const closed = () =>
        finish(Error("Codex app-server closed during " + method));
      const receive = (line) => {
        const reply = JSON.parse(line);
        if (reply.id === next)
          finish(
            reply.error
              ? Error(method + " failed (" + reply.error.code + ")")
              : null,
            reply.result,
          );
      };
      const timer = setTimeout(
        () => finish(Error(method + " timed out")),
        30000,
      );
      lines.on("line", receive);
      server.once("close", closed);
      send({ id: next, method, params });
    });
  };
  await rpc("initialize", {
    clientInfo: { name: "channelterm-test", version: "1" },
    capabilities: { experimentalApi: true },
  });
  send({ method: "initialized" });
  const { thread } = await rpc("thread/start", {
    cwd: home,
    approvalPolicy: "never",
    sandbox: "read-only",
    ephemeral: true,
  });
  const result = await rpc("mcpServer/tool/call", {
    threadId: thread.id,
    server: vars.name,
    tool: "terminal_list_sessions",
    arguments: {},
  });
  assert.ok(!result.isError);
  const body =
    result.structuredContent ??
    JSON.parse(result.content.find((item) => item.type === "text").text);
  assert.ok(
    body.sessions?.some((session) => session.session_id === "electron-fixture"),
    "Codex must read the isolated Host's Session",
  );
  console.log("Codex called terminal_list_sessions successfully");
  assert.equal(
    (await manager.change(spec, "remove", target, async () => true)).state,
    "available",
  );
  console.log("Codex registration removed");
} finally {
  if (server && server.exitCode === null) {
    const exited = new Promise((resolve) => server.once("close", resolve));
    server.stdin.end();
    const timer = setTimeout(() => server.kill(), 3000);
    await exited;
    clearTimeout(timer);
  }
  if (previousHome === undefined) delete process.env.CODEX_HOME;
  else process.env.CODEX_HOME = previousHome;
  await operator.disconnect();
  await fixture.stop();
  await rm(home, {
    recursive: true,
    force: true,
    maxRetries: 3,
    retryDelay: 100,
  });
}
