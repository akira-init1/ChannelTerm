import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { once } from "node:events";
import { HostClient } from "../src/main/host/client";
import { HostError, publicError } from "../src/main/host/errors";
import { startFixture } from "./fixture";

test("explicit shared close binds to this client's attachment and closes for observers, including leased Sessions", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  const observer = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    await observer.connect();
    const id = (await client.list())[0]!.session_id;
    const old = await client.attach(id);
    const foreign = await observer.attach(id);
    await assert.rejects(client.closeSession(foreign.id), {
      code: "cancelled",
    });
    await client.detach(old.id);
    const active = await client.attach(id);
    await assert.rejects(client.closeSession(old.id), { code: "cancelled" });
    assert.equal((await observer.list())[0]!.state, "open");
    await fixture.command("lease");
    // Closing is the Host's destructive lifecycle operation, not safe lease cancellation.
    const closing = client.closeSession(active.id);
    await assert.rejects(client.closeSession(active.id), { code: "busy" });
    await assert.rejects(
      client.write(active.id, "must-not-write-during-close"),
      { code: "busy" },
    );
    await closing;
    assert.deepEqual(await observer.list(), []);
    await assert.rejects(observer.write(foreign.id, "closed"), {
      code: "closed",
    });
    await assert.rejects(client.closeSession(active.id), { code: "closed" });
  } finally {
    await client.disconnect();
    await observer.disconnect();
    await fixture.stop();
  }
});

test("a tab handoff rejects a different Host with matching Session ID and reference", async () => {
  const first = await startFixture();
  const source = new HostClient(first.endpoint, first.token);
  try {
    await source.connect();
    const original = (await source.list())[0]!;
    const active = await source.attach(original.session_id);
    const captured = source.describeAttachment(active.id);
    const second = await startFixture();
    const destination = new HostClient(second.endpoint, second.token);
    try {
      await destination.connect();
      const replacement = (await destination.list())[0]!;
      assert.equal(replacement.session_id, original.session_id);
      assert.equal(replacement.session_ref, original.session_ref);
      assert.notEqual(replacement.registration_generation, captured.generation);
      await assert.rejects(
        destination.attach(
          original.session_id,
          captured.settings,
          captured.generation,
        ),
        { code: "closed" },
      );
      await source.write(active.id, "original");
    } finally {
      await destination.disconnect();
      await second.stop();
    }
  } finally {
    await source.disconnect();
    await first.stop();
  }
});

test("a reused Session ID starts fresh tab, event and recording cursors", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    const original = (await client.list())[0]!;
    const tab = await client.attach(original.session_id);
    const source = client.describeAttachment(tab.id);
    const second = await client.attach(original.session_id);
    const capture = await client.captureOutput(
      second.id,
      new AbortController().signal,
    );
    assert.equal(capture.sessionId, original.session_id);
    await client.detach(second.id);
    await client.write(tab.id, "original\r");
    assert.equal(
      Buffer.from((await capture.read())!.data).toString(),
      "original\r",
    );
    await client.read(tab.id);
    await client.activity(tab.id);
    await fixture.command("transfer-start");
    assert.equal((await client.transfers(original.session_id)).length, 1);
    await client.closeSession(tab.id);
    await fixture.command("register-successor");
    const successor = (await client.list())[0]!;
    assert.equal(successor.session_id, original.session_id);
    assert.notEqual(successor.session_ref, original.session_ref);
    await assert.rejects(
      client.attach(
        source.attachment.sessionId,
        source.settings,
        source.generation,
      ),
      { code: "closed" },
    );
    const fresh = await client.attach(successor.session_id);
    await client.write(fresh.id, "successor");
    await assert.rejects(client.read(tab.id), { code: "closed" });
    await assert.rejects(client.write(tab.id, "stale"), { code: "closed" });
    await assert.rejects(client.activity(tab.id));
    await assert.rejects(capture.read());
    await capture.close();
    assert.deepEqual(await client.transfers(successor.session_id), []);
    assert.equal(
      Buffer.from((await client.read(fresh.id)).data).toString(),
      "successor",
    );
  } finally {
    await client.disconnect();
    await fixture.stop();
  }
});

test("shared close reports structured refusal and uncertain delivery without retry or secret disclosure", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  const original = globalThis.fetch;
  let calls = 0;
  let mode: "busy" | "uncertain" = "busy";
  try {
    await client.connect();
    const selected = (await client.list())[0]!;
    const active = await client.attach(selected.session_id);
    globalThis.fetch = async (input, init) => {
      const body =
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      if (
        body?.method === "tools/call" &&
        body.params?.name === "terminal_close"
      ) {
        calls++;
        assert.equal(body.params.arguments.session_id, selected.session_ref);
        if (mode === "uncertain") throw new Error("fixture-secret-close-error");
        return new Response(
          JSON.stringify({
            jsonrpc: "2.0",
            id: body.id,
            result: {
              isError: true,
              content: [],
              structuredContent: {
                error: {
                  code: "session_busy",
                  message: "fixture-secret-close-error",
                },
              },
            },
          }),
          { headers: { "Content-Type": "application/json" } },
        );
      }
      return original(input, init);
    };
    await assert.rejects(client.closeSession(active.id), { code: "busy" });
    assert.equal(calls, 1);
    mode = "uncertain";
    await assert.rejects(client.closeSession(active.id), (error: unknown) => {
      assert.doesNotMatch(JSON.stringify(publicError(error)), /fixture-secret/);
      return true;
    });
    assert.equal(calls, 2);
    assert.equal((await client.list())[0]!.state, "open");
  } finally {
    globalThis.fetch = original;
    await client.disconnect();
    await fixture.stop();
  }
});

test("attachment capacity rejects setup before device creation and recovers after detach", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    const sessionId = (await client.list())[0]!.session_id;
    const handles = [];
    for (let index = 0; index < 32; index++)
      handles.push(await client.attach(sessionId));
    await assert.rejects(client.attach(sessionId), { code: "busy" });
    await assert.rejects(
      client.openConnection({
        kind: "serial",
        port: "COM-FIXTURE",
        baud: 115200,
        dataBits: 8,
        parity: "none",
        stopBits: "1",
        flowControl: "none",
        label: "Capacity test",
      }),
      { code: "busy" },
    );
    assert.equal((await client.list()).length, 1);
    await client.detach(handles[0]!.id);
    const replacement = await client.attach(sessionId);
    await client.write(replacement.id, "capacity-recovered");
    assert.match(
      Buffer.from((await client.read(replacement.id)).data).toString(),
      /capacity-recovered/,
    );
    for (const handle of handles.slice(1)) client.validateAttachment(handle.id);
  } finally {
    await client.disconnect();
    await fixture.stop();
  }
});

test("one window retains independent attachments and cursors while another client stays isolated", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  const other = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    await other.connect();
    const sessionId = (await client.list())[0]!.session_id;
    const first = await client.attach(sessionId);
    const second = await client.attach(sessionId);
    const foreign = await other.attach(sessionId);
    assert.notEqual(first.id, second.id);
    await Promise.all([
      client.read(first.id),
      client.read(second.id),
      other.read(foreign.id),
    ]);
    assert.throws(() => other.validateAttachment(first.id), {
      code: "cancelled",
    });
    await client.write(first.id, "both-tabs-see-this");
    const output = await Promise.all([
      client.read(first.id),
      client.read(second.id),
    ]);
    for (const chunk of output)
      assert.equal(Buffer.from(chunk.data).toString(), "both-tabs-see-this");
    const pending = client.read(first.id);
    const cancelled = assert.rejects(pending, { code: "cancelled" });
    await client.detach(first.id);
    await cancelled;
    await client.detach(first.id);
    await client.write(second.id, "second-tab-survives");
    assert.equal(
      Buffer.from((await client.read(second.id)).data).toString(),
      "second-tab-survives",
    );
    const survivor = await other.read(foreign.id);
    assert.match(Buffer.from(survivor.data).toString(), /second-tab-survives/);
    await client.disconnect();
    await client.disconnect();
    await assert.rejects(client.read(second.id), { code: "cancelled" });
    assert.equal((await other.list())[0]!.state, "open");
    await other.write(foreign.id, "other-window-survives");
    assert.equal(
      Buffer.from((await other.read(foreign.id)).data).toString(),
      "other-window-survives",
    );
  } finally {
    await client.disconnect();
    await other.disconnect();
    await fixture.stop();
  }
});

test("real Go Host: output, ordinary writes, lease authority, cancellation, overwrite, and independent clients", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  const observer = new HostClient(fixture.endpoint, fixture.token);
  try {
    assert.equal((await client.connect()).lifetime, "persistent");
    await observer.connect();
    const list = await client.list();
    const id = list[0]!.session_id;
    assert.equal(list[0]!.label, "Isolated echo");
    const attachment = await client.attach(id);
    client.validateAttachment(attachment.id);
    assert.throws(() => client.validateAttachment("expired"), {
      code: "cancelled",
    });
    const second = await observer.attach(id);
    const snapshot = await client.read(attachment.id);
    assert.equal(snapshot.replay, true);
    assert.match(Buffer.from(snapshot.data).toString(), /Host ready/);
    await client.write(attachment.id, "GUI input\r");
    const live = await client.read(attachment.id);
    assert.equal(live.replay, false);
    assert.equal(Buffer.from(live.data).toString(), "GUI input\r");
    assert.match(
      Buffer.from((await observer.read(second.id)).data).toString(),
      /GUI input/,
    );
    assert.deepEqual(await client.read(attachment.id), {
      data: [],
      dropped: false,
    });

    // A disappeared right-click target is revalidated in Main before replacing
    // the existing attachment; no operation falls back to the selected Session.
    await assert.rejects(client.attach("missing-context-target"), {
      code: "closed",
    });
    await client.write(attachment.id, "still-attached-after-stale-target");
    assert.equal(
      Buffer.from((await client.read(attachment.id)).data).toString(),
      "still-attached-after-stale-target",
    );

    await fixture.command("lease");
    assert.equal((await client.list())[0]!.lease?.type, "terminal");
    await assert.rejects(
      client.write(attachment.id, "MUST-NOT-ARRIVE"),
      (error: unknown) => error instanceof HostError && error.code === "busy",
    );
    await fixture.command("output", "read-while-busy");
    const busyOutput = Buffer.from(
      (await client.read(attachment.id)).data,
    ).toString();
    assert.equal(busyOutput, "read-while-busy");
    await fixture.command("release");
    await client.write(attachment.id, "after-lease");
    assert.equal(
      Buffer.from((await client.read(attachment.id)).data).toString(),
      "after-lease",
    );

    const waiting = client.read(attachment.id);
    const rejected = assert.rejects(
      waiting,
      (error: unknown) =>
        error instanceof HostError && error.code === "cancelled",
    );
    await client.detach(attachment.id);
    await rejected;
    await client.detach(attachment.id);
    await assert.rejects(client.write(attachment.id, "stale"), {
      code: "cancelled",
    });
    const again = await client.attach(id);
    await client.read(again.id);
    await fixture.command("flood");
    const overwritten = await client.read(again.id);
    assert.equal(overwritten.dropped, true);
    assert.equal(overwritten.replay, true);
    assert.match(
      Buffer.from(overwritten.data).toString(),
      /retained-after-overwrite/,
    );

    await client.disconnect();
    await client.disconnect();
    assert.equal((await observer.list())[0]!.state, "open");
    await observer.write(second.id, "observer-survives");
    assert.match(
      Buffer.from((await observer.read(second.id)).data).toString(),
      /observer-survives/,
    );
    await fixture.command("close");
    await assert.rejects(observer.write(second.id, "closed"), {
      code: "closed",
    });
  } finally {
    await client.disconnect();
    await observer.disconnect();
    await fixture.stop();
  }
});

test("authentication failure and Host disconnect never expose the credential", async () => {
  const fixture = await startFixture();
  const wrong = new HostClient(fixture.endpoint, "obviously-wrong-test-token");
  const client = new HostClient(fixture.endpoint, fixture.token);
  try {
    await assert.rejects(wrong.connect(), (error: unknown) => {
      assert.equal(publicError(error).code, "unauthorized");
      assert.ok(
        !JSON.stringify(publicError(error)).includes(
          "obviously-wrong-test-token",
        ),
      );
      return true;
    });
    await client.connect();
    const attachment = await client.attach(
      (await client.list())[0]!.session_id,
    );
    await client.read(attachment.id);
    const waiting = client.read(attachment.id);
    const rejected = assert.rejects(waiting, (error: unknown) => {
      assert.equal(publicError(error).code, "disconnected");
      assert.ok(!JSON.stringify(publicError(error)).includes(fixture.token));
      return true;
    });
    await fixture.stop();
    await rejected;
  } finally {
    await wrong.disconnect();
    await client.disconnect();
    await fixture.stop();
  }
});

test("redirects cannot forward bearer credentials to another listener", async () => {
  let received = false;
  const target = createServer((_request, response) => {
    received = true;
    response.end();
  }).listen(0, "127.0.0.1");
  await once(target, "listening");
  const targetAddress = target.address();
  assert.ok(targetAddress && typeof targetAddress !== "string");
  const source = createServer((_request, response) => {
    response.writeHead(307, {
      Location: `http://127.0.0.1:${targetAddress.port}/mcp`,
    });
    response.end();
  }).listen(0, "127.0.0.1");
  await once(source, "listening");
  const address = source.address();
  assert.ok(address && typeof address !== "string");
  const client = new HostClient(
    `http://127.0.0.1:${address.port}/mcp`,
    "fake-redirect-token",
  );
  try {
    await assert.rejects(client.connect());
    assert.equal(received, false);
  } finally {
    await client.disconnect();
    source.closeAllConnections();
    target.closeAllConnections();
    source.close();
    target.close();
  }
});
