---
name: cterm-serial-debug
description: Operate ChannelTerm (cterm) shared serial Sessions for MCU and embedded-Linux diagnosis. Use when a user wants to inspect boot logs, interact with a UART or serial console, run a command at a known idle Bash prompt, or let a human and AI share one device Session. Do not use for JTAG, SWD, GDB, firmware flashing, or an unrelated local shell.
---

# ChannelTerm Serial Debug

For shared stdio (`mcp --shared`), stay on the selected local HTTP Host.

- On `host_offline`, tell the user and stop. Call `host_start` only on explicit request and wait for client approval per launch. If confirmation is unavailable, the user can run `cterm mcp start` locally for the default Host. Custom endpoints require manual startup. Never use the shell to bypass missing or denied approval.
- After `host_changed` or a successful `host_start`, call `terminal_list_sessions` on that Host. Resume only after it succeeds and you verify the target and full `session_id`. Never replay an uncertain write automatically.
- On `host_incompatible`, stop. Ask the operator to finish active work, upgrade the Host and shared stdio to the same version, restart the Host and reload the client. Recheck Sessions before use.

Treat `cterm` as an alias for ChannelTerm. Use ChannelTerm's MCP tools to work through an existing shared Session whenever possible so a human attachment can observe and intervene.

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

## Establish the Session

1. Call `terminal_list_sessions` when no active Session is known. Reuse the user's intended Session instead of opening the same endpoint independently.
2. For a new shared Session, use the selected running HTTP Host directly or through shared stdio. Starting a Host alone opens no serial port. Call `terminal_list_serial_ports` and open only the explicitly selected port or saved profile with `terminal_open_serial`. Never rely on a default profile.
3. If an explicit native serial target must be opened, obtain the actual port and communication settings. Never guess the baud rate, data bits, parity, stop bits, flow control, wiring, or voltage level.
4. For an endpoint learned from a device-appearance event, call `terminal_get_connection_decision` before `terminal_open_serial`. An `ask` action requires explicit user approval; respect `deny` for discovery-driven opens. A `connect` action permits the client-controlled open but does not open the endpoint by itself.
5. Leave `wake` disabled unless the target is known to be at an idle interactive prompt and sending one carriage return is intended. Opening an unknown bootloader or MCU must not send probe input automatically.
6. Record the returned opaque `session_id` and short reference such as `SER-1` together with the owning MCP connection. Session references are local to that Host. A label, `device_id`, or native port is not a Session identifier.
7. For an HTTP Session, confirm its Host URL before giving a human a join command. Use `channelterm attach SER-1 --endpoint <HOST_URL>`, substituting the actual reference and reachable URL. Omit `--endpoint` only for the default HTTP Host. An independent stdio Session belongs to its own server process and cannot be joined with `channelterm attach`; use a shared HTTP Host when human CLI access is required.

## Observe Before Writing

- Use `terminal_read` without a cursor for an immediate recent snapshot. Save its `next` cursor, then use `terminal_wait` with that cursor for new bytes.
- Treat `dropped: true` as lost earlier history; continue from `next` without reconstructing or inventing the missing output.
- Use `terminal_read_activity` or `terminal_wait_activity` when attribution matters. Activity and raw-output cursors are independent.
- If UTF-8 decoding fails or the protocol is binary, read and write with `hex` or `base64` rather than replacing bytes.

## Choose the Interaction Path

- Use `terminal_exec` only for one non-interactive command at a known idle Bash prompt. Each call uses a fresh child, so combine dependent shell steps in one command. Do not use it while a foreground or interactive program owns the terminal.
- Use `terminal_write` for a bare MCU, RTOS console, bootloader, REPL, interactive program, raw keys, control characters, or binary protocol.
- Stop at credential prompts. Never send passwords, tokens, private keys or passphrases through shared terminal writes, commands or leases. Session activity can retain actual input from both humans and agents even with echo off. Warn the operator before manual entry. Use a separate private login path and do not request credentials in chat. Do not disclose sensitive activity or diagnostic bytes in reports.
- For files or debugging ELFs, follow `cterm-file-transfer` and run `channelterm file send/receive` against the existing Session. Do not implement Base64/heredoc uploads with raw writes. If execution, local-file, or Host access is unavailable, report the limitation.
- For Linux source-level debugging, use `cterm-gdb-debug` when installed; it covers gdbserver checks, target preparation, bridge ownership, independent GDB control, reporting, and recovery. Preserve the intended Session and Host. Otherwise consult the [debugging workflow on GitHub](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/gdb-debugging.md#external-gdb-over-a-prepared-serial-session) and installed MCP schemas before taking over the serial stream.
- Observe the response before choosing the next action. Do not invent device-specific commands.
- Keep resets, bootloader entry, flashing, and persistent configuration changes within explicit user authorization. Reuse authorization already given; ask before expanding the scope, rather than reconfirming the same requested action.
- Use leases and `terminal_write_leased` only for a deliberately managed multi-step operation. Renew and release an acquired lease; do not add lease machinery to ordinary reads or writes.

## Prepare U-Boot Entry

For an authorized U-Boot entry, use `terminal_enter_uboot` on the owning Host instead of model-side
polling during the countdown. Its MCP description and argument schema are self-contained; use
them for parameter selection, supported modes, result interpretation, and limits.

- Prepare from logs or settings verified for the same firmware before resetting. Ask only for
  missing information and reuse previous answers; observing an unknown first boot may miss its window.
- For manual reset, save the event cursor, start the entry call, and observe its matching ready
  event in another request before asking the user to reset. Preserve the owning Host throughout.
- Report the result and evidence. Do not expand one entry request into repeated reboots or trials
  of different keys. Once current evidence establishes an idle U-Boot, route authorized commands
  to raw writes instead of re-entering or using Bash execution.

See the [serial workflow on GitHub](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/serial-terminal.md)
for examples.
These links track main; use installed MCP schemas and CLI help for the running version.

## Preserve Shared Ownership

Check MCP isError before parsing content. Preserve the last successful cursor on timeout; use
hex/base64 for boot output. Diagnostic raw capture requires explicit opt-in because it retains
terminal contents. Download a diagnostic_id before expiry/eviction using the diagnostic tools or
CLI; do not interpret a Host identifier as a client-local file path.

- Assume other clients may be attached to the same Session. A complete write payload is serialized, but ordinary writers do not receive semantic shell ownership.
- Prefer leaving the Session open after diagnosis. `terminal_session_detach` only records a client departure on the Session event stream. The client must stop its own attachment I/O through its exit or detach action; calling the tool does not disconnect it. `terminal_close` closes the shared Session for every client and requires clear user intent.
- On an on-demand Host, an Agent-opened Session defaults to 300 idle seconds (`agent-idle-timeout`) until a terminal joins. Serial output alone does not reset the timer. After a terminal joins, closing its last window releases the port immediately by default, even during work.
- For a handoff, suggest Keep (`Ctrl+]` then `k`) before detaching. Change Keep only with explicit user approval. If the Session expires, verify the target again before reopening. Do not send a wake-up byte to check whether it survived.
- Do not stop a persistent HTTP Host unless the user asks to end it. The normal foreground-process exit is `Ctrl+C`; stopping it closes the Sessions owned by that Host.

## File Transfer Handoff

When assisting GDB or kernel debugging, pass the current run directory and verified target through every handoff. Keep related evidence and transfer results with that run. Do not create a separate transport log directory. For standalone copies, use `.cterm/transfer/upload/<time>/` for the record only or `.cterm/transfer/download/<time>/` for files and the record. Honor explicit paths first. Use one new local `YYYYMMDD-HHMMSS` directory per batch, suffix collisions with `-01`, `-02` and keep a private `manifest.json`. Never copy upload sources into history.

For uploads/downloads, use `cterm-file-transfer` when installed. It owns protocol selection, paths, verification, and cancellation. Preserve the selected Session and Host when handing off. If that skill is unavailable, consult `channelterm file send --help` / `file receive --help` and the [file-transfer guide](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/file-transfer.md) on GitHub.

Managed serial transfer requires an idle Linux shell and the target-side utilities; it is not firmware flashing. The CLI initiates transfers and manages their leases. MCP can observe a matching `transfer_id` through `terminal_wait_file_transfer`, but cannot accept client-side files. Keep the Session owner alive and wait for transfer cleanup before resuming terminal writes.

## Current Capability Boundary

This skill covers serial terminal diagnosis and file-transfer handoff. ChannelTerm's separate GDB workflows support Linux user-space breakpoints, stepping, and inspection; use the GDB skill or guide above. JTAG/SWD, bare-metal GDB, manual RTS/DTR control, JSON serial macros, and general firmware flashing are outside this workflow. The portable serial backend currently supports only `flow_control: none`.

## Report Evidence

Report the selected endpoint and known serial settings, the Session reference, actions taken, and the relevant device output. Distinguish automated or local-command evidence from real-hardware confirmation. If no physical device was exercised, say so explicitly.
