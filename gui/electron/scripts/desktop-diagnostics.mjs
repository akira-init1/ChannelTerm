export async function recordDesktopFailure(desktop, fixture, observer) {
  // Capture only fixture identity and UI state. Form values, clipboard and
  // terminal contents can contain credentials even in a disposable profile.
  try {
    const windows = await desktop?.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows().map((w) => ({
        id: w.id,
        focused: w.isFocused(),
        visible: w.isVisible(),
      })),
    );
    const pages = [];
    for (const page of desktop?.windows() ?? []) {
      pages.push(
        await page.evaluate(() => ({
          focused: document.hasFocus(),
          active: document.activeElement?.tagName,
          dialogs: document.querySelectorAll('dialog[open], [role="dialog"]')
            .length,
          tabs: document.querySelectorAll(".terminal-tab").length,
          panel: document.querySelector(
            '#bottom-panel [role="tab"][aria-selected="true"]',
          )?.id,
        })),
      );
    }
    console.error(
      "Desktop failure state",
      JSON.stringify({ pid: fixture.process.pid, windows, pages }),
    );
  } catch (diagnostic) {
    console.error("Desktop window state unavailable", diagnostic.name);
  }
  try {
    if (fixture.process.exitCode === null && !fixture.process.signalCode) {
      const sessions = (await observer.list()).map((s) => ({
        reference: s.session_ref,
        registration: s.registration_generation,
        state: s.control?.state,
        version: s.control?.version,
        operation: s.control?.operation_id,
        clientInstance: s.control?.source?.instanceId,
      }));
      console.error(
        "Fixture registrations after failure",
        JSON.stringify(sessions),
      );
    }
  } catch (diagnostic) {
    console.error("Fixture registration state unavailable", diagnostic.name);
  }
}
