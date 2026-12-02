import { recordDesktopFailure } from "./desktop-diagnostics.mjs";
import { readFile, writeFile } from "node:fs/promises";
import assert from "node:assert/strict";
import { _electron as electron, expect } from "@playwright/test";
import { startFixture } from "../tests/fixture.ts";
import { HostClient } from "../src/main/host/client.ts";
import { checkSSHFiles } from "./file-checks.mjs";
import { checkDevices } from "./device-checks.mjs";

/** Real GUI -> trusted IPC -> authenticated Host -> Application connection setup. */
export async function checkConnections(
  environment,
  launchArgs,
  executablePath,
) {
  const fixture = await startFixture();
  const observer = new HostClient(fixture.endpoint, fixture.token);
  let desktop;
  try {
    desktop = await electron.launch({
      executablePath,
      args: launchArgs,
      env: {
        ...environment,
        CHANNELTERM_GUI_ENDPOINT: fixture.endpoint,
        CHANNELTERM_HTTP_AUTH_TOKEN: fixture.token,
      },
    });
    const page = await desktop.firstWindow();
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    const popup = page.getByRole("menu", {
      name: "Workbench menu",
      exact: true,
    });
    async function open(kind) {
      await page.locator('[data-menu="session"]').click();
      await popup
        .getByRole("menuitem", { name: "New Connection...", exact: true })
        .click();
      const dialog = page.getByRole("dialog");
      await expect(dialog).toBeVisible();
      await dialog
        .getByRole("tab", {
          name: kind === "serial" ? "Serial" : "SSH",
          exact: true,
        })
        .click();
      return dialog;
    }
    await page.locator('[data-menu="session"]').click();
    await expect(
      popup.getByRole("menuitem", { name: "New Connection...", exact: true }),
    ).toBeDisabled();
    await page.keyboard.press("Escape");
    await page
      .getByRole("button", { name: "Connect to Host...", exact: true })
      .click();
    await expect(
      page.getByText("Host connected", { exact: true }),
    ).toBeVisible();
    await observer.connect();
    let dialog = await open("serial");
    const protocols = dialog.getByRole("tablist", { name: "Protocol" });
    const tab = (name) => protocols.getByRole("tab", { name, exact: true });
    const windows = process.platform === "win32";
    await expect(tab("WSL")).toHaveCount(windows ? 1 : 0);
    await dialog.locator('[name="port"]').fill("unsaved-port");
    for (const name of [
      "Shell",
      "TCP",
      "SFTP",
      "Telnet",
      ...(windows ? ["WSL"] : []),
    ]) {
      await tab(name).click();
      await expect(tab(name)).toHaveAttribute("aria-selected", "true");
      await expect(
        dialog.getByRole("tabpanel", { name, exact: true }),
      ).toContainText("In development");
      await expect(
        dialog.getByRole("button", { name: "Connect", exact: true }),
      ).toBeDisabled();
    }
    await tab(windows ? "WSL" : "Telnet").press("Home");
    await expect(tab("Serial")).toBeFocused();
    await tab("Serial").press("Space");
    await expect(dialog.locator('[name="port"]')).toHaveValue("unsaved-port");
    await tab("SSH").click();
    await dialog
      .getByRole("combobox", { name: "Authentication", exact: true })
      .selectOption("password");
    await dialog
      .locator('[name="password"]')
      .fill("discard-on-protocol-switch");
    await tab("Serial").click();
    await expect(dialog.locator('[name="password"]')).toHaveCount(0);
    await expect(dialog.locator('[name="port"]')).toHaveValue("");
    await tab("SSH").click();
    await expect(
      dialog.getByRole("combobox", { name: "Authentication", exact: true }),
    ).toHaveValue("key");
    await expect(dialog.locator('[name="port"]')).toHaveValue("22");
    await tab("Serial").click();
    const baud = dialog.getByRole("combobox", {
      name: "Baud rate",
      exact: true,
    });
    await expect(baud).toHaveValue("115200");
    await baud.selectOption("9600");
    await expect(dialog.locator('[name="baud"]')).toHaveValue("9600");
    await baud.selectOption("custom");
    const customBaud = dialog.getByRole("spinbutton", {
      name: "Custom baud rate",
      exact: true,
    });
    await customBaud.fill("123456");
    await expect(dialog.locator('[name="baud"]')).toHaveCount(1);
    await expect(dialog.locator('[name="baud"]')).toHaveValue("123456");
    await baud.selectOption("115200");
    await expect(customBaud).toHaveCount(0);
    const port = dialog.getByRole("combobox", { name: "Port", exact: true });
    await port.click();
    const candidate = dialog.getByRole("option", {
      name: "COM-FIXTURE — USB-SERIAL CH340",
      exact: true,
    });
    await expect(candidate).toBeInViewport();
    await expect(
      dialog.getByRole("option", { name: "COM-MOVED", exact: true }),
    ).toBeVisible();
    await candidate.click();
    await expect(port).toHaveValue("COM-FIXTURE");
    await expect(port).toHaveAttribute("aria-expanded", "false");
    await expect(dialog.locator(".device-discovery")).toHaveCount(0);
    assert.equal((await fixture.command("device-open-count")).data, "0");
    await port.fill("MANUAL");
    await port.press("Escape");
    await expect(port).toHaveValue("MANUAL");
    await port.click();
    await expect(candidate).toBeVisible();
    await port.fill("ch340");
    await expect(candidate).toBeVisible();
    await expect(
      dialog.getByRole("option", { name: "COM-MOVED", exact: true }),
    ).toHaveCount(0);
    await port.press("ArrowDown");
    await port.press("Enter");
    await expect(port).toHaveValue("COM-FIXTURE");
    await dialog
      .getByRole("button", { name: "Scan ports", exact: true })
      .click();
    await port.click();
    await expect(candidate).toBeVisible();
    await port.press("Escape");
    await checkDevices(page, desktop, dialog, fixture);
    await dialog.locator('[name="port"]').fill("MISSING");
    await dialog.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(dialog.getByRole("alert")).toContainText(
      "Host could not open",
    );
    await dialog.locator('[name="port"]').fill("COM-FIXTURE");
    await dialog.locator(".serial-profiles summary").click();
    await dialog
      .getByRole("button", { name: "Refresh profiles", exact: true })
      .click();
    await expect(
      dialog.getByRole("combobox", { name: "Apply profile", exact: true }),
    ).toBeVisible();
    await dialog
      .getByRole("textbox", { name: "Profile name", exact: true })
      .fill("native-board");
    await dialog
      .getByRole("button", { name: "Save current settings", exact: true })
      .click();
    await expect(dialog.getByRole("status")).toHaveText("Configuration saved.");
    assert.equal((await observer.serialProfiles()).default, "native-board");
    assert.equal((await observer.list()).length, 1);
    await dialog
      .getByRole("button", { name: "Save current settings", exact: true })
      .click();
    await expect(dialog.getByRole("status")).toContainText(
      "Profile already exists",
    );
    await observer.changeSerialProfile({
      action: "save",
      name: "custom-board",
      profile: {
        port: "COM-FIXTURE",
        baud: 123456,
        dataBits: 7,
        parity: "even",
        stopBits: "2",
        flowControl: "hardware",
        wake: true,
      },
      replace: false,
    });
    await dialog
      .getByRole("button", { name: "Refresh profiles", exact: true })
      .click();
    const profiles = dialog.getByRole("combobox", {
      name: "Apply profile",
      exact: true,
    });
    await profiles.selectOption("custom-board");
    await expect(dialog.locator('[name="baud"]')).toHaveValue("123456");
    await expect(dialog.locator('[name="dataBits"]')).toHaveValue("7");
    await expect(dialog.locator('[name="wake"]')).not.toBeChecked();
    await dialog
      .getByRole("button", { name: "Set as default", exact: true })
      .click();
    await expect(dialog.getByRole("status")).toHaveText("Configuration saved.");
    assert.equal((await observer.serialProfiles()).default, "custom-board");
    await profiles.selectOption("native-board");
    await expect(dialog.locator('[name="baud"]')).toHaveValue("115200");
    await page.screenshot({ path: "test-results/serial-profiles.png" });
    await dialog.locator(".serial-profiles summary").click();
    await dialog.locator('[name="label"]').fill("Created serial");
    await dialog.getByText("Terminal settings", { exact: true }).click();
    await dialog.locator('[name="encoding"]').selectOption("gbk");
    await dialog.locator('[name="description"]').fill("Local board console");
    await page.screenshot({ path: "test-results/connection-serial.png" });
    await dialog.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    await expect(page.locator(".terminal-tab.active")).toContainText(
      "Created serial",
    );
    await expect(page.locator(".xterm-screen:visible")).toBeVisible();
    const serial = (await observer.list()).find(
      (s) => s.label === "Created serial",
    );
    assert.ok(serial);
    const serialObserver = await observer.attach(serial.session_id);
    await observer.read(serialObserver.id);
    await expect(page.locator(".terminal-settings-button")).toContainText(
      "GBK",
    );
    await expect(page.locator(".terminal-description")).toHaveText(
      "Local board console",
    );
    await page
      .locator(".terminal-pane:not([hidden]) .xterm-helper-textarea")
      .focus();
    await page.keyboard.insertText("中文");
    const received = [];
    await expect
      .poll(async () => {
        received.push(...(await observer.read(serialObserver.id)).data);
        return Buffer.from(received).includes(
          Buffer.from([0xd6, 0xd0, 0xce, 0xc4]),
        );
      })
      .toBe(true);
    await expect(
      page.locator(".terminal-pane:not([hidden]) .xterm-rows"),
    ).toContainText("中文");
    await page
      .getByRole("button", { name: "Terminal settings", exact: true })
      .click();
    dialog = page.getByRole("dialog");
    await expect(dialog.locator('[name="encoding"]')).toHaveValue("gbk");
    await dialog.locator('[name="view"]').selectOption("hex");
    await page.screenshot({ path: "test-results/terminal-settings.png" });
    await dialog.getByRole("button", { name: "Apply", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    await expect(page.locator(".input-status")).toHaveText("Hex (read-only)");
    await expect(
      page.locator(".terminal-pane:not([hidden]) .xterm-rows"),
    ).toContainText("d6 d0 ce c4");
    await page
      .locator(".terminal-pane:not([hidden]) .xterm-helper-textarea")
      .focus();
    await page.keyboard.type("MUST-NOT-WRITE");
    assert.deepEqual((await observer.read(serialObserver.id)).data, []);
    await page.screenshot({ path: "test-results/terminal-hex.png" });
    // Attachment settings remain local; the same shared Session stays open.
    assert.equal(
      (await observer.list()).find((s) => s.session_id === serial.session_id)
        .state,
      "open",
    );
    await page
      .getByRole("button", { name: "Terminal settings", exact: true })
      .click();
    dialog = page.getByRole("dialog");
    await dialog.locator('[name="view"]').selectOption("text");
    await dialog.locator('[name="encoding"]').selectOption("utf-8");
    await dialog.getByRole("button", { name: "Apply", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    await expect(page.locator(".input-status")).toContainText("Input enabled");
    dialog = await open("serial");
    await dialog.locator(".connection-history summary").click();
    await dialog
      .locator(".connection-history")
      .getByRole("button", { name: "Created serial", exact: true })
      .click();
    await expect(dialog.locator('[name="port"]')).toHaveValue("COM-FIXTURE");
    await expect(dialog.locator('[name="label"]')).toHaveValue(
      "Created serial",
    );
    await expect(dialog.locator('[name="wake"]')).not.toBeChecked();
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    dialog = await open("ssh");
    await dialog
      .getByRole("combobox", { name: "Authentication", exact: true })
      .selectOption("password");
    await dialog.locator('[name="host"]').fill("127.0.0.1");
    await dialog.locator('[name="port"]').fill(String(fixture.sshPort));
    await dialog.locator('[name="user"]').fill("fixture-user");
    await dialog.locator('[name="knownHostsFile"]').fill(fixture.knownHosts);
    await dialog.locator('[name="password"]').fill("wrong-fixture-password");
    await dialog
      .getByRole("button", { name: "New SSH terminal", exact: true })
      .click();
    await expect(dialog.getByRole("alert")).toContainText(
      "authentication failed",
    );
    await expect(dialog.locator('[name="password"]')).toHaveValue("");
    await expect(page.locator(".terminal-tab.active")).toContainText(
      "Created serial",
    );
    const originalTrust = await readFile(fixture.knownHosts, "utf8");
    await writeFile(fixture.knownHosts, "");
    await dialog.locator('[name="password"]').fill("fixture-password");
    await dialog
      .getByRole("button", { name: "New SSH terminal", exact: true })
      .click();
    const trustPrompt = page.getByRole("alertdialog", {
      name: "Trust this SSH server?",
      exact: true,
    });
    await expect(trustPrompt).toBeVisible();
    await expect(trustPrompt).toContainText("ssh-ed25519");
    await expect(trustPrompt).toContainText("SHA256:");
    await expect(
      trustPrompt.getByRole("button", {
        name: "Reject connection",
        exact: true,
      }),
    ).toBeFocused();
    await trustPrompt
      .getByRole("button", { name: "Reject connection", exact: true })
      .click();
    await expect(dialog.getByRole("alert")).toContainText(
      "SSH host key rejected",
    );
    assert.equal(await readFile(fixture.knownHosts, "utf8"), "");
    assert.equal(
      (await observer.list()).filter((s) => s.transport === "ssh").length,
      0,
    );
    await dialog.locator('[name="password"]').fill("fixture-password");
    await dialog.locator('[name="label"]').fill("Created SSH");
    await dialog
      .getByRole("checkbox", { name: "Save connection", exact: true })
      .check();
    await dialog.getByText("Advanced SSH settings", { exact: true }).click();
    await expect(dialog.locator('[name="timeoutSeconds"]')).toHaveValue("10");
    await dialog.locator('[name="timeoutSeconds"]').fill("12");
    await dialog.locator('[name="keepAliveSeconds"]').fill("10");
    await dialog.locator('[name="keepAliveCount"]').fill("4");
    await dialog.locator('[name="writeTimeoutSeconds"]').fill("5");
    await dialog.locator('[name="term"]').fill("vt100");
    await dialog.locator('[name="columns"]').fill("132");
    await dialog.locator('[name="rows"]').fill("43");
    await desktop.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()[0].setSize(760, 500),
    );
    await dialog
      .getByRole("button", { name: "New SSH terminal", exact: true })
      .scrollIntoViewIfNeeded();
    await expect(
      dialog.getByRole("button", { name: "New SSH terminal", exact: true }),
    ).toBeInViewport();
    await page.screenshot({ path: "test-results/connection-ssh.png" });
    await dialog
      .getByRole("button", { name: "New SSH terminal", exact: true })
      .click();
    await expect(trustPrompt).toBeVisible();
    await trustPrompt
      .getByRole("button", { name: "Trust and connect", exact: true })
      .scrollIntoViewIfNeeded();
    await page.screenshot({ path: "test-results/ssh-first-trust.png" });
    await trustPrompt
      .getByRole("button", { name: "Trust and connect", exact: true })
      .click();
    await expect(dialog).not.toBeVisible();
    assert.equal(await readFile(fixture.knownHosts, "utf8"), originalTrust);
    await expect(page.locator(".terminal-tab.active")).toContainText(
      "Created SSH",
    );
    const stored = await page.evaluate(() =>
      localStorage.getItem("channelterm.connections.v1"),
    );
    assert.ok(!stored.includes("fixture-password"));
    assert.ok(!stored.includes(fixture.knownHosts));
    assert.equal(
      JSON.parse(stored).find((entry) => entry.request.kind === "ssh").favorite,
      true,
    );
    const beforePreset = (await observer.list()).length;
    dialog = await open("ssh");
    await dialog.locator(".connection-history summary").click();
    await dialog
      .locator(".connection-history")
      .getByRole("button", { name: /Created SSH/ })
      .click();
    await expect(dialog.locator('[name="user"]')).toHaveValue("fixture-user");
    await expect(dialog.locator('[name="keyPassphrase"]')).toHaveValue("");
    await expect(dialog.locator('[name="knownHostsFile"]')).toHaveValue("");
    assert.equal((await observer.list()).length, beforePreset);
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    const ssh = (await observer.list()).find((s) => s.label === "Created SSH");
    assert.ok(ssh);
    const attachment = await observer.attach(ssh.session_id);
    const sizeControls = page.locator(
      ".terminal-pane:not([hidden]) .remote-size-controls",
    );
    await expect(sizeControls).toContainText("Remote size follows this view");
    let sizeOutput = Buffer.from(
      (await observer.read(attachment.id)).data,
    ).toString();
    await desktop.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()[0].setSize(1100, 720),
    );
    await expect
      .poll(async () => {
        sizeOutput += Buffer.from(
          (await observer.read(attachment.id)).data,
        ).toString();
        return [...sizeOutput.matchAll(/PTY SIZE (\d+) (\d+)/g)].length;
      })
      .toBeGreaterThan(0);
    const beforeSizes = [...sizeOutput.matchAll(/PTY SIZE (\d+) (\d+)/g)].map(
      (m) => m[0],
    );
    await desktop.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()[0].setSize(1400, 880),
    );
    await expect
      .poll(async () => {
        sizeOutput += Buffer.from(
          (await observer.read(attachment.id)).data,
        ).toString();
        const sizes = [...sizeOutput.matchAll(/PTY SIZE (\d+) (\d+)/g)].map(
          (m) => m[0],
        );
        return sizes.at(-1) !== beforeSizes.at(-1);
      })
      .toBe(true);
    await observer.resizeControl(attachment.id, "take");
    await expect(sizeControls).toContainText("Local fitting only");
    await sizeControls
      .getByRole("button", {
        name: "Use this view for remote size",
        exact: true,
      })
      .click();
    await expect(sizeControls).toContainText("Remote size follows this view");
    assert.equal(await observer.resizeControl(attachment.id, "status"), false);
    await sizeControls
      .getByRole("button", { name: "Release size control", exact: true })
      .click();
    await expect(sizeControls).toContainText("Local fitting only");
    await sizeControls
      .getByRole("button", {
        name: "Use this view for remote size",
        exact: true,
      })
      .click();
    await expect(sizeControls).toContainText("Remote size follows this view");
    const foreignSize = await page.evaluate(
      (id) => window.channelterm.resize(id, { columns: 80, rows: 24 }),
      attachment.id,
    );
    assert.equal(foreignSize.ok, false);
    await page.screenshot({ path: "test-results/ssh-remote-size.png" });
    await page.locator(".terminal-view:visible").click({ button: "right" });
    const context = page.locator("#workbench-menu");
    await expect(
      context.getByRole("menuitem", { name: "Embedded debugging" }),
    ).toHaveCount(0);
    await context
      .getByRole("menuitem", { name: "File Transfer", exact: true })
      .focus();
    await page.keyboard.press("ArrowRight");
    await expect(context.locator('[data-action="file.send"]')).toBeEnabled();
    await expect(context.locator('[data-action="file.receive"]')).toBeEnabled();
    await expect(context.locator('[data-action="file.resume"]')).toHaveCount(0);
    await page.keyboard.press("Escape");
    await checkSSHFiles(desktop, page, fixture);
    await page
      .locator(".terminal-pane:not([hidden]) .xterm-helper-textarea")
      .focus();
    await page.keyboard.type("gui-ssh-input");
    await page.keyboard.press("Enter");
    let output = "";
    await expect
      .poll(async () => {
        output += Buffer.from(
          (await observer.read(attachment.id)).data,
        ).toString();
        return output;
      })
      .toContain("gui-ssh-input");
    await page
      .locator(".terminal-tab.active")
      .getByRole("button", { name: "Close tab (detach)", exact: true })
      .click();
    await expect(page.locator(".terminal-tab.active")).toContainText(
      "Created serial",
    );
    await expect(page.locator(".xterm-screen:visible")).toHaveCount(1);
    assert.equal(
      (await observer.list()).find((s) => s.session_id === ssh.session_id)
        ?.state,
      "open",
    );
    assert.equal(
      (await observer.list()).find((s) => s.session_id === serial.session_id)
        ?.state,
      "open",
    );
    assert.deepEqual(errors, []);
  } catch (error) {
    await recordDesktopFailure(desktop, fixture, observer);
    throw error;
  } finally {
    await desktop?.close();
    await observer.disconnect();
    await fixture.stop();
  }
}
