[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**일상 작업과 장치 디버깅을 위한 시리얼 및 SSH 터미널**

Windows, Linux, macOS에서 AI 클라이언트 없이 GUI나 CLI를 사용할 수 있습니다. 권한을 받은 에이전트는 MCP를 통해 사람의 개입 없이 터미널 출력을 읽거나 독립적인 SSH 파일 전송을 수행할 수 있습니다. 사용자는 장치 출력을 지켜보다가 공유 터미널의 제어권을 넘겨받을 수 있습니다. 여러 에이전트에 개별 자격 증명과 권한을 부여하고 각각 철회할 수 있습니다.

시리얼 포트나 SSH 접속 대상에 별명을 붙여 저장하고 이를 조회할 수 있는 에이전트 자격 증명을 지정할 수 있습니다. Host가 연결 대상을 확인하면 에이전트는 그 별명으로 터미널 출력을 읽고 입력을 보내거나 파일을 전송할 수 있습니다. 각 작업에는 별도의 권한이 필요합니다. 기본값은 수동 연결입니다. 관리자는 현재 Host가 실행되는 동안 또는 지정한 Host가 다시 시작된 후에 Agent가 검증된 호스트 키로 SSH 연결을 요청하도록 허용할 수 있습니다. 관리자가 터미널 작업과 파일 전송의 프로토콜 및 방향을 별도로 승인하면 Agent가 재시작 후 새 작업을 시작할 수 있습니다. 장치 작업은 재실행되지 않습니다. 저장된 Channel에서 관리자는 Agent별 유효 권한을 확인하고 한 작업의 임시 및 영구 권한을 함께 취소할 수 있습니다. GUI 없이도 `channelterm grants`로 관리할 수 있습니다. [저장된 채널 관리](docs/reference/cli.md#saved-channels).

GDB를 통해 AI가 중단점을 설정하고 Linux 프로그램을 단계 실행하며 변수를 확인할 수 있습니다. Windows가 직렬 포트에 연결하고 WSL2가 GDB를 실행하거나, 공유 콘솔을 유지하면서 GDB가 보드의 Ethernet을 사용할 수 있습니다. 에이전트가 외부 GDB 브리지를 열려면 해당 직렬 연결에 대한 `rsp` 권한이 필요합니다. [디버깅 구성 선택](#gdb-debugging).

> 이 문서는 한국어 안내 문서입니다. 동작, 옵션, 호환성에 관한 기준은 영문
> [README](README.md), 현재 소스 코드와 `channelterm --help`입니다.

짧은 부팅 대기 시간에도 Host가 U-Boot를 중단하고 프롬프트를 확인할 수 있습니다. 문제 조사용 진단 ZIP을 내보낼 수 있으며 원시 바이트 포함은 선택 사항입니다. 에이전트에는 현재 시리얼 연결에 대한 `uboot` 권한이 필요합니다. [U-Boot 및 진단 절차](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

모든 Session은 이제 인증된 작업 제어를 기본으로 사용합니다. 최신 CLI/Electron은 자동으로 대응하며, 이전 쓰기 클라이언트와 인증되지 않은 stdio는 마이그레이션이 필요합니다. 사용자가 제어권을 인수하면 충돌하는 터미널 작업을 중단한 뒤 복구합니다. 해당 터미널의 에이전트 입력은 사용자가 명시적으로 허용할 때까지 중지됩니다. 별도로 승인된 SSH 파일 전송은 인수 중에도 계속하거나 새로 시작할 수 있습니다. 복구를 확인하지 못하면 Session을 닫을 수 있습니다. 중단된 입력을 재전송하지 않습니다. [마이그레이션 안내](docs/getting-started/http-authentication-migration.md#default-controlled-sessions)를 참고하세요.

Electron의 AI 접근 차단은 재연결 후에도 저장된 연결을 보호합니다. 사용자가 일시적으로 제어권을 인수하면 기존 에이전트는 명시적인 재개를 기본 3분까지 기다릴 수 있습니다. [터미널 목록과 제어](docs/reference/gui-menus.md#terminal-directory-and-naming)를 참조하세요.

Electron 시작 화면에서 **AI 연동**을 열어 연결된 Host를 Codex, Claude Code 또는 Pi에 등록하세요. OpenCode는 수동으로 설정합니다. 새 에이전트가 터미널을 읽으려면 명시적인 권한이 필요합니다. 쓰기는 기본적으로 비활성화되어 있습니다. 에이전트 ID 목록에서 **에이전트 권한**을 열어 이 호스트의 장치 조작을 허용할 수 있습니다. [에이전트 연결](docs/reference/gui-menus.md#ai-integration).

## ChannelTerm을 사용하는 이유

터미널을 열어 둔 채 AI와 같은 장치 연결을 사용하세요.

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

관찰자는 각자의 커서로 출력을 읽습니다. 연결된 CLI는 에이전트의 새 입력을 미리 보여 줍니다. Electron은 장치 출력을 표시하고 활동 패널에 쓰기 출처와 바이트 수를 표시합니다. [외부 디버거의 표시 범위](#gdb-debugging).

## 제공하는 기능

- **콘솔 공유:** 사람의 CLI와 AI/MCP가 같은 직렬 또는 SSH Session을 사용합니다.
- **작업 확인:** 연결된 CLI에서 에이전트 입력과 장치 출력을 함께 확인합니다.
- **Linux 디버깅:** 관리형 GDB, 직렬 브리지 또는 네트워크 GDB를 사용합니다.
- **파일 전송:** 공유 직렬 Session과 SHA-256 검증 또는 독립 SFTP/SCP 연결을 사용합니다.
- **attach로 시작:** `channelterm attach`가 로컬 공유 Host를 자동 생성할 수 있습니다.

## 설치

[Releases](https://github.com/akira-init1/ChannelTerm/releases)에서 운영체제와 아키텍처에 맞는
압축 파일을 내려받아 같은 릴리스의 `SHA256SUMS`와 대조하십시오. 압축을 푼 디렉터리에서
Windows는 `.\channelterm.exe install`, Linux/macOS는 `./channelterm install`을 실행합니다.
미리 빌드된 바이너리를 사용하는 데는 Go가 필요하지 않습니다.

소스에서 빌드하려면 Go 1.26 이상이 필요합니다. 현재 지원되는 패치 릴리스를 사용하고
저장소 루트에서 빌드하십시오.

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install`은 현재 실행 중인 바이너리를 현재 사용자의 표준 프로그램 위치로 복사하고 `channelterm`과
`cterm` 명령을 만듭니다. 필요한 경우에만 해당 위치를 사용자 PATH에 추가하며, 설정이 없으면 최소
설정을 초기화합니다. PATH 변경이 보고되면 새 터미널을 여십시오. `channelterm uninstall`은 설치
프로그램이 소유한 명령과 PATH 변경을 제거하지만 사용자 데이터는 보존합니다.
`channelterm uninstall --purge`는 명시적으로 확인한 뒤에만 설정, 장치 상태 및 로컬 HTTP 인증 정보를
삭제합니다.

설치 시 현재 버전과 대상 버전이 표시되며 수정한 에이전트 정의는 보존됩니다. `cterm registry list`로 정의를 확인하고 `cterm registry add my-agent`로 사용자 정의 초안을 만들 수 있습니다. [에이전트 레지스트리](docs/reference/cli.md#agent-registry).

지원되는 데스크톱 대상은 Windows, Linux, macOS의 amd64/arm64입니다. 자세한 내용은
[소스에서 빌드 및 설치](docs/getting-started/build.md),
[`install` / `uninstall` 전체 계약](docs/reference/cli.md#install-and-uninstall),
[설정 경로](docs/reference/configuration.md)와
[빌드 및 테스트](docs/development/building-and-testing.md)를 참고하십시오.

서명되지 않은 릴리스 후보는 Windows amd64와 Linux amd64(WSL2)에서 제한된 사용을 위한 검증을 통과했습니다. [플랫폼별 검증 범위와 남은 항목](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc).

## 빠른 시작: 명령 하나, 터미널 하나

감지된 시리얼 장치, 저장된 Profile, 그리고 기본 HTTP Host를 사용할 수 있을 때 그 안의 Session을
나열합니다.

```bash
channelterm list
```

Host가 실행 중일 필요는 없습니다. 연결할 수 없으면 `list`는 MCP를 offline으로 표시하면서 로컬
장치와 Profile은 계속 보여 줍니다.

전체 옵션 계약은 [CLI 참조](docs/reference/cli.md#list)를 확인하십시오.

에이전트 설정은 선택 사항입니다. AI 없이 사용하려면 아래의 플랫폼별 명령으로 이동하세요. HTTP를 선택하여 설치된 에이전트를 독립 ID로 등록하세요. 전용 자격 증명 파일에서 지정된 환경 변수를 설정한 뒤 에이전트를 다시 로드하세요. 수동 또는 원격 설정에는 `channelterm agent add`를 사용하세요. 쓰기에는 명시적인 권한 부여가 필요합니다. [MCP](docs/getting-started/http-authentication-migration.md).

Host를 시작할 때마다 총 밸브는 닫혀 있습니다. 운영자는 `channelterm valve open`으로 이미 승인된 AI 장치 접근을 허용하고 `channelterm valve close`로 차단할 수 있습니다.

```bash
channelterm init --mcp
```

원하는 에이전트와 전송 방식에 해당하는 셀을 선택합니다. 예를 들어 `1a`는 첫 번째 에이전트의 HTTP 설정입니다. 확인하면 해당 에이전트만 설정됩니다. PATH에서 에이전트를 찾지 못해도 `L`로 전체 목록을, `M`으로 수동 설정 방법을 볼 수 있습니다.

그다음 현재 플랫폼에 맞는 명령 하나만 실행합니다.

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

이 `serial` 명령 하나가 시리얼 장치를 열고 현재 터미널을 연결합니다. 기본 엔드포인트에서 호환되는
Host가 실행 중이 아니면 임시 로컬 HTTP MCP Session Host도 자동으로 시작합니다. 시작 메시지에서
Session 참조와 ID를 확인할 수 있습니다.

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

HTTP Agent가 이 임시 터미널의 출력을 읽으려면 현재 등록에 읽기 권한을 부여하세요. 다시 연결하면 권한을 새로 부여해야 합니다. 입력도 허용하려면 Agent의 쓰기를 활성화하고 해당 등록에 쓰기 권한을 부여하세요. [임시 터미널 접근 권한 부여](docs/reference/cli.md#temporary-session-terminal-access).

이 빠른 경로에는 MCP 서버용 별도 터미널이 필요하지 않습니다. 연결이 유지되는 동안 설정된 HTTP MCP
클라이언트는 `http://127.0.0.1:37099/mcp`를 사용하여 같은 `SER-1`을 조작할 수 있습니다. 생성한
연결이 종료되면 임시 Host와 그 Host가 소유한 모든 Session도 중지됩니다.

`--label board`는 선택적인 표시 이름이지 식별자가 아닙니다. 다른 클라이언트는 `SER-1` 또는 전체
Session ID를 사용해야 합니다.

### 마지막 터미널을 닫은 후

연결하기 전에 별도 터미널에서 다음 명령 중 하나로 Host를 시작합니다. 아래 표는 기본 설정에서 마지막 사용자가 `Ctrl+] q Enter`로 정상적으로 나가고 다른 클라이언트나 작업이 해당
Session을 사용하지 않을 때의 동작입니다.

| 목적 | Host 시작 명령 | 결과 |
| --- | --- | --- |
| 사용 후 직렬 포트 해제 | `channelterm mcp --transport http` | 포트가 즉시 해제됩니다. SSH Session도 닫히므로 기존 셸에 다시 연결할 수 없습니다. Host는 완전히 유휴 상태가 된 후 약 30초 뒤에 종료됩니다. |
| Host만 유지하고 다음 연결 대기 | `channelterm mcp --transport http --idle-exit-timeout 0s` | Host는 연결을 계속 기다리고 포트 또는 SSH Session은 즉시 해제합니다. 다음 SSH 연결에서는 새 셸이 열립니다. |
| Host와 기존 Session 유지 | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | 포트는 계속 사용 중입니다. Host와 SSH 연결이 유지되는 동안 기존 SSH 셸에 다시 연결할 수 있습니다. |

Host에 `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp`가 표시되면 클라이언트가 연결할 수 있습니다. 이후 출력이 없어도
정상입니다. SSH를 사용하려면 다른 터미널에서 `channelterm ssh user@host.example --shared` 명령을 실행합니다. 유지된 셸에 다시 연결하려면 처음
표시된 참조를 사용합니다(예: `channelterm attach SSH-1`). Host 터미널에서 `Ctrl+C`를 누르면 해당 Host의 모든 Session이 닫힙니다.

### 자주 쓰는 워크플로

| 목적 | 명령 |
| --- | --- |
| 공유 시리얼 Session을 열고 임시 Host 자동 시작 | `channelterm serial COM8 --baud 115200` |
| 지원되는 AI 클라이언트에 공유 HTTP Host 설정 | `channelterm init --mcp` |
| 기존 Session 목록 확인 또는 연결 | `channelterm list --kind session` 실행 후 `channelterm attach SER-1` |
| MCP 공유 없는 비공개 시리얼 연결 열기 | `channelterm serial COM8 --private --baud 115200` |
| 구조화된 Session 활동 관찰 | `channelterm events SER-1` |
| 현재 공유 연결에서 안내식 파일 전송 메뉴 열기 | `Ctrl+]`를 누른 다음 `3 Enter` 누르기 |
| 공유 Session으로 파일 송수신 | `channelterm file send firmware.bin --session SER-1` 또는 `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

파일 전송이나 디버거가 제어하는 동안을 제외한 일반 터미널 사용에서는:

```text
Ctrl+C      원격 터미널에 0x03 전송
Ctrl+] q Enter    현재 CLI 종료(소유한 임시 Host가 있으면 Host도 중지)
Ctrl+] ? Enter    로컬 이스케이프 도움말 표시
```

`cterm serial list`에서 `1n=Bench`를 입력하면 첫 번째 장치에 이름을 붙일 수 있습니다. 연결 대상을 확인하고 저장하면 Host가 오프라인이어도 프로필과 Channel이 저장됩니다. SSH 프로필도 같은 이름 필드를 사용합니다.

전체 로컬 제어는 [CLI 참고 문서](docs/reference/cli.md#attach), 클라이언트 설정과 운영자가 연 Session에 대한 Agent 접근 권한은 [MCP 안내](docs/getting-started/mcp-server.md)를 참고하세요.

등록된 에이전트의 호출은 별도 터미널에서 `channelterm agent activity --watch`를 실행하거나 데스크톱 앱의 **보기 > 에이전트 활동**에서 확인할 수 있습니다. 두 화면은 같은 호스트의 스냅샷을 사용합니다. [에이전트 활동 모니터링](docs/getting-started/mcp-server.md#monitor-agent-activity).

재사용 가능한 워크플로 지침을 사용하려면 Agent Skills 호환 클라이언트에 번들
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)을
설치하십시오. `channelterm init --mcp`는 MCP 클라이언트를 구성하지만 Skill은 설치하지 않습니다.

HTTP Host는 등록된 Bearer 인증 정보를 요구하며 기본적으로 루프백에서만 수신합니다. 로컬 CLI/Electron은 별도의 관리 인증 정보를, AI는 독립 인증 정보와 명시적 쓰기 권한을 사용합니다. [신뢰할 수 있는 LAN에서 수신](docs/getting-started/mcp-server.md#listen-on-a-lan)할 수도 있습니다. 원격 클라이언트는 자신의 인증 정보를 `Authorization` 헤더로 보냅니다. TLS 및 별도의 네트워크 접근 제어 없이 엔드포인트를 공개하지 마세요.

<a id="워크플로-예"></a>
<a id="임베디드-linux-디버깅"></a>
<a id="ai가-조작하고-사람이-관찰"></a>
<a id="사람이-개입"></a>

## 공유 터미널 사용 예

이 예제에서는 Host에서 에이전트의 쓰기를 허용하고, 연결 대상을 확인한 터미널 등록에 `exec` 권한을 부여합니다.

실행을 담당하는 Host에서 Master Valve를 열고 Channel Valve 상태를 확인한 뒤, `channelterm collab start`로 해당 Agent와 터미널 등록에 `terminal.exec`를 허용합니다. 동일한 Agent 자격 증명을 사용하는 클라이언트는 이 승인을 공유합니다. Host를 다시 시작하면 승인이 종료됩니다. [CLI 사용 절차](docs/reference/cli.md#approve-an-agent-on-a-terminal).

이 예제는 터미널 제어 메타데이터를 보내는 클라이언트를 사용합니다. 대상과 명령만 보내는 표준 MCP 클라이언트에서는 현재 `terminal_exec`를 실행할 수 없습니다.

연결된 CLI는 Agent 명령을 로컬 `AI` 활동 블록으로 표시합니다. `terminal_exec`는 해당 명령을 유휴 Bash 프롬프트의 기록에 남기지 않습니다. 블록 다음에 나오는 줄은 여전히 장치의 원시 터미널 출력이며, 짧은 명령 임대가 해제되면 사람이 다시 입력할 수 있습니다.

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

실제 명령 출력은 연결된 장치에 따라 다릅니다. `AI` 블록은 구조화된 Session 이벤트에서 생성한 로컬 표시이며, 장치 바이트 스트림이나 저장된 터미널 출력에 삽입되지 않습니다. 원시 키 입력과 대화형 프로그램에는 계속 `terminal_write`를 사용하며, 장치의 기존 명령 기록 동작을 유지합니다.

## SSH 셸 공유

인증이 허용된 개인 키를 사용하거나 요청 시 비밀번호를 입력하세요. 암호화된 개인 키는 암호문구를 요청합니다(둘 다 저장되지 않습니다).
알 수 없는 서버는 표시된 지문을 확인한 뒤 `yes`를 입력하면 공개 키가 `~/.ssh/known_hosts`에 저장됩니다.
변경된 서버 키는 거부됩니다. 이러한 입력에는 대화형 터미널이 필요합니다.

```bash
# 터미널 1: 셸을 열고 해당 프롬프트에서 uname -a를 실행합니다.
channelterm ssh user@192.168.1.50

# 터미널 2: 같은 셸의 출력을 보고 사용합니다.
channelterm attach SSH-1

# 세 번째 터미널에서 같은 Host를 통해 다른 SSH 대상에 연결합니다.
channelterm ssh user@192.168.1.51 --shared
```

첫 번째 명령을 계속 실행해 두세요. 종료하면 이 Host와 Session도 닫힙니다. 기본 로컬 공유 포트가 사용 중이면 `--listen`과 출력된 attach 엔드포인트로 별도 Host를 사용하세요. 키 경로, 호스트 검증, 포트 및 현재 제한은 [SSH 워크플로](docs/getting-started/ssh-terminal.md)를 참조하세요.

## SSH 파일 전송

SFTP로 파일을 전송하고 원격 파일을 관리할 수 있으며, 호환되는 POSIX 서버에서는 기존 SCP도 사용할 수 있습니다.

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

Electron GUI에서도 열린 SSH Session의 보내기/받기 메뉴로 SFTP/SCP 진행률을 확인하고 취소할
수 있습니다. 단일 SFTP 파일은 이어받기 옵션을 선택하거나 CLI 명령에 `--resume`을 추가해
재개할 수 있으며, 기존 부분과 전체 파일을 검증합니다. SCP와 디렉터리는 재개를 지원하지
않습니다. [SSH 파일 전송 절차](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume)를 참조하세요.

SSH와 동일한 키/비밀번호 인증 및 호스트 검증을 사용하며, 터미널 Session과 독립된 연결로 동작합니다.
기존 파일을 덮어쓰려면 `--overwrite`가 필요합니다. 디렉터리 처리, 취소 동작과 제한은
[파일 전송](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)을 참조하세요.

공유 터미널 Session을 통한 파일 전송은 간단한 Linux-shell 프로토콜을 사용합니다.
독립된 SSH 파일 연결은 SFTP 또는 기존 SCP를 사용합니다.

<a id="ai-파일-및-로컬-제어"></a>

## 공유 Session을 통한 파일 전송

같은 공유 시리얼 Session으로 일반 파일과 디렉터리도 전송할 수 있습니다. AI 클라이언트나 보드에 별도로 설치하는 전송 에이전트는 필요하지 않습니다. 실행 중인 공유 `attach`에서 `Ctrl+]` 다음 `3 Enter`를 누르면 안내식 송수신 메뉴가 열립니다. 디렉터리는 표준 tar와 확인 응답이 있는 취소 가능한 청크 전송을 사용합니다. 같은 작업을 명령으로도 실행할 수 있습니다.

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

전송에는 유휴 Linux 셸과 [파일 전송 안내](docs/getting-started/file-transfer.md)에 나열된 도구가 필요합니다. SHA-256을 검증하고 기존 대상을 덮어쓰지 않도록 새 이름을 선택합니다. 전송 중 공유 연결에서 `Ctrl+C`를 누르면 취소 여부를 묻습니다. 정리가 끝나 임대를 해제할 때까지 다른 쓰기는 차단됩니다.

GUI와 CLI 파일 전송은 기본적으로 Base64를 사용하며 장치에 `base64`와 `tr`이 필요합니다.
`--wire raw`는 XON/XOFF를 사용하지 않는 호환 8비트 연결에서만 사용하세요. 파일 내용은 변경되지 않습니다.

선택적 이어받기는 파일과 폴더의 양방향 전송을 지원하며 GUI/Host 재시작 후에도 수동으로 재개할 수 있습니다. GUI 체크포인트 옵션을 켜거나 `--resumable`을 사용한 뒤 `file resume JOB_ID --session SESSION`으로 재개하세요. 스냅샷, 검증, 불확실한 게시 결과는 [재개 절차](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories)를 참조하세요.

AI 클라이언트는 단일 MCP 도구 `file_transfer`로 Host의 파일, 여러 선택 항목, 디렉터리 및 선택적인
TAR/gzip 묶음을 시리얼이나 SSH로 전송할 수 있습니다. 먼저 전용 Host 전송 디렉터리를 설정하고 해당 클라이언트에 대상, 프로토콜, 전송 방향별 권한을 부여하세요.
[전송 절차](docs/getting-started/file-transfer.md#managed-mcp-transfers)를 참고하세요.
Session별 권한을 받은 에이전트는 인증 정보를 전달받지 않고도 기존 SSH 연결에서 SCP 또는 SFTP를 사용할 수 있습니다.

<a id="gdb-debugging"></a>

## GDB 원격 디버깅

디버거가 Linux 프로그램에 연결되는 방식을 선택하세요. 각 방식에는 대상 호환 도구와 일치하는 심볼이 필요합니다.

| 방식 | GDB 연결 경로 | 디버깅 중 콘솔 / Session |
| --- | --- | --- |
| [직렬 브리지](#gdb-serial-bridge) | 워크스테이션 GDB → ChannelTerm → 보드 직렬 포트; 아래는 Windows + WSL2 예제 | 복원할 때까지 GDB가 점유 |
| [직렬 콘솔 + TCP](#gdb-serial-tcp) | 워크스테이션 GDB → 보드 네트워크; 호환 GDB가 있는 WSL2, Linux, Windows, macOS | 독립된 셸/로그 작업에 사용 가능 |
| [관리형 GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP가 GDB 제어; Host, 셸, 도구, ELF가 같은 네이티브 Linux 환경. 로컬 운영자 또는 위임받지 않은 사람 관리자만 이용 가능. Host와 셸은 일반 사용자로 실행하며 Agent별 디버깅 대상 권한은 아직 지원하지 않음. | 선택한 Session은 디버깅 중 점유됨 |

<a id="gdb-serial-bridge"></a>

### 직렬 GDB 브리지: Windows + WSL2

**Windows가 직렬 포트에 연결하고, WSL2가 GDB를 실행하며, AI가 원격 디버깅을 진행합니다.** Windows ChannelTerm Host는 COM 포트와 공유 Session을 유지합니다. WSL2의 대상 호환 GDB가 Linux용 `channelterm rsp-client`와 인증된 TLS/TCP 브리지를 거쳐 보드의 Linux gdbserver에 연결합니다.

**제어 및 관찰**

```mermaid
flowchart TB
    AI["AI 클라이언트"]
    Human["사용자 터미널"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>대상 호환<br/>GDB"]
    AI -->|"MCP:<br/>준비 및 관리"| Host
    AI -->|"프로세스 도구:<br/>GDB 명령"| GDB
    Human ---|"attach / AI 보고서"| Host
```

**RSP 데이터 경로**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>대상 호환<br/>GDB"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>COM 포트"]
    Board["Linux 보드<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"직렬 RSP"| Board
```

Windows 직렬 드라이버와 Linux 도구 모음을 계속 사용할 수 있습니다. 직렬 장치는 Windows에 남고 보드에 네트워크 GDB 포트를 열 필요가 없습니다.

1. Windows에서 `channelterm init --mcp`(HTTP)로 AI 클라이언트를 설정하고, 예를 들어 `channelterm serial COM8 --baud 115200`으로 보드에 연결합니다. 보드에서 확인한 직렬 설정을 사용하고 소유 Host를 계속 실행하세요.
2. [준비 단계](docs/getting-started/gdb-debugging.md#prepare-and-open)에 따라 TTY 상태를 저장하고 보드에서 호환되는 `gdbserver --once stdio`를 준비한 다음 MCP로 `debug_bridge_start`를 호출합니다. AI가 WSL2에서 GDB를 실행하려면 프로세스 실행 도구도 필요합니다.
3. WSL2에서 Linux용 ChannelTerm, 대상 호환 GDB와 일치하는 ELF를 사용합니다. 비공개 연결 설명자를 WSL 파일시스템의 `bridge.json`으로 저장하세요(`chmod 600`). 네트워크와 경로는 [WSL2 안내](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)를 참고하고 아래 파일 경로를 바꾸세요.

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. Windows에서 `channelterm debug list` 또는 `channelterm debug list --json`으로 브리지 포트와 상태를 확인합니다. GDB detach 후 보드가 셸로 돌아왔는지 확인하고 저장한 TTY 상태로 `debug_bridge_restore`를 호출하여 공유 터미널 사용을 재개합니다.

이 직렬 브리지에서는 AI가 실제 명령과 관찰 결과를 `debug_bridge_report`로 연결된 터미널에 보고할 수 있습니다. AI 보고서로 명시되며 GDB의 완전한 자동 기록은 아닙니다.

<a id="gdb-serial-tcp"></a>

### 공유 직렬 콘솔 + Ethernet GDB 디버깅

직렬 콘솔에서 로그와 셸 작업을 공유하면서 GDB는 네트워크로 통신합니다. 직렬 Host와 GDB는 같은 컴퓨터나 서로 다른 컴퓨터에 둘 수 있으며, 드라이버와 대상 도구 모음을 각 환경에 맞게 선택할 수 있습니다.

```mermaid
flowchart TB
    AI["AI 클라이언트"]
    Human["사용자 터미널"]
    Host["ChannelTerm Host"]
    GDB["워크스테이션 GDB<br/>WSL2 / Linux<br/>Windows / macOS"]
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

직렬 셸에서 계속 명령을 실행하려면 gdbserver를 해당 대화형 셸과 독립적으로 실행하세요. 워크스테이션 GDB에 일치하는 ELF를 로드하고 제한된 네트워크를 통해 아래처럼 연결합니다(`TARGET_IP`와 포트를 바꾸세요). 대상 시작, 프로그램 입출력, SSH 터널은 [직렬 콘솔 + TCP 절차](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)를 참고하세요.

```text
(gdb) target remote TARGET_IP:2345
```

이 TCP 경로는 `rsp-client`나 `debug_bridge_*` 없이 gdbserver에 직접 연결합니다. 사람과 AI는 공유 직렬 활동을 볼 수 있지만 외부 GDB 명령과 결과는 디버거 출력에 남으며 직렬 터미널에 자동으로 표시되지는 않습니다.

CI는 Linux PTY에서 실제 GDB/gdbserver로 관리형 GDB/MI와 외부 브리지를 검증합니다. 설정, 호환성, SSH 대안과 복구는 [전체 안내](docs/getting-started/gdb-debugging.md)를 참고하세요.

## 동작 원리

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Session Host는 연결과 Session 수명을 소유합니다. Serial 또는 SSH Transport가 프로토콜에 독립적인 Channel을 설정하며, Session은 이 Channel을 읽고 출력, 활동 및 이벤트를 제한된 메모리에 보관하며 쓰기를 직렬화합니다. CLI와 MCP 어댑터는 동일한 Core 동작을 재사용합니다. 강조 표시나 `AI` 활동 블록 같은 표현은 저장된 터미널 데이터와 분리됩니다.

각 읽기 클라이언트는 독립적인 커서를 사용합니다. 원시 쓰기는 직렬화되지만 셸 명령의 의미까지 조정하지는 않습니다. 명령 실행, 전송 및 디버깅 중에는 애플리케이션 임대가 다른 쓰기를 일시적으로 차단합니다. 소유권과 동시성은 [공유 Session](docs/getting-started/shared-session.md)을 참고하세요.

`SER-1` 같은 공유 참조는 소유 Host 프로세스 안에서만 유효합니다. Host를 중지하면 해당 Session이 닫힙니다. 추가 연결은 독립적으로 종료할 수 있지만, 임시 Host를 소유한 연결이나 소유 SSH 명령을 종료하면 해당 Session도 닫힙니다. 계층 경계는 [아키텍처 개요](docs/architecture/overview.md)를 참고하세요.

## 설정

`config.toml`은 사용자 기본값을 저장합니다. 시리얼 및 SSH 프로필은 선택한 설정 파일과 같은 디렉터리의 `connections/serial.toml`과 `connections/ssh.toml`에 저장됩니다. `state.json`은 관리되는 장치 식별 정보를 저장합니다. `http-host.json`은 공개 Host ID로 독립 HTTP 클라이언트 등록 정보를 선택합니다. 클라이언트 token은 비밀 인증 정보이므로 공유하거나 커밋하지 마세요.

```powershell
# 시리얼 Profile을 저장하고 다시 사용합니다.
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# 이 작업에서 다른 config.toml을 사용합니다.
channelterm config --config ./channelterm.toml serial list
```

[시리얼 Profile](docs/getting-started/serial-profiles.md) · [설정 레퍼런스](docs/reference/configuration.md)

## 문서

- [문서 색인](docs/README.md)
- [Electron GUI 프로토타입 및 개발](docs/development/electron-gui.md) — 기본 로컬 Host에 자동으로 연결하거나 시작하며, GUI에서 직렬 및 SSH 세션을 직접 생성할 수 있습니다. 장치 폴더를 탐색하고 직렬 연결로 파일과 폴더를 양방향 전송하며 GUI에서 진행 상황을 확인할 수 있습니다. 여러 창과 터미널 탭을 열고 공유 세션을 종료하지 않고 탭을 새 창으로 이동할 수 있습니다. 탭 순서를 바꾸고 독립적인 출력 커서를 가진 두 터미널 뷰를 좌우 또는 위아래로 표시할 수 있습니다.

**AI Integration**에서 에이전트를 등록하고 MCP 구성을 확인하거나 선택한 ID의 구성 복구를 승인할 수 있습니다. [설정 및 복구](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

로컬 서명되지 않은 [데스크톱 패키지](docs/development/electron-gui.md#local-desktop-packages)는 Electron과 일치하는 Host/CLI 도우미를 포함하므로 사용자는 Node나 Go를 설치할 필요가 없습니다. Windows x64 ZIP 및 사용자별 설치 프로그램 검사가 제공됩니다. 다른 네이티브 대상과 실제 장치는 추가 검증이 필요하며, 서명과 데스크톱 배포는 구성되지 않았습니다.

기본적으로 HTTP Host는 사용하지 않는 Session을 해제하고 유휴 상태가 지속되면 종료됩니다. Host 설정에서 MCP를 백그라운드로 계속 실행할 수 있습니다. [유휴 정책과 마이그레이션](docs/reference/configuration.md#host-idle-policy)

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

시리얼과 SSH PTY 셸은 구현된 Transport이며, 전용 SFTP 및 기존 SCP 파일 클라이언트도 사용할 수 있습니다. 임의의 SSH exec 및 Telnet은 향후 방향이며 구현된 기능이나 릴리스 약속이 아닙니다.

ChannelTerm은 현재 JTAG/OpenOCD, 가상 시리얼 장치, 내장 AI 또는 다중 에이전트 오케스트레이션을 구현하지 않습니다.

## 라이선스

ChannelTerm은 [Apache License 2.0](LICENSE)에 따라 제공됩니다.
