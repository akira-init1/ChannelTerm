# Read a Linux kernel crash log

Work from an unchanged copy. Record the log origin, boot boundary, timestamps and any lost or truncated bytes. Check whether an earlier warning, I/O error or exception precedes the final panic. A panic can also result from an explicit failure such as being unable to mount the root filesystem. In that case, follow that error before looking for an invalid instruction.

## Find the relevant frame

Keep the kernel release, hardware name, taint flags, CPU, PID, task, exception text, registers, code bytes, loaded modules and call trace together. Use timestamps and CPU/task labels to untangle interleaved output.

| Log family | Instruction to investigate | Other evidence |
| --- | --- | --- |
| ARM32, including i.MX6ULL and Zynq-7000 | `PC is at` or the saved `pc` | `LR is at` is a return clue. The virtual address in an access fault may be data. |
| arm64 | `pc :` | Check `lr`, the exception syndrome and the reported fault address when valid. |
| x86/x86-64 | `EIP` or `RIP` | For a page fault, `CR2` describes the faulting linear address. |

Formats vary by kernel and exception. For a WARN or explicit panic, inspect the first meaningful caller of the reporting code. For a fault, start with the saved instruction. Do not apply a blanket subtraction to ARM return addresses or treat every stack word as a PC.

Synthetic ARM excerpt:

```text
Unable to handle kernel NULL pointer dereference at virtual address 00000014
PC is at demo_probe+0x24/0x90 [demo]
LR is at really_probe+0x48/0x210
```

Look up `demo_probe+0x24/0x90` in the matching module. `0x14` is the reported access address. A null base plus a field offset is plausible, but check the actual instruction and base register before claiming that cause. The caller may belong to the main kernel.

## Follow the earliest evidence

For an allocator report before the panic, analyze [memory evidence](kernel-memory.md) first. For a blocked task or watchdog trace, use [hang analysis](kernel-hang.md). Map each frame separately with [vmlinux](vmlinux.md) or [the matching module](kernel-modules.md). A saved dump can add task context via [vmcore.md](vmcore.md).

## If the log is incomplete

Follow [evidence collection](evidence-collection.md) to recover remaining output without changing the board. For a failure before userspace check [boot stages](boot-failure.md). Never infer the missing part of a truncated call trace.

See the Linux [bug hunting guide](https://docs.kernel.org/admin-guide/bug-hunting.html) and [tainted kernel flags](https://docs.kernel.org/admin-guide/tainted-kernels.html). Prefer the documentation from the affected kernel tree for vendor-specific output.
