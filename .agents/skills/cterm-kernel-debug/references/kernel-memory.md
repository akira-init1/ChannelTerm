# Triage kernel memory faults and growth

Start with the earliest available report from the affected boot. Check the matching kernel configuration and any recorded runtime settings. Availability depends on the kernel, architecture and build. Do not enable instrumentation, clear reports, force scans, mount debugfs or reproduce the fault during diagnosis.

## Invalid access or corruption

- **KASAN** (check `CONFIG_KASAN`) or **KFENCE** (`CONFIG_KFENCE`). Record the reported class, read/write, access size, faulting frame, object bounds and any allocation and free stacks. Resolve the first relevant driver frame in each stack with [vmlinux](vmlinux.md) or [the matched module](kernel-modules.md). For an out-of-bounds report compare the accessed byte range with the object bounds. For a use-after-free compare lifetime, ownership, callbacks and cleanup order. A sampled detector can miss events.
- **SLUB** (check `CONFIG_SLUB_DEBUG` and actual options). Record the cache, object, redzone or poison failure and available traces. The allocator may detect damage much later than the write. Do not assign blame to the detection site alone.

Example: a driver read reported after the same object's free suggests checking pending work against teardown. It does not justify claiming a leak.

## Suspected leak or memory pressure

1. Compare same-boot samples at equivalent workload phases, ideally including an idle baseline and after cleanup. Use authorized snapshots of `/proc/meminfo` and relevant `/proc/slabinfo` entries if accessible. Keep time, units, workload and cache names. Separate reclaimable cache, unreclaimable slab, userspace growth and high-order allocation failures.
2. For **kmemleak** (`CONFIG_DEBUG_KMEMLEAK`), inspect existing unreferenced-object reports. Group by allocation stack, sizes and persistence over comparable samples. Distinguish suspected leaks from transient or missed references. Do not write to the detector's control file.
3. For an OOM report identify the allocation context, memory constraints and selected victim. The killed process need not be the largest source of growth. A single low free-memory value cannot establish a kernel leak.
4. Report the strongest supported class and a targeted next check. If detection was unavailable, explain what a future diagnostic build could add. KASAN can have substantial memory and speed costs, KFENCE trades coverage for lower overhead, and kmemleak tracks allocation metadata. Leave configuration and deployment to the operator.

References: Linux [KASAN](https://docs.kernel.org/dev-tools/kasan.html), [KFENCE](https://docs.kernel.org/dev-tools/kfence.html) and [kmemleak](https://docs.kernel.org/dev-tools/kmemleak.html).
