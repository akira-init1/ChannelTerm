import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  activityNumberDetails,
  activityTextDetails,
  agentCallStatuses,
  localizedActivityTool,
  type AgentActivityRequest,
  type AgentActivitySnapshot,
  type AgentCall,
  type AgentCallStatus,
} from "../../shared/agent-activity";
import type { SessionSummary } from "../../shared/api";
import { host, unwrap } from "../host";
import { Icon } from "../components/Icon";

type Cursors = Pick<
  AgentActivityRequest,
  "running_before" | "recent_before" | "uses_before"
>;
type Translate = (id: string) => string;
const prefix = "activityMonitor.";
const noPages: Cursors = {};

function shortId(id: string): string {
  return id.length > 14 ? id.slice(0, 8) + "…" + id.slice(-4) : id;
}

function distinctSuffix(id: string, peers: readonly string[]): string {
  let length = Math.min(id.length, 4);
  while (
    length < id.length &&
    peers.some((peer) => peer.endsWith(id.slice(-length)))
  ) {
    length++;
  }
  return (length < id.length ? "…" : "") + id.slice(-length);
}

/** Observe a Host only while this tab and its window are visible. */
export function AgentActivityMonitor({
  active,
  connected,
  currentSessionId,
  sessions,
  locale,
  t,
}: {
  active: boolean;
  connected: boolean;
  currentSessionId?: string;
  sessions: readonly SessionSummary[];
  locale: string;
  t: Translate;
}) {
  const [scope, setScope] = useState<"all" | "current">("current");
  const [agentId, setAgentId] = useState("");
  const [channelId, setChannelId] = useState("");
  const [sessionId, setSessionId] = useState("");
  const [status, setStatus] = useState<AgentCallStatus>();
  const [paging, setPaging] = useState<{ target?: string; pages: Cursors }>();
  const [reload, setReload] = useState(0);
  const [visible, setVisible] = useState(() => !document.hidden);
  const [selected, setSelected] = useState<string>();
  const [last, setLast] = useState<{
    query: Omit<AgentActivityRequest, "requestId">;
    value?: AgentActivitySnapshot;
  }>();
  const datalist = useId();
  const local = (id: string) => t(prefix + id);
  const target = scope === "current" ? currentSessionId : sessionId.trim();
  const channelFilter = scope === "all" ? channelId.trim() : "";
  const pages = paging && paging.target === target ? paging.pages : noPages;
  // A completed start call can still own a running job. Fetch both call lists
  // for this filter so the job survives its start call's transition.
  const hostStatus = status === "running" ? undefined : status;
  const query = useMemo<Omit<AgentActivityRequest, "requestId">>(
    () => ({
      ...(agentId.trim() ? { agent_id: agentId.trim() } : {}),
      ...(channelFilter ? { channel_id: channelFilter } : {}),
      ...(target ? { session_id: target } : {}),
      ...(hostStatus ? { status: hostStatus } : {}),
      ...pages,
    }),
    [agentId, channelFilter, target, hostStatus, pages],
  );
  const selectTerminal = scope === "current" && !currentSessionId;

  useEffect(() => {
    const onVisibility = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, []);

  useEffect(() => {
    if (!active || !connected) {
      setLast(undefined);
      setSelected(undefined);
    }
  }, [active, connected]);

  useEffect(() => {
    if (!active || !connected || !visible || selectTerminal) return;
    let live = true;
    let pending: string | undefined;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      pending = crypto.randomUUID();
      try {
        const value = await unwrap(
          host.agentActivity({ requestId: pending, ...query }),
        );
        if (!live) return;
        setLast({ query, value });
        const working =
          value.running.length > 0 ||
          value.recent.some(
            ({ progress }) => progress?.job_state === "running",
          );
        timer = setTimeout(() => void poll(), working ? 1000 : 3000);
      } catch {
        if (live) setLast({ query });
      } finally {
        pending = undefined;
      }
    };
    timer = setTimeout(() => void poll(), 180);
    return () => {
      live = false;
      clearTimeout(timer);
      if (pending) void host.cancelAgentActivity(pending).catch(() => {});
    };
  }, [active, connected, query, reload, selectTerminal, visible]);

  if (!active) return null;

  const snapshot = connected && last?.query === query ? last.value : undefined;
  const unavailable = !connected || (last?.query === query && !last.value);
  const agents = new Map(
    (last?.value?.agents ?? []).map((agent) => [agent.agent_id, agent]),
  );
  const names = new Map(
    [...agents].map(([id, agent]) => [id, agent.display_name]),
  );
  for (const call of [
    ...(snapshot?.running ?? []),
    ...(snapshot?.recent ?? []),
  ]) {
    if (!names.has(call.agent_id)) names.set(call.agent_id, call.display_name);
  }
  const peers = new Map<string, string[]>();
  for (const [id, name] of names) {
    const group = peers.get(name);
    if (group) group.push(id);
    else peers.set(name, [id]);
  }
  const agentName = (id: string) => {
    const name = names.get(id);
    const matches = name ? peers.get(name) : undefined;
    const tag =
      matches && matches.length > 1
        ? distinctSuffix(
            id,
            matches.filter((peer) => peer !== id),
          )
        : undefined;
    return { name: name || shortId(id), tag };
  };
  const labels = new Map(sessions.map((entry) => [entry.session_id, entry]));
  const targetName = (id?: string) => {
    if (!id) return local("global");
    const entry = labels.get(id);
    return entry?.label || entry?.endpoint || entry?.session_ref || shortId(id);
  };
  const number = new Intl.NumberFormat(locale);
  const time = new Intl.DateTimeFormat(locale, {
    dateStyle: "short",
    timeStyle: "medium",
  });
  const milliseconds = new Intl.NumberFormat(locale, {
    style: "unit",
    unit: "millisecond",
  });
  const seconds = new Intl.NumberFormat(locale, {
    style: "unit",
    unit: "second",
    maximumFractionDigits: 1,
  });
  const duration = (ms: number) =>
    ms < 1000 ? milliseconds.format(ms) : seconds.format(ms / 1000);

  const setFilter = (change: () => void) => {
    change();
    setPaging(undefined);
  };
  const page = (key: keyof Cursors, cursor?: string) => {
    const next = { ...pages };
    if (cursor) next[key] = cursor;
    else delete next[key];
    setPaging({ target, pages: next });
  };
  const pageControls = (key: keyof Cursors, next?: string) => (
    <>
      {pages[key] && (
        <button type="button" onClick={() => page(key)}>
          {local("all")}
        </button>
      )}
      {next && (
        <button type="button" onClick={() => page(key, next)}>
          {local("more")}
        </button>
      )}
    </>
  );

  const running = [...(snapshot?.running ?? [])];
  const recent: AgentCall[] = [];
  for (const call of snapshot?.recent ?? []) {
    if (call.progress?.job_state === "running") running.push(call);
    else if (status !== "running") recent.push(call);
  }
  const selectedCall = snapshot
    ? [...snapshot.running, ...snapshot.recent].find(
        (call) => call.call_id === selected,
      )
    : undefined;
  // Transfer progress has no job timestamps. Measure from the linked call.
  const elapsed = (call: AgentCall) =>
    call.status !== "running" &&
    call.progress?.job_state === "running" &&
    snapshot
      ? Math.max(
          call.duration_ms,
          Date.parse(snapshot.observed_at) - Date.parse(call.started_at),
        )
      : call.duration_ms;

  const renderCalls = (rows: AgentCall[]) =>
    rows.length ? (
      <ul className="agent-activity-list">
        {rows.map((call) => {
          const agent = agentName(call.agent_id);
          const identity = agents.get(call.agent_id);
          const description = localizedActivityTool(call.tool_name, t);
          const id = call.session_id;
          const targetLabel = targetName(id);
          const details = summaryParts(call, local, number, [
            targetLabel,
            id ? labels.get(id)?.endpoint : undefined,
          ]);
          const job = call.progress?.job_state;
          const state =
            call.status === "running" ? call.status : (job ?? call.status);
          return (
            <li key={call.call_id}>
              <button
                type="button"
                className="agent-activity-row"
                aria-haspopup="dialog"
                onClick={() => setSelected(call.call_id)}
              >
                <span className="agent-activity-line">
                  <span className="agent-activity-identity">
                    {identity?.logo ? (
                      <img src={identity.logo} width={16} height={16} alt="" />
                    ) : (
                      <Icon name="terminal" />
                    )}
                    <strong title={agent.name}>{agent.name}</strong>
                    {agent.tag && (
                      <small className="agent-activity-tag" title={agent.tag}>
                        {agent.tag}
                      </small>
                    )}
                  </span>
                  <span
                    className="agent-activity-duration"
                    title={
                      state === "running" && call.status !== "running"
                        ? t("activitySidebar.sinceCall")
                        : undefined
                    }
                  >
                    {duration(elapsed(call))}
                  </span>
                </span>
                <span className="agent-activity-line">
                  <code title={call.tool_name}>{call.tool_name}</code>
                  <span
                    className="agent-activity-state"
                    data-state={state}
                    title={local(state)}
                  >
                    {local(state)}
                  </span>
                </span>
                {description !== call.tool_name && (
                  <span
                    className="agent-activity-description"
                    title={description}
                  >
                    {description}
                  </span>
                )}
                <span
                  className="agent-activity-summary"
                  title={[targetLabel, ...details].join(" · ")}
                >
                  {[targetLabel, ...details].join(" · ")}
                </span>
                {call.progress && (
                  <span className="agent-activity-progress">
                    {local("progress")} {progressText(call.progress, number)}
                    {state === "running" && !!call.progress.total_bytes && (
                      <progress
                        aria-label={local("progress")}
                        value={Math.min(
                          call.progress.bytes,
                          call.progress.total_bytes,
                        )}
                        max={call.progress.total_bytes}
                      />
                    )}
                  </span>
                )}
              </button>
            </li>
          );
        })}
      </ul>
    ) : (
      <p>{local("empty")}</p>
    );

  return (
    <div className="agent-activity-monitor">
      <div className="agent-activity-filters">
        <select
          className="agent-activity-scope"
          aria-label={t("activitySidebar.scope")}
          value={scope}
          onChange={(event) =>
            setFilter(() =>
              setScope(event.target.value === "all" ? "all" : "current"),
            )
          }
        >
          <option value="current">{t("activitySidebar.current")}</option>
          <option value="all">{t("activitySidebar.all")}</option>
        </select>
        <label>
          {local("agent")}
          <input
            list={datalist}
            value={agentId}
            maxLength={128}
            placeholder={local("all")}
            onChange={(event) =>
              setFilter(() => setAgentId(event.target.value))
            }
          />
        </label>
        <datalist id={datalist}>
          {[...agents.keys()].map((id) => {
            const { name, tag } = agentName(id);
            return (
              <option
                key={id}
                value={id}
                label={tag ? name + " " + tag : name}
              />
            );
          })}
        </datalist>
        <label>
          {local("status")}
          <select
            aria-label={local("status")}
            value={status ?? ""}
            onChange={(event) =>
              setFilter(() =>
                setStatus(
                  agentCallStatuses.find((item) => item === event.target.value),
                ),
              )
            }
          >
            <option value="">{local("all")}</option>
            {agentCallStatuses.map((item) => (
              <option key={item} value={item}>
                {local(item)}
              </option>
            ))}
          </select>
        </label>
        {scope === "all" && (
          <details className="agent-activity-target-filters">
            <summary>{t("activitySidebar.targetFilters")}</summary>
            <div>
              <label>
                {local("channel")}
                <input
                  value={channelId}
                  maxLength={512}
                  onChange={(event) =>
                    setFilter(() => setChannelId(event.target.value))
                  }
                />
              </label>
              <label>
                {local("session")}
                <input
                  value={sessionId}
                  maxLength={512}
                  onChange={(event) =>
                    setFilter(() => setSessionId(event.target.value))
                  }
                />
              </label>
            </div>
          </details>
        )}
      </div>
      <div className="agent-activity-scroll">
        {connected && selectTerminal ? (
          <p role="status">{local("no_terminal")}</p>
        ) : unavailable ? (
          <p role="status">
            {local("unavailable")}{" "}
            {connected && (
              <button
                type="button"
                onClick={() => {
                  setLast(undefined);
                  setReload((n) => n + 1);
                }}
              >
                {local("retry")}
              </button>
            )}
          </p>
        ) : !snapshot ? (
          <p role="status">{local("loading")}</p>
        ) : (
          <>
            <section className="agent-activity-running">
              <header>
                <h3>
                  {local("running")} ({number.format(running.length)})
                </h3>
                {pageControls("running_before", snapshot.running_next)}
              </header>
              {running.length > 0 && renderCalls(running)}
            </section>
            <section>
              <header>
                <h3>{local("recent")}</h3>
              </header>
              {renderCalls(recent)}
              <div className="agent-activity-page">
                {pageControls("recent_before", snapshot.recent_next)}
              </div>
            </section>
            <details className="agent-activity-channel-use">
              <summary>{local("channel_uses")}</summary>
              {snapshot.uses.length ? (
                <ul>
                  {snapshot.uses.map((use) => {
                    const agent = agentName(use.agent_id);
                    return (
                      <li
                        key={JSON.stringify([
                          use.agent_id,
                          use.channel_id,
                          use.session_id,
                        ])}
                      >
                        <span>
                          {agent.name}
                          {agent.tag ? " " + agent.tag : ""} ·{" "}
                          {targetName(use.session_id)}
                          {use.channel_id && (
                            <>
                              {" "}
                              · <code>{use.channel_id}</code>
                            </>
                          )}
                        </span>
                        <time dateTime={use.last_active_at}>
                          {time.format(new Date(use.last_active_at))}
                        </time>
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p>{local("empty")}</p>
              )}
              <div className="agent-activity-page">
                {pageControls("uses_before", snapshot.uses_next)}
              </div>
            </details>
          </>
        )}
      </div>
      {selectedCall && (
        <ActivityDetails
          call={selectedCall}
          name={agentName(selectedCall.agent_id).name}
          duration={duration(selectedCall.duration_ms)}
          elapsed={duration(elapsed(selectedCall))}
          number={number}
          locale={locale}
          local={local}
          t={t}
          onClose={() => setSelected(undefined)}
        />
      )}
    </div>
  );
}

function summaryParts(
  call: AgentCall,
  translate: Translate,
  number: Intl.NumberFormat,
  equivalentTargets: readonly (string | undefined)[] = [],
): string[] {
  const details = call.operation_details;
  const parts: string[] = [];
  for (const key of activityNumberDetails) {
    const value = details[key];
    if (value !== undefined)
      parts.push(translate(key) + " " + number.format(value));
  }
  for (const key of activityTextDetails) {
    const value = details[key];
    if (
      value === undefined ||
      (key === "device" && equivalentTargets.includes(value))
    )
      continue;
    const id = "value." + value;
    const label = translate(id);
    parts.push(translate(key) + " " + (label === prefix + id ? value : label));
  }
  return parts;
}

function progressText(
  progress: NonNullable<AgentCall["progress"]>,
  number: Intl.NumberFormat,
): string {
  const bytes = number.format(progress.bytes);
  return progress.total_bytes
    ? bytes + " / " + number.format(progress.total_bytes)
    : bytes;
}

function ActivityDetails({
  call,
  name,
  duration,
  elapsed,
  number,
  locale,
  local,
  t,
  onClose,
}: {
  call: AgentCall;
  name: string;
  duration: string;
  elapsed: string;
  number: Intl.NumberFormat;
  locale: string;
  local: Translate;
  t: Translate;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useId();
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  const time = new Intl.DateTimeFormat(locale, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    second: "2-digit",
    fractionalSecondDigits: 3,
  });
  const timestamp = (value: string): ReactNode => (
    <time dateTime={value} title={value}>
      {time.format(new Date(value))}
    </time>
  );
  const details = summaryParts(call, local, number);
  const rows: [string, ReactNode][] = [
    [local("agent"), name],
    [t("activitySidebar.agentId"), <code>{call.agent_id}</code>],
    [t("activitySidebar.callId"), <code>{call.call_id}</code>],
    [local("tool"), <code>{call.tool_name}</code>],
    [local("status"), local(call.status)],
    [t("activitySidebar.started"), timestamp(call.started_at)],
    [
      t("activitySidebar.finished"),
      call.finished_at ? timestamp(call.finished_at) : "—",
    ],
    [local("duration"), duration],
  ];
  if (call.channel_id)
    rows.push([t("activitySidebar.channelId"), <code>{call.channel_id}</code>]);
  if (call.session_id)
    rows.push([t("details.id"), <code>{call.session_id}</code>]);
  if (details.length)
    rows.push([
      local("summary"),
      <ul>
        {details.map((part) => (
          <li key={part}>{part}</li>
        ))}
      </ul>,
    ]);
  if (call.progress?.job_state)
    rows.push([local("job_state"), local(call.progress.job_state)]);
  if (call.progress)
    rows.push([local("progress"), progressText(call.progress, number)]);
  if (call.status !== "running" && call.progress?.job_state === "running")
    rows.push([t("activitySidebar.sinceCall"), elapsed]);
  return (
    <dialog
      ref={dialog}
      className="connection-dialog agent-activity-dialog"
      aria-labelledby={heading}
      onClose={onClose}
    >
      <h2 id={heading}>{t("activity.details")}</h2>
      <dl>
        {rows.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <footer>
        <button type="button" onClick={() => dialog.current?.close()}>
          {t("diagnostics.close")}
        </button>
      </footer>
    </dialog>
  );
}
