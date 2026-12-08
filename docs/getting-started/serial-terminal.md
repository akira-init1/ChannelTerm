# Serial Terminal

## Find and connect to a serial port

1. Run `cterm serial list`. It scans local ports on entry. After plugging in or unplugging a device, enter `r` to scan again.
2. Find the port and check its baud rate. For row 1, enter `1b` to see **Current baud** and type a **New baud** in the table, or enter `1b=9600` directly. An unsaved port keeps this setting while it remains visible in the same list.
3. Enter `1a` to connect immediately at the displayed rate. To review all settings first, enter `1c` on the discovered row. Use `1e` to edit a profile draft. Pressing Esc in either form rescans the ports and shows the full list.

If you already know the port, open it directly from your shell, for example `cterm serial COM8 --baud 115200` on Windows. Substitute your port and the rate your device uses.

## Name the current shared connection

Press Ctrl+], enter `2`, then enter `n=IMX6ULL` on **Current Connection**. For an unbound Session, check the proposed name, serial port and Session, then press Enter to create and bind the Channel. The refreshed table shows its assigned ID. If the name already exists, use `c` and **Bind existing** to review the candidates for this port.

To rename a bound Channel, enter `n`, type the new name and answer `y` to confirm. An empty line or Esc cancels the editor. Renaming keeps the same connection and Channel ID.

## Edit a saved serial profile

For a saved profile on row 2, enter `2b` to inspect its current baud rate. The arrows identify the row and its baud cell. Type `9600` and press Enter to save it for the next connection, or press Esc to return to the list. The quick form is `2b=9600`. In an attachment, open Settings with Ctrl+] then `5` and Enter. Enter `t`, review the proposed timestamp state and confirm with a fresh Enter or `y`.

In a list with both saved profiles and discovered ports, use `?` to see examples and choose the row number from your table. For example, `2d` opens a deletion preview only if row 2 is a saved profile. Esc cancels the preview.

## Enter U-Boot and export evidence

Use an existing shared serial Session and its owning MCP Host. Record the board's serial settings
and verify its actual countdown text, prompt (including spaces), interrupt key, and boot-start
markers. `terminal_enter_uboot` watches raw bytes inside the Host, avoiding model round trips in a
short countdown window. Its [contract](../reference/mcp-tools.md#terminal_enter_uboot) includes
board-dependent arguments and limits.

For an Agent, the executing Host must publish `uboot` for this serial registration. Reboot mode also needs `exec` and raw diagnostic capture needs `read`. See [terminal permissions](../reference/configuration.md#saved-channel-terminal-permissions).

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
After a failed write with submitted bytes, reverify the device and open a fresh Session. Check the operation ID with `channelterm task interrupted` if the device outcome is unknown.
Cancellation stops this operation on a healthy shared Session; an already sent reboot can
still proceed. Normal U-Boot commands use raw terminal writes, not Bash-only `terminal_exec`.

Set `diagnostics: "capture"` only when retaining raw terminal contents is intended. Completion
events carry the diagnostic ID if a cancelled MCP request loses its response. Download with the
original credential, or from the original delegated instance for a delegated operation.
For example, a caller using the same credential in WSL can save its archive with:

```powershell
channelterm diagnostics --diagnostic-id DIAG-EXAMPLE --output boot-evidence.zip --endpoint http://127.0.0.1:37099/mcp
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

### Electron operation panel

Attach the intended open serial Session, then choose **Terminal > Enter U-Boot…**.
An updated HTTP Host must advertise cancellable U-Boot requests; older Hosts leave this action
unavailable. The panel starts with manual-reset mode and empty board-specific settings. Enter the
verified literal countdown, exact prompt, one boot-start marker per line, and interrupt HEX pairs.
Settings are transient and are not saved as connection defaults. Raw diagnostic capture is opt-in.

**Review and start** opens a native confirmation showing the full Session ID and exact settings;
Cancel is the default. For manual reset, wait until this attempt reports that its observer is ready
before performing the authorized reset. Readiness from another client or an earlier attempt is not
accepted. Reboot mode additionally requires an explicit command and confirmation of idle Bash;
its ready message does not invite a second manual reset.

**Stop attempt** cancels only this request and sends no recovery keys. Closing its window also
cancels the request while leaving a healthy shared Session available. Cancellation cannot undo a submitted
reboot, and loss of the response can leave the outcome unknown. Inspect current board state before
starting another explicit attempt. Only the fresh-prompt success message confirms entry. When
available, **Save diagnostic archive…** downloads the retained evidence through the existing
verified native-save flow; capture failures and partial operation results remain visible.

**Human takeover** is a different operation from **Stop attempt**. U-Boot currently has no
verified interactive-shell recovery path in the Host's control coordinator. Taking over an active
U-Boot operation therefore isolates the captured Session. The result reports `session_closed` only after confirmed cleanup. The interrupted panel may show an unconfirmed outcome because its response
was lost. Query the original takeover result, inspect the board independently, and reconnect only
when appropriate; neither a closed connection nor reopening it proves that boot stopped. See the
[shared control workflow](shared-session.md#interrupt-an-operation-and-take-control).

## Find a port

On Unix, the list includes matching character devices even while another process
holds the port. Some drivers also create nodes for unused UARTs. Selecting a
listed port can therefore report busy or unavailable. Listing does not apply
serial settings.

List currently detected serial targets without querying MCP:

```powershell
channelterm list --kind device --transport serial --no-mcp
```

Targets use the operating-system name shown by discovery: for example `COM8` on Windows,
`/dev/ttyUSB0` on Linux, or `/dev/cu.usbserial-110` on macOS.

## Open a direct terminal

Use `--private` to open a connection owned by the current process:

```powershell
channelterm serial COM8 --private --baud 115200
```

The conventional defaults are 115200 baud, 8 data bits, no parity, one stop bit, and no flow
control. Confirm all settings against the actual device. A normal connection sends no bytes during
startup.

For a shared connection, use `channelterm serial COM8 -b 115200`. With `--shared` the command requires an existing Host. With no Host option it can start a temporary Host when the default listener refuses the connection.

## Interactive input

The CLI puts an interactive terminal into raw mode and restores it when the command exits.

On Windows Console hosts, navigation keys are sent as standard VT sequences: for example, Up is
`ESC [ A`, Down is `ESC [ B`, Right is `ESC [ C`, Left is `ESC [ D`, Home is `ESC [ H`, and End is
`ESC [ F`.

- `Ctrl+C` is sent to the remote terminal as byte `0x03`; it does not stop ChannelTerm.
- Press `Ctrl+]` to enter local escape mode; ChannelTerm displays the available escape commands
  locally.
- `Ctrl+] q Enter` exits the local terminal client.
- `Ctrl+] ? Enter` displays local escape help.
- `Ctrl+] ] Enter` sends a literal `Ctrl+]` byte (`0x1d`) to the remote terminal.
- `Ctrl+] 5 Enter` opens Settings. Use `t+` or `t-` to change local-only `[HH:MM:SS]` timestamps before recognized shell prompts. It is off
  by default and does not timestamp ordinary output or change Session data.
- `Ctrl+] 3 Enter` is available in shared terminal views. Private `serial PORT --private` connections report that file transfer requires shared attach. See
  [file transfer](file-transfer.md) for the shared workflow.
- `Ctrl+] Esc` cancels local escape mode without sending a byte to the remote terminal, reports
  `[ChannelTerm] Escape cancelled` locally, and returns subsequent input to normal remote
  forwarding.

Use `--wake` only when a known, already-running shell is idle without a prompt. It sends exactly one
carriage return after a new connection succeeds. It is not enabled by default.

## Character encoding, description, and hexadecimal view

Serial bytes have no inherent character set. Select the encoding used by the device's shell:

```powershell
channelterm serial COM8 --baud 115200 --encoding gbk --description "Debug console"
channelterm attach SER-1 --encoding gb18030
channelterm attach SER-1 --view hex
```

`serial` and `attach` accept `--encoding NAME` (default `utf-8`),
`--view text|hex` (default `text`), and `--description`. These are local invocation settings,
not serial electrical parameters or shared Session metadata. `--save` does not persist them.
The description is a single line, up to 512 UTF-8 bytes, without control characters.

Supported terminal encodings are ASCII, UTF-8, GBK, GB18030, Big5 (including HKSCS),
Shift_JIS, EUC-JP, EUC-KR, Windows-874, Windows-1250 through Windows-1258,
ISO-8859-1 through ISO-8859-10 and ISO-8859-13 through ISO-8859-16, KOI8-R/U,
and CP437/850/866. Names are case-insensitive. Common aliases include `utf8`, `us-ascii`,
`cp936`, `cp950`, `sjis`, `cp932`, `cp949`, `cp1252`, `latin1`, and `ibm437`.
CLI help lists canonical values. UTF-16/32 and stateful encodings such as ISO-2022-JP
are not enabled. ISO-8859-11 is not offered; Thai Windows-874 is a separate supported encoding.
ASCII rejects non-ASCII input and displays invalid received bytes as replacement characters.
ISO-8859-1 retains its C1 mappings rather than silently aliasing to Windows-1252.

These are transport-independent attachment settings: for example,
`channelterm attach SSH-1 --encoding shift_jis` uses the same client codec. They do not
change the remote shell locale or SSH transport. Encoding-specific glyph availability still
depends on the local terminal font.

Text mode decodes received legacy bytes for the local UTF-8 console and encodes typed
UTF-8 input for the device. Split characters are buffered across reads. Unrepresentable or
invalid input is rejected without replacement or automatic replay. The default UTF-8 path
preserves the existing raw console behavior. Invalid device sequences in legacy encodings
display replacement characters; after an output gap, partial decoding state is discarded.

Hex mode is read-only and shows offsets, hexadecimal bytes, and printable ASCII; escape
sequences are shown as data. Offsets count bytes observed by this attachment and reset after
an output gap. Rows may end at read boundaries. Local escape commands, including detach, remain
available. Return to `--view text` to type into the terminal. File transfers, Host buffers,
MCP results, and other clients retain their original bytes regardless of these settings.

During interactive use, boot logs and the device prompt share the rows above the local status bar.
If a UTF-8 character is interrupted by a device color sequence, this view displays the
incomplete character as `�` and applies the color to the following text. Hex view shows the
original bytes, including the `1b` that introduces an ESC sequence.
Long lines, device screen clears, and returning from `Ctrl+]` keep the footer visible. See the
[local status bar](../reference/cli.md#local-status-bar) for display sizing and native output mode.

## Local highlighting

`serial` and `attach` enable semantic highlighting by default when stdout is a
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

For example, in `link/ether 02:ab:34:cd:56:ef brd ff:ff:ff:ff:ff:ff` each address receives
one color across all six octets. If the device pauses halfway through the first address, that
address may appear plain. The broadcast address after `brd` can still receive its full color.
A service can print its name first and finish with a green
`ok` inside the brackets. ChannelTerm adds colors only to the local display. Session buffers,
MCP reads and bytes sent to the serial port keep their original content.

Unknown prompts and received key echo also appear without waiting for Enter. See the
[CLI reference](../reference/cli.md#serial) for recognized forms and the bounded buffering fallback.
Remote-controlled password suppression is preserved; ChannelTerm does not add local input echo.

## Current serial constraints

`data-bits` accepts 5, 6, 7, or 8; parity accepts `none`, `odd`, `even`, `mark`, or `space`; stop
bits accept `1`, `1.5`, or `2`. Flow control accepts `none`, `software` (XON/XOFF), and
`hardware` (RTS/CTS). For example, `channelterm serial COM8 --baud 115200 --flow-control hardware`.
CLI, GUI and MCP use the same backend configuration. Reusing an open Session preserves its
original settings; close it explicitly and open a new Session to change physical settings.
RTS/CTS requires both handshake wires and compatible peer configuration. XON/XOFF reserves
bytes `0x11` and `0x13`, so raw binary protocols require a different flow mode. No default changes.

### Long prompts overwrite the start of the line

A serial link carries no window-size notification. A Linux shell editing at 80 columns can
return to the left margin in the middle of a long path while the local view is wider. At an
empty shell prompt, run `stty size` to see the board's rows and columns.

- **Electron:** In the serial text view, choose **Terminal > Insert stty command**, then press Enter. The
  command uses the fitted columns and rows of that pane, including split panes.
- **CLI:** Press `Ctrl+]` then `? Enter` in the serial terminal. When the output is a console, the local
  help shows a command with its current dimensions, for example `stty cols 120 rows 32`.
  Press Esc to return to the menu and Esc again to resume the terminal. Type the displayed command at the board prompt and press Enter.

Run `stty size` again (the example gives `32 120`), then retry the long command. Repeat after
resizing the view or changing the GUI font. This sets the shared Linux TTY size, so choose the
view you are typing in. Use this procedure at a Linux shell with `stty`; bootloader and binary
sessions receive no automatic size commands.
