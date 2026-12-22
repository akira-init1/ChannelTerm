[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**Debug your board with AI. Stay in the same terminal.**

ChannelTerm lets you and your AI client share a live serial or SSH terminal. Read the same device output, follow AI terminal commands, and take turns operating the board. It runs on Windows, Linux, and macOS and connects external AI clients through MCP.

[Demos](#demos) · [Install and uninstall](#install-and-uninstall) · [Quick start](#quick-start) · [⭐ Connect an AI client](#ai-client) · [Debug multiple boards on one Host](#debug-multiple-boards-on-one-host) · [Isolate sessions with separate Hosts](#isolate-sessions-with-separate-hosts) · [File transfer](#file-transfer) · [Remote debugging with GDB](#remote-debugging-with-gdb)

<a id="demos"></a>

## Sharing a terminal with AI

Both demos replay sample data in native terminals. The `AI` block marks commands sent by the AI. You type at the shell prompt.

### From serial to SSH · Windows Terminal × Jetson Nano

1. Connect to `COM4`. The AI checks the CPU architecture with `uname -m`, then you run `hostname`.
2. Press `Ctrl+]` and then `q` to detach. After `Detached.`, connect to the same board over SSH from PowerShell.
3. The AI checks `eth0`, then you look up its IPv4 address. The footer changes from `SER-1` to `SSH-1`.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="From serial to SSH · Windows Terminal × Jetson Nano"></a>
</p>

### Diagnosing a camera driver · VS Code × i.MX 95

1. Upload the diagnostic script `probe.sh` over serial.
2. The AI runs the script and finds that the IMX219 chip ID could not be read. It checks the driver binding. The command prints `unbound`.
3. Download `probe.log`. Each transfer shows `MATCH` when the local and remote SHA-256 digests agree.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="Diagnosing a camera driver · VS Code × i.MX 95"></a>
</p>

<details>
<summary>How the AI block and shell history work</summary>

The output depends on the device. The CLI builds the local `AI` block from Session events.
It adds nothing to the device's byte stream or the stored terminal output.

At an idle Bash prompt, `terminal_exec` keeps the AI command out of that shell's history.
For raw keystrokes and interactive programs, `terminal_write` preserves the device's usual
echo and history behavior.

</details>

## Key features

| Task | What you can do |
| --- | --- |
| [Linux debugging](#remote-debugging-with-gdb) | Use managed GDB, a serial bridge or GDB over the network. |
| [Kernel diagnosis](#ai-client) | Use [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) to investigate boot failures, driver errors and kernel crashes. |
| [File transfer](#file-transfer) | Verify serial transfers with SHA-256 or use a dedicated SFTP/SCP connection. |
| [Multiple boards](#isolate-sessions-with-separate-hosts) | Assign each board its own local MCP Host and select targets across Hosts with one set of [Skills](#how-the-ai-selects-a-device). |

For short boot windows, let the Host interrupt U-Boot and verify the prompt. Export a diagnostic ZIP with optional raw bytes when investigating failures. [U-Boot and diagnostic workflow](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## Install and uninstall

### Supported platforms

| Platform | Minimum version | Architecture |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | Kernel 3.2 | `amd64` |
| Linux | Kernel 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

These [minimum versions](docs/development/building-and-testing.md#minimum-host-os-versions) apply to the computer running a ChannelTerm binary built with Go 1.26.x. The board can run a different OS.

### Download

Download the archive for your system from [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest). In the filename, `<version>` omits the leading `v` and `<arch>` is `amd64` or `arm64`.

| Platform | Release archive |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

Verify the archive against `SHA256SUMS` from the same release, then extract it.

### Install

Run the command for your system in the extracted directory. You can use the executable as supplied, without installing Go.

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

Open a new terminal and run `cterm version`. The installer adds both `channelterm` and its short form `cterm` for your account.

[Build from source](docs/getting-started/build.md) · [Installation options](docs/reference/cli.md#install-and-uninstall)

### Uninstall

Remove the installed commands and the PATH entry added by the installer. Your data stays in place.

```bash
cterm uninstall
```

To also delete the default configuration, device state and local HTTP token, run the following command and confirm. SSH keys and AI client registrations are preserved.

```bash
cterm uninstall --purge
```

## Quick start

Choose a serial or SSH connection. Connecting starts the default local Host if needed.

| Command | What you’ll see in the terminal |
| --- | --- |
| `cterm serial list` | Detected serial ports and saved profiles |
| `cterm ssh list` | Active SSH sessions and saved targets |
| `cterm list` | Local devices, saved profiles and active sessions |

### Serial

Use the port for your system and the board’s baud rate. Run one command to save the name `imx6ull`.

| OS | Command |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

Press `Ctrl+] q` to detach. Run `cterm serial` to see detected ports and saved profiles, then `cterm serial imx6ull` to rejoin or reconnect. Add `--private` to open a free port without sharing it.

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

Replace the account and address. SSH defaults to port `22`. Use `-p 2222` for a different port. Verify the server fingerprint before accepting a new or changed key. Enter passwords only in the terminal.

```bash
cterm ssh root@192.0.2.8
```

On compatible terminals, output scrolls above a fixed footer.

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

Use `--label imx6ull` to display a name before the Session reference. To reuse the SSH destination, press `Ctrl+] s` and save it as `imx6ull`. Next time, run `cterm ssh imx6ull`.

For a private shell, run `cterm ssh root@192.0.2.8 --private`. Other clients cannot join it.

### Leave a Session open or release it

Press `Ctrl+]` to open the menu, then `q` to detach.

**Handing the connection to an Agent?** Press `Ctrl+]`, use `k` to turn `Keep: On`, then press `q`. To return, run `cterm list -i`, select the Session with ↑↓ and press Enter. In the list, `k` toggles Keep, `x` asks before closing for everyone and `q` quits the list.

| Goal | Command |
| --- | --- |
| See what is keeping the current Host running | `cterm mcp status` or `cterm mcp status --watch` |
| Check settings for the next Host | `cterm mcp config show` |
| Keep one Session or remove its protection | `cterm keep SER-1` or `cterm unkeep SER-1` |
| Allow 30 seconds to reattach | `cterm mcp config set idle-timeout 30` |
| Agent-opened Sessions on any on-demand Host before a terminal joins (default 300 seconds) | `cterm mcp config set agent-idle-timeout 300` |
| Always keep detached Sessions | `cterm mcp config set keep-detached true` |
| Restore automatic cleanup after detach (default) | `cterm mcp config set keep-detached false` |
| Reset the idle delay to 0 seconds (default) | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** After the last window detaches, the Host and Session keep running. The serial port stays in use or the SSH connection stays open.
- **v0.6.0** By default, leaving the last window releases the port or disconnects SSH immediately. An empty on-demand Host exits. During active work, `Ctrl+] q` offers `q` to disconnect, `k` to keep and detach, or `Esc` to cancel. Closing the window directly skips the warning and can interrupt work unless Keep is on.

`idle-timeout` sets the delay in seconds after a Session becomes idle. `0` (default) closes it immediately. `30` gives you 30 seconds to reattach. Settings apply to the next Host. Hosts started manually or at login or boot stay running.

[Session controls (`cterm list --interactive`)](docs/reference/cli.md#list) · [Cleanup settings](docs/reference/configuration.md#automatic-host-lifetime)

### Join from another terminal

Use the references shown by `cterm list` or copy the printed `Attach:` command. The examples below are alternatives.

```bash
cterm attach SER-1
cterm attach SSH-1
```

**Terminal shortcuts outside transfers and debugging**

```text
Ctrl+C      Send 0x03 to the remote terminal
Ctrl+]      Open the terminal menu
Ctrl+] b    Apply the baud rate on confirmation without saving it
Ctrl+] e    Choose this window's text encoding
Ctrl+] n    Rename the live Session only
Ctrl+] s    Review and save this connection to config.toml
Ctrl+] k    Toggle temporary Keep
Ctrl+] x    Review close for everyone
Ctrl+] q    Detach this window
Ctrl+] ?    Show local escape help
```

To save an unnamed connection, press `Ctrl+] s`, type `imx6ull` at `Alias>` and press Enter to review. Press Enter again to save or Esc to cancel. `Modified` means the current settings differ from the saved profile. Review the changes and press `y` to update it. [Serial menu example](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

For profile updates and shared baud changes, `y` confirms and Esc cancels. Enter keeps the review open. `Unavailable` means the profile could not be verified.

### Running the Host in the background or at startup

| Mode | When to use it | How to start |
| --- | --- | --- |
| On demand (default) | Occasional debugging with automatic idle exit | Connect over serial or SSH |
| Background | Let an Agent connect even after you close the terminal | If the Host is offline, run `cterm mcp start` |
| At login | Start automatically whenever you sign in | `cterm mcp autostart enable` |
| At boot | Run unattended before anyone signs in | `cterm mcp autostart enable --boot` |

Use `cterm mcp status` to check the running Host and `cterm mcp stop` to stop it and all its Sessions.

Run `cterm install` first, then choose one startup mode. Replace `enable` with `status` to check the setting or `disable` to turn it off. [Boot startup requires administrator privileges](docs/reference/cli.md#host-autostart).

<a id="ai-client"></a>

## ⭐ Connect an AI client

```bash
cterm init --mcp
```

Press Enter to select HTTP, then reload the detected clients (Codex, Claude Code, OpenCode or Zoo Code). Keep the generated configuration private. Registration neither starts a Host nor installs Skills.

Choose `3` for shared stdio. If the Host is offline, ask the Agent to call `host_start` and approve that one launch in your client. If the client cannot prompt, run `cterm mcp start` locally.

[Install the Skills](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill) you need once per client, even when it connects to several Hosts.

| Skill | Task |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | Diagnose a shared serial console |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | Find an SSH target and open or reuse its shell |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | Transfer and verify files with the CLI |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | Choose a GDB setup and debug a Linux program |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Diagnose Linux boot failures, driver issues and kernel crashes |

The default HTTP Host listens on `127.0.0.1:37099` and requires a token. Use TLS and restrict access for [LAN connections](docs/getting-started/mcp-server.md#listen-on-a-lan).

If the client reports [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401), check the selected MCP endpoint and Bearer token.

## Debug multiple boards on one Host

One Host manages five independent sessions across four devices. You and the AI can share `SSH-1` while keeping Device A’s serial console (`SER-1`) open.

```mermaid
%%{init: {'flowchart': {'wrappingWidth': 320}}}%%
flowchart LR
    A["Device A"]
    B["Device B"]
    C["Device C"]
    D["Device D"]

    A1["Serial (COM4 | /dev/ttyUSB0)"]
    A2["SSH (192.168.1.50:22)"]
    B1["Serial (COM5 | /dev/ttyUSB1)"]
    C1["SSH (192.168.1.51:22)"]
    D1["SSH (192.168.1.52:2222)"]

    subgraph Host["ChannelTerm Session Host"]
        S1["SER-1"]
        S2["SSH-1"]
        S3["SER-2"]
        S4["SSH-2"]
        S5["SSH-3"]
        M["Session Manager"]
    end

    A <--> A1 <--> S1
    A <--> A2 <--> S2
    B <--> B1 <--> S3
    C <--> C1 <--> S4
    D <--> D1 <--> S5

    S1 <--> M
    S2 <--> M
    S3 <--> M
    S4 <--> M
    S5 <--> M

    M <--> H["Human Terminal"]
    M <--> AI["AI / MCP Client"]
```

Each client reads independently, so an AI reader does not consume the output you are watching. ChannelTerm displays AI terminal writes in your attachment; external debugger output has its own [visibility rules](#remote-debugging-with-gdb).

## Isolate sessions with separate Hosts

One Host is enough to debug several boards at once. To keep each project’s sessions separate, run a local MCP Host on a different port for each project. These Hosts can still share configuration and credentials. Separate ports alone do not restrict access.

```mermaid
%%{init: {'flowchart': {'wrappingWidth': 320}}}%%
flowchart LR
    subgraph A["Host A · 127.0.0.1:37099"]
        AS["SER-1 (COM8)"]
        AH["SSH-1 (192.0.2.8:22)"]
    end
    subgraph B["Host B · 127.0.0.1:37999"]
        BS["SER-1 (COM9)"]
        BH["SSH-1 (board-b.example:22)"]
    end
    AI["AI / MCP Client"] <--> RA["channelterm"] <--> A
    AI <--> RB["channelterm_rk3588"] <--> B
```

Keep board A on the default Host at `37099`. For board B, run each line in a separate terminal. Leave the first command running and replace `COM9` and `board-b.example` with your board’s details.

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` starts B’s Host. `--endpoint 37999` selects it at `http://127.0.0.1:37999/mcp`. `-p` sets the board’s SSH port.

If A is already registered as `channelterm`, add only B over HTTP and reload the client. [Named registrations](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### How the AI selects a device

The Skills guide the AI to check the device and connection type before reading output. A registration name or a saved alias alone cannot identify a live session.

| Request or event | Expected response |
| --- | --- |
| Read the `rk3588` serial console | Match the alias to `COM9` and read only B’s verified session. |
| Read `SER-1` | Ask which Host to use before reading either session. |
| Use SSH with only a serial alias | Ask for the SSH destination. Leave other shells untouched. |
| Host B goes offline | Stop and recheck B when it returns. Keep A untouched. |

### Close a session or stop a Host

Use the actual references from `list`. With two `SER-1` sessions, run the first command and enter `q` to cancel. The second command closes only B’s serial session for everyone.

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

In `cterm mcp --stop`, select `127.0.0.1:37999`, review the remaining sessions and confirm. Alternatively use `cterm mcp --stop --endpoint 37999` directly. A stays online.

Discovery covers manageable local Hosts only. Sessions, references and history are separate. The same account can share tokens, keys and configuration. Ports alone do not enforce device permissions. [Local Host management](docs/reference/cli.md#local-host-management)

## SSH keys

### Default key

Run `cterm setup key` to create your board login key and print its public key. Add the public key to the board account’s `~/.ssh/authorized_keys` once. SSH, SFTP, SCP and MCP can then use it. Run the same command to see the public key again.

ChannelTerm keeps key files in `ssh/identities/` under its [configuration directory](docs/reference/configuration.md#paths). On Windows this is `%APPDATA%\channelterm\ssh\identities\`.

The default private key is `ChannelTerm_ed25519` and its public key is `ChannelTerm_ed25519.pub`. No `config.toml` entry is required. Copy only the public key to the board.

### Import an existing key (optional)

If the board already accepts another key, replace the example Windows path and `board.example` below. `--import` copies the key into `ssh/identities/` as `vendor_key` and leaves the source file intact. `cterm ssh key bind` records only the key name for that account, host and port in `config.toml`.

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### Key selection for new logins

An explicit `-i PATH` takes precedence over a matching binding. With neither, ChannelTerm uses the default key. If the default key is absent, the local terminal can prompt for a password when the server allows it. A missing bound key causes an error.

`cterm ssh list` shows active targets, saved aliases, key bindings and the key for the next login. [SSH login and trust](docs/getting-started/ssh-terminal.md)

## File transfer

### Serial · SER-1

In a shared serial terminal, press `Ctrl+] f` for the transfer menu or run these commands in another window.

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

Transfers require an idle Linux shell with the utilities listed in the [file-transfer workflow](docs/getting-started/file-transfer.md). They verify SHA-256 and select a new name instead of overwriting an existing destination. During a transfer, `Ctrl+C` in a shared attachment asks for cancellation; other writers remain blocked until cleanup releases the lease.

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

These commands use the same key/password authentication and host verification as SSH, with a
dedicated connection independent of terminal Sessions. Replacing existing files requires
`--overwrite`. See [file transfer](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)
for directory semantics, cancellation, and protocol limits.

## Remote debugging with GDB

Choose how the debugger reaches your Linux program. Each path needs tools and symbols compatible with the target.

| Path | GDB connection | Console / Session during debugging |
| --- | --- | --- |
| [Serial bridge](#serial-gdb-bridge-windows--wsl2) | Workstation GDB → ChannelTerm → board serial port; Windows + WSL2 example below | Reserved for GDB until restored |
| [Serial console + TCP](#shared-serial-console--gdb-over-ethernet) | Workstation GDB → board network interface; WSL2, Linux, Windows, or macOS with compatible GDB | Available for independent shell/log work |
| [Managed GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP tools control GDB; Host, shell, tools, and ELF must share one native Linux environment | The selected Session is reserved during debugging |

### Serial GDB bridge: Windows + WSL2

```mermaid
flowchart LR
    AI["AI client"]
    Human["Human terminal"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM port"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["Target-compatible GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux board / gdbserver"]
    AI -->|"MCP: prepare and manage"| Host
    AI -->|"Process tool: GDB commands"| GDB
    Human ---|"attach / AI reports"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"Serial RSP"| Board
```

[Prepare the serial bridge](docs/getting-started/gdb-debugging.md#prepare-and-open) · [Connect GDB from WSL2](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

For this serial bridge, AI can publish actual commands and observations through `debug_bridge_report` so you can follow them in the attached terminal. Entries are labelled AI reports, not a complete automatic GDB transcript.

### Shared serial console + GDB over Ethernet

```mermaid
flowchart LR
    AI["AI client"]
    Human["Human terminal"]
    Host["ChannelTerm Host"]
    GDB["Workstation GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux board"]
        Console["Serial shell / logs"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"Process tool: GDB commands"| GDB
    Host <-->|"Serial"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

[Connect over TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

This TCP path uses gdbserver directly, without `rsp-client` or `debug_bridge_*`. Human and AI see the shared serial activity; external GDB commands/results remain in the debugger's own output and are not automatically mirrored into the serial attachment.

## How It Works

Session references such as `SER-1` belong to the Host that issued them. Stopping the Host closes its sessions. [architecture overview](docs/architecture/overview.md)

Readers have independent cursors. Raw writes are serialized but do not coordinate shell commands; application leases temporarily block other writers during command execution, transfers, and debugging. See [shared Sessions](docs/getting-started/shared-session.md) for ownership and concurrency.

## Configuration

`config.toml` stores serial profiles, connection policy, SSH aliases and key bindings. When you save a connection, ChannelTerm remembers [this window’s encoding](docs/reference/configuration.md#connection-aliases) separately for each serial or SSH alias. The configuration file does not store SSH passwords.

The example below selects a managed key by account, host and port. The binding stores only the key name.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` tracks device identity. Keep `http-auth-token` private. [Serial profiles](docs/getting-started/serial-profiles.md) · [Configuration and paths](docs/reference/configuration.md)

## Documentation

- [Documentation index](docs/README.md)
- [Serial terminal workflow](docs/getting-started/serial-terminal.md)
- [SSH shell workflow](docs/getting-started/ssh-terminal.md)
- [Shared Session workflow](docs/getting-started/shared-session.md)
- [File-transfer workflow](docs/getting-started/file-transfer.md)
- [MCP server workflow](docs/getting-started/mcp-server.md)
- [GDB debugging workflow](docs/getting-started/gdb-debugging.md)
- [CLI reference](docs/reference/cli.md)
- [MCP tool reference](docs/reference/mcp-tools.md)
- [Identifiers and references](docs/reference/identifiers.md)
- [Architecture overview](docs/architecture/overview.md)

For exact command flags and defaults, the running program's `--help` output is authoritative.

## Roadmap

Serial and SSH PTY shells are implemented Transports; dedicated SFTP and legacy SCP file clients are also available. Arbitrary SSH exec, Telnet, and stronger multi-writer coordination remain future directions rather than implemented features or release commitments.

ChannelTerm does not currently implement JTAG/OpenOCD, virtual serial devices, a built-in AI, or multi-agent orchestration.

## License

ChannelTerm is licensed under the [Apache License 2.0](LICENSE).
