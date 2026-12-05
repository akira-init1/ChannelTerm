import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, writeFile, readFile, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import {
  DesktopSSHFiles,
  applySSHProgress,
  sshTransferRequest,
} from "../src/main/ssh-files";
import { HostClient } from "../src/main/host/client";
import type {
  SSHTransferRequest,
  TransferStatus,
} from "../src/shared/transfers";
import { startFixture } from "./fixture";
import { spawn } from "node:child_process";

test("SCP companion requires completion plus exit success and keeps credentials private", async () => {
  const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-child-test-"));
  const local = join(root, "file.bin");
  await writeFile(local, "payload");
  const progress = JSON.stringify({
    type: "progress",
    name: "file.bin",
    transferred: 7,
    total: 7,
  });
  const receipt = {
    type: "completed",
    files: 1,
    bytes: 7,
    verified_files: 1,
    outcome: "confirmed",
    error_code: "",
  };
  const completed = JSON.stringify(receipt);
  try {
    for (const [records, code, success] of [
      [progress + "\n" + completed + "\n", 0, true],
      [progress + "\n", 0, false],
      [JSON.stringify({ ...receipt, outcome: undefined }) + "\n", 0, false],
      [JSON.stringify({ ...receipt, error_code: undefined }) + "\n", 0, false],
      [completed + "\n", 7, false],
      ["not json\n", 0, false],
      ["x".repeat(70000), 0, false],
    ] as const) {
      let launched = false;
      const files = new DesktopSSHFiles("fixed-file-companion", (exe, args) => {
        launched = true;
        assert.equal(exe, "fixed-file-companion");
        assert.equal(args[0], "scp");
        assert.ok(
          args.includes("--json") && args.includes("--credentials-stdin"),
        );
        assert.ok(
          !args.includes("--resume") &&
            !args.join(" ").includes("fixture-secret"),
        );
        const script = `let input = "";
          process.stdin.setEncoding("utf8");
          process.stdin.on("data", chunk => input += chunk);
          process.stdin.on("end", () => {
            if (JSON.parse(input).password !== "fixture-secret") process.exit(9);
            process.stderr.write("fixture-secret must never reach renderer");
            process.stdout.write(JSON.stringify({type:"started"}) + "\\n" + ${JSON.stringify(records)}, () => process.exit(${code}));
          });`;
        return spawn(process.execPath, ["-e", script], {
          shell: false,
          windowsHide: true,
          stdio: ["pipe", "pipe", "pipe"],
        });
      });
      const r = request();
      r.protocol = "scp";
      r.resume = false;
      r.connection.password = "fixture-secret";
      const host = {
        validateFileSession: async () => ({
          session_id: r.sessionId,
          session_ref: "SSH-1",
          label: "fixture",
          transport: "ssh",
          endpoint: "fixture-user@127.0.0.1:22",
          state: "open",
        }),
      };
      const operation = files.transfer(host, r, () => local);
      if (success) await operation;
      else
        await assert.rejects(
          operation,
          (error: Error) => !error.message.includes("fixture-secret"),
        );
      assert.ok(launched);
      assert.equal(files.busy, false);
      assert.equal(files.snapshots()[0]?.released, true);
      assert.equal(
        files.snapshots()[0]?.state,
        success ? "completed" : "failed",
      );
      assert.ok(!JSON.stringify(files.snapshots()).includes("fixture-secret"));
      assert.equal(files.snapshots()[0]?.scope, "local");
      assert.equal(files.snapshots()[0]?.initiator, undefined);
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

function request(): SSHTransferRequest {
  return {
    sessionId: "fixture-session",
    direction: "send",
    selectionId: "fixture-selection",
    remotePath: "/payload.bin",
    protocol: "sftp",
    resume: true,
    recursive: false,
    connection: {
      kind: "ssh",
      host: "127.0.0.1",
      user: "fixture-user",
      port: 22,
      label: "",
      knownHostsFile: "",
      identityFiles: [],
    },
  };
}

test("desktop disconnect cancels its SSH child and clears display history", async () => {
  const root = await mkdtemp(
    join(tmpdir(), "channelterm-ssh-disconnect-test-"),
  );
  const local = join(root, "file");
  await writeFile(local, "payload");
  const files = new DesktopSSHFiles("fixed-file-companion", () =>
    spawn(
      process.execPath,
      [
        "-e",
        `
    process.stdin.resume();
    process.stdin.on("end", () => process.stdout.write(JSON.stringify({type:"started"}) + "\\n" + JSON.stringify({type:"progress", name:"file", transferred:1, total:7}) + "\\n"));
    setInterval(() => {}, 1000);
  `,
      ],
      { shell: false, windowsHide: true, stdio: ["pipe", "pipe", "pipe"] },
    ),
  );
  try {
    const r = request();
    const host = {
      validateFileSession: async () => ({
        session_id: r.sessionId,
        session_ref: "SSH-1",
        label: "fixture",
        transport: "ssh",
        endpoint: "fixture-user@127.0.0.1:22",
        state: "open",
      }),
    };
    const operation = files.transfer(host, r, () => local);
    const deadline = Date.now() + 5000;
    while (files.snapshots()[0]?.transferred !== 1 && Date.now() < deadline)
      await delay(5);
    assert.equal(files.snapshots()[0]?.transferred, 1);
    files.disconnect();
    files.disconnect();
    await operation;
    assert.equal(files.busy, false);
    assert.deepEqual(files.snapshots(), []);
  } finally {
    files.disconnect();
    await rm(root, { recursive: true, force: true });
  }
});

test("SSH file intent rejects extra capabilities, SCP resume, directories and malformed credentials", () => {
  assert.deepEqual(sshTransferRequest(request()), request());
  for (const patch of [
    { command: "bad" },
    { protocol: "ftp" },
    { protocol: "scp" },
    { recursive: true },
    { overwrite: true },
    { safeReplace: true },
    { operationTimeoutSeconds: -1 },
    { operationTimeoutSeconds: 1.5 },
    { operationTimeoutSeconds: 86401 },
    { operationTimeoutSeconds: "1" },
    { overwrite: "yes" },
    { remotePath: "bad\npath" },
    { connection: { ...request().connection, host: "host/other" } },
  ])
    assert.throws(() => sshTransferRequest({ ...request(), ...patch }));
});

test("machine progress never marks payload completion as successful and rejects invalid counters", () => {
  const job: TransferStatus = {
    id: "job",
    sessionId: "session",
    protocol: "scp",
    direction: "send",
    source: "file",
    destination: "target",
    state: "transferring",
    transferred: 0,
    total: 10,
    speed: 0,
    released: false,
  };
  assert.equal(
    applySSHProgress(job, {
      type: "progress",
      name: "file",
      transferred: 10,
      total: 10,
    }),
    false,
  );
  assert.equal(job.state, "transferring");
  assert.equal(job.released, false);
  assert.equal(
    applySSHProgress(job, {
      type: "completed",
      files: 1,
      bytes: 10,
      verified_files: 1,
      outcome: "confirmed",
      error_code: "",
    }),
    true,
  );
  assert.notEqual(job.state, "completed"); // The process exit still has to succeed.
  for (const transferred of [-1, 11, Number.MAX_SAFE_INTEGER + 1, "10"])
    assert.throws(() =>
      applySSHProgress(job, {
        type: "progress",
        name: "file",
        transferred,
        total: 10,
      }),
    );
});

test(
  "Main uses real SFTP CLI progress, cancellation and resume without closing the SSH terminal",
  { timeout: 60000 },
  async () => {
    const fixture = await startFixture();
    const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-files-test-"));
    const host = new HostClient(fixture.endpoint, fixture.token);
    let diagnostics = "";
    let stopCompanion: (() => boolean) | undefined;
    const files = new DesktopSSHFiles(
      resolve(
        "test-results",
        process.platform === "win32" ? "files.exe" : "files",
      ),
      (exe, args) => {
        const child = spawn(exe, args, {
          shell: false,
          windowsHide: true,
          stdio: ["pipe", "pipe", "pipe"],
        });
        stopCompanion = () => child.kill("SIGKILL");
        child.stderr.on("data", (data: Buffer) => {
          diagnostics += data.toString();
        });
        return child;
      },
    );
    try {
      await host.connect();
      const r = request();
      r.connection.port = fixture.sshPort;
      r.connection.knownHostsFile = fixture.knownHosts;
      r.connection.identityFiles = [
        join(dirname(fixture.knownHosts), "identity"),
      ];
      r.connection.password = "fixture-password";
      const opened = await host.openConnection(r.connection);
      r.sessionId = opened.sessionId;
      const attachment = await host.attach(r.sessionId);
      const payload = Buffer.alloc(4 * 1024 * 1024);
      for (let i = 0; i < payload.length; i++) payload[i] = i % 251;
      const local = join(root, "payload.bin");
      await writeFile(local, payload);
      const transfer = files.transfer(host, r, () => local);
      let failure: unknown;
      void transfer.catch((error: unknown) => {
        failure = error;
      });
      let active: TransferStatus | undefined;
      const deadline = Date.now() + 15000;
      while (Date.now() < deadline) {
        if (failure) assert.fail(`fixture transfer: ${diagnostics}`);
        active = files
          .snapshots()
          .find(
            (j) => !j.released && j.transferred > 0 && j.transferred < j.total,
          );
        if (active) break;
        await delay(5);
      }
      assert.ok(active, "missing intermediate SFTP progress");
      assert.equal(active.scope, "local");
      assert.ok(active.initiator?.instanceId);
      assert.ok(active.initiator?.operationId);
      assert.equal(active.initiator?.entry, "desktop");
      assert.equal(active.originalSource, undefined);
      await assert.rejects(
        files.transfer(host, r, () => local),
        /already running/,
      );
      files.cancel(active.id);
      await transfer;
      assert.equal(files.snapshots().at(-1)?.state, "cancelled");
      assert.equal(files.busy, false);
      const continuation = files.transfer(host, r, () => local);
      void continuation.catch((error: unknown) => {
        failure = error;
      });
      let resumed = false;
      while (files.busy) {
        const current = files.snapshots().at(-1);
        if (
          current?.id !== active.id &&
          current?.transferred &&
          current.transferred < current.total
        )
          resumed = true;
        await delay(5);
      }
      if (failure) assert.fail(`fixture resume: ${diagnostics}`);
      await continuation;
      assert.equal(resumed, true);
      assert.equal(files.snapshots().at(-1)?.state, "completed");
      const output = join(root, "download");
      const { mkdir } = await import("node:fs/promises");
      await mkdir(output);
      await files.transfer(
        host,
        { ...r, direction: "receive", resume: false },
        () => output,
      );
      assert.deepEqual(await readFile(join(output, "payload.bin")), payload);
      assert.equal(files.snapshots().at(-1)?.state, "completed");
      assert.deepEqual(files.snapshots().at(-1)?.sshResult, {
        reported: true,
        files: 1,
        bytes: payload.length,
        verifiedFiles: 1,
        outcome: "confirmed",
        reason: "",
      });
      const simple = { ...r, resume: false };
      await assert.rejects(files.transfer(host, simple, () => local));
      assert.equal(
        files.snapshots().at(-1)?.sshResult?.reason,
        "already_exists",
      );
      const replacement = Buffer.from("verified replacement");
      await writeFile(local, replacement);
      await files.transfer(
        host,
        { ...simple, overwrite: true, safeReplace: true },
        () => local,
        async (intent) => {
          assert.equal(intent.source, local);
          assert.equal(intent.destination, "/payload.bin");
          assert.equal(intent.safeReplace, true);
          return true;
        },
      );
      await files.transfer(
        host,
        { ...simple, direction: "receive", overwrite: true, safeReplace: true },
        () => output,
        async () => true,
      );
      assert.deepEqual(
        await readFile(join(output, "payload.bin")),
        replacement,
      );
      assert.equal(
        files.snapshots().at(-1)?.sshResult?.bytes,
        replacement.length,
      );
      await writeFile(local, payload);
      await assert.rejects(
        files.transfer(
          host,
          { ...simple, remotePath: "/timeout.bin", operationTimeoutSeconds: 1 },
          () => local,
        ),
      );
      assert.equal(files.snapshots().at(-1)?.sshResult?.reason, "timeout");
      assert.equal(files.snapshots().at(-1)?.sshResult?.outcome, "unknown");
      // Kill only the spawned local file client after confirmed transport
      // progress. Its lost receipt cannot confirm the final device contents.
      const lost = files
        .transfer(
          host,
          { ...simple, remotePath: "/companion-loss.bin" },
          () => local,
        )
        .then(
          () => false,
          () => true,
        );
      let partial: TransferStatus | undefined;
      const lossDeadline = Date.now() + 15000;
      while (Date.now() < lossDeadline) {
        partial = files
          .snapshots()
          .find(
            (job) =>
              !job.released &&
              job.transferred > 0 &&
              job.transferred < job.total,
          );
        if (partial) break;
        await delay(5);
      }
      assert.ok(partial, "no acknowledged progress before client loss");
      const pendingFiles = async () =>
        (await readdir(fixture.taskRecords)).filter((name) =>
          name.endsWith(".pending"),
        );
      assert.equal((await pendingFiles()).length, 1);
      assert.ok(stopCompanion?.());
      assert.equal(await lost, true);
      const interrupted = files
        .snapshots()
        .find((job) => job.id === partial.id);
      assert.equal(interrupted?.state, "failed");
      assert.equal(interrupted.sshResult?.outcome, "unknown");
      assert.equal(interrupted.sshResult?.reported, false);
      assert.ok(interrupted.transferred >= partial.transferred);
      const cleanupDeadline = Date.now() + 10000;
      while ((await pendingFiles()).length && Date.now() < cleanupDeadline)
        await delay(20);
      assert.deepEqual(
        await pendingFiles(),
        [],
        "surviving Host did not finish file cleanup",
      );

      await host.write(attachment.id, "terminal still alive\n");
      assert.equal(
        (await host.list()).find((s) => s.session_id === r.sessionId)?.state,
        "open",
      );
      const retained = JSON.stringify(files.snapshots());
      assert.ok(
        !retained.includes("fixture-password") &&
          !retained.includes(fixture.knownHosts),
      );
      await assert.rejects(
        files.transfer(
          host,
          { ...r, connection: { ...r.connection, port: fixture.sshPort + 1 } },
          () => {
            throw new Error("selection consumed too early");
          },
        ),
        /differs from the selected Session/,
      );
    } finally {
      const active = files.snapshots().find((j) => !j.released);
      if (active) files.cancel(active.id);
      await host.disconnect();
      await fixture.stop();
      await rm(root, { recursive: true, force: true });
    }
  },
);

const fakeSession = {
  session_id: "fixture-session",
  session_ref: "SSH-1",
  label: "fixture",
  transport: "ssh",
  endpoint: "fixture-user@127.0.0.1:22",
  state: "open",
};

test("overwrite requires fresh exact-target approval and consumes no additional capability", async () => {
  const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-approval-"));
  const local = join(root, "source");
  await writeFile(local, "payload");
  let launches = 0;
  const files = new DesktopSSHFiles("unused", () => {
    launches++;
    throw new Error("must not launch");
  });
  const r = { ...request(), resume: false, overwrite: true, safeReplace: true };
  try {
    const host = { validateFileSession: async () => ({ ...fakeSession }) };
    await assert.rejects(
      files.transfer(host, r, () => local),
      /not confirmed/,
    );
    assert.equal(files.snapshots().at(-1)?.sshResult?.outcome, "not_started");
    let changed = false;
    await assert.rejects(
      files.transfer(
        {
          validateFileSession: async () => ({
            ...fakeSession,
            endpoint: changed ? "other" : fakeSession.endpoint,
          }),
        },
        r,
        () => local,
        async (intent) => {
          assert.equal(intent.source, local);
          assert.equal(intent.destination, "/payload.bin");
          changed = true;
          return true;
        },
      ),
      /changed/,
    );
    assert.equal(launches, 0);
    assert.equal(files.busy, false);
    for (const patch of [
      { protocol: "scp" },
      { overwrite: false },
      { resume: true },
    ])
      assert.throws(() => sshTransferRequest({ ...r, ...patch }));
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("SSH terminal receipts reject reordered records and retain partial failure counts", async () => {
  const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-receipt-"));
  const local = join(root, "source");
  await writeFile(local, "payload");
  const started = { type: "started" };
  const failed = {
    type: "failed",
    files: 2,
    bytes: 123,
    verified_files: 2,
    error_code: "verification_failed",
    outcome: "unknown",
  };
  try {
    for (const records of [
      [started, failed],
      [failed],
      [started, started, failed],
      [started, failed, failed],
      [started, { ...failed, verified_files: 3 }],
      [started, { ...failed, error_code: "private diagnostic" }],
      [started, { ...failed, error_code: "cancelled" }],
      [started, { ...failed, type: "cancelled" }],
    ]) {
      const files = new DesktopSSHFiles("fixed", () =>
        spawn(
          process.execPath,
          [
            "-e",
            `process.stdin.resume(); process.stdin.on("end", () => process.stdout.write(${JSON.stringify(records.map((r) => JSON.stringify(r)).join("\n") + "\n")}, () => process.exit(1)));`,
          ],
          { windowsHide: true, stdio: ["pipe", "pipe", "pipe"] },
        ),
      );
      await assert.rejects(
        files.transfer(
          { validateFileSession: async () => ({ ...fakeSession }) },
          { ...request(), resume: false },
          () => local,
        ),
      );
      const job = files.snapshots().at(-1)!;
      assert.equal(job.state, "failed");
      assert.equal(job.sshResult?.outcome, "unknown");
      assert.equal(files.busy, false);
      if (records.length === 2 && records[1] === failed) {
        assert.equal(job.sshResult?.reason, "verification_failed");
        assert.equal(job.sshResult?.files, 2);
        assert.equal(job.sshResult?.bytes, 123);
        job.sshResult!.files = 999;
        assert.equal(files.snapshots().at(-1)?.sshResult?.files, 2);
      } else assert.equal(job.sshResult?.reason, "operation_failed");
      assert.ok(!JSON.stringify(job).includes("private diagnostic"));
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test(
  "operation deadline stops only a stalled dedicated child after cleanup grace",
  { timeout: 15000 },
  async () => {
    const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-timeout-"));
    const local = join(root, "source");
    await writeFile(local, "payload");
    const files = new DesktopSSHFiles("fixed", (_exe, args) => {
      assert.equal(args[args.indexOf("--operation-timeout") + 1], "1s");
      assert.ok(!args.includes("--overwrite"));
      return spawn(
        process.execPath,
        ["-e", "process.stdin.resume(); setInterval(() => {}, 1000);"],
        { windowsHide: true, stdio: ["pipe", "pipe", "pipe"] },
      );
    });
    try {
      await assert.rejects(
        files.transfer(
          { validateFileSession: async () => ({ ...fakeSession }) },
          { ...request(), operationTimeoutSeconds: 1 },
          () => local,
        ),
      );
      assert.equal(files.snapshots().at(-1)?.sshResult?.reason, "timeout");
      assert.equal(files.snapshots().at(-1)?.sshResult?.reported, false);
      assert.equal(files.busy, false);
    } finally {
      files.disconnect();
      await rm(root, { recursive: true, force: true });
    }
  },
);

test("cancelled receipts stay distinct from failed launch and never confirm delivery", async () => {
  const root = await mkdtemp(join(tmpdir(), "channelterm-ssh-cancel-receipt-"));
  const local = join(root, "source");
  await writeFile(local, "payload");
  try {
    for (const launchable of [true, false]) {
      const files = new DesktopSSHFiles(
        join(root, "missing-executable"),
        launchable
          ? () =>
              spawn(
                process.execPath,
                [
                  "-e",
                  `process.stdin.resume(); process.stdin.on("end", () => process.stdout.write(JSON.stringify({type:"started"}) + "\\n" + JSON.stringify({type:"cancelled", files:1, bytes:7, verified_files:1, outcome:"unknown", error_code:"cancelled"}) + "\\n", () => process.exit(1)));`,
                ],
                { windowsHide: true, stdio: ["pipe", "pipe", "pipe"] },
              )
          : undefined,
      );
      const operation = files.transfer(
        { validateFileSession: async () => ({ ...fakeSession }) },
        request(),
        () => local,
      );
      if (launchable) await operation;
      else await assert.rejects(operation, /could not start/);
      const job = files.snapshots().at(-1)!;
      assert.equal(job.state, launchable ? "cancelled" : "failed");
      assert.equal(
        job.sshResult?.outcome,
        launchable ? "unknown" : "not_started",
      );
      assert.equal(job.sshResult?.reported, launchable);
      assert.equal(job.released, true);
      assert.equal(files.busy, false);
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
