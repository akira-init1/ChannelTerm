[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**让 AI 帮你调试开发板，你始终在同一个终端里。**

ChannelTerm 让你和 AI 客户端共享真实的串口或 SSH 终端：读取同一份设备输出、看到 AI 的终端命令，并轮流操作开发板。支持 Windows、Linux 和 macOS，通过 MCP 接入外部 AI 客户端。

> 本文是简体中文入口。行为、参数和兼容性以英文 [README](README.md)、当前源码及
> `channelterm --help` 为准。

[演示](#demos) · [安装与卸载](#安装与卸载) · [快速开始](#快速开始) · [⭐ 接入 AI 客户端](#ai-client) · [多板同时调试（单 Host）](#多板同时调试单-host) · [多板隔离调试（多 Host）](#多板隔离调试多-host) · [文件传输](#文件传输) · [使用 GDB 远程调试](#使用-gdb-远程调试)

<a id="demos"></a>

## 人与 AI 共享终端

两段演示均在原生终端中回放示例数据。标有 `AI` 的命令由 AI 发出，你在提示符后输入自己的命令。

### 从串口切换到 SSH · Windows Terminal × Jetson Nano

1. 连接 `COM4`，AI 用 `uname -m` 查询处理器架构，你接着输入 `hostname` 查看主机名。
2. 按 `Ctrl+]` 再按 `q` 脱离串口会话。看到 `Detached.` 后，在同一个 PowerShell 窗口通过 SSH 连接这块板。
3. AI 检查网口 `eth0` 的状态，你接着查询 IPv4 地址。底栏中的会话编号从 `SER-1` 变为 `SSH-1`。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="从串口切换到 SSH · Windows Terminal × Jetson Nano"></a>
</p>

### 排查摄像头驱动异常 · VS Code × i.MX 95

1. 通过串口将诊断脚本 `probe.sh` 上传到开发板。
2. AI 运行脚本，发现 IMX219 芯片 ID 读取失败，再检查驱动绑定状态。命令输出 `unbound`，表示驱动尚未绑定。
3. 将 `probe.log` 下载到本机。上传和下载后各有一次 `MATCH`，表示该次传输两端文件的 SHA-256 一致。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="排查摄像头驱动异常 · VS Code × i.MX 95"></a>
</p>

<details>
<summary>AI 命令的显示方式和 shell 历史记录</summary>

实际输出取决于设备。CLI 根据会话事件在本地显示 `AI` 活动块。该活动块不会写入设备字节流或保存的终端输出。

在空闲的 Bash 提示符下，`terminal_exec` 不会把 AI 执行的命令写入当前 shell 的历史记录。发送原始按键或操作交互式程序时，`terminal_write` 会保留设备原有的回显和历史记录行为。

</details>

## 核心能力

| 任务 | 可以做什么 |
| --- | --- |
| [调试 Linux 程序](#使用-gdb-远程调试) | 使用托管 GDB、串口桥接或网口 GDB 调试程序。 |
| [内核诊断](#ai-client) | 通过 [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) 排查启动失败、驱动异常和内核崩溃。 |
| [文件传输](#文件传输) | 通过串口传输并校验 SHA-256，或使用独立的 SFTP/SCP 连接。 |
| [多板调试](#多板隔离调试多-host) | 为每块板分配独立的本地 MCP Host，用一套 [Skills](#ai-如何选择设备) 在多个 Host 之间选择目标设备。 |

对于短暂的启动窗口，可由 Host 打断 U-Boot 并确认提示符。排查失败时可导出诊断 ZIP，按需包含原始字节。[U-Boot 与诊断操作流程](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

## 安装与卸载

### 支持的平台

| 系统 | 最低版本 | 架构 |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | 内核 3.2 | `amd64` |
| Linux | 内核 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

上表列出用 Go 1.26.x 构建的 ChannelTerm 对本机系统的[最低要求](docs/development/building-and-testing.md#minimum-host-os-versions)。开发板可以运行其他系统。

### 下载

从 [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest) 下载对应系统的压缩包。文件名中的 `<version>` 是去掉开头 `v` 的版本号，`<arch>` 为 `amd64` 或 `arm64`。

| 系统 | 压缩包 |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

用同一版本的 `SHA256SUMS` 校验压缩包，然后解压。

### 安装

在解压目录中执行对应系统的安装命令，无需改名或安装 Go。

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

打开新终端，运行 `cterm version` 验证安装。当前用户可以使用 `channelterm` 或它的简写 `cterm`。

[从源码编译](docs/getting-started/build.md) · [安装选项](docs/reference/cli.md#install-and-uninstall)

### 卸载

卸载命令会移除已安装的命令和安装器添加的 PATH 项，保留用户数据。

```bash
cterm uninstall
```

如需同时删除默认配置、设备状态和本地 HTTP 令牌，请执行以下命令并确认。SSH 密钥文件和 AI 客户端中的注册项仍会保留。

```bash
cterm uninstall --purge
```

## 快速开始

选择串口或 SSH。连接时会按需启动本机默认 Host。

| 命令 | 在终端中查看 |
| --- | --- |
| `cterm serial list` | 检测到的串口和已保存的串口配置 |
| `cterm ssh list` | 在线 SSH 会话和已保存的目标 |
| `cterm list` | 本机设备、已保存的配置和当前会话 |

### 串口

按系统选择一条命令，替换实际串口和波特率。首次连接时将这组参数保存为 `imx6ull`。

| OS | 命令 |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

按 `Ctrl+] q` 离开当前窗口。运行 `cterm serial` 查看本机检测到的串口和已保存的别名，再用 `cterm serial imx6ull` 加入原会话或重新连接。要单独使用空闲串口，可加上 `--private`。

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

替换账号和地址。SSH 默认端口为 `22`，其他端口可用 `-p 2222` 指定。首次连接或服务器密钥变更时，请核对指纹再确认接受。密码只在终端中输入。

```bash
cterm ssh root@192.0.2.8
```

在兼容的终端中，输出在固定底栏上方滚动。

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

使用 `--label imx6ull` 可以在会话编号前显示别名。要用别名重连，按 `Ctrl+] s` 将这个 SSH 连接保存为 `imx6ull`，下次运行 `cterm ssh imx6ull` 即可。

只想自己使用时，运行 `cterm ssh root@192.0.2.8 --private`，其他客户端无法加入。

### 退出、保留和重新接入

按 `Ctrl+]` 打开菜单，再按 `q` 离开。

**想把连接留给 Agent？** 按 `Ctrl+]` 打开菜单，用 `k` 切换到 `Keep: On`，再按 `q`。回来后运行 `cterm list -i`，用 ↑↓ 选中会话，按 Enter 接入。列表里按 `k` 切换保留，按 `x` 再按 `y` 为所有人关闭会话，按 `q` 退出列表。

| 想做什么 | 操作 |
| --- | --- |
| 查看当前 Host 为什么还在运行 | `cterm mcp status` 或 `cterm mcp status --watch` |
| 查看下次启动的设置 | `cterm mcp config show` |
| 只保留当前会话，或取消保留 | `cterm keep SER-1` 或 `cterm unkeep SER-1` |
| 给自己留 30 秒重新接入 | `cterm mcp config set idle-timeout 30` |
| 按需启动的 Host 上，Agent 新开的会话在终端接入前默认空闲 300 秒回收 | `cterm mcp config set agent-idle-timeout 300` |
| 以后退出窗口时都保留连接 | `cterm mcp config set keep-detached true` |
| 恢复自动回收（默认） | `cterm mcp config set keep-detached false` |
| 空闲后立即回收（默认 0 秒） | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** 最后一个窗口退出后，Host 和会话继续运行。串口仍被占用，SSH 保持连接。
- **v0.6.0** 按需启动的 Host 默认在最后一个窗口退出时立即释放串口或断开 SSH，空了就自动退出。有任务时，按 `Ctrl+] q` 会提示你再按 `q` 断开、按 `k` 保留并离开，或按 `Esc` 取消。直接关窗口不会提示，未保留的任务可能中断。

`idle-timeout` 指会话空闲后再等多少秒。`0`（默认）表示立即回收，`30` 表示等 30 秒，期间可重新接入。配置在下次启动 Host 时生效。手动启动和系统自启的 Host 会常驻。

[会话管理 (`cterm list --interactive`)](docs/reference/cli.md#list) · [回收设置](docs/reference/configuration.md#automatic-host-lifetime)

### 从另一个终端加入

先用 `cterm list` 查看实际编号，也可以直接复制连接后显示的 `Attach:` 命令。下面两条命令任选一条。

```bash
cterm attach SER-1
cterm attach SSH-1
```

**终端快捷键（传输和调试期间除外）**

```text
Ctrl+C      向远端终端发送 0x03
Ctrl+]      打开终端菜单
Ctrl+] b    更改串口波特率，确认后立即生效，不自动保存
Ctrl+] e    选择当前窗口的字符编码
Ctrl+] n    仅修改当前会话的别名
Ctrl+] s    预览并将当前连接保存到 config.toml
Ctrl+] k    切换临时保留
Ctrl+] x    确认后为所有人关闭当前会话
Ctrl+] q    退出当前窗口
Ctrl+] ?    显示本地转义帮助
```

连接还没有别名时，按 `Ctrl+] s`，在 `Alias>` 后输入 `imx6ull`，按回车预览。再按回车保存，或按 Esc 取消。`Modified` 表示当前参数与已保存的配置不同，核对差异后按 `y` 更新。[串口菜单操作示例](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

覆盖配置或修改共享串口波特率时，按 `y` 确认，按 Esc 取消，回车会停留在确认页。`Unavailable` 表示当前无法核对配置。

### 后台常驻与开机自启

| 模式 | 适用场景 | 怎么启动 |
| --- | --- | --- |
| 按需启动（默认） | 偶尔调试，空闲后自动退出 | 直接连接串口或 SSH |
| 后台常驻 | 现在启动，关掉终端后 Agent 也能接入 | Host 未运行时，执行 `cterm mcp start` |
| 登录自启 | 每次登录电脑后自动启动 | `cterm mcp autostart enable` |
| 开机自启 | 无人值守，开机后无需登录 | `cterm mcp autostart enable --boot` |

用 `cterm mcp status` 查看运行状态，用 `cterm mcp stop` 停止 Host 及其所有会话。

先运行 `cterm install`，再选一种自启方式。把 `enable` 换成 `status` 可查看设置，换成 `disable` 可取消自启。[开机自启需要管理员权限](docs/reference/cli.md#host-autostart)。

<a id="ai-client"></a>

## ⭐ 接入 AI 客户端

```bash
cterm init --mcp
```

按回车选择默认的 HTTP，然后重新加载检测到的客户端（Codex、Claude Code、OpenCode 或 Zoo Code）。配置中包含凭据，请勿分享。注册不会启动 Host，也不会安装 Skills。

选择 `3` 使用共享 stdio。Host 离线时，普通请求只会提示已关闭。需要启动时，让 Agent 调用 `host_start`，在客户端确认本次启动。客户端不支持确认时，请在本机运行 `cterm mcp start`。

按需[安装 Skills](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)。同一个客户端连接多个 Host 也只需安装一套。

| Skill | 用途 |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | 诊断共享串口控制台 |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | 查找 SSH 目标，打开或复用共享终端 |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | 用 CLI 传输并校验文件 |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | 选择 GDB 调试方式，调试 Linux 程序 |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | 排查 Linux 启动失败、驱动异常和内核崩溃 |

HTTP Host 默认监听 `127.0.0.1:37099`，需要令牌认证。[局域网接入](docs/getting-started/mcp-server.md#listen-on-a-lan)时请使用 TLS 并限制访问。

如果客户端提示 [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401)，请核对所选 MCP 地址和 Bearer 令牌。

## 多板同时调试（单 Host）

一个 Host 管理四台设备的五个独立会话。你可以保持设备 A 的串口控制台（`SER-1`）开启，同时与 AI 共享它的 SSH 会话（`SSH-1`）。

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

各客户端独立读取输出，AI 的读取不会消耗你正在看的数据。ChannelTerm 会在已连接终端中显示 AI 的终端写入；外部调试器输出的[显示范围](#使用-gdb-远程调试)另有说明。

## 多板隔离调试（多 Host）

一个 Host 就能同时调试多块开发板。如果想按项目分开管理会话，可以为每个项目启动一个本地 MCP Host，分别监听不同端口。多个 Host 仍可能共用配置和凭据，仅靠不同端口无法隔离访问权限。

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

板子 A 继续使用默认 Host（`37099`）。为板子 B 启动第二个 Host，再分别连接串口和 SSH。每条命令单独开一个终端运行，保持第一个终端开启。请将 `COM9` 和 `board-b.example` 换成板子 B 的串口和地址。

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` 启动 B 的 Host，`--endpoint 37999` 选中 `http://127.0.0.1:37999/mcp`，`-p` 指定板端 SSH 端口。

如果 A 已按上文注册为 `channelterm`，只需通过 HTTP 添加 B，再重新加载客户端。[为多个 Host 分别命名](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### AI 如何选择设备

Skills 指引 AI 在读取输出前核对设备和连接方式。仅凭注册名或已保存的别名无法确定当前会话。

| 请求或事件 | 预期行为 |
| --- | --- |
| 读取 `rk3588` 串口 | 核对别名对应的 `COM9`，只读取 B 上匹配的会话。 |
| 读取 `SER-1` | 先询问使用哪个 Host，确认前不读取任一会话。 |
| 只提供串口别名，要求通过 SSH 连接 | 询问 SSH 目标地址，不读取其他终端。 |
| Host B 离线 | 停止操作，待 B 恢复后重新核对，不切换到 A。 |

### 关闭会话或停止 Host

编号以 `list` 为准。两边都有 `SER-1` 时，运行第一条命令查看候选，输入 `q` 取消。第二条只关闭 B 的串口，所有共享该串口的窗口都会断开。

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

运行 `cterm mcp --stop`，选择 `127.0.0.1:37999`，核对剩余会话后确认。也可直接运行 `cterm mcp --stop --endpoint 37999`，两种方式任选一种。A 保持在线。

自动发现仅限支持管理的本机 Host。各自的会话、编号和历史独立，同一账号仍可能共用令牌、密钥和配置。端口分开不能限制设备访问权限。 [本机 Host 管理](docs/reference/cli.md#local-host-management)

## SSH 密钥管理

### 默认密钥

运行 `cterm setup key` 生成开发板登录密钥并显示公钥。把公钥加入板子上目标账号的 `~/.ssh/authorized_keys` 一次，SSH、SFTP、SCP 和 MCP 就能用这把钥匙。以后再运行同一条命令，只会显示原来的公钥。

ChannelTerm 把密钥文件保存在[配置目录](docs/reference/configuration.md#paths)下的 `ssh/identities/` 中。Windows 上的路径是 `%APPDATA%\channelterm\ssh\identities\`。

默认私钥文件是 `ChannelTerm_ed25519`，公钥文件是 `ChannelTerm_ed25519.pub`。使用默认密钥无需在 `config.toml` 中添加绑定。只把公钥复制到开发板上。

### 导入已有密钥（可选）

如果开发板已经接受另一把密钥，请替换示例中的 Windows 路径和 `board.example`。`--import` 会保留源文件，将密钥复制到 `ssh/identities/` 并命名为 `vendor_key`。`cterm ssh key bind` 在 `config.toml` 中为指定的账号、主机和端口记录密钥名，不写入私钥内容。

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### 新登录时如何选择密钥

命令行指定的 `-i PATH` 优先于目标绑定。两者都没有时，ChannelTerm 使用默认密钥。如果默认密钥不存在且服务器允许密码登录，本地终端可以提示输入密码。已绑定的密钥文件缺失时会直接报错。

`cterm ssh list` 显示在线目标、已保存的别名、密钥绑定和下次登录使用的密钥。[SSH 登录与主机验证](docs/getting-started/ssh-terminal.md)

## 文件传输

### 串口 · SER-1

在共享串口终端中按 `Ctrl+] f` 打开传输菜单，或在另一个窗口运行以下命令。

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

传输需要空闲的 Linux shell，以及[文件传输流程](docs/getting-started/file-transfer.md)列出的工具。传输会校验 SHA-256，并选择新名称以避免覆盖已有目标。传输期间，在共享附件中按 `Ctrl+C` 会询问是否取消；清理完成并释放租约前，其他写入者仍被阻止。

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

这些命令复用 SSH 的密钥/密码认证与主机校验，使用独立连接，不占用终端 Session。
覆盖已有文件需要 `--overwrite`。目录规则、取消行为和协议限制见
[文件传输](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)。

## 使用 GDB 远程调试

按调试器到 Linux 程序的连接方式选择方案。各方案均需使用兼容目标的工具和匹配的符号。

| 方案 | GDB 连接路径 | 调试时的控制台／Session |
| --- | --- | --- |
| [串口桥接](#串口-gdb-桥接windows--wsl2) | 工作站 GDB → ChannelTerm → 板端串口；下方以 Windows + WSL2 为例 | 由 GDB 占用，恢复后继续使用 |
| [串口控制台 + TCP](#共享串口控制台--网口-gdb-调试) | 工作站 GDB → 板端网口；WSL2、Linux、Windows、macOS 均可使用兼容的 GDB | 可继续进行独立的 shell／日志操作 |
| [托管 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP 工具控制 GDB；Host、shell、工具和 ELF 须在同一原生 Linux 环境 | 所选 Session 在调试期间被占用 |

### 串口 GDB 桥接：Windows + WSL2

```mermaid
flowchart LR
    AI["AI 客户端"]
    Human["人类终端"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM 串口"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["匹配目标架构的 GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux 开发板 / gdbserver"]
    AI -->|"MCP：准备和管理桥接"| Host
    AI -->|"进程工具：操作 GDB"| GDB
    Human ---|"attach / AI 报告"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"串口 RSP"| Board
```

[准备串口桥接](docs/getting-started/gdb-debugging.md#prepare-and-open) · [从 WSL2 连接 GDB](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

使用此串口桥接时，AI 可通过 `debug_bridge_report` 将实际执行的命令和观察结果报告到已连接终端，方便你跟随调试。这些内容明确标记为 AI 报告，并非完整的 GDB 自动操作记录。

### 共享串口控制台 + 网口 GDB 调试

```mermaid
flowchart LR
    AI["AI 客户端"]
    Human["人类终端"]
    Host["ChannelTerm Host"]
    GDB["工作站 GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux 开发板"]
        Console["串口 Shell / 日志"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"进程工具：操作 GDB"| GDB
    Host <-->|"串口"| Console
    GDB <-->|"TCP / 网口"| Server
```

[通过 TCP 连接](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

这条 TCP 路径直接连接 gdbserver，不使用 `rsp-client` 或 `debug_bridge_*`。人和 AI 都能看到共享串口活动；外部 GDB 的命令和结果保留在调试器自身输出中，不会自动同步到串口窗口。

## 工作原理

`SER-1` 这样的编号只在当前服务里有效。停止服务会关闭它管理的所有连接。 [架构概览](docs/architecture/overview.md)

读取者拥有独立游标。原始写入会串行化，但不会协调 shell 命令的语义；应用层租约会在命令执行、文件传输和调试期间暂时阻止其他写入者。所有权和并发规则见[共享 Session](docs/getting-started/shared-session.md)。

## 配置

`config.toml` 保存串口配置、连接策略、SSH 别名和密钥绑定。保存连接时，ChannelTerm 会按别名记住[当前窗口的字符编码](docs/reference/configuration.md#connection-aliases)。串口和 SSH 即使同名，编码也分别保存。SSH 密码不会写入配置文件。

下例按账号、主机和端口选择托管密钥，绑定中只记录密钥名称。

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` 记录设备身份。请妥善保管 `http-auth-token`。[串口配置](docs/getting-started/serial-profiles.md) · [配置文件与路径](docs/reference/configuration.md)

## 文档

- [文档索引](docs/README.md)
- [串口终端流程](docs/getting-started/serial-terminal.md)
- [SSH shell 使用流程](docs/getting-started/ssh-terminal.md)
- [共享 Session](docs/getting-started/shared-session.md)
- [文件传输流程](docs/getting-started/file-transfer.md)
- [MCP Server](docs/getting-started/mcp-server.md)
- [GDB 调试流程](docs/getting-started/gdb-debugging.md)
- [CLI 参考](docs/reference/cli.md)
- [MCP 工具参考](docs/reference/mcp-tools.md)
- [标识符与引用](docs/reference/identifiers.md)
- [架构概览](docs/architecture/overview.md)

准确的命令参数及默认值以运行程序的 `--help` 输出为准。

## 路线图

串口与 SSH PTY shell 已实现为 Transport；专用 SFTP 和传统 SCP 文件客户端也已提供。任意 SSH exec、Telnet 和更强的多写入者协调仍是未来方向，不属于已实现功能或版本承诺。

ChannelTerm 目前尚未实现 JTAG/OpenOCD、虚拟串口设备、内置 AI 或多 Agent 编排。

## 许可

ChannelTerm 使用 [Apache License 2.0](LICENSE)。
