# Find the build and tools

Work on the analysis computer. Use the directory the user named first, then the associated project and build output (including separate Kbuild `O=` directories). Only include other roots with permission. Never scan an entire home, disk, network share or live `/proc`. A path on the MCP Host may not exist here.

## Inventory

Run the bundled [discover.py](../scripts/discover.py) with Python 3.9+ and the standard library. Resolve it relative to this Skill. Examples assume the current directory is the Skill directory. Replace the paths with verified ones.

```sh
python3 -I scripts/discover.py --arch arm /work/board/out /work/board/linux
```

```powershell
python -I .\scripts\discover.py --arch arm 'D:\board\out' 'D:\board\linux'
```

On Windows, check whether the build tools actually run in WSL. In the selected WSL shell, change to the same Skill directory and translate each Windows path there, for example `root=$(wslpath -u 'D:\board\out')`. Pass `"$root"` to the Linux command. WSL-only files and tools require inventory inside that distribution. Do not assume the default distribution or a particular mount prefix.

- JSON groups regular files by name or extension, in root priority order. Inspect `errors` and per-file `error` even on success. Exit 1 means a partial scan after an I/O error, 2 invalid arguments. Skipped entries include links, reparse points and common VCS/cache directories. Supply an authorized real path for a linked build.
- `omitted` reports files beyond the first 50 per kind across roots. Narrow the root to the relevant driver or board directory, or increase `--limit`. A partial inventory cannot prove absence.
- For large trees, filter **before** the limit with one of `--module led` (exact stem of `led.ko`, treating hyphens and underscores alike), `--board imx6ull` (case-insensitive filename fragment across DTS, DTSI, DTB and DTBO), or `--kind vmlinux`. A board name match is a candidate, not deployment evidence. Keep every same-name match until the deployment is verified. Use separate scans for related files such as `utsrelease.h`.
- The default scan reads minimal ELF headers and release headers and lists tool paths without running them. `--arch` accepts `arm`, `arm64`, `riscv` or `x86_64`. Omit it if unknown. Check ELF class and endianness too. A recognized header does not establish a usable object.
- To compare kernel IDs, use an independently known **kernel** ID from this deployment and a trusted absolute GNU or LLVM readelf executable. Only use this option on trusted build outputs. It invokes that program on candidate `vmlinux` files, never on a dump.

```sh
python3 -I scripts/discover.py --arch arm --readelf /usr/bin/readelf --build-id "$EXPECTED_ID" "$BUILD"
```

`id_matches` compares notes only. Missing IDs, any contradiction including `arch_mismatch`, or multiple plausible builds require further checks. Compare the deployment manifest, `include/generated/utsrelease.h`, recorded source revision, patches, configuration and matching checksum. Do not pair files by proximity, newest timestamp or release alone. A module needs its own identity. See [vmlinux.md](vmlinux.md).

## Tool selection and fallback

Without Python, search the same approved roots with native file tools for `vmlinux`, `System.map`, `Module.symvers`, `.config`, `utsrelease.h`, `*.ko`, `*.dts`, `*.dtsi`, `*.dtb`, `*.dtbo` and `vmcore`. Use `command -v` or PowerShell `Get-Command -CommandType Application` for tool discovery. Check compressed or versioned artifacts separately when indicated by deployment records.

Prefer the trusted build toolchain. Check `CROSS_COMPILE` and PATH candidates for ARM32 (`arm-linux-gnueabihf-` or `arm-linux-gnueabi-`), arm64 (`aarch64-linux-gnu-`), RISC-V (`riscv64-linux-gnu-`) or x86-64. For other vendor prefixes use the actual build record. Consider multiarch GDB and LLVM tools. A name or PATH hit is not proof of compatibility. Verify tool origin before use, particularly inside a checkout.

Test only tools needed for this case. With trusted absolute paths, check `"$READELF" -h -SW "$OBJECT"` and `"$OBJDUMP" -f "$OBJECT"` against the target. Test a known symbol with `nm` and a known instruction with `addr2line`, or use `gdb-multiarch -nx -batch -iex 'set auto-load off' -ex 'show architecture' "$OBJECT"`. Differentiate missing line data from unsupported formats. For DT and dumps check `dtc` and `crash` separately. Report missing capabilities and continue log analysis. Do not install tools, run a build or change PATH.
