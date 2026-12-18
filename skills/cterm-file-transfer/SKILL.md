---
name: cterm-file-transfer
description: Upload or download files and directories with ChannelTerm (cterm), choosing a shared serial Session, SFTP, or legacy SCP. Use for copying programs, collecting logs, verifying transferred files, or handling transfer failures and cancellation. Not for firmware flashing, rsync synchronization, or GDB debugging.
---

# ChannelTerm File Transfer

With shared stdio (`mcp --shared`), use the selected local HTTP Host. On `host_offline`, tell the user and stop. Only call `host_start` when the user explicitly asks to start the Host. Wait for the client to confirm each launch. If unavailable, ask the user to run `cterm mcp start` locally. Never bypass a missing or denied confirmation via the shell. After a restart, call `terminal_list_sessions` and verify the full Session ID again. Never replay an uncertain write automatically.

Treat `cterm` as an alias for ChannelTerm. Choose an existing supported transfer path; do not implement a new payload protocol with terminal writes. Copying a program does not authorize executing, installing, or flashing it.

## Verify the target before reading

**Never use `terminal_read` to identify a device.** Until you verify the requested target and transport, use only authorized inventory queries. Do not inspect terminal output, history, activity or logs, wait for bytes, attach, open a connection, send input or start a transfer or debugger to resolve uncertainty.

1. Respect any selected Host, address or Session. If the user specifies a Host or MCP endpoint for a target, query only that Host for it. Otherwise compare the client's actual MCP registrations. Never guess tool prefixes or scan ports. Use `terminal_list_sessions` for live IDs, transports and endpoints. Older Hosts may expose fewer queries.
2. Resolve serial aliases with `terminal_list_serial_profiles` and match the actual port to a live serial Session. Use `terminal_list_serial_ports` for physical presence. For SSH, match the requested account, host and port using `terminal_list_ssh_targets` or the live inventory. A serial alias supplies no SSH address. Even on one Host, serial and SSH may reach different boards.
3. Proceed only with one verified match per requested target. Labels, registration names, shared settings and the mere existence of a single Session do not establish device identity. If a reference is still ambiguous or evidence is incomplete or conflicting, list the candidates with registration, known URL, reference and endpoint and ask. If no match exists, report what is missing and stop. An explicit request to open a verified endpoint may proceed without an existing Session.

For multiple boards, verify each target and transport separately. Keep results separate and label each log or finding with its board, Host and Session when applicable.

- **Concurrent debugging:** Several boards can share one Host. Do not start another Host just because the user wants to work on them at once.
- **Isolated debugging:** Verify which Host owns each board or project and that separate groups use distinct Host endpoints. Two registration names can point to the same Host. If the requested separation is missing or unclear, explain the gap and ask before proceeding. Different MCP ports alone do not isolate credentials or permissions.

If the user requests SSH by board name and no SSH destination matches, check serial profiles and live ports for that name. Even if another board has the only SSH Session, **read neither terminal**. Ask for the board's SSH destination. If its serial Session is verified, offer that port as an alternative. Never switch transports without permission.

Keep the owning connection, full `session_id` and endpoint together across reads, waits, writes, transfers, debugging and closure. If the Host goes offline, restarts or the ID changes, stop and revalidate there. Never substitute another Host or reuse a short reference as proof. For CLI handoff verify the reachable URL and pass `--endpoint` where supported. Ask if the URL is unknown. Never infer it from a name or assume port 37099. Preserve discovery policy, trust prompts and operator approval.

## Select the path

Honor the user's chosen protocol. Otherwise choose from the actual reachable services and target state:

| Available connection | Workflow | Ownership and result |
| --- | --- | --- |
| SSH server with SFTP subsystem | Prefer `channelterm sftp` | Dedicated file connection; CLI exit status and verification output |
| SSH server requiring legacy SCP, with POSIX shell and `scp` | `channelterm scp` | Dedicated file connection; CLI exit status and verification output |
| Existing shared serial Session at an idle Linux shell | `channelterm file send` / `receive` | Host-managed transfer lease; CLI result and optional MCP transfer events |
| Bare MCU, bootloader, or unknown foreground program | Establish its actual protocol first | Do not send Linux shell transfer commands |

SFTP/SCP do not reuse the terminal's SSH connection, create a Session, or publish Session file-transfer events. They do not require an open terminal. Do not call `terminal_wait_file_transfer` for these dedicated connections. Protocol selection is a workflow decision, not an automatic CLI fallback after failure.

## Resolve files and execution access

- Identify direction, source, destination, and the intended Session/Host or SSH account/address. A local path belongs to the machine running the CLI; a file on the user's PC is not automatically accessible to an agent elsewhere. `localhost` also refers to that execution environment.
- Initiating any of these transfers requires CLI execution access and access to the relevant local files. MCP has no client-file upload tool and no SFTP/SCP tools. If the agent cannot run the CLI in the right environment, give the user the exact command to run there. For serial transfers, `Ctrl+] f` in their attachment is another entry point; MCP can still observe the result.
- Check the installed subcommand's `--help` before relying on version-specific options. Quote local-shell arguments, use board/SSH paths in POSIX form, and do not put passwords or private-key contents in commands or reports.

## SFTP and legacy SCP

Use the board account, address, SSH port and file paths. Each transfer selects the key bound to that exact destination or the default `ChannelTerm_ed25519`. Supply `-i PATH` only for an explicit override. A shared shell opened with a password can be reused for terminal I/O, but a new SFTP or SCP connection must authenticate independently. The examples use placeholders:

```sh
channelterm sftp user@host.example put ./app.bin /tmp/app.bin --verify=sha256
channelterm sftp user@host.example get /tmp/log.txt ./log.txt --verify=sha256
channelterm sftp user@host.example put ./release /tmp/release --recursive --verify=sha256
channelterm scp user@host.example get /tmp/log.txt ./log.txt --verify=sha256
```

- Authentication follows ChannelTerm SSH rules: verify a first-use fingerprint through a trusted source; a changed key requires independent fingerprint verification and explicit operator approval in the terminal. Revoked keys remain blocked. Use `--port`, `--identity`, and `--known-hosts` for explicit settings. Password/passphrase/trust prompts require a real terminal; unattended use needs usable key authentication and established host trust. `ssh-agent`, `~/.ssh/config`, and keyboard-interactive authentication are not supported.
- Directories require `--recursive`. Parent directories must already exist; create missing directories only within the requested destination scope. SFTP `mkdir` creates one level. Remote paths have no glob or tilde expansion. An existing destination directory receives the source basename.
- Existing files fail by default, unlike serial transfers' suffix-based collision handling. Use `--overwrite` only when replacement is intended. For SFTP replacement, consider `--overwrite --safe-replace --verify=sha256`: it stages each file, verifies it, and then replaces it. Upload requires the server's POSIX rename extension. It is not whole-directory rollback and does not preserve previous file metadata. SCP does not support safe replacement.
- SHA-256 verification is opt-in; the default is `none`. SFTP verification needs no remote shell/hash utility, but uploads require reading the destination back. Verified SCP requires remote `sha256sum` and checks for it before copying. Do not claim content verification from the progress bar or SSH encryption alone.
- Observe the CLI until exit. Successful completion follows file close, requested verification, and replacement, not merely 100% payload progress. Report the saved path, exit status, and whether SHA-256 was requested and matched. A recursive transfer verifies files individually, not one stable directory digest.
- Ctrl+C cancels immediately without the serial attachment's confirmation menu. `--operation-timeout` bounds the whole operation, including prompts and verification; `--timeout` bounds setup only. Cancellation/failure can leave partial destinations or staging files. Inspect the reported paths before retrying, especially after a lost rename response. There is no resume or automatic reconnect. An independent SSH terminal remains open.

## Transfer through a shared serial Session

### Preconditions and start

The target must be at an idle POSIX-style Linux shell with an empty input line and `mkdir`, `stty`, `dd`, `wc`, `sha256sum`, and `sleep`. The CLI supports minimal `dd` without `iflag=fullblock` and performs the preflight. If it rejects unsubmitted input, have the user clear the shell line before retrying. Directories also require `tar` and temporary archive/staging space. Do not probe unknown MCU or bootloader input with shell commands.

Reuse the intended Session. Obtain its opaque `session_id` and its owning HTTP endpoint; a port or label is not a Session ID. If no Session exists, establish it using the actual serial settings, optionally following `cterm-serial-debug` when installed. Never guess communication settings. `file` neither opens the serial port nor starts a Host. Keep the Host running for the transfer.

When observing through MCP, capture `next` from `terminal_session_events` before starting. This is an event cursor, not an output/activity cursor. Run the CLI where the local path and Host are accessible:

```sh
channelterm file send ./app.bin /tmp/app.bin --session SESSION_ID --endpoint HOST_URL
channelterm file receive /tmp/log.txt ./log.txt --session SESSION_ID --endpoint HOST_URL
channelterm file send ./build/release /tmp/release --session SESSION_ID --endpoint HOST_URL
```

Substitute the verified Session ID, Host URL and paths. Recheck the SSH account, host and port separately for SFTP or SCP. Directories are detected without a recursive flag. Omitting the send destination uses `/tmp/cterm/mcp-files/<local-basename>`; the human attachment menu uses `/tmp/cterm/user-files/<local-basename>`. Missing remote parent directories are created. Name collisions select free suffixed names instead of silently overwriting.

The CLI manages the transfer lease, renewal, and cleanup. Do not acquire a competing lease manually. Keep other command input out of the transfer; readers may continue with independent cursors, but ordinary writes are blocked by the lease.

### Completion, cancellation, and recovery

- For MCP observation, obtain the matching `transfer_id` from `FILE_TRANSFER_STARTED` or the active file-transfer lease. Call `terminal_wait_file_transfer` with that ID, the Session, and the captured event cursor. Do not accept another transfer's result. A wait timeout is not proof of failure; inspect the same transfer before waiting again or considering a restart.
- Report `completed`, `cancelled`, or `failed`, and confirm lease release before subsequent terminal writes. Raw-output `terminal_wait`, silence, or a prompt is not a completion signal. Use the completed result's `resolved_path` for subsequent operations; record `renamed` and the regular file's `sha256`. Directory transfer verifies archive bytes, not a stable directory-content hash. With CLI-only evidence, use its exit status, verification output, and saved path and identify that evidence explicitly.
- During an attachment transfer, Ctrl+C opens a local cancellation confirmation; only `y` or `Y` confirms. Leave that interaction to the user and observe the final result. Do not inject raw Ctrl+C into payload bytes or force-release the lease. Wait for cleanup before another operation.
- On failure, report the reason and last confirmed byte count. Transfers do not resume; resolve the cause before restarting. If the Session closed, re-establish the intended connection. If echo or line handling remains abnormal after cleanup, inspect `stty -a` at a confirmed idle board shell; restore `echo` for disabled echo, or use documented `stty sane` recovery for broader unrestored TTY state. Never send recovery commands while the transfer or another foreground program owns the terminal.

## Evidence and references

Report the chosen protocol, endpoint/Session, direction, actual saved path, verification result, and any partial-file cleanup still needed. Separate local-command evidence from real-device or real-server verification. Never report a successful transfer solely from a prepared command.

In a source checkout, use the [file-transfer guide](../../docs/getting-started/file-transfer.md), [CLI reference](../../docs/reference/cli.md), and [MCP transfer result contract](../../docs/reference/mcp-tools.md#terminal_wait_file_transfer). Installed bundles may omit repository docs; these instructions are self-contained, and installed CLI help and MCP schemas determine version-specific capabilities.
