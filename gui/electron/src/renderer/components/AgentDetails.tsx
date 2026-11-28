import { useEffect, useId, useRef, useState } from "react";
import type { AgentAction, AgentReply, AgentRow } from "../../shared/agents";
import { host, unwrap } from "../host";

type Details = Exclude<AgentReply, AgentRow | null>;
export type AgentPopup =
  | { agent: AgentRow; details: Details | { kind: "error" } }
  | { details: { kind: "token" } };

const fields = new Set(["name", "endpoint", "transport", "auth", "variable"]);
const values = new Set([
  "redacted",
  "configured",
  "enabled",
  "disabled",
  "none",
  "bearer-env",
  "bearer-header",
  "headers",
]);

export function AgentDetails({
  popup,
  endpoint,
  t,
  busy,
  error,
  toast,
  onClose,
  onAction,
  onToast,
  onHostSettings,
}: {
  popup: AgentPopup;
  endpoint: string;
  t: (id: string) => string;
  busy: boolean;
  error?: string;
  toast?: string;
  onClose: () => void;
  onAction: (row: AgentRow, action: AgentAction, review?: string) => void;
  onToast: (id: string) => void;
  onHostSettings: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const id = useId();
  const [image, setImage] = useState<string>();
  const [credentialError, setCredentialError] = useState(false);
  const reveal = useRef(0);
  const { details } = popup;
  const agent = "agent" in popup ? popup.agent : undefined;
  const token = details.kind === "token";
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
    return () => {
      reveal.current++;
      if (token)
        void host.agentCredential({ endpoint, action: "hide" }).catch(() => {});
    };
  }, [endpoint, token]);

  async function changeCredential(action: "reveal" | "hide" | "copy") {
    setCredentialError(false);
    if (action === "hide") setImage(undefined);
    const revision = action === "copy" ? reveal.current : ++reveal.current;
    try {
      const url = await unwrap(host.agentCredential({ endpoint, action }));
      if (revision !== reveal.current) return;
      if (action === "reveal") setImage(url ?? undefined);
      if (action === "copy") onToast("agent.tokenCopied");
    } catch {
      if (revision === reveal.current) setCredentialError(true);
    }
  }

  const value = (content: string | null) =>
    content === null
      ? "—"
      : values.has(content)
        ? t("agent.value." + content)
        : content;
  const action = (kind: AgentAction, review?: string) => {
    if (agent) onAction(agent, kind, review);
  };
  const title =
    details.kind === "path"
      ? "agent.executablePath"
      : details.kind === "guide"
        ? "agent.guide"
        : details.kind === "conflict"
          ? "agent.resolve"
          : details.kind === "token"
            ? "agent.bearer"
            : details.kind === "confirm"
              ? "agent." + details.action
              : "activity.details";
  return (
    <dialog
      ref={dialog}
      className="connection-dialog agent-dialog"
      aria-labelledby={id}
      aria-busy={busy}
      onClose={onClose}
      onCancel={(event) => {
        if (busy) event.preventDefault();
      }}
    >
      <h2 id={id}>
        {agent && agent.name + " · "}
        {t(title)}
      </h2>
      {details.kind === "token" && (
        <>
          <p>{t("agent.reveal")}</p>
          <div className="agent-credential" data-revealed={!!image}>
            {image ? (
              <img
                src={image}
                alt={t("agent.bearer")}
                onError={() => {
                  setImage(undefined);
                  setCredentialError(true);
                }}
              />
            ) : (
              <code>••••••••</code>
            )}
          </div>
          <div className="agent-dialog-actions">
            <button
              onClick={() => void changeCredential(image ? "hide" : "reveal")}
            >
              {t(image ? "agent.hide" : "agent.show")}
            </button>
            <button onClick={() => void changeCredential("copy")}>
              {t("agent.copy")}
            </button>
          </div>
        </>
      )}
      {details.kind === "path" &&
        (details.path ? (
          <>
            <pre>{details.path}</pre>
            <div className="agent-dialog-actions">
              <button disabled={busy} onClick={() => action("copyPath")}>
                {t("agent.copyPath")}
              </button>
              <button disabled={busy} onClick={() => action("openPath")}>
                {t("agent.openFolder")}
              </button>
            </div>
          </>
        ) : (
          <>
            <p>{t("agent.absentHint")}</p>
            <button disabled={busy} onClick={() => action("retry")}>
              {t("agent.retry")}
            </button>
          </>
        ))}
      {details.kind === "guide" && (
        <>
          <p>{t("agent.guideReason." + details.reason)}</p>
          {details.file && (
            <>
              <p>{t("agent.guideMerge")}</p>
              <pre>{details.file}</pre>
            </>
          )}
          {details.config && <pre>{details.config}</pre>}
          {details.variable && (
            <p>
              {t("agent.guideCredential")} <code>{details.variable}</code>
            </p>
          )}
          {details.verify && (
            <p>
              {t("agent.guideVerify")} <code>{details.verify}</code>
            </p>
          )}
          <div className="agent-dialog-actions">
            {details.config && (
              <button disabled={busy} onClick={() => action("copyGuide")}>
                {t("agent.copyConfig")}
              </button>
            )}
            {details.file && (
              <button disabled={busy} onClick={() => action("openGuide")}>
                {t("agent.openFolder")}
              </button>
            )}
            <button disabled={busy} onClick={() => action("guideDocs")}>
              {t("welcome.documentation")}
            </button>
          </div>
        </>
      )}
      {details.kind === "conflict" && (
        <>
          {details.differences.length ? (
            <>
              <div className="agent-difference-scroll">
                <table className="agent-differences">
                  <thead>
                    <tr>
                      <th>{t("agent.field")}</th>
                      <th>{t("agent.currentConfig")}</th>
                      <th>{t("agent.targetConfig")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {details.differences.map((item) => (
                      <tr key={item.field} data-changed={item.changed}>
                        <th scope="row">
                          {fields.has(item.field) ? (
                            t("agent.field." + item.field)
                          ) : (
                            <code>{item.field}</code>
                          )}
                        </th>
                        <td>{value(item.current)}</td>
                        <td>{value(item.target)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p>
                {t(
                  details.review
                    ? "agent.replaceHint"
                    : details.requiresCredential
                      ? "agent.reason.credential"
                      : "agent.keepHint",
                )}
              </p>
              {details.review &&
                details.differences.some(
                  (field) => field.field === "variable" && field.target,
                ) && <p>{t("agent.persist")}</p>}
              {details.review && (
                <button
                  disabled={busy}
                  onClick={() => action("replace", details.review)}
                >
                  {t("agent.replace")}
                </button>
              )}
              {details.requiresCredential && (
                <button disabled={busy} onClick={onHostSettings}>
                  {t("host.settings")}
                </button>
              )}
            </>
          ) : (
            <>
              <p>{t("agent.reason.status")}</p>
              <button disabled={busy} onClick={() => action("retry")}>
                {t("agent.retry")}
              </button>
            </>
          )}
        </>
      )}
      {details.kind === "confirm" && (
        <>
          <p>
            <code>{endpoint}</code>
          </p>
          {details.action === "register" && <p>{t("agent.grant")}</p>}
          {details.variable && (
            <>
              <p>{t("agent.persist")}</p>
              <code>{details.variable}</code>
            </>
          )}
          {details.header && <p>{t("agent.header")}</p>}
          {details.action === "remove" && <p>{t("agent.confirmRemove")}</p>}
          {details.startsOtherServers && <p>{t("agent.checkAll")}</p>}
          <button
            disabled={busy}
            onClick={() => action(details.action, details.review)}
          >
            {t(title)}
          </button>
        </>
      )}
      {details.kind === "error" && (
        <>
          <p>
            {t(
              error ??
                (agent?.failure
                  ? "agent.reason." + agent.failure
                  : "agent.error"),
            )}
          </p>
          <button disabled={busy} onClick={() => action("retry")}>
            {t("agent.retry")}
          </button>
          {error === "agent.reason.path" && (
            <button disabled={busy} onClick={() => action("choose")}>
              {t("agent.changePath")}
            </button>
          )}
        </>
      )}
      {(credentialError || (error && details.kind !== "error")) && (
        <p role="alert">{t(error ?? "agent.error")}</p>
      )}
      {busy && <p role="status">{t("agent.working")}</p>}
      <footer className="agent-dialog-actions">
        <button disabled={busy} onClick={onClose}>
          {t(details.kind === "conflict" ? "agent.keep" : "diagnostics.close")}
        </button>
      </footer>
      {toast && (
        <div className="notice agent-toast" role="status">
          {t(toast)}
        </div>
      )}
    </dialog>
  );
}
