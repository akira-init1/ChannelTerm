# Diagnose driver loading, binding and crashes

Establish the last successful step. A loaded module, a bound device and a usable interface are separate observations. Use [existing logs and authorized read-only evidence](evidence-collection.md). Do not run `insmod`, `rmmod`, `modprobe` or force a bind to test a hypothesis.

## Identify the failing step

| Evidence | Next check |
| --- | --- |
| `Invalid module format` | Read the adjacent kernel message. Compare ELF architecture, `modinfo -F vermagic "$KO"`, release, configuration and symbol version diagnostics. A matching release alone is weak evidence. |
| `Unknown symbol` or version disagreement | Identify the exact exported symbol, provider, load order and dependency. Compare the relevant build's `Module.symvers`, export namespace and CRC when `CONFIG_MODVERSIONS` applies. Inspect `modinfo -F depends "$KO"`. |
| Key or signature rejected | Check the recorded signature policy and deployed artifact provenance. Never disable enforcement. |
| Loaded but no probe, or `No such device` | Check bus enumeration, driver registration, match table and [device tree](device-tree.md). Verify the device's `driver` link under the relevant `/sys/bus/<bus>/devices/` where available. |
| Probe returned `-517` (`-EPROBE_DEFER`) | Identify the missing supplier such as a regulator, clock or GPIO controller. Inspect later retries and an already accessible `devices_deferred` list in debugfs. A successful retry changes the diagnosis. |
| `Device or resource busy` | Locate the first failing resource request in the driver. Check current pin, IRQ or memory ownership before suggesting a change. |
| Probe succeeded but no `/dev` entry | Verify the expected interface first. Check registration and class creation, then devtmpfs or userspace device management. Some drivers expose only network, input or sysfs interfaces. |

Built-ins may not appear in `/proc/modules`. Compare the exact configuration and `modules.builtin` where available. Capture the first error and later outcome for the same device instance. Keep external module sources separate from the kernel tree.

See Linux [external modules](https://docs.kernel.org/kbuild/modules.html) and [driver binding](https://docs.kernel.org/driver-api/driver-model/binding.html).

## Resolve a loaded module frame

For `demo_probe+0x24/0x90 [demo]`, identify the exact deployed `demo` module build. A built-in driver usually resolves against `vmlinux`. A loaded module has its own symbols and relocation. Check the build configuration and trace when unsure.

### Match the object

Use the original unstripped `.ko` or matching debug object from the module build. Check architecture, build ID when available, deployment records and source revision. A similar filename, matching `vermagic` or a compatible kernel version alone is insufficient. Out-of-tree modules may come from a different source tree. Do not load, unload or rebuild a driver to identify it.

With `KO` pointing to the local object and `KSRC` to a trusted kernel tree, inspect the section table and symbol's section index, then try the exact named frame without its bracketed module label:

```sh
readelf -h -n "$KO"
readelf -SW "$KO"
readelf -sW "$KO" | grep -w demo_probe
"$KSRC/scripts/faddr2line" "$KO" 'demo_probe+0x24/0x90'
```

### If only an address is available

For a relocatable ELF, use the specific executable section containing the instruction. Establish its runtime base from the same boot and module load, for example from a previously captured `/sys/module/demo/sections/.text` for a verified `.text` address. Never assume every function lives in `.text`. Reloading a module can change the base.

Calculate `SECTION_OFFSET = runtime PC - runtime section base`. Check that the result lies within the section, then use [GNU addr2line](https://sourceware.org/binutils/docs/binutils/addr2line.html):

```sh
addr2line -e "$KO" -j "$SECTION" -f -C -i "$SECTION_OFFSET"
```

A function offset is relative to the function. For example, if the symbol starts at section offset `0x80` and the frame shows `+0x24`, the section offset is `0xa4`. Verify the symbol value and architecture-specific address conventions before using this fallback. If the section, load instance or debug information cannot be verified, report the unresolved module frame and request the missing evidence.
