import test from "node:test";
import assert from "node:assert/strict";
import { HostClient } from "../src/main/host/client";
import { startFixture } from "./fixture";

test("Host identity operations issue once and isolate two installations of the same product", async () => {
  const fixture = await startFixture();
  const admin = new HostClient(fixture.endpoint, fixture.token);
  const clients: HostClient[] = [];
  try {
    await fixture.openMasterValve();
    await admin.connect();
    const [board] = await admin.list();
    assert.ok(board);
    for (const display_name of ["Codex Windows", "Codex WSL"]) {
      const issued = await admin.manageAgent({
        action: "add",
        agent_type: "codex",
        display_name,
      });
      assert.ok(issued.identity && issued.credential);
      assert.notEqual(issued.credential, fixture.token);
      const client = new HostClient(fixture.endpoint, issued.credential);
      clients.push(client);
      await client.connect();
      assert.deepEqual(await client.list(), []);
      await fixture.grantSessionAccess(board, "read", issued.identity.agent_id);
      await assert.rejects(client.manageAgent({ action: "list" }));
    }
    const listed = await admin.manageAgent({ action: "list" });
    assert.equal(listed.credential, undefined);
    assert.equal(listed.agents.length, 2);
    const agent_id = listed.agents[0]!.agent_id;
    await admin.manageAgent({
      action: "rename",
      agent_id,
      display_name: "Renamed",
    });
    await admin.manageAgent({ action: "grant_write", agent_id });
    const rotated = await admin.manageAgent({ action: "rotate", agent_id });
    assert.ok(rotated.credential);
    await assert.rejects(clients[0]!.list());
    assert.ok((await clients[1]!.list()).length);
    const replacement = new HostClient(fixture.endpoint, rotated.credential);
    clients.push(replacement);
    await replacement.connect();
    assert.deepEqual(await replacement.list(), []);
    await admin.manageAgent({ action: "revoke", agent_id });
    await assert.rejects(replacement.list());
    const revoked = (await admin.manageAgent({ action: "list" })).agents.find(
      (a) => a.agent_id === agent_id,
    );
    assert.equal(revoked?.credential_status, "revoked");
    assert.equal(revoked.display_name, "Renamed");
    assert.equal(revoked.write_allowed, true);
    await admin.manageAgent({ action: "revoke_write", agent_id });
    const after = await admin.manageAgent({ action: "list" });
    const saved = after.agents.find((a) => a.agent_id === agent_id);
    assert.equal(saved?.write_allowed, false);
    assert.equal(saved.credential_status, "revoked");
    await assert.rejects(replacement.list());
    await admin.manageAgent({ action: "remove", agent_id });
    assert.equal(
      (await admin.manageAgent({ action: "list" })).agents.length,
      1,
    );
  } finally {
    await Promise.allSettled(clients.map((c) => c.disconnect()));
    await admin.disconnect();
    await fixture.stop();
  }
});
