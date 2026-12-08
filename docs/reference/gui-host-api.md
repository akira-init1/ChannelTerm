# Desktop Host API

The standalone HTTP Host mounts authenticated desktop and management routes beside its MCP
endpoint. These include interactive SSH creation, PTY resize, profile management, business
grants and login policies. A saved SSH connection request uses the separate MCP tool
`channel_connect`. `internal/guiapi` calls the same
Application connection/configuration use cases and Session Manager used by the Host's CLI/MCP adapters.

## Exposure and authentication

`POST /gui/v1/valve` accepts an unscoped human management credential. Use
`channel_status`, `channel_open` or `channel_close` as the action with the exact `channel_id` for
an operator snapshot on this Host. It returns `scope: "channel"`, `channel_id`,
`open`, `master_open` and `endpoint_manual_only`. For the Host itself, supply
only `action` (`status`, `open` or `close`). A Channel selector on a Host
action or a URL query returns HTTP 400 before any state change.
HTTP 500 on a Channel change means durable confirmation failed. Close takes
effect locally before the store write. Open waits for that write to succeed.

`POST /gui/v1/collaborations` requires human management access. A `start` request
supplies `agent_id`, exactly one of `channel_id` or `session_id`, the live
`registration_generation`, and `effects` containing `terminal.exec`,
`terminal.write`, or both. Optional `duration` accepts `fixed`, a positive Go
duration or `manual`. Use `list` without a selector. Use `status`, `pause`,
`resume` and `end` with the original `id`. Success returns a JSON array of
records including the current state, selected effects and optional deadline.
A conflict returns 409. A management ID cannot authenticate a terminal call.

All methods require an
[independent registered client credential](configuration.md#independent-http-client-credentials)
and run behind Host authentication middleware. They inherit the Host listener;
these desktop routes add no second listener or automatic Host startup. SSH/profile GET observations accept
read access; resize discovery and operations require management access; all desktop mutations require a registered management credential. An agent write
grant does not grant SSH/profile management through these routes. Insufficient grants return 403. The Electron
client accepts numeric loopback HTTP endpoints and derives this fixed path in Main.
Renderer cannot supply the API URL or access the Bearer token. Redirects are refused.

Requests with an `Origin` header are rejected, including authenticated browser
requests; no CORS access is granted. Responses use `Cache-Control: no-store`. The
API grants an authenticated Host client the ability to initiate outbound SSH and
read selected identity/trust files on that Host, and persist an explicitly approved unknown SSH key. A remotely exposed HTTP Host still
requires the trusted-network precautions in the [Host workflow](../getting-started/mcp-server.md).

Stdio Hosts have no HTTP routes. Older HTTP Hosts may lack these routes. Current foreground CLI `ssh` Hosts expose SSH creation,
trust confirmation, release and resize. Serial profile management requires the standalone HTTP Host.
The CLI uses the same authenticated SSH routes in `ssh --shared` mode.
If an explicitly configured MCP path equals a desktop route, that path keeps its MCP
meaning and that desktop route is not mounted. The GUI probes availability and disables
SSH creation when unavailable; existing shared SSH Sessions can still be attached.

## Managed transfer configuration

Business grant receipts report an empty `effective` array and
`blocked_by: "master_valve_closed"` while the Master Valve is closed.
The temporary and persistent arrays continue to show the configured records.

`POST /gui/v1/file-transfer/reload` accepts an empty request with a non-delegated human management
credential on the standalone HTTP Host. It publishes service settings and rejects queries.
`POST /gui/v1/file-transfer/import-grants` explicitly imports the temporary file permissions from the Host's reviewed configuration. To publish one saved Channel's file rule, supply exactly one `channel_id=CH-...` query
parameter. An absent rule withdraws this binding's file permissions. The current owner
returns 204 after publication and cancellation requests for affected jobs. A Host without
the original binding returns 409. Read job status for cleanup completion. Unauthenticated
requests receive 401, browser origins and unauthorized callers receive 403, invalid
selectors or bodies receive 400, and an invalid configuration returns 422.
See the [managed transfer grants](configuration.md#managed-file-transfer-grants).

## Business grant management

The isolated Linux review CLI uses a separate private Unix listener for
`POST /operator/v1/ssh-read-review`. It accepts the local operator credential using the
`ChannelTerm-Operator` scheme. The Agent and desktop TCP routes do not mount this handler.
Inspect with `action`, `agent_id` and `request_id`. A decision (`approve`, `deny`, `revoke`)
also requires the credential generation and request version from the review. The response carries
the Host's reviewed request, operation and grant lifetime. A stale decision can return HTTP 409.
See the [trusted operator workflow](cli.md#review-a-persistent-ssh-read-request).

`POST /gui/v1/grants` accepts the same JSON as the CLI grant manager. A non-delegated human management credential is required for inspection and edits. Browser origins are forbidden. The Host rejects queries, unknown fields, multiple JSON values and bodies over 32 KiB. A 200 response carries the resulting business grant snapshot, including tracked transfers still stopping. HTTP 409 identifies a registration or ownership conflict. A 422 rejects an invalid subject, scope or issuance. For reviewed temporary terminal edits, use operation `terminal.reviewed` with action `grant` or `revoke`, `reviewed_agent_revision` from the Agent list, and a nonempty `reviewed_terminal` object mapping supported terminal operation names to their reviewed Boolean values. Supply the reviewed credential generation, executor, exact registration and, for a bound Channel, its reviewed target for both directions. Under the publication lock the Host compares the old bits and sets the named fields to the target state together. HTTP 409 also signals a changed permission review. Each request addresses one Agent. Check task status for the outcome of previously admitted work. [Request fields and examples](cli.md#business-grants).

`POST /gui/v1/channels/discovery-policy` uses the same management authentication and JSON limits. Supply the reviewed `channel` definition, `agent_id` and `credential_generation` to inspect. Supply both `previous` and `visible` to change catalog discovery. A successful response is the resulting JSON boolean. Stale target, issuance or visibility errors require fresh review. This route does not grant device or login rights.

## Agent identities

`POST /gui/v1/agents` requires human management authentication even for enumeration.
The Host rejects all pre-upgrade human management tokens with HTTP 401 before dispatch to any HTTP route. A valid Agent credential receives HTTP 403 on this route. See the [upgrade and reauthentication workflow](../getting-started/http-authentication-migration.md#upgrade-and-verify).
The registration actions are `add`, `list`, `info`, `rename`, `rotate`, `revoke`
and `remove`. Write settings and runtime enforcement are described below.
Add takes `agent_type` and `display_name`. Operations targeting one identity take
`agent_id`. Rename also takes `display_name`. Only add and rotate return a one-time
`credential` in the no-store response. This route never executes a local registration command.

`list` takes no arguments and returns `{"agents":[]}` when there are no registrations.
Each row contains a public Agent identity and a required boolean `write_allowed` from
one Host store snapshot. Clients previously calling `list_permissions` must switch to
`list` and read `agents`. Upgrade identity-only Hosts before using the V2 clients.

`grant_write` and `revoke_write` take an `agent_id` and return an empty object
on success. This changes the Agent registration's write setting for subsequent
requests. Channel-specific permissions for observation, raw input, managed commands and file operations are granted separately
to a credential issuance. The registration setting survives credential rotation. Revoking the Bearer Token
disables authentication even if a write grant remains recorded.

Successful `rotate`, `revoke`, and `remove` responses include `registration_change`.
`agent_id` identifies the changed registration. When the transaction retired an
active credential, `retired_generation` is its public grant reference. If the
identity was already revoked, `retired_generation` is an empty string. For example,
a second revoke can return `{"registration_change":{"agent_id":"CL-0123456789abcdef0123456789abcdef","retired_generation":""}}`.
An absent `registration_change` supplies no retirement evidence.

The contacted Host also fences and signals its outstanding HTTP Agent requests and
guarded operations for the retired generation. A filesystem-only registration change
updates the store directly. All Hosts check the store at admission.

To apply or inspect retirement on a particular runtime, POST `action=enforce_retirement`
with only `credential_generation` (the nonempty public `retired_generation`).
A currently active generation receives HTTP 409. A successful response contains
`host_retirement` with `host_instance`, `credential_generation`, and integer
`pending_uses`. The instance ID lasts for this runtime. A count of zero confirms
that the runtime has no admitted HTTP requests or guarded operations left for that
reference. A well-formed reference absent from this store and runtime also reports zero.
The response supplies no evidence of historical issuance, remote device state,
or another Host's cleanup. A client-owned lease counts through release or
quarantine of its original Session. External RSP bridges and
managed GDB/MI operations started by the retired Agent each count as a pending
use through cleanup. The external bridge closes its original serial registration.
Managed GDB attempts bounded detach and verifies the restored shell before
releasing the terminal for further use.

## Agent activity

`GET /gui/v1/agent-activity` is the read-only snapshot used by the Agent activity CLI and
desktop monitor. It requires the Host's human management Bearer credential and rejects browser
Origin headers. A valid Agent credential receives HTTP 403. Responses are `Cache-Control: no-store`.
A custom MCP endpoint occupying this path keeps its MCP meaning.

Optional query parameters are `agent_id`, `channel_id`, `session_id`, `status`, and `limit`.
Identity and resource filters combine and apply to calls and the Agent–Channel use list. `status`
filters only the call lists. The page size defaults to 50 and accepts 1 through 200. Invalid or
duplicate parameters return HTTP 400.

The response has `observed_at`, `agents` (public registration metadata), `running`, `recent`, and
`uses`. Each section has an independent optional continuation `running_next`, `recent_next`, or
`uses_next`. Pass it as `running_before`, `recent_before`, or `uses_before` with the same filters.
Pages reflect live data and are ordered newest first by start, finish, or last use respectively.

Each call has `call_id`, `agent_id`, `display_name`, `tool_name`, `operation_details`,
`started_at`, `duration_ms`, and `status`. Status is `running`, `completed`, `failed`,
`cancelled`, or `timeout`. Ended calls include `finished_at`. A resolved terminal target
has a `session_id`. An observed binding also supplies the immutable saved `channel_id`. A call without a terminal target omits both fields. Older clients that used `channel_id` as a Session filter must use `session_id`.
Optional `progress` has `bytes`, known positive `total_bytes`, and an optional `job_state`
separate from call status. Each use has `agent_id`, `session_id`, optional saved `channel_id`, and
`last_active_at`. A completed call can have a still-running file job or a nonzero command exit code. This management snapshot contains bounded operation summaries. The attached terminal has separate output and activity cursors; its GUI activity rows expose source and byte count. Host-observed debugger state and explicitly labelled external reports are available through the debug overview. See the [Application lifecycle](../modules/application.md#agent-activity-monitor).

## Temporary Session terminal access

`POST /gui/v1/sessions/terminal-access` accepts a human management credential on
the executing HTTP Host. Send `operation` (`read`, `write`, `exec` or the serial-only operations `uboot` and `rsp`), `action` (`grant` or `revoke`), `session_id`,
`registration_generation` and `client_id`. A grant also requires the current
non-bearer `credential_generation`. Omit that field when revoking.
HTTP 204 confirms publication on this Host. An affected write, command, boot task or RSP bridge may still be cleaning up. HTTP 409 indicates a stale
credential reference or unavailable temporary registration. An Agent or
browser origin receives 403. [CLI workflow](cli.md#temporary-session-terminal-access).

## Saved SSH connection delegation

`POST /gui/v1/channels/business-policy` accepts the `channel set-business` request under the same management authentication, JSON limits and status codes as the login-policy endpoint. A successful replacement acknowledges policy publication and requests cancellation of work that lost authority. Task status reports subsequent cleanup. [Business policy fields](cli.md#saved-channels).

`POST /gui/v1/channels/login-policy` publishes the management request used by `channel set-login`. It requires a non-delegated human management credential and rejects an Origin header, query parameters and unknown JSON fields. HTTP 204 acknowledges publication. HTTP 403 rejects the caller, 400 rejects malformed input, and 422 indicates an unusable policy or executor. The desktop directory submits a separate `channel_connect` MCP call only when the user selects an authorized SSH resource. [Request fields and modes](cli.md#saved-channels).

## Saved Channel binding

`POST /gui/v1/channels/terminal-access` takes `{"channel_id":"CH-..."}` from a
non-delegated human manager on the standalone Host. It reads `terminal_access`
from the Host's own configuration. HTTP 204 confirms publication on the current
binding, 409 reports an ownership conflict and 422 indicates a rejected candidate.
It rejects browser origins, extra fields, query parameters and non-POST requests.
See [terminal permissions](configuration.md#saved-channel-terminal-permissions).

On a standalone HTTP Host, a human management client can POST
`{"channel_id":"CH-…","session_id":"…","registration_generation":"…"}` to `/gui/v1/channels/bind`
after verifying the device. Copy the generation and Session ID from the same
`terminal_list_sessions` row. The Host checks the saved endpoint and exact open registration.
Clients using the retired `session_ref` request field must refresh the list and submit the generation.
SSH also requires a previously pinned host key matching the authenticated connection.
A 204 confirms the binding, a 403 denies the caller, and a 409 requires checking the catalog,
endpoint and registration again. The request grants no device access and performs no device I/O.
The binding lasts through renames and ends when the Session registration goes away.
A conflicting binding on a local Host using the same catalog returns 409. Its claim can
outlive the PTY while an admitted file task still holds the SSH connection.

## Connection release

The release preview includes an SSH connection retained by active file work after its terminal
exits. Its original ID and reference select that connection. Explicit release closes the
connection and waits for its managed file workers to finish cleanup.

The persistent HTTP Host and foreground SSH HTTP Host also mount `/gui/v1/release` unless the MCP path occupies it. Every method requires an authenticated human management credential. `HEAD` returns 204 when available and identifies this running route in `X-ChannelTerm-Release-Host`. The desktop captures this value on connection for attachment-bound release. `GET` previews all open registrations; `?target=COM8` filters on the Host by serial endpoint, reference or opaque ID. The JSON object contains the same Host-instance token and `targets` with `id`, `reference`, `endpoint`, `transport` and an observed `reason`. An empty reason means unavailable.

`POST` accepts one JSON object with `host`, `id` and `reference`. The Host verifies this instance and removes only the matching registration, closes its stream and clears its lease. A 204 confirms cleanup. A 410 means the registration was already removed; a 409 means the Host instance changed. A 429 rejects a request when four cleanup slots are occupied. Cleanup errors and timeouts (500/504) require checking state. Client timeouts are uncertain and must not trigger replay. Batch clients submit only their confirmed snapshot. The route adds no MCP tool.

## Requests and responses

`GET /gui/v1/ssh` returns `200 {"available":true,"advanced":true,"trust_confirmation":true,"resize_control":true}` after authentication.
Older implementations may omit optional capabilities; clients must not send advanced settings or
request trust confirmation without the corresponding advertisement. Query strings
are not accepted. `POST` requires `Content-Type: application/json` and one JSON object;
unknown fields, trailing JSON, malformed or oversized bodies are rejected.

| Field | Meaning and bounds |
| --- | --- |
| `host` | Required hostname or unbracketed IP, maximum 253 UTF-8 bytes; no embedded port. |
| `user` | Required SSH user, maximum 128 bytes. Transport validates user/host grammar. |
| `port` | Required integer from 1 to 65535. The GUI defaults to 22. |
| `label` | Optional display-only label, maximum 128 bytes; no control characters. |
| `identity_files` | Optional ordered list of at most 8 Host-side paths, each at most 4096 bytes. |
| `known_hosts_file` | Optional Host-side trust-file path, at most 4096 bytes; blank uses the Host user's `.ssh/known_hosts`. |
| `password` | Optional password, at most 4096 bytes. Omission differs from an empty password. |
| `key_passphrase` | Optional encrypted-key passphrase, at most 4096 bytes. |
| `confirm_host_key` | Optional boolean; false/omission retains strict noninteractive verification. True opts into the confirmation stream below. |
| `advanced` | Optional object described below; omission preserves existing Transport defaults. |

The `advanced` object requires every field below except `keepalive_seconds` and `write_timeout_seconds`, which may be omitted for zero. Durations are integer seconds; fractional,
negative and out-of-range values are rejected before Application setup:

| Field | Bounds; default when `advanced` is omitted |
| --- | --- |
| `timeout_seconds` | 1–120; 10-second network setup budget. |
| `keepalive_seconds` | 0–3600; 0 disables authenticated keepalive probes. |
| `keepalive_count` | 1–10; 3 intervals bound the keepalive response wait. |
| `write_timeout_seconds` | 0–3600; 0 disables the Transport write timeout. Expiry closes the SSH connection; input is never replayed. |
| `term` | 1–64 ASCII letters/digits or `_ . + -`; `xterm-256color`. |
| `columns`, `rows` | Integers 1–1000; 80 columns and 24 rows. Initial PTY size only. |

These values configure the existing SSH Transport and are not persisted. Reusing an existing
Session preserves its original setup; it does not change timeouts, keepalive or PTY dimensions.
No attachment gains automatic remote resize authority from these fields.

Without explicit identities or a password, existing Host-side `id_ed25519` and
`id_rsa` files are tried in that order. Private-key and password authentication,
including encrypted keys, use the existing SSH Transport. Supplying identities and
a password permits Transport's key-first/password-fallback behavior. A supplied
password is attempted once; a passphrase is attempted once per selected identity.
No SSH agent, keyboard-interactive authentication, arbitrary exec, file transfer,
profile persistence, or host-key bypass is exposed.

Known, unchanged keys must pass the existing Transport's `known_hosts` verification.
Unknown keys are rejected unless the caller opts into the advertised confirmation flow and the
user approves the actual handshake identity. Changed and revoked keys are always rejected.
Older Hosts require installing the verified server key on the Host before connecting.
No passwords, passphrases or private-key contents enter Session metadata, logs or
responses. Mutable request/credential buffers are cleared on completion; GUI password
inputs clear after submission. Managed runtimes cannot guarantee erasure of all
temporary string copies. Nothing is written to GUI preferences or connection profiles.

A Host advertising `independent_shell: true` accepts optional boolean `independent`.
Electron sends `true` when creating an SSH terminal. This allocates a distinct authenticated
SSH connection, PTY, Session ID and resize owner. Omitting the field preserves the existing
endpoint reuse contract. Attaching to a full Session ID continues to share that exact shell.

Without confirmation streaming, successful creation or reuse returns:

```json
{"session_id":"opaque-session-id","session_ref":"SSH-1","reused":false,"resize_owner":"<private-capability>"}
```

The GUI refreshes the shared list and attaches using existing Session tools. Closing
the dialog after completion, detaching, disconnecting or exiting the GUI does not close
the shared Session. Host shutdown and existing Session close semantics remain authoritative.
Reuse of an open endpoint preserves its existing authentication and metadata, as defined
by `Application.OpenSSH`; it does not reauthenticate an already-running Session.

Non-streaming failures contain only a fixed code, such as `{"error":"host_key_rejected"}`:

| HTTP status | Codes / meaning |
| --- | --- |
| 401 | Existing Host authentication rejection. |
| 403 | `origin_forbidden`. |
| 404 / 405 / 415 | `not_found`, `method_not_allowed`, `invalid_content_type`. |
| 400 | `invalid_input` or `configuration`. |
| 429 | `busy`: at most two concurrent SSH setup requests per Host handler. |
| 422 | `host_key_rejected`, `authentication_failed`, `connection_failed`, or `cancelled`. |

The body is limited to 32 KiB with a five-second read deadline. Each request has a
setup deadline of `timeout_seconds + 5` seconds measured from request handling, defaulting to
15 seconds, including the Transport's ten-second default network setup budget. Confirmation-enabled
requests add a bounded 120-second interaction allowance. Main allows
another five seconds for the response, while disconnect still cancels immediately.
Request cancellation releases incomplete setup through Application/Transport. If a
response is lost after registration, the Session may already exist: refresh the shared
list before retrying. Neither Main nor the API automatically repeats creation or writes.

Serial scanning/creation continues through existing `terminal_list_serial_ports` and
`terminal_open_serial` MCP tools. The GUI sends explicit form settings, overriding resolved
profile fields. Wake defaults to false and requires selecting the wake checkbox on each form
or profile application. Selecting a port and pressing Connect is explicit user intent;
scanning, reading profiles and saving alone open nothing.

## SSH first-trust confirmation

The GUI requests `confirm_host_key:true` only when the Host advertises `trust_confirmation:true`.
After ordinary request validation, the response uses `application/x-ndjson`: at most one `trust`
event followed by one terminal `result` or `error` event. HTTP 200 may therefore carry a terminal
error; clients must inspect `event`. Validation/authentication errors before streaming keep their
normal HTTP statuses. Without opt-in, existing JSON responses and strict unknown-key rejection remain.

The shared SSH CLI checks the response media type against the requested mode. It accepts one JSON
object (8 KiB maximum) in strict mode. In confirmation mode each newline-terminated event must fit
in 8 KiB including its newline, and the terminal event must end the stream. A mismatched, truncated
or ambiguous response fails the command. Check the Host's Session list before retrying creation.

```json
{"event":"trust","challenge_id":"64-lowercase-hex-capability","address":"[example.invalid]:2222","algorithm":"ssh-ed25519","fingerprint":"SHA256:verified-server-fingerprint"}
{"event":"result","session_id":"opaque-session-id","session_ref":"SSH-1","reused":false,"resize_owner":"<private-capability>"}
```

The fingerprint above is abbreviated; real fingerprints use the Transport's complete SHA-256 value.
A failed stream ends with `{"event":"error","error":"host_key_rejected"}` or another existing safe
setup code. Main validates identities and caps each stream at 16 KiB, with an 8 KiB pending frame.
It owns the random Host capability and gives Renderer a separate window-local, single-use prompt ID.
Renderer cannot submit a key, fingerprint, trust-file path or decision for another window's setup.

The user independently verifies the displayed address, algorithm and fingerprint, then chooses
**Trust and connect** or **Reject connection**. Reject initially receives keyboard focus. The
confirmation expires after 120 seconds; window close, disconnect or request cancellation cancels
pending setup. Main sends one authenticated `POST /gui/v1/ssh/confirm` with
`{"challenge_id":"...","accept":true}` (or false). That endpoint has the same Origin/token policy,
a 1 KiB body limit, five-second body deadline and two concurrent decision slots. Missing/consumed/
expired capabilities return `409 confirmation_expired`; a valid decision returns `{"accepted":true}`.
No list or recovery endpoint exposes pending capabilities, and decisions/connection attempts are not replayed.

Approval resumes the same paused Transport handshake. Transport rechecks the exact key under its
existing `known_hosts` file lock before appending it, preserving comments and records. A changed or
revoked record installed while the dialog is open rejects approval. No new connection is substituted
between preview and approval. Reused Sessions retain their existing authentication and do not prompt.
Trust persistence happens before later authentication/setup; an explicitly approved key may remain
saved even if those later steps fail or the response is lost. Re-read trust/Session state before retrying.

This dialog saves to the **Host-side** `known_hosts_file` chosen for that connection (or its normal
Host default). Desktop file operations independently verify their selected trust file and pin the
original Session's authenticated key.

## Local SSH file operations

Electron Main sends `POST /gui/v1/ssh/local-files` on loopback with the operator management
credential, the observed `session_id` and `registration_generation`, and a single-use local
companion invitation (`id` and `nonce`). The Host requires device-write access and rejects
browser Origins and delegated identities. Up to eight requests can run per listener.
An unavailable invitation returns 409, an invalid request 400, and a full listener 429.

The Host connects to the named socket in the account's private cache and proves possession of
the nonce before receiving SSH credentials, selected paths, and the file command. HTTP carries
none of those inputs. The Host checks the live registration, endpoint and verified SSH key.
It authenticates a dedicated SSH connection and sends progress and final status to the companion.
HTTP 204 acknowledges the exchange. The operation receipt and companion exit report its outcome.
Closing the local socket cancels that operation. Explicit disconnect of the original connection
cancels its admitted operations and waits for cleanup.

## Serial profiles

`GET /gui/v1/serial-profiles` returns `{"revision":"<digest>","default":"board","profiles":[{"id":"<CP-ID>","name":"board","profile":{...}}]}`.
The profile object contains `port`, `baud`, `dataBits`, `parity`, `stopBits`, `flowControl`, and
`wake`, resolved through the same Core defaults as CLI profiles. Missing configuration returns
an empty list without creating a file. The endpoint never accepts or returns configuration paths,
unrelated sections, credentials, terminal settings or Session identifiers.

`POST` accepts one of:

```json
{"action":"save","revision":"missing","name":"board","replace":false,"profile":{"port":"COM8","baud":115200,"dataBits":8,"parity":"none","stopBits":"1","flowControl":"none","wake":false}}
{"action":"default","revision":"<digest>","name":"board"}
```

Both actions require the reviewed profile-file revision. A stale snapshot returns HTTP 412 and requires a fresh GET. Save persists the displayed connection settings without opening hardware. Existing names require
`replace:true`; otherwise the result is `409 profile_exists`. Saving the first profile sets the
default, matching CLI saving. The default action selects an existing name without modifying its
values; missing names return `404 profile_not_found`. Success is `200 {"saved":true}`. Delete,
rename and clearing the default are not exposed. Existing CLI/MCP save behavior is unchanged.

Names are nonblank, trimmed, at most 128 UTF-8 bytes, without control characters. Ports are nonblank
and at most 512 bytes without control characters; baud is 1?4000000. Other serial fields use the
existing configuration enums/ranges. GET rejects invalid or unsupported entries and more than 256
profiles with `422 configuration`, rather than silently omitting them. Edit such configurations
through the CLI/file workflow before retrying. GUI response consumption is bounded to 512 KiB.

The same Bearer/Origin policy as SSH applies. A registered management client may read and write
serial profiles in the Host user's configuration. Unknown fields, query strings and trailing JSON
are rejected. POST bodies are limited to 8 KiB, with a five-second read deadline. At most two profile
operations run concurrently. The five-second operation context cancels lock waits and is checked
before saving; filesystem persistence already in progress may finish after cancellation. Main waits
at most eight seconds and disconnect cancels the request. Refresh after an uncertain result; no
mutation is replayed. Configuration errors use fixed safe codes and never disclose local paths.

Persistence uses Core's existing locked read/merge/replace transaction, preserving other profiles
and modeled configuration sections. See [configuration](configuration.md#precedence-and-saving)
for OS atomicity limits. The desktop operates on the same serial profile file as the CLI.

## Remote PTY size control

`GET /gui/v1/resize` returns `200 {"available":true}` to a management client. `POST` accepts one
JSON object of at most 2048 bytes, with no unknown fields or trailing JSON. Browser Origins and
query strings are rejected. Four requests can be in flight per handler; excess returns 429 `busy`.
Body reads are bounded to five seconds. Existing SSH Transport write timeout/close behavior
applies to a submitted resize; an HTTP timeout does not prove that geometry was not sent.

| Field | Contract |
| --- | --- |
| `action` | `status`, `take`, `release`, or `resize`. |
| `session_id` | Required existing SSH Session ID or reference; maximum 128 bytes. |
| `owner` | Private capability retained by the trusted client, at most 64 bytes. Required to resize or release an owned control. |
| `columns`, `rows` | Integer character dimensions 1-1000 for `resize`; omitted for other actions. |

Creation returns the live registration in `session_ref`. The desktop uses that reference for the
creator's size capability, and the reference acquired at attachment for a later takeover.
A newly registered Session with the same ID needs its own size controller.
Creation returns a random 64-hex-character `resize_owner` to the creator only. Reuse returns an
empty value; it never transfers control. `take` explicitly replaces the current controller and
returns `{"owned":true,"owner":"<private-capability>"}`. Other successful responses contain only
`owned`; status tests the supplied capability, resize checks it before submission, and release
is idempotent for stale owners. Release never promotes observers. These capabilities are separate
from authentication, public client IDs and writer leases; they must not enter Renderer IPC, logs,
clipboard or Session metadata. A remote resize still requires management authentication.

Errors are bounded codes: 400 `invalid_input`, 403 `permission_denied`/`origin_forbidden`,
404 `session_not_found`/`not_found`, 405 `method_not_allowed`, 415 `invalid_content_type`,
409 `resize_not_owned`/`busy`, and 422 `unsupported`/`resize_failed`. HTTP 401 retains the existing
authentication meaning. Stale capability rejection never retries a write or acquires control.
Concurrent takeover waits for no transport queue: it returns busy if a resize is submitting.

Resize `take`/`resize` also accepts `instance: {id, secret}` and
`control: {version, operation_id?}`. Missing or rejected control returns 409 `control_required`;
Host rechecks under the shared write gate before resize submission. Status and release remain
read/cleanup operations and do not grant stream-write authority. See [Session control](mcp-tools.md#session-control).

## Background MCP listener

The authenticated local desktop management route `/gui/v1/background-mcp` accepts an empty
`PUT` to keep the current companion listening and an empty `DELETE` to restore idle exit.
Success returns 204. The route rejects browser origins and requires a user credential with
account-wide management access. Terminal instance and operation authority do not authorize
listener policy changes. A manual Host, draining Host or companion with Session reclamation disabled
returns 409. Discover support and read the effective grace periods through `host_idle_status`.
Session use, operation ownership and device release continue independently.

The SSH open request accepts an optional `profile_origin` for the human Session inventory. A profiled request that encounters an existing Session with different or unknown settings requires explicit attachment or release. Clients may omit the field.
