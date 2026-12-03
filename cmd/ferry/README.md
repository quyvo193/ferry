# ferry CLI

Quick usage guide for the commands that work today.

> **Early development.** Transfers are **not encrypted** and the receiver does
> not ask for approval yet (planned for M4). Only run `listen` on networks you trust.

## Build

From the repo root:

```sh
make build        # builds ./bin/ferry
make install      # or: installs into $(go env GOPATH)/bin
```

Run it as `./bin/ferry <command>` from the repo root, or put it on your `PATH`.

## Commands

### `ferry listen`

Become discoverable on the LAN and receive files.

```sh
ferry listen --dir ~/Documents/ferry-inbox --name dell
```

| Flag | Default | Meaning |
|---|---|---|
| `--dir` | `.` | Directory where received files are saved (created if missing) |
| `--name` | hostname | Short device name other devices use to find you |
| `--port` | `6767` | TCP port to listen on |
| `--buf` | `0` | Copy buffer size in bytes (0 = `io.Copy` default) |
| `--discard` | `false` | Read incoming data and throw it away (network benchmark) |

Received files are written to `<name>.part` first and renamed when complete.
An existing file with the same name is never overwritten; the transfer fails instead.

### `ferry peers`

List devices currently announcing themselves on the LAN.

```sh
ferry peers --wait 5s
```

| Flag | Default | Meaning |
|---|---|---|
| `--wait` | `3s` | How long to listen for devices (e.g. `500ms`, `3s`); must be positive |

Output: one line per device with name, device ID, and `ip:port`, or `no devices found`.

### `ferry send`

Send a file to a device.

```sh
ferry send [-buf N] <peer|ip:port> <file>
```

The target can be:

- a device **name** (case-insensitive, whole name): `ferry send dell ./photo.jpg`
- a **device ID prefix**: `ferry send upSX ./photo.jpg`
- a raw **`ip:port`**: `ferry send 192.168.1.152:6767 ./photo.jpg`

Notes:

- Flags must come **before** the target and file (`ferry send -buf 1048576 dell ./file`).
- Only a single file is supported for now, not folders.
- If two devices match, `send` lists them; use an ID prefix to pick one.
- If nothing matches, run `ferry peers` to see what is visible.

### `ferry version`, `ferry help`

Print version info or the command list. Use `ferry <command> -h` for a command's flags.

## Quick start (two machines)

On the receiver:

```sh
ferry listen --dir ~/Documents/ferry-inbox --name dell
```

On the sender:

```sh
ferry peers                       # confirm the receiver shows up
ferry send dell ./some-file
```

## Testing on one machine

Both processes share one device ID, and discovery ignores announcements from your own ID,
so `peers` and name lookup will not see a listener started from the same account.
Give the second terminal a different identity by overriding `HOME`:

```sh
# terminal A
ferry listen --dir /tmp/inbox --name dell

# terminal B
HOME=/tmp/ferry-b ferry peers
HOME=/tmp/ferry-b ferry send dell ./some-file
```

Sending to a raw `127.0.0.1:6767` works without the `HOME` trick.

## Troubleshooting

- **`peers` shows nothing:** check you are not on the same device ID (see above), that both
  machines are on the same Wi-Fi/LAN, and that your router does not isolate clients
  (guest networks often do). On macOS, allow your terminal under
  System Settings > Privacy & Security > Local Network.
- **Windows:** when `ferry listen` first runs, Windows asks whether to allow it on the network;
  choose Allow (private networks), or other devices will not see you. Discovery has not been
  verified on a real Windows machine yet, so tell us if `peers` stays empty; `ferry send <ip:port>`
  works without discovery.
- **`flag provided but not defined`:** rebuild with `make build`; the binary is older than the source.
- **`already exists`:** a file with that name is already in the receiver's `--dir`.
- **Discovery uses UDP multicast** on `239.255.0.1:9000`; the transfer itself uses TCP on the listen port.
