# Build and Install from Source

Building ChannelTerm from source requires Go 1.26 or newer. Prebuilt release binaries do not require
a local Go installation. Use a currently supported patched Go toolchain for production
and release builds. Run commands from the repository root.

```powershell
go version
go run ./cmd/channelterm --help
go run ./cmd/channelterm version
```

An ordinary direct source build prints output in this form (Go version and platform depend on the
local environment):

```text
channelterm devel
commit:   unknown
built:    unknown
go:       GO_VERSION
platform: linux/amd64
```

Tagged release artifacts receive their version through the documented release script. Build a native
development executable with:

```powershell
go build ./cmd/channelterm
```

Install that executable for the current user without administrator privileges:

```powershell
./channelterm install
```

The command copies the running executable to the platform's per-user program location, creates both
the `channelterm` and `cterm` commands, adds the command directory to the current-user PATH only when
needed, and creates the minimal default `config.toml` only when it is absent. Open a new terminal if
the command reports that PATH changed.

On Linux and macOS the short command is a symbolic link to the single installed binary. On Windows
the two `.exe` files are synchronized copies because creating symbolic links is not reliably
available to an unelevated process. Rerunning a newer downloaded executable with `install` updates
an installer-owned installation. Compare the displayed versions and SHA-256 hashes, especially if
both versions say `devel`. When the installer asks `Continue Unknown? [Y/n] (default: y):`,
press Enter to install the target or enter `n` to keep the installed build. The downgrade prompt uses the same default.
Windows retains the per-user Programs directory. On Linux and macOS, `~/.local/bin` remains the
command directory. Installation also publishes the bundled Agent definitions and preserves edited
files. Inspect them with `cterm registry list` and `cterm registry validate`.
[Platform paths and update rules](../reference/cli.md#install-and-uninstall).
Existing command files without an installation manifest are never
overwritten; `--adopt` accepts them only when their checksum matches the running binary.

If power loss leaves a command pair that fails ownership verification, keep the manifest and
both commands. Compare the recorded `binary_sha256` with a trusted copy of the recorded build.
Restore that verified executable and its corresponding short command (an identical Windows copy
or the relative Unix symlink), then rerun the downloaded installer. If the matching build is
unavailable, use a portable binary while investigating. Registry interruption and backup recovery
are covered under [Agent registry](../reference/cli.md#agent-registry).

Ordinary uninstall removes installed commands, an installer-added PATH entry, and installation
state while preserving user data:

```powershell
channelterm uninstall
```

Destructive removal requires an explicit confirmation, or `--yes` for intentional automation:

```powershell
channelterm uninstall --purge
channelterm uninstall --purge --yes
```

`--purge` removes the serial and SSH profile files, adjacent locks, and the known default `config.toml`, `state.json`, and `http-auth-token` files but
does not edit third-party MCP client configurations or delete unknown files from the configuration
directory. On Windows a temporary helper finishes deleting the running installed executable after
the uninstall command exits.

Before relying on a local build, run:

```powershell
go test ./...
go vet ./...
```

The repository also includes scripts that rebuild `dist/` for the six supported desktop targets with
`CGO_ENABLED=0`:

- PowerShell: `./scripts/build.ps1`
- Bash on Linux: `./scripts/build.sh`

Both scripts inject the current 12-character Git commit and one UTC RFC 3339 build timestamp into
every artifact. A commit is suffixed with `-dirty` when tracked or untracked worktree changes exist.

Set `CHANNELTERM_VERSION` only when intentionally producing versioned artifacts. Maintainers use
`./scripts/release.sh VERSION` from a clean annotated `vVERSION` tag; it runs the release checks and
creates `dist/SHA256SUMS` without publishing anything. Pushing that tag starts the GitHub Release
workflow, which rebuilds and packages the same six targets, adds the bundled Agent Skills archive,
verifies the archives and checksums, and publishes them only after every expected asset is present.

The targets are Windows, Linux, and macOS on `amd64` and `arm64`. Cross-compilation proves that the
code builds for a target; it does not prove native console behavior or communication with a physical
serial device. Go and the intermediate build artifacts identify macOS as `darwin`, while published
release archive filenames use the more recognizable `macos` label.

See [Building and testing](../development/building-and-testing.md) for the full development checks.
