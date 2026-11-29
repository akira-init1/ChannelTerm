import { chooseSession, openPicker } from "./session-picker.mjs";
import assert from "node:assert/strict";
import { expect } from "@playwright/test";

/** Exercise production IPC and capture/confirm semantics against the real isolated Host. */
export async function checkControl(desktop, page, observer, sessionId) {
  const bottom = page.locator("#bottom-panel");
  const wasOpen = await bottom.isVisible();
  const originalTab = await bottom
    .locator('[role="tab"][aria-selected="true"]')
    .getAttribute("id");
  const panel = page.getByRole("region", { name: "Session control" });
  await expect(panel).toBeVisible();
  await page.getByTestId("control-takeover").click();
  const confirm = page.getByTestId("control-confirm");
  await expect(confirm).not.toContainText(sessionId);
  await expect(confirm).not.toContainText("CV-");
  // Completion after the confirmation opens must not silently target the next generation.
  const old = (await observer.list()).find(
    (s) => s.session_id === sessionId,
  ).control;
  await observer.control({
    action: "allow",
    session_id: old.session_id,
    version: old.version,
    operation_id: old.operation_id,
  });
  await confirm
    .getByRole("button", { name: "Take control", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toContainText(
    "Operation changed or completed",
  );
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close", exact: true })
    .click();
  const secondary = await observer.openConnection({
    kind: "serial",
    port: "COM-FIXTURE",
    baud: 115200,
    dataBits: 8,
    parity: "none",
    stopBits: "1",
    flowControl: "none",
    label: "Control secondary",
    wake: false,
  });
  await openPicker(page);
  await page
    .getByRole("button", { name: "Refresh Sessions", exact: true })
    .click();
  await page.keyboard.press("Escape");
  await chooseSession(page, "Control secondary");
  await expect(page.getByTestId("control-takeover")).toBeEnabled();
  await chooseSession(page, /SER-1/);
  await page.getByTestId("control-takeover").click();
  await confirm
    .getByRole("button", { name: "Take control", exact: true })
    .click();
  await expect(page.getByTestId("control-allow")).toBeEnabled();
  await desktop.evaluate(({ Menu }) =>
    Menu.getApplicationMenu().getMenuItemById("view.status").click(),
  );
  const result = page.getByTestId("control-result");
  await result.getByRole("button", { name: "Query original result" }).click();
  await expect(result).toContainText("Recovery confirmed");
  await chooseSession(page, "Control secondary");
  await expect(page.getByTestId("control-takeover")).toBeVisible();
  await expect(page.getByTestId("control-allow")).toHaveCount(0);
  assert.equal(
    (await observer.list()).find((s) => s.session_id === secondary.sessionId)
      .control.ai_paused,
    false,
  );
  await chooseSession(page, /SER-1/);
  await expect(page.getByTestId("control-allow")).toBeEnabled();
  await expect
    .poll(
      async () =>
        (await observer.list()).find((s) => s.session_id === sessionId).control
          .writable,
    )
    .toBe(false);
  await desktop.evaluate(({ BrowserWindow }) =>
    BrowserWindow.getAllWindows()[0].setSize(760, 500),
  );
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  await page.screenshot({ path: "test-results/control-takeover.png" });
  // The one original result stays available when the Host connection goes away.
  await page
    .getByRole("button", { name: "Disconnect from Host", exact: true })
    .click();
  await expect(result).toContainText("Recovery confirmed");
  await expect(
    result.getByRole("button", { name: "Query original result" }),
  ).toBeDisabled();
  await page
    .getByRole("button", { name: "Connect to Host...", exact: true })
    .click();
  await result.getByRole("button", { name: "Query original result" }).click();
  await expect(result).toContainText("Recovery confirmed");
  await chooseSession(page, /SER-1/);
  // Reconnecting registers a new controller instance. It must take over explicitly.
  await expect(page.getByTestId("control-allow")).toBeDisabled();
  await page
    .locator(".panel-status")
    .getByRole("button", { name: "Take control", exact: true })
    .click();
  await confirm
    .getByRole("button", { name: "Take control", exact: true })
    .click();
  await expect(page.getByTestId("control-allow")).toBeEnabled();
  await page.getByTestId("control-allow").click();
  await confirm.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect(result).toContainText("AI pause removed");

  await expect
    .poll(
      async () =>
        (await observer.list()).find((s) => s.session_id === sessionId).control
          .writable,
    )
    .toBe(true);
  const secondaryAttachment = await observer.attach(secondary.sessionId);
  await observer.closeSession(secondaryAttachment.id);
  await observer.detach(secondaryAttachment.id);
  const malformed = await page.evaluate(() =>
    window.channelterm.control({
      action: "takeover",
      session_id: "x",
      version: "CV-abcdefghijklmnop",
      operation_id: "",
      secret: "not-allowed",
    }),
  );
  assert.equal(malformed.ok, false);
  await bottom.locator("#" + originalTab).click();
  if (!wasOpen) {
    await desktop.evaluate(({ Menu }) =>
      Menu.getApplicationMenu().getMenuItemById("view.panel").click(),
    );
    await expect(bottom).toBeHidden();
  }
  await desktop.evaluate(({ BrowserWindow }) =>
    BrowserWindow.getAllWindows()[0].setSize(1180, 780),
  );
}
