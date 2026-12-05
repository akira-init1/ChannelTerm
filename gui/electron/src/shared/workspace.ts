import { isLineDisplay, type LineDisplay } from "./display-settings";
import { locales, type LanguagePreference } from "./menus";
import {
  defaultTerminalSettings,
  isTerminalSettings,
  type TerminalSettings,
} from "./terminal-settings";
import type { SessionSummary } from "./api";

export const preferencesKey = "channelterm.preferences.v1";
export const workspaceKey = "channelterm.workspace.v1";

export const bottomPanelTabs = ["transfers", "status", "activity"] as const;
export type BottomPanelTab = (typeof bottomPanelTabs)[number];

/** Local presentation defaults. No Host, input queue or terminal screen state. */
export interface WorkbenchPreferences {
  confirmTakeover: boolean;
  waitSeconds: number;
  language: LanguagePreference;
  sidebarVisible: boolean;
  sidebarView: "sessions" | "lan" | "debug";
  sidebarWidth: number | null;
  auxiliaryVisible: boolean;
  auxiliaryWidth: number;
  panelVisible: boolean;
  panelTabOrder: readonly BottomPanelTab[];
  panelTab: BottomPanelTab;
  panelHeight: number;
  terminal: TerminalSettings;
}
export const defaultWorkbenchPreferences: WorkbenchPreferences = {
  confirmTakeover: true,
  waitSeconds: 180,
  language: "system",
  sidebarVisible: true,
  sidebarView: "sessions",
  sidebarWidth: null,
  auxiliaryVisible: false,
  auxiliaryWidth: 336,
  panelVisible: false,
  panelTabOrder: bottomPanelTabs,
  panelTab: bottomPanelTabs[0],
  panelHeight: 220,
  terminal: { ...defaultTerminalSettings },
};

function object(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
function bounded(value: unknown, max: number): value is string {
  return (
    typeof value === "string" &&
    value.length <= max &&
    !/[\x00-\x1f\x7f]/.test(value)
  );
}
function size(value: unknown, min: number, max: number): value is number {
  return (
    typeof value === "number" &&
    Number.isFinite(value) &&
    value >= min &&
    value <= max
  );
}
function parse(raw: string | null, max: number): unknown {
  if (!raw || raw.length > max) return undefined;
  try {
    return JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function restorePanelOrder<T extends string>(
  value: unknown,
  defaults: readonly T[],
): readonly T[] {
  if (!Array.isArray(value) || value.length !== defaults.length)
    return defaults;
  const order = value.filter((entry): entry is T =>
    defaults.some((tab) => tab === entry),
  );
  return new Set(order).size === defaults.length ? order : defaults;
}

/** Validate and project persisted preferences, ignoring unknown data rather than retaining it. */
export function restoreWorkbenchPreferences(
  raw: string | null,
): WorkbenchPreferences {
  const v = parse(raw, 8192);
  if (
    !object(v) ||
    !(
      v.language === "system" || locales.some((locale) => locale === v.language)
    ) ||
    typeof v.sidebarVisible !== "boolean" ||
    (v.sidebarView !== "sessions" &&
      v.sidebarView !== "lan" &&
      v.sidebarView !== "debug") ||
    (v.sidebarWidth !== null && !size(v.sidebarWidth, 180, 480)) ||
    typeof v.auxiliaryVisible !== "boolean" ||
    !size(v.auxiliaryWidth, 180, 480) ||
    typeof v.panelVisible !== "boolean" ||
    !size(v.panelHeight, 100, 2000) ||
    !isTerminalSettings(v.terminal)
  )
    return {
      ...defaultWorkbenchPreferences,
      terminal: { ...defaultTerminalSettings },
    };
  // Earlier v1 records placed the monitor in the bottom panel.
  const legacyActivity = v.panelTab === "agentActivity";
  const panelTabOrder = restorePanelOrder(v.panelTabOrder, bottomPanelTabs);
  return {
    confirmTakeover: v.confirmTakeover !== false,
    waitSeconds:
      size(v.waitSeconds, 1, 3600) && Number.isInteger(v.waitSeconds)
        ? v.waitSeconds
        : 180,
    language: v.language as LanguagePreference,
    sidebarVisible: v.sidebarVisible,
    sidebarView: v.sidebarView,
    sidebarWidth: v.sidebarWidth,
    auxiliaryVisible: v.auxiliaryVisible || (legacyActivity && v.panelVisible),
    auxiliaryWidth: v.auxiliaryWidth,
    panelVisible: !legacyActivity && v.panelVisible,
    panelTabOrder,
    panelTab:
      panelTabOrder.find((tab) => tab === v.panelTab) ??
      panelTabOrder[0] ??
      bottomPanelTabs[0],
    panelHeight: v.panelHeight,
    terminal: {
      encoding: v.terminal.encoding,
      view: v.terminal.view,
      description: v.terminal.description,
    },
  };
}

export interface WorkspaceTarget {
  reference?: string;
  sessionId: string;
  label: string;
  transport: string;
  endpoint: string;
}
/** Validates local tab titles at storage and IPC boundaries. */
export function isTabAlias(value: unknown): value is string {
  return bounded(value, 128) && value.trim() === value;
}

export interface WorkspaceTab {
  alias?: string;
  lineDisplay?: LineDisplay;
  target?: WorkspaceTarget;
  settings: TerminalSettings;
}
export interface WorkspaceSnapshot {
  endpoint: string;
  tabs: WorkspaceTab[];
  selected: number;
  /** Optional v1 addition: indices refer only to this validated ordered tab list. */
  split?: { axis: "columns" | "rows"; first: number; second: number };
}

/** One bounded window slot; reject another Host and never resolve short references as IDs. */
export function restoreWorkspace(
  raw: string | null,
  endpoint: string,
): WorkspaceSnapshot | undefined {
  const v = parse(raw, 131072);
  if (
    !object(v) ||
    v.endpoint !== endpoint ||
    !bounded(v.endpoint, 2048) ||
    !Array.isArray(v.tabs) ||
    v.tabs.length > 32 ||
    !size(v.selected, -1, v.tabs.length - 1) ||
    !Number.isInteger(v.selected)
  )
    return undefined;
  const tabs: WorkspaceTab[] = [];
  for (const entry of v.tabs) {
    if (!object(entry) || !isTerminalSettings(entry.settings)) return undefined;
    const target = entry.target;
    if (
      target !== undefined &&
      (!object(target) ||
        !bounded(target.sessionId, 512) ||
        !target.sessionId ||
        !bounded(target.label, 128) ||
        !bounded(target.transport, 64) ||
        !bounded(target.endpoint, 1024))
    )
      return undefined;
    // Earlier v1 tabs saved only timestamps and sequence; folding was always enabled.
    const lineDisplay = object(entry.lineDisplay)
      ? { foldMarkers: true, ...entry.lineDisplay }
      : undefined;
    tabs.push({
      ...(isTabAlias(entry.alias) && entry.alias ? { alias: entry.alias } : {}),
      ...(isLineDisplay(lineDisplay) ? { lineDisplay } : {}),
      settings: {
        encoding: entry.settings.encoding,
        view: entry.settings.view,
        description: entry.settings.description,
        ...(entry.settings.highlightProfile
          ? { highlightProfile: entry.settings.highlightProfile }
          : {}),
      },
      ...(object(target)
        ? {
            target: {
              sessionId: String(target.sessionId),
              ...(bounded(target.reference, 128)
                ? { reference: target.reference }
                : {}),
              label: String(target.label),
              transport: String(target.transport),
              endpoint: String(target.endpoint),
            },
          }
        : {}),
    });
  }
  let split: WorkspaceSnapshot["split"];
  if (v.split !== undefined) {
    const layout = v.split;
    // Invalid layout must not invalidate otherwise recoverable tab targets.
    if (
      object(layout) &&
      (layout.axis === "columns" || layout.axis === "rows") &&
      Number.isInteger(layout.first) &&
      Number.isInteger(layout.second) &&
      size(layout.first, 0, tabs.length - 1) &&
      size(layout.second, 0, tabs.length - 1) &&
      layout.first !== layout.second &&
      (v.selected === layout.first || v.selected === layout.second)
    ) {
      split = { axis: layout.axis, first: layout.first, second: layout.second };
    }
  }
  return { endpoint, tabs, selected: v.selected, ...(split ? { split } : {}) };
}

/** A saved target is only a display hint; match current authoritative metadata before attach. */
export function workspaceSession(
  target: WorkspaceTarget,
  sessions: SessionSummary[],
): SessionSummary | undefined {
  return sessions.find(
    (session) =>
      session.session_id === target.sessionId &&
      session.state === "open" &&
      session.transport === target.transport &&
      session.endpoint === target.endpoint,
  );
}
