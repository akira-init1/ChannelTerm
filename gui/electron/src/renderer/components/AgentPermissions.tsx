import { useEffect, useRef, useState } from "react";
import type { AgentPermission } from "../../shared/agents";
import type { ClientError } from "../../shared/api";
import { host, unwrap } from "../host";

export function permissionError(error: unknown) {
  switch ((error as ClientError)?.code) {
    case "incompatible":
      return "permission.unsupported";
    case "unauthorized":
      return "setup.error.permission";
    default:
      return "agent.error";
  }
}

/** Both entry points load a fresh management snapshot from the captured Host. */
export function AgentPermissions({
  endpoint,
  initialID,
  t,
  onClose,
  onChanged,
}: {
  endpoint: string;
  initialID?: string;
  t: (id: string) => string;
  onClose: () => void;
  onChanged: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [rows, setRows] = useState<AgentPermission[]>([]);
  const [id, setID] = useState(initialID ?? "");
  const [choice, setChoice] = useState<boolean>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const pending = useRef(false);
  const live = useRef(false);
  useEffect(() => {
    live.current = true;
    dialog.current?.showModal();
    return () => {
      live.current = false;
    };
  }, []);
  useEffect(() => {
    let active = true;
    setLoading(true);
    unwrap(host.agentPermissions(endpoint))
      .then((value) => {
        if (active) setRows(value);
      })
      .catch((e) => {
        if (active) {
          setRows([]);
          setError(permissionError(e));
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [endpoint, revision]);
  const selected = rows.find((a) => a.agent_id === id);
  async function apply() {
    if (
      !selected ||
      choice === undefined ||
      choice === selected.write_allowed ||
      pending.current ||
      loading
    )
      return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      await unwrap(
        host.agentIdentity({
          endpoint,
          request: {
            action: choice ? "grant_write" : "revoke_write",
            agent_id: selected.agent_id,
          },
        }),
      );
      const latest = await unwrap(host.agentPermissions(endpoint));
      if (!live.current) return;
      setRows(latest);
      if (latest.find((a) => a.agent_id === id)?.write_allowed !== choice)
        throw new Error("changed");
      onChanged();
      dialog.current?.close();
    } catch (e) {
      if (live.current) {
        setError(permissionError(e));
        setChoice(undefined);
        setRevision((n) => n + 1);
      }
    } finally {
      pending.current = false;
      if (live.current) setBusy(false);
    }
  }
  return (
    <dialog
      ref={dialog}
      className="connection-dialog agent-dialog"
      aria-labelledby="permissions-heading"
      onCancel={(e) => {
        if (pending.current) e.preventDefault();
      }}
      onClose={onClose}
    >
      <h2 id="permissions-heading">{t("permission.title")}</h2>
      <p>
        {t("agent.handoff.endpoint")} · <code>{endpoint}</code>
      </p>
      <label>
        {t("agent.identities")}
        <select
          value={id}
          disabled={busy || loading}
          onChange={(e) => {
            setID(e.target.value);
            setChoice(undefined);
          }}
        >
          <option value="">{t("permission.select")}</option>
          {rows.map((a) => (
            <option key={a.agent_id} value={a.agent_id}>
              {a.display_name} · {a.agent_id}
            </option>
          ))}
        </select>
      </label>
      {selected && (
        <>
          <p>
            <code>{selected.agent_id}</code> ·{" "}
            {t("agent." + selected.credential_status)} ·{" "}
            {selected.credential_status === "revoked" && (
              <>{t("permission.saved")} · </>
            )}
            {t(selected.write_allowed ? "permission.write" : "permission.read")}
          </p>
          <fieldset
            disabled={busy || loading}
            aria-label={t("permission.title")}
          >
            {[false, true].map((write) => (
              <label className="display-checkbox" key={String(write)}>
                <input
                  type="radio"
                  name="device-permission"
                  checked={(choice ?? selected.write_allowed) === write}
                  onChange={() => setChoice(write)}
                />
                {t(write ? "permission.write" : "permission.read")}
              </label>
            ))}
          </fieldset>
        </>
      )}
      <p>{t("permission.scope")}</p>
      {error && <p role="alert">{t(error)}</p>}
      <footer>
        <button disabled={busy} onClick={() => dialog.current?.close()}>
          {t("diagnostics.close")}
        </button>
        {selected &&
          choice !== undefined &&
          choice !== selected.write_allowed && (
            <button disabled={busy || loading} onClick={() => void apply()}>
              {t(choice ? "permission.grant" : "permission.revoke")}
            </button>
          )}
      </footer>
    </dialog>
  );
}
