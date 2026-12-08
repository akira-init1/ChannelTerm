# Application Module

An operator Session inventory can project a verified saved Channel's ID and
nickname. Application checks the registration generation and resource binding.
Discovery policy edits check the reviewed Channel, credential issuance and
previous visibility under the catalog transaction. Device rights and SSH login
delegation have independent management operations.

`internal/core/app` is ChannelTerm's UI- and protocol-neutral use-case layer. Adapters receive
structured values and do not reproduce Session, configuration, or connection lifecycle rules.

`Application` is constructed with a required `*session.Manager`. A Device Registry is optional until
a device or decision use case is called. The caller owns both long-lived resources: constructing or
discarding an `Application` does not start or close the Registry or close the Manager. Application
retains the Manager directly for transport-neutral Session lookup, listing, and removal;
Transport-specific services use that same Manager to coordinate endpoint open/reuse and transfer
successfully connected Sessions into Manager ownership.

The standalone HTTP Host shares one Application between MCP and the
[desktop connection adapter](../reference/gui-host-api.md). GUI SSH creation reuses `OpenSSH`;
no GUI-specific lifecycle or authentication policy is added to Core.

The Master Valve starts closed for each Application. Authenticated automated
work captures its original admission window and retained workers keep that
window across request completion. The protected-call registry also supports
an in-memory veto for a verified saved Channel ID. It binds terminal use to the
original registration and treats an unbound call on a matching endpoint as
ambiguous. Filterable inventories check their rows and discard a prepared
response on closure. The operator management endpoint controls both scopes.
The Host loads its protected Channel denials before serving. A failed close
write leaves the live veto active. An open publishes after durable storage.
An operator can inspect a saved Channel's runtime valve, the Host Master Valve,
and the endpoint manual-only rule together. The lookup uses the immutable ID
and does not require a live registration.

For Agent raw terminal input and managed Bash commands, Application also requires
a human approval on the executing Host. The approval pins the Agent credential
issuance, the original registration and each continuously granted effect.
Independent requests from processes sharing the issuance match the same scope.
Overlapping live or paused scopes for the same effect are rejected. Each open
approval interval has its own cancellation signal. Pausing, ending, expiry or
closing a Valve fences that interval, including requests already received before
a subsequent resume. A takeover pauses affected approvals. The Control Generation,
exclusive lease and private operation checks continue to apply at device I/O.
The management receipt describes authorization state. Operation receipts and
confirmed input counts describe device effects and recovery.

The standalone Host supplies its saved resource catalog to Application. Discovery projects the public fields using the resource grants and the credential generation verified at request authentication. A list captures one immutable file-grant publication, then filters by the original verified registration, credential write ceiling and current endpoint restrictions. The caller sees the authorized protocol/direction pairs. Each task still goes through live admission. It does not enumerate hardware, acquire leases or retain Sessions. [Discovery contract](../reference/mcp-tools.md#saved-channel-discovery).

For a managed transfer, an immutable saved ID or an exact nickname visible to the credential resolves to the confirmed live registration. The Host captures that registration for execution. Renaming or reusing the nickname cannot retarget the task. Both
Channel and Session selectors pass through the same file grant and worker admission checks.
Serial transfers also need control of the terminal stream. Renaming a Channel preserves its ID. A removed or disconnected Channel cannot
start a new transfer. A saved Channel request can omit its protocol. Application chooses from the verified backend and this credential's grants for the requested direction under the transfer admission lock. SSH prefers SFTP and can select SCP when only SCP is granted. An exact retry returns the original task and protocol to its owner.

Human management can associate an exact saved ID with an open registration for the verified
endpoint. The caller supplies the observed Session ID and registration generation. Manager
rechecks that generation while publishing the binding. For SSH, Application compares the saved login, host, port and pinned host key with
the Host-owned authenticated connection for that registration. A missing or different pin
rejects binding even if the new peer is separately trusted for SSH. A binding
is scoped to one registration and supplies no operation authority.

## Managed file-transfer tasks

When binding a persistent Channel, Application reserves both its immutable ID and the
verified SSH key or normalized serial endpoint in the local catalog's owner directory.
Multiple clients of that Host share the binding. Another Host can bind an unrelated
resource concurrently. An admitted file worker retains the claim through cleanup.
After process exit the successor must verify its own new registration and permissions.
All product SSH opens, including dedicated foreground and Host-profile file transfers,
also acquire the runtime's peer reservation before opening any device channel. Multiple
clients may use separately authorized connections or file views in the executing Host.

`StartFileTransfer`, `FileTransferStatus` and `CloseFileTransfers` own bounded jobs over the existing
serial and SSH copy use cases. MCP only translates arguments/results. Composition supplies file service settings at startup. A human manager publishes temporary grants;
a designated SSH executor can activate separately approved persistent operations on a verified login.
Shutdown cancels and joins tasks before closing the Session Manager. Accepted task
lifetime survives its starting request; client identity and exact retry fingerprints bind admission,
observation and cancellation. A supplied terminal instance must still be live. Application intersects
its operation scope with the enclosing request's captured registration before exposing any retained
result, including an exact retry. A status wait rechecks this scope before returning.
Serial captures a never-reused registration reference, renews a private
lease and restores the child shell before release. Failed recovery closes that Session.
Profile-backed SFTP/SCP opens a dedicated connection. External callers need a grant
for their credential generation, direction and protocol on the profile's account and
pinned SSH peer. Reload checks that same permission before retaining each job.
For a live grant, reload resolves the operator's observed registration generation and full
Session ID to an open serial Session or a retained SSH Connection. A later Host cannot
publish a grant for a replacement that reused the earlier ID and short reference.
For a saved Channel rule, reload verifies the pinned target against both the catalog and
the binding held by this Host. It publishes the rule into the same registration permission
table used for live grants. The binding stays valid through cleanup of admitted work.
Binding a replacement registration requires a fresh permission publication on its owner.
A live SSH file task checks the credential issuance, protocol, direction and authorized Host root, then reserves a file use on the verified connection. New starts on a live registration need an open terminal. The worker retains its own reference through cleanup even if the PTY closes. A PTY takeover permits both existing and newly authorized independent SSH file tasks. Revocation, endpoint protection and explicit disconnect apply at their own scopes.

The standalone Host records terminal commands, U-Boot operations, managed transfers, client-executed
Session file leases and debugging tasks before device I/O. Managed-transfer retries wait for the same admission result. Record I/O runs outside
the grant lock. A process exit can leave an interrupted task whose device outcome is unknown. The next
Host starts with fresh runtime state. Inspecting or acknowledging a record performs no replay
or cleanup on the device. An optional `record_warning` in a final status reports a failure
to clear the local marker independently of the verified device result.

`ReloadFileTransferConfig` reads file service settings from the Host's startup configuration
path. Existing temporary permissions survive only for unchanged scopes. `ImportFileGrants`
explicitly replaces temporary file permissions from reviewed rules. Both require human management. Candidate reads and validation are serialized with
other reloads. Admission stays available during local validation. Publication and admission
share the coordinator lock. A worker captures its root and endpoint at admission. Publication
cancels workers that lost either grant. Each worker releases its operation and connection
resources before reporting its final status. Retained retries refer to the original job.

`ReloadChannelFileGrant` uses the same publication lock and cancellation rules. It
captures the current binding before reading the configuration, then rechecks ownership
before replacing that registration's permissions. A handover invalidates the request.
The scoped operation cannot publish a different root or change another registration.

Rooted Host selections enter private snapshots before remote mutation. Downloads are verified there,
then copied exclusively into the configured root; publication errors may leave a partial new path.
Auto serial TAR uploads compare extracted manifests before exclusive publication. SSH reuses the
existing copy engine and the selected live connection or configured profile. Each task uses its selected protocol's
metadata and readback operations on the same SSH connection as its payload. Bounds,
mode semantics, progress and retry retention belong to the
[public contract](../reference/mcp-tools.md#file_transfer).

## Serial profile configuration

`ReadSerialProfiles`, `SaveSerialProfile` and `SetSerialDefault` use the Serial service configuration
path without opening a Transport. Reads resolve Core defaults and do not create absent configuration.
Saves validate serial settings, require explicit replacement of an existing name, and preserve the
CLI first-save default behavior. Default selection requires an existing name. Mutations use the
Core context-aware configuration lock; cancellation before saving leaves existing contents intact,
but a lost response after saving begins requires re-reading before retrying. The desktop adapter
adds wire limits and safe errors; [configuration](../reference/configuration.md#precedence-and-saving)
owns storage and precedence semantics.

## Use cases

- `OpenSerial`: load or create configuration, resolve a profile, apply explicit overrides,
  optionally save through a locked read-modify-write transaction, connect or reuse a Session,
  optionally write one wake carriage return, and return Manager-owned metadata. Reuse requires
  the same baud rate, data bits, parity, stop bits and flow control on that registration.
  A mismatch leaves the active Session open. A wake request applies only to a new connection.
- `OpenSSH`: validate explicit SSH settings, connect or reuse a PTY shell Session, and return
  Manager-owned metadata without reading or writing connection profiles. If a caller supplies a
  host-key fingerprint, reuse requires the same fingerprint on that exact live registration.
  A mismatch leaves the existing shell with its current users.
- `RunSSHFiles`: run SFTP management or SFTP/SCP copying on a dedicated connection without a
  Manager or shared Session. Own local file handles, recursive traversal, overwrite decisions,
  cancellation, progress callbacks, and structured results for adapters.
- `ListSessions`, `ReadSession`, `ReadSessionActivity`, `ReadSessionEvents`, `AttachSession`,
  `DetachSession`, `WriteSession`, `ResizeSession`, `ExecuteTerminalCommand`, `AcquireLease`, `RenewLease`,
  `ReleaseLease`, `LeaseStatus`, `BeginFileTransferCancel`, `ResolveFileTransferCancel`,
  `FileTransferCheckpoint`, and `CloseSession`: operate by opaque Session ID or short Session
  reference.
- `WithFileTransferShell`, `SendFile`, `ReceiveFile`, `SendFileWithCancellation`, and
  `ReceiveFileWithCancellation`: enter one target-side non-interactive shell per transfer, stream
  bounded chunks through a cursor-based Session view, coordinate the minimal Linux shell protocol,
  report acknowledged progress, and verify byte count and SHA-256 without owning local files or
  presentation. The shell scope keeps all internal chunk commands out of the interactive parent
  shell's history; nested probing and receive operations reuse the same scope. The
  `WithCancellation` forms accept an explicit safe-boundary cancellation probe for adapters that own
  local input state.
- `ListSerialPorts`: enumerate ports without opening them or changing Registry state.
- `ListSerialProfiles` resolves the selected ordinary defaults and serial profile file. The desktop reads the same file revision and CP-IDs. Save and default operations compare the reviewed revision under lock. Reads perform no device I/O.
- `ResolveSerialTarget`: verify that a native operating-system serial endpoint is currently present.
- `ListDevices`, `ReadDeviceEvents`: expose Registry presence lists and cursor streams.
- `DeviceSnapshot`: atomically expose the list with Registry scan health and the last successful
  scan time. Failed/stale lists are historical evidence, not current availability. This read does
  not scan or open devices. See [scan health](device-registry.md#scanning-and-events).
- `ConnectionDecision`: combine exact device presence, exact active Session metadata, and policy
  without changing state.

## Terminal resizing

`ResizeSession(ctx, identifier, owner, cols, rows)` requires write access and the current SSH
size capability. Credentialed callers also present a live client instance and current Session
control proof. The CLI watcher and desktop route use this same entry. Lookup, lifecycle,
unsupported-capability and Transport errors remain visible to the caller.

A newly created SSH terminal grants its first view a private size capability. Reuse grants none.
`TakeResizeControl` replaces the capability on explicit management takeover.
`OwnsResizeControl` checks possession and `ReleaseResizeControl` releases the matching owner.
A stale release cannot revoke a successor. Releasing or losing a view never promotes an observer.

Records are keyed by non-reused Manager references, pruned against live SSH registrations, and
locked per Session across validation/submission. Competing requests return busy without queuing;
other Sessions remain independent. Dimensions are positive uint16 character counts; the desktop route bounds them to 1-1000. Serial
control is unsupported. Closing a Session can unblock transport I/O; a timeout cannot recall an
already submitted window change. No OS descriptors or SSH-library types cross the application API.

## Serial open invariants

`OpenSerial` checks authority before profile resolution, saving settings or reserving an endpoint.
Direct CLI composition declares the local operator. Remote raw serial and SSH opens require
human management authority. A supplied instance must be current and free of target-scoped
delegation. The credential's write ceiling and terminal grants apply to subsequent work on
the verified registration. Discovery decisions grant no authority to select a new endpoint.

`serialService` reserves the platform-normalized serial endpoint with Manager, opens the port
through the serial driver, and hands the established stream to Session. The stream owns the
physical port's sole close handle. Opening can block and runs outside the registration lock.
Concurrent callers receive the first successful Session or the same opening error.

A Session candidate is connected before Manager registration. On construction, connection,
cancellation, or wake failure, the service closes the unregistered candidate. A reused Session keeps
the original profile, label, and Transport configuration.

If flow control blocks the optional wake write, cancelling the opening context closes the
unpublished stream and waits for the write to return. Host shutdown also cancels that context.
A driver open already inside the operating system can still take time to return.

Generated Session IDs use 16 random bytes encoded as hex. ID generation is retried a bounded number
of times if it collides with an existing registration.

## SSH open invariants

The foreground CLI declares the local operator. Desktop SSH setup requires an authenticated human
management credential before Transport setup or endpoint reuse. The connection dialog can run
before a terminal instance exists.

`OpenSSH` reuses the same Manager and candidate-cleanup helpers as serial opens. Its endpoint key
is the exact `user@host:port` (IPv6 is bracketed), paired with transport `ssh`. Different users or
ports create independent Sessions. Reuse preserves the first connection's credentials, label,
and PTY dimensions; it does not authenticate again or resize the shell. No DNS alias or hostname
case normalization is implied. Metadata contains no key, password, or signer.

`OpenSSHRequest.Config` carries library-independent settings, credential file paths, and optional
context-aware password/unknown-host confirmation callbacks supplied by the adapter. Application
asks the SSH Transport constructor to validate and load them; it does not construct or receive
third-party SSH signers, clients, sessions, or callbacks. Generic Session I/O still sees only the
existing Channel contract.

Explicit independent SSH opens bypass the reusable endpoint slot. Each opening participates in
Manager shutdown and candidate cleanup. Independent shells never replace the default reusable
shell. A candidate connects before registration. Failed or cancelled candidates are closed, and failed
opens do not reserve the endpoint. Successful SSH Sessions use opaque random IDs and `SSH-N`
references from the existing Manager. There are no changes to Session or generic read/write/close
ownership. See the [SSH workflow](../getting-started/ssh-terminal.md) for CLI Host lifetime.

## Dedicated SSH file operations

For a desktop operation on a live SSH Session, Application checks the local operator, registration
and peer, retains the original connection, and records the task before starting its dedicated
login. The interruption marker stays locked until file cleanup and release of that reference.
Losing the companion cancels this file operation. Losing the executing Host leaves an inspectable
marker. See [device task interruption records](../reference/configuration.md#device-task-interruption-records).

`RunSSHFiles` validates requests and preflights upload trees before connecting. Only regular files
and directories are uploaded; source symlinks and special files fail. Directory copies require
`Recursive`. An existing destination directory receives the source basename. Missing destination
parents are not implicitly created. `Overwrite` is false by default; replacing a same-type regular
file or merging a directory tree requires explicit opt-in. This is not transactional: cancellation,
disk-full errors, or disconnects may leave partial files and directories, including a truncated
previous file when overwrite was selected. No automatic retry/reconnect or rollback is performed.

`Resume` is an explicit single-file SFTP put/get mode. It rejects SCP, recursive copies,
`Overwrite` and `SafeReplace`. Existing regular destinations are opened without truncation;
new destinations use exclusive creation. Application compares every destination byte with the
source prefix before appending through the same handle. A larger destination or mismatch fails
without writing. Progress begins at the verified offset; result `Bytes` counts only new payload.
Resume always enables complete SHA-256 readback, including the prefix, and syncs local downloads
before closing. Partial files remain after interruption; callers repeat the same explicit paths
and authenticate again. No checkpoint database or credentials are persisted. Concurrent source
or destination mutation is outside the contract; these checks do not lock the remote filesystem.

`SafeReplace` is an opt-in alternative for SFTP put/get with `Overwrite`. Application owns a
random, exclusively created sibling temporary file and only replaces the destination after a
complete copy and successful close. Local downloads also sync the temporary file. Uploads require
the advertised POSIX rename extension before any staging; local replacement follows the OS's
`os.Root.Rename` semantics. No delete-first fallback is used. Cleanup is attempted on failure;
an unavailable remote connection can leave a staging file whose path is included in the error.
This is per-file staging, not a whole-tree transaction or rollback. Replacement creates a new
file and does not preserve the previous inode's permissions, ownership, ACLs, or hard links.
`Files` counts completed replacements; `Bytes` can include an incomplete staged copy.

`Verify` accepts `none` (also the empty default) or `sha256`, with verification restricted to put/get.
Application hashes the SFTP source stream, then reopens the closed destination and hashes exactly
the expected size with cancellation checks. Upload verification reads the remote destination back;
download verification rereads the local destination. A safe replacement verifies the temporary file
before rename. SCP preflights the remote hash utility before copying: Transport hashes uploaded
payloads and invokes Application after each file's final acknowledgement; Application compares that
digest with the remote destination hash. For downloads, Application compares the remote source hash
with a local reread after protocol acknowledgement. No shared Session or terminal exec is involved.

`Verification` receives `SSHFileVerification` with the file name and empty hashes before checksum
work, then matching `SourceSHA256`/`DestinationSHA256` values on success. A callback error aborts;
the match event precedes a safe rename and does not confirm replacement. `VerifiedFiles` counts
successfully completed files whose digests matched, and remains zero when verification is disabled.
`ErrSSHFileVerificationMismatch` supports `errors.Is` for a completed hash comparison that differs;
it does not imply rollback or successful publication. Local/remote SFTP no-overwrite guards preserve
`fs.ErrExist` for adapter classification.
`Files` excludes a file whose verification failed; earlier verified files remain counted on a later
failure. `Bytes` remains payload-only and excludes checksum readback traffic. Read/size errors,
missing tools, malformed remote hashes, and mismatches fail without fallback. Checksums do not
provide disk durability, namespace locking, or snapshots against concurrent mutation.

Remote child paths preserve the caller's literal parent path. In particular, the application does
not lexically collapse `symlink/..` when appending an upload basename or descending into an SFTP
directory. Only the server can resolve its filesystem's symlinks correctly.

Downloads use `os.Root` to confine remote-selected descendants within the caller-selected local
destination parent. Remote names cannot contain separators, drive/stream syntax, control characters,
Windows device aliases, or trailing spaces/dots. Duplicate names (case-insensitive for portability),
more than 100,000 entries, or depth beyond 128 fail. Existing local symlinks and type changes are
rejected. SFTP does not follow remote source symlinks; legacy SCP cannot identify server-side symlink
expansion, but its received entries are still confined and validated. Local creation modes are
0600 for files and 0700 for directories, subject to OS semantics; metadata preservation is not promised.

Progress counts per-file bytes accepted by the stream, not durable remote storage. `Files`/`Bytes`
results count copied files and payload bytes; failures return an error and may include partial counts.
For SCP downloads, Transport supplies the completed-file count only after local copying and the
final protocol acknowledgements and any requested verification succeed. Payload bytes from a failed
file can still be included.
Every ordinary copy first reports `(name, 0, size)`, including empty files, before payload copying;
resume reports the verified existing offset instead of zero.
A callback error aborts the operation. These callbacks do not indicate that close, acknowledgement,
or safe replacement succeeded; the operation result supplies authoritative completed-file counts.
The file client is always closed. No Session events, cursors, MCP schemas, or writer leases change.
SSH file-operation errors carry a `StageError` identifying transfer failure; connection and
authentication errors retain their Transport stage. Wrapping preserves `errors.Is` cancellation,
deadline, and filesystem identities. No secret input is included in these diagnostics.
See [file transfer](../getting-started/file-transfer.md#sftp-and-scp-over-ssh) for user-visible limits.

## Read and write behavior

`WriteSession` and `WriteSessionWithLease` reject a payload larger than 1 MiB before Session lookup
or lease acquisition. This application-layer limit applies to decoded bytes regardless of the
calling adapter or transport. MCP additionally rejects input whose decoded size cannot fit before
allocating the decoded copy.

A nil read cursor returns recent retained data. A supplied cursor waits through the Session.
Application does not encode terminal bytes, add presentation, or merge output with activity.

`WriteSession` validates the actor and retries short writes while honoring context cancellation
between retries. Session still provides lower-level byte-boundary write serialization and activity
recording.

## Isolated terminal commands

The shared pending-input check recognizes complete, bounded `ESC [ row ; col R` cursor-position
replies, including replies split across write activity events. Such replies do not add pending
input or clear existing human input. Other escapes, malformed/incomplete replies, and overwritten
input history remain conservative until an explicit line reset. Recognition is syntactic, not
proof of who produced a reply; terminal bytes and stored activity are never filtered.

`ExecuteTerminalCommand` is the command-aware alternative to a raw Agent write. It accepts one
printable command line, acquires and renews a `terminal` lease, rejects a Session whose retained
write activity shows unsubmitted interactive input, and runs the command in an isolated
non-interactive child shell. The interactive parent must be Bash: it deletes only the current
bootstrap history entry, disables input echo, and emits cursor markers around the child. The child
therefore cannot change the human shell's directory or environment. Application publishes the
original command and bootstrap/output boundary as structured terminal-command events; it writes the
internal wrapper as `system`, not `agent`, activity.

Cancellation sends Ctrl+C through the still-owned lease and waits up to five seconds for the wrapper
to restore terminal echo and report its exit. If that recovery cannot be confirmed, Application
closes the Session rather than release a lease over an unknown terminal state. A completed command
returns its exit code plus raw-output start and end cursors. Interactive programs, multiline input,
background-job lifecycle, and arbitrary raw keys remain `WriteSession` concerns, not
terminal-command semantics.

## Writer leases and transfer cancellation

`ListSerialDirectory` reuses `WithFileTransferShell` and the independent tokenized output cursor
under a caller-held file-transfer lease. A `.` query inherits the interactive cwd; directory
changes affect only the child shell. The result is capped at 256 entries, with hex-encoded UTF-8
names, explicit entry kinds and truncation. It rejects malformed paths/records, does not parse
`ls`, and applies existing child-shell cleanup on errors. Adapters must bound the operation lifetime
and require a known idle POSIX prompt. This adds no Session, Transport, or filesystem-mount owner.

### U-Boot entry and diagnostic evidence

`EnterUBoot` captures the required permissions for the current credential issuance and serial registration in one snapshot. An Agent needs `uboot`, with `exec` for a caller-supplied reboot command and `read` for raw diagnostic capture. Each required grant can cancel the task. Write admission rechecks these lifetimes before submitting additional bytes. The operation uses the existing terminal lease. It validates
bounded literal patterns and interrupt bytes before acquiring ownership, arms a fresh raw-output
cursor, and publishes `OPERATION_STATE` readiness. Reboot mode requires a caller-verified idle Bash
prompt. Its separate history-cleaned bootstrap keeps echo unchanged and does not wait for a Bash
end marker that a reboot may prevent. It does not nest `ExecuteTerminalCommand` or its recovery.

The observer handles arbitrary bytes and cross-chunk markers, drains retained backlog before
acting, sends the interrupt once, and requires a fresh exact prompt line after the countdown.
Boot-start evidence takes precedence; overwritten output stops the operation. Cancellation and
timeout stop further writes and release only this operation's lease, without recovery keys or
closing a healthy shared Session. If a write fails after accepting bytes, the Host closes the original registration before releasing it. The operation preserves its byte count. When submitted input has no confirmed outcome, the Host keeps the interruption record. Already submitted device writes cannot be undone. These are
Host observations, not guarantees about hardware scheduling or remote execution.

`ExportDiagnostics` and `ReadDiagnostic` own immutable ZIP evidence in bounded Application memory.
Snapshots and U-Boot capture record the registered endpoint and initiating principal before sampling.
Each download returns bytes and metadata from one lookup scoped to that principal and the original
endpoint policy. A cancelled boot operation can finish publishing already captured evidence.
Application serializes construction and retains up to four archives of at most 16 MiB each for
15 minutes. A new archive evicts the oldest when full. Store access reclaims expired memory.
Host exit discards archives. Raw evidence
requires explicit opt-in; operation capture retains at most 2 MiB and 4096 observation segments.
Snapshot export reads at most 2 MiB of recent output. Each archive includes at most 256 recent
activity/events, with at most 256 KiB of write payload. Gaps, truncation, unavailable buffers and
independent sampling are explicit. Capture times are application observation times, not UART
arrival times. See the [MCP contracts](../reference/mcp-tools.md#terminal_export_diagnostics).

### Lease contract

Application owns one exclusive lease per managed Session. Supported lease types are
`terminal`, `file-transfer`, and `debug`. A normal write fails immediately with
`ErrSessionBusy` while a lease is active. `WriteSessionWithLease` requires a non-empty matching
opaque owner capability and rejects a missing, released, expired, or replacement lease with
`ErrLeaseNotOwned`.

The Host binds standalone Agent control and client lease acquisition to the current resource's
raw-write grant and credential issuance. Repeated publication of an unchanged grant preserves it.
Withdrawal cancels queued admissions and retires the original scope or lease. Regranting the same
issuance creates a new lifetime. Task-owned protocol traffic retains its operation-specific
authorization. Managed debugging returns its captured control proof with the start status.

Application records whether it issued the lease to a client or to a Host-managed task.
It checks that distinction together with the token under the lease lock. Client writes,
renewal, release, progress reports and checkpoints require a client-issued lease. Worker
cleanup stays bound to its task lease and original registration, including when a client
subsequently chooses the same token.

Acquire, renew and release require a declared writer. Credentialed requests present a live
instance and current control proof. Renewal and release also check the lease initiator or
its validated delegate under the write gate. Holders and waiters for one Session ID share the
same gate across registration replacement. The coordinator releases it after the final borrower
leaves, and Host shutdown waits for outstanding borrowers. A queued request that has been cancelled cannot
change the lease. An admitted worker can release its own captured registration during cleanup
after the initiating request ends.

File-transfer acquisition checks retained input activity after claiming writer ownership. An
unsubmitted command or recalled history line returns `ErrTerminalCommandInputPending` with recovery
guidance, releases the unpublished lease, and sends no shell bytes. A caller must clear that line
before retrying; Application never executes or discards the pending command automatically.

Normal acquisition and release capture the output cursor and publish the lease event while
holding that Session's write gate. A successor writer or lease cannot overtake the boundary.
Other Sessions can continue operating during publication. The expiry timer can still interrupt
a blocked device write independently.

Every lease has a 30-second Host-side TTL and an `expires_at` timestamp. `RenewLease` extends that
deadline only for the matching owner. Expiry wakes pending cancellation waits and rejects stale
leased writes. File-transfer expiry atomically marks the Session unavailable for writes and new
leases before asynchronously closing and removing its original registration. This applies even
while waiting for READY, ACK, or receive data with no write in flight. A release arriving after the
deadline enforces expiry. Lease expiry events, command recovery and debug cleanup use the
original Session ID and Manager registration reference. A replacement with the same opaque
ID keeps its own lease and receives no recovery bytes or expiry events from the previous task.
Debug expiry also closes the Session; terminal expiry retains its existing policy of closing only
when a leased write is still in flight. Channel has no generic write cancellation, so Close releases
blocked I/O. Already delivered bytes cannot be rolled back. Local closure does not prove that a
device-side program exited, its TTY recovered, or reconnecting is safe.

A lease issued directly to an HTTP Agent holds an independent credential use.
Single-operation and multi-call control scopes begun by an HTTP Agent also retain
the issuing generation across requests. Each scope belongs to an immutable registration
reference. Retirement releases an unused scope. If it attempted a raw write, the Host
removes the original registration from lookup and closes its stream outside admission
locks, including when the write is blocked. The Host counts outstanding credential uses
through cleanup. Managed workers and directly issued leases retain their own recovery obligations.
Retirement invalidates its matching control proof and immediately fences writes.
An untouched terminal lease leaves its Session open. A terminal lease that
attempted a write can have left partial input, so the Host quarantines its
original registration. File-transfer and debug leases also require quarantine.
The pending-use count includes physical closure and interruption-record cleanup.
If the Channel reader detects a disconnect, the original registration's close also
retires its lease and credential use. An outstanding client file transfer becomes
`interrupted` with device outcome `unknown`. A replacement registration can then
acquire its own lease, even when it reuses the opaque Session ID.
Subordinate task leases follow the recovery policy of their owning worker.

Acquiring a `file-transfer` lease allocates a fresh random `transfer_id` for Session event correlation.
A persistent Host records a client-executed lease before publishing it and rechecks the original
registration after storage returns. Its TTL starts at publication. A managed serial worker already owns
a task record for the transfer. Lease acquire/release and every transfer event carry the same transfer ID.
The owner capability remains private. An
expired file-transfer lease publishes `FILE_TRANSFER_FAILED` with `reason: lease_expired`, followed
by `LEASE_RELEASED` with `state: expired`. `ReportFileTransferEvent` accepts status only from that
lease owner with the matching transfer ID and rejects a completed event without the required source,
requested, resolved, and renamed fields.

Each `file-transfer` lease also owns cancellation state. Application checks the caller's
management authority and rechecks the control generation on the original registration while
holding the lease lock. An external transfer checkpoint rechecks its writer's instance and
lease after every wait. `BeginFileTransferCancel` changes `running`
to `confirming` only for that lease, with a fixed 30-second Host confirmation deadline. This allows
time for a human answer while bounding a pause if the initiating client disappears. Lease renewal
does not extend this deadline. An unanswered request returns to `running`, invalidates its request
ID, and wakes checkpoints; continuation still requires the original Transfer ID, an unexpired
lease, and the original open Session registration. Confirmation expiry neither cancels the transfer
nor releases its lease or closes its Session. It is separate from file-transfer lease expiry,
which still closes the original Session.

`ResolveFileTransferCancel(false)` withdraws a current request immediately. A timely `true` changes
it to `cancelled`, stops the confirmation timer, and waits for existing cleanup and lease release.
Late answers use the existing invalid-request error; an already accepted cancellation cannot be
withdrawn by a delayed timer. Decisions, timeout, release, and removal share the coordinator lock.
Callbacks match both the original control object and request ID; checkpoints cannot join a later
transfer even if its Session ID and owner token are reused. Begin, resolve, and checkpoint also
check deadlines directly, so a delayed timer cannot extend the answer window.

Normal release, lease expiry, and Application closure stop the confirmation timer and wake waiters.
If release wins before an answer, the existing `completed` result remains available to that prompt,
without a timer, until it is consumed, the Session closes, or a new transfer replaces it. A confirmed
cancellation normally returns after the owner releases its lease and publishes
`FILE_TRANSFER_CANCELLED`; an abandoned owner instead returns the expired resolution at the lease
TTL. Cancellation cleanup itself has no new timeout in this change.

File receive invokes its local progress callback with zero bytes after remote metadata is known and
before the first payload. This callback is presentation-facing and does not alter the file-transfer
protocol. A cancellation request is observed at chunk boundaries, whether supplied by the optional
Session capability or the explicit regular-file `WithCancellation` probe. An already-started raw
block can therefore complete, be acknowledged, and restore the remote TTY before the file-transfer
lease is released.

Directory transfer checks the same optional Session capability at setup and block boundaries;
adapters can also return cancellation from its progress callback. Directory tar data is staged in a
temporary target-side archive and uses the same bounded raw blocks. Cancellation removes the partial
archive after the active block instead of transmitting or draining the untransferred remainder. Both
endpoints compute SHA-256 over the exact tar byte stream; extraction or local installation is
reported successful only when byte count and digest match.

`AttachSession`, `DetachSession`, and authorized `ReportFileTransferEvent` calls publish the
corresponding state changes on the independent event stream. Readers, cursors, raw output, Channel,
and Session internals are unaffected. Attachment events require observer access to the same
registration as history reads. Application derives their actor from the admitted principal and
returns the ID and reference of the registration that received the event. Clients use this
reference to register their monitor and to address subsequent reads and detach.
At admission, a supplied instance proof must still match its credential issuance,
live instance and any selected operation use. This applies to output, activity,
events and both attachment actions, including direct Application calls.
Binding a saved Channel fences pending external history reads and starts with an
empty terminal read permission set. Application publishes terminal and file
rules against the same owner and registration. Withdrawing terminal read
interrupts affected waits, including delivery of buffered results after a later
regrant. Diagnostic snapshots and reads of archives from a bound registration
require its read permission. A file task uses its independent file grant.
For a saved Channel stream, Application resolves the visible nickname or saved
ID, verifies the target and observation authority, and captures the live
reference and generation. Raw input and public lease calls capture the current
write grant on the verified reference. Withdrawing and reissuing the same
permission cannot revive a call admitted under the earlier grant.
An explicit local operator is recorded as `user` and an unidentified stdio observer as `unknown`.
An unbound registration starts with no external readers. A management request
pins a credential issuance to its exact registration. Removing a reader cancels
only its pending observations. Binding or disconnecting invalidates the temporary
permission and fences buffered results before delivery. Diagnostic downloads
require the original owner's active terminal read permission.
See [Session](session.md).

Application checks an independent managed-command grant for the current credential issuance and registration. Withdrawal fences new submissions and cancels blocked command reads. Recovery uses the original task lease. If device I/O stalls beyond the recovery deadline, the Host closes the registration only while the original lease still owns it.

Terminal command execution publishes `TERMINAL_COMMAND_STARTED`, `TERMINAL_COMMAND_OUTPUT_STARTED`,
`TERMINAL_COMMAND_COMPLETED`, or `TERMINAL_COMMAND_FAILED`. Lease events still delimit exclusive
writer ownership. Start and completion report the initiating user or authenticated Agent as the
actor. Protocol writes, output markers and recovery report the system actor. The command event contains the display command and output cursor but never the
lease owner capability. On a command startup write error, Application retains the
confirmed byte count. After any confirmed input it closes the original registration
before releasing ownership and keeps the command record with an unknown outcome.
An unconfirmed cancellation recovery also preserves that record.

## Shared Session file transfer

Application owns storage preflight above the existing Session byte stream. Native local volume
queries are isolated in platform files; remote queries use bounded, tokenized shell responses.
Capacity estimates include simultaneously live archives, snapshots and staging trees, allocation
rounding, and a 5% reserve of at least 1 MiB. Known inode limits are checked as well. Missing or
invalid capacity information fails closed with `ErrTransferSpaceUnavailable`; insufficient capacity
returns `ErrTransferSpaceInsufficient`. Estimates are not reservations or durability guarantees.
The [file-transfer workflow](../getting-started/file-transfer.md) owns tool requirements and recovery.

File transfer uses the same Session write and output-cursor semantics. It obtains a `file-transfer`
lease before its first protocol command, renews it every 10 seconds, and releases it after confirmed
shell recovery on success, failure, or cancellation. Bundled clients continue renewing during
cancellation cleanup until the operation returns, then stop the heartbeat. Unconfirmed recovery or
renewal failure requests closure instead of releasing the lease for reuse; if that request fails,
Host-side expiry remains the fallback. A send creates a missing
remote destination hierarchy before payload transmission and reuses an existing hierarchy.
Destination collision selection remains the first
free `_N` sibling.

The interactive target shell receives one `CTERM_FT=<token> sh -c ...` bootstrap command. On Bash, the
bootstrap removes its own current in-memory history entry only when its fresh token matches that
entry. Ignored commands and disabled Bash history leave earlier user history unchanged.
Shells without Bash-compatible history deletion retain the bootstrap as one recognizable entry. The
bootstrap temporarily disables target-terminal input echo, and initialization clears the displayed
command after the child starts. The non-interactive child runs path probing, per-chunk commands,
verification, and cleanup without additional interactive history entries. The child is kept alive
every five seconds while no protocol command is active and has a 30-second remote idle watchdog. A
killed client therefore leaves no Bash entry, or at most the one fallback entry on another shell.
The watchdog operates only at idle shell boundaries; it is not evidence of recovery when the Host
lease expires. Normal completion and safe-boundary cancellation
explicitly stop the watchdog, restore terminal echo, and exit the child before the file-transfer
lease is released. The bootstrap emits its final confirmation from the interactive parent only after
the child exits; this keeps all earlier command echo inside the lease's suppressed presentation
cursor range.

Startup has a separate 15-second deadline for the echo-disabled and child-ready markers. Failure
uses the existing bounded recovery path. This deadline does not limit the later payload transfer.

The optional client `FileTransferWireEncoding` selector chooses Base64 or raw framing;
existing application callers without the selector retain raw compatibility. CLI/GUI explicitly
default to Base64. Base64 checks peer tools before destination creation, sends 2 KiB ASCII
sub-blocks inside the 8 KiB streaming loop, and preserves peer TTY flow settings. It rejects
oversized commands and malformed/incorrectly sized encoded records. Progress and SHA-256 always
refer to original bytes, including directory tar streams. Control records are bounded to 64 KiB.
No Session transformation, additional Transport, or MCP schema is introduced.

`SendDirectoryFiles` and `ReceiveDirectoryFiles` implement optional archive-free copies above the
same file protocol and caller-held lease. Application owns the sorted path/type/size/SHA-256 manifest,
per-file verification, capacity checks, final source/destination comparison and remote publication.
Empty directories are included. Relative names and metadata sizes are bounded before use; links,
special entries and unsafe paths are rejected. `TREE` responses keep the child shell busy until
their explicit end marker, preventing idle heartbeats from interrupting a multi-record scan.
The workflow owns the [limits and tool requirements](../getting-started/file-transfer.md#choose-how-to-transfer-a-directory).

Uploads copy into an exclusively created private directory and publish with probed `mv -nT` after
all checks succeed. Downloads copy into an empty caller-owned staging directory, sync and reread
each file, and return only after both manifests match. The CLI supplies that staging directory,
uses `PublishReceivedDirectory` for a same-volume exclusive rename, and owns local cleanup.
An existing or racing destination is never replaced or used as a parent. Interrupted ordinary
operations remove owned staging; unconfirmed upload publication reports
`ErrTransferPublicationUncertain` without replaying the rename. These are consistency checks,
not snapshots, filesystem locks, or per-file resume checkpoints. The result explicitly identifies
its checksum as a manifest digest and counts original regular-file bytes.

`CreateTransferCheckpoint`, `ListTransferCheckpoints`, and `RunResumableTransfer` provide opt-in
client-side persistence above the same transfer protocol. The CLI supplies the private store path,
filters by Host URL and serial endpoint, and acquires a fresh Host lease. The client checks the
registration receipt before reporting file activity. Application repeats the target check under the
job lock before device I/O. Registrations have a random generation across Host restarts. A human
manager can carry forward an explicitly verified saved Channel binding. Delegated clients receive
only the registration. Application owns snapshot creation, prefix/source SHA-256 validation, per-job OS locks,
synced offset records, streaming and final publication. It stores no credential or live Session
capability. Uploads snapshot files/tar locally; directory downloads snapshot tar on the board;
file downloads validate the original source before and after streaming. Cancelled resumable jobs
keep these snapshots, unlike ordinary directory-transfer cleanup.

Checkpoint progress advances only after remote ACK or local file Sync and successful checkpoint
replacement. Resume verifies the source and confirmed prefix before trimming any unconfirmed tail.
It never changes Host protocol, opens a Transport, or schedules retries. The `publishing` phase is
saved before final filesystem publication; a later invocation returns
`ErrTransferPublicationUncertain` without touching a Session. Desktop publication uses exclusive
same-filesystem OS rename; unsupported filesystems fail closed. Remote file publication uses
`ln -T`, directories use `mv -nT`; the board filesystem is not globally locked against other processes.
Completed records remain as small receipts; only app-owned payload staging is cleaned. See the
[resume workflow](../getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)
and [storage contract](../reference/configuration.md#paths) for limits and recovery.

The raw protocol reads or writes at most 8 KiB of payload per chunk, saves and restores the remote TTY
mode around each raw `dd` operation, and performs end-to-end SHA-256 verification for regular files
and directory tar streams. A target-side send block uses a 10-second serial-input idle timeout and
verifies the exact file-size increase after restoring the saved TTY. This bounds the intended
raw-input wait and prevents acknowledging a short block; Host closure does not verify its outcome.
Send initialization probes `dd iflag=fullblock`; a minimal `dd` instead reads one-byte blocks with
`count` equal to the announced chunk size. The timeout, size check, and final hash apply to both paths.

A cancelled or failed operation uses independent recovery contexts to pad or drain its active raw
block and consume the post-restoration acknowledgement before sending further shell commands.
Recovery also removes directory-transfer staging data. Each recovery
I/O operation has a 15-second deadline and does not inherit the cancelled operation context.
Unconfirmed recovery, including overwritten output, invalid recovery acknowledgements, or an
unconfirmed child-shell exit, invokes `terminal_close` with a separate five-second-bounded request.
`ErrFileTransferRecoveryUnconfirmed` preserves the underlying error and prevents deferred release
even if closure fails. Further shell cleanup writes stop after this failure. A peer read/write
failure marker emitted after the raw block can still proceed to outer shell-exit confirmation;
ordinary transfer errors with confirmed recovery retain the connection. Independent readers see
raw output while the Session remains open, including received file bytes. Closing discards retained
buffers, so delivery of final events to every observer is not guaranteed.

The CLI transfer adapter lets an in-flight write return its acknowledged byte count after cancellation,
with a 15-second response grace. Abandoning an MCP response immediately could mistake delivered bytes
for an unwritten block and duplicate them during padding. If the grace expires, the adapter closes
the Session before attempting further recovery because the remote byte count is unknown.

## Session close

`CloseSession` first resolves and snapshots Session metadata, removes the Session directly from
Manager ownership, closes it, and returns the pre-close information for adapter results. This
lifecycle path is independent of the Transport service that originally opened the Session.

## Boundary rules

Application owns orchestration and managed debug subprocesses, not Host process lifetime, host stdin/stdout, flags, ANSI, MCP schemas, or
concrete UI behavior. New CLI or protocol adapters should call this layer instead of looking up
Session or Serial Transport objects directly.

## User-space debug operations

`StartDebug`, `DebugCommand`, `ReadDebugEvents`, and `StopDebug` coordinate one native Linux inferior
through `internal/core/debugger`. The backend checks ELF architecture and existing-process I/O
isolation before acquiring the terminal. A persistent optional Session input summary rejects
unsubmitted human/agent input even after activity-history overwrite. Alternate Session
implementations without that summary must have complete retained activity. This summary is not a
terminal emulator: the caller must supply a known idle Bash prompt.

Local managed startup accepts the trusted local operator or a nonscoped human manager.
The backend takes an ELF, arguments or PID from its caller. It has no administrator-pinned
program or process-instance grant, and MI expressions can modify target state. Agent startup is
therefore closed before target lookup or task reservation. Existing Session and RSP grants carry
no local process authority. Application binds each run to its originating principal and instance.
A delegated or operation-scoped credential cannot control a run or read its retained events.
Commands, live event reads and stop check the writer and the original registration's debug lease.
Event reads repeat admission after waking. Once cleanup has finished, the original authorized
instance can inspect retained events and the stop outcome without touching a successor Session.

Start claims a fresh internal debug lease capability, separate from the client owner. It saves
`stty -g`, verifies the same local filesystem, and switches the PTY to raw/no-echo mode. A private
wrapper launches gdbserver without a controlling terminal; a second wrapper redirects new-inferior
I/O to `/dev/null`. A non-root Host launches GDB through `/usr/bin/setpriv --no-new-privs`. The non-root Bash
wrapper applies the same flag before launching gdbserver and any inferior. GDB runs with init
files, auto-loading, debuginfod, and expression function calls
disabled. Non-stop mode is off and fork-following stays on the parent with detach-on-fork enabled.
There is no raw MI or console passthrough. The relay uses the existing Session reader's independent
cursor and the Application leased-write gate. It fails on dropped bytes instead of resynchronizing.

An internal 30-second lease is renewed every 10 seconds. Debug lease expiry always closes/removes
the Session, even without an active write. Public lease release cannot release a managed operation.
Client events/commands maintain a separate 60-second heartbeat; expiry attempts detach rather than
killing an attached process. Setup and MI commands are capped at 30 seconds; recovery has an
independent 10-second context. An uncertain command timeout kills GDB and fails the operation closed.
An authoritative MI error preserves the operation for another command. A shell watchdog checks Host
process identity and an atomically replaced heartbeat file, ending only its original server after
Host death or 45 seconds without renewal. PID/start-time checks and pidfds prevent cleanup from
signalling a reused server PID.

GDB closes RSP before its MI exit record can arrive; the coordinator allows up to two seconds for
that record, without inferring success from EOF. In ACK mode, the relay observes checksum-valid
packet framing without rewriting bytes. For normal exit it confirms the final W/X acknowledgement;
for explicit termination it confirms the last reply acknowledgement. Only then may Application end
a gdbserver waiting for stdio EOF, which PTYs cannot transmit. Detach uses GDB's target-detach
handshake. After interrupting a running inferior, Application rechecks the termination request's
identity, endpoint policy, control and lease before sending the kill command. If that check fails,
it detaches under the original run's bounded cleanup authority. All paths still require the shell
footer, restoration of the exact saved TTY settings, and a fresh split-token `printf` probe before
releasing the lease. If recovery is unconfirmed after shell input, Application fences the captured
registration before publishing `failed`. Stop returns a `DebugRecoveryError` with the failing
stage and the underlying cause, including any error reported while closing that registration.
An authorized repeat Stop returns the retained failure. A later registration of the same Session
ID remains independent. A timeout, silent period, or socket closure cannot prove restoration.

Operation IDs and exact start requests remain retained for Host-lifetime retry deduplication, with
at most 128 operations. Commands retain at most 4096 requests / approximately 16 MiB per operation;
reaching the limit rejects new commands but still permits stop. MI lines are capped at 1 MiB and
nesting at 64 levels. Events retain at most 512 records / 4 MiB and return at most 128 per read;
a stale cursor is an error. These debug cursors are distinct from Session output/activity/events.
Lifecycle state is `starting`, `stopped`, `running`, `exited`, `recovering`, `closed`, or `failed`.
Closed/failed states cannot be overwritten by delayed MI notifications.

The private runtime directory is mode 0700 and the socket mode 0600; `SO_PEERCRED` checks the exact
GDB PID and Host user. Neither debug events nor Session events contain the client owner or internal
lease capability. The ordinary MCP Host authentication remains in force. The operation is not a
sandbox for malicious programs, debugger executables, or same-user processes. See the
[workflow](../getting-started/gdb-debugging.md) for prerequisites, safe attach, and validation limits.


## External serial RSP bridge

`StartRSPBridge`, `RSPBridgeStatus`, `RenewRSPBridge`, `CloseRSPBridge`, and `RestoreRSPBridge`
coordinate a separate bridge over an already prepared serial Session. The Application never launches
or controls GDB, gdbserver, or a target supervisor in this mode. Its coordinator is independent of the
managed MI operation. Input-pending checks are shared; both use the existing debug lease gate.
The Session keeps its sole Channel reader, raw history, cursors, and write serialization.

Detailed bridge status retains the starting credential and original endpoint. Each read checks
the bridge management capability, credential issuance, any scoped instance, and endpoint policy.
The original owner can inspect the final state after disconnection. A policy revocation during
a read discards the result even if access is subsequently restored.

`ListRSPBridges(ctx)` provides a separate non-secret inventory for Host observers. It copies run
references under the coordinator mutex, reads each status under its status mutex, and joins
Manager metadata without holding the coordinator lock. It includes unfinished runs, including
disconnected/recovering bridges, until their terminal state is published. Results are sorted by
actual port, address, and bridge ID. Concurrent finalization can remove Session metadata or
supersede a returned snapshot. No lease, target I/O, or managed GDB operation is touched;
cancellation ends collection only. Adapters enforce Host access policy without requiring a
per-bridge owner for this restricted summary. The public fields and authorization boundary are
owned by the [MCP reference](../reference/mcp-tools.md#external-rsp-bridge-tools).

The bridge coordinator owns a `debugger.EndpointAllocator`. One mutex protects its rotating cursor,
real TCP binds, and logical address reservations. Allocation continues through 37100..37999 across
requests, skipping active addresses; an active-pool count avoids scanning a fully reserved pool.
This avoids repeatedly traversing the same occupied prefix during concurrent creation. Releases
remove reservations without rewinding the cursor. Explicit and OS-selected binds within the pool
also count as active pool addresses. The allocator closes the listener and removes its reservation
under the same mutex, preventing dynamic allocation from selecting an address still reserved during
finalization. See the [port policy](../reference/mcp-tools.md#external-rsp-bridge-tools)
for strict exhaustion, dynamic fallback, and explicit addresses. `debugger.Endpoint` owns bounded TLS
authentication and transfers one accepted socket to the relay. Its listener remains bound, rejecting
later data clients until finalization; current helpers may authenticate one control socket. Logical
reservations and OS binds are distinct; neither client authentication nor disconnect releases either.
Final close/failure or verified restoration does. Application
adapts the Session cursor/leased write to the existing `debugger.Relay`; authentication bytes never
reach the Session. Creation does not send target bytes. Pending input, incomplete input history,
non-serial Sessions, and conflicting leases are rejected. Silent-target readiness remains explicitly
unverified and requires an operator acknowledgement; no RSP probe/parser is added to Session.

The operation retains a secret management capability separately from its internal lease owner and
TCP token. Status/events omit all three. Start retries are scoped to owner/request ID and fingerprint
all arguments; retention is bounded to 128 operations. The management TTL is 60 seconds; status reads
do not extend it. Each one-second monitor pass checks the existing 30-second debug lease and renews
with at most twenty seconds remaining, including during the post-disconnect management grace.
Automatic management renewal requires both a valid internal lease and recent authenticated control
challenge/response evidence. Explicit renewal also renews the internal lease first; a stale lease
fails closed instead of leaving the management layer apparently healthy. All renewal is capped at
24 hours from start; closed/expired operations cannot be resurrected.

A current helper authenticates data using `ChannelTerm-RSP/2`, then one separate control TLS socket
using `ChannelTerm-HBT/1` on the same listener, with the existing token, pin, and peer checks. The
control loop uses random 16-byte challenges, a ten-second interval and a thirty-second response
bound, independent of RSP traffic. It closes both sockets on control failure and stops on data EOF.
The helper bounds data reads after control EOF while allowing final RSP bytes to drain, because
independent TCP streams can deliver EOF in either order. Legacy `ChannelTerm-RSP/1` data connections
retain manual management renewal. Session and the managed MI relay never see this control protocol.
The exact public lifetime rules are owned by the [MCP reference](../reference/mcp-tools.md#external-rsp-bridge-tools).

The worker alone transitions listening -> connected -> disconnected. Management mutations serialize
on an operation mutex; state reads use a separate short-held mutex. Finalization cancels the
relay, closes the Session to interrupt an unbounded Channel write, then joins the relay and closes
the endpoint/reservation before publishing its final state. No worker publishes a state after that join. Concurrent relay EOF must
not hide a lost-buffer error from the other direction.

Disconnected is not restored: ordinary writers remain excluded. Explicit restoration requires an
externally returned shell and its pre-debug TTY snapshot. It joins the disconnected worker, applies
and reads back the caller's exact `stty -g` value, and uses the existing split-token command-marker
reader for a fresh proof. The independent ten-second timeout closes the Session even if a probe write
blocks. In Bash, the probe deletes its own history entry only after matching its fresh split token
in the last entry; ignored probes or disabled history must not delete a prior user command. Other
shells keep their normal history behavior. Only successful verification releases the lease while preserving the Session. Unknown target
state, lost serial bytes, expiry, explicit close, or failed recovery closes the Session without
claiming target cleanup. There are no ACK-mode assumptions, injected detach commands, or remote PID
signals in this lifecycle. See the [MCP contracts](../reference/mcp-tools.md#external-rsp-bridge-tools)
and [external workflow](../getting-started/gdb-debugging.md#external-gdb-over-a-prepared-serial-session).

Close and verified restoration accept an authenticated caller at the Application boundary.
After waiting for other bridge management, both check the original credential, delegation,
registration, endpoint policy and writer lease before acting. A repeated close or restoration
can return a retained outcome to its owner. If the original terminal has already disconnected,
close can finish its cleanup. An admitted restoration keeps its bounded cleanup deadline.

Manual bridge renewal authenticates the original caller and rechecks current writer control
under the lease lock. A rejected caller cannot change either deadline or close the bridge. An
admitted renewal that encounters an expired lease follows the original Session's cleanup path.

`ReportRSPBridge` is an independent observation path. Publication and identical retries require the initiating
credential and delegation, the management capability, and current write control on the original
registration and lease. After waiting for a concurrent report or shutdown, Application checks
the writer and lease again. It validates kind/UTF-8/size and rejects known bridge capabilities in the text, then publishes
`DEBUG_CLIENT_REPORT` through Session. The operation mutex serializes publication and the latest
sequence/digest retry cache with shutdown. Increasing sequences may skip values; exact latest
retries are deduplicated, older/conflicting reports fail. Only a live, nonexpired bridge accepts
new reports. Context cancellation and all report errors affect reporting only. No bytes, GDB
commands, target-state assertions, heartbeat renewal, or cleanup are generated by reporting.
The existing bounded event buffer owns history; observers cannot backpressure the relay. Caller
selection/redaction and incomplete-audit labelling are part of the public reporting contract.

## Authenticated operation provenance

Trusted adapters bind a public client identity to the request context after
credential verification. Application forwards it separately from actor labels
into write activity, attachment/transfer events and lease ownership metadata.
A lease retains its initiator for internal system writes during asynchronous
execution and recovery. Managed command, U-Boot and debug operation references
retain provenance when publishing events after the initiating request returns.
These references delegate to the existing Session and own no resources or locks.
Client identity does not grant a lease or override existing operation controls.
Unregistered callers without instance metadata retain empty identity. See the
[identifier contract](../reference/identifiers.md#registered-client-ids).

### Agent Activity Monitor

The HTTP Host composes one volatile tracker for authenticated Agent MCP invocations. Dispatch
assigns a call ID and retains the original public tool name. Application use cases supply the
actual resolved target, including short references and authorized operation records. Pure inventory
calls can omit a target. A managed file task can report the Session and saved Channel captured at admission even when its data uses an independent SSH channel. The tracker keeps the latest observed use and preserves the original binding through completion and paging.

Running records are retained until dispatch returns and have bounded fields. Ended records are
kept in a 512-entry ring. The 2,048-entry relationship cache expires after 24 hours and evicts
oldest entries under capacity pressure. Snapshots are read-only. Restart clears this memory.
Tracked contexts carry observation only. Existing authorization, cancellation, presence,
transport and Session lifecycles remain authoritative.

Summaries are selected from operation-specific fields, omitting raw command/output, paths,
credentials, capabilities and error messages. Matched Session transfer events and the existing
managed transfer summaries supply progress. The tool's call ends on return, even if an accepted
transfer continues. A caller disconnect is reflected as cancellation when existing MCP execution
cancels that call. Management access is defined by the
[Host API](../reference/gui-host-api.md#agent-activity).

### Volatile client instances

Transfer reports check the current writer, registration, lease expiry, owner capability and
transfer ID while updating progress under the lease lock. They retain the initiating operation's
identity across reporting requests. After cancellation a managed worker can still report its
cleanup result on its captured stream while its original lease is valid. `ListFileTransfers`
limits ordinary readers to their own credential generation and delegation. Only human management
or the local operator can list summaries across clients. Local tasks have an explicit owner that
stdio cannot assume. Retry keys and private status use the same owner. Summaries omit paths,
profiles and errors. Listing operates independently of Session event cursors.
Resumable checkpoints retain an optional initial public identity; reports normalize that local claim
separately from authenticated current provenance. Neither observation path changes lease lifetime.

Application owns bounded instance registration, renewal, end, public snapshots and explicit
Session uses. Registration binds the authenticated client and its credential issuance. Rotation
requires fresh registration before a new call can use instance control or delegation. Names and declared executable
labels remain unverified claims. Private capability digests stay in Application memory; public
instance/use IDs are not authorization. Local/stdio registration has unknown identity rather than
an invented human identity. The [MCP instance contract](../reference/mcp-tools.md#client-instance-presence)
defines limits and protocol fields.

Adapters validate an optional proof before accepting an operation and capture immutable provenance
in the request context. Active calls and Host-managed transfer workers retain their use until
completion. Existing leases also contribute public active-use snapshots; lease state is copied
before taking the instance lock, with no renewal, cancellation or new lease authority. Explicit
client uses describe intent; they cannot prove resource idleness. Lists never implicitly associate
every Session with the observer.

Ending or expiring an instance releases its guarded observations and hides its inactive uses.
Accepted work keeps its captured source. Credentials and leases have independent lifetimes.
Ending a human monitor can trigger the [Host idle policy](#host-idle-reclamation).
Existing lease expiry/recovery rules still apply. Host restart loses all instance proofs; callers must
register explicitly and must not replay writes. One-use child delegation binds the same credential,
parent operation and its never-reused registration reference. A child can finish reading its
own retained evidence after disconnection. New device operations require a live matching
registration, including when the caller presents the parent's explicit operation-use proof.


Trusted HTTP adapters bind both an authenticated identity and request grants.
The shared access check rejects an empty context, a grant without an identity, or an identity
without grants. Direct local composition explicitly declares the operator. The stdio server
declares its read-only observer role so existing unregistered monitoring remains available.
Public Session writes, including leased writes, require a write grant or a declared local
operator. Credentialed writes also check the live instance and control generation at the
write gate. File-transfer heartbeats inherit the admitted operation's cancellation.
Nested targeted dispatch, reads, writes and managed-worker stream lookups check the
Manager and registration reference captured by the request. Reconnecting with the
same opaque ID requires a fresh request for the new stream.
Application defines read/write/management checks; terminal tool adapters classify the actual use
case before invocation. Unclassified tools are denied for every caller. Desktop routes apply the
same checks before mutation. A request grant snapshot supplies admission evidence. Revoking a business grant fences new effects and requests cancellation from affected workers; their own terminal states report cleanup or partial effects.

## Unified debug observations

`DebugOverview` copies bounded bridge/managed/explicit external operation state without taking
I/O locks or renewing leases/heartbeats. Both public debugger inventories require Host-wide read
access and share the bridge snapshot. Only the original Session registration supplies bridge
metadata. Bridge and managed coordinators retain public creator
identity and last state-update time. Existing bridge/managed public response contracts remain
unchanged. Managed execution remains subject to its existing environment and recovery rules.

`RegisterDebugObservation` and `ReportDebugObservation` own in-memory external observation
records (128 per Host lifetime). Registration is idempotent within the same credential issuance
and delegation for a given request ID. Reports require the original reporter and private owner
capability, with monotonically increasing sequence
and exact latest-retry deduplication. A full optional Session ID associates context without
acquiring that terminal's lease. Manual registrations stay unknown; structured MI reports are
labelled client assertions, never promoted to Host verification. Thirty-second report expiry
invalidates current states without deleting last evidence or controlling the debugger. There is
no background registry worker, socket probing, automatic launch or persistent observation store.

The [MCP contract](../reference/mcp-tools.md#unified-debug-observation) owns fields and limits;
CLI and Electron are narrow consumers of this same application snapshot.

## Default Session control and recovery

The executing Application owns a volatile Master Valve for automated device
access. Its closed state is the startup default. A newly opened window is
distinct from every previous one. Admission captures that window before
dispatch, and retained credential uses inherit its cancellation through the
existing worker, control and lease lifetimes. A closed window fences result
delivery as well as new admissions. A confirmed raw-write count can be
reported independently of terminal output. The management receipt reports
admission state; the original operation owns recovery and its evidence.

Application owns control alongside its existing lease coordinator. Every client writing the shared terminal stream needs an
authenticated user/agent, a registered instance and a captured control generation. Agent raw writes
also need an explicit operation scope. Scope/lease admission shares the write gate; each payload
and each short-write continuation rechecks control. Reader cursors remain independent. Ordinary
human input is permitted while idle; active scopes exclude other instances. Human takeover requires
user identity and management permission, fences the generation first, and cancels the captured
worker outside the coordinator mutex. Duplicate/late requests cannot interrupt a successor.

Full control snapshots use the same observation policy as Session inventory on the exact
registration. A separately authorized device operation can obtain its version and active
operation ID without permission to inspect terminal history or controller identity. Application
retains the registration reference, endpoint policy key and initiating credential ownership with
each recovery result, so reusing a Session ID cannot transfer access to an earlier result.

For an authenticated HTTP Agent with a serial file direction grant, Application can capture an idle control generation on the original registration and assign it to the file worker. The worker checks that generation after admission and claims a private file lease. This path grants no raw input or terminal observation. If the caller supplies an instance or control proof, Application enforces the original constraints.

Host-managed commands and serial transfers use their existing bounded shell recovery. Managed debug
matches the captured registration and private lease owner to its GDB run, then detaches under
that run's operation lock. Only verified shell restoration permits handoff to the human instance.
Unknown raw work, external executors, failed recovery and abandoned
scopes isolate the captured registration. The retained result follows its Manager close completion
through stream close, resource release and finalization, including release deferred by independent
file workers. A reused Session ID cannot supply that evidence. See the [receipt states](../reference/mcp-tools.md#session-control). An already admitted
transport call cannot be recalled. Recovery cannot prove that a reboot or background remote job
stopped. A verified end marker accounts for the writes of a completed, automatically scoped terminal command, so a later idle takeover keeps the Session open. Known command/transfer recovery waits at most ten seconds before closing. A successful
human takeover pins control to that instance. Releasing the pause requires the controller or its valid target-bound delegate and advances the generation. No operation or input is automatically replayed.

A terminal takeover fences the captured stream registration. A serial file worker uses that
stream and participates in recovery. SFTP/SCP workers use independent SSH channels. Tasks in
flight and new transfers on a verified login remain subject to their own file grants. Revoking
a file permission stops its matching workers. Endpoint-wide manual protection also fences file
admission. An explicit connection release affects dependent workers on that registration.

Control records are volatile and limited to 256 live Session registrations. Dead registrations are
pruned; live human pauses are never evicted. Scopes have a 30-second TTL. Accepted Host-managed
serial preparation owns and renews its captured scope, survives request/presence loss, and must pass
lease admission before any device bytes. Lease release and automatic scope completion are atomic;
single-operation agent scopes finish under the write gate after a successful raw payload or
with their lease release. Explicit multi-call scopes end by owner request or expiry. Scope expiry closes the original
Session, including an untouched scope. Trusted in-process composition and private, captured recovery
contexts are not protocol escape hatches; every MCP call is marked external even without identity.

Exact fields, metadata, retained outcomes and migration are owned by
[the control protocol](../reference/mcp-tools.md#session-control). Initial Transport setup (including
an explicitly configured serial wake before registration) precedes shared Session control. Dedicated
SFTP/SCP does not acquire a PTY scope. Session/Channel/Transport own no control arbitration state.

A validated, single-use, target-bound child delegation may execute its parent instance's control
scope under the same credential. Automatic child leases return paused human ownership to the
original parent; unrelated instances cannot inherit it.

`InterruptSSHFileTransfer` is the separate human-management use case for independent Host-managed
SFTP/SCP tasks. It revalidates the live user instance and management grant, captures the immutable
worker by task ID, and invokes only that worker's idempotent cancellation. It refuses serial tasks,
which require Session recovery. It returns the same bounded public summary as the inventory, never
another client's private status/paths. Running tasks retain `stop_reason=user_interrupted`; the
existing worker publishes the final state only after cleanup. Completion can win the race. This
operation does not write to a terminal, close its Session, pause unrelated tasks or promise remote
process termination. Existing owner-only status/cancel grants remain unchanged.

## Explicit connection release

Human management can confirm an open registration independently of attachment ownership or current leases. Application matches the opaque ID and non-reused Manager reference under admission locking. It removes the registration, cancels its bound control worker, closes the stream to wake blocked I/O, and clears lease state. A pending cleanup holds the Host alive. A concurrent removal can report that the original registration ended; only successful physical close confirms release. Batch membership is fixed by the caller's preview. See the [release contract](../reference/gui-host-api.md#connection-release).

An SSH login retained by an authorized file task remains visible in the release preview after
PTY exit. Explicit release disconnects that exact login and joins its file tasks. A later login
at the same address has a separate registration.

## Host idle reclamation

Explicit Host shutdown seals the same admission gate used for idle exit. It cancels command,
U-Boot, connection setup and transfer work. Each managed debugger gets a detach attempt on its
original registration while external RSP bridges close their raw Sessions. The grace deadline
allows the Manager to close remaining streams and unblock I/O. Concurrent callers wait until
workers release their resources and interruption records, including after the deadline.

Application reports explicit user departure, observed presence expiry, reclamation and draining after releasing admission locks. The CLI owns [persistent lifecycle diagnostics](../reference/configuration.md#host-lifecycle-diagnostics) and writes the final exit outcome after shutdown.

`IdlePolicy` supplies launch defaults. The authenticated human desktop management route can
override idle exit for the current companion under the instance lock. A zero timeout preserves existing ownership. The
composition root selects configured defaults and calls `SweepIdle`; Core never exits a process.
`HostIdlePolicy` returns effective policy and at most 256 public retention decisions, with an
explicit truncation flag. The caller needs Host-wide read access. The internal idle sweep reads
the same debug state directly. A fresh observation retains only its original Session registration,
even when a successor uses the same ID. Reading the policy neither renews usage nor starts a countdown.

The default persistent HTTP policy checks the original registration immediately when a live human
management client's monitor ends, including normal instance shutdown. Other uses and protected
work still retain it. If a call is draining, its completion rechecks the pending departure. A
fresh monitor cancels the pending departure for that registration. Explicit Session timeout
settings keep their configured grace or retention. Expiry alone uses the regular idle sweep.

The decision uses complete private presence records, not their truncated display projection.
Live observe and monitor uses retain their original registration while the client has terminal
read access. Withdrawing access ends the use. A later grant requires a new registration of
the use. An explicit operation scope allows delegation and leaves the idle countdown running
until work is admitted. Accepted calls even after instance expiry, active
writes, leases, recovery and active control scopes retain their Session. A completed takeover
keeps AI paused while the Session exists. After its last use, reclamation closes that Session. Connection setup
retains resources while setup is unresolved. External debugger registrations and reports retain
resources for their 30-second freshness window unless explicitly disconnected. Longer monitoring
requires a live Session use or fresh reports. Managed debugger leases retain their own recovery
rules. Independent work without a Session retains
Host lifetime, not unrelated terminal Sessions. Byte output, keepalives and list polling are not use.

Lock order is lease coordinator, then instance registry, then Manager. Use registration resolves
its target under the presence lock. New work and completion advance an admission epoch, invalidating
debug snapshots taken before owner locks; sweeps never acquire debug/transfer owner locks while
holding lease/presence locks. Countdown keys are never-reused Manager references. The final idle
check and registration removal occur under admission locks; blocking Close and event publication
run afterward. Pending closes, including a Channel read failure or explicit disconnect, keep the
Host busy until the closer has reported its outcome. The next fully idle sweep starts the exit
grace. Write/lease control admission also rechecks
exact registration identity, rejecting a caller that resolved a target before its removal.

An `OPERATION_STATE` event records `operation=idle_release`, `state=closing`, and
`reason=no_registered_use` before Close, using existing bounded retention. Removed IDs become
unavailable; explicit reopen creates a new Session. No input, operation, full screen or closed
Session is restored. Transport Close can affect a serial control line or an SSH shell; physical
acceptance is separate from fake-I/O concurrency coverage.

A fully idle exit additionally requires no Sessions, live non-agent instances, accepted independent
work, debug operations, leases, active writes, recovery or pending closes. After its separate grace,
Application irreversibly fences new registration/setup/call admission and asks the composition root
to cancel its server context. HTTP performs its existing bounded graceful shutdown. A new operation
that wins admission prevents exit; a late one receives `host_draining`. A bounded terminal read holds its captured registration until the request ends. Retained monitoring
uses a registered instance and explicit Session use across polling gaps. Existing write authorization is unchanged.

Raw output, activity and structured event reads require a declared reader at the Application
boundary. Application captures the stream and policy endpoint together. A compound request
cannot continue reading a successor registration using the old Session ID. Enabling manual-only
protection discards pending automation results even if the policy is subsequently lifted.
A local operator who cancels a read can still receive bytes already returned by the stream.
A worker that outlives its initiating request retains a separate cancellation registration.
Later endpoint protection still interrupts that worker after the request has exited.

An authenticated human manager can apply a manual-only policy to a transport and actual endpoint.
This requires its own instance because the policy also affects sibling Sessions on that endpoint.
Application confines each sibling's cleanup to its captured registration. Application
loads persisted rules before serving clients. It binds pending automation requests to the
connection and discards their results upon revocation. Session aliases and view IDs have no
authority. An interrupted operation retains its original authenticated instance, generation and
deadline. One live request may wait for explicit release. Timeout never grants writes.
See [the protocol](../reference/mcp-tools.md#session-control).

An instance can select a persistent operation use in its instance proof. A control scope or
client lease acquired under that use stays bound to it. Another use on the same instance cannot
renew the scope, release the lease or receive the interrupted operation's wait. A child delegated
by the owning use can act within its original target. Per-request IDs remain provenance. Retained
file-task results continue to use their credential and delegation ownership rules.

### First trusted submission

A client that can bind an intent to its target and control generation before queuing it must
preserve that earlier binding. A third-party HTTP client can hold a private draft beyond a
takeover and subsequent release. The Host cannot determine when an intent first submitted
after release was composed. It can check the presenting credential, original registration,
operation grant and applicable control at submission. Known stale proofs, interrupted workers
and uncertain results must never be renewed or replayed. Generic managed terminal commands
still require a participating client to present the current instance and captured control.

## Agent administration

The local CLI declares the operating account as the operator. The HTTP adapter binds a verified human identity and management grant. `ManageAgent` checks that authority before reading or changing the registration store. The same account-level check protects the Agent activity snapshot and file-grant reload. Reload requires an authenticated human even for a local invocation. Terminal instances, delegates, and operation proofs have no account-management authority.

The use case manages public identity metadata, each credential's write admission setting and one-time credential issuance. CLI and GUI management lists read one snapshot of identities and write settings. Activity views use its public identity fields. Both management clients update the same registration store. The executing Host publishes resource permissions separately. Local product discovery and client configuration belong to the initialization adapter. See [Agent identities](../reference/gui-host-api.md#agent-identities).

Credential rotation, revocation and removal capture the old grant reference inside
the locked store transaction. Two Hosts racing to rotate an identity each report
the generation they actually retired. Publication failure produces no retirement
confirmation. Resource cancellation and cleanup are tracked by their executing Host.

Each HTTP runtime shares one `HostCredentials` across authentication and Agent
management. A candidate use enters its registry before authentication reads the store.
Retirement fences matching uses under one lock, then signals cancellation outside
the lock. A guarded worker acquires its own use before its originating call ends.
This lets an accepted file transfer survive an ordinary client departure and still
respond to later credential retirement. Completion rechecks the fence before
returning copied terminal data. Managed file workers release their use after resource
cleanup and final status publication. The runtime count has narrower scope than a
device-task inventory. [Management response](../reference/gui-host-api.md#agent-identities).

An external RSP bridge captures the registration's `rsp` grant at admission. The starting request and the detached worker both observe withdrawal. Reads check the grant before returning bytes. Leased writes check it after acquiring the gate. Restoration uses the worker lifetime. Withdrawal closes the original stream and joins relay cleanup. The retained status contains no connection credentials.

An external RSP bridge opened by an HTTP Agent retains an independent use through
relay shutdown. Retirement cancels the listener and relay, closes the original
serial registration and records the final bridge state. A queued leased write
rechecks the credential after taking the write gate. A read rechecks before
returning copied bytes to the relay.

When a managed worker carries a tracked issuing credential, retirement
wakes its monitor to request a bounded detach. Only the operation holding the
recovery lock may use its private relay to complete that exchange. Uncertain
recovery closes the original registration. A blocked bootstrap or shell-probe
write is interrupted by closing its captured stream. The managed operation
releases its credential use after process and interruption-record cleanup. If a shell write
submitted bytes and recovery was unconfirmed, cleanup unlocks the `DBG-` record for review. A
verified shell probe or a startup failure before any submitted input allows the Host to retire the
record.

## Delegated saved SSH login

`SSHReadRequest` accepts creation, status and cancellation from a registered Agent issuance after
checking the same live read admission as a terminal operation. `ManageSSHReadRequest` checks the
Host management identity, exact request version and original scope. The receipt and the existing
SSH business read grant share one issuance-store transaction. Activation requires a fresh verified
Agent connect. Revocation narrows the saved and live grant while independent temporary rights keep
their own lifetime. Neither use case dispatches terminal work. The Linux operator CLI invokes
the management use case through a private listener with independent operator authentication.
Other adapters can reuse the same use case after establishing an independent operator identity.

`SetChannelLoginPolicy` authorizes one credential issuance to establish a pinned SSH connection. `ConnectSavedSSH` coordinates competing requests through Manager's endpoint opening. Only the creating request claims the saved resource. The SSH transport checks the server key and obtains the physical claim before authenticating. Manager checks the live admission fence and publishes the persistent binding, exact registration, cleanup and authenticated socket together. Another registration cannot be silently adopted. The designated executor serializes business policy replacement with activation after peer verification. It compares the captured registration under the file and terminal admission locks. ManageBusinessGrants inspects the active issuance and combines the temporary record with the protected scope activated on this registration. A record withdrawal preserves continuously authorized operations. An operation or resource revocation covers both lifetimes under the same admission locks. Reviewed group edits of temporary terminal grants compare the old bits under the existing publication locks and publish one Agent’s resulting policy on the verified registration. The CLI coordinates multiple Agents and retains a receipt for each completed request. An explicit TOML import replaces temporary records. A settings reload cannot introduce an Agent grant. Revocation fences queued terminal work and asks affected file workers to stop. Every authenticated Agent tool invocation with an active policy rechecks the protected issuance before dispatch, including direct Session references after restoration of ordinary files. The request carries no previously submitted payload or task. [Operator contract](../reference/configuration.md#ssh-login-delegation).

## Current Channel management

The executing Host handles current-Channel inspection, creation, binding and rename for an unrestricted human operator. It checks the full Session ID, reference and registration generation. A serial creation uses the registered endpoint. A reviewed binding uses the existing endpoint and SSH pin checks. A partial creation receipt identifies the durable definition when binding fails. A rename compares the reviewed definition and preserves its Channel ID.

### Offline profile naming

Local management clients use the revision-checked profile store to create or select a catalog definition and save its CH-ID on a profile. A partial result identifies the durable Channel for an explicit retry. This operation can run without a Host. A live binding still requires the executing Host to verify the exact registration and endpoint. Renaming a linked Channel preserves its CH-ID and the independent profile name.
