# Building and Testing

## Required checks

For a normal Go change, format every changed Go file, then run the repository checks from the root:

```powershell
gofmt -w <changed-go-files>
go test ./...
go vet ./...
go test -race ./...
```

The root module excludes `./bin` from wildcard package discovery. This
Git-ignored artifact directory can contain standalone diagnostics and generated
Go fragments. Keep product packages and their tests in the repository source tree.

Tagged release builds use the current stable Go patch release. The `go`
directive in `go.mod` specifies language and module compatibility. Check the
toolchain version against Go security advisories before distributing local builds.

On macOS, the resumable transfer tests use a local shell to simulate the target board. Install
Homebrew `coreutils` and put its unprefixed commands on the test process's path.

```sh
brew install coreutils
PATH="$(brew --prefix coreutils)/libexec/gnubin:$PATH" go test ./...
```

The simulated board uses GNU `stat` to report free space and GNU `mv` to publish a directory
without replacing a competing destination. CI configures these tools for the macOS Go job.

The pinned serial dependency has a local flow-control patch in a nested module. Also run
`go test go.bug.st/serial -run 'TestFlowControl|TestDiscovery|TestSerialAliasOwnership' -count=1` (with `-race` on Linux).
These tests use flag structures and disposable Linux PTYs, not physical ports. See the
[patch maintenance instructions](../../third_party/serial/CHANNELTERM.md).

Run `go test -race ./internal/core/config -run '^TestChannelExecutionAcrossProcesses$' -count=3`
to check local Host ownership. A subprocess holds an SSH claim while the parent
claims an independent serial interface. The test covers conflicting Channel IDs
across backends, peer aliases and SSH takeover after an abrupt process exit.
For the equivalent hardware checks, see [same-board interface ownership](#same-board-interface-ownership).

The local SSH dependency is a nested module. Run `go test golang.org/x/crypto/ssh`
and `go test -race golang.org/x/crypto/ssh` alongside the repository suite to exercise
file channel cancellation, bounded cleanup and concurrent traffic. See the
[dependency maintenance notes](../../third_party/xcrypto/CHANNELTERM.md).

Documentation-only changes do not require formatting unchanged Go files but still require repository
tests and vet before completion.

### Repeated native testing on Windows

For repeated local Windows runs, use the stable-path runner instead of starting a new temporary
test executable on every invocation:

```powershell
./scripts/test-windows.ps1
./scripts/test-windows.ps1 -Packages ./internal/transport/ssh -Run '^TestHostTrust' -Count 3
```

The runner compiles each selected test package with `go test -c` under the ignored
`bin/tests/windows-<arch>/<import-path>/tests.exe` tree, then runs it from its source directory.
Paths remain stable between runs, including helper subprocesses created by tests. The default is
one uncached run with the standard ten-minute test timeout. `-Race` additionally requires the same
Windows C compiler/CGO setup as ordinary `go test -race`. Cross-compilation overrides are rejected
because this runner executes native Windows binaries. Avoid concurrent runs sharing this output tree.

Windows Firewall identifies traditional program rules by executable path. Go's temporary build/test
paths can therefore trigger repeated access prompts. A stable path can reuse an existing decision,
although the first run or managed security policies can still prompt. This script does not create
firewall exceptions, disable protection, or expand network listeners. Network unit fixtures listen
on loopback only. CI and Linux/macOS can continue using the ordinary `go test` commands above.

Useful command-surface checks are:

```powershell
go run ./cmd/channelterm --help
go run ./cmd/channelterm attach --help
go run ./cmd/channelterm list --help
go run ./cmd/channelterm mcp --help
go run ./cmd/channelterm serial --help
go run ./cmd/channelterm ssh --help
```

Run the Session buffer benchmarks without unit tests with:

```powershell
go test -run '^$' -bench . -benchmem ./internal/core/session
```

## Build scripts

The Electron GUI is a separate build target with its own dependency lock and build output under
`gui/electron/`. Its [development guide](electron-gui.md#checks-and-isolated-host) owns the npm
checks and native desktop acceptance test. CLI commands below never invoke Node or npm; the GUI
asset build does not compile or copy Go Core. Its separate [local package command](electron-gui.md#local-desktop-packages)
builds matching Go companions and combines them with Electron; package acceptance is additional to
the checks above. Existing tagged CLI releases remain unchanged.

PowerShell:

```powershell
./scripts/build.ps1
```

Linux/Bash:

```bash
./scripts/build.sh
```

Both scripts delete and recreate `dist/`, set `CGO_ENABLED=0`, and build:

```text
windows/amd64  windows/arm64
linux/amd64    linux/arm64
darwin/amd64   darwin/arm64
```

The PowerShell script reports size, timestamp, and SHA-256 for each artifact. The Bash script
additionally requires `stat`, `sha256sum`, `awk`, and `date`. Do not keep unrelated files only in
`dist/` when running either script.

Direct Go builds report version `devel` with unknown commit and build time. Both repository build
scripts inject the current 12-character Git commit and one UTC RFC 3339 timestamp into all six
artifacts; a dirty worktree adds `-dirty` to the commit. Set `CHANNELTERM_VERSION` to inject one
version into both CLI output and MCP server metadata:

```bash
CHANNELTERM_VERSION=0.1.0 ./scripts/build.sh
```

## Continuous integration

`.github/workflows/ci.yml` runs on pushes, pull requests, and manual dispatch. It verifies the Go
1.26 release line declared by `go.mod`, tests natively on Linux, Windows, and macOS with the current
stable Go release, and runs formatting, `go vet`, the race detector, all six cross-builds, and
`govulncheck`. The Windows job also validates `scripts/build.ps1` and its version injection. A
release candidate should not be tagged until every job passes.

A separate Linux job installs GDB/gdbserver and runs both the managed and external GDB integration
suites with race detection and `CHANNELTERM_TEST_GDB=1`. It uses disposable local processes and
PTYs, without hardware or changes to system ptrace policy. Missing tools or denied ptrace access
fail this opted-in job instead of silently skipping the suite. The 310-second idle test remains
separately opt-in through `CHANNELTERM_TEST_RSP_LONG=1`.

`.github/workflows/release.yml` runs only when a tag matching `v*` is pushed. It validates that the
tag is `v` followed by a SemVer version, strips the `v` for the embedded CLI version, tests and
cross-builds with `CGO_ENABLED=0`, and packages all six supported targets. Windows archives are ZIP
files containing `channelterm.exe`; Linux and macOS archives are tarballs containing `channelterm`.
All executable archives also include the project `LICENSE` and `THIRD_PARTY_NOTICES`.
Public macOS archives use `macos` in their filenames, such as
`channelterm_0.1.0_macos_arm64.tar.gz`; the underlying Go build target and intermediate artifact
names retain the toolchain's `darwin` identifier.
Starting with v0.2.0, a platform-independent `channelterm_skills_VERSION.zip` contains the tracked
files under `skills/`, with each skill directory at the archive root, plus the project `LICENSE`.
The packaging step checks the archive layout and file bytes against the source files. See the
[Skill installation workflow](../getting-started/mcp-server.md#install-the-bundled-agent-skill)
for the archive layout and client setup.
The workflow writes `SHA256SUMS` for all seven archives, verifies the archive contents, checksums,
and injected version, and then creates or updates the GitHub Release for the same tag. Ordinary
branch pushes and pull requests cannot run this release workflow.

Release publishing uses the GitHub CLI and the workflow's `contents: write` permission. The Release
is kept as a draft while assets are uploaded and checked, and is published only after all eight
expected assets (seven archives and `SHA256SUMS`) are present. A failed build, package, checksum,
upload, or remote asset check therefore cannot publish a new incomplete Release.

## Tagged release verification

On Linux, from a clean final commit, create an annotated tag, run the release verifier, inspect the
artifacts, and only then push the tag:

```bash
git tag -s v0.1.0 -m "ChannelTerm v0.1.0"
./scripts/release.sh 0.1.0
git push origin v0.1.0
```

Use `git tag -a` instead of `git tag -s` only when signing is unavailable. `scripts/release.sh`
requires a SemVer 2.0 version and rejects leading-zero core identifiers, malformed prerelease/build
identifiers, a dirty worktree, or a missing/mismatched/lightweight tag. It runs tests, vet, and the
race detector; rebuilds all six targets with version and provenance metadata; verifies all five
metadata fields in the native Linux binary; and writes `dist/SHA256SUMS`. It does not publish the
tag or artifacts. After this local verification succeeds, pushing the `vVERSION` tag starts the
GitHub Release workflow described above.

## Evidence boundaries

- Unit tests confirm fake-backed package behavior, error semantics, cancellation, buffering, and
  adapters.
- SSH transport and CLI tests start loopback SSH servers with ephemeral keys. They confirm
  authentication, PTY/shell requests, cancellation, cleanup, and shared Session access through the
  existing HTTP tools, including separate CLI processes. These generated-key servers do not
  prove OpenSSH interoperability. The separate opt-in local suite below runs actual OpenSSH
  and Linux PTYs and requires runtime dimension synchronization and full-screen redraw.
- `go vet` performs static analysis; it is not a runtime test.
- SFTP tests exchange real protocol packets with an in-memory filesystem over an ephemeral-key
  loopback SSH server. SCP tests cover framing, binary payloads, normal peer EOF, cancellation,
  and hostile record/path rejection. These are separate from real OpenSSH/server validation.
- A cross-build confirms compilation only.
- Native console raw-mode behavior must be checked on the target OS.
- Serial behavior must be checked with a real device and its known settings.
- Network exposure and client interoperability need an actual MCP client/environment when those
  boundaries change.

Report exact commands and results. Do not claim real hardware, another OS, or external MCP client
verification based only on unit tests or cross-compilation.

### Release candidate validation at 7b30bbc

The unsigned candidate passed controlled-use acceptance on Windows amd64 and Linux amd64.
The evidence below applies to artifacts built from this commit.

| Target | Evidence | Boundaries |
| --- | --- | --- |
| Windows amd64 | CLI ZIP, desktop ZIP and per-user NSIS installation and launch, Companion reuse and shutdown | Authenticode and upgrades from earlier desktop installers remain unverified. |
| Linux amd64 | CLI and desktop under WSL2 Ubuntu 24.04, deb installation and tar launch with X11 | Physical Linux desktops, Wayland and other distributions remain unverified. |
| Windows and Linux arm64 | CLI and desktop artifacts inspected | Native installation and execution remain unverified. |
| macOS amd64 and arm64 | CLI cross-build and archive inspection | Native execution, desktop packaging, signing, notarization and Gatekeeper remain unverified. |

A Windows amd64 Host and one embedded Linux board passed three-client serial sharing, human
takeover, bidirectional serial/SCP/SFTP integrity checks, selective revocation and resource release.
After forced executor process exit, the same Agent established a fresh SSH registration and started
new work. The old task remained interrupted with unknown outcome. The board stayed powered during
this check. Physical reboot, RTS/CTS and service-manager boot/crash recovery remain unverified.

The candidate's Go binary scans found no matches at scan time. Build-time npm and Python image-tool
advisories remain in scope for release review. Mutable CI action and toolchain references can change
later builds. Review the actual artifacts and signing status for each distribution.

### Same-board interface ownership

Use a board with an authorized serial console and SSH login. Verify its current network address
and SSH host key through the console or another trusted source. Record the serial settings.
Use two local Host processes with separate listeners, a shared disposable Channel catalog and
test credentials. Keep the board and both registrations live during the concurrent checks.

1. Bind a serial Channel on the first Host and a pinned SSH Channel on the second. On Linux,
   compare `/proc/sys/kernel/random/boot_id` through the two terminals to confirm they reached
   the same running board. Verify a second open of the occupied serial port or SSH peer from
   the other Host fails. Check that both original terminals still respond.
2. Publish a terminal read grant through the serial owner. Start an Agent read, withdraw its
   grant and reload on that Host. Verify the read is cancelled and a fresh read is denied.
   Restore the rule in the shared file. A reload sent to the SSH Host must fail for the serial
   Channel, and the Agent must still be denied on the serial owner.
3. Test normal shutdown and abrupt exit of the serial owner in separate runs. Once the OS
   releases the interface, open it on the surviving Host and bind the new registration. The
   Agent must still be denied until the new owner verifies the target and explicitly publishes
   the current rule. Confirm the original SSH registration still responds.

Record which ownership, authorization and data-transfer checks ran. For file verification,
use a unique test directory, check the bytes in both directions for each tested protocol,
and confirm cleanup. See the [Channel commands](../reference/cli.md#saved-channels) and
[terminal read permissions](../reference/configuration.md#saved-channel-terminal-permissions).

## Local OpenSSH integration tests

### Isolated operator approval

In a disposable Linux environment with util-linux `script`, build the CLI and the MCP test binary
as an ordinary user. Use a fresh directory. The opt-in supervisor requires chroot and setuid
privileges and uses reserved fixture UIDs 61001 and 61002 without creating OS accounts.

```sh
suite=$(mktemp -d)
CGO_ENABLED=0 go build -o "$suite/cterm" ./cmd/channelterm
CGO_ENABLED=0 go test -c -o "$suite/probe" ./internal/mcp
sudo env -i PATH=/usr/bin:/bin HOME=/tmp CHANNELTERM_TEST_ISOLATED_APPROVAL=1 \
  CHANNELTERM_TEST_EXECUTOR_CLI="$suite/cterm" "$suite/probe" \
  -test.run='^TestIsolatedSSHReadApproval$' -test.v -test.timeout=90s
```

The supervisor starts the Host and operator CLI under the trusted UID. The CLI reads a real
pseudoterminal. Both Agent MCP clients run under the other UID with separate Bearers and a
restricted filesystem. The fixture checks file and process access, socket and HTTP authentication,
the pinned SSH read, denial, withdrawal, conflicting decisions, rotation, and Host restart.

### Delegated SSH process restart

Set `CHANNELTERM_TEST_EXECUTOR_CLI` to the absolute path of a freshly built ChannelTerm CLI and run
`go test ./internal/mcp -run '^TestSSHLoginAfterExecutorCrash$' -count=1 -v` to test delegated SSH
login through the management and Agent CLIs. The test uses an ephemeral loopback SSH peer and
private test directories. It kills its own executor processes and checks that only a fresh
request can log in after a restart, subject to the current delegation. The Agent then performs terminal I/O and a checksummed SFTP upload. Linux also exercises `terminal_exec` through an interactive Bash PTY and requires util-linux `script`. The test checks interruption records, in-flight withdrawal, forbidden protocol/direction pairs and restoration of ordinary files.

Ordinary package tests also verify password fallback/retry, explicit first-host trust persistence,
rejected changed/revoked keys, cancellation, and concurrent trust writes using ephemeral credentials.
On Linux, `go test ./internal/cli/command -run '^TestSSHInteractiveAuthentication$'` drives the real CLI
through PTYs against a generated-key loopback server, including hidden password input and termios
restoration. It does not require sshd. On Windows,
`go test ./internal/cli/terminalinput -run '^TestPromptWindowsConsole$'`
launches an isolated hidden console to check Unicode input, hidden
passwords, cancellation, and console-mode restoration without altering the user's console.
The opt-in real OpenSSH suite below remains key-authenticated; password-only remote-server acceptance
and native macOS console interaction still need their own deployment validation.

On Linux/WSL2, `bash scripts/test-ssh-local.sh` runs the real OpenSSH suite with race detection.
For managed file transfer, `TestManagedOpenSSHLoopback` in `internal/mcp` accepts a separate
disposable loopback OpenSSH server running under the test user on the same filesystem. Point
`CHANNELTERM_TEST_MANAGED_LOOPBACK` at a temporary JSON file with `User`, loopback IP `Host`,
numeric `Port`, fixture private key path `Identity`, pinned known-hosts path `Trust`, compiled
ChannelTerm executable `CLI`, and private OpenSSH DEBUG1 log path `Log`. The server must permit
legacy SCP exec. Enable the SFTP subsystem for both protocols, or disable it and set `SCPOnly`
to true. The test counts authentication and subsystem requests and checks both copies on disk.
Set `CHANNELTERM_TEST_TRANSFER_BENCH=1` for three rounds of 16 KiB, 1 MiB, 16 MiB and a tree
of small files. Run `go test ./internal/mcp -run '^TestManagedOpenSSHLoopback$' -count=1 -v`.

The PTY suite uses its own fixture.
It requires a non-root user, OpenSSH server (`sshd`) and `ssh-keygen`, Python 3, Vim, htop, and Go.
Use `CHANNELTERM_TEST_SSHD=/absolute/path/to/sshd` and
`CHANNELTERM_TEST_HTOP=/absolute/path/to/htop` when those binaries are not on PATH. Extracted
binaries can use a caller-supplied `LD_LIBRARY_PATH`; the isolated test shell receives that path.
The script does not install packages, configure the system SSH service, or use personal keys.

The script creates and destroys a dedicated localhost server and invokes:

```bash
CHANNELTERM_TEST_OPENSSH_CONFIG=/path/to/test-config.json \
  go test -race ./internal/cli/command -run '^TestOpenSSH' -count=1 -v
```

The temporary JSON contains `user`, `host` (a loopback IP), `port`, `identity`, `known_hosts`,
and `htop` paths. Only use this opt-in with a dedicated local test server running as the current
user: tests write a temporary Vim file and one test terminates its own SSH connection's server
process. The packet-drop relay requires a dedicated unhashed `[host]:port` host-key entry.
The script creates these inputs, uses a clean Bash shell, disables forwarding and passwords,
and permits only its generated client key. It disables server `StrictModes` for that temporary
credential location; it does not bypass ChannelTerm host-key verification.

Without `CHANNELTERM_TEST_OPENSSH_CONFIG`, ordinary `go test ./...` skips these external-server
tests and continues to run self-contained loopback unit tests. Test fixture keys never enter the
repository. Logs and temporary credentials are removed by the runner when it exits; on failure,
server diagnostics are printed before cleanup.

The real suite checks initial PTY negotiation, Vim and htop interaction, Ctrl+C, local escape,
owner/observer shutdown, terminal restoration, server connection termination, explicit reopening,
and packet dropping after setup. Resize tests require remote `stty size` to follow the owner
from `36 100` to `43 132` and through successive/burst changes. They verify that secondary
attachments do not compete, initial flag overrides persist until a local change, zero dimensions
are ignored, Vim reports updated dimensions, and htop redraws at the new height. The unit suite
also covers invalid sizes, watcher cancellation, concurrent Resize/Close, and a blocked resize
released by Close. See the
[SSH workflow](../getting-started/ssh-terminal.md#current-validation-limits-and-recovery) for the
remaining lifecycle and recovery boundaries. No native Windows/macOS or physical network-failure
claim follows from this localhost suite.

## Local GDB integration tests

Run the managed suite as a non-root Linux user with GDB, gdbserver, GCC, Bash, and
util-linux installed (including `/usr/bin/setpriv` and `/usr/bin/setsid`):

```bash
CHANNELTERM_TEST_GDB=1 go test -race ./internal/mcp -run '^TestGDBLocal' -count=1 -v
```

To run the same managed and external coverage as CI:

```bash
CHANNELTERM_TEST_GDB=1 go test -race ./internal/mcp -run '^TestGDB(Local|ExternalPTY)' -timeout 10m -count=1 -v
```

The suite creates disposable ELF executables and PTYs and uses the real MCP SDK, GDB/MI, and
gdbserver. It needs local Unix sockets and ptrace permission for its own test processes. It does not
change ptrace policy or contact hardware. Without this opt-in, ordinary tests skip these cases.
Extracted binaries may use a caller-supplied PATH and LD_LIBRARY_PATH. GDB/gdbserver are runtime test
tools, not bundled Go dependencies. Coverage includes the addition workflow, thread inspection,
normal exit, safe attach/detach, automatic lease renewal, disconnect cleanup, authorization/retries,
ELF mismatch, unsafe attach rejection, and missing-shell recovery that must fail closed. Ordinary
unit tests cover binary fragmentation, empty reads, invalid UTF-8, buffer loss, final ACK tracking,
lease conflicts/expiry, input tracking, and MI cancellation.

Attach fixtures close inherited non-stdio descriptors and signal readiness before tracing starts.
Tests deliberately pass a pipe and PTY to confirm isolation; separate cases retain them and require
attach rejection. The disconnect fixture handles `SIGINT` and resumes interrupted sleeps, then must
remain alive and lose its tracer within a bounded wait. This tests cleanup with a signal-tolerant
target, not survival of arbitrary applications after an interrupted debugging connection.

See [the workflow](../getting-started/gdb-debugging.md#validation-and-diagnostics) for operational
diagnostics. These tests do not validate physical serial settings or boards. Other desktop builds
still compile, but `debug_start` rejects non-Linux hosts; cross-build success does not validate their
terminal behavior.


## External RSP bridge verification

Ordinary tests include fake serial Sessions, real loopback TLS sockets, and (on Linux) an actual PTY
with a `cat` byte-stream simulator. The latter is named
`TestRSPBridgePTYBinaryAndShellRestoration`; it checks bytes, independent target preparation, and
exact terminal-mode restoration. It does not validate GDB, Windows/WSL networking, or a physical board.
Port tests cover cursor advancement after release, wraparound, active/external port conflicts,
strict exhaustion/dynamic fallback with a reduced test pool, concurrent allocation and reuse,
and reservation through authentication/disconnect. Exact cursor and reduced-pool concurrency tests
use a per-allocator bind fake so other processes cannot take ports between a probe and the asserted
allocation. Separate real TCP tests retain OS bind exclusion, exhaustion/fallback, concurrent
allocation/release, and authentication/disconnect coverage. Control tests exercise
missing/silent/wrong-response clients, separate-stream authentication, no heartbeat bytes in RSP,
lease expiry, the lifetime cap, and final-byte draining. Silent TCP peers simulate application
stalls/half-open behavior; they are not an OS packet-loss or Windows firewall test.
The relevant concurrency checks are:

```bash
go test -race ./internal/core/debugger ./internal/core/app ./internal/mcp ./internal/cli/command -run 'TestRSP|TestBridge|TestExternalBridge|TestDebug|TestMI|TestRelay|TestFinalExitACK' -count=1
```

The optional wall-clock idle test runs for 310 seconds using real TLS/control sockets and a fake
serial Session (no GDB or hardware). It sends no RSP data and calls no management renewal:

```bash
CHANNELTERM_TEST_RSP_LONG=1 go test -race ./internal/core/app -run '^TestRSPBridgeIdleFiveMinutes$' -timeout 7m -count=1 -v
```

Tests need local socket permission; a sandbox refusal to bind is an environment failure. Linux PTY
coverage uses `sh`, `stty`, and `cat` and reports a skip if these are unavailable. The original opt-in
managed GDB suite remains separate. The external real-GDB test prepares gdbserver through existing
terminal APIs, then independently launches GDB and the `rsp-client` pipe helper:

```bash
CHANNELTERM_TEST_GDB=1 go test -race ./internal/mcp -run '^TestGDBExternalPTY$' -count=1 -v
```

This test requires GDB/gdbserver/GCC and local ptrace permission, builds a temporary helper, and
checks breakpoints, step/next/finish, a variable value, registers, backtrace, detach, and exact TTY restoration.
It also reports actual external commands/results through MCP and reads them from Session events.
Ordinary tests cover report authorization, retry ordering, rejected secrets, cancellation and
heartbeat independence, event-history overwrite, multiple attach observers, retained replay, and
control-escaped previews. Report failures are followed by successful byte relay in both directions.
It uses native Linux executables and a PTY, not an ARM board. GDB is launched by the test driver,
not by the Application bridge. Extracted test tools can use private PATH/LD_LIBRARY_PATH settings.
The expanded external suite adds real GDB/helper process termination and MCP closure. Enable the
310-second paused-breakpoint test separately so ordinary CI stays fast:

```bash
CHANNELTERM_TEST_GDB=1 CHANNELTERM_TEST_RSP_LONG=1 go test -race ./internal/mcp -run '^TestGDBExternalPTY' -timeout 10m -count=1 -v
```

During the long test no MCP renewal or RSP output occurs; the test checks both leases, then resumes
step/inspection/detach and verifies exact TTY recovery. Crash tests retain write exclusion and close
the Session without claiming board-side cleanup. They require Linux pidfds for signalling only the
disposable helper process. Their fixture builds a native executable and a private connection file.

On a Windows machine, run `go test ./internal/core/debugger -run '^TestBridge' -count=1 -v` to check
native loopback TLS, port reservation, and keepalive semantics. An equivalent cross-compiled test
executable may be invoked through Windows interop from WSL; record the OS actually executing it.
This is endpoint validation, not COM/board validation. Packet blackholes, Windows firewall policy,
and real serial hardware still require the separate acceptance workflow.

Cross-builds cover all six desktop targets with CGO disabled;
they are not native Windows validation. Follow the
[external workflow's evidence checklist](../getting-started/gdb-debugging.md#evidence-boundaries-and-diagnostics)
for Windows/WSL2/Linux-board acceptance and record each tested board and architecture separately.

## CLI status bar checks

Ordinary Go tests cover split UTF-8/ANSI, device and menu screen isolation, wrapping,
concurrent output/status updates, cleanup failures, canceled/failed polling, registration identity,
pipe opt-out and unchanged independent MCP output/input. They need no physical ports or credentials.
The footer is local presentation; no Go build or ordinary test depends on Electron.

Opt in to the native synthetic keyboard probes on Windows or Linux, respectively:

```powershell
$env:CHANNELTERM_TEST_STATUS_CONSOLE = '1'
go test ./internal/cli/command -run '^TestStatusBarWindowsConsole$' -count=1
Remove-Item Env:CHANNELTERM_TEST_STATUS_CONSOLE
```

```bash
CHANNELTERM_TEST_STATUS_CONSOLE=1 go test -race ./internal/cli/command -run '^TestStatusBarLinuxConsole$' -count=1
```

These create a disposable ConPTY/Linux PTY and run a child test that compares ASCII, cursor-key,
UTF-8 Chinese and Enter bytes during status refresh. They neither open a device nor prove OS IME
composition, native desktop appearance, macOS rendering or arbitrary terminal-emulator compatibility.
Report WSL Linux execution as WSL, not a native Linux desktop. Windows requires ConPTY support.

For actual screen-state assertions, install the pinned Electron development dependencies first
(see [GUI setup](electron-gui.md)), then from the root on Windows run:

```powershell
New-Item -ItemType Directory -Force bin/tests | Out-Null
$env:CHANNELTERM_TEST_STATUS_TRACE = Join-Path (Get-Location) 'bin/tests/status-traces.json'
go test ./internal/cli/command -run '^TestStatusBarVTTrace$' -count=1
Remove-Item Env:CHANNELTERM_TEST_STATUS_TRACE
node -e "const e={...process.env};delete e.ELECTRON_RUN_AS_NODE;require('child_process').execFileSync(require('./gui/electron/node_modules/electron'),['scripts/test-cli-status.cjs','bin/tests/status-traces.json'],{env:e,stdio:'inherit',windowsHide:true});"
```

This feeds the production coordinator's bytes into pinned xterm and checks cursor preservation,
scrollback, Chinese text, wrap across status updates, clear-screen, absolute cursor addressing,
alternate screens, menu return, resize and cleanup. Set `CHANNELTERM_TEST_BOOT_TRANSCRIPT` to a
local UTF-8 text capture when exporting traces to exercise that boot log as well. See the
[local status bar](../reference/cli.md#local-status-bar). Separately test real terminals with interactive editing, IME, Ctrl+C,
`Ctrl+] q Enter`, EOF and connection failure. Record emulator/OS/version, expected versus actual output,
and use `--status-bar=false` as the ordinary-presentation recovery path.

## Grant management and unattended SSH acceptance

Build the CLI first. Set `CHANNELTERM_TEST_EXECUTOR_CLI` to its absolute path for this command.

```sh
go test -race ./internal/mcp -run '^TestSSHLoginAfterExecutorCrash$' -count=2
```

The test launches isolated HTTP Host processes, uses generated credentials and a loopback SSH
peer, kills the active executor, and requires the same Agent to finish new work on a fresh
registration. Linux also exercises managed Bash commands. Run
`go test -race ./internal/core/config -run '^TestBusinessPublicationProcessDeath$'` to check a
writer killed before and after protected grant replacement.

From `gui/electron`, `npm run test:desktop` exercises the production permissions dialog with
a local Host fixture. A temporary read immediately changes the Agent's MCP result. An offline
SSH Channel can have a persistent business approval and a separately configured login mode.

## Native packaged-device release gate

Use the [desktop native-device checklist](electron-gui.md#native-device-acceptance) in addition to
unit, race, cross-build and isolated package tests. Track all six supported OS/architecture pairs
separately. A physical serial open with no received data is only an open/ownership result; a failed
SSH login establishes neither shell nor file-transfer acceptance. Keep missing hardware,
credentials, IME and clean-machine environments explicitly unverified until exercised.

To check redirection, JSON decoding, and offline status with a built CLI, set
`CHANNELTERM_TEST_CLI_BINARY` to its absolute path and run
`go test ./internal/cli/command -run '^TestMachineOutputThroughNativeShell$' -count=1`.
The test uses PowerShell on Windows or `sh` on Unix, a temporary profile directory and a closed loopback endpoint.
