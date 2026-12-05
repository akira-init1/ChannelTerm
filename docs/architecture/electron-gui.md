# Electron GUI Architecture

The Electron prototype is an independent desktop client of a ChannelTerm Host. It automatically
connects to the default local Host and starts its fixed-path companion when that listener is absent.
It attaches to shared Sessions and can request serial or SSH creation from the Host. The Go Host retains the authoritative Application, leases,
Session Manager, Channels, and device connections. See the [overall architecture](overview.md)
and [repository map](repository-map.md) for Go ownership and the detailed source layout.

The [Electron engineering rules](../../gui/electron/AGENTS.md) supplement the root rules for
Electron/React/xterm contributions. This document owns the architecture and current behavior;
the scoped rules define review requirements without claiming that all future test cases or
features already exist.

Electron Main selects the Host's operator route for a current human credential. An explicit Agent
credential connects to the configured Agent MCP endpoint with its own permissions. Main retains
the configured endpoint for Agent setup and display. See [HTTP credential scopes](../reference/configuration.md#independent-http-client-credentials).

For third-party Agent setup, Main uses the selected Host's existing identity management route and
holds its one-time token in a window-scoped handoff. Main copies or saves the credential on request.
Renderer receives a masked preview. Closing the dialog or window, changing the Host, rotating or
revoking the identity in the desktop app, or five minutes of elapsed time invalidates the handoff. See the
[manual MCP client setup](../getting-started/mcp-server.md#connect-a-third-party-mcp-client-manually).

## Runtime presence

The detached companion owns its bounded lifecycle journal. Main records the latest observed child PID, exit code and signal independently, without a pipe or IPC dependency. See [Host lifecycle diagnostics](../reference/configuration.md#host-lifecycle-diagnostics).

Each connected window's Main-owned Host Client registers its own volatile instance on capable
Hosts. Attachments declare distinct monitor uses under that instance. Bounded terminal reads carry their original registration and cursor independently of the window's cached write-control generation. A file-cancellation confirmation retains its original connection, registration, request ID and generation through dismissal or confirmation. Main owns renewal and
best-effort end; proof secrets never cross IPC or enter saved preferences. A failed renewal blocks
new calls until explicit reconnect and never retries input. Older Hosts remain instance-unknown.

Serial file helpers inherit the initiating Host credential and a short-lived, target-bound parent
delegation through private environment values. Independent SSH file helpers use a window-declared
operation intent; their separate SSH connection is not a Host-managed worker or a second online
Host instance. Desktop HTTP setup retains registered-client attribution. Resize take/submit also carries
instance and control proofs; status/release uses the existing private resize capability. See the [MCP contract](../reference/mcp-tools.md#client-instance-presence)
for public provenance and its limits. Existing activity and transfer panels show bounded source
projections; this adds no takeover authority.

Main selects public identity/instance/entry fields, discarding unknown fields before IPC. Current
instance states come from coalesced snapshots (at most one query per two seconds per window).
Failed, missing or disconnected observations become unknown; retained identity does not imply
online presence. Actor labels and declared executable names remain separate from credential kind.
The new fixed `managedTransfers` bridge reads public Host summaries without exposing private paths
or itself granting cancellation. The separate interrupt action requires live human management authority. Serial Session events, Host task summaries and local SSH jobs retain
their distinct authority and visibility. The existing 200-row activity/32-per-Session transfer
bounds and 64-job workbench history remain; the panel renders the latest eight jobs.

Serial resume shows current provenance separately from the checkpoint's reported origin. Independent
SSH prefix resume has no saved original identity and displays unknown. Source and correlation details
are localized in all nine catalogs; neither raw input nor capabilities enter these views.

## Code dependencies

```mermaid
flowchart LR
    react["React components"] --> bridge["Renderer bridge adapter"]
    xterm["xterm view"] --> bridge
    bridge --> shared["Shared TypeScript API types"]
    preload["Preload"] --> shared
    preload --> preloadAPI["Electron contextBridge / IPC"]
    main["Main"] --> shared
    main --> windowAPI["Electron window / IPC APIs"]
    main --> client["Host Client"]
    client --> sdk["MCP TypeScript SDK"]
    client --> node["Node APIs"]
```

These are source imports, not process or network links. Renderer code imports no Main, Node,
filesystem, child-process, or MCP implementation. Shared types describe the small GUI bridge;
they are not another Host business protocol or a public multi-GUI SDK. React manages views;
the dedicated xterm component manages rendering, local fitting, and input events. Host Client
has no React dependency and never parses CLI output.

The permitted import direction follows these boundaries:

| Owner | Permitted dependencies and boundary |
| --- | --- |
| Renderer feature views and application shell | React/xterm, renderer-local UI, renderer bridge adapter, and shared contracts; no Main/Preload implementations or privileged APIs. |
| Renderer bridge adapter | Shared contracts and the typed `window.channelterm` surface; no MCP HTTP or credentials. |
| Preload | Shared contracts and Electron contextBridge/IPC; no Host Client or business policy. |
| Main | Electron/system APIs, shared contracts, and Host Client; no renderer implementation. |
| Host Client | Shared contracts, MCP SDK, and required Node APIs; no React, xterm, or view state. |
| Shared contracts and locale resources | Serializable types, pure menu descriptions/validators, English message definitions, and generated catalog data; no React, Electron, Node runtime, or process-specific imports. |

Renderer currently has `terminal`, `sessions`, and `transfers` features; `components/App` composes their views.
Feature-local hooks, state, and tests can be added when responsibility or verification requires
them. Cross-feature reusable UI belongs in `components`; feature internals are not a shared
service layer. Devices or MCP-related views require actual supported functionality before new
modules are added. They would use the same bridge boundary, not direct Host requests from React.
The current structure requires no global state framework, DI container, or plugin system.

## Workbench layout and display states

The renderer uses a dark terminal workbench with a `#101318` terminal, `#181d25` Session
sidebar, muted slate chrome, and blue selection accents. xterm retains its dark ANSI palette.
Main requests dark window chrome. On Windows, Electron reserves a 30 px title bar with
native minimize, maximize and close controls. Renderer draws the 12 px title and
22 px brand icon in the draggable space reported by the window controls overlay. Linux and macOS
use their native title bars.

The minimum window size is 760 × 500. The application
area has a 32 px application menu bar, a flexible workspace, and a 24 px full-width status bar.
The menu bar places menus on the left and three compact left/bottom/right layout toggles on the right,
without an application name, logo, or preview banner. The original slate/blue styling and
locally drawn pane-outline icons remain independent of VS Code assets.
**Session, Host, Terminal, View, Window, Settings, Help** expose the implemented actions described
in the [menu reference](../reference/gui-menus.md). Renderer popovers and the native Electron
application menu share finite action IDs, state hints, and Lingui catalogs. Language switching
updates all supported menu languages without resizing xterm. The renderer
strip remains the visible Windows/Linux menu surface; macOS also has its native system menu.
The official Lingui CLI maintains PO catalogs and compiles shared resource imports before both
esbuild and Vite run. Each process owns its own Lingui instance; there is no cross-process
translation loader or credential access. See the [maintenance workflow](../development/electron-gui.md#menu-translations-lingui-590).
A 48 px activity rail selects the connection history, trusted LAN Host directory or debug sidebar. Changing panels preserves the current attachment. The sidebar
defaults to 260 px, or 210 px with a 40 px rail at viewport widths of 900 px or less. Its edge
is a draggable, keyboard-focusable separator: Left/Right adjust by 10 px, Home/End select the
allowed limits, and double-click restores the current viewport's default. Width is clamped
between 180 and 480 px with additional viewport bounds to keep the terminal usable. When both
sidebars are visible, each is capped at half the width remaining after reserving the activity
rail, 320 px for the terminal and 16 px for its fold margin.
The Sessions sidebar also projects the connected Host's saved Channel catalog through the fixed
`savedChannels` IPC method and authenticated `channel_list` tool. Main validates and returns
the ID, nickname, transport, binding state and permissions projected by the Host. The terminal
permissions cover reads, raw input, managed commands, serial boot operations and external serial
debugger bridges. File permissions identify the allowed protocol and direction. Closing the panel
or changing Hosts discards the snapshot. Discovery creates no attachments or device permissions.
When a user selects a connected row, Main submits its immutable ID to `terminal_session_attach`
on the same Host. It matches the Host receipt to open Session metadata using the ID, reference
and registration generation before creating a tab or registering a monitor. The tab retains the
verified reference for its lifetime.
An operator can bind an unbound row to a manually selected registration. The fixed
`bindSavedChannel` IPC pins the window's current Host endpoint and the observed generation.
Main sends that confirmation to the authenticated Host binding route. Application owns
the target and authorization checks. The window refreshes the catalog after confirmation.
The secondary sidebar starts hidden, displays current Session
metadata, and has the same width controls on its left edge. This is window-local view state;
hiding either sidebar preserves its preferred width. Language, layout and terminal defaults survive GUI restart; see [workspace persistence](#preferences-and-workspace-recovery).
The terminal takes the remaining width and height. Its header contains independent terminal tabs
and a New Tab button. Each tab owns an attachment or an empty Session chooser. Selecting a Session
fills the selected empty tab, activates an existing view for that Session, or adds a tab. To attach
the same Session again, first create an empty tab. The close icon performs **Close tab (detach)**;
closing the last tab returns to the welcome workspace and leaves the window and Host connection
open. The welcome workspace scrolls within the terminal area. See [welcome shortcuts and recent
connections](../reference/gui-menus.md#recent-and-saved-connections). Background terminals retain
their xterm buffers and cursors; selection changes do not detach them.
Main addresses tab input, output, activity, SSH PTY size control, diagnostics and U-Boot work by the registration
reference captured at attach. A recording owns a separate monitor and cursor on that same
registration and can outlive its tab. Reopening a Session with the same ID requires a new
attachment. Its transfer events and output boundaries start with independent cursors.

Serial creation includes common baud-rate presets and a Custom option for integer rates
from 1 to 4,000,000. The default
remains 115200. Presets are suggestions, not a guarantee that a particular driver or device can
use the rate; Host validation remains authoritative. Data bits, parity, stop bits and flow control
retain their finite selectors. The CLI already accepts custom rates through `--baud`.
Serial presentation includes the [common terminal encodings](../getting-started/serial-terminal.md#character-encoding-description-and-hexadecimal-view), text/read-only hex view,
and an optional local description. The compact encoding button in the attached serial header
opens the same presentation settings. Applying them reattaches this client and replays only
retained Host output; it does not clear Host buffers, reset the device, or close the shared Session.
Up to 64 Session preferences are cached per window until Host disconnection. Open-tab settings also persist in the local workspace snapshot; these are not
saved profiles or shared metadata. Descriptions allow one line of at most 512 UTF-8 bytes without
control characters. No SSH setup, electrical serial settings, or MCP schemas change.

The terminal view uses Host command events to hide the echoed `terminal_exec` bootstrap and
completion marker. Command output, line endings and subsequent prompt bytes pass through
unchanged, including during retained-output replay. If bytes arrive before their boundary event,
Main holds the attachment cursor and rereads from the bounded Session buffer. This also covers
a replay beginning inside an active command's marker. Buffer overwrite follows the usual display
loss handling. Raw recording has its own cursor and includes the protocol bytes.

Main's attachment-local codec decodes legacy bytes after protocol-byte suppression and adds
optional text to the bounded output response; the original bytes remain available for inspection.
It uses native streaming CJK decoders, complete-pair Big5/HKSCS decoding, and iconv-lite single-byte
codepages to preserve split supplementary characters and avoid browser ISO/DOS alias limitations.
Renderer formats hex or renders the supplied text; no Node codec dependency enters Renderer.
The finite encoding catalog and codec are independent of Serial/SSH connection setup.
The file dialog's Base64/raw selector is separate from terminal character encoding. Main validates
the finite wire value and passes a fixed `--wire` argument to the companion CLI; no new command
execution capability or MCP interface is exposed. Base64 is the default for both clients.
The UTF-8 path still passes raw bytes to xterm. Missing output resets decoder and parser state;
malformed device text uses replacement characters. Hex view prints received bytes and safe ASCII,
never interpreting remote escapes; offsets count observed bytes and restart after a gap. Rows may
end at read boundaries. Main independently rejects ordinary keyboard/paste writes in hex view and validates all
settings. For text input, Main's `iconv-lite` encoder rejects lossy conversion before queueing and
sends encoded bytes through the existing authenticated base64 write path. Lease checks and
no-replay behavior remain unchanged. File transfers and other clients always retain raw bytes.

The sidebar provides case-insensitive local search by reference, label, endpoint, or transport,
and collapsible Serial, SSH, and Other groups. Group counts reflect the filtered rows; the
overall count still reflects all Host Sessions. Filtering or collapsing rows never detaches
the selected Session. Group expansion and search are temporary view state, not saved profiles.
Rows use two compact lines: label/reference, then endpoint and state. A reference is shown on
the second line only when a distinct custom label occupies the first; there is no duplicate
reference-only third line. The list scrolls independently, keeping search and the compact bottom Host panel visible. Host status,
configured endpoint, and connect/disconnect live in that panel. Reopen a collapsed sidebar
using the activity rail to access these controls. Long endpoints and Session labels truncate
visually with their full value available on hover.
The status bar distinguishes no attachment, enabled input, paused input, lease read-only,
and an unavailable Session. These labels report client snapshots, not write authority. The
terminal has no separate input-hint box or command composer. Input remains directly in xterm.
Dragging refits local xterm cells. Only the SSH view holding remote size control forwards geometry; dragging never detaches.
No baud rate, throughput, or other unavailable Session metadata is invented.

The status bar's **Copy for AI** action sends only the captured attachment and resolved language
through a fixed IPC method. Main fetches current target metadata, revalidates ownership, validates
single-line field bounds and formats a localized plain-text clipboard message. No terminal content,
credentials or AI-service connection enters this path. The display abbreviates the opaque ID while
the clipboard retains it in full; see the [target copy contract](../reference/gui-menus.md#window-action-contracts).

| State | Display and supported next action |
| --- | --- |
| Host disconnected | Compact terminal hint to connect; Session refresh is disabled. |
| Connecting / attaching / detaching / disconnecting | Named progress text; connection and Session actions are disabled until the operation completes. |
| Host connection failed or lost | Safe error notice, offline status, and **Retry connection**; stale Session entries are removed on connection loss. |
| Connected with no Sessions | **No Sessions available** and **Session > New Connection...**; serial setup is available, while SSH requires the standalone Host API. |
| Connected with Sessions but no attachment | **Select a Session**; open Sessions are selectable, closed entries are disabled. |
| Attached | xterm occupies the workspace, the selected Session is marked, and **Close tab (detach)** is available. |
| Lease / rejected input / closed Session / output loss | Existing notices and recovery semantics remain visible; input status reflects the available snapshot. Output-loss notices only belong to the attached view. |

Empty states use a small heading and one actionable hint, without a welcome hero or onboarding
steps. Notices scroll within at most 25% of the workspace height to retain terminal space.
Window resizing fits local xterm cells and forwards geometry only for the SSH view holding size control.
The measured terminal container has no padding; spacing sits outside it so FitAddon does not
overestimate the available cell area. Application styles do not target xterm's internal
`.terminal` class.

The resizable right sidebar shows **Agent Activity** in an independently scrollable area.
Local workbench preferences store its visibility and preferred width (336 CSS px by default).
The renderer clamps the visible width in compact windows and temporarily hides the sidebar
below 720 CSS px.
The bottom panel starts hidden and has **File transfers**, **Session status** and **Session activity** tabs. View menu
actions can open any tab even with no retained history. A newly observed transfer or a local
start/resume opens File transfers; later progress updates do not reopen a manually hidden panel.
The top divider resizes the bottom panel from 100 px to 45% of the workspace, with Up/Down,
Home/End, pointer dragging and double-click reset. The bottom tabs support drag reordering and
Shift+Left/Right on a focused tab. Ordinary opening and startup restore the last selected tab
or use the first tab when there is no valid saved selection.
Named menu actions still open their specific tab. Arrow keys and Home/End change selection.
Hiding panels or changing tabs keeps transfer observation and cancellation state mounted and
never closes an attachment or changes a Host lease. Transfer labels remain 12 px with 6 px tracks.

Layout shortcuts use a renderer capture listener and the same finite action dispatcher as menus
and toolbar buttons. The listener excludes dialogs, menus, text editors, IME and AltGr; assigned
chords in xterm are consumed before terminal input, without device writes. Shared pure validation
limits stored bindings and native-menu display hints to three layout and two terminal clipboard actions. No OS-global
shortcut or Electron accelerator is registered. Settings stores validated bindings in renderer
local storage; no credentials or Host configuration are persisted there. See the
[shortcut contract](../reference/gui-menus.md#layout-shortcuts) for defaults, focus rules and recovery.

Terminal clipboard actions use two fixed Main-owned text IPC methods, validating the trusted
caller, current attachment and the existing 64 KiB UTF-8 limit. Renderer copies only xterm's
selection, rechecks view identity/writability after clipboard reads, and pastes through xterm
and the ordinary bounded Host write path. No browser permission or arbitrary clipboard format
is exposed. Display preferences are validated local state; font updates refit the existing
terminal and do not replace its parser, output cursor or attachment.

Paste containing CR or LF opens an attachment-local preview before xterm receives the text.
Menu, shortcut and native paste events share the Main clipboard read and 64 KiB limit. Confirmation
is single-use and rechecks the original xterm instance, visibility and input epoch; a lease/read-only
transition invalidates the draft even after input becomes available again. Detach discards the draft.
Accepted input still uses xterm newline/bracketed-paste processing and Main's encoding/Host authority.
No queued draft is replayed after a state change. Preview text is local React state, never Host history.

The terminal view's semantic highlighter consumes the shared default definitions and modifies only
the bytes sent to its xterm instance. It retains at most 8 KiB of an incomplete line. After 50 ms
it releases incomplete text raw, except that a possible `user@host:path` or `[user@host]:path`
prefix of up to 256 bytes gets one additional 200 ms for the remaining fragments. A recognized
prompt displays immediately. If an escape sequence follows in the same read, the view emits
the prompt first and forwards the control bytes in order to xterm.
Each new tail starts its own deadline. Event-loop delays can postpone timer callbacks.
Per-line matching is capped at 2048 candidates and 512 rendered spans; excessive/unsafe lines pass
through raw. Split UTF-8, remote ANSI state, alternate screens and data-loss resets retain explicit
handling. HEX bypasses this layer. Disposal cancels the timer and discards unfinished local styling.

Saved connections can add up to 32 validated literal rules, evaluated before default rules with
earlier custom rules taking overlapping text. They share the same match/span bounds and VT safety
state. Updating rules flushes a partial line raw without resetting remote ANSI state, repainting
retained cells or replaying output. Templates are independent value copies, not live references.
Rules stay in Renderer storage; only an optional validated local profile UUID accompanies client
terminal settings through Main attachment descriptions, splitting, window handoff and workspace
recovery. It confers no Host capability and is absent from Session metadata. New-view defaults
strip this reference. Unknown/deleted profiles use the shared defaults.

Plain mode disables new semantic insertion and overlays black/white colors on the pinned xterm
DOM renderer, including retained cells, TrueColor, inverse and OSC-selected backgrounds. It does
not remove terminal control sequences or change parser attributes, so returning to the default
style restores retained color state. This scoped CSS depends on the pinned DOM renderer and must
be revalidated before upgrading xterm or adding a canvas/WebGL renderer. Selection and decorations
remain separate; cursor colors are handled explicitly. Style changes neither recreate attachments
nor replay device bytes. Font/style preferences stay in the existing local display settings.

Current-terminal literal search uses the pinned official `@xterm/addon-search` 0.16.0 with
xterm 6.0.0; both packages identify upstream commit `f447274f430fd22513f6adbf9862d19524471c04`.
This explicitly opts the terminal into proposed buffer/decoration APIs, not Electron permissions
or an IPC capability. Keep that dependency pinned and revalidate the native search suite before
upgrading. The addon is pure JavaScript with no runtime dependencies; its MIT notice is bundled.
Renderer code calls its public API and never exposes the terminal object through Preload.

The renderer records receipt time and sequence numbers in the [line metadata margin](#local-line-metadata).

Search is scoped to one mounted view's retained decoded text (or displayed HEX text), with a
256-code-unit query limit, 100 ms input debounce and highlights for at most 1000 matches. At the limit
the UI reports a lower bound, not an exact total. The addon batches output-driven refreshes and
retains no Host cursor/history of its own. Closing search, hiding the tab or disposing the view
removes addon listeners, timers, caches and temporary decorations. Find, navigation and select-all
are local actions. Query text stays in the renderer. Find expands this view's command
blocks before searching its retained xterm buffer.

## State ownership

Main captures the Host registration reference when a tab attaches. A release preview opened
from that tab uses its window-local handle to select the original reference. Main checks
the Session ID and reference in the preview before issuing a confirmation ticket. On Hosts
using the attachment-bound `terminal_close` workflow, the confirmed call also targets that
reference. A reused Session ID requires a fresh attachment. Application owns the close and
its result. See the [close contract](../reference/gui-menus.md#window-action-contracts).

| Owner | State and lifetime |
| --- | --- |
| Go Host | Authoritative Application, Session/Transport/device lifecycle, Lease decisions, retained output, and serialized writes. |
| Main / Host Client | Window registry, one authenticated client and file adapters per window, credentials, request cancellation, and independent attachment handles/cursors. Closing these resources does not close the shared Session. |
| Preload | Narrow IPC forwarding; no separate Session, authentication, or Lease state. |
| React views | Selection, connection/status displays, safe errors, and Host snapshots for presentation. Cached Lease state can disable input but cannot authorize a write. |
| Terminal view / xterm | Terminal parser, bounded display history, render pacing, local input queue, and view-owned listeners/observers. Raw output does not flow through global React state. |

Client queues and attachment generations coordinate local work only. They are not a second
writer arbiter or Session Manager. Reattachment and cleanup must reject stale completions; a
write whose result is uncertain is not replayed automatically. xterm's visible state and the
Host's bounded retained bytes do not establish a complete historical terminal-state snapshot.

### Agent activity

The Agent Activity right sidebar uses the same management snapshot as the CLI through one
fixed, validated Main/Preload request. Each window polls while the sidebar and window are visible.
A replacement query, hidden sidebar or window cleanup cancels that window's pending request. The
monitor uses local Session labels and has its own query lifetime, independent of terminal output
cursors. Lingui renders the tool descriptions from the same PO entries used by the CLI. Sidebar
labels are desktop-only.
See the [Agent activity Host API](../reference/gui-host-api.md#agent-activity).

### Retained Session observations

Main owns an `ActivityFeed` per attachment with separate activity/event cursors, independent of
terminal output and transfer suppression. The fixed `activity(attachmentId)` bridge validates
window ownership and exposes only sanitized rows. Each window permits one concurrent pair of
`terminal_read_activity` / `terminal_session_events` calls, at most 32 entries per stream, with
a 1 ms cursor wait under the existing request deadline. Both responses validate before either
cursor advances. Activity payload processing is bounded by the Host's 16 MiB retention contract;
raw Base64 input is counted then discarded, never retained in the feed or sent through IPC.
Structured details are allowlisted and capped at 512 characters per row. Each feed keeps 200 rows,
with sticky Host-loss and local-truncation notices until detach.

Renderer mounts the activity poller only while its panel is visible, schedules one read per
second after completion, and ignores late results after unmount or attachment replacement. An
in-flight read may finish after hiding; detach/disconnect aborts it. The Host remains the source
of observations and lifecycle authority. Source labels carry no authentication guarantee; debug
reports carry an explicit client-report label. See the [menu contract](../reference/gui-menus.md#session-activity).

## Windows and tab handoff

Main owns up to 16 BrowserWindows, including provisional handoff destinations. Each window owns
its Host Client, connection generation, native-dialog/file capabilities, and menu snapshot. Renderer
owns up to 32 tabs per window, selected tab, layout, input-pause notices, and xterm controls keyed by
tab ID. Host Client bounds attachments to 32; changing presentation at that limit requires first
closing a tab because replacement attaches before detaching the previous view. Read cursors,
codecs, cancellation and write queues belong to individual attachments, even for the same Session.
A process-wide startup coordinator reuses the same local Host; creating a window never creates a
second Session or a second Host manager. New windows inherit the source language preference and,
when connected, connect to the same configured Host. Later locale/layout changes are window-local.
Display, shortcut and workbench defaults use local storage. Each window reserves its own bounded
workspace slot. Connection actions become available after Renderer loads that slot and the
window's incoming attachment metadata. An explicit retry after an initialization error reloads
the metadata before connecting.

**Move Tab to New Window** captures the clicked attachment, including a background tab. Main
checks ownership and the source file-operation gate, blocks new source writes, and waits for accepted
writes to settle. It creates a hidden destination with its own authenticated client and attaches the
same opaque Session ID, without scanning/opening a device. The destination receives only the new
attachment, presentation settings, pause state and a single-use move ID through its own IPC surface.
Its xterm view acknowledges after the first Host read and render callback; only then does Main commit,
detach the source handle and show the destination. Before commitment, failure, reload, window closure,
or a 20-second deadline discards the destination and retains the source attachment. No uncertain input
is replayed. There is at most one pending move from a window. Provisional destinations cannot write,
create connections or run file operations. IPC validates both caller ownership and target attachment.
Main retains the Host-issued registration generation when attaching. A move or split must find
that generation before attaching the new view. Copying an AI target checks it before writing
metadata to the clipboard. A successor with the same ID and short reference requires a fresh selection.

Moving rebuilds xterm from up to 64 KiB of recent Host output. A translated notice explicitly says
that full screen/parser state and older history may be unavailable. It does not serialize an xterm
snapshot, copy old queued input, or promise lossless history. Hidden tabs continue one bounded
read followed by its parse callback, preserving local observation times without waiting for selection.
xterm suppresses hidden DOM painting; auxiliary gutters draw only for visible views. Host overwrite
still resets presentation and reports loss.
Their xterm scrollback remains bounded to 5,000 lines. Closing or disconnecting one window cancels
only its client resources; other windows and shared Sessions continue. App exit closes all GUI
clients. Active owned file operations block that window's close/disconnect and app exit, while other
windows remain independent. See the [menu contracts](../reference/gui-menus.md#window-action-contracts).

Local tab dragging and focused-tab Shift+Left/Right reorder the existing records without replacing
attachments or changing their cursors. A renderer-local drag identity rejects external and
cross-window drops; moving to another window remains the explicit guarded handoff above.
Each window can display two equal panes, side by side or stacked, within the same 32-tab bound.
Splitting an attached view creates an independent attachment to its exact Session; changing the
orientation of an existing split reuses both views. Both visible views read independently, while
only the selected pane can accept input under the existing Host control guards. Focus changes
invalidate pending local input through the existing input epoch. Focus alone never takes SSH
remote-size ownership; only its current Host-authorized owner forwards fit sizes.

The two pane positions remain stable when focus changes. Selecting a third tab replaces the
focused slot; Single view hides the companion without detaching it. Closing or moving either pane
collapses the layout and retains the surviving view. Failed attachment creates no tab; late results
after source replacement or connection generation change are detached. Split state contains local
tab identities only and adds no Session lifecycle or writer arbitration.

## File operations

Each window's Main file adapters own native local selection capabilities and one in-flight desktop file
operation. Renderer receives an opaque selection ID and display basename, not unrestricted file
access. IDs are bound to Session/direction, expire after ten minutes, are cleared on disconnect, and are consumed on start.
Native drops resolve OS-backed File objects only in sandboxed Preload through Electron `webUtils`;
the fixed drop IPC validates the caller, at most 16 absolute paths, regular-file/directory types,
and the original live Host before creating the same one-use selections. Renderer receives kinds
and basenames, never local paths. A bounded Renderer batch captures one target/destination and
awaits each existing transfer; cancellation, failure or Host replacement stops subsequent items.
Serial drops resolve the shell directory through the existing browser. SSH drops reuse the
credential form and recursive SFTP/SCP client.

Directory choice UI is adapter-owned. Core config owns the shared local preference; Main reads and
saves it through fixed `file preferences --json` companion invocations, with bounded output/time
and existing config locks. It never edits TOML in JavaScript or changes the remote Host's grants.
The default `ask` decision occurs once per directory batch, while normal files start directly.
Both picker and drop pass an explicit `tar|files` value; per-file/resume conflicts are rejected.
See [configuration](../reference/configuration.md#toml-schema) and the
[drop workflow](../getting-started/file-transfer.md#shared-directory-preference-and-desktop-drops).

For serial operations, the adapter invokes the fixed app-owned CLI using argument arrays and a Main-only credential
environment, without a shell or PATH lookup. It reads bounded JSON records, never human progress
or stderr. The CLI reuses Application transfers and the existing authenticated Host/Lease path.
No new MCP tool, HTTP upload endpoint, raw device connection, or TypeScript transfer protocol is added.

Optional resumable transfers use the same companion and Lease. Main adds a finite `resumable`
boolean, lists bounded checkpoint summaries using `file jobs --json`, and resumes only a validated
24-hex job ID on the captured Session. Paths and peer bindings remain in the Go client checkpoint
store; Renderer receives only basename, direction, kind, confirmed bytes, total and phase. The CLI
checks the fresh lease against the recorded registration before device I/O and verifies the source
and confirmed prefix. Desktop delegation is scoped to the original open registration.
The separate Resume dialog never reconnects, grants authority or replays an uncertain publication.
All menu surfaces share `file.resume`; unknown/closed/leased serial targets stay unavailable.

For SSH Sessions, `ssh-files.ts` invokes the same fixed CLI's dedicated SFTP/SCP commands with
bounded JSON-line progress. Main revalidates the live Session endpoint and native selection before
launch. The companion reads credentials on private stdin and invites Main to authorize one
request on the executing Host. The Host receives the selected paths and credentials over a
same-account local socket. It opens a dedicated connection using the selected trust file and the
original Session's verified key. See the [local file API](../reference/gui-host-api.md#local-ssh-file-operations).
GUI copies always verify
SHA-256. Single-file SFTP resume delegates prefix validation and final verification to Application;
SCP and directories do not resume. Main retains at most 32 display records, with the latest eight
shown in the panel; these records are not persistent checkpoints. Completion requires the CLI's
completion record and successful exit. The finite advanced intent defaults to no overwrite, no
safe replacement and no operation deadline. Main enforces resume conflicts and SFTP-only safe
replacement, requires native default-cancel approval for overwrite, and revalidates the original
Session after confirmation. A positive CLI deadline has a five-second Main cleanup grace. The
adapter accepts one started record and one terminal record, rejects trailing/reordered records,
and retains bounded final counts and typed reasons; a failed child never confirms destination
state or rollback. No arbitrary CLI flags are exposed.
Cancellation closes the companion socket and cancels the associated Host operation. Partial
files remain available for explicit recovery. SSH file operations require no terminal Lease. Serial
and dedicated SSH operations share that window's busy gate. Renderer reload/crash cleanup cancels
the owned SSH child and clears its display history, so a disconnected view cannot strand an
uncancellable background transfer.

The `ssh-browser.ts` adapter uses the same fixed companion's structured SFTP
`ls/stat` records. It validates the live SSH endpoint before launch and again before returning
the snapshot, with one request per window, a 25-second CLI operation timeout and a 30-second
child-process deadline. Its read-only endpoint accepts only `ls/stat`. Main rejects
malformed streams, unsafe navigation names, duplicate names, unsafe numeric metadata, more than
1024 entries, over 1 MiB of names, records above 32 KiB or streams above 8 MiB; it waits for
completion and successful process exit before publishing rows. Browsing retains no credentials
or history; secrets go through stdin and stderr is discarded. Dialog disposal or window/Host
cleanup cancels the child without closing the shared terminal. Starting an SSH transfer or
reconnecting is blocked until browsing has settled. The existing SFTP client enumerates a
directory before producing this bounded machine result; this is not server-side pagination.

The separate fixed `manageSSH` IPC accepts only `mkdir/rename/rm/rmdir` with bounded absolute
named paths. `ssh-management.ts` validates this intent and final CLI receipts. Main shows a native
confirmation (default Cancel), rechecks the original Session registration/endpoint before launch,
and uses the same one-child limit and credential pipe. It declares an independent file operation
for presence; remote SFTP account permissions remain authoritative. Rename has no overwrite option,
deletion has no recursion, and no arbitrary commands or PTY writes are exposed. Cancellation or
lost/invalid completion yields unknown final state once a child has launched. Renderer clears
stale listings and never retries; later inspection is explicit. A post-operation target change
cannot publish a success against a replacement Session.

For serial transfers, Host Client separately reads structured Session events for UI progress and cursor-based terminal
presentation. It refreshes events after each raw read before exposing bytes, so a published Lease
boundary precedes suppression. Event loss suppresses uncertain bytes and reports display loss;
Evicting old hidden ranges conservatively suppresses the older prefix and reports display loss.
Host buffers and other clients' raw cursors remain unchanged. State is bounded to 64 observed
Sessions, 32 transfer records and 1024 hidden ranges per Session. The GUI panel is collapsible and
vertically resizable; terminal space remains primary. Completion requires lease release as well as
verification. Cancellation uses Host confirmation IDs, rechecks the actual transfer after opening
confirmation, and cannot silently target a replacement. The themed Renderer dialog receives only
a single-use Main confirmation ID; Main retains the Host request and Session binding. Escape and
dialog dismissal are negative answers, as are disconnect/reload/close cleanup; Host expiry remains
the fallback if cleanup cannot reach the server. Running owned operations block disconnect,
reconnect and window/app close; abnormal process exit still relies on existing Host recovery.
For blocked close/quit attempts, Main sends a fixed payload-free notification through Preload.
Renderer deduplicates it into one themed notice and opens the transfer panel. Dismissal grants no
close permission, cancels no operation and never schedules a deferred close.

## Diagnostic saves

Main's window-owned `DesktopDiagnostics` allows one pending save and a 60-second deadline,
including the native picker. Renderer supplies only a validated snapshot attachment/raw opt-in
or a bounded existing diagnostic ID, never a path. Host Client uses the existing export/read MCP
tools and revalidates the exact attachment and connection after awaits. Download offsets are
independent of terminal, activity and transfer cursors. The adapter accepts at most 16 MiB, one
64 KiB chunk at a time, with exact Base64, contiguous offsets, stable metadata, EOF, total-size
and SHA-256 checks. It never retries export or writes terminal bytes.

The selected local file is created exclusively with owner-only mode where supported. Existing
files and symlinks are not replaced. Main streams, syncs and closes verified output; errors and
cancellation close and remove its partial file, with explicit cleanup failure reporting. Window
closure, Host disconnect and cancellation abort the window-owned save. Only the basename and
non-sensitive archive metadata return through IPC; raw ZIP bytes stay in Main and the selected
file. See the [menu workflow](../reference/gui-menus.md#diagnostic-zip-export).

## Processes and communication

Inside Electron, UI calls cross an isolated context and then a process boundary:

```mermaid
flowchart TB
    subgraph renderer["Renderer process"]
        ui["React + xterm"] -->|"Typed bridge methods"| preload["Isolated Preload context"]
    end
    subgraph main["Main process"]
        client["Window lifecycle<br/>and Host Client"]
    end
    preload -->|"Validated Electron IPC"| client
```

Menu state flows from Renderer through a validated fixed IPC method to Main's native menu
builder. Native selections flow back through a fixed, filtered Preload subscription to the same
renderer dispatcher used by toolbar and context-menu actions. Only known IDs and bounded display
hints cross that boundary. Main's separate fixed quit method uses normal client cleanup. See the
[menu targeting/security contract](../reference/gui-menus.md#targeting-state-and-security).

Main connects to the separately running Host:

```mermaid
flowchart LR
    client["Electron Main<br/>Host Client"] -->|"Authenticated MCP HTTP<br/>on loopback"| mcp["Go Host<br/>MCP adapter"]
```

Within the Go Host, the request path is:

```text
MCP adapter -> Tool Registry -> authoritative Application
  -> Session / Manager -> Channel (established I/O)
```

Application owns leases and use cases. Session I/O uses MCP Streamable HTTP. SSH creation uses
the separate authenticated [desktop Host API](../reference/gui-host-api.md) and the same
Application; serial scanning/creation uses existing MCP tools.

SSH capability discovery separately advertises bounded advanced setup settings. Main sends them
only to a supporting Host; `internal/guiapi` validates and maps them to the existing Transport
configuration. Initial PTY dimensions do not confer resize ownership, and reuse leaves an existing
Session's settings intact. The setup deadline follows the selected bounded network budget;
authentication, trust validation, cancellation and no-replay rules are unchanged.

SSH first-trust confirmation uses the Transport's existing callback on the current handshake.
The authenticated desktop adapter owns at most two transient decision capabilities; Main validates
the bounded stream and exposes a separate window-local prompt identity through narrow IPC.
Renderer supplies only accept/reject. Disconnect/deadline withdraws pending callbacks, and Transport
rechecks the actual key under the trust-file lock before persistence. No key material or Host
capability enters Renderer. [The desktop API](../reference/gui-host-api.md#ssh-first-trust-confirmation)
owns wire limits and trust semantics.

A Transport establishes the Channel before attachment; it is not an additional hop for every byte.
Preload is an isolated context, not a third application process. Main may launch a detached
standalone Go Host. Closing the GUI ends its registered uses. The Host reclaims unused Sessions
and exits according to its idle policy. Renderer sandboxing and `contextIsolation` are enabled, and `nodeIntegration`
is disabled. The production UI is served through a restricted `channelterm://app/` scheme.

Serial profile selection and edits use Main-owned fixed desktop API requests to Application.
Core configuration owns resolved values, the default name and locked persistence shared with CLI.
Renderer holds only the editable form and returned snapshot; Main accepts no configuration path.
Profile reads/saves do not create Sessions. See [the desktop contract](../reference/gui-host-api.md#serial-profiles).

Device discovery uses fixed `devices` and `deviceDecision` IPC methods. Main validates a bounded
Registry snapshot (at most 1024 devices) and finite connection-policy results from existing MCP tools.
The open discovery view polls after each read completes, with a two-second delay, and keeps at most
128 current/recent observations. Main coalesces discovery reads and admits one decision read; Host
disconnect cancels them, while unmount clears the view timer and ignores late responses. Requests
retain the existing ten-second Host timeout. No enumeration opens a port or sends probe bytes.

Registry owns identity and scan health; Renderer only displays them. Failed/stale/legacy-unknown
health keeps prior observations visibly unknown and disables device selection. Main rechecks the
selected ID and endpoint against a new current snapshot before explicit serial setup, including
waiting for an older in-flight query before starting that check. It never silently follows a port
move. Manual entry/profile/history removes this transient selection; it is not persisted. Discovery
policy is advice, not authorization, and no `auto` decision triggers a connection. Session occupancy
is limited to the connected Host; external usage and OS access are unknown until explicit opening.
The check is not an atomic hardware identity guarantee; see [identity limits](../reference/identifiers.md#device_id).

## Existing Host contracts

| GUI operation | Existing MCP tool / behavior |
| --- | --- |
| Connect | SDK initialization; require server name `channelterm`; authenticated Session listing |
| Refresh | `terminal_list_sessions`; project display metadata and public lease summary only |
| Scan / create serial | `terminal_list_serial_ports` / `terminal_open_serial`, explicit settings and per-form wake opt-in (off by default) |
| Read / save serial profiles | Fixed authenticated `/gui/v1/serial-profiles` route; shared CLI configuration, no device open |
| Create SSH | Main POSTs bounded settings to the fixed authenticated `/gui/v1/ssh` route; no MCP schema changes |
| Attach / detach | `terminal_session_attach` / `terminal_session_detach` with the Session ID. The Host supplies the authenticated actor. |
| Initial output | `terminal_read` without cursor, Base64, at most 64 KiB |
| Further output | `terminal_read` with Main-owned cursor and a one-second Host wait |
| Ordinary input | `terminal_write`, UTF-8, actor `user`; no delimiter inserted |
| Force release | Main previews exact Host registrations, pins them to a single-use window ticket and submits each confirmed registration once through the [release route](../reference/gui-host-api.md#connection-release). |
| Close GUI | Cancel requests, end the window's registered presence and close its MCP client |

The authoritative schemas remain in [MCP tools](../reference/mcp-tools.md). The attachment tools
record events; they do not grant leases or reference-count Session ownership. GUI attachment IDs
are local stale-request guards, never Session IDs or write capabilities. GUI uses opaque Session
IDs returned by the Host; short references, labels, and endpoints are display metadata.

Only one output read per attachment is outstanding. The renderer waits for xterm's write callback before requesting
the next chunk, bounding queued output. Base64 preserves raw bytes, including UTF-8 split across
chunks. JavaScript rejects cursors outside its exact integer range rather than rounding them.
On `dropped`, xterm resets its parser/screen before displaying retained bytes and the UI keeps a
visible data-loss notice. Initial attachment shows only the recent 64 KiB snapshot.
Main marks that snapshot and gap recovery as replay. Renderer consumes historical cursor/status
and device-attribute queries at xterm's parser without sending their answers back to the device.
Live queries retain xterm's normal responses, including sequences split across read chunks.
Stored Host bytes and user keystrokes are not filtered or rewritten by this replay guard.

Each input payload and each input queue is limited to 64 KiB. Main serializes each attachment's requests;
the Host still arbitrates all clients. The Session list is refreshed every 1.5 seconds. A displayed
lease disables local input but is never treated as authorization. The Host validates each ordinary
write, including races after a refresh. Failed input and later queued input are discarded, never
replayed automatically. A timeout or disconnect can leave delivery uncertain.

The current ordinary-write busy error can have MCP code `tool_error`. On a tool error the adapter
queries structured Session/lease state rather than parsing human-readable diagnostics. A lease
that ends before that query can leave only a generic rejection message; the adapter never infers
success or retries. EOF, missing/closed Session, authentication failures, and transport failures
stop the affected work and are surfaced to the UI. Reconnection is explicit.

## Security and lifecycle

The U-Boot panel uses three fixed IPC methods for start, status and cancellation. Main validates
the bounded board settings, captures the attachment/control generation before native confirmation,
and retains at most one pending job and its last result per window. Host Client registers an
operation use and observes a separate bounded event cursor. Readiness must be newer than the
starting cursor and match the full Session, authenticated client instance and operation use;
missing events invalidate readiness. Renderer receives only sanitized job/evidence snapshots.

Execution reuses `terminal_enter_uboot`; the Host owns its lease, matching and exact-once interrupt.
The Host advertises the HTTP request-cancellation capability described in the
[MCP contract](../reference/mcp-tools.md#terminal_enter_uboot). Main binds the actual operation HTTP
request to its own abort signal and requested duration plus a five-second delivery margin;
ordinary requests retain their existing timeout. Disconnect, detach and window exit cancel owned
work without closing the shared Session, sending recovery keys or retrying a reboot. Form drafts
are not persisted, and raw diagnostic capture requires explicit selection.

Debug sending is a separate explicit Main capability over the existing Host write path. Main encodes
one bounded payload before native confirmation, captures the original attachment/control generation,
and sends those exact bytes once through the common serialized queue. Renderer holds only its local
draft; it cannot bypass Host authority by choosing HEX or changing the selected view. The Main-owned
snippet library accepts explicitly confirmed plaintext saves, never executes entries and serializes
atomic updates across windows. No new Core use case or MCP write schema is introduced.


The welcome page and Host menu open AI Integration. The bundled Go CLI and GUI read the same
reviewed product manifests. Main coordinates window-bound selections, native consent and local
credential delivery. Go resolves executables, checks product versions and registration state,
renders product templates, performs reviewed CLI mutations and verifies the resulting entry.
Only an explicit connection check invokes a product's active probe. Pi may start other servers
during its probe and requires confirmation.

Main uses the selected Host Client's management API for identity changes. Its fixed
`init --mcp-desktop` helper receives public identity metadata for local configuration operations.
The file adapter previews and publishes one identity-specific environment reference under a file
fingerprint and a recoverable lock. Native confirmation shows the exact path and redacted diff.
Recovery reconciles file state and has no Host registration authority.

Explicit continuous recording uses Main-owned read attachments and `monitor` use registration on
the existing client instance, so idle policy sees real background use after a terminal tab is closed.
It has its own cursor and cancellation, no input queue or remote-size capability, and reads existing
raw `terminal_read` data without presentation filtering. Main serializes one bounded read (64 KiB)
and asynchronous disk batch per recording; slow storage never blocks the Session's Channel reader.
At most four recordings run per window. Shutdown joins their accepted writes before normal window
exit; Renderer polls only bounded status snapshots. See the
[format, retention and recovery contract](../reference/gui-menus.md#continuous-recording).

Main owns the bounded saved local endpoint default and per-window endpoint selection. The Host menu
uses fixed information/save IPC methods; Renderer receives sanitized version/capability snapshots and
never a credential path. Changing one endpoint fences pending work and releases only that window's
attachments. Environment precedence, persistence and credential-domain constraints are defined in
[Electron client settings](../reference/configuration.md#electron-client-settings). Version information
comes from authenticated MCP metadata, Electron runtime/application metadata and matching packaged CLI
metadata; missing evidence stays unknown. This adds no Host listener, permission or Core use case.

Main reads the Host-created independent local management credential or an explicit process
environment credential. It never upgrades an explicit read-only/invalid credential or falls back
to the retired shared token. Main locates the management credential using the public
`http-host.json` identity, not a token hash. See the [credential migration](../getting-started/http-authentication-migration.md). No credential goes through
Preload, React, URL parameters, local storage, or renderer error messages. The prototype permits
only numeric loopback HTTP endpoints, refuses redirects, bounds request durations, and requires
the expected MCP server identity. It never opens devices directly; only the fixed local companion startup path may start a Host, and
explicit scanning/creation requests are forwarded to the authoritative Host.
The existing Host authentication, CORS, and Origin checks are unchanged.

Every IPC call checks the exact owning WebContents, its main frame and trusted page URL, argument
count, and relevant input limits. The bridge has no arbitrary tool invocation, lease mutation,
Session close, file access, or process-launch API. Navigation, popups, webviews, downloads, and
permission requests are denied. Production CSP denies renderer network connections. See
[Electron's security guidance](https://www.electronjs.org/docs/latest/tutorial/security).

Detach, reload, renderer failure, disconnect, and window close cancel client work. Closing the GUI
never calls `terminal_close`, releases somebody else's lease, or shuts down the Host. If the Host
advertises attachment-owned lifetime, the UI warns that its original owner may stop it. An absent
lifetime header follows the current Host contract for a separately started persistent Host; it is
not a promise that a remote process will remain running.

## Multiple frontends and release boundaries

Electron is the implemented GUI. Qt is only a possible future independent frontend; there is no Qt
project or shared GUI framework. CLI, Electron, and a future Qt GUI must reuse the authoritative
Host use cases, not copy Core or construct another lease coordinator for shared Sessions. Frontends
must not depend on one another or require a Core rewrite.

The CLI build uses Go only. The GUI build uses Node/npm and emits Main, Preload, renderer assets,
and license notices independently. Go is needed by GUI integration tests, not by its production
build. A separate local packaging command combines those assets with Electron and platform-matched
CGO-free Go companions; it does not add a Go dependency to the JS asset build or Node to CLI builds.
See [local desktop packages](../development/electron-gui.md#local-desktop-packages) for formats,
version/provenance, installation lifetime and native acceptance boundaries. CLI release workflows
are unchanged; there is no desktop auto-update system or publishing job.

Main permits startup only for `http://127.0.0.1:37099/mcp`. A TCP refusal permits one launch;
an occupied listener is authenticated through the existing Host Client. Authentication, protocol
or probe errors never trigger another process or port. Concurrent GUI instances rely on the
exclusive Host listener bind; a losing process exits and both clients may authenticate the winner.
Windows in one GUI process share the spawn result. If the companion exits before a listener
is available, Main reports its exit code or signal. The Host lifecycle journal records listen failures.
Main waits for readiness with bounded, cancellable probes. It neither retries device writes nor
opens a device during startup. Manual disconnect does not trigger automatic reconnection.

The executable is `dist/host/channelterm[.exe]` for source builds and
`resources/host/channelterm[.exe]` for packaged distribution. Main never searches PATH,
runs a shell/compiler, accepts an executable from Renderer, or forwards child output. The existing
Host creates/loads its own credential; Main reads it after readiness. Startup errors are sanitized.
Source-checkout launch scripts verify companion build provenance and rebuild outdated binaries only
after the default listener refuses a connection. They leave occupied listeners untouched and block
later automatic launch of an unverified companion. Main does not perform compilation or upgrades.
Credential errors distinguish legacy-only configuration, missing identity/local credential,
invalid files and read failures using typed, localized diagnostics; the presence of an old file
does not authenticate or identify the listener. No error triggers credential regeneration, shared-token
fallback or process termination. See the [recovery workflow](../development/electron-gui.md#old-host-or-missing-credentials-after-an-upgrade).
The standalone Host protects registered uses and active operations through GUI exit; stopping the Host
explicitly closes its Sessions. Packaging must include the matching native companion and notices.

Targets remain Windows, Linux, and macOS on amd64/arm64 (Electron/Node calls amd64 `x64`). Dependencies
are JavaScript except the platform-provided Electron/build-tool binaries; Go's CGO-free release
boundary is unchanged. Electron runtime packaging, native launch, signing/notarization, and installer
validation are separate per-platform work. Windows desktop tests do not prove Linux/macOS behavior
or arm64 compatibility. See [GUI development](../development/electron-gui.md) for reproducible checks.

## Current gaps

Interactive SSH creation uses the desktop Host API. For a saved SSH target, Main can request
`channel_connect` with the current Agent's login delegation. PTY resizing and client-local file
transfer orchestration use their desktop-specific paths. The serial file UI invokes the existing CLI and observes Host
events; it adds no upload API. Authorized SSH views forward local fitting through the desktop size-control route. The debug sidebar
is observational; the global status bar can request managed recovery. Serial transfer
cancellation uses existing Host control tools.
There is no built-in Agent, automatic persistence of terminal output, nested terminal splitting,
or complete terminal-state migration. None of these gaps is filled by bypassing Application or changing MCP schemas.

## SSH remote size control

On a capable Host, a newly created SSH Session grants its creator a private size-control
capability. Main binds it to the first attached view, never to Renderer or the shared `client_id`.
Reused Sessions and ordinary attachments fit locally. The terminal toolbar explicitly takes or
releases control; taking replaces another view's capability and does not grant device input rights.
Serial remains local-only. Old Hosts omit the toolbar without breaking terminal attachment.

Renderer coalesces geometry at 80 ms with one in-flight request and one latest pending size.
Hidden views submit no geometry; visibility restores current fitting. Main validates dimensions,
attachment ownership and fixed actions, allowing one size request per attachment in flight.
Uncertain requests are not replayed. A visible view polls its ownership hint every two seconds
with at most one poll in flight; Host validation remains authoritative on every resize.
Detach/disconnect releases only that view's capability, best-effort when the Host is unavailable.
A lost release leaves no automatic successor; explicit takeover recovers control. Moving a tab to
a new window attaches as an observer and requires an explicit size-control action in that window.
Shared Session, input, writer leases, raw output and MCP tool schemas are unchanged. See the
[desktop resize contract](../reference/gui-host-api.md#remote-pty-size-control).

## Debug overview sidebar

The activity rail and View menu expose the same read-only Debug sidebar. It shares the existing
sidebar area with Sessions; switching views never attaches/detaches or changes target state.
Registration capabilities are not exposed in Renderer. Main calls only `debug_overview`, checks
bounded typed public fields and allows one observation query in flight per window. The visible
sidebar polls every two seconds; hiding it pauses polling. Cached snapshots older than ten seconds
or failed queries are shown as stale/unknown, not an empty successful inventory. A Host disconnect
clears live validity; old Hosts report unavailable without breaking terminal access.

Selection, filtering, full-ID association, port-role details and locating an existing Session are
local presentation. Debug badges also conservatively indicate existing debug leases without
claiming a running/stopped inferior. External reports retain source labels and Host freshness;
manual registrations remain unknown. The sidebar has no launch, breakpoint, stepping or stop
commands. The global status bar can request Host-managed takeover and recovery.
All labels use the nine maintained Lingui catalogs. See the
[observation contract](../reference/mcp-tools.md#unified-debug-observation).

## Local connection presets

Renderer projects successful explicit connection requests through a strict allowlist into bounded
local storage. Recent connections and explicitly saved serial/SSH favorites are presentation/form data, not Session or
Transport ownership. They exclude credentials, credential paths and wake intent; loading a record
only fills the connection dialog. Main and Host retain all existing validation and creation authority.
Successful records receive local UUIDs; legacy records gain one on explicit use or opening their
rule editor. Complete safe-preset equality preserves identity on reuse; another preset gets another
identity even at the same physical endpoint. Folder membership and optional highlight rules
belong to each local record. The renderer builds the protocol preview from these stored presets.
Duplicate/malformed IDs discard their presentation binding and rules while retaining valid connection
parameters. An explicit connection request that changes a current view's profile uses the existing
guarded attachment replacement; it does not close or recreate the shared Session. Failed persistence
does not retry connection setup. Views without a valid saved reference retain default styling.
Malformed or oversized persisted data is discarded. See the [workflow and storage contract](../reference/gui-menus.md#recent-and-saved-connections).

## Preferences and workspace recovery

Renderer owns validated local language/layout/terminal defaults and bounded workspace snapshots.
Main assigns each live window a distinct slot from 0 to 15 through the existing trusted window-info
bridge; slots confer no Host authority. Snapshots hold up to 32 ordered tab targets and local view
settings, scoped to the configured Host endpoint. An optional split stores its two tab indices and
orientation, with the selected tab required to be one of the pair. Invalid split data is discarded
without losing otherwise valid tab targets; older snapshots restore as a single view.
A window takes the lowest free slot, so manually
opening another window can restore that slot's saved views. Windows are not automatically reopened.
An incoming tab handoff takes precedence over a saved workspace. Concurrent application processes
sharing one GUI profile can overwrite the same slots; this is not synchronized workspace storage.

After Host connection and a successful Session listing, Renderer matches each full Session ID,
transport and endpoint against current open Sessions before attaching sequentially through the
existing Main adapter. Missing/closed/changed targets remain closable placeholders with a notice.
Host still revalidates attach, and generation checks prevent late results after disconnect from
reviving views. Restoration never calls connection setup, takes resize ownership or writes input.
It rebuilds xterm only from the existing bounded Host snapshot and existing historical-query guard.
No local output, complete screen/parser state, cursors, attachment IDs, leases, credentials, input
queues or unsent drafts are persisted. Closing the GUI retains shared Sessions as before.

Language/layout changes save locally; terminal defaults affect new views, while saved tabs retain
their individual settings. Existing font/shortcut keys remain compatible. Storage errors leave
current views usable and surface a notice; malformed or oversized snapshots are ignored. See
[the workflow and storage contract](../reference/gui-menus.md#preferences-and-workspace-recovery).

## Default Session control snapshots

Main orders overlapping Session list reads within a connection. A late read returns the newest
published list if available. Control changes invalidate outstanding older reads and disconnect
invalidates reads from that connection. Explicit refreshes after a control action can proceed
while a background poll is pending.

Main projects public control snapshots from Session lists, captures the generation before queuing
input, and sends instance/control metadata to Host. Renderer invalidates queued input and pending
paste on generation changes and disables input when Host reports it unavailable. No control proof
is an authorization capability. SSH resize submission uses the same Host write gate. These guards
never retry rejected bytes or grant an observer control. See [the protocol](../reference/mcp-tools.md#session-control).

Main exposes fixed, validated `control` and `interruptSSHTransfer` IPC methods. Control requests
carry the captured full Session/version/operation tuple; only the fixed protection, takeover, allow and result
actions are accepted. Main rejects unknown fields and validates response identity before selecting
public fields. It invalidates queued input before submitting takeover. Renderer owns confirmation,
a bounded pending/result view and explicit result queries, including after disconnect; it never
retargets a pending request to the selected tab or persists it. Current Host state alone determines
writability. The independent SSH action uses a managed task ID and Application's human-management
check; it neither obtains a PTY scope nor receives private task paths. See the
[status bar control workflow](../reference/gui-menus.md#human-interruption-and-control).

The Host owns Session reclamation and idle exit. Main waits for in-flight disconnects when the last
window closes and reads the effective policy when Host settings open. The background MCP checkbox
sends a boolean through validated IPC to the authenticated desktop management route. It changes
listener lifetime independently of Session use. See [Host idle policy](../reference/configuration.md#host-idle-policy).


### Local line metadata

Each terminal view maintains up to 6,000 logical-line anchors through xterm's public markers,
including when its time/sequence columns are hidden. Markers follow normal-buffer reflow and trimming;
wrapped rows share an anchor. No terminal text is duplicated in the metadata model. A viewport draw
is coalesced into one animation frame and contains at most 1,024 rows. At most four transient write
anchors are retained; stale callbacks cannot revive cleared or disposed metadata. Reset, output loss,
local clear and disposal explicitly release anchors because xterm reset alone does not dispose them.

Times are local first-observation **batch** times, never device event times. A pending presentation
tail uses its earliest receipt and the highlighter's bounded flush deadline. Mixed historical/live tails
conservatively remain unknown. Initial replay and gap recovery have no historical timestamp evidence.
Hidden tabs continue bounded reads; delayed delivery is still observation time, not reconstructed
arrival time. This adds no disk recording, Host monitor registration or post-exit collection.

Independent per-view column choices are an optional workspace-v1 field, distinct from global display
defaults. Invalid choices are ignored without discarding valid tabs. Only choices persist: restart
rebuilds fresh metadata from the Host's finite retained output. Newly created/split/moved views start
with both columns visible unless restored preferences specify otherwise. HEX and alternate screens suspend columns with an explanatory tooltip and
retain choices. Metadata never enters xterm text, clipboard selection, search, Session storage, CLI
or MCP output. Each collapsed command block uses public markers on two successive prompts.
The fold margin and metadata gutter share a viewport projection that skips collapsed
output while retaining wrapped command headers. The contiguous live tail uses the original
xterm surface at its fitted size. A bounded projection displays preceding historical rows.
Terminal parsing, the Session cursor and recording retain their original input.

Main indexes tab display rows by their owning window for navigation. Renderer keeps per-tab
names in its workspace, and Main validates names during handoff. The trusted peer directory
uses individually configured loopback forwards and credentials. Listings do not start
companions. Attachment enters a window bound to the selected peer. See the
[configuration contract](../reference/configuration.md#trusted-host-directory).
