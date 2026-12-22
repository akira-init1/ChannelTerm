# Inspect a saved kernel dump

Use an existing authorized dump only. Never trigger a panic, configure kdump, read live memory or treat a user-space core as a kernel dump. In a kdump capture kernel, `/proc/vmcore` is a special interface. Do not fetch it with an ordinary recursive transfer. Prefer a completed saved dump from the operator's established capture process.

## Before transfer or analysis

1. A dump may include credentials, keys, user data and memory from other workloads. Confirm authorization, origin, size, private destination and free space **before** copying. Prefer in-place analysis on an authorized machine. Never upload a dump or paste raw memory into chat.
2. Check capture completion, format, filtering, compression and any split parts. Verify the saved copy against its recorded checksum or an authorized verified transfer. Preserve the original. Missing pages or a corrupt file can invalidate individual commands.
3. Identify the crashed kernel from the capture record and available metadata, not the capture kernel's `uname`. Verify architecture, release, exact build identity and debug information using [environment.md](environment.md). Stop on mismatch or unresolved identity. Require a compatible `crash` build for this target, kernel and dump format. Do not bypass mismatch checks.
4. Use a trusted private working directory and clean analysis account. Check startup files including both working-directory and home `.crashrc`. Never run commands or extensions supplied with an unknown dump. Pass both verified absolute file paths explicitly.

```sh
crash "$VMLINUX" "$VMCORE"
```

## Minimal interactive pass

| Command inside crash | Evidence |
| --- | --- |
| `sys` | Confirm kernel identity, machine, uptime and panic context before proceeding. |
| `log` | Find the earliest relevant event and distinguish secondary errors. |
| `bt` | Inspect the current task and verify its identity. |
| `ps`, then `bt PID` | Substitute the relevant task ID to examine blocked or faulting tasks. |
| `kmem -i` | Compare memory pressure with the failure context. |
| `mod` | Identify loaded modules. Verify matching module symbols before resolving driver frames. |
| `quit` | Close the analysis session. |

If a command is unavailable, use `help` for that installation. On missing symbols, unsupported architecture, read errors or excluded pages, mark affected findings unavailable. Never switch to a live target as fallback. Report only sanitized findings and follow [hang](kernel-hang.md), [memory](kernel-memory.md) or [Oops](kernel-oops.md) analysis as applicable.

See Linux [kdump](https://docs.kernel.org/admin-guide/kdump/kdump.html) and the [crash manual](https://manpages.debian.org/unstable/crash/crash.8.en.html).
