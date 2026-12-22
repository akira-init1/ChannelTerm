# Serial Terminal

Shared Sessions retain human and Agent writes in [activity](../reference/mcp-tools.md#terminal_read_activity)
even when the device disables echo. Keep credentials out of shared input. If authentication is
needed, use an approved private login path before returning to shared diagnosis.

## Enter U-Boot and export evidence

Use an existing shared serial Session and its owning MCP Host. Record the board's serial settings
and verify its actual countdown text, prompt (including spaces), interrupt key, and boot-start
markers. `terminal_enter_uboot` watches raw bytes inside the Host, avoiding model round trips in a
short countdown window. Its [contract](../reference/mcp-tools.md#terminal_enter_uboot) includes
board-dependent arguments and limits.

Prepare these settings before resetting the board. Read retained output with `terminal_read`
(hex/base64 if it is not valid UTF-8), or reuse settings verified for the same board and firmware.
The caller or AI client selects the arguments; the tool does not discover them or pause to ask
questions during execution. When evidence is missing, ask for the specific missing setting.
The MCP tool descriptions carry this guidance even without an installed skill. Reuse settings and
answers already established, and do not ask again for an action the user has explicitly requested.
If current evidence establishes that U-Boot is already idle, use `terminal_write` for authorized
commands instead of starting an entry operation. Historical prompts alone do not establish that
state, and an empty Enter is not a neutral probe: it may repeat a previous command.

These examples illustrate parameter selection, not universal board defaults:

| Observed output or verified configuration | Argument choice |
| --- | --- |
| `Hit any key to stop autoboot: 3` | A fixed countdown marker can omit the number; the explicit any-key instruction permits `interrupt_data_hex: "20"` (space). |
| `Autoboot in 3 seconds` | `countdown_pattern: "Autoboot in "` matches the fixed portion. This message alone does not identify the interrupt input; ask or inspect firmware configuration. |
| Firmware explicitly requires the non-secret string `stop` | `interrupt_data_hex: "73746f70"` sends exactly that string, once, with no appended Enter. |
| Firmware explicitly requires Esc | `interrupt_data_hex: "1b"` sends that key, not a space. |

Patterns are literal, not regular expressions or wildcards. Choose distinctive markers and preserve
the full prompt's spaces. A generic U-Boot banner is not evidence that kernel boot has started.
Do not cycle through keys, infer them from a board model, or treat a timeout as proof of a wrong key.
Password handling has no dedicated credential-protection workflow; raw evidence and tool arguments
must not be treated as a secret store.

The entry flow requires a fresh countdown followed by a prompt. An already-idle U-Boot, a silent
countdown, and firmware that disables interruption are not covered by that flow. Learning settings
from a first boot may miss its window; prepare a later reset only within the user's authorized scope.

First read `terminal_session_events` and retain its `next` cursor to exclude old readiness events.
For manual reset, call with `mode: "wait_reset"`, observe a new `OPERATION_STATE` ready
event in another client/request, then reset the board. For an authorized software reboot from a
known idle Bash prompt, use `mode: "reboot"` with an explicit command such as `sync && reboot`.
Do not use reboot mode in U-Boot, a foreground program, or with an unsubmitted human command.

Only `status: "entered"` confirms the fresh prompt. `boot_started` means the observed window was
missed; timeout, dropped output or write failure is not success. Do not automatically reboot again.
Cancellation stops this operation without closing the shared Session; an already sent reboot can
still proceed. Normal U-Boot commands use raw terminal writes, not Bash-only `terminal_exec`.

Set `diagnostics: "capture"` only when retaining raw terminal contents is intended. Completion
events also contain the diagnostic ID, so another observer can recover it after a cancelled MCP
request whose response is no longer delivered. A returned
diagnostic ID can be downloaded on the caller's machine, including WSL:

```powershell
channelterm diagnostics --diagnostic-id DIAG-EXAMPLE --output boot-evidence.zip --endpoint 37099
```

Replace the example ID with the actual returned value. To create a fresh retained-buffer snapshot:

```powershell
channelterm diagnostics --session SER-1 --output session-evidence.zip --include-raw --endpoint http://127.0.0.1:37099/mcp
```

Omit `--include-raw` for metadata only. Files are never overwritten, and the CLI verifies download
size and SHA-256. Download before the 15-minute expiry, earlier cache eviction, or Host exit.
The manifest describes truncation and missing evidence. Snapshot export has no receive timestamps;
operation capture times describe Host observation, not exact UART arrival. Review sensitive raw
contents before sharing. An error response must be checked through `isError` before parsing text;
use hex/base64 for ordinary reads during boot and preserve cursors across timeouts.

## Find a port

Run `channelterm serial` or `channelterm serial list` in a terminal. Match the device name
and USB ID to your adapter. The table shows saved aliases and baud rates alongside ports.
A Session reference lets you use `attach` to join an existing connection.
`Not detected` means the saved port was missing during the scan.

For a local list of port names in a script, redirect the output:

```powershell
channelterm serial list > ports.txt
```

Targets use the operating-system name shown by discovery: for example `COM8` on Windows,
`/dev/ttyUSB0` on Linux, or `/dev/cu.usbserial-110` on macOS.

## Open a terminal

Use the port name from `channelterm serial list`. Open or reuse a shared Session, then join it
from another window using the printed reference:

```powershell
channelterm serial COM8 --baud 115200
channelterm attach SER-1
```

For a private terminal, run `channelterm serial COM8 --private`. If you pipe
input into it, keep the pipe open while waiting for replies. Closing the input
also closes the private connection. The earlier flag-first syntax
also opens a private connection:

```powershell
channelterm serial --port COM8 --baud 115200
```

The conventional defaults are 115200 baud, 8 data bits, no parity, one stop bit, and no flow
control. Confirm all settings against the actual device. A normal connection sends no bytes during
startup.

The `connect` command resolves a target printed by `list` and then opens the same kind of private
connection:

```powershell
channelterm connect COM8 --baud 115200
```

`TARGET` must be the first argument to `connect`, and `--port` cannot be combined with it.

## Interactive input

On a compatible terminal a blank row separates scrolling device output from the fixed bar
when space permits. Opening a saved profile with `cterm serial imx6ull` can show
`imx6ull  SER-1 | COM8 | 115200`.
With `--label "Linux Debug"`, the label takes the place of the name on a new connection.
An unnamed connection might show `SER-1  COM8 | 9600`. A second window shows the
current rate even if it requested a different one. If the Host cannot confirm the rate,
the connection details reduce to `SER-1  COM8`.

The CLI puts an interactive terminal into raw mode and restores it when the command exits.

On Windows Console hosts, navigation keys are sent as standard VT sequences: for example, Up is
`ESC [ A`, Down is `ESC [ B`, Right is `ESC [ C`, Left is `ESC [ D`, Home is `ESC [ H`, and End is
`ESC [ F`.

- `Ctrl+C` is sent to the remote terminal as byte `0x03`; it does not stop ChannelTerm.
- Press `Ctrl+]` for the [terminal menu](../reference/cli.md#terminal-menu). Type `n=lab` and press Enter.
  Press `s`, review the port and settings, then confirm. Use `cterm serial lab` next time.
- To match a board running at 921600, press `Ctrl+] b`, type `11` and press Enter.
  Use `c` for a custom rate. Shared ports require a separate `y` and private ports
  change immediately. Use `s` to review and save. See [serial baud rate](../reference/cli.md#serial-baud-rate).
- For a board sending GBK, press `Ctrl+] e`, type `5` and press Enter. Check
  the new output, then use `s` to save with the alias or `Esc` to resume.
  Choose `1` to return to UTF-8. The baud rate stays unchanged.
- `Ctrl+] q` exits the local terminal client.
- `Ctrl+] ?` displays local escape help.
- `Ctrl+] ]` sends a literal `Ctrl+]` byte (`0x1d`) to the remote terminal.
- `Ctrl+] t` toggles local-only `[HH:MM:SS]` timestamps before recognized shell prompts. It is off
  by default and does not timestamp ordinary output or change Session data.
- `Ctrl+] f` is available only in a shared `attach`. Private `serial`, `connect`, and
  `attach --private` connections report that file transfer requires shared attach. See
  [file transfer](file-transfer.md) for the shared workflow.
- `Esc` goes back one level and closes the main menu without sending input to the board.

Use `--wake` only when a known, already-running shell is idle without a prompt. It sends exactly one
carriage return after a new connection succeeds. It is not enabled by default.

## Save a connection from the menu

Press `Ctrl+]` in a connected terminal. This example uses a shared serial port.
The device name, Session reference and configuration path vary by system.

```text
 ChannelTerm   SER-1
 ──────────────────────────────────────────────────────
     Port        COM4
     Device      USB-SERIAL CH340
 [b] Baud        115200
 [e] Encoding    UTF-8
 [n] Alias       -
 [s] Profile     Not saved

 [f] Files       Send / Receive
 [t] Prompt time Off
 [k] Keep        OFF
 [x] Close       For all clients
 ──────────────────────────────────────────────────────
 [?] Help    [q] Detach    [Esc] Back

 ChannelTerm>
```

On the last window, `Ctrl+] q` can prompt before interrupting an active task.
See [detach and Keep](../reference/cli.md#local-host-management).

Press `s`. If there is no usable alias, type a name such as `imx6ull`
at the prompt. Press Enter to review it.

```text
 Save Connection   SER-1
 ──────────────────────────────────────────────────────
     Port        COM4
     Baud        115200
     Encoding    UTF-8

 Enter a name for this connection.
 Examples: imx6ull, rk3588, esp32

 [Enter] Continue    [Esc] Cancel

 Alias> imx6ull
```

Check the port and file path. The example abbreviates the path. Press Enter
again to save, or Esc to discard the draft without changing the Session name.

```text
 Save Connection   SER-1
 ──────────────────────────────────────────────────────
     Alias       imx6ull
     Port        COM4
     Baud        115200
     Format      8N1
     Flow        none
     Wake        Off
     Encoding    UTF-8

     Config      .../channelterm/config.toml
 ──────────────────────────────────────────────────────

 Save this connection?  [Enter] Save    [Esc] Cancel
```

The menu shows `Saved`. Use `cterm serial imx6ull` next time. If the board
later runs at 921600 and sends GBK, select `b=921600` and confirm the shared
change, then use `e=gbk`. Press Enter after each choice. The menu shows
`Modified`. Press `s` to review the differences.

```text
 Update Profile   SER-1
 ──────────────────────────────────────────────────────
     Alias       imx6ull
     Port        COM4
     Baud        115200 → 921600
     Format      8N1
     Flow        none
     Wake        Off
     Encoding    UTF-8 → GBK

     Config      .../channelterm/config.toml
 ──────────────────────────────────────────────────────
 2 settings changed

 Overwrite this alias?  [y] Update    [Esc] Cancel
```

Press `y` to update the file. Enter leaves the review open. Esc keeps the
previous file and leaves the live changes in effect. If the menu shows
`Unavailable`, check the profile error before saving. A check mark still
reports a successful live change. See [reviewing a connection](../reference/cli.md#reviewing-a-connection).

## Local highlighting

`serial`, `connect`, and `attach` enable semantic highlighting by default when stdout is a
color-capable terminal. Use `--highlight=false` when ChannelTerm must not add presentation colors.

- Plain terminal text receives non-bold semantic colors for errors, warnings, successful states,
  boot headings, field names, embedded interface/protocol identifiers, addresses, versions,
  timestamps, numbers, units, quoted values, structural delimiters, and recognized shell prompts.
- Local output automatically degrades from TrueColor to 256 colors, 16 colors, or no generated
  color. `NO_COLOR` disables generated colors and `CLICOLOR_FORCE=1` forces color when stdout is not
  detected as a terminal.
- Remote ANSI/VT always wins. Escape-containing output is forwarded raw, including sequences split
  across reads. Persistent SGR attributes and the alternate screen keep raw presentation active;
  semantic highlighting resumes only after the remote state is reset at a safe line boundary. This
  preserves full-screen programs such as `vim`, `htop`, and `menuconfig` without requiring reattach.
- Invalid UTF-8, standalone carriage-return updates, and other unsafe line controls pass through
  unchanged.

Highlighting is presentation-only. Session buffers and MCP reads keep the original bytes.

Unknown prompts and received key echo also appear without waiting for Enter. See the
[CLI reference](../reference/cli.md#serial) for recognized forms and the bounded buffering fallback.
Remote-controlled password suppression is preserved; ChannelTerm does not add local input echo.

## Current serial constraints

`data-bits` accepts 5, 6, 7, or 8; parity accepts `none`, `odd`, `even`, `mark`, or `space`; stop
bits accept `1`, `1.5`, or `2`. The schema also accepts flow control values `none`, `software`, and
`hardware`, but the current cross-platform backend only implements `none`; the other values fail
before opening the port.

Physical serial connections do not support terminal resize operations. See the
[CLI reference](../reference/cli.md) and [Transport module](../modules/transport.md) for details.
