[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**用於日常操作與裝置除錯的序列埠及 SSH 終端機**

在 Windows、Linux 和 macOS 上，無須 AI 用戶端即可使用 GUI 或 CLI。獲授權的 Agent 可透過 MCP 自動讀取終端機輸出或執行獨立的 SSH 檔案傳輸。使用者可觀察裝置輸出並接管共用終端機。多個 Agent 可各自使用獨立憑證，分別授權與撤銷權限。

可以為序列埠或 SSH 目標命名並儲存，再指定哪些 Agent 憑證可以查詢它。Host 確認綁定後，Agent 可以使用暱稱讀取終端輸出、傳送原始輸入或傳輸檔案，各項操作分別授權。預設由使用者手動連線。管理員可以允許 Agent 在目前 Host 執行期間，或在指定 Host 重新啟動後，按需連線至已驗證的 SSH 目標。管理員也可分別預先授權終端操作，以及指定通訊協定和方向的檔案傳輸，讓 Agent 在 Host 重新啟動後發起新的工作。裝置工作不會重新執行。 管理員可在已儲存的 Channel 中查看各 Agent 的有效權限，一次撤銷某項操作的臨時與持久授權。無 GUI 時可使用 `channelterm grants`。 [管理已儲存的通道](docs/reference/cli.md#saved-channels)。

也可以讓 AI 使用 GDB 設定中斷點、逐步執行 Linux 程式、檢查變數。Windows 連序列埠、WSL2 跑 GDB；或保留共享序列埠主控台，讓 GDB 走開發板網路。Agent 要開啟外部 GDB 橋接，需取得目前序列埠登記的 `rsp` 授權。[選擇除錯方案](#gdb-debugging)。

> 本文是繁體中文入口。行為、參數與相容性以英文 [README](README.md)、目前原始碼及
> `channelterm --help` 為準。

對於短暫的啟動視窗，可由 Host 中斷 U-Boot 並確認提示符。排查失敗時可匯出診斷 ZIP，按需包含原始位元組。Agent 需要目前序列埠登錄上的 `uboot` 授權。 [U-Boot 與診斷操作流程](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

所有 Session 現在預設採用經過身分驗證的操作控制。新版 CLI/Electron 自動配合；舊寫入客戶端與無身分 stdio 需要遷移。人工接管先阻止衝突的終端操作，再執行復原。該終端的 Agent 輸入會暫停，直到使用者明確放行。另行授權的 SSH 檔案傳輸可在接管期間繼續或開始。無法確認恢復時可能關閉 Session；不重播被中斷的輸入。請參閱[遷移指南](docs/getting-started/http-authentication-migration.md#default-controlled-sessions)。

在 Electron 中，「禁止 AI 存取」可持續保護已儲存的連線，重新連線後仍然生效。暫時接管後，原 Agent 預設最多等待三分鐘，由使用者明確交還。請參閱[終端機清單與控制](docs/reference/gui-menus.md#terminal-directory-and-naming)。

在 Electron 歡迎頁開啟 **AI 整合**，即可將目前連線的 Host 註冊到 Codex、Claude Code 或 Pi。OpenCode 可手動設定。新 Agent 讀取終端需要明確授權，寫入預設關閉。在 **Agent 身分 → Agent 權限管理** 中可授予目前 Host 的裝置操作權限。[連接 Agent](docs/reference/gui-menus.md#ai-integration)。

## 為什麼使用 ChannelTerm？

保持終端機連線，讓 AI 使用同一條裝置連線協助操作：

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

每個觀察者都有獨立的輸出游標。已連線的 CLI 會預覽 Agent 的新輸入。Electron 顯示裝置輸出，活動面板顯示寫入來源與位元組數。 [外部除錯器的可見範圍](#gdb-debugging).

## 支援的能力

- **共享主控台：**人類 CLI 與 AI/MCP 用戶端共用一個序列埠或 SSH Session。
- **跟隨操作：** 在已連線的 CLI 中對照 Agent 輸入與裝置輸出。
- **除錯 Linux 程式：**支援託管 GDB、序列埠橋接或網路 GDB 流程。
- **傳輸檔案：**透過共享序列埠 Session 傳輸並驗證 SHA-256，也可使用獨立的 SFTP/SCP 連線。
- **一條命令接入：**`channelterm attach` 可自動建立本機共享 Host。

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

安裝時會顯示已安裝版本與目標版本，並保留編輯過的 Agent 定義。使用 `cterm registry list` 檢視定義，或用 `cterm registry add my-agent` 建立自訂草稿。[Agent Registry](docs/reference/cli.md#agent-registry)。

支援的桌面目標為 Windows、Linux、macOS 的 amd64/arm64。詳見
[從原始碼建置並安裝](docs/getting-started/build.md)、
[`install` / `uninstall` 完整契約](docs/reference/cli.md#install-and-uninstall)、
[設定位置](docs/reference/configuration.md)與[建置及測試](docs/development/building-and-testing.md)。

未簽署的候選版本已在 Windows amd64 和 Linux amd64（WSL2）通過受控試用驗證。[各平台驗證範圍與待驗項目](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc)。

## 快速開始：一條命令，一個終端機

列出偵測到的序列埠裝置、已儲存的 Profile，以及預設 HTTP Host 可用時其中的 Session：

```bash
channelterm list
```

Host 不必處於執行狀態。若無法連線，`list` 會將 MCP 回報為 offline，同時繼續顯示本機裝置與
Profile。

完整參數契約請參閱 [CLI 參考](docs/reference/cli.md#list)。

Agent 接入為選用步驟。僅由人操作時，可直接執行下方對應平台的終端機指令。 選擇 HTTP 可為已安裝的 Agent 註冊獨立身分。依提示從私有憑證檔案設定對應環境變數，再重新載入 Agent。手動設定或遠端 Agent 可使用 `channelterm agent add`。寫入需要明確授權。 [MCP](docs/getting-started/http-authentication-migration.md).

每次啟動 Host 時總閥門皆為關閉。操作人員執行 `channelterm valve open` 可放行已授權的 AI 裝置存取，執行 `channelterm valve close` 可再次阻擋。

```bash
channelterm init --mcp
```

選取目標 Agent 和傳輸方式，例如輸入 `1a` 選取第一列的 HTTP。確認後只設定該 Agent。即使 PATH 中沒有 Agent，也能輸入 `L` 查看完整清單，或輸入 `M` 查看手動設定說明。

接著只執行目前平台對應的一條命令：

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

這一條 `serial` 命令會開啟序列埠並讓目前終端機連入。如果預設端點沒有相容的 Host，它也會
自動啟動暫時的本機 HTTP MCP Session Host。啟動訊息會顯示 Session 的簡短參照與 ID。

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

若要讓 HTTP Agent 讀取此臨時終端的輸出，請為本次登錄授予讀取權限。重新連線後需再次授權。若要允許輸入，還需啟用該 Agent 的寫入權限，並為目前的登錄授予寫入權限。[設定臨時終端權限](docs/reference/cli.md#temporary-session-terminal-access).

快速使用時不必另外開一個終端機執行 MCP 伺服器。只要此附件保持執行，已設定的 HTTP MCP 用戶端
即可透過 `http://127.0.0.1:37099/mcp` 操作同一個 `SER-1`。建立暫時 Host 的附件離開後，該 Host
與其所有 Session 都會停止。

`--label board` 只是選用顯示名稱，不是識別碼。其他用戶端應使用 `SER-1` 或完整 Session ID。

### 關閉最後一個終端機後

連線前，先在獨立的終端機執行下列其中一條命令。下表假設使用預設設定，最後一個人工操作的終端機以 `Ctrl+] q Enter` 正常離開，且沒有其他用戶端或工作使用該 Session。

| 目標 | Host 啟動命令 | 結果 |
| --- | --- | --- |
| 用完釋放序列埠 | `channelterm mcp --transport http` | 序列埠會立即釋放。SSH Session 也會關閉，無法接回原來的 shell。Host 完全閒置約 30 秒後結束。 |
| 只保留 Host 等待下次連線 | `channelterm mcp --transport http --idle-exit-timeout 0s` | Host 繼續監聽，立即釋放序列埠或 SSH Session。下次 SSH 連線會開啟新的 shell。 |
| 保留 Host 與現有的 Session | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | 序列埠仍被占用。只要 Host 與 SSH 連線仍在運作，就能接回原來的 SSH shell。 |

Host 顯示 `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp` 後即可接受連線，之後可能沒有輸出。要使用 SSH，請在另一個終端機執行 `channelterm ssh user@host.example --shared`。要接回保留的 shell，請使用先前顯示的 Session 參照，例如 `channelterm attach SSH-1`。在 Host 終端機按 `Ctrl+C` 會關閉其所有 Session。

### 常用方式

| 目標 | 命令 |
| --- | --- |
| 開啟共用序列埠 Session，並自動啟動暫時 Host | `channelterm serial COM8 --baud 115200` |
| 為支援的 AI 用戶端設定共用 HTTP Host | `channelterm init --mcp` |
| 列出或加入既有 Session | `channelterm list --kind session`，接著執行 `channelterm attach SER-1` |
| 開啟不透過 MCP 共用的私有序列埠 | `channelterm serial COM8 --private --baud 115200` |
| 觀察結構化 Session 活動 | `channelterm events SER-1` |
| 在目前共用附件中開啟引導式檔案傳輸選單 | 先按 `Ctrl+]`，再按 `3 Enter` |
| 透過共用 Session 傳送或接收檔案 | `channelterm file send firmware.bin --session SER-1` 或 `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

一般終端機操作期間（未處於檔案傳輸或除錯接管狀態）：

```text
Ctrl+C      將 0x03 傳送到遠端終端
Ctrl+] q Enter    離開目前 CLI；若它擁有暫時 Host，該 Host 也會停止
Ctrl+] ? Enter    顯示本機跳脫說明
```

在 `cterm serial list` 中輸入 `1n=Bench` 可為第一列裝置命名。核對端點並確認後，即使 Host 離線也能儲存設定檔與 Channel。SSH 設定檔沿用相同的名稱欄位。

完整本機快捷鍵見 [CLI 參考](docs/reference/cli.md#attach)；用戶端設定與 Agent 存取操作員已開啟的 Session 的流程見 [MCP 使用流程](docs/getting-started/mcp-server.md)。

在獨立終端執行 `channelterm agent activity --watch`，或在桌面應用程式開啟 **檢視 > Agent 活動**，即可查看已註冊 Agent 的呼叫。兩者共用同一個 Host 快照。[監控 Agent 活動](docs/getting-started/mcp-server.md#monitor-agent-activity)。

若要取得可重複使用的工作流程指引，請在支援 Agent Skills 的客戶端中安裝儲存庫內附的
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)。
`channelterm init --mcp` 只會設定 MCP 客戶端，不會安裝 Skill。

HTTP Host 要求已註冊的 Bearer 憑據，預設僅監聽回環位址。本機 CLI/Electron 使用獨立管理憑據，AI 使用獨立憑據並明確取得寫入授權。也可以[監聽可信任的區域網路](docs/getting-started/mcp-server.md#listen-on-a-lan)；遠端用戶端透過 `Authorization` 傳送自己的憑據。請勿在缺少 TLS 和額外網路存取控制的情況下公開端點。

<a id="使用情境"></a>
<a id="嵌入式-linux-除錯"></a>
<a id="ai-操作人類觀察"></a>
<a id="人類介入"></a>

## 共用終端機實際範例

執行此範例前，請在 Host 上允許該 Agent 寫入，核實終端登錄後再授予它 `exec` 權限。

在執行作業的 Host 上開啟 Master Valve，確認 Channel Valve 狀態，再用 `channelterm collab start` 為該 Agent 和本次終端機登錄核准 `terminal.exec`。使用同一 Agent 憑證的用戶端共用這次核准，Host 重新啟動後核准即失效。[CLI 操作流程](docs/reference/cli.md#approve-an-agent-on-a-terminal)。

本例使用可傳送終端機控制中繼資料的用戶端。僅傳送目標與命令的標準 MCP 用戶端，目前無法執行 `terminal_exec`。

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

使用已授權的私鑰（加密私鑰會提示輸入口令），或依提示輸入登入密碼，兩者均不儲存。首次連線至未知伺服器時，核驗顯示的指紋後輸入
`yes`，將伺服器公鑰儲存至 `~/.ssh/known_hosts`；已知伺服器的金鑰發生變更時拒絕連線。互動提示需要實際終端機：

```bash
# 終端機 1：開啟 shell，在遠端提示符下執行 uname -a。
channelterm ssh user@192.168.1.50

# 終端機 2：查看並使用同一個 shell。
channelterm attach SSH-1

# 在第三個終端機中，使用同一個 Host 連線到另一台 SSH 主機。
channelterm ssh user@192.168.1.51 --shared
```

保持第一個命令執行；結束它會關閉該 Host 及其 Session。預設本機共用連接埠必須閒置；若已占用，可用 `--listen` 指定另一個 Host，並使用輸出中的 attach endpoint。私鑰路徑、主機驗證、連接埠與目前限制見 [SSH 使用流程](docs/getting-started/ssh-terminal.md)。

## 透過 SSH 傳輸檔案

使用 SFTP 傳輸及管理遠端檔案，或使用傳統 SCP 連線至相容的 POSIX 伺服器：

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

Electron GUI 可從已開啟 SSH Session 的傳送/接收選單顯示 SFTP/SCP 進度並取消傳輸。
單一 SFTP 檔案可勾選續傳選項，或在原 CLI 命令後加 `--resume` 重試；續傳會核對既有部分
並驗證完整檔案。SCP 和目錄暫不支援續傳。詳見
[SSH 檔案傳輸流程](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume)。

這些命令沿用 SSH 的金鑰/密碼驗證與主機核驗，使用獨立連線，不占用終端 Session。
覆寫現有檔案需要 `--overwrite`。目錄規則、取消行為及協定限制請見
[檔案傳輸](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)。

透過共用終端 Session 傳輸檔案使用輕量的 Linux-shell 協定。獨立 SSH 檔案連線使用 SFTP 或傳統 SCP。

<a id="ai檔案與本機控制"></a>

## 透過共用 Session 傳輸檔案

同一個共用序列埠 Session 也能傳輸一般檔案與目錄，無需 AI 用戶端，也無需在板端另行安裝傳輸代理。在執行中的共用 `attach` 中，先按 `Ctrl+]`，再按 `3 Enter`，即可開啟引導式傳送/接收選單。目錄傳輸使用標準 tar 與帶確認、便於取消的資料區塊；相同操作也能透過命令完成：

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

傳輸需要閒置的 Linux shell，以及[檔案傳輸流程](docs/getting-started/file-transfer.md)列出的工具。傳輸會驗證 SHA-256，並選擇新名稱以避免覆寫既有目標。傳輸期間，在共用附件中按 `Ctrl+C` 會詢問是否取消；清理完成並釋放租約前，其他寫入者仍被阻擋。

GUI 與 CLI 檔案傳輸預設使用 Base64，裝置需提供 `base64` 和 `tr`。
僅在不使用 XON/XOFF 的相容八位元連線上選擇 `--wire raw`；檔案內容保持不變。

可選斷點續傳支援檔案和資料夾雙向傳輸，GUI／Host 重啟後也可手動恢復。勾選 GUI 保留斷點，或使用 `--resumable`，再執行 `file resume JOB_ID --session SESSION`。快照、校驗和最終發佈結果不確定時的處理見[續傳流程](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)。

AI 用戶端可透過統一的 `file_transfer` MCP 工具，經由序列埠或 SSH 傳輸 Host 本機的單一檔案、
多選檔案、目錄及可選的 TAR/gzip 封存檔。使用前需設定專用的 Host 傳輸目錄，並為該用戶端授權目標、協定及傳輸方向。參見
[託管傳輸流程](docs/getting-started/file-transfer.md#managed-mcp-transfers)。
授權指定 Session 後，Agent 可重用現有 SSH 登入進行 SCP 或 SFTP 傳輸，無需取得認證憑證。

<a id="gdb-debugging"></a>

## 使用 GDB 遠端除錯

依照除錯器到 Linux 程式的連線方式選擇方案。各方案均需使用相容目標的工具與相符的符號。

| 方案 | GDB 連線路徑 | 除錯時的主控台／Session |
| --- | --- | --- |
| [序列埠橋接](#gdb-serial-bridge) | 工作站 GDB → ChannelTerm → 板端序列埠；下方以 Windows + WSL2 為例 | 由 GDB 占用，還原後繼續使用 |
| [序列埠主控台 + TCP](#gdb-serial-tcp) | 工作站 GDB → 板端網路；WSL2、Linux、Windows、macOS 均可使用相容的 GDB | 可繼續進行獨立的 shell／日誌操作 |
| [託管 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP 工具控制 GDB；Host、shell、工具與 ELF 須在同一原生 Linux 環境。本機操作者或未受委派的人類管理員；Host 和 shell 以非 root 使用者執行，一般 Agent 的目標授權尚未開放 | 所選 Session 在除錯期間被占用 |

<a id="gdb-serial-bridge"></a>

### 序列埠 GDB 橋接：Windows + WSL2

**Windows 連序列埠，WSL2 跑 GDB，AI 協調遠端除錯。** Windows 上的 ChannelTerm Host 持有 COM 埠與共享 Session；WSL2 中支援目標架構的 GDB，透過 Linux 版 `channelterm rsp-client` 與經驗證的 TLS/TCP 橋接，連接板端 Linux gdbserver。

**控制與觀察**

```mermaid
flowchart TB
    AI["AI 用戶端"]
    Human["人類終端機"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>符合目標架構的<br/>GDB"]
    AI -->|"MCP：<br/>準備與管理橋接"| Host
    AI -->|"程序工具：<br/>操作 GDB"| GDB
    Human ---|"attach / AI 報告"| Host
```

**RSP 資料通路**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>符合目標架構的<br/>GDB"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>COM 序列埠"]
    Board["Linux 開發板<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"序列埠 RSP"| Board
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

4. 在 Windows 上用 `channelterm debug list` 或 `channelterm debug list --json` 查看橋接連接埠與狀態。GDB detach 後，確認板端已返回 shell，再帶入儲存的 TTY 狀態呼叫 `debug_bridge_restore`，恢復共享終端機使用。

使用此序列埠橋接時，AI 可透過 `debug_bridge_report` 將實際執行的命令與觀察結果回報到已連接終端機，方便你跟隨除錯。這些內容明確標記為 AI 報告，並非完整的 GDB 自動操作紀錄。

<a id="gdb-serial-tcp"></a>

### 共享序列埠主控台 + 網路 GDB 除錯

序列埠供人與 AI 共享日誌與 shell 操作，GDB 除錯資料使用網路傳輸。序列埠 Host 與 GDB 可以在同一台電腦，也可以在不同電腦上，序列埠驅動程式與目標工具鏈可依各自環境選擇。

```mermaid
flowchart TB
    AI["AI 用戶端"]
    Human["人類終端機"]
    Host["ChannelTerm Host"]
    GDB["工作站 GDB<br/>WSL2 / Linux<br/>Windows / macOS"]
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

`SER-1` 等共用參照僅在所屬 Host 程序內有效。停止 Host 會關閉其 Sessions。後來加入的連線可以單獨退出，但退出擁有臨時 Host 的連線或建立 Host 的 SSH 命令時，也會關閉其 Sessions。各層職責見[架構概觀](docs/architecture/overview.md)。

## 設定

`config.toml` 儲存使用者預設值。序列埠與 SSH 設定檔分別存放在所選設定檔旁的 `connections/serial.toml` 與 `connections/ssh.toml`。`state.json` 儲存裝置身分狀態。`http-host.json` 透過公開 Host ID 定位獨立 HTTP 用戶端註冊表。用戶端 token 是私密憑據，請勿分享或提交。

```powershell
# 儲存並重複使用序列埠 Profile。
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# 本次操作使用另一個 config.toml。
channelterm config --config ./channelterm.toml serial list
```

[序列埠 Profile](docs/getting-started/serial-profiles.md) · [設定參考](docs/reference/configuration.md)

## 文件

- [文件索引](docs/README.md)
- [Electron GUI 原型與開發](docs/development/electron-gui.md) — 自動連線或啟動預設本機 Host，直接在 GUI 中建立序列埠和 SSH 工作階段。 支援瀏覽裝置目錄、序列埠雙向傳輸檔案及資料夾，並顯示 GUI 進度。 支援多個視窗及終端分頁，並可將分頁移至新視窗而不關閉共用工作階段。 可調整分頁順序，並使用左右或上下兩個終端檢視，各自保有獨立輸出游標。

在 **AI Integration** 中可註冊 Agent、檢查 MCP 設定，並確認修復所選身分的設定。 [設定與修復](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

本機未簽署的[桌面套件](docs/development/electron-gui.md#local-desktop-packages)包含 Electron 和相符的 Host/CLI 輔助程式，使用者無需安裝 Node 或 Go。已有 Windows x64 ZIP 與每使用者安裝程式檢查；其他原生目標及真實裝置仍需驗收。尚未設定簽署與桌面發佈。

HTTP Host 預設會釋放無人使用的 Session，並在閒置後結束。若需要讓 MCP 在背景等候連線，可在 GUI 的 Host 設定中開啟。 [閒置策略與遷移](docs/reference/configuration.md#host-idle-policy)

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

序列埠與 SSH PTY shell 已實作為 Transport；專用 SFTP 與傳統 SCP 檔案用戶端也已提供。任意 SSH exec 與 Telnet仍是未來方向，不屬於已實作功能或版本承諾。

ChannelTerm 目前尚未實作 JTAG/OpenOCD、虛擬序列埠裝置、內建 AI 或多 Agent 協作調度。

## 授權

ChannelTerm 採用 [Apache License 2.0](LICENSE)。
