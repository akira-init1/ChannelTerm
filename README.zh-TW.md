[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**讓 AI 幫你除錯開發板，你始終在同一個終端機裡。**

ChannelTerm 讓你與 AI 用戶端共享真實的序列埠或 SSH 終端機：讀取相同的裝置輸出、查看 AI 的終端機命令，並輪流操作開發板。支援 Windows、Linux 與 macOS，透過 MCP 接入外部 AI 用戶端。

> 本文是繁體中文入口。行為、參數與相容性以英文 [README](README.md)、目前原始碼及
> `channelterm --help` 為準。

[示範](#demos) · [安裝與解除安裝](#安裝與解除安裝) · [快速開始](#快速開始) · [⭐ 連接 AI 用戶端](#ai-client) · [多板同時除錯（單一 Host）](#多板同時除錯單一-host) · [多板隔離除錯（多個 Host）](#多板隔離除錯多個-host) · [檔案傳輸](#檔案傳輸) · [使用 GDB 遠端除錯](#使用-gdb-遠端除錯)

<a id="demos"></a>

## 與 AI 共用終端機

兩段示範均在原生終端機中重播範例資料。標有 `AI` 的指令由 AI 發出，你在提示字元後輸入自己的指令。

### 從序列埠切換到 SSH · Windows Terminal × Jetson Nano

1. 連接 `COM4`，AI 用 `uname -m` 查詢處理器架構，你接著輸入 `hostname` 查看主機名稱。
2. 按 `Ctrl+]` 再按 `q` 離開序列埠工作階段。看到 `Detached.` 後，在同一個 PowerShell 視窗透過 SSH 連線到這塊板子。
3. AI 檢查網路介面 `eth0` 的狀態，你接著查詢 IPv4 位址。底部狀態列的工作階段編號從 `SER-1` 變為 `SSH-1`。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="從序列埠切換到 SSH · Windows Terminal × Jetson Nano"></a>
</p>

### 排查攝影機驅動程式異常 · VS Code × i.MX 95

1. 透過序列埠將診斷指令碼 `probe.sh` 上傳到開發板。
2. AI 執行指令碼，發現 IMX219 晶片 ID 讀取失敗，再檢查驅動程式的繫結狀態。指令輸出 `unbound`，表示驅動程式尚未繫結。
3. 將 `probe.log` 下載到本機。上傳和下載後各有一次 `MATCH`，表示該次傳輸兩端檔案的 SHA-256 一致。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="排查攝影機驅動程式異常 · VS Code × i.MX 95"></a>
</p>

<details>
<summary>AI 指令的顯示方式與 shell 歷程記錄</summary>

實際輸出取決於裝置。CLI 根據工作階段事件在本機顯示 `AI` 活動區塊。此區塊不會寫入裝置的位元組串流或已儲存的終端機輸出。

在閒置的 Bash 提示字元下，`terminal_exec` 不會將 AI 執行的命令寫入目前 shell 的歷程記錄。傳送原始按鍵或操作互動式程式時，`terminal_write` 會保留裝置原有的回顯與歷程記錄行為。

</details>

## 核心功能

| 工作 | 可以做什麼 |
| --- | --- |
| [Linux 程式除錯](#使用-gdb-遠端除錯) | 使用受管 GDB、序列埠橋接或網路 GDB 進行除錯。 |
| [核心診斷](#ai-client) | 透過 [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) 排查開機失敗、驅動程式異常和核心當機。 |
| [檔案傳輸](#檔案傳輸) | 透過序列埠傳輸並驗證 SHA-256，或使用獨立的 SFTP/SCP 連線。 |
| [多板除錯](#多板隔離除錯多個-host) | 為每塊板子分配獨立的本機 MCP Host，用一套 [Skills](#ai-如何選擇裝置) 在多個 Host 之間選擇目標裝置。 |

對於短暫的啟動視窗，可由 Host 中斷 U-Boot 並確認提示符。排查失敗時可匯出診斷 ZIP，按需包含原始位元組。[U-Boot 與診斷操作流程](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

## 安裝與解除安裝

### 支援的平台

| 系統 | 最低版本 | 架構 |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | 核心 3.2 | `amd64` |
| Linux | 核心 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

上表列出使用 Go 1.26.x 建置的 ChannelTerm 對本機系統的[最低需求](docs/development/building-and-testing.md#minimum-host-os-versions)。開發板可以執行其他作業系統。

### 下載

從 [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest) 下載對應系統的壓縮檔。檔名中的 `<version>` 是去掉開頭 `v` 的版本號，`<arch>` 為 `amd64` 或 `arm64`。

| 系統 | 壓縮檔 |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

使用同一版本的 `SHA256SUMS` 驗證壓縮檔，然後解壓縮。

### 安裝

在解壓縮目錄中執行對應系統的安裝命令，無須重新命名或安裝 Go。

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

開啟新的終端機，執行 `cterm version` 驗證安裝。目前的使用者可以使用 `channelterm` 或其簡寫 `cterm`。

[從原始碼編譯](docs/getting-started/build.md) · [安裝選項](docs/reference/cli.md#install-and-uninstall)

### 解除安裝

解除安裝會移除已安裝的命令和安裝程式新增的 PATH 項目，保留使用者資料。

```bash
cterm uninstall
```

如需一併刪除預設設定、裝置狀態和本機 HTTP 權杖，請執行以下命令並確認。SSH 金鑰檔案和 AI 用戶端中的註冊項目仍會保留。

```bash
cterm uninstall --purge
```

## 快速開始

選擇序列埠或 SSH。連線時會視需要啟動本機預設 Host。

| 命令 | 在終端機中查看 |
| --- | --- |
| `cterm serial list` | 偵測到的序列埠和已儲存的序列埠設定 |
| `cterm ssh list` | 連線中的 SSH 工作階段和已儲存的目標 |
| `cterm list` | 本機裝置、已儲存的設定和目前的工作階段 |

### 序列埠

依系統選擇一條命令，換成實際的序列埠及鮑率。首次連線時將這組設定儲存為 `imx6ull`。

| OS | 命令 |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

按 `Ctrl+] q` 離開目前視窗。執行 `cterm serial` 查看本機偵測到的序列埠和已儲存的別名，再用 `cterm serial imx6ull` 加入原工作階段或重新連線。若要單獨使用空閒的序列埠，可加上 `--private`。

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

換成實際的帳號和位址。SSH 預設連接埠為 `22`，其他連接埠可用 `-p 2222` 指定。首次連線或伺服器金鑰變更時，請核對指紋再確認接受。密碼只在終端機中輸入。

```bash
cterm ssh root@192.0.2.8
```

在相容的終端機中，輸出會在固定底欄上方捲動。

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

使用 `--label imx6ull` 可以在工作階段編號前顯示別名。若要用別名重新連線，按 `Ctrl+] s` 將這個 SSH 連線儲存為 `imx6ull`，下次執行 `cterm ssh imx6ull` 即可。

如需私人連線，請執行 `cterm ssh root@192.0.2.8 --private`，其他用戶端無法加入。

### 離開、保留和重新連線

按 `Ctrl+]` 開啟選單，再按 `q` 離開。

**想把連線留給 Agent？** 先按 `Ctrl+]`，按 `k` 確認顯示 `Keep: On`，再按 `q`。回來後執行 `cterm list -i`，用 ↑↓ 選取工作階段，按 Enter 加入。在清單中按 `k` 切換保留，按 `x` 確認後為所有人關閉，按 `q` 離開清單。

| 目的 | 操作 |
| --- | --- |
| 查看目前 Host 仍在執行的原因 | `cterm mcp status` 或 `cterm mcp status --watch` |
| 查看下次啟動的設定 | `cterm mcp config show` |
| 只保留目前工作階段，或取消保留 | `cterm keep SER-1` 或 `cterm unkeep SER-1` |
| 保留 30 秒供重新連線 | `cterm mcp config set idle-timeout 30` |
| 按需啟動的 Host 上，Agent 新開的工作階段在終端接入前預設閒置 300 秒後回收 | `cterm mcp config set agent-idle-timeout 300` |
| 一律保留已離開的工作階段 | `cterm mcp config set keep-detached true` |
| 恢復自動回收（預設） | `cterm mcp config set keep-detached false` |
| 閒置後立即回收（預設 0 秒） | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** 最後一個視窗離開後，Host 和工作階段仍繼續執行。序列埠仍被占用，SSH 保持連線。
- **v0.6.0** 隨需啟動的 Host 預設在最後一個視窗離開時立即釋放序列埠或中斷 SSH，沒有其他工作階段或工作時就會結束。有工作時，按 `Ctrl+] q` 會提示你再按 `q` 中斷、按 `k` 保留並離開，或按 `Esc` 取消。直接關閉視窗不會提示，未保留的工作可能中斷。

`idle-timeout` 指工作階段閒置後再等幾秒。`0`（預設）表示立即回收，`30` 表示等 30 秒，期間可重新連線。設定在下次啟動 Host 時生效。手動啟動和系統自動啟動的 Host 會常駐。

[工作階段管理 (`cterm list --interactive`)](docs/reference/cli.md#list) · [回收設定](docs/reference/configuration.md#automatic-host-lifetime)

### 從另一個終端機加入

先用 `cterm list` 查看實際編號，也可以直接複製連線後顯示的 `Attach:` 命令。以下兩條命令任選一條。

```bash
cterm attach SER-1
cterm attach SSH-1
```

**終端機快速鍵（傳輸與除錯期間除外）**

```text
Ctrl+C      將 0x03 傳送到遠端終端
Ctrl+]      開啟終端機選單
Ctrl+] b    變更序列埠鮑率，確認後立即生效，不自動儲存
Ctrl+] e    選擇目前視窗的字元編碼
Ctrl+] n    只變更目前工作階段的別名
Ctrl+] s    預覽並將目前的連線儲存至 config.toml
Ctrl+] k    切換暫時保留
Ctrl+] x    確認後為所有人關閉工作階段
Ctrl+] q    離開目前的視窗
Ctrl+] ?    顯示本機跳脫說明
```

連線還沒有別名時，按 `Ctrl+] s`，在 `Alias>` 後輸入 `imx6ull`，按 Enter 預覽。再按 Enter 儲存，或按 Esc 取消。`Modified` 表示目前的設定與已儲存的設定不同，確認差異後按 `y` 更新。[序列埠選單操作範例](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

覆寫設定或變更共用序列埠的鮑率時，按 `y` 確認，按 Esc 取消，按 Enter 會停留在確認頁。`Unavailable` 表示目前無法核對設定。

### 背景常駐與開機自動啟動

| 模式 | 適用情境 | 啟動方式 |
| --- | --- | --- |
| 隨需啟動（預設） | 偶爾偵錯，閒置後自動結束 | 直接連接序列埠或 SSH |
| 背景常駐 | 現在啟動，關閉終端機後 Agent 仍可連線 | Host 未執行時，執行 `cterm mcp start` |
| 登入時啟動 | 每次登入電腦後自動啟動 | `cterm mcp autostart enable` |
| 開機時啟動 | 無人值守，開機後無須登入 | `cterm mcp autostart enable --boot` |

用 `cterm mcp status` 查看執行狀態，用 `cterm mcp stop` 停止 Host 及其所有工作階段。

先執行 `cterm install`，再選一種自動啟動方式。將 `enable` 改為 `status` 可查看設定，改為 `disable` 可取消自動啟動。[開機自動啟動需要管理員權限](docs/reference/cli.md#host-autostart)。

<a id="ai-client"></a>

## ⭐ 連接 AI 用戶端

```bash
cterm init --mcp
```

按 Enter 選擇預設的 HTTP，再重新載入偵測到的用戶端（Codex、Claude Code、OpenCode 或 Zoo Code）。設定中包含憑證，請勿分享。註冊不會啟動 Host，也不會安裝 Skills。

選擇 `3` 使用共用 stdio。Host 離線時，一般請求只會提示已關閉。需要啟動時，請 Agent 呼叫 `host_start`，並在用戶端確認這一次啟動。若用戶端不支援確認，請在本機執行 `cterm mcp start`。

依需求[安裝 Skills](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)。同一個用戶端連接多個 Host 也只需安裝一套。

| Skill | 用途 |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | 診斷共用序列埠主控台 |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | 尋找 SSH 目標，開啟或重用共用終端機 |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | 用 CLI 傳輸並驗證檔案 |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | 選擇 GDB 除錯方式，為 Linux 程式除錯 |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | 排查 Linux 開機失敗、驅動程式異常與核心當機 |

HTTP Host 預設監聽 `127.0.0.1:37099`，需要權杖驗證。[透過區域網路連線](docs/getting-started/mcp-server.md#listen-on-a-lan)時請使用 TLS 並限制存取。

若用戶端顯示 [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401)，請確認所選的 MCP 位址和 Bearer 權杖。

## 多板同時除錯（單一 Host）

一個 Host 管理四台裝置的五個獨立工作階段。你可以讓裝置 A 的序列埠主控台（`SER-1`）保持開啟，同時與 AI 共用該裝置的 SSH 工作階段（`SSH-1`）。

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

各用戶端獨立讀取輸出，AI 的讀取不會消耗你正在看的資料。ChannelTerm 會在已連接終端機中顯示 AI 的終端機寫入；外部除錯器輸出的[顯示範圍](#使用-gdb-遠端除錯)另有說明。

## 多板隔離除錯（多個 Host）

一個 Host 就能同時為多塊開發板除錯。若要依專案分開管理工作階段，可以為每個專案啟動一個本機 MCP Host，分別監聽不同的連接埠。多個 Host 仍可能共用設定和認證資訊，僅靠不同的連接埠無法隔離存取權限。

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

開發板 A 繼續使用預設連接埠 `37099`。開發板 B 使用另一個 Host。請在不同終端機中分別執行下列指令，讓第一個指令持續執行，並將 `COM9` 和 `board-b.example` 換成開發板 B 的序列埠和位址。

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` 啟動 B 的 Host，`--endpoint 37999` 選取 `http://127.0.0.1:37999/mcp`，`-p` 指定開發板的 SSH 連接埠。

如果 A 已依上文註冊為 `channelterm`，只需透過 HTTP 新增 B，再重新載入用戶端。[為多個 Host 分別命名](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### AI 如何選擇裝置

Skills 引導 AI 在讀取輸出前核對裝置與連線方式。僅憑註冊名稱或已儲存的別名無法確定目前的工作階段。

| 要求或事件 | 預期行為 |
| --- | --- |
| 讀取 `rk3588` 序列埠 | 核對別名對應的 `COM9`，只讀取 B 上符合的工作階段。 |
| 讀取 `SER-1` | 先詢問使用哪個 Host，確認前不讀取任何工作階段。 |
| 只提供序列埠別名，要求透過 SSH 連線 | 詢問 SSH 目標位址，不操作其他終端機。 |
| Host B 離線 | 停止操作，等 B 恢復後重新核對，不切換到 A。 |

### 關閉工作階段或停止 Host

編號以 `list` 為準。兩邊都有 `SER-1` 時，先執行第一行查看候選，輸入 `q` 取消。第二行只關閉 B 的序列埠，所有共用此連線的視窗都會中斷。

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

執行 `cterm mcp --stop`，選擇 `127.0.0.1:37999`，核對剩餘工作階段後確認。也可直接執行 `cterm mcp --stop --endpoint 37999`，兩者擇一。A 保持連線。

自動探索僅限可管理的本機 Host。工作階段、編號和歷程各自獨立，同一帳號仍可能共用權杖、金鑰和設定。分開連接埠無法限制裝置存取權。 [本機 Host 管理](docs/reference/cli.md#local-host-management)

## SSH 金鑰管理

### 預設金鑰

執行 `cterm setup key` 產生開發板登入金鑰並顯示公鑰。把公鑰加入板上目標帳號的 `~/.ssh/authorized_keys` 一次，SSH、SFTP、SCP 和 MCP 就能使用這把金鑰。再次執行同一指令可顯示原來的公鑰。

ChannelTerm 將金鑰檔案儲存在[設定目錄](docs/reference/configuration.md#paths)下的 `ssh/identities/` 中。Windows 上的路徑是 `%APPDATA%\channelterm\ssh\identities\`。

預設私鑰檔案是 `ChannelTerm_ed25519`，公鑰檔案是 `ChannelTerm_ed25519.pub`。使用預設金鑰無須在 `config.toml` 中新增繫結。請只將公鑰複製到開發板上。

### 匯入現有金鑰（選用）

如果開發板已接受另一把金鑰，請替換範例中的 Windows 路徑和 `board.example`。`--import` 會保留來源檔案，將金鑰複製到 `ssh/identities/` 並命名為 `vendor_key`。`cterm ssh key bind` 在 `config.toml` 中為指定的帳號、主機及連接埠記錄金鑰名稱，不寫入私鑰內容。

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### 新登入時如何選擇金鑰

命令列指定的 `-i PATH` 優先於目標繫結。兩者都沒有時，ChannelTerm 會使用預設金鑰。如果預設金鑰不存在且伺服器允許密碼登入，本機終端機可以提示輸入密碼。已繫結的金鑰檔案遺失時會直接報錯。

`cterm ssh list` 顯示線上目標、已儲存的別名、金鑰繫結和下次登入使用的金鑰。[SSH 登入與主機驗證](docs/getting-started/ssh-terminal.md)

## 檔案傳輸

### 序列埠 · SER-1

在共用序列埠終端機中按 `Ctrl+] f` 開啟傳輸選單，或在另一個視窗執行下列命令。

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

傳輸需要閒置的 Linux shell，以及[檔案傳輸流程](docs/getting-started/file-transfer.md)列出的工具。傳輸會驗證 SHA-256，並選擇新名稱以避免覆寫既有目標。傳輸期間，在共用附件中按 `Ctrl+C` 會詢問是否取消；清理完成並釋放租約前，其他寫入者仍被阻擋。

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

這些命令沿用 SSH 的金鑰/密碼驗證與主機核驗，使用獨立連線，不占用終端 Session。
覆寫現有檔案需要 `--overwrite`。目錄規則、取消行為及協定限制請見
[檔案傳輸](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)。

## 使用 GDB 遠端除錯

依照除錯器到 Linux 程式的連線方式選擇方案。各方案均需使用相容目標的工具與相符的符號。

| 方案 | GDB 連線路徑 | 除錯時的主控台／Session |
| --- | --- | --- |
| [序列埠橋接](#序列埠-gdb-橋接windows--wsl2) | 工作站 GDB → ChannelTerm → 板端序列埠；下方以 Windows + WSL2 為例 | 由 GDB 占用，還原後繼續使用 |
| [序列埠主控台 + TCP](#共享序列埠主控台--網路-gdb-除錯) | 工作站 GDB → 板端網路；WSL2、Linux、Windows、macOS 均可使用相容的 GDB | 可繼續進行獨立的 shell／日誌操作 |
| [託管 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP 工具控制 GDB；Host、shell、工具與 ELF 須在同一原生 Linux 環境 | 所選 Session 在除錯期間被占用 |

### 序列埠 GDB 橋接：Windows + WSL2

```mermaid
flowchart LR
    AI["AI 用戶端"]
    Human["人類終端機"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM 序列埠"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["符合目標架構的 GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux 開發板 / gdbserver"]
    AI -->|"MCP：準備與管理橋接"| Host
    AI -->|"程序工具：操作 GDB"| GDB
    Human ---|"attach / AI 報告"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"序列埠 RSP"| Board
```

[準備序列埠橋接](docs/getting-started/gdb-debugging.md#prepare-and-open) · [從 WSL2 連接 GDB](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

使用此序列埠橋接時，AI 可透過 `debug_bridge_report` 將實際執行的命令與觀察結果回報到已連接終端機，方便你跟隨除錯。這些內容明確標記為 AI 報告，並非完整的 GDB 自動操作紀錄。

### 共享序列埠主控台 + 網路 GDB 除錯

```mermaid
flowchart LR
    AI["AI 用戶端"]
    Human["人類終端機"]
    Host["ChannelTerm Host"]
    GDB["工作站 GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux 開發板"]
        Console["序列埠 Shell / 日誌"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"程序工具：操作 GDB"| GDB
    Host <-->|"序列埠"| Console
    GDB <-->|"TCP / 網路"| Server
```

[透過 TCP 連線](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

這條 TCP 路徑直接連接 gdbserver，不使用 `rsp-client` 或 `debug_bridge_*`。人與 AI 都能看到共享序列埠活動；外部 GDB 的命令與結果保留在除錯器自身輸出中，不會自動同步至序列埠視窗。

## 運作原理

`SER-1` 這類編號只在目前的服務中有效。停止服務會關閉它管理的所有連線。 [架構概觀](docs/architecture/overview.md)

讀取者擁有獨立游標。原始寫入會序列化，但不會協調 shell 命令的語意；應用層租約會在命令執行、檔案傳輸及除錯期間暫時阻擋其他寫入者。所有權與並行規則見[共用 Session](docs/getting-started/shared-session.md)。

## 設定

`config.toml` 儲存序列埠設定、連線原則、SSH 別名和金鑰繫結。儲存連線時，ChannelTerm 會依別名記住[目前視窗的字元編碼](docs/reference/configuration.md#connection-aliases)。序列埠和 SSH 即使同名，編碼也會分開儲存。SSH 密碼不會寫入設定檔。

下例依帳號、主機和連接埠選擇受管理的金鑰，繫結中只記錄金鑰名稱。

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` 記錄裝置身分。請妥善保管 `http-auth-token`。[序列埠設定](docs/getting-started/serial-profiles.md) · [設定檔與路徑](docs/reference/configuration.md)

## 文件

- [文件索引](docs/README.md)
- [序列埠終端流程](docs/getting-started/serial-terminal.md)
- [SSH shell 使用流程](docs/getting-started/ssh-terminal.md)
- [共享 Session](docs/getting-started/shared-session.md)
- [檔案傳輸流程](docs/getting-started/file-transfer.md)
- [MCP Server](docs/getting-started/mcp-server.md)
- [GDB 除錯流程](docs/getting-started/gdb-debugging.md)
- [CLI 參考](docs/reference/cli.md)
- [MCP 工具參考](docs/reference/mcp-tools.md)
- [識別碼與引用](docs/reference/identifiers.md)
- [架構概覽](docs/architecture/overview.md)

確切的命令參數與預設值以執行中程式的 `--help` 輸出為準。

## 路線圖

序列埠與 SSH PTY shell 已實作為 Transport；專用 SFTP 與傳統 SCP 檔案用戶端也已提供。任意 SSH exec、Telnet 與更強的多寫入者協調仍是未來方向，不屬於已實作功能或版本承諾。

ChannelTerm 目前尚未實作 JTAG/OpenOCD、虛擬序列埠裝置、內建 AI 或多 Agent 協作調度。

## 授權

ChannelTerm 採用 [Apache License 2.0](LICENSE)。
