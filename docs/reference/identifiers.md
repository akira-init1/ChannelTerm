# Identifiers and References

ChannelTerm exposes several identifiers with different ownership and lifetimes. They are not
interchangeable.

U-Boot `operation_id` values (`BOOT-...`) correlate a single call with readiness/completion events.
Diagnostic `diagnostic_id` values (`DIAG-...`) identify an immutable archive in its owning Host,
valid only until expiry, eviction, or Host exit. Neither is a Session identifier or filesystem
path. Diagnostic download offsets count ZIP bytes; they are unrelated to output, activity, and
event cursors. See [diagnostic tools](mcp-tools.md#terminal_export_diagnostics).

| Value | Identifies | Example |
| --- | --- | --- |
| Native serial target | A currently discoverable local endpoint | `COM8`, `/dev/ttyUSB0` |
| SSH destination | An explicit SSH login endpoint | `user@host.example` |
| Shared Session reference | A Manager-owned live Session | `SER-1`, `SSH-1` |
| Opaque `session_id` | One live Manager registration | `0123456789abcdef0123456789abcdef` |
| `device_id` | A Device Registry identity record | `dev_0123456789abcdef0123456789abcdef` |
| `debug_id` | One managed user-space debug operation | `DBG-example` |
| `transfer_id` | One file-transfer lease and its events | `FT-123` |

## Native serial target

Serial targets use the operating-system endpoint returned by discovery without adding a ChannelTerm
prefix. Typical forms are `COM8` on Windows, `/dev/ttyUSB0` on Linux, and `/dev/cu.usbserial-110` on
macOS. Windows names are matched case-insensitively; Unix paths retain case-sensitive filesystem
semantics.

Local management identifies a Host lifetime by a random instance ID and the exact listening
address and MCP path. A PID, port or short reference alone cannot establish continuity across
a restart. A separate CLI invocation inherits no selection from an attached window.

For `serial NAME`, a name selects a saved profile. Native ports and the `list` subcommand
take precedence. Use `attach` for references like `SER-1` or `SSH-2`. The private
`serial --profile NAME` form also accepts conflicting profile names. A label may be duplicated
or overridden and cannot identify a Session.

A native target asks ChannelTerm to discover and open an endpoint. It is not a Session. `serial PORT`, `connect`,
and the legacy native-target form of `attach` check that the port is currently present before opening it. The former
generated forms such as `SER-COM8` and `SER-/DEV/TTYUSB0` are not device targets.

## Transport-extension boundary

`TARGET` is a transport-neutral CLI role. `serial PORT` opens native serial targets such as `COM8` or `/dev/ttyUSB0`; SSH accepts `ssh USER@HOST` or `ssh NAME` for a [saved SSH alias](configuration.md#connection-aliases). The SSH host may be a
hostname, IPv4 address, or IPv6 address (optionally bracketed). The username is required; the SSH
port is selected separately by `--port`. URLs, embedded passwords, and host:port shorthand are
not accepted. No `ssh_config` alias resolution or SSH discovery is performed.

The SSH Session endpoint is `user@host:port`, or `user@[IPv6]:port`, including the default port 22.
This exact string and transport `ssh` determine reuse within one Manager.
`SSH-1` is a live Session reference accepted by `attach`, never a destination for `ssh`.

[`cterm ssh list`](cli.md#ssh) shows references and labels for open Sessions on the default local Host.
[`cterm list --transport ssh`](cli.md#list) combines the selected Host's live shared SSH Sessions
with saved destinations from local `[ssh.aliases]` and `[ssh.bindings]` tables. Each account, host and port appears
once. A saved binding alone does not mean the device is online. `KEY` shows the configured key
name for the next login. Use `--kind session` for live Sessions only or `--kind profile` for
saved bindings only. Add `--long` to see live Session references.

Each future Transport must own an unambiguous target grammar and its discovery or resolution rules.
Transport-specific open commands must preserve the meaning of existing values. In particular, short references of the form `<TRANSPORT>-<N>` remain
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

MCP tools that accept `session_id` resolve either the opaque ID or the short Session reference. CLI
`attach` also accepts both. A Session label is display-only: it may be empty or duplicated and
cannot be used as an identifier. Renaming it through the [terminal menu](cli.md#terminal-menu)
leaves the Session ID and reference unchanged. Only saving a profile makes the name reusable for login.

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

## `transfer_id`

The Session Host allocates a `transfer_id` when it acquires a `file-transfer` lease. The lease
acquire/release and every STARTED, PROGRESS, COMPLETED, FAILED, or CANCELLED event for that transfer
carry the same value. It is a correlation identifier, not the secret lease `owner` capability, and
is valid only for that Host process. Pass it together with the Session and an event cursor to
`terminal_wait_file_transfer`; do not use it as a Session ID or assume its current `FT-` formatting
is globally unique.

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
