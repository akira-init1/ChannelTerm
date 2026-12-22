# MCP Server

Persistent local HTTP Hosts, including those started automatically, advertise their actual
bound addresses for [local management](../reference/cli.md#local-host-management).
`cterm close SSH-1 --endpoint 37999` ends one shared shell. `cterm mcp --stop --endpoint 37999`
ends the whole Host. A blank final confirmation cancels the request. Temporary attachment-owned
Hosts and foreground SSH listeners exit with their owner. Stdio exits with its client.

Use `cterm mcp start` to run a detached Host. Inspect it with `cterm mcp status` or
`cterm mcp doctor`. For other addresses and shutdown see [local Host management](../reference/cli.md#local-host-management).

Check a local HTTP Host with `cterm list --kind session --endpoint 37999`.
For custom paths, use the [full Host URL](../reference/cli.md#selecting-an-mcp-host).

ChannelTerm exposes terminal tools over MCP stdio and Streamable HTTP. Use the default HTTP
endpoint `http://127.0.0.1:37099/mcp` to work with the SSH and serial Sessions opened from your
terminal windows. On the loopback HTTP Host, [`terminal_open_ssh`](../reference/mcp-tools.md#terminal_open_ssh)
can open a trusted board directly. Use [`terminal_list_ssh_targets`](../reference/mcp-tools.md#terminal_list_ssh_targets) to find a board by its account, address or configured key name. See [shared Sessions](shared-session.md) for a mixed SSH
and serial example and the difference between detaching and closing a Session.

For short bootloader windows, use the Host-side U-Boot operation and
[diagnostic export workflow](serial-terminal.md#enter-u-boot-and-export-evidence). Keep the owning
Host alive while downloading archives. These tools use the existing authenticated MCP connection;
they do not open a separate logs service. Check `isError` before consuming tool results, including
structured partial evidence on failure.

## Configure supported MCP clients

To add ChannelTerm to installed or already configured Codex, Claude Code, OpenCode, and Zoo Code
clients, run:

```powershell
channelterm init --mcp
```

The command offers HTTP, independent stdio or shared stdio and defaults to HTTP when you press Enter. HTTP installs the
configured endpoint (initially `http://127.0.0.1:37099/mcp`) with its Bearer credential. Independent stdio installs an entry
that starts `channelterm mcp`. The command preserves other entries, leaves an existing `channelterm`
entry unchanged, and writes configuration atomically.

### Shared stdio

Select `3` during `cterm init --mcp` and reload the client. If the existing registration uses
another mode, use a different name or deliberately replace it in the client. The entry runs
`channelterm mcp --transport stdio --shared`. No token is copied into this entry.
Tool discovery stays local. Earlier shared stdio builds could launch the Host
on the first tool call. Now ordinary calls only use a running Host.

1. If the Agent reports `host_offline`, ask it to call [`host_start`](../reference/mcp-tools.md#host_start)
   when you want to start the default Host. Review the address and approve once in the MCP client.
2. If the client cannot show the form, run `cterm mcp start` yourself for a
   persistent Host or open a shared serial or SSH terminal for on-demand use.
   A custom loopback endpoint must already be running.
3. Ask the Agent to list Sessions again and verify the target. After shutdown
   or idle expiry, another launch requires fresh approval.

If you see `host_incompatible`, the Host is running but cannot confirm its identity
on MCP requests. This happens with a v0.5.0 Host. Check `cterm mcp status` and
finish active work before stopping the old Host. Stopping it disconnects its Sessions.
Upgrade the Host and the client's shared stdio command to the same version, restart
the Host and reload the client. Ask the Agent to list Sessions again.
Independent stdio remains available via choice `2`.

Shared Sessions follow [idle expiry](../reference/cli.md#local-host-management)
even while the proxy is running. With the default zero delay, enable Keep before
leaving the last terminal. Otherwise the Host can interrupt an active Agent call
without warning when the operator closes the window. For example, if you open
a serial terminal and the Agent opens a separate SSH Session on the same
on-demand Host, closing your window releases the serial port. The SSH Session
keeps its own 300-second idle limit. An empty Host started by the proxy also
gets this initial limit. Use `cterm mcp config set agent-idle-timeout 600`
before launch for ten minutes. Once a terminal joins, its exit follows
`idle-timeout` (default zero).
After an automatic idle exit or restart,
call `terminal_list_sessions` and verify the target again. Calls are never replayed.
If the result of a write is uncertain, inspect the target before deciding whether to retry.
Use `cterm mcp doctor` to check a running Host without starting one.

### Register more than one local Host

One Host supports [concurrent work on multiple boards](shared-session.md). Use separate
Hosts to keep project Sessions in different lists and stop them independently. Hosts
running under the same account can share configuration and credentials. Different
listening ports alone do not restrict which boards a client may access.

With the default Host on `37099`, start a second Host in a separate terminal and leave it running:

```powershell
cterm mcp --transport http --listen 127.0.0.1:37999
```

Use `--endpoint 37999` when [opening a connection](../reference/cli.md#selecting-an-mcp-host) on the second Host.
In another window run the two registrations, choosing HTTP each time. Restart the client
or reload its MCP configuration.

```powershell
cterm init --mcp --name imx6ull --endpoint 37099
cterm init --mcp --name rk3588 --endpoint 37999
```

The names are `channelterm_imx6ull` and `channelterm_rk3588`. If you already registered the
default HTTP endpoint as `channelterm`, you can keep it and run only the second command.
Registration does not start a Host. Install the Skills once per client. Use the
[init options](../reference/cli.md#init) to review names, address restrictions and conflicts.

For each board, use authorized inventory queries to match the requested serial port or
SSH destination to one live Session. If the user specifies a Host, check only that Host
for the board. For isolated debugging, verify that each project uses a distinct Host.
A saved profile, label or registration name alone cannot identify a board. Ask if the
match is ambiguous or incomplete. For example, if both Hosts show `SER-1` and the request
gives only that reference, ask which Host to use before reading either terminal.
Keep each connection and full Session ID together. Verify the device and transport before
reading output, then label each board's logs with its Host and Session.
A serial alias alone cannot identify an SSH destination. If the SSH address is missing,
ask for it without reading another shell. Recheck after restart. If the chosen Host goes offline, stop.
Confirm a reachable URL before handing off to the CLI. Never derive a port from a name.

To print every supported client's configuration without modifying client files, run:

```powershell
channelterm init --mcp-show
```

This command presents the same transport prompt and also defaults to HTTP. The HTTP examples
contain the actual per-user Bearer credential, so they can be pasted directly into Codex, Claude
Code, OpenCode, or Zoo Code. Do not share, log, or commit HTTP output. Selecting HTTP creates
`http-auth-token` on first use when necessary. Append `codex`, `claude`, `opencode`, or `zoo` to
display only one client's selected configuration.

## Install the bundled Agent Skill

The repository includes these independently installable Agent Skills-compatible workflows:

| Skill | Purpose |
| --- | --- |
| [`cterm-serial-debug`](../../.agents/skills/cterm-serial-debug/SKILL.md) | Shared MCU and embedded-Linux serial diagnosis through MCP. |
| [`cterm-file-transfer`](../../.agents/skills/cterm-file-transfer/SKILL.md) | Choose shared serial transfer, SFTP, or SCP; copy files and verify results using the CLI, with optional MCP observation for serial transfers. |
| [`cterm-ssh-debug`](../../.agents/skills/cterm-ssh-debug/SKILL.md) | Find an SSH target, open or reuse a shared shell on its Host, and diagnose it through MCP. |
| [`cterm-gdb-debug`](../../.agents/skills/cterm-gdb-debug/SKILL.md) | Check Linux targets and symbols, then choose managed GDB, a serial RSP bridge, interactive SSH GDB, or external SSH/TCP gdbserver debugging. |
| [`cterm-kernel-debug`](../../.agents/skills/cterm-kernel-debug/SKILL.md) | Diagnose Linux boot, driver, device tree, hang and memory issues. Analyze saved logs and dumps offline with matching build files. |

They recognize `cterm` as an alias for ChannelTerm. File transfer requires CLI access to the local
files; installing the Skill does not add an MCP upload tool. The serial skill reserves
`terminal_exec` for a known idle Bash prompt and uses raw writes for bare MCUs.
The SSH skill uses [`terminal_open_ssh`](../reference/mcp-tools.md#terminal_open_ssh) on an
authenticated loopback HTTP Host. For a password, key passphrase, or server fingerprint
confirmation, run the suggested `channelterm ssh` command in a local terminal. The agent can then
reuse the shell on the same Host. Keep credentials out of chat.
The GDB skill requires the tools for its selected path: external local GDB needs process execution
in addition to MCP, while remote interactive GDB can use an existing shared SSH shell. It does not
turn the serial-only RSP bridge into an SSH or general TCP backend.

For example, ask `$cterm-kernel-debug` to check a saved serial log against a board build directory
and explain why a driver failed to probe. Offline analysis requires no Host. The optional
[local inventory](../../.agents/skills/cterm-kernel-debug/references/environment.md) uses Python
3.9+ with the standard library. The agent can also locate artifacts manually. Authorized live
collection uses existing terminal and CLI transfer workflows. No new MCP tools are installed.

Starting with v0.2.0, download `channelterm_skills_VERSION.zip` and `SHA256SUMS` from the same
[GitHub Release](https://github.com/akira-init1/ChannelTerm/releases). Verify the ZIP against its
entry in `SHA256SUMS`, then extract it. The archive contains the project `LICENSE` and the complete
skill directories at its root. Available skills depend on the release; older archives may contain
only `cterm-serial-debug`. The serial skill illustrates the basic layout:

```text
LICENSE
cterm-serial-debug/
|-- SKILL.md
`-- agents/
    `-- openai.yaml
```

The portable workflow lives in `SKILL.md`. If an agent supports Agent Skills, copy the complete
extracted directory for each wanted skill into that client's documented user-level or project-level
Skill directory, then restart or reload the client. Keep `agents/`, `references/` and `scripts/` when present.

Codex discovers the source checkout's `.agents/skills/` directly. When testing edits in
this repository, select the project copy if the same Skill is also installed for your user.
The examples below use `cterm-serial-debug`; substitute
`cterm-file-transfer`, `cterm-ssh-debug`, `cterm-gdb-debug`, or `cterm-kernel-debug` as needed:

| Client | Skill directory | Direct use |
| ------ | --------------- | ---------- |
| Codex | `~/.agents/skills/cterm-serial-debug` | `$cterm-serial-debug` |
| Claude Code | `~/.claude/skills/cterm-serial-debug` | `/cterm-serial-debug` |
| OpenCode | `~/.config/opencode/skills/cterm-serial-debug` | Ask the agent to use `cterm-serial-debug`; it loads the native `skill` tool |

OpenCode also discovers Claude-compatible `~/.claude/skills` and agent-compatible
`~/.agents/skills` directories. For any other Agent Skills-compatible client, follow that client's
documented discovery locations and invocation syntax.

The optional `agents/openai.yaml` file supplies OpenAI-specific display, invocation, and MCP
dependency metadata. It is not part of the portable Agent Skills contract, and Claude Code and
OpenCode do not require matching vendor YAML files; they discover the name, description, and
workflow from `SKILL.md`.

`channelterm init --mcp` configures supported MCP clients but does not install the Skill. Installing
the Skill adds workflow guidance; it does not install ChannelTerm or configure the MCP connection.

### Project records for Agent Skills

The Skills guide the agent to save records under the selected local project's `.cterm/` directory.
Explicit paths take precedence. Running the CLI directly keeps its existing path defaults.

| Task | Default project directory | Contents |
| --- | --- | --- |
| User-space debugging | `.cterm/debug/gdb/<time>/` | Selected traces, symbols referenced by path and a run record |
| Kernel diagnosis | `.cterm/debug/kernel/<time>/` | Incident logs, build references and a run record |
| Standalone upload | `.cterm/transfer/upload/<time>/` | A transfer record only. The original file is sent directly. |
| Standalone download | `.cterm/transfer/download/<time>/` | Downloaded files and a transfer record |

Each saved run or transfer batch uses one new directory per target, with local time such as
`20261221-163000`. Same-second collisions get `-01`, `-02` and so on. The agent records the
target and timestamp with UTC offset in `manifest.json`. Serial, SSH and transfer steps inside
a debugging task share its directory and record. The agent leaves previous runs in place.

Keep records private and out of version control. This repository ignores both subtrees.
Check exclusions and permissions in other projects. Keep credentials, debugger connection
descriptors and memory dumps outside project records. See the
[transfer recording workflow](../../.agents/skills/cterm-file-transfer/SKILL.md#project-transfer-records).

## Stdio

```powershell
channelterm mcp
```

`stdio` is the default transport. Standard output is reserved for MCP JSON-RPC, so the absence of
startup text is normal. An MCP client should start the process and communicate over its standard
streams. When the process ends, its Manager closes remaining Sessions.

## Automatic startup

On a workstation, shared stdio can request a one-time approved launch. To start an installed Host
at login, run `cterm mcp autostart enable` and check `cterm mcp autostart status`.
At the next login, verify it with `cterm mcp doctor`. Use `cterm mcp autostart disable`
to undo registration. Review [boot permissions and platform limits](../reference/cli.md#host-autostart)
for unattended use.

## Streamable HTTP

```powershell
channelterm mcp --transport http
```

The [configured endpoint](../reference/configuration.md#automatic-host-lifetime) initially defaults to `http://127.0.0.1:37099/mcp`. Readiness is confirmed by the startup line
written to standard error:

```text
MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp
```

Silence after that line is normal. Stop the server with the process cancellation signal, normally
`Ctrl+C` from a processed console. HTTP shutdown has a five-second graceful timeout; process cleanup
then closes Manager-owned Sessions and the Device Registry.

The Host requires `Authorization: Bearer <token>` on every HTTP request. On first use, ChannelTerm
creates an owner-readable token named `http-auth-token` in its platform user configuration
directory. Built-in commands such as `attach`, `list`, `events`, and `file` read it automatically.
For an external MCP client, configure the same header using the client's secret/header mechanism.
For a remote Host or an explicit secret manager, set `CHANNELTERM_HTTP_AUTH_TOKEN` to the same value
for both Host and client instead of copying the default local token file. Built-in clients refuse
cross-origin HTTP redirects so the credential cannot be forwarded to a different endpoint.

Customize the listener and endpoint path with:

```powershell
channelterm mcp --transport http --listen 127.0.0.1:12345 --path /terminal
```

The path must begin with `/`. Shared `serial` and `ssh` connections can start a background Host
automatically at the default local endpoint. To use a different Host, start it first and select
it with `--endpoint`. A command such as `cterm attach SSH-1` needs a live Session on that Host.

Closing the first shared window or pressing `Ctrl+] q` leaves the background Host and its Sessions
running. Only temporary Hosts owned by an attachment send `X-ChannelTerm-Host-Lifetime: attachment`
on authenticated responses. Clients use this header to warn that the Host and its Sessions will
stop when the owner exits. See [Session and Host lifetimes](shared-session.md#lifecycle-boundary)
for private connections and dedicated SSH listeners.

### Troubleshoot HTTP 401

An HTTP `401 Unauthorized` during MCP initialization means the HTTP request was
rejected before any terminal tool ran. Check the MCP connection first, even if
you were trying to reach a board over SSH.

1. Verify the selected Host, port and path. With multiple Hosts, check the URL
   for the affected registration. A proxy can also return a 401.
2. Check that the client sends `Authorization: Bearer <token>` for that endpoint.
   ChannelTerm uses a nonempty `CHANNELTERM_HTTP_AUTH_TOKEN` in preference to
   the per-user `http-auth-token` file. The running Host and client may have
   started with different environments or user accounts.
3. Correct the client credential for the intended Host, reload the client's MCP
   configuration and reconnect. Keep tokens, headers and `cterm init --mcp-show`
   output out of logs and chat.

Some clients hide the response body. If the agent sees only an unavailable tool,
check the client's connection diagnostics for the actual HTTP status. A connection
refusal or timeout alone does not establish a token problem. An SSH login error
after connecting to MCP is a [separate authentication step](ssh-terminal.md).

### Listen on a LAN

The HTTP Host can accept clients from a trusted LAN. Prefer binding the Host's specific LAN address
instead of every interface. For a machine whose LAN address is `192.168.1.20`, run:

```powershell
channelterm mcp --transport http --listen 192.168.1.20:37099
```

Configure clients with `http://192.168.1.20:37099/mcp`. To listen on every IPv4 interface, use
`--listen 0.0.0.0:37099`; `0.0.0.0` is only a bind address, so clients must still use the Host's
reachable LAN address. Allow the selected TCP port through the Host firewall only for trusted source
networks, and provide the same Bearer token to remote clients through their secret or header
configuration. ChannelTerm does not provide TLS, so use TLS termination and separate network access
controls before traffic crosses an untrusted network.

## Execute Bash commands without shell history

At a known idle Bash prompt, an AI should use `terminal_exec` rather than `terminal_write` for an
ordinary non-interactive command:

```json
{"session_id":"SER-1","command":"uname -a","timeout_ms":30000}
```

ChannelTerm runs the command in an isolated non-interactive Bash child, automatically owns and
renews a temporary writer lease, and returns the exit code plus the exact raw-output cursor range.
The parent Bash removes ChannelTerm's bootstrap from its current history, so neither the command nor
the bootstrap appears under the Up arrow. A bundled `attach` client displays the original command
once in its local `AI` block and continues showing the real device output. Human input is ignored
locally while the command lease is active and resumes after release.

Use one compound command when steps share a directory or environment, for example
`cd /tmp && sha256sum app.bin`. Each call uses a new child, so `cd` and `export` do not persist into
the human shell or the next call. The tool rejects a partial line already entered by a human or AI,
but no generic serial protocol can prove that an arbitrary device is at a shell prompt. Do not call
it while a foreground process owns the terminal. Use `terminal_write` for raw keys, interactive
programs, password prompts, and non-shell devices; those raw bytes retain the target's normal
history behavior.

The default command timeout is 30 seconds. Timeout or MCP cancellation sends Ctrl+C and waits for
the wrapper to restore terminal echo. A failed recovery closes the Session rather than allowing new
writes into an unknown TTY state. Commands are retained in structured events for the observable `AI`
block, so never place passwords or tokens in the command text.

## Discovery and policy

At startup, the MCP process loads or creates `config.toml` and `state.json`, performs an initial
device scan, and then scans periodically. The initial scan establishes a presence baseline without
emitting `appeared` events. Discovery never opens a port or creates a Session.

The discovery decision policy is `ask`, `auto`, or `deny`. `--connection-policy` overrides the
configuration value; an omitted value defaults to `ask`. The policy only tells an MCP client what to
do after discovery. It does not itself prompt, connect, or block a user-requested open.

## Waiting for a file transfer

The MCP tool surface does not accept client-side file payloads. When an automation client also has
permission to run the local ChannelTerm CLI, it can use `channelterm file send LOCAL_PATH` without a
remote destination; ChannelTerm classifies that send under `/tmp/cterm/mcp-files/<local-basename>`.
It creates the hierarchy when absent and reuses it when present. Human sends from the `Ctrl+] f`
attachment menu instead default to `/tmp/cterm/user-files/<local-basename>`.

An AI client must not use `terminal_wait` as its file-transfer completion signal. That tool waits
only for raw terminal bytes, and a user cancellation may restore the target TTY without producing
another prompt. Capture the `next` cursor from `terminal_session_events` before the transfer, obtain
`transfer_id` from its `FILE_TRANSFER_STARTED` event or active lease, then call
`terminal_wait_file_transfer` with both. It ignores other transfers and returns a structured
`completed`, `cancelled`, or `failed` state only after the matching file-transfer lease is released.
The returned `lease_released: true` means the next ordinary Session command will not race this
transfer's lease. A cancelled result includes the retained byte counts and `reason: user_cancelled`
in its event metadata.

## Network security

The default listener is loopback-only, and HTTP requests require a Bearer token. Authentication does
not provide per-tool authorization, TLS, user identity, revocation, or protection from a malicious
process running as the same operating-system user and able to read that user's token. The same
Bearer credential authorizes `terminal_exec`; history isolation is not a security boundary and does
not reduce the command's authority on the connected device. Command text is retained in Session
events for attached observers, so credentials and other secrets must use an appropriate interactive
or device-specific input path instead of command arguments. Binding a non-loopback address still
prints a warning. Use TLS termination and separate network access controls; do not expose the
endpoint directly to an untrusted network.

On cancellation, the HTTP entry point stops accepting new requests, waits up to five seconds for
active handlers, and waits for that shutdown operation to finish before Manager cleanup begins.
Manager shutdown rejects new Session registration and waits for any already-started physical open
attempt to finish, closing its candidate rather than allowing it to register after shutdown.

See [MCP tools](../reference/mcp-tools.md) for the currently exposed tool names and schemas.

For native Linux user-space process debugging, follow the [GDB/MI workflow](gdb-debugging.md).
The `debug_*` tools use the same Host authentication and an additional per-operation owner capability.


For an external GDB (including one independently run in WSL2), `debug_bridge_*` manages a prepared
serial Session's authenticated TCP bridge. Keep renewing its management heartbeat independently of
GDB commands. Connection credentials differ from MCP authentication and must remain private. See
[the external GDB workflow](gdb-debugging.md#external-gdb-over-a-prepared-serial-session).
