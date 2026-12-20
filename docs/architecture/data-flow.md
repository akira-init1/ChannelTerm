# Runtime Data Flow

## Local shutdown

The CLI composition root publishes one [runtime record](../reference/configuration.md#local-host-discovery)
per manageable loopback HTTP Host. The operator CLI checks records and the conventional default
through mutual TLS and bearer authentication. It never scans ports. A read-only snapshot precedes
any management request. The receiving Host verifies instance and path, then closes by full Session ID
or freezes admission against the reviewed membership before cancelling the HTTP server.
The operator and MCP tools share one Application. Session cleanup remains with the composition root.

Automatic Hosts track MCP tool calls and local SSH setup in the CLI. The idle check
excludes new calls while it verifies pending work and freezes admission with
`BeginShutdown`. Any pending open or change in membership aborts that attempt.
Local terminal windows register over authenticated control sockets before
forwarding input. The CLI checks the instance advertised during MCP setup.
If registration fails, legacy attachment requires an authenticated snapshot
with the same Host instance and full Session ID and no per-Session usage map.
Older Hosts may report timers alone. An empty usage map still requires
registration. Standard input EOF stops the
output waits and detaches the window. Control socket EOF releases the
registration even if the CLI cannot send a final MCP event. The CLI tracks temporary
Keep, calls and idle time by full Session ID. It reserves expired IDs under the
admission lock, then uses Application close outside the lock. Opening and
reuse exclude ordinary idle expiry until the target ID is known. At zero delay
the last terminal release reserves an unkept ID immediately, even during work.
Removing temporary Keep after the last terminal has left takes the same path
when global Keep is off. Sessions that never had a terminal retain their timer.
The Host cancels that ID's calls outside the lock and closes its Session without
waiting for those calls to finish. Pending Keep replies prevent idle Host shutdown
without delaying Session closure. SSH setup holds admission through the reply.
The launcher determines how long an initially empty Host waits for an open.
Each new Session gets its own initial timer. The CLI serial open sends a
terminal handoff hint in MCP `_meta`. The adapter passes it through the call
context. CLI SSH setup identifies the same intent on the local control socket.
The hint grants no permissions and cannot register a terminal. Ordinary MCP
opens use the Agent timer on either automatic Host. Reuse preserves the
creator's policy until a local terminal registers. Terminal
EOF and tool completion wake the idle check directly. A one-second ticker also
covers background work. The last expired Session and an idle Host can be
reclaimed during the same check. On local managed Hosts, shutdown also closes
unused HTTP connections that have never sent a request. Active HTTP requests
retain their normal graceful shutdown period.

## Serial output

```text
OS serial driver
      |
      v
Serial Channel.Read
      |
      v
Session reader goroutine
      |
      v
16 MiB receive Ring Buffer
      |
      v
Application.ReadSession
      |
      +--> CLI cursor --> visibility --> decode --> prompt timestamps --> highlighting --> CLI output
      |
      `--> MCP cursor --> utf8 / hex / base64 result
```

One Session goroutine is the only continuous reader of a Channel. Consumers copy bounded chunks by
independent absolute cursor. Slow consumers cannot block the Channel reader; they receive
`dropped: true` if overwritten output passes their cursor.

On the CLI path each attachment has its own `internal/presentation` state. Shared attachments
apply file-transfer, debug and command-bootstrap visibility ranges to raw byte offsets before
decoding. The read cursor advances over the entire chunk, including hidden bytes. Display options
can bypass decoding, timestamping or styling. The CLI selects the terminal color profile, schedules
pending output and serializes local notices, the status bar and menus with remote output. Neither
filtered nor styled bytes flow back into the Session. See the [CLI reference](../reference/cli.md)
for interactive display behavior.

## Terminal input

For a dedicated SSH Host (`--listen` on a separate port), the foreground CLI inserts one bounded, ordered CLI write worker between its local input
controller and the existing MCP/Application write path. Local quit cancels the owner and closes
its Manager to release a blocked Channel write, then joins the worker before restoring terminal
state. File shortcuts wait for earlier queued input. Ordinary attachments remain synchronous;
Session still owns write serialization and no Core contract depends on this presentation choice.

```text
CLI raw input                 MCP JSON input
      |                            |
Ctrl+] local controller       size preflight, then decode
      |                            |
      +------------+---------------+
                   |
                   v
          Application.WriteSession
                   |
                   v
       Session serialized Write loop
                   |
          +--------+---------+
          |                  |
          v                  v
  Activity Buffer      Channel.Write
                             |
                             v
                       serial device
```

`Ctrl+C` is ordinary remote data in the normal CLI raw-input path. While the Host reports an active
`file-transfer` lease, it instead opens a default-No local cancellation confirmation in any bundled
attachment. The transfer owner blocks at its next safe boundary while the Host keeps the lease; a
negative answer resumes it, while a positive answer stops it before the next block and waits for
lease release. A locally confirmed cancellation also cancels an outstanding protocol-marker read;
raw-block cleanup uses an independent context so it can restore the remote TTY before release.
`Ctrl+]` commands remain local. Prompt timestamps are per-CLI presentation state and are inserted
only before recognized shell prompts after Session reads, so they never enter the Ring Buffer or MCP
cursor path. Session serializes each complete write, including short-write retries, so concurrent
payload bytes do not interleave. This does not coordinate writer intent: Session provides no writer
ownership, exclusive lease, transaction, priority, arbitration, or shell-state coordination.
Activity records actor and confirmed bytes but actor metadata is not sent to the device.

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

```text
CLI flags or MCP input
          |
          v
Application.OpenSerial
          |
          +--> load/create TOML --> resolve profile --> apply explicit overrides
          |                                      |
          |                                      `--> optional save
          v
Session Manager.GetOrCreate(transport, endpoint)
          |
          +--> active Session exists --> return it with reused=true
          |
          `--> create Serial Transport --> open Serial Channel --> Session reader
                                      --> optional wake --> Manager registration
```

Concurrent opens for the same exact endpoint wait on one in-progress open. Failed and closed
Sessions do not permanently reserve the endpoint.

The [baud menu](../reference/cli.md#serial-baud-rate) calls the owning Application
directly for private ports. For shared ports the CLI sends the confirmed change
over the existing authenticated local operator connection. The Host checks the
selected MCP path and routes the request through the same Application as the
MCP tools. Only the serial Channel changes the driver mode. No new MCP tool or
terminal input is involved.

## SSH open and sharing

```text
channelterm ssh USER@HOST
          |
          +--> CLI validates settings and authenticates the default local Host
          v
Application.OpenSSH -> Manager.GetOrCreate(ssh, user@host:port)
          |
          +--> existing shared Session: return its ID and reference
          v
New Session: select identity -> SSH Transport loads key and trust -> TCP -> authentication -> PTY -> shell
          |
          v
private SSH Channel (channel.Stream lifecycle + optional channel.Resizer)
          |
          v
existing Session reader / buffers / cursors / serialized writes
          |
          +--> foreground CLI attachment
          `--> other attachments via existing authenticated HTTP Host tools
```

Key parsing, host-key verification, and all SSH-library objects stay inside SSH Transport;
Application and CLI exchange ordinary settings, paths, and context-aware interaction callbacks.
Transport verifies host identity and persists explicitly approved unknown keys; CLI handles fingerprint
confirmation and hidden password entry through cancellable local-console adapters. A future GUI can
provide those callbacks without terminal I/O. Channel and Session remain library-neutral.

The selected local Host owns the Manager and SSH connection. During operator handoff the CLI uses the same Host for setup, terminal I/O and resize. The CLI authenticates the Host using
its per-user `ssh/local-control-key` over mutually authenticated TLS on the same loopback listener.
Before sending the SSH open request, the CLI initializes MCP at the selected route, including
when an older Host cannot check the route itself. Terminal attachment takes over that MCP client.
Password, passphrase and fingerprint prompts return to the terminal that requested the connection.
Detaching that terminal allows idle expiry. `terminal_open_ssh` uses noninteractive Host
credentials. The companion SSH inventory combines Host-local bindings with active shared SSH Sessions.
Private SSH keeps its Manager in the CLI process. Its sole attachment reads from cursor zero,
drains retained output through the shell's exit result, and finishes local rendering. The CLI
owns cleanup even if the shell ends before the first read. An explicit nondefault `--listen`
retains a dedicated foreground Host.

The CLI combines the Session label and reference with the connected peer IP from Application
or the authenticated local Host. A secondary SSH viewer requests only the peer IP and falls
back to the original endpoint if unavailable. The footer runs no remote command. Older viewers
can still request the separate [hostname lookup](../modules/transport.md).
The CLI reserves the footer and its blank separator locally and excludes them from automatic
SSH PTY dimensions. Neither row enters Session history or MCP results.

Dedicated file operations follow a separate path:

```text
CLI sftp/scp -> app.RunSSHFiles -> SSH Transport.OpenFiles
  -> authenticated dedicated connection -> SFTP subsystem or legacy SCP exec
  -> application-owned local files / remote file operations -> connection close
```

These operations do not create a terminal Session, require a PTY, open a local MCP listener, acquire
a Session write lease, or insert file bytes into terminal history. Authentication callbacks and host
trust are shared with the terminal connection implementation. The operation context remains active
throughout file I/O; cancelling it closes only that file connection. A future GUI can use the same
application use case without a terminal attachment.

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
    -> Application.ResizeSession(id, cols, rows)
    -> Session.Resize(cols, rows)
    -> optional channel.Resizer on the private SSH Channel
    -> existing backend shell.WindowChange(rows, cols)
    -> remote PTY / foreground application's window-change notification
```

Only the foreground SSH command installs this watcher; attaching never grants resize authority.
A startup recheck catches changes during connection setup. Cleanup cancels notifications, closes
SSH I/O to release any blocked request, then joins the watcher and unregisters its signal/timer.
The Channel and Session base interfaces, shared byte path, and MCP tools are unchanged.

## Device discovery

```text
periodic Serial.ListPorts
          |
          v
Device Registry scan comparison
          |
          +--> current Device snapshot
          +--> bounded appeared/disappeared events
          `--> conservative state.json identity matching
                            |
                            v
               Application.ConnectionDecision
                            |
                            v
                    ask / connect / deny / none
```

The first successful scan is a baseline and emits no appearance events. A transient later scan
failure preserves the last known presence state. Discovery and policy evaluation never open a
Transport; a client remains responsible for an approved explicit open.

## Shared stdio proxy

The CLI constructs the local tool catalog without opening devices or creating a Session
Manager. The shared stdio adapter handles `host_start` locally. It holds one
short-lived confirmation per proxy process, bound to the reviewed endpoint,
and consumes it before starting the Host. The CLI rechecks the configured
endpoint and serializes process launches. Other calls cannot start the Host.
MCP forwards those calls with their cancellation context, preserving structured errors.
Each forwarded call verifies the local control endpoint, then uses a separate HTTP client
session pinned to that Host instance. Before reporting a running Host, `host_start`
performs the same pinned handshake and closes the client without dispatching a tool.
An instance change requires renewed Session discovery.
The selected HTTP process owns all terminal operations and credentials.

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
cancellation without sending confirmation bytes to the board. Payloads are bounded raw chunks, and
other readers retain independent cursors. While the lease is active, other writers receive an
immediate busy error instead of waiting or interleaving bytes.

A missing, expired, or replaced owner cannot use the leased-write path. Application closes the
host-owned Session if lease expiry finds a Channel write still in flight or if bounded protocol
recovery times out. `Channel.Close` releases the blocked write before a later open creates a
replacement Session. See [Application Module](../modules/application.md) for the lifecycle details
and [File Transfer](../getting-started/file-transfer.md) for the user workflow.

## User-space GDB

```text
MCP debug_* -> Application debug operation -> GDB/MI subprocess
                        |                         |
                  managed debug lease      private Unix socket
                        |                         |
                        +---- binary RSP relay ---+
                                      |
                           Session cursor / leased Write
                                      |
                       existing Channel and sole reader
                                      |
                     Bash PTY -> gdbserver stdio -> inferior
```

The relay preserves binary bytes and ACKs; an overwritten cursor is fatal. Inferior standard I/O
is isolated from the PTY. MI records form a separate bounded debug-event cursor stream. The existing
Session event stream carries `DEBUG_STATE` and lease boundaries for CLI presentation. Raw Session
history remains unchanged. See [Application](../modules/application.md#user-space-debug-operations)
for timeout, final-ACK, recovery, and subprocess ownership details.


## External GDB bridge

```text
MCP debug_bridge_* -> Application bridge operation -> exclusive debug lease
                                  |
External GDB -> rsp-client -> pinned TLS/TCP endpoint -> existing binary RSP relay
                                                              |
                                                   Session cursor / leased Write
                                                              |
                                              existing serial Channel -> target
```

Authentication precedes all Session I/O. Only one authorized data connection is admitted; the acceptor
retains its bind and logical address reservation until bridge finalization. A current helper also
authenticates one control TLS socket on that same listener. Its random challenge/response loop is
separate from the unchanged RSP stream and supplies liveness evidence to Application's lease monitor.
The control connection reuses the bridge listener; it does not open another listening port.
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
