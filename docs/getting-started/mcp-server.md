# MCP Server

## Desktop client setup and repair

In Electron, open **Host > Configure or repair MCP clients**. This local workflow configures one
selected client for the window's numeric loopback HTTP endpoint. It remains available when the GUI
cannot authenticate. Start the matching Host under the same account/configuration domain first;
repair never restarts it or changes shared Sessions.

1. Choose Codex, Claude Code, OpenCode or Zoo Code. User scope is the default; project scope requires
   a native folder selection and is unavailable for Codex. It never follows the GUI working directory.
2. **View redacted configuration** shows the precise file and selected entry in a Main-owned native
   dialog. **Verify existing access** probes the existing bearer with an independent read-only request.
   It neither replaces credentials nor infers the external client's effective permissions.
3. **Preview configuration or repair** checks installed official command capabilities. Current supported
   commands cannot combine a durable bearer source, a safe exact replacement preview and rollback;
   explicitly confirm file-adapter fallback to proceed. A temporary environment-variable reference
   does not guarantee that a later client process can authenticate.
4. Existing entries remain unchanged unless **Explicitly replace an existing ChannelTerm entry** is
   selected. Confirm the exact target, redacted before/after entry and serialization notice: the selected
   entry is replaced in full; other settings retain their values, while formatting is normalized and
   TOML comments are removed. Configuration changes since preview require another preview.
5. A new independent agent credential is read-only. Setup verifies a read-only Host request before
   publishing it to the client file. It does not export the GUI management credential, grant writes,
   revoke old credentials or replay a rejected operation. The resulting file contains a private bearer:
   **do not share it or commit it**, especially with project-scoped configuration.
6. Restart/reload the chosen client and inspect its own MCP status. **Saved**, **independent probe
   verified**, and **client loaded/connected** are separate facts. Project overrides may shadow user
   configuration. Codex `mcp get channelterm` checks parsing; it is not proof of an MCP connection.

The repair adapter respects `CODEX_HOME` and OpenCode's `XDG_CONFIG_HOME` (otherwise `~/.config`)
location. Installed OpenCode 1.x uses `mcp.channelterm`; supported 2.x uses `mcp.servers.channelterm`.
An unknown OpenCode version, an adjacent `opencode.jsonc`, or custom Claude/OpenCode configuration
overrides requires manual review rather than writing a possibly shadowed file. Claude user scope is
`~/.claude.json` and project scope is the selected folder's `.mcp.json`; Zoo Code uses its existing
global-storage adapter or the selected folder's `.roo/mcp.json`. Legacy `init --mcp` remains unchanged.

401 means missing/rejected authentication; 403 means denied permissions; 503 means the authentication
service is unavailable. These are distinct from an unreachable Host. Do not repeatedly replace
credentials to cure a permission or Host-availability problem.

Failures before publication remove only the transaction's new registration when safe. The original
client file and old registrations remain. **Inspect interrupted setup** checks a private recovery
marker: an unchanged original rolls back the new registration; an already published replacement keeps
it. Unexpected external changes or a changed registration stop recovery for manual inspection. No
old file is copied over a user's intervening edit. Filesystem/power-loss guarantees depend on storage;
ordinary crash recovery is not a multi-file filesystem transaction. See the
[local JSON interface](../reference/cli.md#desktop-client-configuration-interface) and
[configuration state](../reference/configuration.md#desktop-client-repair-state).

For files already on the Host, enable a dedicated
[transfer root](../reference/configuration.md#managed-file-transfer-grants) and use `file_transfer`
for serial/SFTP/SCP, multiple paths and optional TAR/gzip output. It is disabled by default. See the
[managed workflow](file-transfer.md#managed-mcp-transfers) for start, status, cancellation and the
distinction between Host paths and client-local files.

ChannelTerm exposes the same terminal Tool Registry over MCP stdio and stateless Streamable HTTP.
All Session writes now require registered HTTP identity, instance and control metadata. Unregistered
stdio remains read-only. Upgrade third-party writers using the
[control migration guide](http-authentication-migration.md#default-controlled-sessions); agent raw
writers begin a scope for each payload or explicitly request a multi-call sequence and end it
when finished. Never retry interrupted input. With ChannelTerm on PATH an authorized client
can start `channelterm mcp --transport http` on demand and connect with its own credential.
An idle client heartbeat alone cannot keep an agent's HTTP Host alive. See the
[idle policy and timeouts](../reference/configuration.md#host-idle-policy).

For short bootloader windows, use the Host-side U-Boot operation and
[diagnostic export workflow](serial-terminal.md#enter-u-boot-and-export-evidence). Keep the owning
Host alive while downloading archives. These tools use the existing authenticated MCP connection;
they do not open a separate logs service. Check `isError` before consuming tool results, including
structured partial evidence on failure.

## Configure supported MCP clients

Use **AI Integration** in Electron or run the CLI from the machine that runs your Agent.

```powershell
channelterm init --mcp
```

Select HTTP to detect a supported Agent CLI and configure an independently registered identity.
The CLI prints the environment variable and the location of the private credential file when
it creates an identity. Set that variable for the Agent process and reload its configuration.
A verified registration describes local configuration. Test an actual MCP tool to check connectivity.

For a private Agent, an unsupported installer or a remote device, use
`channelterm agent add --type private --name NAME --credential-file NEW_FILE`, then
`channelterm init --mcp-show --agent-id ID private`. The preview contains a placeholder.
See [Agent credentials](http-authentication-migration.md) for issuance, rotation and revocation.
Selecting stdio in the setup prompt retains the local child-process workflow.

## Install the bundled Agent Skill

The repository includes these independently installable Agent Skills-compatible workflows:

| Skill | Purpose |
| --- | --- |
| [`cterm-serial-debug`](../../skills/cterm-serial-debug/SKILL.md) | Shared MCU and embedded-Linux serial diagnosis through MCP. |
| [`cterm-file-transfer`](../../skills/cterm-file-transfer/SKILL.md) | Choose shared serial transfer, SFTP, or SCP; copy files and verify results using the CLI, with optional MCP observation for serial transfers. |
| [`cterm-ssh-debug`](../../skills/cterm-ssh-debug/SKILL.md) | Open an SSH shell with the CLI, then share and diagnose its Session through MCP while preserving Host ownership and trust. |
| [`cterm-gdb-debug`](../../skills/cterm-gdb-debug/SKILL.md) | Check Linux targets and symbols, then choose managed GDB, a serial RSP bridge, interactive SSH GDB, or external SSH/TCP gdbserver debugging. |

They recognize `cterm` as an alias for ChannelTerm. File transfer requires CLI access to the local
files; installing the Skill does not add an MCP upload tool. The serial skill reserves
`terminal_exec` for a known idle Bash prompt and uses raw writes for bare MCUs.
The SSH skill opens connections through `channelterm ssh`; no MCP SSH-open tool is added.
The GDB skill requires the tools for its selected path: external local GDB needs process execution
in addition to MCP, while remote interactive GDB can use an existing shared SSH shell. It does not
turn the serial-only RSP bridge into an SSH or general TCP backend.

Starting with v0.2.0, download `channelterm_skills_VERSION.zip` and `SHA256SUMS` from the same
[GitHub Release](https://github.com/akira-init1/ChannelTerm/releases). Verify the ZIP against its
entry in `SHA256SUMS`, then extract it. The archive contains the project `LICENSE` and the complete
skill directories at its root. Available skills depend on the release; older archives may contain
only `cterm-serial-debug`. Each skill has this layout, illustrated with the serial skill:

```text
LICENSE
cterm-serial-debug/
|-- SKILL.md
`-- agents/
    `-- openai.yaml
```

The portable workflow lives in `SKILL.md`. If an agent supports Agent Skills, copy the complete
extracted directory for each wanted skill into that client's documented user-level or project-level
Skill directory, then restart or reload the client. A source checkout provides each directory under
`skills/`. Keep `agents/` when copying a Skill. The examples below use `cterm-serial-debug`; substitute
`cterm-file-transfer`, `cterm-ssh-debug`, or `cterm-gdb-debug` to install or invoke the corresponding skill:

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

## Stdio

```powershell
channelterm mcp
```

`stdio` is the default transport. Standard output is reserved for MCP JSON-RPC, so the absence of
startup text is normal. An MCP client should start the process and communicate over its standard
streams. When the process ends, its Manager closes remaining Sessions.

## Streamable HTTP

```powershell
channelterm mcp --transport http
```

The default endpoint is `http://127.0.0.1:37099/mcp`. Readiness is confirmed by the startup line
written to standard error:

```text
MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp
```

Silence after that line is normal. Stop the server with the process cancellation signal, normally
`Ctrl+C` from a processed console. HTTP shutdown has a five-second graceful timeout; process cleanup
then closes Manager-owned Sessions and the Device Registry.

The advertised MCP endpoint accepts `Authorization: Bearer <agent-token>` from registered Agents.
Human CLI and Electron connections select a separate operator route on the same listener. First use creates a public `http-host.json` identity and a separate local
management registration. Implicit local commands such as `attach`, `list`, `events`, and `file` use
that management credential. External MCP clients use independent credentials through their
secret/header mechanism; enable AI device operations with an explicit local grant.
`CHANNELTERM_HOST_CONFIG_DIR` selects an independent absolute authentication directory when needed.
`CHANNELTERM_HTTP_AUTH_TOKEN` supplies only a client's exact credential; Host startup ignores it.
Built-in clients refuse cross-origin HTTP redirects so credentials cannot be forwarded elsewhere.

Customize the listener and endpoint path with:

```powershell
channelterm mcp --transport http --listen 127.0.0.1:12345 --path /terminal
```

The path must begin with `/`. `attach` automatically starts a host only for the exact default local
endpoint. For a different endpoint, start the host explicitly.

### Listen on a LAN

The HTTP Host can accept clients from a trusted LAN. Prefer binding the Host's specific LAN address
instead of every interface. For a machine whose LAN address is `192.168.1.20`, run:

```powershell
channelterm mcp --transport http --listen 192.168.1.20:37099
```

Configure clients with `http://192.168.1.20:37099/mcp`. To listen on every IPv4 interface, use
`--listen 0.0.0.0:37099`; `0.0.0.0` is only a bind address, so clients must still use the Host's
reachable LAN address. Allow the selected TCP port through the Host firewall only for trusted source
networks, and provide each remote client its own registered Bearer credential through its secret
or header configuration; grant AI writes explicitly. ChannelTerm does not provide TLS, so use TLS termination and separate network access
controls before traffic crosses an untrusted network.

An automatically started Host includes `X-ChannelTerm-Host-Lifetime: attachment` on every
authenticated response. Bundled attachments and file commands use that signal to warn every client,
including clients that join later, that the Host and its Sessions stop with the owning attachment. A
separately started Host omits the header and persists until its own process is stopped.

## Monitor Agent activity

Use a management credential to view calls made by registered Agents on the selected HTTP Host.
From a separate terminal, run these commands:

```bash
channelterm agent activity --watch
channelterm agent activity --session SESSION_ID --status running --json
```

In the desktop app, open **View > Agent Activity**, or open the same tab from **AI Integration**.
Select **Current terminal** to follow the active terminal tab. Use **All** to see Host-wide calls,
including global tools with no terminal target. The monitor shows recent Channel use by
registration and keeps asynchronous transfer progress separate from the MCP invocation outcome.
See [CLI options](../reference/cli.md#monitor-agent-activity) and
[desktop filters](../reference/gui-menus.md#agent-activity).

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

The default listener is loopback-only. The Host checks the registered identity and current grants on
each request. An Agent needs write permission and the required Session control to run `terminal_exec`.
Keep credentials private to the intended client and protect the Host account. A process with access
to its registration files can exercise trusted local administration. Command text is retained in Session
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


## HTTP credential upgrade

See [HTTP Agent credentials](http-authentication-migration.md) to reauthenticate human clients
and register Agents after upgrading the Host.
