# Locate the last confirmed boot stage

Use the board's actual boot chain. ROM, SPL and U-Boot are common examples, not universal requirements. Preserve the earliest available serial output with [evidence-collection.md](evidence-collection.md). Split reboot loops into attempts and mark missing starts. Never press Enter or interrupt autoboot.

| Last reliable evidence | Discriminating check |
| --- | --- |
| Nothing or garbled output | Verify recorded port, baud, framing, capture start, wiring and power evidence. Check the intended boot medium and console for that stage. Silence alone cannot locate execution. |
| ROM, SPL or U-Boot errors | Identify the first failing image read, validation or handoff. Compare boot source, selected image, board revision and expected memory layout from existing records. |
| `Starting kernel ...` only | This is a loader message. Check image format and architecture, load/decompression regions, [DTB selection](device-tree.md), `chosen/stdout-path`, `console=`, early console support and kernel UART configuration. A working authorized SSH shell for the same boot suggests a console problem. |
| Driver initialization | Correlate time gaps, asynchronous probes, deferred suppliers and watchdog messages. The last printed driver is a lead. Follow [module checks](kernel-modules.md) or [hang analysis](kernel-hang.md). |
| `VFS: Unable to mount root fs` | Compare actual `root=`, filesystem and partition IDs, device enumeration, storage controller and filesystem support. Confirm required drivers are built in or available in the selected initramfs. Check timing and network root prerequisites when applicable. |
| `No working init found` | Check the selected root, `init=`, init paths, execute permission, architecture, script interpreter or ELF interpreter and required libraries. Inspect files offline with `readelf -l -d`. Never run the target binary on the analysis machine. |
| Init started | Separate userspace service failures from a kernel panic. Look for a subsequent exception or exit of PID 1. |

Return the last confirmed stage, first unsupported transition and one distinguishing observation. For an actual fault follow [kernel-oops.md](kernel-oops.md). Do not change boot arguments, save environment variables, flash, reset or power cycle. See Linux [init troubleshooting](https://docs.kernel.org/admin-guide/init.html).
