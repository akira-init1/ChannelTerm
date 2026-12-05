import assert from "node:assert/strict";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { _electron as electron, expect } from "@playwright/test";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { setupI18n } from "@lingui/core";
import { menuCatalogs } from "../src/locales/catalogs.ts";
import { locales } from "../src/shared/menus.ts";
import { HostClient } from "../src/main/host/client.ts";
import { startFixture } from "../tests/fixture.ts";
import { chooseSession } from "./session-picker.mjs";

const profile = await mkdtemp(resolve("test-results/agent-activity-profile-"));
const fixture = await startFixture();
const operator = { Authorization: `Bearer ${fixture.token}` };
const activityURL = new URL("/gui/v1/agent-activity", fixture.endpoint);
const clients = [];
const observer = new HostClient(fixture.endpoint, fixture.token);
const displayName =
  "Fixture Agent " + "with a long registration name ".repeat(3).trim();
const panelSelector = "#auxiliary-content-agentActivity";

async function registerAgent(agentType) {
  const registration = await fetch(
    new URL("/gui/v1/agents", fixture.endpoint),
    {
      method: "POST",
      headers: { ...operator, "Content-Type": "application/json" },
      body: JSON.stringify({
        action: "add",
        agent_type: agentType,
        display_name: displayName,
      }),
    },
  );
  assert.equal(registration.status, 200);
  const { identity, credential } = await registration.json();
  const headers = { Authorization: `Bearer ${credential}` };
  const denied = await fetch(activityURL, { headers });
  assert.equal(denied.status, 403);
  await denied.body?.cancel();
  const client = new Client({ name: "activity-monitor-test", version: "1" });
  clients.push(client);
  await client.connect(
    new StreamableHTTPClientTransport(new URL(fixture.endpoint), {
      requestInit: { headers },
    }),
  );
  return { client, identity };
}

async function launch(scale) {
  const slot = join(profile, String(scale));
  await mkdir(slot, { recursive: true });
  const preload = join(slot, "profile.cjs");
  await writeFile(
    preload,
    `const { app } = require("electron");\napp.setPath("userData", ${JSON.stringify(slot)});\napp.setPath("sessionData", ${JSON.stringify(slot)});\n`,
  );
  const env = {
    ...process.env,
    APPDATA: slot,
    XDG_CONFIG_HOME: slot,
    ...(process.platform === "darwin" ? { HOME: slot } : {}),
    CHANNELTERM_GUI_ENDPOINT: fixture.endpoint,
    CHANNELTERM_HTTP_AUTH_TOKEN: fixture.token,
    CHANNELTERM_GUI_DEV_URL: "",
  };
  delete env.ELECTRON_RUN_AS_NODE;
  return electron.launch({
    args: [
      "-r",
      preload,
      `--force-device-scale-factor=${scale}`,
      "--lang=en-US",
      ".",
    ],
    env,
    timeout: 30_000,
  });
}

async function nativeAction(desktop, id) {
  await desktop.evaluate(({ Menu }, id) => {
    Menu.getApplicationMenu().getMenuItemById(id).click();
  }, id);
}

async function dragBefore(page, source, target) {
  const from = await source.boundingBox();
  const to = await target.boundingBox();
  assert.ok(from && to);
  const x = to.x + Math.min(8, to.width / 4);
  const y = to.y + to.height / 2;
  await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
  await page.mouse.down();
  try {
    await page.mouse.move(x, y, { steps: 12 });
    await page.mouse.move(x + 1, y);
    await expect(target).toHaveAttribute("data-drop", "before");
  } finally {
    await page.mouse.up();
  }
}

async function connect(page) {
  await page.locator('[data-menu="host"]').click();
  await page.locator('[role="menu"] [data-action="host.connect"]').click();
  await expect(page.locator(".host-panel .connection")).toHaveText(
    "Host connected",
  );
}

async function compact(desktop, page, scale) {
  await desktop.evaluate(({ BrowserWindow }) => {
    BrowserWindow.getAllWindows()[0].setSize(760, 500);
  });
  await expect.poll(() => page.evaluate(() => devicePixelRatio)).toBe(scale);
  await expect
    .poll(() =>
      page.evaluate(() => {
        const panel = document.querySelector("#auxiliary-sidebar");
        const scroll = panel.querySelector(".agent-activity-scroll");
        const terminal = document.querySelector(".terminal-view");
        const screen = document.querySelector(".xterm-screen");
        return (
          document.documentElement.scrollWidth <= innerWidth &&
          document.documentElement.scrollHeight <= innerHeight &&
          panel.scrollWidth <= panel.clientWidth &&
          scroll.scrollWidth <= scroll.clientWidth &&
          terminal.getBoundingClientRect().right + 1 >=
            screen.getBoundingClientRect().right
        );
      }),
    )
    .toBe(true);
}

let desktop;
try {
  const first = await registerAgent("codex");
  const second = await registerAgent("opencode");
  await observer.connect();
  const registration = (await observer.list()).find(
    (row) => row.session_id === "electron-fixture",
  );
  assert.ok(registration?.registration_generation);
  for (const { identity } of [first, second]) {
    await fixture.grantSessionAccess(registration, "read", identity.agent_id);
  }
  const list = await first.client.callTool({
    name: "terminal_list_sessions",
    arguments: {},
  });
  const sessionId = list.structuredContent.sessions[0].session_id;
  assert.equal(typeof sessionId, "string");
  const observation = await observer.attach(sessionId);

  desktop = await launch(1);
  let page = await desktop.firstWindow({ timeout: 15_000 });
  page.setDefaultTimeout(10_000);
  await connect(page);
  await page
    .getByRole("button", { name: "AI Integration", exact: true })
    .click();
  const identities = page.getByRole("region", { name: "Agent identities" });
  const permissionsRow = identities
    .getByRole("listitem")
    .filter({ hasText: first.identity.agent_id });
  await permissionsRow
    .getByRole("button", { name: "Agent permissions" })
    .click();
  const permissionDialog = page.getByRole("dialog", {
    name: "Agent permissions",
  });
  await expect(permissionDialog).toContainText(
    "Each operation still requires its applicable resource permissions.",
  );
  await expect(
    permissionDialog.getByRole("radio", { name: "Writes disabled" }),
  ).toBeChecked();
  await permissionDialog.getByRole("radio", { name: "Writes enabled" }).check();
  await page.screenshot({ path: "test-results/agent-permissions.png" });
  await permissionDialog.getByRole("button", { name: "Enable writes" }).click();
  await expect(permissionDialog).toBeHidden();
  await expect(permissionsRow).toContainText("Writes enabled");
  await expect(
    identities
      .getByRole("listitem")
      .filter({ hasText: second.identity.agent_id }),
  ).toContainText("Writes disabled");
  await page
    .locator(".agent-page")
    .getByRole("button", { name: "Agent Activity", exact: true })
    .click();

  const right = page.locator("#auxiliary-sidebar");
  const bottom = page.locator("#bottom-panel");
  const panel = page.locator(panelSelector);
  const scope = panel.getByRole("combobox", { name: "Activity scope" });
  await expect(panel).toBeVisible();
  await expect(scope).toHaveValue("current");
  await expect(panel).toContainText("Select a terminal");
  await expect(bottom).toBeHidden();
  await expect(bottom.getByRole("tab", { includeHidden: true })).toHaveCount(3);
  await scope.selectOption("all");
  const globalCall = panel
    .getByRole("button")
    .filter({ hasText: "terminal_list_sessions" });
  await expect(globalCall).toContainText("Global");
  await expect(globalCall).toContainText(displayName);
  await expect(globalCall).not.toContainText(first.identity.agent_id);
  await expect(globalCall.locator("img")).toBeVisible();
  await globalCall.click();
  const dialog = page.getByRole("dialog", { name: "Details" });
  await expect(dialog).toContainText(first.identity.agent_id);
  await expect(dialog).toContainText("Call ID");
  await expect(dialog).toContainText("Started at");
  await expect(dialog).toContainText("Finished at");
  await page.screenshot({ path: "test-results/agent-activity-details.png" });
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(page.locator(".agent-activity-dialog")).toHaveCount(0);
  await expect(globalCall).toBeFocused();
  await scope.selectOption("current");
  await page
    .locator(".agent-page")
    .getByRole("button", { name: "Close", exact: true })
    .click();
  await chooseSession(page, /SER-1/);
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await expect(panel).not.toContainText("terminal_list_sessions");
  await page
    .locator(".statusbar")
    .getByRole("button", { name: "Agent permissions" })
    .click();
  await permissionDialog
    .getByRole("combobox")
    .selectOption(first.identity.agent_id);
  await expect(
    permissionDialog.getByRole("radio", { name: "Writes enabled" }),
  ).toBeChecked();
  await permissionDialog
    .getByRole("radio", { name: "Writes disabled" })
    .check();
  await permissionDialog
    .getByRole("button", { name: "Disable writes" })
    .click();
  await expect(permissionDialog).toBeHidden();
  await expect(page.locator(".statusbar")).toHaveCSS("height", "24px");
  await page.screenshot({ path: "test-results/session-control-status.png" });

  const context = page.locator("#workbench-menu");
  const openTerminalMenu = () =>
    page.locator(".terminal-view:visible").click({
      button: "right",
      position: { x: 48, y: 68 },
    });
  await scope.selectOption("all");
  await expect(panel).toContainText("terminal_list_sessions");
  await openTerminalMenu();
  await expect(context.getByRole("separator")).toHaveCount(3);
  await expect(
    context.getByRole("menuitem", {
      name: "Copy selection for AI",
      exact: true,
    }),
  ).toBeDisabled();
  const debugMenu = context.getByRole("menuitem", {
    name: "Embedded debugging",
  });
  await debugMenu.focus();
  await page.keyboard.press("ArrowRight");
  await expect(
    context.getByRole("menu", { name: "Embedded debugging" }),
  ).toBeInViewport();
  await expect(
    context.locator('[data-action="terminal.serialSizeInsert"]'),
  ).toBeVisible();
  await page.keyboard.press("ArrowLeft");
  await context
    .getByRole("menuitem", { name: "Select all", exact: true })
    .click();
  await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
  const previousClipboard = await desktop.evaluate(({ clipboard }) =>
    clipboard.readText(),
  );
  try {
    await openTerminalMenu();
    const copyForAI = context.getByRole("menuitem", {
      name: "Copy selection for AI",
      exact: true,
    });
    await expect(copyForAI).toBeEnabled();
    await copyForAI.click();
    await expect
      .poll(() => desktop.evaluate(({ clipboard }) => clipboard.readText()))
      .toContain("ChannelTerm isolated Host ready");
  } finally {
    await desktop.evaluate(
      ({ clipboard }, text) => clipboard.writeText(text),
      previousClipboard,
    );
  }
  await openTerminalMenu();
  await context.getByRole("menuitem", { name: "View Agent Activity" }).click();
  await expect(scope).toHaveValue("current");
  await expect(panel).not.toContainText("terminal_list_sessions");

  await desktop.evaluate(({ dialog }, directory) => {
    dialog.showOpenDialog = async () => ({
      canceled: false,
      filePaths: [directory],
    });
  }, profile);
  await openTerminalMenu();
  await context
    .getByRole("menuitem", { name: "Start continuous recording" })
    .click();
  const recording = page.locator(".recording-dialog");
  await recording
    .getByRole("button", { name: "Choose folder and start recording" })
    .click();
  await expect(recording.locator(".recording-list strong")).toHaveText(
    "Recording",
  );
  await recording.getByRole("button", { name: "Close", exact: true }).click();
  await openTerminalMenu();
  await context
    .getByRole("menuitem", { name: "Stop recording", exact: true })
    .click();
  await expect
    .poll(async () =>
      page.evaluate(async () => {
        const result = await window.channelterm.recordings();
        return result.ok ? result.value[0]?.state : undefined;
      }),
    )
    .toBe("stopped");

  // Present deterministic transfer observations alongside real MCP calls.
  // Test data traverses the production Main validator and Preload bridge.
  await desktop.evaluate(
    (_electron, { sessionId, agentId, displayName }) => {
      const original = globalThis.fetch;
      globalThis.monitorFixture = {
        bytes: 256,
        state: "running",
        started: Date.now() - 3_000,
        queries: 0,
      };
      globalThis.fetch = async (input, init) => {
        const response = await original(input, init);
        const url = new URL(input instanceof Request ? input.url : input);
        if (url.pathname !== "/gui/v1/agent-activity" || !response.ok)
          return response;
        const state = globalThis.monitorFixture;
        state.queries++;
        const snapshot = await response.json();
        const filter = url.searchParams.get("agent_id");
        const status = url.searchParams.get("status");
        if (
          !url.searchParams.has("recent_before") &&
          (!filter || filter === agentId) &&
          (!status || status === "completed") &&
          url.searchParams.get("session_id") === sessionId
        ) {
          snapshot.recent.push({
            call_id: "CALL-fixture-transfer",
            agent_id: agentId,
            display_name: displayName,
            tool_name: "file_transfer",
            session_id: sessionId,
            operation_details: { direction: "send" },
            started_at: new Date(state.started).toISOString(),
            finished_at: new Date(state.started + 2).toISOString(),
            duration_ms: 2,
            status: "completed",
            progress: {
              bytes: state.bytes,
              total_bytes: 1024,
              job_state: state.state,
            },
          });
        }
        return Response.json(snapshot);
      };
    },
    { sessionId, agentId: first.identity.agent_id, displayName },
  );

  const terminal = page.locator(".xterm-helper-textarea");
  await terminal.focus();
  const running = panel.locator(".agent-activity-running");
  const recent = panel.locator(".agent-activity-scroll > section").nth(1);
  const job = panel.getByRole("button").filter({ hasText: "file_transfer" });
  const waits = Promise.all(
    [first.client, second.client].map(async (client) => {
      const initialRead = await client.callTool({
        name: "terminal_read",
        arguments: { session_id: sessionId, max_bytes: 128 },
      });
      const cursor = initialRead.structuredContent.next;
      return client.callTool({
        name: "terminal_wait",
        arguments: { session_id: sessionId, cursor, timeout_ms: 45_000 },
      });
    }),
  );
  // Preserve the original assertion if cleanup closes the outstanding waits.
  void waits.catch(() => {});
  const waitRows = running
    .getByRole("button")
    .filter({ hasText: "terminal_wait" });
  await expect(waitRows).toHaveCount(2, { timeout: 10_000 });
  assert.equal(
    new Set(await waitRows.locator(".agent-activity-tag").allTextContents())
      .size,
    2,
  );
  await expect(waitRows.first()).toContainText("Isolated echo");
  await expect(waitRows.first()).not.toContainText(sessionId);
  await expect(job.locator("progress")).toHaveAttribute("value", "256");
  await expect(job).toContainText("Running");
  await expect(terminal).toBeFocused();
  await expect(recent.getByRole("button").first()).toContainText(
    "terminal_read",
  );
  await page.mouse.move(20, 15);
  await page.screenshot({ path: "test-results/agent-activity.png" });

  const statuses = panel.getByLabel("Status", { exact: true });
  await statuses.selectOption("running");
  await expect(job).toBeVisible();
  await expect(
    recent.getByRole("button").filter({ hasText: "terminal_read" }),
  ).toHaveCount(0);
  const agentFilter = panel.getByLabel("Agent", { exact: true });
  await agentFilter.fill(second.identity.agent_id);
  await expect(waitRows).toHaveCount(1);
  await expect(job).toHaveCount(0);
  await agentFilter.fill("");
  await statuses.selectOption("");
  await expect(waitRows).toHaveCount(2);

  await job.click();
  await expect(dialog).toContainText("Completed");
  await expect(dialog).toContainText("Running");
  await expect(dialog).toContainText("2 ms");
  await expect(dialog).toContainText(sessionId);
  await desktop.evaluate(() => {
    globalThis.monitorFixture.bytes = 768;
  });
  await expect(dialog).toContainText("768 / 1,024");
  await dialog.getByRole("button", { name: "Close" }).click();

  const heading = right.getByRole("heading", { name: "Agent Activity" });
  const closeRight = right.getByRole("button", {
    name: "Hide secondary sidebar",
  });
  await expect(heading).toBeVisible();
  await expect(right.getByRole("tab")).toHaveCount(0);
  await closeRight.click();
  await expect(panel).toBeHidden();
  await expect(panel.locator(".agent-activity-row")).toHaveCount(0);
  const hiddenCount = await desktop.evaluate(
    () => globalThis.monitorFixture.queries,
  );
  await page.waitForTimeout(1150);
  assert.equal(
    await desktop.evaluate(() => globalThis.monitorFixture.queries),
    hiddenCount,
  );

  await fixture.command("output", "activity-monitor-safe-output");
  for (const result of await waits)
    assert.equal(Boolean(result.isError), false);
  await nativeAction(desktop, "view.agentActivity");
  await expect(
    recent.getByRole("button").filter({ hasText: "terminal_wait" }),
  ).toHaveCount(2);
  await expect(page.locator(".xterm-rows")).toContainText(
    "activity-monitor-safe-output",
  );
  await expect(panel).not.toContainText("activity-monitor-safe-output");
  await expect(job.locator("progress")).toHaveAttribute("value", "768");
  await desktop.evaluate(() => {
    Object.assign(globalThis.monitorFixture, {
      bytes: 1024,
      state: "completed",
    });
  });
  await expect(
    recent.getByRole("button").filter({ hasText: "file_transfer" }),
  ).toContainText("1,024 / 1,024");
  await expect(
    running.getByRole("button").filter({ hasText: "file_transfer" }),
  ).toHaveCount(0);

  const secondSession = await observer.openConnection({
    kind: "serial",
    port: "COM8",
    baud: 115200,
    dataBits: 8,
    parity: "none",
    stopBits: "1",
    flowControl: "none",
    label: "Other fixture session",
  });
  await chooseSession(page, /Other fixture session/, secondSession.sessionId);
  await expect(recent).toContainText("No activity");
  await chooseSession(page, /SER-1/);
  await expect(recent).toContainText("terminal_wait");

  await nativeAction(desktop, "session.info");
  const sessionStatus = bottom.getByRole("tabpanel", {
    name: "Session status",
  });
  await expect(sessionStatus.locator("dd")).toHaveText([
    "Isolated echo",
    "Open",
    "in-memory",
    "serial",
    sessionId,
  ]);
  await expect(heading).toBeVisible();
  await expect(right.locator(".session-details")).toHaveCount(0);
  await page.screenshot({ path: "test-results/session-status-details.png" });

  await nativeAction(desktop, "view.transfers");
  const transferTab = bottom.getByRole("tab", { name: "File transfers" });
  const sessionActivity = bottom.getByRole("tab", { name: "Session activity" });
  await dragBefore(page, sessionActivity, transferTab);
  await expect(bottom.getByRole("tab")).toHaveText([
    "Session activity",
    "File transfers",
    "Session status",
  ]);
  await expect(transferTab).toHaveAttribute("aria-selected", "true");
  await bottom.getByRole("button", { name: "Hide panel" }).click();
  await nativeAction(desktop, "view.panel");
  await expect(transferTab).toHaveAttribute("aria-selected", "true");
  await nativeAction(desktop, "view.status");
  const statusTab = bottom.getByRole("tab", { name: "Session status" });
  await expect(statusTab).toHaveAttribute("aria-selected", "true");
  await bottom.getByRole("button", { name: "Hide panel" }).click();

  const resizer = right.getByRole("separator");
  await expect(right).toHaveCSS("width", "336px");
  await resizer.focus();
  await page.keyboard.press("ArrowLeft");
  await expect(right).toHaveCSS("width", "346px");
  await closeRight.click();
  await expect(right).toBeHidden();
  await page.locator('[data-layout="view.auxiliary"]').click();
  await expect(heading).toBeVisible();
  await expect(right).toHaveCSS("width", "346px");
  await page.reload();
  await expect(heading).toBeVisible();
  await expect(right).toHaveCSS("width", "346px");
  await expect(bottom).toBeHidden();
  await nativeAction(desktop, "view.panel");
  await expect(bottom.getByRole("tab").first()).toHaveText("Session activity");
  await expect(statusTab).toHaveAttribute("aria-selected", "true");
  await bottom.getByRole("button", { name: "Hide panel" }).click();
  await connect(page);
  await nativeAction(desktop, "view.agentActivity");
  await expect(panel).toContainText("terminal_wait");

  await compact(desktop, page, 1);
  for (const locale of locales) {
    const i18n = setupI18n({ locale, messages: menuCatalogs });
    await page.bringToFront();
    await nativeAction(desktop, "language." + locale);
    await expect(panel.locator(".agent-activity-scope")).toHaveAttribute(
      "aria-label",
      i18n._("activitySidebar.scope"),
    );
    await expect(panel).toContainText(
      i18n._("activityMonitor.tool.terminal_wait"),
    );
    await expect(panel).toContainText("terminal_wait");
    await compact(desktop, page, 1);
    await openTerminalMenu();
    await expect(
      context.getByRole("menuitem", { name: i18n._("terminal.agentActivity") }),
    ).toBeVisible();
    await expect(context).toBeInViewport({ ratio: 1 });
    await expect(
      context.getByRole("menuitem", {
        name: i18n._("details.title"),
        exact: true,
      }),
    ).toBeInViewport({ ratio: 1 });
    if (locale === "zh-CN") {
      await page.screenshot({
        path: "test-results/terminal-context-menu-zh.png",
      });
    }
    await page.keyboard.press("Escape");
    await expect(
      page.locator(".terminal-view:visible .xterm-helper-textarea"),
    ).toBeFocused();
  }
  await nativeAction(desktop, "language.en");
  await nativeAction(desktop, "host.disconnect");
  await expect(panel).toContainText("Agent activity is unavailable");
  await expect(panel.locator(".agent-activity-row")).toHaveCount(0);
  assert.equal(
    (await observer.list()).find((entry) => entry.session_id === sessionId)
      .state,
    "open",
  );
  await observer.detach(observation.id);
  await desktop.close();
  desktop = undefined;

  for (const scale of [1.75, 2]) {
    desktop = await launch(scale);
    page = await desktop.firstWindow({ timeout: 15_000 });
    page.setDefaultTimeout(10_000);
    await connect(page);
    await chooseSession(page, /SER-1/);
    await nativeAction(desktop, "view.agentActivity");
    await expect(page.locator(panelSelector)).toContainText("terminal_wait");
    await compact(desktop, page, scale);
    await expect(page.locator(".statusbar")).toHaveCSS("height", "24px");
    await expect(page.getByTestId("control-takeover")).toBeInViewport();
    await expect(page.locator(".status-permissions")).toBeInViewport();
    await page.screenshot({
      path: `test-results/agent-activity-dpi-${Math.round(scale * 100)}.png`,
    });
    if (scale === 1.75) {
      await nativeAction(desktop, "language.zh-CN");
      const label = page.locator("#agent-activity-heading");
      await expect(label).toHaveText("Agent 活动");
      await expect(label).toHaveCSS("line-height", "16px");
      await page.screenshot({
        path: "test-results/agent-activity-label-zh-175.png",
      });
    }
    await desktop.close();
    desktop = undefined;
  }
  console.log(
    "Agent Activity desktop acceptance passed at 100%, 175% and 200% scaling",
  );
} finally {
  await desktop?.close();
  await observer.disconnect();
  await Promise.all(clients.map((client) => client.close()));
  await fixture.stop();
  await rm(profile, { recursive: true, force: true });
}
