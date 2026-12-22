# Compare the intended and running device tree

Use this path only for a DT-described device. Establish the board revision, device address, boot and bus. A board name alone cannot identify the booted DTB. Preserve each input separately.

1. **Source.** Find the board DTS, included DTSI files, relevant overlays and binding in the corresponding kernel tree. Follow overrides, disabled parent nodes and build-time definitions. Avoid treating an unprocessed fragment as the final tree.
2. **Deployment.** Identify the DTB selected by the actual boot path, including a FIT configuration or bootloader selection when applicable. Compare the deployed checksum with the build record. A local DTB may never have been loaded.
3. **Live tree.** On a verified responsive board use the minimum relevant properties under `/sys/firmware/devicetree/base/` or `/proc/device-tree/`. Prefer existing captured data. Keep serial numbers, MACs and boot arguments private. Account for bootloader fixups and runtime overlays.

With trusted `dtc` and verified paths, inspect an existing DTB and an existing complete filesystem-format snapshot separately. These commands print text. Use only relevant excerpts in the report.

```sh
dtc -I dtb -O dts -s "$DEPLOYED_DTB"
dtc -I fs -O dts -s "$TREE_SNAPSHOT"
```

For a single verified node on a live system without `dtc`, `tr '\000' '\n' < "$NODE/compatible"` shows the string list. Use `od -An -tx1` on individual numeric properties. Decode cells as big-endian using the binding and parent cell counts. Do not copy a whole virtual filesystem or treat binary data as terminal text.

## Compare by node path and resource

- Check `compatible` against the driver's actual match table and the effective status along the parent path. A missing `status` usually means available. Verify bus enumeration and [binding](kernel-modules.md).
- Resolve phandles to providers before comparing. Numeric phandles and labels can differ across builds. Check `reg` with parent `#address-cells`, `#size-cells` and bus translation.
- For a nonworking GPIO check controller, line, active polarity, pinctrl state and competing owners. For interrupts check the effective interrupt parent, cell format, trigger and actual counts. Verify clocks, resets, power supplies and provider readiness.
- Report each discrepancy as source, deployed, live and observed effect. For example, an enabled local node and a disabled live node justify checking DTB selection. They do not by themselves prove the bootloader used the wrong file.

Do not write DT properties, apply overlays or alter boot variables. See [Linux and the Devicetree](https://docs.kernel.org/devicetree/usage-model.html) and the [dtc manual](https://manpages.debian.org/unstable/device-tree-compiler/dtc.1.en.html).
