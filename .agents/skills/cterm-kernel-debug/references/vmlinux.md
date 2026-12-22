# Resolve built-in kernel frames offline

Use [environment.md](environment.md) to discover candidates and check tool support. For a frame labeled with a loaded module use [kernel-modules.md](kernel-modules.md), even when the caller belongs to the kernel. Examples use a POSIX shell with `VMLINUX` set to the matching ELF path and `KSRC` to a trusted kernel source tree. Select tools that understand the target architecture and byte order. On Windows, use paths visible to the chosen shell, such as WSL paths inside WSL.

## Verify the build before quoting source

```sh
readelf -h "$VMLINUX"
readelf -n "$VMLINUX"
readelf -SW "$VMLINUX"
```

- Check ELF class, machine and endianness against the failed kernel. Compare the GNU build ID, when present, with an independently recorded ID for the deployed build. Otherwise verify the deployment record or artifact checksum against that build's manifest. A release string or board model alone cannot prove a match.
- Locate the same build's source revision, local patches, configuration and generated files. Prefer the original build output. Recompiling similar source can move instructions. Reject contradictory build evidence even if the output looks plausible.
- Look for symbols and line information such as `.symtab` and `.debug_line`, or matching separate debug files. `CONFIG_DEBUG_INFO` is a useful build clue. A boot image such as `zImage`, `uImage` or `Image` is not a drop-in replacement for a debug ELF. A matching `System.map` can suggest symbols at known link addresses but cannot establish a source line.

## Choose the input

**Named frame.** Prefer the exact function, offset and size printed by the kernel. For this synthetic built-in example, run the trusted tree's [faddr2line](https://github.com/torvalds/linux/blob/master/scripts/faddr2line) if available:

```sh
"$KSRC/scripts/faddr2line" "$VMLINUX" 'demo_init+0x24/0x90'
```

Keep inline frames and duplicate candidates. Check any size mismatch. If the helper is absent, verify a unique symbol and its bounds in the matching ELF. For a trusted local ELF, a target-capable GDB can look up the same byte offset without running the kernel:

```sh
gdb -nx -batch -iex 'set auto-load off' -ex 'info line *((char *)demo_init + 0x24)' "$VMLINUX"
```

**Raw PC.** Establish the link-time code address first. Kernel address space layout randomization (KASLR) can move the running kernel. Only subtract a slide proven for this boot and code region, and only where a uniform slide applies. Never apply it twice, guess it from another boot or reuse it for modules. Without that evidence, ask for a named frame or matching relocation information.

```sh
addr2line -e "$VMLINUX" -f -C -i "$LINK_PC"
```

If the tool reports `??:0`, check object identity, debug files, architecture, relocation and tool support. If the source directory moved, locate the matching source revision before remapping paths. Report only the verified symbol or offset when lines are unavailable.

Further reading: Linux [debugging with GDB](https://docs.kernel.org/process/debugging/gdb-kernel-debugging.html) and GNU [addr2line](https://sourceware.org/binutils/docs/binutils/addr2line.html).
