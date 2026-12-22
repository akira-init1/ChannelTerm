[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**AI と一緒にボードをデバッグ。同じ端末で作業を続ける。**

ChannelTerm は、あなたと AI クライアントで実際のシリアル端末や SSH 端末を共有します。同じデバイス出力を読み、AI の端末コマンドを確認し、交代でボードを操作できます。Windows、Linux、macOS に対応し、MCP で外部 AI クライアントと接続します。

> この文書は日本語版の入口です。動作、オプション、互換性については、英語版
> [README](README.md)、現在のソースコード、および `channelterm --help` が基準です。

[デモ](#demos) · [インストールとアンインストール](#インストールとアンインストール) · [クイックスタート](#クイックスタート) · [⭐ AI クライアントの設定](#ai-client) · [1 つの Host で複数のボードを同時にデバッグする](#1-つの-host-で複数のボードを同時にデバッグする) · [複数の Host でセッションを分離する](#複数の-host-でセッションを分離する) · [ファイル転送](#ファイル転送) · [GDB によるリモートデバッグ](#gdb-によるリモートデバッグ)

<a id="demos"></a>

## AI と端末を共有する

どちらのデモも実際の端末でサンプルデータを再生しています。`AI` 欄には AI が送ったコマンドが表示されます。自分のコマンドはシェルのプロンプトに入力します。

### シリアルから SSH へ切り替える · Windows Terminal × Jetson Nano

1. `COM4` に接続します。AI が `uname -m` で CPU アーキテクチャを確認したら、続けて `hostname` を実行します。
2. `Ctrl+]`、`q` の順に押してセッションから離れます。`Detached.` と表示されたら、同じ PowerShell ウィンドウから SSH で同じボードに接続します。
3. AI が `eth0` の状態を確認した後、IPv4 アドレスを調べます。下部の表示が `SER-1` から `SSH-1` に変わります。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="シリアルから SSH へ切り替える · Windows Terminal × Jetson Nano"></a>
</p>

### カメラドライバーの障害を調べる · VS Code × i.MX 95

1. シリアル経由で診断スクリプト `probe.sh` をボードに送ります。
2. AI がスクリプトを実行し、IMX219 のチップ ID の読み取り失敗を確認します。続く確認コマンドの出力 `unbound` は、ドライバーがデバイスにバインドされていないことを示します。
3. `probe.log` をダウンロードします。送受信のたびに表示される `MATCH` は、両端のファイルの SHA-256 が一致したことを示します。

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="カメラドライバーの障害を調べる · VS Code × i.MX 95"></a>
</p>

<details>
<summary>AI のコマンド表示とシェルの履歴</summary>

実際の出力はデバイスによって異なります。CLI はセッションイベントをもとに `AI` ブロックをローカルに表示します。このブロックはデバイスのバイトストリームにも、保存される端末出力にも含まれません。

Bash が入力待ちのときに `terminal_exec` を使うと、AI のコマンドは現在のシェルの履歴に残りません。キー入力をそのまま送信する場合や対話型プログラムを操作する場合は、`terminal_write` がデバイス本来のエコーと履歴の動作を保ちます。

</details>

## 主な機能

| 用途 | できること |
| --- | --- |
| [Linux プログラムのデバッグ](#gdb-によるリモートデバッグ) | 管理対象の GDB、シリアルブリッジ、ネットワーク経由の GDB を利用できます。 |
| [カーネル診断](#ai-client) | [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) で起動失敗、ドライバー障害、カーネルクラッシュを調べます。 |
| [ファイル転送](#ファイル転送) | シリアル転送を SHA-256 で検証するか、専用の SFTP/SCP 接続を使用します。 |
| [複数ボードのデバッグ](#複数の-host-でセッションを分離する) | ボードごとにローカル MCP Host を割り当て、1 セットの [Skills](#ai-によるデバイスの選択) で複数の Host から対象を選べます。 |

短い起動待ち時間でも、Host が U-Boot を中断し、プロンプトを確認できます。障害調査用の診断 ZIP を出力でき、生バイトの収録は任意です。[U-Boot と診断の手順](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

## インストールとアンインストール

### 対応プラットフォーム

| OS | 最低バージョン | アーキテクチャ |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | カーネル 3.2 | `amd64` |
| Linux | カーネル 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

表の[最低バージョン](docs/development/building-and-testing.md#minimum-host-os-versions)は、Go 1.26.x でビルドした ChannelTerm を実行するコンピューターに適用されます。接続先のボードは別の OS でも構いません。

### ダウンロード

[Releases](https://github.com/akira-init1/ChannelTerm/releases/latest) から OS に合うアーカイブをダウンロードします。ファイル名の `<version>` は先頭の `v` を除いたバージョン、`<arch>` は `amd64` または `arm64` です。

| OS | アーカイブ |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

同じリリースの `SHA256SUMS` でアーカイブを検証してから展開します。

### インストール

展開先で OS に合うコマンドを実行します。ファイル名の変更や Go のインストールは不要です。

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

新しい端末で `cterm version` を実行します。現在のユーザーは `channelterm` と短縮名 `cterm` の両方を使用できます。

[ソースからビルド](docs/getting-started/build.md) · [インストールオプション](docs/reference/cli.md#install-and-uninstall)

### アンインストール

インストーラーが追加したコマンドと PATH の項目を削除します。ユーザーデータは残ります。

```bash
cterm uninstall
```

既定の設定、デバイスの状態、ローカル HTTP トークンも削除するには、次のコマンドを実行して確認に応答します。SSH 鍵ファイルと AI クライアントの登録は残ります。

```bash
cterm uninstall --purge
```

## クイックスタート

シリアルまたは SSH を選びます。接続に必要な場合は既定のローカル Host が起動します。

| コマンド | 端末に表示される内容 |
| --- | --- |
| `cterm serial list` | 検出されたシリアルポートと保存済みプロファイル |
| `cterm ssh list` | 接続中の SSH セッションと保存済みの接続先 |
| `cterm list` | ローカルデバイス、保存済みプロファイル、現在のセッション |

### シリアル

OS に合ったコマンドを 1 つ選び、ポートとボーレートをボードに合わせます。初回接続時に設定を `imx6ull` として保存します。

| OS | コマンド |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

`Ctrl+] q` で端末を切り離します。`cterm serial` で検出されたポートと保存済みのプロファイルを確認し、`cterm serial imx6ull` で元のセッションに参加するか再接続します。空いているポートを共有せずに使う場合は `--private` を付けます。

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

アカウントとアドレスを置き換えてください。SSH の既定ポートは `22` です。別のポートは `-p 2222` のように指定します。初回接続時やサーバー鍵の変更時は、承認前にフィンガープリントを確認します。パスワードは端末でのみ入力します。

```bash
cterm ssh root@192.0.2.8
```

対応端末では、固定されたステータス行の上で出力がスクロールします。

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

`--label imx6ull` を指定すると、セッション参照の前に名前が表示されます。別名で再接続するには、`Ctrl+] s` でこの SSH 接続を `imx6ull` として保存します。次回は `cterm ssh imx6ull` を実行します。

`cterm ssh root@192.0.2.8 --private` で開いたシェルには他のクライアントは参加できません。

### 切り離し、保持、再接続

`Ctrl+]` でメニューを開き、`q` で切り離します。

**Agent に接続を引き継ぐには** `Ctrl+]` を押し、`k` で `Keep: On` にしてから `q` を押します。戻るには `cterm list -i` を実行し、↑↓ でセッションを選んで Enter を押します。一覧では `k` で保持を切り替え、`x` で確認後に全員の接続を閉じ、`q` で一覧を終了します。

| 目的 | コマンド |
| --- | --- |
| 現在の Host が動作し続ける理由を確認 | `cterm mcp status` または `cterm mcp status --watch` |
| 次回起動時の設定を確認 | `cterm mcp config show` |
| 個別のセッションを保持または解除 | `cterm keep SER-1` または `cterm unkeep SER-1` |
| 再接続まで 30 秒待つ | `cterm mcp config set idle-timeout 30` |
| オンデマンド起動の Host で Agent が開いたセッションに端末が接続するまでのアイドル時間（既定 300 秒） | `cterm mcp config set agent-idle-timeout 300` |
| 切り離したセッションを常に保持 | `cterm mcp config set keep-detached true` |
| 切り離し後の自動解放を有効に戻す（既定） | `cterm mcp config set keep-detached false` |
| 待ち時間を 0 秒に戻す（既定） | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** 最後のウィンドウを切り離しても Host とセッションは動作を続けます。シリアルポートは使用中のままで、SSH 接続も維持されます。
- **v0.6.0** オンデマンドで起動した Host は、既定では最後のウィンドウを閉じるとすぐにポートを解放するか SSH を切断し、ほかにセッションや処理がなければ終了します。処理中は `Ctrl+] q` の後に `q` で切断、`k` で接続を保持して離脱、`Esc` でキャンセルできます。ウィンドウを直接閉じると確認がなく、Keep が無効なら処理が中断されることがあります。

`idle-timeout` はセッションがアイドル状態になってからの待ち時間（秒）です。`0`（既定）ならすぐに終了し、`30` なら 30 秒以内に再接続できます。設定は次回の Host 起動時に反映されます。手動、ログイン時、システム起動時に開始した Host は常駐します。

[セッションの操作 (`cterm list --interactive`)](docs/reference/cli.md#list) · [自動解放の設定](docs/reference/configuration.md#automatic-host-lifetime)

### 別の端末から参加する

`cterm list` で実際の参照名を確認するか、表示された `Attach:` のコマンドをコピーします。以下はどちらか一方を実行します。

```bash
cterm attach SER-1
cterm attach SSH-1
```

**転送・デバッグ時以外の端末操作**

```text
Ctrl+C      リモート端末へ 0x03 を送信
Ctrl+]      ターミナルメニューを開く
Ctrl+] b    ボーレートを確定後すぐに反映（自動保存なし）
Ctrl+] e    このウィンドウの文字コードを選択
Ctrl+] n    現在のセッションの別名だけを変更
Ctrl+] s    接続内容を確認して config.toml に保存
Ctrl+] k    一時保持を切り替える
Ctrl+] x    全員のセッションを閉じる前に確認
Ctrl+] q    このウィンドウから切り離す
Ctrl+] ?    ローカルのエスケープヘルプを表示
```

接続に別名がない場合は `Ctrl+] s` を押し、`Alias>` に `imx6ull` と入力して Enter で内容を確認します。もう一度 Enter を押すと保存、Esc を押すとキャンセルできます。`Modified` は現在の設定が保存済みのプロファイルと異なることを示します。差分を確認し、`y` で更新します。[シリアルメニューの操作例](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

プロファイルの上書きや共有ポートのボーレート変更は `y` で確定、Esc でキャンセルします。Enter を押しても確認画面は開いたままです。`Unavailable` はプロファイルを確認できなかったことを示します。

### Host の常駐と自動起動

| モード | 用途 | 起動方法 |
| --- | --- | --- |
| オンデマンド（既定） | ときどきデバッグし、使い終わったら自動終了 | シリアルまたは SSH で接続 |
| バックグラウンド常駐 | 端末を閉じた後も Agent から接続できるようにする | Host の停止中に `cterm mcp start` |
| ログイン時 | ログインするたびに自動起動 | `cterm mcp autostart enable` |
| システム起動時 | ログインせずに無人で運用 | `cterm mcp autostart enable --boot` |

`cterm mcp status` で稼働状況を確認し、`cterm mcp stop` で Host とすべてのセッションを停止します。

先に `cterm install` を実行し、自動起動の方法をどちらか一つ選びます。`enable` を `status` に変えると設定を確認でき、`disable` に変えると解除できます。[システム起動時の自動起動には管理者権限が必要です](docs/reference/cli.md#host-autostart)。

<a id="ai-client"></a>

## ⭐ AI クライアントの設定

```bash
cterm init --mcp
```

Enter で HTTP を選び、検出されたクライアント（Codex、Claude Code、OpenCode、Zoo Code）を再読み込みします。生成された設定は共有しないでください。登録時に Host の起動や Skills のインストールは行われません。

共有 stdio を使うには `3` を選びます。Host が停止中の場合は、Agent に `host_start` の呼び出しを依頼し、クライアントで今回の起動を承認します。確認に対応していない場合は、ローカルで `cterm mcp start` を実行してください。

複数の Host に接続する場合でも、クライアントごとに一度だけ[必要な Skills をインストール](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)します。

| Skill | 用途 |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | 共有シリアルコンソールの診断 |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | SSH 接続先の検索とシェルの起動・再利用 |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | CLI によるファイル転送と検証 |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | GDB の接続方法の選択と Linux プログラムのデバッグ |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Linux の起動障害、ドライバーの不具合、カーネルクラッシュを調査 |

既定の HTTP Host は `127.0.0.1:37099` で待ち受け、トークンを要求します。[LAN 接続](docs/getting-started/mcp-server.md#listen-on-a-lan)には TLS とアクセス制限を使ってください。

クライアントに [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401) が表示されたら、選択した MCP 接続先と Bearer トークンを確認してください。

## 1 つの Host で複数のボードを同時にデバッグする

1 つの Host で 4 台のデバイスの独立した 5 つのセッションを管理します。デバイス A のシリアルコンソール（`SER-1`）を開いたまま、AI と `SSH-1` を共有できます。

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

各クライアントは独立して読むため、AI が読んでも人間が見ている出力は消費されません。ChannelTerm は AI の端末書き込みを表示します。外部デバッガーには別の[表示範囲](#gdb-によるリモートデバッグ)があります。

## 複数の Host でセッションを分離する

複数のボードを同時にデバッグするには、Host は 1 つで十分です。プロジェクトごとにセッションを分けるには、それぞれ異なるポートでローカル MCP Host を起動します。複数の Host が設定や認証情報を共有する場合があるため、ポートを分けるだけではアクセス権限を分離できません。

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

ボード A は既定のポート `37099` の Host を引き続き使います。ボード B 用に、次のコマンドをそれぞれ別のターミナルで実行します。最初のコマンドは起動したままにし、`COM9` と `board-b.example` はボード B のポートとアドレスに置き換えてください。

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` で B の Host を起動し、`--endpoint 37999` で `http://127.0.0.1:37999/mcp` を選びます。`-p` はボード側の SSH ポートです。

A が `channelterm` として登録済みなら、B だけを HTTP で追加し、クライアントを再読み込みします。[名前付き登録](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### AI によるデバイスの選択

Skills は出力を読む前にデバイスと接続方式を確認するよう AI に指示します。登録名や保存した別名だけでは現在のセッションを特定できません。

| 依頼または状況 | 期待される動作 |
| --- | --- |
| `rk3588` のシリアル出力を読む | 別名が `COM9` に対応することを確認し、B の該当セッションだけを読む。 |
| `SER-1` を読む | 読み取り前にどちらの Host を使うか尋ねる。 |
| シリアルの別名だけで SSH 接続を依頼 | 他のシェルに触れず、SSH 接続先を尋ねる。 |
| Host B がオフライン | 操作を中断し、復帰後に B を再確認する。A には切り替えない。 |

### セッションの終了と Host の停止

番号は `list` で確認します。両方に `SER-1` がある場合、1 行目で候補を確認して `q` で取り消します。2 行目は B のシリアル接続だけを全員分閉じます。

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

`cterm mcp --stop` で `127.0.0.1:37999` を選び、残るセッションを確認して停止します。代わりに `cterm mcp --stop --endpoint 37999` でも停止できます。A は動作を続けます。

検出対象は管理可能なローカル Host のみです。セッション、番号、履歴は個別ですが、同じアカウントではトークン、鍵、設定を共有する場合があります。ポートを分けても機器へのアクセス権は分離されません。 [ローカル Host の管理](docs/reference/cli.md#local-host-management)

## SSH 鍵の管理

### 既定の鍵

`cterm setup key` でボードへのログイン用の鍵を作り、公開鍵を表示します。ボードの対象アカウントの `~/.ssh/authorized_keys` に一度追加すれば、SSH、SFTP、SCP、MCP から使えます。もう一度実行すると同じ公開鍵を表示します。

ChannelTerm は[設定ディレクトリ](docs/reference/configuration.md#paths)配下の `ssh/identities/` に鍵ファイルを保存します。Windows では `%APPDATA%\channelterm\ssh\identities\` です。

既定の秘密鍵は `ChannelTerm_ed25519`、公開鍵は `ChannelTerm_ed25519.pub` です。`config.toml` への登録は不要です。ボードには公開鍵だけをコピーしてください。

### 既存の鍵をインポートする（任意）

別の鍵でログインできる場合は、次の例の Windows パスと `board.example` を置き換えます。`--import` は元のファイルを残し、鍵を `ssh/identities/` に `vendor_key` という名前でコピーします。`cterm ssh key bind` はアカウント、ホスト、ポートの組み合わせに対して鍵の名前だけを `config.toml` に記録します。

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### 新規ログイン時の鍵の選択

`-i PATH` で指定した鍵が接続先の関連付けより優先されます。どちらもなければ既定の鍵を使います。既定の鍵がなく、サーバーがパスワード認証を許可している場合は、ローカル端末でパスワードを入力できます。関連付けた鍵が見つからない場合はエラーになります。

`cterm ssh list` で接続中の宛先、保存済みの別名、鍵の関連付け、次回ログインに使う鍵を確認できます。[SSH ログインとホストの検証](docs/getting-started/ssh-terminal.md)

## ファイル転送

### シリアル · SER-1

共有シリアル端末で `Ctrl+] f` を押して転送メニューを開くか、別のウィンドウで次のコマンドを実行します。

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

転送には、待機中の Linux シェルと[ファイル転送ガイド](docs/getting-started/file-transfer.md)に記載されたツールが必要です。SHA-256 を検証し、既存の宛先を上書きせず新しい名前を選びます。転送中に共有アタッチメントで `Ctrl+C` を押すとキャンセルの確認が表示されます。後処理がリースを解放するまで、他の書き込みはブロックされます。

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

SSH と同じ鍵・パスワード認証とホスト検証を使い、端末 Session とは独立した接続で動作します。
既存ファイルの上書きには `--overwrite` が必要です。ディレクトリの扱い、キャンセル、制限は
[ファイル転送](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)を参照してください。

## GDB によるリモートデバッグ

デバッガーから Linux プログラムへの接続方式を選びます。いずれもターゲット対応ツールと一致するシンボルが必要です。

| 方式 | GDB の接続経路 | デバッグ中のコンソール／Session |
| --- | --- | --- |
| [シリアルブリッジ](#シリアル-gdb-ブリッジwindows--wsl2) | ワークステーション GDB → ChannelTerm → ボードのシリアル；下記は Windows + WSL2 の例 | 復元まで GDB が占有 |
| [シリアルコンソール + TCP](#共有シリアルコンソール--ethernet-経由の-gdb) | ワークステーション GDB → ボードのネットワーク；対応 GDB があれば WSL2、Linux、Windows、macOS | 独立したシェル／ログ操作に利用可能 |
| [管理型 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP が GDB を操作；Host、シェル、ツール、ELF は同一ネイティブ Linux 環境 | 選択した Session をデバッグ中は占有 |

### シリアル GDB ブリッジ：Windows + WSL2

```mermaid
flowchart LR
    AI["AI クライアント"]
    Human["人間の端末"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM ポート"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["ターゲット対応 GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux ボード / gdbserver"]
    AI -->|"MCP：準備と管理"| Host
    AI -->|"プロセスツール：GDB 操作"| GDB
    Human ---|"attach / AI レポート"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"シリアル RSP"| Board
```

[シリアルブリッジの準備](docs/getting-started/gdb-debugging.md#prepare-and-open) · [WSL2 から GDB を接続](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

このシリアルブリッジでは、AI が実際のコマンドや観測結果を `debug_bridge_report` で接続中の端末に報告できます。AI レポートと明示され、GDB の完全な自動記録ではありません。

### 共有シリアルコンソール + Ethernet 経由の GDB

```mermaid
flowchart LR
    AI["AI クライアント"]
    Human["人間の端末"]
    Host["ChannelTerm Host"]
    GDB["ワークステーション GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux ボード"]
        Console["シリアルシェル / ログ"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"プロセスツール：GDB 操作"| GDB
    Host <-->|"シリアル"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

[TCP で接続](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

この TCP 構成は `rsp-client` や `debug_bridge_*` を使わず、gdbserver に直接接続します。人間と AI は共有シリアルの活動を確認できますが、外部 GDB のコマンドと結果はデバッガー側の出力に残り、シリアル端末へ自動転送されません。

## 仕組み

`SER-1` などの番号は、その Host 内で有効です。Host を停止すると、そこにあるすべてのセッションが閉じます。 [アーキテクチャ概要](docs/architecture/overview.md)

読み手ごとに独立したカーソルを使います。生の書き込みは直列化されますが、シェルコマンドの意味までは調整しません。コマンド実行、転送、デバッグ中は、アプリケーションのリースが他の書き込みを一時的にブロックします。所有権と並行性については[共有 Session](docs/getting-started/shared-session.md)を参照してください。

## 設定

`config.toml` にはシリアルプロファイル、接続ポリシー、SSH の別名、鍵の関連付けが保存されます。接続を保存すると、[現在のウィンドウの文字コード](docs/reference/configuration.md#connection-aliases)も別名ごとに記録されます。同じ別名でもシリアルと SSH の文字コードは別々に保存されます。SSH パスワードは設定ファイルに書き込まれません。

以下はアカウント、ホスト、ポートで管理対象の鍵を選ぶ例です。関連付けには鍵の名前だけを記録します。

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` はデバイスの識別情報を管理します。`http-auth-token` は秘密にしてください。[シリアルプロファイル](docs/getting-started/serial-profiles.md) · [設定とパス](docs/reference/configuration.md)

## ドキュメント

- [ドキュメント索引](docs/README.md)
- [シリアル端末ワークフロー](docs/getting-started/serial-terminal.md)
- [SSH シェルワークフロー](docs/getting-started/ssh-terminal.md)
- [共有 Session](docs/getting-started/shared-session.md)
- [ファイル転送ワークフロー](docs/getting-started/file-transfer.md)
- [MCP Server](docs/getting-started/mcp-server.md)
- [GDB デバッグ手順](docs/getting-started/gdb-debugging.md)
- [CLI リファレンス](docs/reference/cli.md)
- [MCP ツールリファレンス](docs/reference/mcp-tools.md)
- [識別子と参照](docs/reference/identifiers.md)
- [アーキテクチャ概要](docs/architecture/overview.md)

正確なコマンドフラグと既定値は、実行中のプログラムの `--help` 出力を参照してください。

## ロードマップ

シリアルと SSH PTY シェルは実装済みの Transport です。専用の SFTP および従来の SCP ファイルクライアントも利用できます。任意の SSH exec、Telnet、より強い複数書き込み側の協調は今後の方向性であり、実装済み機能やリリースの約束ではありません。

ChannelTerm は現在、JTAG/OpenOCD、仮想シリアルデバイス、組み込み AI、マルチエージェントのオーケストレーションを実装していません。

## ライセンス

ChannelTerm は [Apache License 2.0](LICENSE) の下で提供されます。
