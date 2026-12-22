# Collect the smallest useful incident record

Use this workflow only when the user authorized the target and the missing evidence. Local discovery does not connect to a board. Keep board, build computer, MCP Host and analysis computer distinct.

## Preserve volatile output first

1. Apply the [Host and Session rules](../SKILL.md) before reading. Verify each transport independently. An SSH address and serial port do not prove the same board. Use the serial or SSH Skill's identity and authorization checks.
2. On an existing verified Session use `terminal_read` for a recent snapshot. Retain `next` for bounded `terminal_wait` calls. Record `dropped`, gaps, truncation and boot boundaries. Only save actually observed output. A new Session cannot recover the previous buffer.
3. During boot, panic or an apparent hang, observe existing output only. Do not send input, retry a connection, force a dump or restart. After an existing reboot, look for saved logs or accessible `/sys/fs/pstore/` records from the failed boot. Never clear them.
4. If the board responds normally, use an authorized, verified idle shell. Prefer SSH for verbose output. Use `terminal_exec` only at an idle Bash prompt, one bounded non-interactive command at a time. Use the appropriate transport Skill for other shells. Stop on ownership changes, missing permission or uncertain writes. Never escalate privileges or lower restrictions.

## Choose evidence by symptom

| Need | Read only what is missing |
| --- | --- |
| Build and boot | `uname -a`, `cat /proc/version`, `cat /proc/sys/kernel/random/boot_id` if present. A current boot ID cannot identify an older crash. |
| Boot or driver | Non-clearing `dmesg`, relevant fields from `/proc/cmdline`, `/proc/modules`, selected configuration via `zcat /proc/config.gz` if available |
| Interrupt or hang | Relevant lines in `/proc/interrupts` and already captured task traces |
| Memory | `/proc/meminfo` and relevant `/proc/slabinfo` entries if permitted |
| Hardware | Selected properties under `/sys/firmware/devicetree/base/`, following [device-tree.md](device-tree.md) |

Limit output to available buffer space. Record the filter and time window. Treat permission errors and unavailable facilities as gaps. Keep command lines, addresses and logs private. Never collect credentials or print binary files to a terminal. Never enter secrets in shared Sessions. Activity may retain typed bytes from any client even when echo is off.

## Save and verify

For saved evidence use the explicit destination first. Otherwise create `.cterm/debug/kernel/<time>/` in the selected local project on first use. Use local `YYYYMMDD-HHMMSS` and create the final directory exclusively. Retry collisions as `-01`, `-02` and so on. Use one directory per target and incident. Keep different boots separate. Put board identity in the manifest without a board directory. Never overwrite or automatically delete history.

Verify restricted permissions and the resolved path. For project records in Git, verify exclusion (`git check-ignore -v -- PATH`) and check that no files are tracked (`git ls-files -- PATH`). Other projects may lack these rules. Ignoring files does not restrict access. Never put credentials, raw input or memory dumps in project records. Keep dumps outside checkouts. Use safe local names and do not stage evidence. If private storage is unavailable, report in place.

Save only needed files such as `serial.log`, `dmesg.log`, `kernel-info.txt`, `modules.txt` and `device-tree/`. Include `manifest.json` with an offset-aware timestamp, board, boot, transport and endpoint, release, build ID when known, source and artifact paths, output gaps and verification results. Reference existing `vmlinux` and `.ko` files in place. Write `report.md` if requested.

Pass this run directory to serial, SSH and file transfer helpers. Use it for related downloads unless the user supplied a path. Upload from original files and merge results into this manifest. Do not create separate transfer history for the same task.

For missing **regular files**, use `cterm-file-transfer`. Run the CLI where the destination and selected endpoint are reachable. HTTP MCP alone cannot transfer a file onto the agent computer. Check free space and avoid downloading an already verified copy. For memory dumps follow [vmcore.md](vmcore.md) before copying anything. For the examples below, set `RUN_DIR` to the verified local incident directory and choose one path.

```sh
channelterm sftp user@host.example get /path/to/log.txt "$RUN_DIR/log.txt" --verify=sha256
channelterm file receive /path/to/log.txt "$RUN_DIR/log.txt" --session SESSION_ID --endpoint HOST_URL
```

SFTP authenticates independently, including host key verification. Serial requires an idle supported Linux shell, the verified full Session ID and the owning HTTP endpoint. Avoid serial while collecting live failure output. Never recursively download virtual filesystems. Wait for CLI completion, record the actual saved name and verification status, and isolate partial files on failure. Do not silently retry, change Keep or bypass a stopped Host.
