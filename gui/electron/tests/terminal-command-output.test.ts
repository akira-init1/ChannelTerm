import assert from "node:assert/strict";
import test from "node:test";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { HostClient } from "../src/main/host/client";
import { TransferEvents } from "../src/main/host/transfer-events";
import { object } from "../src/main/host/validation";
import { startFixture } from "./fixture";

test("live and replay command output preserve prompt bytes across marker splits", async () => {
  const fixture = await startFixture();
  const gui = new HostClient(fixture.endpoint, fixture.token);
  const operator = new Client({ name: "command-display-test", version: "1" });
  try {
    await gui.connect();
    await operator.connect(
      new StreamableHTTPClientTransport(
        new URL("/operator/mcp", fixture.endpoint),
        {
          requestInit: {
            headers: { Authorization: `ChannelTerm-Operator ${fixture.token}` },
          },
        },
      ),
    );
    const registration = await operator.callTool({
      name: "client_instance",
      arguments: {
        action: "register",
        name: "command-display-test",
        entry: "test",
      },
    });
    const credential = object(
      object(registration.structuredContent).credential,
    );
    const target = (await gui.list())[0]!;
    const session = target.session_id;
    const view = await gui.attach(session);
    const before = Buffer.from((await gui.read(view.id)).data).toString();
    const capture = await gui.captureOutput(
      view.id,
      AbortSignal.timeout(10000),
    );
    try {
      const executed = operator.callTool({
        name: "terminal_exec",
        _meta: {
          "io.channelterm/instance": credential,
          "io.channelterm/control": { version: target.control!.version },
        },
        arguments: {
          session_id: session,
          command: "hostname -I",
          timeout_ms: 8000,
        },
      });
      // The in-memory device echoes the real Host bootstrap. Drive only the
      // device's response so event publication and GUI reads use normal paths.
      const raw = await Promise.race([
        capture.read(),
        executed.then((result) =>
          assert.fail(JSON.stringify(result.structuredContent)),
        ),
      ]);
      assert.ok(raw);
      const token = /'([a-f0-9]{12})''([a-f0-9]{12})'/.exec(
        Buffer.from(raw.data).toString(),
      );
      assert.ok(token);
      const id = token[1]! + token[2]!;
      assert.deepEqual((await gui.read(view.id)).data, []);
      const output =
        "A\r\nB\r\n\x1d\x1cliteral output\r\nhostname: invalid option";
      const prompt = "\x1b[32m[用户@ATK-IMX6U:~#]\x1b[0m\r\n$ ";
      await fixture.command(
        "output",
        "\x1e\x1f" + id + "\x1f\x1e" + output + "\x1d",
      );
      let live = "";
      for (let i = 0; i < 10 && !live; i++)
        live += Buffer.from((await gui.read(view.id)).data).toString();
      assert.equal(live, output);
      await fixture.command("output", "\x1c" + id + ":4\x1c\x1d" + prompt);
      const result = await executed;
      assert.equal(object(result.structuredContent).exit_code, 4);
      assert.equal(
        Buffer.from((await gui.read(view.id)).data).toString(),
        prompt,
      );
      const replay = await gui.attach(session);
      const retained = await gui.read(replay.id);
      assert.equal(retained.replay, true);
      assert.equal(
        Buffer.from(retained.data).toString(),
        before + output + prompt,
      );
    } finally {
      await capture.close();
    }
  } finally {
    await operator.close();
    await gui.disconnect();
    await fixture.stop();
  }
});

test("a rejected command preserves manual input and a failed bootstrap closes at lease release", () => {
  const state = new TransferEvents("s");
  const publish = (type: string, metadata: Record<string, unknown>) =>
    state.apply({
      next: state.cursor + 1,
      dropped: false,
      events: [{ id: state.cursor, type, session_id: "s", metadata }],
    });
  const manual = Buffer.from("user$ unfinished");
  publish("TERMINAL_COMMAND_FAILED", { command_id: "pending-input" });
  publish("LEASE_RELEASED", { type: "terminal", output_cursor: manual.length });
  assert.deepEqual(
    Buffer.from(state.filter(manual, manual.length).data),
    manual,
  );
  publish("TERMINAL_COMMAND_STARTED", {
    command_id: "bootstrap",
    output_cursor: manual.length,
  });
  publish("TERMINAL_COMMAND_FAILED", { command_id: "bootstrap" });
  const echo = Buffer.from("internal bootstrap");
  const release = manual.length + echo.length;
  publish("LEASE_RELEASED", { type: "terminal", output_cursor: release });
  const prompt = Buffer.from("[root@ATK-IMX6U:~#] ");
  const bytes = Buffer.concat([manual, echo, prompt]);
  assert.deepEqual(
    Buffer.from(state.filter(bytes, bytes.length).data),
    Buffer.concat([manual, prompt]),
  );
});

test("a failed command uses confirmed ranges for every split of a retained end marker", () => {
  const state = new TransferEvents("s");
  const publish = (
    type: string,
    metadata: Record<string, unknown>,
    dropped = false,
  ) =>
    state.apply({
      next: state.cursor + 1,
      dropped,
      events: [
        {
          id: state.cursor,
          type,
          session_id: "s",
          metadata: { command_id: "cmd", ...metadata },
        },
      ],
    });
  const echo = Buffer.from("bootstrap");
  const body = Buffer.from("A\r\nB\x1d\x1c literal output");
  const marker = Buffer.from("\x1d\x1c0123456789:130\x1c\x1d");
  const prompt = Buffer.from("guest@board:~$ ");
  const bytes = Buffer.concat([echo, body, marker, prompt]);
  const end = echo.length + body.length;
  publish("TERMINAL_COMMAND_STARTED", { output_cursor: 0 });
  assert.equal(state.filter(bytes, bytes.length).retryFrom, 0);
  publish("TERMINAL_COMMAND_OUTPUT_STARTED", { output_cursor: echo.length });
  for (let n = end + 1; n < end + marker.length; n++) {
    assert.equal(
      state.filter(bytes.subarray(n), bytes.length, true).retryFrom,
      n,
    );
  }
  publish("TERMINAL_COMMAND_FAILED", {
    hidden_start: end,
    hidden_end: end + marker.length,
  });
  for (let n = 0; n <= bytes.length; n++) {
    const first = state.filter(bytes.subarray(0, n), n);
    const second = state.filter(bytes.subarray(n), bytes.length);
    assert.deepEqual(
      Buffer.from([...first.data, ...second.data]),
      Buffer.concat([body, prompt]),
    );
  }
  // A lost prefix can contain other commands. Resume at a known boundary.
  publish(
    "TERMINAL_COMMAND_OUTPUT_STARTED",
    { output_cursor: echo.length },
    true,
  );
  const recovered = state.filter(bytes, bytes.length);
  assert.equal(recovered.dropped, true);
  assert.deepEqual(Buffer.from(recovered.data), Buffer.from("A\r\nB"));
  assert.throws(() =>
    publish("TERMINAL_COMMAND_COMPLETED", { hidden_start: 10, hidden_end: 9 }),
  );
});
