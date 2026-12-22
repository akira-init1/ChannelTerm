---
name: cterm-ssh-debug
description: Open, share, and diagnose ChannelTerm (cterm) SSH terminal Sessions. Use for remote Linux or embedded-Linux shell commands, logs, interactive programs, SSH authentication/connectivity problems, and human/AI shared SSH access. Not for serial-port setup, GDB/KGDB debugging, SSH tunneling, or bulk file transfer.
---

# ChannelTerm SSH Debug

For shared stdio (`mcp --shared`), stay on the selected local HTTP Host.

- On `host_offline`, tell the user and stop. Call `host_start` only on explicit request and wait for client approval per launch. If confirmation is unavailable, the user can run `cterm mcp start` locally for the default Host. Custom endpoints require manual startup. Never use the shell to bypass missing or denied approval.
- After `host_changed` or a successful `host_start`, call `terminal_list_sessions` on that Host. Resume only after it succeeds and you verify the target and full `session_id`. Never replay an uncertain write automatically.
- On `host_incompatible`, stop. Ask the operator to finish active work, upgrade the Host and shared stdio to the same version, restart the Host and reload the client. Recheck Sessions before use.

Treat `cterm` as an alias for ChannelTerm. This skill handles terminal diagnosis through an SSH PTY shell. It does not add debugger protocols or arbitrary SSH exec support. For uploads/downloads, use `cterm-file-transfer` when installed; dedicated SFTP/SCP connections are independent of the shared shell.

For C/C++ source-level debugging, hand off the selected Session, Host, and target to `cterm-gdb-debug` when installed, or the [GDB guide](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/gdb-debugging.md#debug-a-linux-server-over-ssh-or-tcp). That workflow distinguishes interactive remote GDB from external native-SSH/TCP gdbserver connections. ChannelTerm's serial RSP bridge cannot take over an SSH Session.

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

## Reuse or establish the Session

- **Session reference given** (for example `SSH-1`): use `terminal_list_sessions` on the intended Host to resolve the reference and verify the SSH target. Use the returned Session ID for I/O.
- **Account, host and port known**: after verifying the owning Host and permission to connect, call `terminal_open_ssh` on the authenticated loopback HTTP Host. The default SSH port is 22. The Host reuses an existing shared shell before looking up credentials, including shells opened with a password.
- **Key name or ambiguous target**: call `terminal_list_ssh_targets` with `{}`. Match the requested account, address, port or managed key name. A unique match supplies the destination for `terminal_open_ssh`; ask the user to choose when several targets match. A saved target without a Session handle has no current shared shell. If an older Host lacks the tool, use `channelterm list --transport ssh --json --endpoint URL` only with CLI access on the same machine and the same configuration. Otherwise use the available Session snapshot or ask for the destination.
- **Local intervention needed**: read `structuredContent.error.code` and give the operator the reason and the supplied command. The board port follows `-p`; the local Host port follows `--endpoint`. For example, `channelterm ssh user@board.example -p 2222 --endpoint 37999` joins the running Host on 37999. Keep the verified endpoint explicit even for `--endpoint 37099`. Omitting it or leaving it bare selects the CLI's configured Host, which may differ. For an older handoff without an endpoint, supply the verified originating address or stop if unknown. Ask the operator to use a real terminal for passwords, passphrases and fingerprint confirmation. Ask them to keep the window open through handoff or enable temporary Keep before leaving. Verify the new shared Session on the originating Host before retrying `terminal_open_ssh` once. Confirm `reused` and the full Session ID. If the shell disappeared, report the loss and do not reopen it automatically. For missing bindings or network failures, report the corrective action and wait for the condition to change.
- Keep the Session ID, short reference and owning Host together. A private shell is visible only in its window. An idle shared shell can be silent; silence alone does not call for a probe command.

If the target list reports a binding error, `structuredContent.result.targets` can still contain
valid rows. Report the issue and do not infer a unique match from an incomplete inventory.

## Authenticate without weakening trust

- On first use, verify the displayed fingerprint through a trusted source before accepting it. Unknown-host confirmation records a public key in `known_hosts`, not a password. For a changed key, have the operator verify the new fingerprint independently and answer the replacement prompt. Revoked keys remain blocked.
- New logins use the exact destination binding or the ChannelTerm-managed default identity. Existing Sessions can be reused without any key lookup. Repeated `--identity` options select an explicit candidate list. Invalid/missing selected keys fail; a rejected valid key may fall back to a password if the server offers it and the local input supports prompts. Passwords and passphrases are neither echoed nor saved.
- It does not use `ssh-agent`, `~/.ssh/config`, or keyboard-interactive authentication. Translate known address/port/identity settings into supported explicit options; do not assume aliases, jump hosts, or agent-held keys will work. Keep secrets out of chat, command arguments, shared terminal input and reports. Even with echo disabled, the shared Session can retain human and agent writes in activity. Handle SSH credentials only in local authentication prompts before the shared shell opens.

## Observe and operate the shell

- Use `terminal_read` without a cursor for a recent snapshot, then retain `next` and call `terminal_wait` for subsequent output. `dropped: true` means earlier data was lost; do not invent it. Activity cursors from `terminal_read_activity` / `terminal_wait_activity` are separate from output cursors.
- Determine whether the Session is at an idle shell or an interactive/foreground program before writing. At a known idle Bash prompt, use `terminal_exec` for one non-interactive command and its structured result. This operates through the existing shell, not an SSH exec channel. Each call uses a fresh child: combine dependent steps in one command; do not assume `cd` or exported variables persist between calls.
- Use `terminal_write` for interactive programs, keys, or other shell input; observe output before choosing another action. Do not send a `terminal_exec` wrapper into Vim, a password prompt, an application REPL, or a non-Bash shell. A running interactive program needs its own documented exit sequence.
- Other clients may share the Session. Complete writes are serialized, but ordinary commands do not acquire semantic shell ownership. Reuse the known Session state and avoid concurrent command sequences that assume exclusive input.
- Limit diagnosis to the user's scope. Reboots, persistent configuration changes, service restarts, and destructive commands need clear authorization; a request to inspect logs does not authorize them. Do not perform an unrequested mutation merely to test connectivity.
- The owning terminal controls PTY resizing; secondary attachments do not. For display problems, compare owner dimensions and remote `stty size` at an idle POSIX shell. Initial `--cols`/`--rows` do not create a resizing role for another attachment.

## Lifetime, interruption, and recovery

- Ctrl+C cancels connection setup. After attachment it goes to the remote PTY. Use `Ctrl+] q` to leave the local attachment.
- On an on-demand Host, an Agent-opened Session defaults to 300 idle seconds (`agent-idle-timeout`) until a terminal joins. After that the last window closing disconnects SSH immediately by default and can interrupt remote work. For a handoff, suggest Keep (`Ctrl+]` then `k`) before detaching. Change Keep only with explicit user approval.
- `terminal_session_detach` records a departure event but does not stop client I/O or release the connection. `terminal_close` closes the shared Session for everyone. Do not use either as a substitute for understanding ownership, and do not close a shared Session merely because diagnosis finished.
- Remote shell exit, disconnect, or owner input EOF ends the owning command. Reads can fail without a dedicated `SESSION_CLOSED` event. There is no automatic reconnect or replay of commands/cursors. After loss, establish a new Session explicitly and inspect state before retrying a command whose effect is uncertain.
- `--timeout` bounds connection setup only. For a task needing liveness limits, consider `--keepalive-interval 10s --keepalive-count 3` and `--write-timeout 15s`, choosing values for the actual network. These are opt-in; expiration can close the Session. A heartbeat reply alone does not prove the shell is consuming input. A dedicated foreground Host (`--listen` on a separate port) supports local quit during a blocked write.
- On errors, distinguish remote DNS/TCP/authentication/PTY setup from a busy local sharing address. Host-key errors require trust investigation; missing or invalid keys require correcting the selected path/format. Never respond by disabling verification or replacing another Host. Record the exact diagnostic and the stage where it failed before retrying.

## Evidence and references

When assisting GDB or kernel debugging, pass the current run directory and verified target through every handoff. Keep related evidence and transfer results with that run. Do not create a separate transport log directory. For standalone copies, use `.cterm/transfer/upload/<time>/` for the record only or `.cterm/transfer/download/<time>/` for files and the record. Honor explicit paths first. Use one new local `YYYYMMDD-HHMMSS` directory per batch, suffix collisions with `-01`, `-02` and keep a private `manifest.json`. Never copy upload sources into history.

Report the real host/port, Session reference and owning endpoint, actions and observed results, and whether the shared Session is still available. Include CLI version and relevant errors for failures, without passwords, tokens, or key contents. Distinguish prepared commands, local checks, and real-server verification. No GDB breakpoints or source-level debugging are provided by this workflow.

On GitHub, consult the [SSH terminal guide](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/ssh-terminal.md), [CLI contract](https://github.com/akira-init1/ChannelTerm/blob/main/docs/reference/cli.md#ssh), and [MCP tools](https://github.com/akira-init1/ChannelTerm/blob/main/docs/reference/mcp-tools.md). Links track main. Prefer installed CLI help and available MCP schemas for version-specific details. If the transfer skill is absent, dedicated `sftp --help` / `scp --help` and the [file-transfer guide](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/file-transfer.md) describe the existing file operations.
