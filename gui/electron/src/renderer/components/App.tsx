import { UBootDialog } from "../terminal/UBootDialog";
import { DebugSendDialog } from "../terminal/DebugSendDialog";
import { AgentPermissions } from "./AgentPermissions";
import { ControlPanel } from "../sessions/ControlPanel";
import { HostSettingsDialog } from "./HostSettings";
import { ReleaseDialog, retentionLabel } from "../sessions/ReleaseDialog";
import { RecordingDialog, useRecordings } from "../terminal/RecordingDialog";
import { retainedTransfer } from "../../shared/transfers";
import {
  defaultWorkbenchPreferences,
  preferencesKey,
  workspaceKey,
  restoreWorkbenchPreferences,
  restoreWorkspace,
  workspaceSession,
  type WorkspaceTarget,
  type WorkspaceSnapshot,
  type WorkbenchPreferences,
} from "../../shared/workspace";
import { DebugSidebar, useDebugOverview } from "../sessions/DebugSidebar";
import {
  clientErrorMessageId,
  hostRecoveryMessage,
  sessionStateMessage,
} from "../../shared/host-recovery";
import { ActivityPanel } from "../sessions/ActivityPanel";
import { DiagnosticsDialog } from "../sessions/DiagnosticsDialog";
import { FileDialog } from "../transfers/FileDialog";
import { TransferSettings } from "../transfers/TransferSettings";
import type { LocalSelection } from "../../shared/transfers";
import { FileCloseNotice } from "../transfers/FileCloseNotice";
import { SSHFileDialog } from "../transfers/SSHFileDialog";
import { ResumeDialog } from "../transfers/ResumeDialog";
import { TransferPanel } from "../transfers/TransferPanel";
import type {
  TransferRequest,
  TransferStatus,
  SSHTransferRequest,
} from "../../shared/transfers";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type CSSProperties,
} from "react";
import { setupI18n } from "@lingui/core";
import type {
  Attachment,
  ClientError,
  HostInfo,
  ReleaseSelector,
  SessionSummary,
} from "../../shared/api";
import { host, unwrap } from "../host";
import { TerminalTabs } from "../sessions/TerminalTabs";
import {
  reorderTabs,
  focusSplit,
  retainSplit,
  type SplitLayout,
} from "../../shared/tab-layout";
import { LanDirectory } from "../sessions/LanDirectory";
import { TerminalDirectory } from "../sessions/TerminalDirectory";
import {
  presetEndpoint,
  connectionHistoryKey,
  connectionForSession,
  connectionHighlightsChanged,
  editConnection,
  sharedPreset,
  maxConnectionHistoryLength,
  recordConnection,
  restoreConnections,
  type ConnectionRecord,
} from "../../shared/connection-history";
import { SessionList } from "../sessions/SessionList";
import { CloseSessionDialog } from "../sessions/CloseSessionDialog";
import { TerminalView, type TerminalControls } from "../terminal/TerminalView";
import {
  useConnectionHighlights,
  emptyHighlightRules,
} from "../terminal/useConnectionHighlights";
import { Icon } from "./Icon";
import { WorkbenchMenu, type MenuPopupRequest } from "./WorkbenchMenu";
import {
  actionEnabled,
  isAction,
  sessionMenu,
  terminalContextMenu,
  tabMenu,
  systemMenuLocale,
  type Action,
  type LanguagePreference,
  type MenuState,
} from "../../shared/menus";
import { menuCatalogs } from "../../locales/catalogs";
import { ConnectionDialog } from "./ConnectionDialog";
import { AgentIntegration } from "./AgentIntegration";
import { WelcomePage } from "./WelcomePage";
import { SidebarResizer } from "./SidebarResizer";
import type { ConnectionRequest } from "../../shared/connections";
import type { SavedChannelTarget } from "../../shared/saved-channels";
import { type TerminalSettings } from "../../shared/terminal-settings";
import { TerminalSettingsDialog } from "./TerminalSettings";
import { ShortcutSettings } from "./ShortcutSettings";
import {
  defaultShortcuts,
  isShortcutBindings,
  shortcutActions,
  restoreShortcuts,
  shortcutFromEvent,
  type ShortcutBindings,
} from "../../shared/shortcuts";
import { BottomPanel } from "./BottomPanel";
import { AgentActivityMonitor } from "../sessions/AgentActivityMonitor";

import {
  defaultDisplaySettings,
  displayStorageKey,
  isDisplaySettings,
  restoreDisplaySettings,
  zoomFontSize,
  type DisplaySettings,
  defaultLineDisplay,
  type LineDisplay,
} from "../../shared/display-settings";
import { DisplaySettingsDialog } from "./DisplaySettings";

interface TerminalTab {
  alias?: string;
  lineDisplay?: LineDisplay;
  id: string;
  attachment?: Attachment;
  settings: TerminalSettings;
  error?: ClientError;
  errorMessageId?: string;
  dropped: boolean;
  inputPaused: boolean;
  moving?: boolean;
  restored?: boolean;
  moveId?: string;
  savedTarget?: WorkspaceTarget;
  workspaceRestored?: boolean;
  workspaceMissing?: boolean;
}

const shortcutStorageKey = "channelterm.layout-shortcuts.v1";

/**
 * App composes Host snapshots and local attachment controls into the workbench.
 * Main owns the client connection; the Host owns Sessions and write authorization.
 * Terminal bytes stay in TerminalView rather than passing through React state.
 */
export function App() {
  const [initialPreferences] = useState(() => {
    try {
      return restoreWorkbenchPreferences(localStorage.getItem(preferencesKey));
    } catch {
      return restoreWorkbenchPreferences(null);
    }
  });
  const [terminalDefaults, setTerminalDefaults] = useState(
    initialPreferences.terminal,
  );
  const [panelHeight, setPanelHeight] = useState(
    initialPreferences.panelHeight,
  );
  const [preferenceError, setPreferenceError] = useState(false);
  const [windowStartup, setWindowStartup] = useState<
    "loading" | "ready" | "failed"
  >("loading");
  const [startupAttempt, setStartupAttempt] = useState(0);
  const workspaceReady = windowStartup === "ready";
  const workspaceSlot = useRef<number | undefined>(undefined);
  const pendingWorkspace = useRef(false);
  const [sessionsKnown, setSessionsKnown] = useState(false);
  const [restoringWorkspace, setRestoringWorkspace] = useState(false);
  const [info, setInfo] = useState<HostInfo>();
  const [hostSettingsOpen, setHostSettingsOpen] = useState(false);
  const [ubootTarget, setUBootTarget] = useState<Attachment>();
  const [debugSendTarget, setDebugSendTarget] = useState<Attachment>();
  const [agentsOpen, setAgentsOpen] = useState(false);
  const [recordingDialog, setRecordingDialog] = useState<{
    attachment?: Attachment;
    error?: string;
  }>();
  const recordings = useRecordings();
  const [connected, setConnected] = useState(false);
  // Collapsing navigation changes available space, not the active attachment.
  const [sidebarVisible, setSidebarVisible] = useState(
    initialPreferences.sidebarVisible,
  );
  const [sidebarView, setSidebarView] = useState<"sessions" | "lan" | "debug">(
    initialPreferences.sidebarView,
  );
  const debug = useDebugOverview(
    connected,
    sidebarVisible && sidebarView === "debug",
  );
  const [locateTarget, setLocateTarget] = useState<{
    id: string;
    revision: number;
  }>();
  const [sidebarWidth, setSidebarWidth] = useState<number | undefined>(
    initialPreferences.sidebarWidth ?? undefined,
  );
  const [auxiliaryVisible, setAuxiliaryVisible] = useState(
    initialPreferences.auxiliaryVisible,
  );
  const [agentActivityRevision, setAgentActivityRevision] = useState(0);
  const [auxiliaryWidth, setAuxiliaryWidth] = useState(
    initialPreferences.auxiliaryWidth,
  );
  const [panelVisible, setPanelVisible] = useState(
    initialPreferences.panelVisible,
  );
  const [panelTabOrder, setPanelTabOrder] = useState(
    initialPreferences.panelTabOrder,
  );
  const [panelTab, setPanelTab] = useState(initialPreferences.panelTab);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const mac = /Mac/i.test(navigator.platform);
  const [shortcuts, setShortcuts] = useState<ShortcutBindings>(() => {
    try {
      const stored: unknown = JSON.parse(
        localStorage.getItem(shortcutStorageKey) ?? "null",
      );
      return restoreShortcuts(stored, mac);
    } catch {
      /* Missing/unavailable storage uses platform defaults. */
    }
    return defaultShortcuts(mac);
  });
  const [displayOpen, setDisplayOpen] = useState(false);
  const [display, setDisplay] = useState<DisplaySettings>(() => {
    try {
      const stored: unknown = JSON.parse(
        localStorage.getItem(displayStorageKey) ?? "null",
      );
      return restoreDisplaySettings(stored);
    } catch {
      /* Unavailable storage uses display defaults. */
    }
    return defaultDisplaySettings;
  });
  const [displayError, setDisplayError] = useState(false);
  function saveDisplay(value: DisplaySettings): boolean {
    if (!isDisplaySettings(value)) return false;
    try {
      localStorage.setItem(displayStorageKey, JSON.stringify(value));
    } catch {
      return false;
    }
    setDisplay(value);
    setDisplayError(false);
    return true;
  }
  function zoomDisplay(delta: number) {
    const next = {
      ...display,
      fontSize: zoomFontSize(display.fontSize, delta),
    };
    if (next.fontSize === display.fontSize) return;
    if (!saveDisplay(next)) {
      setDisplay(next);
      setDisplayError(true);
    }
  }
  const [viewportWidth, setViewportWidth] = useState(window.innerWidth);
  const showAuxiliary = auxiliaryVisible && viewportWidth >= 720;
  const defaultSidebarWidth = viewportWidth <= 900 ? 210 : 260;
  // Reserve the text viewport and fold margin before sizing the two sidebars.
  const foldMarginWidth = 16;
  const maximumSidebarWidth = Math.max(
    180,
    Math.min(
      480,
      sidebarVisible && showAuxiliary
        ? Math.floor(
            (viewportWidth -
              (viewportWidth <= 900 ? 40 : 48) -
              320 -
              foldMarginWidth) /
              2,
          )
        : viewportWidth - 400,
    ),
  );
  const visibleAuxiliaryWidth = Math.min(auxiliaryWidth, maximumSidebarWidth);
  const visibleSidebarWidth = Math.min(
    sidebarWidth ?? defaultSidebarWidth,
    maximumSidebarWidth,
  );
  useEffect(() => {
    const resize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const [operation, setOperation] = useState<
    "connecting" | "disconnecting" | "attaching" | "detaching" | "opening"
  >();
  // A manual Connect must observe the window's slot and incoming attachment
  // before it can create views or publish a workspace to local storage.
  const working =
    windowStartup === "loading" ||
    operation !== undefined ||
    restoringWorkspace;
  const [sessions, setSessions] = useState<SessionSummary[]>([]);
  const [renamingTab, setRenamingTab] = useState<string>();
  const [tabs, setTabState] = useState<TerminalTab[]>([]);
  const tabsRef = useRef(tabs);
  // Update the ref synchronously so async completions cannot target a replaced tab.
  function setTabs(
    update: TerminalTab[] | ((tabs: TerminalTab[]) => TerminalTab[]),
  ) {
    const next =
      typeof update === "function" ? update(tabsRef.current) : update;
    tabsRef.current = next;
    const retained = retainSplit(splitRef.current, next);
    if (retained !== splitRef.current) setSplitLayout(retained);
    setTabState(next);
  }
  const [controlDetails, setControlDetails] = useState<HTMLDivElement | null>(
    null,
  );
  const [permissionTarget, setPermissionTarget] = useState<{
    endpoint: string;
    id?: string;
  }>();
  const [permissionRevision, setPermissionRevision] = useState(0);
  const [toast, setToast] = useState<{
    message: string;
    endpoint: string;
    sessionId?: string;
  }>();
  useEffect(() => {
    setPermissionTarget(undefined);
    setToast(undefined);
  }, [connected, info?.endpoint]);
  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(undefined), 3600);
    return () => clearTimeout(timer);
  }, [toast]);
  const [controlBlocked, setControlBlocked] = useState<
    Map<string, { version: string; confirmed: boolean }>
  >(() => new Map());
  useEffect(() => {
    // A pre-request list response may arrive late. A confirmed action can only
    // unblock input after Host reports a different, writable generation.
    const targets = new Set(tabs.map((tab) => tab.attachment?.sessionId));
    setControlBlocked((previous) => {
      const next = new Map(previous);
      for (const [id, pending] of previous) {
        const control = sessions.find(
          (entry) => entry.session_id === id,
        )?.control;
        if (
          !targets.has(id) ||
          ((pending.confirmed || control?.state === "human") &&
            control?.writable &&
            control.version !== pending.version)
        )
          next.delete(id);
      }
      return next.size === previous.size ? previous : next;
    });
  }, [tabs, sessions]);
  const [split, setSplitState] = useState<SplitLayout>();
  const splitRef = useRef(split);
  function setSplitLayout(next: SplitLayout | undefined) {
    splitRef.current = next;
    setSplitState(next);
  }
  const [selectedTabId, setSelectedTabState] = useState<string>();
  const selectedTabRef = useRef(selectedTabId);
  function setSelectedTabId(id: string | undefined) {
    setAgentsOpen(false);
    setSplitLayout(focusSplit(splitRef.current, selectedTabRef.current, id));
    selectedTabRef.current = id;
    setSelectedTabState(id);
  }
  function visibleTab(id: string) {
    if (agentsOpen) return false;
    return split
      ? id === split.first || id === split.second
      : id === selectedTabId;
  }
  useEffect(() => {
    if (tabs.length) setAgentsOpen(false);
  }, [tabs.length]);
  const activeTab = tabs.find((tab) => tab.id === selectedTabId);
  const attachment = activeTab?.attachment;
  const terminalSettings = activeTab?.settings ?? terminalDefaults;
  const dropped = activeTab?.dropped ?? false;
  const inputPaused = activeTab?.inputPaused ?? false;
  const preferences = useRef(new Map<string, TerminalSettings>());
  const [settingsTarget, setSettingsTarget] = useState<Attachment>();
  const [releaseTarget, setReleaseTarget] = useState<{ id: ReleaseSelector }>();
  const [detachedTarget, setDetachedTarget] = useState<SessionSummary>();
  useEffect(() => {
    if (!connected) {
      setReleaseTarget(undefined);
      setDetachedTarget(undefined);
    }
  }, [connected]);
  const [closeTarget, setCloseTarget] = useState<{
    attachment: Attachment;
    session: SessionSummary;
  }>();
  useEffect(() => {
    if (!connected) setCloseTarget(undefined);
  }, [connected]);
  const [connectionError, setError] = useState<ClientError>();
  const [historyError, setHistoryError] = useState(false);
  const highlightProfiles = useConnectionHighlights();
  const error = activeTab?.error ?? connectionError;
  const [windowCount, setWindowCount] = useState(1);
  const copyingTarget = useRef(false);
  const [copyPending, setCopyPending] = useState(false);
  const [copyResult, setCopyResult] = useState<{
    id: string;
    locale: string;
    message: string;
  }>();
  useEffect(() => {
    if (!copyResult) return;
    const timer = window.setTimeout(() => setCopyResult(undefined), 5000);
    return () => window.clearTimeout(timer);
  }, [copyResult]);
  useEffect(() => host.onWindowCount(setWindowCount), []);
  function updateTab(id: string | undefined, patch: Partial<TerminalTab>) {
    setTabs((tabs) =>
      tabs.map((tab) => (tab.id === id ? { ...tab, ...patch } : tab)),
    );
  }
  function setInputPaused(inputPaused: boolean) {
    updateTab(selectedTabRef.current, { inputPaused });
  }
  function removeTab(id: string) {
    const index = tabsRef.current.findIndex((tab) => tab.id === id);
    const layout = splitRef.current;
    const sibling =
      layout &&
      (layout.first === id
        ? layout.second
        : layout.second === id
          ? layout.first
          : undefined);
    const next = tabsRef.current.filter((tab) => tab.id !== id);
    setTabs(next);
    if (selectedTabRef.current === id)
      setSelectedTabId(
        sibling && next.some((tab) => tab.id === sibling)
          ? sibling
          : next[Math.min(index, next.length - 1)]?.id,
      );
  }
  function newTab() {
    if (tabsRef.current.length >= 32) return;
    const tab: TerminalTab = {
      id: crypto.randomUUID(),
      settings: terminalDefaults,
      dropped: false,
      inputPaused: false,
    };
    setTabs((tabs) => [...tabs, tab]);
    setSelectedTabId(tab.id);
    setSidebarVisible(true);
    setSidebarView("sessions");
  }
  const [languagePreference, setLanguagePreference] =
    useState<LanguagePreference>(initialPreferences.language);
  const [systemLocale, setSystemLocale] = useState(() =>
    systemMenuLocale(navigator.languages),
  );
  useEffect(() => {
    const changed = () =>
      setSystemLocale(systemMenuLocale(navigator.languages));
    window.addEventListener("languagechange", changed);
    return () => window.removeEventListener("languagechange", changed);
  }, []);
  const locale =
    languagePreference === "system" ? systemLocale : languagePreference;
  const i18n = useMemo(
    () => setupI18n({ locale, messages: menuCatalogs }),
    [locale],
  );
  const t = (id: string, values?: Record<string, number>) => i18n._(id, values);
  const [helpOpen, setHelpOpen] = useState(false);
  const [diagnostics, setDiagnostics] = useState<{ attachmentId?: string }>();
  useEffect(() => {
    if (!connected) setDiagnostics(undefined);
  }, [connected]);
  const [fileCloseBlocked, setFileCloseBlocked] = useState(false);
  useEffect(
    () =>
      host.onFileCloseBlocked(() => {
        setPanelVisible(true);
        setPanelTab("transfers");
        setFileCloseBlocked(true);
      }),
    [],
  );
  const [connectionKind, setConnectionKind] =
    useState<ConnectionRequest["kind"]>();
  const [menuContext, setMenuContext] = useState<MenuPopupRequest>();
  const terminals = useRef(new Map<string, TerminalControls>());
  const acceptingMoves = useRef(new Set<string>());

  const [choosingSession, setChoosingSession] = useState(false);
  const [browsingHistory, setBrowsingHistory] = useState(false);
  const [peerWindow, setPeerWindow] = useState(false);
  function closeConnectionDialog() {
    setConnectionKind(undefined);
    setSelectedPreset(undefined);
    setChoosingSession(false);
    setBrowsingHistory(false);
    setLocateTarget(undefined);
  }
  const [confirmTakeover, setConfirmTakeover] = useState(
    initialPreferences.confirmTakeover,
  );
  const [waitSeconds, setWaitSeconds] = useState(
    initialPreferences.waitSeconds,
  );
  const [policies, setPolicies] =
    useState<import("../../shared/api").SavedPolicyTarget[]>();
  const policyEpoch = useRef(0);
  const refreshPolicies = useCallback(async () => {
    const epoch = ++policyEpoch.current;
    const result = await host.connectionPolicies();
    if (epoch === policyEpoch.current)
      setPolicies(result.ok ? result.value : undefined);
  }, []);
  useEffect(() => {
    if (!connected || !sidebarVisible || sidebarView !== "sessions") {
      setPolicies(undefined);
      return;
    }
    void refreshPolicies();
    const timer = setInterval(() => {
      if (!document.hidden) void refreshPolicies();
    }, 5000);
    return () => {
      ++policyEpoch.current;
      clearInterval(timer);
    };
  }, [connected, sidebarVisible, sidebarView, refreshPolicies]);
  async function savedProtection(record: ConnectionRecord, enabled: boolean) {
    const q = record.request;
    const session = sessions.find(
      (s) => s.transport === q.kind && s.endpoint === presetEndpoint(q),
    );
    if (session) {
      requestProtection(session);
      return;
    }
    try {
      setPolicies(
        await unwrap(
          host.connectionPolicies({
            transport: q.kind,
            endpoint: presetEndpoint(q),
            enabled,
          }),
        ),
      );
    } catch (e) {
      report(e as ClientError);
      await refresh();
    }
  }
  const [protectDraft, setProtectDraft] = useState<SessionSummary>();
  async function applyProtection(s: SessionSummary) {
    setProtectDraft(undefined);
    if (!s.control) return;
    try {
      await unwrap(
        host.control({
          session_id: s.session_id,
          action: s.control.manual_only ? "unprotect" : "protect",
          version: s.control.version,
          operation_id: s.control.operation_id,
          locale,
          wait_seconds: waitSeconds,
        }),
      );
      await refresh();
      void refreshPolicies();
    } catch (e) {
      report(e as ClientError);
    }
  }
  function requestProtection(s: SessionSummary) {
    if (
      !s.control?.manual_only &&
      confirmTakeover &&
      sessions.some(
        (peer) =>
          peer.endpoint === s.endpoint &&
          peer.transport === s.transport &&
          peer.control?.state === "active" &&
          peer.control.source?.kind === "agent",
      )
    )
      setProtectDraft(s);
    else void applyProtection(s);
  }
  const [selectedPreset, setSelectedPreset] = useState<ConnectionRequest>();
  const [settingsCard, setSettingsCard] = useState<{
    session?: SessionSummary;
    profile?: ConnectionRecord;
    rename?: boolean;
  }>();
  const [cardError, setCardError] = useState(false);
  const [connectionAlias, setConnectionAlias] = useState("");
  const [, setAliasRevision] = useState(0);
  const aliasStorageKey = (s: SessionSummary) =>
    "channelterm.connection-alias.v1." +
    JSON.stringify([info?.endpoint, s.transport, s.endpoint]);
  function aliasFor(s: SessionSummary | undefined) {
    if (!s) return "";
    try {
      const alias = localStorage.getItem(aliasStorageKey(s));
      return alias && alias.length <= 128 ? alias : "";
    } catch {
      return "";
    }
  }
  useEffect(() => {
    const changed = (e: StorageEvent) => {
      if (e.key?.startsWith("channelterm.connection-alias.v1."))
        setAliasRevision((v) => v + 1);
    };
    window.addEventListener("storage", changed);
    return () => window.removeEventListener("storage", changed);
  }, []);
  function settingsFor(
    session?: SessionSummary,
    profile?: ConnectionRecord,
    rename = false,
  ) {
    setCardError(false);
    setConnectionAlias(
      profile?.request.label || aliasFor(session) || session?.label || "",
    );
    setSettingsCard({ session, profile, rename });
  }
  function saveCard() {
    if (!settingsCard) return;
    const alias = connectionAlias.trim();
    if (/[\x00-\x1f\x7f]/.test(alias) || alias.length > 128) return;
    try {
      const { session, profile } = settingsCard;
      if (profile) {
        const entries = restoreConnections(
          localStorage.getItem(connectionHistoryKey),
        );
        const updated = editConnection(entries, profile, "rename", alias);
        if (!updated) throw Error();
        const raw = JSON.stringify(updated);
        if (raw.length > maxConnectionHistoryLength) throw Error();
        localStorage.setItem(connectionHistoryKey, raw);
        window.dispatchEvent(new Event(connectionHighlightsChanged));
      }
      if (session) localStorage.setItem(aliasStorageKey(session), alias);
      setAliasRevision((v) => v + 1);
      setSettingsCard(undefined);
    } catch {
      setCardError(true);
    }
  }
  const tabSummaries = tabs.map((tab) => {
    const session = sessions.find(
      (entry) => entry.session_id === tab.attachment?.sessionId,
    );
    const target = tab.savedTarget;
    const profile = highlightProfiles.entries.find(
      (entry) => entry.id && entry.id === tab.settings.highlightProfile,
    );
    const endpoint = session?.endpoint ?? target?.endpoint;
    const connectionName =
      profile?.request.label ||
      aliasFor(session) ||
      session?.label ||
      target?.label;
    return {
      id: tab.id,
      alias: tab.alias,
      attached: !!tab.attachment && session?.state === "open",
      session,
      profile,
      connectionLabel: connectionName || endpoint || "",
      label:
        tab.alias ||
        connectionName ||
        session?.session_ref ||
        endpoint ||
        t("tab.empty"),
      reference: session?.session_ref ?? target?.reference,
      endpoint,
      moving: tab.moving,
      transport: session?.transport ?? target?.transport,
    };
  });
  const directoryTabs = tabSummaries
    .filter((row) => row.attached && row.endpoint && row.transport)
    .map(({ id, label, reference, endpoint, transport, connectionLabel }) => ({
      transport: transport!,
      connectionLabel,
      id,
      label,
      reference: reference ?? "",
      endpoint: endpoint ?? "",
    }));
  const publishedTabs = JSON.stringify(directoryTabs);
  useEffect(() => {
    void host.publishTabs(JSON.parse(publishedTabs));
  }, [publishedTabs]);
  const initialSession = useRef<string | undefined>(undefined);
  const [fileDialog, setFileDialog] = useState<{
    sessionId: string;
    name: string;
    direction: "send" | "receive";
    initial?: LocalSelection[];
  }>();
  const [transferSettingsOpen, setTransferSettingsOpen] = useState(false);
  const [draggingFiles, setDraggingFiles] = useState(false);
  const dropPending = useRef(false);
  const batchPending = useRef(false);
  const [filePending, setFilePending] = useState(false);
  const [sshFileDialog, setSSHFileDialog] = useState<{
    sessionId: string;
    name: string;
    endpoint: string;
    direction: "send" | "receive";
    initial?: LocalSelection[];
  }>();
  const [resumeTarget, setResumeTarget] = useState<{
    sessionId: string;
    name: string;
  }>();
  const [fileError, setFileError] = useState("");
  const [transferJobs, setTransferJobs] = useState<TransferStatus[]>([]);
  const latestTransfer = useRef("");
  useEffect(() => {
    const latest = transferJobs.at(-1);
    const key = latest ? `${latest.sessionId}:${latest.id}` : "";
    if (key && key !== latestTransfer.current) {
      setPanelVisible(true);
      setPanelTab("transfers");
    }
    latestTransfer.current = key;
  }, [transferJobs]);
  const observedSessions = sessions
    .filter((entry) => entry.state === "open" && entry.transport === "serial")
    .slice(0, 16)
    .map((entry) => entry.session_id)
    .join(",");
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    if (!connected) {
      preferences.current.clear();
      setSettingsTarget(undefined);
      setFileDialog(undefined);
      setSSHFileDialog(undefined);
      setResumeTarget(undefined);
      setTransferJobs((previous) => previous.map(retainedTransfer));
      return;
    }
    async function poll() {
      const jobs: TransferStatus[] = [];
      let sshUnavailable = false;
      let managedUnavailable = false;
      try {
        jobs.push(...(await unwrap(host.managedTransfers())));
      } catch {
        managedUnavailable = true;
      }
      try {
        jobs.push(...(await unwrap(host.sshTransfers())));
      } catch {
        sshUnavailable = true;
      }
      if (stopped) return;
      const unavailable = new Set<string>();
      for (const id of observedSessions.split(",").filter(Boolean)) {
        try {
          jobs.push(...(await unwrap(host.transfers(id))));
        } catch {
          // Do not leave a stale progress snapshot looking authoritative.
          unavailable.add(id);
        }
        if (stopped) return;
      }
      setTransferJobs((previous) => {
        const retained = new Map(
          previous.map((job) => [
            job.sessionId + ":" + job.id,
            retainedTransfer(job),
          ]),
        );
        for (const job of jobs) retained.set(job.sessionId + ":" + job.id, job);
        return [...retained.values()]
          .slice(-64)
          .map((job) =>
            !job.released &&
            (job.scope === "host"
              ? managedUnavailable
              : job.protocol
                ? sshUnavailable
                : !observedSessions.split(",").includes(job.sessionId) ||
                  unavailable.has(job.sessionId))
              ? { ...job, state: "unknown" }
              : job,
          );
      });
      timer = setTimeout(() => void poll(), 750);
    }
    void poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [connected, observedSessions]);
  function startTransfer(requests: TransferRequest[]) {
    if (batchPending.current) return;
    batchPending.current = true;
    setPanelVisible(true);
    setPanelTab("transfers");
    setFilePending(true);
    setFileError("");
    const epoch = generation.current;
    void (async () => {
      for (const request of requests) {
        if (epoch !== generation.current) throw { code: "closed" };
        await unwrap(host.startTransfer(request));
      }
    })()
      .catch((error: ClientError) => setFileError(clientErrorMessageId(error)))
      .finally(() => {
        batchPending.current = false;
        setFilePending(false);
      });
  }
  function startSSHTransfer(requests: SSHTransferRequest[]) {
    if (batchPending.current) return;
    batchPending.current = true;
    setPanelVisible(true);
    setPanelTab("transfers");
    setFilePending(true);
    setFileError("");
    const epoch = generation.current;
    void (async () => {
      for (const request of requests) {
        if (epoch !== generation.current) throw { code: "closed" };
        await unwrap(host.startSSHTransfer(request));
        const jobs = await unwrap(host.sshTransfers());
        if (jobs.at(-1)?.state !== "completed") break;
      }
    })()
      .catch((error: ClientError) => setFileError(clientErrorMessageId(error)))
      .finally(() => {
        batchPending.current = false;
        setFilePending(false);
      });
  }
  function resumeTransfer(sessionId: string, id: string) {
    setPanelVisible(true);
    setPanelTab("transfers");
    setResumeTarget(undefined);
    setFilePending(true);
    setFileError("");
    void unwrap(host.resumeTransfer(sessionId, id))
      .catch((error: ClientError) => setFileError(clientErrorMessageId(error)))
      .finally(() => setFilePending(false));
  }
  // Synchronous exclusion covers two menu/toolbar clicks before React rerenders.
  const actionBusy = useRef(false);
  // Invalidate list snapshots and pending attachment results across Host changes.
  const generation = useRef(0);
  // Skip background polls while an explicit or periodic refresh is pending.
  const refreshing = useRef(0);
  const current = sessions.find(
    (entry) => entry.session_id === attachment?.sessionId,
  );
  const menuState = useMemo<MenuState>(
    () => ({
      locale,
      languagePreference,
      connected,
      sshAvailable: !!info?.sshAvailable,
      ubootAvailable: !!info?.ubootAvailable,
      releaseAvailable: info?.releaseAvailable,
      busy:
        !!ubootTarget ||
        !!debugSendTarget ||
        !!recordingDialog ||
        hostSettingsOpen ||
        working ||
        !!closeTarget ||
        !!releaseTarget ||
        !!activeTab?.moving ||
        !!fileDialog ||
        !!sshFileDialog ||
        transferSettingsOpen ||
        filePending,
      sidebarVisible,
      auxiliaryVisible,
      panelVisible,
      shortcuts,
      attachment,
      tabId: selectedTabId,
      tabCount: tabs.length,
      split: !!split,
      windowCount,
      currentOpen: current?.state === "open",
      currentSerial: current?.transport === "serial",
      currentSSH: current?.transport === "ssh",
      inputPaused,
      hexView: terminalSettings.view === "hex",
      lineDisplay: activeTab?.lineDisplay,
      leased: !!current?.lease,
    }),
    [
      locale,
      hostSettingsOpen,
      debugSendTarget,
      ubootTarget,
      info?.ubootAvailable,
      info?.releaseAvailable,
      releaseTarget,
      recordingDialog,
      languagePreference,
      connected,
      info?.sshAvailable,
      working,
      closeTarget,
      fileDialog,
      sshFileDialog,
      transferSettingsOpen,
      filePending,
      current?.transport,
      sidebarVisible,
      auxiliaryVisible,
      panelVisible,
      shortcuts,
      attachment,
      activeTab?.moving,
      selectedTabId,
      tabs.length,
      split,
      windowCount,
      current?.state,
      current?.lease,
      inputPaused,
      terminalSettings.view,
      activeTab?.lineDisplay,
    ],
  );
  const dispatchRef = useRef<(action: Action) => void>(() => {});
  useEffect(() => {
    // Capture assigned chords before xterm; only an explicit paste sends input.
    // Dialogs, menus, ordinary editors and IME retain their own keyboard behavior.
    const keydown = (event: KeyboardEvent) => {
      const target = event.target;
      if (
        !(target instanceof Element) ||
        document.querySelector("dialog[open]")
      )
        return;
      const binding = shortcutFromEvent(event);
      const id = shortcutActions.find(
        (action) => binding && shortcuts[action] === binding,
      );
      const inFind =
        id === "terminal.find" && target.closest(".terminal-search");
      if (
        target.closest('[role="menu"], .app-menu') ||
        (target.closest('input, textarea, select, [contenteditable="true"]') &&
          !target.closest(".xterm") &&
          !inFind)
      )
        return;
      if (
        !id ||
        (id.startsWith("terminal.") &&
          !target.closest(".xterm") &&
          !(
            target.closest(".fold-history") &&
            (id === "terminal.copy" || id === "terminal.find")
          ) &&
          !inFind)
      )
        return;
      event.preventDefault();
      event.stopPropagation();
      if (!event.repeat) {
        if (
          id === "terminal.copy" ||
          id === "terminal.paste" ||
          id === "terminal.find"
        ) {
          if (attachment)
            dispatchRef.current({ id, attachment: { ...attachment } });
        } else dispatchRef.current({ id });
      }
    };
    window.addEventListener("keydown", keydown, true);
    return () => window.removeEventListener("keydown", keydown, true);
  }, [shortcuts, attachment]);
  useEffect(
    () => host.onMenuAction((action) => dispatchRef.current(action)),
    [],
  );
  useEffect(() => {
    // Only bounded display hints cross this channel; native menus cannot authorize I/O.
    void unwrap(host.syncMenu(menuState)).catch((error: ClientError) =>
      setError(error),
    );
  }, [menuState]);

  const report = useCallback(
    (failure: ClientError, tabId = selectedTabRef.current) => {
      if (failure.code === "cancelled") return;
      if (
        ["disconnected", "unauthorized", "incompatible"].includes(failure.code)
      ) {
        generation.current++;
        closeConnectionDialog();
        setError(failure);
        setConnected(false);
        setTabs([]);
        setSelectedTabId(undefined);
        setSessions([]);
        void host.disconnect();
      } else if (tabId && tabsRef.current.some((tab) => tab.id === tabId)) {
        updateTab(tabId, {
          error: failure,
          errorMessageId: undefined,
          inputPaused: true,
        });
      } else setError(failure);
    },
    [],
  );

  const refresh = useCallback(async () => {
    refreshing.current++;
    const version = generation.current;
    try {
      const result = await unwrap(host.list());
      if (version === generation.current) {
        setSessions(result);
        setSessionsKnown(true);
      }
    } catch (error) {
      if (version === generation.current) report(error as ClientError);
    } finally {
      refreshing.current--;
    }
  }, [report]);

  useEffect(() => {
    let active = true;
    void Promise.all([unwrap(host.info()), unwrap(host.windowInfo())])
      .then(async ([next, windowState]) => {
        if (!active) return;
        setInfo(next);
        setWindowCount(windowState.count);
        workspaceSlot.current = windowState.workspaceSlot;
        setPeerWindow(!!windowState.peer);
        initialSession.current = windowState.initialSession;
        if (!windowState.incoming && !windowState.initialSession) {
          try {
            const saved = restoreWorkspace(
              localStorage.getItem(
                `${workspaceKey}.${windowState.workspaceSlot}`,
              ),
              next.endpoint,
            );
            if (saved) {
              const restored = saved.tabs.map((tab) => ({
                id: crypto.randomUUID(),
                settings: tab.settings,
                alias: tab.alias,
                lineDisplay: tab.lineDisplay,
                savedTarget: tab.target,
                dropped: false,
                inputPaused: false,
                workspaceRestored: true,
              }));
              setTabs(restored);
              setSelectedTabId(restored[saved.selected]?.id);
              if (saved.split)
                setSplitLayout({
                  axis: saved.split.axis,
                  first: restored[saved.split.first]!.id,
                  second: restored[saved.split.second]!.id,
                });
              pendingWorkspace.current = restored.some(
                (tab) => !!tab.savedTarget,
              );
            }
          } catch {
            setPreferenceError(true);
          }
        }
        setWindowStartup("ready");
        if (windowState.languagePreference)
          setLanguagePreference(windowState.languagePreference);
        if (windowState.connected) {
          setConnected(true);
          if (windowState.incoming) {
            const incoming = windowState.incoming;
            const id = crypto.randomUUID();
            setTabs([
              {
                id,
                attachment: incoming.attachment,
                alias: incoming.alias,
                settings: incoming.settings,
                inputPaused: incoming.inputPaused,
                dropped: false,
                restored: true,
                moveId: incoming.moveId,
              },
            ]);
            setSelectedTabId(id);
          }
          await refresh();
        } else if (
          next.autoConnect ||
          windowState.autoConnect ||
          startupAttempt > 0
        ) {
          actionBusy.current = true;
          try {
            await connect();
          } finally {
            actionBusy.current = false;
          }
        }
      })
      .catch((error: ClientError) => {
        if (active) {
          setWindowStartup("failed");
          report(error);
        }
      });
    return () => {
      active = false;
    };
  }, [report, refresh, startupAttempt]);
  useEffect(() => {
    if (!connected) return;
    const timer = setInterval(() => {
      if (!refreshing.current) void refresh();
    }, 1500);
    return () => clearInterval(timer);
  }, [connected, refresh]);

  async function connect() {
    setOperation("connecting");
    setError(undefined);
    generation.current++;
    setSessionsKnown(false);
    try {
      setInfo(await unwrap(host.connect()));
      setConnected(true);
      setInputPaused(false);
      await refresh();
    } catch (error) {
      closeConnectionDialog();
      report(error as ClientError);
    } finally {
      setOperation(undefined);
    }
  }

  useEffect(() => {
    if (!initialSession.current || !connected || !sessionsKnown || working)
      return;
    const target = sessions.find(
      (s) => s.session_id === initialSession.current && s.state === "open",
    );
    initialSession.current = undefined;
    if (target) void select(target);
    else
      report({
        code: "closed",
        message: "The requested Session is unavailable.",
      });
  }, [sessionsKnown, sessions, working, connected]);

  // Recovery only attaches listed live Sessions. It has no connection-creation or write path.
  useEffect(() => {
    if (
      !pendingWorkspace.current ||
      !connected ||
      !sessionsKnown ||
      working ||
      actionBusy.current
    )
      return;
    pendingWorkspace.current = false;
    setRestoringWorkspace(true);
    actionBusy.current = true;
    const version = generation.current;
    const selected = selectedTabRef.current;
    const candidates = tabsRef.current.slice();
    void (async () => {
      try {
        for (const tab of candidates) {
          if (version !== generation.current) break;
          if (!tab.savedTarget) continue;
          const session = workspaceSession(tab.savedTarget, sessions);
          if (session) await select(session, tab.settings, tab.id);
          else
            updateTab(tab.id, {
              error: { code: "closed", message: "Workspace target missing" },
              workspaceMissing: true,
            });
        }
        if (version === generation.current) setSelectedTabId(selected);
      } finally {
        actionBusy.current = false;
        setRestoringWorkspace(false);
      }
    })();
  }, [connected, sessionsKnown, sessions, working]);

  const workbenchPreferences: WorkbenchPreferences = {
    language: languagePreference,
    confirmTakeover,
    waitSeconds,
    sidebarVisible,
    sidebarView,
    sidebarWidth: sidebarWidth ?? null,
    auxiliaryVisible,
    auxiliaryWidth,
    panelVisible,
    panelTabOrder,
    panelTab,
    panelHeight,
    terminal: terminalDefaults,
  };
  function saveWorkbench(value: WorkbenchPreferences): boolean {
    try {
      localStorage.setItem(preferencesKey, JSON.stringify(value));
      return true;
    } catch {
      setPreferenceError(true);
      return false;
    }
  }
  useEffect(() => {
    saveWorkbench(workbenchPreferences);
  }, [
    languagePreference,
    sidebarVisible,
    sidebarView,
    sidebarWidth,
    confirmTakeover,
    waitSeconds,
    auxiliaryVisible,
    auxiliaryWidth,
    panelVisible,
    panelTabOrder,
    panelTab,
    panelHeight,
    terminalDefaults,
  ]);

  useEffect(() => {
    if (
      !workspaceReady ||
      !connected ||
      pendingWorkspace.current ||
      restoringWorkspace ||
      workspaceSlot.current === undefined ||
      !info
    )
      return;
    const snapshot: WorkspaceSnapshot = {
      endpoint: info.endpoint,
      selected: tabs.findIndex((tab) => tab.id === selectedTabId),
      ...(split
        ? {
            split: {
              axis: split.axis,
              first: tabs.findIndex((tab) => tab.id === split.first),
              second: tabs.findIndex((tab) => tab.id === split.second),
            },
          }
        : {}),
      tabs: tabs.map((tab) => ({
        alias: tab.alias,
        settings: tab.settings,
        lineDisplay: tab.lineDisplay,
        target:
          tab.savedTarget ??
          (() => {
            const session = sessions.find(
              (entry) => entry.session_id === tab.attachment?.sessionId,
            );
            return session
              ? {
                  sessionId: session.session_id,
                  reference: session.session_ref,
                  label: session.label,
                  transport: session.transport,
                  endpoint: session.endpoint,
                }
              : undefined;
          })(),
      })),
    };
    try {
      localStorage.setItem(
        `${workspaceKey}.${workspaceSlot.current}`,
        JSON.stringify(snapshot),
      );
    } catch {
      setPreferenceError(true);
    }
  }, [
    workspaceReady,
    connected,
    restoringWorkspace,
    info,
    tabs,
    selectedTabId,
    split,
    sessions,
  ]);

  async function disconnect() {
    preferences.current.clear();
    setSettingsTarget(undefined);
    closeConnectionDialog();
    setDiagnostics(undefined);
    setOperation("disconnecting");
    generation.current++;
    setTabs([]);
    setSelectedTabId(undefined);
    setConnected(false);
    setSessions([]);
    setError(undefined);
    try {
      await unwrap(host.disconnect());
    } catch (error) {
      report(error as ClientError);
    } finally {
      setOperation(undefined);
    }
  }

  async function select(
    destination: SessionSummary | SavedChannelTarget,
    settings?: TerminalSettings,
    replaceTabId?: string,
    newView = false,
  ) {
    const sessionId =
      "session_id" in destination ? destination.session_id : undefined;
    settings ??=
      (sessionId && preferences.current.get(sessionId)) || terminalDefaults;
    const selected = tabsRef.current.find(
      (tab) => tab.id === selectedTabRef.current,
    );
    if (sessionId && !newView && !replaceTabId && selected?.attachment) {
      const existing = tabsRef.current.find(
        (tab) => tab.attachment?.sessionId === sessionId,
      );
      if (existing) {
        setSelectedTabId(existing.id);
        return true;
      }
    }
    const target = replaceTabId
      ? tabsRef.current.find((tab) => tab.id === replaceTabId)
      : selected && !selected.attachment
        ? selected
        : undefined;
    if (replaceTabId && !target) return;
    if (!target && tabsRef.current.length >= 32) return;
    const tabId = target?.id ?? crypto.randomUUID();
    setOperation("attaching");
    setError(undefined);
    const version = generation.current;
    try {
      const { session, ...next } =
        "session_id" in destination
          ? {
              session: destination,
              ...(await unwrap(host.attach(destination.session_id, settings))),
            }
          : await unwrap(host.attach(destination, settings));
      const liveTarget = tabsRef.current.find((tab) => tab.id === target?.id);
      if (
        version !== generation.current ||
        (target &&
          (!liveTarget || liveTarget.attachment?.id !== target.attachment?.id))
      ) {
        await host.detach(next.id);
        return;
      }
      if (target?.attachment) await unwrap(host.detach(target.attachment.id));
      if (version !== generation.current) {
        await host.detach(next.id);
        return;
      }
      if (
        preferences.current.size >= 64 &&
        !preferences.current.has(session.session_id)
      )
        preferences.current.delete(preferences.current.keys().next().value!);
      preferences.current.set(session.session_id, settings);
      const tab: TerminalTab = {
        id: tabId,
        attachment: next,
        savedTarget: {
          sessionId: session.session_id,
          reference: session.session_ref,
          label: session.label,
          transport: session.transport,
          endpoint: session.endpoint,
        },
        workspaceRestored: target?.workspaceRestored,
        alias: liveTarget?.alias,
        lineDisplay: target?.lineDisplay,
        settings,
        inputPaused: false,
        dropped: false,
      };
      setTabs((tabs) =>
        target
          ? tabs.map((item) => (item.id === tabId ? tab : item))
          : [...tabs, tab],
      );
      setSelectedTabId(tabId);
      return true;
    } catch (error) {
      report(error as ClientError, target?.id);
    } finally {
      setOperation(undefined);
    }
  }

  async function splitTab(source: TerminalTab, axis: SplitLayout["axis"]) {
    if (!source.attachment || source.moving) return;
    const previous = splitRef.current;
    if (
      previous &&
      (previous.first === source.id || previous.second === source.id)
    ) {
      setSplitLayout({ ...previous, axis });
      return;
    }
    if (tabsRef.current.length >= 32) return;
    const version = generation.current;
    const original = source.attachment;
    setOperation("attaching");
    try {
      const next = await unwrap(
        host.attach(original.sessionId, source.settings, original.id),
      );
      const current = tabsRef.current.find((tab) => tab.id === source.id);
      if (
        version !== generation.current ||
        current?.attachment?.id !== original.id ||
        current.moving
      ) {
        await host.detach(next.id);
        return;
      }
      const duplicate: TerminalTab = {
        id: crypto.randomUUID(),
        attachment: next,
        settings: { ...source.settings },
        savedTarget: source.savedTarget,
        inputPaused: source.inputPaused,
        dropped: false,
      };
      setTabs([...tabsRef.current, duplicate]);
      setSplitLayout({ axis, first: source.id, second: duplicate.id });
      setSelectedTabId(duplicate.id);
    } catch (error) {
      report(error as ClientError, source.id);
    } finally {
      setOperation(undefined);
    }
  }

  async function detach(tab: TerminalTab) {
    if (tab.moving) return;
    setOperation("detaching");
    setError(undefined);
    try {
      if (tab.attachment) {
        const original = sessions.find(
          (row) => row.session_id === tab.attachment?.sessionId,
        );
        await unwrap(host.detach(tab.attachment.id));
        setDetachedTarget(original);
      }
      removeTab(tab.id);
      if (tab.attachment) void refresh();
    } catch (error) {
      report(error as ClientError, tab.id);
    } finally {
      setOperation(undefined);
    }
  }

  async function move(tab: TerminalTab) {
    if (!tab.attachment || tab.moving) return;
    updateTab(tab.id, { moving: true });
    try {
      await unwrap(host.moveTab(tab.attachment.id, tab.inputPaused, tab.alias));
      removeTab(tab.id);
    } catch (error) {
      updateTab(tab.id, {
        error: error as ClientError,
        errorMessageId: "tab.moveFailed",
      });
    } finally {
      updateTab(tab.id, { moving: false });
    }
  }

  async function acceptMove(tab: TerminalTab) {
    if (
      !tab.moveId ||
      !tab.attachment ||
      acceptingMoves.current.has(tab.moveId)
    )
      return;
    acceptingMoves.current.add(tab.moveId);
    try {
      await unwrap(host.acceptMovedTab(tab.moveId, tab.attachment.id));
      updateTab(tab.id, { moveId: undefined });
    } catch (error) {
      report(error as ClientError, tab.id);
    }
  }

  function rememberShared(session: SessionSummary) {
    if (peerWindow) return;
    try {
      const entries = restoreConnections(
        localStorage.getItem(connectionHistoryKey),
      );
      const request =
        connectionForSession(entries, session)?.request ??
        sharedPreset(session);
      if (!request) return;
      const next = recordConnection(
        entries,
        request,
        false,
        Date.now(),
        crypto.randomUUID(),
      );
      const serialized = JSON.stringify(next);
      if (serialized.length > maxConnectionHistoryLength)
        throw new Error("Connection history is full.");
      localStorage.setItem(connectionHistoryKey, serialized);
      window.dispatchEvent(new Event(connectionHighlightsChanged));
    } catch {
      setHistoryError(true);
    }
  }
  async function openConnection(
    request: ConnectionRequest,
    settings?: TerminalSettings,
    reuseExisting = false,
  ) {
    if (!connected || working || actionBusy.current)
      throw {
        code: "busy",
        message: "Connect to an idle Host first.",
      } satisfies ClientError;
    actionBusy.current = true;
    setOperation("opening");
    const version = generation.current;
    try {
      const checkHost = () => {
        if (version !== generation.current)
          throw {
            code: "cancelled",
            message: "Host changed during connection.",
          } satisfies ClientError;
      };
      let target: SessionSummary | undefined;
      if (reuseExisting) {
        const current = await unwrap(host.list());
        checkHost();
        target = current.find(
          (s) =>
            s.state === "open" &&
            s.transport === request.kind &&
            s.endpoint === presetEndpoint(request),
        );
      }
      if (!target) {
        const opened = await unwrap(host.openConnection(request));
        checkHost();
        const entries = await unwrap(host.list());
        checkHost();
        setSessions(entries);
        target = entries.find((entry) => entry.session_id === opened.sessionId);
      }
      if (!target || target.state !== "open")
        throw {
          code: "closed",
          message:
            "The created Session is unavailable. Refresh Sessions before trying again.",
        } satisfies ClientError;
      if (!(await select(target, settings, undefined, !reuseExisting)))
        throw {
          code: "cancelled",
          message: "Session attachment did not complete.",
        } satisfies ClientError;
    } finally {
      actionBusy.current = false;
      setOperation(undefined);
    }
  }

  function openSavedConnection(entry: ConnectionRecord) {
    if (working || actionBusy.current) return;
    setSelectedPreset(entry.request);
    setConnectionKind(entry.request.kind);
    if (!connected) void connect();
  }

  function tabForAction(action: Action): TerminalTab | undefined {
    const captured = "attachment" in action ? action.attachment : undefined;
    if (captured)
      return tabsRef.current.find(
        (tab) =>
          tab.attachment?.id === captured.id &&
          tab.attachment.sessionId === captured.sessionId,
      );
    if ("tabId" in action)
      return tabsRef.current.find((tab) => tab.id === action.tabId);
    return undefined;
  }

  function stateForTab(tab?: TerminalTab): MenuState {
    const session = sessions.find(
      (session) => session.session_id === tab?.attachment?.sessionId,
    );
    return {
      ...menuState,
      attachment: tab?.attachment,
      tabId: tab?.id,
      split: !!split && (split.first === tab?.id || split.second === tab?.id),
      busy:
        !!ubootTarget ||
        !!debugSendTarget ||
        !!recordingDialog ||
        hostSettingsOpen ||
        working ||
        !!closeTarget ||
        !!releaseTarget ||
        actionBusy.current ||
        !!fileDialog ||
        !!sshFileDialog ||
        transferSettingsOpen ||
        filePending ||
        !!tab?.moving,
      currentOpen: session?.state === "open",
      currentSerial: session?.transport === "serial",
      currentSSH: session?.transport === "ssh",
      leased: !!session?.lease,
      inputPaused: !!tab?.inputPaused,
      hexView: tab?.settings.view === "hex",
      lineDisplay: tab?.lineDisplay,
    };
  }

  function enabled(action: Action): boolean {
    const targeted =
      ("attachment" in action && !!action.attachment) || "tabId" in action;
    const tab = targeted ? tabForAction(action) : activeTab;
    if ((targeted && !tab) || !actionEnabled(action, stateForTab(tab)))
      return false;
    if (action.id === "terminal.stopRecording")
      return recordings.some(
        (record) =>
          record.id === action.recordingId &&
          record.sessionId === action.attachment.sessionId &&
          (record.state === "recording" || record.state === "starting"),
      );
    if (
      action.id === "file.send" ||
      action.id === "file.receive" ||
      action.id === "file.resume"
    )
      return sessions.some(
        (session) =>
          session.session_id === action.sessionId &&
          session.state === "open" &&
          (session.transport === "ssh"
            ? action.id !== "file.resume"
            : session.transport === "serial" && !session.lease),
      );
    return (
      action.id !== "session.attach" ||
      (attachment?.sessionId !== action.sessionId &&
        sessions.some(
          (session) =>
            session.session_id === action.sessionId && session.state === "open",
        ))
    );
  }

  async function execute(action: Action) {
    if (!isAction(action) || !enabled(action)) return;
    const targetTab = tabForAction(action);
    const terminal = targetTab
      ? terminals.current.get(targetTab.id)
      : undefined;
    switch (action.id) {
      case "session.copyAI": {
        if (copyingTarget.current) return;
        copyingTarget.current = true;
        setCopyPending(true);
        setCopyResult(undefined);
        try {
          await unwrap(host.copyAITarget(action.attachment.id, locale));
          setCopyResult({
            id: action.attachment.id,
            locale,
            message: "target.copied",
          });
        } catch {
          setCopyResult({
            id: action.attachment.id,
            locale,
            message: "target.failed",
          });
        } finally {
          copyingTarget.current = false;
          setCopyPending(false);
        }
        return;
      }
      case "host.releaseAll":
        setReleaseTarget({ id: null });
        return;
      case "session.release":
        setReleaseTarget({ id: action.sessionId });
        return;
      case "session.close": {
        if (info?.releaseAvailable) {
          setReleaseTarget({ id: { attachmentId: action.attachment.id } });
          return;
        }
        const session = sessions.find(
          (entry) => entry.session_id === action.attachment.sessionId,
        );
        if (session)
          setCloseTarget({
            attachment: { ...action.attachment },
            session: { ...session },
          });
        return;
      }
      case "window.new":
        await unwrap(host.newWindow()).catch(report);
        return;
      case "window.close":
        await unwrap(host.closeWindow()).catch(report);
        return;
      case "window.next":
      case "window.previous":
        await unwrap(
          host.focusWindow(action.id === "window.next" ? "next" : "previous"),
        ).catch(report);
        return;
      case "tab.new":
        newTab();
        return;
      case "tab.rename":
        setRenamingTab(action.tabId);
        return;
      case "tab.resetName":
        updateTab(action.tabId, { alias: undefined });
        return;
      case "tab.select":
        setSelectedTabId(action.tabId);
        return;
      case "tab.next":
      case "tab.previous": {
        const index = tabsRef.current.findIndex(
          (tab) => tab.id === selectedTabRef.current,
        );
        const next =
          (index +
            (action.id === "tab.next" ? 1 : -1) +
            tabsRef.current.length) %
          tabsRef.current.length;
        setSelectedTabId(tabsRef.current[next]?.id);
        return;
      }
      case "tab.splitRight":
      case "tab.splitDown":
        if (targetTab)
          await splitTab(
            targetTab,
            action.id === "tab.splitRight" ? "columns" : "rows",
          );
        return;
      case "view.single":
        setSplitLayout(undefined);
        return;
      case "tab.move":
        if (targetTab) await move(targetTab);
        return;
      case "file.send":
      case "file.resume":
      case "file.receive": {
        const target = sessions.find(
          (entry) =>
            entry.session_id === action.sessionId &&
            entry.state === "open" &&
            (entry.transport === "ssh" ||
              (entry.transport === "serial" && !entry.lease)),
        );
        if (
          target &&
          action.id === "file.resume" &&
          target.transport === "serial"
        ) {
          setResumeTarget({
            sessionId: target.session_id,
            name: target.label || target.session_ref,
          });
          return;
        }
        if (target?.transport === "ssh" && action.id !== "file.resume") {
          setSSHFileDialog({
            sessionId: target.session_id,
            name: target.label || target.session_ref,
            endpoint: target.endpoint,
            direction: action.id === "file.send" ? "send" : "receive",
          });
          return;
        }
        if (target?.transport === "serial")
          setFileDialog({
            sessionId: target.session_id,
            name: target.label || target.session_ref,
            direction: action.id === "file.send" ? "send" : "receive",
          });
        return;
      }
      case "connection.new":
      case "connection.serial":
        setConnectionKind("serial");
        return;
      case "connection.ssh":
        setConnectionKind("ssh");
        return;
      case "session.choose":
        setChoosingSession(true);
        setConnectionKind("serial");
        return;
      case "session.info":
        if (targetTab) setSelectedTabId(targetTab.id);
        setPanelVisible(true);
        setPanelTab("status");
        return;
      case "view.debug":
        setSidebarVisible(sidebarView !== "debug" || !sidebarVisible);
        setSidebarView("debug");
        return;
      case "view.sessions":
        setSidebarVisible(sidebarView !== "sessions" || !sidebarVisible);
        setSidebarView("sessions");
        return;
      case "view.sidebar":
        setSidebarVisible((value) => !value);
        return;
      case "view.auxiliary":
        setAuxiliaryVisible((visible) => !visible);
        return;
      case "view.panel":
        setPanelVisible((visible) => !visible);
        return;
      case "view.transfers":
      case "view.status":
      case "view.activity":
        setPanelVisible(true);
        setPanelTab(
          action.id === "view.transfers"
            ? "transfers"
            : action.id === "view.activity"
              ? "activity"
              : "status",
        );
        return;
      case "view.agentActivity":
        setAuxiliaryVisible(true);
        return;
      case "terminal.agentActivity":
        if (targetTab) setSelectedTabId(targetTab.id);
        setAgentActivityRevision((revision) => revision + 1);
        setAuxiliaryVisible(true);
        return;
      case "settings.display":
        setDisplayOpen(true);
        return;
      case "settings.transfers":
        setTransferSettingsOpen(true);
        return;
      case "settings.shortcuts":
        setShortcutsOpen(true);
        return;
      case "language.change":
        setLanguagePreference(action.locale);
        return;
      case "help.quick":
        setHelpOpen(true);
        return;
      case "help.diagnostics":
        setDiagnostics({ attachmentId: attachment?.id });
        return;
      case "terminal.copy":
        terminal?.copy();
        return;
      case "terminal.selectAll":
        terminal?.selectAll();
        return;
      case "terminal.scrollBottom":
        terminal?.scrollBottom();
        return;
      case "terminal.recording":
        setRecordingDialog({ attachment: action.attachment });
        return;
      case "terminal.stopRecording":
        actionBusy.current = true;
        try {
          await unwrap(host.stopRecording(action.recordingId));
        } catch (failure) {
          setRecordingDialog({
            attachment: action.attachment,
            error: clientErrorMessageId(failure),
          });
        } finally {
          actionBusy.current = false;
        }
        return;
      case "uboot.open":
        setUBootTarget({ ...action.attachment });
        return;
      case "send.open":
        setDebugSendTarget({ ...action.attachment });
        return;
      case "terminal.find":
        terminal?.find();
        return;
      case "terminal.fold":
        terminal?.expandCommandOutputs();
        return;
      case "terminal.paste":
        terminal?.paste();
        return;
      case "terminal.serialSizeInsert":
        terminal?.insertSizeCommand();
        return;
      case "terminal.timestamps":
      case "terminal.sequence":
      case "terminal.foldMarkers": {
        if (!targetTab) return;
        const key = (
          {
            "terminal.timestamps": "timestamps",
            "terminal.sequence": "sequence",
            "terminal.foldMarkers": "foldMarkers",
          } as const
        )[action.id];
        const value = targetTab.lineDisplay ?? defaultLineDisplay;
        updateTab(targetTab.id, {
          lineDisplay: { ...value, [key]: !value[key] },
        });
        return;
      }
      case "terminal.clear":
        terminal?.clear();
        return;
      case "terminal.focus":
        terminal?.focus();
        return;
      case "terminal.resume":
        if (targetTab)
          updateTab(targetTab.id, {
            inputPaused: false,
            error: undefined,
            errorMessageId: undefined,
          });
        setError(undefined);
        terminal?.focus();
        return;
      case "app.quit":
        await unwrap(host.quit()).catch(report);
        return;
    }
    actionBusy.current = true;
    try {
      switch (action.id) {
        case "setup.open":
          setAgentsOpen(true);
          break;
        case "logs.open":
          setRecordingDialog({
            attachment: connected ? attachment : undefined,
          });
          break;
        case "host.settings":
          setHostSettingsOpen(true);
          break;
        case "host.connect":
          if (windowStartup === "failed") {
            setWindowStartup("loading");
            setStartupAttempt((attempt) => attempt + 1);
            break;
          }
          await connect();
          break;
        case "host.disconnect":
          await disconnect();
          break;
        case "session.refresh":
          await refresh();
          break;
        case "connection.settings": {
          const item = sessions.find((s) => s.session_id === action.sessionId);
          if (item)
            settingsFor(
              item,
              connectionForSession(highlightProfiles.entries, item),
            );
          break;
        }
        case "session.attach": {
          const target = sessions.find(
            (entry) => entry.session_id === action.sessionId,
          );
          if (target?.state === "open" && (await select(target)))
            rememberShared(target);
          break;
        }
        case "tab.close":
        case "tab.closeEmpty":
          if (targetTab) await detach(targetTab);
          break;
      }
    } finally {
      actionBusy.current = false;
    }
  }
  const dispatch = (action: Action) => {
    void execute(action);
  };
  dispatchRef.current = dispatch;

  function showSessionActions(
    event: MouseEvent<HTMLElement>,
    item?: SessionSummary,
    directoryEntries?: MenuPopupRequest["entries"],
  ) {
    const attachedTabs = item
      ? tabs.filter((tab) => tab.attachment?.sessionId === item.session_id)
      : [];
    const liveEntries = item
      ? sessionMenu(
          stateForTab(
            attachedTabs.find((tab) => tab.id === selectedTabId) ??
              attachedTabs[0],
          ),
          item.session_id,
          item.state === "open" && (item.transport === "ssh" || !item.lease),
          item.transport === "serial",
          item.transport === "ssh",
        ).map((entry) =>
          entry.id === "session.release"
            ? {
                ...entry,
                endpoint: item.endpoint,
                enabled: entry.enabled && item.state === "open",
              }
            : entry,
        )
      : [];
    openContext(
      event,
      directoryEntries
        ? [
            ...directoryEntries,
            ...liveEntries.filter(
              (entry) =>
                entry.id !== "connection.settings" &&
                (entry.id !== "tab.close" || attachedTabs.length === 1),
            ),
          ]
        : liveEntries,
    );
  }

  function openContext(
    event: MouseEvent<HTMLElement>,
    entries: MenuPopupRequest["entries"],
    terminalFocus?: () => void,
  ) {
    event.preventDefault();
    const opener = event.currentTarget;
    const rect = opener.getBoundingClientRect();
    setMenuContext({
      entries,
      opener,
      terminalFocus,
      x: event.clientX || rect.left,
      y: event.clientY || rect.bottom,
    });
  }

  function showTerminalActions(
    event: MouseEvent<HTMLElement>,
    tab: TerminalTab,
  ) {
    const captured = tab.attachment;
    if (!captured) return;
    const activeRecords = recordings.filter(
      (record) =>
        record.sessionId === captured.sessionId &&
        ["starting", "recording", "stopping"].includes(record.state),
    );
    const record = activeRecords.length === 1 ? activeRecords[0] : undefined;
    const entries = terminalContextMenu(
      stateForTab(tab),
      terminals.current.get(tab.id)?.hasSelection() ?? false,
      activeRecords.length
        ? { id: record?.id, stopping: record?.state === "stopping" }
        : undefined,
    );
    openContext(event, entries, () => {
      if (
        visibleTab(tab.id) &&
        tabsRef.current.some(
          (view) => view.id === tab.id && view.attachment?.id === captured.id,
        )
      )
        terminals.current.get(tab.id)?.focus();
    });
  }

  const retained =
    detachedTarget &&
    sessions.find(
      (row) =>
        row.session_id === detachedTarget.session_id &&
        row.session_ref === detachedTarget.session_ref &&
        row.state === "open",
    );
  const hostStatus =
    operation === "connecting"
      ? t("workbench.connecting")
      : operation === "disconnecting"
        ? t("workbench.disconnecting")
        : connected
          ? t("workbench.connected")
          : error
            ? t("workbench.failed")
            : t("workbench.disconnected");
  // Cached state is only an input guard; the Host still checks every write.
  const writable =
    connected &&
    !working &&
    current?.state === "open" &&
    !current.lease &&
    current.control?.writable !== false &&
    !controlBlocked.has(current.session_id) &&
    !inputPaused;
  // Distinguish pending/failed operations from a successfully loaded empty list
  // instead of using the same empty-state heading for every unattached view.
  const emptyTitle = operation
    ? {
        connecting: t("workbench.connecting"),
        disconnecting: t("workbench.disconnecting"),
        attaching: t("workbench.attaching"),
        detaching: t("workbench.detaching"),
        opening: t("workbench.opening"),
      }[operation]
    : !connected
      ? error
        ? t("workbench.unavailable")
        : t("workbench.noHost")
      : error
        ? t("workbench.sessionUnavailable")
        : sessions.length === 0
          ? t("workbench.noSessions")
          : t("workbench.select");
  const emptyHint = working
    ? t("workbench.wait")
    : !connected
      ? error
        ? t("workbench.retryHint")
        : t("workbench.connectHint")
      : sessions.length === 0
        ? t("session.emptyHint")
        : t("workbench.selectHint");

  const inputStatus = attachment
    ? current?.state !== "open"
      ? t("workbench.readOnly")
      : current.lease
        ? t("workbench.leaseReadOnly")
        : inputPaused ||
            current.control?.writable === false ||
            controlBlocked.has(current.session_id)
          ? t("workbench.paused")
          : terminalSettings.view === "hex"
            ? t("terminal.hex")
            : t("workbench.enabled")
    : t("workbench.unattached");

  const canDropFiles =
    connected &&
    !working &&
    !filePending &&
    !fileDialog &&
    !sshFileDialog &&
    !transferSettingsOpen &&
    !displayOpen &&
    !shortcutsOpen &&
    !connectionKind &&
    !settingsTarget &&
    !resumeTarget &&
    current?.state === "open" &&
    (current.transport === "ssh" || !current.lease) &&
    (current.transport === "serial" || current.transport === "ssh");
  async function dropFiles(files: File[]) {
    if (!files.length) return;
    if (
      !canDropFiles ||
      !current ||
      dropPending.current ||
      batchPending.current
    ) {
      setFileError("file.dropUnavailable");
      setPanelVisible(true);
      return;
    }
    const target = current;
    const epoch = generation.current;
    dropPending.current = true;
    setFilePending(true);
    setFileError("");
    try {
      const initial = await unwrap(
        host.selectDroppedFiles(target.session_id, files),
      );
      if (epoch !== generation.current) return;
      const common = {
        sessionId: target.session_id,
        name: target.label || target.session_ref,
        direction: "send" as const,
        initial,
      };
      if (target.transport === "ssh")
        setSSHFileDialog({ ...common, endpoint: target.endpoint });
      else setFileDialog(common);
    } catch (e) {
      setFileError(clientErrorMessageId(e));
      setPanelVisible(true);
    } finally {
      dropPending.current = false;
      setFilePending(false);
    }
  }
  return (
    <div
      className={`app ${sidebarVisible ? "" : "sidebar-hidden"}`}
      onDragOver={(event) => {
        if (event.dataTransfer.types.includes("Files")) {
          event.preventDefault();
          setDraggingFiles(true);
          event.dataTransfer.dropEffect = canDropFiles ? "copy" : "none";
        }
      }}
      onDragLeave={(event) => {
        if (
          !(event.relatedTarget instanceof Node) ||
          !event.currentTarget.contains(event.relatedTarget)
        )
          setDraggingFiles(false);
      }}
      onDrop={(event) => {
        event.preventDefault();
        setDraggingFiles(false);
        void dropFiles(Array.from(event.dataTransfer.files));
      }}
    >
      {hostSettingsOpen && (
        <HostSettingsDialog
          t={t}
          onBackground={async (enabled) => {
            const version = generation.current;
            const next = await unwrap(host.setBackgroundMCP(enabled));
            if (version === generation.current) setInfo(next);
            return next;
          }}
          onClose={() => setHostSettingsOpen(false)}
          onApply={async (endpoint) => {
            // Fence pending list/attach work before changing the Main-owned endpoint.
            generation.current++;
            const next = await unwrap(host.saveHostEndpoint(endpoint));
            preferences.current.clear();
            pendingWorkspace.current = false;
            setSettingsTarget(undefined);
            closeConnectionDialog();
            setDiagnostics(undefined);
            setTabs([]);
            setSelectedTabId(undefined);
            setSessions([]);
            setSessionsKnown(false);
            setConnected(false);
            setError(undefined);
            setInfo(next);
            return next;
          }}
        />
      )}
      {recordingDialog && (
        <RecordingDialog
          attachment={recordingDialog.attachment}
          records={recordings}
          t={t}
          initialError={recordingDialog.error}
          onClose={() => setRecordingDialog(undefined)}
        />
      )}
      {ubootTarget && (
        <UBootDialog
          attachment={ubootTarget}
          t={t}
          onClose={() => setUBootTarget(undefined)}
        />
      )}
      {debugSendTarget && (
        <DebugSendDialog
          attachment={debugSendTarget}
          t={t}
          onClose={() => setDebugSendTarget(undefined)}
        />
      )}
      {draggingFiles && (
        <div className="file-drop-hint" role="status">
          {canDropFiles
            ? `${t("file.dropHint")} · ${current?.label || current?.session_ref}`
            : t("file.dropUnavailable")}
        </div>
      )}
      {transferSettingsOpen && (
        <TransferSettings
          t={t}
          onClose={() => setTransferSettingsOpen(false)}
        />
      )}
      {displayOpen && (
        <DisplaySettingsDialog
          value={display}
          terminalDefaults={terminalDefaults}
          t={t}
          onApply={(value, defaults) => {
            if (
              !saveWorkbench({ ...workbenchPreferences, terminal: defaults }) ||
              !saveDisplay(value)
            )
              return false;
            setTerminalDefaults(defaults);
            setPreferenceError(false);
            return true;
          }}
          onClose={() => setDisplayOpen(false)}
        />
      )}
      {shortcutsOpen && (
        <ShortcutSettings
          value={shortcuts}
          mac={mac}
          t={t}
          onClose={() => setShortcutsOpen(false)}
          onApply={(bindings) => {
            if (!isShortcutBindings(bindings)) return false;
            try {
              localStorage.setItem(
                shortcutStorageKey,
                JSON.stringify(bindings),
              );
            } catch {
              return false;
            }
            setShortcuts(bindings);
            return true;
          }}
        />
      )}
      {fileCloseBlocked && (
        <FileCloseNotice t={t} onClose={() => setFileCloseBlocked(false)} />
      )}
      {resumeTarget && connected && (
        <ResumeDialog
          {...resumeTarget}
          t={t}
          onResume={resumeTransfer}
          onClose={() => setResumeTarget(undefined)}
        />
      )}
      {fileDialog && connected && (
        <FileDialog
          key={fileDialog.sessionId + fileDialog.direction}
          {...fileDialog}
          t={t}
          onStart={startTransfer}
          onClose={() => setFileDialog(undefined)}
        />
      )}
      {sshFileDialog && connected && (
        <SSHFileDialog
          {...sshFileDialog}
          t={t}
          onStart={startSSHTransfer}
          onClose={() => setSSHFileDialog(undefined)}
        />
      )}
      {protectDraft && (
        <dialog
          ref={(el) => {
            if (el && !el.open) el.showModal();
          }}
          onCancel={() => setProtectDraft(undefined)}
          className="connection-dialog"
          role="alertdialog"
        >
          <p>
            {t("control.warning")} {protectDraft.session_ref} ·{" "}
            {protectDraft.endpoint} · {protectDraft.control?.operation_id}
          </p>
          <button onClick={() => void applyProtection(protectDraft)}>
            {t("control.confirm")}
          </button>
          <button onClick={() => setProtectDraft(undefined)}>
            {t("control.dismiss")}
          </button>
        </dialog>
      )}
      {settingsCard && (
        <dialog
          ref={(el) => {
            if (el && !el.open) el.showModal();
          }}
          onCancel={() => setSettingsCard(undefined)}
          className="connection-dialog"
          onKeyDown={(e) => {
            if (e.key === "Escape") setSettingsCard(undefined);
          }}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              saveCard();
            }}
          >
            <h2>
              {t(
                settingsCard.rename
                  ? "directory.rename"
                  : "connection.settings",
              )}
            </h2>
            <p>
              {settingsCard.session?.session_ref}{" "}
              {settingsCard.session?.endpoint}
            </p>
            {!settingsCard.rename && (
              <>
                <label>
                  <input
                    type="checkbox"
                    checked={confirmTakeover}
                    onChange={(e) => setConfirmTakeover(e.target.checked)}
                  />
                  {t("control.ask")}
                </label>
                <label>
                  {t("control.waitLimit")}
                  <input
                    type="number"
                    min={1}
                    max={3600}
                    value={waitSeconds}
                    onChange={(e) => {
                      const v = e.target.valueAsNumber;
                      if (Number.isInteger(v) && v >= 1 && v <= 3600)
                        setWaitSeconds(v);
                    }}
                  />
                </label>
              </>
            )}
            <label>
              {t("connection.label")}
              <input
                autoFocus
                maxLength={128}
                value={connectionAlias}
                onChange={(e) => {
                  setCardError(false);
                  setConnectionAlias(e.target.value);
                }}
              />
            </label>
            {cardError && <p role="alert">{t("directory.editFailed")}</p>}
            <button type="submit">{t("connection.savePreset")}</button>
            <button type="button" onClick={() => setSettingsCard(undefined)}>
              {t("connection.cancel")}
            </button>
          </form>
        </dialog>
      )}
      {connectionKind && (connected || browsingHistory) && (
        <ConnectionDialog
          key={connectionKind}
          initialPreset={selectedPreset}
          ready={connected && !working}
          chooseExisting={choosingSession}
          browseHistory={browsingHistory}
          historyOnly={!connected}
          picker={
            <>
              {" "}
              <div className="section-heading">
                <h2>
                  {t("workbench.sessions")}{" "}
                  <span className="session-count">{sessions.length}</span>
                </h2>
                <button
                  type="button"
                  className="quiet icon-button"
                  aria-label={t("session.refresh")}
                  title={t("session.refresh")}
                  disabled={!connected || working}
                  onClick={() => dispatch({ id: "session.refresh" })}
                >
                  <Icon name="refresh" />
                </button>
              </div>
              <SessionList
                t={t}
                locateTarget={locateTarget}
                debugIds={
                  new Set(
                    debug.snapshot?.operations
                      .map((r) => r.session_id)
                      .filter(Boolean),
                  )
                }
                debugLabel={t("debug.title")}
                onDebug={() => {
                  closeConnectionDialog();
                  setSidebarView("debug");
                  setSidebarVisible(true);
                }}
                sessions={sessions}
                selected={attachment?.sessionId}
                disabled={!connected || working}
                emptyMessage={
                  connected ? t("workbench.noResults") : t("workbench.listHint")
                }
                onSelect={async (item) => {
                  const attached = await select(
                    item,
                    undefined,
                    undefined,
                    !choosingSession,
                  );
                  if (attached) {
                    rememberShared(item);
                    closeConnectionDialog();
                  }
                }}
                onContextMenu={(event, item) => {
                  closeConnectionDialog();
                  showSessionActions(event, item);
                }}
              />
            </>
          }
          kind={connectionKind}
          terminalDefaults={terminalDefaults}
          sshAvailable={!!info?.sshAvailable}
          sshAdvanced={!!info?.sshAdvanced}
          t={t}
          onOpen={openConnection}
          onStorageError={() => setHistoryError(true)}
          onClose={closeConnectionDialog}
        />
      )}
      {diagnostics && connected && (
        <DiagnosticsDialog
          attachmentId={diagnostics.attachmentId}
          t={t}
          onClose={() => setDiagnostics(undefined)}
        />
      )}
      {releaseTarget && connected && (
        <ReleaseDialog
          id={releaseTarget.id}
          t={t}
          onClose={() => setReleaseTarget(undefined)}
          onRefresh={refresh}
        />
      )}
      {closeTarget && connected && (
        <CloseSessionDialog
          target={closeTarget.session}
          t={t}
          onClose={() => setCloseTarget(undefined)}
          onConfirm={async () => {
            const captured = closeTarget.attachment;
            const targetTab = tabsRef.current.find(
              (tab) =>
                tab.attachment?.id === captured.id &&
                tab.attachment.sessionId === captured.sessionId,
            );
            if (!targetTab || targetTab.moving || actionBusy.current)
              throw { code: "cancelled" };
            actionBusy.current = true;
            updateTab(targetTab.id, { inputPaused: true });
            try {
              await unwrap(host.closeSession(captured.id));
              await refresh();
            } finally {
              actionBusy.current = false;
            }
          }}
        />
      )}
      <WorkbenchMenu
        state={menuState}
        t={t}
        execute={dispatch}
        enabled={enabled}
        context={menuContext}
        onContextClose={() => setMenuContext(undefined)}
        helpOpen={helpOpen}
        onHelpClose={() => setHelpOpen(false)}
        onOpenProjectHomepage={() =>
          void unwrap(host.openProjectHomepage()).catch(report)
        }
      />
      <div
        className="workspace"
        style={
          {
            "--sidebar-width": `${sidebarVisible ? visibleSidebarWidth : 0}px`,
            "--auxiliary-width": `${showAuxiliary ? visibleAuxiliaryWidth : 0}px`,
          } as CSSProperties
        }
      >
        <div className="activity-rail" aria-label={t("workbench.navigation")}>
          <button
            className="rail-button"
            aria-label={t("workbench.toggleSessions")}
            title={t("workbench.toggleSessions")}
            aria-expanded={sidebarVisible && sidebarView === "sessions"}
            aria-pressed={sidebarVisible && sidebarView === "sessions"}
            aria-controls="session-sidebar"
            onClick={() => dispatch({ id: "view.sessions" })}
          >
            <Icon name="terminal" />
          </button>
          <button
            className="rail-button"
            aria-label={t("directory.lan")}
            title={t("directory.lan")}
            aria-expanded={sidebarVisible && sidebarView === "lan"}
            aria-pressed={sidebarVisible && sidebarView === "lan"}
            aria-controls="session-sidebar"
            onClick={() => {
              setSidebarVisible(!sidebarVisible || sidebarView !== "lan");
              setSidebarView("lan");
            }}
          >
            <Icon name="lan" />
          </button>
          <button
            className="rail-button"
            aria-label={t("debug.title")}
            title={t("debug.title")}
            aria-pressed={sidebarVisible && sidebarView === "debug"}
            aria-controls="session-sidebar"
            onClick={() => dispatch({ id: "view.debug" })}
          >
            <Icon name="debug" />
          </button>
          <span
            className={`rail-host ${connected ? "online" : ""}`}
            title={hostStatus}
          >
            <span className="dot" />
          </span>
        </div>
        <aside
          id="session-sidebar"
          className="sidebar"
          aria-label={
            sidebarView === "lan"
              ? t("directory.lan")
              : sidebarView === "debug"
                ? t("debug.title")
                : t("view.sidebar")
          }
          hidden={!sidebarVisible}
        >
          <div
            hidden={sidebarView !== "sessions"}
            className="session-sidebar-content"
          >
            <TerminalDirectory
              catalogHost={
                connected && info?.savedChannels ? info.endpoint : undefined
              }
              canManageChannels={info?.management === true}
              onAttachChannel={(target) => {
                void select(target);
              }}
              orderScope={JSON.stringify([peerWindow, info?.endpoint ?? ""])}
              folderScope={
                info && (peerWindow ? "peer:" + info.endpoint : "local")
              }
              t={t}
              visible={sidebarVisible && sidebarView === "sessions"}
              rows={directoryTabs}
              localSessionIds={
                new Map(
                  tabs.flatMap((tab) =>
                    tab.attachment
                      ? [[tab.id, tab.attachment.sessionId] as const]
                      : [],
                  ),
                )
              }
              selected={selectedTabId}
              history={peerWindow ? [] : highlightProfiles.entries}
              sessions={sessions}
              onContext={showSessionActions}
              onSelect={setSelectedTabId}
              onAttach={(session) =>
                dispatch({
                  id: "session.attach",
                  sessionId: session.session_id,
                })
              }
              policies={policies}
              onSavedProtection={savedProtection}
              onSettings={settingsFor}
              onOpen={openSavedConnection}
              onProtect={(session) => requestProtection(session)}
            />
          </div>
          <div
            className="session-sidebar-content"
            hidden={sidebarView !== "lan"}
          >
            <LanDirectory
              visible={sidebarVisible && sidebarView === "lan"}
              t={t}
            />
          </div>
          <div
            hidden={sidebarView !== "debug"}
            className="debug-sidebar-content"
          >
            <DebugSidebar
              {...debug}
              connected={connected}
              sessions={sessions}
              t={t}
              refresh={() => void debug.refresh()}
              locate={(id) => {
                setSidebarView("sessions");
                setSidebarVisible(true);
                setConnectionKind("serial");
                setChoosingSession(true);
                setLocateTarget((previous) => ({
                  id,
                  revision: (previous?.revision ?? 0) + 1,
                }));
              }}
            />
          </div>
          <section
            hidden={sidebarView === "lan"}
            className="host-panel"
            aria-label={t("workbench.host")}
          >
            <h2>{t("workbench.host")}</h2>
            <div className="host-connection">
              <div
                role="status"
                className={`connection ${connected ? "online" : error ? "failed" : ""}`}
              >
                <span className="dot" aria-hidden="true" />
                {hostStatus}
              </div>
              <code className="host-endpoint" title={info?.endpoint}>
                {info?.endpoint ?? t("workbench.loading")}
              </code>
            </div>
            <button
              className={connected ? "" : "primary"}
              disabled={working}
              onClick={() =>
                dispatch({ id: connected ? "host.disconnect" : "host.connect" })
              }
            >
              <Icon name="plug" />
              {operation === "connecting"
                ? t("connection.opening")
                : operation === "disconnecting"
                  ? t("workbench.disconnecting")
                  : connected
                    ? t("host.disconnect")
                    : error
                      ? t("workbench.retry")
                      : t("host.connect")}
            </button>
            <p className="host-hint">{t("workbench.detachHint")} </p>
          </section>
          {sidebarVisible && (
            <SidebarResizer
              width={visibleSidebarWidth}
              maximum={maximumSidebarWidth}
              defaultWidth={defaultSidebarWidth}
              label={t("view.resizeSidebar")}
              hint={t("view.resizeSidebarHelp")}
              onResize={setSidebarWidth}
            />
          )}
        </aside>
        <main aria-label={t("workbench.terminal")}>
          <div className="terminal-toolbar">
            <TerminalTabs
              tabs={tabSummaries}
              renaming={renamingTab}
              onRename={setRenamingTab}
              onFinishRename={(id, alias) => {
                if (alias !== undefined)
                  updateTab(id, { alias: alias || undefined });
                setRenamingTab(undefined);
              }}
              selected={selectedTabId}
              disabled={working}
              t={t}
              onNew={() => dispatch({ id: "tab.new" })}
              onReorder={(source, target, position) => {
                if (
                  menuState.busy ||
                  actionBusy.current ||
                  tabsRef.current.some(
                    (tab) =>
                      (tab.id === source || tab.id === target) && tab.moving,
                  )
                )
                  return;
                setTabs(reorderTabs(tabsRef.current, source, target, position));
              }}
              onSelect={(tabId) => dispatch({ id: "tab.select", tabId })}
              onClose={(tabId) => {
                const tab = tabs.find((tab) => tab.id === tabId);
                if (tab)
                  dispatch(
                    tab.attachment
                      ? { id: "tab.close", attachment: tab.attachment }
                      : { id: "tab.closeEmpty", tabId },
                  );
              }}
              onContextMenu={(event, tabId) =>
                openContext(
                  event,
                  tabMenu(stateForTab(tabs.find((tab) => tab.id === tabId))),
                )
              }
            />
            {attachment && current?.transport === "serial" && (
              <button
                className="terminal-settings-button quiet"
                aria-label={t("terminal.settings")}
                title={terminalSettings.description || t("terminal.settings")}
                disabled={
                  working ||
                  !!activeTab?.moving ||
                  !!fileDialog ||
                  filePending ||
                  current.state !== "open"
                }
                onClick={() => setSettingsTarget(attachment)}
              >
                {terminalSettings.encoding.toUpperCase()} ·{" "}
                {t(
                  terminalSettings.view === "hex"
                    ? "terminal.hex"
                    : "terminal.text",
                )}
                {terminalSettings.description && (
                  <span className="terminal-description">
                    {terminalSettings.description}
                  </span>
                )}
              </button>
            )}
          </div>
          {settingsTarget && (
            <TerminalSettingsDialog
              t={t}
              value={terminalSettings}
              onClose={() => setSettingsTarget(undefined)}
              onApply={async (settings) => {
                const target = sessions.find(
                  (entry) => entry.session_id === settingsTarget.sessionId,
                );
                if (
                  attachment?.id === settingsTarget.id &&
                  connected &&
                  !working &&
                  !activeTab?.moving &&
                  target?.state === "open"
                )
                  await select(target, settings, activeTab?.id);
              }}
            />
          )}
          <div className="notices" aria-label={t("workbench.notices")}>
            {activeTab?.workspaceRestored && (
              <div role="status" className="notice">
                {t("workspace.hint")}
              </div>
            )}
            {preferenceError && (
              <div role="alert" className="notice">
                {t("workspace.storageError")}
              </div>
            )}
            {activeTab?.restored && (
              <div role="status" className="notice">
                {t("tab.restoreHint")}
              </div>
            )}
            {activeTab?.moving && (
              <div role="status" className="notice">
                {t("tab.moving")}
              </div>
            )}
            {(historyError || highlightProfiles.failed) && (
              <div role="alert" className="notice">
                {t("history.storageError")}
              </div>
            )}
            {displayError && (
              <div role="alert" className="notice">
                {t("display.storageError")}
              </div>
            )}
            {shortcuts["terminal.find"] === "" &&
              Object.values(shortcuts).includes("Ctrl+Shift+F") && (
                <div role="status" className="notice">
                  {t("search.conflict")}
                  <button onClick={() => setShortcutsOpen(true)}>
                    {t("settings.shortcuts")}
                  </button>
                </div>
              )}
            {info?.lifetime === "attachment" && connected && (
              <div className="notice">{t("workbench.attachmentHost")} </div>
            )}
            {error && (
              <div role="alert" className="notice error">
                {activeTab?.workspaceMissing
                  ? t("workspace.missing")
                  : activeTab?.errorMessageId
                    ? t(activeTab.errorMessageId)
                    : hostRecoveryMessage(error, t)}
                {inputPaused &&
                  connected &&
                  attachment &&
                  current?.state === "open" &&
                  !current.lease && (
                    <button
                      onClick={() =>
                        dispatch({ id: "terminal.resume", attachment })
                      }
                    >
                      {t("terminal.resume")}
                    </button>
                  )}
              </div>
            )}
            {attachment && dropped && (
              <div role="status" className="notice">
                {t("workbench.dropped")}
              </div>
            )}
            {current?.lease && (
              <div role="status" className="notice notice-lease">
                {t("workbench.lease")} · {current.lease.type}
              </div>
            )}
            {attachment && current?.state !== "open" && (
              <div className="notice">{t("workbench.closedHint")}</div>
            )}
          </div>
          <div
            className={`terminal-layout ${split ? `split-${split.axis}` : ""}`}
          >
            {tabs.map(
              (tab) =>
                (tab.attachment || visibleTab(tab.id)) && (
                  <div
                    key={tab.attachment?.id ?? tab.id}
                    className={`terminal-pane ${tab.id === selectedTabId ? "focused-pane" : ""}`}
                    hidden={!visibleTab(tab.id)}
                    data-pane-tab={tab.id}
                    style={{ order: split?.second === tab.id ? 1 : 0 }}
                    onPointerDownCapture={() => {
                      if (
                        visibleTab(tab.id) &&
                        !menuState.busy &&
                        !actionBusy.current
                      )
                        setSelectedTabId(tab.id);
                    }}
                    onFocusCapture={() => {
                      if (
                        visibleTab(tab.id) &&
                        !menuState.busy &&
                        !actionBusy.current
                      )
                        setSelectedTabId(tab.id);
                    }}
                  >
                    {split && (
                      <div className="split-pane-heading">
                        <button
                          type="button"
                          onClick={() => {
                            setSelectedTabId(tab.id);
                            terminals.current.get(tab.id)?.focus();
                          }}
                          disabled={menuState.busy}
                        >
                          {sessions.find(
                            (session) =>
                              session.session_id === tab.attachment?.sessionId,
                          )?.label ||
                            tab.savedTarget?.label ||
                            t("tab.empty")}{" "}
                          ·{" "}
                          {t(
                            tab.id === selectedTabId
                              ? "split.focused"
                              : "split.focus",
                          )}
                        </button>
                        <button
                          type="button"
                          className="quiet"
                          aria-label={t("tab.close")}
                          disabled={menuState.busy || tab.moving}
                          onClick={() =>
                            dispatch(
                              tab.attachment
                                ? {
                                    id: "tab.close",
                                    attachment: tab.attachment,
                                  }
                                : { id: "tab.closeEmpty", tabId: tab.id },
                            )
                          }
                        >
                          ×
                        </button>
                      </div>
                    )}
                    {tab.attachment ? (
                      <TerminalView
                        ref={(controls) => {
                          if (controls) terminals.current.set(tab.id, controls);
                          else terminals.current.delete(tab.id);
                        }}
                        attachment={tab.attachment}
                        targetName={
                          sessions.find(
                            (entry) =>
                              entry.session_id === tab.attachment?.sessionId,
                          )?.label || tab.attachment.sessionId
                        }
                        t={t}
                        settings={tab.settings}
                        display={display}
                        lineDisplay={tab.lineDisplay}
                        onZoom={zoomDisplay}
                        visible={visibleTab(tab.id)}
                        focused={tab.id === selectedTabId}
                        highlightRules={
                          highlightProfiles.entries.find(
                            (entry) =>
                              entry.id === tab.settings.highlightProfile,
                          )?.highlights ?? emptyHighlightRules
                        }
                        controlVersion={
                          sessions.find(
                            (entry) =>
                              entry.session_id === tab.attachment?.sessionId,
                          )?.control?.version
                        }
                        writable={
                          !ubootTarget &&
                          !debugSendTarget &&
                          !agentsOpen &&
                          !recordingDialog &&
                          !hostSettingsOpen &&
                          tab.id === selectedTabId &&
                          writable &&
                          !tab.moving &&
                          !tab.moveId &&
                          !fileDialog &&
                          !sshFileDialog &&
                          !filePending &&
                          !settingsTarget
                        }
                        onReady={() => void acceptMove(tab)}
                        onError={(failure) => report(failure, tab.id)}
                        onDropped={() => updateTab(tab.id, { dropped: true })}
                        onContextMenu={(event) =>
                          showTerminalActions(event, tab)
                        }
                      />
                    ) : (
                      <div className="terminal-empty" aria-busy={working}>
                        <div className="empty-message">
                          <div>
                            <h3>
                              {tab.id === selectedTabId
                                ? emptyTitle
                                : t("tab.empty")}
                            </h3>
                            <p>{emptyHint}</p>
                          </div>
                        </div>
                      </div>
                    )}
                  </div>
                ),
            )}
            {agentsOpen && (
              <AgentIntegration
                key={String(connected) + (info?.endpoint ?? "")}
                endpoint={info?.endpoint}
                t={t}
                status={hostStatus}
                openMenu={openContext}
                onHostSettings={() => dispatch({ id: "host.settings" })}
                permissionRevision={permissionRevision}
                onPermissions={(id) =>
                  info && setPermissionTarget({ endpoint: info.endpoint, id })
                }
                onActivity={() => dispatch({ id: "view.agentActivity" })}
                onClose={() => {
                  setMenuContext(undefined);
                  setAgentsOpen(false);
                }}
              />
            )}
            {tabs.length === 0 && !agentsOpen && (
              <WelcomePage
                onAgents={() => setAgentsOpen(true)}
                history={peerWindow ? [] : highlightProfiles.entries}
                locale={locale}
                t={t}
                working={working}
                status={!connected || working ? emptyTitle : undefined}
                canConnect={enabled({ id: "connection.new" })}
                canAttach={enabled({ id: "session.choose" })}
                onNewConnection={() => dispatch({ id: "connection.new" })}
                onAttachSession={() => dispatch({ id: "session.choose" })}
                onRecent={openSavedConnection}
                onViewAll={
                  peerWindow
                    ? undefined
                    : () => {
                        setBrowsingHistory(true);
                        setConnectionKind("serial");
                      }
                }
                onGitHub={() =>
                  void unwrap(host.openProjectHomepage()).catch(report)
                }
                onDocumentation={() =>
                  void unwrap(host.openProjectDocumentation()).catch(report)
                }
                onSettings={() => dispatch({ id: "settings.display" })}
              />
            )}
          </div>
          <BottomPanel
            height={panelHeight}
            onHeight={setPanelHeight}
            visible={panelVisible}
            tab={panelTab}
            onTab={setPanelTab}
            tabOrder={panelTabOrder}
            onTabOrder={setPanelTabOrder}
            onClose={() => dispatch({ id: "view.panel" })}
            t={t}
            activity={
              <ActivityPanel
                key={attachment?.id ?? "empty"}
                attachmentId={connected ? attachment?.id : undefined}
                t={t}
              />
            }
            status={
              <div className="panel-status">
                <div ref={setControlDetails} />
                <p>{hostStatus}</p>
                {error && (
                  <p role="alert">
                    {activeTab?.workspaceMissing
                      ? t("workspace.missing")
                      : activeTab?.errorMessageId
                        ? t(activeTab.errorMessageId)
                        : hostRecoveryMessage(error, t)}
                  </p>
                )}
                {current ? (
                  <dl className="session-details">
                    <div>
                      <dt>{t("details.session")}</dt>
                      <dd>{current.label || current.session_ref}</dd>
                    </div>
                    <div>
                      <dt>{t("details.state")}</dt>
                      <dd>{sessionStateMessage(current.state, t)}</dd>
                    </div>
                    <div>
                      <dt>{t("details.endpoint")}</dt>
                      <dd>{current.endpoint}</dd>
                    </div>
                    <div>
                      <dt>{t("details.transport")}</dt>
                      <dd>{current.transport}</dd>
                    </div>
                    <div>
                      <dt>{t("details.id")}</dt>
                      <dd>{current.session_id}</dd>
                    </div>
                    {current.lease && (
                      <div>
                        <dt>{t("details.lease")}</dt>
                        <dd>{current.lease.type}</dd>
                      </div>
                    )}
                  </dl>
                ) : (
                  <p>{emptyTitle}</p>
                )}
              </div>
            }
          >
            <TransferPanel
              jobs={transferJobs}
              connected={connected}
              sessionNames={Object.fromEntries(
                sessions.map((session) => [
                  session.session_id,
                  session.label || session.session_ref,
                ]),
              )}
              pending={filePending}
              error={fileError}
              t={t}
            />
          </BottomPanel>
        </main>
        <aside
          id="auxiliary-sidebar"
          className="auxiliary-sidebar"
          hidden={!showAuxiliary}
          aria-labelledby="agent-activity-heading"
        >
          <div className="section-heading">
            <h2 id="agent-activity-heading">{t("activityMonitor.title")}</h2>
            <button
              type="button"
              className="quiet icon-button"
              aria-label={t("activitySidebar.close")}
              title={t("activitySidebar.close")}
              onClick={() => dispatch({ id: "view.auxiliary" })}
            >
              <Icon name="close" />
            </button>
          </div>
          <div
            className="auxiliary-activity"
            id="auxiliary-content-agentActivity"
          >
            <AgentActivityMonitor
              key={`${info?.endpoint ?? ""}:${agentActivityRevision}`}
              active={showAuxiliary}
              connected={connected}
              currentSessionId={attachment?.sessionId}
              sessions={sessions}
              locale={locale}
              t={t}
            />
          </div>
          {showAuxiliary && (
            <SidebarResizer
              width={visibleAuxiliaryWidth}
              maximum={maximumSidebarWidth}
              defaultWidth={defaultWorkbenchPreferences.auxiliaryWidth}
              edge="left"
              controls="auxiliary-sidebar"
              label={t("view.resizeAuxiliary")}
              hint={t("view.resizeSidebarHelp")}
              onResize={setAuxiliaryWidth}
            />
          )}
        </aside>
      </div>
      <footer className="statusbar" aria-label={t("workbench.status")}>
        <span
          className="status-session"
          title={
            current
              ? `${current.label || current.endpoint} · ${current.session_ref} · ${current.session_id}`
              : undefined
          }
        >
          <Icon name={current?.transport === "serial" ? "serial" : "monitor"} />
          {current ? (
            <>
              <span className="target-label">
                {current.label || current.endpoint}
              </span>
              <span className="target-reference">{current.session_ref}</span>
              <code className="target-id" title={current.session_id}>
                SID{" "}
                {current.session_id.length > 14
                  ? `${current.session_id.slice(0, 6)}…${current.session_id.slice(-6)}`
                  : current.session_id}
              </code>
            </>
          ) : (
            t("target.empty")
          )}
        </span>
        <button
          className="target-copy"
          title={t("target.hint")}
          disabled={
            !attachment ||
            !enabled({ id: "session.copyAI", attachment }) ||
            copyPending
          }
          onClick={() =>
            attachment &&
            dispatch({ id: "session.copyAI", attachment: { ...attachment } })
          }
        >
          {t("target.copy")}
        </button>
        <span className="target-feedback" role="status">
          {copyResult?.id === attachment?.id && copyResult?.locale === locale
            ? t(copyResult.message)
            : ""}
        </span>
        {detachedTarget && connected && (
          <span role="status" title={detachedTarget.endpoint}>
            {detachedTarget.endpoint} ·{" "}
            {t(retained ? "release.detached" : "release.ended")}
            {retained?.retentionReason &&
              ` (${retentionLabel(retained.retentionReason, t)})`}
          </span>
        )}
        <span className="session-total">
          {connected
            ? t("workbench.sessionCount", { count: sessions.length })
            : t("workbench.offline")}
        </span>
        {recordings.some((record) =>
          ["starting", "recording", "stopping", "failed"].includes(
            record.state,
          ),
        ) && (
          <button
            className="recording-indicator"
            disabled={!enabled({ id: "logs.open" })}
            onClick={() => dispatch({ id: "logs.open" })}
          >
            {t("logs.open")} (
            {recordings.filter((record) => record.state === "recording").length}
            )
          </button>
        )}
        <span className="input-status" role="status" title={inputStatus}>
          {inputStatus}
        </span>
        {attachment &&
          (debug.snapshot?.operations.some(
            (r) => r.session_id === attachment.sessionId,
          ) ||
            sessions.find((s) => s.session_id === attachment.sessionId)?.lease
              ?.type === "debug") && (
            <button
              onClick={() => {
                setSidebarView("debug");
                setSidebarVisible(true);
              }}
            >
              {t("debug.title")}
            </button>
          )}
        <span className="status-detail">
          {attachment
            ? `${terminalSettings.encoding.toUpperCase()} · ${terminalSettings.view === "hex" ? "HEX" : "xterm"}${attachment.remoteSize ? "" : ` · ${t("terminal.sizeLocal")}`}`
            : t("workbench.hostOwned")}
        </span>
        <ControlPanel
          endpoint={info?.endpoint}
          management={!!info?.management}
          details={controlDetails}
          onSuccess={(message, endpoint, sessionId) =>
            setToast({ message, endpoint, sessionId })
          }
          locale={locale}
          confirmTakeover={confirmTakeover}
          waitSeconds={waitSeconds}
          current={current}
          connected={connected}
          t={t}
          refresh={refresh}
          pauseInput={(id, version, paused) =>
            setControlBlocked((previous) => {
              const next = new Map(previous);
              next.set(id, { version, confirmed: !paused });
              return next;
            })
          }
        />
        {connected && info && current?.state === "open" && (
          <button
            className="status-permissions"
            disabled={!info.management}
            title={t(
              info.management ? "permission.title" : "setup.error.permission",
            )}
            aria-label={t("permission.title")}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => setPermissionTarget({ endpoint: info.endpoint })}
          >
            <Icon name="settings" />
            <span>{t("permission.title")}</span>
          </button>
        )}
      </footer>
      {permissionTarget &&
        connected &&
        permissionTarget.endpoint === info?.endpoint && (
          <AgentPermissions
            endpoint={permissionTarget.endpoint}
            initialID={permissionTarget.id}
            t={t}
            onClose={() => setPermissionTarget(undefined)}
            onChanged={() => {
              setPermissionRevision((n) => n + 1);
              setToast({
                message: "permission.updated",
                endpoint: permissionTarget.endpoint,
              });
            }}
          />
        )}
      {toast &&
        connected &&
        toast.endpoint === info?.endpoint &&
        (!toast.sessionId || toast.sessionId === current?.session_id) && (
          <div className="control-toast" role="status">
            {t(toast.message)}
          </div>
        )}
    </div>
  );
}
