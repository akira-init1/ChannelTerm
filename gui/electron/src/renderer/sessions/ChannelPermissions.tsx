import { useEffect, useState } from "react";
import { host, unwrap } from "../host";
import type { AgentPermission } from "../../shared/agents";
import type {
  ChannelGrantIntent,
  ChannelGrantView,
  GrantSubject,
  LoginMode,
} from "../../shared/channel-grants";
import { clientErrorMessageId } from "../../shared/host-recovery";

type Translate = (key: string) => string;

export function ChannelPermissions({
  endpoint,
  id,
  t,
}: {
  endpoint: string;
  id: string;
  t: Translate;
}) {
  const [open, setOpen] = useState(false);
  const [agents, setAgents] = useState<AgentPermission[]>([]);
  const [agent, select] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    if (!open) return;
    let current = true;
    unwrap(host.agentPermissions(endpoint))
      .then((rows) => {
        if (current) {
          setAgents(rows.filter((row) => row.credential_status === "active"));
          setError("");
        }
      })
      .catch((e) => {
        if (current) setError(clientErrorMessageId(e));
      });
    return () => {
      current = false;
    };
  }, [endpoint, open]);
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{t("grants.title")}</summary>
      {open && (
        <>
          <label>
            {t("activity.agent")}{" "}
            <select
              aria-label={t("activity.agent")}
              value={agent}
              onChange={(e) => select(e.target.value)}
            >
              <option value="">—</option>
              {agents.map((a) => (
                <option key={a.agent_id} value={a.agent_id}>
                  {a.display_name} · {a.agent_id}
                </option>
              ))}
            </select>
          </label>
          {error && <p role="alert">{t(error)}</p>}
          {agent && (
            <GrantEditor
              key={agent}
              subject={{ endpoint, channel_id: id, agent_id: agent }}
              t={t}
            />
          )}
        </>
      )}
    </details>
  );
}

function GrantEditor({ subject, t }: { subject: GrantSubject; t: Translate }) {
  const [view, setView] = useState<ChannelGrantView>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [revision, refresh] = useState(0);
  const [life, setLife] = useState<"temporary" | "persistent">("temporary");
  const [op, setOp] = useState("terminal.read");
  const { endpoint, channel_id, agent_id } = subject;
  useEffect(() => {
    let current = true;
    setView(undefined);
    unwrap(
      host.channelGrants({ action: "inspect", endpoint, channel_id, agent_id }),
    )
      .then((v) => {
        if (current) {
          setView(v);
          setError("");
        }
      })
      .catch((e) => {
        if (current) setError(clientErrorMessageId(e));
      });
    return () => {
      current = false;
    };
  }, [endpoint, channel_id, agent_id, revision]);
  async function apply(request: ChannelGrantIntent) {
    setPending(true);
    try {
      setView(await unwrap(host.channelGrants(request)));
      setError("");
    } catch (e) {
      setError(clientErrorMessageId(e));
      setView(undefined);
    } finally {
      setPending(false);
    }
  }
  const update = (
    <button
      type="button"
      disabled={pending}
      onClick={() => refresh((n) => n + 1)}
    >
      {t("grants.refresh")}
    </button>
  );
  if (!view)
    return (
      <>
        {error && <p role="alert">{t(error)}</p>}
        {update}
      </>
    );
  const reviewed = {
    ...subject,
    executor_id: view.executor_id,
    credential_generation: view.credential_generation,
  };
  const file = op.startsWith("file.");
  return (
    <fieldset disabled={pending}>
      <legend>{view.channel.endpoint}</legend>
      {update}
      <dl>
        <dt>{t("grants.temporary")}</dt>
        <dd>{view.temporary.join(", ") || "—"}</dd>
        <dt>{t("grants.persistent")}</dt>
        <dd>
          {view.persistent.join(", ") || "—"} {view.persistent_root}{" "}
          {view.persistent_executor}
        </dd>
        <dt>{t("grants.effective")}</dt>
        <dd>{view.effective.join(", ") || "—"}</dd>
        {view.stopping_transfers.length > 0 && (
          <>
            <dt>{t("grants.stopping")}</dt>
            <dd>{view.stopping_transfers.join(", ")}</dd>
          </>
        )}
      </dl>
      <label>
        {t("grants.lifetime")}{" "}
        <select
          value={life}
          onChange={(e) => setLife(e.target.value as typeof life)}
        >
          <option value="temporary">{t("grants.temporary")}</option>
          <option
            value="persistent"
            disabled={!(view.executor_id && view.channel.backend === "ssh")}
          >
            {t("grants.persistent")}
          </option>
        </select>
      </label>
      <label>
        {t("grants.operation")}{" "}
        <select value={op} onChange={(e) => setOp(e.target.value)}>
          {view.supported.map((x) => (
            <option key={x}>{x}</option>
          ))}
        </select>
      </label>
      {file && (
        <p>
          {t("grants.root")} <code>{view.root || "—"}</code>
        </p>
      )}
      {view.channel.ssh_host_key && (
        <p>
          {view.channel.endpoint}:{view.channel.ssh_port} ·{" "}
          <code>{view.channel.ssh_host_key}</code>
        </p>
      )}
      <button
        type="button"
        disabled={
          (life === "temporary" && !view.registration_generation) ||
          (file && !view.root) ||
          (life === "persistent" && !view.channel.ssh_host_key)
        }
        onClick={() =>
          void apply({
            ...reviewed,
            action: "grant",
            lifetime: life,
            operation: op,
            target: view.channel,
            ...(file ? { root: view.root } : {}),
            ...(life === "temporary"
              ? { registration_generation: view.registration_generation }
              : {}),
          })
        }
      >
        {t("grants.allow")}
      </button>
      <button
        type="button"
        disabled={!view[life].includes(op)}
        onClick={() =>
          void apply({
            ...reviewed,
            action: "revoke",
            lifetime: life,
            operation: op,
            ...(life === "temporary" && view.registration_generation
              ? { registration_generation: view.registration_generation }
              : {}),
          })
        }
      >
        {t("grants.withdraw")}
      </button>
      <button
        type="button"
        onClick={() =>
          void apply({
            ...reviewed,
            action: "revoke",
            lifetime: "all",
            operation: op,
          })
        }
      >
        {t("grants.withdrawOperation")}
      </button>
      <button
        type="button"
        onClick={() =>
          void apply({
            ...reviewed,
            action: "revoke",
            lifetime: "all",
            operation: "all",
          })
        }
      >
        {t("grants.withdrawAll")}
      </button>
      {view.channel.backend === "ssh" && (
        <LoginEditor
          key={JSON.stringify([view.login_mode, view.login])}
          view={view}
          t={t}
          save={(mode, login) =>
            void apply({ ...reviewed, action: "login", mode, login })
          }
        />
      )}
    </fieldset>
  );
}

function LoginEditor({
  view,
  t,
  save,
}: {
  view: ChannelGrantView;
  t: Translate;
  save: (mode: LoginMode, settings?: ChannelGrantView["login"]) => void;
}) {
  const [mode, setMode] = useState(view.login_mode);
  const [key, setKey] = useState(view.login?.private_key ?? "");
  const [trust, setTrust] = useState(view.login?.known_hosts ?? "");
  const [pin, setPin] = useState(view.login?.client_key ?? "");
  return (
    <fieldset>
      <legend>
        {t("grants.login")} · {view.login_mode}
      </legend>
      <select
        aria-label={t("grants.login")}
        value={mode}
        onChange={(e) => setMode(e.target.value as LoginMode)}
      >
        {["manual", "on-demand", "persistent"].map((m) => (
          <option key={m} disabled={m === "persistent" && !view.executor_id}>
            {m}
          </option>
        ))}
      </select>
      {mode !== "manual" && (
        <>
          <label>
            {t("grants.key")}{" "}
            <input value={key} onChange={(e) => setKey(e.target.value)} />
          </label>
          <label>
            known_hosts{" "}
            <input value={trust} onChange={(e) => setTrust(e.target.value)} />
          </label>
          <label>
            {t("grants.pin")}{" "}
            <input value={pin} onChange={(e) => setPin(e.target.value)} />
          </label>
        </>
      )}
      <button
        type="button"
        disabled={
          mode !== "manual" &&
          !(
            key &&
            trust &&
            pin &&
            view.channel.ssh_host_key &&
            view.channel.ssh_port
          )
        }
        onClick={() =>
          save(
            mode,
            mode === "manual"
              ? undefined
              : {
                  endpoint: view.channel.endpoint,
                  port: view.channel.ssh_port!,
                  host_key: view.channel.ssh_host_key!,
                  private_key: key,
                  known_hosts: trust,
                  client_key: pin,
                },
          )
        }
      >
        {t("grants.saveLogin")}
      </button>
    </fieldset>
  );
}
