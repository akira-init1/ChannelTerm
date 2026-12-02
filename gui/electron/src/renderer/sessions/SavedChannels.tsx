import { useEffect, useState } from "react";
import type { SessionSummary } from "../../shared/api";
import { clientErrorMessageId } from "../../shared/host-recovery";
import type {
  SavedChannelSummary,
  SavedChannelTarget,
} from "../../shared/saved-channels";
import { host, unwrap } from "../host";
import { ChannelPermissions } from "./ChannelPermissions";

const terminalPermissionLabels = {
  read: "activityMonitor.tool.terminal_read",
  write: "activityMonitor.tool.terminal_write",
  exec: "activityMonitor.tool.terminal_exec",
  uboot: "activityMonitor.tool.terminal_enter_uboot",
  rsp: "activityMonitor.tool.debug_bridge_start",
};

/** Opening the directory reads a fresh snapshot from the current Host. */
export function SavedChannels({
  t,
  endpoint,
  canManage,
  onAttach,
  sessions,
}: {
  t: (id: string) => string;
  endpoint: string;
  canManage: boolean;
  onAttach: (target: SavedChannelTarget) => void;
  sessions: SessionSummary[];
}) {
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState<SavedChannelSummary[]>();
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!open) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const next = await unwrap(host.savedChannels());
        if (active) {
          setRows(next);
          setError("");
        }
      } catch (cause) {
        if (active) {
          setRows(undefined);
          setError(clientErrorMessageId(cause));
        }
      } finally {
        if (active) timer = setTimeout(refresh, 5000);
      }
    }
    void refresh();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [open, revision]);
  return (
    <details
      className="saved-channels"
      onToggle={(event) => {
        const expanded = event.currentTarget.open;
        setOpen(expanded);
        if (!expanded) {
          setRows(undefined);
          setError("");
        }
      }}
    >
      <summary>{t("catalog.title")}</summary>
      {open &&
        (error ? (
          <p role="alert">{t(error)}</p>
        ) : !rows ? (
          <p role="status">{t("file.loading")}</p>
        ) : !rows.length ? (
          <p>{t("catalog.empty")}</p>
        ) : (
          <ul>
            {rows.map((row) => (
              <li key={row.id}>
                <strong>{row.name}</strong>
                <small>
                  {row.backend.toUpperCase()} ·{" "}
                  {t(
                    row.state === "connected"
                      ? "directory.online"
                      : "catalog.unbound",
                  )}
                </small>
                {row.terminalPermissions.map((operation) => (
                  <small key={operation}>
                    {t(terminalPermissionLabels[operation])}
                  </small>
                ))}
                {row.filePermissions.map(({ protocol, direction }) => (
                  <small key={protocol + direction}>
                    {protocol.toUpperCase()} ·{" "}
                    {t(direction === "send" ? "file.send" : "file.receive")}
                  </small>
                ))}
                {!(canManage && row.state === "connected") &&
                  !row.canConnect &&
                  !row.terminalPermissions.length &&
                  !row.filePermissions.length && (
                    <small>{t("catalog.discoveryOnly")}</small>
                  )}
                <code>{row.id}</code>
                {canManage && (
                  <ChannelPermissions
                    key={endpoint + row.id}
                    endpoint={endpoint}
                    id={row.id}
                    t={t}
                  />
                )}
                {row.state === "connected" &&
                  (canManage || row.terminalPermissions.includes("read")) && (
                    <button
                      type="button"
                      onClick={() => onAttach({ endpoint, channelID: row.id })}
                    >
                      {t("session.attach")}
                    </button>
                  )}
                {row.canConnect && row.state === "unbound" && (
                  <ChannelConnect
                    t={t}
                    target={{ endpoint, channelID: row.id }}
                    refresh={() => setRevision((n) => n + 1)}
                  />
                )}
                {canManage && row.state === "unbound" && (
                  <ChannelBinding
                    t={t}
                    channel={row}
                    endpoint={endpoint}
                    sessions={sessions}
                    onBound={() => {
                      setRows(undefined);
                      setRevision((n) => n + 1);
                    }}
                  />
                )}
              </li>
            ))}
          </ul>
        ))}
    </details>
  );
}

function ChannelConnect({
  t,
  target,
  refresh,
}: {
  t: (id: string) => string;
  target: SavedChannelTarget;
  refresh: () => void;
}) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  async function connect() {
    setPending(true);
    setError("");
    try {
      await unwrap(host.connectSavedChannel(target));
      refresh();
    } catch (cause) {
      setError(clientErrorMessageId(cause));
    } finally {
      setPending(false);
    }
  }
  return (
    <>
      <button type="button" disabled={pending} onClick={() => void connect()}>
        {t("activityMonitor.tool.channel_connect")}
      </button>
      {error && <small role="alert">{t(error)}</small>}
    </>
  );
}

function ChannelBinding({
  t,
  channel,
  endpoint,
  sessions,
  onBound,
}: {
  t: (id: string) => string;
  channel: SavedChannelSummary;
  endpoint: string;
  sessions: SessionSummary[];
  onBound: () => void;
}) {
  const [editing, setEditing] = useState(false);
  // The selection pins the observed registration even when polling replaces a Session ID.
  const [observed, select] = useState<SessionSummary>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const available = sessions.filter(
    (s) =>
      s.state === "open" &&
      s.transport === channel.backend &&
      s.registration_generation,
  );
  const selected = available.find(
    (s) =>
      s.session_id === observed?.session_id &&
      s.registration_generation === observed?.registration_generation,
  );
  if (!editing)
    return (
      <button
        type="button"
        disabled={!available.length}
        onClick={() => setEditing(true)}
      >
        {t("catalog.bind")}
      </button>
    );
  return (
    <form
      onSubmit={async (event) => {
        event.preventDefault();
        if (!selected?.registration_generation || pending) return;
        setPending(true);
        setError("");
        try {
          await unwrap(
            host.bindSavedChannel({
              endpoint,
              channelID: channel.id,
              sessionID: selected.session_id,
              generation: selected.registration_generation,
            }),
          );
          onBound();
        } catch (cause) {
          setError(clientErrorMessageId(cause));
          select(undefined);
        } finally {
          setPending(false);
        }
      }}
    >
      <label>
        {t("catalog.verify")}
        <select
          value={selected?.registration_generation ?? ""}
          disabled={pending}
          onChange={(event) => {
            select(
              available.find(
                (s) => s.registration_generation === event.target.value,
              ),
            );
            setError("");
          }}
        >
          <option value="">{t("catalog.choose")}</option>
          {available.map((s) => (
            <option
              key={s.registration_generation}
              value={s.registration_generation}
            >
              {s.session_ref} · {s.endpoint} · {s.session_id}
            </option>
          ))}
        </select>
      </label>
      {error && <p role="alert">{t(error)}</p>}
      <button type="submit" disabled={!selected || pending}>
        {t("catalog.bind")}
      </button>
      <button
        type="button"
        disabled={pending}
        onClick={() => {
          select(undefined);
          setError("");
          setEditing(false);
        }}
      >
        {t("connection.cancel")}
      </button>
    </form>
  );
}
