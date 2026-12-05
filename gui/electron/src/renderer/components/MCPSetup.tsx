import { useEffect, useRef, useState } from "react";
import type { MCPSetupRequest, MCPSetupResult } from "../../shared/mcp-setup";
import type { AgentRow } from "../../shared/agents";
import { clientErrorMessageId } from "../../shared/host-recovery";
import { host, unwrap } from "../host";

/** Client setup exposes intent and public state; native Main dialogs own file previews. */
export function AgentRepairDialog({
  row,
  inspect,
  endpoint,
  t,
  onClose,
}: {
  row: AgentRow;
  inspect: boolean;
  endpoint: string;
  t: (id: string) => string;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [scope, setScope] = useState<MCPSetupRequest["scope"]>("user");
  const [replace, setReplace] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<MCPSetupResult>();
  useEffect(() => {
    dialog.current?.showModal();
  }, []);
  const run = async (action: MCPSetupRequest["action"] | "recover") => {
    if (busy) return;
    setBusy(true);
    setError("");
    setResult(undefined);
    try {
      setResult(
        await unwrap(
          host.agentRepair({
            action,
            product: row.id,
            endpoint,
            identity: row.identityID,
            scope,
            replace,
          }),
        ),
      );
    } catch (error) {
      setError(clientErrorMessageId(error));
    } finally {
      setBusy(false);
    }
  };
  return (
    <dialog
      ref={dialog}
      className="connection-dialog recording-dialog mcp-setup-dialog"
      aria-labelledby="mcp-setup-title"
      onClose={onClose}
      onCancel={(event) => {
        if (busy) event.preventDefault();
      }}
    >
      <h2 id="mcp-setup-title">
        {row.name} · {t(inspect ? "setup.inspect" : "agent.advancedRepair")}
      </h2>
      <div className="recording-content">
        <p className="connection-hint">{t("setup.intro")}</p>
        <p>
          <code>{endpoint}</code>
        </p>
        {row.identityID && <code>{row.identityID}</code>}
        <fieldset disabled={busy}>
          <label>
            {t("setup.scope")}
            <select
              value={scope}
              onChange={(event) => {
                setScope(event.target.value as MCPSetupRequest["scope"]);
                setResult(undefined);
              }}
            >
              <option value="user">{t("setup.user")}</option>
              <option
                value="project"
                disabled={!row.repairScopes?.includes("project")}
              >
                {t("setup.project")}
              </option>
            </select>
          </label>
          {!inspect && (
            <label className="connection-check">
              <input
                type="checkbox"
                checked={replace}
                onChange={(event) => setReplace(event.target.checked)}
              />
              {t("setup.replace")}
            </label>
          )}
          <button
            type="button"
            onClick={() => void run(inspect ? "inspect" : "configure")}
          >
            {t(inspect ? "setup.inspect" : "setup.configure")}
          </button>
        </fieldset>
        {busy && <p role="status">{t("setup.working")}</p>}
        {result && (
          <div role="status">
            <p>
              {t(
                result.state === "failed"
                  ? `setup.error.${result.code}`
                  : `setup.result.${result.state}`,
              )}
            </p>
          </div>
        )}

        {error && <p role="alert">{t(error)}</p>}
      </div>
      <footer>
        {!inspect && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void run("recover")}
          >
            {t("setup.recover")}
          </button>
        )}
        <button type="button" disabled={busy} onClick={onClose}>
          {t("diagnostics.close")}
        </button>
      </footer>
    </dialog>
  );
}
