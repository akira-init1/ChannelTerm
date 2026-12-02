import { recordDesktopFailure } from "./desktop-diagnostics.mjs";
import { clickNativeMenu } from "./native-menu.mjs";
import { chooseSession, openPicker } from "./session-picker.mjs";
import { checkUBoot } from "./uboot-checks.mjs";
import { checkLineSidebar } from "./line-sidebar-checks.mjs";
import { checkDebugSend } from "./debug-send-checks.mjs";
import { checkWorkbenchLocales } from "./workbench-i18n-checks.mjs";
import { checkIdle } from "./idle-checks.mjs";
import { checkHostSettings } from "./host-settings-checks.mjs";
import { checkRecordings } from "./recording-checks.mjs";
import { checkMCPSetup } from "./mcp-setup-checks.mjs";
import { checkAgentHandoff } from "./agent-handoff-checks.mjs";
import { checkControl } from "./control-checks.mjs";
import { checkDirectory } from "./directory-checks.mjs";
import { checkWorkspace } from "./workspace-checks.mjs";
import { checkDebugOverview } from "./debug-checks.mjs";
import { checkFiles } from "./file-checks.mjs";
import { checkTerminalControls } from "./terminal-checks.mjs";
import { checkTerminalStyles } from "./highlight-checks.mjs";
import { checkTerminalSearch } from "./search-checks.mjs";
import { checkCommandFolding } from "./output-fold-checks.mjs";
import { checkTargetCopy } from "./target-copy-checks.mjs";
import { checkActivity } from "./activity-checks.mjs";
import { checkDiagnostics } from "./diagnostic-checks.mjs";
import assert from "node:assert/strict";
import { _electron as electron, expect } from "@playwright/test";
import { startFixture } from "../tests/fixture.ts";
import { HostClient } from "../src/main/host/client.ts";
import { tokenVariable } from "../src/main/agent-environment.ts";
import { checkConnections } from "./connection-checks.mjs";
import { checkStartup } from "./startup-checks.mjs";
import { checkWindows } from "./window-checks.mjs";
import { checkSplits } from "./split-checks.mjs";
import { checkConnectionHighlights } from "./connection-highlight-checks.mjs";
import {
  checkCompactLayout,
  checkWorkbenchPanels,
  expectWindowWidth,
} from "./layout-checks.mjs";
import { randomBytes } from "node:crypto";
import {
  copyFile,
  mkdir,
  mkdtemp,
  readFile,
  rm,
  writeFile,
} from "node:fs/promises";
import { resolve } from "node:path";
import { createServer } from "vite";
import {
  checkOfflineMenus,
  checkAttachedMenus,
  checkContextTargets,
  checkClosedMenus,
  checkMenuAvailability,
  exitFromMenu,
  exitFromNativeMenu,
} from "./menu-checks.mjs";

// Resize the native window rather than emulating a browser viewport. Check that
// chrome stays visible and xterm follows its container without body scrolling.
async function checkLayout(desktop, page, state) {
  for (const [width, height] of [
    [760, 500],
    [1180, 780],
    [1500, 900],
  ]) {
    await desktop.evaluate(
      ({ BrowserWindow }, size) => {
        BrowserWindow.getAllWindows()[0].setSize(...size);
      },
      [width, height],
    );
    await expectWindowWidth(page, width);
    await expect
      .poll(() =>
        page.evaluate(() => {
          const rect = (selector) =>
            document.querySelector(selector).getBoundingClientRect();
          // DOM rectangles use fractional CSS pixels, even at shared edges.
          const pixel = 1 / window.devicePixelRatio;
          const aligned = (a, b) => Math.abs(a - b) < pixel;
          const within = (edge, limit) => edge - limit < pixel;
          const top = rect(".topbar");
          const side = rect(".sidebar");
          const main = rect("main");
          const bottom = rect(".statusbar");
          const surface = rect(".terminal-surface, .terminal-empty");
          const textView = document
            .querySelector(".terminal-view")
            ?.getBoundingClientRect();
          const panel = rect(".bottom-panel");
          const screen = document
            .querySelector(".xterm-screen")
            ?.getBoundingClientRect();
          return {
            top: aligned(
              top.top,
              document
                .querySelector(".window-titlebar")
                ?.getBoundingClientRect().bottom ?? 0,
            ),
            sidebar:
              aligned(side.top, top.bottom) && aligned(main.left, side.right),
            bottom:
              within(bottom.bottom, innerHeight) &&
              aligned(bottom.top, main.bottom),
            right: within(main.right, innerWidth),
            width: surface.width > innerWidth * 0.6,
            height:
              surface.height + panel.height > innerHeight * 0.5 &&
              surface.height > 80,
            scroll:
              document.documentElement.scrollWidth <= innerWidth &&
              document.documentElement.scrollHeight <= innerHeight,
            terminal:
              !screen ||
              (textView &&
                screen.right <= textView.right &&
                screen.bottom <= textView.bottom),
          };
        }),
      )
      .toEqual({
        top: true,
        sidebar: true,
        bottom: true,
        right: true,
        width: true,
        height: true,
        scroll: true,
        terminal: true,
      })
      .catch(async (error) => {
        console.error(
          state,
          width,
          height,
          await page.evaluate(() =>
            [".terminal-view", ".xterm", ".xterm-screen"].map((selector) => ({
              selector,
              rect: document
                .querySelector(selector)
                ?.getBoundingClientRect()
                .toJSON(),
            })),
          ),
        );
        await page.screenshot({
          path: "test-results/workbench-layout-failure.png",
        });
        throw error;
      });
    if (state === "long-list") {
      await expect(
        page.locator(".session-picker input[type=search]"),
      ).toBeInViewport();
    } else {
      await expect(
        page.getByRole("button", {
          name: /Connect to Host|Disconnect from Host|Retry connection/,
        }),
      ).toBeInViewport();
      await expect(
        page.getByRole("searchbox", { name: "Search Sessions" }),
      ).toBeInViewport();
    }
    if (width === 760) {
      if (state === "disconnected") {
        await expect(page.locator(".welcome-recent p")).toBeInViewport();
        await expect(page.locator(".welcome-links")).toBeInViewport();
      }
      await page.screenshot({
        path: `test-results/workbench-${state}-compact.png`,
      });
    }
  }
  await desktop.evaluate(({ BrowserWindow }) =>
    BrowserWindow.getAllWindows()[0].setSize(1180, 780),
  );
}

// Main resolves the file CLI relative to its bundle. Use the same executable
// the fixture built for the unit tests, including on a fresh checkout.
const executableSuffix = process.platform === "win32" ? ".exe" : "";
await mkdir("dist/files", { recursive: true });
await copyFile(
  resolve("test-results", `files${executableSuffix}`),
  resolve("dist/files", `channelterm${executableSuffix}`),
);
const fixture = await startFixture();
console.log(
  `Desktop fixture pid=${fixture.process.pid} port=${new URL(fixture.endpoint).port}`,
);
// Shortcut settings persist: keep every test window off the user's GUI profile.
const profile = await mkdtemp(resolve("test-results/desktop-profile-"));
const codexProfile = resolve(profile, "codex-profile");
await mkdir(codexProfile);
const profilePreload = resolve(profile, "profile.cjs");
await writeFile(
  profilePreload,
  `const { app } = require("electron");\napp.setPath("userData", ${JSON.stringify(profile)});\napp.setPath("sessionData", ${JSON.stringify(profile)});\n`,
);
const preloadArgs = ["-r", profilePreload];
const launchArgs = [...preloadArgs, "--lang=en-US", "."];
const observer = new HostClient(fixture.endpoint, fixture.token);
const desktopEnvironment = {
  ...process.env,
  CODEX_HOME: codexProfile,
  APPDATA: profile,
  XDG_CONFIG_HOME: profile,
  // macOS Go user configuration is HOME/Library/Application Support.
  ...(process.platform === "darwin" ? { HOME: profile } : {}),
  CHANNELTERM_GUI_ENDPOINT: fixture.endpoint,
  CHANNELTERM_HTTP_AUTH_TOKEN: fixture.token,
  CHANNELTERM_GUI_DEV_URL: "",
};
delete desktopEnvironment.ELECTRON_RUN_AS_NODE;
let desktop;
let devServer;
let scenarioError;
try {
  if (process.argv.includes("--dev")) {
    const nonce = randomBytes(16).toString("hex");
    devServer = await createServer({ html: { cspNonce: nonce } });
    await devServer.listen();
    desktopEnvironment.CHANNELTERM_GUI_DEV_URL = "http://127.0.0.1:5173";
    desktopEnvironment.CHANNELTERM_GUI_DEV_NONCE = nonce;
  }
  await observer.connect();
  const sessionId = (await observer.list())[0].session_id;
  const attachment = await observer.attach(sessionId);
  desktop = await electron.launch({
    args: launchArgs,
    env: desktopEnvironment,
  });
  const page = await desktop.firstWindow();
  assert.equal(
    await desktop.evaluate(({ app }) => app.getPath("sessionData")),
    profile,
  );
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await expect(
    page.getByRole("navigation", { name: "Application menu", exact: true }),
  ).toBeVisible();
  const welcome = page.locator(".welcome-page");
  await expect(
    welcome.getByRole("heading", { name: "ChannelTerm", exact: true }),
  ).toBeVisible();
  await expect
    .poll(() => welcome.locator("img").evaluate((img) => img.naturalWidth))
    .toBeGreaterThan(0);
  await expect(page.locator(".topbar")).toHaveCSS("height", "32px");
  if (process.platform === "win32") {
    const titlebar = page.locator(".window-titlebar");
    await expect(titlebar).toHaveText("ChannelTerm");
    await expect(titlebar).toHaveCSS("font-size", "12px");
    await expect(titlebar.locator("img")).toHaveCSS("width", "22px");
    await expect
      .poll(() =>
        titlebar.evaluate((bar) => {
          const reserved =
            navigator.windowControlsOverlay.getTitlebarAreaRect();
          const bounds = bar.getBoundingClientRect();
          return (
            Math.abs(bounds.height - 30) <= 1 &&
            Math.abs(bounds.width - reserved.width) <= 1 &&
            reserved.width < window.innerWidth &&
            bar.querySelector("img").naturalWidth > 0
          );
        }),
      )
      .toBe(true);
  }
  await expect(page.locator(".brand-mark")).toHaveCount(0);
  await expect(page.getByText("Desktop preview", { exact: true })).toHaveCount(
    0,
  );
  await expect(
    page.getByText("Terminal workspace", { exact: true }),
  ).toHaveCount(0);
  await checkOfflineMenus(desktop, page);
  await checkWorkbenchLocales(desktop, page);
  await expect
    .poll(() =>
      desktop.evaluate(({ BrowserWindow }) =>
        BrowserWindow.getAllWindows()[0].isVisible(),
      ),
    )
    .toBe(true);
  const preferences = await desktop.evaluate(({ BrowserWindow }) =>
    BrowserWindow.getAllWindows()[0].webContents.getLastWebPreferences(),
  );
  assert.equal(preferences.sandbox, true);
  assert.equal(preferences.contextIsolation, true);
  assert.equal(preferences.nodeIntegration, false);
  assert.deepEqual(
    await page.evaluate(() => [typeof window.require, typeof window.process]),
    ["undefined", "undefined"],
  );
  assert.equal(
    await page.evaluate(
      async () => (await window.channelterm.attach({})).error.code,
    ),
    "invalid_input",
  );
  await expect(welcome.getByRole("status")).toHaveText("No Host connected");
  await expect(welcome.getByText("No connections used yet.")).toBeVisible();
  await expect(
    welcome.getByRole("button", { name: "New Connection", exact: true }),
  ).toBeDisabled();
  await expect(
    welcome.getByRole("button", { name: "Attach Session", exact: true }),
  ).toBeDisabled();
  const aiIntegration = welcome.getByRole("button", {
    name: "AI Integration",
    exact: true,
  });
  await aiIntegration.click();
  const integration = page.locator(".agent-page");
  await expect(
    integration.getByRole("heading", { name: "AI Integration" }),
  ).toBeVisible();
  await integration.getByRole("combobox").selectOption("all");
  await expect(
    integration.locator("li").filter({ hasText: "Codex" }),
  ).toBeVisible({ timeout: 30000 });
  await expect(
    integration.getByRole("button", { name: "View token" }),
  ).toHaveCount(0);
  await expect(
    integration
      .locator(".agent-server")
      .getByRole("button", { name: "Host information and connection" }),
  ).toBeEnabled();
  await integration.getByRole("searchbox").fill("no-matching-agent");
  await expect(integration.locator("li")).toHaveCount(0);
  await integration
    .getByRole("button", { name: "Connect a third-party Agent" })
    .click();
  const offlineHandoff = page.getByRole("dialog", {
    name: "Connect a third-party Agent",
  });
  await expect(offlineHandoff).toContainText(
    "Connect to a Host with Agent management access",
  );
  await expect(
    offlineHandoff.getByRole("button", {
      name: "Create identity and generate configuration",
    }),
  ).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(offlineHandoff).toHaveCount(0);
  await integration.getByRole("searchbox").fill("CoDeX");
  await integration.getByRole("combobox").selectOption("registered");
  await expect(integration.locator("li")).toHaveCount(0);
  await integration.getByRole("combobox").selectOption("all");
  await expect(integration.locator("li")).toHaveCount(1);
  await expect
    .poll(() =>
      integration.locator("li img").evaluate((img) => img.naturalWidth),
    )
    .toBeGreaterThan(0);
  await integration.getByRole("button", { name: "Detect again" }).click();
  await expect(
    integration.getByRole("button", { name: "Detect again" }),
  ).toBeEnabled({ timeout: 30000 });
  await integration.getByRole("button", { name: "Close" }).click();
  await expect(
    page.getByRole("button", {
      name: /MCP|transfer|Agent|Start Host|New Session/i,
    }),
  ).toHaveCount(0);
  await checkLayout(desktop, page, "disconnected");
  const shortcuts = await welcome
    .locator(".welcome-actions button")
    .evaluateAll((buttons) =>
      buttons.map((button) => {
        const { x, y, width } = button.getBoundingClientRect();
        return { x, y, width };
      }),
    );
  assert.equal(new Set(shortcuts.map(({ y }) => y)).size, 1);
  assert.ok(
    shortcuts.every(({ width }) => Math.abs(width - shortcuts[0].width) < 1),
  );
  assert.ok(shortcuts[0].x < shortcuts[1].x && shortcuts[1].x < shortcuts[2].x);
  await page.screenshot({ path: "test-results/workbench-disconnected.png" });
  await welcome.getByRole("button", { name: "View All" }).click();
  const offlineHistory = page.getByRole("dialog", {
    name: "Recent and saved connections",
  });
  await expect(
    offlineHistory.getByText("No connections used yet."),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(offlineHistory).toHaveCount(0);
  await welcome.getByRole("button", { name: "Settings", exact: true }).click();
  const display = page.getByRole("dialog", { name: "Display", exact: true });
  await expect(display).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(display).toHaveCount(0);
  await desktop.evaluate(({ shell }) => {
    globalThis.originalWelcomeOpenExternal = shell.openExternal;
    globalThis.welcomeLinks = [];
    shell.openExternal = async (url) => {
      globalThis.welcomeLinks.push(url);
    };
  });
  try {
    await welcome.getByRole("button", { name: "GitHub", exact: true }).click();
    await welcome
      .getByRole("button", { name: "Documentation", exact: true })
      .click();
    await expect
      .poll(() => desktop.evaluate(() => globalThis.welcomeLinks))
      .toEqual([
        "https://github.com/akira-init1/ChannelTerm",
        "https://github.com/akira-init1/ChannelTerm/blob/main/docs/README.md",
      ]);
  } finally {
    await desktop.evaluate(({ shell }) => {
      shell.openExternal = globalThis.originalWelcomeOpenExternal;
      delete globalThis.originalWelcomeOpenExternal;
      delete globalThis.welcomeLinks;
    });
  }
  await page.getByRole("button", { name: "Connect to Host..." }).click();
  await expect(
    page.locator(".host-panel").getByText("Host connected", { exact: true }),
  ).toBeVisible();
  await aiIntegration.click();
  await expect(
    integration.getByText(fixture.endpoint, { exact: true }),
  ).toBeVisible();
  await expect(
    integration.getByText("Authenticated", { exact: true }),
  ).toBeVisible({ timeout: 30000 });
  assert.equal((await integration.innerText()).includes(fixture.token), false);
  const agentFilter = integration.locator("select");
  await expect(agentFilter).toHaveValue("installed");
  await expect(agentFilter.locator('option[value="all"]')).toHaveText(
    "All agents (4)",
  );
  await checkAgentHandoff(desktop, page, fixture, observer, profile);
  await agentFilter.selectOption("all");
  for (const name of ["Claude Code", "Codex", "OpenCode", "Pi"]) {
    const row = integration.getByRole("listitem").filter({
      has: page.getByText(name, { exact: true }),
    });
    await expect(row).toBeVisible();
    await expect(row.locator("img")).toHaveJSProperty("complete", true);
    assert.ok(await row.locator("img").evaluate((img) => img.naturalWidth > 0));
  }
  const agentSearch = integration.getByRole("searchbox");
  await agentSearch.fill("claude");
  await expect(integration.getByRole("listitem")).toHaveCount(1);
  await expect(
    integration.getByText("Claude Code", { exact: true }),
  ).toBeVisible();
  await agentSearch.clear();
  await agentFilter.selectOption("registered");
  await expect(integration.getByText("No matching agents")).toBeVisible();
  await agentFilter.selectOption("all");
  await integration.getByRole("button", { name: "Detect again" }).click();
  await expect(integration.getByText("Codex", { exact: true })).toBeVisible();
  await expect(
    integration.getByRole("button", { name: "Detect again" }),
  ).toBeEnabled();
  await expect(agentFilter).toHaveValue("all");
  await expect(
    integration.getByRole("button", { name: "View token" }),
  ).toHaveCount(0);
  assert.equal((await integration.innerText()).includes(fixture.token), false);
  const saveCredentialPath = resolve(profile, "disposable-codex-agent-token");
  await desktop.evaluate(({ dialog }, filePath) => {
    globalThis.identitySave = dialog.showSaveDialog;
    dialog.showSaveDialog = async () => ({ canceled: false, filePath });
  }, saveCredentialPath);
  let registeredID;
  try {
    await integration.getByLabel("Agent type", { exact: true }).fill("codex");
    await integration
      .getByLabel("Display name", { exact: true })
      .fill("Acceptance identity");
    await integration.getByRole("button", { name: "Create identity" }).click();
    const identity = integration
      .getByRole("listitem")
      .filter({ hasText: "Acceptance identity" });
    await expect(identity).toBeVisible();
    registeredID = await identity.locator("code").innerText();
    assert.match(registeredID, /^CL-[a-f0-9]{32}$/);
    const issued = (await readFile(saveCredentialPath, "utf8")).trim();
    assert.match(issued, /^[a-f0-9]{64}$/);
    assert.notEqual(issued, fixture.token);
    assert.ok(!(await integration.innerText()).includes(issued));
  } finally {
    await desktop.evaluate(({ dialog }) => {
      dialog.showSaveDialog = globalThis.identitySave;
      delete globalThis.identitySave;
    });
  }
  const serviceName = "channelterm-" + registeredID.toLowerCase();
  const opencodeRow = integration
    .getByRole("listitem")
    .filter({ has: page.getByText("OpenCode", { exact: true }) });
  if (
    await opencodeRow.getByRole("button", { name: "Setup guide" }).isVisible()
  ) {
    await opencodeRow.getByRole("button", { name: "Setup guide" }).click();
    const guide = page.getByRole("dialog", { name: "OpenCode · Setup guide" });
    await expect(guide).toContainText(fixture.endpoint);
    await expect(guide).toContainText("opencode mcp list");
    await expect(
      guide.getByRole("button", { name: "Copy configuration" }),
    ).toBeEnabled();
    assert.equal((await guide.innerText()).includes(fixture.token), false);
    await guide.getByRole("button", { name: "Close" }).click();
  }
  const codexRow = integration.getByRole("listitem").filter({
    has: page.getByText("Codex", { exact: true }),
  });
  const selectManually = codexRow.getByRole("button", {
    name: "Select manually...",
  });
  const pathActions = codexRow.getByRole("button", {
    name: "Codex · Executable actions",
  });
  const agentMenu = page.getByRole("menu", { name: "Workbench menu" });
  const needsManualSelection = await selectManually.isVisible();
  if (
    !needsManualSelection &&
    !(await codexRow.getByText(/Incompatible CLI|Detection failed/).isVisible())
  ) {
    const config = resolve(codexProfile, "config.toml");
    const original = await readFile(config).catch((error) => {
      if (error.code !== "ENOENT") throw error;
      return undefined;
    });
    const other =
      '\n[mcp_servers.other_fixture]\nurl = "http://127.0.0.1:1/mcp"\n';
    const old =
      `[mcp_servers.${serviceName}]\nurl = "http://127.0.0.1:31337/private-path?key=fixture-private"\nhttp_headers = { Authorization = "Bearer fixture-old-token" }\n` +
      other;
    const rescan = () =>
      integration.getByRole("button", { name: "Detect again" }).click();
    try {
      await writeFile(config, old);
      await rescan();
      await codexRow.getByRole("button", { name: "Resolve conflict" }).click();
      const comparison = page.getByRole("dialog", {
        name: "Codex · Resolve conflict",
      });
      await expect(comparison).toContainText("http://127.0.0.1:31337/…");
      await expect(comparison).toContainText(fixture.endpoint);
      await expect(
        comparison.locator('tr[data-changed="true"]').first(),
      ).toBeVisible();
      assert.doesNotMatch(
        await comparison.innerText(),
        /fixture-private|fixture-old-token|private-path/,
      );
      await expect(
        comparison.getByRole("button", { name: "Update to current Host" }),
      ).toBeEnabled();
      await comparison
        .getByRole("button", { name: "Keep existing configuration" })
        .click();
      assert.equal(await readFile(config, "utf8"), old);
      await writeFile(
        config,
        `[mcp_servers.${serviceName}]\nurl = ${JSON.stringify(fixture.endpoint)}\nbearer_token_env_var = ${JSON.stringify(tokenVariable(fixture.endpoint + "\0" + registeredID))}\n` +
          other,
      );
      await rescan();
      await codexRow
        .getByRole("button", { name: "Remove registration" })
        .click();
      const removal = page.getByRole("dialog", {
        name: "Codex · Remove registration",
      });
      await expect(removal).toContainText(fixture.endpoint);
      await removal
        .getByRole("button", { name: "Remove registration" })
        .click();
      await expect(
        integration
          .getByRole("status")
          .filter({ hasText: "MCP registration removed" }),
      ).toBeVisible({ timeout: 30000 });
      const updated = await readFile(config, "utf8");
      assert.match(updated, /mcp_servers\.other_fixture/);
      assert.doesNotMatch(updated, /mcp_servers\.channelterm/);
    } finally {
      if (original) await writeFile(config, original);
      else await rm(config, { force: true });
      await rescan();
      await expect(
        integration.getByRole("button", { name: "Detect again" }),
      ).toBeEnabled();
    }
  }
  const selection = resolve(
    profile,
    process.platform === "win32" ? "codex.cmd" : "codex",
  );
  const cliDir = resolve(profile, "node_modules", "test-codex");
  await mkdir(cliDir, { recursive: true });
  await writeFile(resolve(cliDir, "cli.js"), "console.log('2.3.4');\n");
  await writeFile(
    selection,
    process.platform === "win32"
      ? '"%_prog%" "%dp0%\\node_modules\\test-codex\\cli.js" %*\n'
      : '#!/bin/sh\nprintf "2.3.4\\n"\n',
    { mode: 0o755 },
  );
  await desktop.evaluate(({ dialog, clipboard }, path) => {
    globalThis.agentPathDialogFixture = {
      open: dialog.showOpenDialog,
      write: clipboard.writeText,
      copied: null,
    };
    dialog.showOpenDialog = async () => ({
      canceled: false,
      filePaths: [path],
    });
    clipboard.writeText = (text) => {
      globalThis.agentPathDialogFixture.copied = text;
    };
  }, selection);
  try {
    if (needsManualSelection) {
      await expect(
        codexRow.getByText("Not detected", { exact: true }),
      ).toBeVisible();
      await expect(pathActions).toBeVisible();
      await selectManually.click();
    } else {
      await expect(selectManually).toHaveCount(0);
      await pathActions.click();
      await expect(
        agentMenu.getByRole("menuitem", {
          name: "Restore automatic detection",
        }),
      ).toBeDisabled();
      await agentMenu
        .getByRole("menuitem", { name: "Change executable..." })
        .click();
    }
    await expect(
      codexRow.getByText("codex 2.3.4", { exact: true }),
    ).toBeVisible();
    await expect(codexRow.getByText(/Incompatible CLI/)).toBeVisible();
    await expect(selectManually).toHaveCount(0);
    await pathActions.click();
    await agentMenu
      .getByRole("menuitem", { name: "View executable path" })
      .click();
    const pathDialog = page.getByRole("dialog", {
      name: "Codex · View executable path",
    });
    await expect(pathDialog).toContainText(selection);
    await pathDialog.getByRole("button", { name: "Copy path" }).click();
    await expect(pathDialog.getByRole("status")).toHaveText(
      "Executable path copied",
    );
    assert.equal(
      await desktop.evaluate(() => globalThis.agentPathDialogFixture.copied),
      selection,
    );
    await pathDialog.getByRole("button", { name: "Close" }).click();
    assert.ok(!(await integration.innerText()).includes(selection));
    await pathActions.click();
    await agentMenu
      .getByRole("menuitem", { name: "Restore automatic detection" })
      .click();
    await expect(
      integration.getByRole("button", { name: "Detect again" }),
    ).toBeEnabled();
    await expect(
      codexRow.getByText("codex 2.3.4", { exact: true }),
    ).toHaveCount(0);
    await expect(selectManually).toHaveCount(needsManualSelection ? 1 : 0);
  } finally {
    await desktop.evaluate(({ dialog, clipboard }) => {
      dialog.showOpenDialog = globalThis.agentPathDialogFixture.open;
      clipboard.writeText = globalThis.agentPathDialogFixture.write;
      delete globalThis.agentPathDialogFixture;
    });
  }
  await page.screenshot({ path: "test-results/agent-integration.png" });
  const originalAgents = await page.evaluate(
    async () => (await window.channelterm.detectAgents()).value,
  );
  await desktop.evaluate(({ ipcMain }, snapshot) => {
    globalThis.agentDetectionHandler =
      ipcMain._invokeHandlers.get("agents:detect");
    ipcMain.removeHandler("agents:detect");
    ipcMain.handle("agents:detect", () => ({
      ok: true,
      value: {
        ...snapshot,
        agents: snapshot.agents.map((row) => ({
          ...row,
          installed: false,
          registered: false,
          manualSelection: false,
          state: "absent",
          canRegister: false,
          canRemove: false,
          canCheck: false,
        })),
      },
    }));
  }, originalAgents);
  try {
    await agentFilter.selectOption("installed");
    await integration
      .getByRole("button", { name: "Detect again" })
      .first()
      .click();
    await expect(
      integration.getByRole("heading", {
        name: "No installed agents detected",
      }),
    ).toBeVisible();
    await agentSearch.fill("no-agent-matches");
    await expect(integration.getByText("No matching agents")).toBeVisible();
    await integration.getByRole("button", { name: "Clear search" }).click();
    await integration.getByRole("button", { name: "View all agents" }).click();
    await expect(
      integration.getByRole("button", { name: "Select manually..." }),
    ).toHaveCount(4);
  } finally {
    await desktop.evaluate(({ ipcMain }) => {
      ipcMain.removeHandler("agents:detect");
      ipcMain.handle("agents:detect", globalThis.agentDetectionHandler);
      delete globalThis.agentDetectionHandler;
    });
  }
  const invalidAgent = await page.evaluate(() =>
    window.channelterm.changeAgent({
      id: "codex",
      action: "spawn",
      endpoint: "",
      args: [],
    }),
  );
  assert.equal(invalidAgent.error.code, "invalid_input");
  const unreviewed = await page.evaluate(
    (endpoint) =>
      window.channelterm.changeAgent({
        id: "codex",
        action: "remove",
        endpoint,
      }),
    fixture.endpoint,
  );
  assert.equal(unreviewed.error.code, "cancelled");
  await integration.getByRole("button", { name: "Close" }).click();
  await welcome
    .getByRole("button", { name: "New Connection", exact: true })
    .click();
  await expect(
    page.getByRole("dialog", { name: "New Connection..." }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await welcome
    .getByRole("button", { name: "Attach Session", exact: true })
    .click();
  await expect(page.locator(".session-picker")).toHaveJSProperty("open", true);
  await chooseSession(page, /SER-1/);
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await expect(welcome).toHaveCount(0);
  // FitAddon reads the container's size. Wrapper spacing must neither inflate
  // that size nor leak onto xterm's own .terminal class and clip fitted cells.
  await expect(page.locator(".terminal-view")).toHaveCSS("padding", "0px");
  await expect(page.locator(".xterm")).toHaveCSS("padding", "0px");
  await expect(
    page.locator("button.session").filter({ hasText: /SER-1/ }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(
    page.getByText("Attached · Input enabled", { exact: true }),
  ).toBeVisible();
  await checkControl(desktop, page, observer, sessionId);
  await checkLayout(desktop, page, "attached");
  await checkCompactLayout(desktop, page);
  await checkTargetCopy(desktop, page, fixture, sessionId);
  await checkWorkbenchPanels(desktop, page, observer, attachment);
  await checkDebugOverview(desktop, page, fixture);
  await checkActivity(desktop, page, fixture, observer, attachment);
  await checkDiagnostics(desktop, page, observer, attachment);
  await checkFiles(desktop, page, fixture);
  // Searching/collapsing navigation only changes presentation, never attachment.
  await page
    .getByRole("searchbox", { name: "Search Sessions" })
    .fill("no-such-session");
  await expect(page.getByText("No matching Sessions.")).toBeVisible();
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await page
    .getByRole("searchbox", { name: "Search Sessions" })
    .fill("ISOLATED");
  await expect(page.locator(".session")).toHaveCount(1);
  await page.getByRole("searchbox", { name: "Search Sessions" }).fill("");
  const chooser = await openPicker(page);
  await chooser.locator(".session-group summary").click();
  await expect(chooser.locator(".session")).not.toBeVisible();
  await chooser
    .getByRole("button", { name: "Refresh Sessions", exact: true })
    .click();
  await expect(chooser.locator(".session")).not.toBeVisible();
  await chooser.locator(".session-group summary").click();
  await page.keyboard.press("Escape");
  const beforeCollapse = await page.locator(".terminal-view").boundingBox();
  await page.getByRole("button", { name: "Toggle Session sidebar" }).click();
  await expect(
    page.getByRole("complementary", { name: "Session sidebar" }),
  ).not.toBeVisible();
  await expect
    .poll(
      async () => (await page.locator(".terminal-view").boundingBox()).width,
    )
    .toBeGreaterThan(beforeCollapse.width);
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await page.getByRole("button", { name: "Toggle Session sidebar" }).click();
  await expect(
    page.locator("button.session").filter({ hasText: /SER-1/ }),
  ).toHaveAttribute("aria-pressed", "true");
  await page.screenshot({ path: "test-results/workbench-reference.png" });
  await page.locator(".xterm-helper-textarea").focus();
  await page.keyboard.type("desktop-roundtrip");
  let received = "";
  await expect
    .poll(async () => {
      received += Buffer.from(
        (await observer.read(attachment.id)).data,
      ).toString();
      return received;
    })
    .toContain("desktop-roundtrip");
  await checkTerminalControls(desktop, page, fixture, observer, attachment);
  await checkTerminalStyles(desktop, page, fixture, observer, attachment);
  await checkTerminalSearch(desktop, page, fixture, observer, attachment);
  await checkCommandFolding(page, fixture, observer, attachment);
  await checkAttachedMenus(desktop, page, fixture, observer, attachment);
  await fixture.command("lease");
  await expect(page.locator(".notice-lease")).toBeVisible();
  await expect(
    page.getByText("Read-only · Lease active", { exact: true }),
  ).toBeVisible();
  await fixture.command("output", "\r\nread-while-leased\r\n");
  await expect(page.locator(".xterm-rows")).toContainText("read-while-leased");
  await page.locator(".xterm-helper-textarea").focus();
  await page.keyboard.type("blocked-by-busy");
  await page.screenshot({ path: "test-results/desktop.png" });
  await fixture.command("release");
  await expect(page.locator(".notice-lease")).toHaveCount(0);
  assert.ok(
    !Buffer.from((await observer.read(attachment.id)).data)
      .toString()
      .includes("blocked-by-busy"),
  );
  await fixture.command("flood");
  await expect(
    page.getByText(/Output overwritten in the Host buffer/),
  ).toBeVisible();
  await expect(page.locator(".xterm-rows")).toContainText(
    "retained-after-overwrite",
  );
  await checkWorkbenchLocales(desktop, page, true);
  await desktop.evaluate(({ Menu }) => {
    globalThis.staleClose =
      Menu.getApplicationMenu().getMenuItemById("tab.close");
  });
  await clickNativeMenu(desktop, page, "window.tab.close");
  await expect(welcome).toBeVisible();
  assert.equal(
    (await observer.list()).find((row) => row.session_id === sessionId)?.state,
    "open",
  );
  await expect(
    page.getByText(/Output overwritten in the Host buffer/),
  ).toHaveCount(0);
  const beforeReconnect = await observer.list();
  const recent = welcome.locator(".welcome-recent li").filter({
    hasText: beforeReconnect.find((row) => row.session_id === sessionId)
      .endpoint,
  });
  await expect(recent).toHaveCount(1);
  await expect(recent.locator("time")).toHaveAttribute("datetime", /T/);
  await page.screenshot({ path: "test-results/workbench-welcome-recent.png" });
  await welcome.getByRole("button", { name: "View All" }).click();
  await expect(page.locator(".connection-history")).toHaveJSProperty(
    "open",
    true,
  );
  await page.keyboard.press("Escape");
  await recent.getByRole("button").click();
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await expect(welcome).toHaveCount(0);
  assert.deepEqual(
    (await observer.list()).map((row) => row.session_id),
    beforeReconnect.map((row) => row.session_id),
  );
  await desktop.evaluate(() => globalThis.staleClose.click());
  // A second FIFO native action is a barrier before checking the stale callback.
  await clickNativeMenu(desktop, page, "view.sidebar");
  await expect(page.locator(".sidebar")).not.toBeVisible();
  await expect(page.locator(".xterm-screen")).toBeVisible();
  await page.getByRole("button", { name: "Toggle Session sidebar" }).click();
  await checkContextTargets(desktop, page, observer);
  await page.getByRole("button", { name: "Disconnect from Host" }).click();
  await expect(
    page.getByText("Host disconnected", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Connect to Host..." }).click();
  await chooseSession(page, /SER-1/);
  await expect(page.locator(".xterm-screen")).toBeVisible();
  // Exit GUI shares native close cleanup and leaves the Host/observer alive.
  const savedPanelBinding =
    process.platform === "darwin" ? "Meta+Shift+J" : "Ctrl+Shift+J";
  await page.evaluate((binding) => {
    const key = "channelterm.layout-shortcuts.v1";
    const bindings = JSON.parse(localStorage.getItem(key));
    bindings["view.panel"] = binding;
    localStorage.setItem(key, JSON.stringify(bindings));
    // Empty/large-list geometry below intentionally uses automatic sidebar width.
    // Explicit width persistence is covered by the separate restart scenario.
    const preferencesKey = "channelterm.preferences.v1";
    const preferences = JSON.parse(localStorage.getItem(preferencesKey));
    preferences.sidebarWidth = null;
    localStorage.setItem(preferencesKey, JSON.stringify(preferences));
  }, savedPanelBinding);
  await exitFromMenu(desktop, page);
  desktop = undefined;
  assert.equal((await observer.list())[0].state, "open");
  await observer.write(attachment.id, "after-window-close");
  assert.match(
    Buffer.from((await observer.read(attachment.id)).data).toString(),
    /after-window-close/,
  );
  assert.deepEqual(errors, []);
  // Test-only IPC snapshots exercise empty/large lists without adding Host
  // controls or opening hardware. A fresh process below restores real IPC.
  desktop = await electron.launch({
    args: launchArgs,
    env: desktopEnvironment,
  });
  const listPage = await desktop.firstWindow();
  await expect(listPage.locator('[data-layout="view.panel"]')).toHaveAttribute(
    "title",
    process.platform === "darwin"
      ? "Bottom panel (⌘⇧J)"
      : "Bottom panel (Ctrl+Shift+J)",
  );
  const listErrors = [];
  listPage.on("pageerror", (error) => listErrors.push(error.message));
  await desktop.evaluate(({ ipcMain }) => {
    ipcMain.removeHandler("host:list");
    ipcMain.handle("host:list", () => ({ ok: true, value: [] }));
  });
  await listPage.getByRole("button", { name: "Connect to Host..." }).click();
  await expect(
    listPage.getByText("Host connected", { exact: true }),
  ).toBeVisible();
  await expect(listPage.getByText("0 Sessions", { exact: true })).toBeVisible();
  // Restart now retains a missing-target placeholder. Closing it restores the
  // genuinely empty workbench used by the existing empty-list/menu assertions.
  await expect(listPage.locator(".notices")).toContainText(
    "The saved Session is closed, missing or changed",
  );
  await expect(listPage.locator(".xterm-screen")).toHaveCount(0);
  await expect(listPage.locator(".welcome-page")).toHaveCount(0);
  await listPage.locator(".terminal-tab .icon-button").click();
  await expect(listPage.locator(".terminal-tab")).toHaveCount(0);
  await expect(listPage.locator(".welcome-page")).toBeVisible();
  await checkMenuAvailability(desktop, true);
  await checkLayout(desktop, listPage, "empty");
  await desktop.evaluate(({ ipcMain }) => {
    ipcMain.removeHandler("host:list");
    ipcMain.handle("host:list", () => ({
      ok: true,
      value: Array.from({ length: 40 }, (_, index) => ({
        session_id: `display-fixture-${index}`,
        session_ref: `SER-${index + 1}`,
        transport: index % 2 === 0 ? "serial" : "ssh",
        label: "Long display label ".repeat(20),
        endpoint: "in-memory",
        state: index === 0 ? "closed" : "open",
      })),
    }));
  });
  const listPicker = await openPicker(listPage);
  await listPage
    .getByRole("button", { name: "Refresh Sessions", exact: true })
    .click();
  await expect(listPicker.locator(".session")).toHaveCount(40);
  await expect(listPicker.locator(".session-group summary")).toHaveText([
    "Serial (20)",
    "SSH (20)",
  ]);
  await listPicker
    .getByRole("searchbox", { name: "Search Sessions" })
    .fill("ssh");
  await expect(listPicker.locator(".session")).toHaveCount(20);
  await expect(listPicker.locator(".session-group summary")).toHaveText([
    "SSH (20)",
  ]);
  await listPicker.getByRole("searchbox", { name: "Search Sessions" }).fill("");
  await expect(listPicker.locator(".session").first()).toBeDisabled();
  await checkLayout(desktop, listPage, "long-list");
  await listPicker.locator(".session").last().scrollIntoViewIfNeeded();
  await expect(listPicker.locator(".session").last()).toBeInViewport();
  await listPage.keyboard.press("Escape");
  await expect(listPage.locator(".statusbar")).toBeInViewport();
  assert.deepEqual(listErrors, []);
  // Corrupt preferences recover to platform defaults on the next app launch.
  await listPage.evaluate(() =>
    localStorage.setItem("channelterm.layout-shortcuts.v1", "{invalid"),
  );
  await exitFromNativeMenu(desktop);
  desktop = undefined;
  // A new window observes Session loss and then Host loss without taking ownership.
  desktop = await electron.launch({
    args: launchArgs,
    env: desktopEnvironment,
  });
  const recoveryPage = await desktop.firstWindow();
  await expect(
    recoveryPage.locator('[data-layout="view.panel"]'),
  ).toHaveAttribute(
    "title",
    process.platform === "darwin"
      ? "Bottom panel (⌘J)"
      : "Bottom panel (Ctrl+J)",
  );
  await recoveryPage
    .getByRole("button", { name: "Connect to Host..." })
    .click();
  await chooseSession(recoveryPage, /SER-1/);
  await expect(recoveryPage.locator(".xterm-screen")).toBeVisible();
  // Preserve closed-row coverage before the explicit shared-close test unregisters the Session.
  await fixture.command("close");
  await expect(recoveryPage.getByText(/Session closed/).first()).toBeVisible();
  await checkClosedMenus(desktop, recoveryPage);
  const reopened = await observer.openConnection({
    kind: "serial",
    port: "COM-FIXTURE",
    baud: 115200,
    dataBits: 8,
    parity: "none",
    stopBits: "1",
    flowControl: "none",
    label: "Close target",
  });
  await clickNativeMenu(desktop, recoveryPage, "session.refresh");
  await chooseSession(recoveryPage, /Close target/, reopened.sessionId);
  // Explicit shared close has its own confirmation; cancel and stale IPC never close a target.
  const invalidClose = await recoveryPage.evaluate(() =>
    window.channelterm.closeSession("expired-view"),
  );
  assert.equal(invalidClose.ok, false);
  assert.equal(invalidClose.error.code, "cancelled");
  const openClose = async () => {
    await expect
      .poll(() =>
        desktop.evaluate(
          ({ Menu }) =>
            Menu.getApplicationMenu().getMenuItemById("session.close").enabled,
        ),
      )
      .toBe(true);
    await clickNativeMenu(desktop, recoveryPage, "session.close");
  };
  await openClose();
  const closeDialog = recoveryPage.getByRole("dialog", {
    name: /Force release connection/,
  });
  await expect(closeDialog).toContainText(reopened.sessionId);
  await recoveryPage.screenshot({
    path: "test-results/shared-session-close.png",
  });
  await closeDialog
    .getByRole("button", { name: "Cancel", exact: true })
    .click();
  assert.equal(
    (await observer.list()).find(
      (entry) => entry.session_id === reopened.sessionId,
    ).state,
    "open",
  );
  // The observer keeps this unsaved connection open after the last local tab closes.
  await clickNativeMenu(desktop, recoveryPage, "tab.close");
  const held = recoveryPage
    .locator(".connection-card")
    .filter({ hasText: "COM-FIXTURE" });
  await expect(
    recoveryPage
      .getByRole("status")
      .filter({ hasText: "Host still lists this connection" }),
  ).toBeVisible();
  await held.getByRole("button", { name: "Connection actions" }).click();
  await recoveryPage
    .getByRole("menuitem", { name: /Force release connection/ })
    .click();
  await expect(
    closeDialog.getByRole("button", { name: "Cancel", exact: true }),
  ).toBeFocused();
  await closeDialog
    .getByRole("button", { name: "Close for everyone", exact: true })
    .click();
  await expect(closeDialog).toContainText("Released");
  await closeDialog.getByRole("button", { name: "Close", exact: true }).click();
  await expect(closeDialog).toHaveCount(0);
  assert.equal(
    (await observer.list()).some(
      (entry) => entry.session_id === reopened.sessionId,
    ),
    false,
  );
  // An offline history entry can remain, but its live ID and online light must clear.
  await expect(held.locator("[data-session-id]")).toHaveCount(0);
  await expect(
    recoveryPage
      .getByRole("status")
      .filter({ hasText: "Original registration ended" }),
  ).toBeVisible();
  await clickNativeMenu(desktop, recoveryPage, "host.releaseAll");
  const emptyBatch = recoveryPage.getByRole("dialog", {
    name: /Release all Host connections/,
  });
  await expect(emptyBatch).toContainText("This Host has no open connections.");
  await emptyBatch.getByRole("button", { name: "Close", exact: true }).click();
  await fixture.stop();
  await expect(
    recoveryPage.getByText("Host connection failed", { exact: true }),
  ).toBeVisible();
  await expect(recoveryPage.getByRole("alert")).toBeVisible();
  const recoveryWelcome = recoveryPage.locator(".welcome-page");
  await expect(recoveryWelcome.getByRole("status")).toHaveText(
    "Host unavailable",
  );
  await expect(
    recoveryWelcome.getByRole("button", {
      name: "New Connection",
      exact: true,
    }),
  ).toBeDisabled();
  await expect(recoveryPage.locator(".xterm-screen")).toHaveCount(0);
  await expect(
    recoveryPage.locator(".connection-card [aria-pressed=true]"),
  ).toHaveCount(0);
  await checkMenuAvailability(desktop, false);
  await recoveryPage.getByRole("button", { name: "Retry connection" }).click();
  await expect(
    recoveryPage.getByRole("button", { name: "Retry connection" }),
  ).toBeEnabled();
  await expect(recoveryWelcome.getByRole("status")).toHaveText(
    "Host unavailable",
  );
  await checkLayout(desktop, recoveryPage, "failed");
  await checkConnections(desktopEnvironment, launchArgs);
  await checkWindows(desktopEnvironment);
  await checkSplits(desktopEnvironment);
  await checkConnectionHighlights(desktopEnvironment);
  await checkLineSidebar(desktopEnvironment);
  await checkWorkspace(desktopEnvironment);
  await checkDirectory(desktopEnvironment);
  await checkStartup(desktopEnvironment, preloadArgs);
  await checkIdle(desktopEnvironment, preloadArgs);
  await checkHostSettings(desktopEnvironment);
  await checkRecordings(desktopEnvironment);
  await checkMCPSetup(desktopEnvironment);
  await checkDebugSend(desktopEnvironment);
  await checkUBoot(desktopEnvironment);
  console.log(
    "PASS: native workbench at 760/1180/1500px, hover/keyboard flyouts, serial and SSH creation, authentication failure, shared I/O and lifetime, disconnected/empty/selection/attached/failure states, long lists, sandbox, lease blocking, overwrite, reconnect, detach/reattach, native close, surviving Host/observer, Session close and Host loss/retry. Empty/large lists use test-only IPC snapshots; connections use the real isolated Host with fake serial I/O and loopback SSH.",
  );
} catch (error) {
  scenarioError = error;
  await recordDesktopFailure(desktop, fixture, observer);
  throw error;
} finally {
  const failures = [];
  for (const close of [
    () => desktop?.close(),
    () => observer.disconnect(),
    () => fixture.stop(),
    () => devServer?.close(),
  ]) {
    try {
      await close();
    } catch (error) {
      failures.push(error);
    }
  }
  if (failures.length) {
    if (scenarioError) failures.unshift(scenarioError);
    throw new AggregateError(failures, "Desktop fixture cleanup failed");
  }
  console.log(
    `Desktop fixture exited pid=${fixture.process.pid} code=${fixture.process.exitCode}`,
  );
}
