# Distinguish a hang from a lost console

Build a timeline from existing [authorized observations](evidence-collection.md). Record the last progress marker on each verified transport, timestamps, boot identity and output gaps. A disconnected SSH session can be a network problem. A silent UART can be an idle or redirected console. Progress on another CPU does not rule out a localized stall.

| Existing report | Look for |
| --- | --- |
| Soft lockup | CPU, task, duration and repeated PC or stack. Consider prolonged non-preemptible work and CPU starvation. |
| Hard lockup | CPU and watchdog context. Check whether the platform supports and enabled this detector before interpreting silence. |
| Hung task | Task state, wait channel and blocked call path. Separate I/O waits, completions and locks. A blocked task alone does not prove a cycle. |
| RCU stall | Affected CPUs or tasks, grace period and repeated stacks. Consider long critical sections, starvation, clock problems or excessive console traffic. |
| Lockdep warning | Capture lock classes, acquisition order and both call paths. A possible dependency cycle is a warning, not proof of a current deadlock. |

1. Compare repeated same-boot traces for the same CPU and task. Identify stable and changing frames. Resolve them with [vmlinux](vmlinux.md) or [module symbols](kernel-modules.md).
2. If an independent shell is already responsive and authorized, inspect only relevant available task state, wait channels and interrupt counters. Use two timestamped samples where practical. Do not start probes on an unresponsive console.
3. To claim a current deadlock, show what each task waits for and who holds it. For example, A holds X and waits for Y while B holds Y and waits for X. If holders are unknown, report a suspected wait and the missing evidence. Use a [saved dump](vmcore.md) if available.
4. Preserve the last output. Do not trigger SysRq, manufacture a crash, change watchdog settings, kill tasks or reboot.

See Linux [lockup watchdogs](https://docs.kernel.org/admin-guide/lockup-watchdogs.html) and [RCU stall warnings](https://docs.kernel.org/RCU/stallwarn.html).
