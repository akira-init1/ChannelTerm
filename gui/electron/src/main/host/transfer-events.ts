import type { TransferStatus } from "../../shared/transfers";
import { integer, object, text, incompatible } from "./validation";
import { operationSource } from "./provenance";

// A replay or overwrite can omit the start of a frame. Ordinary terminal text
// disproves a leading fragment as soon as it leaves the hex token/status field.
// Only the Host event authorizes skipping any of these bytes.
function couldStartInsideEndFrame(bytes: Uint8Array, prefix: Buffer): boolean {
  // A known prefix is followed by a decimal exit code (0..255) and two controls.
  const limit = prefix.length > 2 ? prefix.length + 5 : bytes.length + 1;
  for (const byte of bytes.subarray(0, limit)) {
    if (byte === 0x1d) return true;
    if (byte === 0x1c || byte === 0x3a) continue;
    if ((byte < 0x30 || byte > 0x39) && (byte < 0x61 || byte > 0x66))
      return false;
  }
  return bytes.length > 0 && bytes.length < limit;
}

/** Bounded presentation history. Only Host cursor metadata suppresses terminal bytes. */
export class TransferEvents {
  cursor = 0;
  activeTransferId?: string;
  private start?: number;
  private command?: {
    id: string;
    start: number;
    output?: { start: number; endPrefix: Buffer };
  };
  private ranges: { start: number; end: number }[] = [];
  private unknown = false;
  private historyCutoff = 0;
  private jobs = new Map<string, TransferStatus>();
  constructor(private sessionId: string) {}

  apply(response: Record<string, unknown>): boolean {
    const next = integer(response.next);
    if (
      next < this.cursor ||
      !Array.isArray(response.events) ||
      response.events.length > 1024 ||
      typeof response.dropped !== "boolean"
    )
      throw incompatible();
    if (response.dropped) {
      this.unknown = true;
      this.start = undefined;
      this.command = undefined;
      this.ranges = [];
      for (const job of this.jobs.values())
        if (!job.released) job.state = "unknown";
    }
    for (const raw of response.events) {
      const event = object(raw);
      integer(event.id);
      if (text(event.session_id) !== this.sessionId) throw incompatible();
      const type = text(event.type);
      const m = event.metadata === undefined ? {} : object(event.metadata);
      if (type === "TERMINAL_COMMAND_STARTED") {
        const start = integer(m.output_cursor);
        if (this.unknown) this.hide(0, start);
        this.command = { id: text(m.command_id), start };
      }
      if (type === "TERMINAL_COMMAND_OUTPUT_STARTED") {
        const id = text(m.command_id);
        const end = integer(m.output_cursor);
        if (this.command?.id !== id && !this.unknown) throw incompatible();
        const start = this.command?.start ?? 0;
        this.hide(start, end);
        // The current Host uses the command token in its end frame. With an
        // unfamiliar ID, hold the control pair until the Host gives its range.
        const token = /^CMD-([0-9a-f]{24})$/.exec(id)?.[1];
        const endPrefix = Buffer.from(
          "\x1d\x1c" + (token ? token + ":" : ""),
          "ascii",
        );
        this.command = { id, start, output: { start: end, endPrefix } };
      }
      if (
        type === "TERMINAL_COMMAND_COMPLETED" ||
        (type === "TERMINAL_COMMAND_FAILED" &&
          (m.hidden_start !== undefined || m.hidden_end !== undefined))
      ) {
        const start = integer(m.hidden_start);
        const end = integer(m.hidden_end);
        if (
          end < start ||
          start < (this.command?.output?.start ?? this.command?.start ?? 0) ||
          (this.command && this.command.id !== text(m.command_id))
        )
          throw incompatible();
        // Recovery can finish before the Host ever announced user output.
        this.hide(
          this.command && !this.command.output ? this.command.start : start,
          end,
        );
        this.command = undefined;
      }
      if (
        type === "LEASE_RELEASED" &&
        m.type === "terminal" &&
        (this.command || this.unknown)
      ) {
        // A failed bootstrap can have only a terminal lease release boundary.
        this.hide(
          this.command?.output?.start ?? this.command?.start ?? 0,
          integer(m.output_cursor),
        );
        this.command = undefined;
      }
      if (
        (type === "LEASE_ACQUIRED" || type === "LEASE_RELEASED") &&
        (m.type === "file-transfer" || m.type === "debug")
      ) {
        const cursor = integer(m.output_cursor);
        if (type === "LEASE_ACQUIRED") {
          this.start = cursor;
          this.activeTransferId =
            typeof m.transfer_id === "string" ? m.transfer_id : undefined;
        } else {
          this.hide(this.start ?? 0, cursor);
          this.start = undefined;
          this.activeTransferId = undefined;
          const job = this.jobs.get(String(m.transfer_id));
          if (job) {
            job.released = true;
            if (job.state === "cleaning") job.state = "completed";
          }
        }
      }
      if (!type.startsWith("FILE_TRANSFER_")) continue;
      const id = text(m.transfer_id);
      if (!id || id.length > 512) throw incompatible();
      let job = this.jobs.get(id);
      if (!job) {
        job = {
          id,
          sessionId: this.sessionId,
          direction: "",
          source: "",
          destination: "",
          state: "transferring",
          transferred: 0,
          total: 0,
          speed: 0,
          released: false,
          scope: "session",
          initiator: operationSource(event.client),
        };
        this.jobs.set(id, job);
        if (this.jobs.size > 32)
          this.jobs.delete(this.jobs.keys().next().value!);
      }
      // Freeze the first known initiator; later cleanup/reporting is not a new job.
      job.initiator ??= operationSource(event.client);
      if (m.checkpoint_id !== undefined) {
        const checkpoint = text(m.checkpoint_id);
        if (!/^[a-f0-9]{24}$/.test(checkpoint)) throw incompatible();
        job.checkpointId = checkpoint;
        job.originalSource ??= operationSource(m.checkpoint_origin);
        job.resumed = m.resumed === true;
      }
      if (m.managed_transfer_id !== undefined) {
        const managed = text(m.managed_transfer_id);
        if (!/^FT-[A-Za-z0-9]{16,64}$/.test(managed)) throw incompatible();
        job.managedId = managed;
      }
      for (const [field, key] of [
        ["direction", "direction"],
        ["source", "source_path"],
        ["destination", "requested_path"],
      ] as const) {
        if (typeof m[key] === "string" && m[key].length <= 4096)
          job[field] = m[key];
      }
      if (m.total !== undefined) job.total = integer(m.total);
      const count = m.transferred ?? m.sent ?? m.received;
      if (count !== undefined) job.transferred = integer(count);
      if (
        typeof m.speed === "number" &&
        Number.isFinite(m.speed) &&
        m.speed >= 0
      )
        job.speed = m.speed;
      if (type === "FILE_TRANSFER_PROGRESS")
        job.state =
          job.total > 0 && job.transferred >= job.total
            ? "verifying"
            : "transferring";
      if (type === "FILE_TRANSFER_COMPLETED") {
        job.state = job.released ? "completed" : "cleaning";
        job.sha256 =
          typeof m.sha256 === "string" && /^[a-f0-9]{64}$/.test(m.sha256)
            ? m.sha256
            : undefined;
        if (
          typeof m.resolved_path === "string" &&
          m.resolved_path.length <= 4096
        )
          job.destination = m.resolved_path;
      }
      if (type === "FILE_TRANSFER_FAILED") job.state = "failed";
      if (type === "FILE_TRANSFER_CANCELLED") {
        job.state = "cancelled";
        job.released = m.lease_released === true;
      }
    }
    this.cursor = next;
    return response.dropped;
  }

  private hide(start: number, end: number): void {
    if (end < start) throw incompatible();
    if (this.unknown) {
      start = 0;
      this.historyCutoff = end;
      this.unknown = false;
    }
    if (start === end) return;
    this.ranges.push({ start, end });
    if (this.ranges.length > 1024) {
      this.ranges.shift();
      this.historyCutoff = this.ranges[0]!.end;
      this.ranges[0]!.start = 0;
    }
  }

  filter(
    bytes: Uint8Array,
    end: number,
    replay = false,
  ): { data: number[]; dropped: boolean; retryFrom?: number } {
    if (this.unknown) return { data: [], dropped: true };
    const start = end - bytes.length;
    const data: number[] = [];
    let limit = Math.min(end, this.start ?? end);
    let retryFrom: number | undefined;
    if (this.command) {
      if (!this.command.output) {
        // Output may already follow the bootstrap in this very read.
        if (end > this.command.start)
          retryFrom = Math.max(start, this.command.start);
      } else if (
        replay &&
        start > this.command.output.start &&
        couldStartInsideEndFrame(bytes, this.command.output.endPrefix)
      ) {
        // A retained tail can begin inside the end frame. Its first byte has
        // no preceding context; wait for the authoritative end range.
        retryFrom = start;
      } else {
        // The raw end frame can arrive before its cursor event. Hold a
        // possible introducer (including a split pair); only Host ranges
        // decide what to discard. Everything before it streams immediately.
        const prefix = this.command.output.endPrefix;
        for (
          let i = bytes.indexOf(
            0x1d,
            Math.max(0, this.command.output.start - start),
          );
          i >= 0;
          i = bytes.indexOf(0x1d, i + 1)
        ) {
          const length = Math.min(prefix.length, bytes.length - i);
          if (
            prefix.subarray(0, length).equals(bytes.subarray(i, i + length))
          ) {
            retryFrom = start + i;
            break;
          }
        }
      }
      limit = Math.min(limit, retryFrom ?? end);
    }
    let cursor = start;
    // Walk intervals once instead of searching all intervals for every byte.
    for (const range of this.ranges) {
      if (range.end <= cursor) continue;
      if (range.start >= limit) break;
      for (; cursor < Math.min(range.start, limit); cursor++)
        data.push(bytes[cursor - start]!);
      cursor = Math.max(cursor, range.end);
    }
    for (; cursor < limit; cursor++) data.push(bytes[cursor - start]!);
    return {
      data,
      dropped: start < this.historyCutoff,
      ...(retryFrom === undefined ? {} : { retryFrom }),
    };
  }
  snapshots(): TransferStatus[] {
    return [...this.jobs.values()].map((job) => ({
      ...job,
      initiator: job.initiator ? { ...job.initiator } : undefined,
      originalSource: job.originalSource
        ? { ...job.originalSource }
        : undefined,
    }));
  }
}
