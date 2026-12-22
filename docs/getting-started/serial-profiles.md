# Serial Profiles

ChannelTerm stores named serial profiles in TOML. Unless `--config` or `config_path` selects another
file, the file is `channelterm/config.toml` below the directory returned by Go's `os.UserConfigDir`.

For AI-assisted discovery, [list saved profiles](../reference/mcp-tools.md#terminal_list_serial_profiles)
and check the live Session on the same Host. A saved speed can differ from the active speed.

## Save a profile

`--save` writes the fully resolved settings before ChannelTerm attempts to open the port:

```powershell
channelterm serial --port COM8 --baud 115200 --save board
```

Run `channelterm serial` to see the saved name, port and baud rate without connecting.
A failed physical open does not roll back the saved profile. For older configurations,
see [migration from serial.default](../reference/configuration.md#precedence-and-saving).

To share this port, run `channelterm serial board`. Use `channelterm serial board --baud 9600`
to override the rate for a new connection without editing the profile. Add `--save spare` to save
the resolved settings under another name. An existing connection keeps its live settings.

For private access use `channelterm serial board --private` or the flag-first spelling:

```powershell
channelterm serial --profile board
```

For a target-first shared connection, the target still selects the port while the profile supplies
other settings:

```powershell
channelterm serial COM8 --profile board
```

## TOML example

```toml
[serial.profiles.board]
port = "COM8"
baud = 115200
data_bits = 8
parity = "none"
stop_bits = "1"
flow_control = "none"
wake = false

[connection]
default_policy = "ask"
```

When a profile omits an optional serial value, it inherits 115200 baud, 8 data bits, `none` parity,
`1` stop bit, `none` flow control, and `wake = false`. A usable final profile must have a port.

Only flags that were actually supplied override the selected profile. For example, this keeps every
saved setting except baud:

```powershell
channelterm serial --profile board --baud 921600
```

Ordinary opens do not rewrite the file. `--save NAME` creates or replaces only that named profile.
See [Configuration](../reference/configuration.md) for precedence, state storage, and validation.
