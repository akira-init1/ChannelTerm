# Identifiers and References

ChannelTerm exposes several identifiers with different ownership and lifetimes. They are not
interchangeable.

U-Boot `operation_id` values (`BOOT-...`) correlate a single call with readiness/completion events.
Diagnostic `diagnostic_id` values (`DIAG-...`) identify an immutable archive in its owning Host,
valid only until expiry, eviction, or Host exit. Downloads check the originating principal and
its current observation permission on the original bound registration. A successor binding
cannot authorize an older archive. Neither is a Session identifier or filesystem
path. Diagnostic download offsets count ZIP bytes; they are unrelated to output, activity, and
event cursors. See [diagnostic tools](mcp-tools.md#terminal_export_diagnostics).

| Value | Identifies | Example |
| --- | --- | --- |
| `host_id` | Persistent HTTP identity in the Host authentication directory; the designated executor reserves this identity while running | `H-…` |
| `host_instance` in a retirement result | The running Host instance reporting credential retirement | Opaque instance identifier |
| Saved Channel ID | A durable resource across restarts and renames | `CH-0123456789abcdef0123456789abcdef` |
| Channel nickname | Case-sensitive catalog lookup, reserved to its last owner after rename or removal | `board-console` |
| Native serial target | A currently discoverable local endpoint | `COM8`, `/dev/ttyUSB0` |
| SSH destination | An explicit SSH login endpoint | `user@host.example` |
| Shared Session reference | A Manager-owned live Session | `SER-1`, `SSH-1` |
| Opaque `session_id` | One live Manager registration | `0123456789abcdef0123456789abcdef` |
| `device_id` | A Device Registry identity record | `dev_0123456789abcdef0123456789abcdef` |
| `debug_id` | One managed user-space debug operation | `DBG-example` |
| `transfer_id` in lease events | One file-transfer lease and its events | `FL-KP2FK32MS3WMAY7CX3EY2DRZ7A` |
| `transfer_id` in managed file-task status | One Host-managed file job, used for status and cancellation | `FT-…` |

## Native serial target

Serial targets use the operating-system endpoint returned by discovery without adding a ChannelTerm
prefix. Typical forms are `COM8` on Windows, `/dev/ttyUSB0` on Linux, and `/dev/cu.usbserial-110` on
macOS. Windows names are matched case-insensitively; Unix paths retain case-sensitive filesystem
semantics.

For `release`, the Host matches a native serial target against its existing registrations.
It uses the registration-time endpoint key and never opens the device to check ownership.
SSH release takes a Session reference or full ID. See [CLI release](cli.md#release-an-occupied-port-or-shared-connection).

For connection commands, a native target asks ChannelTerm to discover and open an endpoint. `connect`
and target-based `attach` check that the port is currently present before opening it. The former
generated forms such as `SER-COM8` and `SER-/DEV/TTYUSB0` are not device targets.

## Transport-extension boundary

`TARGET` is a transport-neutral CLI role. `attach` and `connect` currently open only native
serial targets; SSH connections use the explicit `ssh USER@HOST` command. The SSH host may be a
hostname, IPv4 address, or IPv6 address (optionally bracketed). The username is required; the SSH
port is selected separately by `--port`. URLs, embedded passwords, and host:port shorthand are
not accepted. No `ssh_config` alias resolution or SSH discovery is performed.

The SSH Session endpoint is `user@host:port`, or `user@[IPv6]:port`, including the default port 22.
This exact string and transport `ssh` determine reuse within one Manager. `list --transport ssh`
shows active SSH Sessions from the selected Host; it does not discover remote machines or keys.
`SSH-1` is a live Session reference accepted by `attach`, never a destination for `ssh`.

Each future Transport must own an unambiguous target grammar and its discovery or resolution rules.
The CLI attach dispatcher can add another transport-specific target kind without changing the
meaning of existing values. In particular, short references of the form `<TRANSPORT>-<N>` remain
live Session references: `SER-1` is not a serial target, and `SSH-1` identifies a
Session rather than an SSH host. A new Transport must update `list`, command help, this document,
and focused classification tests in the same change; it must not silently reinterpret an existing
Session reference or native serial endpoint.

## Shared Session reference

The Manager allocates short references using the transport prefix and a monotonically increasing
process-local counter. Serial Sessions receive `SER-1`, `SER-2`, and so on; SSH Sessions receive
`SSH-1`, `SSH-2`, and so on. A
reference is fixed at registration, is not reused during that Manager's lifetime, and disappears
when the Session is removed or the host stops.

`registration_generation` is the non-secret random identifier for one registration.
It changes even if two Hosts assign the same Session ID and short reference. Verify the
device before using its Session ID and generation to bind a saved Channel. A generation
alone grants no access.

For an interactive CLI attachment, use `attach --channel NAME` or `attach --channel-id ID`.
The Host resolves the saved selector once. Renaming the Channel preserves that view, while
replacing the live registration requires another attachment.

MCP snapshots addressed by saved Channel ID or nickname return this generation
alongside the stream cursor. Reuse both on a cursor read. The generation detects
a rebind even when the nickname, Channel ID and numeric cursor all stay the same.
Raw terminal writes and client leases use the same selectors. Their control proof
identifies the live registration and operation. Obtain a new proof after reconnect.

Manager reserves the uppercase short-reference format for its own registrations. A supplied
Session ID cannot shadow an active or retired reference. Transport names that produce the same
display prefix share one counter.

MCP tools that accept `session_id` resolve either the opaque ID or the short Session reference. CLI
`attach` also accepts both. A Session label is display-only: it may be empty or duplicated and
cannot be used as an identifier.

## Opaque `session_id`

Normal serial and SSH opens generate 16 cryptographically random bytes and encode them as 32 lowercase
hexadecimal characters. Treat the value as opaque; its current representation is not a parsing
contract. It is the canonical key returned in MCP results and the long CLI listing.

The ID identifies a Session, not a port or physical device. Reopening an endpoint after the old
Session is removed creates a new ID.

## `device_id`

`terminal_list_devices` exposes `device_id` as public runtime behavior. It identifies the Device
Registry's best match for a discovered adapter, not a live Session and not an endpoint name.

Persistent IDs use the `dev_` prefix plus a random 128-bit value and are recovered through state
matching. The value is not a hash of VID, PID, serial number, path, or endpoint. A `runtime`
identity also receives a random-looking `device_id`, but `persistent: false` means it is valid only
for the current process.

`usb_path` evidence identifies a device class at one physical USB location; it is weaker than a
device serial number and must not be described as proof of the same physical board after moving
ports.

Simultaneous endpoints with the same durable evidence all receive distinct runtime identities;
enumeration order cannot award one the persistent ID. Electron discovery selection carries a
temporary `device_id` plus endpoint, never a saved profile or Session ID. Main rechecks a current Host
snapshot before an explicit open and rejects disappearance, identity changes, and endpoint moves.
This narrows stale-selection mistakes; hardware can still change after the check, and runtime or
USB-location identities do not prove physical continuity. Manual port entry keeps endpoint semantics.

## `transfer_id`

The Session Host allocates a `transfer_id` when it acquires a `file-transfer` lease. The lease
acquire/release and every STARTED, PROGRESS, COMPLETED, FAILED, or CANCELLED event for that transfer
carry the same value. It is a correlation identifier, not the secret lease `owner` capability, and
addresses live events only in that Host process. A persistent Host can also retain this ID in an
interruption record after loss of the executor. Pass the live ID together with the Session and an event cursor to
`terminal_wait_file_transfer`. Each acquisition receives a fresh random value, currently prefixed
with `FL-`. A Host-managed file task has its own `FT-` identifier for status and cancellation.
Treat both values as opaque. A new Host issues fresh cancellation confirmation IDs as well.

## Correct usage

```text
COM8 or /dev/ttyUSB0 -> resolve/open local serial target
SER-1                -> read/write/attach/close existing shared Session
session_id           -> canonical programmatic address of that Session
device_id            -> correlate Device Registry identity records
transfer_id -> correlate one file-transfer lease and outcome
```

Do not pass `device_id` to Session operations. Do not pass a native target such as `COM8` to a tool
expecting an existing Session. Do not infer a target or endpoint from an opaque Session or device
ID. `SER-1` and `SER-2` identify live shared Sessions, never physical serial ports.

## Debug identity and requests

`debug_id` is an opaque Host-lifetime operation identifier, not a Session reference or an ownership
secret. Debug tools also require the caller's secret `owner`; knowing a debug ID alone grants no
control. Start `request_id` values are scoped to the canonical Session ID, and command request IDs
to one debug operation. Exact retries reuse the existing operation/result; conflicting parameters
are rejected. Debug event cursors start at zero and are independent of every Session cursor.


## External bridge identity

`bridge_id` (currently displayed as `RSP-<opaque-token>`) identifies an external bridge operation,
not a Session or Transport reference. Management calls require the separate secret `owner`.
Start request IDs are scoped to that owner and fingerprint all arguments exactly, including the
supplied Session reference. IDs/results remain retained through terminal states for Host-lifetime
retry deduplication. TCP connection tokens are independently generated secret capabilities; they
are not Session IDs, management owners, or lease owners. Neither status nor Session events exposes
them. See [bridge contracts](mcp-tools.md#external-rsp-bridge-tools).

## Registered client IDs

`CL-<random-hex>` identifies one credential registration in a Host authentication
domain. It is public provenance, not a Session ID, Attachment handle, operation
ID or capability. A display name may be duplicated and never authorizes an
operation. Reusing a credential across processes attributes them to the same
registered client; a CLI file-transfer subprocess should preserve the initiating
client's credential. Registration survives reconnects, so it is not evidence
that a client is online. Missing identity means unregistered/unknown, even if an
old actor label says `user`. See [independent credentials](configuration.md#independent-http-client-credentials).

## HTTP Host identity

`H-<random-hex>` is the public persistent identity in `http-host.json`. It selects one local
client-registration domain, not a Host process, endpoint, live Session or authentication capability.
Hosts using the same authentication directory share it; separate `CHANNELTERM_HOST_CONFIG_DIR`
directories isolate domains. Credential rotation does not change this ID. See
[HTTP configuration](configuration.md#paths) for migration and storage.

## Client instance and use IDs

`CI-...` identifies a volatile runtime instance under a registered client; one credential can
have multiple instances. `CU-...` identifies an explicit Session use or accepted call. An operation
captures its originating use ID, and a delegated child retains its parent's operation ID. These
opaque public IDs are neither Session selectors nor credentials. Public lease-use snapshots have
`lease:<session_id>` IDs and do not expose lease owner capabilities.

Private instance proofs and one-use delegation secrets are separate from these IDs. Instance
end/expiry does not end accepted operations. Host restart invalidates proofs while the stable
registered client ID survives. See [instance presence](mcp-tools.md#client-instance-presence).

Transfer displays correlate a Host-managed `FT-...` task with its optional Session transfer ID;
independent SSH tasks do not need a fake Session. A serial checkpoint ID stays fixed across resume,
while each execution has a new transfer/operation ID and current initiator. Its retained `origin`
is a client report, never a capability or proof of the original Host identity. GUI abbreviations
are display only; expanded details retain complete public identifiers.

A serial file checkpoint also records a non-secret Host-issued registration identifier. It changes
on every new registration, including when a restarted Host reuses `SER-1`. It cannot select a Session
or authorize a write. See the [manual resume workflow](../getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories).

## Debug observation IDs

Unified debug inventory uses an operation `id`, distinct from its optional full `session_id`.
External registrations return opaque `OBS-...` IDs; existing managed/bridge operations retain their
own IDs. An observation ID is neither a Session selector nor a credential. Independent TCP/SSH
operations may have no associated Session and never require a fabricated terminal ID. Private
report capabilities remain outside public inventory; the authenticated registered `client_id`
identifies the reporter, not a process/window instance. See the [debug observation contract](mcp-tools.md#unified-debug-observation).

## Control generations and operations

`CV-...` is a volatile Session control generation; `OC-...` identifies a multi-call control scope.
Both are opaque public fencing values, distinct from Session IDs, `CU-...` provenance uses and private
lease/instance proofs. A takeover/result key includes the full Session ID and original generation
and scope ID. Ending a scope, takeover and allowance invalidate old generations; never substitute a
successor's values to retry work. See [Session control](mcp-tools.md#session-control).

## Agent registration ID

The Agent management surface exposes the registered client ID as `agent_id`. Its value matches the authenticated `client_id` on MCP operations. Renaming and credential rotation preserve this ID. Processes sharing the same credential share that identity. In [Agent activity](gui-host-api.md#agent-activity), `session_id` identifies the observed runtime Session. The optional `channel_id` identifies the saved Channel bound to the original registration when observed. A call or retained result with only a Session ID has no recorded saved Channel. Reconnection never relabels an older observation. Each tracked invocation has an independent Host-generated `call_id` for its lifetime and retained history.
