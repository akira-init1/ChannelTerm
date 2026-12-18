# Configuration Reference

ChannelTerm keeps three independent user-configuration responsibilities in one `config.toml`:
connection configuration, connection policy, and user preferences. It separately stores
automatically managed device identity state.

Diagnostic archives are ephemeral Host memory, not files under the configuration directory.
Their fixed retention limits and explicit raw-content opt-in are documented in the
[diagnostic export contract](mcp-tools.md#terminal_export_diagnostics). There are no new persistent
configuration fields or automatic raw-terminal logging settings.

## Paths

The default directory is the platform directory returned by Go's `os.UserConfigDir`, followed by
`channelterm`.

- User configuration: `config.toml`
- Managed device identity state: `state.json`
- SSH login identities: `ssh/identities/ChannelTerm_ed25519` and its `.pub` file by default
- SSH server trust for `ssh`, `sftp`, and `scp`: `ssh/known_hosts` (created on first approval)
- Local CLI control credential for the shared loopback Host: `ssh/local-control-key` (created on first use)
- Streamable HTTP bearer credential: `http-auth-token`

CLI and MCP serial opens use `LoadOrCreate`, which creates a minimal `config.toml` with owner-only
file permissions where the platform honors them. `channelterm list` treats a missing configuration
file as an empty profile list and does not create it. `channelterm install` also calls the same
`LoadOrCreate` implementation: it creates a missing minimal file, preserves an existing valid file,
and reports malformed configuration without resetting it.

`--config` and MCP `config_path` select an alternate TOML path for that operation. They do not move
the default `state.json` or `http-auth-token`.

`channelterm uninstall` preserves the files listed above. `channelterm uninstall --purge` explicitly
removes the default `config.toml`, `state.json`, `http-auth-token`, and their known adjacent lock
files after confirmation. It never recursively removes unknown files from the configuration
directory and does not edit third-party MCP client configurations. The separate `install.json`
ownership manifest is installer state rather than user configuration; see the
[CLI reference](cli.md#install-and-uninstall) for its platform paths.

`http-auth-token` is generated from 32 random bytes and stored with owner-only permissions where the
platform honors them. The first HTTP Host, built-in HTTP client, or HTTP selection in
`channelterm init --mcp` or `channelterm init --mcp-show` creates it when absent.
`CHANNELTERM_HTTP_AUTH_TOKEN` overrides this file for all these uses. Creation holds an adjacent
`http-auth-token.lock` file and installs a fully written, synchronized temporary file, so concurrent
first use cannot expose a partial credential. The stored value must decode to exactly 32 bytes of
unpadded Base64URL. The token is authentication material and must not be committed or copied into
logs. The HTTP selection in `init --mcp-show` intentionally includes it in generated configurations,
so that output must be handled as a secret.

### Local Host discovery

Beside `config.toml`, `runtime/hosts/<instance>.json` holds the bound loopback IP and port,
MCP path, diagnostic PID and random instance ID of one managed HTTP Host. These private
runtime files contain no token or terminal history. Normal shutdown removes the matching file.
Discovery can remove a stale record after connection refusal or a verified replacement.
Authentication failure and timeout leave records intact and block automatic selection.
Same-user Hosts can still share configuration, credentials and device visibility.

The authenticated local [serial profile query](mcp-tools.md#terminal_list_serial_profiles)
reads only the Host's normal configuration. Client registration names live in separate
[client configurations](cli.md#init) and never partition the Host's credentials.

### Automatic Host lifetime

An optional `[host]` table accepts `idle_timeout` in whole seconds (0..2147483647).
In v0.5.0, detaching left the Host and Session running. In v0.6.0,
the default is `0`. At zero delay, the last terminal leaving closes an unkept
Session immediately, even during work. A positive value lets active work
finish and gives you that many idle seconds
to reattach. Saved settings override the defaults and apply to the next Host.
See [startup and detach timing](cli.md#local-host-management).

`agent_idle_timeout` defaults to 300 whole seconds (1..2147483647).
Change it with `cterm mcp config set agent-idle-timeout 600`. It applies to
each Agent-opened Session on an automatic Host, including one started by the CLI.
It also covers the initial empty Host when launched with
[one-time approval](mcp-tools.md#host_start) via `mcp --shared`.
Once a terminal joins a Session, its last window leaving follows `idle_timeout`.
Timers are checked once per second. Zero-delay detach also wakes the Host immediately.

To keep even an empty Host running, use `cterm mcp start` when no Host is listening.
Only Hosts started on demand by the CLI or shared proxy use this timer. Manual
and operating-system startup Hosts remain running until stopped.

```toml
[host]
listen = "127.0.0.1:37099"
path = "/mcp"
idle_timeout = 0
agent_idle_timeout = 300
keep_detached = false
```

Set `cterm mcp config set keep-detached true` to retain all detached open Sessions,
or `false` to resume independent idle expiry on the next Host. This setting does
not keep an empty Host alive. For a single Session use [temporary Keep](cli.md#local-host-management).

These values are the built-in defaults. Saved addresses require a numeric loopback IP
and a nonzero port. Use canonical IPv4 or bracketed IPv6. A saved path starts with
`/`, uses ASCII letters, digits or `/-_.~`, and must be a clean non-root path of at
most 256 bytes. The local control path is reserved. A non-loopback listener still
requires explicit HTTP launch options. Explicit command flags take precedence.
A port shorthand always uses `/mcp`, so use full URLs for custom paths.

`cterm mcp config show [--json]` reports effective Host settings without credentials.
`cterm mcp config set idle-timeout 300`, `cterm mcp config set listen 127.0.0.1:37999`
and `cterm mcp config set path /lab` update one setting under the configuration lock.
Existing Hosts and installed HTTP URLs do not change. Stop the old endpoint explicitly
if needed and update client registrations. The OS owns [autostart registration](cli.md#host-autostart).
See [Host management](cli.md#local-host-management).

## TOML schema

```toml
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

The serial fields below describe connection settings. Optional [window encoding
preferences](#connection-aliases) are independent of serial settings and SSH login.

| Field | Meaning | Resolution default |
| --- | --- | --- |
| `serial.profiles.<name>.port` | Operating-system serial endpoint. | none; required after resolution |
| `baud` | Positive baud rate. | 115200 |
| `data_bits` | `5`, `6`, `7`, or `8`. | 8 |
| `parity` | `none`, `odd`, `even`, `mark`, or `space`. | `none` |
| `stop_bits` | `1`, `1.5`, or `2`. | `1` |
| `flow_control` | `none`, `software`, or `hardware`. | `none`; only `none` is implemented |
| `wake` | Send one carriage return after a new connection. | false |
| `connection.default_policy` | Discovery response policy: `ask`, `auto`, or `deny`. | `ask` |

An unknown named profile and an invalid connection policy are errors. Invalid serial values are
rejected before a physical open.

## Precedence and saving

Serial settings resolve in three steps:

```mermaid
flowchart TD
    A{"Explicit profile name supplied?"}
    A -->|Yes| B["Select named profile"]
    A -->|No| E["Use no profile"]
    B --> F["Fill omitted fields from built-in serial defaults"]
    E --> F
    F --> G["Apply explicitly supplied CLI/MCP overrides"]
```

Only an explicitly selected profile supplies saved settings. An unknown name is an error.
For example, opening a port without a profile uses the built-in 115200 baud and sends no
wake character unless explicitly overridden.

**Migration from `serial.default`.** Older files remain readable and profile saves preserve
this key, but it no longer selects a profile. You can remove it. Replace a bare
`channelterm serial` in connection scripts with `channelterm serial --profile board` to keep
the former private behavior, or `channelterm serial board` for a shared Session. Supply
`--profile board` alongside a port override if you relied on the old profile's other settings.
For `terminal_open_serial`, pass `profile` explicitly. Restart older Hosts when convenient
after ending their Sessions so shared opens use the updated resolution rules.

Only explicitly present flags or JSON properties override profile values. The port in a target-first
`connect` or `attach` operation is always selected by that native serial target.

`--save NAME` or MCP `save` writes the final resolved profile before opening the transport. It
updates the known settings of `serial.profiles.NAME` while preserving comments, unknown fields
and other profiles.
The serial and SSH editors use the same lock and validate the edited document before replacement.

Writes use a synchronized temporary file in the same directory followed by replacement. Unix targets
provide atomic rename and directory synchronization. Windows receives a fully synchronized
replacement file but Go does not guarantee that the final rename is atomic and does not expose a
portable directory-sync operation. Profile saving also holds an adjacent `config.toml.lock` file
across the latest read, profile merge, and write, so concurrent ChannelTerm processes preserve
unrelated profile updates. Lock files contain no configuration or credential data.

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

## Connection aliases

The [terminal menu](cli.md#terminal-menu) writes a profile only after confirmation.
Menu names are case-sensitive and at most 128 UTF-8 bytes. Start with a letter, digit
or underscore. Dots and hyphens are also accepted after the first character. Avoid
`list`, Session references such as `SER-1` and `SSH-1`, serial port names for serial
profiles and `key` for SSH. Serial and SSH use separate namespaces.
After exceeding the 128-byte limit, use Backspace to shorten the draft or Esc to
cancel. Enter cannot apply a truncated name.

A serial menu save writes the verified current settings (including wake) under
`serial.profiles.NAME`. A [live baud change](cli.md#serial-baud-rate) alone leaves
the file untouched. If the shared rate changes during review, press `s` again to
review the new value. The window uses the serial command's `--config` if supplied.
A separate `attach` uses the local default file, shown before saving.

The same review saves the [window encoding](cli.md#window-encoding) under the alias
in the local file. Serial and SSH preferences are separate even for identical names.
The entries below assume matching profiles or aliases.

```toml
[preferences.serial_encoding]
lab = "GBK"

[preferences.ssh_encoding]
lab = "Windows-1252"
```

An interactive window looks up the explicitly selected profile or alias, falling
back to the Session label when no name was selected. The stored port or SSH
destination must match the actual target. Unknown or missing encoding names
use UTF-8. A new UTF-8 profile needs no preference entry. Saving a change back
to UTF-8 replaces the old preference. Changes to the reviewed encoding also
require a fresh review. The Host never applies these preferences to the wire.

```toml
[ssh.aliases]
lab = "root@board.example:2222"
```

`cterm ssh lab` uses that exact destination and the normal login rules below.
Aliases contain no password, key material, identity path or trust override.
The review shows the configured key for the next login. Saving leaves key bindings
and other profiles intact. Choosing a different name creates a separate entry.

## SSH CLI settings

New SSH logins (including SFTP, SCP and MCP) use an explicit CLI `-i` list first, an optional
exact destination binding second, and the managed `ChannelTerm_ed25519` identity otherwise.
An existing binding must point to a usable regular file. A missing default still allows a local
password prompt. To migrate keys from a system SSH installation, explicitly use `-i PATH` or
`channelterm setup key --import PATH`. Automatic login never searches the system SSH directory.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

The binding stores only the managed filename. `channelterm ssh key bind` edits just the selected
binding, preserving comments, unrelated settings, and unknown TOML fields. It validates the result
before replacing the file. Repeating the same binding leaves the file untouched.
User, hostname and port match the Session endpoint
exactly (IPv6 uses brackets). Write the port as a decimal integer from 1 to 65535 without a sign
or leading zeros. For example, `root@board.example:022` will not match a login on port 22.
Check for an existing `:22` binding before correcting the entry. Rebinding takes effect at the next login. Normal uninstall preserves
the credentials; purging config removes bindings but preserves the identities directory.
The CLI verifies servers against
`ssh/known_hosts` under the ChannelTerm configuration directory. System OpenSSH trust records
are never imported automatically. After upgrading, verify each server on first use or supply a
previously verified file with `--known-hosts PATH`. Uninstall, including `--purge`, preserves the
SSH trust directory. Interactive confirmation of an unknown server appends its public key to the selected file,
creating the parent directory/file if needed (0700/0600 creation modes on Unix; Windows uses inherited
ACLs). For a confirmed key change, ChannelTerm replaces only the reviewed host record in a writable
regular file. The replacement retains comments and other records, uses a private file on Unix, and
retains the destination access controls on Windows. Writers coordinate
through a sibling `.lock` file and recheck trust after confirmation. This lock coordinates ChannelTerm
writers; unrelated SSH clients do not necessarily honor it. Trust files use the OpenSSH format and
are separate from ChannelTerm TOML. No client key pair is generated or copied automatically.

The sharing Host reuses the existing `http-auth-token` and environment override. Login passwords
are entered without echo and used only for authentication; they are never written to config,
trust records, or Session metadata. No password CLI argument or environment variable is supported.
Per-login secrets are not persisted. The `sftp` and `scp` commands use the same identity bindings
and interactive callbacks. Their dedicated connections do not need the
HTTP Host's token or listener. See the [CLI reference](cli.md#ssh).
