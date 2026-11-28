import windowLogo from "../../../../../assets/brand/generated/channelterm-window.png?inline";
import {
  presetEndpoint,
  recentConnections,
  type ConnectionRecord,
} from "../../shared/connection-history";
import { Icon, TransportIcon } from "./Icon";

/** Present the empty workspace and delegate navigation to the application shell. */
export function WelcomePage({
  history,
  locale,
  t,
  working,
  status,
  canConnect,
  canAttach,
  onNewConnection,
  onAttachSession,
  onRecent,
  onViewAll,
  onGitHub,
  onDocumentation,
  onSettings,
}: {
  history: readonly ConnectionRecord[];
  locale: string;
  t: (id: string) => string;
  working: boolean;
  status?: string;
  canConnect: boolean;
  canAttach: boolean;
  onNewConnection: () => void;
  onAttachSession: () => void;
  onRecent: (entry: ConnectionRecord) => void;
  onViewAll?: () => void;
  onGitHub: () => void;
  onDocumentation: () => void;
  onSettings: () => void;
}) {
  const recent = recentConnections(history);
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  return (
    <div className="terminal-empty welcome-page" aria-busy={working}>
      <div className="welcome-content">
        <header className="welcome-brand">
          <img src={windowLogo} alt="" draggable={false} />
          <h1>ChannelTerm</h1>
          <p>{t("welcome.subtitle")}</p>
        </header>
        <div className="welcome-actions">
          <button
            type="button"
            disabled={!canConnect}
            onClick={onNewConnection}
          >
            <Icon name="new-connection" />
            {t("welcome.newConnection")}
          </button>
          <button type="button" disabled={!canAttach} onClick={onAttachSession}>
            <Icon name="attach-session" />
            {t("session.attach")}
          </button>
          <button
            type="button"
            disabled
            aria-labelledby="welcome-ai-label"
            aria-describedby="welcome-ai-status"
          >
            <Icon name="plug" />
            <span id="welcome-ai-label">{t("welcome.aiIntegration")}</span>
            <small id="welcome-ai-status">
              {t("connection.inDevelopment")}
            </small>
          </button>
        </div>
        {status && (
          <p className="welcome-status" role="status">
            {status}
          </p>
        )}
        <section
          className="welcome-recent"
          aria-labelledby="welcome-recent-title"
        >
          <div className="welcome-recent-heading">
            <h2 id="welcome-recent-title">{t("welcome.recentConnections")}</h2>
            {onViewAll && (
              <button type="button" disabled={working} onClick={onViewAll}>
                {t("welcome.viewAll")}
                <Icon name="chevron-right" />
              </button>
            )}
          </div>
          {recent.length === 0 ? (
            <p>{t("directory.empty")}</p>
          ) : (
            <ul>
              {recent.map((entry) => {
                const { request } = entry;
                const endpoint = presetEndpoint(request);
                const name = request.label || endpoint;
                const details = [
                  name !== endpoint ? endpoint : "",
                  request.kind === "serial"
                    ? `${t("connection.baud")} ${request.baud.toLocaleString(locale)} · ${request.dataBits}${request.parity[0]?.toUpperCase()}${request.stopBits}`
                    : t("debug.ssh"),
                  request.kind === "serial" &&
                  request.flowControl === "hardware"
                    ? "RTS/CTS"
                    : "",
                  request.kind === "serial" &&
                  request.flowControl === "software"
                    ? "XON/XOFF"
                    : "",
                ].filter(Boolean);
                return (
                  <li key={JSON.stringify(request)}>
                    <button
                      type="button"
                      disabled={working}
                      onClick={() => onRecent(entry)}
                    >
                      <TransportIcon transport={request.kind} t={t} />
                      <span className="welcome-connection">
                        <strong title={name}>{name}</strong>
                        <span title={details.join(" · ")}>
                          {details.join(" · ")}
                        </span>
                      </span>
                      <time dateTime={new Date(entry.lastUsed).toISOString()}>
                        {date.format(entry.lastUsed)}
                      </time>
                      <Icon name="chevron-right" />
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
        <footer className="welcome-links">
          <button type="button" onClick={onGitHub}>
            <Icon name="github" /> GitHub
          </button>
          <button type="button" onClick={onDocumentation}>
            <Icon name="documentation" /> {t("welcome.documentation")}
          </button>
          <button type="button" onClick={onSettings}>
            <Icon name="settings" /> {t("menu.settings")}
          </button>
        </footer>
      </div>
    </div>
  );
}
