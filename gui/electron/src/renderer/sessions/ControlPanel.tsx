import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { SessionSummary } from "../../shared/api";
import {
  controlResultMessage,
  type ControlRequest,
} from "../../shared/control";
import { host, unwrap } from "../host";
import { OperationSource } from "../components/OperationSource";

interface Captured {
  endpoint: string;
  label: string;
  request: ControlRequest;
}

/** Keep control mutations tied to their observed target. Only result queries reuse the captured proof. */
export function ControlPanel({
  current,
  endpoint,
  management,
  details,
  onSuccess,
  locale,
  confirmTakeover,
  waitSeconds,
  connected,
  t,
  refresh,
  pauseInput,
}: {
  current?: SessionSummary;
  endpoint?: string;
  management: boolean;
  details: HTMLElement | null;
  onSuccess: (message: string, endpoint: string, sessionId: string) => void;
  locale: string;
  confirmTakeover: boolean;
  waitSeconds: number;
  connected: boolean;
  t: (id: string) => string;
  refresh: () => Promise<void>;
  pauseInput: (sessionId: string, version: string, paused: boolean) => void;
}) {
  const [draft, setDraft] = useState<Captured>();
  const [last, setLast] = useState<Captured>();
  const [result, setResult] = useState("");
  const [problem, setProblem] = useState(false);
  const [pending, setPending] = useState(false);
  const busy = useRef(false);
  const live = useRef(false);
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  useEffect(() => {
    setDraft(undefined);
    setProblem(false);
  }, [endpoint, current?.session_id, connected]);
  useEffect(() => {
    if (dialog.current && !dialog.current.open) dialog.current.showModal();
  }, [draft, problem]);

  const control = current?.control;
  const open = connected && current?.state === "open";
  const valid = open && !!control;
  const paused = !!control?.ai_paused;
  const foreign = paused && control?.state === "human" && !control.writable;
  function disabledReason() {
    if (!control) return "control.unavailable";
    if (pending) return "control.processing";
    if (!management) return "setup.error.permission";
    if (control.state === "stopping" || control.state === "failed")
      return "control." + control.state;
    if (!paused) return "";
    if (control.manual_only) return "control.manual";
    if (foreign) return "control.foreign";
    if (current?.lease || control.state === "active") return "workbench.lease";
    return "";
  }
  function statusMessage() {
    if (!control) return "control.unavailable";
    if (control.manual_only) return "control.manual";
    if (control.state === "stopping" || control.state === "failed")
      return "control." + control.state;
    return paused ? "control.humanPaused" : "control.notPaused";
  }
  const reason = disabledReason();
  const status = statusMessage();
  async function run(target: Captured, query = false) {
    if (
      busy.current ||
      !connected ||
      target.endpoint !== endpoint ||
      (!query && target.request.session_id !== current?.session_id)
    )
      return;
    busy.current = true;
    setPending(true);
    setDraft(undefined);
    setProblem(false);
    const request = target.request;
    setLast(target);
    if (!query) pauseInput(request.session_id, request.version, true);
    try {
      const reply = await unwrap(
        host.control(query ? { ...request, action: "result" } : request),
      );
      if (!live.current) return;
      const message =
        "result" in reply
          ? controlResultMessage(reply.result)
          : "control.allowed";
      setResult(message);
      if ("result" in reply && reply.result.status === "failed")
        setProblem(true);
      else onSuccess(message, target.endpoint, request.session_id);
      await refresh();
      if (
        live.current &&
        (!("result" in reply) || reply.result.recovery === "restored")
      )
        pauseInput(request.session_id, request.version, false);
    } catch (e) {
      if (!live.current) return;
      const stale = (e as { code?: string })?.code === "control_stale";
      setResult(stale ? "control.stale" : "control.unknown");
      setProblem(true);
      await refresh();
      // A definite rejection can unblock only after a fresh writable generation.
      if (!query && live.current && stale)
        pauseInput(request.session_id, request.version, false);
    } finally {
      busy.current = false;
      if (live.current) setPending(false);
    }
  }
  function capture(action: "allow" | "takeover") {
    if (
      !valid ||
      !current ||
      !control ||
      !endpoint ||
      busy.current ||
      !management
    )
      return;
    const target: Captured = {
      endpoint,
      label: [current.label || current.session_ref, current.endpoint].join(
        " · ",
      ),
      request: {
        action,
        session_id: control.session_id,
        version: control.version,
        operation_id: control.operation_id,
        ...(action === "takeover" ? { locale, wait_seconds: waitSeconds } : {}),
      },
    };
    if (action === "takeover" ? !confirmTakeover && !foreign : control.waiting)
      void run(target);
    else {
      setProblem(false);
      setDraft(target);
    }
  }
  const sameResult =
    last &&
    (!endpoint || last.endpoint === endpoint) &&
    (!current || last.request.session_id === current.session_id);
  const query = last && last.request.action === "takeover" && (
    <button
      disabled={!connected || pending || endpoint !== last.endpoint}
      onClick={() => void run(last, true)}
    >
      {t("control.query")}
    </button>
  );
  return (
    <>
      {open && (
        <section
          className="status-control"
          aria-label={t("control.title")}
          tabIndex={reason ? 0 : undefined}
          title={reason ? t(reason) : undefined}
          aria-description={reason ? t(reason) : undefined}
        >
          <span
            role="status"
            title={t(
              control?.state === "active" && control.source?.kind === "agent"
                ? "control.operating"
                : status,
            )}
          >
            {t(status)}
          </span>
          <button
            data-testid={paused ? "control-allow" : "control-takeover"}
            disabled={!!reason}
            title={
              reason
                ? t(reason)
                : control?.waiting
                  ? t("control.continue")
                  : undefined
            }
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => capture(paused ? "allow" : "takeover")}
          >
            {t(paused ? "control.resume" : "control.takeover")}
          </button>
        </section>
      )}
      {details &&
        createPortal(
          <>
            {valid && (
              <div>
                {t(status)}{" "}
                {control?.source?.name && (
                  <OperationSource source={control.source} t={t} />
                )}
              </div>
            )}
            {valid && foreign && management && (
              <button disabled={pending} onClick={() => capture("takeover")}>
                {t("control.takeover")}
              </button>
            )}
            {sameResult && (
              <div data-testid="control-result">
                <strong>{last.label}</strong> ·{" "}
                {t(
                  pending ? "control.processing" : result || "control.unknown",
                )}{" "}
                {query}
              </div>
            )}
          </>,
          details,
        )}
      {(draft || (problem && sameResult)) && (
        <dialog
          ref={dialog}
          className="connection-dialog"
          aria-label={t("control.title")}
          onCancel={() => {
            setDraft(undefined);
            setProblem(false);
          }}
        >
          <h2>{t("control.title")}</h2>
          {draft ? (
            <div data-testid="control-confirm">
              <p>{draft.label}</p>
              <p>
                {t(
                  draft.request.action === "allow"
                    ? "control.allowWarning"
                    : "control.warning",
                )}
              </p>
              <footer>
                <button autoFocus onClick={() => setDraft(undefined)}>
                  {t("connection.cancel")}
                </button>
                <button
                  disabled={!valid || pending}
                  onClick={() => void run(draft)}
                >
                  {t(
                    draft.request.action === "allow"
                      ? "control.confirm"
                      : "control.takeover",
                  )}
                </button>
              </footer>
            </div>
          ) : (
            <>
              <p role="alert">{t(result)}</p>
              <footer>
                {query}
                <button autoFocus onClick={() => setProblem(false)}>
                  {t("diagnostics.close")}
                </button>
              </footer>
            </>
          )}
        </dialog>
      )}
    </>
  );
}
