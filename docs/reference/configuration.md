# Configuration Reference

## Desktop client repair state

The file adapter stores `mcp-repair.json` beside the local `http-host.json`. Its lock serializes
local repair operations. The version 2 marker records the selected endpoint, Agent ID, exact file
and its before/after fingerprints before atomic publication. Successful completion removes the marker.
Opening a preview only reads local state. Confirmed recovery can reconcile the recorded file
for the same Host and identity. Legacy records and unexpected file contents require manual review.
See the [desktop repair workflow](../getting-started/mcp-server.md#desktop-client-setup-and-repair).

## Host configuration files

ChannelTerm keeps connection configuration, connection policy, user preferences and explicit
managed file-transfer grants in one `config.toml`. It separately stores
automatically managed device identity state.

Diagnostic archives are ephemeral Host memory, not files under the configuration directory.
Their fixed retention limits and explicit raw-content opt-in are documented in the
[diagnostic export contract](mcp-tools.md#terminal_export_diagnostics). There are no new persistent
configuration fields or automatic raw-terminal logging settings.

## Saved Channel catalog

By default, `channels.json` lives beside `http-host.json`. Set `CHANNELTERM_CHANNEL_CATALOG_DIR` to an absolute directory on the local machine to share definitions, discovery grants and execution locks between Hosts with separate HTTP credentials. Set it for both the serving Host and local catalog commands. Selecting another directory leaves existing files in place. Each Host continues to use its own authentication directory and interruption records. Restoring a catalog can restore saved metadata visibility for a still-valid issuance. It cannot authenticate a retired credential or restore a runtime grant.

The catalog holds up to 512 terminal definitions in creation order, each with a random ID, exact case-sensitive nickname, backend and endpoint. SSH also stores a port (default 22) and an optional `ssh_host_key`. Binding an SSH terminal requires the pin. It is the SHA-256 fingerprint of the exact SSH public key blob accepted during the handshake, including the certificate blob if a host certificate is presented. Confirm the expected value independently. A replacement key or certificate requires a new saved resource. Concurrent writers lock the catalog and publish the complete replacement atomically. [Catalog commands](cli.md#saved-channels).

A service operator can designate one running HTTP Host with `mcp --transport http --executor-id H-…`. Use the exact public `host_id` from its private authentication directory. Both the authentication directory and the catalog directory must exist and be disjoint, including through symlinks. Keep the authentication directory private to its local service account. Another process selecting the same identity fails startup while the first holds it. Normal shutdown keeps the reservation through cleanup and process exit releases it. Reserving an identity grants no SSH login, Session access or device operation.

Version 3 records retired nicknames and their previous Channel IDs in `retired_names`.
Only the local catalog contains this history. A version 1 or 2 file stays untouched on read.
Its first successful edit saves the exact original bytes as `channels.json.v1.bak` or
`channels.json.v2.bak` before publishing version 3. A conflicting backup blocks the edit.
Version 1 has no SSH pin. Existing pins and grants in version 2 survive the upgrade.
Nickname history starts with the first version 3 edit. Unknown and malformed catalogs reject
edits. To return to an older binary, stop the Host and catalog writers, save the current file
separately and restore the corresponding backup. Later edits belong to the newer file.

Each resource can record discovery grants for up to 128 Agent IDs in the catalog. A grant is bound to the current credential generation. Catalog upgrade preserves those grants and adds no new permissions. Subsequent authenticated requests see withdrawals, and a rotated or revoked credential loses access. Removing the resource deletes its grants. Creating a saved definition performs no device I/O.

The running Host can associate a verified open Session with a saved ID. That association is
held in memory and expires with the registration. See [binding a saved Channel](cli.md#saved-channels).

Hosts sharing the local catalog coordinate bindings through OS locks in the adjacent
`channel-owners` directory. The empty lock files have stable names derived from the
Channel ID and backend identity. Their presence survives process exit; only the OS lock
indicates ownership. Preserve these files while any participating Host is running.
Runtime connections, grants, Sessions, tasks and leases stay with the executing Host.
SSH operations also reserve the verified peer key and connected address. Windows uses
global named kernel objects and Linux uses abstract socket names in the same network
namespace. macOS uses persistent, read-only `/var/tmp/channelterm-ssh-*.lock` files with
descriptor locks. The file must belong to the Host's OS account or root. A Host running
under another account refuses an existing user-owned file. Preserve these files while
Hosts are running. A cache or configuration
directory override cannot select a different reservation namespace. A standalone file
command uses its own execution owner. Stop previous Host versions before upgrading all
participating processes. A successor authenticates the peer and obtains fresh ownership.
A successful file-policy reload confirms publication on the addressed Host. Revoking a
credential globally requires confirmation from all affected Hosts before reporting completion.

### SSH login delegation

The default is manual connection. An authenticated human manager can publish an SSH login policy for one saved Channel and one Agent credential issuance. `on-demand` lasts until this Host exits. `persistent` additionally requires a separate HTTP Host launched with its matching `--executor-id`. The service waits for a new authorized request after every restart. A successful request opens a PTY shell, so normal target login hooks can run. Terminal observation, input, commands, files, debugging and control remain independently authorized on the exact registration.

The Host snapshots the administrator's approved account, address, port, server fingerprint, client key fingerprint and absolute private-key and known-hosts paths. Each request checks current credential registration and target definition. A newly loaded key must match its approved fingerprint. A reused socket must also match the verified server key, current trust database, account and original login key. A changed client key requires fresh approval and a fresh connection. A change to previously pinned server identity requires a new saved Channel.

Persistent authority lives in a protected sibling of the resolved HTTP authentication directory. For an authentication directory named `bench-host`, the sibling is `.bench-host-ssh-authority`. Keep this directory on local storage under the service account's control and outside backups restored as ordinary configuration. The designated Host rejects overlap with the HTTP, catalog or TOML configuration directory. An on-demand policy stays in memory. While that Host is running, it also checks a random issuance marker in the same protected directory. The marker grants no login by itself. Credential rotation or removal invalidates the old issuance's durable logins even while the executor is offline. Restoring the HTTP manifest, registry, catalog or TOML alone cannot restore a withdrawn persistent login. Replacing the security authority itself from a privileged backup requires separate administrative recovery.

Publishing `manual` withdraws the selected issuance's connection permission and cancels its pending setup. The management response acknowledges publication. An SSH login that had already completed can have real effects. Independent work on an established registration keeps its own lifetime. Explicit disconnect closes the original connection under the normal cleanup contract. [Policy publication and requests](cli.md#saved-channels).

### Persistent SSH business authority

A designated executor stores explicitly approved business operations alongside the issuing Agent credential's SSH login authority. The administrator pins the executor ID, Channel ID, credential ID and generation, SSH account, port and server key. File permissions pin the absolute Host transfer root and each protocol/direction pair. Keep the root and its parent directories under trusted Host administration. Old catalogs, ordinary configuration and login delegations contain no implicit business approval.

An Agent with login permission calls `channel_connect` to activate its business policy on the verified registration. Each Agent must make its own call. A file permission is effective only under its approved root. The Host checks the write ceiling and the conditions for each operation. Terminal takeover fences the shared stream. Independent SSH file tasks retain their own permissions and connection references. Activation creates no task. An interrupted task retains its recorded outcome.

An explicit management import turns reviewed TOML entries into temporary records on the addressed Host. A saved Channel record lasts for its verified registration. A dedicated file profile record lasts for the Host process and its approved root and profile. Startup loads service settings with an empty temporary grant set. An ordinary `file reload` preserves only scopes whose root and target remain unchanged. Explicit bulk file imports replace the temporary file records, including records created interactively. The original TOML stays on disk until its owner edits it.

Use `channelterm grants` to inspect both lifetimes and revoke one operation or all business permissions across them. A successful revocation fences admission and schedules cleanup. The protected store retains the withdrawal when ordinary files are restored. Only another explicit approval can create a new record. Rotation, removal and revocation also record the successor issuance or retirement in this domain. Rolling back that authority together with the ordinary registry exceeds this protection. [Management requests](cli.md#business-grants) and [credential recovery](../getting-started/http-authentication-migration.md#agent-credential-retirement-and-backups).

Existing installations have no protected retirement history for actions taken before this version. Rotating an existing identity or revoking its active issuance on the upgraded Host establishes its protected continuity record.

## Saved Channel terminal permissions

An Agent needs an explicit terminal read permission to inspect a bound Channel's
live registration, output, activity, events or diagnostic archive. Get the current
credential reference with `channelterm clients grant-ref AGENT_ID`. Replace the
example IDs, endpoint and reference with the operator-verified values.

```toml
[terminal_access."CH-0123456789abcdef0123456789abcdef"]
endpoint = "/dev/ttyUSB0"
read = { "CL-0123456789abcdef0123456789abcdef" = "<64 lowercase hex digits>" }
# Enable raw input only for an intended writer with Host writes enabled.
# write = { "CL-0123456789abcdef0123456789abcdef" = "<64 lowercase hex digits>" }
# Serial registrations support independent grants for an external bridge and managed boot entry.
# rsp = { "CL-0123456789abcdef0123456789abcdef" = "<64 lowercase hex digits>" }
# uboot = { "CL-0123456789abcdef0123456789abcdef" = "<64 lowercase hex digits>" }
# Grant the managed terminal_exec operation independently.
# exec = { "CL-0123456789abcdef0123456789abcdef" = "<64 lowercase hex digits>" }
```

For SSH, set `endpoint` to the saved `USER@HOST` and include the exact saved
`ssh_port` and verified `ssh_host_key`. Each Channel accepts up to 128 credential references per terminal operation. After verifying and binding the registration, publish with
`channelterm channel reload-terminal CHANNEL_ID` on its executing Host.
Repeat publication of this TOML rule after each new binding. Removing a reader or the entire rule
and publishing again cancels that reader's pending observations. A failed
publication leaves the current permission in force. Credential rotation requires
a fresh entry. Human management and local operator access remain available.
While the original registration is closing and its owner still holds the
resource for cleanup, the owner can withdraw individual archive readers.
Adding readers or publishing device operations requires a verified open registration.

Discovery, file operations, terminal read, raw input and managed commands have independent permissions.
Raw input, a client-issued lease and a standalone Agent control scope require `write`
for the exact credential issuance and registration. Raw input can execute shell commands.
Removing that writer and publishing again fences queued writes, cancels affected scopes and leases,
and preserves partial effects. An untouched terminal lease can release the stream. If a partial
command may remain, the Host closes the affected registration. A new grant requires fresh admission.
A managed command requires its own `exec` grant and Host write access. Withdrawing it cancels affected commands. The Host allows bounded cleanup and isolates the original stream if device I/O stalls.
External GDB bridges require `rsp` on the serial registration and Host write access. The bridge keeps its grant after the starting client disconnects. Withdrawal cancels the relay and closes the original Session. A later grant requires a new bridge request.

Grant `rsp` only to a client trusted with the full bidirectional debug protocol on that endpoint.
The relay passes target-supported monitor and vendor commands. It cannot enforce read-only access
or limits on individual debugger actions.

Managed boot entry requires `uboot` on the serial registration and Host write access. Reboot mode additionally requires `exec` because the caller supplies a shell command. Diagnostic capture additionally requires `read`. The executing Host cancels the task when any required grant is withdrawn. Republishing a grant admits only new tasks.
Terminal read includes attachment events and explicit observe/monitor uses and requires no
Host write grant. An Agent loses its registered observations when their read grant is withdrawn.
For an unbound Session, the executing Host keeps each Agent's temporary terminal
permissions in memory. Closing the Session, binding it to a saved Channel,
or stopping the Host ends those permissions. A local operator can inspect the
terminal. An explicit stdio observer can inspect unbound Sessions subject to the manual-only policy.
Device commands and debugging have separate admission checks and can produce
their own output. [Grant temporary Session access](cli.md#temporary-session-terminal-access).

## Device task interruption records

Each serving Host, including a foreground SSH Host, records tasks before device work in
its Host configuration directory. Recorded tasks include managed transfers, client-executed
Session file leases, dedicated SSH file operations executed by the Host for the local desktop,
terminal commands, U-Boot operations and GDB or RSP tasks.
The existing `transfer-interruptions-v1/`
directory holds an empty `TASK_ID.pending` file per task. IDs begin with `FT-`, `FL-`, `CMD-`,
`BOOT-`, `DBG-` or `RSP-`. The owner holds an OS file lock through cleanup. Ordinary completion removes the
marker. A desktop SSH file operation keeps its marker through the dedicated login and release of
its reference to the original registration. Host exit during this interval leaves an interrupted
record with an unknown outcome. A client file lease lost to expiry, Session closure or Host exit retains its marker with
an unknown device outcome. A command also retains its marker after a failed nonzero startup write or
unconfirmed shell recovery. A boot operation retains its marker when it submitted input and could
not confirm the device outcome. A terminal or external RSP grant cannot authorize local managed GDB. Managed Agent target grants are unavailable. A managed GDB task retains its marker after any submitted shell
input until the Host verifies shell recovery. An external bridge retains its record if it submitted serial input and ended without verified restoration. Closing a failed debugger or its Session releases the
marker for operator review. A managed serial task has a single `FT-` marker. The operator can
inspect a surviving marker and acknowledge
it locally. Storage must support OS locks. A full (512 pending records) or unwritable directory
rejects new tasks before device I/O. The markers contain no payloads, command text, device
paths, credentials or authority to replay a task. [Operator commands](cli.md#task-interrupted).

## Managed file-transfer grants

### Grant configuration

Managed MCP transfers are disabled until the Host's `config.toml` contains an absolute existing
`file_transfer.root`. On a running standalone HTTP Host, save the file and run
`channelterm file reload --import-grants` with human management credentials to import reviewed grants. To update only service settings, use `channelterm file reload`. The Host reads its own startup
configuration path and applies only `[file_transfer]`. Removing the section or clearing the
root disables new managed transfers. A disabled service also withholds saved-Channel file
permissions and control proofs, even if the rule entries remain in the file.
Tool paths are relative to this directory, on the Host rather than the MCP client's machine.
This is a read/write grant to authorized clients, not a per-request consent prompt: use a dedicated
directory and control who can modify its contents.

```toml
[file_transfer]
root = '/srv/channelterm-files'

[file_transfer.ssh.board]
user = 'operator'
host = '192.0.2.10'
port = 22
private_key = '/home/operator/.ssh/id_ed25519'
known_hosts = '/home/operator/.ssh/known_hosts'
```

The profile supplies connection settings. Before an authenticated client can start a
dedicated transfer, the operator must also grant the required operation. Obtain the
server's OpenSSH SHA256 host-key fingerprint through a trusted channel. On the Host,
use `channelterm clients grant-ref CLIENT_ID` for the current credential generation.
For example, to allow this client to upload over SFTP, replace the placeholders below.

```toml
[file_transfer.profile_grants.board]
user = 'operator'
host_key = '<verified OpenSSH SHA256 fingerprint>'
allow = [
  { client_id = "CL-example", credential_generation = "<64 lowercase hex digits>", protocol = "sftp", direction = "send" },
]
```

The grant names a configured profile and must match its account. The Host checks both
the pinned key and `known_hosts` before client authentication. Existing profiles remain
readable. Profile permissions last for the current Host process. After each restart
an administrator must review the profile rules and explicitly publish them with
`channelterm file reload --import-grants`. Restoring an older configuration and starting the Host
leaves Agent profile access disabled.
Removing a permission cancels active jobs that require it. Credential rotation requires
a new grant for the replacement credential.

To grant an authenticated SSH Session on the same standalone HTTP Host, log in through the
desktop or `channelterm ssh --shared`. Verify the device, then copy `session_id` and
`registration_generation` from the same row of `channelterm list --json` on that Host.
On the Host account, run `channelterm clients grant-ref CLIENT_ID` to obtain
the current credential generation. The command prints a non-secret reference. Keep the
bearer token in its private credential file.

This example permits an SFTP download from the board into the Host root. Replace the
Session ID, registration generation, client ID and credential generation with the actual values. Add one
`allow` entry for each intended protocol (`scp` or `sftp`) and direction (`send` or
`receive`). Publish the saved configuration with `channelterm file reload --import-grants`.

```toml
[file_transfer.live_sessions."0123456789abcdef0123456789abcdef"]
reference = "<registration_generation from the verified Session>"
allow = [
  { client_id = "CL-example", credential_generation = "<64 lowercase hex digits>", protocol = "sftp", direction = "receive" },
]
```

The Host checks both registration identifiers and the authenticated credential issuance.
Managed serial transfers use the same table. Select the board's current opaque Session ID
and registration generation, and set `protocol = "serial"` with `direction = "send"` or
`"receive"`. After upgrading, explicitly grant each intended direction and reload
before starting an external serial file task. A known port or a Host write grant
alone cannot authorize the transfer. Reconfirm the board after reconnecting.
Replace any old `SER-1` or `SSH-1` value in `reference` after verifying the live registration.
Reload rejects short references and stale generations, including after a Host restart. It leaves
the original TOML untouched. Credential rotation and a later SSH login each require explicit new authorization.
The previous client-ID list format is rejected. Keep a copy of the original TOML,
replace each old list with the intended permissions, then reload. An invalid candidate
leaves the running policy in force. To withdraw all live grants, remove the live tables and reload.
An admitted file task can outlive the remote shell. Its original grant can be retained or
revoked on reload while that connection still exists. New starts require an open Session.
Remove stale live entries before granting new Sessions. Agents need Host write access and the applicable protocol, direction and root authorization. For a registered HTTP Agent's serial file request the Host claims the idle stream for the original registration and holds it through worker cleanup. Clients supplying instance metadata must also supply the corresponding control proof. Independent SFTP/SCP uses a task-scoped connection reference and needs no PTY control proof. Remote filesystem access is limited by the logged-in account.

### Persistent Channel file permissions

To reuse a permission after reconnecting, save a rule keyed by the immutable Channel ID.
Copy the endpoint from the saved Channel. For SSH, also copy its port and independently
verified host-key fingerprint. Replace all example identifiers and the fingerprint.

```toml
[file_transfer.channel_grants."CH-0123456789abcdef0123456789abcdef"]
endpoint = "operator@board.example"
ssh_port = 22
ssh_host_key = "<verified OpenSSH SHA256 fingerprint>"
allow = [
  { client_id = "CL-example", credential_generation = "<64 lowercase hex digits>", protocol = "sftp", direction = "receive" },
]
```

For serial, specify the saved serial endpoint and use `protocol = "serial"`. Omit both SSH fields.
Verify the new registration, bind it to the saved Channel, then run `channelterm file reload --import-grants`
on its executing Host. A new binding receives TOML file permissions only through management reload.
The Host checks the rule against both the catalog and the target it verified at binding.
A Channel rule and a live Session rule for the same binding cause the reload to fail.
To change only this Channel, save the rule and run `channelterm file reload --import-grants --channel-id CHANNEL_ID`
on the executing Host. Removing the rule revokes its published file permissions. A Host
without this binding rejects the scoped request. Granting requires the configured root
to match the published Host root. Removing the rule can proceed with a pending root edit.
Credential rotation requires an explicit grant for the replacement credential.

On Windows, use absolute paths such as `root = 'D:\Transfer'` and absolute Windows key/trust paths.
SSH names select fixed destinations; omitted/zero port means 22. Authentication is noninteractive
key authentication with strict existing `known_hosts` verification. This tool has no password,
key-passphrase or unknown-host acceptance callback. Configure trust and credentials locally first;
never put key contents in TOML or pass credentials to an AI.

Standalone Host startup and grant reload both reject unknown fields anywhere in `[file_transfer]`,
including individual permission entries. Correct the file and retry if validation fails.
Startup reads service settings from TOML. Publishing the permission tables requires an explicit management import after startup.

Reload requires a valid TOML document. The Host checks the root directory
and validates every named SSH profile, including its local key and trust files,
without connecting to the destination. A failed check preserves the entire previous grant.
Each newly admitted job uses the published root and endpoint grants together. Changing or
disabling the root cancels existing jobs. Changing or removing a named SSH profile cancels
its jobs. Removing a live permission cancels jobs that need that registration, credential
generation, direction and protocol. Choosing a protocol automatically for a saved Channel uses
these same grants. A reload never moves an existing task to another protocol.
Other jobs continue. Cleanup proceeds asynchronously and partial files can remain.
Stdio Hosts load file service settings at startup. Explicit grant management requires a standalone HTTP Host.

An omitted section stays omitted when saving configuration. Foreground `channelterm ssh` sharing
Hosts do not enable these grants; use a standalone MCP Host. HTTP write grants are additionally
required to start/cancel owned tasks. The separate `file_transfer action=interrupt` path requires
a live user instance with management permission and cancels exactly one independent Host-managed
SSH task across clients; it adds no config field or private-status access. Listener defaults,
authentication and existing CLI transfers do not change. See [the MCP contract](mcp-tools.md#file_transfer) and
[workflow](../getting-started/file-transfer.md#managed-mcp-transfers).

## Paths

The default directory is the platform directory returned by Go's `os.UserConfigDir`, followed by
`channelterm`.

- User configuration: `config.toml`
- Managed device identity state: `state.json`
- Public HTTP Host identity: `http-host.json`
- Retired shared credential: `http-auth-token` (retired installer cleanup only)
- Independent client registrations and local credential: see [HTTP clients](#independent-http-client-credentials)
- Opt-in client transfer snapshots and checkpoints: `transfers/<24-hex-job-id>/`

Transfer checkpoints are separate from connection configuration and Host Session state. They contain
local/device paths, a non-secret Host/serial endpoint binding, wire mode, byte counts and SHA-256
digests; never credentials. Upload snapshots and download partial files are stored as `payload`;
directory records may also retain `storage_bytes` and `storage_entries` for capacity estimates.
Version 2 records include `target.registration` from the original file lease, plus `target.channel_id`
when the operator had a verified saved binding and independent catalog management access. These
identifiers grant no permission. Version 1 remains readable for inspection. Starting a new transfer
creates a separate record and leaves the old payload intact. Both formats may include `origin`,
the original public client/instance/operation summary.
It contains no instance proof or lease owner, is bounded on load, and is a local report rather
than Host-authenticated history. Resume does not replace it with the current initiator. Older
records without it remain unknown; older binaries may discard this optional field when saving.
Older records remain readable; until their archive is local, missing directory counts use a
conservative TAR-header bound for space checks.
`checkpoint.json` is replaced from a synced temporary file and an OS-backed `lock` excludes another
worker. POSIX directories/files use owner-only permissions; Windows uses the user's profile ACL.
GUI and CLI on the same OS/user share these records. WSL and Windows have separate user directories.
`--config` does not relocate checkpoints. Storage survives process restarts; this is not a guarantee
against power loss or storage corruption. Hash failures stop recovery.

Successful jobs retain a small completion receipt but are hidden from `file jobs`; their payloads
are removed. Interrupted jobs do not expire automatically. To abandon one, stop its worker, inspect
its destination if publication was uncertain, and remove only that job's local directory and its
owned remote staging directory described in the [resume workflow](../getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories).
No CLI/GUI action recursively removes arbitrary device paths or a published destination.

Operator-authorized CLI and MCP serial opens use `LoadOrCreate`, which creates a minimal `config.toml` with owner-only
file permissions where the platform honors them. `channelterm list` treats a missing configuration
file as an empty profile list and does not create it. `channelterm install` also calls the same
`LoadOrCreate` implementation: it creates a missing minimal file, preserves an existing valid file,
and reports malformed configuration without resetting it.

`--config` and MCP `config_path` select an alternate TOML path for that operation. They do not move
the default `state.json` or HTTP authentication directory.

`channelterm uninstall` preserves configuration and credential files. `channelterm uninstall --purge` explicitly
removes the default `config.toml`, `state.json`, `http-auth-token`, and their known adjacent lock
files after confirmation. It never recursively removes unknown files from the configuration
directory and does not edit third-party MCP client configurations. Independent client registration
stores, `http-host.json`, and their `.local-token` files are preserved by this existing purge operation. When retiring
a Host domain, stop its Hosts and deliberately remove only that domain's registration/local-token
files; do not delete other Host domains or client exports. The separate `install.json`
ownership manifest is installer state rather than user configuration; see the
[CLI reference](cli.md#install-and-uninstall) for its platform paths.

`CHANNELTERM_HOST_CONFIG_DIR` selects an absolute HTTP authentication directory; by default it is
this platform's `channelterm` directory. It affects the Host, local `clients` administration and
implicit CLI/Electron credential lookup, not TOML, device state, endpoint selection or SSH keys.
Hosts using the same directory share one authentication domain; separate directories isolate them.
`http-host.json` contains version 1 and a random public `host_id` (`H-` plus 32 lowercase hex digits).
The ID selects `http-clients-<host_id>.json` and its adjacent `.local-token`; it is not a secret.
Do not edit or delete the identity manifest to rotate a client credential.
After rotating an Agent credential, reconnect with the new token and register a fresh client
instance. Discard previously issued instance proofs and pending child delegations.

The client override `CHANNELTERM_HTTP_AUTH_TOKEN` can authenticate an explicit target Host.
The Host never reads it as a shared access secret. Agent credentials use 32 random bytes;
only SHA-256 digests are persisted in the Host registry. Issuance returns a credential once.
A registered Agent uses its public client ID as its `agent_id`. Two identities with the same
product have independent credentials, status and display names. Environment references and
service names for automatic setup are derived from the identity, with the endpoint included in
the environment-variable hash. Stdio uses no HTTP credential.

Initialization locks the manifest and publishes it after the new store. Retired token files
are ignored. A corrupt manifest or missing store fails closed.
See [Agent setup](../getting-started/http-authentication-migration.md).

## TOML schema

```toml
[serial]
default = "board"

[serial.profiles.board]
port = "COM8"
baud = 115200
data_bits = 8
parity = "none"
stop_bits = "1"
flow_control = "none"
wake = false

[connection]
default_policy = "ask"
```

`[serial]` and `[connection]` contain connection settings. Local transfer preferences are separate
from connection settings and the managed Host grants above:

```toml
[preferences.file_transfer]
directory_mode = "ask" # ask (default), tar, files
```

The preference is shared by CLI and Electron under the same local OS user. It does not configure
the remote Host or grant access. `ask` prompts only in interactive preferred-mode shortcuts and GUI
directory transfers; standalone file commands resolve it to TAR without reading stdin. `tar` uses
an uncompressed archive and extracts it after transfer; `files` copies the tree with per-file
verification. Explicit `--directory-mode tar|files` and explicit shortcut choices override this
preference. SFTP/SCP continue to use recursive copies.

`channelterm file preferences --directory-mode ask|tar|files` saves only this preference using the
existing locked read/merge/write transaction. Omit the mode to read it; `--json` emits only
`{"directory_mode":"ask"}` (with the resolved value). `--config PATH` selects a different local
file for this command or standalone `file send`/`receive`. Electron and interactive preferred-mode
shortcuts use the platform default config file. Reading a missing file returns `ask` without
creating it; invalid values or malformed TOML fail rather than resetting configuration. Changes
apply on the next transfer/settings read without restarting the Host. Existing files may omit the
section; saving an unrelated serial profile preserves an existing preference and does not add an
empty preferences table.

| Field | Meaning | Resolution default |
| --- | --- | --- |
| `serial.default` | Profile selected when no profile name is supplied. | none |
| `serial.profiles.<name>.port` | Operating-system serial endpoint. | none; required after resolution |
| `baud` | Positive baud rate. | 115200 |
| `data_bits` | `5`, `6`, `7`, or `8`. | 8 |
| `parity` | `none`, `odd`, `even`, `mark`, or `space`. | `none` |
| `stop_bits` | `1`, `1.5`, or `2`. | `1` |
| `flow_control` | `none`, `software` (XON/XOFF), or `hardware` (RTS/CTS). | `none` |
| `wake` | Send one carriage return after a new connection. | false |
| `connection.default_policy` | Discovery response policy: `ask`, `auto`, or `deny`. | `ask` |

An unknown named profile and an invalid connection policy are errors. Invalid serial values are
rejected before a physical open.

## Precedence and saving

Serial settings resolve in three steps:

1. Select the named profile, otherwise the default profile, otherwise no profile:

```mermaid
flowchart TB
    named{"Named profile?"}
    named -->|"Yes"| selected["Select named profile"]
    named -->|"No"| fallback{"Default profile?"}
    fallback -->|"Yes"| defaults["Select default profile"]
    fallback -->|"No"| empty["Use no profile"]
```

2. Fill omitted fields from built-in serial defaults.
3. Apply explicitly supplied CLI/MCP overrides.

Named and default profiles are alternatives, not inheritance layers. For example, if the default
profile uses 9600 baud but a different explicitly selected profile omits baud, the selected profile
uses the built-in 115200 baud. It does not inherit 9600 from the default profile. An unknown selected
profile is an error rather than a fallback to another profile.

Only explicitly present flags or JSON properties override profile values. The port in a target-first
`connect` or `attach` operation is always selected by that native serial target.

Terminal `--encoding`, `--view`, and `--description` are client-local invocation settings;
they are not profile fields and are not persisted by `--save`.

`--save NAME` or MCP `save` writes the final resolved profile before opening the transport. It
creates or replaces `serial.profiles.NAME`. If `serial.default` is empty, the saved name becomes the
default. Other connection opens leave existing configuration read-only.

Writes use a synchronized temporary file in the same directory followed by replacement. Unix targets
provide atomic rename and directory synchronization. Windows receives a fully synchronized
replacement file but Go does not guarantee that the final rename is atomic and does not expose a
portable directory-sync operation. Profile saving also holds an adjacent `config.toml.lock` file
across the latest read, profile merge, and write, so concurrent ChannelTerm processes preserve
unrelated profile updates. Lock files contain no configuration or credential data.

Automatic edits, including profile saves and preference changes, read the whole file before
writing it. If the file contains an unrecognized TOML field, the edit returns an error and
preserves the original bytes. Use a version that understands the field, or review it manually
before retrying. Ordinary read-only loads can still use recognized settings. Explicit grant
reloads validate the requested permission section.

The [desktop profile API](gui-host-api.md#serial-profiles) also uses this configuration and lock.
It reads resolved profiles without creating a file, saves explicit settings without opening hardware,
and can select an existing default. Replacement requires explicit GUI confirmation. The GUI applies
a selected profile to editable fields and sends those fields as overrides; it resets wake to off
until explicitly selected. GUI display/encoding preferences are not saved in serial profiles.

Saving a serial profile does not create an empty `[preferences]` table. User preferences never
supply serial values and do not participate in profile resolution or Transport opening.

## Connection policy

The MCP command resolves policy in this order:

```text
--connection-policy
        |
connection.default_policy
        |
ask
```

`ask` requires the consuming client to request user approval after discovery. `auto` permits the
client to open when it already knows the required settings. `deny` tells the client to ignore a
discovery-driven connection. None of these values opens a Session automatically or blocks an
explicit user-requested open.

## `state.json`

`state.json` is a versioned, ChannelTerm-managed file. Version 1 contains durable device records
with `device_id`, transport, matching evidence, last endpoint, and timestamps. It does not store
Sessions, terminal output, profiles, labels, or authentication data.

The Device Registry persists an identity only when it has conservative evidence:

- `usb_serial`: transport + VID + PID + USB serial number.
- `usb_path`: transport + VID + PID + USB path, only when no USB serial is present.
- `runtime`: insufficient persistent evidence; the ID is process-local and not written.

State updates use a temporary file in the destination directory followed by rename. Corrupt JSON,
malformed records, and unsupported versions are returned as errors without silently replacing the
original file. Version 1 does not implement cross-process file locking; one Core process should own
a given state file.

## Electron client settings

The Electron frontend stores its presentation preferences locally. An explicit manual-only change updates the corresponding Host policy.

With explicit confirmation, [AI Integration](gui-menus.md#ai-integration) makes the connected
window's Bearer credential available to a locally launched agent. The variable name is
`CHANNELTERM_AGENT_` followed by the first 16 uppercase hex digits of the SHA-256 digest of
the MCP endpoint. Windows uses the account's user environment. On macOS and Linux a private
`~/.channelterm-agent-env/<variable>` file (0600 in a 0700 directory) supplies the value via
the user's Bash, Zsh or fish startup configuration. The confirmation identifies the variable and
explains that its existing value can be replaced. Registration failure or removal can leave
the environment setting in place. The GUI never generates a replacement Host token.

`CHANNELTERM_GUI_ENDPOINT` is a GUI Main-process override for the existing MCP endpoint. Precedence is
the environment override, the saved GUI default, then `http://127.0.0.1:37099/mcp`.
**Host > Host information and connection** edits the saved default unless the override is set.
Main stores only `{ "version": 1, "endpoint": "..." }` in `host-settings.json` under Electron's
application user-data directory, using a sibling temporary file and atomic replacement. Invalid,
oversized (over 4 KiB), or unreadable saved data is ignored; a failed save leaves the current connection
and prior default intact. Concurrent saves are rejected within one process; independent GUI processes
sharing the profile use last-successful-save behavior. No credentials are stored there.
Saving disconnects only the requesting window and discards its pending input. Other open windows keep
their endpoints; a new window or moved tab inherits its source window's endpoint. Restart uses the saved
default. Changing the endpoint does not select a different credential domain: Main still uses the same
explicit token or Host identity/configuration directory. A different Host domain needs the matching
environment/configuration and explicit restart. It never falls back to a shared token.
The client accepts numeric loopback HTTP addresses only
(`127.0.0.1` or `::1`), without URL credentials, query, fragment, or redirects. Main reuses
`CHANNELTERM_HTTP_AUTH_TOKEN` or reads the separate local management credential created by the
matching Host. It reads `http-host.json` to locate that credential, never the retired token,
and never creates credentials itself.
The default endpoint connects automatically and may start the bundled local Host, which creates
its own credential using the existing mechanism. Other endpoints require explicit connection
and never trigger startup. Authentication failure never starts a replacement Host.
No token is passed to React or stored in GUI preferences. Development runner variables prefixed
`CHANNELTERM_GUI_DEV_` are internal and not Host configuration. See the
[GUI workflow](../development/electron-gui.md#connect-to-an-existing-host).

Desktop SSH connection fields are transient Host-side settings described in the
[desktop Host API](gui-host-api.md); no new TOML fields or saved profiles are added.

The GUI profile stores validated shortcut bindings and terminal display preferences in renderer
local storage, separately for production and development origins. The
[GUI menu reference](gui-menus.md#layout-shortcuts) owns shortcut defaults, migration and focus
rules; [terminal display](gui-menus.md#terminal-display) owns font bounds and persistence.
Neither setting changes Host configuration, serial framing, Session metadata or terminal output.

A desktop connection preset may include a local folder name of up to 128 UTF-16 code units.
Older records open at the top level. The desktop profile stores up to 256 explicitly created folder
names separately under `channelterm.directory-folders.v1:local`. Trusted peer windows keep their
own list per peer endpoint. The [terminal directory](gui-menus.md#terminal-directory-and-naming)
describes folder membership and protocol filters.

## SSH CLI settings

SSH connections use explicit CLI options and do not add TOML fields or saved profiles. The CLI
reads an optional private key and `known_hosts` from the user's `.ssh` directory unless paths are
supplied. Interactive confirmation of an unknown server appends its public key to that trust file,
creating the parent directory/file if needed (0700/0600 creation modes on Unix; Windows uses inherited
ACLs). Existing records, permissions, comments, and hashed entries are preserved. Writers coordinate
through a sibling `.lock` file and recheck trust after confirmation. This lock coordinates ChannelTerm
writers; unrelated SSH clients do not necessarily honor it. Trust files use the OpenSSH format and
are separate from ChannelTerm TOML. No client key pair is generated or copied automatically.

The sharing Host uses the selected HTTP Host identity and independent client registrations. Login passwords
are entered without echo and used only for authentication; they are never written to config,
trust records, or Session metadata. No password CLI argument or environment variable is supported.
Connection settings are not persisted. The `sftp` and `scp` commands use the same credential paths
and interactive callbacks without adding TOML fields. Their dedicated connections do not need the
HTTP Host's token or listener. See the [CLI reference](cli.md#ssh).

## Independent HTTP client credentials

The local Host account can register named clients with `channelterm clients add`.
Registrations are stored beside `http-host.json` in
`http-clients-<host_id>.json`. This scopes independent credentials to
one persistent Host authentication domain. The versioned file stores public IDs,
names, source kinds (`user` or `agent`) and SHA-256 credential digests, never the
issued credentials. Updates use the existing interprocess lock and atomic file
replacement. Files use owner-only modes where supported; the local OS account
and its filesystem permissions remain the trust boundary.

Each registration receives a random `CL-` identifier and a separate random
credential. Keep one credential per logical client; sharing it also shares its
identity. IDs survive reconnects and Host restarts, and are not online-presence
or Attachment counts. Use a separate `CHANNELTERM_HOST_CONFIG_DIR` for a different
registration domain. Named human credentials are issued through trusted local administration. Agent identities can also be managed through the authenticated desktop Host API.
The CLI exports a secret once to a new `--credential-file`; it never overwrites
that file or prints the secret. Public list output contains no digest or secret.

Set `CHANNELTERM_HTTP_AUTH_TOKEN` in the intended client's process to the issued
credential. CLI subprocesses must inherit that credential to preserve the AI
initiator rather than silently reverting to the default local management credential.
Electron can use the same explicit Main-process override. Do not give AI clients
another client's credential or access to the Host's private configuration when
OS-level isolation is required.

The Host rereads registrations for each HTTP request. Removal rejects subsequent
requests, including requests on an existing MCP connection. An executing Host can
also cancel active uses of the retired generation. Filesystem-only edits require
explicit enforcement on each running Host. Corrupt/unreadable registrations
reject independent-client authentication without exposing file contents.
The retired shared token is rejected with HTTP 401, even for observations. New `agent` registrations
start with write admission disabled. The GUI's **Agent permissions** action and
`clients grant CLIENT_ID` enable the credential to request write operations.
The Host checks the applicable resource permissions, control and lease at admission.
`clients revoke CLIENT_ID` disables write admission for subsequent requests.
Publish terminal or file permission changes on the executing Host to withdraw those
permissions from already admitted uses.
To find resource grants naming a retired credential, compare their reference with
`registration_change.retired_generation` from the identity management operation.
The store format and existing grants are unchanged by the reporting mechanism.
On each executing Host, enforcement also retires the Agent's outstanding control scopes, leases
and debug operations. See [runtime retirement enforcement](cli.md#enforce-a-retired-credential-on-running-hosts).
The public list includes `write_allowed`. A `user` registration is a management
credential created only through trusted local administration. Never issue it to an AI
client to bypass grants. No caller-provided actor label can select these permissions.

The configured MCP URL accepts only a registered Agent's `Authorization: Bearer` credential.
The CLI and Electron keep the configured URL as the public Host address. For a current human
credential, they prefix the MCP path with `/operator` (default `/operator/mcp`) and use the `ChannelTerm-Operator`
authorization scheme. Both routes use the same Host and Session services. The Host verifies
the scheme, digest and registered kind on every call. A Bearer header cannot sign in to the
operator route, even if it contains a valid human token. Agent setup rejects a current
management token before forwarding a saved credential to an HTTP probe or CLI probe.
Management HTTP APIs such as
`/gui/v1/agents` retain their authenticated human Bearer contract.

All human management credentials issued before the Agent identity upgrade are invalid
on every authenticated HTTP route, including the default local CLI/Electron login.
See the [upgrade and reauthentication workflow](../getting-started/http-authentication-migration.md#upgrade-and-verify).

The Host bootstraps one private local management registration for implicit CLI/Electron
access, stored in the registration file's adjacent `.local-token` file. Local clients
without an environment override use this separate credential; an explicit override is
always honored, even when it is read-only or invalid. A revoked local token is not
silently recreated. To deliberately register again, remove only its `.local-token`
file after verifying the Host domain. This registration identifies the local account's
client group, not each window/process. Independent named credentials remain available.

Runtime instances are separate volatile state, described by
[instance presence](mcp-tools.md#client-instance-presence); no new persistent config field is added.
For a delegated CLI subprocess, pass the one-use `client_instance` delegation result through
`CHANNELTERM_CLIENT_DELEGATION` and the exact intended MCP endpoint through
`CHANNELTERM_CLIENT_DELEGATION_ENDPOINT`, together with the initiating client's
`CHANNELTERM_HTTP_AUTH_TOKEN`. Endpoint mismatch, an unsupported Host, or invalid delegation fails
registration rather than silently changing provenance. These environment values are private
per-child handoff data, never command-line arguments or saved preferences. Ordinary CLI invocations
need neither delegation variable. The Electron serial file helper performs this handoff in Main.

Hosts sharing the credential store use the adjacent `.lock` file for both reads and updates.
Authentication requests can read registrations concurrently. Rotation and revocation wait for
readers to close the old file before replacing it. If publication fails, the Host returns
an error and the operator must check the current issuance before treating it as retired.

Revoking the registration's Host-wide write setting affects subsequent requests. An already accepted command, file transfer or debug operation can continue under that change alone. Later protocol calls in a multi-step operation must satisfy the new ceiling. Withdrawing a registration-specific `exec` permission cancels affected managed commands. A file grant withdrawal cancels affected transfers. Existing lease expiry and recovery rules still apply. Stdio/local process access remains
trusted and unchanged. See the [upgrade workflow](../getting-started/http-authentication-migration.md).

## Electron local preferences

GUI display, shortcuts, language/layout/terminal defaults, recent connections, per-Host manual connection ordering and workspace views
are stored in the Electron profile's renderer local storage, separately from Host TOML and CLI
serial profiles. They do not configure Session/Transport ownership or provide CLI SSH profiles.
See [GUI preferences and workspace recovery](gui-menus.md#preferences-and-workspace-recovery)
and [recent connections](gui-menus.md#recent-and-saved-connections) for keys, limits and
excluded sensitive/runtime state.

Session control is default-on and volatile. A grant to write the shared stream still requires the applicable instance, scope and generation checks. Bounded reads and independent authorized SSH file tasks can use ordinary arguments. Unregistered stdio is read-only. See [control migration](../getting-started/http-authentication-migration.md#default-controlled-sessions).

## Host idle policy

For unattended access, keep an HTTP Host reachable between requests. A saved Channel, persistent grant or Agent credential alone does not keep the listener running. Listener availability is independent of idle Session reclamation and fresh login authorization after restart.

Persistent HTTP Hosts read optional settings from the existing `config.toml`:

```toml
[host]
idle_session_timeout = "30s"
idle_exit_timeout = "0s"
```

With omitted settings, closing the last human terminal tab or exiting an attached CLI releases
the idle Session immediately. Other clients and active work retain it. A one-second grace
applies to otherwise unattended Sessions, including after presence expiry. Setting
`idle_session_timeout` explicitly also applies that configured policy to normal departures.
A desktop companion exits after three more seconds of complete inactivity. A manually
started HTTP Host allows 30 seconds, including for its first client to connect. The example
above opts into longer retention and a persistent listener. Explicit `"0s"` disables the
corresponding timeout. Nonzero durations range from one second to 24 hours. Exit requires Session reclamation.

`mcp --idle-session-timeout` and `--idle-exit-timeout` override these settings for that invocation.
`--host-origin manual|desktop` selects the launch default and public source label; it is not an
authenticated identity or management grant. Electron passes the fixed `desktop` value. Policy is
loaded at startup. In **Host > Host information and connection**, **Keep MCP running in the background after disconnect**
changes idle exit immediately for the connected desktop companion. It keeps only the listener
available. Turning it off restores the configured exit grace (three seconds if disabled at launch).
The choice lasts for this Host process. Use TOML for defaults across launches. Attachment-owned
CLI Hosts preserve their original lifetime, ignore these persistent-Host settings, and reject
explicit idle overrides. Reclamation/exit options are restricted to HTTP Hosts.

The grace period starts when the Host first observes no registered use, with a one-second sweep
interval. A new Session receives a full grace period. Crashed instances expire after the existing
60-second presence TTL; accepted work remains protected until it ends. Device output and list
polling do not reset the timer. [Application ownership](../modules/application.md#host-idle-reclamation)
explains the complete retention and race rules. An idle exit stops the listener: HTTP cannot wake
that process, and another client must explicitly start a Host before reconnecting.


### Host lifecycle diagnostics

An HTTP MCP Host writes UTC JSON lines under `diagnostics/` beside its HTTP identity
manifest. The default Windows directory is `%APPDATA%\channelterm\diagnostics`.
On Linux it is `$XDG_CONFIG_HOME/channelterm/diagnostics` or
`~/.config/channelterm/diagnostics`. An explicit `CHANNELTERM_HOST_CONFIG_DIR` places
the directory at `<CHANNELTERM_HOST_CONFIG_DIR>/diagnostics`.

Read `host-lifecycle.jsonl.1` (older) followed by `host-lifecycle.jsonl` (current).
Each segment is limited to 256 KiB. Concurrent Hosts serialize rotation and include
their PID in every record. Directory or lock failures send the sanitized event to
stderr on a best-effort basis. Only the process that owns the Host writes these
records, so closing its desktop launcher leaves logging available.

* `host_policy` gives the launch origin, effective timeout values in milliseconds and
  final-monitor detach behavior. `host_policy_changed` records the desktop background
  switch and its effective exit timeout.
* `host_idle` marks an observed idle transition. `host_draining` marks the decision to
  refuse new work. A `host_exit` with reason `idle_timeout` confirms that HTTP service
  and shutdown cleanup returned successfully following that decision. A handled signal
  produces `host_signal`; service and cleanup failures produce error events.
  A `host_service_error` with reason `listen_failed` includes the numeric OS
  `errno` when available (a Winsock error on Windows).
* Follow the short Session reference within one PID. `session_created`,
  `last_user_left` and `instance_expired` distinguish registration, explicit user
  departure and TTL expiry. Accepted work can outlive its registered user.
  `session_reclaimed` identifies `human_detach` or `idle_timeout`. `session_closed`
  records the initiating reason after successful close; `session_close_error` marks
  cleanup failure. A failed Channel reader is recorded as `channel_read_failed`.
* When Electron observes its own companion exit, `companion-exit.json` retains the
  latest PID, OS exit code and signal in a single 256-byte record. Correlate by PID
  and time. A missing final Host event leaves its outcome unknown, including after
  forced termination, a crash or loss of retained records.

The journal contains generated references, public instance IDs, fixed reasons and
policy values. Session output, transfer data, endpoint labels, credentials and raw
error messages are excluded.

## Desktop debug snippets

Electron stores explicitly saved command snippets in `command-snippets.json` under its user-data
directory. This is a bounded plaintext array of names, input formats, content and line endings,
separate from Host configuration and connection profiles. It contains no automatic command history,
no unsaved draft and no startup execution. Main requests owner-only permissions when writing;
Windows access is controlled by the containing profile's ACL. Do not store secrets. The
[debug-send workflow](gui-menus.md#debug-send-and-snippets) owns limits, explicit replacement consent,
errors and deletion. No new environment variable or Host config field is introduced.

### Trusted Host directory

Set `CHANNELTERM_GUI_PEERS` to the absolute path of a private JSON file. Each of up to eight
records names an operator-configured loopback endpoint and the file containing its own
registered credential. Configure an authenticated SSH local forward to the remote Host's
loopback listener before starting Electron. For example, forward localhost port 37101 to
the lab Host's port 37099. A second Host needs a separate local port and credential.

```json
[{"id":"lab","label":"Lab Host","endpoint":"http://127.0.0.1:37101/mcp","tokenFile":"/absolute/private/lab.token"}]
```

Use OS-native absolute paths (escape Windows backslashes in JSON). The GUI does not start
tunnels, discover neighbors, change listeners or fall back to the local credential for a peer.
The remote window supports terminal attachment. Local companion file helpers and connection
creation remain local-window actions. Authentication and disconnect errors appear per group.

The Host configuration records `[[manual_only]]` entries with `transport` and `endpoint`.
These keys identify the physical serial port or SSH login/address/port independently of GUI
labels and Session IDs. GUI workbench preferences store `confirmTakeover` (default true) and
`waitSeconds` (default 180). Existing preference and workspace records remain readable.
