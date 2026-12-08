# Repository Map

This document is the sole canonical detailed source/package tree and ownership map. Summaries
elsewhere should link here instead of duplicating it.

The public repository currently has the following durable structure:

```text
ChannelTerm/
|-- .github/
|   `-- workflows/
|       |-- ci.yml                      Test, race, vet, vulnerability, and cross-build gates
|       `-- release.yml                 Tagged cross-build, packaging, checksums, and GitHub Release
|-- assets/brand/                   Tracked SVG app icon master; local derivatives in generated/
|-- cmd/
|   `-- channelterm/
|       `-- main.go                 Process entry point and composition root
|-- gui/
|   `-- electron/                   Independent Electron frontend (detailed ownership below)
|-- internal/
|   |-- cli/
|   |   |-- command/                Commands, flags, local output, host/client wiring
|   |   |-- highlight/              Presentation-only ANSI highlighting
|   |   |-- interactive/            Local escape state and snapshot-bound Matrix input/table presentation
|   |   `-- terminalinput/          Raw console setup, cancellable prompts, restoration, and terminal-size observation
|   |-- init/
|   |   `-- mcp/                    MCP client discovery, shared product manifests in registry/, rendering and installation
|   |-- install/                    Per-user executable install/uninstall, aliases, PATH, manifest
|   |-- core/
|   |   |-- app/                    Adapter-neutral application use cases
|   |   |-- channel/                Established stream contract and lifecycle
|   |   |-- config/                 Connection profiles and policy, user preferences, TOML/state persistence
|   |   |-- connectionpolicy/       Discovery-response policy decisions
|   |   |-- debugger/               GDB/MI, authenticated RSP endpoints/control keepalive, binary relay
|   |   |-- device/                 Discovery registry, events, identity state
|   |   |-- session/                Established Channel ownership, Session Manager, output and activity buffers
|   |   |-- tool/                   Protocol-neutral Tool and Registry
|   |   `-- transport/
|   |       |-- transport.go        Protocol-specific Channel establishment
|   |       `-- serial/             Serial implementation, discovery, metadata
|   |-- transport/
|   |   `-- ssh/                    SSH authentication, PTY shell Channels, dedicated and Session-bound SFTP/SCP clients
|   |-- guiapi/                     Desktop HTTP connection/profile adapter over Application
|   `-- mcp/
|       |-- server.go               MCP server and stdio/HTTP adaptation
|       `-- terminal/               Terminal tool names, schemas, and translation
|-- scripts/
|   |-- build.ps1                   Six-target build from PowerShell
|   |-- build.sh                    Six-target build from Linux/Bash
|   |-- build-electron.ps1          Native Windows desktop packaging
|   |-- build-electron.sh           Native Linux/macOS desktop packaging
|   |-- replace_icons.py            Import an SVG master, regenerate or check desktop icons
|   `-- release.sh                  Clean tagged release verification and checksums
|-- skills/
|   |-- cterm-file-transfer/         Serial/SFTP/SCP transfer workflows for AI clients
|   |-- cterm-gdb-debug/             Linux GDB workflows over serial, SSH, or TCP
|   |-- cterm-serial-debug/          Shared serial-debugging workflow for AI clients
|   `-- cterm-ssh-debug/             Shared SSH shell diagnosis workflow for AI clients
|-- docs/                           Public English technical documentation
|-- third_party/xcrypto/            Pinned SSH dependency with cancellable file-channel support
|-- third_party/serial/             Pinned serial dependency with reviewed native flow-control patch
|-- .gitattributes                  Cross-platform text line-ending policy
|-- .gitignore                      Local/build/generated-state ignore policy
|-- AGENTS.md                       Repository engineering rules
|-- CLAUDE.md                       Repository-specific assistant context
|-- README.md                       Public landing page
|-- LICENSE                         Apache License 2.0
|-- THIRD_PARTY_NOTICES              Required dependency redistribution notices
|-- go.mod
`-- go.sum
```

Tests use `*_test.go` beside the packages they exercise. The repository does not expose packages
outside `internal/`; consumers use the executable's CLI and MCP boundaries.

`third_party/serial` is a private dependency replacement, not a ChannelTerm public Go API.
Its [provenance and patch instructions](../../third_party/serial/CHANNELTERM.md) identify the
upstream revision, license and native flow-control changes. Session/Transport ownership remains
in the existing internal packages.

The private SSH dependency replacement and its [maintenance notes](../../third_party/xcrypto/CHANNELTERM.md) cover channel-level cancellation on shared connections.

The main ownership distinctions are deliberate:

- **Desktop HTTP adapter:** `internal/guiapi` exposes bounded SSH creation, SSH size control, serial-profile operations and the desktop companion's background MCP switch on the existing
  authenticated HTTP Host. It also serves the management-only Agent activity snapshot used by
  CLI and Electron. CLI composition mounts it beside MCP with the same Application;
  the CLI composition also adapts the fixed local SFTP/SCP companion request to Application
  using the existing file-command parser. See the
  [desktop Host API](../reference/gui-host-api.md).
  An opted-in Linux executor mounts the SSH read-review adapter on a separate private
  operator socket. The review CLI and Agent MCP tool call the same Application request
  lifecycle. [Authorization flow](data-flow.md#reviewing-a-fixed-ssh-read-grant).

- **Automation:** `.github/workflows` enforces hosted repository checks and publishes verified tag
  builds through GitHub Releases. `scripts` owns local build and release verification without
  publishing releases.
- **Agent workflows:** `skills` packages reusable instructions for selecting and sequencing the
  existing ChannelTerm CLI and MCP interfaces. Skills do not own product behavior or protocol
  schemas.
- **Adapter:** `cmd/channelterm`, `internal/cli`, and `internal/mcp` own process composition and
  external protocol or presentation concerns. `internal/init/mcp` owns local MCP-client
  configuration discovery, embedded schema validation, effective CLI Agent definitions and
  hash-based publication of registry JSON. CLI composition supplies the resource update to the
  installer. `internal/install` owns per-user executable placement,
  short-command aliases, PATH changes, and the installation ownership manifest. These packages may
  depend inward; Core may not depend on them.
- **Shared presentation data:** `internal/cli/highlight/defaults.json` owns the versioned default
  palette, semantic categories, rule priorities and prompt patterns. The CLI embeds it; Electron
  loads the same inert JSON through `shared/default-highlights.ts`. No Go implementation or Core
  dependency crosses into the GUI. The adjacent `testdata/defaults-cases.json` is the shared
  Go/JavaScript matching corpus, not runtime terminal content.
- **Application:** `internal/core/app` orchestrates adapter-neutral use cases and managed debug
  operations, bounded managed file transfers, unified debug observation records, and volatile
  credential-bound client instances/Session uses, Agent call activity, and idle reclamation decisions. CLI composition
  schedules those decisions and owns Host process shutdown. Application closes its device-work
  admission gate and joins recovery, debugger detach, and Session cleanup for that Host.
  It also owns bounded serial directory snapshots in the existing transfer child shell,
  serial U-Boot entry orchestration and bounded diagnostic archive retention/download
  use cases. These reuse Session cursors and application leases without adding Transport ownership.
  `internal/core/debugger` owns GDB/MI, pinned TLS connection endpoints, and the RSP relay through a minimal
  cursor-read/leased-write service; it never opens a terminal Transport. Application separately owns the pure external bridge lifecycle and its managed debug lease; the CLI `rsp-client` adapts external GDB pipe I/O and answers control heartbeats on the same authenticated endpoint.
- **Core services:** `internal/core/channel`, `session`, `config`, `connectionpolicy`, `device`, and
  `tool` own their protocol-neutral responsibilities. Channel owns established stream I/O and
  lifecycle; Session owns sharing, retained bytes, activity, and write serialization above it.
  `config` owns persistent terminal definitions and credential-bound discovery grants.
  It stores minimal device-task interruption records and coordinates their cross-process
  ownership. Application decides when device work can begin and when cleanup has finished.
  Application validates operator-selected bindings and returns caller-visible metadata.
  Session Manager retains each binding with the exact live registration. The established stream
  interface remains in `core/channel`.
  `config` also owns stable public HTTP Host identities, Agent identity and credential lifecycle, and
  bounded, digest-only independent HTTP client registrations. Its isolated SSH authority stores login and business delegations for the designated executor. Application
  propagates authenticated public provenance through leases and operation events without adding
  a Session owner. Application owns request access checks; terminal/desktop adapters classify
  effects, and CLI composition owns HTTP authentication and local credential bootstrap.
  `config` owns revision-checked ordinary defaults and per-protocol profile files. Host policy belongs to the executing identity domain.
- **Transport:** `internal/core/transport` defines protocol-specific Channel establishment.
  `internal/core/transport/serial` owns serial connection setup and discovery; its opened port is
  transferred to a Channel. Application opens that stream under the Host's endpoint reservation
  and passes it to Session. `internal/transport/ssh` owns credential-file parsing, host-key
  verification/persistence, authentication, and PTY/shell setup, then transfers the stream to a Channel with
  optional resizing on the same shell. The Host registers the authenticated connection and the
  driver counts its terminal and admitted file uses through cleanup. Dedicated file clients use the same authenticated setup but
  own independent SSH connections and SFTP subsystem/SCP exec channels. They do not become terminal
  Channels or Sessions. Application owns local file selection, copying, and destination containment.
  Its configuration exposes ordinary settings, paths, and context-aware adapter interaction callbacks;
  SSH-library types stay private to the
  implementation, outside the generic Channel, Session, Application, and CLI contracts.
  The concrete SSH package is outside `internal/core`; it implements the Core Transport contract
  and returns Core Channels. Application composes it using library-independent configuration,
  following the same opening responsibility as Serial without moving existing Serial code.

Update this map when a top-level directory or `internal` package is added, removed, moved, or
assigned a materially different stable responsibility.

## Electron source ownership

```text
gui/electron/
|-- AGENTS.md                       Electron-specific layering, security, performance, and review rules
|-- src/
|   |-- main/
|   |   |-- index.ts                Window/client ownership, tab handoff, static application scheme, validated IPC
|   |   |-- security.ts             Trusted caller and content-policy checks
|   |   |-- diagnostics.ts          Native destination selection lifecycle, verified archive saves and partial-file cleanup
|   |   |-- snippets.ts             Explicit bounded plaintext command library, no execution
|   |   |-- logging.ts              Bounded local recording, data/index rotation and joined stop/flush lifecycle
|   |   |-- agents.ts               Desktop consent and selections for registry-defined Go CLI operations
|   |   |-- agent-status.ts         Explicit connection probe status parsing
|   |   |-- agent-guides.ts         Version-specific guide display and native file location
|   |   |-- mcp-setup.ts            Fixed Go product/repair bridge and native file confirmation
|   |   |-- files.ts                Native picker/drop selections, local transfer preferences and fixed structured CLI file operations
|   |   |-- ssh-files.ts            Dedicated SSH CLI lifecycle, bounded progress and private credentials
|   |   |-- ssh-browser.ts          Dedicated SFTP browsing and confirmed management child lifecycle
|   |   |-- ssh-management.ts       Finite SFTP mutation intent and acknowledgement validation
|   |   |-- menu.ts                 Native menu rendering from bounded display hints
|   |   `-- host/                   Main-only credentials, MCP client, bounded local companion startup, validation, safe errors
|   |-- preload/                   Narrow contextBridge methods; no business decisions
|   |-- locales/                   Per-locale PO sources, ignored compiled modules, process-neutral resource imports
|   |-- renderer/
|   |   |-- components/            React application shell and view state
|   |   |-- sessions/              Session selection, terminal tab strip, debug observation sidebar and display metadata
|   |   |-- devices/               Read-only discovery observations and connection-decision presentation
|   |   |-- transfers/             Directory picker, explicit SFTP management and structured transfer progress
|   |   |-- terminal/              Per-view xterm presentation, bounded input, visibility-aware output pacing
|   |   |-- styles/                Desktop presentation
|   |   |-- host.ts                Renderer adapter for the typed Preload bridge
|   |   `-- main.tsx               React entry point
|   `-- shared/                    GUI bridge types, fixed channels, pure menu model and English message definitions
|-- scripts/                       Independent build/start/dev/notices, local desktop packaging and acceptance runners
|-- tests/
|   |-- host/                      Disposable Go composition using the real Host with fake I/O
|   `-- *.ts                       Host Client integration, security checks, fixture lifecycle
|-- package.json                   Independent npm dependency graph and commands
|-- package-lock.json              Exact resolved dependencies
|-- tsconfig.json                  Strict TypeScript checks
|-- vite.config.ts                 Renderer build and loopback development server
|-- lingui.config.ts               Official message extraction, PO format, locales and compilation policy
|-- index.html                     Renderer document
|-- THIRD_PARTY_NOTICES             GUI redistribution obligations and generated notice location
|-- .prettierignore                Excludes generated Lingui modules from formatting
`-- .gitignore                     Local dependencies, build output, compiled catalogs and test artifacts
```

Main owns the trusted peer directory, per-window tab navigation, independent Host Clients and file adapters per window; each Host Client owns bounded
attachment handles with independent cursors/codecs/queues. The shared startup coordinator reuses
the configured Host. Main's Host Client calls existing authenticated MCP tools; it does not import Go source, own a
Session, or manage leases. The Go fixture is test composition only, not a second production Host
or Core implementation. It opens no hardware and is not included in GUI production assets.
The `gui/` boundary can accommodate a future independent frontend; no Qt project is present.
See [GUI architecture](electron-gui.md) and [GUI development](../development/electron-gui.md).

Application's existing lease coordinator also owns default Session control scopes, generation
fencing, human takeover and bounded recovery results. This adds no package or secondary lifecycle
owner. The [Application module](../modules/application.md#default-session-control-and-recovery)
owns the detailed contract.
