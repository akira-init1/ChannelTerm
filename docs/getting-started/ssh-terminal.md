# SSH Terminal

With [multiple Hosts](mcp-server.md#register-more-than-one-local-host), carry the selected MCP
connection and opaque Session ID across tools. Confirm the Host URL for CLI commands.
A saved binding can be visible to several Hosts.

By default, `channelterm ssh` opens or reuses an interactive shell on the shared local Host.
Use `channelterm ssh user@host.example --private` to keep the shell in this window only.
For dedicated SFTP or legacy SCP operations,
use the [file-transfer workflow](file-transfer.md#sftp-and-scp-over-ssh); those connections do not share
the terminal Session or insert protocol bytes into its history. Arbitrary SSH exec is not exposed.

To debug a Linux C/C++ program, run GDB interactively in this shared shell or use an independent
native SSH/TCP connection to gdbserver. See the [GDB workflow](gdb-debugging.md#debug-a-linux-server-over-ssh-or-tcp)
for prerequisites, examples, and cleanup. ChannelTerm's external RSP bridge accepts serial Sessions
only; it does not provide SSH forwarding.

## Prerequisites

Use a running SSH server on Linux, WSL2, or another SSH-capable host, its actual reachable address
and SSH port, a valid username, and either a login password or an authorized private
key. Run `channelterm setup key` and copy its public output to the board account's
`~/.ssh/authorized_keys` (or its SSH server's configured authorized-keys file).
For a board with its own key, use `channelterm setup key --name vendor_key --import PATH` and
`channelterm ssh key bind vendor_key user@board.example -p 2222`. Other boards use the default key.
When no default or binding exists, the local terminal can prompt for a password. If a key is rejected and the server offers
password authentication, it also prompts. Passwords are not echoed or saved. Existing invalid or
malformed keys still produce an error. Encrypted keys prompt for a passphrase after host verification;
it is hidden, never saved, and allows up to three attempts. Repeat `--identity PATH` (or `-i PATH`)
to supply an ordered list instead of default discovery. A missing or invalid selected key fails;
server rejection of a valid key proceeds to the next candidate. It does not use ssh-agent, keyboard-interactive
authentication, or `~/.ssh/config`.

On first connection, verify the displayed server fingerprint through a trusted source, then enter
`yes` to save its public key in `ssh/known_hosts` in the [ChannelTerm configuration directory](../reference/configuration.md#paths).
A server previously trusted only by OpenSSH needs verification on first use in ChannelTerm.
After a board is reflashed, the terminal can show the stored and new fingerprints. Verify the new
fingerprint through the board's serial console or another trusted source. Enter `yes` to replace
the record for that address and port and continue, or `no` to keep the old record and disconnect. Never trust the result of a network scan alone.
Use `--known-hosts PATH` for a separate trust database; nondefault ports use OpenSSH's
`[host]:port` entry form. No host-key verification bypass is provided.
If a server offers both a raw key and a certificate, first-use confirmation can use its raw key
when no matching CA is trusted. A certificate-only server requires a trusted CA in `known_hosts`;
see the [host-trust rules](../reference/cli.md#ssh).

Prompts require a real terminal on stdin. Piped/scripted connections require an authorized key
and an already-trusted server. Cancel a prompt with Ctrl+C, Ctrl+D, or Ctrl+Z. The original console
mode is restored on success and failure. Authentication allows up to three password attempts,
subject to the server's own limits. Connection profiles and remembered passwords are not added.

## Open and share a shell

To open a shared shell:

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

The output depends on the remote system. To join in a second terminal, copy the command after
`Attach:` from the first window. For example, if the default Host assigned `SSH-2`:

```bash
channelterm ssh list
channelterm attach SSH-2 --endpoint http://127.0.0.1:37099/mcp
```

Run `ssh list` or just `ssh` before attaching. Use the reference on an `Open` row.
A `Saved` row shows a configured login destination, which may be offline. The key column
describes the next login. For other Hosts, use `list --transport ssh --long --endpoint URL`.
Both clients see the same retained terminal
bytes and future output. Writes are serialized by the existing Session, but this does not
coordinate concurrent commands or remote shell state.

On a compatible terminal the bottom row shows `SSH-1  root@192.0.2.8:22`. Add
`--label imx6ull` when opening a new Session to show `imx6ull  SSH-1 | root@192.0.2.8:22`.
Reattaching shows the current label. The bar does not run `hostname`.
Press `Ctrl+] s` to [review the connection](../reference/cli.md#reviewing-a-connection).
If prompted at `Alias>`, type `lab` and press Enter. Check the destination and
encoding, then press Enter to save a new alias or `y` to replace a different profile.
To change only the live name, use `Ctrl+]`, type `n=lab` and press Enter.
Press `Esc` to return. Next time, `cterm ssh lab` uses the saved account, host and port.
Login still requires the usual host verification and authentication.
For a shell using a different character set, press `Ctrl+] e` to choose a
[window encoding](../reference/cli.md#window-encoding). Use `s` to save it
with the alias. This leaves the remote shell's locale unchanged.
Automatic sizing reserves the bar and a blank row above it when space permits.
The foreground `ssh` terminal controls the remote PTY size. Initial dimensions come from its
output terminal, or its input terminal when output is redirected, with an 80-by-24 fallback when
size querying is unavailable. `--cols` and `--rows` override the initial dimensions; after the
owner's window changes, both dimensions follow the local terminal. Use `--term` for terminal type.
Secondary `attach` windows share output but never resize the remote PTY, even if they are larger
or smaller. There is no size-control handoff. With no local terminal, dimensions stay fixed.

Linux/macOS detect changes through `SIGWINCH`; Windows queries the visible console window every
250 ms. Resizing the owner from 36 rows by 100 columns to 43 by 132 should make remote `stty size`
print `41 132` with the bar and gap visible. Vim and htop can redraw on the same running shell without reconnecting. Adjust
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

All default shared shells use `http://127.0.0.1:37099/mcp` alongside serial Sessions. A local CLI
can start the Host or join the one already running. By default, leaving the last window
[disconnects SSH immediately](../reference/cli.md#local-host-management) on an
on-demand Host. To keep the shell for an Agent, open the menu with `Ctrl+]`,
turn on Keep with `k` and press `q`. Use `channelterm close SSH-1` to end one shared shell or `channelterm mcp --stop` to end
the selected Host and its Sessions. Use `--endpoint 37999` to select a specific Host. A private shell closes when its own window exits.

To join a second Host, first run `channelterm mcp --transport http --listen 127.0.0.1:37999`
in one terminal. In another terminal, run:

```sh
channelterm ssh root@board.example -p 2222 --endpoint 37999
```

Here 2222 belongs to the board and 37999 belongs to ChannelTerm on this computer.
`--endpoint 127.0.0.1:37999` selects the same Host without changing the board port.
A bare or omitted `--endpoint` selects the configured Host, initially on 37099.
MCP clients can discover saved and shared
targets with [`terminal_list_ssh_targets`](../reference/mcp-tools.md#terminal_list_ssh_targets).

On the authenticated loopback HTTP Host, MCP clients can also call [`terminal_open_ssh`](../reference/mcp-tools.md#terminal_open_ssh)
with a username, host and optional SSH port. The Host needs a usable local key and a trusted server
fingerprint. If a password, key passphrase or trust decision is needed, open the shared shell in a
local terminal using the command in the error. Preserve its explicit `--endpoint`, including 37099.
Keep the window open through the retry on the original Host, or enable temporary Keep before
detaching. Enter credentials only in the local authentication prompts. Once connected, even
hidden shell input can appear in [shared activity](../reference/mcp-tools.md#terminal_read_activity).
Shared and private shells use the same ChannelTerm `ssh/known_hosts` by default.

If a different program occupies `37099`, startup reports an error. To **deliberately** run a separate
foreground Host on another loopback port, specify its address explicitly:

```bash
channelterm ssh user@192.168.1.50 --listen 127.0.0.1:37100
channelterm attach SSH-1 --endpoint http://127.0.0.1:37100/mcp
channelterm list --transport ssh --endpoint http://127.0.0.1:37100/mcp
```

Run these commands in separate terminals. Session references are local to a Host; different Hosts
can each have `SSH-1`. A ready, idle Host/shell can remain silent until input or remote output arrives;
the printed endpoint plus a successful `list` confirms readiness.

Ctrl+C cancels initial setup. Once attached, it is sent to the remote PTY. `Ctrl+] q` detaches
from the default shared Host. With a separate `--listen` address, exiting the creating SSH command
also closes that dedicated Host. Exiting the shell on the board ends that SSH Session for everyone.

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
  the Host or remote connection ends. There is no dedicated `SESSION_CLOSED` event or guarantee
  of a final structured notification before the Host stops. Secondary attachments report a read
  error and restore local terminal mode; normal remote shell exit currently uses that error path too.
- **Recovery is explicit.** A closed or reset connection is reaped by the existing Manager.
  Start `channelterm ssh` again to open a new shell and reattach to its printed reference.
  Commands, terminal state, and output cursors are not replayed into the new connection.
- **Silent network loss needs explicit limits.** `--timeout` bounds setup only. Without keepalive,
  a shell can wait until TCP reports failure or the Session closes. A dedicated foreground Host
  (`--listen` on a separate port) closes its connection on local quit, including during blocked writes.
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
