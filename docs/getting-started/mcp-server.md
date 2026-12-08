# MCP Server

## Desktop client setup and repair

Open **Host > AI Integration** and choose the Agent on the machine running Electron. Codex,
Claude Code and Pi support automatic user-level registration. OpenCode provides a guide for the
installed major version. Local registration and a successful MCP connection have separate statuses.

1. Connect with the target Host's management credential. Create or select the product's identity
   under **Agent identities**. When several registrations belong to the same product, choose
   **Use for local setup**. The service name and environment variable identify that registration.
2. In the Agent's more menu, use **View redacted configuration** for a passive inspection.
   Codex supports user files. Claude Code and OpenCode also support an explicitly selected
   project folder. With no management connection, inspection can show a redacted legacy entry.
3. For **Advanced configuration repair**, confirm the exact file and review the redacted changes.
   Replacement requires explicit selection. A changed fingerprint requires a fresh preview.
   The adapter preserves other settings by value. Serialization can change formatting and remove
   TOML comments. Old fixed-name HTTP entries are left in place.
4. Supply the selected identity's environment variable to the Agent process and reload the client.
   Repair writes only a reference. If the original token is unavailable, explicitly rotate the
   credential at the Host and update its variable. Use the client's MCP status or a tool call to
   verify the connection.

The adapter respects `CODEX_HOME` and OpenCode's `XDG_CONFIG_HOME`. OpenCode 1.x uses `mcp`
and 2.x uses `mcp.servers`. Unknown versions, shadowing JSONC files and unsupported location
overrides require manual review. Claude user scope uses `~/.claude.json` and project scope uses
the selected folder's `.mcp.json`.

After interruption, select the same identity and scope, choose **Inspect interrupted setup**,
and confirm the target. Recovery checks the two file fingerprints. External changes and older
recovery records require manual inspection. See the [local JSON interface](../reference/cli.md#desktop-client-configuration-interface)
and [recovery state](../reference/configuration.md#desktop-client-repair-state).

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

Select the cell in your Agent's row and the desired transport column. For example, if
Codex appears first, `1a` opens its HTTP confirmation and `1b` opens its stdio
confirmation. Check the Agent and endpoint or command before pressing Enter. The scan runs
version and help commands. It does not inspect registrations, run connection probes or issue
credentials. A failed client check leaves the other rows usable.

| Built-in product | HTTP setup | stdio setup |
| --- | --- | --- |
| Codex | Official registration command and passive list readback | User TOML adapter |
| Claude Code | Official user-scope registration and passive config readback | Current project's local entry in the user configuration |
| OpenCode | Version-specific manual guide | File adapter for reviewed 1.x and 2.x layouts, manual with ambiguous locations |
| Pi | Official registration command and passive config readback | Manual setup. [Pi MCP configuration](https://docs.pi.dev/latest/mcp) |

Automatic choices require a recognized executable and matching help output. OpenCode 1.x uses
`mcp` and 2.x uses `mcp.servers`. If the major version is unknown, consult the client's guide.
Other installed versions or clients may need manual setup. The format previews accessible through
`--mcp-show` also cover clients without a registry executable, including Zoo Code.

For HTTP, start the shared Host with `channelterm mcp --transport http` and use its Streamable
HTTP endpoint (by default `http://127.0.0.1:37099/mcp`). Set the indicated Agent process
environment variable from the private credential file, then reload the Agent. A matching
registration is reused. A conflict or unreadable entry requires review. If a write failed,
inspect the named service before retrying. For stdio, the client launches `channelterm`
with arguments `["mcp"]` over pipes. Setup displays the current executable's absolute path
when the command is missing from PATH. The child has local read-only access and requires
no HTTP bearer token.

Select `M` for manual instructions even with no supported executable on PATH. The guide shows
connection fields to translate into the client's own settings. For a client-specific example,
run `channelterm init --mcp-show codex` and choose HTTP or stdio. Local registration readback
checks the saved settings. Live connection testing is a separate step.

### Add a custom Agent

Run `cterm registry add my-agent`, or select **A** in `cterm init --mcp` to enter a
display name and executable. Edit the reported file. A minimal reviewed definition for
a client that accepts `--version` and `--help` and needs manual stdio setup is:

```json
{
  "schemaVersion": 1,
  "draft": false,
  "id": "my-agent",
  "name": "My Agent",
  "executable": "my-agent",
  "stdio": "manual",
  "auth": [],
  "operations": [],
  "commands": { "version": ["--version"], "capability": ["--help"] }
}
```

Run `cterm registry validate my-agent`, then reopen `cterm init --mcp`. Use **L** if
the executable is missing from PATH. To preview the example above, run
`cterm init --mcp-show my-agent` and choose stdio. Validation reads files only. Discovery invokes the
resolved program for version and help. Enable a definition only after reviewing both
the program and its arguments. Schema validation cannot establish the program's behavior.

For automatic HTTP registration, inspect a bundled definition such as
[`codex/agent.json`](../../internal/init/mcp/registry/codex/agent.json). Declare the
client's actual help markers, bearer-environment support, registration argument array
and passive status check. Never put credentials in these files. Client-specific stdio
writers are available only to the corresponding built-in product IDs. Client documents
must be UTF-8 JSON within 128 KiB; the directory and ID must match. The editor schema
is installed beside the definitions. CLI validation always uses the schema in the binary.

To inspect or restore an official definition, use the [registry commands](../reference/cli.md#agent-registry).

### Connect a third-party MCP client manually

Use this workflow for any client that accepts a custom Streamable HTTP MCP server and a bearer
credential.

1. In **AI Integration > Agents**, choose **Connect a third-party Agent**. Enter a **Display name**
   and choose **Create identity and generate configuration**. A connected Host must allow Agent
   management. The Host registers a `private` identity and issues its own bearer token.
2. Select JSON, YAML, TOML, or HTTP and adapt the example to your client's MCP settings. Copy the
   address, token, or complete configuration as needed. **Save configuration** is optional and
   writes a new file containing the token. Keep the token in your client's secret settings or
   another private location. The copy/save window lasts five minutes. After it expires or closes, choose **Reissue credential** in **Agent
   identities** if you need a replacement.
3. Add the Streamable HTTP server in the client and reload its configuration. Check the client's
   MCP status and call `terminal_list_sessions` to verify access. For an Agent on another machine,
   replace a localhost or loopback URL with an MCP address reachable from that machine. Follow the
   [remote access and credential guide](http-authentication-migration.md) for that setup.

For the CLI workflow, run `channelterm agent add --type private --name NAME --credential-file NEW_FILE`,
then `channelterm init --mcp-show --agent-id ID private` to print a template with a credential placeholder.

### Grant device operations

When a saved SSH read returns `requestable=true`, a registered Agent can submit
`authorization_request` and give you its Agent ID and request ID. On an isolated Linux
executor with private review enabled, inspect the Host's target and read lifetime in your
trusted terminal. After approval the Agent checks its receipt, explicitly connects if required,
and sends a new read. [Operator setup and commands](../reference/cli.md#review-a-persistent-ssh-read-request)

HTTP Agents also need an explicit terminal read permission to list a live
Session and inspect its output. For an unbound registration, grant it on the
executing Host. [Temporary Session read access](../reference/cli.md#temporary-session-terminal-access).

New Agent identities are read-only. In **AI Integration > Agent identities**, open **Agent
permissions**, check the Host and identity, select **Device operations**, and confirm the grant.
The global status bar offers the same dialog while viewing a Session. The next explicit MCP
request uses the new grant on the existing connection. **Restore read-only access** preserves
the credential. A revoked credential cannot authenticate even when its saved grant permits writes.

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
An interactive operator can use `channelterm ssh`. Saved SSH login through `channel_connect` requires a reachable Host and a login delegation for the authenticated Agent and pinned Channel. See [unattended saved SSH connections](ssh-terminal.md#unattended-saved-ssh-connections).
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

After starting the Host, use the human CLI to inspect its Master Valve with
`channelterm valve status`. Use `channelterm valve open` to permit otherwise
authorized Agent access. Close it with `channelterm valve close`. Human
management and the device connection keep their existing lifetimes.

For Agent terminal input or managed commands, inspect the live registration
and its business grant, then approve the matching effect with
`channelterm collab start`. Clients sharing that Agent credential share the
approval. The client must still support the private control required by the
tool. [CLI approval workflow](../reference/cli.md#approve-an-agent-on-a-terminal).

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
secret/header mechanism. A Host operator can enable device operations in the [permission dialog](#grant-device-operations) or through the CLI.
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

In the desktop app, open **View > Agent Activity**, or open the same right sidebar from
**AI Integration**. The monitor follows the current Session by default. Choose **All activity**
to see Host-wide calls, including global tools with no terminal target. Select a row to inspect
its full IDs and timestamps. The monitor shows observed background transfer progress alongside
the call that started it.
See [CLI options](../reference/cli.md#monitor-agent-activity) and
[desktop filters](../reference/gui-menus.md#agent-activity).

## Execute Bash commands without shell history

At a known idle Bash prompt, a client with the managed-command grant and the required instance/control metadata can submit one non-interactive command. A standard client sending just the following business arguments receives `control_required` on an authorized target. Raw input has separate permissions and control requirements. The successful response carries an exit code and output cursors. Reading the output bytes requires terminal read permission.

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

At startup, the MCP process checks ordinary defaults and loads or creates `host-policy.toml` and `state.json`, performs an initial
device scan, and then scans periodically. The initial scan establishes a presence baseline without
emitting `appeared` events. Discovery never opens a port or creates a Session.

The discovery decision policy is `ask`, `auto`, or `deny`. `--connection-policy` overrides the
configuration value; an omitted value defaults to `ask`. The policy only tells an MCP client what to
do after discovery. A human operator opens the selected port in the CLI or desktop and grants
the Agent access to that registration. A `connect` decision carries no device permission.

## Waiting for a file transfer

The MCP tool surface does not accept client-side file payloads. When an automation client also has
permission to run the local ChannelTerm CLI, it can use `channelterm file send LOCAL_PATH` without a
remote destination; ChannelTerm classifies that send under `/tmp/cterm/mcp-files/<local-basename>`.
It creates the hierarchy when absent and reuses it when present. Human sends from the `Ctrl+] 3 Enter`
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

For a saved Channel, take the event snapshot by Channel ID or visible nickname and pass its
`registration_generation` with the cursor to the transfer wait. After a rebind, obtain a fresh
snapshot before observing transfers on the new registration.

## Network security

The default listener is loopback-only. The Host checks the registered identity and current grants on
each request. For `terminal_exec`, an Agent needs Host write permission, a managed-command (`exec`) grant on the current registration, and current Session control. For previously configured Agents, publish the new permission explicitly. [Terminal grants](../reference/configuration.md#saved-channel-terminal-permissions).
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
