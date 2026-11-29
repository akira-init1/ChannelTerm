import { AgentRepairDialog } from "./MCPSetup";
import { AgentIdentities } from "./AgentIdentities";
import { useEffect, useRef, useState, type MouseEvent } from "react";
import {
  agentPrimaryAction,
  type AgentAction,
  type AgentRow,
  type AgentSnapshot,
} from "../../shared/agents";
import { host, unwrap } from "../host";
import { AgentDetails, type AgentPopup } from "./AgentDetails";
import { AgentHandoff } from "./AgentHandoff";
import type { MenuPopupRequest } from "./WorkbenchMenu";

const filters = ["installed", "all", "registered", "absent"] as const;
type Filter = (typeof filters)[number];

export function AgentIntegration({
  t,
  status,
  endpoint,
  onClose,
  onHostSettings,
  onActivity,
  onPermissions,
  permissionRevision,
  openMenu,
}: {
  t: (id: string) => string;
  status: string;
  endpoint?: string;
  onClose: () => void;
  onHostSettings: () => void;
  onActivity: () => void;
  onPermissions: (id: string) => void;
  permissionRevision: number;
  openMenu: (
    event: MouseEvent<HTMLElement>,
    entries: MenuPopupRequest["entries"],
  ) => void;
}) {
  const [snapshot, setSnapshot] = useState<AgentSnapshot>();
  const [scanning, setScanning] = useState(true);
  const [pending, setPending] = useState<{ id: string; action: AgentAction }>();
  const [scanError, setScanError] = useState(false);
  const [actionError, setActionError] = useState<string>();
  const [popup, setPopup] = useState<AgentPopup>();
  const [repair, setRepair] = useState<{ row: AgentRow; inspect: boolean }>();
  const [handoffOpen, setHandoffOpen] = useState(false);
  const [toast, setToast] = useState<string>();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<Filter>("installed");
  const toastTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  const live = useRef(false);

  function notify(id: string) {
    if (!live.current) return;
    clearTimeout(toastTimer.current);
    setToast(id);
    toastTimer.current = setTimeout(() => setToast(undefined), 3600);
  }

  async function detect() {
    setScanning(true);
    setScanError(false);
    try {
      const next = await unwrap(host.detectAgents());
      if (live.current) {
        setSnapshot(next);
        notify("agent.scanDone");
      }
    } catch {
      if (live.current) setScanError(true);
    } finally {
      if (live.current) setScanning(false);
    }
  }

  useEffect(() => {
    live.current = true;
    void detect();
    return () => {
      live.current = false;
      clearTimeout(toastTimer.current);
    };
  }, []);

  function closePopup() {
    setPopup(undefined);
    setActionError(undefined);
  }

  async function change(row: AgentRow, action: AgentAction, review?: string) {
    if (!snapshot || !live.current || pending) return;
    setPending({ id: row.id, action });
    setActionError(undefined);
    try {
      const reply = await unwrap(
        host.changeAgent({
          id: row.id,
          action,
          endpoint: snapshot.endpoint,
          ...(review ? { review } : {}),
        }),
      );
      if (!live.current) return;
      if (reply && "kind" in reply) {
        setToast(undefined);
        setPopup({ agent: row, details: reply });
        return;
      }
      if (reply) {
        setSnapshot(
          (previous) =>
            previous && {
              ...previous,
              agents: previous.agents.map((item) =>
                item.id === row.id ? reply : item,
              ),
            },
        );
        if (reply.state === "failed" || reply.failure === "changed")
          setPopup({ agent: reply, details: { kind: "error" } });
        else {
          closePopup();
          if (
            action === "retry" ||
            action === "choose" ||
            action === "restorePath"
          )
            notify("agent.scanDone");
          if (
            (action === "register" || action === "replace") &&
            reply.state === "registered"
          ) {
            await detect();
            notify("agent.registeredToast");
          }
          if (
            action === "remove" &&
            !reply.registered &&
            (reply.state === "available" || reply.state === "credential")
          )
            notify("agent.removedToast");
        }
      } else if (action === "copyPath" || action === "copyGuide") {
        notify(
          action === "copyPath" ? "agent.pathCopied" : "agent.configCopied",
        );
      }
    } catch {
      if (!live.current) return;
      const failure = review
        ? "agent.reason.changed"
        : action === "choose"
          ? "agent.reason.path"
          : "agent.error";
      setActionError(failure);
      if (!popup) setPopup({ agent: row, details: { kind: "error" } });
    } finally {
      if (live.current) setPending(undefined);
    }
  }

  const agents = snapshot?.agents ?? [];
  const counts = {
    all: agents.length,
    installed: agents.filter((row) => row.installed).length,
    registered: agents.filter((row) => row.registered).length,
    absent: agents.filter((row) => !row.installed).length,
  };
  const query = search.toLowerCase().trim();
  const rows = agents.filter(
    (row) =>
      (row.name.toLowerCase().includes(query) ||
        row.executable.toLowerCase().includes(query)) &&
      (filter === "all" ||
        (filter === "installed"
          ? row.installed
          : filter === "registered"
            ? row.registered
            : !row.installed)),
  );
  const noInstalled =
    !!snapshot && counts.installed === 0 && filter === "installed" && !query;
  const busy = scanning || !!pending;
  return (
    <section
      className="agent-page"
      aria-labelledby="agent-heading"
      aria-busy={scanning}
    >
      <header>
        <h1 id="agent-heading">{t("welcome.aiIntegration")}</h1>
        <button onClick={onActivity}>{t("activityMonitor.title")}</button>
        <button onClick={onClose}>{t("diagnostics.close")}</button>
      </header>
      <section className="agent-server">
        <h2>{t("agent.server")}</h2>
        <code>{snapshot?.endpoint || endpoint || "—"}</code>
        <p>{status}</p>
        <div className="agent-actions">
          {t("agent.bearer")}
          <strong>
            {snapshot?.authenticated
              ? t("agent.authenticated")
              : t("agent.credential")}
          </strong>
          {snapshot && !snapshot.authenticated && (
            <button onClick={onHostSettings}>{t("host.settings")}</button>
          )}
        </div>
      </section>
      {snapshot?.authenticated && !snapshot.canManage && (
        <p role="status">{t("setup.error.permission")}</p>
      )}
      <section>
        <header>
          <h2>{t("agent.title")}</h2>
          <div className="agent-actions">
            <button disabled={busy} onClick={() => void detect()}>
              {t("agent.detect")}
            </button>
            <button className="primary" onClick={() => setHandoffOpen(true)}>
              {t("agent.handoff.title")}
            </button>
          </div>
        </header>
        <div className="agent-controls">
          <input
            type="search"
            aria-label={t("agent.search")}
            placeholder={t("agent.search")}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <select
            aria-label={t("agent.filter")}
            value={filter}
            onChange={(event) => {
              const next = filters.find(
                (option) => option === event.target.value,
              );
              if (next) setFilter(next);
            }}
          >
            {filters.map((option) => (
              <option key={option} value={option}>
                {t("agent." + option)} ({counts[option]})
              </option>
            ))}
          </select>
        </div>
        <p className="agent-note">{t("agent.connectionHint")}</p>
        {scanning && <p role="status">{t("agent.working")}</p>}
        {scanError && (
          <div className="notice" role="alert">
            {t("agent.error")}{" "}
            <button disabled={busy} onClick={() => void detect()}>
              {t("agent.retry")}
            </button>
          </div>
        )}
        {noInstalled && (
          <div className="agent-empty">
            <h3>{t("agent.noneInstalled")}</h3>
            <p>{t("agent.absentHint")}</p>
            <div className="agent-actions">
              <button disabled={busy} onClick={() => void detect()}>
                {t("agent.detect")}
              </button>
              <button onClick={() => setFilter("all")}>
                {t("agent.showAll")}
              </button>
            </div>
          </div>
        )}
        {!!snapshot && !noInstalled && rows.length === 0 && (
          <div className="agent-empty">
            <p>{t("agent.empty")}</p>
            {query ? (
              <button onClick={() => setSearch("")}>
                {t("agent.clearSearch")}
              </button>
            ) : (
              <button onClick={() => setFilter("all")}>
                {t("agent.showAll")}
              </button>
            )}
          </div>
        )}
        <ul>
          {rows.map((row) => {
            const primary = agentPrimaryAction(row);
            const refreshing =
              pending?.id === row.id &&
              ["retry", "choose", "restorePath"].includes(pending.action);
            const inspectError = () =>
              setPopup({ agent: row, details: { kind: "error" } });
            function mainAction() {
              if (primary.action === "details") inspectError();
              else if (primary.action === "host") onHostSettings();
              else void change(row, primary.action);
            }
            return (
              <li key={row.id}>
                <img
                  width="40"
                  height="40"
                  alt=""
                  src={row.logo}
                  onError={(event) => {
                    if (
                      snapshot &&
                      event.currentTarget.src !== snapshot.defaultLogo
                    )
                      event.currentTarget.src = snapshot.defaultLogo;
                  }}
                />
                <div className="agent-details">
                  <strong>{row.name}</strong>
                  {row.identityID && <code>{row.identityID}</code>}
                  <code>
                    {row.executable} {row.version}
                  </code>
                  <span>
                    {t(row.installed ? "agent.installed" : "agent.absent")}
                    {row.installed && " · " + t("agent." + row.state)}
                    {row.registered &&
                      row.state !== "registered" &&
                      " · " + t("agent.registered")}
                  </span>
                  {row.failure && (
                    <details>
                      <summary>{t("activity.details")}</summary>
                      <p>{t("agent.reason." + row.failure)}</p>
                    </details>
                  )}
                </div>
                <div className="agent-actions">
                  {refreshing ? (
                    <span role="status">{t("agent.working")}</span>
                  ) : (
                    <button disabled={busy} onClick={mainAction}>
                      {t(primary.label)}
                    </button>
                  )}
                  {row.canCheck && primary.action !== "prepareCheck" && (
                    <button
                      disabled={busy}
                      onClick={() => void change(row, "prepareCheck")}
                    >
                      {t("agent.check")}
                    </button>
                  )}
                  {row.canRemove && primary.action !== "prepareRemove" && (
                    <button
                      disabled={busy}
                      onClick={() => void change(row, "prepareRemove")}
                    >
                      {t("agent.remove")}
                    </button>
                  )}
                  {(row.installed ||
                    row.manualSelection ||
                    row.passiveCheck ||
                    row.repairScopes ||
                    row.hasGuide) && (
                    <button
                      className="quiet"
                      disabled={busy}
                      aria-label={row.name + " · " + t("agent.actions")}
                      title={t("agent.actions")}
                      aria-haspopup="menu"
                      aria-controls="workbench-menu"
                      onClick={(event) => {
                        const item = (
                          action: AgentAction,
                          label: string,
                          enabled = true,
                        ) => ({
                          id: label,
                          label,
                          enabled,
                          onChoose: () => void change(row, action),
                        });
                        openMenu(event, [
                          item("viewPath", "agent.executablePath"),
                          item("choose", "agent.changePath"),
                          item(
                            "restorePath",
                            "agent.restorePath",
                            row.manualSelection,
                          ),
                          item("retry", "agent.detectOne"),
                          ...(row.passiveCheck
                            ? [
                                {
                                  id: "setup.inspect",
                                  label: "setup.inspect",
                                  enabled: true,
                                  onChoose: () =>
                                    row.repairScopes
                                      ? setRepair({ row, inspect: true })
                                      : void change(row, "inspectConfig"),
                                },
                              ]
                            : []),
                          ...(row.repairScopes
                            ? [
                                {
                                  id: "agent.advancedRepair",
                                  label: "agent.advancedRepair",
                                  enabled:
                                    !!snapshot?.canManage && !!row.identityID,
                                  onChoose: () =>
                                    setRepair({ row, inspect: false }),
                                },
                              ]
                            : []),
                          ...(row.hasGuide
                            ? [item("guide", "agent.guide")]
                            : []),
                        ]);
                      }}
                    >
                      ⋯
                    </button>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      </section>
      {snapshot?.canManage && (
        <AgentIdentities
          t={t}
          snapshot={snapshot}
          refresh={detect}
          onPermissions={onPermissions}
          revision={permissionRevision}
        />
      )}
      {repair && snapshot && (
        <AgentRepairDialog
          {...repair}
          endpoint={snapshot.endpoint}
          t={t}
          onClose={() => setRepair(undefined)}
        />
      )}
      {handoffOpen && (
        <AgentHandoff
          endpoint={snapshot?.endpoint || endpoint || ""}
          canManage={!!snapshot?.canManage}
          t={t}
          onClose={() => setHandoffOpen(false)}
          onIssued={(identity) => {
            setSnapshot(
              (previous) =>
                previous && {
                  ...previous,
                  identities: [
                    ...(previous.identities ?? []).filter(
                      (a) => a.agent_id !== identity.agent_id,
                    ),
                    identity,
                  ],
                },
            );
          }}
          onIssueError={() => void detect()}
        />
      )}
      {popup && snapshot ? (
        <AgentDetails
          key={popup.details.kind + ("agent" in popup ? popup.agent.id : "")}
          popup={popup}
          endpoint={snapshot.endpoint}
          t={t}
          busy={!!pending}
          error={actionError}
          toast={toast}
          onClose={closePopup}
          onAction={(row, action, review) => void change(row, action, review)}
          onHostSettings={() => {
            closePopup();
            onHostSettings();
          }}
        />
      ) : (
        toast && (
          <div className="notice agent-toast" role="status">
            {t(toast)}
          </div>
        )
      )}
    </section>
  );
}
