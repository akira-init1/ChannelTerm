import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { loadRegistry } from "./agent-registry.mjs";
import { AgentManager } from "../src/main/agents.ts";
import { DesktopMCPSetup } from "../src/main/mcp-setup.ts";
import { HostClient } from "../src/main/host/client.ts";
import { once } from "node:events";
import { createServer } from "node:net";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";
import { localClientTokenPath } from "../src/main/host/config.ts";
import { agentSearchPath } from "../src/main/agent-cli.ts";
import { variables } from "../src/main/agents.ts";
import { startFixture } from "../tests/fixture.ts";

// The fixture supplies only the SSH peer. Client credentials, Session creation,
// grant changes and MCP requests all go through the production Host.
const execute = promisify(execFile);
const home = await mkdtemp(join(tmpdir(), "channelterm-agent-"));
const hostDirectory = join(home, "host");
const executable = resolve(
  "dist/files",
  process.platform === "win32" ? "channelterm.exe" : "channelterm",
);
const env = {
  ...Object.fromEntries(
    Object.entries(process.env).filter(
      ([key]) => !key.toUpperCase().startsWith("CHANNELTERM_"),
    ),
  ),
  CODEX_HOME: home,
  CHANNELTERM_HOST_CONFIG_DIR: hostDirectory,
};
const hostEnv = {
  ...env,
  APPDATA: join(home, "appdata"),
  XDG_CONFIG_HOME: join(home, "xdg"),
  HOME: home,
  USERPROFILE: home,
};
const configDirectory = join(
  process.platform === "win32"
    ? hostEnv.APPDATA
    : process.platform === "darwin"
      ? join(home, "Library", "Application Support")
      : hostEnv.XDG_CONFIG_HOME,
  "channelterm",
);
const root = join(home, "files");
const previousHome = process.env.CODEX_HOME;
let fixture, server, host, hostClosed, operator, operatorToken;
try {
  fixture = await startFixture();
  await mkdir(configDirectory, { recursive: true });
  await mkdir(root);
  await writeFile(
    join(configDirectory, "config.toml"),
    "[file_transfer]\nroot = " + JSON.stringify(root) + "\n",
  );
  const listener = createServer();
  listener.listen(0, "127.0.0.1");
  await once(listener, "listening");
  const address = "127.0.0.1:" + listener.address().port;
  await new Promise((done) => listener.close(done));
  const endpoint = "http://" + address + "/mcp";
  const startHost = async () => {
    host = spawn(
      executable,
      [
        "mcp",
        "--transport",
        "http",
        "--listen",
        address,
        "--connection-policy",
        "deny",
        "--idle-exit-timeout",
        "0",
      ],
      { env: hostEnv, windowsHide: true, stdio: "ignore" },
    );
    hostClosed = once(host, "close");
    const manifest = join(hostDirectory, "http-host.json");
    const deadline = Date.now() + 15000;
    while (!operator) {
      if (host.exitCode !== null || Date.now() > deadline)
        throw Error("Isolated Host startup failed");
      try {
        const identity = JSON.parse(await readFile(manifest, "utf8"));
        const token = (
          await readFile(
            localClientTokenPath(manifest, identity.host_id),
            "utf8",
          )
        ).trim();
        const client = new HostClient(endpoint, token);
        try {
          await client.connect();
        } catch (error) {
          await client.disconnect();
          throw error;
        }
        operator = client;
        operatorToken = token;
      } catch {
        await delay(100);
      }
    }
  };
  await startHost();
  const opened = await operator.openConnection({
    kind: "ssh",
    host: "127.0.0.1",
    port: fixture.sshPort,
    user: "fixture-user",
    password: "fixture-password",
    identityFiles: [],
    knownHostsFile: fixture.knownHosts,
    label: "Codex acceptance peer",
  });
  await operator.attach(opened.sessionId);
  const issued = await operator.manageAgent({
    action: "add",
    agent_type: "codex",
    display_name: "Codex acceptance",
  });
  const target = {
    manage: (request) => operator.manageAgent(request),
    endpoint,
    identity: issued.identity.agent_id,
    token: issued.credential,
    active: true,
    valid: () => true,
  };
  const second = await operator.manageAgent({
    action: "add",
    agent_type: "codex",
    display_name: "Codex isolated observer",
  });
  const otherTarget = {
    ...target,
    identity: second.identity.agent_id,
    token: second.credential,
  };
  const vars = variables(target);
  const spec = (
    await loadRegistry("../../internal/init/mcp/registry")
  ).agents.find((agent) => agent.id === "codex");
  const manager = new AgentManager(
    [spec],
    new DesktopMCPSetup(executable),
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
  process.env.CODEX_HOME = home;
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
  assert.equal(
    (await manager.change(spec, "register", otherTarget, async () => true))
      .state,
    "registered",
  );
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
  const call = (tool, args, registration = vars.name) =>
    rpc("mcpServer/tool/call", {
      threadId: thread.id,
      server: registration,
      tool,
      arguments: args,
    });
  const content = (reply) =>
    reply.structuredContent ??
    JSON.parse(reply.content.find((item) => item.type === "text").text);
  const targetSession = (await operator.list()).find(
    (row) => row.session_id === opened.sessionId,
  );
  assert.ok(targetSession?.registration_generation);
  const args = { session_id: targetSession.session_id };
  const denied = await call("terminal_read", args);
  assert.equal(denied.isError, true);
  assert.equal(content(denied).error.code, "permission_denied");
  const agent = issued.identity.agent_id;
  const cli = async (...args) =>
    (
      await execute(executable, args, {
        env: { ...hostEnv, CHANNELTERM_HTTP_AUTH_TOKEN: operatorToken },
        windowsHide: true,
      })
    ).stdout.trim();
  const issuance = await cli("clients", "grant-ref", agent);
  const changeRead = (action) =>
    cli(
      "agent",
      "session-access",
      "--endpoint",
      endpoint,
      "read",
      action,
      targetSession.session_id,
      targetSession.registration_generation,
      agent,
      ...(action === "grant" ? [issuance] : []),
    );
  await changeRead("grant");
  const listed = await call("terminal_list_sessions", {});
  assert.ok(!listed.isError);
  assert.ok(
    content(listed).sessions.some((row) => row.session_id === args.session_id),
  );
  const otherDenied = await call(
    "terminal_read",
    args,
    variables(otherTarget).name,
  );
  assert.equal(otherDenied.isError, true);
  assert.equal(content(otherDenied).error.code, "permission_denied");
  const read = await call("terminal_read", args);
  assert.ok(!read.isError);
  assert.match(content(read).data, /SSH fixture ready/);
  await cli("agent", "access", "--endpoint", endpoint, agent, "--write");
  const grant = async (body) => {
    const response = await fetch(new URL("/gui/v1/grants", endpoint), {
      method: "POST",
      redirect: "error",
      headers: {
        Authorization: "Bearer " + operatorToken,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        agent_id: agent,
        session_id: targetSession.session_id,
        registration_generation: targetSession.registration_generation,
        ...body,
      }),
    });
    assert.equal(response.status, 200, "business grant " + body.action);
    return response.json();
  };
  const reviewed = await grant({ action: "inspect" });
  assert.equal(reviewed.root, root);
  const fileGrant = (action, direction) =>
    grant({
      action,
      lifetime: "temporary",
      operation: "file.sftp." + direction,
      executor_id: reviewed.executor_id,
      credential_generation: reviewed.credential_generation,
      ...(action === "grant" ? { root } : {}),
    });
  const file = async (args) => {
    const reply = await call("file_transfer", args);
    const value = content(reply);
    assert.ok(!reply.isError, value.error?.code);
    return value.status;
  };
  const start = (direction, key, source, destination) =>
    file({
      action: "start",
      request_id: key,
      session_id: targetSession.session_id,
      transport: "sftp",
      direction,
      sources: [source],
      destination,
    });
  const completed = async (task) => {
    const result = await file({
      action: "status",
      transfer_id: task.transfer_id,
      wait_ms: 15000,
    });
    assert.equal(result.state, "completed", result.error);
  };
  const bytes = Buffer.alloc(256 * 1024, "CT-SFTP");
  await writeFile(join(root, "source"), bytes);
  await fileGrant("grant", "send");
  await fileGrant("grant", "receive");
  const upload = await start("send", "upload", "source", "/payload");
  const observed = (await operator.list()).find(
    (row) => row.session_id === opened.sessionId,
  ).control;
  const targetControl = {
    session_id: observed.session_id,
    operation_id: observed.operation_id,
    version: observed.version,
  };
  let takeover = await operator.control({
    ...targetControl,
    action: "takeover",
  });
  const recoveryDeadline = Date.now() + 10000;
  while (
    takeover.result.status === "stopping" &&
    Date.now() < recoveryDeadline
  ) {
    await delay(25);
    takeover = await operator.control({ ...targetControl, action: "result" });
  }
  assert.equal(takeover.result.status, "taken_over");
  await completed(upload);
  await completed(await start("receive", "download", "/payload", "download"));
  assert.deepEqual(await readFile(join(root, "download")), bytes);
  const cancellable = await start(
    "receive",
    "cancel-download",
    "/payload",
    "cancelled",
  );
  const cancelled = await file({
    action: "cancel",
    transfer_id: cancellable.transfer_id,
    wait_ms: 10000,
  });
  assert.equal(cancelled.state, "cancelled");
  await fileGrant("revoke", "receive");
  const deniedFile = await call("file_transfer", {
    action: "start",
    request_id: "revoked-download",
    session_id: targetSession.session_id,
    transport: "sftp",
    direction: "receive",
    sources: ["/payload"],
    destination: "revoked",
  });
  assert.equal(deniedFile.isError, true);
  assert.equal(content(deniedFile).error.code, "permission_denied");
  console.log(
    "Codex verified SSH file upload, human PTY takeover, download contents, task cancellation and direction revocation",
  );
  const waiting = call("terminal_wait", {
    ...args,
    cursor: content(read).next,
    timeout_ms: 20000,
  });
  // Revoke while the client is waiting for output. The request must finish with
  // denial whether it reached the original grant just before or just after revocation.
  await changeRead("revoke");
  const fenced = await waiting;
  assert.equal(fenced.isError, true);
  assert.equal(content(fenced).error.code, "permission_denied");
  const revoked = await call("terminal_read", args);
  assert.equal(revoked.isError, true);
  assert.equal(content(revoked).error.code, "permission_denied");
  console.log(
    "Codex verified denial, scoped inventory, SSH peer output and revocation on the production Host",
  );
  // Kill the disposable Host while the terminal is attached. Only the saved
  // credential and configuration survive. Query without resubmitting old work.
  host.kill();
  await hostClosed;
  await operator.disconnect();
  operator = undefined;
  await startHost();
  const inventory = await call("terminal_list_sessions", {});
  assert.ok(!inventory.isError);
  assert.deepEqual(content(inventory).sessions, []);
  const retired = await call("terminal_read", args);
  assert.equal(retired.isError, true);
  const oldTask = await call("file_transfer", {
    action: "status",
    transfer_id: upload.transfer_id,
  });
  assert.equal(oldTask.isError, true);
  console.log(
    "Codex verified separate credentials, read revocation and retired resources after Host restart",
  );
  assert.equal(
    (await manager.change(spec, "remove", otherTarget, async () => true)).state,
    "available",
  );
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
  await operator?.disconnect();
  if (host && host.exitCode === null) host.kill();
  if (hostClosed) await hostClosed;
  await fixture?.stop();
  await rm(home, {
    recursive: true,
    force: true,
    maxRetries: 3,
    retryDelay: 100,
  });
}
