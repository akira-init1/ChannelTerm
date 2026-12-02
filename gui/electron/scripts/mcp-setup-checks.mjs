import assert from "node:assert/strict";
import { mkdtemp, mkdir, writeFile, readFile, cp } from "node:fs/promises";
import { resolve, join } from "node:path";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import { createServer, connect } from "node:net";
import { once } from "node:events";
import { _electron as electron, expect } from "@playwright/test";
import { setupI18n } from "@lingui/core";
import { menuCatalogs } from "../src/locales/catalogs.ts";
import { locales } from "../src/shared/menus.ts";
import { buildHost } from "./build-host.mjs";
import { localClientTokenPath } from "../src/main/host/config.ts";
import { HostClient } from "../src/main/host/client.ts";

const execute = promisify(execFile);

/** Real local Host authority and disposable client homes; never modifies user registrations. */
export async function checkMCPSetup(environment) {
  await buildHost({ fileClient: true });
  const profile = await mkdtemp(resolve("test-results/mcp-setup-"));
  const home = join(profile, "home");
  const hostDirectory = join(profile, "host");
  await mkdir(home);
  const config = join(home, ".codex", "config.toml");
  await mkdir(join(home, ".codex"));
  await writeFile(config, 'unrelated = "keep-me"\n');
  const preload = join(profile, "profile.cjs");
  await writeFile(
    preload,
    `const {app}=require("electron");app.setPath("userData",${JSON.stringify(profile)});app.setPath("sessionData",${JSON.stringify(profile)});`,
  );
  const listener = createServer();
  listener.listen(0, "127.0.0.1");
  await once(listener, "listening");
  const port = listener.address().port;
  await new Promise((done) => listener.close(done));
  const endpoint = `http://127.0.0.1:${port}/mcp`;
  const env = {
    ...environment,
    USERPROFILE: home,
    HOME: home,
    APPDATA: join(home, "appdata"),
    XDG_CONFIG_HOME: join(home, ".config"),
    CODEX_HOME: join(home, ".codex"),
    CHANNELTERM_HOST_CONFIG_DIR: hostDirectory,
    CHANNELTERM_GUI_ENDPOINT: endpoint,
  };
  for (const key of [
    "ELECTRON_RUN_AS_NODE",
    "CHANNELTERM_HTTP_AUTH_TOKEN",
    "OPENCODE_CONFIG",
    "OPENCODE_CONFIG_CONTENT",
    "OPENCODE_CONFIG_DIR",
    "CLAUDE_CONFIG_DIR",
  ])
    delete env[key];
  const executable = resolve(
    "dist/files",
    process.platform === "win32" ? "channelterm.exe" : "channelterm",
  );
  const ownedHost = join(
    profile,
    process.platform === "win32" ? "test-host.exe" : "test-host",
  );
  await cp(executable, ownedHost);
  const hostProcess = spawn(
    ownedHost,
    [
      "mcp",
      "--transport",
      "http",
      "--listen",
      `127.0.0.1:${port}`,
      "--path",
      "/mcp",
    ],
    { env, windowsHide: true, stdio: "ignore" },
  );
  // Observe termination from spawn, including an exit before the GUI finishes.
  const hostClosed = new Promise((resolve) => {
    hostProcess.once("close", (code, signal) => resolve({ code, signal }));
  });
  let spawnError;
  hostProcess.once("error", (error) => {
    spawnError = error;
  });
  let desktop, observer;
  try {
    let token;
    await expect
      .poll(
        async () => {
          if (spawnError) throw spawnError;
          try {
            const manifest = join(hostDirectory, "http-host.json");
            const identity = JSON.parse(await readFile(manifest, "utf8"));
            token = (
              await readFile(
                localClientTokenPath(manifest, identity.host_id),
                "utf8",
              )
            ).trim();
            return true;
          } catch {
            return false;
          }
        },
        { timeout: 15000 },
      )
      .toBe(true);
    await expect
      .poll(
        () =>
          new Promise((done) => {
            const socket = connect(port, "127.0.0.1");
            socket.setTimeout(500);
            socket.once("connect", () => {
              socket.destroy();
              done(true);
            });
            socket.once("error", () => {
              socket.destroy();
              done(false);
            });
            socket.once("timeout", () => {
              socket.destroy();
              done(false);
            });
          }),
        { timeout: 15000 },
      )
      .toBe(true);
    observer = new HostClient(endpoint, token);
    await observer.connect();
    const issued = await observer.manageAgent({
      action: "add",
      agent_type: "codex",
      display_name: "Disposable Codex",
    });
    const identity = issued.identity.agent_id;
    const request = {
      product: "codex",
      identity,
      endpoint,
      scope: "user",
      action: "configure",
      replace: false,
    };
    const launch = async (overrides = {}) => {
      desktop = await electron.launch({
        args: ["-r", preload, "--lang=en-US", "."],
        env: { ...env, ...overrides },
      });
      const child = desktop.process();
      child.once("exit", (code, signal) => {
        console.log(
          `MCP setup Electron exited pid=${child.pid} code=${code} signal=${signal}`,
        );
      });
      const page = await desktop.firstWindow();
      page.on("crash", () =>
        console.error(`MCP setup renderer crashed pid=${child.pid}`),
      );
      await expect(page.locator('[data-menu="host"]')).toBeVisible();
      const offline = await page.evaluate(
        (q) => window.channelterm.agentRepair(q),
        request,
      );
      assert.equal(offline.ok, false);
      await page.getByRole("button", { name: "Connect to Host..." }).click();
      await expect(
        page
          .locator(".host-panel")
          .getByText("Host connected", { exact: true }),
      ).toBeVisible({ timeout: 30000 });
      await page.locator('[data-menu="host"]').click();
      await page.locator('[data-action="setup.open"]').click();
      await expect(page.locator("#agent-heading")).toBeVisible();
      await expect(
        page
          .locator(".agent-page")
          .getByRole("button", { name: "Detect again", exact: true })
          .first(),
      ).toBeEnabled({ timeout: 45000 });
      return page;
    };
    let page = await launch({ CHANNELTERM_HTTP_AUTH_TOKEN: issued.credential });
    assert.equal(
      await page.evaluate(() => typeof window.channelterm.mcpSetup),
      "undefined",
    );
    assert.equal(
      await page.evaluate(() => typeof window.channelterm.mcpSetupRecover),
      "undefined",
    );
    for (const action of ["configure", "recover"]) {
      const rejected = await page.evaluate(
        (q) => window.channelterm.agentRepair(q),
        { ...request, action },
      );
      assert.equal(rejected.ok, false);
    }
    const issue = await page.evaluate(
      (endpoint) =>
        window.channelterm.agentHandoff({
          action: "issue",
          endpoint,
          name: "Denied",
        }),
      endpoint,
    );
    assert.equal(issue.ok, false);
    assert.equal(
      (await observer.manageAgent({ action: "list" })).agents.length,
      1,
    );
    assert.equal(await readFile(config, "utf8"), 'unrelated = "keep-me"\n');
    await desktop.close();
    desktop = undefined;
    page = await launch({ CHANNELTERM_HTTP_AUTH_TOKEN: token });
    const repair = (q) =>
      page.evaluate((q) => window.channelterm.agentRepair(q), q);
    assert.equal(
      (await repair({ ...request, path: "arbitrary" })).error.code,
      "invalid_input",
    );
    await desktop.evaluate(({ dialog }) => {
      globalThis.setupChoice = 0;
      globalThis.setupPreview = "";
      dialog.showMessageBox = async (_window, options) => {
        globalThis.setupPreview = options.detail;
        return { response: globalThis.setupChoice };
      };
    });
    const integration = page.locator(".agent-page");
    await integration.locator("select").first().selectOption("all");
    await integration
      .getByRole("button", { name: "Codex · Executable actions", exact: true })
      .click();
    await page
      .getByRole("menuitem", {
        name: "Advanced configuration repair",
        exact: true,
      })
      .click();
    const modal = page.locator(".mcp-setup-dialog");
    await expect(modal).toContainText(identity);
    await modal
      .getByRole("button", { name: "Preview configuration or repair" })
      .click();
    await expect(modal).toContainText(
      "Cancelled. No configuration was applied.",
    );
    assert.equal(await readFile(config, "utf8"), 'unrelated = "keep-me"\n');
    await desktop.evaluate(() => {
      globalThis.setupChoice = 1;
    });
    await modal
      .getByRole("button", { name: "Preview configuration or repair" })
      .click();
    await expect(modal).toContainText("Configuration saved.");
    const saved = await readFile(config, "utf8");
    assert.ok(
      saved.includes("keep-me") &&
        saved.includes("channelterm-" + identity.toLowerCase()),
    );
    assert.ok(
      saved.includes("bearer_token_env_var") &&
        !saved.includes(issued.credential) &&
        !saved.includes(token),
    );
    assert.equal((await repair(request)).value.state, "preserved");
    assert.equal(
      (await repair({ ...request, action: "recover" })).value.state,
      "none",
    );
    assert.equal(await readFile(config, "utf8"), saved);
    const native = await desktop.evaluate(() => globalThis.setupPreview);
    assert.ok(
      native.includes(config) &&
        native.includes(identity) &&
        !native.includes(token) &&
        !native.includes(issued.credential),
    );
    assert.ok(!(await modal.innerText()).includes(config));
    await desktop.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()[0].setSize(760, 500),
    );
    await expect(modal.locator("footer button").last()).toBeInViewport({
      ratio: 1,
    });
    await modal.getByRole("button", { name: "Close", exact: true }).click();
    const official = async (name, args, extra = {}) =>
      execute(
        process.platform === "win32" ? "cmd.exe" : name,
        process.platform === "win32"
          ? ["/d", "/c", [name, ...args].join(" ")]
          : args,
        {
          env: { ...env, ...extra },
          cwd: home,
          windowsHide: true,
          timeout: 25000,
          maxBuffer: 65536,
        },
      );
    const rows = (await page.evaluate(() => window.channelterm.detectAgents()))
      .value.agents;
    if (rows.find((a) => a.id === "codex")?.version) {
      assert.ok(
        (
          await official("codex", [
            "mcp",
            "get",
            "channelterm-" + identity.toLowerCase(),
          ])
        ).stdout.includes(endpoint),
      );
    }
    if (rows.find((a) => a.id === "opencode")?.version) {
      const oc = await observer.manageAgent({
        action: "add",
        agent_type: "opencode",
        display_name: "Disposable OpenCode",
      });
      await page.evaluate(() => window.channelterm.detectAgents());
      const configured = await repair({
        ...request,
        product: "opencode",
        identity: oc.identity.agent_id,
      });
      assert.equal(configured.value?.state, "applied");
      const { tokenVariable } =
        await import("../src/main/agent-environment.ts");
      const variable = tokenVariable(endpoint + "\0" + oc.identity.agent_id);
      const listed = await official("opencode", ["--pure", "mcp", "list"], {
        [variable]: oc.credential,
      });
      assert.ok(
        listed.stdout.includes(
          "channelterm-" + oc.identity.agent_id.toLowerCase(),
        ) && /connected/i.test(listed.stdout),
      );
    }
    for (const locale of locales) {
      const t = setupI18n({ locale, messages: menuCatalogs });
      assert.ok(t._("agent.advancedRepair") && t._("agent.legacyEntry"));
    }
    await observer.manageAgent({ action: "revoke", agent_id: identity });
    assert.equal((await repair({ ...request, replace: true })).ok, false);
    assert.equal(await readFile(config, "utf8"), saved);
    console.log(
      "PASS AI Integration identity-bound repair, ordinary Agent denial, native confirmation, preservation and credential isolation",
    );
  } finally {
    try {
      await desktop?.close();
    } finally {
      try {
        await observer?.disconnect();
      } finally {
        if (hostProcess.exitCode === null && hostProcess.signalCode === null)
          hostProcess.kill();
        const { code, signal } = await hostClosed;
        console.log(
          `MCP setup Host exited pid=${hostProcess.pid} port=${port} code=${code} signal=${signal}`,
        );
      }
    }
  }
}
