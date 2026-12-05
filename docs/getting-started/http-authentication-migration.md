# HTTP Agent credentials

## Upgrade and verify

Older versions of AI Integration could copy a human management credential to an Agent.
After upgrade, every old management credential and the retired shared token receive HTTP 401
on both MCP and desktop routes, even if their registration files still exist.

1. Finish active terminal work and stop every old Host that uses this configuration.
2. For the default local CLI/Electron login, confirm the Host configuration directory and
   the `host_id` in `http-host.json`. Remove only its matching
   `http-clients-<host_id>.json.local-token` file if it contains the old login.
   Keep the Host manifest and registration database. Start the upgraded Host under the same
   account to issue a fresh local credential, then reconnect CLI/Electron.
3. For a named human login, run `channelterm clients add --kind user --name NAME --credential-file NEW_FILE`
   under the trusted Host account. Replace the old `CHANNELTERM_HTTP_AUTH_TOKEN` in the intended
   client process. If using the default local login, clear any stale override instead.
   Use `channelterm clients list` and `channelterm clients remove OLD_ID` to clean up obsolete
   registrations if necessary. Rejection takes effect independently of this cleanup.
   The trusted local `clients` commands work with the Host stopped. If the registration table is full,
   remove an obsolete human registration by its confirmed ID before issuing the replacement.

4. Register each Agent that previously used a shared or human credential with its own identity.

CLI and Electron select the human operator route automatically after reauthentication. Configure
third-party MCP clients with their own Agent token and the normal MCP URL. A management token
in an Agent Bearer header is rejected.

Create a private or remote Agent from the Host account. The executable can be installed later.

```powershell
channelterm agent add --type codex --name "Codex WSL" --credential-file ./codex-token
channelterm agent list
channelterm init --mcp-show --agent-id CL-<ID> codex
```

Use the newly created file for this Agent alone. For a remote Agent, transfer the file privately
and choose a URL reachable by that Agent. For remote administration use a trusted HTTPS endpoint
or a loopback tunnel and an explicit management credential. The template contains a placeholder.
Fill a literal header only in private configuration. A literal header stores the token in plaintext.
Automatic HTTP setup uses an identity-specific environment variable and an official local CLI.

`agent rename --name NAME ID` changes the display name. `agent rotate --credential-file NEW_FILE ID`
invalidates the old token and issues a replacement once. Update the Agent setting before reconnecting.
`agent revoke ID` disables HTTP access without deleting the identity. `agent remove ID` deletes it.
Removing an entry in the Agent's own configuration affects only local setup.
After upgrading, existing HTTP Agent credentials need individual terminal read
permission for each saved Channel or temporary registration. Raw terminal input also requires a separate write permission on that target, including for credentials previously enabled for writing. Verify the live
Session and grant the intended credential before using the Agent to observe it.
[Temporary Session read access](../reference/cli.md#temporary-session-terminal-access).

When retiring a credential, save its public `retired_generation` and enforce it on
each running Host that used the shared store. Check each runtime acknowledgment
and the affected tasks' final status. [Retirement workflow](../reference/cli.md#enforce-a-retired-credential-on-running-hosts).

New Agent identities have writes disabled. Use
**AI Integration > Agent identities > Agent permissions** or `clients grant ID` to enable the Host write setting. Publish the intended terminal write grant separately. Existing control scopes and Lease requirements still apply.

Run `channelterm agent access` to choose an Agent and confirm a permission change from the CLI.
If an Agent script called `terminal_open_serial` with a port or profile, move that step to the
human operator's CLI or desktop. Verify the newly opened Session, grant its required
operations to the Agent, and have the script select the authorized registration.
For example, use `channelterm agent access Codex --write` to grant a uniquely named Codex Agent
device access and `channelterm agent access Codex --read-only` to return it to read-only.
Use `channelterm agent list` to check the saved grant and credential status. See
[Agent device access](../reference/cli.md#manage-agent-device-access) for targeting another Host
and selecting among duplicate names.

## Default controlled Sessions

All current Sessions require the control protocol; there is no opt-in compatibility mode. Upgrade
CLI and Electron together with the Host. Generic MCP terminal writers must register `client_instance`, renew
presence, read `terminal_control status`, and attach the captured instance/control metadata to each
controlled terminal mutation. Independent SSH file tasks use their own grants and task-scoped references. An agent's default `begin` now covers one raw payload or one lease. Clients using a
single proof across multiple operations must pass `multi_call: true`, renew during the sequence
and end as soon as it finishes. Use an independent
registered HTTP agent credential with a write grant; local stdio has no authenticated user/agent and
is read-only. A caller-supplied `actor` never bypasses this restriction.

| Client/request | Current behavior |
| --- | --- |
| Old reader or unknown stdio | Reads remain available under the existing access boundary |
| Shared-stream writer missing instance or generation | Rejected before device work; no automatic retry |
| Agent with an authorized bounded read or independent SSH file task | Ordinary business arguments work without registering a foreground instance |
| Agent requesting a saved SSH login | Supply the saved Channel ID under its connection delegation. An optional instance must be a live unrestricted root; each business operation is authorized separately |
| Current CLI/Electron | Automatically carries instance and captured generation metadata |
| Agent raw workflow | Requires an explicit live scope; a write grant alone is insufficient |
| Human input | Current generation; blocked during another scope or recovery |
| Takeover | User + management; exact operation/version; verified recovery pins the requesting instance |
| Explicit allowance | Advances generation and permits new AI work; never replays interrupted work |

For an HTTP Agent, `channel_list` can show a connected Channel with
`terminal.exec` permission even when `terminal_exec` returns `control_required`.
The permission belongs to the authenticated Agent on the bound resource. The
command also needs proof of the calling client instance and its observed control
version. Registering the Host URL and bearer token in a standard MCP client
configures authentication alone. Granting additional device permissions does
not resolve this error. Each participating controlled writer needs its own valid instance proof. Register independent Agents with separate credentials, including on the LAN. An Agent credential does not confer another operation’s private control state.

Upgrade third-party writers before using device operations. If `control_stale`, `control_busy`,
`ai_paused` or `user_interrupted` occurs, discard queued input and inspect the retained result. Do not
refresh the version and retry the same command. Scope expiry or unverified recovery can close the
Session; reconnect only as a new explicit action. Host restart discards scopes and instances.
Protocol details and limits are in [Session control](../reference/mcp-tools.md#session-control).

## Readers on reclaiming Hosts

### Check whether a client identifies separate runs

On an isolated Host, start two independent MCP clients with the same Agent
registration and query `client_instance` with `{"action":"list"}` from each.
Use a fresh Host without other registered instances. The query has no device
effect. If both lists are empty, the Host has no registered run for an
operator to select. Identical bearer permissions and separate client processes
alone provide no run-specific authorization. If instances do appear, their
display names or public IDs alone are insufficient: the client must keep each
private proof isolated and bind normal requests to the selected live run.

Standalone HTTP Hosts reclaim unused Sessions by default. On a reclaiming Host, an authorized bounded read retains its registration
for the request. Write access requires a separate grant.
Register an authorized observe or monitor use for each Session that must survive polling or
thinking gaps, renew the instance, and explicitly unuse/end on exit. An operation scope
allows delegation. The Session can become idle while that scope has no admitted work.
List/discovery calls create no Session use. Instance expiry does not cancel already accepted work.
Use `host_idle_status` to inspect actual policy; a GUI connection never changes an existing Host's
policy. Explicit idle exit returns `host_draining` to late work and requires a separate launch path.
See [Host idle policy](../reference/configuration.md#host-idle-policy).

## Agent credential retirement and backups

When an operator rotates, revokes or removes an Agent, the Host records the
successor issuance or retirement in the private authority directory next to
the HTTP configuration directory. Keep this directory writable by the Host
account and separate from ordinary configuration backups. Restoring an older
client registry leaves the retired bearer unusable. After such a restore,
rotate the Agent again and explicitly authorize its new issuance. An
administrator who can roll back the private authority directory together with
the registry controls both sides of the continuity check.
