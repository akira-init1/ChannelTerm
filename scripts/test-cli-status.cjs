async function verifyStatusTraces(traces) {
  const assert = (value, message) => {
    if (!value) throw Error(message);
  };
  const results = [];
  for (const [name, steps] of Object.entries(traces)) {
    const terminal = new Terminal({
      cols: 40,
      rows: 6,
      allowProposedApi: true,
      scrollback: 20000,
    });
    terminal.open(document.getElementById("terminal"));
    const write = (data) =>
      new Promise((resolve) => terminal.write(data, resolve));
    const line = (n) =>
      terminal.buffer.active
        .getLine(terminal.buffer.active.baseY + n)
        ?.translateToString(true).trimEnd() || "";
    const cursor = () =>
      [terminal.buffer.active.cursorX, terminal.buffer.active.cursorY].join(
        ",",
      );
    for (let i = 0; i < steps.length; i++) {
      const step = steps[i],
        before = cursor();
      if (step.resize) terminal.resize(60, 10);
      await write(step.data);
      if (step.update) {
        assert(cursor() === before, name + ": status moved typing cursor");
        assert(
          line(5).startsWith("board | user"),
          name + ": footer overwritten",
        );
      }
      if (step.menu) {
        assert(terminal.buffer.active.type === "normal", "menu entered alternate screen");
        assert(line(terminal.rows - 1) === "Settings", "menu did not take over footer");
      } else if (i < steps.length - 1) {
        const footer = line(terminal.rows - 1);
        assert(footer.startsWith(step.resize ? "new size" : "board | user"), name + ": lost footer: " + footer);
      }
      if (i === steps.length - 2) {
        if (name === "line") {
          assert(
            line(4) === "final> 中文",
            "line wrap/Unicode mismatch: " + line(4),
          );
          assert(line(5).startsWith("board | user"), "scroll overwrote footer");
        }
        if (name === "wrap") {
          const wrapped = Array.from({ length: 5 }, (_, row) => line(row)).indexOf("x".repeat(40));
          assert(wrapped >= 0 && wrapped < 4, "long command corrupted");
          assert(line(wrapped + 1) === "Y", "wrap-pending cursor changed");
        }
        if (name === "clear")
          assert(line(0) === "clear-ok", "clear-screen bytes were changed");
        if (name === "absolute")
          assert(line(4) === "absolute-ok", "absolute cursor escaped viewport");
        if (name === "menu") {
          assert(Array.from({ length: 5 }, (_, row) => line(row)).some(row => row.includes("board> continued")), "menu consumed pending output");
          const buffer = terminal.buffer.normal;
          assert(Array.from({ length: buffer.baseY }, (_, row) => buffer.getLine(row).translateToString(true)).includes("Settings"), "menu transcript missing from history");
        }
        if (name === "boot") {
          assert(line(4) === "root@board:~#", "final prompt lost");
          const buffer = terminal.buffer.active;
          const history = Array.from({ length: buffer.baseY }, (_, row) => buffer.getLine(row).translateToString(true));
          assert(history.includes("BOOT-HISTORY-FIRST"), "earlier boot output lost");
          assert(!history.some(row => row.startsWith("board | user")), "footer leaked into history");
          const reference = new Terminal({ cols: terminal.cols, rows: terminal.rows - 1, scrollback: 20000, allowProposedApi: true });
          reference.open(document.createElement("div"));
          await new Promise(resolve => reference.write(step.reference, resolve));
          const screenLines = (term, count) => Array.from({ length: count }, (_, i) =>
            term.buffer.active.getLine(i).translateToString(true).trimEnd());
          const expected = screenLines(reference, reference.buffer.active.length);
          const actual = screenLines(terminal, buffer.length - 1).slice(history.indexOf("BOOT-HISTORY-FIRST"));
          assert(actual.length === expected.length, "boot row count: " + actual.length + " vs " + expected.length);
          expected.forEach((row, i) => assert(actual[i] === row, "boot output differs on displayed row " + (i + 1)));
          reference.dispose();
        }
      }
      if (name === "alternate" && step.data.includes("alternate-ok")) {
        assert(
          terminal.buffer.active.type === "alternate",
          "alternate screen unavailable",
        );
        assert(line(0) === "alternate-ok", "alternate payload changed");
      }
    }
    // Full-screen scrolling must work again after cleanup, including repeated exit.
    await write(`\u001b[${terminal.rows};1H\r\nRESTORED`);
    assert(
      terminal.buffer.active.type === "normal",
      name + ": left alternate screen",
    );
    assert(line(terminal.rows - 1) === "RESTORED", name + ": scrolling region not restored");
    results.push(name + " PASS");
    terminal.dispose();
    document.getElementById("terminal").replaceChildren();
  }
  return results;
}

// Optional native xterm display verification; normal Go/CLI builds do not need Electron.
const { app, BrowserWindow } = require("electron");
const { readFileSync } = require("node:fs");
const path = require("node:path");
app
  .whenReady()
  .then(async () => {
    const win = new BrowserWindow({
      show: false,
      webPreferences: {
        sandbox: true,
        contextIsolation: true,
        nodeIntegration: false,
      },
    });
    try {
      await win.loadURL('data:text/html,<div id="terminal"></div>');
      await win.webContents.executeJavaScript(
        readFileSync(
          path.resolve(
            __dirname,
            "../gui/electron/node_modules/@xterm/xterm/lib/xterm.js",
          ),
          "utf8",
        ),
      );
      const traces = JSON.parse(readFileSync(process.argv[2], "utf8"));
      const result = await win.webContents.executeJavaScript(
        `(${verifyStatusTraces.toString()})(${JSON.stringify(traces)}).catch(error => ({error: String(error.stack)}))`,
      );
      if (!Array.isArray(result)) throw Error(JSON.stringify(result));
      console.log(result.join("\n"));
    } finally {
      win.destroy();
    }
    app.quit();
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
