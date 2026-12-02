import { expect } from "@playwright/test";

// A direct MenuItem.click() does not activate its owner like an OS menu click.
// Focus the intended window, then test focus and enabled state in the same Main
// turn as dispatch. Once dispatched, only observe the action's result.
export async function clickNativeMenu(desktop, page, id) {
  const handle = await desktop.browserWindow(page);
  try {
    const target = await handle.evaluate((window) => window.id);
    await page.bringToFront();
    await handle.evaluate((window) => window.focus());
    await expect
      .poll(
        () =>
          desktop.evaluate(
            ({ BrowserWindow, Menu }, { target, id }) => {
              const focused = BrowserWindow.getFocusedWindow()?.id;
              if (focused !== target)
                return `focused=${focused}, target=${target}`;
              const item = Menu.getApplicationMenu()?.getMenuItemById(id);
              if (!item?.enabled) return `unavailable=${id}`;
              item.click();
              return "dispatched";
            },
            { target, id },
          ),
        { message: `Dispatch native menu ${id} to window ${target}` },
      )
      .toBe("dispatched");
  } finally {
    await handle.dispose();
  }
}
