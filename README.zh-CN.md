[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**用于日常操作和设备调试的串口与 SSH 终端**

在 Windows、Linux 和 macOS 上，无需 AI 客户端即可使用 GUI 或 CLI。获授权的 Agent 可以通过 MCP 无人值守地读取终端或执行独立 SSH 文件传输。人工可观察设备输出并接管共享终端。多个 Agent 可各用独立凭据，分别授权和撤权。

可以给串口或 SSH 目标起名并保存，再选择哪些 Agent 凭据可以查询它。Host 核实绑定后，Agent 可以按昵称读取终端输出、发送原始输入或传输文件，各项操作分别授权。默认由人工建连。管理员可以允许 Agent 在当前 Host 运行期间，或在指定 Host 重启后，按需连接已核验的 SSH 目标。管理员还可分别预授终端操作及指定协议和方向的文件传输权限，指定 Host 重启后，Agent 即可发起获准的新任务。设备任务不会重放。 管理员可在已保存的 Channel 中查看每个 Agent 的有效权限，一次撤销某项操作的临时和持久授权。无 GUI 时可使用 `channelterm grants`。 [管理已保存的通道](docs/reference/cli.md#saved-channels)。

也可以让 AI 使用 GDB 设置断点、单步执行 Linux 程序、检查变量。Windows 连串口、WSL2 跑 GDB；或者保留共享串口控制台，让 GDB 走开发板网口。Agent 要打开外部 GDB 桥，需取得当前串口登记的 `rsp` 授权。[选择调试方案](#gdb-debugging)。

> 本文是简体中文入口。行为、参数和兼容性以英文 [README](README.md)、当前源码及
> `channelterm --help` 为准。

对于短暂的启动窗口，可由 Host 打断 U-Boot 并确认提示符。排查失败时可导出诊断 ZIP，按需包含原始字节。Agent 需要当前串口登记上的 `uboot` 授权。 [U-Boot 与诊断操作流程](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

所有 Session 现在默认采用经过身份验证的操作控制。新版 CLI/Electron 自动适配；旧写入客户端和无身份 stdio 需要迁移。人工接管先阻止冲突的终端操作，再执行恢复。该终端的 Agent 输入暂停，直到人工明确放行。单独获准的 SSH 文件传输在接管期间可以继续，也可以新建。无法确认恢复时可能关闭 Session；不重放被打断的输入。参见[迁移指南](docs/getting-started/http-authentication-migration.md#default-controlled-sessions)。

在 Electron 中，「禁止 AI 访问」可持续保护已保存的连接，重连后仍然生效。临时接管后，原 Agent 默认最多等待三分钟，由用户明确交还。详见[终端列表与控制](docs/reference/gui-menus.md#terminal-directory-and-naming)。

在 Electron 欢迎页打开 **AI 集成**，即可将当前连接的 Host 注册到 Codex、Claude Code 或 Pi。OpenCode 可手动接入。新 Agent 读取终端需要显式授权，写入默认关闭。在 **Agent 身份 → Agent 权限管理** 中可授予当前 Host 的设备操作权限。[接入 Agent](docs/reference/gui-menus.md#ai-integration)。

## 为什么使用 ChannelTerm？

保持终端连接，让 AI 使用同一条设备连接协助操作：

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

每个观察者使用独立的输出游标。连接中的 CLI 会预览 Agent 的新输入。Electron 显示设备输出，活动面板显示写入来源和字节数。 [外部调试器的可见范围](#gdb-debugging).

## 支持的能力

- **共享控制台：**人类 CLI 与 AI/MCP 客户端共用一个串口或 SSH Session。
- **跟随操作：** 在连接中的 CLI 对照 Agent 输入与设备输出。
- **调试 Linux 程序：**支持托管 GDB、串口桥接或网口 GDB 流程。
- **传输文件：**通过共享串口 Session 传输并校验 SHA-256，也可使用独立的 SFTP/SCP 连接。
- **一条命令接入：**`channelterm attach` 可自动创建本地共享 Host。

## 安装

从 [Releases](https://github.com/akira-init1/ChannelTerm/releases) 下载与你的操作系统和架构匹配的
压缩包，并与同一版本的 `SHA256SUMS` 核对。解压后，在解压目录中运行
`.\channelterm.exe install`（Windows）或 `./channelterm install`（Linux/macOS）。
使用预编译程序无需安装 Go。

从源码构建需要 Go 1.26 或更高版本。请使用当前仍受支持的补丁版本，然后在仓库根目录构建：

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` 会把当前运行的二进制复制到当前用户的标准程序目录，创建 `channelterm` 和 `cterm`
命令，仅在必要时把该目录加入用户 PATH，并在缺少配置时初始化最小配置。若命令提示 PATH 已更改，
请打开新终端。`channelterm uninstall` 会删除安装器管理的命令和 PATH 修改，但保留用户数据；
`channelterm uninstall --purge` 必须明确确认后才会删除配置、设备状态和本地 HTTP 认证信息。

安装时会显示已安装版本和目标版本，并保留已编辑的 Agent 定义。使用 `cterm registry list` 查看定义，或用 `cterm registry add my-agent` 创建自定义草稿。[Agent Registry](docs/reference/cli.md#agent-registry)。

支持的桌面目标为 Windows、Linux、macOS 的 amd64/arm64。详见
[从源码构建并安装](docs/getting-started/build.md)、
[`install` / `uninstall` 完整契约](docs/reference/cli.md#install-and-uninstall)、
[配置位置](docs/reference/configuration.md)和[构建与测试](docs/development/building-and-testing.md)。

未签名候选版已在 Windows amd64 和 Linux amd64（WSL2）通过受控试用验收。[各平台验证范围与待验项](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc)。

## 快速开始：一条命令，一个终端

列出检测到的串口设备、已保存的 Profile，以及默认 HTTP Host 可用时其中的 Session：

```bash
channelterm list
```

Host 不必处于运行状态。如果无法连接，`list` 会将 MCP 报告为 offline，同时继续显示本机设备和
Profile。

完整参数契约见 [CLI 参考](docs/reference/cli.md#list)。

Agent 接入为可选步骤。仅人工使用时，可直接执行下方对应平台的终端命令。 选择 HTTP 可为已安装的 Agent 注册独立身份。按提示从私有凭据文件设置对应环境变量，再重新加载 Agent。手动接入或接入远程 Agent 可使用 `channelterm agent add`。写入需要显式授权。 [MCP](docs/getting-started/http-authentication-migration.md).

每次启动 Host 时总阀门均关闭。人工运行 `channelterm valve open` 可放行已经获准的 AI 设备访问，运行 `channelterm valve close` 可再次阻断。

```bash
channelterm init --mcp
```

选择目标 Agent 和传输方式，例如输入 `1a` 选择第一行的 HTTP。确认后只配置该 Agent。即使 PATH 中没有 Agent，也可输入 `L` 查看完整列表，或输入 `M` 查看手动配置指引。

然后只执行当前平台对应的一条命令：

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

这一条 `serial` 命令会打开串口并让当前终端接入。如果默认端点没有兼容的 Host，它还会自动
启动一个临时的本机 HTTP MCP Session Host。启动信息中会显示 Session 的短引用和 ID。

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

要让 HTTP Agent 读取这个临时终端的输出，请为当前登记授予读取权限。重新连接后需要再次授权。若要允许输入，还需启用该 Agent 的写入权限，并为当前登记授予写权。[设置临时终端权限](docs/reference/cli.md#temporary-session-terminal-access).

快速使用时不需要另外打开一个终端运行 MCP 服务器。只要这个附件保持运行，已配置的 HTTP MCP
客户端就能通过 `http://127.0.0.1:37099/mcp` 操作同一个 `SER-1`。创建临时 Host 的附件退出后，
该 Host 及其全部 Session 都会停止。

`--label board` 只是可选显示名称，不是标识符。其他客户端应使用 `SER-1` 或完整 Session ID。

### 关闭最后一个终端后

连接前，先在单独的终端运行下列命令之一。下表假设使用默认配置，最后一个人工终端用 `Ctrl+] q Enter` 正常离开，且没有其他客户端或任务使用该 Session。

| 目标 | Host 启动命令 | 结果 |
| --- | --- | --- |
| 用完释放串口 | `channelterm mcp --transport http` | 串口立即释放。SSH Session 也会关闭，无法接回原 shell。Host 完全空闲约 30 秒后退出。 |
| 只保留 Host 等待下次连接 | `channelterm mcp --transport http --idle-exit-timeout 0s` | Host 继续监听，立即释放串口或 SSH Session。下次 SSH 连接会打开新 shell。 |
| 保留 Host 和现有 Session | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | 串口仍被占用。只要 Host 和 SSH 连接仍在运行，就能接回原 SSH shell。 |

Host 显示 `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp` 后即可接受连接，此后可能没有输出。要使用 SSH，在另一终端运行 `channelterm ssh user@host.example --shared`。要接回保留的 shell，使用先前显示的 Session 引用，例如 `channelterm attach SSH-1`。在 Host 终端按 `Ctrl+C` 会关闭其所有 Session。

### 常用玩法

| 目标 | 命令 |
| --- | --- |
| 打开共享串口 Session，并自动启动临时 Host | `channelterm serial COM8 --baud 115200` |
| 为受支持的 AI 客户端配置共享 HTTP Host | `channelterm init --mcp` |
| 列出或加入已有 Session | `channelterm list --kind session`，然后执行 `channelterm attach SER-1` |
| 打开不通过 MCP 共享的私有串口 | `channelterm serial COM8 --private --baud 115200` |
| 观察结构化 Session 活动 | `channelterm events SER-1` |
| 在当前共享附件中打开引导式文件传输菜单 | 先按 `Ctrl+]`，再按 `3 Enter` |
| 通过共享 Session 发送或接收文件 | `channelterm file send firmware.bin --session SER-1` 或 `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

普通终端操作期间（未处于文件传输或调试接管状态）：

```text
Ctrl+C      向远端终端发送 0x03
Ctrl+] q Enter    退出当前 CLI；若它拥有临时 Host，该 Host 也会停止
Ctrl+] ? Enter    显示本地转义帮助
```

在 `cterm serial list` 中输入 `1n=Bench` 可为第一行设备命名。核对端点并确认后，即使 Host 离线也能保存档案和 Channel。SSH 档案沿用同一名称字段。

完整本地快捷键见 [CLI 参考](docs/reference/cli.md#attach)；客户端配置和 Agent 访问操作员已打开的 Session 的流程见 [MCP 使用流程](docs/getting-started/mcp-server.md)。

在独立终端运行 `channelterm agent activity --watch`，或在桌面应用中打开 **视图 > Agent 活动**，即可查看已注册 Agent 的调用。两处共用同一个 Host 快照。[监控 Agent 活动](docs/getting-started/mcp-server.md#monitor-agent-activity)。

如需获得可复用的工作流指导，请在支持 Agent Skills 的客户端中安装仓库内置的
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)。
`channelterm init --mcp` 只配置 MCP 客户端，不会安装 Skill。

HTTP Host 要求已注册的 Bearer 凭据，默认仅监听回环地址。本机 CLI/Electron 使用独立管理凭据，AI 使用独立凭据并显式获得写入授权。也可以[监听可信局域网](docs/getting-started/mcp-server.md#listen-on-a-lan)；远程客户端通过 `Authorization` 发送自己的凭据。不要在缺少 TLS 和额外网络访问控制的情况下公开端点。

<a id="使用场景"></a>
<a id="嵌入式-linux-调试"></a>
<a id="ai-操作人类观察"></a>
<a id="人类介入"></a>

## 共享终端实际示例

运行此示例前，在 Host 上允许该 Agent 写入，核实终端登记后再为它授予 `exec` 权限。

在执行 Host 上打开 Master Valve，核对 Channel Valve，再用 `channelterm collab start` 为该 Agent 和本次终端登记批准 `terminal.exec`。使用同一 Agent 凭据的客户端共享这次批准，Host 重启后批准失效。[CLI 操作流程](docs/reference/cli.md#approve-an-agent-on-a-terminal)。

本例使用能够提交终端控制元数据的客户端。普通标准 MCP 客户端仅传目标和命令时，目前无法执行 `terminal_exec`。

已连接的 CLI 会把 Agent 命令显示为本地 `AI` 活动块。`terminal_exec` 不会将该命令写入空闲 Bash 提示符的历史记录；活动块之后的内容仍是设备的原始终端输出，短期命令租约释放后，人类即可继续输入：

```bash
root@board:~#

──────── AI ────────
[18:52:31] >> echo agent-check
────────────────────
agent-check
root@board:~# echo human-still-here
human-still-here
root@board:~#
```

命令的具体输出取决于所连接的设备。`AI` 活动块是根据结构化 Session 事件生成的本地显示，不会插入设备字节流或存储的终端输出。原始按键和交互程序仍使用 `terminal_write`，保留设备原本的历史记录行为。

## 共享 SSH shell

使用已授权的私钥（加密私钥会提示输入口令），或按提示输入登录密码，两者均不保存。首次连接未知服务器时，核验显示的指纹后输入
`yes`，将服务器公钥保存到 `~/.ssh/known_hosts`；已知服务器的密钥发生变化时拒绝连接。交互提示需要真实终端：

```bash
# 终端 1：打开 shell，在远端提示符下运行 uname -a。
channelterm ssh user@192.168.1.50

# 终端 2：查看并使用同一个 shell。
channelterm attach SSH-1

# 在第三个终端中，使用同一个 Host 连接另一台 SSH 主机。
channelterm ssh user@192.168.1.51 --shared
```

保持第一个命令运行；退出它会关闭该 Host 及其 Session。默认本机共享端口必须空闲；如已占用，可用 `--listen` 指定另一个 Host，并使用输出中的 attach endpoint。私钥路径、主机校验、端口和当前限制见 [SSH 使用流程](docs/getting-started/ssh-terminal.md)。

## 通过 SSH 传输文件

使用 SFTP 传输和管理远端文件，或使用传统 SCP 连接兼容的 POSIX 服务器：

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

Electron GUI 可从已打开 SSH Session 的发送/接收菜单显示 SFTP/SCP 进度并取消传输。
单个 SFTP 文件可勾选续传选项，或在原 CLI 命令后加 `--resume` 重试；续传会核对已有部分
并校验完整文件。SCP 和目录暂不支持续传。详见
[SSH 文件传输流程](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume)。

这些命令复用 SSH 的密钥/密码认证与主机校验，使用独立连接，不占用终端 Session。
覆盖已有文件需要 `--overwrite`。目录规则、取消行为和协议限制见
[文件传输](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)。

通过共享终端 Session 传输文件使用轻量的 Linux-shell 协议。独立 SSH 文件连接使用 SFTP 或传统 SCP。

<a id="ai文件与本地控制"></a>

## 通过共享 Session 传输文件

同一个共享串口 Session 也可以传输普通文件和目录，无需 AI 客户端，也无需在板端另行安装传输代理。在正在运行的共享 `attach` 中，先按 `Ctrl+]`，再按 `3 Enter`，即可打开引导式发送/接收菜单。目录传输使用标准 tar 和带确认、便于取消的数据分块；同样的操作也可通过命令完成：

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

传输需要空闲的 Linux shell，以及[文件传输流程](docs/getting-started/file-transfer.md)列出的工具。传输会校验 SHA-256，并选择新名称以避免覆盖已有目标。传输期间，在共享附件中按 `Ctrl+C` 会询问是否取消；清理完成并释放租约前，其他写入者仍被阻止。

GUI 和 CLI 文件传输默认使用 Base64，设备需提供 `base64` 和 `tr`。
仅在不使用 XON/XOFF 的兼容八位链路上选择 `--wire raw`；文件内容保持不变。

可选断点续传支持文件和文件夹双向传输，GUI／Host 重启后也可手动恢复。勾选 GUI 保留断点，或使用 `--resumable`，再执行 `file resume JOB_ID --session SESSION`。快照、校验和最终发布结果不确定时的处理见[续传流程](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)。

AI 客户端可通过统一的 `file_transfer` MCP 工具，经串口或 SSH 传输 Host 本机的单文件、多选文件、
目录及可选的 TAR/gzip 归档。使用前需配置专用的 Host 传输目录，并为该客户端授权目标、协议和传输方向。参见
[托管传输流程](docs/getting-started/file-transfer.md#managed-mcp-transfers)。
为指定 Session 授权后，Agent 可复用现有 SSH 登录进行 SCP 或 SFTP 传输，无需接触认证凭据。

<a id="gdb-debugging"></a>

## 使用 GDB 远程调试

按调试器到 Linux 程序的连接方式选择方案。各方案均需使用兼容目标的工具和匹配的符号。

| 方案 | GDB 连接路径 | 调试时的控制台／Session |
| --- | --- | --- |
| [串口桥接](#gdb-serial-bridge) | 工作站 GDB → ChannelTerm → 板端串口；下方以 Windows + WSL2 为例 | 由 GDB 占用，恢复后继续使用 |
| [串口控制台 + TCP](#gdb-serial-tcp) | 工作站 GDB → 板端网口；WSL2、Linux、Windows、macOS 均可使用兼容的 GDB | 可继续进行独立的 shell／日志操作 |
| [托管 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP 工具控制 GDB；Host、shell、工具和 ELF 须在同一原生 Linux 环境。本地操作者或未受委托的人类管理员；Host 和 shell 以非 root 用户运行，普通 Agent 的目标授权暂未开放 | 所选 Session 在调试期间被占用 |

<a id="gdb-serial-bridge"></a>

### 串口 GDB 桥接：Windows + WSL2

**Windows 连串口，WSL2 跑 GDB，AI 协调远程调试。** Windows 上的 ChannelTerm Host 持有 COM 口和共享 Session；WSL2 中支持目标架构的 GDB，通过 Linux 版 `channelterm rsp-client` 和认证的 TLS/TCP 桥接，连接板端 Linux gdbserver。

**控制与观察**

```mermaid
flowchart TB
    AI["AI 客户端"]
    Human["人类终端"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>匹配目标架构的<br/>GDB"]
    AI -->|"MCP：<br/>准备和管理桥接"| Host
    AI -->|"进程工具：<br/>操作 GDB"| GDB
    Human ---|"attach / AI 报告"| Host
```

**RSP 数据通路**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>匹配目标架构的<br/>GDB"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>COM 串口"]
    Board["Linux 开发板<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"串口 RSP"| Board
```

继续使用 Windows 串口驱动和 Linux 工具链：串口设备留在 Windows，板端也无需开放网络 GDB 端口。

1. 在 Windows 上运行 `channelterm init --mcp` 配置 AI 客户端（选择 HTTP），再连接开发板，例如 `channelterm serial COM8 --baud 115200`。串口参数以开发板实际配置为准，并保持所属 Host 运行。
2. 按[桥接准备步骤](docs/getting-started/gdb-debugging.md#prepare-and-open)保存 TTY 状态，在板端准备兼容的 `gdbserver --once stdio`，再通过 MCP 调用 `debug_bridge_start`。AI 还需要进程执行工具，才能在 WSL2 中运行 GDB。
3. 在 WSL2 中使用 Linux 版 ChannelTerm、兼容目标的 GDB 和匹配的 ELF。将私密连接描述保存为 WSL 文件系统中的 `bridge.json`（`chmod 600`）。网络和路径配置见 [WSL2 指南](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)。请替换下方文件路径：

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. 在 Windows 上用 `channelterm debug list` 或 `channelterm debug list --json` 查看桥接端口与状态。GDB detach 后，确认板端已返回 shell，再携带保存的 TTY 状态调用 `debug_bridge_restore`，恢复共享终端使用。

使用此串口桥接时，AI 可通过 `debug_bridge_report` 将实际执行的命令和观察结果报告到已连接终端，方便你跟随调试。这些内容明确标记为 AI 报告，并非完整的 GDB 自动操作记录。

<a id="gdb-serial-tcp"></a>

### 共享串口控制台 + 网口 GDB 调试

串口供人和 AI 共享日志与 shell 操作，GDB 调试数据使用网口传输。串口 Host 与 GDB 可以在同一台电脑，也可以在不同电脑上，串口驱动与目标工具链可按各自环境选择。

```mermaid
flowchart TB
    AI["AI 客户端"]
    Human["人类终端"]
    Host["ChannelTerm Host"]
    GDB["工作站 GDB<br/>WSL2 / Linux<br/>Windows / macOS"]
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

如果需要继续在串口 shell 中执行命令，请让 gdbserver 独立于该交互 shell 运行。在工作站 GDB 中加载匹配的 ELF，再通过受限网络按下面的示例连接（替换 `TARGET_IP` 和端口）。板端启动、程序输入输出及 SSH 隧道配置详见[串口控制台 + TCP 流程](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)。

```text
(gdb) target remote TARGET_IP:2345
```

这条 TCP 路径直接连接 gdbserver，不使用 `rsp-client` 或 `debug_bridge_*`。人和 AI 都能看到共享串口活动；外部 GDB 的命令和结果保留在调试器自身输出中，不会自动同步到串口窗口。

CI 使用真实 GDB/gdbserver 验证 Linux PTY 上的托管 GDB/MI 和外部桥接。配置、兼容性、SSH 方案和恢复步骤见[完整流程](docs/getting-started/gdb-debugging.md)。

## 工作原理

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Session Host 拥有连接并管理 Session 生命周期。Serial 或 SSH Transport 建立协议无关的 Channel；Session 读取该 Channel，在内存中保留有界的输出、活动和事件，并串行化写入。CLI 与 MCP 适配器复用相同的 Core 行为。高亮和 `AI` 活动块等显示处理不会改变存储的终端原始数据。

读取者拥有独立游标。原始写入会串行化，但不会协调 shell 命令的语义；应用层租约会在命令执行、文件传输和调试期间暂时阻止其他写入者。所有权和并发规则见[共享 Session](docs/getting-started/shared-session.md)。

`SER-1` 等共享引用仅在所属 Host 进程内有效。停止 Host 会关闭其 Sessions。后来加入的连接可以单独退出，但退出拥有临时 Host 的连接或创建 Host 的 SSH 命令时，也会关闭其 Sessions。各层职责见[架构概览](docs/architecture/overview.md)。

## 配置

`config.toml` 保存用户默认参数。串口和 SSH 档案分别存放在所选配置文件旁的 `connections/serial.toml` 和 `connections/ssh.toml`。`state.json` 保存设备身份状态。`http-host.json` 通过公开 Host ID 定位独立 HTTP 客户端注册表。客户端 token 是私密凭据，请勿分享或提交。

```powershell
# 保存并复用串口 Profile。
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# 本次操作使用另一个 config.toml。
channelterm config --config ./channelterm.toml serial list
```

[串口 Profile](docs/getting-started/serial-profiles.md) · [配置参考](docs/reference/configuration.md)

## 文档

- [文档索引](docs/README.md)
- [Electron GUI 原型与开发](docs/development/electron-gui.md) — 自动连接或启动默认本机 Host，直接在 GUI 中创建串口和 SSH 会话。 支持浏览设备目录、串口双向传输文件及文件夹，并显示 GUI 进度。 支持多个窗口及终端标签，并可将标签移动到新窗口而不关闭共享会话。 可调整标签顺序，并使用左右或上下两个终端视图，各自保有独立输出游标。

在 **AI Integration** 中可注册 Agent、检查 MCP 配置，并确认修复所选身份的配置。 [配置与修复](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

本地未签名的[桌面包](docs/development/electron-gui.md#local-desktop-packages)包含 Electron 和匹配的 Host/CLI 助手，用户无需安装 Node 或 Go。已有 Windows x64 ZIP 与每用户安装器检查；其他原生目标及真实设备仍需验收。尚未配置签名与桌面发布。

HTTP Host 默认释放无人使用的 Session，并在空闲后退出。需要让 MCP 在后台等待连接时，可在 GUI 的 Host 设置中开启。 [空闲策略与迁移](docs/reference/configuration.md#host-idle-policy)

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

串口与 SSH PTY shell 已实现为 Transport；专用 SFTP 和传统 SCP 文件客户端也已提供。任意 SSH exec 和 Telnet仍是未来方向，不属于已实现功能或版本承诺。

ChannelTerm 目前尚未实现 JTAG/OpenOCD、虚拟串口设备、内置 AI 或多 Agent 编排。

## 许可

ChannelTerm 使用 [Apache License 2.0](LICENSE)。
