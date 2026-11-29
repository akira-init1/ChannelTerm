import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { _electron as electron, expect } from "@playwright/test";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { startFixture } from "../tests/fixture.ts";
import { chooseSession } from "./session-picker.mjs";

const profile = await mkdtemp(join(tmpdir(), "channelterm-activity-desktop-"));
const fixture = await startFixture();
const mcp = new Client({ name: "activity-monitor-test", version: "1" });
let desktop;
try {
  const operator = { Authorization: `Bearer ${fixture.token}` };
  const registration = await fetch(
    new URL("/gui/v1/agents", fixture.endpoint),
    {
      method: "POST",
      headers: { ...operator, "Content-Type": "application/json" },
      body: JSON.stringify({
        action: "add",
        agent_type: "opencode",
        display_name: "Monitor Fixture Agent",
      }),
    },
  );
  assert.equal(registration.status, 200);
  const { identity, credential } = await registration.json();
  const agentHeaders = { Authorization: `Bearer ${credential}` };
  const activityURL = new URL("/gui/v1/agent-activity", fixture.endpoint);
  const denied = await fetch(activityURL, { headers: agentHeaders });
  assert.equal(denied.status, 403);
  await denied.body?.cancel();
  await mcp.connect(
    new StreamableHTTPClientTransport(new URL(fixture.endpoint), {
      requestInit: { headers: agentHeaders },
    }),
  );
  const list = await mcp.callTool({
    name: "terminal_list_sessions",
    arguments: {},
  });
  const sessionId = list.structuredContent.sessions[0].session_id;
  const env = {
    ...process.env,
    CHANNELTERM_GUI_ENDPOINT: fixture.endpoint,
    CHANNELTERM_HTTP_AUTH_TOKEN: fixture.token,
    CHANNELTERM_GUI_DEV_URL: "",
  };
  delete env.ELECTRON_RUN_AS_NODE;
  desktop = await electron.launch({
    args: [`--user-data-dir=${profile}`, "--lang=en-US", "."],
    env,
    timeout: 30_000,
  });
  const page = await desktop.firstWindow({ timeout: 15_000 });
  await page.locator('[data-menu="host"]').click();
  await page.locator('[role="menu"] [data-action="host.connect"]').click();
  await expect(page.locator(".host-panel .connection")).toHaveText(
    "Host connected",
  );
  await page
    .getByRole("button", { name: "AI Integration", exact: true })
    .click();
  await page
    .locator(".agent-page")
    .getByRole("button", { name: "Agent Activity", exact: true })
    .click();
  const panel = page.locator("#panel-content-agentActivity");
  await expect(panel).toContainText("terminal_list_sessions");
  await expect(panel).toContainText("Global");
  await expect(panel).toContainText("Monitor Fixture Agent");
  await expect(panel).toContainText(identity.agent_id);
  await expect(panel.locator("img").first()).toBeVisible();
  await panel.getByRole("button", { name: "Current terminal" }).click();
  await expect(panel).toContainText("Select a terminal");
  await page
    .locator(".agent-page")
    .getByRole("button", { name: "Close", exact: true })
    .click();
  await chooseSession(page, /SER-1/);
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await expect(panel).not.toContainText("terminal_list_sessions");

  const read = await mcp.callTool({
    name: "terminal_read",
    arguments: { session_id: sessionId, max_bytes: 10 },
  });
  const waiting = mcp.callTool({
    name: "terminal_wait",
    arguments: {
      session_id: sessionId,
      cursor: read.structuredContent.next,
      timeout_ms: 20000,
    },
  });
  await expect(
    panel.getByRole("row").filter({ hasText: /terminal_wait/ }),
  ).toContainText("Running", { timeout: 10000 });
  await fixture.command("output", "activity-monitor-safe-output");
  assert.equal(Boolean((await waiting).isError), false);
  await expect(
    panel.getByRole("row").filter({ hasText: /terminal_wait/ }),
  ).toContainText("Completed");
  await expect(page.locator(".xterm-rows")).toContainText(
    "activity-monitor-safe-output",
  );
  await expect(panel).not.toContainText("activity-monitor-safe-output");

  await desktop.evaluate(({ Menu }) =>
    Menu.getApplicationMenu().getMenuItemById("language.ja").click(),
  );
  await expect(panel).toContainText("端末の出力を待つ");
  await expect(panel).toContainText("terminal_wait");
  await desktop.evaluate(({ Menu }) =>
    Menu.getApplicationMenu().getMenuItemById("language.en").click(),
  );
  await page.getByRole("tab", { name: "Session activity" }).click();
  await expect(panel).toBeHidden();
  await page.locator('[data-menu="view"]').click();
  await page
    .locator('[role="menu"] [data-action="view.agentActivity"]')
    .click();
  await expect(panel).toBeVisible();
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await expect(panel).toContainText("terminal_wait");
  console.log("Agent Activity desktop acceptance passed");
} finally {
  await desktop?.close();
  await mcp.close();
  await fixture.stop();
  await rm(profile, { recursive: true, force: true });
}
