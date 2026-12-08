# CLI Reference

This reference explains behavior and constraints rather than duplicating the complete generated
help. Run the following against the binary you are using whenever exact flags or defaults matter:

```powershell
channelterm --help
channelterm valve --help
channelterm collab --help
channelterm attach --help
channelterm events --help
channelterm diagnostics --help
channelterm file --help
channelterm debug list --help
channelterm init --help
channelterm install --help
channelterm list --help
channelterm mcp --help
channelterm serial --help
channelterm ssh --help
channelterm uninstall --help
```

Top-level help ends with the project's GitHub URL.

### Approve an Agent on a terminal

After inspecting the executing Host's grants and registration, open the
applicable Valves and approve either or both terminal effects. For example:

```powershell
channelterm collab start --agent $agentID --channel $channelID --registration $generation --effects terminal.exec --duration 2h
channelterm collab list
channelterm collab status $approvalID
channelterm collab pause $approvalID
channelterm collab resume $approvalID
channelterm collab end $approvalID
```

`--session` selects an exact live Terminal Session in place of a saved Channel.
The default `fixed` duration is one hour. A positive Go duration sets the deadline.
`manual` omits the deadline. Actions return a JSON array and accept `--endpoint`
for a specific Host. Every process with the approved Agent credential can submit
independent requests within scope. Client exit leaves the approval active.
Control of an existing private operation requires its own proof. Ended records
cannot resume. Host restart discards approvals.

Use `grants` to inspect the resource's effective **business** permissions,
then check the approval's current state and effects with `collab status`.
An active approval still requires an available terminal and successful private
control admission. The shared credential identifies the Agent across runs.

### Master Valve

Use `channelterm valve status|open|close [--endpoint MCP_URL]` as a human
operator. An explicit endpoint requires its explicit management credential.
The JSON response identifies the scope (`host`) and the boolean admission
state (`open`). The initial state on every Host start is closed. Opening the
valve leaves all Agent grants, terminal control and leases subject to their
usual checks. Closing fences existing AI device submissions, including reads,
and requests cancellation of retained work. Consult the original operation,
activity or task receipt for confirmed effects and cleanup. The valve receipt
describes admission only. An open after close admits fresh work.

Use `channelterm valve status|open|close --channel CHANNEL_ID [--endpoint MCP_URL]`
with an exact saved ID, including an offline Channel. The JSON fields
`open`, `master_open` and `endpoint_manual_only` report three independent
settings on the selected Host. A closed Master Valve takes precedence. An
endpoint reserved for manual use can cover multiple saved Channels. Device
work still requires business permission and applicable control. An explicit
closure survives restart of this Host configuration domain. Other domains
sharing its Channel catalog keep their own settings. After a storage failure,
inspect the current state and retry before relying on restart behavior.

## Release an occupied port or shared connection

```sh
channelterm release COM8
channelterm release /dev/ttyUSB0
channelterm release /dev/cu.usbserial-1234
channelterm release SSH-1
channelterm release --all
```

A human management credential on the selected local HTTP Host can release an open connection even while other users or agents are using it. The preview lists the reference, endpoint, transport and observed retention reason. Confirm interactively, or pass `--yes` in a script. The Host resolves serial names and known aliases using its OS conventions. Ambiguous matches require a reference or full Session ID. SSH uses the reference or ID because multiple shells may share an address. See `channelterm release --help` for endpoint selection.

Confirmation captures the Host instance and exact registrations. A newly opened port or additional Session is outside that confirmation. Each original registration gets a result; partial failure or uncertain delivery gives a nonzero exit. Refresh before deciding whether to retry. An empty batch succeeds. A missing single target means only that this Host has no matching open connection. The command does not open a port to check it, launch a Host or stop another process. An SSH login retained by a live file task after shell exit can still be released using the original registration. Release waits for that login's file tasks to finish cleanup. Dedicated SSH file connections and detached remote processes have separate lifetimes.

## Saved Channels

Local catalog commands and serving Hosts can select the same local catalog with `CHANNELTERM_CHANNEL_CATALOG_DIR`. Each Host authenticates its own clients. See [saved Channel configuration](configuration.md).

To publish an Agent login policy, use `channelterm channel set-login policy.json [--endpoint MCP_URL]` with a management credential. Include the immutable Channel ID, Agent ID, issuance from `channelterm clients grant-ref CLIENT_ID`, mode, and the designated Host ID when applicable. Obtain both key fingerprints from independently verified public keys. Use Host-local absolute paths. This example uses placeholders:

```json
{
  "channel_id": "CH-<id>",
  "agent_id": "CL-<id>",
  "credential_generation": "<issuance>",
  "executor_id": "H-<id>",
  "mode": "persistent",
  "login": {
    "endpoint": "operator@board.example",
    "port": 22,
    "host_key": "SHA256:<server-key>",
    "client_key": "SHA256:<approved-client-key>",
    "private_key": "/srv/channelterm/keys/board",
    "known_hosts": "/srv/channelterm/keys/known_hosts"
  }
}
```

Use `on-demand` to limit permission to the present process. Omit `executor_id` on an undesignated Host. To withdraw this issuance's login, submit the same identifiers with `mode` set to `manual` and omit `login`. With its own registered Agent credential the client runs `channelterm channel connect CHANNEL_ID [--endpoint MCP_URL]` against the executing Host. The JSON receipt identifies the Channel and whether the connection was reused. Opening a terminal view requires its own permission. [Connection policy storage and lifecycle](configuration.md#ssh-login-delegation).

To approve new work after a restart, publish an independent policy with `channelterm channel set-business business.json --endpoint MCP_URL`. Use the same four identifiers as the persistent login delegation. For example, an Agent that reads terminal output and uploads into the pinned SSH account can use this policy:

```json
{
  "executor_id": "H-<id>",
  "channel_id": "CH-<id>",
  "agent_id": "CL-<id>",
  "credential_generation": "<issuance>",
  "grant": {
    "endpoint": "operator@board.example",
    "port": 22,
    "host_key": "SHA256:<server-key>",
    "terminal_read": true,
    "sftp_send": true,
    "root": "/srv/channelterm/transfer"
  }
}
```

The other independent switches are `terminal_write`, `terminal_exec`, `sftp_receive`, `scp_send` and `scp_receive`. Omitted switches default to false. Include the exact configured absolute Host transfer root whenever selecting a file operation. The SSH account controls remote paths. Raw input can run commands in its shell. Keep the Agent's Host write ceiling enabled only for operations that require it.

Each publication replaces this issuance's whole business policy for the Channel. Submit the four identifiers with `"grant": null` to withdraw it. Rights removed from an active registration take effect immediately. After adding rights, the Agent calls `channel connect` again. A persistent login alone continues to permit only connection. [Policy lifetime and manual grants](configuration.md#persistent-ssh-business-authority).

On the Host account, save a terminal endpoint and inspect it offline:

```sh
channelterm channel create board-console serial COM8
channelterm channel create board-shell ssh operator@192.0.2.10 2222
channelterm channel list
channelterm channel info board-shell
```

In a terminal, `channel list` displays a Matrix. Use `1n=Bench` to rename the
displayed resource, `1e` to edit an explicitly linked connection profile, `1b`
to select and confirm a live registration for binding, or `1d` to review
retirement. Renaming and retirement check the displayed definition inside the
catalog transaction. `Unknown` means the CLI could not verify the binding on
the local Host. Use `--plain` for a table or `--json` for the offline catalog
array. Piped output retains the JSON array by default.

Use the ID printed by `create` for `rename`, `remove`, `show-to` and `hide-from`.
For example, `channelterm channel show-to CHANNEL_ID AGENT_ID` grants that Agent's current credential discovery of one resource. Substitute both actual IDs. Reverse it with `hide-from`. A renamed resource keeps its ID. Recreating a removed resource gives it a new ID and requires a new grant. These catalog edits use local filesystem access and work with the Host stopped.

Renaming or removing a Channel reserves its old nickname for the original ID. To assign it
to a different device, create that device under a fresh nickname, verify its ID, then run
`channelterm channel rename NEW_CHANNEL_ID OLD_NAME --previous-owner PREVIOUS_CHANNEL_ID`.
The Host checks both IDs in the same catalog edit. Grants, target settings and live bindings
stay with their respective IDs. A Channel can reclaim its own retired nickname with plain `rename`.

To associate an open terminal with a saved resource, first verify the device in that terminal.
For SSH, obtain the host key fingerprint from a trusted source such as the device console.
Save the verified fingerprint under the Channel ID:

```sh
channelterm channel pin-ssh CHANNEL_ID SHA256_FINGERPRINT
```

Supply the complete `SHA256:…` value. Repeating the same pin is safe. A different key requires
a new Channel ID and new grants. SSH host trust and login checks still apply on every connection.
After verifying the device, take its `session_id` and `registration_generation`
from the same row of `channelterm list --json` on that Host. For an explicitly selected
Host, pass the same `--endpoint MCP_URL` to both commands:

```sh
channelterm channel bind CHANNEL_ID SESSION_ID REGISTRATION_GENERATION
```

Replace the former short-reference argument in scripts. Each registration gets a fresh generation,
including after a Host restart. A stale confirmation requires inspecting the device again.
This contacts the running standalone HTTP Host with its human management credential. An explicit
`--endpoint MCP_URL` uses the selected Host and requires its explicit credential. The configured
serial endpoint or SSH login, host, port and presented host key must match. The binding ends with the registration.
Discovery can then report the active connection. Binding supplies no terminal or file grant.
To authorize terminal reads, raw writes or managed commands, configure the credential issuance for each operation and run
`channelterm channel reload-terminal CHANNEL_ID [--endpoint MCP_URL]` on the executing Host.
Use the same command after withdrawing access. A successful reply confirms publication and
cancellation requests for affected operations. A different Host or a replaced binding rejects the request.
See [terminal permissions](configuration.md#saved-channel-terminal-permissions).
If another local Host sharing the catalog already holds that Channel or its verified backend
identity, binding fails. Finish the original work and verify the successor's registration
before binding on the other Host.
If a standalone SSH file command encounters an owned peer, use the executing Host's
authorized shared-Session file workflow, or finish its connections before opening
a new dedicated connection.
The desktop invokes `sftp --via-local-host` or `scp --via-local-host` with private
stdin and a one-time local invitation. The executing Host verifies the original
registration and independently authenticates the file connection.

## Review a persistent SSH read request

The Linux designated executor can enable local review with `--ssh-read-review` on
`channelterm mcp --transport http --executor-id HOST_ID`. The default is off. Use a trusted
operator account for the Host, the CLI, and the terminal accepting the decision. Provision
private (0700) Host and separate catalog directories under protected parents. Keep the sibling
SSH authority, login keys, configuration, executable, backups and management credentials under
that account's control. Agent code must have no access to its files, process environment, shell,
desktop, container controls or equivalent administrative privileges.

Run the CLI from that operator account using the same Host configuration directory:

```sh
channelterm review inspect AGENT_ID REQUEST_ID
channelterm review approve AGENT_ID REQUEST_ID
channelterm review deny AGENT_ID REQUEST_ID
channelterm review revoke AGENT_ID REQUEST_ID
```

Each command loads the local management identity and contacts the private operator socket.
Review the Host's Agent identity and issuance, executor, SSH account, port, pinned key,
Channel, registration, version and deadline. Approval means **always allow reading this SSH
device until revoked or the authorization conditions cease to hold**. Type `always allow read`
on the same terminal that displayed the review. Denial and revocation require typing `deny`
or `revoke`. A conflicting decision requires another inspection. The pending deadline applies
only to review. The grant activates on a fresh verified Agent connect. Other sources of read
access can remain effective after revocation.

For the effect of a Host restart, software downgrade or Agent token change on this approval,
see the [fixed SSH authorization lifecycle](configuration.md#agent-authorization-lifecycle-for-fixed-ssh-channels).

Agents can share a restricted OS account if their launch environment keeps each Bearer private.
The Host identifies Agents by credential issuance. Run mutually untrusted Agents in separate
execution sandboxes when they could otherwise inspect each other's files or processes.

## Business grants

Run `channelterm grants request.json [--endpoint MCP_URL]` as a human manager on the executing Host. It prints a JSON snapshot. To inspect one Agent and saved Channel, put the following object in the request file.

```json
{"action":"inspect","channel_id":"CH-<id>","agent_id":"CL-<id>"}
```

The response identifies the current credential generation, executor, reviewed Channel target, verified registration, transfer root, supported operations, temporary and persistent records, and effective business operations. It also reports the independent login mode. A configured persistent operation becomes effective after the Agent's own verified connection. Disconnected registrations and expired temporary records contribute no effective operations. A revoked record disappears from its lifetime's list. `stopping_transfers` contains affected workers still cleaning up. `fenced_terminal`, when present, reports the terminal grant lifetimes that ended during publication. Task and Control status own the final outcomes.

For a grant, copy `agent_id`, `credential_generation` and `executor_id` from that inspection. Specify `action: "grant"`, one `operation` from `supported`, and a `lifetime` of `temporary` or `persistent`. Copy the inspected `channel` object to `target`. Temporary Channel grants also require `registration_generation`. File operations require the exact absolute `root`. Protocol and direction are separate approvals, for example `file.sftp.send`. Persistent grants require a designated SSH executor and a pinned peer. Raw terminal writes can submit shell commands.

For revocation, select a lifetime and an operation. The following example withdraws every approval for SFTP upload on one Channel. Replace `file.sftp.send` with `all` to revoke all of this Agent's business access there. A login delegation and other Agents' tasks have separate lifetimes.

```json
{
  "action": "revoke",
  "channel_id": "CH-<id>",
  "agent_id": "CL-<id>",
  "credential_generation": "<issuance>",
  "executor_id": "<designated Host ID>",
  "lifetime": "all",
  "operation": "file.sftp.send"
}
```

The same command manages two temporary resource types. Select exactly one resource per request.

| Resource | Selection and grant requirements |
| --- | --- |
| Unbound Session | Supply `session_id` and `registration_generation` from the same live Host list entry, including on inspection. Reconfirm the actual device. A bound Session uses its Channel ID. |
| Dedicated SSH file profile | Supply `ssh_profile` naming a configured profile. Inspect its account, host, port and root. For a grant, echo `profile_target` with its independently verified `host_key` and the exact `root`. The first explicit approval pins the peer. Withdraw existing profile records before selecting a different key. |

An ordinary Host has an empty executor ID. A conflict calls for a fresh inspection on the current owner. If the result of an edit is uncertain, inspect before acting. Only a new explicit authorization can approve future work after complete revocation. [Storage and backup boundary](configuration.md#persistent-ssh-business-authority).

## Runtime presence

Interactive Host-backed CLI operations register one runtime instance per invocation and Host/credential. Session and debugger inventory can use the authenticated request alone. Internal interactive connections reuse the instance; attach declares a monitor use, detach removes
that use, and command exit best-effort ends the instance. Heartbeats renew presence only. A failed
renewal rejects subsequent calls, requiring explicit reconnection without replaying input. Commands
that never contact a Host, including independent SSH file connections, do not start a Host merely
to advertise presence. Controlled Host-backed terminal commands require `client_instance` and `terminal_control`
with single-operation support (`multi_call`). If the Host lacks either, update and restart it
before reconnecting. The CLI rejects the connection before registration or terminal work.

The authenticated credential determines user/agent identity, not the CLI executable. A caller may
link a CLI child to an exact parent operation using the private
[delegation environment](configuration.md#independent-http-client-credentials). Without delegation,
the inherited credential preserves registered identity but the new instance has no parent link.
Presence is not a writer lease or proof that accepted background work has stopped.

File transfer progress prints the Host-bound registered identity, instance, operation and transfer
ID before the progress line; declared executable labels are explicitly client-declared. Shared
attach observers show available source information on transfer-start events. Labels are quoted to
keep control characters inert. Missing identity stays unknown, even when an old actor says `user`.
`file --json` started records add public `client`; resumable checkpoint records add `original_client`,
current `client` and `resumed`. `file jobs` includes the retained origin; JSON summaries add `origin`.
These additions contain no proof secrets or lease owners and do not change terminal bytes.

Serial resume preserves the checkpoint's initial origin while the new lease identifies the current
initiator. Checkpoint origins are client-retained reports, not Host-verified history. Independent
SFTP/SCP CLI execution has no authenticated Host source: interactive progress says unknown/local,
and JSON started records carry `source_state: unknown`, `scope: local`, `entry: cli`. SFTP prefix
resume has no persistent checkpoint origin, so it cannot establish the original initiator.

## Diagnostic export

`channelterm diagnostics` uses an existing MCP Host and writes a ZIP on the calling machine. It
never opens a serial connection. Select a Session for a new snapshot or an existing diagnostic ID
for download; see `channelterm diagnostics --help` for syntax. Raw content requires explicit
`--include-raw` on snapshot creation. An interactive terminal asks for a separate confirmation before contacting the Host. Scripts select raw capture with the explicit flag. Existing operation archives retain the capture policy chosen
when the operation ran. Download with the same credential issuance. An archive captured by a
delegated instance is confined to that instance. Flags precede positional arguments; this command has no positional inputs.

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

Top-level help groups commands by connections, files, Agent access, and observation or setup. Run a command with `--help` to inspect its options before opening a connection.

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

Before changing programs, the installer prints each version alongside its full SHA-256 and the
planned action. The installed digest is verified against the owned executable. A dash in that
field means there is no installer-owned build to compare. The target digest identifies the running
executable. Semantic precedence includes prerelease identifiers and ignores build metadata.
A downgrade prompts unless `--allow-downgrade` is set. When versions cannot be ordered (for
example, two different development binaries), replacement prompts even with that flag.
At `[Y/n] (default: y):`, press Enter to continue or enter `n` to cancel. Closing input without an answer cancels.
An identical development
binary with the same recorded version can be reinstalled directly. A file that exists without an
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

Install also publishes the bundled Agent JSON next to the default configuration. Its separate
registry baseline records hashes of files actually installed or explicitly restored. An update
replaces an existing file only if it matches its previous baseline. Install reports modified,
custom, retired, disabled and untracked definitions. A missing bundled file is supplied again.
Close running Windows commands before upgrading from the downloaded executable. Use the printed
command path if another installation appears earlier on PATH.

Ordinary `uninstall` removes the two commands, the installer-owned PATH change, and `install.json`;
it preserves `config.toml`, `state.json`, and `http-auth-token`. `--purge` additionally removes those
known default files, the two protocol files in `connections/`, and their lock files after the user answers `y` or `Y` to the `[y/N]` prompt.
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

## Agent registry

`cterm registry path` prints the effective per-user directory. The portable binary uses it too.
Each `ID/agent.json` replaces the complete bundled definition of that ID or adds a custom client.
A disabled draft or invalid override excludes that client from discovery. Deleting the external
file restores bundled behavior on the next scan. The desktop bridge uses the released definitions.

| Command | Result |
| --- | --- |
| `cterm registry list` | Lists ID, source, schema version for valid entries, and per-file errors. |
| `cterm registry validate [ID]` | Checks JSON, duplicate keys, the bundled schema and capability rules. A disabled or invalid selection returns an error. No client process runs. |
| `cterm registry add ID` | Creates a disabled custom draft. Existing and bundled IDs are reserved. |
| `cterm registry export ID` | Writes an absent bundled definition and records its baseline. |
| `cterm registry reset ID` | After confirmation, saves changed contents as a unique sibling backup and restores the bundled bytes and baseline. |

An unreadable installation baseline prevents automatic replacement of existing files. An interrupted
update can leave a file whose hash differs from the recorded one. Inspect it and use a confirmed
reset to resume tracking that definition. For a damaged baseline, keep a copy before moving it
aside. Subsequent installs conservatively preserve existing files without ownership evidence.
If replacement stops while moving a definition, inspect `agent.json.update/previous` beside it.
Keep copies of both versions if present. Restore the desired file as `agent.json`, move the
pending directory aside and validate before retrying. The same recovery applies to `schema.json.update`.
Registry publication uses same-filesystem hard links for exclusive creation. On a filesystem that
cannot create them, publication returns a filesystem error. The embedded registry is available for
portable use.
See the [custom Agent walkthrough](../getting-started/mcp-server.md#add-a-custom-agent).

## `init`

Purpose: discover supported local MCP clients and install a ChannelTerm MCP server entry, or print
the exact client-specific configuration for a selected transport.

```text
channelterm init --mcp
channelterm init --mcp-show [CLIENT]
channelterm init --mcp-help
```

The installer looks up each registry executable on PATH and runs its version and capability-help
commands. The first table contains PATH hits. `L` adds the missing products below them without
renumbering the visible rows. Select a cell such as `1a` (HTTP) or `1b` (stdio). `Auto` opens
a confirmation for that one product. `Manual` displays a guide. `N/A` means explicitly
unsupported and `Unknown` means the capability could not be established. A PATH hit with
missing help markers is `Incompatible`. Failed version or help checks show `Unknown`.

`A` creates a disabled custom Agent draft from its ID, display name and executable name.
`M` opens general connection instructions, including when the first table is empty. Use `B`
to go back and `Q` to quit. At confirmation, Enter or Y accepts and N goes back. EOF exits
without accepting a pending confirmation. Scripts that used to pipe just a transport into
`--mcp` now need an explicit selection and confirmation. Row numbers belong to the displayed
scan. The preview command `--mcp-show` retains its transport prompt and defaults to HTTP on
Enter or empty stdin. `--mcp-help` explains both modes.

Use `--agent-id ID` to configure an existing HTTP identity of the selected product and
`--endpoint MCP_URL` for an explicit Host. Both options apply to HTTP. Registration reads
back the local entry. Use the client's MCP status or an authorized tool call to test a live
connection. See [client setup and compatibility](../getting-started/mcp-server.md#configure-supported-mcp-clients).

## `agent`

Use `agent add --type PRODUCT --name NAME --credential-file NEW_FILE` to register an identity.
The private output file must be new. Use `agent list`, `agent info ID`, and
`agent rename --name NAME ID` for public metadata. `agent rotate --credential-file NEW_FILE ID`
replaces the credential and `agent revoke ID` disables it. `agent remove ID` deletes the identity.
These commands use the Host account's registration store by default. To address another Host,
pass `--endpoint MCP_URL` before the positional ID and provide its management credential using
`CHANNELTERM_HTTP_AUTH_TOKEN`. Use HTTPS or a loopback tunnel. Ordinary Agent credentials cannot
administer identities. See [Agent setup](../getting-started/http-authentication-migration.md).

A successful rotation, revocation or removal reports the affected `agent_id`
in `registration_change`. When `retired_generation` is nonempty, match it against
the grant reference in resource permissions to identify rules for the old
credential. The reference is safe to record and cannot sign in. Upgrade the Host
and CLI together. If a remote rotation returns a valid new credential with
missing or invalid retirement evidence, the CLI saves the credential to the
requested private file and reports an error. Inspect the registration before retrying.

### Enforce a retired credential on running Hosts

Run `channelterm agent enforce-retirement [--endpoint MCP_URL] RETIRED_GENERATION`
on each executing Host sharing the registration store. Supply the nonempty
`retired_generation` from the registration change. The default target is the
local HTTP Host. An explicit target requires its management credential.
The Host rejects a current generation with HTTP 409. Repeating enforcement is safe
after another credential has been issued for the same Agent.

The JSON `host_retirement` identifies the runtime instance and the selected generation.
`pending_uses` counts admitted HTTP requests and guarded operations still outstanding
at publication, including independently held Agent control scopes, leases and active debug operations.
Repeat on the same instance to see the count reach zero. Inspect task
status for cleanup and partial results. Bytes already delivered and completed device
operations remain observable. A Host restart produces a new instance ID.
Each response covers one instance. For a withdrawal limited to one Channel,
publish its terminal or file permission change on the executing Host.

### Manage Agent device access

In a terminal, `agent list` opens the registration Matrix. Use `2n=Bench` to rename
an Agent, `2w+` or `2w-` to review its credential write admission, and `2h` for
activity. Add, rotate, revoke and remove are separate actions. New credentials
go to a new private file. Edits check the reviewed identity revision inside the
registration transaction, including after another operator rotates a credential.
`--plain` prints one table. `--json` and piped output retain the machine response.

`agent list` includes `write_allowed` in each JSON identity. `false` means read-only and
`true` permits operations that also pass the applicable resource grants. The separate `credential_status`
field reports whether the credential is active or revoked. An empty list is `{"agents":[]}`. The CLI reports an error if the Host omits the list or a row's grant. Upgrade the Host before using the V2 management CLI.

```powershell
channelterm agent access
channelterm agent access Codex --write
channelterm agent access Codex --read-only
```

Without arguments, use Up/Down and Enter to select an identity and its device access. The
list shows each Agent's name, type, ID, grant, and credential status. Review the identity,
Host, and scope, then type `yes` to apply. Press `q` during selection, press Ctrl+C,
or decline the confirmation to cancel.

For non-interactive use, pass a full Agent ID or unique, case-sensitive display name with
exactly one access flag. Quote names containing spaces. A full ID takes precedence over names.
If multiple Agents share a name, use the interactive list or pass the intended full ID.
Use `--endpoint MCP_URL` with the target Host's management credential to manage another Host.

Opening a raw serial port or Host profile requires a human operator. After opening the device,
grant the Agent the required operations on its verified registration.
New Agents start with writes disabled. `--write` enables requests for write operations,
subject to resource permissions, Session control and Lease requirements. `--read-only`
disables write admission and preserves independently authorized reads. The change applies to subsequent
requests using the existing token. On success the CLI reports the saved credential setting
as `writes enabled` or `writes disabled`. Scripts can read `write_allowed` from the
management list. Accepted work can continue, and resuming Agent operations
after human takeover requires separate confirmation. The GUI and CLI use the same saved grant. `agent revoke ID`
disables the credential itself.

### Temporary Session terminal access

On the executing Host, use the human management credential to inspect
`channelterm list --json`. Verify the endpoint, then copy the full Session ID
and registration generation from the same row. Obtain the intended credential
issuance with `channelterm clients grant-ref AGENT_ID` in its Host account.

```text
channelterm agent session-access read grant SESSION_ID REGISTRATION_GENERATION AGENT_ID GRANT_REFERENCE
channelterm agent session-access write grant SESSION_ID REGISTRATION_GENERATION AGENT_ID GRANT_REFERENCE
channelterm agent session-access write revoke SESSION_ID REGISTRATION_GENERATION AGENT_ID
```

Use `rsp` to authorize the external GDB bridge on this serial registration. Revoking `rsp` closes the active bridge and its original Session.
Choose `uboot` to authorize managed boot entry on an open serial registration. Grant `exec` separately for reboot mode and `read` for diagnostic capture.
Choose `exec` to permit a managed command on the verified registration. Choose `read` to expose the Session and its output, activity and events. Choose `write`
to permit raw input, client leases and standalone control on this registration for an Agent
whose Host write setting is enabled. Grant each independently. Use `revoke` with the
same operation and omit the issuance reference. This replaces `agent session-read`.
For another HTTP Host, put `--endpoint MCP_URL` before the operation name. Revocation fences
pending observations or writes and schedules cleanup of affected work. Reconnect, Host restart, and
binding to a saved Channel end the temporary grant. Export any needed
diagnostic evidence while the read grant is active. After binding, use
the saved Channel's `reload-terminal` command.

A shared CLI attachment preserves the Host's confirmed byte count when a raw write fails after
partial delivery. Loss of the MCP connection leaves delivery unknown. Inspect the terminal
before deciding whether to send more input.

### Monitor Agent activity

`channelterm agent instances [--agent ID] [--endpoint MCP_URL]` lists registered
Agent instances on the selected Host as JSON. The human operator can inspect
public identifiers, declared labels, presence expiry and recorded uses. An empty
array means that no matching Agent runtime has registered. Presence alone cannot
establish the origin of a later collaboration request.

When the Master Valve is closed, `channelterm grants` reports
`"blocked_by":"master_valve_closed"` and an empty effective operation list.
Grant records can still be inspected or revoked by the operator.

To inspect a takeover from a separate operator terminal, use
`channelterm control result [--endpoint MCP_URL] SESSION_ID CONTROL_GENERATION [OPERATION_ID]`.
Copy the identifiers shown for the original takeover. The JSON receipt includes its
status and recovery outcome, including pending or failed cleanup. Lookup works after
the original registration closes, subject to the Host's five-minute retention and
capacity limit. Expiration requires independent verification of device state.

`channelterm agent activity` reads the live snapshot from the authenticated HTTP Host. It shows
running calls, recent call outcomes, elapsed time, available transfer progress, and recent Channel
use. With no endpoint specified it queries `http://127.0.0.1:37099/mcp` using the local Host
credential unless `CHANNELTERM_HTTP_AUTH_TOKEN` is set. An explicit `--endpoint` uses the
credential in that environment variable.

`--agent ID`, `--channel ID`, `--session ID`, and `--status STATUS` combine as filters.
Use `--channel` for a saved Channel ID (across its observed Sessions) and `--session` for a runtime Session ID. Migrate scripts that supplied a Session ID to `--channel` by using `--session`. `--limit` defaults to 50 rows per section and accepts
1 through 200. `--lang` selects the display language. The default uses the first set locale in
`LC_ALL`, `LC_MESSAGES`, and `LANG`, with English as fallback.

`--json` emits a stable [activity snapshot](gui-host-api.md#agent-activity) without translation.
`--watch` refreshes once per second while calls or linked transfer jobs are still running and once
every three seconds when idle. Combining it with `--json` emits one JSON object per refresh. Ctrl+C
ends monitoring and leaves the Host and its Sessions running.

### Desktop client configuration interface

`channelterm init --mcp-desktop` accepts one JSON request on stdin (maximum 16 KiB) and no other
arguments. It emits one `{ "ok": true, "value": ... }` or `{ "ok": false, "code": ..., "value": ... }`
reply. Operation failures are JSON results; invalid command-line arguments remain CLI errors. This
local companion interface adds no remote registration API. Secrets are never returned; preview paths
are for a trusted local caller/native confirmation, not Renderer or ordinary diagnostic logs.

Product operations use the built-in Registry. File operations accept `preview`, `apply` and
`recover`. The target scope is `user` or `project`; the latter requires an explicit absolute
directory. A passive preview can omit the Agent ID. Example:

```json
{"action":"preview","agent_type":"codex","target":{"scope":"user"},"endpoint":"http://127.0.0.1:37099/mcp"}
```

Writes require a public `agent_id`, the preview's fingerprint and `file_fallback: true`.
Existing entries require explicit replacement. Main verifies the selected identity at the target
Host and confirms the exact file with the user. This helper writes the identity-specific variable
reference. It has no identity-store or credential-management capability.

Files are limited to 1 MiB, valid UTF-8, ordinary files and supported JSON/TOML structures. Duplicate
JSON keys and nesting beyond 64 levels are rejected. Numeric JSON values retain precision. Replacement
files request owner read/write permissions; Windows ACLs remain controlled by the containing profile.
A cooperative per-Host lock serializes setup, and byte fingerprints detect edits before atomic
replacement. This is not a filesystem compare-and-swap against unrelated editors at publication.

Results distinguish preserved, applied, already published, unpublished and absent recovery state.
An unexpected fingerprint or older journal requires manual review. See the
[desktop workflow](../getting-started/mcp-server.md#desktop-client-setup-and-repair).

## `config`

The local JSON interface reads and edits ordinary defaults and connection profiles. Pass options before the scope and action. Lists and reads return the revision required for mutations. Pass an empty object to resolve a saved profile with its current defaults, or supply explicit request overrides. See the [configuration reference](configuration.md#precedence-and-saving).

## `serial`

`channelterm serial list` displays ordinary serial profiles. `channelterm ssh list`
uses the same local management page for SSH profiles. Both accept `--config PATH`,
`--plain` for a single table, and `--json` for the versioned profile snapshot.
Piped input or output selects a single table by default. In a terminal, use
`1` to connect using the first displayed profile, `1i` for its details, `r` to
refresh, and `q` to leave. A change to either the protocol file or the global
defaults requires another review before connecting. Detaching returns to the list.
Serial enumerates OS ports on every refresh. An observed port already represented by a saved locator appears in the OS summary. All profiles remain separate and a matching port name conveys no device identity. SSH lists saved profiles without scanning the network.

The displayed row number selects a profile in that snapshot. Use `1n=Bench A`
to name the Channel for that row, or `1n` to enter its name. A discovered port can save a new profile and Channel definition offline. Existing candidates require an explicit selection. The list renames a linked Channel by its CH-ID. The profile name is independently editable in the full draft. Use `1e` to
edit a draft and `a` to save multiple fields together. To add a serial profile,
edit a discovered port with `1e`. In the SSH list, `a` creates a new draft.
For saved profiles, `1m` sets the protocol default and `1d` or `da` previews deletion.
Confirm deletion with a fresh `y`. Esc cancels a draft. Changes apply to the
next connection. A revision conflict requires a refresh and a new decision.
SSH identity path lists are edited inside the SSH draft. An empty saved list
disables default key discovery; choosing inheritance uses the user defaults.

Open a serial Session on the local Host. Use `--private` to give this process sole ownership of the port.

```text
channelterm serial [PORT] [--profile NAME] [options]
```

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `PORT` | default profile | Operating-system serial endpoint. Options can precede or follow it. |
| `--shared`, `--endpoint URL` | automatic | Require an existing local Host. |
| `--private` | false | Close the private port when this process exits. |
| `--label` | empty | Display label for a newly created shared Session. |
| `-b`, `--baud` | 115200 | Positive integer baud rate. An omitted flag does not override a profile value. |
| `-d`, `--data-bits` | 8 | `5`, `6`, `7`, or `8`. |
| `-p`, `--parity` | `none` | `none`, `odd`, `even`, `mark`, or `space`. |
| `-s`, `--stop-bits` | `1` | `1`, `1.5`, or `2`. |
| `-f`, `--flow-control` | `none` | `none`, `software` (XON/XOFF), or `hardware` (RTS/CTS); peer settings and wiring must match. |
| `--wake` | false | Sends one carriage return after a newly opened Session connects. |
| `--highlight` | true | Style plain text; use `--highlight=false` to disable it. |
| `--status-bar` | true | Reserve one row for [local interactive status](#local-status-bar). |
| `--encoding`, `--view`, `--description` | UTF-8 text, no description | Client-local terminal presentation; see [encoding and hex view](../getting-started/serial-terminal.md#character-encoding-description-and-hexadecimal-view). |
| `--profile` | none | Name or CP-ID from the sibling serial profile file. |
| `--config` | default path | Alternate TOML configuration path. Reads built-in defaults when the file is absent. |
| `--save` | none | Saves resolved settings under a non-empty profile name before opening. |
| `--help`, `-h` | false | Print command help without opening a port. |

Side effects and lifecycle:

- The command reads ordinary configuration, optionally saves a profile, and selects the requested owner.
  A private connection or temporary Host closes on owner exit. An attachment to an existing Host detaches.
  The CLI configures local raw mode when stdin is a terminal. On Windows
  Console hosts, raw input enables virtual-terminal input and normalizes a queued Esc key record to
  byte `0x1b`, so navigation keys are passed through as standard VT sequences and bare Esc reaches
  the local controller; the original console mode is restored when the command exits.
- It sends no startup input unless `--wake` resolves to true.
- In a serial terminal or shared attachment, `Ctrl+] ? Enter` includes a manual Linux `stty`
  command when the displayed console size can be measured. See
  [serial prompt wrapping](../getting-started/serial-terminal.md#long-prompts-overwrite-the-start-of-the-line).
- `Ctrl+C` is remote input. Use `Ctrl+] q Enter` for a local exit.
- Pressing `Ctrl+]` enters local escape mode and displays the available escape commands locally;
  press `Esc` to cancel that local mode without sending a byte. Cancellation reports
  `[ChannelTerm] Escape cancelled` locally and returns the next input to normal remote forwarding.
  `Ctrl+] 5 Enter` opens the current attachment's Settings. Use `h+/-` for local highlighting,
  `s+/-` for a supported status bar, `e=gbk` for encoding, or `v=hex` for a read-only
  byte display. Return to input with `v=text`. Switching decoders flushes the old output
  and reports a discarded partial input character. Pipes and unsafe terminal states
  show unavailable controls. `n` edits the selected profile for the next connection
  when its stable ID is known. `d` opens saved user defaults.
  Use `t+` or `t-` to change this CLI instance's prompt timestamps, which are off by default. The timestamp
  uses local `[HH:MM:SS]` format and appears only before conservatively recognized shell prompts,
  not ordinary output lines. This feedback is not Session output.
  Lines containing cursor controls bypass timestamp recognition through the next line boundary,
  so a split prompt or subsequent key echo is forwarded without waiting for Enter.
- Opening the local escape menu pauses this view's display while its Session reader continues.
  On return, visible text and activity notices replay in arrival order, up to 64 KiB and 256
  alternating device/notice fragments. If the buffer fills, device control data arrives, or the
  Session reports overwritten history, the CLI drops that paused interval, resets its decoder,
  and reports the known number of skipped display bytes. Hidden transfer data never enters this
  buffer. The CLI sends no redraw keystroke to the device.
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
- Each attachment shares one display deadline between prompt timestamps and coloring.
  A newline completes the current record. An incomplete record is released after 20 ms of idle
  time or 50 ms of continuous arrivals. These are scheduling targets. A blocked output writer
  or a busy process can delay physical display. Recognized prompts and their command echo can
  appear immediately. Unknown prompts use the same deadline without waiting for a keypress.
  A slowly arriving or unusually long prompt may appear without its optional timestamp.
  The timestamp probe forwards long cursor-editing records as soon as it sees a control byte.
- The highlighter forwards indentation and retains at most 4 KiB of pending text. At capacity it
  keeps the trailing word or address if it fits. At a deadline, a token split by the release
  may stay plain. The next independent token on the same line remains eligible. Matching uses
  up to 128 bytes of previously displayed context for boundaries and captures. A quoted value,
  multiword phrase or anchored rule spanning a release can lose its combined style. The CLI
  never repaints previously emitted bytes. An idle recognized shell prompt can still be
  followed directly by a kernel record such as `[   23.274222] fec ...`.
- The highlighter assigns non-bold semantic colors to status words, boot headings, field names,
  embedded interface/protocol identifiers, addresses, versions, timestamps, numbers, units, quoted
  values, structural `()`, `[]`, and `{}` delimiters, and recognized shell-prompt components. It
  selects TrueColor, 256-color, or 16-color output from local terminal capabilities. `NO_COLOR`
  disables generated colors, `CLICOLOR_FORCE` can force color for a non-terminal destination, and
  ordinary redirected output remains unstyled.
  A valid IPv4 address following the separate field `inet`, `brd` or `via` receives address
  coloring even without a CIDR mask. Flag names such as `LOWER_UP` are recognized inside
  angle-bracketed link flag lists.
  Negative words and phrases such as `can't open`, `No such`, `not`, and `disabled` are red.
  Success words are case-insensitive, so `[ ok ]` and `[  OK  ]` both have a green status word
  and independently colored brackets. Ethernet MAC addresses (including the broadcast address),
  IPv6 values following `inet6`, and hexadecimal device addresses such as `20b4000.ethernet`
  use the address color. Network link state and units such as `100Mbps` are also recognized.
  Serial boot logs retain their highlighting with CR LF, repeated CR before LF, or LF followed
  by CR. The CLI preserves the original line-ending bytes. A carriage return that overwrites
  text within a line still passes through with its device-provided formatting.
- Remote ANSI/VT takes precedence. Escape-containing output is byte-transparent, including sequences
  split across reads. Persistent SGR attributes, a hidden cursor and the alternate screen keep the attachment in raw
  presentation; semantic highlighting resumes only after remote state is reset and a safe line
  boundary is reached. Full-screen programs such as `vim` and `htop` are therefore not mixed with
  semantic styling.
  The startup size probe `ESC 7`, `CSI r`, `CSI 999;999 H`, `CSI 6 n`, `ESC 8` is also preserved.
  When this exact sequence starts at a fresh line with default attributes outside the alternate
  screen, its cursor restoration allows the first shell prompt to be highlighted immediately.
  Incomplete probes and other cursor-control sequences remain raw until a safe boundary.

Examples:

```powershell
channelterm serial COM8
channelterm serial COM8 --baud 921600 --parity even --stop-bits 2
channelterm serial --profile board --baud 115200 --highlight=false
channelterm serial COM8 --save board
```

Important errors include a missing port, an unknown profile, empty `--save`, unsupported or invalid
serial values, a busy/missing/inaccessible port, an invalid Boolean highlight value, unexpected
positional arguments, raw-console setup failure, and I/O or close errors. Saving happens before the
physical open, so a saved profile may remain after an open failure.

In automatic sharing mode, `serial` starts `channelterm mcp --transport http` only after
a TCP connection to the default `127.0.0.1:37099` listener is refused. An occupied listener must
pass the normal MCP handshake and credential checks. If the listener disappears after the TCP
probe succeeds, `serial` returns the handshake connection error. A timeout, authentication failure or
incompatible response is reported on the selected endpoint. Host connection and startup have a
five-second deadline. If another process wins the bind, `serial` can join that Host after
authentication. If joining fails, the error includes the child's startup diagnostic.
The temporary Host belongs to the attachment whose child bound the listener and is stopped, with its Sessions, when
the process exits. It marks authenticated HTTP responses as attachment-owned, so every bundled
attachment or file client that joins it prints the same lifecycle notice. Start
`channelterm mcp --transport http` separately before attaching when the Host must survive the first
attachment. An already-running or manually started Host is never stopped by `serial`. It will not
auto-start a custom or remote endpoint. Opening a target through MCP requires a local loopback
endpoint. Serial reuse requires the same baud rate, data bits, parity, stop bits and flow
control as the existing registration. A mismatch reports an error and leaves that stream open.
To join it with its current settings, attach by Session reference. An explicit `--save` persists
the requested settings before the open attempt.

## `ssh`

Use `--profile NAME` to select a saved SSH login. Without a destination or selector, the command requests the protocol default. `--config PATH` selects the defaults file and its sibling profile directory. Explicit destinations bypass the default profile.

Open an SSH PTY interactive shell on a new foreground Host or an existing local HTTP Host.

```bash
channelterm ssh USER@HOST [options]
channelterm ssh user@host.example --identity /path/to/private-key --port 2222
channelterm attach SSH-1
```

Foreground authentication tries existing default keys `~/.ssh/id_ed25519` then `~/.ssh/id_rsa`, then prompts
for a password if the server offers password authentication. Repeating `--identity`/`-i` replaces
default discovery with that ordered list; repeated identical paths are tried once. If neither
default exists, interactive password login is still available. A selected missing, unreadable,
or malformed key fails rather than silently ignoring a configuration error. Encrypted keys require
an interactive passphrase provider. OpenSSH encrypted keys prompt only if the server accepts their
public key; legacy encrypted PEM keys require unlocking to discover it. Passphrases are requested
after host verification, hidden, retried up to three times, and never saved. Cancellation aborts
setup rather than falling back to another authentication method. Password input is hidden, retried
up to three times (the server may disconnect earlier), and never saved or placed in Session metadata.
Candidates are prepared only when their turn is reached, including legacy encrypted PEM keys.
Server policy and the backend's 64 authentication-method-attempt limit can stop a long candidate list.

The default trust file is `~/.ssh/known_hosts`, shared with OpenSSH on Windows, Linux, and macOS.
An unknown key displays its algorithm and SHA256 fingerprint. Only the exact answer `yes` after
trimming surrounding whitespace approves saving it; any other answer rejects it. Verify the
fingerprint through a trusted source before approving. When a server offers multiple raw host keys,
SSH, SFTP, and SCP prefer algorithms recorded for that host in `known_hosts`; the selected key is
still verified. Without a matching `@cert-authority` record, raw keys are preferred over certificates,
including on first connection, so a server offering both can use the normal fingerprint confirmation.
A certificate-only server requires a trusted matching CA and valid certificate.
Changed or revoked keys are always rejected without a replacement prompt.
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
The foreground `ssh` terminal initially controls subsequent PTY resizing; secondary `attach`
windows do not send size requests. An explicit Electron size-control action can supersede the
creator through the authenticated desktop resize route. The CLI then stops only its size watcher
on the next notification, not the Host or input. No automatic reclaim or new CLI shortcut is added. Explicit dimensions apply initially and remain until the owner's
local size changes, at which point both dimensions follow that terminal. Without a local terminal,
the dimensions stay fixed. Linux/macOS use `SIGWINCH`; Windows queries the visible console window
every 250 ms without consuming keyboard events. Duplicate, zero, invalid, or unavailable local
measurements are ignored. Shutdown cancels the watcher and closes its SSH I/O before joining it.
An explicit destination uses the SSH protocol defaults. Select a saved profile with
`--profile` or omit the destination to use the default profile. Explicit flags override
profile settings and may appear on either side of `USER@HOST`. Credentials stay outside TOML.
ssh-agent, ssh_config, keyboard-interactive authentication, and arbitrary
SSH exec are not supported. Dedicated file operations use `sftp` or `scp`, described below.
A server offering only keyboard-interactive requires a different client.

The Host uses separate Agent and operator authentication and defaults to `127.0.0.1:37099/mcp`.
With no Host option the CLI checks the default listener. A listening endpoint must accept
the authenticated request. Only a refused TCP connection permits starting a foreground Host.
Explicit `--listen` accepts only a loopback IP and port. An occupied port fails before SSH connection;
use `--shared` to open a Session on an already running Host, or choose another loopback
port to own a separate Host. `--endpoint URL` implies shared mode and selects the MCP
path on a trusted numeric loopback HTTP origin. Shared mode and `--listen` are mutually
exclusive. Creation uses the Host's authenticated SSH management route and requires a
management credential. A rejected explicit credential never falls back to implicit management.
Shared mode uses the Host API's bounded advanced settings (whole-second timeouts) and
initial PTY dimensions. Subsequent resizes follow ordinary CLI attachment semantics.
Unknown keys require interactive approval. `--ask-password` and `--ask-passphrase`
read hidden credentials for shared creation. No creation request is automatically retried.
After an interrupted response check `list` before retrying. Generic MCP Session tools can access
the open shell. The separate `channel_connect` tool accepts an authorized saved SSH Channel ID.

When the command starts the foreground Host, it owns the Manager. `Ctrl+] q Enter`, input EOF, or process cancellation
closes its Sessions and listener. In a secondary `attach`, `Ctrl+] q Enter` detaches only that client.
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
The owning terminal processes local escape independently of its remote write worker. `Ctrl+] q Enter`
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

Existing destinations fail unless `--overwrite` or the single-file SFTP `--resume` mode is set.
SFTP rename replacement requires the POSIX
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

`--resume` is SFTP-only single-file `put`/`get`. It compares the full existing destination prefix
before appending and forces `--verify=sha256`, even if `--verify=none` was supplied. Oversized or
different prefixes fail without writing data. Missing destinations are created exclusively.
It rejects `--recursive`, `--overwrite`, and `--safe-replace`. Progress includes the verified
prefix; result bytes and speed count only new bytes. There is no automatic retry or checkpoint
store. See [manual SFTP resume](../getting-started/file-transfer.md#resume-a-single-sftp-file).

`--json` on `put`/`get` emits JSON lines instead of human progress: `started`, `progress`
(`name`, `transferred`, `total`), `verifying`/`verified` (`name`), and a final
`completed`/`failed`/`cancelled` (`files`, `bytes`, `verified_files`, `outcome`, `error_code`). Progress is limited to five
updates per second per file, except file boundaries/final payload. Completion requires both a
`completed` record and successful process exit; payload counts alone are insufficient. CLI errors
remain on stderr. Machine mode never prompts; keys or supplied credentials and existing host trust
must permit authentication. Argument/authentication-configuration errors can precede `started`.
Final `outcome` is `confirmed` only on success, otherwise `unknown`: failure does not prove rollback
or absence of a destination change. `files` and `verified_files` retain completed-file counts;
`bytes` includes partial payload copies and excludes checksum readback. These counts can precede a
connection-cleanup failure. `error_code` is empty on success, or a safe typed reason:
`not_found`, `already_exists`, `permission_denied`, `timeout`, `cancelled`, `verification_failed`,
or `operation_failed`. Unknown server errors remain generic; clients must not parse stderr for
these semantics. A cancelled/deadline-expired context prevents a successful final record even if
the use case returned without an error.

SFTP `ls`/`stat` also accept `--json`: `started`, zero or more `entry` records with
`name`, `kind` (`file`, `directory`, `symlink`, `other`), `size` in bytes, Go file `mode`
text and UTC RFC3339Nano `modified`, then `completed` with an `entries` count. `stat`
requires exactly one entry. Before emitting entries, machine mode checks a maximum of
1024 entries, 4096 UTF-8 bytes per name, 1 MiB of names in total, valid UTF-8 and nonnegative
sizes. Rejected metadata emits `failed` with `entries: 0` and `error_code: listing_limit`;
operation failures use `operation_failed`, with `cancelled` for context cancellation.
Consumers must discard partial records unless completion and process exit both succeed.
These bounds apply to output: the existing SFTP client still enumerates the directory before
returning it. Human listings and transfer records are unchanged.

SFTP `mkdir`, `rename`, `rm`, and `rmdir` accept `--json` with the same `started` record,
then one terminal record containing `type`, `operation`, `outcome`, and `error_code`.
Only a successful operation and connection cleanup emit `completed`, `outcome: confirmed`,
and an empty error code. Failures emit `failed` (or `cancelled`) with `outcome: unknown`:
the request may already have taken effect before cancellation or connection loss. Safe typed
codes are `not_found`, `already_exists`, `permission_denied`, `timeout`, `cancelled`, or
`operation_failed`; a generic server error does not identify a more specific cause. Diagnostic
text remains on stderr. Consumers must require a complete result and matching process exit,
then explicitly inspect the target before retrying. No automatic retry or rollback is added.

`--credentials-stdin` requires `--json`. It reads one JSON object to EOF, with optional string
fields `password` and `key_passphrase`, rejects unknown fields/trailing data, and disables prompts
including first-host trust confirmation. Input is limited to 65,536 bytes and each secret to
16,384 bytes. This preflight read precedes the operation timer; the producer must close stdin.
Use a private stdin pipe, never command arguments, for these values. Identity and
known-hosts paths keep their ordinary flag/default semantics. This mode does not grant trust or
return credentials in machine records.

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

## `attach`

Use `channelterm session list` to inspect an existing Host. The interactive page accepts a
row number to attach, `1i` to inspect a row, `1x` to preview its release, and `xa` to
preview all displayed registrations. Release interrupts other users and requires a fresh
confirmation. If a registration changes, refresh and review it again. A Session label is
display metadata. `--plain` and redirected output print once. `--json` emits a
`sessions` array including registration generations. The query never starts a Host.

A refused connection opens a **Host: Offline** page in a terminal. Start a shared connection
or explicitly start the default listener with `cterm mcp --transport http`, then press `r`.
An empty online Host shows **No active Sessions**. Authentication failure, denied access,
timeouts and MCP response errors have separate statuses. Press `i` for the selected endpoint
and diagnostic. A failed redirected, `--plain` or `--json` query exits unsuccessfully.

Join a running Session on the selected Host by reference, opaque Session ID, or a saved Channel selector.

```text
channelterm attach SESSION [options]
channelterm attach (--channel NAME | --channel-id ID) [options]
```

A saved Channel requires a verified live binding and the caller's existing read authority.
Use `serial PORT` or `ssh USER@HOST` to establish a connection.

A shared CLI view uses the registration captured when it attaches. If the Host opens a new
Session with the same ID, start a new attachment to interact with it.

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--endpoint` | `http://127.0.0.1:37099/mcp` | Complete Streamable HTTP MCP endpoint. |
| `--highlight` | true | Same local highlighting as `serial`; set false to disable generated colors. |
| `--status-bar` | true | Same local interactive footer as `serial`; use false to disable it. |
| `--encoding`, `--view`, `--description` | as for `serial` | Client-local settings, also valid for an existing Session reference. |
| `--help`, `-h` | false | Print command help without connecting. |

Place the Session or saved Channel selector before display options. Use `--config PATH` to select local display defaults.

The initial attach read returns recent retained output, then uses private cursors to wait for later
output and activity. New non-empty Agent writes are shown as local `AI` activity blocks; prior
activity and CR/LF-only writes are not rendered. Input previews show the public Agent ID when the Host supplies one. The CLI reports a history gap independently for overwritten output and input activity. Raw Agent-write previews are limited to 512
rendered bytes and four lines, with control/invalid bytes escaped. Truncation reports the original
byte count; `terminal_read_activity` still returns the complete retained payload. Target-side echo settings do not redact this local input preview. This is a local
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
Completion, failure, or cancellation resets that local hint state, so the next transfer can show it again. Pressing `Ctrl+]` enters local escape mode and displays the
available escape commands locally; press `Esc` to cancel that local mode without sending a byte.
Cancellation reports `[ChannelTerm] Escape cancelled` locally and returns the next input to normal
remote forwarding. Local status output resets the prompt presentation boundary, so later prompts
remain eligible for timestamps and highlighting. `Ctrl+] 5 Enter` opens Settings. Use `t+` or `t-` to change local-only prompt timestamps for
this attachment, off by default; it does not change the shared Session or MCP output. `Ctrl+] 3 Enter`
opens Files. Enter `1` or `2` to edit a send or receive draft. Set `l` (local path), `d` (remote path), `w` (base64 or raw) and `m` (preferred, tar or files). `k+` requests checkpoint retention for this serial transfer. Enter `a`, review the resolved paths and confirm. Sending defaults to `/tmp/cterm/user-files/<local-basename>`; receiving defaults to `./<remote-basename>`. Windows local paths accept the enclosing quotes added by drag-and-drop.

Files also offers saved directory preferences, an explicit leased serial directory listing, and a list of retained serial checkpoints. Selecting a checkpoint shows a fresh confirmation before the worker validates its original target. Retained directory transfers use TAR. Entering Files or refreshing the checkpoint list does not scan the device filesystem. On completion or cancellation, Files reopens. Return to the main menu and press Esc to resume terminal input.

Transfers perform storage preflight before payload and again before directory extraction. Unknown
or insufficient capacity fails with an actionable error; see the
[file-transfer workflow](../getting-started/file-transfer.md) for required tools and estimates.
During an active shortcut transfer, `Ctrl+C` starts
a new line and prints the untimestamped prompt `[ChannelTerm] Cancel file transfer? [y/N]:`. The
worker pauses at its next safe block boundary while the prompt is pending, and the
`file-transfer` lease remains held so ordinary AI/MCP `terminal_write` calls stay blocked. The
attachment closes its progress redraw gate before printing the prompt, so a concurrent acknowledged
block cannot overwrite the question. Only `y` or `Y` confirms cancellation. Printable answers are
echoed after the prompt's colon even though the terminal is in raw mode. `n`, `N`, Enter, and every
other character print `[ChannelTerm] File transfer resumed` and let the worker continue. After
confirmation, the target restores its TTY, non-retained temporary data is removed, the lease is released, and
attach prints one timestamped cancellation result with the last confirmed byte counts and
`Reason: cancelled by user`. After `LEASE_RELEASED`, the Host publishes `FILE_TRANSFER_CANCELLED`
with `reason: user_cancelled`, `lease_released: true`, the transfer ID, and last confirmed progress.
It suppresses the transfer worker's intermediate failure report for this confirmed cancellation.
An attachment hides file-transfer and debug protocol bytes through the Host's lease release cursor,
including bytes read after the transfer reports completion. When the CLI sees a transfer or
release event whose acquisition is missing, it warns and hides the uncertain interval from the previous confirmed release
(or the beginning of the Session). This can also hide ordinary text in that interval. The raw
Session buffer remains available under its normal retention and access rules.
Residual console input from the confirming Ctrl+C is ignored; normal attachment input resumes
after the transfer ends. This feedback is not
Session output. `Ctrl+] q Enter` does not call `terminal_close`; it leaves this attachment. If that
attachment owns the temporary Host, exiting also stops the Host and all of its Sessions.

During a managed `debug` lease, attachment rendering suppresses the corresponding raw RSP cursor
range. Ordinary input receives the Host's busy error; local escape controls remain available.
Use MCP debug interrupt/stop tools, then wait for verified shell recovery before typing commands.
See [GDB workflow](../getting-started/gdb-debugging.md). Managed GDB control remains MCP-only;
[`debug list`](#debug-list) observes external bridges.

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

The CLI selects the operator route for a management credential and the configured MCP route for an Agent credential. Implicit local clients use
the independent local management registration selected by `http-host.json`. Set
`CHANNELTERM_HTTP_AUTH_TOKEN` only for a client that must use an explicit credential, including a
remote endpoint. Host startup ignores that variable; `CHANNELTERM_HOST_CONFIG_DIR` selects its
authentication directory. The value must not contain
whitespace. External MCP clients send `Authorization: Bearer <agent-token>`. Built-in clients
refuse cross-origin redirects rather than forwarding the credential to another origin.

## Local status bar

`serial`, `attach`, and foreground `ssh` default to `--status-bar=true`.
The footer requires real interactive stdin/stdout, ANSI support, a known size of at least
40 columns by 4 rows (at most 1000 each), and a terminal other than `TERM=dumb`.
Use `--status-bar=false` to retain ordinary presentation. Pipes, redirected output and JSON
commands receive no footer or extra status polling. This preference is not persisted.

The CLI reserves the bottom row of the local window. Shared attachments show a
bounded target name/reference, controller kind/name, control state, caller-relative input permission,
AI pause and current operation when present, followed by the local menu hint.
Long status text is truncated to available cells. Direct private serial instead identifies its local
target and lack of shared control; hex view remains read-only. Status observations poll the existing
public Session list once per second with a 750 ms request deadline. Failures replace stale state
with unknown; this display never grants input permission, acquires control or renews an operation.

Device output is rendered in the rows above the footer. Long boot messages wrap there. Clear-screen,
cursor positioning and alternate-screen programs use that same area. Updating status preserves the
device cursor and its next wrap, including halfway through a split escape sequence. Scrolled primary
screen lines are available in the local terminal's scrollback. Ctrl+] suspends footer painting
and opens the local menu in the normal terminal. Returning restores the device screen, cursor
and current footer setting before buffered output resumes.

Resizing adjusts the upper screen and moves the footer to the new bottom row. A one-row window
uses that row for device output until space returns. A narrower screen clips existing cells at the
new width. The native terminal still handles standard device status, cursor-position and identity
queries. Use `--status-bar=false` for terminal-specific extensions that require native passthrough.

The coordinator only serializes this CLI's local display. It adds nothing to device writes, Session
history, MCP reads or stored raw logs, and it does not consume keyboard bytes or replay input.
It preserves existing SSH PTY dimensions and resize ownership; observers do not gain resize rights.
Native IME and terminal-specific
rendering require the [separate terminal checks](../development/building-and-testing.md#cli-status-bar-checks).

## `events`

Purpose: stream structured state events from an existing shared Session without attaching a terminal
or reading terminal output.

```text
channelterm events SESSION [--snapshot] [--endpoint URL] [--max-events N]
```

The command writes one JSON event per line to standard output. It first returns retained events,
then waits for later events with a private event cursor until interrupted. Use `--snapshot` to print one bounded batch and exit. `--endpoint` defaults to
`http://127.0.0.1:37099/mcp`; `--max-events` defaults to 128 and must be positive. An overflow
marker line with `dropped: true` means the observer fell behind the bounded event retention window;
continue from its `next` cursor.

```powershell
channelterm events SER-1
```

Events carry Session, file-transfer, terminal-command, and debug lifecycle state. They never include terminal bytes and do not
change `attach`, `terminal_read`, or another observer's cursor.

## `task interrupted`

On the Host account, `channelterm task interrupted` lists managed transfers, desktop SSH file operations executed by that Host, terminal commands,
U-Boot operations and GDB or RSP tasks whose Host exited before recording the end of cleanup.
It also lists managed commands, U-Boot operations and managed or external debugger tasks that submitted input and
ended with an unconfirmed device outcome. Client-executed file leases appear when the Session or
Host stopped before the client confirmed release. Each JSON row has
a `task_id`, state `interrupted` and device outcome `unknown`. A live owner in the same directory
keeps its task private. Inspect the device and any partial results independently. Use
`channelterm task interrupted acknowledge TASK_ID` to remove one reviewed marker. Inspection
and acknowledgement use local storage. Starting a new task requires fresh authorization.

Scripts using `file interrupted` should switch to `task interrupted` and read `task_id` in
place of `transfer_id`. Existing transfer records stay in the same directory.
[Interruption storage](configuration.md#device-task-interruption-records).

## `file`

`channelterm file reload --import-grants` applies profile, live Session and saved Channel file grants on the running standalone HTTP Host. Add `--channel-id CHANNEL_ID` to publish only that Channel's saved file rule on its current owner. See its
[managed transfer grants](configuration.md#managed-file-transfer-grants). The default target uses
the existing local management credential unless `CHANNELTERM_HTTP_AUTH_TOKEN` is set.
An explicit endpoint requires that variable to contain a human management credential and accepts
HTTPS or a numeric loopback HTTP address. The command takes no configuration path. Success takes
effect immediately for new tasks and requests cancellation of active jobs that lost their grants.
Invalid configuration or a denied credential leaves the live grant in place.

With `--channel-id`, the Host confirms that it still owns the same registration at
publication. A different Host or a concurrent handover produces a conflict. To revoke,
remove the Channel rule from the configuration and run the scoped command. A grant
requires the active transfer root to match the configured root. Apply intended root
changes separately with a Host-wide reload. Other Channels and profiles retain their
published permissions. Check affected task status for cleanup and partial results.

Serial `send` and `receive` accept opt-in `--resumable`. This saves a snapshot/checkpoint for files
and directories; it requires an absolute device path and additional storage. `file jobs [--json]`
lists up to 128 incomplete jobs; `--session SESSION` filters by the current Host and serial endpoint.
The JSON object contains `jobs` with `id`, `name`, `direction`, `kind`, `offset`, `total`, `phase`, and `target_recorded`.
Human job listings quote filenames with escaped control characters; JSON fields are unchanged.
`file resume JOB_ID --session SESSION` requires an explicit open serial Session on the saved Host
and endpoint, and uses the saved wire mode. A fresh lease must identify the original registration or
carry the same operator-verified saved Channel binding. Version-1 records are inspection-only.
The command rejects `--wire` and `--resumable` and requires an already open device. Resumable JSON transfer output additionally emits a `checkpoint` record with
`checkpoint_id` alongside the existing `started`/`verified` records. There are no new MCP tools.
See the [resume workflow](../getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)
for snapshot semantics, cancellation, peer tool requirements and uncertain publication handling.
After a retained transfer fails or is cancelled, human output reads the saved checkpoint phase and
confirmed byte count. It prints a literal-quoted command for the named local shell (PowerShell on
Windows, POSIX shell elsewhere) when another explicit attempt is possible. A `publishing` receipt
requires manual inspection; a `completed` receipt reports cleanup concerns without suggesting
resume. Unreadable state is reported as unknown. JSON transfer records are unchanged.

`send` and `receive` accept optional `--json` for desktop integration. Default human output is
unchanged. JSON mode suppresses the local ANSI progress bar and emits newline-delimited records:
`{"type":"started","transfer_id":"FL-..."}` after acquiring the Host lease, and
`{"type":"verified","sha256":"...","resolved_path":"..."}` after verification. A verified
record alone does not prove lease release: consumers must also wait for successful process exit
or the Host's matching final result. Failures retain a nonzero exit status and stderr; stderr is
not a machine-readable protocol. Structured Host events remain the progress authority.

`channelterm file browse [REMOTE_DIRECTORY] --session SESSION [--endpoint URL]` returns one JSON
object with `path`, `entries` (`name`, `kind`: `file`, `directory`, or `other`), and `truncated`.
Omitting the directory selects `.` in a temporary child shell; it does not change the interactive
parent's working directory. The query uses the existing file-transfer lease, never opens a port,
and requires an idle POSIX shell, `stty`, `sleep`, `od`, and `tr`. It returns at most 256 direct
children, including hidden entries. Its 30-second deadline is followed by existing bounded recovery.
See the [file-transfer workflow](../getting-started/file-transfer.md).

Purpose: stream one regular file or directory through an existing shared Session. Files retain
end-to-end SHA-256 verification; directories use a standard tar stream and staged extraction.

```text
channelterm file send LOCAL_PATH [REMOTE_PATH] [--session SESSION] [--endpoint URL]
channelterm file receive REMOTE_PATH LOCAL_PATH [--session SESSION] [--endpoint URL]
```

`--session` accepts a short reference such as `SER-1` or an opaque Session ID. It may be omitted
only when the selected Host has exactly one open Session. No open Session is an error; multiple open
Sessions require an explicit selection. `--endpoint` defaults to `http://127.0.0.1:37099/mcp`. When
`file send` omits `REMOTE_PATH`, its command-oriented default is
`/tmp/cterm/mcp-files/<local-basename>`. An explicit remote path remains authoritative.

The command requires no AI client. It joins an already-open host-owned Session, acquires a temporary
`file-transfer` lease, and leaves the Session open after confirmed cleanup. It does not open a Serial Transport or
start a Host itself. The default `attach` workflow starts the local Host when needed.

Both the standalone command and an attachment shortcut require lease renewal and structured
transfer-event reporting. An attachment missing either capability fails before acquiring a lease.
When transfer and release both fail, the error includes both causes so the operator can check
the original Session's ownership and device state.

`--wire base64|raw` defaults to `base64`, requiring peer `base64 -d` and `tr`; explicit `raw`
retains compatibility for eight-bit links without XON/XOFF. See
[transfer encoding](../getting-started/file-transfer.md#transfer-encoding-and-compatibility).
`--directory-mode tar|files` overrides the [local directory preference](configuration.md#toml-schema)
and affects directories only. With no override, `ask` resolves to TAR without prompting in standalone
commands; `tar`/`files` use the saved choice. `--config` selects the local preference file.
`files` copies a staged
tree without an archive, verifies every file by SHA-256 readback, compares the final manifests,
and publishes exclusively. It rejects `--resumable`. See
[directory modes](../getting-started/file-transfer.md#choose-how-to-transfer-a-directory) for tool
requirements, path/entry limits and cost. Per-file progress includes the current path and verified
file count; `--json` adds `file_progress` records with `path`, `files_verified`, `files_total`,
`transferred`, and `total`. Its final `verified` record includes `checksum_scope: "manifest"`
and `files_verified`. Byte totals exclude directory metadata and wire encoding overhead.
Both directions use bounded acknowledged blocks and display confirmed progress on one refreshed line.
The 20-cell ASCII progress bar includes percentage, transferred and total sizes, speed, and ETA. A
successful regular-file transfer finishes with `Local SHA-256`, `Remote SHA-256`, `Verify`, and
`Saved`; cancellation and failure instead finish the progress line and report the last confirmed
byte count.

While the transfer lease is active, other ChannelTerm writers fail immediately. `Ctrl+C` in a
bundled attachment opens a default-No confirmation; only `y` or `Y` cancels. Cancellation waits for
a safe block boundary, restores the target TTY, removes temporary transfer data, and releases the
lease before publishing its final result. If bounded recovery cannot restore a usable protocol
state, or the file-transfer lease expires, ChannelTerm closes the original Host Session. This also
applies to non-timeout recovery failures such as overwritten output or invalid acknowledgements.
Closure does not prove remote program exit or TTY restoration; verify and recover device state
independently before reconnecting. Exact recovery timing
and failure behavior are documented in the
[file-transfer workflow](../getting-started/file-transfer.md#protocol-and-concurrency-limits).

For a transfer owned by another client, cancellation confirmation has a 30-second Host deadline
that lease renewal cannot extend. Unanswered requests are withdrawn, allowing only a still-valid
original transfer to continue. This is not lease expiry and does not close the Session. The CLI
invalidates its local question at its answer deadline; the next key dismisses the notice without
becoming device input. A late answer rejected by the Host does not imply that transfer resumed:
it may have completed or closed. Already accepted cancellation continues through normal cleanup.

The remote shell must provide `mkdir`, `stty`, `dd`, `wc`, `sha256sum`, and `sleep`; default TAR
directory transfer additionally requires `tar`. The input line must be empty, including any recalled history command.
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
fields are removed without compatibility aliases. Completion includes `sha256`: a regular-file
digest, a TAR-stream digest in default directory mode, or a manifest digest with
`directory_mode: "files"` and `checksum_scope: "manifest"` in per-file mode. The latter also reports
`files_verified`; progress metadata adds `current_file`, `files_verified`, and `files_total`.

Regular files use byte-count and SHA-256 verification. By default, directories use staged tar archives; local
extraction rejects absolute or parent-traversal paths, links, devices, FIFOs, sockets, and other
special entries. ChannelTerm commits a staged destination only after complete transfer and
successful extraction. Default directory completion represents verified tar-stream transfer, not a
stable directory content hash. Per-file mode verifies the tree as described above.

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

A custom inventory endpoint receives an explicitly supplied credential or the credential of its owning foreground Host. Without one, the query is anonymous. A delegated client checks its assigned endpoint before opening an HTTP connection. A failed serial enumeration preserves the available local rows and returns an error from a one-shot text listing. Filtered-out sources are marked as not queried.

Session and debugger inventory queries use the authenticated request without creating or renewing a client instance. A delegated CLI invocation retains its original scope.

Purpose: combine local serial discovery, saved profiles, and an optional MCP Session snapshot
without opening a port or changing configuration.

```text
channelterm list [--transport NAME] [--kind KIND] [options]
```

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--transport` | all | Comma-separated names; unsupported names match no local source. |
| `--kind` | all | Comma-separated `device`, `profile`, or `session`. Human output also accepts `channel` for local catalog definitions. |
| `--endpoint` | `http://127.0.0.1:37099/mcp` | MCP HTTP source for active Sessions. |
| `--config` | default path | Global TOML path selecting the sibling connections directory. Listing creates no file. |
| `--json` | false | Emit one indented JSON result object with all available fields. |
| `--long`, `-l` | false | Show the full MCP endpoint and stable IDs in the Matrix. |
| `--plain` | false | Render one Matrix snapshot without prompts. |
| `--no-mcp` | false | Skip the MCP query and report MCP state as `disabled`. |
| `--help`, `-h` | false | Print command help. |

The human Connections page counts discovered serial ports, saved profiles per protocol, catalog Channels and observed Sessions after filtering. Unavailable discovery or Session counts are shown as unknown. Each discovered local port, saved profile, local Channel definition and live Session has its own row. Profiles, Channels and Sessions sharing an endpoint keep their own identities. If the Host is offline, local resources remain visible and the counts cover the available rows. Zero saved SSH profiles is a normal inventory.

Select a saved profile to connect, a Session to attach, a Channel to inspect its definition, or a discovered port to create a profile draft with the port filled in. A row number followed by `i` shows that resource's details. Use `e` after a saved profile's row number to edit it. Press `i` alone for Host details including the full MCP URL and any query diagnostic.

When the Host inventory is available, the human profile pages show the live reference for a Session opened from that CP-ID. Changing resolved connection settings marks the row as **Settings changed**. Select the live Session to keep using its current settings, or release it and open the profile again. A matching endpoint alone cannot identify the originating profile. Offline inventory is shown as unknown.

The interactive `serial list` scans local ports on entry, on `r` and when returning from a serial profile or connection form. Discovered rows show observed hardware and the baud rate selected for the next connection. A scan error leaves saved profiles visible.

The following inputs apply when a discovered port appears on row 1 in the standalone list.

| Input at the list | Result |
| --- | --- |
| `1a` | Connect immediately using the port and baud shown, without saving a profile. |
| `1b` or `1b=9600` | Edit the baud rate in the list. The editor shows **Current baud** and prompts for **New baud**. Enter applies the value and Esc cancels the edit. An unsaved port keeps its override until it disappears from the scan or you exit the list. |
| `1` or `1c` | Open **Review Serial Connection**. On that page, `a` connects using the draft, `z` saves a profile, and Esc cancels. |
| `1e` | Open a new profile draft with the port filled in. On this page, `a` saves the profile. |
| `1n` or `1n=Bench` | Name the Channel. Confirm to save a serial profile and create or link the Channel. |

Only saved profiles support deletion, default selection and saved wire-setting edits. Bare row selection inside an attachment offers a profile draft for a subsequent connection. See [Find and connect to a serial port](../getting-started/serial-terminal.md#find-and-connect-to-a-serial-port) for the standalone workflow.

The JSON inventory retains its script-facing grouping of local endpoints, configured serial targets and live Sessions. That grouping does not establish a Channel binding.

The JSON object has `mcp` and `items` fields. Each item reports `kind`, `transport`, `target`,
`state`, `occupancy`, `source`, and optional reference, Session, and label fields. For device and
profile rows, `reference` is now the same native endpoint as `target`; it is no longer a generated
`SER-<port>` value. Treat JSON fields as the script-oriented output; the compact table is
presentation-oriented.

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

The standalone Host reads its file service settings from `host-policy.toml`. Reviewed grant entries
require explicit publication by a human manager on the executing HTTP Host. See
[configuration](configuration.md#managed-file-transfer-grants). Shutdown cancels and joins accepted
transfers before closing terminal Sessions. Existing CLI file commands retain their own path access.

Purpose: start a long-running MCP server and own its Session Manager and Device Registry for the
process lifetime.

```text
channelterm mcp [--transport stdio|http] [--listen ADDRESS] [--path PATH] [--connection-policy ask|auto|deny]
```

| Option | Default | Accepted values and effect |
| --- | --- | --- |
| `--transport` | `stdio` | `stdio` or `http`. |
| `--listen` | `127.0.0.1:37099` | TCP listen address used only in HTTP mode. |
| `--path` | `/mcp` | HTTP handler path; must start with `/`. |
| `--connection-policy` | configuration, then `ask` | Explicit `ask`, `auto`, or `deny` override. |
| `--executor-id` | unset | A separately launched HTTP service may reserve the `host_id` in its local `http-host.json` for this process lifetime. Requires a separate catalog. See [Host identity and catalog configuration](configuration.md#saved-channel-catalog). |

Startup checks ordinary defaults and loads or creates `host-policy.toml` and `state.json`, starts serial discovery, registers tools,
and then serves until cancellation or client/process termination. Stdio writes no status text to
stdout. HTTP writes its effective endpoint to stderr and warns when the bound address is not
loopback. HTTP requires the configured Bearer token. An attachment-owned auto-started Host also
returns `X-ChannelTerm-Host-Lifetime: attachment` on authenticated responses; a separately started
Host omits that header.

```powershell
channelterm mcp
channelterm mcp --transport http
channelterm mcp --transport http --listen 127.0.0.1:12345 --path /terminal
```

Important errors include an unsupported transport, path without a leading slash, invalid connection
policy, invalid configuration or state, initial discovery failure, listen failure, and protocol
serving failure. On normal stdio EOF or Host process cancellation, shutdown waits for device
tasks to finish cleanup. After 30 seconds it closes remaining streams to wake blocked I/O.


### Persistent Host idle policy

By default, a standalone HTTP Host immediately releases an idle Session when its final human
terminal monitor detaches or ends. Unattended Sessions use the one-second fallback grace.
Fully idle exit defaults to 30 seconds for a manual launch and three seconds for a desktop
companion. Persistent HTTP Hosts may explicitly select `--idle-session-timeout 30s` and
`--idle-exit-timeout 1m`; zero disables the corresponding timeout. Settings/precedence and restrictions
are in [Host idle policy](configuration.md#host-idle-policy). Attachment-owned Hosts retain their
original owner-driven lifetime. The source label does not authenticate a user or client.

CLI attach registers a monitor use. Active commands and leases remain protected. A bounded read
holds the registration for that call. To keep it open between reads, register an instance and an explicit use.
Plain `list` does not keep devices open. A reclaimed Session cannot be reattached: explicitly open
its endpoint again. A Host that exits does not wake on HTTP traffic. No input or interrupted command
is replayed by cleanup, reconnection or a later launch.

## `debug list`

`channelterm debug list` queries all unfinished external GDB/RSP bridges in one existing MCP HTTP
Host. It defaults to the usual local Host endpoint; `--endpoint URL` selects another Host using
the configured Host credential. Both inventory modes require Host-wide read access. A delegated
instance scoped to a target or operation cannot enumerate the Host. The command does not start a Host, scan OS ports, query other
processes or stdio-only Hosts, or enumerate managed GDB/MI operations and independent gdbservers.

The default table shows `PORT`, `ADDRESS`, `SESSION`, `TARGET`, `STATE`, and the full `BRIDGE` ID.
The address is the actual bound TCP endpoint, including explicit or OS-selected ports outside the
preferred pool. The data and control sockets share one bridge row. Results are sorted by numeric
port, then address and bridge ID. Table metadata escapes control characters; JSON preserves values.

`--json` writes one object with `endpoint` and a `bridges` array. Each entry contains `bridge_id`,
opaque `session_id`, short `session_ref`, serial `target`, `address`, numeric `port`, `state`,
`expires_at`, and `auto_keepalive`. The latter two describe the management heartbeat and recent
helper liveness, not proof of target readiness. Session metadata can be empty during concurrent
removal (shown as `-` in the table). A Session subsequently registered with the same ID supplies
no metadata for the old bridge. No owner, connection token, fingerprint, or descriptor is returned.

`listening`, `connected`, `disconnected`, and `recovering` bridges remain listed until finalization.
`closed`, `failed`, and `restored` records are excluded: their addresses are historical. This is a
snapshot, not a guarantee that a port remains bound after the query. Reads neither renew leases
nor send target bytes; cancelling the query leaves bridge lifetimes unchanged. Listed addresses
still require the authenticated [`rsp-client`](#rsp-client) helper, not a raw GDB TCP connection.

```powershell
channelterm debug list
channelterm debug list --json
channelterm debug list --endpoint http://127.0.0.1:37099/mcp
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

## Named HTTP clients

`channelterm clients grant-ref CLIENT_ID` prints the current credential generation used in
terminal read rules and file permissions. It requires local access to the Host registration store.
A revoked Agent credential has no grant reference. See the [grant example](configuration.md#grant-configuration).

`channelterm clients --help` describes local registration, public JSON listing,
write admission and removal. New Agents start with write admission disabled.
`clients grant CL-...` enables write admission subject to the operation's resource and
control requirements. `clients revoke CL-...` disables it for subsequent requests.
Work already admitted can continue. Publish a Channel withdrawal on its executing
Host to cancel affected uses. **AI Integration > Agent identities > Agent permissions**
changes the same registration setting. Run these commands under the Host's configuration account and
matching `CHANNELTERM_HOST_CONFIG_DIR`. For example:

```powershell
channelterm clients add --name "Board debugging agent" --kind agent --credential-file ./agent-token
channelterm clients list
```

The new credential file is private output; do not commit or paste it into a
terminal transcript. Configure the intended MCP client's Authorization header
from it using that client's secret configuration. A CLI executor may instead
receive it through `CHANNELTERM_HTTP_AUTH_TOKEN`. `clients remove CL-...` revokes
future requests without stopping an in-flight operation. The ID is public and
cannot be used as a credential. See [credential storage and boundaries](configuration.md#independent-http-client-credentials).

### Unified GDB overview (`debug list --all`)

`debug list --all [--endpoint URL] [--json]` queries `debug_overview` with the same ten-second
observation deadline and authentication as the bridge port query. The table includes operation
ID/name, mode, full optional Session ID, independent connection/target/tunnel state, evidence
source, registered client ID, update time, staleness and role-labelled endpoints. Unknown and
non-applicable ports remain explicit. JSON returns `{endpoint, observed_at, operations}` with
the [unified observation contract](mcp-tools.md#unified-debug-observation).

Without `--all`, the existing table, semantics and `{endpoint, bridges}` JSON remain unchanged.
No query starts a Host, GDB or target connection, renews a lease, or scans ports. A Host lacking
the new tool returns an error rather than a misleading empty inventory. See the
[registration workflow](../getting-started/gdb-debugging.md#observe-all-registered-debug-paths).

## Default Session control

Current CLI invocations register instances and supply captured control metadata automatically.
Agent credentials start a fresh scope for each raw write on current Hosts. Invocation shutdown ends remaining owned
scopes best-effort. Renewal failure rejects further calls. Host-managed command/transfer leases
retain their existing recovery boundary. Queued foreground SSH input captures its generation before
waiting and is discarded after rejection. No old payload is retried under a refreshed generation.
Unregistered stdio is read-only. See [migration](../getting-started/http-authentication-migration.md#default-controlled-sessions)
and [control semantics](mcp-tools.md#session-control).

### Connected management menu

Human Matrix pages start with a `[ChannelTerm]` title immediately followed by the scope. Row operations and page operations have separate shortcut groups. Prefix a row operation with its displayed number. Property forms accept the key alone. Tables have a rule below the column headings. Interactive object lists try a standard horizontal table, a compact table with narrower gaps, and a table with key-only headings and a field legend. The renderer measures display cells on each draw. A long Agent name can end in an ellipsis. Details and the permission preview show the full name. Long read-only values can continue below their numbered row. When even the abbreviated columns cannot fit, each row becomes a labelled record. Single-object forms retain their property layout.

The connection banner identifies the endpoint, shared Session reference when available, and Host lifetime. A serial endpoint includes the reported wire format, for example `115200 (8N1)`. The footer releases its scrolling region while the local menu is open. Remote output resumes after leaving the menu.

Shortcuts read left to right, with up to three aligned columns. Refreshing after a resize measures the new width and can reduce the layout to two columns or one. For example, on a populated profile list, `1n=Bench` sets the Channel name for the first row and `1n` opens its editor. A Boolean field such as `[w]* Write` accepts `1w+` and `1w-` as explicit targets. Enter `1w` to review the current and proposed states. At `[Y/n]`, a fresh Enter, `y` or `Y` applies the displayed target, including OFF. Enter `n` or press Esc to cancel. Security-sensitive fields carry an asterisk. Color-capable terminals show their headings in red and emphasize the selected field in bold. Grouped approvals and destructive actions keep their own confirmation flow. The original table stays visible, with arrows beside the row and field. On a property page only the field row is marked. A bare value key accepts a replacement below the table. An empty value prompt or Esc cancels that edit. Explicit empty assignments still clear fields that support them. After a stale review, refresh and select the object again. Collaboration effects retain their explicit approval controls. Property pages omit the row number. Empty lists show only available page actions.

Action and field keys apply to the selected row. For example, only saved profiles accept deletion in a mixed serial list. Enter `?` for examples using eligible rows. A row's `i` action opens its details when available. Details and profile forms retain the reviewed list above the action area. Existing profiles show Current and Draft side by side. New profiles show Input. Use `a` to apply a draft or Esc to discard it. Successful changes fetch the saved data. If the read fails, the last good list stays visible with a stale warning. Press `r` to retry the read. On Serial and SSH lists, `c` with a row number uses the same connection review as selecting the row.

Delete and release confirmations retain the table and mark the reviewed objects. Bulk profile deletion lists the count and endpoints and leaves Channels, grants, trust records and active Sessions intact. If the user defaults change while you review a deletion, refresh with `r` and check the endpoints again. An SSH profile can inherit its port from those defaults.

Use `?` to inspect the commands and examples for the displayed snapshot. The standalone Agent list identifies the local registry when no endpoint is selected. On mixed lists, each example selects a row that supports the operation. Esc closes Help without reloading the underlying objects. Use `r` on management lists to fetch the latest state. On capable interactive terminals, refresh replaces the current menu in place. Receipts remain in history. Long fields wrap at grapheme boundaries. A resize, a frame too tall for the window, or untracked cursor movement starts a fresh frame. Set `cli.menu_refresh = "append"` to always append. `NO_COLOR` disables menu colors. A plain snapshot omits interactive guidance and the prompt. JSON and JSON Lines retain their machine formats.

Press Ctrl+] to open the terminal menu immediately. Enter a number and press Enter. The fixed choices are 1 Connections, 2 Current Connection, 3 Files, 4 AI Access, 5 Settings and 6 Host & Agents. At the root, `t` reviews takeover and `r` reloads the current context. Matrix fields and actions inside each page use the displayed letters. Esc clears a partial line or returns one level from an empty prompt. At the main menu, submit q to quit or ] to send a literal escape byte subject to write authorization. An owner confirms closing its Host. The input dispatcher discards the selection’s trailing bytes. On return to the terminal it also drains already queued console input, including pastes spanning multiple reads.

Choose **2 Current Connection**. When the Host can verify management access and the registration, the `(n) Channel` property supports `n=IMX6ULL` or `n` to edit the name beneath the full property table. An empty value or Esc cancels the editor. For an unbound shared serial Session, review the name, port and Session and press a fresh Enter or `y` at `Create and bind this Channel? [Y/n]:`. To rename a verified binding, review the old and new names and answer `y` at the separate `[y/N]` prompt. The Host keeps the Channel ID, Session registration, selected profile and grants. The page rereads the result, including any partial creation. Use `r` to refresh manually.

Use `c` for **Channel management**, including the catalog, creation form, binding candidates and binding details. If the name already exists, choose **Bind existing** to review compatible candidates. For SSH, the saved pin must match the Host-owned connection before binding. Private or restricted attachments show the reason naming is unavailable. A selected profile has its own edit action for the next connection.

The standalone configuration menu likewise accepts numbers 1–6 for Serial, SSH, Terminal, File, CLI and storage information. Storage information shows the selected files, schema versions and current revisions. A standalone root accepts q to quit. Nested pages use Esc to go back.

Inside the menu, **Connections** lists the local profiles alongside registrations visible to this attachment. Use the same profile forms to save edits for the next connection. Opening a fresh login uses the standalone CLI. On an interactive console, **Connections** can switch to another open Session on the same authenticated Host. The CLI confirms the registration, prepares the new attachment and checks read access while the original is still open. It drops pending console input, ends the old view and starts fresh output cursors. Failed preparation leaves the original attachment available. The foreground SSH owner retains Host shutdown responsibility and releases its original PTY resize watcher when switching.

Administrative pages use the original authenticated operator connection to this Host. Temporary permissions apply to the selected Agent issuance and Session registration. Collaboration shows all effects of a grouped approval before changing its state. An ordinary attachment can quit without closing the shared Session. The owner of a foreground Host or private connection receives an additional confirmation describing what will close.

AI Access shows the selected grant lifetime and effective access separately. Use `f` for the file matrix, or enter a row followed by `f` to review file grants for that Agent issuance below the parent list. Use `c` for collaboration and `h` for human control.
On the temporary **terminal permissions** list, enter `1+` or `1-` to enable or disable the applicable terminal fields of row 1. Enter `all+` or `all-` to review the displayed agents together. Read, Write and Exec are available on serial and SSH. Serial also supports U-Boot and RSP. Fields already at the target and unavailable fields are counted separately. Arrows identify each changed cell. A fresh Enter or `y` at `[Y/n]` applies the preview. Use `n` or Esc to cancel.

The scope is the displayed live registration, including its verified Channel binding where present. File permissions, persistent SSH grants, Agent admission, collaboration and both Valves have separate controls. Configured ON can coexist with **Blocked by Master Valve**. Shared effective status appears once when identical. Different effective states and existing collaborations stay with the affected Agent.

The CLI rechecks the selection before writing. The Host checks each Agent's reviewed identity, issuance, registration and prior terminal values and publishes the changes together for that Agent. A conflict stops remaining agents. Previous successes stand. A missing reply is reported as unconfirmed. The list reloads after success or failure. If that read fails, `r` retries the read. Agents added after the preview are outside the operation.

Each new file grant displays the executing Host's root for confirmation. A
verified saved SSH Channel with a designated executor supports changing the
grant lifetime with `l`. The per-Agent `v` action reviews catalog visibility
and accepts a separately reviewed SSH login-policy file for SSH resources.
Grant receipts report configured and effective operations and pending cleanup.

Host & Agents manages the Master Valve for the entire Host. AI Access offers a Channel Valve action when the current Session has a verified binding.
Use a row and an explicit sign such as `1v-`. Current Connection shows the registration,
verified resource, selected profile ID and Host. Its `e` action reads recent
events and `d` saves diagnostics to a new local path with raw terminal contents
excluded. Missing binding information appears as `Channel unknown`.

### Human interruption from an attachment

With a current authenticated Host, `Ctrl+] t Enter` captures the full Session ID, control version and
operation ID, shows the target and asks `[y/N]`. Only `y`/`Y` submits that captured request. Input
received with the shortcut or confirmation is discarded, including pasted tails. Changing or
finishing the operation while the question is open cannot retarget the request. Human takeover
requires a live **user** instance with management permission.

The local dispatcher remains responsive to escape commands during managed commands. While a
control request is pending it discards ordinary input; `Ctrl+] q Enter` detaches. It queries the original
result for up to twelve seconds, then leaves uncertain input paused. `Ctrl+] 4 Enter`, then `h` and `i` queries the same
original takeover again without repeating the mutation. Successful recovery still requires a
fresh writable Host observation before local input resumes. An expired/unavailable result is
unknown, not proof of failure or permission to retry. The key is shown locally; after leaving the
attachment, an authorized MCP reader can query it while Host retention lasts.

The controlling instance uses `Ctrl+] 4 Enter` then `a` to confirm allowing **new** AI operations. A different instance must explicitly take over first. It never restarts a cancelled
operation or restores discarded input. Ordinary Ctrl+C retains its existing behavior. During a
file transfer owned by this local attachment, Ctrl+C opens the safe file-cancellation
confirmation; this cancels that transfer rather than acquiring
a persistent human pause. Finish recovery before a later Session takeover. Direct private serial
input reports these shared-control shortcuts unavailable.

Managed command, serial-transfer and debug takeover follows the Host recovery contract. Unknown
external work or unconfirmed recovery can isolate the original Session. Attach reports cleanup in
progress, confirmed closure, failure or unknown outcome and keeps input paused on failure. Neither closure nor a
recovery result proves that remote background jobs or a reboot stopped. Dedicated SFTP/SCP
commands retain their existing process cancellation on their private connection and never send
Ctrl+C into the shared terminal.
