# Session Module

`internal/core/session` owns shared Session lifecycle above a protocol-neutral Channel, the single
Channel reader, retained output, retained write activity, retained structured events, and Manager
registration.

The Manager assigns a random generation when it registers a Session. Its listing returns
the Session ID, short reference and generation from that registration. A caller confirming
a saved Channel supplies the observed generation. The Manager checks it while publishing
the binding, so reusing a Session ID or short reference cannot transfer a confirmation.
After removal, the Manager retains the Host's binding cleanup until the original stream
closes successfully. It invokes cleanup outside the registration lock. A captured close completion
follows that exact registration through stream close, resource release and finalization. Host
shutdown joins tracked cleanup, including deferred claim release. Transferring a stream out of
Manager ownership without a tracked close leaves its cleanup unconfirmed. A temporary
registration can supply a lifetime to an authorized reader. Binding the Session,
removing the registration or starting Manager shutdown invalidates that lifetime.
Application checks terminal read permission on the original registration when
delivering observations and diagnostic archive bytes.

Application operations can publish the generic `OPERATION_STATE` event with an operation ID,
kind, status, and output cursor. Session stores it without interpreting bootloader protocols.
U-Boot matching and diagnostic ZIP retention remain Application responsibilities. Output retains
raw bytes and independent cursors; no terminal escape filtering or receive timestamps are added.

## Lifecycle

Manager reports registration and the outcome of closing an owned Session through an optional lifecycle observer. A read failure and an explicit release carry distinct reasons. The HTTP Host persists these decisions using the [lifecycle diagnostics format](../reference/configuration.md#host-lifecycle-diagnostics).

```text
open --> closing --> closed
  |         ^
  +--failed-+
```

The opening service establishes the Channel under a cancellable endpoint reservation. A Session
starts open once it takes ownership of that Channel. A failed setup publishes no Session.

Only `open` permits read, write, activity read, event read, and resize operations. `Close` wakes
waiting readers, closes the Channel to unblock active I/O, waits for the reader goroutine, releases
buffer memory, and enters `closed`. Concurrent and subsequent closes wait for the first close result.

Application may deliberately remove and close a Manager-owned Session when an application lease
expires during an in-flight Channel write, a file-transfer lease expires even without an active
write, or file-transfer recovery cannot be confirmed. Application prevents new writes before
asynchronous expiry closure. This uses the existing `Close` contract to interrupt an otherwise
non-cancellable Channel write; it does
not add context or deadline semantics to the protocol-neutral Channel interface. Closure stops
local access; it does not roll back delivered bytes or establish remote program/TTY recovery.

An unexpected reader error enters `failed`. EOF is treated as an output end condition. Received
bytes returned with an error are appended before the error is handled. A Manager-owned Session then
notifies its Manager, which removes that exact Session instance and closes it to release the Channel
and all retained buffers. The terminal state after cleanup is `closed`; waiting readers still
receive the original reader error recorded before cleanup.

## Ownership and concurrency

For both serial and SSH, Application establishes the stream before handing it to
`session.New`. The opening service closes the stream if construction fails.
After successful handoff the Session owns the established
Channel until close. One reader goroutine calls `Channel.Read` and appends bytes to the receive buffer.
Session never delegates Channel reads to consumers.

When the Host opens an SSH Session, Manager publishes the companion connection registration
under its registration lock before returning the Session to readers or concurrent openers.
It checks cancellation again before publication and closes a rejected candidate outside the lock.
The Session owns only its terminal channel and the associated use of the SSH connection.

Writes use a separate mutex across the complete short-write retry loop. Concurrent callers therefore
cannot interleave their payload bytes. Before each Channel write, Session runs the caller's optional
continuation check. Application rechecks the captured registration, control and lease here, so a
withdrawn grant or human takeover can stop the rest of a payload before recovery finishes. If the
check fails after a short write, Session records and returns the number of bytes already accepted.
`Close` does not wait for that write mutex; closing the
Channel is responsible for releasing an in-progress blocking write and avoids a lock cycle.

This serialization protects byte-level write boundaries only. Session does not infer writer intent
and does not provide writer ownership, an exclusive lease, a transaction, priority, arbitration, or
shell-state coordination. Application implements authenticated control scopes and human takeover outside Session; see
[Application control](application.md#default-session-control-and-recovery).

## Activity

Every confirmed write records a `SessionEvent` with timestamp, actor (`user`, `agent`, or `system`),
operation (`write`), and a copied payload. A partial write followed by an error records only the
confirmed prefix; a zero-byte failure records nothing. Activity metadata is never forwarded to
Channel.

Retention bounds both event count and combined payload size. The oldest complete events are evicted
before either limit is exceeded; an oversized event is not retained, and older cursors report
`Dropped`. Capacities and cursor details are owned by the [activity buffer contract](buffer.md#activity-buffer).

Activity and remote output are independent cursor streams. Reading one cannot consume or modify the
other.

## Structured event stream

The Event Stream is a third, independent bounded cursor stream. It retains `Event` values with a
per-Session monotonic `id`, timestamp, Session ID, type, actor, and JSON-compatible metadata. It
does not contain terminal bytes or activity write payloads.

The current event types are `SESSION_CREATED`, `SESSION_ATTACHED`, `SESSION_DETACHED`,
`LEASE_ACQUIRED`, `LEASE_RELEASED`, `FILE_TRANSFER_STARTED`, `FILE_TRANSFER_PROGRESS`,
`FILE_TRANSFER_COMPLETED`, `FILE_TRANSFER_CANCELLED`, `FILE_TRANSFER_FAILED`,
`TERMINAL_COMMAND_STARTED`, `TERMINAL_COMMAND_OUTPUT_STARTED`, `TERMINAL_COMMAND_COMPLETED`, and
`TERMINAL_COMMAND_FAILED`, `DEBUG_STATE`, and `DEBUG_CLIENT_REPORT`. Managed MI transitions carry
only `debug_id` and `state`; external bridge transitions carry only `bridge_id` and `state`.
Neither includes credentials. `DEBUG_CLIENT_REPORT` carries explicitly selected external-debugger
text, not raw Session bytes: bridge ID, report sequence, kind, text (at most 4096 UTF-8 bytes),
`reported_by: codex`, and `complete_audit: false`. Application validates the report owner and
known capabilities; Session stores it as ordinary event metadata. Reporting never changes target
state or renews a lease. Reports share the bounded event history and are not a persistent audit.
One file transfer's lease acquire/release and status events all carry the
same process-local `transfer_id`. `file-transfer` and `debug` lease events also include an `output_cursor`
snapshot used only by attach presentation to suppress the corresponding internal raw-output range.

One isolated Agent command carries the same non-secret `command_id` across its command events.
Command metadata records the original display command, bootstrap/output cursor boundary, exit code,
or failure text. Internal shell wrapper bytes remain raw Session output and `system` write activity;
the event cursor metadata lets presentation suppress only that wrapper without changing Session
storage. Lease owner capabilities are never event metadata.

Event metadata for file progress includes confirmed byte counts, total size, percent, and
best-effort speed. A user-confirmed cancellation is published after lease release with last
confirmed progress, `reason: user_cancelled`, and `lease_released: true`. Failure metadata retains
the last confirmed progress, and successful regular-file completion includes the verified
`local_sha256` and `remote_sha256` values. File-transfer metadata never exposes a lease owner
capability.

`ReadEvents` and `ReadRecentEvents` give every observer an independent event cursor. The
[event buffer](buffer.md#structured-session-event-buffer) overwrites old events for slow observers
and reports `Dropped`.
Publishing does not send on observer channels, so it cannot block Channel reads, Session writes, or
another observer.

## Optional stream capabilities

Read, write, close, and lifecycle state form the complete base Channel contract. `Resize` remains on
Session for current terminal compatibility, but Session invokes it only when the established Channel
implements the optional `channel.Resizer` capability. File, debug/JTAG, and other non-terminal
Channels therefore do not need a meaningless resize method.

## Manager

`Manager` owns registered Sessions and fixed `SessionMetadata` (`Transport`, `Endpoint`, `Label`,
`Reference`). Labels may be empty or duplicate. References are allocated from a per-transport
monotonically increasing counter and are not reused during Manager lifetime.

Manager assigns each registration a random, non-secret generation. It changes even if a new
Host assigns the same Session ID and short reference. The file lease returns this generation
for [manual checkpoint verification](../getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories).

The Host may bind one verified persistent resource to an exact open registration. Manager
checks the opaque ID and the reference together under the registration lock. Concurrent attempts
to assign the same resource to different registrations cannot both succeed. Removing the entry
discards its binding. Registering another Session with the same opaque ID creates a fresh entry.

Lookup and removal accept the opaque Session ID or short reference. `Remove` transfers ownership
without closing; its caller must close the returned Session. `Close` removes and attempts to close
every current registration, joining cleanup errors after all Sessions have been processed. Shutdown
is irreversible: it first rejects new registration, waits for every in-progress `Open`
attempt, and closes any candidate that finishes after shutdown began. Concurrent callers of
`Manager.Close` wait for the same cleanup. All callers receive its joined error, including callers
that arrive after shutdown completes.

The Host claims a registration for closure by its opaque ID and immutable reference.
This immediately removes it from lookup. Manager tracks the closer through stream closure,
release of the registration's resources, the Host's lease cleanup, and the lifecycle observer's
return after reporting the outcome. The observer runs outside Manager locks. A Channel read
failure uses the same path. Shutdown joins every close already in progress when shutdown
began and includes its cleanup error. A later registration with the same ID has a new reference.

`Open` reserves an endpoint while one connection attempt is in progress. Within one Manager,
it returns the existing active Session for the same exact `transport + endpoint` pair. Only
`open` and `closing` Sessions still own an endpoint. `failed` and `closed` registrations do not prevent a later attempt.

Manager observes terminal lifecycle completion from the default Session Core. When a registered Core
reaches a terminal state because its Channel reader returns an error or EOF, Manager atomically
removes that same instance and calls `Close`. This prevents failed Sessions from retaining the
Channel, receive buffer, activity buffer, event buffer, or a stale list entry. An instance check
prevents a delayed completion signal from removing a newer Session that reuses the same ID.

After a successful registration, Manager publishes `SESSION_CREATED` with display metadata.
Registration remains complete even if an observer is slow.

## Conservative input summary

`Core.HasPendingInput` is an optional consumer capability above the unchanged Session interface.
It summarizes confirmed non-system writes while holding the write mutex, independently of bounded
activity retention. CR, LF, Ctrl+C, and Ctrl+U clear pending input; other non-backspace bytes mark
it pending, and backspace cannot prove the line is empty. Internal system protocol bytes leave
this summary unchanged. It supports safe debug takeover; it does not establish remote shell state,
parse escape sequences, or change retained bytes. Debug lease coordination belongs to Application.

## Client provenance

Write activity and structured events can carry optional public `client` metadata
(`client_id`, `name`, `kind`, and optional `instance_id`, `parent_instance_id`,
`operation_id`, `entry`, `declared_entry`). Application/Host adapters establish it; Session
only retains it in the existing bounded buffers, independently of raw bytes.
The `actor` field remains an execution/source label; system cleanup can carry an
agent's initiating client identity. This is neither a complete audit nor a new
Session owner or authentication service. Empty provenance remains unknown.
Application owns online instance lifetime separately. `entry` identifies the accepting adapter;
`declared_entry` is an unverified client label. Session does not process instance proofs or
heartbeats, and presence changes never rewrite buffered provenance or terminal bytes.
Transfer events distinguish authenticated `client` from client-reported `checkpoint_origin`
metadata. The latter is historical correlation only. Existing bounded event retention and drop
semantics apply; a missing initial event or source field never proves human initiation.

Control completion uses the existing `OPERATION_STATE` event with public, bounded result metadata.
It does not alter raw output or the byte-serialization contract. Application owns generation fencing,
AI pause and restoration decisions; Session only retains the event in its existing finite buffer.

Application may remove an unused Session under an explicitly enabled Host idle policy. Session
owns no idle timer or client-presence authority. The Application publishes `OPERATION_STATE` with
`operation=idle_release`, `state=closing`, `reason=no_registered_use` before invoking ordinary Close
outside admission locks. Existing Channel/Transport cleanup, finite buffers and close semantics
apply. Reopen requires a new explicit connection; old IDs and unsent input are not restored. See
[Host idle reclamation](application.md#host-idle-reclamation) for protected work and atomic admission.

Explicit independent opens reserve a creation attempt in Manager without entering the reusable
endpoint slot. Shutdown waits for these attempts and closes rejected candidates. See
[SSH opening](application.md#ssh-open-invariants).

A Host opening an already approved resource can use `Manager.OpenBound` to publish its resource ID and cleanup in the initial registration. It joins the ordinary endpoint opening reservation. A reused registration must already match that resource ID. Failed creation, declined publication and reuse leave the supplied claim with the caller. Successful creation transfers cleanup to Manager.

An opener can use `Manager.OpenMatching` with an opaque, non-secret connection settings key. Concurrent requests still reserve a single endpoint. Only a registration created with the same settings key can satisfy a reuse request. The key stays inside Core.

Registration metadata can record the opener's profile ID and settings digest. A serial registration also retains the resolved wire settings used for reuse checks. Both remain fixed for the life of the registration. Resource access continues to use verified Channel and registration identities.
