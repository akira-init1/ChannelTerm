import { useEffect, useState } from "react";
import { clientErrorMessageId } from "../../shared/host-recovery";
import type { SavedChannelSummary } from "../../shared/saved-channels";
import { host, unwrap } from "../host";

/** Opening the directory reads a fresh snapshot from the current Host. */
export function SavedChannels({ t }: { t: (id: string) => string }) {
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState<SavedChannelSummary[]>();
  const [error, setError] = useState("");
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
  }, [open]);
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
                {row.filePermissions.length ? (
                  row.filePermissions.map(({ protocol, direction }) => (
                    <small key={protocol + direction}>
                      {protocol.toUpperCase()} ·{" "}
                      {t(direction === "send" ? "file.send" : "file.receive")}
                    </small>
                  ))
                ) : (
                  <small>{t("catalog.discoveryOnly")}</small>
                )}
                <code>{row.id}</code>
              </li>
            ))}
          </ul>
        ))}
    </details>
  );
}
