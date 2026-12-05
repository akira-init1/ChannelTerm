import assert from "node:assert/strict";
import test from "node:test";
import { HostClient } from "../src/main/host/client";
import { savedChannelSummaries } from "../src/main/host/validation";
import { startFixture } from "./fixture";

test("saved Channel discovery projects only metadata visible to the current credential", async (t) => {
  const fixture = await startFixture();
  const user = new HostClient(fixture.endpoint, fixture.token);
  const agent = new HostClient(fixture.endpoint, fixture.agentToken);
  try {
    await fixture.openMasterValve();
    const [info] = await Promise.all([user.connect(), agent.connect()]);
    assert.equal(info.savedChannels, true);
    assert.deepEqual(await user.savedChannels(), []);
    const { data: id } = await fixture.command("save-channel", "Bench");
    const row = {
      id,
      name: "Bench",
      backend: "serial",
      state: "unbound",
      terminalPermissions: [],
      filePermissions: [],
    };
    assert.deepEqual(await user.savedChannels(), [row]);
    assert.deepEqual(await agent.savedChannels(), []);
    const registration = (await user.list()).find(
      (row) => row.session_id === "electron-fixture",
    );
    assert.ok(registration?.registration_generation && id);
    const binding = {
      endpoint: info.endpoint,
      channelID: id,
      sessionID: registration.session_id,
      generation: registration.registration_generation,
    };
    for (const invalid of [
      { ...binding, endpoint: "https://example.invalid/" },
      { ...binding, generation: registration.session_ref },
      { ...binding, extra: true },
    ])
      await assert.rejects(user.bindSavedChannel(invalid), {
        code: "invalid_input",
      });
    await assert.rejects(agent.bindSavedChannel(binding), {
      code: "unauthorized",
    });
    await assert.rejects(
      user.bindSavedChannel({ ...binding, generation: "A".repeat(26) }),
      { code: "invalid_input", reason: "device_changed" },
    );
    assert.deepEqual(await user.savedChannels(), [row]);
    const target = { endpoint: info.endpoint, channelID: id };
    await assert.rejects(user.attach(target));
    await assert.rejects(
      agent.connectSavedChannel({
        ...target,
        endpoint: "https://example.invalid/",
      }),
      { code: "invalid_input" },
    );
    await assert.rejects(agent.connectSavedChannel(target));
    await assert.rejects(
      user.attach({ ...target, endpoint: "https://example.invalid/" }),
      { code: "invalid_input" },
    );
    await user.bindSavedChannel(binding);
    await assert.rejects(agent.attach(target));
    const tab = await user.attach(target);
    assert.equal(tab.session.session_id, binding.sessionID);
    assert.equal(tab.session.registration_generation, binding.generation);
    assert.equal(tab.session.session_ref, registration.session_ref);
    await user.write(tab.id, "catalog view\r");
    assert.match(
      Buffer.from((await user.read(tab.id)).data).toString(),
      /catalog view/,
    );
    await user.detach(tab.id);
    assert.deepEqual(await user.savedChannels(), [
      { ...row, state: "connected" },
    ]);
    assert.deepEqual(await agent.savedChannels(), []);
    await fixture.command("catalog-file-access", "send");
    assert.deepEqual(await user.savedChannels(), [
      {
        ...row,
        state: "connected",
        filePermissions: [{ protocol: "serial", direction: "send" }],
      },
    ]);
    await fixture.command("catalog-file-access", "revoke");
    assert.deepEqual(await user.savedChannels(), [
      { ...row, state: "connected" },
    ]);
    const original = await user.attach(target);
    await user.closeSession(original.id);
    await fixture.command("register-successor");
    const replacement = (await user.list()).find(
      (row) => row.session_id === binding.sessionID,
    );
    assert.ok(replacement?.registration_generation);
    assert.notEqual(replacement.registration_generation, binding.generation);
    await user.bindSavedChannel({
      ...binding,
      generation: replacement.registration_generation,
    });
    // The Host has rebound the Channel while the window still has its prior inventory.
    const stale = t.mock.method(user, "list", async () => [registration]);
    await assert.rejects(user.attach(target), { code: "closed" });
    stale.mock.restore();
    const fresh = await user.attach(target);
    assert.equal(fresh.session.session_ref, replacement.session_ref);
    await assert.rejects(user.write(original.id, "stale"), { code: "closed" });
    await user.detach(fresh.id);
    await user.disconnect();
    await assert.rejects(user.savedChannels(), { code: "disconnected" });
  } finally {
    await Promise.all([user.disconnect(), agent.disconnect()]);
    await fixture.stop();
  }
});

test("saved Channel IPC limits response fields and rejects malformed identities, states and names", () => {
  const row = {
    id: "CH-" + "a".repeat(32),
    type: "terminal",
    backend: "ssh",
    name: "SSH lab",
    state: "unbound",
    permissions: ["channel.discover"],
  };
  const [authorized] = savedChannelSummaries({
    channels: [
      { ...row, permissions: ["channel.discover", "channel.connect"] },
    ],
  });
  assert.equal(authorized?.canConnect, true);
  assert.deepEqual(authorized?.terminalPermissions, []);
  const [connected] = savedChannelSummaries({
    channels: [
      {
        ...row,
        state: "connected",
        capabilities: [
          "file.sftp.send",
          "file.sftp.receive",
          "file.scp.send",
          "file.scp.receive",
        ],
        permissions: [
          "channel.discover",
          "terminal.read",
          "terminal.exec",
          "terminal.write",
          "file.sftp.send",
          "file.scp.receive",
        ],
      },
    ],
  });
  const [serial] = savedChannelSummaries({
    channels: [
      {
        ...row,
        backend: "serial",
        state: "connected",
        permissions: ["channel.discover", "terminal.uboot", "terminal.rsp"],
      },
    ],
  });
  assert.deepEqual(serial?.terminalPermissions, ["uboot", "rsp"]);
  assert.ok(connected);
  assert.deepEqual(connected.terminalPermissions, ["read", "exec", "write"]);
  assert.deepEqual(connected.filePermissions, [
    { protocol: "sftp", direction: "send" },
    { protocol: "scp", direction: "receive" },
  ]);
  assert.deepEqual(
    savedChannelSummaries({ channels: [{ ...row, endpoint: "hidden" }] }),
    [
      {
        id: row.id,
        backend: "ssh",
        name: row.name,
        state: "unbound",
        terminalPermissions: [],
        filePermissions: [],
      },
    ],
  );
  for (const channels of [
    null,
    [row, row],
    [{ ...row, permissions: [] }],
    [
      {
        ...row,
        backend: "serial",
        permissions: ["channel.discover", "channel.connect"],
      },
    ],
    [{ ...row, permissions: ["channel.discover", "file.sftp.send"] }],
    [{ ...row, permissions: ["channel.discover", "terminal.read"] }],
    [{ ...row, permissions: ["channel.discover", "terminal.exec"] }],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "terminal.rsp"],
      },
    ],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "terminal.uboot"],
      },
    ],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "terminal.other"],
      },
    ],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "file.serial.send"],
      },
    ],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "file.sftp.exec"],
      },
    ],
    [
      {
        ...row,
        state: "connected",
        permissions: ["channel.discover", "file.scp.send", "file.scp.send"],
      },
    ],
    [{ ...row, id: "SER-1" }],
    [{ ...row, state: "running" }],
    [{ ...row, backend: "telnet" }],
    [{ ...row, name: "界".repeat(43) }],
    [{ ...row, name: "lab\nroom" }],
  ]) {
    assert.throws(() => savedChannelSummaries({ channels }), {
      code: "incompatible",
    });
  }
  const channels = Array.from({ length: 513 }, (_, i) => ({
    ...row,
    id: "CH-" + i.toString(16).padStart(32, "0"),
    name: String(i),
  }));
  assert.equal(
    savedChannelSummaries({ channels: channels.slice(1) }).length,
    512,
  );
  assert.throws(() => savedChannelSummaries({ channels }), {
    code: "incompatible",
  });
});
