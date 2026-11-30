import { randomUUID } from "node:crypto";
import { spawn, execFile } from "node:child_process";
import { basename, join, isAbsolute } from "node:path";
import { lstat } from "node:fs/promises";
import type {
  LocalSelection,
  RemoteDirectory,
  DirectoryPreference,
} from "../shared/transfers";
import type { HostClient } from "./host/client";
import { loadToken } from "./host/config";
import { HostError } from "./host/errors";
import { identifier, object, text, incompatible } from "./host/validation";
import type { TransferCheckpoint } from "../shared/transfers";
import { operationSource } from "./host/provenance";

export function checkpointIdentifier(value: unknown): string {
  if (typeof value !== "string" || !/^[a-f0-9]{24}$/.test(value))
    throw new HostError("invalid_input", "Invalid transfer checkpoint.");
  return value;
}

/** Validate bounded companion output before exposing a saved job to Renderer. */
export function checkpointResult(value: unknown): TransferCheckpoint[] {
  const result = object(value);
  if (!Array.isArray(result.jobs) || result.jobs.length > 128)
    throw incompatible();
  const seen = new Set<string>();
  return result.jobs.map((raw): TransferCheckpoint => {
    const row = object(raw);
    const id = checkpointIdentifier(row.id);
    if (seen.has(id)) throw incompatible();
    seen.add(id);
    const name = text(row.name);
    if (
      !name ||
      name.length > 4096 ||
      (row.direction !== "send" && row.direction !== "receive") ||
      (row.kind !== "file" && row.kind !== "directory") ||
      (row.phase !== "preparing" &&
        row.phase !== "transferring" &&
        row.phase !== "publishing") ||
      typeof row.target_recorded !== "boolean" ||
      typeof row.offset !== "number" ||
      typeof row.total !== "number" ||
      !Number.isSafeInteger(row.offset) ||
      !Number.isSafeInteger(row.total) ||
      row.offset < 0 ||
      row.total < row.offset
    )
      throw incompatible();
    return {
      id,
      name,
      direction: row.direction,
      kind: row.kind,
      offset: row.offset,
      total: row.total,
      phase: row.phase,
      targetRecorded: row.target_recorded,
      originalSource: operationSource(row.origin),
    };
  });
}

/** One Main-owned confirmation, bound to the original Host request and Session. */
export class TransferConfirmation {
  private pending?: {
    id: string;
    host: Pick<HostClient, "beginTransferCancel" | "resolveTransferCancel">;
    sessionId: string;
    requestId?: string;
  };

  async begin(
    host: Pick<HostClient, "beginTransferCancel" | "resolveTransferCancel">,
    sessionId: string,
    transferId: string,
  ): Promise<string> {
    identifier(sessionId);
    identifier(transferId);
    if (this.pending)
      throw new HostError("busy", "A transfer confirmation is already open.");
    const pending: NonNullable<TransferConfirmation["pending"]> = {
      id: randomUUID(),
      host,
      sessionId,
    };
    this.pending = pending;
    try {
      pending.requestId = await host.beginTransferCancel(sessionId, transferId);
      if (this.pending !== pending) {
        await host.resolveTransferCancel(sessionId, pending.requestId, false);
        throw new HostError("cancelled", "Confirmation was dismissed.");
      }
      return pending.id;
    } catch (error) {
      if (this.pending === pending) this.pending = undefined;
      throw error;
    }
  }

  async resolve(id: unknown, confirm: unknown): Promise<void> {
    identifier(id);
    if (typeof confirm !== "boolean")
      throw new HostError("invalid_input", "Invalid confirmation answer.");
    const pending = this.pending;
    if (!pending || pending.id !== id || !pending.requestId)
      throw new HostError("closed", "Confirmation is no longer active.");
    // Consume before awaiting so duplicate clicks cannot send a second answer.
    this.pending = undefined;
    await pending.host.resolveTransferCancel(
      pending.sessionId,
      pending.requestId,
      confirm,
    );
  }

  dismiss(): void {
    const pending = this.pending;
    this.pending = undefined;
    if (pending?.requestId) {
      // Reload/close is a negative answer; Host expiry handles an unreachable owner.
      void pending.host
        .resolveTransferCancel(pending.sessionId, pending.requestId, false)
        .catch(() => {});
    }
  }
}

export function remotePath(value: unknown): string {
  if (
    typeof value !== "string" ||
    value.length === 0 ||
    Buffer.byteLength(value) > 4096 ||
    /[\x00-\x1f\x7f]/.test(value)
  )
    throw new HostError("invalid_input", "Invalid remote path.");
  return value.startsWith("-") ? "./" + value : value;
}

/** The remote basename must stay a single local child, including Windows device aliases. */
export function downloadName(
  path: string,
  platform = process.platform,
): string {
  const name = path.split("/").filter(Boolean).pop() || "download";
  if (
    name === "." ||
    name === ".." ||
    /[\\\x00-\x1f]/.test(name) ||
    (platform === "win32" &&
      (/[<>:"|?*]/.test(name) ||
        /[. ]$/.test(name) ||
        /^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?:\.|$)/i.test(name)))
  )
    throw new HostError(
      "invalid_input",
      "Remote name cannot be saved safely on this platform.",
    );
  return name;
}

export function directoryResult(value: unknown): RemoteDirectory {
  const result = object(value);
  const path = remotePath(result.path);
  if (
    !path.startsWith("/") ||
    !Array.isArray(result.entries) ||
    result.entries.length > 256 ||
    typeof result.truncated !== "boolean"
  )
    throw incompatible();
  const names = new Set<string>();
  const entries = result.entries.map(
    (raw): RemoteDirectory["entries"][number] => {
      const item = object(raw);
      const name = text(item.name);
      if (
        !name ||
        name.length > 4096 ||
        /[\/\x00-\x1f\x7f]/.test(name) ||
        name === "." ||
        name === ".." ||
        names.has(name)
      )
        throw incompatible();
      names.add(name);
      if (
        item.kind !== "file" &&
        item.kind !== "directory" &&
        item.kind !== "other"
      )
        throw incompatible();
      return { name, kind: item.kind };
    },
  );
  return { path, entries, truncated: result.truncated };
}

/** Main-owned paths and fixed companion invocation; no shell or Renderer-supplied command. */
export class DesktopFiles {
  private selecting = false;
  private selectionGeneration = 0;
  private preferencePending = false;
  private preferenceRead?: Promise<DirectoryPreference>;
  private selections = new Map<
    string,
    {
      path: string;
      sessionId: string;
      direction: string;
      expires: number;
      kind?: "file" | "directory";
    }
  >();
  private active?: {
    transferId?: string;
  };
  constructor(private executable: string) {}
  get busy(): boolean {
    return !!this.active;
  }

  /** A native selection authorizes only the current Host connection. */
  clearSelections(): void {
    this.selectionGeneration++;
    this.selections.clear();
  }

  remember(
    path: string,
    sessionId: string,
    direction: "send" | "receive",
    kind?: "file" | "directory",
  ): LocalSelection {
    if (this.selections.size >= 16)
      this.selections.delete(this.selections.keys().next().value!);
    const id = randomUUID();
    this.selections.set(id, {
      path,
      sessionId,
      direction,
      expires: Date.now() + 10 * 60_000,
      kind,
    });
    return { id, name: basename(path), ...(kind ? { kind } : {}) };
  }

  /** Validate the whole bounded drop before granting single-use selections. */
  async selectDropped(
    host: { validateFileSession(id: string): Promise<unknown> },
    sessionId: string,
    value: unknown,
  ): Promise<LocalSelection[]> {
    identifier(sessionId);
    if (this.busy || this.selecting)
      throw new HostError("busy", "Finish the current file operation first.");
    if (
      !Array.isArray(value) ||
      value.length < 1 ||
      value.length > 16 ||
      value.some(
        (p) =>
          typeof p !== "string" ||
          !p ||
          p.length > 4096 ||
          p.includes("\0") ||
          !isAbsolute(p),
      ) ||
      new Set(value).size !== value.length
    )
      throw new HostError(
        "invalid_input",
        "Drop up to 16 distinct local files or folders.",
      );
    const paths = value.map((path) => text(path));
    this.selecting = true;
    const generation = this.selectionGeneration;
    try {
      await host.validateFileSession(sessionId);
      const kinds: ("file" | "directory")[] = [];
      for (const path of paths) {
        const info = await lstat(path).catch(() => {
          throw new HostError(
            "invalid_input",
            "A dropped item is no longer readable.",
          );
        });
        if (!info.isFile() && !info.isDirectory())
          throw new HostError(
            "invalid_input",
            "Drop regular files or folders, not links or special files.",
          );
        kinds.push(info.isDirectory() ? "directory" : "file");
      }
      await host.validateFileSession(sessionId);
      if (generation !== this.selectionGeneration)
        throw new HostError("cancelled", "Host changed during file selection.");
      return paths.map((path, i) =>
        this.remember(path, sessionId, "send", kinds[i]),
      );
    } finally {
      this.selecting = false;
    }
  }

  /** The fixed companion owns config locking, platform paths and validation. */
  preference(mode?: unknown): Promise<DirectoryPreference> {
    if (mode !== undefined) return this.runPreference(mode);
    // StrictMode effect replay and simultaneous local views share one bounded read.
    if (this.preferenceRead) return this.preferenceRead;
    const pending = this.runPreference().finally(() => {
      if (this.preferenceRead === pending) this.preferenceRead = undefined;
    });
    this.preferenceRead = pending;
    return pending;
  }

  private async runPreference(mode?: unknown): Promise<DirectoryPreference> {
    if (
      mode !== undefined &&
      mode !== "ask" &&
      mode !== "tar" &&
      mode !== "files"
    )
      throw new HostError("invalid_input", "Invalid directory preference.");
    if (this.preferencePending)
      throw new HostError("busy", "A preference operation is already running.");
    this.preferencePending = true;
    try {
      const args = [
        "file",
        "preferences",
        "--json",
        ...(mode === undefined ? [] : ["--directory-mode", mode]),
      ];
      const output = await new Promise<string>((resolve, reject) => {
        execFile(
          this.executable,
          args,
          {
            windowsHide: true,
            shell: false,
            timeout: 10000,
            maxBuffer: 8192,
            encoding: "utf8",
          },
          (error, stdout) => {
            if (error)
              reject(
                new HostError(
                  "configuration",
                  "Could not read or save local transfer preferences. Check config.toml and the bundled CLI.",
                ),
              );
            else resolve(stdout);
          },
        );
      });
      let value: unknown;
      try {
        value = JSON.parse(output);
      } catch {
        throw incompatible();
      }
      const result = object(value);
      if (
        Object.keys(result).length !== 1 ||
        (result.directory_mode !== "ask" &&
          result.directory_mode !== "tar" &&
          result.directory_mode !== "files")
      )
        throw incompatible();
      return result.directory_mode;
    } finally {
      this.preferencePending = false;
    }
  }

  /** Consume a native selection once; no renderer-supplied local path is accepted. */
  takeSelection(
    sessionId: string,
    selectionId: string,
    direction: "send" | "receive",
  ): string {
    const selected = this.selections.get(selectionId);
    if (
      !selected ||
      selected.expires < Date.now() ||
      selected.sessionId !== sessionId ||
      selected.direction !== direction
    )
      throw new HostError("invalid_input", "Select the local path again.");
    this.selections.delete(selectionId);
    return selected.path;
  }

  async browse(
    host: HostClient,
    sessionId: string,
    path: unknown,
  ): Promise<RemoteDirectory> {
    identifier(sessionId);
    const wanted = remotePath(path);
    const result = await this.run(
      host,
      sessionId,
      ["file", "browse", wanted],
      true,
    );
    return directoryResult(result);
  }

  async transfer(host: HostClient, value: unknown): Promise<void> {
    const request = object(value);
    if (
      Object.keys(request).some(
        (key) =>
          ![
            "sessionId",
            "direction",
            "selectionId",
            "remotePath",
            "wire",
            "resumable",
            "directoryMode",
          ].includes(key),
      )
    )
      throw new HostError("invalid_input", "Invalid transfer request.");
    identifier(request.sessionId);
    identifier(request.selectionId);
    const wire = request.wire ?? "base64";
    const directoryMode = request.directoryMode ?? "tar";
    if (directoryMode !== "tar" && directoryMode !== "files")
      throw new HostError("invalid_input", "Invalid directory mode.");
    if (directoryMode === "files" && request.resumable)
      throw new HostError(
        "invalid_input",
        "Per-file directory transfers cannot retain a resume checkpoint.",
      );
    if (
      request.resumable !== undefined &&
      typeof request.resumable !== "boolean"
    )
      throw new HostError("invalid_input", "Invalid resume setting.");
    if (wire !== "base64" && wire !== "raw")
      throw new HostError("invalid_input", "Invalid transfer wire encoding.");
    if (request.direction !== "send" && request.direction !== "receive")
      throw new HostError("invalid_input", "Invalid transfer direction.");
    const selected = this.selections.get(request.selectionId);
    if (
      !selected ||
      selected.expires < Date.now() ||
      selected.sessionId !== request.sessionId ||
      selected.direction !== request.direction
    )
      throw new HostError("invalid_input", "Select the local path again.");
    const path = remotePath(request.remotePath);
    if (request.direction === "send") {
      const info = await lstat(selected.path);
      if (!info.isFile() && !info.isDirectory())
        throw new HostError(
          "invalid_input",
          "Choose a regular file or directory.",
        );
      if (
        selected.kind &&
        selected.kind !== (info.isDirectory() ? "directory" : "file")
      )
        throw new HostError(
          "invalid_input",
          "The selected item changed type. Select it again.",
        );
    }
    this.selections.delete(request.selectionId);
    await this.run(
      host,
      request.sessionId,
      request.direction === "send"
        ? [
            "file",
            "send",
            selected.path,
            path,
            "--wire",
            wire,
            "--directory-mode",
            directoryMode,
            ...(request.resumable ? ["--resumable"] : []),
          ]
        : [
            "file",
            "receive",
            path,
            join(selected.path, downloadName(path)),
            "--wire",
            wire,
            "--directory-mode",
            directoryMode,
            ...(request.resumable ? ["--resumable"] : []),
          ],
      false,
    );
  }

  async checkpoints(
    host: HostClient,
    sessionId: string,
  ): Promise<TransferCheckpoint[]> {
    identifier(sessionId);
    return checkpointResult(
      await this.run(host, sessionId, ["file", "jobs"], true),
    );
  }

  async resume(
    host: HostClient,
    sessionId: string,
    value: unknown,
  ): Promise<void> {
    identifier(sessionId);
    const id = checkpointIdentifier(value);
    const jobs = await this.checkpoints(host, sessionId);
    const job = jobs.find((entry) => entry.id === id);
    if (!job || !job.targetRecorded || job.phase === "publishing")
      throw new HostError(
        "invalid_input",
        "Checkpoint is unavailable or requires manual inspection.",
      );
    await this.run(host, sessionId, ["file", "resume", id], false);
  }

  private async run(
    host: HostClient,
    sessionId: string,
    args: string[],
    browse: boolean,
  ): Promise<unknown> {
    if (this.active)
      throw new HostError(
        "busy",
        "A desktop file operation is already running.",
      );
    // Reserve before validation/credential awaits, so two clicks cannot spawn twice.
    const job: NonNullable<DesktopFiles["active"]> = {};
    this.active = job;
    let provenance:
      Awaited<ReturnType<HostClient["fileOperation"]>> | undefined;
    const operation = (async () => {
      await host.validateSerial(sessionId);
      const token = await loadToken();
      provenance = await host.fileOperation(sessionId);
      return new Promise<unknown>((resolve, reject) => {
        const child = spawn(
          this.executable,
          [
            ...args,
            "--session",
            sessionId,
            "--endpoint",
            host.info().endpoint,
            "--json",
          ],
          {
            shell: false,
            windowsHide: true,
            stdio: ["ignore", "pipe", "pipe"],
            env: {
              ...process.env,
              CHANNELTERM_HTTP_AUTH_TOKEN: token,
              CHANNELTERM_CLIENT_DELEGATION: provenance?.delegation ?? "",
              CHANNELTERM_CLIENT_DELEGATION_ENDPOINT: host.info().endpoint,
            },
          },
        );
        let pending = "";
        let total = 0;
        let result: unknown;
        let invalid = false;
        // Never forward stderr, which can include credentials, local paths or terminal bytes.
        child.stderr.resume();
        child.stdout.setEncoding("utf8");
        child.stdout.on("data", (chunk: string) => {
          total += Buffer.byteLength(chunk);
          if (total > 1024 * 1024 || invalid) {
            invalid = true;
            return;
          }
          pending += chunk;
          let end: number;
          while ((end = pending.indexOf("\n")) >= 0) {
            const line = pending.slice(0, end);
            pending = pending.slice(end + 1);
            try {
              const record = object(JSON.parse(line));
              if (browse) {
                if (result) throw incompatible();
                result = record;
              } else if (record.type === "checkpoint") {
                checkpointIdentifier(record.checkpoint_id);
              } else if (record.type === "started") {
                if (job.transferId) throw incompatible();
                identifier(record.transfer_id);
                job.transferId = record.transfer_id;
              } else if (record.type === "verified") {
                if (
                  !job.transferId ||
                  result ||
                  typeof record.sha256 !== "string" ||
                  !/^[a-f0-9]{64}$/.test(record.sha256) ||
                  typeof record.resolved_path !== "string" ||
                  !record.resolved_path ||
                  record.resolved_path.length > 4096
                )
                  throw incompatible();
                result = record;
              } else invalid = true;
            } catch {
              invalid = true;
            }
          }
        });
        child.once("error", () =>
          reject(
            new HostError(
              "configuration",
              "File companion could not start. Rebuild the bundled CLI.",
            ),
          ),
        );
        child.once("close", (code) => {
          if (code === 0 && result && !invalid && !pending.trim())
            resolve(result);
          else if (!browse && result && !invalid && !pending.trim())
            reject(
              new HostError(
                "tool_error",
                "File was verified and published, but final cleanup did not complete. Inspect staging and Session state before another operation.",
              ),
            );
          else
            reject(
              new HostError(
                "tool_error",
                "File operation did not complete. Check the idle shell, path, tools and Session state; no automatic retry was made.",
              ),
            );
        });
      });
    })();
    try {
      return await operation;
    } finally {
      await provenance?.done();
      if (this.active === job) this.active = undefined;
    }
  }
}
