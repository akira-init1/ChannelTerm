# MCP Tool Reference

## Host AI access

A newly started Host denies automated device tools until a human opens its
Master Valve. A closed valve can return `valve_closed` on reads and writes.
An Agent cannot open the valve. A subsequent opening permits a new request
under the original authorization rules. Never replay an interrupted write.
Standalone stdio starts a separate Host and has no authenticated operator
management route. Use the managed HTTP Host for operator-controlled access.

Agent raw writes and managed Bash commands also require an active human
collaboration approval for the same Agent issuance, live terminal registration
and effect. All runs sharing that credential can match the approval. The
approval does not supply an instance credential, private operation proof or
Control Generation. A client sending only business arguments can still receive
`control_required`. See the [operator workflow](cli.md#approve-an-agent-on-a-terminal).

A confirmed byte count describes input accepted by the stream. An interactive
program may still be consuming input, including on a device with echo disabled.
The existing single-operation control can finish when its payload has been
written. Clients managing a continuing conversation with a device must retain
multi-call control and coordinate release or human takeover. A short write or
unknown outcome requires inspection of the original operation before further input.

The MCP adapter exposes terminal, command execution, discovery, lease, activity, file-transfer, user-space debug, and
structured Session-event tools. It also provides cursor-required wait tools for raw output,
activity, device events, and file-transfer terminal results.

The MCP initialization response reports the same ChannelTerm build version as `channelterm version`.
Ordinary source builds report `devel`; tagged release artifacts report their injected release
version. Its server instructions tell clients that users may refer to ChannelTerm as `cterm`,
distinguish single non-interactive Bash commands from raw or interactive writes, select the matching
output or file-transfer wait tool, apply the discovery connection decision before a discovery-driven
open, obtain explicit approval for an `ask` decision, treat Session close as shared-client
destructive, reserve lease and file-transfer control tools for managed multi-step operations, and
require registered instances and control versions for terminal writers. Tool descriptions retain the native Linux GDB routing guidance.

Every tool advertised by `tools/list` includes an `outputSchema` for its structured result. Required
properties are present on every successful result; optional properties describe conditional data,
such as connection-decision reasons, active leases, and completed file-transfer paths. Successful
calls return both schema-matching structured content and an equivalent JSON text content item.
Recoverable tool failures return an MCP tool result with `isError: true` and text beginning
`<tool-name> failed:`. They also include `structuredContent.error` with `code`, `tool`, and
`message`; an operation can include partial evidence in `structuredContent.result`. Check
`isError` before decoding content: error text is not JSON. Codes include `timeout`, `cancelled`,
`session_closed`, `invalid_utf8`, and fallback `tool_error`; U-Boot adds its operation states,
`invalid_input`, `session_busy`, and `session_not_found`. Successful result shapes are unchanged.
Structured inputs decoded by the terminal adapter reject unknown fields.

A `permission_denied` result can include the boolean `error.requestable`.
Only `true` signals an identified business grant the Agent may ask the operator
to review. Currently this covers `error.required_operation = "terminal.read"`
when a saved Channel read is denied at admission on a discoverable, connected
SSH registration with a verified account, endpoint and pinned host key.
The diagnosis describes that request. It grants no authority and permits no
automatic retry. A later operation must pass fresh admission.

Treat a missing or false `requestable` as no grant suggestion. An optional
`error.reason` of `write_ceiling` or `collaboration_required` identifies the
Agent-wide write limit or human collaboration check respectively. A protected
or unknown Channel can return the same opaque denial. Handle control codes,
confirmed partial effects and interrupted tasks using their original receipts.

Serial open failures can report `serial_not_found`, `serial_permission_denied`, `serial_busy`,
`serial_busy_or_denied`, or `serial_open_failed`. These use typed OS/driver evidence, not message
matching. Windows driver access-denied errors can mean either busy or denied; that ambiguity is
preserved. Unknown causes remain `serial_open_failed`. These are distinct from Host authorization
`permission_denied`; cancellation/deadline semantics remain unchanged. Discovery never probes access
by opening a port. Check ownership/permissions before retrying; ChannelTerm does not stop other processes.

## Saved Channel discovery

For a saved Channel selector, `channel_disconnected` identifies a discoverable resource
without a verified connection on this Host. A hidden resource retains a generic permission
denial. `resource_busy` identifies a conflicting resource holder and `control_busy` an
active control operation. An invalid or retired HTTP bearer receives HTTP 401 before dispatch.

`channel_list` takes `{}` and returns `channels` in creation order. `channel_info` takes an exact nickname, for example `{"channel":"board-console"}`, and returns a single `channel`. The authenticated standalone HTTP Host filters both results using the credential's discovery grants. A management credential can inspect all definitions. Unregistered stdio, delegated operations and Hosts without a catalog see an empty list. Absent, retired and undisclosed nicknames produce the same lookup error. When a human explicitly reassigns a retired nickname, its new owner retains its own discovery grants.

Each row includes `id`, `name`, `type` (terminal), `backend` (serial or ssh), `capabilities`, `permissions`, `state` and `availability`. Backend capabilities include `terminal.read`, `terminal.write`, `terminal.exec` and the supported `file.<protocol>.<direction>` operations. Serial uses `serial`; SSH uses `scp` and `sftp`. `send` means upload to the device and `receive` means download to the Host. These describe backend support. They do not authorize an operation.

`permissions` starts with `channel.discover`. A verified open binding can also report the exact protocol and direction independently granted to this credential issuance on this registration. For example, `file.sftp.send` only covers SFTP uploads. The Host withholds file permissions when the service is disabled, the credential lacks write access, or an operator has blocked Agent operations on that endpoint. An unbound resource reports `unbound` and `no_bound_session`. A bound resource reports `connected`. Its availability is `file_granted` when a file permission is effective, `terminal_granted` when a terminal permission is effective without a file grant, and `discovery_only` otherwise. `terminal.exec` permits a managed command subject to the Host write setting and current control checks. `terminal.read` permits inspection of the bound terminal. `terminal.write` permits raw input when the Host write ceiling and live control checks also allow it. Serial transfers require current terminal control. Independent SSH transfers require file admission on the verified connection or approved profile. Login names, Session identifiers, ports, addresses, credentials and local paths are omitted.

`channel_connect` accepts only `{"channel_id":"CH-<id>"}`. Use the authenticated Agent HTTP route. An optional instance proof must identify a live unrestricted root instance. The executing Host verifies an independent connection delegation. Success returns `channel_id` and a boolean `reused`. A new connection takes ownership and opens the pinned account's PTY. Reuse checks the live connection against current trust and approved credentials. The receipt carries no terminal data or control proof. Discovery can advertise `channel.connect` for a visible, eligible SSH Channel. Reading the directory never initiates SSH. A new request after Host restart requires a persistent delegation. A verified connect also activates any separately approved persistent business operations for this caller on the current registration. Inspect `channel_info` for effective permissions and obtain control proofs for operations that require them. Bounded reads and independent SSH file tasks can use ordinary arguments. [Administrator setup](cli.md#saved-channels).

The SSH host key fingerprint stays in the operator's catalog. Agent discovery does not expose it.

## Client instance presence

`client_instance` is presence bookkeeping, used by terminal writers and persistent monitors. Bounded terminal reads and independent SSH file tasks can use a credential without registering an instance.
It grants no device writes, management authority, lease or cross-call control scope. The existing
per-request credential/grant checks continue to apply. All successful results include `action`.

| Action | Inputs beyond `action` | Result |
| --- | --- | --- |
| `register` | `name`, `entry`; optional `delegation` | `instance`, private `credential: {id, secret}` |
| `renew` | `credential` | `instance` |
| `end` | `credential` | `ended: true` |
| `list` | None | public `instances` |
| `use` | `credential`, `key`, `session_id`, `kind` | `use` |
| `unuse` | `credential`, `use_id` | `ended: true` |
| `delegate` | `credential`, operation `use_id` | private `delegation` |

Names/keys are nonempty trimmed UTF-8 up to 128 bytes; `entry` is up to 32 bytes. Control characters
are rejected. The action payload is limited to 4096 bytes. `entry` is an unverified display claim
(for example `cli`, `electron` or `agent`), not the authenticated `kind`. Host binds the registration
to the request credential issuance. A rotated token needs a new registration and fresh child
delegations even if its public client ID is unchanged. Stdio/local registration has
`kind: unknown` and no registered client ID.

Instances expire after 60 seconds; renew every 20 seconds. End is idempotent while its record is
retained, but expired/ended instances cannot be renewed or used for new calls. There are at most
128 records and 64 uses per instance. Inactive history is retained for up to five minutes after
expiry/end, with earlier eviction under capacity pressure. Accepted calls, transfer workers and
existing leases retain their source while active. A full live registry rejects admission with
`capacity`; it never discards live work. Host restart discards presence and invalidates all proofs.

Public instances contain `id`, authenticated `client`, `name`, `declared_entry`, `state`
(`online`, `expired`, `ended`), `expires_at`, `uses`, `uses_truncated` and optional parent instance/
operation IDs. Uses contain `id`, full `session_id`, `kind` (`observe`, `monitor`, `operation`),
`label` and `active`. Explicit uses are client intent (`active: false`); accepted calls/workers and
lease snapshots are Host activity (`active: true`). Lease snapshots can make the bounded use list
incomplete, indicated by `uses_truncated`. This inventory is not an idle-resource authority or a
complete audit. List polling neither renews presence nor claims every Session. Repeating `use`
with the same key/target/kind is idempotent while the use remains valid. An Agent needs terminal
read access on the selected registration for `observe` or `monitor`. Withdrawing that grant or
retiring its credential ends the observation. Register a fresh use after reauthorization.
An explicit `operation` use scopes delegation. Only admitted work or an active lease retains
the Session on its behalf. Rebinding a live key fails. Missing `unuse` succeeds;
active Host uses cannot be removed by that action. Under the default persistent HTTP policy,
`unuse` of a human management client's final monitor or `end` of its live instance immediately
reclaims the original Session if idle. Other users, work and explicit retention policy take
precedence. See [Host idle policy](configuration.md#host-idle-policy).

For an operation that needs instance ownership, or a read explicitly made under an instance, the private proof travels in MCP request metadata. This example shows an instance-bound read; an ordinary bounded read can omit the metadata.

```json
{
  "name": "terminal_read",
  "arguments": {"session_id": "<full-session-id>"},
  "_meta": {"io.channelterm/instance": {"id": "<instance-id>", "secret": "<private-secret>"}}
}
```

Metadata is limited to 512 encoded bytes. An optional `use_id` must refer to this instance's
operation use and the call’s Session. Bounded reads and independent authorized SSH file tasks can omit instance metadata. A delegated saved SSH login can also omit instance metadata. A registered HTTP Agent can start a direction-authorized serial file task on an idle stream with business arguments alone. Controlled raw input requires instance and control proofs. Invalid, foreign, ended or expired proofs fail before device work.
Malformed metadata returns `invalid_input`. Never retry without metadata to bypass a failure.
Reconnect/register explicitly and do not replay uncertain writes.

`delegate` returns a one-use secret valid for 30 seconds, bound to the same authenticated client,
live parent instance, operation use and exact registration. The registration must still be open
both when issuing and when redeeming the ticket. A reconnect with the same opaque Session ID
requires a new parent use and delegation. A child's `register` consumes it; the child
gets its own proof and renewal lifetime. Child calls retain `parent_instance_id` and the parent
`operation_id` and cannot use this proof on another Session. The ticket provides attribution,
not a sandbox for a client already holding the underlying Host credential. Pass that credential
separately to the child. Public IDs alone cannot delegate or impersonate an instance.

Session activity/events, leases, and managed transfer status can carry optional public `client`
fields `instance_id`, `parent_instance_id`, `operation_id`, `entry` and `declared_entry` alongside
the registered identity. `entry: mcp` is adapter-bound; `declared_entry` is a client claim. Accepted
asynchronous work keeps its initial source after end/expiry. End/expiry changes no credential
grant, Session, lease or recovery behavior; existing lease expiry still applies independently.
Capabilities must stay out of renderer state, public snapshots, logs and persistent configuration.

## Tool metadata

Every advertised tool also includes MCP behavioral annotations. These are planning hints, not
authorization or safety enforcement:

- `readOnlyHint: true` applies to listing, reading, waiting, connection-decision, and file-transfer
  checkpoint tools because they only observe retained or managed state.
- `destructiveHint: true` applies to serial open, terminal command/write tools, transfer cancellation
  resolution, lease release, and Session close. Other state-changing tools explicitly report it as
  `false`. Serial open is conservative because it can save configuration and opening or waking a
  physical endpoint can have target-specific effects.
- `openWorldHint: false` applies to tools confined to ChannelTerm-managed Sessions, discovery state,
  and leases. `terminal_open_serial`, `terminal_exec`, `terminal_write`, and
  `terminal_write_leased` report `true` because they can interact with a physical target or arbitrary
  terminal behavior beyond ChannelTerm's managed state.
- `terminal_release_lease` reports `idempotentHint: true`; releasing an already absent lease succeeds
  without another state change.

Every advertised tool has a human-readable top-level `title` for tool pickers, approval dialogs,
and logs. The `terminal_*` name remains the stable machine-readable compatibility key.

| Tool name | Display title |
| --- | --- |
| `authorization_request` | Request SSH Read Access |
| `client_instance` | Client Instance Presence |
| `host_idle_status` | Read Host Idle Policy |
| `file_transfer_list` | List File Transfer Summaries |
| `file_transfer` | Transfer Files and Directories |
| `terminal_enter_uboot` | Enter U-Boot |
| `terminal_export_diagnostics` | Export Session Diagnostics |
| `terminal_read_diagnostic` | Download Diagnostic Archive |
| `terminal_list_sessions` | List Terminal Sessions |
| `terminal_read` | Read Terminal Output |
| `terminal_read_activity` | Read Session Activity |
| `terminal_session_events` | Read Session Events |
| `terminal_wait_file_transfer` | Wait for File Transfer Result |
| `terminal_session_attach` | Attach to Terminal Session |
| `terminal_session_detach` | Detach from Terminal Session |
| `terminal_report_file_transfer` | Report File Transfer Event |
| `terminal_exec` | Execute Terminal Command |
| `terminal_write` | Write Raw Terminal Input |
| `terminal_write_leased` | Write Leased Terminal Input |
| `terminal_acquire_lease` | Acquire Session Lease |
| `terminal_renew_lease` | Renew Session Lease |
| `terminal_begin_file_transfer_cancel` | Begin File Transfer Cancellation |
| `terminal_resolve_file_transfer_cancel` | Resolve File Transfer Cancellation |
| `terminal_file_transfer_checkpoint` | Check File Transfer Control |
| `terminal_release_lease` | Release Session Lease |
| `terminal_wait` | Wait for Terminal Output |
| `terminal_wait_activity` | Wait for Session Activity |
| `terminal_open_serial` | Open Serial Session |
| `terminal_list_serial_ports` | List Serial Ports |
| `terminal_list_devices` | List Discovered Devices |
| `terminal_read_device_events` | Read Device Events |
| `terminal_wait_device_event` | Wait for Device Event |
| `terminal_get_connection_decision` | Get Connection Decision |
| `terminal_close` | Close Terminal Session |
| `debug_start` | Start User-Space Debugging |
| `debug_command` | Control GDB |
| `debug_events` | Read Debug Events |
| `debug_stop` | End User-Space Debugging |
| `debug_bridge_list` | List External GDB Bridge Ports |
| `debug_bridge_start` | Open External GDB Bridge |
| `debug_bridge_status` | Read External GDB Bridge Status |
| `debug_bridge_renew` | Renew External GDB Bridge |
| `debug_bridge_close` | Close External GDB Bridge and Session |
| `debug_bridge_restore` | Verify Terminal Restoration after RSP |
| `debug_bridge_report` | Report External GDB Activity from Codex |

Streamable HTTP requests require `Authorization: Bearer <token>`. An automatically started,
attachment-owned Host returns `X-ChannelTerm-Host-Lifetime: attachment` on every authenticated MCP
response so clients can distinguish it from a separately started persistent Host. The header does
not change tool schemas or result objects.

Retired shared credentials are rejected with HTTP 401. Newly registered AI credentials are
read-only until a Host operator explicitly grants device operations through **AI Integration > Agent identities > Agent permissions** or `channelterm clients grant CLIENT_ID`. Management remains separate.
Tool invocations rejected by authorization return
`isError: true` with `error.code: permission_denied` before the tool runs. Descriptive MCP annotations
do not authorize operations. See the [HTTP upgrade workflow](../getting-started/http-authentication-migration.md).

## `file_transfer`

### Public source inventory

`file_transfer_list` accepts an empty object and returns `transfers`, at most 128 retained public
Host-managed task summaries. Agents see their current credential issuance's tasks within the
same delegation scope. An unrestricted human administrator can review summaries across credentials.
A device-scoped operation sees only its owner's transfers on the original registration, including
when the same credential has independent SSH profile tasks or tasks on another device. Unregistered
stdio has an empty inventory. Each summary contains `transfer_id`, optional full
`session_id` and `session_transfer_id`, optional public `client`, `transport`, `direction`,
`state`, `phase`, `bytes`, `total_bytes`, and optional `stop_reason`. Independent SSH tasks have no terminal Session;
no artificial Session ID is created. The list omits paths, SSH profiles, errors, digests and
capabilities. It is a read-only observation, available to authenticated readers, with no heartbeat,
device I/O or cancellation side effect. Retention follows the existing managed-task coordinator.

A managed transfer cancelled by file-grant reload or enforcement of its credential retirement records `stop_reason=permission_revoked`
unless an earlier interruption already requested cancellation. A running result means cleanup
is still pending. A final result retains the observed progress and any reported partial effects.

This projection does not authorize private `file_transfer status` or `cancel`: those remain bound
to the initiating credential issuance and delegation. Any supplied instance and operation must
still be valid for the original registration, including on status waits and exact start retries.
A rotated credential starts a new request
namespace even when its client ID is unchanged. Inspect the previous device outcome before
deliberately starting another transfer. Independent CLI/desktop SSH copies do not
appear here. Serial managed tasks also emit Session events with `managed_transfer_id`, correlating
with their `session_transfer_id` without duplicate jobs.

### Managed task operations

Status retains the initial public `client` and optional full `session_id`. Instance/operation
provenance survives the initiator going offline; it does not imply current liveness or control.

One managed entry point transfers files between the **Host computer** and a remote endpoint.
It does not upload bytes from another MCP client's computer. Enable the
[Host transfer grant](configuration.md#managed-file-transfer-grants) first.

- A dedicated SSH profile must authorize the caller's credential generation, protocol and
  direction for the configured account and pinned host key. The Host checks admission
  before accepting a new task or dialing its target.
- `action=start` requires `request_id`, `direction=send|receive`,
  `sources` (1..128 literal paths) and `destination`. Select one target. Use `channel` for an exact visible nickname, `channel_id` for an immutable saved ID, or `session_id` for a live Session. A saved Channel needs a verified open binding. Resolving a nickname requires catalog visibility for this credential.
  With a saved Channel, omit `transport` to use serial or the first authorized SSH protocol for this direction (SFTP, then SCP). An explicit protocol must be authorized. The task fixes its protocol before device I/O; a service or transfer failure ends that attempt. Live Session and dedicated profile starts require `transport=serial|sftp|scp` as appropriate.
  A saved Channel file rule becomes effective after the executing Host binds the verified registration and publishes the rule. See [persistent Channel file permissions](configuration.md#persistent-channel-file-permissions).
  For a registered HTTP Agent's serial start, the Host binds the request to the authorized direction, original registration and current idle control generation. The worker owns exclusive stream control and a private file lease through cleanup. A caller using an explicit instance must submit its original control proof on start. SFTP/SCP on a verified SSH registration or
  dedicated `ssh_profile` needs only the business arguments and the corresponding file grant.
  An explicitly supplied instance or control proof still constrains the request; a rejected
  request must not be resubmitted with its constraints removed.
  The Host checks the saved endpoint and SSH peer against the captured registration. An admitted
  SSH task can finish after the remote shell exits. Explicit disconnect or loss of the physical
  connection interrupts its file tasks. No credentials, key paths, globs or
  shell expressions are accepted. Host paths are relative children of the configured root;
  remote paths are absolute, normalized POSIX paths. Source basenames must be distinct,
  including case-insensitive comparison.
- `mode=auto` (default) preserves ordinary files and directory structure. A single directory
  copies its **contents** into `destination`; multiple sources retain their basenames below it.
  One file uses the exact destination filename. Existing archives are never implicitly unpacked.
- `mode=files` forces per-file serial copies. In `auto`, serial uploads with at least 16 files
  use temporary TAR when remote TAR and archive-plus-tree capacity are available; otherwise
  they use per-file copying. Both verify every file and the complete tree. SSH and serial
  downloads use per-file copying. `wire_mode` and `selection_reason` report the choice.
- `mode=tar|tar.gz` explicitly delivers one retained archive. TAR is uncompressed; tar.gz uses
  gzip. Receive bundles are assembled on the Host after verified downloads, not compressed
  remotely. This output choice is separate from temporary transport bundling. Archive output
  reports `checksum_scope=archive` and `files_total=files_verified=1`; these identify the archive,
  not a remote extracted tree.
- `timeout_seconds` defaults to 3600, maximum 86400, including preparation and publication.
  Serial recovery has a separate bounded cleanup allowance.
- Start returns `{ "status": { "transfer_id": "FT-...", "state": "running", ... } }` immediately.
  `action=status|cancel` accepts only `transfer_id` and optional `wait_ms` (0..30000). A wait
  timeout returns a snapshot without cancelling work. Accepted tasks survive request cancellation
  and client disconnects while the Host remains running.
  Cancel is idempotent; wait for a terminal state before treating cleanup as finished.

- `action=interrupt` accepts only an immutable `transfer_id` (and no nonzero `wait_ms`). It
  requires a live registered **user** instance and management permission, and cancels only an
  independent Host-managed SFTP/SCP task. Serial tasks must use Session takeover. The result is
  `{ "transfer": { ... } }` with the public inventory fields, never private paths or credentials.
  The output schema accepts either the existing `status` shape or this `transfer` shape. Poll
  `file_transfer_list` for that exact ID until cleanup finishes. Running interrupted tasks retain
  optional `stop_reason=user_interrupted` in public summaries and their owner's private status.
  Duplicate/late requests cannot affect a successor; already completed tasks stay completed.
  No terminal input, Session closure, automatic retry or global AI pause is implied.

States are `running`, `completed`, `failed`, and `cancelled`. Status includes phase, transport,
effective mode, current transfer-unit bytes (`current_bytes/current_total`), file counts and final
byte count, SHA-256, checksum scope and resolved path. Failures after admission return a task state
with `error`; invocation failures use the usual MCP error result. Completion follows verification
and serial shell restoration/lease release. Local resolved paths remain root-relative. Serial also
reports `session_transfer_id`, correlating the existing Session events; use the managed task ID for
this tool's status/cancel. Existing CLI events, waits and cancellation tools remain compatible.

Start/cancel require write access, even for downloads. Status requires read access and the same
authenticated client. Unregistered stdio is read-only under default Session control; start requires a verified credential and configured grants. Serial starts with explicit instance metadata also require the matching control proof. At most four tasks run concurrently and 128 retry records are retained; admission evicts
the oldest completed record. Exact `request_id` retries are deduplicated only while retained in
this Host process; conflicting reuse fails. No persistent resume/replay survives Host restart.
On a standalone Host, a start that cannot record the transfer ID fails before device work.
An optional `record_warning` in a final status means local interruption-record cleanup failed.
Use the reported device verification results and inspect the local record independently.
After a process exit the operator can list interrupted IDs with an unknown device outcome.
[Local interruption inspection](cli.md#file).

Space checks fail closed when capacity is unavailable. They include headroom but cannot reserve
space against other writers. SFTP uploads require `statvfs`. Managed SCP uses the selected SSH connection for all channels in a task. The peer must support legacy `scp -t/-f --` (also `-r` for directories),
a POSIX shell, `stat -c '%f %s'` for entry type and size, and `sha256sum` reading stdin. Uploads
also need filesystem counters from `stat -f -c '%a %S %d %c'`. Check these options on embedded
builds, where individual BusyBox features may be omitted. Use an existing searchable parent
with no symlink components for managed SCP paths. The SCP worker opens exec channels for
these fixed operations. The peer must allow overlapping SSH session channels for the SCP stream
and per-file checksum commands. A live PTY occupies one additional channel throughout the transfer. Refusal fails the task and preserves the PTY. A single-channel limit such as OpenSSH `MaxSessions 1` is insufficient.
Both metadata and payload work on servers with SFTP disabled. The worker
compares the published upload manifest or rechecks the download source before Host publication.

Host/SSH destination parents must exist. Host and SSH collisions fail; serial retains collision-name
selection. No mode requests overwrite; SCP's existing-path guard is not an atomic reservation
against concurrent remote namespace changes, so use SFTP when that matters. Failed SSH uploads or Host publication may leave partial data
at the reported destination: inspect it and choose a new path before retrying with a new request ID.
Host access uses `os.Root` and private temporary snapshots. Symlinks/special entries are rejected;
trees use the existing portable manifest contract and a 10000-entry bound. Keep sources stable
during snapshot creation. Copies do not preserve all filesystem metadata or provide a filesystem-wide
transaction. The combined tool advertises destructive/open-world behavior conservatively; annotations
do not replace authorization.

## Common cursor rules

- Output, activity, Session-event, and device-event cursors are independent monotonically increasing
  positions.
- A read without `cursor` returns a recent snapshot immediately.
- A read with `cursor` waits until data is available, the request is cancelled, the source closes,
  or `timeout_ms` expires.
- Cancelling a Streamable HTTP wait leaves that same MCP client connection usable for later calls;
  resume with the saved cursor.
- `timeout_ms` requires `cursor`, must be positive, and cannot exceed `86400000` (24 hours).
- A `terminal_wait*` tool additionally requires `cursor` in its public MCP schema.
- `dropped: true` means the requested cursor predates the bounded retention window. Continue with
  the returned `next`, but treat older data as lost.

Session-addressed tools accept either an opaque `session_id` or a current short Session reference
such as `SER-1` in the property named `session_id`. Their schemas describe this transport-neutral
input as an active Session ID or short reference. These tools are transport-neutral once a Session
is active. `terminal_open_serial` opens or reuses a serial Session. For SSH, `channel_connect`
opens or reuses a shell for an authorized saved Channel ID. Interactive SSH creation through the
CLI or desktop also produces a Session accessible by its ID or `SSH-N` reference. Labels and
`device_id` values are not Session addresses. [Saved Channel discovery](#saved-channel-discovery).

Dedicated `sftp`/`scp` CLI operations do not create terminal Sessions and are not new MCP tools.
They use independent authenticated file connections rather than `terminal_write` protocol bytes.

## `terminal_list_serial_ports`

Purpose: enumerate serial endpoints currently reported by the operating system without opening them.

- Required input: none; use `{}`.
- Optional input: none.
- Result: `ports`, an array of objects containing `name`, `vid`, `pid`, `usb_serial`,
  `manufacturer`, `product`, and `usb_path`. Metadata strings are best effort and may be empty.

```json
{}
```

```json
{"ports":[{"name":"COM8","vid":"0403","pid":"6010","usb_serial":"ABC123","manufacturer":"FTDI","product":"USB UART","usb_path":"1-2"}]}
```

Important errors: operating-system enumeration failures and request cancellation. Safety: read-only;
it does not load profiles, change Device Registry state, create a Session, or send bytes.

## `terminal_list_devices`

Purpose: return the Device Registry's last successful presence and identity snapshot with scan health.

- Required input: none; use `{}`.
- Optional input: none.
- Result: `devices`, an array with `device_id`, `identity_method`, `persistent`, `transport`,
  `endpoint`, `state`, USB metadata fields, `first_seen`, and `last_seen`; `scan_state`
  (`current`, `failed`, `stale`, `unknown`); `last_scan_at` (RFC3339 timestamp, or empty before any success).

```json
{}
```

```json
{"scan_state":"current","last_scan_at":"2026-08-28T09:00:03Z","devices":[{"device_id":"dev_0123456789abcdef0123456789abcdef","identity_method":"usb_serial","persistent":true,"transport":"serial","endpoint":"COM8","state":"present","vid":"0403","pid":"6010","usb_serial":"ABC123","manufacturer":"FTDI","product":"USB UART","usb_path":"1-2","first_seen":"2026-08-28T09:00:00Z","last_seen":"2026-08-28T09:00:03Z"}]}
```

Important errors: cancellation or an unavailable application Device Registry. Safety: read-only;
presence does not imply an open Session, OS permission, or exclusive availability. Failed/stale scans
retain the previous devices list; do not treat it as current presence or infer disappearance from a
scan failure. See [Registry scan health](../modules/device-registry.md#scanning-and-events).

## `terminal_read_device_events`

Purpose: read retained appearance/disappearance events immediately, or wait after a supplied cursor.

- Required input: none.
- Optional input: `cursor` (integer), `max_events` (integer; 0 means 1024), `timeout_ms`.
- Result: `events` array with `timestamp`, `type` (`appeared` or `disappeared`), `transport`, and
  `endpoint`; plus `next` and `dropped`.

```json
{"cursor":0,"max_events":16,"timeout_ms":30000}
```

```json
{"events":[{"timestamp":"2026-08-28T09:01:00Z","type":"appeared","transport":"serial","endpoint":"COM11"}],"next":1,"dropped":false}
```

Important errors: non-positive effective limits, invalid timeout, timeout without cursor,
cancellation, timeout, or closed Registry. Safety: events describe discovery only. After an
`appeared` event, evaluate `terminal_get_connection_decision` before a discovery-driven open.

## `terminal_wait_device_event`

Purpose: wait for device events after a known device-event cursor. This MCP name invokes the same
implementation and returns the same fields as `terminal_read_device_events`.

- Required input: `cursor`.
- Optional input: `max_events`, `timeout_ms`.
- Result: `events`, `next`, `dropped`.

```json
{"cursor":1,"timeout_ms":30000}
```

Important errors: missing/null cursor, invalid timeout or limit, cancellation, timeout, or Registry
closure. Safety: waiting never opens a port or creates a Session; use the decision tool after an
appearance event.

## `terminal_get_connection_decision`

Purpose: evaluate the configured discovery policy for one exact runtime endpoint without taking the
action.

- Required input: non-empty `transport` and `endpoint` strings.
- Optional input: none.
- Result always includes `transport`, `endpoint`, `present`, `connected`, `policy`, and `action`.
- When absent, result also includes `reason: "device_not_present"`.
- When an active Session already owns the endpoint, result also includes `session_id`,
  `session_ref`, and `reason: "already_connected"`.

```json
{"transport":"serial","endpoint":"COM8"}
```

```json
{"transport":"serial","endpoint":"COM8","present":true,"connected":false,"policy":"ask","action":"ask"}
```

Actions are `none`, `ask`, `connect`, or `deny`. `open` and `closing` Sessions
count as connected; `failed` and `closed` Sessions do not.

Important errors: missing/blank fields, cancellation, or unavailable Device Registry. Safety: the
tool never prompts, opens, closes, or writes. `ask` requires client-obtained user approval;
`connect` recommends opening the endpoint with known settings. The operator still needs
management authority. `deny` applies to discovery-driven opens.

## `terminal_open_serial`

A human management client can resolve serial configuration, optionally save it, and open or
reuse a Session. Agent credentials receive `permission_denied` before profile resolution,
including when requesting reuse. To migrate an Agent workflow, have the operator open the
verified device in the CLI or desktop and grant the required operations on its registration.

- Required input: no schema field is always required, but profile resolution and overrides must
  produce a non-empty port.
- Optional input: `profile`, `config_path`, `save`, `port`, `baud`, `data_bits`, `parity`,
  `stop_bits`, `flow_control`, `wake`, and `label`.
- Accepted enums: parity `none|odd|even|mark|space`; stop bits `1|1.5|2`; flow control
  `none|software|hardware`.
- Result: `session_id`, `session_ref`, and `reused`.

```json
{"port":"COM8","baud":115200,"data_bits":8,"parity":"none","stop_bits":"1","flow_control":"none","wake":false,"label":"board"}
```

```json
{"session_id":"0123456789abcdef0123456789abcdef","session_ref":"SER-1","reused":false}
```

Within one Manager, ChannelTerm shares one active Session for an exact transport/endpoint pair. A
repeated open returns the original Session and metadata with `reused: true`. A new Session sends no
input unless `wake` resolves to true, in which case one system-attributed carriage return is written
after connect. `save` persists the resolved profile before the physical open.

Important errors: missing port after resolution, unknown profile, invalid serial settings,
driver-rejected framing or flow control, control characters in `label`, configuration read/write
failure, busy/missing/inaccessible port, cancellation, connection failure, or repeated ID collision.
Safety: this tool can open real hardware and `wake` can transmit data. For a discovery-driven open,
call it only after user approval or a decision action of `connect`.

## `authorization_request`

A registered Agent can request persistent `terminal.read` for an already visible, verified SSH
Channel on its designated executor. Start after a read returns `error.requestable=true`.
The Host checks the live registration and the issuing credential's independent SSH login delegation.
Creation does not connect to a target or read its terminal.

| Action | Additional inputs | Result |
| --- | --- | --- |
| `create` | `channel_id`, `operation: "terminal.read"` | The Host's request receipt. A matching pending request has the same ID. |
| `status` | `request_id` | Current receipt for the caller's own issuance. |
| `cancel` | `request_id` | Withdraws a pending request. A completed decision retains its state. |

The `request` object includes `request_id`, `version`, `state`, `pending_deadline`,
`permission_saved` and `access`. Pending reviews expire after ten minutes or become stale on
executor restart. Denial suppresses another request for that target for ten minutes. The executor
limits each issuance to four creations per minute and eight pending reviews. An issuance retains
at most 256 receipts. The deadline applies only to review. An approved grant persists until revoked
or its authorization conditions cease to hold.

`permission_saved` describes this approval's durable grant. `access=effective` describes fresh
read admission at query time, including a surviving independent grant after revocation.
`verified_connect_required` means the Agent must explicitly call `channel_connect` with its
original credential before attempting a new read. `blocked` and `not_granted` convey no
permission to act. States include `pending`, `approved`, `denied`, `cancelled`, `stale`, `expired`,
`superseded` and `revoked`. There is no automatic replay.
While the Host master valve is closed, the tool returns `valve_closed` even for a status query.

For examples of saved and effective access after reconnect, restart or token rotation, see the
[fixed SSH authorization lifecycle](configuration.md#agent-authorization-lifecycle-for-fixed-ssh-channels).

Only a separate trusted operator can decide a request. The Agent tool accepts no decision,
elicitation response, target replacement or privilege expansion. Give the operator your registered
Agent ID and request ID. The operator retrieves the authoritative scope directly from the executor
using the [private review CLI](cli.md#review-a-persistent-ssh-read-request).

## `terminal_list_sessions`

The Host filters all Agent-visible registrations by terminal read permission. Discovery and file grants alone do not expose live Session metadata. An operation-scoped or delegated caller cannot enumerate the Host. See [saved Channel terminal read permissions](configuration.md#saved-channel-terminal-permissions) and [temporary Session read access](cli.md#temporary-session-terminal-access).

Purpose: list the host Manager's current Session snapshot.

- Required input: none; use `{}`.
- Optional input: none.
- Result: `sessions`, sorted by short reference. Each object contains `session_id`, `session_ref`, `registration_generation`,
  `transport`, `endpoint`, `label`, and `state`. An actively leased Session also has `lease` with
  `type`, `created_at`, `expires_at`, and `state`; a file-transfer lease adds `transfer_id`. Owner
  capabilities are never returned. A human management observer can also receive
  `channel_binding` with the verified saved Channel's `id` and `name`. An empty
  object means unbound. An absent field means the association was unavailable
  to the observer. This metadata confers no access.

```json
{}
```

```json
{"sessions":[{"session_id":"0123456789abcdef0123456789abcdef","session_ref":"SER-1","transport":"serial","endpoint":"COM8","label":"board","state":"open"}]}
```

Important errors: request cancellation. Safety: read-only snapshot; state can change immediately
after the call. Empty and duplicate labels are valid and are not lookup keys.

## `terminal_read`

Purpose: read recent raw Session output, or read/wait from an output cursor.

- Choose exactly one of `channel` (an exact visible nickname), `channel_id` (an immutable saved ID), or `session_id` (an active registration).
- Optional input: `cursor`, `max_bytes` (0 means 65536), `encoding` (`utf8`, `hex`, or `base64`;
  default `utf8`), and `timeout_ms`.
- Result: `data`, `encoding`, `bytes_read`, `next`, and `dropped`.

For all terminal output, activity and Session event streams, a saved Channel
selector requires a verified open binding and current terminal read permission.
A Channel snapshot also returns `registration_generation`. Supply this value
with its next cursor on every Channel wait or cursor read. The Host reports
`stale_registration` if the Channel has since been rebound. Start a fresh
snapshot with the cursor and generation omitted. Each stream has its own cursor.

```json
{"channel":"bench","max_bytes":4096}
```

```json
{"session_id":"SER-1","max_bytes":4096,"encoding":"utf8"}
```

```json
{"data":"boot> ","encoding":"utf8","bytes_read":6,"next":42,"dropped":false}
```

`bytes_read` and `next` count raw bytes regardless of result encoding. UTF-8 mode fails on malformed
bytes rather than replacing them; retry with hex or Base64 for binary output.

Important errors: missing/unknown Session, Session not open, invalid/non-positive limit, unsupported
encoding, invalid UTF-8, timeout without cursor, invalid timeout, cancellation, deadline, EOF after
close, or underlying reader failure. Safety: read-only; each caller owns its cursor and does not
consume another caller's output.

## `terminal_wait`

Purpose: wait for raw terminal output after a known cursor. It invokes `terminal_read` but prevents
an accidental recent snapshot. It does not return file-transfer state; use
`terminal_wait_file_transfer` for completion, cancellation, or failure.

- Choose one [terminal stream selector](#terminal_read) and supply `cursor`. Saved Channel selectors also require the snapshot's `registration_generation`.
- Optional input: `max_bytes`, `encoding`, `timeout_ms`.
- Result: `data`, `encoding`, `bytes_read`, `next`, `dropped`.

```json
{"session_id":"SER-1","cursor":42,"timeout_ms":5000}
```

Important errors: missing/null cursor and every `terminal_read` error. Safety: cancellation releases
the wait and does not close the Session; the same HTTP client can continue with its saved cursor.

## `terminal_read_activity`

Purpose: read recent Session operation metadata, or read/wait from an activity cursor. Activity is
separate from remote terminal output.

- Choose one [terminal stream selector](#terminal_read). Saved Channel cursors require the returned `registration_generation`.
- Optional input: `cursor`, `max_events` (0 means 1024), `timeout_ms`.
- Result: `events`, `next`, and `dropped`. Each event contains `timestamp`, `actor`, `operation`,
  `data`, and `encoding`.

```json
{"session_id":"SER-1"}
```

```json
{"events":[{"timestamp":"2026-08-28T09:02:00Z","actor":"agent","operation":"write","data":"c3RhdHVzXHI=","encoding":"base64"}],"next":7,"dropped":false}
```

The current operation is `write`; event data is always Base64 and contains only bytes confirmed
written by the Transport. Disabling echo on the target only affects target output. An authorized
activity reader can still retrieve retained input bytes, including sensitive input.

Important errors: missing/unknown Session, Session not open, invalid limit or timeout, timeout
without cursor, cancellation, deadline, EOF, or activity-buffer failure. Safety: reading activity
never reads or alters remote output cursors.

## `terminal_wait_activity`

Purpose: wait for Session activity after a known activity cursor. It invokes
`terminal_read_activity` with a required cursor.

- Choose one [terminal stream selector](#terminal_read) and supply `cursor`. Saved Channel selectors also require the snapshot's `registration_generation`.
- Optional input: `max_events`, `timeout_ms`.
- Result: `events`, `next`, `dropped`.

```json
{"session_id":"SER-1","cursor":7,"timeout_ms":5000}
```

Important errors: missing/null cursor and every `terminal_read_activity` error. Safety: cancellation
ends only this wait and does not affect the Session or another consumer.

## `terminal_session_events`

Purpose: read retained structured Session state, or wait after an event cursor. It is read-only:
events do not include or consume terminal output.

- Choose one [terminal stream selector](#terminal_read). Saved Channel cursors require the returned `registration_generation`.
- Optional input: `cursor`, `max_events` (0 means 1024), `timeout_ms`.
- Result: `events`, `next`, and `dropped`. Each event has `id`, `timestamp`, `session_id`, `type`,
  `actor`, and optional JSON `metadata`.

```json
{"session_id":"SER-1","cursor":3,"max_events":32,"timeout_ms":30000}
```

```json
{"events":[{"id":3,"timestamp":"2026-09-02T09:02:00Z","session_id":"0123456789abcdef0123456789abcdef","type":"FILE_TRANSFER_PROGRESS","actor":"user","metadata":{"transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","sent":622592,"total":1048576,"percent":59.4,"speed":850000}}],"next":4,"dropped":false}
```

Current event types are `SESSION_CREATED`, `SESSION_ATTACHED`, `SESSION_DETACHED`, `LEASE_ACQUIRED`,
`LEASE_RELEASED`, `FILE_TRANSFER_STARTED`, `FILE_TRANSFER_PROGRESS`, `FILE_TRANSFER_COMPLETED`,
`FILE_TRANSFER_CANCELLED`, `FILE_TRANSFER_FAILED`, `TERMINAL_COMMAND_STARTED`,
`TERMINAL_COMMAND_OUTPUT_STARTED`, `TERMINAL_COMMAND_COMPLETED`, and `TERMINAL_COMMAND_FAILED`.
Every event belonging to one file transfer, including its `file-transfer` lease acquire/release
events, carries the same `transfer_id`. Terminal-command events carry a non-secret `command_id`; the
started event includes the original command and bootstrap start cursor, the output-started event
identifies the first command-output cursor, and completion includes the exit code plus the internal
completion-marker range. A lease event also includes an `output_cursor` metadata snapshot for the
bundled attach client's local presentation; it does not change or consume raw Session output.
`FILE_TRANSFER_CANCELLED` is emitted only after cleanup releases the lease and includes
`reason: user_cancelled`, last confirmed progress, and `lease_released: true`, so an observing AI
can distinguish cancellation from transfer failure. A slow observer receives `dropped: true` if its
cursor predates bounded retention; it cannot block the Session reader or writer. Important errors:
missing/unknown Session, Session not open, invalid limit or timeout, timeout without cursor,
cancellation, deadline, EOF, or event-buffer failure.

## `terminal_wait_file_transfer`

Purpose: wait through intermediate Session events and return only when the identified file transfer
completes, is cancelled, or fails and its matching `file-transfer` lease has been released. Use this
tool rather than `terminal_wait` for a transfer outcome; `terminal_wait` observes raw terminal bytes
and a cancellation does not guarantee another byte or shell prompt.

- Supply `transfer_id`, the Session event `cursor`, and exactly one of `session_id`, `channel_id`, or
  `channel` (visible saved nickname). For a saved Channel, include the `registration_generation` from
  its `terminal_session_events` snapshot. The wait requires terminal read permission and returns
  the same generation on success. A replacement registration rejects the old cursor.
- Optional input: `max_events` (0 means 1024), `timeout_ms`.
- Result: `state` (`completed`, `cancelled`, or `failed`), `transfer_id`, `lease_released: true`,
  the terminal `event`, `next`, and `dropped`. Every completed transfer also returns top-level
  `source_path`, `requested_path`, `resolved_path`, and `renamed`; regular files additionally return
  `sha256`. `resolved_path` is the authoritative saved path after collision handling.

The three path fields have direction-independent meanings:

| Field | Meaning |
| --- | --- |
| `source_path` | Original file or directory location. |
| `requested_path` | Destination requested by the user or Agent, before collision handling. |
| `resolved_path` | Final destination actually saved by ChannelTerm. |

For a PC-to-board send these fields identify the local source, requested board destination, and
resolved board destination. For a board-to-PC receive they identify the board source, requested
local destination, and resolved local destination.

Capture the Session event cursor before starting the transfer, then obtain `transfer_id` from the
matching `FILE_TRANSFER_STARTED` event or active file-transfer lease. The cursor bounds retained
history while `transfer_id` prevents another transfer's terminal event or lease release from
satisfying the wait.

```json
{"session_id":"SER-1","transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","cursor":7,"timeout_ms":30000}
```

```json
{"state":"cancelled","transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","lease_released":true,"event":{"id":11,"timestamp":"2026-09-15T08:51:51Z","session_id":"0123456789abcdef0123456789abcdef","type":"FILE_TRANSFER_CANCELLED","actor":"user","metadata":{"transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","transferred":32768,"total":98304,"percent":33.3,"reason":"user_cancelled","lease_released":true}},"next":12,"dropped":false}
```

A successful send whose requested name already exists returns the resolved name directly:

```json
{"state":"completed","transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","lease_released":true,"source_path":"app.bin","requested_path":"/tmp/cterm/mcp-files/app.bin","resolved_path":"/tmp/cterm/mcp-files/app_1.bin","renamed":true,"sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","event":{"type":"FILE_TRANSFER_COMPLETED","metadata":{"transfer_id":"FL-KP2FK32MS3WMAY7CX3EY2DRZ7A","source_path":"app.bin","requested_path":"/tmp/cterm/mcp-files/app.bin","resolved_path":"/tmp/cterm/mcp-files/app_1.bin","renamed":true,"sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},"next":14,"dropped":false}
```

Clients should always use the top-level `resolved_path` for subsequent operations on the saved file.
Completed receive results expose the same fields and use `resolved_path` for the actual local
destination. Cancellation and failure results do not promote path fields to the top level.

This is a breaking event-schema replacement with no compatibility aliases. File-transfer events no
longer publish `local_path` or `remote_path`. During start and progress, consumers can use
`source_path` and `requested_path`; after `terminal_wait_file_transfer` returns
`state: "completed"`, they must use the top-level `resolved_path` as the final saved destination.

Progress, attachment, and unrelated lifecycle events are consumed internally. Completion and failure
events occur before lease release, so the Tool retains the matching terminal event and waits for the
matching `LEASE_RELEASED`; cancellation already follows release. `next` points immediately after the
later event required to establish both outcome and release. Once the Tool returns, a subsequent
ordinary Session write does not race the completed transfer's lease. `dropped` is true if any part
of the inspected range was no longer retained. Important errors: missing/null cursor, missing/empty
`transfer_id`, malformed completed-event path metadata, missing/unknown Session, Session not open,
invalid limit or timeout, cancellation, deadline, EOF, or event-buffer failure.

## Attachment and file-transfer reporting tools

For client-executed file transfers, `terminal_acquire_lease` returns `checkpoint_target.registration`,
an opaque nonsecret value unique to the open registration. An authenticated, nondelegated human
manager may also receive `checkpoint_target.channel_id` after the Host verifies an explicit saved
Channel binding. The receipt is for target comparison only. A new operation requires a new lease.

Lease acquisition/renewal results include optional public `client` provenance. Transfer event
reports retain that lease's initiator and operation ID across separate reporting calls; a later
reporter cannot replace the initiating identity. Legacy leases without identity retain request
provenance when available.

Resumable CLI reports add `checkpoint_id` (24 lowercase hex characters), boolean `resumed`, and
optional `checkpoint_origin` to event metadata. The origin is a bounded, client-retained report,
**not authenticated evidence of the original Host initiator**. Host projects only public identity
fields, rejects malformed/oversized values and strips unknown origin fields. This claim never
replaces the event's independently assigned `client`, changes permissions or authorizes resume.
New executions have new transfer IDs even when the checkpoint ID remains the same. Old records
without these fields have unknown original provenance; missing event history is not reconstructed.

`terminal_session_attach` and `terminal_session_detach` record one client's arrival or departure
on the Session event stream. Attach accepts exactly one of `session_id`, `channel_id` or
`channel`. A saved selector requires an authorized live binding. A nickname also requires
discovery access. Pass `registration_generation` with a saved selector to reject a changed
binding. The receipt contains `attached`, `session_id` and `session_ref`, plus
`registration_generation` for a saved selector. Use that `session_ref` as the `session_id`
on subsequent calls, including detach. Detach returns `detached` and both Session identifiers.
The Host checks observer access to the original registration and derives the event
actor from the authenticated client. An unidentified stdio observer is recorded as `unknown`.
Other clients keep their attachments and any current writer retains its lease.

`terminal_report_file_transfer` is the bundled CLI's status bridge to the host-owned event stream.
It requires `session_id`, the active lease's opaque `owner`, its `transfer_id`, and `type`
(`FILE_TRANSFER_STARTED`, `FILE_TRANSFER_PROGRESS`, `FILE_TRANSFER_COMPLETED`, or
`FILE_TRANSFER_FAILED`); it accepts optional `actor` and JSON-compatible `metadata`. The Host
requires the reporting client to hold current writer control on the original registration and
validates the unexpired lease and transfer ID before updating progress. The recorded initiator
comes from the lease. An authenticated reporter cannot select another actor label. It never writes terminal
bytes. Both directions use `source_path` for the origin and `requested_path` for the requested
destination. Completion is rejected unless non-empty string `source_path`, `requested_path`, and
`resolved_path` plus boolean `renamed` are present; a regular file also records `sha256`.
File-transfer events do not use `local_path` or `remote_path`. `FILE_TRANSFER_CANCELLED` is
Host-generated after a confirmed cross-process cancellation releases its lease and cannot be forged
through this reporting tool. AI clients can inspect all state through `terminal_session_events` or
wait for one terminal outcome through `terminal_wait_file_transfer`; they should not treat report
calls as a substitute for the existing file protocol or lease tools.

Bundled CLI progress metadata carries `sent` or `received`, `total`, `percent`, and best-effort
`speed`. A failed event retains those last confirmed progress values. User-confirmed cancellation
uses the stable `reason` value `user_cancelled`. A successful regular-file completion additionally
carries full lowercase `local_sha256` and `remote_sha256` values; because completion follows
verification, they match. Default directory completion uses the same fields for the verified
tar-stream digest. The optional CLI per-file directory mode uses `directory_mode: "files"` and
`checksum_scope: "manifest"`; those hashes identify the verified manifest. It adds `files_verified`
to completion, and `current_file`, `files_verified`, and `files_total` to progress metadata.
These are additive metadata fields; the tools and result schemas are unchanged. See
[directory modes](../getting-started/file-transfer.md#choose-how-to-transfer-a-directory).

## `terminal_enter_uboot`

Purpose: interrupt one serial boot countdown in the Host and confirm a fresh U-Boot prompt.
An Agent needs Host write access and `uboot` permission on the current serial registration. `reboot` also requires `exec`, and `diagnostics: capture` requires `read`. Losing any required grant cancels that task.
This is a write-capable, non-idempotent operation that can reboot the target. It uses the existing
terminal lease and refuses competing managed operations. Stay within explicit user authorization;
an existing request to enter U-Boot need not be reconfirmed, but does not authorize repeated resets.

Required inputs: `session_id`, `mode` (`wait_reset` or `reboot`), `countdown_pattern`,
`prompt_pattern`, `boot_started_patterns`, and `interrupt_data_hex`. Patterns are literal strings
of 1..256 bytes; the prompt is one exact line including spaces. Supply 1..8 boot-start patterns.
The interrupt is 1..32 bytes encoded as complete hexadecimal pairs without whitespace.
It may be a single key or a complete non-secret string; there is no default key or appended CR/LF.
Matching uses raw bytes, not rendered terminal text, regular expressions, or wildcards.
The client must derive settings from observed output or verified board/firmware configuration,
and ask the user about missing settings before calling. Countdown text alone does not identify
the required interrupt input. See [parameter selection examples](../getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).
The tool does not auto-detect settings, ask questions during execution, or provide a dedicated
credential-protection workflow. Already-idle prompts and silent countdowns are outside its fresh
countdown-then-prompt confirmation flow.
Tool discovery includes this preparation and clarification guidance without requiring an installed
skill. `terminal_read`, `terminal_write`, and `terminal_exec` descriptions also distinguish countdown
interruption from commands at an already-idle U-Boot prompt. Use raw writes for the latter, never
Bash execution; an empty Enter is not a neutral probe because it may repeat the previous command.

Optional inputs: `reboot_command` (required only in reboot mode; one printable Bash command),
`timeout_ms` (1..180000, default 60000), and `diagnostics` (`metadata`, default, or `capture`).
Reboot requires a caller-verified idle interactive Bash prompt. No command is assumed by default.
The bootstrap preserves echo, removes its own Bash history entry, and does not wait for a shell
completion marker after reboot. A failed or non-rebooting command can therefore time out.

```json
{"session_id":"SER-1","mode":"wait_reset","countdown_pattern":"Hit any key","prompt_pattern":"Zynq> ","boot_started_patterns":["Starting kernel"],"interrupt_data_hex":"20","timeout_ms":60000,"diagnostics":"capture"}
```

This example is board-dependent. Before manual reset, observe the matching `OPERATION_STATE`
event with `operation: "uboot"`, `status: "ready"`, `operation_id`, and `output_cursor` through
`terminal_session_events`. Readiness means the observer cursor is armed, not that the device reset.
Clients must allow the requested call duration and can observe events in a separate request.
HTTP tool discovery advertises `_meta["io.channelterm/uboot-http-cancellation"]: 1` when aborting
the original HTTP request cancels this operation, including legacy negotiated protocol versions.
This capability is absent from stdio discovery. Clients must abort that original request;
a separate cancellation notification alone is insufficient for legacy stateless HTTP calls.
Cancellation is scoped to the request. Other requests and healthy shared Sessions remain available. This
metadata adds no input/result fields and grants no additional write permission.
Save the event cursor before starting the operation and ignore older readiness events. Completion
events include the diagnostic ID when capture succeeded, allowing another client to retrieve it
after request cancellation. The archive's independently sampled event snapshot can precede this
completion event; its manifest records the operation outcome directly.

Result fields: `operation_id`, full `session_id`, `status`, `output_start`, `output_end`,
`countdown_cursor`, `prompt_cursor`, `countdown_matched`, `prompt_matched`, `bytes_written`, `elapsed_ms`, `dropped`, and optional
`diagnostic_id` / `diagnostic_error`. Bytes written include the reboot bootstrap when used. Cursors
count raw bytes; matched flags distinguish a real match at cursor zero from no match.
Only `entered` is confirmed entry. A failed write that accepted bytes isolates the original Session. A serving Host keeps an interruption record for submitted input whose outcome it could not confirm.
Failure statuses include `boot_started`, `timeout`, `cancelled`, `session_closed`, `output_lost`,
`write_failed`, `input_pending`, `unsupported_shell`, `cleanup_failed`, and fallback `failed`.
Failed calls carry partial results under `structuredContent.result` with `isError: true`.

Old buffered prompts cannot succeed. Binary noise and split markers are handled without UTF-8
decoding. Retained backlog is drained before acting; observed boot-start evidence takes precedence
over countdown/prompt matches. Output loss stops automatic writes. The Host sends the configured
interrupt at most once. A successful write without a fresh prompt is not success. Device/USB/OS
latency can still miss a window, and firmware may disable interruption entirely.

Cancellation/timeout stop further writes and release ownership without Ctrl-C, Enter, automatic
retry, persistent environment changes, or closing a healthy shared Session. Already submitted
reboot commands cannot be undone. Raw capture is opt-in and bounded; archive creation failure is
reported separately from the boot outcome. Metadata mode records operation events/results only.

## `terminal_export_diagnostics`

Purpose: create a ZIP of retained Session evidence. Required: `session_id`. Optional:
`include_raw` (default false). It never writes to the device. Raw output and write payload can
contain sensitive data; true explicitly opts into retaining them. Event metadata uses an allowlist
and excludes command text, arbitrary errors, credentials and lease owner capabilities.

Returns `diagnostic_id`, ZIP `size`, lowercase `sha256`, and UTC `expires_at`. Archives are held in
the owning Application's memory. Download requires the credential issuance that created the
archive and current terminal read permission on its original registration. A delegated instance
also needs its own valid delegation. Download an Agent's temporary Session archive before
the registration closes. Reopening the endpoint cannot authorize an old archive.
The Host rechecks the original endpoint's manual-only policy for each chunk, including after
disconnect. A diagnostic ID in an event grants no download permission. There are no new
listeners, arbitrary Host path arguments, or automatic uploads. At most four archives, each at most
16 MiB, are retained for 15 minutes with oldest eviction. Expired data is reclaimed on store access;
expired IDs cannot be read. Host exit loses all archives. Download promptly to persist evidence.

Archive contents:

- `manifest.json`: format version, Host build/OS/architecture, known Session metadata, unknown
  serial parameters explicitly marked, per-file hashes, cursor ranges and completeness limits.
- `activity.jsonl`: at most 256 recent writes; actual payload is included only with raw opt-in,
  up to 256 KiB total, with per-record truncation flags.
- `events.jsonl`: at most 256 recent lifecycle/operation events with bounded allowlisted metadata.
- `errors.jsonl`: operation status for a captured U-Boot failure; otherwise empty. No historical
  MCP error journal is implied; `historical_errors_available` is false.
- With raw opt-in, `terminal.bin`, `terminal.hex` (pure hexadecimal), and `terminal.log` (derived
  view escaping controls and invalid UTF-8 with bin offsets). Output is capped at 2 MiB.
- U-Boot capture additionally supplies `rx-index.jsonl` with file-offset/Session-cursor segments
  and application observation times. There are at most 4096 segments. Snapshot export supplies
  cursor mapping in the manifest and does not invent reception times.

Buffers are sampled independently, not as one transaction. Gaps, byte/segment limits, unavailable
buffers, retained-start cursors and payload truncation are explicit. A snapshot is not a complete
recording. Operation capture survives a later unavailable Session buffer, preserving bytes already
observed. Raw archives are lossless within their declared retained ranges, not automatically
redacted shareable reports. No transport timing or hardware health is inferred from them.

## `terminal_read_diagnostic`

Required: `diagnostic_id`, `offset` (nonnegative ZIP byte offset). Optional `max_bytes`
(1..65536, default 65536). Returns `data` (Base64), `encoding: "base64"`, `bytes_read`, `next`,
`eof`, total `size`, and `sha256`. Unknown/expired/evicted IDs and invalid ranges fail. Offset
equal to archive size returns an empty EOF chunk. These offsets are not Session cursors.

Use `next` until EOF, then verify total size and SHA-256. A CLI on another machine can save the
same archive under the originating credential with `channelterm diagnostics --diagnostic-id ID --output capture.zip --endpoint URL`.

## `terminal_exec`

Purpose: execute one non-interactive command through an idle interactive Bash prompt without adding
the command or ChannelTerm's bootstrap to Bash history.

- Supply `command` and exactly one of `session_id`, `channel_id` or an exact visible `channel` nickname. A participating client supplies its live instance and captured control proof in request metadata. On an otherwise authorized target, a standard client sending business arguments alone receives `control_required`. The example below shows business arguments only.
- Optional input: `timeout_ms` (default `30000`, maximum `86400000`).
- A successful call returns the canonical `session_id`, `command_id`, `exit_code`, `output_start` and `output_end`. These cursors delimit device output. Reading the bytes requires separate terminal read permission on the original registration. A nonzero exit code is a command result.

```json
{"session_id":"SER-1","command":"sha256sum /tmp/app.bin","timeout_ms":30000}
```

```json
{"session_id":"8f6f3c76a3903ca393b6ace8812f91fe","command_id":"CMD-0123456789abcdef01234567","exit_code":0,"output_start":420,"output_end":512}
```

An Agent needs Host write access and an explicit `exec` grant for the live registration and credential issuance. A command grant imported for the registration uses the Session selector. A temporary command grant explicitly approved on a saved Channel and an activated persistent SSH command grant also accept that Channel selector. Withdrawing that grant cancels its active command and fences further device writes. A fresh grant never resumes the earlier command. [Terminal permissions](configuration.md#saved-channel-terminal-permissions).

The command must be one non-empty UTF-8 line of at most 64 KiB and cannot contain control
characters. ChannelTerm acquires a `terminal` lease, checks retained write activity for unsubmitted
interactive input, hides the echoed internal bootstrap through cursor metadata, and runs the command
in a non-interactive child Bash without profile or rc files. The bundled attachment renders the
original command once in its local `AI` block; raw command output remains in the Session between
`output_start` and `output_end`. Internal wrapper writes use the `system` actor and do not create a
second Agent activity block.

For managed commands and U-Boot operations, the standalone Host records the task ID before
device I/O. A successful device result can carry an optional `record_warning` if cleanup
could not clear the local interruption record. Inspect the original result before starting
any new work. GDB and RSP status can report the same warning independently of debugger
cleanup or confirmed shell restoration. [Interruption records](configuration.md#device-task-interruption-records).

The parent prompt must be interactive Bash so it can delete the current bootstrap history entry. The
child cannot persist `cd`, `export`, aliases, shell functions, or other state into the human shell
or a later `terminal_exec` call. Use one compound command when state must be shared within a call.
Interactive/full-screen programs, password prompts, arbitrary key input, multiline scripts, and
deliberately persistent background jobs must use an explicitly managed raw-terminal workflow
instead.

The lease blocks other ChannelTerm writers until completion and is renewed internally; callers do
not use the public lease tools for `terminal_exec`. If retained activity indicates a partial human
or Agent input line, the call fails before writing any bootstrap bytes. ChannelTerm cannot portably
prove that an arbitrary terminal is showing a shell prompt, so clients must call this tool only at a
known idle prompt. Cancellation or timeout sends Ctrl+C, waits up to five seconds for remote echo
restoration, then releases the lease. If restoration cannot be confirmed, the Host closes the
original Session and retains the interrupted command ID for inspection. A failed startup write reports the command ID and confirmed bootstrap byte count. If the count is positive, the Host isolates that registration immediately because it cannot confirm the state of the remote line editor. A zero-byte failure releases the lease.

Important errors: empty, multiline, control-character, invalid UTF-8, or oversized command;
unknown/non-open Session; active lease; pending interactive input; non-Bash parent; timeout or MCP
cancellation; lost output marker; transport failure; or failed recovery. Do not include passwords,
tokens, or other secrets in `command`: the original text is intentionally retained in structured
Session events for observable `AI` presentation.

## `terminal_write`

Purpose: write an explicitly encoded payload to an active Session without adding delimiters.

- Required input: `data` and exactly one of `channel`, `channel_id`, or `session_id`.
- Optional input: `encoding` (`utf8`, `hex`, or `base64`; default `utf8`) and `actor` (`user`,
  `agent`, or `system`; default `agent`).
- Result: `bytes_written`. If the write fails after the Channel accepts a prefix, the error reports that count in `result.bytes_written`. The count measures submitted bytes. Inspect the target before sending further input.

When human takeover interrupts a write and the caller can still receive its wait notice,
the reply includes the confirmed prefix count alongside `result.wait`. This also applies to
`terminal_write_leased`. A bounded payload can leave a partial line or an interactive program
waiting for more input.

```json
{"session_id":"SER-1","data":"status\r","encoding":"utf8","actor":"agent"}
```

```json
{"bytes_written":7}
```

Hex input may contain whitespace. Base64 uses the standard encoding. The entire encoded payload is
validated before Session write, so malformed hex or Base64 writes nothing. A single call accepts at
most 1 MiB after decoding, regardless of the MCP transport or selected encoding. Input that cannot
fit is rejected before allocating its decoded copy. The actor is retained only in the activity
buffer and is never inserted into the device byte stream.

Important errors: payload larger than 1 MiB after decoding, missing/unknown Session, Session not
open, invalid encoding or encoded data, invalid actor, cancellation before or during application
retries, short write, and transport write failure. Safety: this tool controls the remote terminal.
Include `\r` or `\n` only when the target protocol requires it; ChannelTerm adds neither
automatically. A shell line sent with this raw-byte tool follows the remote shell's normal history
behavior. Agents should use `terminal_exec` for an idle Bash command that must stay out of history.

For files and debugging ELFs, run `channelterm file send` / `receive` from an environment that can
read the local file and reach the Session's HTTP Host. Select `--session` and the owning `--endpoint`,
then observe `terminal_wait_file_transfer` as described in the [transfer workflow](../getting-started/file-transfer.md).
Do not construct Base64/heredoc uploads with `terminal_write`: they bypass managed transfer progress
and payload suppression. For files already under a configured Host root, use
[`file_transfer`](#file_transfer). Otherwise, if CLI or file access is unavailable, report that
limitation. MCP does not upload bytes from another client's filesystem; the CLI opens no additional serial port.

A saved target uses the current control proof from [`terminal_control`](#session-control). The Host resolves the exact visible nickname or immutable ID and checks the write grant on that registration. A reconnect requires a fresh proof.

When another operation owns an exclusive lease, this tool returns a busy error such as
`Session SER-1 is locked by file-transfer`. It never waits for the lease or accepts an owner
capability.

## `terminal_acquire_lease`

Purpose: acquire one exclusive application-level writer lease for an active Session.

- Required input: one of `channel`, `channel_id`, or `session_id`, caller-generated opaque `owner`, and `type` (`terminal`,
  `file-transfer`, or `debug`).
- Optional input: none.
- Result: canonical `session_id`, `type`, UTC `created_at`, UTC `expires_at`, and `state`
  (`active`). A `file-transfer` lease additionally returns its non-secret `transfer_id`. The owner
  capability is not echoed.

```json
{"session_id":"SER-1","owner":"file-transfer-opaque-capability","type":"file-transfer"}
```

Only one lease may be active for a Session. Readers and their cursors continue normally. Other
ordinary writers fail immediately; a separate Session is unaffected. A lease expires 30 seconds
after acquire or its latest successful renewal.

Authenticated calls to acquire, renew or release a lease need write access, a live client
instance and the current Session control proof. Renewal and release require the initiating
instance or its authorized delegate as well as the owner capability.

For an Agent, standalone control and client lease acquisition require the registration's
terminal write permission in addition to the Host write setting. `terminal_write` and
`terminal_write_leased` recheck the grant before each device write. A later grant cannot
revive already withdrawn work. Managed debugger and bridge start responses include
`status.control` for follow-up calls.

The generic lease tools operate on client-issued leases. Host-managed transfers, commands
and debuggers retain their own leases. Use each operation's controls to manage its work.

On a persistent Host, acquisition records the client file lease before returning its ID. If Host storage
is unavailable, acquisition fails before device I/O. Release after cleanup retires the record.
An interrupted lease can be inspected with the [local operator command](cli.md#task-interrupted).

A `file-transfer` acquisition rejects unsubmitted interactive input, including a recalled shell
history line. The error instructs the user to clear the line with `Ctrl+C` at the normal prompt
before retrying. Rejection writes no terminal bytes and leaves no active lease.

Expiry releases writer ownership without the original owner capability. For file transfer, it also
publishes a failed terminal result with `reason: lease_expired` before
`LEASE_RELEASED(state=expired)`. File-transfer expiry blocks ordinary and stale leased writes and
new leases before closing/removing the original Session, including when no write is in flight.
This replaces the previous behavior that allowed another operation after idle file-transfer expiry.
A release received after that deadline cannot turn expiry into normal unlock. Debug expiry also
closes the Session; terminal expiry retains its existing in-flight-write policy. Closure is local
access revocation, not proof of remote program exit, TTY restoration, or safe reconnection. Final
events may be lost to observers when closure releases the retained buffers; `lease_released` does
not mean the Session is reusable.

If this Host enforces retirement of the HTTP Agent credential that acquired a
lease, it releases an unused terminal lease and its control proof. A terminal
lease that attempted device I/O, a file-transfer lease, or a debug lease requires
closing the original Session. Affected file transfers publish
`FILE_TRANSFER_FAILED(reason=permission_revoked)` and `LEASE_RELEASED(state=revoked)`.
A persisted interruption record reports an unknown device outcome.

Important errors: missing Session, invalid owner/type, or an already active lease. Safety: an owner
is a bearer capability and should be generated randomly, retained only for the operation, and never
logged.

## `terminal_renew_lease`

Purpose: extend an active exclusive lease before its Host-side TTL elapses.

- Required input: `owner` and one of `channel`, `channel_id`, or `session_id`.
- Optional input: none.
- Result: the same non-secret lease state as acquisition, with an updated `expires_at`.

Only the current owner capability can renew. A missing, expired, or replacement lease returns an
ownership error. Long-running operations must renew more frequently than the 30-second TTL; the
bundled CLI renews every 10 seconds.

## File-transfer cancellation control tools

Cancellation has two stages: begin a confirmation when the user requests stopping a transfer,
then submit the user's answer with resolve. Beginning confirmation alone does not cancel the
transfer or release its lease. Both decisions require a human management credential and a
current instance and control proof for the original registration. A replacement Session
requires a fresh observation. A checkpoint requires the admitted writer's authority as well
as the lease owner value.

`terminal_begin_file_transfer_cancel` requires `session_id`. It returns `active: false` and
`state: "inactive"` when no `file-transfer` lease exists, preserving ordinary terminal Ctrl+C
behavior. For an active transfer it returns `active: true`, `state: "confirming"`, and an opaque
`request_id`; a second concurrent confirmation is rejected. The Host withdraws an unanswered
request after 30 seconds without requiring client disconnection or cleanup. Renewing the transfer
lease does not extend this confirmation deadline. The response does not include an absolute
deadline or a separate confirmation-status query.

`terminal_resolve_file_transfer_cancel` requires `session_id`, that `request_id`, and boolean
`cancel`. `cancel: false` returns `state: "resumed"` immediately. `cancel: true` signals the lease
owner and normally returns `state: "cancelled"` with last confirmed `transferred`, `total`, and
`percent` after lease release. If the owner disappeared, TTL expiry returns `state: "expired"`
instead of waiting indefinitely. A stale request ID, including an answer carried over from another Host, is rejected. Only a direct user `y`/`Y` answer
should set `cancel: true`. An answer after the confirmation deadline uses the existing invalid-request
error. A completed transfer can still return its existing `completed` result if release won before
the answer. Removing the registration while the answer is waiting ends the call with an error
when the Host has no confirmed cleanup result. A delayed confirmation timer never revokes an
already accepted cancellation.

If credential retirement ends the lease while a confirmed cancellation is
waiting for release, the resolution reports `state: "revoked"` with the last
reported progress. Physical cleanup can still be in progress on the Host.

`terminal_file_transfer_checkpoint` requires `session_id` and the active lease `owner`. The bundled
transfer process calls it only at safe protocol block boundaries. It returns `action: "continue"`,
blocks while confirmation is pending, or returns `action: "cancel"`; a non-owner is rejected.
Unconfirmed expiry wakes the checkpoint, which revalidates the original transfer and lease before
returning `continue`. It does not release a lease, cancel a transfer, or close a Session. Transfer
owners receiving `action: "cancel"` must perform protocol cleanup and release their lease;
`terminal_report_file_transfer` publishes their progress/results. The checkpoint neither reports
progress nor answers a confirmation; use `terminal_resolve_file_transfer_cancel` for the answer.
File-transfer lease expiry and unconfirmed protocol recovery retain their separate fail-closed
behavior. These three tools carry control state only, never terminal bytes. The bundled attachment uses them for
Ctrl+C. AI clients should wait for the final result with `terminal_wait_file_transfer` rather than
initiating the user interaction themselves or waiting for raw terminal output.

## `terminal_write_leased`

Purpose: write through the active lease issued to this client.

- Required input: `data`, `owner`, and one of `channel`, `channel_id`, or `session_id`.
- Optional input: `encoding` and `actor`, with the same semantics as `terminal_write`.
- Result: `bytes_written`. If the write fails after the Channel accepts a prefix, the error reports that count in `result.bytes_written`. The count measures submitted bytes. Inspect the target before sending further input.

The owner must exactly match the active lease for this Session. The same 1 MiB decoded-payload limit
and encoding validation as `terminal_write` apply. This tool exists for multi-step operations such
as the CLI file transfer; normal terminal clients should continue to use `terminal_write`.

## `terminal_release_lease`

Purpose: release an exclusive Session lease after its operation completes or fails.

- Required input: `owner` and one of `channel`, `channel_id`, or `session_id`.
- Optional input: none.
- Result: `released: true`.

Release is idempotent when no lease remains, but a different owner receives an ownership error.
Closing a Session also discards its lease state.

## `terminal_close`

An authenticated human manager can explicitly remove a Session and release its endpoint using
the current instance and control generation. For SSH this disconnects the login and joins its
managed file tasks. A remote shell exiting on its own releases only the terminal use.

- Required input: non-empty `session_id` (opaque ID or short Session reference).
- Optional input: none.
- Result: the canonical `session_id`, `session_ref`, and `closed: true`.

```json
{"session_id":"SER-1"}
```

```json
{"session_id":"0123456789abcdef0123456789abcdef","session_ref":"SER-1","closed":true}
```

Important errors: missing, unknown, or already removed Session; cancellation before invocation;
transport close failure. Safety: this is a lifecycle-destructive operation for every attached
client. Detach a single CLI by closing its MCP client instead when the shared Session must remain
open.

## Debug tools

`debug_start`, `debug_command`, `debug_events`, and `debug_stop` implement native Linux user-space
GDB/MI. The Host, GDB, gdbserver, ELF, and idle Bash Session must share one Linux environment.
Local managed startup requires a local operator or a human manager using a nondelegated instance
without an operation-scoped credential. Ordinary Agents cannot currently obtain a managed target
grant. The Host rejects their launch and attach requests before looking up a Session, ELF or PID.
The Host and Bash shell must run as non-root users. Linux `no_new_privs` applies to GDB, the
gdbserver wrapper and launched children.
The Host resolves both debugger executables on its own PATH. Older clients must omit the
`gdb` and `gdbserver` fields. Launching the requested inferior still executes that program
with the permissions of the target shell.
Only one inferior, multiple threads, and all-stop execution are supported. See the
[workflow and examples](../getting-started/gdb-debugging.md) and
[Application lifecycle contract](../modules/application.md#user-space-debug-operations).

All four tools require a secret `owner` supplied at start (32..128 characters; generate it randomly).
Debug IDs alone do not authorize access. The internal lease owner is distinct and never returned.
Existing HTTP bearer authentication and loopback defaults remain unchanged. `debug_start`,
`debug_command`, and `debug_stop` are destructive, open-world, and idempotent-with-identical-request
operations. `debug_events` changes the client heartbeat and therefore is not annotated read-only.

For `debug_start` and `debug_bridge_start`, send the current control version. An authenticated
instance receives its task's control proof in `status.control`. Send that proof on subsequent calls.

A start retry requires current control of the original live Session registration, the same
credential issuance and delegation, and the original arguments and owner. A reconnect or
credential rotation requires fresh authorization for a new operation.

An external serial bridge has its own `rsp` grant. Remote gdbserver accessed through an
independent debugger remains an external workflow. Neither grants local managed startup.

| Tool | Required additional parameters | Optional parameters | Successful result |
| --- | --- | --- | --- |
| `debug_start` | `session_id`, `request_id`, `elf` | `args` string array, `pid` | `status` |
| `debug_command` | `debug_id`, `request_id`, `action` | `argument` | parsed MI `record` |
| `debug_events` | `debug_id`, integer `cursor` | `timeout_ms` (default 10000, range 1..30000) | `status`, ordered `events`, `next` |
| `debug_stop` | `debug_id` | `terminate` (default false) | `status` |

`status` contains `debug_id`, canonical `session_id`, `state`, current event-tail `next`, client
heartbeat `expires_at`, and optional `error`. States are `starting`, `stopped`, `running`, `exited`,
`recovering`, `closed`, and `failed`. `closed` means shell restoration was verified. A failed call
uses the ordinary MCP `isError` result, not a successful status object; subsequent authenticated
event reads can still inspect the retained failure. When submitted shell input leaves recovery
unconfirmed, `debug_events.status.recovery_failure` identifies the failed stage. For example,
`detach` identifies the MI detach command, `footer` the wait for the gdbserver wrapper, and
`shell_probe` the final shell check. Other possible stages are `setup`, `interrupt`, `terminate`,
`final_ack`, `rsp`, `mi`, `session`, `lease`, and `heartbeat`. The original registration is isolated
and `status.error` retains the underlying diagnostic. A read between transport disconnect and
publication of the final debugger event waits within its requested timeout. After the original Session disconnects,
the starting instance can read retained events with its original credential issuance, delegation,
owner capability and current write grant. The same identity and current writer control on the
original registration and lease are required for live event reads, commands and stop. The original endpoint's manual-only policy still applies.
These reads do not renew the heartbeat or restore the Session.

`elf` is an absolute native amd64/arm64 executable/PIE path. Start accepts at most 128 launch
arguments and 8192 combined path/argument bytes; NUL and newlines are rejected. The resulting
bootstrap must also fit Linux's canonical input line limit (4095 bytes); shorten paths/arguments
if it does not. `pid: 0` or omission launches. Positive PID attaches, disallows arguments, requires
a matching `/proc/PID/exe`, no controlling terminal, and no potentially shared character-device
descriptors. `/dev/null`, `/dev/zero`, `/dev/random`, and `/dev/urandom` are allowed. Unreadable process
state is refused. Pipes and sockets are rejected because their peers could forward Session I/O.
The target must not reopen terminal devices during debugging.

Start and command request IDs are 1..128 characters. The initiating instance can retry the same start ID and exact arguments
to retrieve the original operation. During a live debug heartbeat, the authorized writer can reuse a command ID to read its cached response or error. Changed
arguments are an error. No state-mutating command is automatically replayed after a timeout.
Start/MI commands have a 30-second maximum; uncertain execution fails closed. Stop uses an
independent 10-second recovery context even if its caller disconnects. A repeat successful stop
succeeds; a repeat failed stop remains an error. `terminate: true` is forbidden for attached PIDs.
After interrupting a running process, the Host rechecks the caller's authority before issuing termination.
If the caller has disconnected or lost permission, the Host attempts to detach and verify shell recovery.

Supported command actions:

| Actions | Argument |
| --- | --- |
| `break_insert` | One location, such as `add` or `/tmp/addition.c:2` |
| `break_delete` | Numeric breakpoint ID |
| `continue`, `next`, `step`, `finish`, `interrupt` | None; wait for subsequent stop/exit events |
| `stack`, `arguments`, `variables`, `threads`, `registers`, `register_names` | None |
| `thread`, `frame` | Numeric thread/frame ID |
| `evaluate` | One expression; function calls disabled, assignments may modify values |
| `renew` | None; refresh the 60-second client heartbeat |

Arguments are MI-quoted, limited to 4096 bytes, and cannot contain NUL/newlines. Raw MI/console,
non-stop mode, multi-inferior operations, and kernel debugging are not exposed. Each MI `record`
contains `kind`, `class`, `token`, `results`, and `text`. Nested tuples/lists retain their MI shape;
a string with non-UTF-8 bytes becomes `{"encoding":"base64","data":"..."}` rather than replacement
characters. Events contain `sequence` and `record`; lifecycle events use `kind: "lifecycle"`.
The record schema allows these nested MI values, whose fields depend on the selected GDB action.

Debug event cursors begin at zero and are separate from terminal cursors. Reads return at most 128
records. A stale/future cursor is an explicit error; no silent skip occurs. Timeout is an error and
does not end the operation. Event reads and new commands renew the 60-second client heartbeat;
use a new request ID for each explicit `renew`. Idle expiry attempts detach/restoration. Internal
lease expiry, transport loss, overwritten RSP bytes, or failed restoration closes the Session.
Application retains at most 128 operations, 512 events / 4 MiB per operation, and 4096 cached commands
/ approximately 16 MiB per operation. Exhausted retention requires ending debugging; Host restart
clears retained operation IDs. If the Host submitted shell input and could not confirm recovery, its
`DBG-` interruption record remains available through `task interrupted`. The record contains only
the task ID.


## External RSP bridge tools

These tools manage an independent byte bridge over an already-open serial Session on any supported
Host OS. They never launch/control GDB or gdbserver. The existing native Linux `debug_start`,
`debug_command`, `debug_events`, and `debug_stop` contracts remain separate.
The [target workflow](../getting-started/gdb-debugging.md#external-gdb-over-a-prepared-serial-session)
supports Linux boards with a compatible gdbserver over serial; it has no board-model or target-CPU
restriction. Bare-metal debugging is outside scope.

An Agent needs Host write access and an independent `rsp` grant on the original serial registration. Withdrawal stops the relay and closes the original Session. Republishing the grant cannot revive an old descriptor. A start retry after the bridge has ended returns an error. Use `debug_bridge_status` to retrieve the outcome. The original principal can inspect the final status with its management capability. If serial input was submitted without verified restoration, the Host retains an interruption record.

An HTTP Agent can leave after starting a bridge. If the executing Host enforces
retirement of that Agent credential, it shuts down the bridge and closes its
original serial Session. The resulting failure leaves target state unverified.
An already completed, verified restoration retains its recorded outcome.

`debug_bridge_list` accepts an empty argument object and returns `bridges`, an array of all
unfinished external bridges in this Host, ordered by numeric port, address, then bridge ID.
Each entry contains `bridge_id`, canonical `session_id`, `session_ref`, serial `target`, actual
bound `address`, integer `port`, `state`, `expires_at`, and `auto_keepalive`. Session metadata can
be empty after removal of the original registration, even when a new Session uses the same ID.
Empty inventory is `[]`, never `null`. Listed states are
`listening`, `connected`, `disconnected`, and `recovering`; terminal `closed`, `failed`, and
`restored` records are excluded. A concurrent transition can immediately supersede the snapshot.
It does not scan OS ports or include managed MI operations, other Hosts, or standalone gdbservers.

The list is read-only: it sends no target bytes and renews no heartbeat or lease. Cancellation
affects only the query. Clients with Host-wide read access can observe bridge
IDs, addresses, and the listed Session metadata without individual bridge owners. The result omits
all capabilities, connection descriptors, fingerprints, error messages, and terminal/debugger output. The CLI exposes this observation
as [`debug list`](cli.md#debug-list).

The management, single-status, and reporting calls below require the secret management `owner`
(32..128 characters on start). Management ownership is distinct from the generated connection
token and internal debug lease capability. A detailed status read also requires the original
credential issuance or scoped delegation and read access under the original endpoint policy.
Closing or restoring a live bridge also requires the original credential, a live authorized
instance and writer control on its registration. A retry of a completed close or restore can
return the existing outcome to its authorized owner. The owner can inspect a retained failure
after the Session closes. A replacement Session cannot
change which endpoint is checked.

| Tool | Required arguments besides `owner` | Optional arguments | Result |
| --- | --- | --- | --- |
| `debug_bridge_start` | `session_id`, `request_id`, `acknowledge_unverified_target: true` | `listen_address`, `allowed_peer`, `strict_port_pool` | `status`, private `connection` |
| `debug_bridge_status` | `bridge_id` | none | `status`; does not renew |
| `debug_bridge_renew` | `bridge_id` | none | `status` with extended `expires_at` |
| `debug_bridge_close` | `bridge_id` | none | `status`; closes bridge **and Session** |
| `debug_bridge_restore` | `bridge_id`, `confirm_shell_ready: true`, `tty_state` | none | `status`; preserves Session only after verification |
| `debug_bridge_report` | `bridge_id`, `sequence`, `kind`, `text` | none | `bridge_id`, `sequence`; acknowledges reporting only |

`status` contains `bridge_id`, canonical `session_id`, `state`, bound `address`, `expires_at`, `max_expires_at`,
`auto_keepalive`, `target_state`, and optional `warning`/`error`. States are `listening`, `connected`, `disconnected`,
`recovering`, `restored`, `closed`, and `failed`. Target state is `unverified` until successful shell
restoration changes it to `shell_verified`; neither connection nor EOF proves target readiness.
`DEBUG_STATE` Session events contain `bridge_id` and `state`, without secrets. The secret connection
object appears only in successful start responses and contains `address`, SHA-256 certificate
`fingerprint` (hex), and random `token` (64 hex characters).

With `listen_address` omitted, each Host rotates through `127.0.0.1:37100` through `37999`.
A synchronized cursor starts at 37100, advances across requests, and wraps after 37999; closing a
bridge does not reset it. Active logical reservations are skipped without a bind attempt. Each
remaining candidate is allocated by an actual TCP bind; unavailable ports advance the cursor,
with at most one pass per request. A pool fully reserved by this Host needs no scan. Exhaustion
falls back to an OS dynamic port (`:0`), or returns an error with `strict_port_pool: true`.
Explicit `listen_address` overrides this pool policy: a fixed port either binds or returns an error;
explicit port zero requests an OS dynamic port. `status.address` and `connection.address` always
contain the actual bound port. The 900 preferred ports are an allocation policy, not a device limit
or evidence of 900 concurrent debugging Sessions. Existing operation retention limits still apply.
MCP HTTP retains its separate default port **37099**.

Only a specific numeric IP with port 0..65535 is accepted;
no wildcard bind, hostname, or implicit all-interface fallback. A non-loopback bind requires one
numeric `allowed_peer` IP. Without an explicit peer, only loopback clients are eligible. All clients
must authenticate using TLS 1.3, certificate pinning, and the connection token. Exactly one
successful data client is admitted; no reconnect. After authentication the listener stays bound.
A current helper may authenticate one additional control socket on the same port; further
data/control sockets are rejected. The Host separately reserves the logical IP/port until final close,
failure, or verified restoration, including while disconnected. Closing a listener alone must not
be treated as OS reservation of that port. Conversely, releasing the logical reservation does not
guarantee the OS will immediately allow rebinding; allocation always checks actual bind results.
Authentication attempts have a three-second deadline
and are processed sequentially. Use the `rsp-client` CLI helper, not an unauthenticated raw TCP GDB
connection. The MCP listener's authentication/configuration is unchanged.

Start `request_id` is 1..128 characters, scoped to the authenticated credential issuance and
delegation. A retry with current control, the original live registration and identical owner
and arguments returns the retained descriptor. Reusing that request ID with
different arguments is an error. At most 128 bridges are retained per Host lifetime. Requests are
limited to 32 KiB and reject unknown fields. Start refuses non-serial/closed Sessions, conflicting
leases, pending interactive input, and incomplete input history when no persistent summary exists.
Target preparation is external; passive checks cannot prove RSP readiness, so missing explicit
acknowledgement returns an actionable risk error. Bytes are read from a new Session cursor.

The internal debug lease has a 30-second TTL. The one-second monitor checks it and renews when
at most twenty seconds remain. Only after confirming that lease can the monitor extend the
60-second management TTL for a connected helper with fresh control challenge/response evidence.
`auto_keepalive` reports this automatic renewal; `expires_at` is the current management deadline.
A paused target, breakpoint wait, or lack of RSP traffic does not prevent renewal.

Current `rsp-client` uses a second TLS connection on the **same listener and port** for control,
with the same pinned certificate, bridge token, and peer restriction. Only one data client and its
one control connection are admitted. The Host issues a fresh random challenge every ten seconds;
a missing control connection or response has a thirty-second deadline (loss is detected within
approximately forty seconds of the last successful response). TCP keepalive additionally probes
idle data sockets (10-second idle, 5-second interval, 3 probes, subject to OS support). Control
failure closes data; data EOF closes control. No heartbeat bytes enter GDB, Session, or standard
RSP, and no MCP Host token or management owner is exposed to the helper. The connection descriptor
format is unchanged. Use matching current Host/helper versions for automatic renewal. Legacy
data-only helpers remain accepted but require explicit management renewal.

Control liveness proves helper responsiveness, not target execution or acknowledgement of every RSP
write. A failure isolated to the data socket with unacknowledged traffic can still follow the OS's
TCP retransmission timeout; idle keepalive is not a per-write delivery deadline. The absolute
lifetime below remains a bound. Validate packet-loss behavior on the deployed OS/network separately.

Manual renewal requires the initiating credential and delegation, a live writer instance and the
current control proof on the original registration. A denied renewal leaves the running bridge
and its existing deadlines intact.

Call `debug_bridge_renew` every thirty seconds **while listening, arranging recovery after a
disconnect, or using a legacy helper**. It also renews the internal lease and fails closed if that
lease has expired. Status reads, reports, and RSP traffic alone do not renew management time.
Every operation has an absolute 24-hour maximum (`max_expires_at`), including manually renewed ones;
finish and restore/close before that deadline. Neither deadline can be resurrected. This caps a
forgotten but responsive helper; lost control cannot indefinitely reserve a serial Session.

Disconnect stops automatic renewal but retains the lease until recovery or the remaining management
grace expires. It sends no target bytes and does not prove detach or gdbserver exit. Data loss,
serial failure, either lease's expiry, and the absolute maximum close the Session. Ordinary
lease-release tools cannot bypass managed bridge recovery.

Restore requires a disconnected client, explicit confirmation that the target returned to its
shell, and the exact pre-debug `stty -g` snapshot (1..512 printable bytes). It sends a quoted shell
command to apply/read back that state and obtain a fresh split-token response. It does not synthesize
RSP detach/kill. The independent ten-second recovery deadline also closes a blocked serial write.
In interactive Bash, the probe removes only its own current history entry, if recorded; it does
not clear user history or change history settings. Other shells retain their normal history
behavior. This does not remove earlier raw setup commands sent through `terminal_write`.
Only verified restoration releases the lease while keeping the Session open. Close always ends an
unfinished bridge by closing its Session. Close and successful restoration are idempotent; terminal
states cannot be resurrected. A later close of an already restored bridge preserves that Session.

Start/close/restore have destructive and open-world annotations; start is deduplicated, while
close/restore are idempotent. Status is read-only; renew changes expiry. See the
[external GDB workflow](../getting-started/gdb-debugging.md#external-gdb-over-a-prepared-serial-session)
for target preparation, Windows/WSL networking, secret handling, and verification boundaries.

### External debugger reports

`debug_bridge_report` publishes selected, actual external GDB commands, their results, or observed
states into the existing Session event stream. `kind` is `command`, `result`, or `state`; `text` is
nonempty UTF-8, at most 4096 bytes. It is never executed, sent to the serial port, or interpreted as
RSP. Report after executing/observing the action externally. A `state` report cannot change the
Host's bridge/target state or prove recovery. No GDB log file is watched.

`sequence` is an increasing integer from 1 through 9007199254740991, scoped to one bridge.
Gaps are allowed. While the bridge and its lease are live, an exact retry of the latest accepted
sequence returns the same receipt without another event. Publication and retries require the
original credential and delegation, the management capability and current writer control on the
original Session registration. A closed bridge, an older sequence or a conflicting retry fails. Reporting
does not renew the heartbeat. Invalid input, wrong owner, cancellation, and reporting failures never
close the bridge or Session. External drivers must continue GDB independently; keepalive and any needed manual renewal remain separate;
do not gate debugging on delivery or re-execute a GDB command to retry its report.

Each `DEBUG_CLIENT_REPORT` has actor `agent` and metadata `bridge_id`, `sequence`, `kind`, `text`,
`reported_by: "codex"`, and `complete_audit: false`. This is caller-supplied reporting, not attested
execution or a complete audit of manual/automatic GDB actions. Read it through
`terminal_session_events` or `channelterm events`; each observer keeps an independent cursor.
Retention shares the Session's 1024-event ring; overwritten entries report `dropped: true` and
history is unavailable after Session removal or Host exit. Attach shows bounded live previews and
recent retained reports; see [CLI](cli.md#attach).

Reports are visible to every authorized Session observer. The caller must omit raw RSP, connection
descriptors, credentials, and sensitive program values. Known management/lease/TCP capabilities are
rejected if included in text, but this is not a general secret detector. The relay never generates
reports from protocol bytes. CLI previews escape control characters. The tool is non-destructive,
closed-world, and idempotent with respect to sequence retries; it is not read-only because it
publishes events. MCP transport authentication and the bridge owner capability are required.

## Authenticated client provenance

The public MCP endpoint accepts only registered Agent Bearer credentials. Human CLI/Electron operations use a separate operator route;
see [Agent and management credentials](configuration.md#independent-http-client-credentials).
The optional `client` object on activity and Session events contains public
`client_id`, `name`, and `kind` (`user` or `agent`). It is established by Host
credential verification, never an input argument, actor label, header-supplied
client ID or lease owner token. For an HTTP Agent, `client_id` is the Host-issued
`agent_id`. Renaming or rotating its credential preserves that ID. The HTTP MCP server
verifies the bearer on each request, including requests from an already connected client.
Attachment, transfer reports, managed operation
events and lease-related activity preserve the initiating registration. System
writes may retain `actor: system` while identifying an agent as the initiator.
Trusted internal callers and stdio observations without a registration omit `client`; this does not establish human
identity. HTTP rejects unregistered credentials, including the retired shared token, with 401.
Existing required fields and tool names are unchanged. Removal rejects future
HTTP requests with 401; an invalid registration store returns 503 for independent
credentials. It does not retroactively cancel work already accepted.

## Unified debug observation

`debug_overview` takes `{}` and returns `{observed_at, operations}` from the same Application
used by `channelterm debug list --all`. It is read-only, needs no per-operation capability and
never renews a heartbeat/lease, opens a target, scans ports/processes or reads terminal text.
The bounded inventory includes unfinished external serial bridges, retained managed runs and
explicit external registrations (at most 128 of each). Collection copies each owner's state;
concurrent transitions can supersede a row. Both debugger inventories require Host-wide read
access and reject delegated instances. They share one source for Host-observed bridge endpoints.

Each operation contains `id`, `name`, `mode`, optional-in-meaning `session_id` (empty when absent),
`connection`, `target_state`, `last_target_state`, `tunnel_state`, `source`, `client`, `updated_at`,
`stale`, and `ports`. `client` contains public authenticated `client_id`, `name`, and `kind`;
empty identity means unknown/local, never a verified human. Association uses the full Session ID,
not a short reference or endpoint. Missing Session metadata must not be matched to a replacement.

Modes are `serial_bridge`, `managed`, `tcp`, `ssh_tunnel`, `ssh_stdio`, `ssh_terminal`, and
`ssh_terminal_tcp`. Connection evidence is independent of target state (`unknown`, `running`,
`stopped`, `exited`). Serial bridges retain their listening/connected/disconnected/recovering
states; an authenticated bridge connection does not prove the target is running or stopped.
Managed state comes from the existing GDB/MI controller. Managed debugging uses its existing
Unix-socket/serial relay and has no invented TCP target port; its Linux restrictions remain.

Every port entry has `role`, `perspective`, `configured`, `address`, `port`, and `state`:

| Role | Meaning |
| --- | --- |
| `authenticated_bridge` | Actual Host TLS bridge listener, not a bare RSP target. |
| `local_forward` | Executor's local SSH forwarding endpoint. |
| `ssh` | SSH server endpoint, including any explicit non-default port. |
| `target` | Debug target endpoint; tunnel targets use the remote host's perspective. |

`state` is `observed`, `unknown`, or `not_applicable`. Only observed endpoints carry a nonzero
numeric `port` and `address`; configured endpoints remain separate, may contain port zero and
are not evidence of a bound listener. IPv6 uses `[address]:port`. No DNS resolution or connection
probe occurs. `perspective` is `host`, `executor`, or `remote`. SSH stdio and remote local GDB
have a non-applicable target TCP port. SSH-terminal TCP debugging retains a separate target role.

### External registration and structured reports

`debug_observation_register` requires write authorization and accepts:

- `owner`: private 32..128-character capability; never publish it in metadata.
- `request_id`: 1..128 characters, deduplicated within the credential issuance and delegation. Exact retries
  return the original operation; conflicting reuse fails.
- `name`: nonempty printable UTF-8 display name, at most 128 bytes.
- `mode`: `tcp`, `ssh_tunnel`, `ssh_stdio`, `ssh_terminal`, or `ssh_terminal_tcp`.
- `executor`: `manual` or `mi`. This declares the integration path, not trusted provenance.
- `session_id`: optional full ID; SSH-terminal modes require an existing SSH Session.
- `ports`: optional role objects with configured endpoints only. Missing roles are explicitly
  unknown/non-applicable; duplicate/irrelevant roles and invented stdio target ports fail.

It returns `{operation}` with an opaque `OBS-...` ID. Registration performs no target/process I/O
and grants no input lease. Manual registration remains unobserved. Registrations are in-memory
and retained until Host restart, including ended operations; the 128-item bound rejects further
registration rather than growing without limit. There is no speculative process discovery.

`debug_observation_report` accepts `id`, `owner`, increasing `sequence` (1..9007199254740991),
`connection` (`unknown`, `connecting`, `connected`, `disconnected`), optional `mi` (one structured
GDB/MI record, at most 8192 bytes), and `ports` containing the current endpoint evidence.
`ssh_tunnel` also requires independent `tunnel_state` using the same connection states; other
modes omit it or use `not_applicable`. Configured endpoints cannot change. Omitted observed
endpoints become unknown. Reports require the original credential issuance, the same delegation
when one was used, and the private owner capability. After credential rotation, register a new
observation. A delegated reporter can associate only its original Session registration and must
have a live instance to report. The response is `{operation}`. Manual registrations
cannot report an observed state. A new MI registration is needed to install a structured observer.

Reports are always labelled `source=client_report`, even when MI parses successfully. The adapter
extracts running/stopped/exited transitions, discards raw MI text and never injects commands into
an existing GDB. An executor should forward its own MI stream and report connection/endpoint
changes plus a fresh connection snapshot at intervals shorter than 30 seconds. Replaying the
latest identical sequence is idempotent and does not refresh time; conflicting/older sequences
fail. A fresh connected snapshot with no MI does not itself prove a running/stopped target.
After 30 seconds without a new report, current connection/target state becomes unknown and
`stale=true`; the last observed target state remains separately available. Disconnect likewise
invalidates current target state. Neither reporting nor observation extends debugger leases.

The Host timestamp is receipt time, not proof of when an external target changed. Reports require
caller redaction of unrelated secrets; do not send raw RSP, credentials, expressions or program
output merely to drive this overview. Reporting failures must not trigger debugger commands or
automatic re-execution. Manual shell GDB that has no registered structured observer is not detected.

## Session control

All Sessions are controlled by default. For terminal writers, missing registered
identity, live instance proof or control version returns `control_required`. Unregistered stdio is
read-only. Bounded reads can use ordinary arguments on both reclaiming and keep-mode Hosts.
Independent SSH file tasks use their own operation grants and resource references. See [migration](../getting-started/http-authentication-migration.md#default-controlled-sessions).

Each mutating Session request carries both `_meta["io.channelterm/instance"] = {id, secret}` and
`_meta["io.channelterm/control"] = {version, operation_id?}`. Control metadata is public fencing data,
not a credential. Debug/bridge ID-based mutations carry the same Session generation. The version
must be captured for that request, never silently refreshed after rejection. New connection creation
has no existing Session generation; authentication/instance and connection grants still apply.

`terminal_control` returns `action` on success. An Agent with a matching raw-write, activated persistent SSH command, or file permission can select a saved `channel_id` or an exact visible `channel` nickname for `status`. The response contains only `action` and `proof`. A terminal writer can `begin`, `renew` and `end` standalone control with the same selector and the captured proof fields. Use the returned `proof` in the metadata of subsequent raw writes. Client lease acquisition also accepts the idle proof directly and returns `control` for that lease. Host-managed scopes follow the lifecycle of their owning task.

The following table describes calls addressed by `session_id`.

An HTTP Agent's control scope survives the request that began it. Enforcing retirement of
the issuing credential on this Host releases an unused scope. If that scope attempted a raw
write, the Host closes its original registration because a partial command can remain on the
device. A new connection receives a fresh control proof.

| Action | Additional input | Successful result |
| --- | --- | --- |
| `status` | None | `control` with the full snapshot for a terminal observer, or only fencing fields for an authorized device operation |
| `begin` | Captured `version`, current `operation_id` if any, optional `multi_call` | `control` for one agent operation by default |
| `renew`, `end` | Exact scope `version` and `operation_id` | `control` |
| `takeover` | Exact observed `version` and `operation_id` if active | `result`; requires user + management |
| `allow` | Exact current `version` and `operation_id` if present | `control`; requires user + management |
| `result` | Original takeover/expired `version` and `operation_id` | Retained `result`, including after Session closure |

Session-addressed business clients can continue reading `control.version` and the optional
`control.operation_id`. A live instance with the corresponding raw-write, command, boot, RSP
or file permission can obtain these fields without terminal read permission. Discovery alone
does not permit either control query. A hidden Session and an absent Session return the same
lookup error. A full snapshot requires observation rights on the original registration.

The full `control` snapshot has `session_id`, `version`, `state` (`idle`, `active`, `stopping`, `human`, `failed`),
`writable`, `ai_paused`, and optional `operation_id`, public `client`, `expires_at`. `writable` is a
human-input hint for the requesting instance, never authorization. Session lists include the same
snapshot. Scope TTL is 30 seconds; renew before expiry. Reading does not renew it. Agent raw writes
require `begin` and the returned operation ID; managed operations associate their existing lease
with control automatically. Lease acquisition returns optional public `control` metadata; use it
for subsequent leased requests. By default an agent's scope ends on successful delivery of
one raw payload or release of its lease. A human can use the fresh version immediately.
Uncertain partial writes retain fencing. Clients that previously used one proof across several
raw writes or leases must now request `multi_call: true` at `begin` and call `end` as soon as
the sequence finishes. End explicit monitor/operation uses with `client_instance unuse` and
end the instance when finished. Human-initiated scopes retain their explicit end semantics.

`result` contains `session_id`, original `version`/`operation_id`, `status` (`stopping`, `taken_over`,
`failed`), `reason` (`user_interrupted`, `control_expired`), `recovery` (see below), optional public `requested_by`, and `retry_allowed: false`. Poll the exact captured
key; never substitute the current operation. Outcomes last up to five minutes, with at most 128
retained entries and earlier capacity eviction. Completion also publishes `OPERATION_STATE` with
`metadata.operation: "control"` and `metadata.result`. This is bounded observation, not an audit log.

| Status | Recovery | Evidence for the original registration |
| --- | --- | --- |
| `stopping` | `pending` | The old operation is fenced. Restoration is being assessed. |
| `stopping` | `session_closing` | The registration has left lookup. Its close or resource release is in progress. |
| `taken_over` | `restored` | Recovery is confirmed. The requesting human holds control. |
| `failed` | `session_closed` | The stream closed and its registration cleanup completed successfully. |
| `failed` | `close_failed` | The registration was isolated. Stream close, resource release or finalization reported an error. |
| `failed` | `close_unknown` | The registration left Manager ownership without a verifiable cleanup result. |

Only `restored` permits handoff. Cleanup receipts carry no device error text and cannot authorize
input, device reuse or replay. Independent SSH file work can delay release of a saved Channel claim.

The Host checks the original registration and its endpoint protection on each lookup. Its
authorized observers and the operator can read the full result. The credential issuance that
started an operation can also retrieve its own receipt after closure or loss of terminal read
permission. In that case the Host omits `requested_by`. A target-bound human delegate can poll
the takeover it requested while its instance and management permission remain valid. Read
permission on a replacement Session does not unlock the old result.

Takeover revokes old writes before recovery. Only verified recovery grants the requesting human
instance input; another human must explicitly take over. Only the controlling human instance or its valid target-bound delegate can directly release a human takeover. AI remains paused until `allow`, which
permits new work without restarting old work. Unknown raw/external execution or failed recovery
closes the captured Session. Expiry also closes it. Closing does not prove all remote processes
stopped. Ordinary reads and dedicated SFTP/SCP do not hold PTY control. Errors include `control_stale`,
`control_busy`, `ai_paused`, `instance_unavailable` and `user_interrupted`; discard unsent input and
never retry automatically. Private Host recovery can finish only the originally captured lease.

A validated, single-use, target-bound child delegation may execute its parent instance's control
scope under the same credential. Automatic child leases return paused human ownership to the
original parent; unrelated instances cannot inherit it.

Control rejection errors (`control_required`, `control_stale`, `control_busy`, `ai_paused`,
`user_interrupted`) include `error.retry_allowed=false`. This forbids automatic write retry; it
does not claim a particular recovery result. Executing calls, `OPERATION_STATE` control events
and exact-key `terminal_control action=result` queries provide complementary feedback. A reader
can reconnect and query a retained original key; no notification is sent to an AI chat.

## Host idle status

`host_idle_status` takes an empty object and returns `policy`: `mode` (`keep`, `release`, `exit`),
`origin` (`manual`, `desktop`), `session_timeout_ms`, `exit_timeout_ms`, `draining`, `sessions`, and
`truncated`. Optional `background_switch: true` advertises live desktop idle-exit management.
Each entry contains `session_id`, `reference`, `reason`, and an optional `idle_since`.
Reasons are `keep`, `idle`, `setup`, `debug`, `operation`, `lease`, `recovery`, `human_pause`,
`control`, `observe`, or `monitor`. At most 256 entries are shown; truncation never affects the
underlying complete decision. A source label describes composition, not authenticated client identity.

The tool requires Host-wide read access. It does not renew instances, acquire control, alter policy or open devices.
See [configuration](configuration.md#host-idle-policy) and
[reclamation semantics](../modules/application.md#host-idle-reclamation). On reclaiming Hosts,
a bounded read holds its registration until that call finishes. Without a registered instance, stream waits default to the existing 24-hour maximum. Closing the HTTP request cancels its wait. Persistent monitoring requires an explicit instance and Session use. Once an
idle Host exit commits, new work receives `host_draining`. Neither error permits automatic input
replay. `OPERATION_STATE` with `operation=idle_release`, `state=closing` and
`reason=no_registered_use` records removal before ordinary Session Close.

### Interrupted tasks and manual-only connections

A human `terminal_control` takeover accepts optional `locale` and `wait_seconds` (1–3600,
default 180). On a paused write the structured error includes `result.wait` when the calling
instance owns the interrupted task. A subsequent `status` from that instance can also return
`wait`. The object contains the original `version` and `operation_id`, status, endpoint,
UTC deadline, wait limit, `write_forbidden`, `retry_allowed` and a localized message.

Call `terminal_control` with `action: "wait"`, the full `session_id` and the **original**
version/operation pair, using the same registered instance. Keep its heartbeat alive. Allow
the MCP request to remain pending through the indicated deadline. The Host accepts one live
waiter. An explicit release before registration is observable until that deadline. On
`allowed`, read fresh terminal output and obtain current control before continuing the
user's goal. Never replay a discarded command. On `timed_out`, failed recovery, cancellation,
expired identity or unavailable Session, end the terminal task and await new instructions.
A client without this wait call does not register a continuation.

For example, an MCP TypeScript SDK client can set the transport timeout from the Host
deadline. Here, `client` is already connected, `credential` is its registered instance
credential, and `wait` is the interruption notice returned for `sessionId`.

```js
const result = await client.callTool(
  {
    name: "terminal_control",
    arguments: {
      action: "wait", session_id: sessionId,
      version: wait.version, operation_id: wait.operation_id,
    },
    _meta: { "io.channelterm/instance": credential },
  },
  undefined,
  { timeout: Math.max(1000, Date.parse(wait.deadline) - Date.now() + 5000) },
);
```

Registered user management may call `protect` or `unprotect` from its own instance with
the captured Session generation. These actions apply to the whole endpoint, so a
delegate scoped to one target cannot change them. Cleanup targets each sibling's
original registration. `policies` returns protected connection keys. For a saved connection without an
open Session, use `protect_saved` or `unprotect_saved` with `transport` and `endpoint`.
All three connection-level actions omit `session_id`. Live connections require the Session
operation. Protected targets are omitted from agent Session listings. Reads, pending output
waits and writes fail with `manual_only`. Management changes use the authenticated user
identity. The `actor` argument provides no permission.

A management caller can include an optional `profile_origin` in `terminal_open_serial`. Human management Session summaries can return this opener observation and a serial `serial_wire` string (baud/data bits/parity/stop bits/flow control). The origin consists of the CP-ID, an `@` separator and the lowercase SHA-256 digest of the resolved connection parameters. It grants no access and carries no credentials.
