import assert from "node:assert/strict";
import test from "node:test";
import { startFixture } from "./fixture";

test("concurrent fixture requests receive their own ordered replies", async () => {
  const fixture = await startFixture();
  try {
    const [count, exit] = await Promise.all([
      fixture.command("device-open-count"),
      fixture.command("sweep-idle"),
    ]);
    assert.equal(count.data, "0");
    assert.equal(exit.data, "false");
  } finally {
    await fixture.stop();
  }
  assert.equal(fixture.process.exitCode, 0);
  await fixture.stop();
});
