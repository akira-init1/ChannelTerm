import { LineSidebar } from "./line-sidebar";
import { OutputFold } from "./output-fold";
import { ResizeQueue } from "./resize";
import {
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type Ref,
  type MouseEvent,
} from "react";
import { Terminal } from "@xterm/xterm";
import { flushSync } from "react-dom";
import { FitAddon } from "@xterm/addon-fit";
import type { Attachment, ClientError } from "../../shared/api";
import { host, unwrap } from "../host";
import { TerminalPresentation } from "./presentation";
import type { TerminalSettings } from "../../shared/terminal-settings";
import {
  defaultLineDisplay,
  type DisplaySettings,
  type LineDisplay,
} from "../../shared/display-settings";
import { PastePreview } from "./PastePreview";
import { SemanticHighlighter } from "./highlight";
import type { HighlightRule } from "../../shared/highlight-rules";
import { TerminalSearch } from "./TerminalSearch";

/** Controls for the current view; paste uses the existing bounded, authorized input path. */
export interface TerminalControls {
  clear(): void;
  focus(): void;
  copy(): void;
  hasSelection(): boolean;
  selectAll(): void;
  scrollBottom(): void;
  paste(): void;
  insertSizeCommand(): void;
  find(): void;
  expandCommandOutputs(): void;
}

/**
 * TerminalView owns xterm, local fitting, and bounded I/O for one client attachment.
 * Read one chunk after the previous render completes to avoid an output backlog.
 * Main owns attachment cleanup; disposing this view never closes a Host Session.
 */
export function TerminalView({
  attachment,
  targetName,
  t,
  settings,
  display,
  lineDisplay = defaultLineDisplay,
  onZoom,
  writable,
  controlVersion,
  visible,
  focused,
  highlightRules,
  onReady,
  onError,
  onDropped,
  ref,
  onContextMenu,
}: {
  attachment: Attachment;
  targetName: string;
  t: (id: string) => string;
  settings: TerminalSettings;
  display: DisplaySettings;
  lineDisplay?: LineDisplay;
  onZoom: (delta: number) => void;
  writable: boolean;
  controlVersion?: string;
  visible: boolean;
  focused: boolean;
  highlightRules: readonly HighlightRule[];
  onReady: () => void;
  onError: (error: ClientError) => void;
  onDropped: () => void;
  ref: Ref<TerminalControls>;
  onContextMenu: (event: MouseEvent<HTMLElement>) => void;
}) {
  const container = useRef<HTMLDivElement>(null);
  const local = useRef<Terminal | undefined>(undefined);
  const fitting = useRef<FitAddon | undefined>(undefined);
  const releasePresentation = useRef<(() => void) | undefined>(undefined);
  const changeHighlightRules = useRef<
    ((rules: readonly HighlightRule[]) => void) | undefined
  >(undefined);
  const gutter = useRef<HTMLDivElement>(null);
  const surface = useRef<HTMLDivElement>(null);
  const foldMargin = useRef<HTMLDivElement>(null);
  const foldHistory = useRef<HTMLPreElement>(null);
  const fold = useRef<OutputFold | undefined>(undefined);
  const sidebar = useRef<LineSidebar | undefined>(undefined);
  const lineState = useRef({
    display: lineDisplay,
    visible,
    text: settings.view === "text",
    t,
  });
  lineState.current = {
    display: lineDisplay,
    visible,
    text: settings.view === "text",
    t,
  };
  const terminalStyle = useRef(display.terminalStyle);
  terminalStyle.current = display.terminalStyle;
  const clipboardBusy = useRef(false);
  const sizeQueue = useRef<ResizeQueue | undefined>(undefined);
  const sizeObservation = useRef<Promise<void> | undefined>(undefined);
  const sizeOwned = useRef(!!attachment.ownsRemoteSize);
  const [remoteOwned, setRemoteOwned] = useState(!!attachment.ownsRemoteSize);
  const [sizeBusy, setSizeBusy] = useState(false);
  const sizeActionPending = useRef(false);
  function showSizeOwner(owned: boolean) {
    sizeOwned.current = owned;
    setRemoteOwned(owned);
  }
  async function changeSizeControl() {
    if (sizeActionPending.current) return;
    sizeActionPending.current = true;
    setSizeBusy(true);
    const target = local.current;
    try {
      await sizeObservation.current;
      const owned = await unwrap(
        host.resizeControl(
          attachment.id,
          sizeOwned.current ? "release" : "take",
        ),
      );
      if (target && target === local.current) {
        showSizeOwner(owned);
        if (owned && visibility.current)
          sizeQueue.current?.schedule(target.cols, target.rows);
      }
    } catch (error) {
      if (target && target === local.current)
        callbacks.current.onError(error as ClientError);
    } finally {
      sizeActionPending.current = false;
      setSizeBusy(false);
    }
  }
  const inputEpoch = useRef(0);
  const generation = useRef(controlVersion);
  if (generation.current !== controlVersion) {
    inputEpoch.current++;
    generation.current = controlVersion;
  }
  const pendingPaste = useRef(false);
  const [pasteDraft, setPasteDraft] = useState<{
    text: string;
    epoch: number;
    target: Terminal;
  }>();
  const [searchMode, setSearchMode] = useState<"closed" | "find" | "selection">(
    "closed",
  );
  const [searchFocus, setSearchFocus] = useState(0);
  const selectedText = () =>
    fold.current?.selection() || local.current?.getSelection();
  async function copy() {
    const text = selectedText();
    if (!text || clipboardBusy.current) return;
    clipboardBusy.current = true;
    const target = local.current;
    try {
      await unwrap(host.writeClipboard(attachment.id, text));
    } catch (error) {
      if (local.current === target)
        callbacks.current.onError(error as ClientError);
    } finally {
      clipboardBusy.current = false;
    }
  }
  async function paste() {
    const target = local.current;
    if (
      !target ||
      !inputEnabled.current ||
      !visibility.current ||
      clipboardBusy.current ||
      document.querySelector("dialog[open]")
    )
      return;
    const epoch = inputEpoch.current;
    clipboardBusy.current = true;
    try {
      const text = await unwrap(host.readClipboard(attachment.id));
      // A clipboard reply can arrive after detach, lease acquisition or a view replacement.
      if (
        local.current === target &&
        inputEnabled.current &&
        visibility.current &&
        inputEpoch.current === epoch &&
        !document.querySelector("dialog[open]") &&
        text
      ) {
        if (/[\r\n]/.test(text)) {
          pendingPaste.current = true;
          setPasteDraft({ text, epoch, target });
        } else {
          target.paste(text);
          target.focus();
        }
      }
    } catch (error) {
      if (local.current === target)
        callbacks.current.onError(error as ClientError);
    } finally {
      clipboardBusy.current = false;
    }
  }
  function selectAll() {
    // SearchAddon reselects a match after a resize or parsed output. Dispose
    // the search and its scheduled callback before giving selection to Copy.
    flushSync(() =>
      setSearchMode((mode) => (mode === "closed" ? mode : "selection")),
    );
    local.current?.selectAll();
    local.current?.focus();
  }
  useImperativeHandle(
    ref,
    () => ({
      // xterm.clear preserves the current line/parser and sends no remote reset.
      clear: () => {
        fold.current?.reset();
        sidebar.current?.clear();
        local.current?.clear();
      },
      focus: () => local.current?.focus(),
      copy: () => void copy(),
      hasSelection: () => !!selectedText(),
      selectAll,
      scrollBottom: () => local.current?.scrollToBottom(),
      paste: () => void paste(),
      insertSizeCommand: () => {
        const target = local.current;
        if (
          !target ||
          !visibility.current ||
          !inputEnabled.current ||
          document.querySelector("dialog[open]")
        )
          return;
        fitting.current?.fit();
        target.paste(`stty cols ${target.cols} rows ${target.rows}`);
        target.focus();
      },
      expandCommandOutputs: () => {
        fold.current?.clear();
      },
      find: () => {
        if (!local.current || !visibility.current) return;
        fold.current?.clear();
        setSearchMode("find");
        setSearchFocus((version) => version + 1);
      },
    }),
    [attachment.id],
  );
  const inputEnabled = useRef(writable);
  const callbacks = useRef({ onError, onDropped, onZoom, onReady });
  const previousReadLoop = useRef<Promise<void>>(Promise.resolve());
  const visibility = useRef(visible);
  const focusState = useRef(focused);
  focusState.current = focused;
  if (visibility.current && !visible) inputEpoch.current++;
  visibility.current = visible;
  // Use the latest guards/callbacks without recreating xterm on status updates.
  callbacks.current = { onError, onDropped, onZoom, onReady };
  const enabled = writable && settings.view !== "hex";
  if (inputEnabled.current && !enabled) inputEpoch.current++;
  inputEnabled.current = enabled;

  useEffect(() => {
    const presentation = new TerminalPresentation(settings);
    const terminal = new Terminal({
      cursorBlink: true,
      fontFamily: `${display.fontFamily}, monospace`,
      fontSize: display.fontSize,
      scrollback: 5000,
      // xterm does not inherit the shell palette. Keep its background aligned
      // with --editor-background in styles/app.css to avoid seams around cells.
      theme: {
        background: "#101318",
        foreground: "#d9e0ea",
        cursor: "#aeafad",
        cursorAccent: "#101318",
        selectionBackground: "#264f78",
        black: "#000000",
        red: "#cd3131",
        green: "#0dbc79",
        yellow: "#e5e510",
        blue: "#2472c8",
        magenta: "#bc3fbc",
        cyan: "#11a8cd",
        white: "#e5e5e5",
        brightBlack: "#666666",
        brightRed: "#f14c4c",
        brightGreen: "#23d18b",
        brightYellow: "#f5f543",
        brightBlue: "#3b8eea",
        brightMagenta: "#d670d6",
        brightCyan: "#29b8db",
        brightWhite: "#e5e5e5",
      },
      // The pinned official search addon uses proposed buffer/decorations APIs.
      // It stays in this renderer; it grants no IPC or device capability.
      allowProposedApi: true,
    });
    const fit = new FitAddon();
    local.current = terminal;
    fitting.current = fit;
    terminal.loadAddon(fit);
    terminal.open(container.current!);
    if (visibility.current) {
      fit.fit();
      if (focusState.current) terminal.focus();
    }
    const lines = new LineSidebar(
      terminal,
      gutter.current!,
      () => lineState.current,
      () =>
        lineState.current.display.foldMarkers
          ? fold.current?.draw()
          : undefined,
    );
    sidebar.current = lines;
    if (settings.view === "text")
      fold.current = new OutputFold(
        terminal,
        foldMargin.current!,
        foldHistory.current!,
        surface.current!,
        (id) => lineState.current.t(id),
        () => lines.schedule(),
        () => setSearchMode("closed"),
      );
    let stopped = false;
    // Earliest receipt in the bounded presentation tail. Mixed historical/live tails stay unknown.
    let tailReceipt: number | undefined;
    let tailPending = false;
    let resetVersion = 0;
    const writeObserved = (
      bytes: string | Uint8Array,
      receipt?: number,
      done?: () => void,
    ) => {
      const batch =
        settings.view === "text" && bytes.length
          ? lines.metadata.begin(receipt)
          : undefined;
      const version = resetVersion;
      terminal.write(bytes, () => {
        if (batch) {
          lines.metadata.finish(batch);
          // RIS can occur inside a write. Old anchors were invalidated before reset;
          // observe the new retained buffer only after the parser has finished.
          if (!stopped && version !== resetVersion)
            lines.metadata.finish(lines.metadata.begin(receipt, true));
        }
        if (!stopped) lines.schedule();
        done?.();
      });
    };
    const resetHandler = terminal.parser.registerEscHandler(
      { final: "c" },
      () => {
        resetVersion++;
        fold.current?.reset();
        lines.clear();
        return false;
      },
    );
    const geometry = new ResizeQueue(
      async (size) => {
        // A bounded status observation must not make the final geometry busy.
        await sizeObservation.current;
        if (
          stopped ||
          !attachment.remoteSize ||
          !visibility.current ||
          !sizeOwned.current ||
          sizeActionPending.current
        )
          return;
        const owned = await unwrap(host.resize(attachment.id, size));
        if (!stopped) showSizeOwner(owned);
      },
      (error) => {
        if (!stopped && (error as ClientError).code !== "busy")
          callbacks.current.onError(error as ClientError);
      },
    );
    sizeQueue.current = geometry;
    const sizeListener = terminal.onResize(({ cols, rows }) => {
      if (visibility.current) geometry.schedule(cols, rows);
    });
    if (visibility.current) geometry.schedule(terminal.cols, terminal.rows);
    const writeTail = (tail: Uint8Array) => {
      if (stopped) return;
      if (tail.length) {
        writeObserved(tail, tailReceipt);
        tailPending = false;
        tailReceipt = undefined;
      }
    };
    const styling = new SemanticHighlighter(writeTail);
    styling.setRules(highlightRules);
    const releasePending = () => writeTail(styling.release());
    releasePresentation.current = releasePending;
    changeHighlightRules.current = (rules) => {
      releasePending();
      const pending = styling.setRules(rules);
      if (pending.length) writeObserved(pending);
    };
    // Historical device queries are not current requests to this attachment.
    // Intercept queries at the parser (not by filtering user keystrokes or raw output).
    // Live queries still reach xterm's standard handlers, including split sequences.
    let replay = true;
    const queryHandlers = [
      { final: "n" },
      { prefix: "?", final: "n" },
      { final: "c" },
      { prefix: ">", final: "c" },
    ].map((id) => terminal.parser.registerCsiHandler(id, () => replay));
    const element = container.current!;
    const nativePaste = (event: ClipboardEvent) => {
      // Capture before xterm's own paste listener so native paste shares Main validation and preview.
      event.preventDefault();
      event.stopImmediatePropagation();
      void paste();
    };
    element.addEventListener("paste", nativePaste, true);
    const wheel = (event: WheelEvent) => {
      if (!event.ctrlKey || event.altKey || event.metaKey || event.shiftKey)
        return;
      event.preventDefault();
      event.stopPropagation();
      if (event.deltaY) callbacks.current.onZoom(event.deltaY);
    };
    element.addEventListener("wheel", wheel, { passive: false, capture: true });
    let pendingBytes = 0;
    // A failed write invalidates queued payloads; recovery must not replay them.
    let inputVersion = 0;
    let writes = Promise.resolve();
    let finishRender: (() => void) | undefined;
    const resize = new ResizeObserver(() => {
      if (visibility.current) fit.fit();
    });
    resize.observe(container.current!);
    const listener = terminal.onData((data) => {
      if (!inputEnabled.current || stopped) return;
      const bytes = new TextEncoder().encode(data).length;
      if (pendingBytes + bytes > 65536) {
        callbacks.current.onError({
          code: "input_queue",
          message: "Input queue is full. Remaining input was discarded.",
        });
        return;
      }
      pendingBytes += bytes;
      const version = inputVersion;
      const epoch = inputEpoch.current;
      writes = writes
        .then(async () => {
          if (
            stopped ||
            version !== inputVersion ||
            epoch !== inputEpoch.current ||
            !inputEnabled.current
          )
            return;
          await unwrap(host.write(attachment.id, data));
        })
        .catch((error: ClientError) => {
          inputVersion++;
          if (!stopped) callbacks.current.onError(error);
        })
        .finally(() => {
          pendingBytes -= bytes;
        });
    });
    const previous = previousReadLoop.current;
    previousReadLoop.current = (async () => {
      // Effect replay/refresh must finish the old bounded read before starting
      // another one for this attachment. Main cancels it on a real detach.
      await previous;
      let ready = false;
      try {
        while (!stopped) {
          // One bounded read/write callback per view, also when hidden. xterm pauses hidden DOM
          // painting; local receipt metadata must not wait until the user selects a tab.
          const output = await unwrap(host.read(attachment.id));
          if (stopped) break;
          const receivedAt = output.replay ? undefined : Date.now();
          replay = !!output.replay;
          if (output.dropped) {
            // Do not join a partial escape/UTF-8 sequence across missing bytes.
            fold.current?.reset();
            lines.clear();
            terminal.reset();
            tailPending = false;
            tailReceipt = undefined;
            presentation.reset();
            styling.reset();
            callbacks.current.onDropped();
          }
          if (output.data.length) {
            const receipt = tailPending
              ? tailReceipt === undefined || receivedAt === undefined
                ? undefined
                : Math.min(tailReceipt, receivedAt)
              : receivedAt;
            let rendered = presentation.output(
              new Uint8Array(output.data),
              output.text,
            );
            if (settings.view === "text") {
              const bytes =
                typeof rendered === "string"
                  ? new TextEncoder().encode(rendered)
                  : rendered;
              rendered = styling.write(
                bytes,
                terminalStyle.current === "semantic",
              );
              tailPending = styling.hasPending;
              tailReceipt = tailPending ? receipt : undefined;
            }
            await new Promise<void>((done) => {
              finishRender = done;
              writeObserved(rendered, receipt, done);
            });
          }
          if (!ready && !stopped) {
            ready = true;
            callbacks.current.onReady();
          }
        }
      } catch (error) {
        if (!stopped) callbacks.current.onError(error as ClientError);
      }
    })();
    return () => {
      stopped = true;
      styling.reset();
      finishRender?.();
      resize.disconnect();
      geometry.dispose();
      sizeListener.dispose();
      sizeQueue.current = undefined;
      element.removeEventListener("wheel", wheel, true);
      element.removeEventListener("paste", nativePaste, true);
      queryHandlers.forEach((handler) => handler.dispose());
      listener.dispose();
      resetHandler.dispose();
      lines.dispose();
      fold.current?.dispose();
      fold.current = undefined;
      sidebar.current = undefined;
      terminal.dispose();
      local.current = undefined;
      fitting.current = undefined;
      releasePresentation.current = undefined;
      changeHighlightRules.current = undefined;
      // Main owns detach/cancellation; React effect cleanup must not detach a
      // newly mounted view (including StrictMode effect replay).
    };
  }, [attachment.id]);

  useEffect(() => {
    if (!lineDisplay.foldMarkers) fold.current?.clear();
  }, [lineDisplay.foldMarkers]);

  useEffect(() => {
    sidebar.current?.schedule();
  }, [lineDisplay, visible, t, display.fontSize, display.fontFamily]);

  const highlightSignature = JSON.stringify(highlightRules);
  useEffect(() => {
    // Usage counters and another window's unrelated edits can reload equal rule arrays.
    // Only an actual rule change may flush a partly received line.
    changeHighlightRules.current?.(highlightRules);
  }, [highlightSignature]);

  useEffect(() => {
    if (!visible) {
      setSearchMode("closed");
      return;
    }
    fitting.current?.fit();
    if (local.current)
      sizeQueue.current?.schedule(local.current.cols, local.current.rows);
  }, [visible]);

  useEffect(() => {
    if (!local.current) return;
    local.current.options.fontSize = display.fontSize;
    local.current.options.fontFamily = `${display.fontFamily}, monospace`;
    if (visibility.current) fitting.current?.fit();
  }, [display]);

  useEffect(() => {
    // A preference change cannot leave a half-styled line pending or reset xterm.
    releasePresentation.current?.();
  }, [display.terminalStyle]);

  useEffect(() => {
    if (!visible || !attachment.remoteSize) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const observe = async () => {
      try {
        if (!sizeActionPending.current && !sizeQueue.current?.busy) {
          const owned = await unwrap(
            host.resizeControl(attachment.id, "status"),
          );
          if (!stopped) showSizeOwner(owned);
        }
      } catch {
        /* Keep the last display hint; every resize is checked by Host. */
      }
    };
    const poll = async () => {
      const pending = observe();
      sizeObservation.current = pending;
      await pending;
      if (sizeObservation.current === pending)
        sizeObservation.current = undefined;
      if (!stopped) timer = setTimeout(() => void poll(), 2000);
    };
    timer = setTimeout(() => void poll(), 2000);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [attachment.id, attachment.remoteSize, visible]);

  return (
    <>
      {attachment.remoteSize && (
        <div className="remote-size-controls">
          <span>
            {t(remoteOwned ? "terminal.sizeOwned" : "terminal.sizeLocal")}
          </span>
          <button
            type="button"
            disabled={sizeBusy}
            title={t("terminal.sizeHint")}
            onClick={() => void changeSizeControl()}
          >
            {t(remoteOwned ? "terminal.sizeRelease" : "terminal.sizeTake")}
          </button>
        </div>
      )}
      {searchMode !== "closed" && visible && local.current && (
        <TerminalSearch
          terminal={local.current}
          focusVersion={searchFocus}
          onSelectAll={selectAll}
          paused={searchMode === "selection"}
          onResume={() => setSearchMode("find")}
          hex={settings.view === "hex"}
          t={t}
          onClose={() => {
            setSearchMode("closed");
            local.current?.clearSelection();
            if (visibility.current) local.current?.focus();
          }}
        />
      )}
      <div ref={surface} className="terminal-surface">
        <div
          ref={gutter}
          className="line-sidebar"
          data-both-columns={
            (lineDisplay.timestamps && lineDisplay.sequence) || undefined
          }
          hidden={!(lineDisplay?.timestamps || lineDisplay?.sequence)}
        />
        <div
          className="fold-margin"
          ref={foldMargin}
          hidden={settings.view !== "text" || !lineDisplay.foldMarkers}
        />
        <div
          ref={container}
          className={`terminal-view ${display.terminalStyle}`}
          aria-label={t("workbench.io")}
          onContextMenu={onContextMenu}
        >
          <pre
            ref={foldHistory}
            className="fold-history"
            tabIndex={-1}
            hidden
            onCopy={(event) => {
              event.preventDefault();
              void copy();
            }}
            onMouseUp={(event) => {
              if (event.button === 0 && !fold.current?.selection())
                local.current?.focus();
            }}
          />
        </div>
      </div>
      {pasteDraft && (
        <PastePreview
          text={pasteDraft.text}
          sessionId={attachment.sessionId}
          targetName={targetName}
          t={t}
          valid={
            inputEnabled.current &&
            inputEpoch.current === pasteDraft.epoch &&
            local.current === pasteDraft.target &&
            visible
          }
          onCancel={() => {
            pendingPaste.current = false;
            setPasteDraft(undefined);
            if (visibility.current) local.current?.focus();
          }}
          onConfirm={() => {
            // Read the live guard again: a lease, detach, tab change or replacement invalidates this draft permanently.
            if (
              !pendingPaste.current ||
              !inputEnabled.current ||
              inputEpoch.current !== pasteDraft.epoch ||
              local.current !== pasteDraft.target ||
              !visibility.current
            )
              return;
            pendingPaste.current = false;
            setPasteDraft(undefined);
            pasteDraft.target.paste(pasteDraft.text);
            pasteDraft.target.focus();
          }}
        />
      )}
    </>
  );
}
