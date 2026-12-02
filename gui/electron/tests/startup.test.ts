import test from "node:test";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import assert from "node:assert/strict";
import {
  LocalHostStartup,
  companionPath,
  defaultHostEndpoint,
  launchCompanion,
  recordCompanionExit,
} from "../src/main/host/startup";
import { HostError } from "../src/main/host/errors";

test("startup reuses occupied listeners and never starts for custom endpoints", async () => {
  let probes = 0;
  const startup = new LocalHostStartup({
    listening: async () => {
      probes++;
      return true;
    },
    launch: async () => {
      assert.fail("must not start a second Host");
    },
    pause: async () => {
      assert.fail("must not wait");
    },
  });
  const signal = new AbortController().signal;
  await startup.ensure(defaultHostEndpoint, signal);
  for (const endpoint of [
    "http://127.0.0.1:37100/mcp",
    "http://127.0.0.1:37099/other",
    "http://[::1]:37099/mcp",
  ])
    await startup.ensure(endpoint, signal);
  assert.equal(probes, 1);
  assert.match(
    companionPath(process.cwd(), "win32"),
    /host[\\/]channelterm.exe$/,
  );
  assert.match(companionPath(process.cwd(), "linux"), /host[\\/]channelterm$/);
});

test("a stale companion cannot launch after an occupied listener disappears", async () => {
  const previous = process.env.CHANNELTERM_INTERNAL_GUI_COMPANION_STATE;
  process.env.CHANNELTERM_INTERNAL_GUI_COMPANION_STATE = "outdated";
  let listening = true;
  const startup = new LocalHostStartup({
    listening: async () => listening,
    launch: (onExit) => launchCompanion("must-not-execute", onExit),
    pause: async () => assert.fail("must not wait for an unverified binary"),
  });
  try {
    await startup.ensure(defaultHostEndpoint, new AbortController().signal);
    listening = false;
    await assert.rejects(
      startup.ensure(defaultHostEndpoint, new AbortController().signal),
      { code: "host_companion_outdated" },
    );
  } finally {
    if (previous === undefined)
      delete process.env.CHANNELTERM_INTERNAL_GUI_COMPANION_STATE;
    else process.env.CHANNELTERM_INTERNAL_GUI_COMPANION_STATE = previous;
  }
});

test("startup launches once, waits for readiness, and cancellation cannot spawn", async () => {
  let probes = 0,
    launches = 0;
  const startup = new LocalHostStartup({
    listening: async () => ++probes >= 3,
    launch: async () => {
      launches++;
    },
    pause: async () => {},
  });
  const controller = new AbortController();
  await startup.ensure(defaultHostEndpoint, controller.signal);
  await startup.ensure(defaultHostEndpoint, controller.signal);
  assert.equal(launches, 1);
  controller.abort();
  await assert.rejects(startup.ensure(defaultHostEndpoint, controller.signal));
  assert.equal(launches, 1);
});

test("listener failures fail closed; startup timeouts do not replay process creation", async () => {
  let launches = 0;
  const controller = new AbortController();
  const blocked = new LocalHostStartup({
    listening: async () => {
      throw new HostError("disconnected", "timeout");
    },
    launch: async () => {
      launches++;
    },
    pause: async () => {},
  });
  await assert.rejects(blocked.ensure(defaultHostEndpoint, controller.signal));
  assert.equal(launches, 0);
  const slow = new LocalHostStartup({
    listening: async () => false,
    launch: async () => {
      launches++;
    },
    pause: async () => {},
  });
  for (let i = 0; i < 2; i++)
    await assert.rejects(
      slow.ensure(defaultHostEndpoint, controller.signal),
      /did not become ready/,
    );
  assert.equal(launches, 1);
});

test("known process exit and launch failure allow an explicit retry", async () => {
  let launches = 0;
  const startup = new LocalHostStartup({
    listening: async () => false,
    launch: async (onExit) => {
      launches++;
      onExit(1, null);
    },
    pause: async () => {},
  });
  for (let i = 0; i < 2; i++)
    await assert.rejects(
      startup.ensure(defaultHostEndpoint, new AbortController().signal),
      /exited during startup \(exit code 1\)/,
    );
  assert.equal(launches, 2);
  const missing = new LocalHostStartup({
    listening: async () => false,
    launch: async () => {
      launches++;
      throw new HostError("configuration", "missing executable");
    },
    pause: async () => {},
  });
  for (let i = 0; i < 2; i++)
    await assert.rejects(
      missing.ensure(defaultHostEndpoint, new AbortController().signal),
      /missing executable/,
    );
  assert.equal(launches, 4);
});

test("concurrent windows see the same spawn failure", async () => {
  let launches = 0;
  const failure = new HostError("configuration", "missing executable");
  let rejectSpawn!: (error: Error) => void;
  const spawn = new Promise<void>((_, reject) => {
    rejectSpawn = reject;
  });
  const startup = new LocalHostStartup({
    listening: async () => false,
    launch: () => {
      launches++;
      return spawn;
    },
    pause: async () => assert.fail("spawn has not succeeded"),
  });
  const signal = new AbortController().signal;
  const waiters = [
    startup.ensure(defaultHostEndpoint, signal),
    startup.ensure(defaultHostEndpoint, signal),
  ];
  rejectSpawn(failure);
  for (const waiter of waiters)
    await assert.rejects(waiter, (error) => error === failure);
  assert.equal(launches, 1);
});

test("a listener that wins the bind race is available for authentication", async () => {
  let occupied = false;
  let probes = 0;
  let launches = 0;
  let release!: () => void;
  const delayedRefusal = new Promise<void>((resolve) => {
    release = resolve;
  });
  const startup = new LocalHostStartup({
    listening: async () => {
      if (++probes === 1) {
        await delayedRefusal;
        return false;
      }
      return occupied;
    },
    launch: async (onExit) => {
      launches++;
      occupied = true;
      onExit(1, null);
    },
    pause: async () => {},
  });
  const signal = new AbortController().signal;
  const first = startup.ensure(defaultHostEndpoint, signal);
  await startup.ensure(defaultHostEndpoint, signal);
  release();
  await first;
  assert.equal(launches, 1);
});

test("cancellation during probing or readiness waiting never launches another Host", async () => {
  for (const duringProbe of [true, false]) {
    const controller = new AbortController();
    let launches = 0;
    const startup = new LocalHostStartup({
      listening: async () => {
        if (duringProbe) controller.abort();
        return false;
      },
      launch: async () => {
        launches++;
      },
      pause: async () => {
        controller.abort();
      },
    });
    await assert.rejects(
      startup.ensure(defaultHostEndpoint, controller.signal),
    );
    assert.equal(launches, duringProbe ? 0 : 1);
  }
});

test("companion exit observations stay bounded and preserve unknown exit codes", async () => {
  const directory = await mkdtemp(join(tmpdir(), "cterm-exit-"));
  try {
    await recordCompanionExit(directory, 10, 0, null);
    await recordCompanionExit(directory, 11, null, "SIGKILL");
    const data = await readFile(join(directory, "companion-exit.json"));
    assert.equal(data.length, 256);
    const event = JSON.parse(data.toString());
    assert.equal(event.pid, 11);
    assert.equal(event.code, null);
    assert.equal(event.signal, "SIGKILL");
    assert.equal(event.event, "child_exit_observed");
    assert.equal(event.reason, undefined);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
