# Runtime Data Flow

Managed transfer follows `MCP file_transfer -> Application task -> existing serial transfer or
authorized SSH file client`. Application owns rooted Host selection, private staging, mode
selection, verification and cancellation. Serial uses the existing leased Session; SFTP/SCP selects a profile-backed connection or a file client bound to one authenticated SSH Session. Its SCP exec and SFTP subsystem channels are separate from the PTY. The human CLI can ask the standalone HTTP
Host's management adapter to import temporary transfer grants. Application validates the Host file and
replaces the grant under the same lock it uses to admit tasks. Composition cancels and joins
tasks before closing the Manager. See [Application](../modules/application.md#managed-file-transfer-tasks) and
[the public contract](../reference/mcp-tools.md#file_transfer).

## Electron attachment

The [Electron process and IPC diagram](electron-gui.md#processes-and-communication) separates
runtime communication from source dependencies. React/xterm calls the isolated Preload bridge;
validated IPC reaches Main's Host Client, which calls existing authenticated MCP tools on the
independent Go Host. Each window has its own Host Client; each terminal attachment has an independent
Main-owned output cursor and input queue. Ordinary GUI writes reach the same
Application lease checks and Session write serialization as other shared clients. A closed GUI
cancels its client requests without closing the Host or Session. Main can also submit explicit creation intent to the Host: serial through existing MCP tools,
and SSH through the authenticated [desktop Host API](../reference/gui-host-api.md).
Application opens the SSH PTY within the Manager's endpoint reservation, transfers the
established Channel to a Session, and binds the authenticated connection to the same registration
before publishing the Session. File tasks acquire their own references from the Host registry.
PTY exit releases the terminal reference. Explicit disconnect closes the physical connection.
On initial default-local connection,
Main first reuses an existing listener or starts its fixed-path standalone companion after a TCP
refusal. Authentication still precedes Session access; GUI exit leaves the Host running. See
[GUI process ownership](electron-gui.md#multiple-frontends-and-release-boundaries).
Moving a tab attaches the same Session in a provisional destination window. Its first read/render
acknowledgement commits the handoff before the source attachment is detached; failure retains the
source without reopening a device or replaying input. See [window and handoff ownership](electron-gui.md#windows-and-tab-handoff).

## Serial output

An explicitly enabled Electron recording follows `Session raw output -> authenticated cursor read
in Main -> bounded data/index segments on the selected local filesystem`. Its independent monitor
use retains the Session under idle policy; no raw bytes enter Renderer, and disk backpressure can
only lag this reader, not the Channel reader. See [continuous recording](../reference/gui-menus.md#continuous-recording)
for gaps, rotation and stop/abnormal-exit semantics.

The single reader stores raw bytes independently of client presentation:

```text
OS serial driver -> Serial Channel.Read -> Session reader goroutine
  -> 16 MiB receive Ring Buffer
```

Clients then read through Application with independent cursors:

```mermaid
flowchart TB
    buffer["Receive Ring Buffer"] --> application["Application.ReadSession"]
    application --> cli["CLI cursor"]
    application --> mcp["MCP cursor"]
    cli --> presentation["Optional prompt timestamps<br/>and ANSI highlighting"]
    presentation --> display["Local device viewport and status row, when enabled"]
    display --> stdout["stdout"]
    mcp --> result["utf8 / hex / base64 result"]
```

One Session goroutine is the only continuous reader of a Channel. Consumers copy bounded chunks by
independent absolute cursor. Slow consumers cannot block the Channel reader; they receive
`dropped: true` if overwritten output passes their cursor.

## Terminal input

The foreground SSH owner inserts one bounded, ordered CLI write worker between its local input
controller and the existing MCP/Application write path. Local quit cancels the owner and closes
its Manager to release a blocked Channel write, then joins the worker before restoring terminal
state. File shortcuts wait for earlier queued input. Ordinary attachments remain synchronous;
Session still owns write serialization and no Core contract depends on this presentation choice.

```mermaid
flowchart TB
    cli["CLI raw input"] --> controller["Per-attachment input dispatcher"]
    controller --> matrix["Local menu and Matrix line editor"]
    matrix --> settings["Revision-checked settings or authenticated Host use case"]
    mcp["MCP JSON input"] --> decode["Size preflight, then decode"]
    controller --> application["Application.WriteSession"]
    decode --> application
    application --> admission["Capture the Agent write grant for this registration"]
    admission --> gate["Session gate rechecks grant, control and lease"]
    gate --> writer["Session serialized Write loop"]
    writer --> activity["Activity Buffer"]
    writer --> channel["Channel.Write"]
    channel --> device["Serial device"]
```

`Ctrl+C` is ordinary remote data in the normal CLI raw-input path. While the Host reports an active
`file-transfer` lease, it instead opens a default-No local cancellation confirmation in any bundled
attachment. The transfer owner blocks at its next safe boundary while the Host keeps the lease; a
negative answer resumes it, while a positive answer stops it before the next block and waits for
lease release. The Host also withdraws an unanswered cross-client confirmation at its own deadline,
independently of client cleanup or lease renewal; the checkpoint revalidates its original transfer
before continuing. A locally confirmed cancellation also cancels an outstanding protocol-marker read;
raw-block cleanup uses an independent context so it can restore the remote TTY before release.
File-transfer lease expiry instead marks the original Session unavailable for writes and new
operations before asynchronous closure. Unconfirmed recovery requests the same local closure;
neither path treats loss of writer ownership as proof of remote recovery. The
[Application lifecycle](../modules/application.md) owns these decisions above Session serialization.
`Ctrl+]` commands remain local. Prompt timestamps are per-CLI presentation state and are inserted
only before recognized shell prompts after Session reads, so they never enter the Ring Buffer or MCP
cursor path. Session serializes each complete write, including short-write retries, so concurrent
payload bytes do not interleave. This does not coordinate writer intent: Session provides no writer
ownership, exclusive lease, transaction, priority, arbitration, or shell-state coordination.
Activity records actor and confirmed bytes but actor metadata is not sent to the device.

After file/debug filtering and replay, the attachment decodes visible output and applies its
optional prompt timestamp and semantic colors. A single deadline releases both stages under the
display lock. The highlighter retains a bounded lookbehind for regexp captures and tracks remote
VT state across reads. Forced flushes send preceding device text to its current destination
before local output. See the [CLI reference](../reference/cli.md#serial) for release limits.

With the [local status bar](../reference/cli.md#local-status-bar) enabled, the CLI renders formatted
output into a per-attachment virtual terminal sized to the rows above the footer. Status updates
address only the footer and restore the device cursor. On menu entry, the coordinator suspends
device and footer painting and hands normal terminal output to the Matrix renderer under the
same display lock. The device emulator retains its parser and cursor until output resumes.

The local Matrix renderer owns only complete, visible menu lines. Attachment output shares the presentation lock and invalidates the menu position when another writer moves the cursor. Explicit line breaks preserve grapheme clusters and leave the right margin free. Receipts, untracked cursor movement and geometry changes start a new region. Redirected streams bypass the renderer.

Each CLI view buffers its own paused display after file/debug filtering and before character
decoding. Its output and event cursors continue to advance while the operator uses a local
menu. Other readers retain independent cursors. The [CLI reference](../reference/cli.md)
describes replay limits and recovery after a gap. On detach or disconnect, the
CLI cancels the active console read and joins its input dispatcher before
restoring the terminal. The next local management prompt then owns stdin.

## Session events

```text
Manager / CLI attachment / Application lease / CLI file transfer
                              |
                              v
                    Session Event Buffer
                              |
                 +------------+------------+
                 v                         v
        CLI events JSON Lines       MCP terminal_session_events
```

Events are structured state, not terminal bytes. Each observer advances its own event cursor; a slow
observer can lose only old retained events (`dropped: true`) and never blocks the serial reader,
Session writer, or another observer. File-transfer reporting traverses the existing MCP attachment
only to publish status on the host-owned Session; payload I/O remains on the existing raw read/write
path.

## Serial open and reuse

Resolve settings before asking the Manager to open or reuse a Session:

```text
CLI flags / MCP input -> Application.OpenSerial
  -> load/create TOML and resolve profile -> apply explicit overrides
  -> save resolved profile if requested -> Manager.Open
```

```mermaid
flowchart TB
    manager["Manager.Open<br/>(transport, endpoint)"] --> exists{"Active Session?"}
    exists -->|"Yes"| reused["Return existing Session<br/>reused=true"]
    exists -->|"No"| transport["Create Serial Transport<br/>and open Channel"]
    transport --> reader["Hand established stream to Session and start reader"]
    reader --> wake["Send wake byte if enabled"]
    wake --> register["Manager registration"]
```

Concurrent opens for the same normalized serial endpoint wait on one in-progress open. The
opening service checks cancellation after port acquisition and before the optional wake byte.
Manager checks again before publication and closes a rejected candidate. Failed and closed
Sessions do not permanently reserve the endpoint.

## SSH open and sharing

The CLI validates settings and reserves its sharing listener before opening SSH:

```text
channelterm ssh USER@HOST
  -> resolve key/trust paths and validate config via Transport
  -> reserve loopback listener -> Application.OpenSSH -> Manager.Open
```

```mermaid
flowchart TB
    manager["Manager.Open<br/>(ssh, user@host:port)"] -->|"New connection"| transport["SSH Transport setup"]
    transport --> login["Host-owned authenticated SSH connection"]
    login --> channel["PTY reference and shell byte stream"]
    login --> files["Independent references for admitted SFTP / SCP tasks"]
    channel --> session["Shared Session"]
    manager -->|"Reuse active Session"| session
    session --> foreground["Foreground CLI attachment"]
    session --> others["Other attachments<br/>via authenticated HTTP"]
```

Only a new connection runs the Transport setup sequence:

```text
Private key / trust loading -> TCP -> server trust check -> peer ownership -> client login -> PTY -> shell
  -> private SSH Channel (channel.Stream, optional channel.Resizer)
```

During reuse, Application checks any requested host-key pin against the selected connection.
Session retains the existing reader, buffers, cursors, and serialized writes.

Key parsing, host-key verification, and all SSH-library objects stay inside SSH Transport;
Application and CLI exchange ordinary settings, paths, and context-aware interaction callbacks.
Transport verifies host identity and persists explicitly approved unknown keys; CLI handles fingerprint
confirmation and hidden password entry through cancellable local-console adapters. The HTTP
adapter supplies ephemeral password/passphrase callbacks. Clients that opt into interactive
trust receive a challenge tied to the pending handshake. Channel and Session remain library-neutral.

Standalone HTTP, attachment-started HTTP, stdio, and foreground SSH share one Host constructor.
It creates the Session Manager, Application, and tool registry for the process and supplies
the [task interruption store](../reference/configuration.md#device-task-interruption-records). The standalone
and attachment-started hosts and stdio supply device discovery and file service settings. An administrator explicitly publishes temporary file grants.
Foreground SSH supplies the configuration path and manual access policy. On shutdown the Host
cancels foreground device work and managed transfers, detaches managed debuggers, and closes
external RSP bridges. After a 30-second recovery interval it closes remaining Sessions to
unblock device I/O. Shutdown joins the actual cleanup even when that interval expires.
Once registrations close, outstanding client file leases release their record locks
and retain their unknown outcomes for operator inspection. Concurrent shutdown callers wait for the same result.

The foreground SSH command owns this Host. Exiting that command closes its Sessions;
closing a secondary attachment only detaches that client. The default sharing listener is
`127.0.0.1:37099`; an occupied listener fails before connecting to SSH. `--listen` can select a
separate loopback Host. With `--shared` the CLI acts as a management client of the existing
Host's SSH HTTP route. The Host opens and owns the shell; the CLI attaches by ID through
MCP and detaches on exit. For a saved SSH Channel, an authorized Agent may instead request
`channel_connect` on the executing Host. It verifies the pinned login before activating any
separate business grant on that registration.

Dedicated file operations follow a separate path:

```text
CLI sftp/scp -> app.RunSSHFiles -> SSH Transport.OpenFiles
  -> authenticated dedicated connection -> SFTP subsystem or legacy SCP exec
  -> application-owned local files / remote file operations -> connection close
```

These operations do not create a terminal Session, require a PTY, open a local MCP listener, acquire
a Session write lease, or insert file bytes into terminal history. Authentication callbacks and host
trust are shared with the terminal connection implementation. The operation context remains active
throughout file I/O; cancelling it closes only that file connection. Electron Main invokes this
same CLI path for an explicitly selected SSH endpoint, passing credentials over private stdin and
receiving bounded JSON progress. It owns the dedicated child, not the shared Session; see the
[GUI file adapter](electron-gui.md#file-operations).

With optional SHA-256 verification, Application compares the source digest with a reread of the
closed destination before counting a file or committing an SFTP safe replacement. SFTP readback
uses its existing subsystem. SCP uses fixed checksum exec channels on the same dedicated SSH
connection after each file's protocol acknowledgement; its hash utility is checked before copying.
The operation context also covers verification. See [Application Module](../modules/application.md#dedicated-ssh-file-operations)
for digest callbacks, completion counts, and mutation limits.

The size-control path is separate from shared terminal bytes:

```text
owner's local terminal (Linux/macOS SIGWINCH; Windows 250 ms size polling)
    -> CLI terminalinput watcher (latest valid changed dimensions)
    -> Application.ResizeSession(context, id, private owner, cols, rows)
    -> Session.Resize(cols, rows)
    -> optional channel.Resizer on the private SSH Channel
    -> existing backend shell.WindowChange(rows, cols)
    -> remote PTY / foreground application's window-change notification
```

The foreground SSH creator receives the initial private size capability. Electron creators also
receive it through the fixed desktop SSH route; Main retains it for the first attached view.
Electron xterm fitting sends coalesced geometry through typed IPC and `/gui/v1/resize` to the same
Application authority. Ordinary attachments and reused connections receive no capability. An
explicit management action can switch control to a chosen Electron view; stale owners are rejected.
The CLI stops only its watcher after takeover, leaving its foreground Host and input path intact.
A startup recheck catches changes during connection setup. Cleanup cancels notifications, closes
SSH I/O to release any blocked request, then joins the watcher and unregisters its signal/timer.
The Channel and Session base interfaces, shared byte path, and MCP tools are unchanged.

## Device discovery

```mermaid
flowchart TB
    scan["Periodic Serial.ListPorts"] --> registry["Device Registry scan comparison"]
    registry --> snapshot["Current Device snapshot"]
    registry --> events["Bounded appeared/disappeared events"]
    registry --> identity["Conservative state.json identity matching"]
    identity --> decision["Application.ConnectionDecision"]
    decision --> outcome["ask / connect / deny / none"]
```

The first successful scan is a baseline and emits no appearance events. A transient later scan
failure preserves the last known presence state. Discovery and policy evaluation never open a
Transport; a client remains responsible for an approved explicit open.

## Shared HTTP attachment

```text
Physical serial endpoint
          |
          v
   Serial Transport
          |
          v
    Serial Channel
          |
          v
 host-owned Session
          |
          +--> CLI Attachment through MCP
          `--> MCP Client
```

The host Manager shares one active Session for an exact `transport + endpoint` pair within that host
process. Each Client or Attachment maintains independent output and activity cursors. Closing one
MCP connection releases only that Client; `terminal_close` or Session Host shutdown closes the
shared Channel and its underlying serial resource.

## CLI file transfer

For opt-in resumable serial transfers, the client creates a private checkpoint and snapshot while
holding the existing Host Lease; even local snapshot preparation observes Host cancellation.
An explicit `file resume` reloads that intent, checks the selected Host/physical endpoint, acquires
the existing Host Lease, validates source and confirmed prefix, and then enters the same bounded
streaming path. The saved ID is not a Session ID or an authorization capability. Host restarts may
replace Session IDs; only the user reconnects and selects the replacement. GUI Main invokes this
same fixed CLI interface and renders Host events. It does not own a competing transfer protocol.
Checkpoint publication state prevents uncertain final operations from being automatically repeated.

Electron reuses this same path: a typed file intent crosses Preload to Main, which launches
the fixed CLI file client with native-selected local paths. Directory snapshots use an
Application child-shell query under the same lease; Host Session events drive GUI progress
and local output suppression. See [Electron file operations](electron-gui.md#file-operations)
for process boundaries, bounded observation, and lifecycle guards.

```text
local file <--> bounded CLI chunks
                     |
                     v
        file-transfer Application lease
                     |
                     v
          existing Session read/write
                     |
                     v
                  Channel
                     |
                     v
                serial driver
                     |
                     v
        Linux shell: stty + dd
                     |
                     v
             wc -c + sha256sum
```

Serial Transport establishes the Channel before this runtime I/O path begins. The file-transfer
use case is layered above Session and does not access Serial Transport directly. A
CLI attachment uses the Host's lease and lease-authorized write tools as byte-oriented clients of
the host-owned Session. Existing `terminal_write` input is unchanged.

At each safe block boundary, the lease owner calls the Host checkpoint. A separate attachment can
move that checkpoint through `running -> confirming -> resumed/cancelled`, allowing cross-process
cancellation without sending confirmation bytes to the board. An unanswered confirmation returns
to `running` at the Host deadline; an accepted cancellation cannot take that transition. See
[Application Module](../modules/application.md) for timing and identity checks. Payloads are bounded
raw chunks, and other readers retain independent cursors. While the lease is active, other writers receive an
immediate busy error instead of waiting or interleaving bytes.

A missing, expired, or replaced owner cannot use the leased-write path. Application closes the
host-owned Session if lease expiry finds a Channel write still in flight or if bounded protocol
recovery times out. `Channel.Close` releases the blocked write before a later open creates a
replacement Session. See [Application Module](../modules/application.md) for the lifecycle details
and [File Transfer](../getting-started/file-transfer.md) for the user workflow.

## User-space GDB

Management and write authorization:

```mermaid
flowchart TB
    mcp["MCP debug_*"] --> operation["Application debug operation"]
    operation --> gdb["GDB/MI subprocess"]
    operation --> lease["Managed debug lease"]
    lease -.->|"Authorizes writes"| relay["Binary RSP relay"]
```

The RSP byte path uses the existing Session and Channel:

```text
GDB/MI subprocess -> private Unix socket -> binary RSP relay
  -> Session cursor / leased Write -> existing Channel and sole reader
  -> Bash PTY -> gdbserver stdio -> inferior
```

The relay preserves binary bytes and ACKs; an overwritten cursor is fatal. Inferior standard I/O
is isolated from the PTY. MI records form a separate bounded debug-event cursor stream. The existing
Session event stream carries `DEBUG_STATE` and lease boundaries for CLI presentation. Raw Session
history remains unchanged. See [Application](../modules/application.md#user-space-debug-operations)
for timeout, final-ACK, recovery, and subprocess ownership details.


## External GDB bridge

Management and write authorization:

```mermaid
flowchart TB
    mcp["MCP debug_bridge_*"] --> operation["Application bridge operation"]
    operation --> lease["Exclusive debug lease"]
    operation --> endpoint["Pinned TLS/TCP endpoint"]
    endpoint --> relay["Existing binary RSP relay"]
    lease -.->|"Authorizes writes"| relay
```

External debugger traffic follows this separate byte path:

```text
External GDB -> rsp-client -> pinned TLS/TCP endpoint -> binary RSP relay
  -> Session cursor / leased Write -> existing serial Channel -> target
```

Authentication precedes all Session I/O. Only one authorized data connection is admitted; the acceptor
retains its bind and logical address reservation until bridge finalization. A current helper also
authenticates one control TLS socket on that same listener. Its random challenge/response loop is
separate from the unchanged RSP stream and supplies liveness evidence to Application's lease monitor.
The control connection reuses the bridge listener; it does not open another listening port.
For an HTTP Agent, Application binds the relay to the credential generation at
creation. The executing Host can close both the relay and its original serial
registration when it enforces retirement, even after the management call returns.
Later data clients cannot reconnect or take over. The external operator prepares gdbserver and
controls GDB independently. No terminal history is replayed at startup, and no MI subprocess
participates in this path. TCP disconnect
retains the lease; a separately confirmed shell/TTY probe may restore terminal use. Otherwise
explicit close, expiry, or uncertain recovery closes the Session. See
[Application](../modules/application.md#external-serial-rsp-bridge) for concurrency and cleanup.

An independent observation path is `external Codex driver -> MCP debug_bridge_report -> Application
validation -> Session event ring -> CLI attach/events and MCP event cursors`. It carries selected
commands/results/states labelled as Codex reports, not complete audit evidence. It never joins the
serial byte path, starts GDB, parses RSP, or changes the relay lifecycle on reporting failure.

## Agent activity queries

The HTTP Host binds the authenticated Agent identity before MCP dispatch. Dispatch creates one
observation for the public tool call, and Application supplies the terminal target when a use case
resolves it. Dispatch moves the observation to bounded history when the call returns. Managed
file transfers continue to own their progress after the initiating call ends.

The CLI and Electron Main use the same [management GET route](../reference/gui-host-api.md#agent-activity).
The route reads the call tracker and projects public transfer progress from the existing
coordinator. Electron Preload exposes this snapshot to the visible monitor through fixed IPC.
Neither frontend needs a terminal attachment to observe Host-wide calls.

## HTTP client attribution

CLI composition gives all HTTP routes one Application credential authority per running Host.
It authenticates against the bounded registration store owned by Core config and tracks Agent
uses by credential generation. The persistent Host identity selects the store. A separate
runtime instance ID identifies the executing Host in retirement acknowledgments. Authentication
binds provenance and current request grants to the context before MCP/desktop adaptation.
Adapters classify tool and route effects. Application checks authority at the use case,
including account-wide grants for registration management, file policy reload and desktop listener
settings. The Agent MCP and human operator routes check different credential audiences before
entering the same protocol adapter. Retired shared and human management credentials are rejected before dispatch.
Application records that source through writes, leases and operation
events; Session retains it without interpreting credentials. Transports still
receive raw bytes only. The CLI and Electron submit identity operations to the same Application use case. The management-only Agent route shares the existing listener; official Agent CLIs run on the operator’s machine. See
[credential boundaries](../reference/configuration.md#independent-http-client-credentials).

Optional MCP instance metadata flows through adapter validation into Application's volatile
instance registry. Application captures instance/operation provenance before Session work and
retains it through asynchronous execution; it never infers online clients from stateless HTTP
connections. CLI invocation and Electron window adapters own their own renewal/end calls.
Explicit Session-use records and snapshots of existing leases are observations, not a new writer
authority. Application separately evaluates full records under its configured idle policy; a public
truncated snapshot never determines resource lifetime. See [instance ownership](../modules/application.md#volatile-client-instances).

Source presentation follows `Session activity/events or Application transfer summary -> Main public
field projection -> fixed IPC -> activity/transfer panel`. CLI transfer progress consumes the same
public lease initiator. Client-retained checkpoint origins travel as explicitly unverified reports,
separately from the Host-assigned current identity. Independent desktop SSH tasks remain local
window observations; no generic remote command or cancellation capability crosses this path.

## Read-only GDB overview

```text
Host serial bridge / managed GDB state + explicitly registered external MI reports
    -> Application.DebugOverview (bounded public snapshots, no renewal or target I/O)
    -> debug_overview MCP adapter
        -> CLI debug list --all table/JSON
        -> Electron Main validation -> fixed IPC -> Debug sidebar
```

External TCP/SSH executors register and report through separate capability- and client-bound
observation tools. Parsed MI state remains client-reported; receipt time, stale state and port
roles are explicit. No terminal text, process scan or port scan is a source. Session association
uses full IDs and is optional for independent networking; it never creates a fake terminal.

## Controlled protocol writes

Registered credential -> live instance -> captured control version/operation -> Application's shared
lease/write gate -> Session -> Channel. The control store belongs to the existing Application lease
coordinator, not a frontend or Session. Takeover advances the generation before cancelling a captured
worker; only private, lease-bound recovery can then write. Completion is observed through existing
events and bounded result lookup. See [Application control](../modules/application.md#default-session-control-and-recovery).

Idle cleanup flows from composition scheduling to Application admission/usage checks, atomic Manager removal, then ordinary Session/Channel/Transport Close outside locks. Fully idle exit is an Application admission decision followed by composition-owned HTTP shutdown; Core never terminates a process. See [Host idle reclamation](../modules/application.md#host-idle-reclamation).

The desktop background MCP setting flows from the Host settings dialog through Main and the
authenticated desktop API to Application. The setting adjusts idle exit for that Host process.
Closing a tab releases its monitor. Other monitors and admitted operations retain their Session.

For an explicitly delegated saved SSH login, the requesting client sends only the immutable Channel ID. Application checks the current issuance and the designated Host's grant. Only the owner of the coordinated opening dials the independently pinned target. Manager publishes the resulting Session already bound to the resource. After verifying the new or reused SSH connection, Application activates the requesting issuance’s protected business policy on that exact registration. Restart, catalog discovery and policy publication each initiate zero SSH logins. [Application admission](../modules/application.md#delegated-saved-ssh-login).

## Business grant management and operation admission

```mermaid
flowchart TD
    CLI[CLI manager] --> Auth[Core business grant management]
    GUI[Desktop manager] --> Auth
    Auth --> Temp[Temporary registration or Host profile grant]
    Auth --> Durable[Protected SSH grant on designated executor]
    Temp --> Effective[Effective grants for credential and resource]
    Durable -->|verified connect| Effective
    Effective --> Admit[Operation admission]
    Agent[MCP Agent] --> Admit
    Admit --> Runtime[Ownership / Lease / Control]
    Runtime --> Terminal[Terminal]
    Runtime --> Files[File transfer]
    Runtime --> Debug[Approved debug operations]
```

The manager serializes edits with grant imports and verified connection publication. The terminal and file gates retain continuously approved operations. A full revocation removes both lifetimes for the selected scope and signals affected workers at the same publication. Worker cleanup runs independently on its original resource. [Grant management contract](../reference/cli.md#business-grants).

### Reviewing a fixed SSH read grant

For a saved SSH read, an authenticated Agent can submit a request over MCP. An isolated operator
CLI reads the authoritative review and posts a version-bound decision on a separate local socket.
Application rechecks scope and writes the decision with the existing SSH business grant in the
credential issuance store. Only a fresh verified Agent connect activates it on a registration.
[SSH read review](../reference/cli.md#review-a-persistent-ssh-read-request)

### Managing the current Channel

An attachment sends its reviewed Session ID, reference and generation to the executing Host through the authenticated management route. Application resolves the live endpoint, checks the saved definition and delegates binding to the existing registration and endpoint checks. The CLI renders the resulting catalog identity after a fresh observation. [Current Channel management](../modules/application.md#current-channel-management)
