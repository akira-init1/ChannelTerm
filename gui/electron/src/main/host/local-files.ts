import type { ChildProcess } from "node:child_process";
import type { SessionSummary } from "../../shared/api";
import type { HostClient } from "./client";
import { incompatible, object } from "./validation";

export type LocalFileHost = Pick<HostClient, "validateFileSession"> &
  Partial<Pick<HostClient, "runLocalSSHFiles">>;

/** Only Main can connect its own companion to the authenticated executing Host. */
export function fileInvitation(
  host: LocalFileHost,
  session: SessionSummary,
  child: ChildProcess,
) {
  const controller = new AbortController();
  child.once("close", () => controller.abort());
  let accepted = false;
  return (record: unknown): boolean => {
    const message = object(record);
    if (message.type !== "local_file_invitation") return false;
    const valid = (s: unknown): s is string =>
      typeof s === "string" && /^[A-Z2-7]{26,64}$/.test(s);
    if (
      accepted ||
      !valid(message.id) ||
      !valid(message.nonce) ||
      !host.runLocalSSHFiles
    )
      throw incompatible();
    accepted = true;
    void host
      .runLocalSSHFiles(session, message.id, message.nonce, controller.signal)
      .catch(() => {
        if (!controller.signal.aborted) child.kill();
      });
    return true;
  };
}
