# Shared Sessions

By default, shared SSH and serial connections belong to one background Host at `http://127.0.0.1:37099/mcp`.
The first shared window starts it if needed. Concurrent windows reuse the same Host. If another
program occupies the port, the command reports an error. When the last terminal leaves, the Host releases
the port or disconnects SSH even if a task is running
([zero delay by default](../reference/cli.md#local-host-management)).
To hand a board to an Agent without a deadline, press `Ctrl+]`, toggle `k` to On and press `q`. Use `cterm list -i` to
reattach, remove Keep or close the connection. Check `cterm mcp status --watch`
for the reason a timer is paused.

One Host can manage several boards at once. For example, `SER-1` on `COM8` and `SER-2` on
`COM9` can stay open together. To manage each project's Sessions separately, use
[distinct local Hosts](mcp-server.md#register-more-than-one-local-host). Each Host assigns
its own references, so both can have a `SER-1`. Check the Host and physical port before
attaching. A second Host does not let you open an occupied serial port twice.

```text
Endpoint -> Serial or SSH Transport -> Channel -> Session -> Client / Attachment
```

## Create or join by target

```powershell
channelterm serial COM8 --baud 115200
```

You can also use `channelterm serial imx6ull` with a [saved profile](serial-profiles.md).
The Host resolves the name. Joining the same port from another window preserves the first
connection's name and live speed. The footer is local and never enters the Session history.

Coordinate a [live baud change](../reference/cli.md#serial-baud-rate) with everyone
using the port. All clients share the new speed immediately. Open `Ctrl+]` in another
window to refresh its displayed rate. The Session reference stays the same.

For scripts with several Hosts, always specify the address for
[close and stop](../reference/cli.md#local-host-management). To leave only this shared
window, use `Ctrl+] q`.

For a second running Host, use `cterm serial imx6ull --endpoint 37999` and
`cterm attach SER-1 --endpoint 37999` with the displayed reference.

For the default endpoint, `serial PORT` starts a background local HTTP host if one is not already
reachable. It then asks the host to open the serial target. Within that host's Manager, one active
Session is shared for an exact `transport + endpoint` pair, so another open for `serial + COM8`
returns the existing Session instead of opening the port twice.

The command reports whether the shared Session was created or reused, then attaches the current
terminal. Press `Ctrl+]` for the [terminal menu](../reference/cli.md#terminal-menu).
`Ctrl+] e` chooses this window's text encoding. `Ctrl+] t` toggles prompt timestamps for this CLI attachment only, so other CLI
attachments and MCP readers continue to receive raw output. `Esc` leaves the main menu
without forwarding a byte to the Session. `Ctrl+] q` leaves this CLI;
whether the Host survives depends on ownership, as described in [Lifecycle boundary](#lifecycle-boundary).

Each CLI attachment applies semantic colors to safe plain text by default when its own stdout is a
color-capable terminal. Use `--highlight=false` to disable generated colors. Remote ANSI/VT causes
only that attachment to use byte-transparent output while its control or persistent display state is
active; highlighting resumes after a safe reset boundary. Session history and every other client
continue to receive the same raw bytes.

## Join an existing Session

List host Sessions and copy either the short reference or opaque ID:

```powershell
channelterm list --kind session --long
channelterm attach SER-1
channelterm attach 0123456789abcdef0123456789abcdef
```

Each reader owns its own output and activity cursors. One Client reading output does not consume it
for another Client. Session writes are serialized as complete payloads, including retries after
short Transport writes, so concurrent payload bytes do not interleave.

An existing shared Session can also carry a CLI-only [file transfer](file-transfer.md). Use
`Ctrl+] f` in an attachment for a guided local flow, or run `channelterm file send` /
`channelterm file receive` from another terminal. While a `file-transfer` lease is active, `Ctrl+C`
in any bundled attachment opens a default-No local cancellation confirmation instead of calling
`terminal_write`; normal terminal `Ctrl+C` still sends `0x03`. While confirmation is pending, the
transfer owner pauses at a safe block boundary and the Host retains its lease. Independent MCP
`terminal_write` calls therefore fail immediately rather than entering the prompt or interleaving
with the shell protocol.

The file-transfer lease and all of its status events share one `transfer_id`. MCP clients waiting on
that ID receive the terminal result only after the matching lease release, so the next ordinary
write does not race cleanup.

Session's byte-serialization guarantee does not coordinate the meaning of concurrent commands. The
Session layer has no writer ownership, transaction, priority, arbitration, or shell-state model.
Application-level leases temporarily exclude other ChannelTerm writers for operations such as file
transfer, but Clients must otherwise avoid conflicting command sequences themselves.

After attachment, the CLI watches new activity from the current tail and renders non-empty Agent
writes as local `AI` activity blocks. It does not replay older activity, and writes containing only
carriage-return or line-feed bytes are not rendered as blocks. This local view does not add bytes to
Session output or change another client's cursor. Large raw Agent writes use a bounded preview
instead of printing the entire payload; see the [CLI contract](../reference/cli.md#attach).
File uploads should use the existing [file transfer](file-transfer.md) workflow, which renders
progress and verification rather than file bytes. Manual shell uploads can still echo board output.

## Observe shared state

Use a separate terminal to observe attachment, lease, and file-transfer state without consuming
device output:

```powershell
channelterm events SER-1
```

The command emits JSON Lines from the same bounded Session Event Stream used by MCP
`terminal_session_events`. Each observer owns its cursor. If an observer is slower than the retained
window, it receives `dropped: true` and continues at the returned cursor; it never slows the serial
reader or Session writers.

## Use a private connection

Use `--private` when opening a serial port or SSH shell. The current CLI owns the connection
and closes it on exit. Other CLI and MCP clients cannot join it.

```powershell
cterm serial COM8 --private --baud 115200
cterm ssh root@192.0.2.8 --private
```

For serial targets, `--no-mcp` is an alias for `--private`. You cannot turn an existing shared
Session into a private connection with `cterm attach SER-1 --private` or `cterm attach SSH-1 --private`.

## Lifecycle boundary

| Action | Effect |
| --- | --- |
| Close a default shared window or press `Ctrl+] q`, even in the first window | Other windows stay connected. On the last window with Keep off and zero delay, `Ctrl+] q` warns about active tasks. Closing the window directly skips the warning. |
| Run `cterm unkeep SER-1` after the last window left | Removing temporary Keep on a default automatic Host disconnects the Session immediately, even during work. Check `cterm mcp status` first. |
| Run `exit` in the shared SSH login shell | The shell ends for everyone attached to that Session. An automatic Host can [exit when idle](../reference/cli.md#local-host-management). |
| Run `cterm close SER-1`, `cterm close SSH-1` or call `terminal_close` | The Host closes only that Session for all clients and releases the port or SSH connection. |
| Run `channelterm mcp --stop` | The selected Host and all its Sessions close. |
| Leave a private serial or SSH window | Its private connection closes. |
| Exit an `ssh` command started with a separate `--listen` address | Its dedicated foreground Host and Sessions close. |

Two windows that attach to the same serial port share one physical open. For private use, close
the shared Session first, then open the port with `serial COM8 --private`. Use the actual reference
from `channelterm list --kind session`. References belong to the Host that issued them.

If the underlying serial Channel ends or its reader fails, the host automatically removes and closes
the affected Session. Its short reference and opaque ID stop resolving, retained buffers are
released, and a later open can create a new Session for the reconnected device. Clients waiting on
the failed Session receive the original stream error and should list Sessions again before
reconnecting.

An expired writer lease normally leaves the Session open for another writer. If expiry occurs while
a leased Channel write is still blocked, the Host closes and removes that Session. Clients should
list Sessions and reopen the endpoint before retrying. The implementation rationale and exact lease
timing are documented in [Application Module](../modules/application.md).

See [Identifiers](../reference/identifiers.md) before passing serial targets, Session references, or
`session_id` values between commands.

## Shared SSH shell

Open a shell with `channelterm ssh user@host.example` and join it from another window using the
reference printed at startup, for example `channelterm attach SSH-1`. For a private shell, add
`--private`. For credentials and first-use or changed-key confirmation, see the [SSH workflow](ssh-terminal.md).

### Check which connections are shared

On a fresh Host, open shared SSH shells on two different boards and two distinct shared serial ports.
Open a fifth connection with `cterm ssh user@host.example --private`. An authorized MCP client calling `terminal_list_sessions` at
`http://127.0.0.1:37099/mcp` should see two SSH and two serial Sessions. Close the first shared window
with `Ctrl+] q` and list again. The same four references should remain. Use `channelterm close` with
each test reference to release the devices afterward.

## Exclusive user-space debugging

A [local Linux GDB operation](gdb-debugging.md) temporarily owns a `debug` lease. Other readers keep
independent raw cursors, while ordinary writers receive a busy error. Bundled attachments suppress
the leased binary protocol output and remain attached. Use the debug tools for interrupt/detach;
normal Ctrl+C is not debugger control. The original terminal mode and a random-marker shell probe
must succeed before ordinary input resumes. Expired debug leases and unverified recovery close the
Session instead of reopening writing. `DEBUG_STATE` events identify lifecycle transitions.


For an independently operated GDB, use the
[external serial RSP bridge](gdb-debugging.md#external-gdb-over-a-prepared-serial-session).
It shares the same exclusive write lease and attachment output suppression, but does not run MI or
start a target server. A current helper maintains the leases through a separate authenticated control
connection, even while RSP is idle. External client disconnection stops automatic renewal but retains the lease
during the remaining management grace (see the bridge workflow for renewal and lifetime bounds).
Only a separately confirmed shell/TTY restoration allows ordinary writers again; explicit bridge close also closes the Session.

Codex can separately publish actual external commands, results, and observed states with
`debug_bridge_report`. All attach clients see labelled report blocks; a new client can see recent
retained reports. They are caller reports, not a complete GDB audit or shell output. Reporting
failure does not stop debugging. See the [reporting workflow](gdb-debugging.md#show-codex-reported-commands-and-results).
