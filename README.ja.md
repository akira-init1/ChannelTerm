[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**日常作業とデバイスのデバッグに使えるシリアル・SSH 端末**

Windows、Linux、macOS の GUI または CLI を、AI クライアントなしで利用できます。許可を受けた Agent は MCP 経由で端末出力の読み取りや独立した SSH ファイル転送を無人で実行できます。人はデバイスの出力を確認し、共有端末の操作を引き継げます。複数の Agent に個別の認証情報と権限を割り当て、個別に取り消せます。

シリアルポートや SSH 接続先に名前を付けて保存し、その情報を参照できるエージェントの認証情報を指定できます。Host が接続先との対応を確認すると、エージェントはその名前で端末出力を読んだり、端末に入力を送ったり、ファイルを転送したりできます。それぞれの操作には個別の許可が必要です。既定では手動で接続します。管理者は、現在の Host の稼働中、または指定した Host の再起動後に、Agent が検証済みのホスト鍵を使って SSH 接続を要求できるように設定できます。端末操作やファイル転送のプロトコルと方向を管理者が個別に許可しておくと、Agent は再起動後に新しいタスクを開始できます。デバイス上のタスクは再実行されません。 保存済み Channel では、管理者が Agent ごとの有効な権限を確認し、操作単位で一時権限と永続権限をまとめて取り消せます。GUI を使わない場合は `channelterm grants` で同じ操作ができます。 [保存済みチャネルの管理](docs/reference/cli.md#saved-channels)。

GDB を使えば、AI にブレークポイント設定、Linux プログラムのステップ実行、変数確認を任せられます。Windows でシリアル接続して WSL2 で GDB を動かす構成や、共有コンソールを保ちつつ GDB が Ethernet を使う構成を選べます。Agent が外部 GDB ブリッジを開くには、そのシリアル接続に対する `rsp` 権限が必要です。[デバッグ構成を選ぶ](#gdb-debugging)。

> この文書は日本語版の入口です。動作、オプション、互換性については、英語版
> [README](README.md)、現在のソースコード、および `channelterm --help` が基準です。

短い起動待ち時間でも、Host が U-Boot を中断し、プロンプトを確認できます。障害調査用の診断 ZIP を出力でき、生バイトの収録は任意です。Agent には現在のシリアル接続に対する `uboot` 権限が必要です。 [U-Boot と診断の手順](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence)。

すべての Session は認証済み操作制御を標準で使用します。新版 CLI/Electron は自動対応しますが、旧書き込みクライアントと未認証 stdio は移行が必要です。人が制御を引き継ぐと、競合する端末操作を停止してから復旧します。その端末へのエージェントの入力は、明示的に許可されるまで停止します。個別に許可された SSH ファイル転送は、引き継ぎ中も継続または開始できます。復旧を確認できない場合は Session を閉じます。中断した入力は再送しません。[移行ガイド](docs/getting-started/http-authentication-migration.md#default-controlled-sessions)を参照してください。

Electron の「AI アクセスを禁止」は、再接続後も保存済みの接続を保護します。一時的に操作を引き継ぐと、元のエージェントは明示的な再開を既定で最大 3 分間待機できます。[端末一覧と操作](docs/reference/gui-menus.md#terminal-directory-and-naming)を参照してください。

Electron のウェルカム画面で **AI 連携**を開くと、接続中の Host を Codex、Claude Code、Pi に登録できます。OpenCode は手動で設定します。新しいエージェントが端末を読み取るには明示的な許可が必要です。書き込みは既定で無効です。エージェント ID 一覧の **エージェント権限** で、このホストのデバイス操作を許可できます。[エージェントの接続](docs/reference/gui-menus.md#ai-integration)。

## ChannelTerm を使う理由

端末を開いたまま、AI と同じデバイス接続を使えます。

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

各クライアントは独立したカーソルで出力を読みます。接続中の CLI では Agent の新しい入力をプレビューできます。Electron はデバイス出力を表示し、アクティビティパネルには書き込み元とバイト数を表示します。 [外部デバッガーの表示範囲](#gdb-debugging).

## できること

- **コンソールを共有：**人間の CLI と AI/MCP が同じシリアル／SSH Session を利用。
- **作業を追う：** 接続中の CLI で Agent の入力とデバイス出力を確認できます。
- **Linux をデバッグ：**管理型 GDB、シリアルブリッジ、ネットワーク GDB を利用。
- **ファイルを転送：**共有シリアル Session と SHA-256 検証、または独立した SFTP/SCP 接続。
- **attach で開始：**`channelterm attach` がローカル共有 Host を自動作成可能。

## インストール

[Releases](https://github.com/akira-init1/ChannelTerm/releases) から OS とアーキテクチャに対応する
アーカイブをダウンロードし、同じリリースの `SHA256SUMS` と照合してください。展開先のディレクトリで
Windows は `.\channelterm.exe install`、Linux/macOS は `./channelterm install` を実行します。
ビルド済みバイナリの使用には Go は不要です。

ソースからのビルドには Go 1.26 以降が必要です。現在サポートされているパッチリリースを使い、
リポジトリのルートからビルドしてください。

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` は実行中のバイナリを現在のユーザーの標準プログラム領域へコピーし、`channelterm` と
`cterm` コマンドを作成します。必要な場合だけその場所をユーザーの PATH に追加し、設定がない場合は
最小構成を初期化します。PATH の変更が表示された場合は新しいターミナルを開いてください。
`channelterm uninstall` はインストーラーが所有するコマンドと PATH の変更を削除し、ユーザーデータを
保持します。`channelterm uninstall --purge` は明示的な確認後にのみ設定、デバイス状態、ローカルの
HTTP 認証情報を削除します。

インストール時に現在のバージョンと対象バージョンが表示され、編集済みの Agent 定義は保持されます。`cterm registry list` で定義を確認し、`cterm registry add my-agent` で独自の定義の下書きを作成できます。[Agent レジストリ](docs/reference/cli.md#agent-registry)。

対応デスクトップターゲットは Windows、Linux、macOS の amd64/arm64 です。詳細は
[ソースからのビルドとインストール](docs/getting-started/build.md)、
[`install` / `uninstall` の完全な契約](docs/reference/cli.md#install-and-uninstall)、
[設定パス](docs/reference/configuration.md)、および
[ビルドとテスト](docs/development/building-and-testing.md)を参照してください。

署名なしのリリース候補は、Windows amd64 と Linux amd64（WSL2）で限定利用向けの検証を通過しました。[プラットフォーム別の検証範囲と未検証項目](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc)。

## クイックスタート：1 コマンド、1 端末

検出されたシリアルデバイス、保存済み Profile、および既定の HTTP Host が利用可能な場合はその
Session を一覧します。

```bash
channelterm list
```

Host は実行中でなくてもかまいません。接続できない場合、`list` は MCP を offline と報告し、
ローカルのデバイスと Profile は引き続き表示します。

完全なオプション仕様は [CLI リファレンス](docs/reference/cli.md#list)を参照してください。

Agent の設定は任意です。人だけで使う場合は、下のプラットフォーム別コマンドに進んでください。 HTTP を選ぶと、インストール済みのエージェントに個別の登録 ID が発行されます。専用の認証情報ファイルから指定された環境変数を設定し、エージェントを再読み込みしてください。手動設定やリモート環境には `channelterm agent add` を使います。書き込みには明示的な許可が必要です。 [MCP](docs/getting-started/http-authentication-migration.md).

Host 起動時は総バルブが閉じています。操作者は `channelterm valve open` で許可済みの AI デバイスアクセスを有効にし、`channelterm valve close` で遮断できます。

```bash
channelterm init --mcp
```

対象の Agent と通信方式のセルを選びます。たとえば `1a` は先頭の Agent の HTTP 設定です。確認すると、その Agent だけが設定されます。PATH 上に Agent がなくても、`L` で対応一覧、`M` で手動設定の手順を表示できます。

次に、現在のプラットフォームに対応するコマンドを 1 つだけ実行します。

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

この 1 つの `serial` コマンドがシリアルデバイスを開き、現在の端末を接続します。既定の
エンドポイントで互換 Host が動作していない場合は、一時的なローカル HTTP MCP Session Host も
自動的に起動します。起動時の出力で Session の参照と ID を確認できます。

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

HTTP Agent にこの一時端末の出力を共有するには、現在の登録に対する読み取り権限を付与します。再接続後は改めて付与してください。入力も許可する場合は、Agent の書き込みを有効にし、この登録に書き込み権限を付与してください。 [一時端末の権限を設定する](docs/reference/cli.md#temporary-session-terminal-access).

このクイックパスでは、MCP サーバー用の別端末は不要です。アタッチメントが動作している間、設定済み
HTTP MCP クライアントは `http://127.0.0.1:37099/mcp` を使用して同じ `SER-1` を操作できます。
作成元のアタッチメントが終了すると、一時 Host とそのすべての Session も停止します。

`--label board` は任意の表示名であり、識別子ではありません。他のクライアントは `SER-1` または
完全な Session ID を使用します。

### 最後の端末を閉じた後の動作

接続する前に、別の端末で次のいずれかのコマンドを実行して Host を起動します。表は既定の設定で、最後の利用者が `Ctrl+] q Enter` で正常に離脱し、他のクライアントやタスクがその Session を使用していない場合の動作です。

| 目的 | Host の起動コマンド | 結果 |
| --- | --- | --- |
| 使用後にシリアルポートを解放する | `channelterm mcp --transport http` | ポートは直ちに解放されます。SSH の場合は Session が閉じ、元のシェルには戻れません。Host は完全なアイドル状態が約 30 秒続くと終了します。 |
| Host だけを残して次の接続を待つ | `channelterm mcp --transport http --idle-exit-timeout 0s` | Host は待ち受けを続け、ポートまたは SSH Session を直ちに解放します。次の SSH 接続では新しいシェルが開きます。 |
| Host と既存の Session を保持する | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | ポートは使用中のままです。Host と SSH 接続が維持されている間は、元の SSH シェルに戻れます。 |

Host に `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp` と表示されたら接続できます。その後、出力がなくても正常です。SSH を使うには、別の端末で `channelterm ssh user@host.example --shared` を実行します。保持したシェルに戻るには、接続時に表示された参照を使います（例：`channelterm attach SSH-1`）。Host の端末で `Ctrl+C` を押すと、その Host のすべての Session が閉じます。

### よく使うワークフロー

| 目的 | コマンド |
| --- | --- |
| 共有シリアル Session を開き、一時 Host を自動起動 | `channelterm serial COM8 --baud 115200` |
| 対応 AI クライアントに共有 HTTP Host を設定 | `channelterm init --mcp` |
| 既存 Session を一覧または接続 | `channelterm list --kind session` の後に `channelterm attach SER-1` |
| MCP 共有なしのプライベート接続を開く | `channelterm serial COM8 --private --baud 115200` |
| 構造化 Session アクティビティを監視 | `channelterm events SER-1` |
| 現在の共有アタッチメントでガイド付きファイル転送を開く | `Ctrl+]` を押してから `3 Enter` を押す |
| 共有 Session でファイルを送受信 | `channelterm file send firmware.bin --session SER-1` または `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

ファイル転送やデバッガーの接管中を除く、通常の端末操作では：

```text
Ctrl+C      リモート端末へ 0x03 を送信
Ctrl+] q Enter    現在の CLI を終了（一時 Host の所有者なら Host も停止）
Ctrl+] ? Enter    ローカルのエスケープヘルプを表示
```

`cterm serial list` で `1n=Bench` と入力すると、先頭のデバイスに名前を付けられます。接続先を確認して保存すると、Host がオフラインでもプロファイルと Channel が記録されます。SSH プロファイルでも同じ名前欄を使います。

ローカル操作の一覧は [CLI リファレンス](docs/reference/cli.md#attach)、クライアントの設定と、オペレーターが開いた Session への Agent のアクセスは [MCP ガイド](docs/getting-started/mcp-server.md)を参照してください。

登録済みエージェントの呼び出しは、別の端末で `channelterm agent activity --watch` を実行するか、デスクトップアプリの **表示 > エージェントの活動** で確認できます。どちらも同じホストのスナップショットを参照します。[エージェントの活動を監視](docs/getting-started/mcp-server.md#monitor-agent-activity)。

再利用可能なワークフローガイダンスを利用するには、Agent Skills 対応クライアントに同梱の
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)を
インストールしてください。`channelterm init --mcp` は MCP クライアントを設定しますが、
Skill はインストールしません。

HTTP Host は登録済み Bearer 認証情報を要求し、既定ではループバックのみで待ち受けます。本機の CLI/Electron は専用の管理認証情報、AI は独立した認証情報と明示的な書き込み許可を使います。[信頼できる LAN での待ち受け](docs/getting-started/mcp-server.md#listen-on-a-lan)も可能です。リモートクライアントは自身の認証情報を `Authorization` ヘッダーで送信します。TLS と追加のネットワークアクセス制御なしで公開しないでください。

<a id="ワークフローの例"></a>
<a id="組み込み-linux-のデバッグ"></a>
<a id="ai-が操作し人間が観察する"></a>
<a id="人間が介入する"></a>

## 共有端末の実例

この例では、Host でエージェントの書き込みを許可し、接続先を確認した端末の登録に `exec` 権限を付与します。

実行側の Host で Master Valve を開き、Channel Valve を確認してから、`channelterm collab start` で対象の Agent と端末登録に `terminal.exec` を許可します。同じ Agent 認証情報を使うクライアントはこの許可を共有します。Host を再起動すると許可は終了します。[CLI の手順](docs/reference/cli.md#approve-an-agent-on-a-terminal)。

この例では端末の制御メタデータを送信できるクライアントを使用します。対象とコマンドだけを送る標準 MCP クライアントでは、現在 `terminal_exec` を実行できません。

接続中の CLI は Agent のコマンドをローカルの `AI` アクティビティブロックとして表示します。`terminal_exec` はそのコマンドをアイドル状態の Bash の履歴に残しません。ブロックに続く行はデバイスの生の端末出力であり、短いコマンドリースが解放されると人間が再び入力できます。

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

実際のコマンド出力は接続先のデバイスによって異なります。`AI` ブロックは構造化 Session イベントから生成されるローカル表示で、デバイスのバイトストリームや保存された端末出力には挿入されません。生のキー入力や対話型プログラムには引き続き `terminal_write` を使用し、デバイス本来の履歴動作を保ちます。

## SSH シェルの共有

認証を許可された秘密鍵を使用するか、要求されたらパスワードを入力します。暗号化された秘密鍵にはパスフレーズが必要です（どちらも保存されません）。
未知のサーバーでは表示されたフィンガープリントを確認し、`yes` を入力すると公開鍵が `~/.ssh/known_hosts` に保存されます。
変更されたサーバー鍵は拒否されます。これらの入力には対話型ターミナルが必要です。

```bash
# 端末 1：シェルを開き、そのプロンプトで uname -a を実行します。
channelterm ssh user@192.168.1.50

# 端末 2：同じシェルの出力を確認し、操作します。
channelterm attach SSH-1

# 3 つ目の端末で、同じ Host を使って別の SSH 接続先を開きます。
channelterm ssh user@192.168.1.51 --shared
```

最初のコマンドを実行したままにしてください。終了すると、この Host と Session も閉じます。既定のローカル共有ポートが使用中の場合は、`--listen` と表示された attach エンドポイントで別の Host を使います。鍵のパス、ホスト検証、ポート、現在の制限は [SSH ワークフロー](docs/getting-started/ssh-terminal.md)を参照してください。

## SSH 経由のファイル転送

SFTP でファイル転送とリモートファイル管理を行えます。対応する POSIX サーバーでは従来の SCP も使用できます。

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

Electron GUI でも、開いている SSH Session の送信・受信操作から SFTP/SCP の進捗表示と
キャンセルを利用できます。単一の SFTP ファイルは再開オプション、または CLI に `--resume`
を付けて再実行することで再開できます。既存部分とファイル全体を検証します。SCP と
ディレクトリの再開には対応していません。
[SSH ファイル転送手順](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume)を参照してください。

SSH と同じ鍵・パスワード認証とホスト検証を使い、端末 Session とは独立した接続で動作します。
既存ファイルの上書きには `--overwrite` が必要です。ディレクトリの扱い、キャンセル、制限は
[ファイル転送](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)を参照してください。

共有端末 Session 経由のファイル転送は小規模な Linux-shell プロトコルを使用します。
独立した SSH ファイル接続は SFTP または従来の SCP を使用します。

<a id="aiファイルローカル操作"></a>

## 共有 Session でのファイル転送

同じ共有シリアル Session で通常のファイルやディレクトリも転送でき、AI クライアントや別途インストールするボード側の転送エージェントは不要です。実行中の共有 `attach` で `Ctrl+]`、続けて `3 Enter` を押すと、ガイド付き送受信メニューが開きます。ディレクトリには標準 tar と、確認応答を伴いキャンセルしやすいチャンク転送を使用します。同じ操作はコマンドでも実行できます。

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

転送には、待機中の Linux シェルと[ファイル転送ガイド](docs/getting-started/file-transfer.md)に記載されたツールが必要です。SHA-256 を検証し、既存の宛先を上書きせず新しい名前を選びます。転送中に共有アタッチメントで `Ctrl+C` を押すとキャンセルの確認が表示されます。後処理がリースを解放するまで、他の書き込みはブロックされます。

GUI と CLI のファイル転送は標準で Base64 を使用し、デバイス側に `base64` と `tr` が必要です。
`--wire raw` は XON/XOFF を使わない互換性のある 8 ビット接続でのみ使用してください。ファイル内容は変更しません。

任意の断点再開はファイルとフォルダーの双方向転送に対応し、GUI／Host の再起動後も手動で再開できます。GUI のチェックポイントを有効にするか、`--resumable` を指定し、`file resume JOB_ID --session SESSION` で再開します。スナップショット、検証、公開結果が不明な場合の扱いは[再開手順](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)を参照してください。

AI クライアントは単一の MCP ツール `file_transfer` で、Host 上のファイル、複数の選択項目、
ディレクトリ、任意の TAR/gzip アーカイブをシリアルまたは SSH 経由で転送できます。先に専用の
Host 転送ディレクトリを設定し、対象・プロトコル・転送方向を指定してクライアントに権限を付与してください。[転送手順](docs/getting-started/file-transfer.md#managed-mcp-transfers)を参照してください。
対象の Session に権限を付与すると、エージェントは認証情報を受け取らずに既存の SSH 接続で SCP または SFTP を利用できます。

<a id="gdb-debugging"></a>

## GDB によるリモートデバッグ

デバッガーから Linux プログラムへの接続方式を選びます。いずれもターゲット対応ツールと一致するシンボルが必要です。

| 方式 | GDB の接続経路 | デバッグ中のコンソール／Session |
| --- | --- | --- |
| [シリアルブリッジ](#gdb-serial-bridge) | ワークステーション GDB → ChannelTerm → ボードのシリアル；下記は Windows + WSL2 の例 | 復元まで GDB が占有 |
| [シリアルコンソール + TCP](#gdb-serial-tcp) | ワークステーション GDB → ボードのネットワーク；対応 GDB があれば WSL2、Linux、Windows、macOS | 独立したシェル／ログ操作に利用可能 |
| [管理型 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP が GDB を操作；Host、シェル、ツール、ELF は同一ネイティブ Linux 環境。ローカル操作者または委任を受けていない人間の管理者が使用。Host とシェルは非 root で実行。一般 Agent の対象別許可は未対応。 | 選択した Session をデバッグ中は占有 |

<a id="gdb-serial-bridge"></a>

### シリアル GDB ブリッジ：Windows + WSL2

**Windows でシリアル接続、WSL2 で GDB 実行、AI がリモートデバッグを進めます。** Windows の ChannelTerm Host が COM ポートと共有 Session を保持します。WSL2 のターゲット対応 GDB は、Linux 版 `channelterm rsp-client` と認証付き TLS/TCP ブリッジを経由して、ボード上の Linux gdbserver に接続します。

**制御と監視**

```mermaid
flowchart TB
    AI["AI クライアント"]
    Human["人間の端末"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>ターゲット対応<br/>GDB"]
    AI -->|"MCP：<br/>準備と管理"| Host
    AI -->|"プロセスツール：<br/>GDB 操作"| GDB
    Human ---|"attach / AI レポート"| Host
```

**RSP データ経路**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>ターゲット対応<br/>GDB"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>COM ポート"]
    Board["Linux ボード<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"シリアル RSP"| Board
```

Windows のシリアルドライバーと Linux ツールチェーンをそのまま利用できます。シリアル機器は Windows 側に置き、ボード側のネットワーク GDB ポートは不要です。

1. Windows で `channelterm init --mcp`（HTTP）を使って AI クライアントを設定し、例えば `channelterm serial COM8 --baud 115200` でボードに接続します。確認済みのシリアル設定を使い、所有元の Host を稼働させておきます。
2. [準備手順](docs/getting-started/gdb-debugging.md#prepare-and-open)に従い、TTY 状態を保存し、ボード上で互換性のある `gdbserver --once stdio` を準備して、MCP から `debug_bridge_start` を呼び出します。AI が WSL2 で GDB を実行するにはプロセス実行ツールも必要です。
3. WSL2 では Linux 版 ChannelTerm、ターゲット対応 GDB、一致する ELF を使います。秘密の接続記述子を WSL ファイルシステムの `bridge.json` に保存してください（`chmod 600`）。ネットワークとパスは [WSL2 ガイド](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)を参照し、下のファイルパスを置き換えます。

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. Windows で `channelterm debug list` または `channelterm debug list --json` を使い、ブリッジのポートと状態を確認します。GDB detach 後、ボードがシェルに戻ったことを確認して保存した TTY 状態で `debug_bridge_restore` を呼び出し、共有端末の利用を再開します。

このシリアルブリッジでは、AI が実際のコマンドや観測結果を `debug_bridge_report` で接続中の端末に報告できます。AI レポートと明示され、GDB の完全な自動記録ではありません。

<a id="gdb-serial-tcp"></a>

### 共有シリアルコンソール + Ethernet 経由の GDB

シリアルコンソールでログやシェル操作を共有しながら、GDB の通信にはネットワークを利用できます。シリアル Host と GDB は同じコンピューターでも別々でも構いません。ドライバーとターゲット用ツールチェーンを各環境に合わせて選べます。

```mermaid
flowchart TB
    AI["AI クライアント"]
    Human["人間の端末"]
    Host["ChannelTerm Host"]
    GDB["ワークステーション GDB<br/>WSL2 / Linux<br/>Windows / macOS"]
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

シリアルシェルで引き続きコマンドを実行するには、gdbserver をその対話シェルとは独立して稼働させます。ワークステーションの GDB で一致する ELF を読み込み、制限されたネットワーク経由で下記のように接続します（`TARGET_IP` とポートを置き換えてください）。起動、プログラムの入出力、SSH トンネルは[シリアルコンソール + TCP の手順](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)を参照してください。

```text
(gdb) target remote TARGET_IP:2345
```

この TCP 構成は `rsp-client` や `debug_bridge_*` を使わず、gdbserver に直接接続します。人間と AI は共有シリアルの活動を確認できますが、外部 GDB のコマンドと結果はデバッガー側の出力に残り、シリアル端末へ自動転送されません。

CI は Linux PTY 上で実際の GDB/gdbserver により管理型 GDB/MI と外部ブリッジを検証します。設定、互換性、SSH の代替手順、復旧は[完全なガイド](docs/getting-started/gdb-debugging.md)を参照してください。

## 仕組み

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Session Host は接続と Session のライフサイクルを所有します。Serial または SSH Transport がプロトコルに依存しない Channel を確立し、Session はその Channel を読み取り、出力・アクティビティ・イベントを上限付きでメモリに保持し、書き込みを直列化します。CLI と MCP のアダプターは同じ Core の動作を再利用します。ハイライトや `AI` アクティビティブロックなどの表示処理は、保存された端末データの外で行います。

読み手ごとに独立したカーソルを使います。生の書き込みは直列化されますが、シェルコマンドの意味までは調整しません。コマンド実行、転送、デバッグ中は、アプリケーションのリースが他の書き込みを一時的にブロックします。所有権と並行性については[共有 Session](docs/getting-started/shared-session.md)を参照してください。

`SER-1` などの共有参照は、所有元の Host プロセス内でのみ有効です。Host を停止すると、その Session は閉じます。追加のアタッチメントは単独で終了できますが、一時 Host を所有するアタッチメントや所有元の SSH コマンドを終了すると、それらの Session も閉じます。レイヤーの境界は[アーキテクチャ概要](docs/architecture/overview.md)を参照してください。

## 設定

`config.toml` にユーザーの既定値を保存します。シリアルと SSH のプロファイルは、選択した設定ファイルと同じディレクトリの `connections/serial.toml` と `connections/ssh.toml` に保存します。`state.json` は管理対象デバイスの識別情報を保存します。`http-host.json` は公開 Host ID を使って独立した HTTP クライアント登録情報を選択します。クライアント token は秘密情報なので、共有したりコミットしたりしないでください。

```powershell
# シリアル Profile を保存して再利用します。
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# この操作で別の config.toml を使用します。
channelterm config --config ./channelterm.toml serial list
```

[シリアル Profile](docs/getting-started/serial-profiles.md) · [設定リファレンス](docs/reference/configuration.md)

## ドキュメント

- [ドキュメント索引](docs/README.md)
- [Electron GUI プロトタイプと開発](docs/development/electron-gui.md) — 既定のローカル Host に自動接続し、未起動なら起動します。GUI から直接シリアル・SSH セッションを作成できます。 デバイスのディレクトリ閲覧、シリアル経由のファイル・フォルダーの双方向転送と GUI 進捗表示に対応しています。 複数のウィンドウとターミナルタブを開き、共有セッションを閉じずにタブを新しいウィンドウへ移動できます。 タブを並べ替え、独立した出力カーソルを持つ2つのターミナルビューを左右または上下に表示できます。

**AI Integration** で Agent の登録、MCP 設定の確認、選択した ID の設定修復を行えます。 [設定と修復](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

ローカルの未署名[デスクトップパッケージ](docs/development/electron-gui.md#local-desktop-packages)には Electron と対応する Host/CLI が含まれ、利用者は Node や Go をインストールする必要がありません。Windows x64 の ZIP とユーザー単位のインストーラー検証を用意しています。他のネイティブ環境と実機は引き続き検証が必要です。署名とデスクトップ版の公開は未設定です。

HTTP Host は既定で未使用の Session を解放し、アイドル状態が続くと終了します。MCP をバックグラウンドで待機させるには Host 設定を開いてください。 [アイドルポリシーと移行](docs/reference/configuration.md#host-idle-policy)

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

シリアルと SSH PTY シェルは実装済みの Transport です。専用の SFTP および従来の SCP ファイルクライアントも利用できます。任意の SSH exec と Telnetは今後の方向性であり、実装済み機能やリリースの約束ではありません。

ChannelTerm は現在、JTAG/OpenOCD、仮想シリアルデバイス、組み込み AI、マルチエージェントのオーケストレーションを実装していません。

## ライセンス

ChannelTerm は [Apache License 2.0](LICENSE) の下で提供されます。
