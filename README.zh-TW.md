[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**讓 AI 幫你除錯開發板，你始終在同一個終端機裡。**

ChannelTerm 讓你與 AI 用戶端共享真實的序列埠或 SSH 終端機：讀取相同的裝置輸出、查看 AI 的終端機命令，並輪流操作開發板。支援 Windows、Linux 與 macOS，透過 MCP 接入外部 AI 用戶端。

也可以讓 AI 使用 GDB 設定中斷點、逐步執行 Linux 程式、檢查變數。Windows 連序列埠、WSL2 跑 GDB；或保留共享序列埠主控台，讓 GDB 走開發板網路。[選擇除錯方案](#使用-gdb-遠端除錯)。

> 本文是繁體中文入口。行為、參數與相容性以英文 [README](README.md)、目前原始碼及
> `channelterm --help` 為準。

對於短暫的啟動視窗，可由 Host 中斷 U-Boot 並確認提示符。排查失敗時可匯出診斷 ZIP，按需包含原始位元組。[U-Boot 與診斷操作流程](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

## 為什麼使用 ChannelTerm？

保持終端機連線，讓 AI 使用同一條裝置連線協助操作：

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

各用戶端獨立讀取輸出，AI 的讀取不會消耗你正在看的資料。ChannelTerm 會在已連接終端機中顯示 AI 的終端機寫入；外部除錯器輸出的[顯示範圍](#使用-gdb-遠端除錯)另有說明。

## 支援的能力

- **共享主控台：**人類 CLI 與 AI/MCP 用戶端共用一個序列埠或 SSH Session。
- **跟隨操作：**在裝置輸出旁看到 AI 執行的終端機命令。
- **除錯 Linux 程式：**支援託管 GDB、序列埠橋接或網路 GDB 流程。
- **傳輸檔案：**透過共享序列埠 Session 傳輸並驗證 SHA-256，也可使用獨立的 SFTP/SCP 連線。
- **一條命令接入：**`channelterm serial PORT` 可自動建立本機共享 Host。
- **[同時為多塊開發板除錯](#同時為兩塊開發板除錯)**，用不同連接埠的本機 MCP Host 分開管理各專案的序列埠和 SSH 工作階段。

## 安裝

從 [Releases](https://github.com/akira-init1/ChannelTerm/releases) 下載符合你的作業系統與架構的
壓縮檔，並與同一版本的 `SHA256SUMS` 核對。解壓縮後，在解壓縮目錄中執行
`.\channelterm.exe install`（Windows）或 `./channelterm install`（Linux/macOS）。
使用預先編譯的程式無需安裝 Go。

從原始碼建置需要 Go 1.26 或更新版本。請使用目前仍受支援的修補版本，然後在儲存庫根目錄建置：

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` 會將目前執行的二進位檔複製到目前使用者的標準程式目錄，建立 `channelterm` 與 `cterm`
命令，只在需要時將該目錄加入使用者 PATH，並在缺少設定時初始化最小設定。若命令提示 PATH 已變更，
請開啟新的終端機。`channelterm uninstall` 會刪除安裝器管理的命令與 PATH 變更，但保留使用者資料；
`channelterm uninstall --purge` 必須明確確認後才會刪除設定、裝置狀態與本機 HTTP 驗證資訊。

支援的桌面目標為 Windows、Linux、macOS 的 amd64/arm64。詳見
[從原始碼建置並安裝](docs/getting-started/build.md)、
[`install` / `uninstall` 完整契約](docs/reference/cli.md#install-and-uninstall)、
[設定位置](docs/reference/configuration.md)與[建置及測試](docs/development/building-and-testing.md)。

## 快速開始：一條命令，一個終端機

列出偵測到的序列埠裝置、已儲存的 Profile，以及預設 HTTP Host 可用時其中的 Session：

```bash
channelterm list
```

Host 不必處於執行狀態。若無法連線，`list` 會將 MCP 回報為 offline，同時繼續顯示本機裝置與
Profile。

完整參數契約請參閱 [CLI 參考](docs/reference/cli.md#list)。

若需要 AI 用戶端加入 Session，請在連入前為支援的用戶端執行一次設定：

```bash
channelterm init --mcp
```

選擇 HTTP，或直接按 Enter 採用預設的 HTTP。設定包含本機 Bearer 憑證；若 AI 用戶端沒有立即
讀取新設定，請重新載入或啟動用戶端。

接著只執行目前平台對應的一條命令：

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

開啟共用序列埠。第一個視窗會視需要啟動本機服務。

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

共用 SSH 和序列埠連線預設使用 `http://127.0.0.1:37099/mcp`。關掉第一個視窗後，其他視窗仍可使用這些開發板。若其他程式佔用 `37099`，ChannelTerm 會顯示錯誤。

兩個視窗可以共用同一個序列埠。若要獨佔 `COM8`，先用 `channelterm close SER-1` 關閉對應的共用連線，再用 `--private` 開啟。

`--label board` 只是選用顯示名稱，不是識別碼。其他用戶端應使用 `SER-1` 或完整 Session ID。

首次連線時可以用以下指令儲存別名。請替換連接埠和鮑率。按 `Ctrl+] q` 離開視窗，再執行第二行加入原工作階段，或在結束後重新連線。

```bash
channelterm serial COM8 --baud 115200 --save imx6ull
channelterm serial imx6ull
```

首次儲存不會自動設定 `default`，既有值維持不變。`--profile NAME` 仍為私人連線。共用原連線會保留名稱和實際設定。底欄範例依序顯示別名、`--label` 指定的名稱及未命名的連接埠。

```text
SER-1 | imx6ull | COM8 | 115200
SER-1 | board | COM8 | 115200
SER-1 | COM8 | 115200
```

### 常用方式

| 目標 | 命令 |
| --- | --- |
| 列出本機偵測到的序列埠 | `channelterm serial list` |
| 開啟共用序列埠 | `channelterm serial COM8 --baud 115200` |
| 為支援的 AI 用戶端設定共用 HTTP Host | `channelterm init --mcp` |
| 手動啟動本機服務 | `channelterm mcp --transport http` |
| 列出或加入既有 Session | `channelterm list --kind session`，接著執行 `channelterm attach SER-1` |
| 開啟不透過 MCP 共用的私有序列埠 | `channelterm serial COM8 --private --baud 115200` |
| 觀察結構化 Session 活動 | `channelterm events SER-1` |
| 在目前共用附件中開啟引導式檔案傳輸選單 | 先按 `Ctrl+]`，再按 `f` |
| 透過共用 Session 傳送或接收檔案 | `channelterm file send firmware.bin --session SER-1` 或 `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

持久 Host 是獨立且長時間執行的程序。它顯示
`MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp` 後，其他 Shell 與已設定的 AI
用戶端即可建立或加入 Session。就緒訊息之後沒有輸出是正常現象；需要關閉 Host 及其所有
Session 時按 `Ctrl+C`。

一般終端機操作期間（未處於檔案傳輸或除錯接管狀態）：

```text
Ctrl+C      將 0x03 傳送到遠端終端
Ctrl+] q    離開目前的視窗
Ctrl+] ?    顯示本機跳脫說明
```

完整本機快捷鍵見 [CLI 參考](docs/reference/cli.md#attach)；用戶端設定與由 AI 建立 Session 的流程見 [MCP 使用流程](docs/getting-started/mcp-server.md)。

若要取得可重複使用的工作流程指引，請在支援 Agent Skills 的客戶端中安裝儲存庫內附的
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)。
`channelterm init --mcp` 只會設定 MCP 客戶端，不會安裝 Skill。

HTTP Host 需要 Bearer token，預設僅監聽回環位址。內建 CLI 會讀取本機使用者 token；它也可以
[監聽受信任的區域網路](docs/getting-started/mcp-server.md#listen-on-a-lan)，遠端用戶端必須使用 Host
可連線的區域網路位址，並透過 `Authorization` 標頭傳送相同的 token。請勿將沒有 TLS 與額外
網路存取控制保護的端點直接暴露到不受信任的網路。

## 共用終端機實際範例

已連線的 CLI 會將 Agent 命令顯示為本機 `AI` 活動區塊。`terminal_exec` 不會將該命令寫入閒置 Bash 提示符的歷程記錄；區塊之後的內容仍是裝置的原始終端機輸出，短期命令租約釋放後，人類即可繼續輸入：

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

命令的實際輸出取決於所連線的裝置。`AI` 活動區塊是依據結構化 Session 事件產生的本機顯示，不會插入裝置位元組串流或儲存的終端機輸出。原始按鍵與互動程式仍使用 `terminal_write`，保留裝置原本的歷程記錄行為。

## 共用 SSH shell

執行 `channelterm setup key` 產生開發板登入金鑰並顯示公鑰。把公鑰加入板上目標帳號的 `~/.ssh/authorized_keys` 一次，SSH、SFTP、SCP 和 MCP 就能使用這把金鑰。再次執行同一指令可顯示原來的公鑰。

如果某塊板子已經可以用另一把私鑰登入，匯入一次，再將它綁定到登入帳號、板子位址和 SSH 連接埠。請將下方的 Windows 路徑和 `board.example` 換成自己的設定。

```powershell
channelterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
channelterm ssh key bind vendor_key root@board.example -p 2222
channelterm ssh root@board.example -p 2222
```

執行 `channelterm list --transport ssh` 可查看各個目標下次登入會使用哪把金鑰。清單包含已儲存的綁定及目前共用的 SSH 連線。例如，同一塊板子的兩個連接埠可以使用不同的金鑰。

```text
SSH TARGET               KEY
root@board.example:22    ChannelTerm_ed25519
root@board.example:2222  vendor_key
```

Agent 可以用 `terminal_list_ssh_targets` 查看同一份板子清單。需要輸入密碼或確認指紋時，執行它提供的指令即可。例如 `channelterm ssh root@board.example -p 2222 --endpoint 37999` 會透過本機已在 `37999` 執行的 Host 連到板子的 SSH 連接埠 `2222`。只寫 `--endpoint` 會使用預設的 `37099`。

使用已授權的私鑰（加密私鑰會提示輸入口令），或依提示輸入登入密碼，兩者均不儲存。首次連線至未知伺服器時，核驗顯示的指紋後輸入
`yes`，將伺服器公鑰儲存至 `<ChannelTerm 設定目錄>/ssh/known_hosts`。已知伺服器更換金鑰時，核對新指紋並輸入 `yes` 即可更新記錄並繼續連線。互動提示需要實際終端機：

```bash
# 終端機 1：開啟 shell，在遠端提示符下執行 uname -a。
channelterm ssh user@192.168.1.50
```

在另一個終端機複製執行畫面上的 `Attach:` 指令。編號由目前的 Host 分配，非預設 Host 須附位址。私人連線不提供加入指令。

已授權的 MCP 用戶端可以指定使用者名稱、主機和連接埠來開啟 SSH。只想自己使用時，執行 `channelterm ssh user@host --private`。兩種模式都使用 ChannelTerm 自己的 `ssh/known_hosts` 記住開發板的身分。 [SSH 使用流程](docs/getting-started/ssh-terminal.md)

## 同時為兩塊開發板除錯

開發板 A 繼續使用預設連接埠 `37099`。開發板 B 使用另一個 Host。請在三個終端機中分別執行下列指令，讓第一個指令持續執行，並將 `COM9` 和 `board-b.example` 換成開發板 B 的序列埠和位址。

```bash
channelterm mcp --transport http --listen 127.0.0.1:37999
channelterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
channelterm ssh root@board-b.example -p 22 --endpoint 37999
channelterm list --endpoint 37999
```

`--listen` 啟動 B 的 Host，`--endpoint 37999` 選取 `http://127.0.0.1:37999/mcp`，`-p` 指定開發板的 SSH 連接埠。要在同一個 AI 用戶端使用兩台 Host，分別選 HTTP 註冊，再重新載入用戶端。

```bash
channelterm init --mcp --name imx6ull --endpoint 37099
channelterm init --mcp --name rk3588 --endpoint 37999
```

註冊不會啟動 Host。Skills 只需安裝一套，引導 AI 在確認唯一目標後自動選取，有歧義時先詢問。兩台 Host 可能看見相同的設定檔。 [MCP](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

編號以 `list` 為準。兩邊都有 `SER-1` 時，先執行第一行查看候選，輸入 `q` 取消。第二行只關閉 B 的序列埠，所有共用此連線的視窗都會中斷。

```bash
channelterm close SER-1
channelterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

執行 `channelterm mcp --stop`，選擇 `127.0.0.1:37999`，核對剩餘工作階段後確認。也可直接執行 `channelterm mcp --stop --endpoint 37999`，兩者擇一。A 保持連線。`Ctrl+] q` 只離開目前的共用視窗。

自動探索僅限可管理的本機 Host。工作階段、編號和歷程各自獨立，同一帳號仍可能共用權杖、金鑰和設定。分開連接埠無法限制裝置存取權。 [本機 Host 管理](docs/reference/cli.md#local-host-management)

## 透過 SSH 傳輸檔案

使用 SFTP 傳輸及管理遠端檔案，或使用傳統 SCP 連線至相容的 POSIX 伺服器：

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

這些命令沿用 SSH 的金鑰/密碼驗證與主機核驗，使用獨立連線，不占用終端 Session。
覆寫現有檔案需要 `--overwrite`。目錄規則、取消行為及協定限制請見
[檔案傳輸](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)。

透過共用終端 Session 傳輸檔案使用輕量的 Linux-shell 協定。獨立 SSH 檔案連線使用 SFTP 或傳統 SCP。

## 透過共用 Session 傳輸檔案

同一個共用序列埠 Session 也能傳輸一般檔案與目錄，無需 AI 用戶端，也無需在板端另行安裝傳輸代理。在執行中的共用 `attach` 中，先按 `Ctrl+]`，再按 `f`，即可開啟引導式傳送/接收選單。目錄傳輸使用標準 tar 與帶確認、便於取消的資料區塊；相同操作也能透過命令完成：

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

傳輸需要閒置的 Linux shell，以及[檔案傳輸流程](docs/getting-started/file-transfer.md)列出的工具。傳輸會驗證 SHA-256，並選擇新名稱以避免覆寫既有目標。傳輸期間，在共用附件中按 `Ctrl+C` 會詢問是否取消；清理完成並釋放租約前，其他寫入者仍被阻擋。

## 使用 GDB 遠端除錯

依照除錯器到 Linux 程式的連線方式選擇方案。各方案均需使用相容目標的工具與相符的符號。

| 方案 | GDB 連線路徑 | 除錯時的主控台／Session |
| --- | --- | --- |
| [序列埠橋接](#序列埠-gdb-橋接windows--wsl2) | 工作站 GDB → ChannelTerm → 板端序列埠；下方以 Windows + WSL2 為例 | 由 GDB 占用，還原後繼續使用 |
| [序列埠主控台 + TCP](#共享序列埠主控台--網路-gdb-除錯) | 工作站 GDB → 板端網路；WSL2、Linux、Windows、macOS 均可使用相容的 GDB | 可繼續進行獨立的 shell／日誌操作 |
| [託管 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP 工具控制 GDB；Host、shell、工具與 ELF 須在同一原生 Linux 環境 | 所選 Session 在除錯期間被占用 |

### 序列埠 GDB 橋接：Windows + WSL2

**Windows 連序列埠，WSL2 跑 GDB，AI 協調遠端除錯。** Windows 上的 ChannelTerm Host 持有 COM 埠與共享 Session；WSL2 中支援目標架構的 GDB，透過 Linux 版 `channelterm rsp-client` 與經驗證的 TLS/TCP 橋接，連接板端 Linux gdbserver。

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

繼續使用 Windows 序列埠驅動程式與 Linux 工具鏈：序列埠裝置留在 Windows，板端也無需開放網路 GDB 連接埠。

1. 在 Windows 上執行 `channelterm init --mcp` 設定 AI 用戶端（選擇 HTTP），再連接開發板，例如 `channelterm serial COM8 --baud 115200`。序列埠參數以開發板實際設定為準，並保持所屬 Host 執行。
2. 按照[橋接準備步驟](docs/getting-started/gdb-debugging.md#prepare-and-open)儲存 TTY 狀態，在板端準備相容的 `gdbserver --once stdio`，再透過 MCP 呼叫 `debug_bridge_start`。AI 還需要程序執行工具，才能在 WSL2 中執行 GDB。
3. 在 WSL2 中使用 Linux 版 ChannelTerm、相容目標的 GDB 與相符的 ELF。將私密連線描述儲存為 WSL 檔案系統中的 `bridge.json`（`chmod 600`）。網路與路徑設定見 [WSL2 指南](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)。請替換下方檔案路徑：

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. 在 Windows 上用 `channelterm gdb-list` 或 `channelterm gdb-list --json` 查看橋接連接埠與狀態。GDB detach 後，確認板端已返回 shell，再帶入儲存的 TTY 狀態呼叫 `debug_bridge_restore`，恢復共享終端機使用。

使用此序列埠橋接時，AI 可透過 `debug_bridge_report` 將實際執行的命令與觀察結果回報到已連接終端機，方便你跟隨除錯。這些內容明確標記為 AI 報告，並非完整的 GDB 自動操作紀錄。

### 共享序列埠主控台 + 網路 GDB 除錯

序列埠供人與 AI 共享日誌與 shell 操作，GDB 除錯資料使用網路傳輸。序列埠 Host 與 GDB 可以在同一台電腦，也可以在不同電腦上，序列埠驅動程式與目標工具鏈可依各自環境選擇。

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

如果需要繼續在序列埠 shell 中執行命令，請讓 gdbserver 獨立於該互動 shell 執行。在工作站 GDB 中載入相符的 ELF，再透過受限網路依照下列範例連線（替換 `TARGET_IP` 與連接埠）。板端啟動、程式輸入輸出與 SSH 通道設定詳見[序列埠主控台 + TCP 流程](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)。

```text
(gdb) target remote TARGET_IP:2345
```

這條 TCP 路徑直接連接 gdbserver，不使用 `rsp-client` 或 `debug_bridge_*`。人與 AI 都能看到共享序列埠活動；外部 GDB 的命令與結果保留在除錯器自身輸出中，不會自動同步至序列埠視窗。

CI 使用真實 GDB/gdbserver 驗證 Linux PTY 上的託管 GDB/MI 與外部橋接。設定、相容性、SSH 方案與還原步驟見[完整流程](docs/getting-started/gdb-debugging.md)。

## 運作原理

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Session Host 擁有連線並管理 Session 生命週期。Serial 或 SSH Transport 建立協定無關的 Channel；Session 讀取該 Channel，在記憶體中保留有界的輸出、活動及事件，並序列化寫入。CLI 與 MCP 介面層重用相同的 Core 行為。醒目提示和 `AI` 活動區塊等顯示處理不會改變儲存的終端機原始資料。

讀取者擁有獨立游標。原始寫入會序列化，但不會協調 shell 命令的語意；應用層租約會在命令執行、檔案傳輸及除錯期間暫時阻擋其他寫入者。所有權與並行規則見[共用 Session](docs/getting-started/shared-session.md)。

`SER-1` 這類編號只在目前的服務中有效。停止服務會關閉它管理的所有連線。 [架構概觀](docs/architecture/overview.md)

## 設定

`config.toml` 儲存使用者維護的序列埠 Profile 與連線原則；`state.json` 是 ChannelTerm 自動維護的
裝置身分狀態；`http-auth-token` 是 MCP HTTP 用戶端的驗證密鑰，請勿分享或提交。

```powershell
# 儲存並重複使用序列埠 Profile。
channelterm serial COM8 --baud 115200 --save imx6ull
channelterm serial imx6ull

# 本次操作使用另一個 config.toml。
channelterm serial --config ./channelterm.toml --profile imx6ull
```

常用參數包括 `--profile`、`--save`、`--config`、`--port` 與 `--baud`；MCP Host 也支援
`--connection-policy ask|auto|deny`。`--config` 只會替換所選的 `config.toml`，不會移動預設的
`state.json` 或 `http-auth-token`。完整欄位、優先順序、驗證與持久化行為請參閱
[序列埠 Profile](docs/getting-started/serial-profiles.md)與[設定參考](docs/reference/configuration.md)。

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
