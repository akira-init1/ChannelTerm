# Serial Profiles

Serial profiles live in `connections/serial.toml` beside the selected global configuration file. The default directory follows the platform user configuration path.

## Save a profile

`--save` writes the fully resolved settings before ChannelTerm attempts to open the port:

```powershell
channelterm serial --port COM8 --baud 115200 --save board
```

If this is the first saved profile, it also becomes the default profile. A failed physical open does
not roll back the saved profile.

Use the profile later with:

```powershell
channelterm serial --profile board
```

For a target-first shared connection, the target still selects the port while the profile supplies
other settings:

```powershell
channelterm attach COM8 --profile board
```

## TOML example

```toml
schema_version = 1
default_profile_id = "CP-serial-0123456789abcdef0123456789abcdef"

[[connections]]
id = "CP-serial-0123456789abcdef0123456789abcdef"
name = "board"
port = "COM8"
baud = 115200
data_bits = 8
parity = "none"
stop_bits = "1"
flow_control = "none"
wake = false
```

When a profile omits an optional serial value, user defaults apply first. Built-in values are 115200 baud, 8 data bits, `none` parity,
`1` stop bit, `none` flow control, and `wake = false`. A usable final profile must have a port.

Only flags that were actually supplied override the selected profile. For example, this keeps every
saved setting except baud:

```powershell
channelterm serial --profile board --baud 921600
```

Ordinary opens do not rewrite the file. `--save NAME` creates or replaces only that named profile.
See [Configuration](../reference/configuration.md) for precedence, state storage, and validation.
