import {
  defaultLineDisplay,
  isLineDisplay,
  type LineDisplay,
} from "./display-settings";
import type { Attachment } from "./api";
import {
  defaultShortcuts,
  isShortcutBindings,
  shortcutLabel,
  type ShortcutBindings,
} from "./shortcuts";

export const locales = [
  "en",
  "de",
  "es",
  "fr",
  "ja",
  "ko",
  "ru",
  "zh-CN",
  "zh-TW",
] as const;
export type MenuLocale = (typeof locales)[number];
export type LanguagePreference = MenuLocale | "system";

/** Resolve supported browser/OS language tags without storing translated labels. */
export function systemMenuLocale(languages: readonly string[]): MenuLocale {
  for (const language of languages) {
    const tag = language.toLowerCase();
    const exactLocale = locales.find((locale) => locale.toLowerCase() === tag);
    if (exactLocale) return exactLocale;
    if (/^zh(?:-|$)/.test(tag))
      return /(?:hant|tw|hk|mo)/.test(tag) ? "zh-TW" : "zh-CN";
    const base = locales.find((locale) => locale === tag.split("-")[0]);
    if (base) return base;
  }
  return "en";
}

/** Finite window/tab actions shared by native and renderer menus. */
export const windowActions = [
  "window.new",
  "tab.new",
  "window.close",
  "tab.next",
  "tab.previous",
  "window.next",
  "window.previous",
] as const;
export type Action =
  | {
      id:
        | "host.connect"
        | "host.settings"
        | "host.releaseAll"
        | "setup.open"
        | "logs.open"
        | "host.disconnect"
        | "connection.new"
        | "session.choose"
        | (typeof windowActions)[number]
        | "connection.serial"
        | "connection.ssh"
        | "session.refresh"
        | "view.sidebar"
        | "view.auxiliary"
        | "view.panel"
        | "view.transfers"
        | "view.status"
        | "view.activity"
        | "view.agentActivity"
        | "view.debug"
        | "view.single"
        | "view.sessions"
        | "settings.shortcuts"
        | "settings.display"
        | "settings.transfers"
        | "help.quick"
        | "help.diagnostics"
        | "app.quit";
    }
  | {
      id: "connection.settings" | "session.attach" | "session.release";
      sessionId: string;
    }
  | {
      id: "file.send" | "file.receive" | "file.resume";
      sessionId: string;
      attachment?: Attachment;
    }
  | {
      id:
        | "tab.close"
        | "session.close"
        | "session.copyAI"
        | "tab.move"
        | "tab.splitRight"
        | "tab.splitDown"
        | "session.info"
        | "terminal.timestamps"
        | "terminal.sequence"
        | "terminal.foldMarkers"
        | "terminal.clear"
        | "terminal.fold"
        | "terminal.focus"
        | "terminal.resume"
        | "terminal.copy"
        | "terminal.selectAll"
        | "terminal.scrollBottom"
        | "terminal.recording"
        | "terminal.agentActivity"
        | "uboot.open"
        | "send.open"
        | "terminal.find"
        | "terminal.serialSizeInsert"
        | "terminal.paste";
      attachment: Attachment;
    }
  | { id: "language.change"; locale: LanguagePreference }
  | {
      id: "terminal.stopRecording";
      attachment: Attachment;
      recordingId: string;
    }
  | {
      id: "tab.select" | "tab.closeEmpty" | "tab.rename" | "tab.resetName";
      tabId: string;
    };

/** Display hints only. No menu snapshot grants device or lease authority. */
export interface MenuState {
  locale: MenuLocale;
  languagePreference?: LanguagePreference;
  connected: boolean;
  sshAvailable: boolean;
  ubootAvailable?: boolean;
  releaseAvailable?: boolean;
  busy: boolean;
  sidebarVisible: boolean;
  auxiliaryVisible: boolean;
  panelVisible: boolean;
  shortcuts: ShortcutBindings;
  attachment?: Attachment;
  tabId?: string;
  tabCount?: number;
  split?: boolean;
  windowCount?: number;
  currentOpen: boolean;
  currentSerial: boolean;
  currentSSH?: boolean;
  inputPaused: boolean;
  hexView?: boolean;
  lineDisplay?: LineDisplay;
  leased: boolean;
}

export interface MenuEntry {
  id: string;
  label: string;
  action?: Action;
  enabled?: boolean;
  checked?: boolean;
  children?: MenuEntry[];
  shortcut?: string;
  separator?: true;
}

export const initialMenuState: MenuState = {
  locale: "en",
  connected: false,
  sshAvailable: false,
  busy: false,
  sidebarVisible: true,
  auxiliaryVisible: false,
  panelVisible: false,
  shortcuts: defaultShortcuts(false),
  currentOpen: false,
  currentSerial: false,
  inputPaused: false,
  leased: false,
};

function attachedAction(
  state: MenuState,
  id:
    | "tab.close"
    | "session.close"
    | "tab.move"
    | "tab.splitRight"
    | "tab.splitDown"
    | "session.info"
    | "terminal.timestamps"
    | "terminal.sequence"
    | "terminal.foldMarkers"
    | "terminal.clear"
    | "terminal.fold"
    | "terminal.focus"
    | "terminal.resume"
    | "terminal.copy"
    | "terminal.selectAll"
    | "terminal.scrollBottom"
    | "terminal.recording"
    | "terminal.agentActivity"
    | "uboot.open"
    | "send.open"
    | "terminal.find"
    | "terminal.serialSizeInsert"
    | "terminal.paste",
): MenuEntry {
  if (id === "tab.close" && !state.attachment && state.tabId)
    return {
      id,
      label: id,
      enabled: !state.busy,
      action: { id: "tab.closeEmpty", tabId: state.tabId },
    };
  return {
    id,
    label: id,
    enabled:
      !!state.attachment &&
      !state.busy &&
      (id !== "session.close" ||
        (state.connected &&
          state.currentOpen &&
          state.releaseAvailable !== false)) &&
      (!["tab.splitRight", "tab.splitDown"].includes(id) ||
        (state.connected &&
          state.currentOpen &&
          (!!state.split || (state.tabCount ?? 0) < 32))) &&
      (id !== "tab.move" ||
        (state.connected &&
          state.currentOpen &&
          (state.windowCount ?? 1) < 16)),
    action: state.attachment
      ? { id, attachment: { ...state.attachment } }
      : undefined,
  };
}

/** Finite shared menu description; neither process accepts renderer-defined commands. */
export function applicationMenu(state: MenuState): MenuEntry[] {
  return [
    {
      id: "session",
      label: "menu.session",
      children: [
        {
          id: "connection.new",
          label: "connection.new",
          enabled: actionEnabled({ id: "connection.new" }, state),
          action: { id: "connection.new" },
        },
        {
          id: "session.choose",
          label: "session.choose",
          enabled: state.connected && !state.busy,
          action: { id: "session.choose" },
        },
        {
          id: "session.refresh",
          label: "session.refresh",
          enabled: state.connected && !state.busy,
          action: { id: "session.refresh" },
        },
        {
          id: "session.files",
          label: "session.files",
          children: fileMenu(
            state,
            state.attachment?.sessionId,
            state.currentOpen &&
              (state.currentSerial || !!state.currentSSH) &&
              (!state.leased || !!state.currentSSH),
            state.currentSerial,
          ),
        },
        attachedAction(state, "tab.close"),
        attachedAction(state, "session.close"),
        attachedAction(state, "session.info"),
      ],
    },
    {
      id: "host",
      label: "menu.host",
      children: [
        {
          id: "setup.open",
          label: "welcome.aiIntegration",
          enabled: !state.busy,
          action: { id: "setup.open" },
        },
        {
          id: "host.releaseAll",
          label: "host.releaseAll",
          enabled: !!state.releaseAvailable && state.connected && !state.busy,
          action: { id: "host.releaseAll" },
        },
        {
          id: "host.settings",
          label: "host.settings",
          enabled: !state.busy,
          action: { id: "host.settings" },
        },
        {
          id: "host.connect",
          label: "host.connect",
          enabled: !state.connected && !state.busy,
          action: { id: "host.connect" },
        },
        {
          id: "host.disconnect",
          label: "host.disconnect",
          enabled: state.connected && !state.busy,
          action: { id: "host.disconnect" },
        },
      ],
    },
    { id: "terminal", label: "menu.terminal", children: terminalMenu(state) },
    {
      id: "view",
      label: "menu.view",
      children: [
        {
          id: "view.sidebar",
          label: "view.sidebar",
          checked: state.sidebarVisible,
          shortcut: shortcutLabel(state.shortcuts["view.sidebar"]),
          action: { id: "view.sidebar" },
        },
        {
          id: "view.auxiliary",
          label: "view.auxiliary",
          checked: state.auxiliaryVisible,
          shortcut: shortcutLabel(state.shortcuts["view.auxiliary"]),
          action: { id: "view.auxiliary" },
        },
        {
          id: "view.panel",
          label: "view.panel",
          checked: state.panelVisible,
          shortcut: shortcutLabel(state.shortcuts["view.panel"]),
          action: { id: "view.panel" },
        },
        {
          id: "view.transfers",
          label: "file.transfers",
          action: { id: "view.transfers" },
        },
        {
          id: "view.status",
          label: "view.status",
          action: { id: "view.status" },
        },
        {
          id: "view.debug",
          label: "debug.title",
          action: { id: "view.debug" },
        },
        {
          id: "view.activity",
          label: "activity.title",
          action: { id: "view.activity" },
        },
        {
          id: "view.agentActivity",
          label: "activityMonitor.title",
          action: { id: "view.agentActivity" },
        },
      ],
    },
    {
      id: "window",
      label: "menu.window",
      children: [
        ...windowActions.slice(0, 2).map((id) => windowEntry(state, id)),
        {
          ...attachedAction(state, "tab.close"),
          id: "window.tab.close",
          label: "window.tab.close",
        },
        ...windowActions.slice(2).map((id) => windowEntry(state, id)),
        attachedAction(state, "tab.move"),
        attachedAction(state, "tab.splitRight"),
        attachedAction(state, "tab.splitDown"),
        {
          id: "view.single",
          label: "view.single",
          action: { id: "view.single" },
          enabled: !state.busy && !!state.split,
        },
        { id: "app.quit", label: "app.quit", action: { id: "app.quit" } },
      ],
    },
    {
      id: "settings",
      label: "menu.settings",
      children: [
        {
          id: "settings.transfers",
          label: "settings.transfers",
          action: { id: "settings.transfers" },
          enabled: !state.busy,
        },
        {
          id: "settings.display",
          label: "settings.preferences",
          action: { id: "settings.display" },
        },
        {
          id: "settings.shortcuts",
          label: "settings.shortcuts",
          action: { id: "settings.shortcuts" },
        },
        {
          id: "language",
          label: "menu.language",
          children: (["system", ...locales] as const).map((locale) => ({
            id: `language.${locale}`,
            label: `language.${locale}`,
            checked: locale === (state.languagePreference ?? state.locale),
            action: { id: "language.change", locale },
          })),
        },
      ],
    },
    {
      id: "help",
      label: "menu.help",
      children: [
        { id: "help.quick", label: "help.quick", action: { id: "help.quick" } },
        {
          id: "help.diagnostics",
          label: "diagnostics.title",
          action: { id: "help.diagnostics" },
          enabled: actionEnabled({ id: "help.diagnostics" }, state),
        },
      ],
    },
  ];
}

function windowEntry(
  state: MenuState,
  id: (typeof windowActions)[number],
): MenuEntry {
  return {
    id,
    label: id,
    enabled: actionEnabled({ id }, state),
    action: { id },
  };
}

/** Tab context actions capture that tab's current attachment, including background tabs. */
export function tabMenu(state: MenuState): MenuEntry[] {
  const items = state.attachment
    ? [
        ...sessionMenu(
          state,
          state.attachment.sessionId,
          state.currentOpen && (state.currentSSH || !state.leased),
          state.currentSerial,
          state.currentSSH,
        ),
        attachedAction(state, "tab.move"),
        attachedAction(state, "tab.splitRight"),
        attachedAction(state, "tab.splitDown"),
      ]
    : [attachedAction(state, "tab.close")];
  if (state.tabId)
    for (const id of ["tab.rename", "tab.resetName"] as const)
      items.push({
        id,
        label: id,
        action: { id, tabId: state.tabId },
        enabled: !state.busy,
      });
  return items;
}

export function terminalMenu(state: MenuState): MenuEntry[] {
  const items: MenuEntry[] = [
    {
      id: "logs.open",
      label: "logs.open",
      action: { id: "logs.open" },
      enabled: !state.busy,
    },
    {
      ...attachedAction(state, "send.open"),
      enabled:
        !!state.attachment &&
        state.connected &&
        state.currentOpen &&
        !state.busy &&
        !state.leased &&
        !state.inputPaused,
    },
    {
      ...attachedAction(state, "uboot.open"),
      enabled:
        !!state.attachment &&
        !!state.ubootAvailable &&
        state.currentSerial &&
        state.currentOpen &&
        state.connected &&
        !state.busy &&
        !state.leased &&
        !state.inputPaused,
    },
    attachedAction(state, "terminal.focus"),
    attachedAction(state, "terminal.clear"),
    {
      ...attachedAction(state, "terminal.fold"),
      enabled: !!state.attachment && !state.busy && !state.hexView,
    },
    {
      id: "terminal.auxiliary",
      label: "terminal.auxiliary",
      children: (["timestamps", "sequence", "foldMarkers"] as const).map(
        (key) => ({
          ...attachedAction(state, `terminal.${key}`),
          checked:
            !!state.attachment &&
            (state.lineDisplay ?? defaultLineDisplay)[key],
        }),
      ),
    },
    {
      ...attachedAction(state, "terminal.find"),
      shortcut: shortcutLabel(state.shortcuts["terminal.find"]),
    },
    ...(["terminal.copy", "terminal.paste"] as const).map((id) => ({
      ...attachedAction(state, id),
      shortcut: shortcutLabel(state.shortcuts[id]),
      enabled:
        !!state.attachment &&
        !state.busy &&
        (id === "terminal.copy" ||
          (state.connected &&
            state.currentOpen &&
            !state.hexView &&
            !state.leased &&
            !state.inputPaused)),
    })),
  ];
  if (state.currentSerial && !state.hexView && state.attachment) {
    const entry = attachedAction(state, "terminal.serialSizeInsert");
    items.push({
      ...entry,
      enabled: !!entry.action && actionEnabled(entry.action, state),
    });
  }
  if (state.inputPaused)
    items.push({
      ...attachedAction(state, "terminal.resume"),
      enabled:
        !!state.attachment &&
        state.connected &&
        state.currentOpen &&
        !state.leased &&
        !state.busy,
    });
  return items;
}

function fileMenu(
  state: MenuState,
  sessionId: string | undefined,
  available: boolean,
  resumable = true,
  attachment?: Attachment,
): MenuEntry[] {
  return (["file.send", "file.receive", "file.resume"] as const).map((id) => ({
    id,
    label: id,
    enabled:
      !!sessionId &&
      available &&
      state.connected &&
      !state.busy &&
      (id !== "file.resume" || resumable),
    action: sessionId
      ? { id, sessionId, ...(attachment && { attachment: { ...attachment } }) }
      : undefined,
  }));
}

/** The terminal context menu targets the clicked view and reuses existing commands. */
export function terminalContextMenu(
  state: MenuState,
  hasSelection: boolean,
  recording?: { id?: string; stopping: boolean },
): MenuEntry[] {
  const existing = new Map(
    terminalMenu(state).map((entry) => [entry.id, entry]),
  );
  const copy = existing.get("terminal.copy");
  const session = state.attachment;
  const serial = state.currentSerial;
  const ssh = !!state.currentSSH;
  const transfers = fileMenu(
    state,
    session?.sessionId,
    state.currentOpen && (ssh || (serial && !state.leased)),
    serial,
    session,
  ).filter((entry) => serial || entry.id !== "file.resume");
  const embedded = [
    serial && state.ubootAvailable ? existing.get("uboot.open") : undefined,
    existing.get("terminal.serialSizeInsert"),
  ].filter((entry) => entry !== undefined);
  const logs = attachedAction(state, "terminal.recording");
  const activity = attachedAction(state, "terminal.agentActivity");
  const groups = [
    [
      copy && { ...copy, enabled: copy.enabled && hasSelection },
      existing.get("terminal.paste"),
      attachedAction(state, "terminal.selectAll"),
      existing.get("terminal.find"),
    ],
    [
      existing.get("terminal.clear"),
      attachedAction(state, "terminal.scrollBottom"),
      existing.get("terminal.fold"),
      existing.get("terminal.auxiliary"),
    ],
    [
      session && recording?.id
        ? {
            id: "terminal.recording",
            label: "logs.stop",
            action: {
              id: "terminal.stopRecording",
              attachment: { ...session },
              recordingId: recording.id,
            } as const,
            enabled: !state.busy && !recording.stopping,
          }
        : {
            ...logs,
            label: recording ? "logs.open" : "terminal.startRecording",
            enabled: logs.enabled && state.connected && state.currentOpen,
          },
      serial || ssh
        ? {
            id: "session.files",
            label: "session.files",
            children: transfers,
            enabled: transfers.some((entry) => entry.enabled),
          }
        : undefined,
      existing.get("send.open"),
      embedded.length
        ? {
            id: "terminal.embedded",
            label: "terminal.embedded",
            children: embedded,
            enabled: embedded.some((entry) => entry.enabled),
          }
        : undefined,
      existing.get("terminal.resume"),
    ],
    [
      copy && {
        ...copy,
        id: "terminal.copySelectionAI",
        label: "terminal.copySelectionAI",
        shortcut: undefined,
        enabled: copy.enabled && hasSelection,
      },
      {
        ...activity,
        label: "terminal.agentActivity",
        enabled: activity.enabled && state.connected,
      },
      { ...attachedAction(state, "session.info"), label: "details.title" },
    ],
  ];
  return groups.flatMap((group, index) => [
    ...(index
      ? [
          {
            id: `terminal.separator.${index}`,
            label: "",
            separator: true as const,
          },
        ]
      : []),
    ...group.filter((entry) => entry !== undefined),
  ]);
}

/** Capture the clicked opaque ID, never substitute the current selection at execution. */
export function sessionMenu(
  state: MenuState,
  sessionId: string,
  open: boolean,
  serial = false,
  ssh = false,
): MenuEntry[] {
  return [
    {
      id: "session.attach",
      label: "session.attach",
      enabled:
        state.connected &&
        !state.busy &&
        open &&
        sessionId !== state.attachment?.sessionId,
      action: { id: "session.attach", sessionId },
    },
    {
      ...attachedAction(state, "tab.close"),
      enabled:
        !!state.attachment &&
        !state.busy &&
        state.attachment.sessionId === sessionId,
      action:
        state.attachment?.sessionId === sessionId
          ? { id: "tab.close", attachment: { ...state.attachment } }
          : undefined,
    },
    ...fileMenu(state, sessionId, open && (serial || ssh), serial),
    ...(state.releaseAvailable
      ? [
          {
            id: "session.release",
            label: "session.release",
            enabled: state.connected && !state.busy,
            action: { id: "session.release" as const, sessionId },
          },
        ]
      : state.attachment?.sessionId === sessionId
        ? [attachedAction(state, "session.close")]
        : []),
    {
      id: "connection.settings",
      label: "connection.settings",
      enabled: open,
      action: { id: "connection.settings", sessionId },
    },
  ];
}

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
function exact(value: Record<string, unknown>, keys: string[]): boolean {
  return Object.keys(value).every((key) => keys.includes(key));
}
function identifier(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    value.length <= 512 &&
    !/[\x00-\x1f\x7f]/.test(value)
  );
}
function isAttachment(value: unknown): value is Attachment {
  return (
    record(value) &&
    exact(value, ["id", "sessionId", "remoteSize", "ownsRemoteSize"]) &&
    identifier(value.id) &&
    identifier(value.sessionId) &&
    (value.remoteSize === undefined || typeof value.remoteSize === "boolean") &&
    (value.ownsRemoteSize === undefined ||
      typeof value.ownsRemoteSize === "boolean")
  );
}
export function isMenuLocale(value: unknown): value is MenuLocale {
  return locales.some((locale) => locale === value);
}
export function isAction(value: unknown): value is Action {
  if (!record(value)) return false;
  switch (value.id) {
    case "setup.open":
    case "logs.open":
    case "host.releaseAll":
    case "host.settings":
    case "host.connect":
    case "host.disconnect":
    case "connection.new":
    case "session.choose":
    case "window.new":
    case "tab.new":
    case "window.close":
    case "tab.next":
    case "tab.previous":
    case "window.next":
    case "window.previous":
    case "connection.serial":
    case "connection.ssh":
    case "session.refresh":
    case "view.sidebar":
    case "view.auxiliary":
    case "view.panel":
    case "view.transfers":
    case "view.status":
    case "view.sessions":
    case "view.debug":
    case "view.single":
    case "view.activity":
    case "view.agentActivity":
    case "settings.shortcuts":
    case "settings.display":
    case "settings.transfers":
    case "help.quick":
    case "help.diagnostics":
    case "app.quit":
      return exact(value, ["id"]);
    case "file.send":
    case "file.receive":
    case "file.resume":
      return (
        exact(value, ["id", "sessionId", "attachment"]) &&
        identifier(value.sessionId) &&
        (value.attachment === undefined ||
          (isAttachment(value.attachment) &&
            value.attachment.sessionId === value.sessionId))
      );
    case "connection.settings":
    case "session.release":
    case "session.attach":
      return exact(value, ["id", "sessionId"]) && identifier(value.sessionId);
    case "tab.close":
    case "session.close":
    case "session.copyAI":
    case "tab.move":
    case "tab.splitRight":
    case "tab.splitDown":
    case "session.info":
    case "terminal.copy":
    case "terminal.selectAll":
    case "terminal.scrollBottom":
    case "terminal.recording":
    case "terminal.agentActivity":
    case "uboot.open":
    case "send.open":
    case "terminal.find":
    case "terminal.fold":
    case "terminal.serialSizeInsert":
    case "terminal.paste":
    case "terminal.timestamps":
    case "terminal.sequence":
    case "terminal.foldMarkers":
    case "terminal.clear":
    case "terminal.focus":
    case "terminal.resume":
      return (
        exact(value, ["id", "attachment"]) && isAttachment(value.attachment)
      );
    case "terminal.stopRecording":
      return (
        exact(value, ["id", "attachment", "recordingId"]) &&
        isAttachment(value.attachment) &&
        identifier(value.recordingId)
      );
    case "tab.rename":
    case "tab.resetName":
    case "tab.select":
    case "tab.closeEmpty":
      return exact(value, ["id", "tabId"]) && identifier(value.tabId);
    case "language.change":
      return (
        exact(value, ["id", "locale"]) &&
        (value.locale === "system" || isMenuLocale(value.locale))
      );
    default:
      return false;
  }
}
export function isMenuState(value: unknown): value is MenuState {
  if (
    !record(value) ||
    !exact(value, [
      "locale",
      "languagePreference",
      "connected",
      "sshAvailable",
      "ubootAvailable",
      "releaseAvailable",
      "busy",
      "sidebarVisible",
      "auxiliaryVisible",
      "panelVisible",
      "shortcuts",
      "attachment",
      "tabId",
      "tabCount",
      "split",
      "windowCount",
      "currentOpen",
      "currentSerial",
      "currentSSH",
      "inputPaused",
      "hexView",
      "lineDisplay",
      "leased",
    ])
  )
    return false;
  return (
    (value.lineDisplay === undefined || isLineDisplay(value.lineDisplay)) &&
    (value.releaseAvailable === undefined ||
      typeof value.releaseAvailable === "boolean") &&
    (value.ubootAvailable === undefined ||
      typeof value.ubootAvailable === "boolean") &&
    isMenuLocale(value.locale) &&
    (value.split === undefined || typeof value.split === "boolean") &&
    (value.tabId === undefined || identifier(value.tabId)) &&
    (value.tabCount === undefined ||
      (typeof value.tabCount === "number" &&
        Number.isInteger(value.tabCount) &&
        value.tabCount >= 0 &&
        value.tabCount <= 32)) &&
    (value.windowCount === undefined ||
      (typeof value.windowCount === "number" &&
        Number.isInteger(value.windowCount) &&
        value.windowCount >= 1 &&
        value.windowCount <= 16)) &&
    (value.languagePreference === undefined ||
      value.languagePreference === "system" ||
      isMenuLocale(value.languagePreference)) &&
    (value.hexView === undefined || typeof value.hexView === "boolean") &&
    (value.currentSSH === undefined || typeof value.currentSSH === "boolean") &&
    isShortcutBindings(value.shortcuts) &&
    [
      "connected",
      "sshAvailable",
      "busy",
      "sidebarVisible",
      "auxiliaryVisible",
      "panelVisible",
      "currentOpen",
      "currentSerial",
      "inputPaused",
      "leased",
    ].every((key) => typeof value[key] === "boolean") &&
    (value.attachment === undefined || isAttachment(value.attachment))
  );
}

/** Recheck live view state before dispatch, including attachment identity after async changes. */
export function actionEnabled(action: Action, state: MenuState): boolean {
  switch (action.id) {
    case "session.release":
    case "host.releaseAll":
      return !!state.releaseAvailable && state.connected && !state.busy;
    case "view.single":
      return !state.busy && !!state.split;
    case "settings.transfers":
      return !state.busy;
    case "window.new":
      return (state.windowCount ?? 1) < 16;
    case "window.close":
      return true;
    case "window.next":
    case "window.previous":
      return (state.windowCount ?? 1) > 1;
    case "tab.new":
      return !state.busy && (state.tabCount ?? 0) < 32;
    case "tab.next":
    case "tab.previous":
      return !state.busy && (state.tabCount ?? 0) > 1;
    case "tab.rename":
    case "tab.resetName":
    case "tab.select":
      return !state.busy;
    case "tab.closeEmpty":
      return !state.busy && state.tabId === action.tabId && !state.attachment;
    case "host.connect":
      return !state.connected && !state.busy;
    case "host.settings":
      return !state.busy;
    case "setup.open":
      return !state.busy;
    case "logs.open":
      return !state.busy;
    case "connection.ssh":
      return (
        state.sshAvailable && actionEnabled({ id: "connection.new" }, state)
      );
    case "connection.new":
    case "connection.serial":
      return (
        state.connected &&
        !state.busy &&
        ((state.tabCount ?? 0) < 32 || !state.attachment)
      );
    case "host.disconnect":
    case "help.diagnostics":
    case "session.choose":
    case "session.refresh":
    case "connection.settings":
    case "session.attach":
      return state.connected && !state.busy;
    case "file.send":
    case "file.receive":
    case "file.resume":
      return (
        state.connected &&
        !state.busy &&
        (!action.attachment ||
          (state.attachment?.id === action.attachment.id &&
            state.attachment.sessionId === action.sessionId))
      );
    case "tab.close":
    case "session.close":
    case "session.copyAI":
    case "tab.move":
    case "tab.splitRight":
    case "tab.splitDown":
    case "session.info":
    case "terminal.copy":
    case "terminal.selectAll":
    case "terminal.scrollBottom":
    case "terminal.recording":
    case "terminal.stopRecording":
    case "terminal.agentActivity":
    case "uboot.open":
    case "send.open":
    case "terminal.find":
    case "terminal.fold":
    case "terminal.serialSizeInsert":
    case "terminal.paste":
    case "terminal.timestamps":
    case "terminal.sequence":
    case "terminal.foldMarkers":
    case "terminal.clear":
    case "terminal.focus":
    case "terminal.resume":
      return (
        !state.busy &&
        state.attachment?.id === action.attachment.id &&
        state.attachment.sessionId === action.attachment.sessionId &&
        (action.id !== "terminal.fold" || !state.hexView) &&
        (action.id !== "terminal.agentActivity" || state.connected) &&
        (action.id !== "terminal.recording" ||
          (state.connected && state.currentOpen)) &&
        (action.id !== "session.close" || state.releaseAvailable !== false) &&
        (!["session.close", "session.copyAI"].includes(action.id) ||
          (state.connected && state.currentOpen)) &&
        (!["tab.splitRight", "tab.splitDown"].includes(action.id) ||
          (state.connected &&
            state.currentOpen &&
            (!!state.split || (state.tabCount ?? 0) < 32))) &&
        (action.id !== "tab.move" ||
          (state.connected &&
            state.currentOpen &&
            (state.windowCount ?? 1) < 16)) &&
        (action.id !== "uboot.open" ||
          (!!state.ubootAvailable &&
            state.currentSerial &&
            state.connected &&
            state.currentOpen &&
            !state.leased &&
            !state.inputPaused)) &&
        (action.id !== "send.open" ||
          (state.connected &&
            state.currentOpen &&
            !state.leased &&
            !state.inputPaused)) &&
        (action.id !== "terminal.serialSizeInsert" || state.currentSerial) &&
        (!["terminal.paste", "terminal.serialSizeInsert"].includes(action.id) ||
          (state.connected &&
            state.currentOpen &&
            !state.hexView &&
            !state.leased &&
            !state.inputPaused)) &&
        (action.id !== "terminal.resume" ||
          (state.connected &&
            state.currentOpen &&
            !state.leased &&
            state.inputPaused))
      );
    default:
      return true;
  }
}
