import { useEffect, useId, useRef, useState } from "react";
import {
  agentConfig,
  agentConfigFormats,
  validAgentHandoffName,
  type AgentConfigFormat,
  type AgentHandoffRequest,
} from "../../shared/agent-handoff";
import type { AgentIdentity } from "../../shared/agents";
import { host, unwrap } from "../host";

export function AgentHandoff({
  endpoint,
  canManage,
  t,
  onClose,
  onIssued,
  onIssueError,
}: {
  endpoint: string;
  canManage: boolean;
  t: (id: string) => string;
  onClose: () => void;
  onIssued: (identity: AgentIdentity) => void;
  onIssueError: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const live = useRef(false);
  const held = useRef<string>(undefined);
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState("");
  const [format, setFormat] = useState<AgentConfigFormat>("JSON");
  const [issued, setIssued] = useState<AgentIdentity>();
  const [confirmClose, setConfirmClose] = useState(false);
  const [issueFailed, setIssueFailed] = useState(false);
  const [feedback, setFeedback] = useState<{ id: string; error?: boolean }>();
  const validName = validAgentHandoffName(name);

  useEffect(() => {
    live.current = true;
    if (!dialog.current?.open) dialog.current?.showModal();
    return () => {
      live.current = false;
      if (held.current) {
        void host.agentHandoff({ action: "dismiss", handoff: held.current });
        held.current = undefined;
      }
    };
  }, []);

  async function apply(request: AgentHandoffRequest, success?: string) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setFeedback(undefined);
    try {
      const reply = await unwrap(host.agentHandoff(request));
      if (!live.current) {
        if (reply.kind === "issued")
          void host.agentHandoff({ action: "dismiss", handoff: reply.handoff });
        return;
      }
      if (reply.kind === "issued") {
        held.current = reply.handoff;
        setIssued(reply.identity);
        onIssued(reply.identity);
      } else if (success && reply.completed) setFeedback({ id: success });
    } catch {
      if (!live.current) return;
      if (request.action === "issue") {
        setIssueFailed(true);
        setFeedback({ id: "agent.handoff.issueError", error: true });
        onIssueError();
      } else setFeedback({ id: "agent.handoff.deliveryError", error: true });
    } finally {
      pending.current = false;
      if (live.current) setBusy(false);
    }
  }

  function deliver(
    action: "copyToken" | "copyConfig" | "saveConfig",
    success?: string,
  ) {
    const handoff = held.current;
    if (!handoff) return;
    void apply(
      action === "copyConfig" || action === "saveConfig"
        ? { action, handoff, format }
        : { action, handoff },
      success,
    );
  }

  function requestClose() {
    if (pending.current) return;
    if (issued) {
      setConfirmClose(true);
    } else closeDialog();
  }

  function closeDialog() {
    dialog.current?.close();
    onClose();
  }

  return (
    <dialog
      ref={dialog}
      className="connection-dialog agent-dialog agent-handoff"
      aria-labelledby={title}
      aria-busy={busy}
      onCancel={(event) => {
        event.preventDefault();
        if (confirmClose) setConfirmClose(false);
        else requestClose();
      }}
    >
      <h2 id={title}>{t("agent.handoff.title")}</h2>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!issued && !issueFailed && canManage && validName)
            void apply({ action: "issue", endpoint, name: name.trim() });
        }}
      >
        <label>
          {t("agent.displayName")}
          <input
            value={issued?.display_name ?? name}
            required
            maxLength={128}
            readOnly={!!issued}
            disabled={busy || issueFailed}
            aria-invalid={!issued && !!name && !validName}
            autoFocus
            onChange={(event) => setName(event.target.value)}
          />
          {!issued && !!name && !validName && (
            <span>{t("agent.handoff.invalidName")}</span>
          )}
        </label>
        <div>
          <p>{t("agent.handoff.endpoint")}</p>
          <div className="agent-handoff-endpoint">
            <code>{endpoint || "—"}</code>
            <button
              type="button"
              disabled={busy || !endpoint || confirmClose}
              onClick={() =>
                void apply(
                  { action: "copyEndpoint", endpoint },
                  "agent.handoff.endpointCopied",
                )
              }
            >
              {t("agent.handoff.copyEndpoint")}
            </button>
          </div>
          <p className="agent-note">{t("agent.handoff.remote")}</p>
        </div>
        <div className="agent-handoff-auth">
          <strong>{t("agent.handoff.bearer")}</strong>
          <span>{t(issued ? "agent.active" : "agent.handoff.automatic")}</span>
        </div>
        <fieldset disabled={confirmClose}>
          <legend>{t("agent.handoff.format")}</legend>
          {agentConfigFormats.map((choice) => (
            <button
              key={choice}
              type="button"
              aria-pressed={choice === format}
              onClick={() => {
                setFormat(choice);
                setFeedback(undefined);
              }}
            >
              {choice}
            </button>
          ))}
        </fieldset>
        <figure>
          <figcaption>{t("agent.handoff.preview")}</figcaption>
          <pre tabIndex={0}>{agentConfig(endpoint, format)}</pre>
        </figure>
        <p className="agent-note">{t("agent.handoff.generic")}</p>
        {issued ? (
          <>
            <p role="status">{t("agent.handoff.created")}</p>
            <div className="agent-actions">
              <button
                type="button"
                disabled={busy || confirmClose}
                onClick={() =>
                  deliver("copyToken", "agent.handoff.tokenCopied")
                }
              >
                {t("agent.handoff.copyToken")}
              </button>
              <button
                type="button"
                disabled={busy || confirmClose}
                onClick={() => deliver("copyConfig", "agent.configCopied")}
              >
                {t("agent.copyConfig")}
              </button>
              <button
                type="button"
                disabled={busy || confirmClose}
                onClick={() => deliver("saveConfig", "agent.handoff.saved")}
              >
                {t("agent.handoff.save")}
              </button>
            </div>
          </>
        ) : (
          !canManage && <p role="status">{t("agent.handoff.requiresHost")}</p>
        )}
        {feedback && (
          <p role={feedback.error ? "alert" : "status"}>{t(feedback.id)}</p>
        )}
        {confirmClose && (
          <p className="notice" role="alert">
            {t("agent.handoff.closeWarning")}
          </p>
        )}
        <footer>
          {confirmClose ? (
            <>
              <button
                type="button"
                autoFocus
                onClick={() => setConfirmClose(false)}
              >
                {t("agent.handoff.keepOpen")}
              </button>
              <button type="button" onClick={closeDialog}>
                {t("agent.handoff.closeAnyway")}
              </button>
            </>
          ) : (
            <>
              <button type="button" disabled={busy} onClick={requestClose}>
                {t("diagnostics.close")}
              </button>
              {!issued && (
                <button
                  className="primary"
                  type="submit"
                  disabled={!canManage || !validName || busy || issueFailed}
                >
                  {t("agent.handoff.create")}
                </button>
              )}
            </>
          )}
        </footer>
      </form>
    </dialog>
  );
}
