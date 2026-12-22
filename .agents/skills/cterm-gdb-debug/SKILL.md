---
name: cterm-gdb-debug
description: Debug Linux user-space programs with GDB and ChannelTerm (cterm). Use for C/C++ breakpoints, stepping, stacks, variables, threads, or crashes on Linux boards and SSH servers, including gdbserver preflight, serial RSP bridging, and network debugging. Not for bare-metal, JTAG/SWD, KGDB, firmware flashing, or ordinary terminal diagnosis.
---

# ChannelTerm GDB Debug

For shared stdio (`mcp --shared`), stay on the selected local HTTP Host.

- On `host_offline`, tell the user and stop. Call `host_start` only on explicit request and wait for client approval per launch. If confirmation is unavailable, the user can run `cterm mcp start` locally for the default Host. Custom endpoints require manual startup. Never use the shell to bypass missing or denied approval.
- After `host_changed` or a successful `host_start`, call `terminal_list_sessions` on that Host. Resume only after it succeeds and you verify the target and full `session_id`. Never replay an uncertain write automatically.
- On `host_incompatible`, stop. Ask the operator to finish active work, upgrade the Host and shared stdio to the same version, restart the Host and reload the client. Recheck Sessions before use.

Treat `cterm` as an alias for ChannelTerm. Use available MCP schemas and CLI help for exact arguments. External local GDB also needs persistent process execution; with MCP alone, use remote interactive GDB or provide commands to the operator.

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

## Select the debugging path

Locate the Host, GDB, symbols, and target. Preserve the user's selected path when its prerequisites hold.

| Situation | Path |
| --- | --- |
| Linux board through serial | External serial RSP bridge with independently operated GDB. |
| GDB installed on an SSH server | Interactive GDB in the shared SSH shell; no gdbserver needed. |
| Workstation GDB, remote Linux program | Native SSH pipe to gdbserver, or protected TCP; RSP travels separately from ChannelTerm. |
| Host, tools, ELF, and shell in one native Linux environment | Managed MCP GDB/MI. |

`debug_bridge_start` accepts only an open **serial** Session. `debug_start` requires the same Linux filesystem/PID environment; another machine or Windows/WSL split does not qualify.

For Session-based debugging, reuse the intended Session from `terminal_list_sessions`. Retain its opaque ID, transport, and owning endpoint. For setup, use `cterm-serial-debug` / `cterm-ssh-debug` when installed or CLI help. The default SSH command and the local HTTP tool `terminal_open_ssh` use the shared Host. Verify actual serial settings or SSH destination. Use local authentication prompts for credentials. Never send secrets through a shared terminal, whose activity can retain input even with echo off.

On an on-demand Host, an Agent-opened Session defaults to 300 idle seconds (`agent-idle-timeout`) until a terminal joins. After that, closing the last window can interrupt debugging immediately. For a long run or handoff, suggest Keep (`Ctrl+]` then `k`) before detaching. Change Keep only with explicit user approval. Continue debugger lease renewals even with Keep enabled. After a disconnect, verify the Session and debugger state before issuing another command. Do not reuse a debug ID on a replacement Host.

## Save debugging evidence

Use the user's explicit path first. Otherwise, when saving a debugging record, create `.cterm/debug/gdb/<time>/` in the selected local project. Use local `YYYYMMDD-HHMMSS` and create the final directory exclusively, retrying collisions as `-01`, `-02` and so on. Keep one directory per run and target. Never add a board directory, overwrite a previous run or automatically delete history.

Keep a private, untracked `manifest.json` with an offset-aware timestamp, target, verified transport and endpoint, executable and symbol identity, final state and transfer results. Reference existing ELFs and sources in place. Save only relevant sanitized evidence such as `backtrace.txt`, `registers.txt`, `gdb.log` or `report.md`. Check permissions and Git exclusions before saving. Keep connection descriptors, debugger capabilities, credentials and memory dumps outside project records.

Pass the same directory to serial, SSH and transfer helpers. Download related files there unless a path was specified. Upload directly from the original file. Merge results into this run's manifest without creating standalone transfer history.

## Check the target and symbols before takeover

1. Observe before writing. Reserve `terminal_exec` for idle Bash; each call uses a fresh child. Use `terminal_write` and reads for interactive GDB or another known shell. Never inject shell commands into RSP.
   Prefer absolute tool paths over changing the shared shell's `PATH` just for debugging. Raw setup commands follow shell history rules; `terminal_exec` is not a global history filter and cannot persist environment changes. Do not clear user history to hide setup. The bridge's automatic restore probe handles its own Bash history entry.
2. Check tools on the **target**, including successful execution rather than presence alone:

   ```sh
   uname -s
   uname -m
   if command -v gdbserver >/dev/null 2>&1; then
       gdbserver --version
   else
       printf '%s\n' 'gdbserver is not on PATH'
   fi
   ```

   Inspect output and exit status for loader, ABI, library, or permission errors. If missing, check the SDK path or target OS/package facilities; install a compatible gdbserver within existing authorization, then recheck. Do not assume apt or copy a workstation binary across architectures. For server-side native debugging, check `gdb --version` instead of gdbserver.
3. Verify GDB where it will run, target architecture/ABI support, and symbols/libraries from the exact deployed build. Configure `file`, `set sysroot`, and source mappings as needed. Use `cterm-file-transfer` when installed or supported CLI file commands; finish transfers before serial takeover.
4. Confirm launch versus attach, executable/PID, arguments, working directory, environment, and tracing permission. Respect service interruption constraints; do not weaken system-wide ptrace policy. Inspection expressions should avoid assignments/function calls unless mutation is intended.

## Run GDB in the shared SSH shell

1. At the remote shell, start `gdb -q --args /srv/debug/demo`, or `gdb -q /path/to/matching/executable -p PID` for authorized attach. Substitute actual paths/arguments.
2. Wait for `(gdb)`, disable pagination, then set breakpoints and `run` for launch or inspect/`continue` for attach. Use terminal writes and read each response; inspect only after a confirmed stop. Other writers must not issue conflicting commands.
3. To preserve a live inferior, `detach` before `quit`; after normal exit, just quit. Confirm the shell returned and keep the Session owner alive. This path uses ordinary terminal output, without managed MI events or debug leases.

## Use workstation GDB over SSH or TCP

Prefer a native SSH pipe. Establish host trust and noninteractive authentication for native `ssh` separately from ChannelTerm:

```text
gdb -q /work/symbols/demo
(gdb) target remote | ssh -T -o BatchMode=yes user@host.example gdbserver --once stdio /srv/debug/demo
```

For attach, replace the server invocation with `gdbserver --once --attach stdio PID`. Adapt SSH options, working directory, and quoted arguments. Keep `-T`, startup output off protocol stdout, and credentials private. Do not substitute `channelterm ssh`; it provides a PTY shell. Applications needing interactive stdin require separate I/O.

For TCP, restrict access **before** starting `gdbserver --once :2345 /srv/debug/demo` in a persistent target terminal. For attach, use `gdbserver --once --attach :2345 PID`. Verify the actual listener with `ss -ltnp` or equivalent: gdbserver has no authentication, and `127.0.0.1:2345` does not guarantee loopback binding. Never expose it publicly. Connect through a protected network with `target remote TARGET_IP:2345`, or keep this native SSH tunnel running separately:

```sh
ssh -N -T -o ExitOnForwardFailure=yes -L 127.0.0.1:12345:127.0.0.1:2345 user@host.example
```

Then use `target remote 127.0.0.1:12345`. The tunnel does not restrict the target listener. Substitute available ports; none is an MCP or ChannelTerm TLS endpoint.

After a confirmed stop, set breakpoints and `continue`; `target remote` does not use native `run` or `load`. Detach surviving inferiors before quitting, verify target/server state, then stop only owned helpers. After failure, inspect diagnostics and target state before retrying. These external paths have no ChannelTerm bridge reports.

## Use the external serial RSP bridge

1. Finish preflight and save the exact pre-debug `stty -g` value outside the target. Check `mktemp` and a private writable log location before starting. At the verified idle POSIX shell, send this as one complete shell block via `terminal_write`, including a final newline. Adapt the executable path. Never use `terminal_exec` for this interactive takeover.

   ```sh
   (
     ct_saved=$(stty -g) && [ -n "$ct_saved" ] || exit 1
     ct_log=$(mktemp /tmp/ct-gdbserver.XXXXXX) || exit 1
     printf 'GDB log: %s\n' "$ct_log"
     trap 'stty "$ct_saved" && [ "$(stty -g)" = "$ct_saved" ] || { echo "TTY restore failed" >&2; exit 1; }' 0
     stty raw -echo || exit 1
     gdbserver --once stdio /tmp/demo 2>"$ct_log"
   )
   ```

   Record the unique log path. The subshell attempts restoration and readback on exit, including raw-mode or launch failure. If setup fails, stop before starting the bridge. Verify the saved state only after confirming shell control. On lost input, abrupt termination or failed readback, use independent authorized management. Never assume the trap ran. Clean up only your own log after recovery.
   Isolate inferior I/O and other console output from RSP; attached processes retaining this TTY are unsuitable. Silence is not readiness. Do not send terminal Ctrl+C or shell input during takeover.
2. Call `debug_bridge_start` with `session_id`, a secret random `owner`, unique `request_id`, and `acknowledge_unverified_target: true` after preparation. Exact retries reuse all arguments. Retain `status.bridge_id`; save only `connection` in a private temporary JSON file outside the project with restrictive permissions/ACLs. Never disclose tokens or owner capabilities.
3. Use the returned address. Non-loopback binds require a specific interface and `allowed_peer`; preserve authentication and TLS pinning. Verify the GDB-side helper's help, load matching symbols, then connect:

   ```text
   (gdb) file /work/symbols/demo
   (gdb) target remote | channelterm rsp-client --connection /private/bridge.json
   ```

   Plain `target remote HOST:PORT` cannot authenticate this endpoint; reconnect cannot take over a consumed bridge.
4. Current `rsp-client` maintains leases while connected, including idle waits; check `auto_keepalive`. Otherwise call `debug_bridge_renew` every 30 seconds, including before connection and during disconnected recovery. Status/reports do not renew. Respect the 60-second grace and 24-hour maximum.
5. Optionally use `debug_bridge_report` for actual commands/results/states, with increasing sequences and redacted text; omit raw RSP and secrets. Report failures must not interrupt GDB or renewal; retry only the latest identical report, never rerun GDB commands for reporting. Current labels say **Codex report**, regardless of calling model; this is not a complete audit.
6. Detach through GDB before quitting when preserving the inferior. Disconnection retains the lease and does not prove shell recovery. Once the shell is independently confirmed, call `debug_bridge_restore` with the saved `tty_state` and `confirm_shell_ready: true`; require `restored` / `shell_verified`. Serial gdbserver may still await EOF; use separate authorized management if needed.
7. If recovery is uncertain or the snapshot missing, `debug_bridge_close` closes bridge and shared Session without detaching/killing the target. Restore failure or expiry also closes the Session. Never force-release the lease or guess `stty sane`. Remove private connection files afterward.

## Use managed native Linux MCP debugging

Verify native amd64/arm64 ELF, GDB, gdbserver, Bash, `setsid`, and required utilities in the Host environment. This backend is single-inferior, multithreaded, all-stop. Attach rejects controlling TTYs, pipes, sockets, and unsafe character devices; services with sockets need an external path.

1. Call `debug_start` with `session_id`, secret random `owner`, unique `request_id`, absolute `elf`, and launch `args` or attach `pid`. Let the backend prepare gdbserver/TTY.
2. Retain `status.debug_id`. Consume `debug_events` from cursor zero, then each returned `next`; debug and terminal cursors differ. Use schema-supported `debug_command` actions with unique request IDs; uncertain retries keep identical arguments/ID.
3. Wait for a stopped event before inspection. Poll events or issue `action: "renew"` every 30 seconds, including long runs. `evaluate` can modify values despite disabled function calls.
4. Interrupt with `action: "interrupt"`, not terminal bytes. End with `debug_stop`; default detach preserves the inferior, while `terminate: true` requires an authorized launched process. Resume terminal work only after successful restoration; failure closes the Session.

## Report and reference

Report the selected path, target/tool versions, symbol match, actual observations, and final process/Session state. Distinguish prepared commands, local checks, and real-target evidence; redact secrets and identify uncertain recovery.

Full examples: [GDB workflow](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/gdb-debugging.md). Exact interfaces: [MCP contracts](https://github.com/akira-init1/ChannelTerm/blob/main/docs/reference/mcp-tools.md#debug-tools) and [SSH workflow](https://github.com/akira-init1/ChannelTerm/blob/main/docs/getting-started/ssh-terminal.md). Links track main. Prefer installed help and schemas for version-specific details.
