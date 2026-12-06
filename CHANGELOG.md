# Changelog

## Unreleased

- Per-user installation reports semantic version changes and publishes editable Agent definitions.
  Upgrades preserve modified and custom files. Manage them with `cterm registry` or create a draft
  from `cterm init --mcp`. [Registry commands](docs/reference/cli.md#agent-registry)

- `channelterm init --mcp` now asks you to choose one Agent and transport after scanning PATH. Manual setup is available even when the scan finds no clients. Scripts that supplied only a transport must now select and confirm a displayed cell. [CLI reference](docs/reference/cli.md#init)

Tagged versions use the project's [generated release notes](https://github.com/akira-init1/ChannelTerm/releases).
