import { useEffect, useState } from "react";
import { permissionError } from "./AgentPermissions";
import type { AgentIdentityRequest, AgentSnapshot } from "../../shared/agents";
import { host, unwrap } from "../host";

export function AgentIdentities({
  snapshot,
  t,
  refresh,
  onPermissions,
  revision,
}: {
  onPermissions: (id: string) => void;
  revision: number;
  snapshot: AgentSnapshot;
  t: (id: string) => string;
  refresh: () => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [product, setProduct] = useState("");
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState<AgentIdentityRequest>();
  const [message, setMessage] = useState("");
  const [permissions, setPermissions] = useState(new Map<string, boolean>());
  const [permissionIssue, setPermissionIssue] = useState("");
  useEffect(() => {
    let active = true;
    setPermissionIssue("");
    setPermissions(new Map());
    unwrap(host.agentPermissions(snapshot.endpoint))
      .then((rows) => {
        if (active)
          setPermissions(
            new Map(rows.map((a) => [a.agent_id, a.write_allowed])),
          );
      })
      .catch((e) => {
        if (active) setPermissionIssue(permissionError(e));
      });
    return () => {
      active = false;
    };
  }, [snapshot, revision]);
  async function apply(q: AgentIdentityRequest) {
    if (busy) return;
    setBusy(true);
    setReview(undefined);
    setMessage("");
    try {
      const value = await unwrap(
        host.agentIdentity({ endpoint: snapshot.endpoint, request: q }),
      );
      if (value === "") return;
      if (value) setMessage(value);
      else if (q.action === "rotate") setMessage(t("agent.updateCredential"));
      await refresh();
    } catch {
      setMessage(t("agent.error"));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section aria-busy={busy} aria-labelledby="agent-identities-heading">
      <h2 id="agent-identities-heading">{t("agent.identities")}</h2>
      <form
        className="agent-controls"
        onSubmit={(e) => {
          e.preventDefault();
          if (!snapshot.agents.some((agent) => agent.id === product)) return;
          void apply({
            action: "add",
            agent_type: product,
            display_name: name,
          });
        }}
      >
        <label>
          {t("agent.product")}{" "}
          <input
            list="agent-products"
            value={product}
            maxLength={64}
            pattern="[a-z0-9][a-z0-9_\-]{0,63}"
            required
            onChange={(e) => setProduct(e.target.value)}
          />
        </label>
        <datalist id="agent-products">
          {snapshot.agents.map((a) => (
            <option key={a.id} value={a.id} />
          ))}
        </datalist>
        <label>
          {t("agent.displayName")}{" "}
          <input
            required
            value={name}
            maxLength={128}
            onChange={(e) => setName(e.target.value)}
          />
        </label>
        <button
          disabled={
            busy ||
            !snapshot.agents.some((agent) => agent.id === product) ||
            !name.trim()
          }
          type="submit"
        >
          {t("agent.addIdentity")}
        </button>
      </form>
      {permissionIssue && <p role="status">{t(permissionIssue)}</p>}
      <ul>
        {snapshot.identities?.map((a) => (
          <li key={a.agent_id}>
            <div>
              <strong>{a.display_name}</strong> ·{" "}
              {a.agent_type === "private"
                ? t("agent.handoff.type")
                : a.agent_type}{" "}
              · {t("agent." + a.credential_status)}
              {a.agent_type === "private" &&
                " · " + t("agent.handoff.unverified")}
              <br />
              <code>{a.agent_id}</code>
              {permissions.has(a.agent_id) && (
                <>
                  {" "}
                  ·{" "}
                  {a.credential_status === "revoked" && (
                    <>{t("permission.saved")} · </>
                  )}
                  {t(
                    permissions.get(a.agent_id)
                      ? "permission.write"
                      : "permission.read",
                  )}
                </>
              )}
            </div>
            <div className="agent-actions">
              <button
                disabled={busy || !permissions.has(a.agent_id)}
                onClick={() => onPermissions(a.agent_id)}
              >
                {t("permission.title")}
              </button>
              {a.agent_type !== "private" && (
                <button
                  disabled={busy}
                  onClick={() =>
                    void apply({ action: "select", agent_id: a.agent_id })
                  }
                >
                  {t("agent.selectIdentity")}
                </button>
              )}
              <button
                disabled={busy}
                onClick={() =>
                  void apply({ action: "template", agent_id: a.agent_id })
                }
              >
                {t("agent.guide")}
              </button>
              <button
                disabled={busy}
                onClick={() =>
                  setReview({
                    action: "rename",
                    agent_id: a.agent_id,
                    display_name: a.display_name,
                  })
                }
              >
                {t("agent.rename")}
              </button>
              {(["rotate", "revoke", "remove"] as const).map((action) => (
                <button
                  key={action}
                  disabled={busy}
                  onClick={() => setReview({ action, agent_id: a.agent_id })}
                >
                  {t("agent." + action + "Identity")}
                </button>
              ))}
            </div>
          </li>
        ))}
      </ul>
      {review && (
        <div className="notice">
          <code>{"agent_id" in review && review.agent_id}</code> ·{" "}
          {t(
            review.action === "rename"
              ? "agent.rename"
              : "agent." + review.action + "Identity",
          )}{" "}
          {review.action === "rename" && (
            <input
              aria-label={t("agent.displayName")}
              value={review.display_name}
              maxLength={128}
              onChange={(event) =>
                setReview({ ...review, display_name: event.target.value })
              }
            />
          )}
          <button
            disabled={review.action === "rename" && !review.display_name.trim()}
            onClick={() => void apply(review)}
          >
            {t("agent.confirm")}
          </button>
          <button onClick={() => setReview(undefined)}>
            {t("diagnostics.close")}
          </button>
        </div>
      )}
      {message && <pre role="status">{message}</pre>}
    </section>
  );
}
