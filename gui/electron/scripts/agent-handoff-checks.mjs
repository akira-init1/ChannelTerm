import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { readFile, rm, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { promisify } from "node:util";
import { expect } from "@playwright/test";
import { HostClient } from "../src/main/host/client.ts";

export async function checkAgentHandoff(
  desktop,
  page,
  fixture,
  observer,
  profile,
) {
  const integration = page.locator(".agent-page");
  const formatDialog = page.getByRole("dialog", {
    name: "Connect a third-party Agent",
  });
  const create = formatDialog.getByRole("button", {
    name: "Create identity and generate configuration",
  });
  const name = formatDialog.getByRole("textbox", { name: "Display name" });
  const preview = formatDialog.locator("pre");
  const save = formatDialog.getByRole("button", { name: "Save configuration" });
  const savedPath = resolve(profile, "third-party-agent.json");
  const occupiedPath = resolve(profile, "existing-agent.json");
  const rotatedPath = resolve(profile, "third-party-rotated-token");
  await writeFile(occupiedPath, "existing configuration");
  await desktop.evaluate(({ dialog, clipboard }) => {
    globalThis.handoffTest = {
      picker: dialog.showSaveDialog,
      copy: clipboard.writeText,
      saves: 0,
    };
    dialog.showSaveDialog = async () => {
      globalThis.handoffTest.saves++;
      const filePath = globalThis.handoffTest.path;
      return filePath ? { canceled: false, filePath } : { canceled: true };
    };
    clipboard.writeText = async (text) => {
      if (globalThis.handoffTest.rejectWrite)
        throw new Error("Fixture clipboard unavailable");
      globalThis.handoffTest.clipboard = text;
    };
  });
  const chooseSave = (path) =>
    desktop.evaluate((_electron, path) => {
      globalThis.handoffTest.path = path;
    }, path);
  const copied = () => desktop.evaluate(() => globalThis.handoffTest.clipboard);
  const initialCount = (await observer.manageAgent({ action: "list" })).agents
    .length;
  try {
    const search = integration.getByRole("searchbox");
    await search.fill("no-matching-local-agent");
    await expect(integration.getByText("No matching agents")).toBeVisible();
    await integration
      .getByRole("button", { name: "Connect a third-party Agent" })
      .click();
    await expect(formatDialog).toBeVisible();
    await expect(name).toBeFocused();
    await expect(create).toBeDisabled();
    await expect(formatDialog).toContainText(
      "loopback addresses work only on the Host machine",
    );
    await desktop.evaluate(() => {
      globalThis.handoffTest.rejectWrite = true;
    });
    const unavailable = await page.evaluate(
      (endpoint) =>
        window.channelterm.agentHandoff({ action: "copyEndpoint", endpoint }),
      fixture.endpoint,
    );
    assert.equal(unavailable.ok, false, "Failed clipboard write acknowledged");
    await desktop.evaluate(() => {
      globalThis.handoffTest.rejectWrite = false;
    });
    await formatDialog.getByRole("button", { name: "Copy address" }).click();
    await expect(formatDialog.getByText("MCP address copied")).toBeVisible();
    assert.equal(await copied(), fixture.endpoint);
    await name.fill("界".repeat(43));
    await expect(create).toBeDisabled();
    await name.fill("Disposable third-party Agent");
    await expect(preview).toContainText("Bearer <AGENT_CREDENTIAL>");
    const stale = await page.evaluate(() =>
      window.channelterm.agentHandoff({
        action: "issue",
        endpoint: "http://127.0.0.1:1/mcp",
        name: "Stale target",
      }),
    );
    assert.ok(!stale.ok && stale.error.code === "cancelled");
    // Submit twice in the same turn to exercise the guard before React rerenders.
    await create.evaluate((button) => {
      button.form.requestSubmit(button);
      button.form.requestSubmit(button);
    });
    await expect(formatDialog).toContainText(
      "Identity created. Verify the MCP connection from your Agent.",
    );
    assert.equal(await desktop.evaluate(() => globalThis.handoffTest.saves), 0);
    const duplicate = await page.evaluate(
      (endpoint) =>
        window.channelterm.agentHandoff({
          action: "issue",
          endpoint,
          name: "Unexpected duplicate",
        }),
      fixture.endpoint,
    );
    assert.ok(!duplicate.ok && duplicate.error.code === "busy");

    await formatDialog.getByRole("button", { name: "Copy token" }).click();
    await expect(
      formatDialog.getByText("Token copied", { exact: true }),
    ).toBeVisible();
    const token = await copied();
    assert.ok(/^[a-f0-9]{64}$/.test(token) && token !== fixture.token);
    assert.ok(!(await formatDialog.innerText()).includes(token));
    await expect(
      formatDialog.getByRole("button", { name: "Show token" }),
    ).toHaveCount(0);
    for (const [format, syntax] of [
      ["YAML", "headers:"],
      ["TOML", "[headers]"],
      ["HTTP", `POST ${fixture.endpoint}`],
      ["JSON", '"headers"'],
    ]) {
      await formatDialog
        .getByRole("button", { name: format, exact: true })
        .click();
      const config = await preview.textContent();
      assert.ok(
        config.includes(syntax) &&
          !config.includes(token) &&
          config.includes("<AGENT_CREDENTIAL>"),
      );
    }
    await expect(preview).toContainText("Bearer <AGENT_CREDENTIAL>");
    await formatDialog
      .getByRole("button", { name: "Copy configuration" })
      .click();
    await expect(
      formatDialog.getByText("MCP configuration copied"),
    ).toBeVisible();
    const config = JSON.parse(await copied());
    assert.equal(config.url, fixture.endpoint);
    assert.ok(config.headers.Authorization === `Bearer ${token}`);

    await save.click();
    await expect(save).toBeEnabled();
    await expect(
      formatDialog.getByText("Configuration saved", { exact: true }),
    ).toHaveCount(0);
    await chooseSave(occupiedPath);
    await save.click();
    await expect(formatDialog.getByRole("alert")).toContainText(
      "Could not complete the credential action",
    );
    assert.equal(
      await readFile(occupiedPath, "utf8"),
      "existing configuration",
    );
    await chooseSave(savedPath);
    await save.click();
    await expect(
      formatDialog.getByText("Configuration saved", { exact: true }),
    ).toBeVisible();
    assert.ok(
      JSON.parse(await readFile(savedPath, "utf8")).headers.Authorization ===
        `Bearer ${token}`,
    );

    const { agents } = await observer.manageAgent({ action: "list" });
    assert.equal(agents.length, initialCount + 1);
    const identity = agents.find(
      (row) => row.display_name === "Disposable third-party Agent",
    );
    assert.equal(identity?.agent_type, "private");
    const cli = resolve(
      "test-results",
      process.platform === "win32" ? "files.exe" : "files",
    );
    const { stdout } = await promisify(execFile)(
      cli,
      ["agent", "info", "--endpoint", fixture.endpoint, identity.agent_id],
      {
        env: { ...process.env, CHANNELTERM_HTTP_AUTH_TOKEN: fixture.token },
        timeout: 15000,
      },
    );
    assert.equal(JSON.parse(stdout).identity?.agent_id, identity.agent_id);
    assert.ok(!stdout.includes(token));
    const agent = new HostClient(fixture.endpoint, token);
    try {
      await agent.connect();
      assert.deepEqual(await agent.list(), []);
      const [board] = await observer.list();
      await fixture.grantSessionAccess(board, "read", identity.agent_id);
      assert.deepEqual(
        (await agent.list()).map((entry) => entry.session_id),
        [board.session_id],
      );
    } finally {
      await agent.disconnect();
    }

    await page.keyboard.press("Escape");
    await expect(formatDialog.getByRole("alert")).toContainText(
      "Keep a private copy of the token",
    );
    await formatDialog.getByRole("button", { name: "Keep open" }).click();
    await expect(formatDialog).toBeVisible();
    await formatDialog
      .getByRole("button", { name: "Close", exact: true })
      .click();
    await formatDialog
      .getByRole("button", { name: "Close and discard token" })
      .click();
    await expect(formatDialog).toHaveCount(0);
    await search.clear();

    const row = integration
      .getByRole("listitem")
      .filter({ hasText: identity.agent_id });
    await expect(row).toContainText("Connection unverified");
    assert.ok(!(await integration.innerText()).includes(token));
    const confirm = integration.getByRole("button", {
      name: "Confirm",
      exact: true,
    });
    await row.getByRole("button", { name: "Rename", exact: true }).click();
    await integration
      .locator(".notice")
      .getByRole("textbox", { name: "Display name" })
      .fill("Renamed third-party Agent");
    await confirm.click();
    await expect(row).toContainText("Renamed third-party Agent");
    await chooseSave(rotatedPath);
    await row.getByRole("button", { name: "Reissue credential" }).click();
    await confirm.click();
    await expect(
      integration
        .getByRole("status")
        .filter({ hasText: "using the new credential file" }),
    ).toBeVisible();
    const replacement = (await readFile(rotatedPath, "utf8")).trim();
    assert.ok(/^[a-f0-9]{64}$/.test(replacement) && replacement !== token);
    await row.getByRole("button", { name: "Revoke Bearer Token" }).click();
    await confirm.click();
    await expect(row).toContainText("Credential revoked");
    await row.getByRole("button", { name: "Delete identity" }).click();
    await confirm.click();
    await expect(row).toHaveCount(0);
    assert.equal(
      (await observer.manageAgent({ action: "list" })).agents.length,
      initialCount,
    );
    const created = await page.evaluate(
      (endpoint) =>
        window.channelterm.agentHandoff({
          action: "issue",
          endpoint,
          name: "Disposable handoff isolation",
        }),
      fixture.endpoint,
    );
    assert.equal(created.value.kind, "issued");
    assert.ok(!("token" in created.value) && !("credential" in created.value));
    const handle = created.value.handoff;
    try {
      const nextWindow = desktop.waitForEvent("window");
      assert.equal(
        (await page.evaluate(() => window.channelterm.newWindow())).ok,
        true,
      );
      const other = await nextWindow;
      try {
        const foreign = await other.evaluate(
          (handoff) =>
            window.channelterm.agentHandoff({ action: "copyToken", handoff }),
          handle,
        );
        assert.equal(foreign.ok, false);
      } finally {
        const native = await desktop.browserWindow(other);
        await Promise.all([
          other.waitForEvent("close"),
          native.evaluate((window) => window.close()),
        ]);
        const owner = await desktop.browserWindow(page);
        await owner.evaluate((window) => window.focus());
      }
      await desktop.evaluate(() => {
        const now = Date.now;
        globalThis.handoffTest.now = now;
        Date.now = () => now() + 301000;
      });
      try {
        const expired = await page.evaluate(
          (handoff) =>
            window.channelterm.agentHandoff({ action: "copyToken", handoff }),
          handle,
        );
        assert.equal(expired.ok, false);
        assert.equal(expired.error.code, "cancelled");
      } finally {
        await desktop.evaluate(() => {
          Date.now = globalThis.handoffTest.now;
        });
      }
      const cleared = await page.evaluate(
        (handoff) =>
          window.channelterm.agentHandoff({ action: "copyToken", handoff }),
        handle,
      );
      assert.equal(cleared.ok, false);
    } finally {
      await page.evaluate(
        (handoff) =>
          window.channelterm.agentHandoff({ action: "dismiss", handoff }),
        handle,
      );
      await observer.manageAgent({
        action: "remove",
        agent_id: created.value.identity.agent_id,
      });
    }
  } finally {
    await desktop.evaluate(({ dialog, clipboard }) => {
      dialog.showSaveDialog = globalThis.handoffTest.picker;
      clipboard.writeText = globalThis.handoffTest.copy;
      delete globalThis.handoffTest;
    });
    await Promise.all(
      [savedPath, occupiedPath, rotatedPath].map((path) =>
        rm(path, { force: true }),
      ),
    );
  }
}
