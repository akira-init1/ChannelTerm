# SSH Terminal

SSH opens one interactive PTY shell and shares its ChannelTerm Session through the existing local
HTTP Host. The foreground `ssh` command owns that Host. For dedicated SFTP or legacy SCP operations,
use the [file-transfer workflow](file-transfer.md#sftp-and-scp-over-ssh); those connections do not share
the terminal Session or insert protocol bytes into its history. Arbitrary SSH exec is not exposed.

In Electron, **Session → New Connection… → SSH** opens an independent shell for
each connection, including repeated connections to the same login. Each shell
has its own working directory, input and output. To share a shell, choose
**View an existing Session in a new tab** and select its SSH reference. The CLI keeps its
existing endpoint reuse behavior.

To debug a Linux C/C++ program, run GDB interactively in this shared shell or use an independent
native SSH/TCP connection to gdbserver. See the [GDB workflow](gdb-debugging.md#debug-a-linux-server-over-ssh-or-tcp)
for prerequisites, examples, and cleanup. ChannelTerm's external RSP bridge accepts serial Sessions
only; it does not provide SSH forwarding.

Foreground `ssh` supports the same [limited local status bar](../reference/cli.md#local-status-bar)
as `attach`, enabled for eligible interactive terminals. Disable it with `--status-bar=false`.
It does not reduce the remote PTY's negotiated dimensions or change resize ownership. Full-screen
controls or resizing disable the footer and restore ordinary terminal presentation for this attachment.

## Prerequisites

Use a running SSH server on Linux, WSL2, or another SSH-capable host, its actual reachable address
and SSH port, a valid username, and either a login password or an authorized private
key. ChannelTerm tries existing `~/.ssh/id_ed25519` and `~/.ssh/id_rsa` keys in that order.
When neither exists, it can prompt for a password. If a key is rejected and the server offers
password authentication, it also prompts. Passwords are not echoed or saved. Existing invalid or
malformed keys still produce an error. Encrypted keys prompt for a passphrase after host verification;
it is hidden, never saved, and allows up to three attempts. Repeat `--identity PATH` (or `-i PATH`)
to supply an ordered list instead of default discovery. A missing or invalid selected key fails;
server rejection of a valid key proceeds to the next candidate. It does not use ssh-agent, keyboard-interactive
authentication, or `~/.ssh/config`.

On first connection, verify the displayed server fingerprint through a trusted source, then enter
`yes` to save its public key in `~/.ssh/known_hosts`. This is server identity, not a saved password
or generated client private key. Windows uses the user's `.ssh` directory just like Linux/macOS.
Existing OpenSSH trust records work without another prompt. Changed or revoked keys are rejected;
they are never automatically replaced. Never trust the result of a network scan alone.
Use `--known-hosts PATH` for a separate trust database; nondefault ports use OpenSSH's
`[host]:port` entry form. No host-key verification bypass is provided.
If a server offers both a raw key and a certificate, first-use confirmation can use its raw key
when no matching CA is trusted. A certificate-only server requires a trusted CA in `known_hosts`;
see the [host-trust rules](../reference/cli.md#ssh).

Prompts require a real terminal on stdin. Piped/scripted connections require an authorized key
and an already-trusted server. Cancel a prompt with Ctrl+C, Ctrl+D, or Ctrl+Z. The original console
mode is restored on success and failure. Authentication allows up to three password attempts,
subject to the server's own limits. Connection profiles and remembered passwords are not added.

### When the server rejects a public key

First confirm the server fingerprint through a trusted channel. If the server is recognized but
refuses the client key, verify the login account and its actual home directory on the target. Check
that the matching **public** key appears in the authorized-keys file used by that SSH server.
Inspect the ownership and modes of the home directory, `.ssh` and `authorized_keys`. A server may
reject a correct key if another user can write the home directory or key files. Common per-user
settings are an account-owned home with no group or other write access, `.ssh` mode `0700` and
`authorized_keys` mode `0600`. Check the server's account policy and authentication log before
changing permissions. On the Host, verify that the executor's service account can read the approved
private key and trust file and that both fingerprints match the delegation.

## Open and share a shell

With the default local sharing port free:

```bash
channelterm ssh user@192.168.1.50
```

Replace the example username and address with your server's actual values. For explicit settings:

```bash
channelterm ssh user@192.168.1.50 --port 2222 --identity /path/to/private-key --known-hosts /path/to/known_hosts
```

The command prints a Session reference (normally `SSH-1`) and the sharing endpoint, then displays
the server's shell output. At the remote prompt, enter:

```sh
uname -a
```

SSH and serial use the same [local prompt presentation](../reference/cli.md#serial).
Custom prompts and received key echo are displayed even without a newline. This does not enable
local echo: passwords and other input hidden by the remote terminal remain hidden.

The output depends on the remote system. In a second terminal, join the same Session:

```bash
channelterm attach SSH-1
channelterm list --transport ssh
```

Run `list` before attaching or from a third terminal. Both clients see the same retained terminal
bytes and future output. Writes are serialized by the existing Session, but this does not
coordinate concurrent commands or remote shell state.

The foreground `ssh` terminal controls the remote PTY size. Initial dimensions come from its
output terminal, or its input terminal when output is redirected, with an 80-by-24 fallback when
size querying is unavailable. `--cols` and `--rows` override the initial dimensions; after the
owner's window changes, both dimensions follow the local terminal. Use `--term` for terminal type.
Secondary `attach` windows share output but never resize the remote PTY, even if they are larger
or smaller. Electron offers **Use this view for remote size** to explicitly take size control,
including from the CLI creator. The previous CLI watcher stops on its next size notification;
input and Host lifetime are unchanged. **Release size control** leaves the last remote dimensions
in place, with no automatic successor. With no local terminal and no explicit takeover, dimensions
stay fixed. A CLI secondary attachment has no takeover shortcut.

Linux/macOS detect changes through `SIGWINCH`; Windows queries the visible console window every
250 ms. Resizing the owner from 36 rows by 100 columns to 43 by 132 should make remote `stty size`
print `43 132`. Vim and htop can redraw on the same running shell without reconnecting. Adjust
only the owner's window when checking this behavior; differently sized attachments may wrap or
clip the shared full-screen output. See the [CLI reference](../reference/cli.md#ssh) for precise
size validation and shutdown behavior.

The default setup timeout is ten seconds; `--timeout 30s` covers dialing, authentication, PTY,
and shell network requests only. Time answering trust/password prompts does not consume this
budget. Cancellation remains active while waiting for input.

For connections where network loss must be detected promptly, enable explicit limits:

```bash
channelterm ssh user@192.168.1.50 --keepalive-interval 10s --keepalive-count 3 --write-timeout 15s
```

An unanswered probe closes the connection after its 30-second response window; the first probe
starts ten seconds after setup. A shell write or resize taking more than 15 seconds also closes
the connection, including when the remote process stops consuming input. Both features are off
by default. No input is replayed, and reconnection still requires a new command.

## Host lifetime and other listeners

The default Host listens only on `127.0.0.1:37099/mcp` and requires ChannelTerm Bearer
authentication. Its foreground owner uses a separate local management credential. The retired
shared token is rejected; independent AI credentials require an explicit write grant. See the
[HTTP migration workflow](http-authentication-migration.md). SSH private keys stay in the
opening process and never enter Session metadata.

To keep several shells and serial devices on one MCP endpoint, start a separate HTTP Host with Session retention
and run each interactive command in its own terminal:

```powershell
channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s
channelterm ssh user@192.168.1.50 --shared
channelterm ssh user@192.168.1.51 --shared
channelterm serial COM3
channelterm list
```

`--shared` uses an existing local Host (default port 37099). If the first shell was
opened with plain `channelterm ssh`, subsequent shells can also use `--shared`
while the first command runs. Exiting the owning command closes every Session on that
Host. With the retention settings above, you can leave the last shared attachment with
`Ctrl+] q Enter` and reattach to the same shell using the printed Session ID while the Host and
SSH connection are running. With default settings the Host closes the Session on the last
normal departure if no other client or task uses it. See [Shared Sessions](shared-session.md#choose-what-stays-open-after-you-leave).
For password login with identities configured, use `--ask-password`. Use
`--ask-passphrase` for an encrypted key. Both prompts require an interactive terminal.
Unknown keys prompt there for explicit trust. Pipes require an existing trusted key and identity.

Use `ssh USER@HOST --endpoint http://127.0.0.1:37100/mcp` to select another trusted
local Host. Plain `ssh` still requires a free listener. To own a *separate* Host:

```bash
channelterm ssh user@192.168.1.50 --listen 127.0.0.1:37100
channelterm attach SSH-1 --endpoint http://127.0.0.1:37100/mcp
channelterm list --transport ssh --endpoint http://127.0.0.1:37100/mcp
```

Run these commands in separate terminals. Session references are local to a Host; different Hosts
can each have `SSH-1`. A ready, idle Host/shell can remain silent until input or remote output arrives;
the printed endpoint plus a successful `list` confirms readiness.

Ctrl+C cancels initial connection setup. Once attached, it is sent to the remote PTY. Use `Ctrl+] q Enter`
to exit locally. Input EOF also closes the owning `ssh` command. In that terminal, exit closes the Host and all its Sessions; in another
`attach` terminal it detaches only that client. Remote shell exit/disconnection ends the Session,
causes an existing read-path diagnostic, and restores local terminal mode. Stopping the owner does
not leave a background SSH connection.

## Diagnostics and verification

If connection fails, record the exact error, `channelterm version`, SSH host and port, username,
key/trust-file paths (never their secret contents), and whether the error occurred before or after
the `SSH Session` status. Verify reachability and authentication with your existing SSH client.
An unknown or changed host key requires fingerprint verification before updating trust; it is not
fixed by disabling checks. An occupied sharing port is independent of the remote SSH port.

For a size mismatch, record the client OS/terminal, whether the resized window is the owning
`ssh` command or a secondary `attach`, any initial dimension flags, and both local and remote
`stty size` results on Linux/macOS. On Windows, record the visible console rows/columns instead.
Include the failing real-server test output when available; do not include private keys or tokens.

Automated tests use generated keys and loopback SSH servers, check rejected keys/PTY/shell requests,
cancel every setup stage, interrupt blocked I/O on close, and connect multiple Session clients.
They also cover server EOF, TCP reset, a silent network blackhole, explicit reconnection, blocked
output/event readers, owner input EOF, and worker cleanup after repeated connection lifetimes.

## Test this machine against itself

Linux and WSL2 can run both sides on `127.0.0.1`. With Go, Python 3, OpenSSH server/client tools,
Vim, and htop available, run as your regular user from the repository root:

```bash
bash scripts/test-ssh-local.sh
```

The script creates private temporary keys, a trust file derived from its own host public key,
and a dedicated loopback server on an available port. It does not modify your SSH configuration,
authorized keys, or system service. It runs the CLI in real Linux PTYs, uses a clean interactive
Bash shell, disables shell history, and removes the test server and temporary keys on exit.
Its test-only server disables directory-mode checking to allow credentials under a temporary
path; public-key authentication and ChannelTerm's host-key verification remain enabled.
See [building and testing](../development/building-and-testing.md#local-openssh-integration-tests)
for prerequisite overrides and the explicit test opt-in.

The automated real-server checks require matching initial and changed PTY dimensions, successive
and rapid owner changes, unchanged dimensions after secondary-window changes, Vim's own updated
`lines`/`columns` and edit/save, and htop redraw at the new height. They also exercise shell startup,
htop screen entry/exit, Ctrl+C, owner and observer termination, termios restoration, a server
connection process terminating, explicit reconnection, and a local relay dropping SSH packets.
They do not provide visual certification of every terminal emulator or interactive application.

## Current validation limits and recovery

- **Closure is delivered through the read path.** Pending output/event readers terminate when
  the owner or remote connection ends. There is no dedicated `SESSION_CLOSED` event or guarantee
  of a final structured notification before the Host stops. Secondary attachments report a read
  error and restore local terminal mode; normal remote shell exit currently uses that error path too.
- **Recovery is explicit.** A closed or reset connection is reaped by the existing Manager.
  Start `channelterm ssh` again to open a new shell and reattach to its printed reference.
  Commands, terminal state, and output cursors are not replayed into the new connection.
- **Silent network loss needs explicit limits.** `--timeout` bounds setup only. Without keepalive,
  a shell can wait until TCP reports failure or the owner exits. The owner processes local escapes
  independently of its ordered remote write worker: `Ctrl+] q Enter` closes the owned connection and joins
  that worker even when a write is blocked, without requiring `--write-timeout`. Exit discards queued,
  unsent input; it is never replayed. The queue holds at most 256 input batches (up to 4 KiB each);
  overflow reports an error and closes the connection. Use SFTP for bulk data rather than huge pastes.
  Heartbeat replies alone do not mean the remote shell is consuming input. Ordinary secondary
  attachments retain their existing synchronous write behavior and cannot close the owner's Session.
- **Worker checks have a defined boundary.** Repeated-close tests inspect SSH, Session, Manager,
  and CLI worker stacks after caller-owned test input is closed. An arbitrary blocked `io.Reader`
  cannot be cancelled by context alone; it may retain its input pump until its owner releases it.
  Exiting the CLI process releases that process's remaining input worker.

Localhost testing verifies real OpenSSH and Linux PTY behavior, including on WSL2. It does not
verify Windows/macOS native console behavior, a LAN firewall, NAT, physical link loss, or another
SSH server implementation. Repeat the shared-shell workflow with the real remote address for
those deployment boundaries.

## Unattended saved SSH connections

To keep a designated executor available between requests, run a separately launched HTTP Host under
a stable service account. Set `CHANNELTERM_HOST_CONFIG_DIR` and `CHANNELTERM_CHANNEL_CATALOG_DIR`
to separate, existing absolute directories. Use the actual `host_id` from that authentication domain
in place of `H-EXAMPLE`. Keep the same account, directories and identity on restart.

```sh
channelterm mcp --transport http --executor-id H-EXAMPLE --idle-session-timeout=0s --idle-exit-timeout=0s
```

This example keeps both idle Sessions and the idle Host alive until explicitly released or stopped.
To reclaim idle Sessions while keeping the listener available, set a finite Session timeout and
keep the exit timeout at zero. The service manager is responsible for launching the process at boot
or after a crash. Startup alone initiates no SSH login. [Identity, directory and trust requirements](../reference/configuration.md#ssh-login-delegation).

Use a dedicated key and verify the board and client public key fingerprints. A manager publishes a login grant with `channel set-login`. The authenticated Agent can request `channel_connect` with the saved Channel ID alone; ChannelTerm also provides `channelterm channel connect CHANNEL_ID` and **Connect Saved SSH Channel** for an eligible Agent in Electron. The Host verifies the grant and pinned peer. For unattended work after restart, the designated Host must be running and reachable, with a persistent login delegation and separate business grants for the Agent’s current credential issuance. Each Agent activates its own permissions on a verified registration. Independent authorized SSH file tasks then use ordinary business arguments. Terminal writes and managed commands have their own control requirements. Inspect or revoke grants through `channelterm grants` or **Channel permissions**. [Configuration and example policy](../reference/cli.md#saved-channels).

The foreground SSH Host uses the local saved Channel catalog. From **Current Connection**, enter `c` and choose **Bind existing**. A saved SSH endpoint becomes a binding candidate only after its independent pin matches the live server key. Once bound, enter `n` or `n=NAME` directly on **Current Connection** to rename that Channel. The menu cannot enroll a pin. Secondary attachments identify an owner-managed Host as temporary.
