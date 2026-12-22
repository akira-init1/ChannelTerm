[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**AI와 함께 보드를 디버깅하세요. 같은 터미널에서 계속 작업하세요.**

ChannelTerm은 사용자와 AI 클라이언트가 실제 직렬 또는 SSH 터미널을 공유하게 합니다. 같은 장치 출력을 읽고, AI의 터미널 명령을 확인하며, 번갈아 보드를 조작할 수 있습니다. Windows, Linux, macOS에서 실행되며 MCP로 외부 AI 클라이언트에 연결합니다.

> 이 문서는 한국어 안내 문서입니다. 동작, 옵션, 호환성에 관한 기준은 영문
> [README](README.md), 현재 소스 코드와 `channelterm --help`입니다.

[데모](#demos) · [설치 및 제거](#설치-및-제거) · [빠른 시작](#빠른-시작) · [⭐ AI 클라이언트 연결](#ai-client) · [하나의 Host에서 여러 보드 동시 디버깅](#하나의-host에서-여러-보드-동시-디버깅) · [여러 Host로 세션 분리](#여러-host로-세션-분리) · [파일 전송](#파일-전송) · [GDB 원격 디버깅](#gdb-원격-디버깅)

<a id="demos"></a>

## AI와 터미널 공유하기

두 데모는 실제 터미널에서 예시 데이터를 재생합니다. AI가 보낸 명령은 `AI` 영역에 표시됩니다. 사용자는 셸 프롬프트에 명령을 입력합니다.

### 시리얼에서 SSH로 전환하기 · Windows Terminal × Jetson Nano

1. `COM4`에 연결합니다. AI가 `uname -m`으로 CPU 아키텍처를 확인하면 이어서 `hostname`을 실행합니다.
2. `Ctrl+]`와 `q`를 차례로 눌러 세션에서 나옵니다. `Detached.`가 표시되면 같은 PowerShell 창에서 SSH로 같은 보드에 연결합니다.
3. AI가 `eth0` 상태를 확인한 뒤 사용자가 IPv4 주소를 조회합니다. 하단 표시줄의 세션이 `SER-1`에서 `SSH-1`로 바뀝니다.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="시리얼에서 SSH로 전환하기 · Windows Terminal × Jetson Nano"></a>
</p>

### 카메라 드라이버 문제 진단 · VS Code × i.MX 95

1. 시리얼로 진단 스크립트 `probe.sh`를 보드에 업로드합니다.
2. AI가 스크립트를 실행해 IMX219 칩 ID 읽기에 실패한 것을 확인합니다. 드라이버 연결 상태를 조회한 결과가 `unbound`이면 장치에 드라이버가 연결되지 않은 상태입니다.
3. `probe.log`를 내려받습니다. 업로드와 다운로드 후 각각 표시되는 `MATCH`는 양쪽 파일의 SHA-256 값이 일치한다는 뜻입니다.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="카메라 드라이버 문제 진단 · VS Code × i.MX 95"></a>
</p>

<details>
<summary>AI 명령 표시 방식과 셸 기록</summary>

실제 출력은 장치에 따라 다릅니다. CLI는 세션 이벤트를 바탕으로 로컬에 `AI` 블록을 표시합니다. 이 블록은 장치의 바이트 스트림이나 저장된 터미널 출력에 포함되지 않습니다.

Bash가 입력을 기다릴 때 `terminal_exec`로 실행한 AI 명령은 현재 셸의 기록에 남지 않습니다. 키 입력을 그대로 보내거나 대화형 프로그램을 사용할 때는 `terminal_write`가 장치의 기존 에코 및 명령 기록 동작을 유지합니다.

</details>

## 주요 기능

| 작업 | 사용 방법 |
| --- | --- |
| [Linux 프로그램 디버깅](#gdb-원격-디버깅) | 관리형 GDB, 시리얼 브리지 또는 네트워크를 통한 GDB를 사용합니다. |
| [커널 진단](#ai-client) | [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md)로 부팅 실패, 드라이버 오류, 커널 충돌을 조사합니다. |
| [파일 전송](#파일-전송) | 시리얼 전송을 SHA-256으로 검증하거나 별도의 SFTP/SCP 연결을 사용합니다. |
| [여러 보드 디버깅](#여러-host로-세션-분리) | 보드마다 로컬 MCP Host를 따로 할당하고 한 세트의 [Skills](#ai의-장치-선택-방식)로 여러 Host에서 대상 장치를 선택합니다. |

짧은 부팅 대기 시간에도 Host가 U-Boot를 중단하고 프롬프트를 확인할 수 있습니다. 문제 조사용 진단 ZIP을 내보낼 수 있으며 원시 바이트 포함은 선택 사항입니다. [U-Boot 및 진단 절차](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## 설치 및 제거

### 지원 플랫폼

| 운영 체제 | 최소 버전 | 아키텍처 |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | 커널 3.2 | `amd64` |
| Linux | 커널 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

표의 [최소 버전](docs/development/building-and-testing.md#minimum-host-os-versions)은 Go 1.26.x로 빌드한 ChannelTerm을 실행하는 컴퓨터에 적용됩니다. 연결된 보드는 다른 운영 체제를 사용해도 됩니다.

### 다운로드

[Releases](https://github.com/akira-init1/ChannelTerm/releases/latest)에서 운영 체제에 맞는 압축 파일을 내려받으세요. 파일 이름에서 `<version>`은 앞의 `v`를 뺀 버전이며 `<arch>`는 `amd64` 또는 `arm64`입니다.

| 운영 체제 | 압축 파일 |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

같은 릴리스의 `SHA256SUMS`로 검증한 뒤 압축을 푸세요.

### 설치

압축을 푼 폴더에서 운영 체제에 맞는 명령을 실행하세요. 파일 이름을 바꾸거나 Go를 설치할 필요가 없습니다.

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

새 터미널에서 `cterm version`을 실행하세요. 현재 계정에서 `channelterm`과 단축 명령 `cterm`을 모두 사용할 수 있습니다.

[소스에서 빌드](docs/getting-started/build.md) · [설치 옵션](docs/reference/cli.md#install-and-uninstall)

### 제거

설치된 명령과 설치 프로그램이 추가한 PATH 항목을 제거합니다. 사용자 데이터는 유지됩니다.

```bash
cterm uninstall
```

기본 설정, 장치 상태 및 로컬 HTTP 토큰까지 삭제하려면 다음 명령을 실행하고 확인하세요. SSH 키 파일과 AI 클라이언트 등록 정보는 유지됩니다.

```bash
cterm uninstall --purge
```

## 빠른 시작

시리얼 또는 SSH를 선택하세요. 연결할 때 필요에 따라 기본 로컬 Host가 시작됩니다.

| 명령 | 터미널에 표시되는 내용 |
| --- | --- |
| `cterm serial list` | 감지된 시리얼 포트와 저장된 프로필 |
| `cterm ssh list` | 활성 SSH 세션과 저장된 대상 |
| `cterm list` | 로컬 장치, 저장된 프로필 및 활성 세션 |

### 시리얼

시스템에 맞는 명령 하나를 선택하고 포트와 전송 속도를 보드에 맞게 바꾸세요. 처음 연결할 때 설정을 `imx6ull`로 저장합니다.

| OS | 명령 |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

`Ctrl+] q`로 현재 창을 분리하세요. `cterm serial`로 감지된 포트와 저장된 프로필을 확인한 뒤 `cterm serial imx6ull`로 기존 세션에 참여하거나 다시 연결하세요. 비어 있는 포트를 공유하지 않고 사용하려면 `--private`를 추가하세요.

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

계정과 주소를 바꾸세요. 기본 SSH 포트는 `22`입니다. 다른 포트는 `-p 2222`처럼 지정하세요. 새 서버 키나 변경된 키를 수락하기 전에 지문을 확인하세요. 암호는 터미널에서만 입력하세요.

```bash
cterm ssh root@192.0.2.8
```

지원되는 터미널에서는 고정된 하단 표시줄 위로 출력이 스크롤됩니다.

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

`--label imx6ull`을 지정하면 세션 참조 앞에 이름이 표시됩니다. 별칭으로 다시 연결하려면 `Ctrl+] s`를 눌러 이 SSH 연결을 `imx6ull`로 저장하세요. 다음에는 `cterm ssh imx6ull`을 실행하세요.

`cterm ssh root@192.0.2.8 --private`로 연 비공개 셸에는 다른 클라이언트가 참여할 수 없습니다.

### 세션 나가기, 유지 및 다시 연결

`Ctrl+]`로 메뉴를 열고 `q`를 눌러 나갑니다.

**Agent에게 연결을 넘기려면** `Ctrl+]`를 누르고 `k`로 `Keep: On`을 확인한 뒤 `q`를 누릅니다. 돌아올 때는 `cterm list -i`를 실행하고 ↑↓로 세션을 선택한 뒤 Enter를 누릅니다. 목록에서 `k`는 유지 전환, `x`는 확인 후 모든 사용자의 연결 종료, `q`는 목록 종료입니다.

| 목적 | 명령 |
| --- | --- |
| 현재 Host가 계속 실행되는 이유 확인 | `cterm mcp status` 또는 `cterm mcp status --watch` |
| 다음 시작 시 적용할 설정 확인 | `cterm mcp config show` |
| 한 세션만 유지하거나 해제 | `cterm keep SER-1` 또는 `cterm unkeep SER-1` |
| 다시 연결할 시간 30초 확보 | `cterm mcp config set idle-timeout 30` |
| 필요할 때 시작된 모든 Host에서 Agent가 연 세션에 터미널이 처음 접속하기 전까지의 유휴 시간 (기본 300초) | `cterm mcp config set agent-idle-timeout 300` |
| 분리한 세션 항상 유지 | `cterm mcp config set keep-detached true` |
| 분리 후 자동 정리 복원(기본값) | `cterm mcp config set keep-detached false` |
| 대기 시간을 0초로 복원(기본값) | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** 마지막 창이 나가도 Host와 세션은 계속 실행됩니다. 직렬 포트는 사용 중인 상태로 남고 SSH 연결도 유지됩니다.
- **v0.6.0** 기본적으로 마지막 창을 나가면 즉시 포트가 해제되거나 SSH 연결이 끊깁니다. 필요할 때 시작한 Host는 남은 세션과 작업이 없으면 종료됩니다. 작업 중에는 `Ctrl+] q`를 누른 뒤 `q`로 연결을 끊거나, `k`로 연결을 유지하고 나가거나, `Esc`로 취소할 수 있습니다. 창을 바로 닫으면 확인 없이 Keep이 꺼진 작업이 중단될 수 있습니다.

`idle-timeout`은 세션이 유휴 상태가 된 뒤 기다릴 시간(초)입니다. `0`(기본값)이면 즉시 종료하고 `30`이면 30초 동안 다시 연결할 수 있습니다. 설정은 다음 Host 시작 시 적용됩니다. 수동으로 시작하거나 로그인 또는 부팅 시 시작한 Host는 계속 실행됩니다.

[세션 관리 (`cterm list --interactive`)](docs/reference/cli.md#list) · [정리 설정](docs/reference/configuration.md#automatic-host-lifetime)

### 다른 터미널에서 참여

`cterm list`의 실제 세션 번호를 사용하거나 화면에 표시된 `Attach:` 명령을 복사하세요. 아래 두 명령 중 하나를 선택하세요.

```bash
cterm attach SER-1
cterm attach SSH-1
```

**전송 및 디버깅 중이 아닐 때의 단축키**

```text
Ctrl+C      원격 터미널에 0x03 전송
Ctrl+]      터미널 메뉴 열기
Ctrl+] b    시리얼 포트 속도 변경 (확인 즉시 적용, 자동 저장 안 함)
Ctrl+] e    현재 창의 문자 인코딩 선택
Ctrl+] n    현재 세션의 별칭만 변경
Ctrl+] s    현재 연결을 확인하고 config.toml에 저장
Ctrl+] k    임시 유지 전환
Ctrl+] x    모든 사용자의 세션 종료 확인
Ctrl+] q    이 창만 닫기
Ctrl+] ?    로컬 이스케이프 도움말 표시
```

연결에 별칭이 없으면 `Ctrl+] s`를 누르고 `Alias>`에 `imx6ull`을 입력한 뒤 Enter를 눌러 설정을 확인합니다. Enter를 다시 누르면 저장되고 Esc를 누르면 취소됩니다. `Modified`는 현재 설정이 저장된 프로필과 다르다는 뜻입니다. 변경 사항을 확인하고 `y`를 눌러 업데이트합니다. [시리얼 메뉴 사용 예시](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

프로필을 덮어쓰거나 공유 포트의 보드 레이트를 변경할 때 `y`로 확인하고 Esc로 취소합니다. Enter를 누르면 확인 화면이 유지됩니다. `Unavailable`은 프로필을 확인할 수 없다는 뜻입니다.

### Host 백그라운드 실행 및 자동 시작

| 모드 | 사용 상황 | 시작 방법 |
| --- | --- | --- |
| 필요할 때 시작(기본값) | 가끔 디버깅하고 사용하지 않을 때 자동 종료 | 직렬 포트 또는 SSH로 연결 |
| 백그라운드 실행 | 터미널을 닫아도 Agent가 접속할 수 있게 유지 | Host가 꺼져 있을 때 `cterm mcp start` |
| 로그인 시 시작 | 로그인할 때마다 자동 시작 | `cterm mcp autostart enable` |
| 부팅 시 시작 | 로그인 없이 무인으로 운영 | `cterm mcp autostart enable --boot` |

`cterm mcp status`로 실행 상태를 확인하고 `cterm mcp stop`으로 Host와 모든 세션을 종료합니다.

먼저 `cterm install`을 실행한 뒤 자동 시작 방식 하나를 선택하세요. `enable`을 `status`로 바꾸면 설정을 확인하고 `disable`로 바꾸면 자동 시작을 해제합니다. [부팅 시 자동 시작에는 관리자 권한이 필요합니다](docs/reference/cli.md#host-autostart).

<a id="ai-client"></a>

## ⭐ AI 클라이언트 연결

```bash
cterm init --mcp
```

Enter를 눌러 HTTP를 선택하고 감지된 클라이언트(Codex, Claude Code, OpenCode 또는 Zoo Code)를 다시 로드하세요. 생성된 설정은 공유하지 마세요. 등록 과정에서는 Host를 시작하거나 Skills를 설치하지 않습니다.

공유 stdio를 사용하려면 `3`을 선택하세요. Host가 오프라인이면 Agent에게 `host_start` 호출을 요청하고 클라이언트에서 이번 실행을 승인하세요. 클라이언트가 확인을 지원하지 않으면 로컬에서 `cterm mcp start`를 실행하세요.

여러 Host에 연결하더라도 클라이언트마다 한 번만 [필요한 Skills를 설치](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)하세요.

| Skill | 용도 |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | 공유 시리얼 콘솔 진단 |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | SSH 대상 검색 및 셸 열기 또는 재사용 |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | CLI로 파일 전송 및 검증 |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | GDB 연결 방식 선택 및 Linux 프로그램 디버깅 |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Linux 부팅 문제, 드라이버 오류 및 커널 크래시 진단 |

기본 HTTP Host는 `127.0.0.1:37099`에서 연결을 기다리며 토큰이 필요합니다. [LAN 연결](docs/getting-started/mcp-server.md#listen-on-a-lan)에는 TLS와 접근 제한을 적용하세요.

클라이언트에 [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401)가 표시되면 선택한 MCP 엔드포인트와 Bearer 토큰을 확인하세요.

## 하나의 Host에서 여러 보드 동시 디버깅

하나의 Host가 장치 4대의 독립적인 세션 5개를 관리합니다. 장치 A의 시리얼 콘솔(`SER-1`)을 열어 둔 채 AI와 `SSH-1`을 공유할 수 있습니다.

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

각 클라이언트가 독립적으로 읽으므로 AI가 사용자가 보고 있는 출력을 소비하지 않습니다. ChannelTerm은 AI의 터미널 쓰기를 표시하며, 외부 디버거에는 별도의 [표시 범위](#gdb-원격-디버깅)가 적용됩니다.

## 여러 Host로 세션 분리

Host 하나로 여러 보드를 동시에 디버깅할 수 있습니다. 프로젝트별로 세션을 분리하려면 각 프로젝트의 로컬 MCP Host를 서로 다른 포트에서 시작하세요. 여러 Host가 설정과 인증 정보를 공유할 수 있으므로 포트를 나누는 것만으로는 접근 권한을 분리할 수 없습니다.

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

보드 A는 기본 포트 `37099`의 Host를 계속 사용합니다. 보드 B용으로 아래 명령을 각각 별도의 터미널에서 실행하세요. 첫 번째 명령은 실행 상태로 두고 `COM9`와 `board-b.example`을 보드 B의 포트와 주소로 바꾸세요.

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen`은 B의 Host를 시작하고 `--endpoint 37999`는 `http://127.0.0.1:37999/mcp`를 선택합니다. `-p`는 보드의 SSH 포트입니다.

A가 이미 `channelterm`으로 등록되어 있으면 HTTP로 B만 추가하고 클라이언트를 다시 로드하세요. [이름을 지정해 등록](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### AI의 장치 선택 방식

Skills는 AI가 출력을 읽기 전에 장치와 연결 방식을 확인하도록 안내합니다. 등록 이름이나 저장된 별칭만으로는 활성 세션을 식별할 수 없습니다.

| 요청 또는 상황 | 예상 동작 |
| --- | --- |
| `rk3588` 시리얼 콘솔 읽기 | 별칭이 `COM9`에 해당하는지 확인하고 B에서 일치하는 세션만 읽습니다. |
| `SER-1` 읽기 | 읽기 전에 어느 Host를 사용할지 묻습니다. |
| 시리얼 별칭만으로 SSH 연결 요청 | 다른 셸을 건드리지 않고 SSH 대상 주소를 묻습니다. |
| Host B 연결 끊김 | 작업을 멈추고 B가 복구되면 다시 확인합니다. A로 전환하지 않습니다. |

### 세션 종료 또는 Host 중지

`list`로 번호를 확인하세요. 양쪽에 `SER-1`이 있으면 첫 명령으로 후보를 보고 `q`로 취소합니다. 두 번째 명령은 B의 시리얼 세션만 모든 사용자에 대해 닫습니다.

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

`cterm mcp --stop`에서 `127.0.0.1:37999`를 선택한 뒤 남은 세션을 확인하고 중지합니다. 대신 `cterm mcp --stop --endpoint 37999`를 실행해도 됩니다. A는 계속 작동합니다.

관리 가능한 로컬 Host만 검색합니다. 세션, 번호, 기록은 분리되지만 같은 계정은 토큰, 키, 설정을 공유할 수 있습니다. 포트를 나눠도 장치 접근 권한은 분리되지 않습니다. [로컬 Host 관리](docs/reference/cli.md#local-host-management)

## SSH 키 관리

### 기본 키

`cterm setup key`를 실행해 보드 로그인 키를 만들고 공개 키를 확인하세요. 보드 계정의 `~/.ssh/authorized_keys`에 공개 키를 한 번 추가하면 SSH, SFTP, SCP, MCP에서 쓸 수 있습니다. 다시 실행하면 같은 공개 키가 표시됩니다.

ChannelTerm은 [설정 디렉터리](docs/reference/configuration.md#paths) 아래의 `ssh/identities/`에 키 파일을 저장합니다. Windows 경로는 `%APPDATA%\channelterm\ssh\identities\`입니다.

기본 개인 키 파일은 `ChannelTerm_ed25519`이고 공개 키 파일은 `ChannelTerm_ed25519.pub`입니다. `config.toml`에 따로 등록할 필요가 없습니다. 보드에는 공개 키만 복사하세요.

### 기존 키 가져오기(선택 사항)

다른 키로 이미 로그인할 수 있다면 아래 예제의 Windows 경로와 `board.example`을 실제 값으로 바꾸세요. `--import`는 원본 파일을 그대로 두고 키를 `ssh/identities/`에 `vendor_key`라는 이름으로 복사합니다. `cterm ssh key bind`는 해당 계정, 호스트, 포트 조합에 사용할 키 이름만 `config.toml`에 기록합니다.

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### 새 로그인에 사용할 키 선택

`-i PATH`로 지정한 키가 대상에 연결된 키보다 우선합니다. 둘 다 없으면 기본 키를 사용합니다. 기본 키가 없고 서버가 암호 인증을 허용하면 로컬 터미널에서 암호를 입력할 수 있습니다. 대상에 연결된 키가 없으면 오류가 발생합니다.

`cterm ssh list`는 활성 대상, 저장된 별칭, 키 매핑 및 다음 로그인에 사용할 키를 표시합니다. [SSH 로그인 및 호스트 확인](docs/getting-started/ssh-terminal.md)

## 파일 전송

### 시리얼 · SER-1

공유 시리얼 터미널에서 `Ctrl+] f`로 전송 메뉴를 열거나 다른 창에서 다음 명령을 실행하세요.

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

전송에는 유휴 Linux 셸과 [파일 전송 안내](docs/getting-started/file-transfer.md)에 나열된 도구가 필요합니다. SHA-256을 검증하고 기존 대상을 덮어쓰지 않도록 새 이름을 선택합니다. 전송 중 공유 연결에서 `Ctrl+C`를 누르면 취소 여부를 묻습니다. 정리가 끝나 임대를 해제할 때까지 다른 쓰기는 차단됩니다.

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

SSH와 동일한 키/비밀번호 인증 및 호스트 검증을 사용하며, 터미널 Session과 독립된 연결로 동작합니다.
기존 파일을 덮어쓰려면 `--overwrite`가 필요합니다. 디렉터리 처리, 취소 동작과 제한은
[파일 전송](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)을 참조하세요.

## GDB 원격 디버깅

디버거가 Linux 프로그램에 연결되는 방식을 선택하세요. 각 방식에는 대상 호환 도구와 일치하는 심볼이 필요합니다.

| 방식 | GDB 연결 경로 | 디버깅 중 콘솔 / Session |
| --- | --- | --- |
| [직렬 브리지](#직렬-gdb-브리지-windows--wsl2) | 워크스테이션 GDB → ChannelTerm → 보드 직렬 포트; 아래는 Windows + WSL2 예제 | 복원할 때까지 GDB가 점유 |
| [직렬 콘솔 + TCP](#공유-직렬-콘솔--ethernet-gdb-디버깅) | 워크스테이션 GDB → 보드 네트워크; 호환 GDB가 있는 WSL2, Linux, Windows, macOS | 독립된 셸/로그 작업에 사용 가능 |
| [관리형 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP가 GDB 제어; Host, 셸, 도구, ELF가 같은 네이티브 Linux 환경 | 선택한 Session은 디버깅 중 점유됨 |

### 직렬 GDB 브리지: Windows + WSL2

```mermaid
flowchart LR
    AI["AI 클라이언트"]
    Human["사용자 터미널"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM 포트"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["대상 호환 GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux 보드 / gdbserver"]
    AI -->|"MCP: 준비 및 관리"| Host
    AI -->|"프로세스 도구: GDB 명령"| GDB
    Human ---|"attach / AI 보고서"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"직렬 RSP"| Board
```

[시리얼 브리지 준비](docs/getting-started/gdb-debugging.md#prepare-and-open) · [WSL2에서 GDB 연결](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

이 직렬 브리지에서는 AI가 실제 명령과 관찰 결과를 `debug_bridge_report`로 연결된 터미널에 보고할 수 있습니다. AI 보고서로 명시되며 GDB의 완전한 자동 기록은 아닙니다.

### 공유 직렬 콘솔 + Ethernet GDB 디버깅

```mermaid
flowchart LR
    AI["AI 클라이언트"]
    Human["사용자 터미널"]
    Host["ChannelTerm Host"]
    GDB["워크스테이션 GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux 보드"]
        Console["직렬 셸 / 로그"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"프로세스 도구: GDB 명령"| GDB
    Host <-->|"직렬"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

[TCP로 연결](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

이 TCP 경로는 `rsp-client`나 `debug_bridge_*` 없이 gdbserver에 직접 연결합니다. 사람과 AI는 공유 직렬 활동을 볼 수 있지만 외부 GDB 명령과 결과는 디버거 출력에 남으며 직렬 터미널에 자동으로 표시되지는 않습니다.

## 동작 원리

`SER-1` 같은 번호는 해당 Host에서만 유효합니다. Host를 중지하면 그 Host의 세션이 모두 닫힙니다. [아키텍처 개요](docs/architecture/overview.md)

각 읽기 클라이언트는 독립적인 커서를 사용합니다. 원시 쓰기는 직렬화되지만 셸 명령의 의미까지 조정하지는 않습니다. 명령 실행, 전송 및 디버깅 중에는 애플리케이션 임대가 다른 쓰기를 일시적으로 차단합니다. 소유권과 동시성은 [공유 Session](docs/getting-started/shared-session.md)을 참고하세요.

## 설정

`config.toml`에는 시리얼 프로필, 연결 정책, SSH 별칭 및 키 매핑이 저장됩니다. 연결을 저장하면 [현재 창의 문자 인코딩](docs/reference/configuration.md#connection-aliases)도 별칭별로 저장됩니다. 별칭이 같아도 시리얼과 SSH의 인코딩은 별도로 저장됩니다. SSH 비밀번호는 설정 파일에 기록되지 않습니다.

다음 예에서는 계정, 호스트, 포트에 따라 관리되는 키를 선택합니다. 매핑에는 키 이름만 기록됩니다.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json`은 장치 식별 정보를 관리합니다. `http-auth-token`을 비공개로 유지하세요. [시리얼 프로필](docs/getting-started/serial-profiles.md) · [설정 및 경로](docs/reference/configuration.md)

## 문서

- [문서 색인](docs/README.md)
- [시리얼 터미널 워크플로](docs/getting-started/serial-terminal.md)
- [SSH 셸 워크플로](docs/getting-started/ssh-terminal.md)
- [공유 Session](docs/getting-started/shared-session.md)
- [파일 전송 워크플로](docs/getting-started/file-transfer.md)
- [MCP Server](docs/getting-started/mcp-server.md)
- [GDB 디버깅 워크플로](docs/getting-started/gdb-debugging.md)
- [CLI 레퍼런스](docs/reference/cli.md)
- [MCP 도구 레퍼런스](docs/reference/mcp-tools.md)
- [식별자와 참조](docs/reference/identifiers.md)
- [아키텍처 개요](docs/architecture/overview.md)

정확한 명령 플래그와 기본값은 실행 중인 프로그램의 `--help` 출력을 기준으로 합니다.

## 로드맵

시리얼과 SSH PTY 셸은 구현된 Transport이며, 전용 SFTP 및 기존 SCP 파일 클라이언트도 사용할 수 있습니다. 임의의 SSH exec, Telnet, 더 강력한 다중 쓰기 조정은 향후 방향이며 구현된 기능이나 릴리스 약속이 아닙니다.

ChannelTerm은 현재 JTAG/OpenOCD, 가상 시리얼 장치, 내장 AI 또는 다중 에이전트 오케스트레이션을 구현하지 않습니다.

## 라이선스

ChannelTerm은 [Apache License 2.0](LICENSE)에 따라 제공됩니다.
