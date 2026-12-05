import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import type { Action, MenuEntry, MenuState } from "../../shared/menus";
import { applicationMenu } from "../../shared/menus";
import { projectHomepage } from "../../shared/api";
import { Icon, type IconName } from "./Icon";
import { shortcutLabel } from "../../shared/shortcuts";

const layoutControls = [
  {
    id: "view.sidebar",
    icon: "layout-left",
    panel: "session-sidebar",
    visible: "sidebarVisible",
  },
  {
    id: "view.panel",
    icon: "layout-bottom",
    panel: "bottom-panel",
    visible: "panelVisible",
  },
  {
    id: "view.auxiliary",
    icon: "layout-right",
    panel: "auxiliary-sidebar",
    visible: "auxiliaryVisible",
  },
] as const;

/** Local directory commands stay in the renderer, outside the native IPC action set. */
export interface PopupEntry extends MenuEntry {
  onChoose?: () => void;
  endpoint?: string;
}

export interface MenuPopupRequest {
  entries: PopupEntry[];
  x: number;
  y: number;
  opener: HTMLElement;
  terminalFocus?: () => void;
}

const terminalMenuIcons: Readonly<Record<string, IconName>> = {
  "terminal.copy": "copy",
  "terminal.paste": "clipboard",
  "terminal.selectAll": "select-all",
  "terminal.find": "search",
  "terminal.clear": "clear",
  "terminal.scrollBottom": "scroll-bottom",
  "terminal.fold": "unfold",
  "terminal.auxiliary": "monitor",
  "terminal.recording": "documentation",
  "session.files": "upload",
  "send.open": "code",
  "terminal.embedded": "wrench",
  "terminal.resume": "refresh",
  "terminal.copySelectionAI": "ai",
  "terminal.agentActivity": "activity",
  "session.info": "details",
};

/** Menu keyboard handling is scoped to the popup, never document or xterm. */
function navigateMenu(event: KeyboardEvent<HTMLDivElement>) {
  if (event.nativeEvent.isComposing || event.keyCode === 229) return;
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const items = Array.from(
    event.currentTarget.querySelectorAll<HTMLButtonElement>(
      "button:not(:disabled)",
    ),
  ).filter((item) => item.closest('[role="menu"]') === event.currentTarget);
  if (!items.length) return;
  const index = items.indexOf(document.activeElement as HTMLButtonElement);
  const next =
    event.key === "Home"
      ? 0
      : event.key === "End"
        ? items.length - 1
        : (index + (event.key === "ArrowUp" ? -1 : 1) + items.length) %
          items.length;
  items[next]?.focus();
  event.preventDefault();
}

/** Renderer and native application menus consume the same finite descriptors. */
export function WorkbenchMenu({
  state,
  t,
  execute,
  enabled,
  context,
  onContextClose,
  helpOpen,
  onHelpClose,
  onOpenProjectHomepage,
}: {
  state: MenuState;
  t: (id: string) => string;
  execute: (action: Action) => void;
  enabled: (action: Action) => boolean;
  context?: MenuPopupRequest;
  onContextClose: () => void;
  helpOpen: boolean;
  onHelpClose: () => void;
  onOpenProjectHomepage: () => void;
}) {
  const [opened, setOpened] = useState<MenuPopupRequest>();
  const [expanded, setExpanded] = useState<string>();
  const menubar = useRef<HTMLElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  const submenu = useRef<HTMLDivElement>(null);
  const focusSubmenu = useRef(false);
  const help = useRef<HTMLDialogElement>(null);
  const request = context ?? opened;
  const requestRef = useRef(request);
  requestRef.current = request;

  function close(restoreFocus = false) {
    const current = requestRef.current;
    popup.current?.hidePopover();
    if (restoreFocus) {
      if (current?.terminalFocus) current.terminalFocus();
      else current?.opener.focus();
    }
    setOpened(undefined);
    setExpanded(undefined);
    focusSubmenu.current = false;
    onContextClose();
  }
  function openMenu(menu: MenuEntry, opener: HTMLButtonElement) {
    const rect = opener.getBoundingClientRect();
    onContextClose();
    setExpanded(undefined);
    focusSubmenu.current = false;
    setOpened({
      entries: menu.children!,
      x: rect.left,
      y: rect.bottom,
      opener,
    });
  }
  useEffect(() => {
    if (!request) return;
    // Keep menu mode armed while the pointer travels between groups. Explicit
    // dismissal avoids native auto-popover dismissal racing the next button click.
    const outside = (event: PointerEvent) => {
      if (
        event.target instanceof Node &&
        !popup.current?.contains(event.target) &&
        !menubar.current?.contains(event.target)
      )
        close();
    };
    const blur = () => close();
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("blur", blur);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("blur", blur);
    };
  }, [request, onContextClose]);
  useLayoutEffect(() => {
    if (!popup.current) return;
    if (!request) {
      popup.current.hidePopover();
      return;
    }
    const element = popup.current;
    element.showPopover();
    const position = () => {
      const bounds = element.getBoundingClientRect();
      element.style.left = `${Math.max(4, Math.min(request.x, innerWidth - bounds.width - 4))}px`;
      element.style.top = `${Math.max(4, Math.min(request.y, innerHeight - bounds.height - 4))}px`;
    };
    position();
    const first = element.querySelector<HTMLButtonElement>(
      "button:not(:disabled)",
    );
    // Even an entirely disabled menu owns Escape/Tab, rather than leaving
    // keyboard focus in the terminal that was active before opening it.
    (first ?? element).focus();
    window.addEventListener("resize", position);
    return () => window.removeEventListener("resize", position);
  }, [request, state.locale]);
  useLayoutEffect(() => {
    const parent = popup.current?.querySelector<HTMLButtonElement>(
      '[aria-expanded="true"]',
    );
    const child = submenu.current;
    if (!expanded || !parent || !child) return;
    // Anchor to the parent row, flipping at the right edge instead of changing
    // the top-level popup's width. Fixed positioning keeps terminal layout stable.
    const position = () => {
      const row = parent.getBoundingClientRect();
      const panel = popup.current!.getBoundingClientRect();
      const bounds = child.getBoundingClientRect();
      const left =
        panel.right + bounds.width <= innerWidth - 4
          ? panel.right - 1
          : panel.left - bounds.width + 1;
      child.style.left = `${Math.max(4, Math.min(left, innerWidth - bounds.width - 4))}px`;
      child.style.top = `${Math.max(4, Math.min(row.top, innerHeight - bounds.height - 4))}px`;
    };
    position();
    if (focusSubmenu.current) {
      child.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
      focusSubmenu.current = false;
    }
    window.addEventListener("resize", position);
    return () => window.removeEventListener("resize", position);
  }, [expanded, request, state.locale]);
  useEffect(() => {
    if (helpOpen) help.current?.showModal();
    else help.current?.close();
  }, [helpOpen]);

  function renderItems(entries: PopupEntry[], child = false) {
    return entries.map((entry) => {
      if (entry.separator)
        return (
          <div className="menu-separator" role="separator" key={entry.id} />
        );
      const icon =
        request?.terminalFocus && !child
          ? terminalMenuIcons[entry.id]
          : undefined;
      const checked =
        entry.id === "view.sidebar"
          ? state.sidebarVisible
          : entry.id === "view.auxiliary"
            ? state.auxiliaryVisible
            : entry.id === "view.panel"
              ? state.panelVisible
              : entry.action?.id === "language.change"
                ? (state.languagePreference ?? state.locale) ===
                  entry.action.locale
                : entry.checked;
      return (
        <div key={entry.id}>
          <button
            data-local-command={entry.onChoose ? entry.id : undefined}
            role={
              checked === undefined
                ? "menuitem"
                : entry.action?.id === "language.change"
                  ? "menuitemradio"
                  : "menuitemcheckbox"
            }
            aria-checked={checked}
            aria-haspopup={entry.children ? "menu" : undefined}
            aria-expanded={entry.children ? expanded === entry.id : undefined}
            disabled={
              entry.action
                ? (request?.terminalFocus !== undefined &&
                    entry.enabled === false) ||
                  !enabled(entry.action)
                : entry.enabled === false
            }
            data-action={entry.action?.id}
            onPointerEnter={() => {
              if (!child) setExpanded(entry.children ? entry.id : undefined);
            }}
            onKeyDown={(event) => {
              if (event.nativeEvent.isComposing || event.keyCode === 229)
                return;
              if (entry.children && event.key === "ArrowRight") {
                if (expanded === entry.id) {
                  submenu.current
                    ?.querySelector<HTMLButtonElement>("button:not(:disabled)")
                    ?.focus();
                } else {
                  focusSubmenu.current = true;
                  setExpanded(entry.id);
                }
                event.preventDefault();
              }
            }}
            onClick={() => {
              if (entry.children) {
                setExpanded(entry.id);
                return;
              }
              close(true);
              if (entry.action) execute(entry.action);
              else entry.onChoose?.();
            }}
          >
            {icon ? (
              <span className="menu-icon">
                <Icon name={icon} />
              </span>
            ) : (
              <span className="menu-check" aria-hidden="true">
                {checked ? "✓" : ""}
              </span>
            )}
            <span className="menu-item-label">
              {t(entry.label)}
              {entry.endpoint && ` · ${entry.endpoint}`}
            </span>
            {entry.shortcut && (
              <kbd className="menu-shortcut">{entry.shortcut}</kbd>
            )}
            {entry.children && (
              <span className="submenu-arrow">
                <Icon name="chevron-right" />
              </span>
            )}
          </button>
          {entry.children && expanded === entry.id && (
            <div
              ref={submenu}
              role="menu"
              className="menu-popup menu-submenu"
              aria-label={t(entry.label)}
              onKeyDown={(event) => {
                if (event.nativeEvent.isComposing || event.keyCode === 229)
                  return;
                if (event.key === "ArrowLeft") {
                  popup.current
                    ?.querySelector<HTMLButtonElement>('[aria-expanded="true"]')
                    ?.focus();
                  setExpanded(undefined);
                  event.preventDefault();
                  event.stopPropagation();
                } else if (
                  ["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)
                ) {
                  navigateMenu(event);
                  event.stopPropagation();
                }
              }}
            >
              {renderItems(entry.children, true)}
            </div>
          )}
        </div>
      );
    });
  }

  return (
    <header className="topbar">
      <nav
        ref={menubar}
        className="app-menu"
        aria-label={t("workbench.menu")}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing || event.keyCode === 229) return;
          const buttons = Array.from(
            event.currentTarget.querySelectorAll("button"),
          );
          const index = buttons.indexOf(
            document.activeElement as HTMLButtonElement,
          );
          if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
            buttons[
              (index + (event.key === "ArrowRight" ? 1 : -1) + buttons.length) %
                buttons.length
            ]?.focus();
            event.preventDefault();
          } else if (event.key === "Escape" && opened) {
            close(true);
            event.preventDefault();
          } else if (event.key === "ArrowDown") {
            buttons[index]?.click();
            event.preventDefault();
          }
        }}
      >
        {applicationMenu(state).map((menu) => (
          <button
            key={menu.id}
            aria-haspopup="menu"
            aria-expanded={request?.opener.dataset.menu === menu.id}
            aria-controls="workbench-menu"
            data-menu={menu.id}
            onPointerEnter={(event) => {
              if (
                event.pointerType !== "touch" &&
                opened &&
                !context &&
                opened.opener !== event.currentTarget
              )
                openMenu(menu, event.currentTarget);
            }}
            onClick={(event) => {
              if (!context && opened?.opener === event.currentTarget)
                close(true);
              else openMenu(menu, event.currentTarget);
            }}
          >
            {t(menu.label)} <Icon name="chevron" />
          </button>
        ))}
      </nav>
      <div
        className="layout-controls"
        role="group"
        aria-label={t("view.layout")}
      >
        {layoutControls.map(({ id, icon, panel, visible }) => (
          <button
            key={id}
            className="quiet icon-button"
            data-layout={id}
            aria-label={t(id)}
            title={`${t(id)}${state.shortcuts[id] ? ` (${shortcutLabel(state.shortcuts[id])})` : ""}`}
            aria-pressed={state[visible]}
            aria-controls={panel}
            onClick={() => execute({ id })}
          >
            <Icon name={icon} />
          </button>
        ))}
      </div>
      <div
        ref={popup}
        id="workbench-menu"
        popover="manual"
        className={
          request?.terminalFocus
            ? "menu-popup terminal-context-menu"
            : "menu-popup"
        }
        role="menu"
        tabIndex={-1}
        aria-label={t("workbench.workbenchMenu")}
        onScroll={() => {
          if (request?.terminalFocus) setExpanded(undefined);
        }}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing || event.keyCode === 229) return;
          if (event.key === "Escape") {
            event.preventDefault();
            close(true);
          } else if (event.key === "Tab") close();
          else if (event.key === "ArrowLeft" && expanded) {
            setExpanded(undefined);
            event.preventDefault();
          } else navigateMenu(event);
        }}
      >
        {request && renderItems(request.entries)}
      </div>
      <dialog
        ref={help}
        className="help-dialog"
        aria-labelledby="help-title"
        onClose={onHelpClose}
      >
        <h2 id="help-title">{t("help.title")}</h2>
        <p>{t("help.connect")}</p>
        <p>{t("help.detach")}</p>
        <p>{t("help.clear")}</p>
        <p>
          <a
            href={projectHomepage}
            onClick={(event) => {
              event.preventDefault();
              onOpenProjectHomepage();
            }}
          >
            {t("help.github")}
          </a>
        </p>
        <button onClick={onHelpClose}>{t("help.close")}</button>
      </dialog>
    </header>
  );
}
