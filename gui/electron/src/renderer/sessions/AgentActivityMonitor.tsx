import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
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
import { host, unwrap } from "../host";
import { Icon } from "../components/Icon";

type Cursors = Pick<
  AgentActivityRequest,
  "running_before" | "recent_before" | "uses_before"
>;
type Translate = (id: string) => string;
const prefix = "activityMonitor.";

/** Observe a Host only while the monitor is mounted and the window is visible. */
export function AgentActivityMonitor({
  connected,
  currentSessionId,
  locale,
  t,
}: {
  connected: boolean;
  currentSessionId?: string;
  locale: string;
  t: Translate;
}) {
  const [scope, setScope] = useState<"all" | "current">("all");
  const [agentId, setAgentId] = useState("");
  const [channelId, setChannelId] = useState("");
  const [sessionId, setSessionId] = useState("");
  const [status, setStatus] = useState<AgentCallStatus>();
  const [pages, setPages] = useState<Cursors>({});
  const [reload, setReload] = useState(0);
  const [visible, setVisible] = useState(() => !document.hidden);
  const [last, setLast] = useState<{
    query: Omit<AgentActivityRequest, "requestId">;
    value?: AgentActivitySnapshot;
  }>();
  const datalist = useId();
  const local = (id: string) => t(prefix + id);
  const target = scope === "current" ? currentSessionId : sessionId.trim();
  const channelFilter = scope === "all" ? channelId.trim() : "";
  const query = useMemo<Omit<AgentActivityRequest, "requestId">>(
    () => ({
      ...(agentId.trim() ? { agent_id: agentId.trim() } : {}),
      ...(channelFilter ? { channel_id: channelFilter } : {}),
      ...(target ? { session_id: target } : {}),
      ...(status ? { status } : {}),
      ...pages,
    }),
    [agentId, channelFilter, target, status, pages],
  );
  const selectTerminal = scope === "current" && !currentSessionId;

  useEffect(() => {
    const onVisibility = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, []);

  useEffect(() => {
    if (!connected || !visible || selectTerminal) return;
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
  }, [connected, query, reload, selectTerminal, visible]);

  const snapshot = connected && last?.query === query ? last.value : undefined;
  const unavailable = !connected || (last?.query === query && !last.value);
  const agents = new Map(
    (last?.value?.agents ?? []).map((agent) => [agent.agent_id, agent]),
  );
  const number = new Intl.NumberFormat(locale);
  const time = new Intl.DateTimeFormat(locale, {
    dateStyle: "short",
    timeStyle: "medium",
  });
  const setFilter = (change: () => void) => {
    change();
    setPages({});
  };
  const page = (key: keyof Cursors, cursor?: string) => {
    setPages((previous) => {
      const next = { ...previous };
      if (cursor) next[key] = cursor;
      else delete next[key];
      return next;
    });
  };
  const listHeader = (label: string, key: keyof Cursors, next?: string) => (
    <header>
      <h3>{local(label)}</h3>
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
    </header>
  );
  const renderCalls = (rows: AgentCall[]) =>
    rows.length ? (
      <div className="activity-table-scroll">
        <table>
          <thead>
            <tr>
              {[
                "agent",
                "tool",
                "channel",
                "session",
                "summary",
                "status",
                "duration",
              ].map((id) => (
                <th scope="col" key={id}>
                  {local(id)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((call) => {
              const identity = agents.get(call.agent_id);
              const description = localizedActivityTool(call.tool_name, t);
              return (
                <tr key={call.call_id}>
                  <td>
                    <span className="agent-activity-identity">
                      {identity?.logo ? (
                        <img
                          src={identity.logo}
                          width={16}
                          height={16}
                          alt=""
                        />
                      ) : (
                        <Icon name="terminal" />
                      )}
                      {identity?.display_name ?? call.display_name}
                    </span>
                    <code>{call.agent_id}</code>
                  </td>
                  <td>
                    <code>{call.tool_name}</code>
                    {description !== call.tool_name && <div>{description}</div>}
                  </td>
                  <td>
                    {call.channel_id ? (
                      <code>{call.channel_id}</code>
                    ) : (
                      local("global")
                    )}
                  </td>
                  <td>
                    {call.session_id ? <code>{call.session_id}</code> : "—"}
                  </td>
                  <td>
                    <OperationSummary
                      call={call}
                      translate={local}
                      number={number}
                    />
                  </td>
                  <td>{local(call.status)}</td>
                  <td>{number.format(call.duration_ms / 1000)} s</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    ) : (
      <p>{local("empty")}</p>
    );

  return (
    <div className="session-activity agent-activity-monitor">
      <div className="agent-activity-filters">
        <button
          type="button"
          aria-pressed={scope === "all"}
          onClick={() => setFilter(() => setScope("all"))}
        >
          {local("all")}
        </button>
        <button
          type="button"
          aria-pressed={scope === "current"}
          onClick={() => setFilter(() => setScope("current"))}
        >
          {local("current")}
        </button>
        <label>
          {local("agent")}
          <input
            list={datalist}
            value={agentId}
            maxLength={128}
            onChange={(event) =>
              setFilter(() => setAgentId(event.target.value))
            }
          />
        </label>
        <datalist id={datalist}>
          {[...agents.values()].map((agent) => (
            <option key={agent.agent_id} value={agent.agent_id}>
              {agent.display_name}
            </option>
          ))}
        </datalist>
        {scope === "all" && (
          <>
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
          </>
        )}
        <label>
          {local("status")}
          <select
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
      </div>
      {selectTerminal ? (
        <p>{local("no_terminal")}</p>
      ) : unavailable ? (
        <p role="status">
          {local("unavailable")}{" "}
          {connected && (
            <button type="button" onClick={() => setReload((n) => n + 1)}>
              {local("retry")}
            </button>
          )}
        </p>
      ) : !snapshot ? (
        <p role="status">{local("loading")}</p>
      ) : (
        <>
          <section>
            {listHeader(
              "running_calls",
              "running_before",
              snapshot.running_next,
            )}
            {renderCalls(snapshot.running)}
          </section>
          <section>
            {listHeader("recent_calls", "recent_before", snapshot.recent_next)}
            {renderCalls(snapshot.recent)}
          </section>
          <section>
            {listHeader("channel_uses", "uses_before", snapshot.uses_next)}
            {snapshot.uses.length ? (
              <div className="activity-table-scroll">
                <table>
                  <thead>
                    <tr>
                      {["agent", "channel", "last_active"].map((id) => (
                        <th key={id} scope="col">
                          {local(id)}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {snapshot.uses.map((use) => (
                      <tr key={use.agent_id + "/" + use.channel_id}>
                        <td>
                          {agents.get(use.agent_id)?.display_name ??
                            use.agent_id}
                        </td>
                        <td>
                          <code>{use.channel_id}</code>
                        </td>
                        <td>{time.format(new Date(use.last_active_at))}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <p>{local("empty")}</p>
            )}
          </section>
        </>
      )}
    </div>
  );
}

function OperationSummary({
  call,
  translate,
  number,
}: {
  call: AgentCall;
  translate: Translate;
  number: Intl.NumberFormat;
}) {
  const details = call.operation_details;
  const rows: ReactNode[] = [];
  for (const key of activityTextDetails) {
    const value = details[key];
    if (value === undefined) continue;
    const id = "value." + value;
    const label = translate(id);
    rows.push(
      <div key={key}>
        {translate(key)} {label === prefix + id ? value : label}
      </div>,
    );
  }
  for (const key of activityNumberDetails) {
    const value = details[key];
    if (value !== undefined)
      rows.push(
        <div key={key}>
          {translate(key)} {number.format(value)}
        </div>,
      );
  }
  const p = call.progress;
  if (p) {
    if (p.job_state)
      rows.push(
        <div key="job">
          {translate("job_state")} {translate(p.job_state)}
        </div>,
      );
    rows.push(
      <div key="progress">
        {translate("progress")} {number.format(p.bytes)}
        {p.total_bytes ? (
          <>
            {" "}
            / {number.format(p.total_bytes)} (
            {number.format(Math.min(100, (100 * p.bytes) / p.total_bytes))}%)
          </>
        ) : null}
      </div>,
    );
  }
  return rows.length ? rows : "—";
}
