# CLI Reference

This reference explains behavior and constraints rather than duplicating the complete generated
help. Run the following against the binary you are using whenever exact flags or defaults matter:

```powershell
channelterm --help
channelterm attach --help
channelterm events --help
channelterm diagnostics --help
channelterm file --help
channelterm gdb-list --help
channelterm init --help
channelterm install --help
channelterm list --help
channelterm mcp --help
channelterm serial --help
channelterm ssh --help
channelterm uninstall --help
```

The current parser also implements `channelterm connect --help`, although `connect` is not listed in
the current top-level help text.

## Selecting an MCP Host

Use `--endpoint` with `serial PORT|NAME`, `ssh`, `attach`, `list`, `events`, `file send`,
`file receive`, `diagnostics` or `gdb-list`. These three forms select the same local Host:

```powershell
cterm list --endpoint 37999
cterm list --endpoint 127.0.0.1:37999
cterm list --endpoint http://127.0.0.1:37999/mcp
```

A port uses IPv4 loopback. IP shorthand is loopback-only, including `"[::1]:37999"`.
`localhost:37999` and `http://localhost:37999/mcp` use `127.0.0.1` without
a DNS lookup. Use `[::1]` explicitly for an IPv6 Host. HTTPS names are unchanged.
For another path supply the full URL, such as `http://127.0.0.1:37999/lab`. Only use
trusted full HTTP(S) URLs with commands supporting remote access. The client supplies
its bearer credential. Embedded credentials and fragments are rejected.
Each occurrence must be valid. The last value wins. Only SSH accepts a bare flag.
The [configured local endpoint](configuration.md#automatic-host-lifetime) is used when
omitted. Non-default Hosts must already be running except for explicit `mcp start`.
This option never sets a board port,
a debugger address or a listening socket.

## Local Host management

On a Host started on demand by the CLI or shared stdio, the last local terminal
leaving a Session normally releases its port or disconnects SSH immediately
([`idle_timeout = 0`](configuration.md#automatic-host-lifetime)). Keep protects
that Session. Other windows on the same Session can continue using it.

Each interactive window must register with the same managed local Host before
it can forward input. If registration fails, that window exits with an error.
Check `cterm mcp status` and retry using the Host's loopback address and MCP path.
Older Hosts without terminal tracking still allow attachments if the authenticated
Host instance and full Session ID match, even when they report idle timers.

With zero delay and Keep off, `Ctrl+] q` checks for a running command,
transfer, lease or debug operation on the last window. Press `q` again to
disconnect and interrupt work, `k` to keep the Session and detach, or Esc to
cancel. Passive output waits do not trigger the prompt. Closing the window
directly or reaching the end of standard input skips confirmation. The Host
cancels calls for that Session and closes
the connection. A remote process may survive. Verify its state before retrying.
A transfer started in this window's file menu has its own Ctrl+C cancellation prompt.

With a positive timeout, work protects its Session and the delay starts once
work finishes. Background work is checked once per second. Device output alone
cannot prevent closure. The Host exits once all Sessions and work are gone.
`list -i` exits successfully when its final action retires the automatic Host.

A CLI-started Host at zero delay allows eight seconds for the initial open.
An empty Host started with approval through `mcp --shared` initially uses
`agent-idle-timeout` (default 300 seconds).

On either automatic Host, each new Agent-opened serial or SSH Session uses
`agent-idle-timeout` until a terminal joins that Session. A CLI open at zero
delay allows eight seconds for terminal registration. Reuse alone does not
change which timer applies.
Calls reset the empty Host timer or the targeted Session's timer on completion.
Status, MCP discovery and device output do not. A failed open ends startup
protection. Once a terminal joins a Session, `idle-timeout` governs that Session
even if an Agent reopens the same connection. Keep overrides both timers.
Removing temporary Keep starts a fresh `agent-idle-timeout` for an idle
Agent-opened Session that no terminal has joined. Other idle Sessions resume
`idle-timeout`. Global Keep still takes precedence.

**Upgrading from v0.5.0.** Detaching the last window in v0.5.0 left the Host
and Session running. In v0.6.0, automatic cleanup can interrupt
a remote program when SSH disconnects. Use `cterm mcp config set keep-detached true`
before starting the next Host to retain detached Sessions. Hosts started manually,
at login or at boot remain persistent.

For one live Session, use `cterm keep SER-1` before detaching. Use `cterm unkeep SER-1`
to remove that temporary protection and resume the configured policy. Both accept
a short reference or full ID on the configured local Host, or `--endpoint ADDRESS`
to pick another local Host. Keep is shared by all clients and ends at Session close.
It does not change the profile or block explicit close or stop.
If the last window has already left an automatic Host with zero delay and global
Keep off, removing temporary Keep immediately disconnects that Session and can
interrupt active work without another prompt. Repeating `unkeep` when temporary
Keep is already off does not trigger a disconnect.

```powershell
cterm close SSH-1 --endpoint 37999
cterm close SER-1 --endpoint http://127.0.0.1:37999/lab
cterm mcp --stop --endpoint 37999
```

Use `cterm mcp start` for a detached local HTTP Host. It reuses a verified listener without
changing its idle policy. `cterm mcp restart` requires an empty Host and starts a manual
replacement on the same address and path with current configuration. Supply the original
policy in configuration if it was previously overridden. `cterm mcp stop` aliases `mcp --stop`.
Start, restart, status and doctor target the default local Host unless given `--endpoint ADDRESS`.

- `cterm mcp list` discovers all verified local managed Hosts.
- `cterm mcp status` reports PID, source, uptime, terminal counts, Keep and idle state.
  `Immediate when idle` means zero delay. `Paused` gives the reason a positive
  timer is waiting. `Countdown` shows seconds left. The Agent and terminal
  timeouts are listed separately on current on-demand Hosts.
  Use `--watch` for one-second refresh in a terminal. Ctrl+C exits the watch.
  Watching and interactive list refreshes never renew idle timers. A Host can exit
  during inspection. The watcher reports loss of the endpoint and exits.
- `cterm mcp doctor` also verifies the authenticated HTTP connection and tool discovery.

The three inspections never start a Host. Add `--json` for an array of reports with
`endpoint`, `instance`, `pid`, `sessions` and `runtime`. Runtime is null for older Hosts.
On either automatic Host, `agent_idle_timeout_seconds` reports the separate Agent limit.
Runtime includes `active_calls` (including terminal waits), `keep_detached`, an optional `idle_reason` and `usage` keyed by full
Session ID. Each value has `terminals`, `kept`, `idle_remaining_seconds` and optional
`busy` (work that can trigger a detach warning) and `reason`. Remaining time is null while paused or disabled. The terminal count covers
registered local CLI windows. Older clients and remote MCP consumers can still make
tool calls without registering a window. Watch mode and JSON are mutually exclusive.
A failed check exits nonzero. Verify address, path and credentials before retrying.

`close SESSION` accepts a reference or full ID and affects all clients sharing that Session.
`mcp --stop` requests shutdown of the selected Host and all its Sessions. It accepts no
server-start options. Both commands require authenticated loopback HTTP and never launch a Host.
An explicit [address](#selecting-an-mcp-host) goes directly to that Host without further selection.

With no address, only a sole verified default Host is automatic. Multiple Hosts or a sole
non-default Host require terminal selection or confirmation. Only matching Sessions are offered.
A stop shows counts and lists the affected Sessions before confirmation. Enter `q` at selection,
press Escape or decline the final prompt to cancel. Ambiguous scripts and incomplete discovery
fail closed. Specify the address explicitly after checking the intended Host. No last-used Host
is remembered. Older Hosts without instance verification must be exited from their original
window. After a restart or changed selection, review `list --kind session --endpoint ADDRESS`
again. A shutdown acknowledgement can precede listener and Session cleanup.

### Host autostart

Install the current version with `cterm install` first. Autostart is opt-in. Choose either
login startup (the default scope) or unattended startup (`--boot`). Changes apply on
the next login or boot and leave currently running Hosts alone.

```text
cterm mcp autostart status [--boot] [--json]
cterm mcp autostart enable [--boot] [--json]
cterm mcp autostart disable [--boot] [--json]
```

Each command reports the selected registration, separate from the running process.
JSON contains `mode` (`login` or `boot`) and `enabled`. Check both scopes separately.
Use `mcp status` to verify a running instance. The job starts the installed executable
as the installing user with the [saved local settings](configuration.md#automatic-host-lifetime).
It stores no bearer token. Interactive environment overrides may differ at startup.

| OS | Login | Boot |
| --- | --- | --- |
| Windows | Task Scheduler logon trigger | Elevated registration for the same account with a boot trigger. [S4U](https://learn.microsoft.com/en-us/windows/win32/taskschd/taskschedulerschema-logontype-principaltype-element) stores no password and restricts network and encrypted-file access. Check account and resource access before relying on unattended operation. |
| Linux | systemd user unit under `systemd/user` in the user configuration directory | System unit under `/etc/systemd/system`, running with the installing UID. Both use [target dependency links](https://man7.org/linux/man-pages/man5/systemd.unit.5.html). User lingering may start the user manager before login. |
| macOS | [LaunchAgent](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html) under `~/Library/LaunchAgents` | LaunchDaemon under `/Library/LaunchDaemons` with the installing account as `UserName`. |

On Linux and macOS, use `sudo ~/.local/bin/channelterm mcp autostart enable --boot`
or `disable --boot` from the installing non-root account with a trusted executable.
The home directory must be available at boot. Unix status checks the installed job
files and links. Runtime service-manager overrides and successful startup require a
separate check. A disabled or unavailable OS service manager can prevent startup.

Uninstall attempts to remove owned registrations first. If boot permissions are
needed, disable that registration with the required privileges before uninstalling.
Inspect a reported conflicting job manually. Registration does not close an existing Host.

## Diagnostic export

`channelterm diagnostics` uses an existing MCP Host and writes a ZIP on the calling machine. It
never opens a serial connection. Select a Session for a new snapshot or an existing diagnostic ID
for download; see `channelterm diagnostics --help` for syntax. Raw content requires explicit
`--include-raw` on snapshot creation. Existing operation archives retain the capture policy chosen
when the operation ran. Flags precede positional arguments; this command has no positional inputs.

The output file is created exclusively and never overwritten. Partial files created by a failed
download are removed. Total size, chunk progression, and SHA-256 are verified before success is
reported. Host errors, expiry/eviction, permission/disk errors, cancellation, or integrity failures
return an error. Archive IDs and Host paths are not client-local paths. Retention and evidence
limits belong to the [diagnostic tool contract](mcp-tools.md#terminal_export_diagnostics).

## Top-level command

Syntax:

```text
channelterm [options] [command]
```

With no arguments, ChannelTerm prints top-level usage and exits successfully. `help`, `--help`, and
`-h` do the same. `version`, `--version`, and `-v` print the same five-line build identity:

```text
channelterm VERSION
commit:   COMMIT
built:    TIMESTAMP
go:       GO_VERSION
platform: GOOS/GOARCH
```

Ordinary direct Go builds use version `devel` and report `unknown` for commit and build time. The
repository build scripts inject the current 12-character Git commit (with `-dirty` when applicable)
and a UTC RFC 3339 build timestamp. Tagged release artifacts use the injected release version. Go
version and target platform come from the compiled binary. An unknown command returns an error and
the process exits with status 1.

The top-level help currently lists `attach`, `events`, `file`, `gdb-list`, `init`, `install`, `list`,
`mcp`, `rsp-client`, `serial`, `setup`, `ssh`, `sftp`, `scp`, `uninstall`, `help`, and `version`.

## `install` and `uninstall`

Purpose: install, update, or remove ChannelTerm for the current user without requiring an
administrator account.

```text
channelterm install [--no-path] [--adopt] [--allow-downgrade]
channelterm uninstall [--purge [--yes]]
```

`install` copies the currently running executable; it does not download a release. Linux and macOS
install one executable at `~/.local/bin/channelterm` and a relative symbolic link
`~/.local/bin/cterm -> channelterm`. Windows installs synchronized executable copies under
`%LOCALAPPDATA%\Programs\ChannelTerm\bin`. The command initializes the default `config.toml` through
the same config package used by runtime commands. A missing file receives the minimal template, an
existing valid file remains unchanged, and malformed configuration stops installation before the
program files are changed.

The installer adds only the command directory to the current-user PATH, and only when it is absent.
Linux and macOS write a visibly delimited block to the active shell's user startup file; fish uses a
dedicated `conf.d/channelterm.fish`. Windows updates the current-user `Path` value and broadcasts an
environment-change notification. Existing processes retain their old environment, so a new terminal
may be required. `--no-path` skips PATH management. Uninstall removes a PATH entry or shell block
only when the installation manifest proves ChannelTerm added it and the recorded block is unchanged.

Before updating, the installer verifies its recorded binary SHA-256. Valid three-component semantic
versions are compared: a downgrade requires `--allow-downgrade`; development, custom, and prerelease
version strings are treated as unordered and may be reinstalled. A file that exists without an
installation manifest is never silently overwritten. `--adopt` accepts an existing regular command
only when its SHA-256 matches the running binary, or an existing short-command link only when it
already resolves to the standard installed command. Directories and unrelated files are rejected.

The default installation locations are:

| Platform | Full command | Short command | Installation manifest | Default configuration |
| --- | --- | --- | --- | --- |
| Windows | `%LOCALAPPDATA%\Programs\ChannelTerm\bin\channelterm.exe` | `%LOCALAPPDATA%\Programs\ChannelTerm\bin\cterm.exe` | `%LOCALAPPDATA%\ChannelTerm\install.json` | `%APPDATA%\channelterm\config.toml` |
| Linux | `~/.local/bin/channelterm` | `~/.local/bin/cterm` | `$XDG_STATE_HOME/channelterm/install.json`, or `~/.local/state/channelterm/install.json` | `$XDG_CONFIG_HOME/channelterm/config.toml`, or `~/.config/channelterm/config.toml` |
| macOS | `~/.local/bin/channelterm` | `~/.local/bin/cterm` | `~/Library/Application Support/channelterm/install.json` | `~/Library/Application Support/channelterm/config.toml` |

The manifest records build provenance, expected command paths, the installed SHA-256, alias kind,
and only the PATH change made by ChannelTerm. Paths loaded from it must still match the platform's
standard layout before any deletion occurs.

Ordinary `uninstall` removes the two commands, the installer-owned PATH change, and `install.json`;
it preserves `config.toml`, `state.json`, and `http-auth-token`. `--purge` additionally removes those
known default files and their lock files after the user answers `y` or `Y` to the `[y/N]` prompt.
`n`, an empty answer, and all other input cancel the purge. `--yes` supplies confirmation for
automation and is invalid without `--purge`. Purge does not recursively remove
unknown files and never edits Codex, Claude Code, OpenCode, or Zoo Code MCP configuration. Windows
uses a temporary helper to remove whichever installed `.exe` is running after the parent exits. It
also removes the dedicated `bin` and `ChannelTerm` program directories when they become empty;
unknown contents prevent directory removal and are preserved.

Important errors include an unowned or modified destination, a modified installer-owned binary or
alias, a newer installed release without `--allow-downgrade`, malformed existing configuration, an
unsafe manifest path, inability to modify PATH, and an absent or malformed installation manifest
during uninstall.

## `init`

Purpose: discover supported local MCP clients and install a ChannelTerm MCP server entry, or print
the exact client-specific configuration for a selected transport.

```text
channelterm init --mcp [--name NAME] [--endpoint ADDRESS]
channelterm init --mcp-show [codex|claude|opencode|zoo] [--name NAME] [--endpoint ADDRESS]
channelterm init --mcp-help
```

Both commands prompt for a transport:

```text
Select MCP transport:
  1) HTTP (default) - shared Host for multiple clients
  2) stdio - local child process for each MCP client
  3) shared - stdio proxy to a shared local HTTP Host (host_start requires user approval)
Choice [1]:
```

Pressing Enter, entering `1`, or entering `http` selects HTTP. Entering `2` or `stdio` selects
stdio. Enter `3` or `shared` for [shared stdio](../getting-started/mcp-server.md#shared-stdio). A closed empty standard input also uses HTTP, allowing a non-interactive invocation to use
the documented default.

`--mcp-help`, `--help`, and `-h` display short descriptions of both transports and link to the
[official MCP transport specification](https://modelcontextprotocol.io/specification/latest/basic/transports).

`--mcp` detects Codex, Claude Code, OpenCode, and Zoo Code from their standard configuration
locations or installed client executable where applicable. For every detected client, it adds a
server named `channelterm` using the selected transport. HTTP uses the authenticated shared endpoint
`http://127.0.0.1:37099/mcp`; stdio starts `channelterm mcp`. Existing `channelterm` entries are
retained unchanged, so rerunning the command is idempotent. No supported client detected is an
error.

For all three choices, `--name imx6ull` selects `channelterm_imx6ull`. A single existing
`channelterm_` prefix is accepted. Use ASCII letters, digits, underscores or hyphens,
starting the suffix with a letter or digit. Empty names, repeated prefixes and the reserved
suffix `channelterm` are invalid. `--endpoint` accepts HTTP or shared mode and an explicit loopback IP
URL with port and path or a local [shorthand](#selecting-an-mcp-host). It never starts a Host.
The same key and destination preserve the existing entry, including any local credential
customizations. A conflicting destination or transport fails without replacing that entry.
Each detected client's file is updated independently.

OpenCode uses `$XDG_CONFIG_HOME/opencode/opencode.json` or `~/.config/opencode/opencode.json`,
including on Windows. New entries use `mcp.<name>`. A legacy nested `mcp.servers` map
is preserved in place. For clients rejecting this older format, back up the file and move the
entries under `mcp` using the preview as a guide. Previous platform-specific files are not migrated.

`--mcp-show` prints configurations only for the selected transport, generated by the same client
adapters used by installation, with a separate visible heading for each client. HTTP output contains
the actual per-user `Authorization: Bearer <token>` credential; OpenCode HTTP examples also disable
its OAuth fallback. Treat HTTP output as a secret: do not share, log, or commit it. The command does
not change client configuration files, but selecting HTTP loads or creates `http-auth-token` so
every printed example is immediately usable. Selecting stdio does not access the token. With no
client name the command prints all four formats; a client name prints only that format. The
recognized names are `codex`, `claude`, `opencode`, and `zoo`.

Configuration writes parse the existing client configuration first, preserve unrelated servers and
unknown fields, and replace the file atomically after writing a synchronized temporary file. A
malformed configuration fails without changing the original file. A stdio configuration starts a
child process and does not expose a network listener. By default an HTTP configuration joins the local Host
started by `serial PORT` or `ssh USER@HOST`, or a persistent Host started with `channelterm mcp --transport http`.

Important errors include combining `--mcp` and `--mcp-show`, omitting both, unknown client names, an
invalid transport selection, malformed client configuration, HTTP credential load or creation
failure, and a filesystem write failure.

## Terminal menu

With a connection bar, press `Ctrl+]` to open the local menu. Shortcuts act immediately.
`Esc` goes back one level or restores the terminal without printing a cancellation message.
The Session keeps running. The window queues up to 1 MiB of rendered output while paused,
then warns if further output was skipped. A full-screen terminal application keeps its
screen and gets a compact footer. Expand a small window or leave the full-screen application
to see the complete save review. Redirected output and unsupported terminals keep the
single-key escape prompt without the editor.

| Key | Action |
| --- | --- |
| `b` | Serial only. Choose a preset number or press `c` for a custom baud rate, then press Enter. |
| `e` | Pick the window's text encoding. Use Left/Right to turn pages and Enter to apply a number or name. |
| `n` | Enter a name and press Enter, or type `n=lab` and press Enter. Empty input cancels. |
| `s` | Review the alias, target, settings and local configuration path. If prompted at `Alias>`, enter a name and press Enter to continue. A separate Enter saves a new profile. Replacing a different profile requires an explicit `y`. |
| `f` | Choose send or receive on a shared connection. |
| `t` | Toggle prompt timestamps for this window. |
| `?` | Show shortcuts. |
| `]` | Return and send a literal Ctrl+] byte. |
| `k` | Toggle temporary Keep on a managed local Session. The bar shows KEEP when enabled. |
| `x` | Review closing the shared Session for everyone. Confirm separately with `y` or cancel with Esc. |
| `q` | Detach, close a private connection or stop a dedicated foreground Host as indicated. |

A name change updates the bar and the live label. A shared rename requires a compatible
authenticated local Host. New attachments and Session lists see the updated name. Other
open windows keep their existing display until reattached. A label alone cannot reconnect.
Save explicitly to use `serial NAME` or `ssh NAME`. The [configuration reference](configuration.md#connection-aliases)
describes name rules and storage. The menu rejects a save if the reviewed entry changed.
The editor and review consume input locally. Submit each confirmation separately.
Arrow keys stay in the menu. Only Left and Right in the encoding picker change
pages. A standalone Esc waits briefly for a possible arrow sequence. When the
terminal marks a bracketed paste, only the first line can fill an alias,
encoding or custom baud editor. Pasted commands and confirmations are ignored
inside those markers. A CRLF pair counts as one Enter even across reads.
The menu discards approvals read before the review was shown. A terminal
without paste markers can deliver later text as ordinary keystrokes.

### Reviewing a connection

The menu compares the current settings, including this window's encoding, with the
local profile under the displayed alias. `Not saved` means there is no matching
entry. `Saved` means the settings match. `Modified` means the alias exists with
different settings. `Unavailable` means the CLI could not read or verify the
profile. Check the error and retry with `s`. A successful live change shows
a check mark until the next key, even if the profile cannot be read.

When `s` asks for a name, it stays in the editor until confirmation. Esc cancels
without renaming the Session. An existing profile shows each changed row as
`old → new`. The count includes the serial format as one row. Press `y` to
overwrite or Esc to cancel. Enter keeps the review open and shows a reminder.
If the entered alias already matches, Enter applies the name without
rewriting the file. After a new save, the CLI also applies the name to the Session.
If a shared rename fails, the saved profile remains available. Use `n` to retry
the rename. See the [serial example](../getting-started/serial-terminal.md#save-a-connection-from-the-menu).

### Serial baud rate

With the serial connection bar visible, press `Ctrl+] b` to see the current rate
and twelve numbered presets. For example, enter `11` for 921600. Press `c` to
enter a custom decimal rate. The main menu shortcut `b=921600` takes a literal
rate. Press Enter to submit or Esc to go back. The device and adapter must both
support the selected rate. Custom input accepts 1 to 4294967295. The driver
may reject or approximate a rate. ChannelTerm changes the local port only.

A private connection applies the selection immediately. On a compatible local
Host, check the port and old and new rates, then press `y` separately. Esc
cancels. Enter keeps the review open. Expand a small terminal to see the review. This changes the
live port for all windows and AI clients. An active transfer, debugger or
terminal lease blocks changes. The menu checks the live speed on opening,
before comparing a selection, and when reviewing and saving. Other windows
refresh their footers when they reopen the menu. An older Host may show
the rate as `(Read only)`. Press `b` for an explanation.

Use `s` and confirm to save the new rate. Reusing a port with `--baud` still
leaves its live rate unchanged. If output is garbled, switch back to the
board's rate. A driver error can close the port, particularly on Windows.
In that case reopen it with a known supported rate.

### Window encoding

Press `Ctrl+] e` to open the page containing the active encoding (marked with `●`).
Common (1–12), ISO (13–25) and Windows / Other (26–37) use fixed numbers across
window sizes. Enter a number from any page or a case-insensitive name or alias.
For example, `5`, `GBK` and `cp936` select GBK. From the main menu type `e=gbk` and
press Enter for the same result. Empty input or Esc cancels. Invalid choices leave
the picker open. Small windows omit descriptions or show a compact prompt.

UTF-8 passes bytes through by default. A different encoding appears in the bar
when space permits. It decodes subsequent terminal output before highlighting
and converts this window's typed UTF-8 text before sending it. Unrepresentable
input rejects that input batch with a local error. Previously rendered output
stays unchanged. Switching does not change the device, other windows, raw Session
history, MCP reads or file transfers. Redirected output retains the raw path.
Use `s` to [save an alias and its encoding](configuration.md#connection-aliases).

## `serial`

In a terminal, `serial` and `serial list` show detected ports, device descriptions and USB
vendor/product IDs when available. Each saved profile gets its own row with the configured
alias and baud rate. The rate describes the profile and can differ from a running Session.
For ports without a profile, the alias comes from an open Session label if available.
`Not detected` keeps saved profiles visible when their port is missing. A detected port may
already be in use. A legacy `serial.default` still triggers a
[migration hint](configuration.md#precedence-and-saving).

The overview checks the existing default local Host for open shared Sessions and suggests
`attach` when a reference is available. It never opens a port, starts a Host or creates
configuration or credentials. If the snapshot is unavailable, only local results are shown.
Use [list](#list) for a different Host, filters or JSON.

The serial and SSH tables group the `Connect` and optional `Attach` hints together,
with one blank line before and after the group. In compatible terminals at least
44 columns wide, an indented guide runs from the title to the last hint, leaving the
left edge clear for the shell prompt. Narrow windows and redirected output omit the guide.

When piped or redirected, `serial list` still prints one operating-system port name per line
or a message if none are detected. It skips configuration and Host discovery in this mode.
Redirect bare `serial` to capture the full table without colors.

```text
channelterm serial
channelterm serial list
channelterm serial PORT|NAME [--private] [options]
channelterm serial [--profile NAME] [--port PORT] [options]
```

With a positional port or saved profile name, the default is to open or reuse a shared Session on the local Host.
Another window can join it with `attach SER-1`. Use `--private` for a process-owned connection.
When standard input ends, a private serial terminal sends the final input bytes
and closes the port without waiting for a device reply.
Existing flag-first forms such as `serial --port COM8` and `serial --profile board`, and the older
`connect COM8` command, retain their private behavior. Put the target before its options.
The selected Host resolves a shared profile. Use an absolute Host-side `--config` path for a
nonstandard file. A positional name cannot be combined with `--port` or `--profile`.
A native port can override the port in `--profile NAME`. Missing names or ports are errors.
On shared opens, `--endpoint` selects the local Host and `--label` names a newly created Session.
New serial connections use the first available name from `--label`, `--save` and the explicitly
selected profile. Reuse preserves the current name and live settings. See [shared Sessions](../getting-started/shared-session.md).

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--port` | none | Operating-system serial endpoint. The resolved configuration must contain one. |
| `--baud` | 115200 | Positive integer baud rate. An omitted flag does not override a profile value. |
| `--data-bits` | 8 | `5`, `6`, `7`, or `8`. |
| `--parity` | `none` | `none`, `odd`, `even`, `mark`, or `space`. |
| `--stop-bits` | `1` | `1`, `1.5`, or `2`. |
| `--flow-control` | `none` | Values: `none`, `software`, `hardware`; the backend supports only `none`. |
| `--wake` | false | Sends one carriage return after a newly opened Session connects. |
| `--highlight` | true | Style plain text; use `--highlight=false` to disable it. |
| `--profile` | none | Named profile from the selected TOML file. |
| `--config` | default path | Alternate TOML configuration path. Missing files are created for an opening workflow. |
| `--save` | none | Saves resolved settings under a non-empty profile name before opening. |
| `--help`, `-h` | false | Print command help without opening a port. |

Private connection lifecycle:

- The command loads or creates configuration, may save a profile, opens the physical port,
  configures local raw mode when stdin is a terminal, and closes the Session on exit. On Windows
  Console hosts, raw input enables virtual-terminal input and normalizes a queued Esc key record to
  byte `0x1b`, so navigation keys are passed through as standard VT sequences and bare Esc reaches
  the local controller; the original console mode is restored when the command exits.
- It sends no startup input unless `--wake` resolves to true.
- `Ctrl+C` is remote input. Use `Ctrl+] q` for a local exit.
- On a VT-capable output terminal, `serial`, `connect`, `ssh` and `attach` display a full-width
  blue bar on the bottom row with a blank row above it. A three-row window omits the gap.
  The first block shows the Session label followed by its short reference, for example
  `imx6ull  SER-1 | COM8 | 115200`. Without a label, the reference occupies the block once,
  for example `SSH-1  root@192.0.2.8:22`. Private connections include `private` when it fits.
  The right-aligned `Ctrl+] Menu` hint disappears in narrow windows. The bar prioritizes the
  reference and private marker, omits labels and targets that cannot fit in full, and leaves
  the last column free to avoid wrapping. It is independent of `--highlight`.
  SSH uses the connected peer IP when available. Secondary windows can request it from a
  compatible authenticated local Host. Otherwise they keep the original target. The bar
  does not query the remote hostname or use it as a label.
  Redirected output, `TERM=dumb` and windows smaller than two columns or three rows have no
  bar or gap. Both disappear on exit and stay outside Session history and MCP results.
  A shared serial attachment requests the current settings by Session ID over the existing authenticated
  local operator connection. If unavailable (including remote or older Hosts), the rate is omitted.
  Terminals that ignore scroll margins or programs that take over the screen can disrupt the bar.
- Press `Ctrl+]` for the [terminal menu](#terminal-menu). Use `Esc` to return locally.
  `Ctrl+] t` toggles this CLI instance's prompt timestamps, which are off by default. The timestamp
  uses local `[HH:MM:SS]` format and appears only before conservatively recognized shell prompts,
  not ordinary output lines. This feedback is not Session output.
  Lines containing cursor controls bypass timestamp recognition through the next line boundary,
  so a split prompt or subsequent key echo is forwarded without waiting for Enter.
- Received Session bytes remain raw. Highlighting is enabled by default only for a color-capable
  terminal output and prompt timestamps are applied only while writing this CLI's output.
- Minimal shell prompts such as `sh-5.1# `, `bash-5.2# `, `/ # `, and `[root@board ~]# `
  pass through highlighting unchanged. Their received command echo is displayed before Enter,
  including when the prompt and echo arrive in the same read with prompt timestamps enabled.
  The versioned Bash/sh and bracketed user/host forms also accept the ordinary-user `$` marker.
  This displays remote echo; it does not enable local echo or change the remote shell's settings.
- Common bootloader prompts (`=> ` or a name using ASCII letters, digits, `.`, `_`, or `-`
  followed by `> `, such as `Zynq> `)
  and subsequent input echo are displayed without waiting for a newline, even with highlighting
  or prompt timestamps enabled. These prompts remain unstyled and do not receive timestamps.
  Recognition is a local presentation heuristic, not confirmation of the device's boot state.
- Additional interactive prompts pass through immediately without generated colors or timestamps.
  Echo remains remote-controlled; these examples describe display recognition only.

  | Console | Recognized examples |
  | --- | --- |
  | POSIX primary and continuation | `# `, `$ `, `> ` |
  | U-Boot variants | `BBG U-Boot > `, `U-Boot > `, `=>`, `Zynq>` (no trailing space required) |
  | barebox | `barebox@Radxa ROCK3 Model A:/ ` |
  | GRUB rescue | `grub rescue> ` |
  | UEFI filesystem shell | `fs0:\> `, `FS12:\EFI\BOOT>` |
  | Cisco ROMMON | `rommon 1 > `, `IR1800 rommon 9 > ` |
  | Zephyr | `uart:~$ `, `rtt:~$ `, `usb:~$ ` |
  | RT-Thread | `msh />`, `msh /sdcard>` |
  | MicroPython REPL | `>>> `, `... `, `=== ` |
  | Remote login | `login: `, `board login: `, `Password: ` (no local password echo) |
  | initramfs recovery | `(initramfs) ` |
  | Interactive GDB | `(gdb) ` (terminal display only) |
- `serial`, `connect`, `attach` and `ssh` release incomplete display text after 20 ms without
  new text or 50 ms from the first pending fragment, whichever comes first. Both timestamping
  and highlighting share that deadline. Scheduling and a blocked output writer can delay delivery.
  Recognized prompts still appear immediately. Unknown prompts and their echo pass through unstyled
  until newline. A slowly arriving prompt may receive no timestamp. A display error stops the
  local CLI operation under its existing Session ownership rules.
- Recognized plain boot and network log lines retain their context across idle periods, with
  up to 128 bytes of previously displayed text for matching. For example, after `DRAM:`,
  `Starting network ...` or `Rebooting...`, the following size, service result or kernel
  message can still receive color even after a long pause. The CLI never redraws earlier
  output. A word or address split by a timed release can remain unstyled. Later complete
  values on the same line remain eligible for color.
- The highlighter assigns non-bold semantic colors to status words, boot headings, field names,
  embedded interface/protocol identifiers, addresses, versions, timestamps, numbers, units, quoted
  values, structural `()`, `[]`, and `{}` delimiters, and recognized shell-prompt components. It
  selects TrueColor, 256-color, or 16-color output from local terminal capabilities. `NO_COLOR`
  disables generated colors, `CLICOLOR_FORCE` can force color for a non-terminal destination, and
  ordinary redirected output remains unstyled.
  Negative phrases such as `can't open`, `No such` and `not started` are red. `No errors found`
  stays neutral. For Linux `ifconfig` and `ip addr` output, the highlighter recognizes complete
  MAC, IPv4 and IPv6 addresses, prefix lengths, network fields and interface flags.
  UTF-8 characters split across reads, repeated carriage returns before a newline (CR CR LF)
  and LF CR line boundaries retain their original bytes and remain eligible for highlighting.
- Remote ANSI/VT takes precedence. Escape-containing output is byte-transparent, including sequences
  split across reads. Persistent SGR attributes and the alternate screen keep the attachment in raw
  presentation; semantic highlighting resumes only after remote state is reset and a safe line
  boundary is reached. Full-screen programs such as `vim` and `htop` are therefore not mixed with
  semantic styling.
  The startup size probe `ESC 7`, `CSI r`, `CSI 999;999 H`, `CSI 6 n`, `ESC 8` is forwarded.
  With the bar active, local margin and cursor corrections keep the probe inside the content area.
  When this exact sequence starts at a fresh line with default attributes outside the alternate
  screen, its cursor restoration allows the first shell prompt to be highlighted immediately.
  Incomplete probes and other cursor-control sequences remain raw until a safe boundary.

Examples:

```powershell
channelterm serial --port COM8
channelterm serial --port COM8 --baud 921600 --parity even --stop-bits 2
channelterm serial --profile board --baud 115200 --highlight=false
channelterm serial --port COM8 --save board
```

Important errors include a missing port, an unknown profile, empty `--save`, unsupported or invalid
serial values, a busy/missing/inaccessible port, an invalid Boolean highlight value, unexpected
positional arguments, raw-console setup failure, and I/O or close errors. Saving happens before the
physical open, so a saved profile may remain after an open failure.

## `setup key` and `ssh key bind`

```text
channelterm setup key [--name NAME] [--import PATH]
channelterm ssh key bind NAME USER@HOST [-p PORT]
```

Setup prints only the public key to standard output. The default name is `ChannelTerm_ed25519`.
First use generates an Ed25519 private key without a passphrase for unattended board logins.
For a passphrase-protected identity, import an encrypted private key: the original encoding,
encryption and source file are preserved. Older encrypted PEM formats can require a local prompt
to derive the public key. Repeated setup prints the same key and restores a missing public half.
An orphaned or mismatched public file, or importing over an existing identity, produces an error.
The identities directory is user-private (Unix 0700 and private files 0600; Windows user-only ACL).
Publication requires a filesystem supporting same-directory hard links, to avoid replacing keys.

Use a short filename of letters, digits, underscores and hyphens for `NAME`. Binding selects
an existing managed key for future logins to that exact account, host and port (default 22).
Ordinary boards require only the default public key on the board. Setup and binding are local
operator commands. Neither changes a board or creates a Session.

## `ssh`

Run `ssh` or `ssh list` to show known targets without logging in or probing boards.
`Open` rows show shared Sessions on the default local Host, their references and optional
labels. `Saved` rows come from local aliases or key bindings without a confirmed open Session. A binding
and an open Session for the same account, host and port share one row. If the Host snapshot
is unavailable, the table shows local entries and omits the active count. Private shells
and login history are excluded.

`KEY` shows the next login's configured key name. An unbound target shows `default` for
`ChannelTerm_ed25519`. Listing does not open a key file, provision credentials or start a Host.
Use [list --transport ssh](#list) for explicit Host selection, filters or JSON.

Supply `USER@HOST` or a saved alias to open an interactive shell on the shared local Host, or add `--private` for
a window-owned connection.

```bash
channelterm ssh [list]
channelterm ssh ALIAS [options]
channelterm ssh USER@HOST [options]
channelterm ssh user@host.example --identity /path/to/private-key --port 2222
```

Use the [terminal menu](#terminal-menu) to name and save a connection. A saved SSH alias selects
the exact stored account, host and port. A conflicting `-p` is rejected. An explicit `--label`
takes precedence over the alias for a new Session.

For a new or reused shared shell, copy the printed `Attach:` command into another terminal.
It includes the assigned Session reference and the full Host URL, which keeps the selection
unambiguous when two Hosts use the same reference. Private shells have no attach command.

New logins select explicit `--identity`/`-i` paths, the destination binding or the managed default,
in that order. Repeated explicit paths are tried in order and duplicates are skipped. Interactive
password login remains available when no default key or binding exists. A selected missing, unreadable,
or malformed key fails rather than silently ignoring a configuration error. Encrypted keys require
an interactive passphrase provider. OpenSSH encrypted keys prompt only if the server accepts their
public key; legacy encrypted PEM keys require unlocking to discover it. Passphrases are requested
after host verification, hidden, retried up to three times, and never saved. Cancellation aborts
setup rather than falling back to another authentication method. Password input is hidden, retried
up to three times (the server may disconnect earlier), and never saved or placed in Session metadata.
Candidates are prepared only when their turn is reached, including legacy encrypted PEM keys.
Server policy and the backend's 64 authentication-method-attempt limit can stop a long candidate list.

SSH, SFTP, and SCP default to `ssh/known_hosts` in the ChannelTerm configuration directory.
Use `--known-hosts PATH` to select a different file. See [SSH settings](configuration.md#ssh-cli-settings).
An unknown key displays its algorithm and SHA256 fingerprint. Only the exact answer `yes` after
trimming surrounding whitespace approves saving it; any other answer rejects it. Verify the
fingerprint through a trusted source before approving. When a server offers multiple raw host keys,
SSH, SFTP, and SCP prefer algorithms recorded for that host in `known_hosts`; the selected key is
still verified. Without a matching `@cert-authority` record, raw keys are preferred over certificates,
including on first connection, so a server offering both can use the normal fingerprint confirmation.
A certificate-only server requires a trusted matching CA and valid certificate.
For a changed raw host key, an interactive terminal shows the address and both fingerprints.
Only `yes` replaces a single exact-address or hashed record for that port and continues setup.
Declining, cancelling, or using redirected input rejects the change. Revoked keys, certificate
errors, wildcard or shared records, and multiple matching records require separate review.
A save failure aborts the connection before password authentication.
Only an actual terminal on stdin enables prompts; redirected input requires an authorized private
key and pretrusted host. There is no password flag/environment variable or insecure host-key bypass.
Ctrl+C, Ctrl+D/Ctrl+Z, or cancellation aborts a prompt and restores terminal mode.
See `ssh --help` for explicit paths, SSH port,
PTY type/dimensions, setup timeout, label, highlighting, and local sharing address options.
`-i` aliases `--identity`; `-p` aliases `--port`. Flags may precede or follow the destination.

The SSH port defaults to 22. A ten-second timeout bounds TCP, handshake/authentication, channel
opening, PTY, and shell requests. Time spent answering trust/password prompts is excluded; caller
cancellation and deadlines remain active. The PTY defaults to `xterm-256color`. Initial dimensions use
`--cols`/`--rows` when supplied, otherwise the owner's output terminal (or input terminal when
output is redirected), with an 80-column by 24-row fallback if size querying is unavailable.
Automatic measurements exclude the connection bar and its blank row when present.
An explicit initial `--rows` is used as given.
Only the foreground `ssh` terminal controls subsequent PTY resizing; secondary `attach` windows
do not send size requests. Explicit dimensions apply initially and remain until the owner's
local size changes, at which point both dimensions follow that terminal. Without a local terminal,
the dimensions stay fixed. Linux/macOS use `SIGWINCH`; Windows queries the visible console window
every 250 ms without consuming keyboard events. Duplicate, zero, invalid, or unavailable local
measurements are ignored. Shutdown cancels the watcher and closes its SSH I/O before joining it.
The command does not read SSH profiles or save credentials into ChannelTerm configuration.
ssh-agent, ssh_config, keyboard-interactive authentication, and arbitrary
SSH exec are not supported. Dedicated file operations use `sftp` or `scp`, described below.
A server offering only keyboard-interactive requires a different client.

SSH and serial windows share the configured Host (initially `127.0.0.1:37099/mcp`). The first
window can start it. `Ctrl+] q` or input EOF detaches the window. `channelterm close SESSION`
closes just that Session on the selected Host. See [local Host management](#local-host-management).
`ssh --private` opens a window-owned shell with no MCP access. When the remote shell exits,
the CLI displays remaining output, including an unterminated last line. A remote status of
zero succeeds without a detach message. Nonzero or missing status, connection failures and
output errors still fail the command. An explicit, nondefault loopback
`--listen` creates a dedicated Host for the lifetime of the opening command. `--private` and
`--listen` are mutually exclusive. See [MCP SSH opening](mcp-tools.md#terminal_open_ssh).

For `ssh`, `--endpoint [PORT]` selects the authenticated local MCP Host. An omitted or bare
flag selects the configured Host. Only that endpoint supports on-demand startup.
`--endpoint 37999` joins an already-running Host at `http://127.0.0.1:37999/mcp`; setup,
terminal I/O and resize use the same Host. Before requesting a login, the CLI authenticates
the local control connection and initializes MCP at the selected URL. A failed check leaves
existing Sessions alone and does not start a board login.
An explicit loopback HTTP URL with a numeric IP, port and path supports custom MCP mounts
and IPv6. Combine `--endpoint` with `-p` to set the board's SSH port independently.
`--endpoint` conflicts with `--private` and `--listen`.

Ctrl+C cancels initial setup; after attachment it is ordinary input to the remote PTY, using
existing attach controls. Remote shell closure/disconnection follows the existing Session read
error path and ends the foreground command with a diagnostic. Terminal raw mode is restored.
There is no dedicated `SESSION_CLOSED` notification; attachment output/event reads end through
existing error handling. There is no automatic reconnect; `--timeout` only bounds setup.
`--keepalive-interval` enables post-setup SSH probes (default 0, disabled). `--keepalive-count`
defaults to 3 and must be positive: each probe waits at most interval times count for a reply,
including a negative reply. Only one probe is outstanding, and the first starts after one interval.
An unanswered probe closes the connection. `--write-timeout` bounds each shell write and resize
(default 0, disabled), including remote flow control; expiry closes the connection without replay.
With a dedicated foreground Host, the terminal handles local escape independently of its remote write worker. `Ctrl+] q`
closes the owned connection and joins that worker even during blocked writes, without a timeout.
At most 256 batches of up to 4 KiB are queued in order. Overflow explicitly closes the connection;
exit discards unsent input and never replays it. File shortcuts wait for earlier queued writes
in their cancellable worker before starting. Secondary attachments keep their existing behavior.
Start a new `ssh` command after a detected disconnection.
A Host can be write-controlled by clients holding its token; keep the token private.

Important errors include invalid destinations/options, missing or malformed keys, unknown/changed
host keys, authentication failure, connection timeout/refusal, rejected PTY/shell requests, and an
occupied sharing address. See the [SSH terminal workflow](../getting-started/ssh-terminal.md).
SSH diagnostics label identity loading, DNS, TCP connection, host-key verification, authentication,
handshake, shell/subsystem setup, transfer, and liveness failures. Cancellation and timeout retain
their underlying error identity. Diagnostics never include entered passwords or passphrases.

## `sftp` and `scp`

Purpose: operate on remote files through a dedicated authenticated SSH connection. These are
ChannelTerm subcommands, not drop-in replacements for the OpenSSH programs' argument syntax.

```bash
channelterm sftp user@host.example ls /tmp
channelterm sftp user@host.example put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@host.example get /tmp/log.txt ./log.txt
channelterm scp user@host.example put ./release /tmp/release --recursive
```

SFTP operations are `put LOCAL REMOTE`, `get REMOTE LOCAL`, `ls [REMOTE]` (default `.`), `stat REMOTE`,
`mkdir REMOTE`, `rename OLD NEW`, `rm REMOTE`, and `rmdir REMOTE`. SCP supports `put` and `get` only,
using the legacy protocol with a remote POSIX `scp` executable. SFTP requires the server's `sftp`
subsystem. There is no local external-program dependency, rsync integration, remote-to-remote copy,
interactive SFTP REPL, or automatic protocol fallback.

Authentication, default identity/trust paths, password prompts, and first-host confirmation are the
same as `ssh`. Options may appear before or after positional arguments; `--` ends flag recognition.
Use `--help` for actual flags. `--recursive` (`-r`) is mandatory for directories and does not enable
recursive deletion. Existing destination directories receive the source basename; otherwise the
destination is the exact new path. Parent directories must exist. Paths are literal: no glob or
`~` expansion. The explicit direction/path arguments avoid ambiguity with Windows drive letters.

Existing destinations fail unless `--overwrite` is set. SFTP rename replacement requires the POSIX
rename extension; unsupported servers return an error without deleting the target. `rm` rejects a
directory observed during validation; `rmdir` accepts only an empty directory. No recursive removal
command is provided. CLI listing rows contain mode, size, RFC3339 modification time, and a quoted name.

For `put`/`get`, an ANSI-capable output terminal displays the same 20-cell ASCII progress format as
serial file transfers: current file, completed-file count, percentage, bytes, average payload speed,
and ETA. Payload updates are limited to five per second per file; file boundaries and completion
always render. Directory percentages and ETA describe the current file, not the whole tree.
Final 100% is withheld until that file finishes; byte progress alone does not promise remote disk
durability. Empty files are included. The display says `Ctrl+C cancels`; cancellation has no extra
confirmation. Failed/cancelled operations end the progress line and report completed files and
partial bytes with destination-recovery guidance. Redirected output has no dynamic progress or ANSI
and keeps the existing completion/error output unless verification is requested. Management
operations have no progress bar.

`--verify=sha256` enables per-file content verification for SFTP/SCP `put`/`get`, including recursive
copies and empty files. The default is `--verify=none`; other algorithms and verification on
management operations are rejected. SFTP hashes the source stream and reopens the closed destination:
uploads read the whole remote file back over SFTP, and downloads reread the local file. It needs no
remote shell or hash utility, but verified uploads require remote read permission. SCP requires a
POSIX shell and `sha256sum` in the remote PATH, checked before transfer. It compares the local digest
with a fixed remote hash command over the same dedicated SSH connection. There is no silent fallback.

Verification prints a `Verifying SHA-256` phase, then `Local SHA-256`, `Remote SHA-256`, and
`Verify: SHA-256 matched` in both terminal and redirected output. A mismatch or unreadable/unhashable
file fails the operation and excludes that file from the completed count. Final 100% also waits for
verification. Hash matching does not guarantee physical disk durability or a snapshot against
concurrent source/destination changes. With `--safe-replace`, the staged file is verified before
rename; a hash match alone does not mean the final rename succeeded. Without staging, a failed
verification leaves the copied destination for inspection.

`--timeout` bounds network setup, excluding interactive input. `--operation-timeout` bounds the
entire operation including prompts; zero (default) leaves it unbounded. Ctrl+C cancels, closes the
file connection, and restores any active prompt. Cancellation or errors can leave partial files.
`--keepalive-interval` and `--keepalive-count` have the same post-setup semantics as `ssh`;
they do not replace the overall operation deadline when an alive server stalls file requests.
`--safe-replace` requires SFTP `put`/`get` with `--overwrite`. It stages each file beside the
destination and replaces that name after copying and closing successfully. Upload requires the
server's POSIX rename extension and fails before staging if unavailable. Download syncs the
temporary file before replacement; local rename guarantees depend on the OS/filesystem.
There is no delete-first fallback, whole-tree transaction, attribute preservation, or remote
disk-durability guarantee. A disconnect can leave a remote temporary file; the error reports its
path. Successful earlier files remain replaced if a later file fails. See the workflow for details.
SCP's remote no-overwrite guard is not atomic against concurrent remote writers. See the
[file-transfer workflow](../getting-started/file-transfer.md#sftp-and-scp-over-ssh) for containment,
symlink, metadata, and interrupted-transfer limits.

No shared Session, MCP listener, discovery record, or stored profile is created. A concurrent
terminal Session remains independent, and these operations are not exposed as new MCP tools.

## `connect`

Purpose: resolve a current native serial target from discovery and open it as a private Session.

```text
channelterm connect TARGET [serial options]
```

`TARGET` must be first and must exactly name a present operating-system serial endpoint, such as
`COM8`, `/dev/ttyUSB0`, or `/dev/cu.usbserial-110`. Windows port matching is case-insensitive; Unix
device paths are case-sensitive. `--port` is rejected because the target already selects the
endpoint. All remaining serial options use `serial` semantics, including profile inheritance,
`--save`, `--wake`, highlighting, and local ownership.

```powershell
channelterm connect COM8 --baud 115200
```

Errors include a missing or flag-first target, a target that is no longer present, a forbidden
`--port` override, and the same configuration/open errors as `serial`. The former `SER-COM8` and
`SER-/DEV/TTYUSB0` device-target forms are not accepted; `SER-N` remains a Session reference.

## `attach`

Join an existing shared serial or SSH Session by reference or opaque ID.

```text
channelterm attach SESSION [--endpoint URL] [--highlight=false]
```

`channelterm list --kind session` shows available Sessions. For example, use `attach SER-1` for
a serial Session and `attach SSH-1` for an SSH shell. Closing the window detaches that client.
An unknown Session reports an error. Flags may also precede the Session reference.

For compatibility, `attach COM8` and `attach /dev/ttyUSB0` still open or reuse a serial connection.
These native-target forms print a migration hint to stderr. Replace `attach` with `serial` and
keep the same port and options, including `--private` if used. A shared open starts or reuses one
background Host at the default endpoint. A custom loopback endpoint must already be running.
Supplying `--save` still runs the profile-save workflow when a Session already exists.

The initial attach read returns recent retained output, then uses private cursors to wait for later
output and activity. New non-empty Agent writes are shown as local `AI` activity blocks; prior
activity and CR/LF-only writes are not rendered. Raw Agent-write previews are limited to 512
rendered bytes and four lines, with control/invalid bytes escaped. Truncation reports the original
byte count; `terminal_read_activity` still returns the complete retained payload. This is a local
display limit, not a write limit or a filter on board output. A `terminal_exec` event renders its original
command in the same `AI` block format while the internal `system` wrapper is hidden by exact output
cursor boundaries. Command output remains raw and visible. During the command's `terminal` lease,
ordinary attachment keys are discarded locally and produce
`[ChannelTerm] Input ignored while an AI command is running. Cancel it from the MCP client.` at most
once; input resumes when the lease is released. For a `file-transfer` lease, attach suppresses only
the Host-recorded raw-output cursor range of ChannelTerm's internal preflight, protocol, payload,
and cleanup work; it neither edits Session raw bytes nor filters marker-shaped board text. The same
rule applies to retained output from a transfer that finished before the attachment joined.
Completion, failure, and cancellation release that presentation range, so later Agent writes keep
their `AI` activity blocks and later ordinary terminal output renders normally. File-transfer
started, completed, failed, and cancelled status lines convert Host event times to the CLI's local
timezone and use `[HH:MM:SS] [ChannelTerm]` prefixes; the in-place progress frame has no timestamp.
External `DEBUG_CLIENT_REPORT` events render separate blocks labelled
`Codex report; not a complete GDB audit`, with bridge ID, sequence, kind, and reported text.
Each preview is limited to 1024 rendered bytes and twelve lines with controls escaped; full
retained text remains in `terminal_session_events`. New attachments replay at most the last twenty
retained reports marked `[history]`, then follow their own event cursor. Raw-output refreshes do
not replay reports. Overwritten live event history produces a notice. Reports remain visible while
the debug lease hides RSP, and never enter Session output or the target input stream.
Before a local status block, attach adds one line ending only when the visible terminal is mid-line,
so an unterminated board prompt cannot join the status text and already-terminated board output does
not accumulate blank lines. This affects only local presentation, never Session raw output. On
Windows Console hosts, raw input enables virtual-terminal input and normalizes queued Esc and Ctrl+C
Console key events to bytes `0x1b` and `0x03`; the original console mode is restored on exit. All
local input is dispatched by mode: in normal attach, `Ctrl+C` is sent to the board; in the file menu
and path prompts it remains local; and during an active shortcut transfer it opens a local
cancellation confirmation rather than writing to the Session. Entering that transfer displays
`[ChannelTerm] Terminal input locked. Ctrl+C to cancel.`; ordinary keys, including Enter, are
discarded before `terminal_write` and produce
`[ChannelTerm] Input ignored during file transfer. Ctrl+C to cancel.` at most once per transfer.
Completion, failure, or cancellation resets that local hint state, so normal input resumes and a
later transfer can show it again. Press `Ctrl+]` for the [terminal menu](#terminal-menu).
Local status output resets the prompt presentation boundary, so later prompts
remain eligible for timestamps and highlighting. `Ctrl+] t` toggles local-only prompt timestamps for
this attachment, off by default; it does not change the shared Session or MCP output. `Ctrl+] f`
opens the Files page. Press `s` or `r` once to choose send or receive without Enter. Invalid keys
and menu `Esc` remain local. Send defaults to POSIX `/tmp/cterm/user-files/<local-basename>` and
receive defaults to local `./<remote-basename>`. During an active shortcut transfer, `Ctrl+C` starts
a new line and prints the untimestamped prompt `[ChannelTerm] Cancel file transfer? [y/N]:`. The
worker pauses at its next safe 8 KiB block boundary while the prompt is pending, and the
`file-transfer` lease remains held so ordinary AI/MCP `terminal_write` calls stay blocked. The
attachment closes its progress redraw gate before printing the prompt, so a concurrent acknowledged
block cannot overwrite the question. Only `y` or `Y` confirms cancellation. Printable answers are
echoed after the prompt's colon even though the terminal is in raw mode. `n`, `N`, Enter, and every
other character print `[ChannelTerm] File transfer resumed` and let the worker continue. After
confirmation, the target restores its TTY, temporary data is removed, the lease is released, and
attach prints one timestamped cancellation result with the last confirmed byte counts and
`Reason: cancelled by user`. After `LEASE_RELEASED`, the Host publishes `FILE_TRANSFER_CANCELLED`
with `reason: user_cancelled`, `lease_released: true`, the transfer ID, and last confirmed progress.
It suppresses the transfer worker's intermediate failure report for this confirmed cancellation.
Residual console input from the confirming Ctrl+C is ignored; normal attachment input resumes
after the transfer ends. This feedback is not
Session output. `Ctrl+] q` does not call `terminal_close`; it leaves this attachment.


During a managed `debug` lease, attachment rendering suppresses the corresponding raw RSP cursor
range. Ordinary input receives the Host's busy error; local escape controls remain available.
Use MCP debug interrupt/stop tools, then wait for verified shell recovery before typing commands.
See [GDB workflow](../getting-started/gdb-debugging.md). Managed GDB control remains MCP-only;
[`gdb-list`](#gdb-list) observes external bridges.

Examples:

```powershell
channelterm serial COM8 --baud 115200 --label board
channelterm attach SER-1
channelterm serial COM8 --private --highlight=false
channelterm attach SER-1 --endpoint http://127.0.0.1:12345/terminal
```

Important errors include a missing Session reference, an offline custom host, a Session not found or
already closed, an invalid target, forbidden target/Session option combinations, host startup
timeout, MCP tool failure, serial configuration failure, and terminal I/O failure.

All Streamable HTTP commands require a Bearer token. ChannelTerm creates and reads the default
per-user token automatically. Set `CHANNELTERM_HTTP_AUTH_TOKEN` for a Host or built-in CLI client
that must use an explicitly supplied token, including a remote endpoint. The value must not contain
whitespace. External clients must send `Authorization: Bearer <token>` themselves. Built-in clients
refuse cross-origin redirects rather than forwarding the credential to another origin.
When a built-in client reports an HTTP `401` during MCP connection setup, it
identifies the endpoint and suggests checking the Bearer token. See
[HTTP 401 troubleshooting](../getting-started/mcp-server.md#troubleshoot-http-401).

## `events`

Purpose: stream structured state events from an existing shared Session without attaching a terminal
or reading terminal output.

```text
channelterm events SESSION [--endpoint URL] [--max-events N]
```

The command writes one JSON event per line to standard output. It first returns retained events,
then waits for later events with a private event cursor until interrupted. `--endpoint` uses the configured Host
(initially `http://127.0.0.1:37099/mcp`). `--max-events` defaults to 128 and must be positive. An overflow
marker line with `dropped: true` means the observer fell behind the bounded event retention window;
continue from its `next` cursor.

```powershell
channelterm events SER-1
```

Events carry Session, file-transfer, terminal-command, and debug lifecycle state. They never include terminal bytes and do not
change `attach`, `terminal_read`, or another observer's cursor.

## `file`

Purpose: stream one regular file or directory through an existing shared Session. Files retain
end-to-end SHA-256 verification; directories use a standard tar stream and staged extraction.

```text
channelterm file send LOCAL_PATH [REMOTE_PATH] [--session SESSION] [--endpoint URL]
channelterm file receive REMOTE_PATH LOCAL_PATH [--session SESSION] [--endpoint URL]
```

`--session` accepts a short reference such as `SER-1` or an opaque Session ID. It may be omitted
only when the selected Host has exactly one open Session. No open Session is an error; multiple open
Sessions require an explicit selection. `--endpoint` uses the configured Host (initially `http://127.0.0.1:37099/mcp`). When
`file send` omits `REMOTE_PATH`, its command-oriented default is
`/tmp/cterm/mcp-files/<local-basename>`. An explicit remote path remains authoritative.

The command requires no AI client. It joins an already-open host-owned Session, acquires a temporary
`file-transfer` lease, and leaves the Session open afterward. It does not open a Serial Transport or
start a Host itself. The default `serial PORT` workflow starts the local Host when needed.

Both directions use acknowledged 8 KiB chunks and display confirmed progress on one refreshed line.
The 20-cell ASCII progress bar includes percentage, transferred and total sizes, speed, and ETA. A
successful regular-file transfer finishes with `Local SHA-256`, `Remote SHA-256`, `Verify`, and
`Saved`; cancellation and failure instead finish the progress line and report the last confirmed
byte count.

While the transfer lease is active, other ChannelTerm writers fail immediately. `Ctrl+C` in a
bundled attachment opens a default-No confirmation; only `y` or `Y` cancels. Cancellation waits for
a safe block boundary, restores the target TTY, removes temporary transfer data, and releases the
lease before publishing its final result. If bounded recovery cannot restore a usable protocol
state, ChannelTerm closes the Host Session and the endpoint must be reopened. Exact recovery timing
and failure behavior are documented in the
[file-transfer workflow](../getting-started/file-transfer.md#protocol-and-concurrency-limits).

The remote shell must provide `mkdir`, `stty`, `dd`, `wc`, `sha256sum`, and `sleep`; directory transfer
additionally requires `tar`. The input line must be empty, including any recalled history command.
See the [file-transfer preconditions](../getting-started/file-transfer.md#preconditions) for minimal
BusyBox compatibility and clearing pending input. A transfer uses one non-interactive child shell.
Bash removes only the bootstrap's matching history entry; another POSIX shell may retain one
recognizable bootstrap entry. Startup and cancellation recovery are bounded as described in the
[file-transfer workflow](../getting-started/file-transfer.md).

File-transfer events use the same path fields in both directions: `source_path` is the source
location, `requested_path` is the user- or Agent-requested destination before collision handling,
and `resolved_path` is the final destination actually saved. For send, the source is local and the
destination is on the board; for receive, the source is on the board and the destination is local. A
completed transfer includes all three fields plus boolean `renamed`; consumers must use
`resolved_path` for later operations on the saved file. The former `local_path` and `remote_path`
fields are removed without compatibility aliases. Regular-file completion also includes `sha256`;
directory completion omits a directory digest.

Regular files use byte-count and SHA-256 verification. Directories use staged tar archives; local
extraction rejects absolute or parent-traversal paths, links, devices, FIFOs, sockets, and other
special entries. ChannelTerm commits a staged destination only after complete transfer and
successful extraction. Directory completion represents verified tar-stream transfer, not a stable
directory content hash.

Shared attachments observe structured progress while suppressing local rendering of ChannelTerm's
internal commands, markers, and payload bytes. They continue advancing independent raw-output
cursors, and ordinary Session output remains unchanged. Rendering resumes from the current cursor
after completion, failure, or cancellation without replaying the suppressed protocol range.

Before a send, ChannelTerm creates a missing remote parent hierarchy with `mkdir -p`; an existing
hierarchy is reused. Failure to create it stops before payload transmission. Send and receive do not
silently overwrite. If a requested remote or local destination exists, the first free `_1`, `_2`,
and later sibling is selected, preserving simple and compound extensions and dotfiles. A receive
refuses to install if another process creates that selected local path during transfer. These are
deliberate write-capable operations; confirm the paths and use only a trusted Session Host. The file
command does not change the Host's loopback listener default or add authentication.

The shell must remain idle with respect to non-ChannelTerm output, but other ChannelTerm writers are
blocked by the Host lease during transfer and receive `Session SER-1 is locked by file-transfer`
-style errors. Independent Session readers continue to work. A receive exposes raw file bytes to
those readers because Session output remains unmodified.

An attached CLI remains connected for reads during a shortcut transfer. Ordinary keyboard input is
discarded locally until the lease is released; independent MCP writers receive the normal busy
error.

Examples:

```powershell
channelterm file send firmware.bin /tmp/firmware.bin
channelterm file send firmware.bin --session SER-1
channelterm file send firmware.bin /tmp/firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
```

Important errors include an offline Host, no or ambiguous open Session, an existing lease,
missing/non-regular local source, invalid remote path, missing or incompatible board commands,
unavailable remote `tar`, unsupported symlinks/special entries, unsafe tar paths, remote
open/read/write failure, Session cursor overwrite, local I/O failure, size mismatch, SHA-256
mismatch, and cancellation. See the focused
[file-transfer workflow](../getting-started/file-transfer.md) for protocol and recovery constraints.

## `list`

Use `cterm list -i` or `cterm list --interactive` to manage live Sessions on the
configured local Host. Supply `--endpoint ADDRESS` for another managed local Host.
The alternate screen refreshes every second. Up/Down selects, Enter attaches,
`Ctrl+] q` returns to the list, `k` toggles Keep, `x` reviews close for everyone,
`y` confirms, `n` cancels, `r` refreshes and `q` exits. The list itself never starts
a Host. Use a terminal of at least 48 columns and 8 rows. Interactive mode accepts
`--transport` and `--kind session` but cannot be combined with static output options.

If Enter shows `Upgrade and restart Host after sessions end.`, the CLI cannot
verify the Host's identity for attachment. Finish active work before upgrading and restarting it,
then reopen `cterm list -i`. Restarting the Host disconnects its Sessions.

The default listing combines local serial discovery, saved profiles, and an optional MCP Session snapshot
without opening a port or changing configuration.

```text
channelterm list [--transport NAME] [--kind KIND] [options]
```

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--transport` | all | Comma-separated names; unsupported names match no local source. |
| `--kind` | all | Comma-separated `device`, `profile`, or `session`; unknown kinds are errors. |
| `--endpoint` | Configured Host (initially `http://127.0.0.1:37099/mcp`) | MCP HTTP source for active Sessions. |
| `--config` | default path | Existing TOML file used for profile rows. It is never created by `list`. |
| `--json` | false | Emit one indented JSON result object with all available fields. |
| `--long`, `-l` | false | Add opaque Session IDs to the text table. It does not change JSON. |
| `--no-mcp` | false | Skip the MCP query and report MCP state as `disabled`. |
| `--help`, `-h` | false | Print command help. |

If MCP is unreachable, the command reports it as `offline` but still returns local devices and
profiles. An active Host lease is displayed in the Session row's occupancy as
`locked by file-transfer` (or its lease type). Local target/profile rows and a Session from a local
loopback host are merged when they describe the same endpoint. A remote host's Session is not merged
with a similarly named local port.

The compact table shows `TARGET`, `KIND`, `STATE`, `OCCUPANCY`, `SESSION`, and `LABEL`. `TARGET` is
directly usable with `connect` or target-based `attach`; `SESSION` contains a short reference such
as `SER-1` when one exists. Long output also shows transport, opaque Session ID, and source.

The JSON object has `mcp` and `items` fields. Each item reports `kind`, `transport`, `target`,
`state`, `occupancy`, `source`, and optional reference, Session, and label fields. For device and
profile rows, `reference` is now the same native endpoint as `target`; it is no longer a generated
`SER-<port>` value. Treat JSON fields as the script-oriented output; the compact table is
presentation-oriented.

With SSH as the only transport filter, `channelterm list --transport ssh` shows two columns,
`SSH TARGET` and `KEY`. Each exact account, host and port appears once, combining shared SSH
Sessions on the selected Host with local `[ssh.aliases]` and `[ssh.bindings]` destinations.
The key name is the local choice for the next login: the bound name or `ChannelTerm_ed25519`.
The command reads no key files. A password or explicit `-i` used for a previous login does
not change that choice. Private Sessions and login history are outside the inventory.

Use `--kind session` for shared Sessions, `--kind profile` for saved bindings, or `--no-mcp`
to list bindings offline. Add `--long` to see Session references alongside keys. In SSH-only
JSON, `ssh_key` carries the same name. When a Session also has a binding, the combined row
retains its Session fields. With a remote `--endpoint`, key names still describe the local
configuration selected by `--config`.

If individual [SSH bindings](configuration.md#ssh-cli-settings) are invalid, the SSH-only
view prints the usable rows (including in JSON), reports the configuration error and exits
unsuccessfully. The configuration file is unchanged.

Examples:

```powershell
channelterm list
channelterm list --kind device --transport serial --no-mcp
channelterm list --kind session --long
channelterm list --json
```

Important errors include an unknown kind, unexpected positional argument, serial enumeration
failure, invalid configuration, and local source failure. MCP unavailability by itself is not a
command failure.

## `mcp`

Purpose: start a long-running MCP server and own its Session Manager and Device Registry for the
process lifetime.

```text
channelterm mcp --transport stdio --shared [--endpoint ADDRESS]
channelterm mcp [--transport stdio|http] [--listen ADDRESS] [--path PATH] [--connection-policy ask|auto|deny]
```

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--shared` | off | Forward stdio calls to a running local HTTP Host. [host_start](mcp-tools.md#host_start) requires approval for each launch. Only `--endpoint` and `--transport stdio` can accompany it. |
| `--transport` | `stdio` | `stdio` or `http`. |
| `--listen` | `127.0.0.1:37099` | TCP listen address used only in HTTP mode. |
| `--path` | `/mcp` | Literal HTTP path starting with `/`. Avoid the reserved control route. Wildcards, braces, query strings, fragments, malformed escapes, repeated slashes and dot segments are rejected. |
| `--connection-policy` | configuration, then `ask` | Explicit `ask`, `auto`, or `deny` override. |

Outside shared proxy mode, startup loads or creates `config.toml` and `state.json`, starts serial discovery, registers tools,
and serves until shutdown, automatic idle exit or client/process termination. Stdio writes no status text to
stdout. HTTP writes its effective endpoint to stderr and warns when the bound address is not
loopback. HTTP requires the configured Bearer token. See [idle expiry after detach](#local-host-management).
Use `channelterm mcp --stop` to stop it.

```powershell
channelterm mcp
channelterm mcp --transport http
channelterm mcp --transport http --listen 127.0.0.1:12345 --path /terminal
```

Important errors include an unsupported transport, path without a leading slash, invalid connection
policy, invalid configuration or state, initial discovery failure, listen failure, and protocol
serving failure. Normal client EOF and process cancellation are normal shutdowns.


## `gdb-list`

`channelterm gdb-list` queries all unfinished external GDB/RSP bridges in one existing MCP HTTP
Host. It defaults to the usual local Host endpoint; `--endpoint URL` selects another Host using
the existing HTTP Bearer authentication. It does not start a Host, scan OS ports, query other
processes or stdio-only Hosts, or enumerate managed GDB/MI operations and independent gdbservers.

The default table shows `PORT`, `ADDRESS`, `SESSION`, `TARGET`, `STATE`, and the full `BRIDGE` ID.
The address is the actual bound TCP endpoint, including explicit or OS-selected ports outside the
preferred pool. The data and control sockets share one bridge row. Results are sorted by numeric
port, then address and bridge ID. Table metadata escapes control characters; JSON preserves values.

`--json` writes one object with `endpoint` and a `bridges` array. Each entry contains `bridge_id`,
opaque `session_id`, short `session_ref`, serial `target`, `address`, numeric `port`, `state`,
`expires_at`, and `auto_keepalive`. The latter two describe the management heartbeat and recent
helper liveness, not proof of target readiness. Session metadata can be empty during concurrent
removal (shown as `-` in the table). No owner, connection token, fingerprint, or descriptor is returned.

`listening`, `connected`, `disconnected`, and `recovering` bridges remain listed until finalization.
`closed`, `failed`, and `restored` records are excluded: their addresses are historical. This is a
snapshot, not a guarantee that a port remains bound after the query. Reads neither renew leases
nor send target bytes; cancelling the query leaves bridge lifetimes unchanged. Listed addresses
still require the authenticated [`rsp-client`](#rsp-client) helper, not a raw GDB TCP connection.

```powershell
channelterm gdb-list
channelterm gdb-list --json
channelterm gdb-list --endpoint http://127.0.0.1:37099/mcp
```

An empty inventory exits successfully with `No active external GDB bridges.` or `bridges: []` in
JSON. Connection/authentication failures and an older Host without `debug_bridge_list` return an
error and exit status 1, without a success inventory. The query has a ten-second deadline;
`Ctrl+C` cancels it. Check the endpoint, Host version, and existing authentication setup on failure;
do not collect credentials in diagnostics. See the [workflow](../getting-started/gdb-debugging.md#inspect-bridge-ports).

## `rsp-client`

`channelterm rsp-client --connection FILE` is a binary stdio adapter for an independently launched
GDB: `target remote | channelterm rsp-client --connection FILE`. It authenticates the TLS/TCP
endpoint from `debug_bridge_start` and then forwards bytes unchanged. It does not start/control
GDB or prepare a target. It answers authenticated challenges on a separate TLS control connection
on the same bridge port, allowing the Host to renew both leases while RSP is idle. The descriptor
format is unchanged; use matching current Host/helper versions. No raw RSP endpoint is exposed by
this command. Consult `channelterm rsp-client --help` for current options.

FILE contains exactly the returned `connection` JSON object (`address`, `fingerprint`, `token`),
not the whole MCP result. It must be a regular file of at most 4096 bytes; on Unix it must have no
group/other permissions. On Windows protect it with the account's ACL. No environment variable or
command-line token is used. TLS certificate pinning happens before the secret is transmitted.
Normal stdout contains only remote bytes; errors go through the normal CLI error/exit path. EOF,
connection failure, or process cancellation ends the helper. It never reports shell restoration.
GDB owns the pipe/helper lifetime. EOF or control loss stops automatic keepalive; management must
explicitly restore or close the bridge. Manual renewal remains necessary before connection, during
post-disconnect recovery, or with legacy helpers. All bridges have a 24-hour maximum lifetime. See the [workflow](../getting-started/gdb-debugging.md#external-gdb-over-a-prepared-serial-session).
