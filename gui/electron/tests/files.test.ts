import test from "node:test";
import assert from "node:assert/strict";
import { TransferEvents } from "../src/main/host/transfer-events";
import {
  DesktopFiles,
  TransferConfirmation,
  directoryResult,
  remotePath,
  downloadName,
  checkpointResult,
  checkpointIdentifier,
} from "../src/main/files";
import { HostClient } from "../src/main/host/client";
import { startFixture } from "./fixture";
import { mkdtemp, mkdir, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

test("drops grant bounded one-use selections, preserve directories and reject stale hosts", async () => {
  const root = await mkdtemp(join(tmpdir(), "channelterm-drop-"));
  try {
    const file = join(root, "Unicode 文件.bin");
    const folder = join(root, "folder");
    await writeFile(file, "fixture");
    await mkdir(folder);
    const files = new DesktopFiles("must-never-execute");
    const host = { validateFileSession: async (_id: string) => {} };
    const selected = await files.selectDropped(host, "original", [
      file,
      folder,
    ]);
    assert.deepEqual(
      selected.map((s) => s.kind),
      ["file", "directory"],
    );
    assert.equal(JSON.stringify(selected).includes(root), false);
    assert.throws(() => files.takeSelection("other", selected[0]!.id, "send"), {
      code: "invalid_input",
    });
    assert.equal(
      files.takeSelection("original", selected[0]!.id, "send"),
      file,
    );
    assert.throws(() =>
      files.takeSelection("original", selected[0]!.id, "send"),
    );
    for (const value of [
      [],
      [file, file],
      ["relative"],
      [""],
      [null],
      [file + "\0"],
      Array(17).fill(file),
      [join(root, "missing")],
    ]) {
      await assert.rejects(files.selectDropped(host, "original", value), {
        code: "invalid_input",
      });
    }
    const changed = files.remember(file, "original", "send", "directory");
    await assert.rejects(
      files.transfer(new HostClient("http://127.0.0.1:1/mcp", "fake"), {
        sessionId: "original",
        direction: "send",
        selectionId: changed.id,
        remotePath: "/tmp/changed",
      }),
      { code: "invalid_input" },
    );
    const staleHost = {
      validateFileSession: async (_id: string) => {
        files.clearSelections();
      },
    };
    await assert.rejects(files.selectDropped(staleHost, "original", [file]), {
      code: "cancelled",
    });
    assert.throws(() =>
      files.takeSelection("original", selected[1]!.id, "send"),
    );
    let finish!: () => void;
    let calls = 0;
    const pending = files.selectDropped(
      {
        validateFileSession: () =>
          ++calls === 1
            ? new Promise<void>((resolve) => {
                finish = resolve;
              })
            : Promise.resolve(),
      },
      "original",
      [file],
    );
    await assert.rejects(files.selectDropped(host, "original", [folder]), {
      code: "busy",
    });
    files.clearSelections();
    finish();
    await assert.rejects(pending, { code: "cancelled" });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("directory options reject invalid modes and resume conflicts before consuming selections", async () => {
  const files = new DesktopFiles("must-never-execute");
  const host = new HostClient("http://127.0.0.1:1/mcp", "fake");
  const selection = files.remember("fake", "session", "send");
  for (const options of [
    { directoryMode: "zip" },
    { directoryMode: "ask" },
    { directoryMode: "files", resumable: true },
  ]) {
    await assert.rejects(
      files.transfer(host, {
        sessionId: "session",
        direction: "send",
        selectionId: selection.id,
        remotePath: "/tmp/file",
        ...options,
      }),
      { code: "invalid_input" },
    );
  }
  assert.equal(files.takeSelection("session", selection.id, "send"), "fake");
  await assert.rejects(files.preference("zip"), { code: "invalid_input" });
});

test("simultaneous preference reads share one bounded companion operation", async () => {
  const files = new DesktopFiles(process.execPath);
  const first = files.preference();
  const second = files.preference();
  assert.equal(first, second);
  await assert.rejects(first, { code: "configuration" });
  await assert.rejects(second, { code: "configuration" });
});

test("saved transfer summaries are bounded and never expose paths or credentials", () => {
  const row = {
    id: "a".repeat(24),
    name: "file.bin",
    direction: "send",
    kind: "file",
    offset: 8192,
    total: 16384,
    phase: "transferring",
    target_recorded: true,
    local_path: "private",
    peer: "private",
  };
  const [result] = checkpointResult({ jobs: [row] });
  assert.ok(result);
  assert.equal(result.offset, 8192);
  assert.equal(result.targetRecorded, true);
  assert.equal(
    checkpointResult({ jobs: [{ ...row, target_recorded: false }] })[0]
      ?.targetRecorded,
    false,
  );
  assert.equal("local_path" in result, false);
  assert.equal("peer" in result, false);
  for (const bad of ["../file", "a".repeat(25), "--endpoint", null])
    assert.throws(() => checkpointIdentifier(bad));
  for (const jobs of [
    [row, row],
    [{ ...row, total: -1 }],
    [{ ...row, phase: "auto-retry" }],
    [{ ...row, target_recorded: "true" }],
    [{ ...row, offset: 1.5 }],
    Array(129).fill(row),
  ])
    assert.throws(() => checkpointResult({ jobs }));
});

test("custom cancellation confirmation is single-use and retains its original Host target", async () => {
  const confirmation = new TransferConfirmation();
  const answers: unknown[][] = [];
  const host = {
    beginTransferCancel:
      async (session: string, transfer: string) => async (confirm: boolean) => {
        answers.push([session, `${session}-${transfer}`, confirm]);
      },
  };
  const id = await confirmation.begin(
    host,
    "clicked-session",
    "original-transfer",
  );
  await assert.rejects(
    confirmation.begin(host, "other-session", "other-transfer"),
    { code: "busy" },
  );
  await assert.rejects(confirmation.resolve("foreign-id", true), {
    code: "closed",
  });
  await assert.rejects(confirmation.resolve(id, "yes"), {
    code: "invalid_input",
  });
  await confirmation.resolve(id, false);
  await assert.rejects(confirmation.resolve(id, true), { code: "closed" });
  assert.deepEqual(answers, [
    ["clicked-session", "clicked-session-original-transfer", false],
  ]);
  const second = await confirmation.begin(
    host,
    "clicked-session",
    "next-transfer",
  );
  await confirmation.resolve(second, true);
  assert.deepEqual(answers.at(-1), [
    "clicked-session",
    "clicked-session-next-transfer",
    true,
  ]);
  const third = await confirmation.begin(
    host,
    "clicked-session",
    "last-transfer",
  );
  confirmation.dismiss();
  await assert.rejects(confirmation.resolve(third, true), { code: "closed" });
  assert.deepEqual(answers.at(-1), [
    "clicked-session",
    "clicked-session-last-transfer",
    false,
  ]);
});

test("disconnect during confirmation startup withdraws the late Host request", async () => {
  const confirmation = new TransferConfirmation();
  let ready!: (answer: (confirm: boolean) => Promise<void>) => void;
  const answers: boolean[] = [];
  const pending = confirmation.begin(
    {
      beginTransferCancel: () =>
        new Promise<(confirm: boolean) => Promise<void>>((resolve) => {
          ready = resolve;
        }),
    },
    "s",
    "transfer",
  );
  confirmation.dismiss();
  ready(async (confirm) => {
    answers.push(confirm);
  });
  await assert.rejects(pending, { code: "cancelled" });
  assert.deepEqual(answers, [false]);
});

test("transfer presentation suppresses exact cursor ranges and waits for release", () => {
  const state = new TransferEvents("s");
  const event = (
    id: number,
    type: string,
    metadata: Record<string, unknown>,
  ) => ({ id, type, session_id: "s", metadata });
  state.apply({
    next: 3,
    dropped: false,
    events: [
      event(0, "LEASE_ACQUIRED", {
        type: "file-transfer",
        output_cursor: 4,
        transfer_id: "ft",
      }),
      event(1, "FILE_TRANSFER_STARTED", {
        transfer_id: "ft",
        source_path: "a",
        requested_path: "/tmp/a",
        total: 3,
      }),
      event(2, "FILE_TRANSFER_COMPLETED", {
        transfer_id: "ft",
        total: 3,
        sent: 3,
        sha256: "a".repeat(64),
        resolved_path: "/tmp/a_1",
      }),
    ],
  });
  assert.equal(state.snapshots()[0]?.state, "cleaning");
  assert.equal(
    Buffer.from(state.filter(Buffer.from("textBINARY"), 10).data).toString(),
    "text",
  );
  state.apply({
    next: 4,
    dropped: false,
    events: [
      event(3, "LEASE_RELEASED", {
        type: "file-transfer",
        output_cursor: 10,
        transfer_id: "ft",
      }),
    ],
  });
  assert.equal(state.snapshots()[0]?.state, "completed");
  assert.equal(state.snapshots()[0]?.destination, "/tmp/a_1");
  assert.equal(
    Buffer.from(
      state.filter(Buffer.from("textBINARYprompt"), 16).data,
    ).toString(),
    "textprompt",
  );
  state.apply({ next: 8, dropped: true, events: [] });
  assert.deepEqual(state.filter(Buffer.from("uncertain"), 25), {
    data: [],
    dropped: true,
  });
  assert.throws(() => state.apply({ next: 7, dropped: false, events: [] }));
});

test("directory and local selection boundaries reject unsafe or stale targets", async () => {
  assert.equal(remotePath("-name"), "./-name");
  for (const name of [
    "/tmp/..",
    "/tmp/CON",
    "/tmp/a:b",
    "/tmp/a\\b",
    "/tmp/end.",
  ])
    assert.throws(() => downloadName(name, "win32"));
  assert.throws(() => remotePath("x\nrm -rf"));
  assert.throws(() =>
    directoryResult({
      path: "/tmp",
      entries: [{ name: "../x", kind: "file" }],
      truncated: false,
    }),
  );
  assert.throws(() =>
    directoryResult({
      path: "/tmp",
      entries: [
        { name: "a", kind: "file" },
        { name: "a", kind: "file" },
      ],
      truncated: false,
    }),
  );
  assert.deepEqual(
    directoryResult({
      path: "/tmp",
      entries: [{ name: "a ' file", kind: "file" }],
      truncated: false,
    }).entries[0]?.name,
    "a ' file",
  );
  const files = new DesktopFiles("must-never-execute");
  const host = new HostClient("http://127.0.0.1:1/mcp", "fake");
  const selection = files.remember("fake-file", "original", "send");
  await assert.rejects(
    files.transfer(host, {
      sessionId: "original",
      direction: "send",
      selectionId: selection.id,
      remotePath: "/tmp/a",
      wire: "shell-command",
    }),
    { code: "invalid_input" },
  );
  await assert.rejects(
    files.transfer(host, {
      sessionId: "replacement",
      direction: "send",
      selectionId: selection.id,
      remotePath: "/tmp/a",
    }),
    { code: "invalid_input" },
  );
  await assert.rejects(
    files.transfer(host, {
      sessionId: "original",
      direction: "receive",
      selectionId: selection.id,
      remotePath: "/tmp/a",
    }),
    { code: "invalid_input" },
  );
  await assert.rejects(
    files.transfer(host, {
      sessionId: "original",
      direction: "send",
      selectionId: selection.id,
      remotePath: "/tmp/a",
      command: "bad",
    }),
    { code: "invalid_input" },
  );
  files.clearSelections();
  await assert.rejects(
    files.transfer(host, {
      sessionId: "original",
      direction: "send",
      selectionId: selection.id,
      remotePath: "/tmp/a",
    }),
    { code: "invalid_input" },
  );
});

test("bounded hidden history never replays evicted protocol bytes", () => {
  const state = new TransferEvents("s");
  for (let i = 0; i < 1025; i++) {
    state.apply({
      next: i * 2 + 2,
      dropped: false,
      events: [
        {
          id: i * 2,
          type: "LEASE_ACQUIRED",
          session_id: "s",
          metadata: { type: "file-transfer", output_cursor: i * 4 + 1 },
        },
        {
          id: i * 2 + 1,
          type: "LEASE_RELEASED",
          session_id: "s",
          metadata: { type: "file-transfer", output_cursor: i * 4 + 3 },
        },
      ],
    });
  }
  assert.deepEqual(state.filter(Buffer.from("old!"), 4), {
    data: [],
    dropped: true,
  });
  assert.equal(
    Buffer.from(state.filter(Buffer.from("aXXb"), 4100).data).toString(),
    "ab",
  );
});

test("file operation reserves before awaits and releases after validation failure", async () => {
  const files = new DesktopFiles("must-never-execute");
  const host = new HostClient("http://127.0.0.1:1/mcp", "fake");
  let release!: () => void;
  host.validateSerial = () =>
    new Promise<void>((_resolve, reject) => {
      release = () => reject(new Error("closed before spawn"));
    });
  const first = files.browse(host, "s", ".");
  assert.equal(files.busy, true);
  await assert.rejects(files.browse(host, "s", "."), { code: "busy" });
  release();
  await assert.rejects(first, /closed before spawn/);
  assert.equal(files.busy, false);
});

test("another client's transfer reaches GUI events without exposing payload in xterm", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    const id = (await client.list())[0]!.session_id;
    const attachment = await client.attach(id);
    await client.read(attachment.id);
    await fixture.command("transfer-start");
    assert.equal(
      Buffer.from((await client.read(attachment.id)).data).toString(),
      "",
    );
    const jobs = await client.transfers(id);
    assert.equal(jobs[0]?.transferred, 512);
    const cancellation = await client.beginTransferCancel(id, jobs[0]!.id);
    await cancellation(false);
    assert.equal((await client.transfers(id))[0]?.released, false);
    await assert.rejects(client.write(attachment.id, "do-not-replay"), {
      code: "busy",
    });
    await fixture.command("transfer-finish");
    assert.equal(
      Buffer.from((await client.read(attachment.id)).data).toString(),
      "transfer-finished\r\n",
    );
    assert.equal((await client.transfers(id))[0]?.state, "completed");
    await assert.rejects(client.beginTransferCancel(id, jobs[0]!.id), {
      code: "closed",
    });
    await fixture.command("transfer-start");
    const replacement = (await client.transfers(id)).at(-1)!;
    const request = await client.beginTransferCancel(id, replacement.id);
    const resolved = request(true);
    await fixture.command("transfer-cancel");
    await resolved;
    assert.equal((await client.transfers(id)).at(-1)?.state, "cancelled");
    assert.equal((await client.transfers(id)).at(-1)?.released, true);
  } finally {
    await client.disconnect();
    await fixture.stop();
  }
});

test("a transfer confirmation cannot cross a HostClient reconnect", async () => {
  const fixture = await startFixture();
  const client = new HostClient(fixture.endpoint, fixture.token);
  try {
    await client.connect();
    const session = (await client.list())[0]!;
    await fixture.command("transfer-start");
    const transfer = (await client.transfers(session.session_id))[0]!;
    const confirm = await client.beginTransferCancel(
      session.session_id,
      transfer.id,
    );
    await client.disconnect();
    await client.connect();
    await assert.rejects(confirm(true), { name: "AbortError" });
    const current = await client.transfers(session.session_id);
    assert.equal(
      current.find((job) => job.id === transfer.id)?.released,
      false,
    );
  } finally {
    await client.disconnect();
    await fixture.stop();
  }
});
