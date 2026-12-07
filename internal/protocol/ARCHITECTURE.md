# `internal/protocol`: how the pieces fit together, and how it ties in

> **Status (M2, in progress).** Frames, HELLO, the handshake and OFFER are
> implemented and tested. ACCEPT, REJECT, DATA, DONE and ERROR have type
> constants only, with no codecs yet. **Nothing outside this package imports
> it yet**: `send` and `listen` still use the old M1 header path in
> `internal/transfer`. The "How it ties in" section describes both what is
> wired today and what the plan intends.

The protocol package is the wire format of a ferry *session*, the TCP
connection that carries a transfer. Discovery (UDP multicast, see
`internal/discovery/ARCHITECTURE.md`) only finds addresses. This package defines
what the two sides say once they are connected. It has two layers: frames,
and the messages carried inside them. Neither layer does any file or network
setup of its own. They only read and write bytes.

## 1. Frames: `frame.go`

Every message on the wire is one frame:

```
[u32 length][u8 type][payload]        big-endian, HeaderSize = 5
```

- `length` covers the **payload only**, not the type byte.
- `MaxPayloadSize = 2 << 20` (2 MiB). It is large enough for a 1 MiB DATA
  chunk, or about 30k OFFER entries, in one frame.
- `Writer` wraps an `io.Writer` in a `bufio.Writer` of `MaxPayloadSize`.
  - `Write(typ, payload)` rejects payloads over the limit with
    `ErrFrameTooLarge`, then writes the header and the payload.
  - Writes are buffered. **Nothing reaches the connection until `Flush()`.**
- `Reader` wraps an `io.Reader` in a `bufio.Reader` of `MaxPayloadSize`.
  - `Read()` reads the 5-byte header, checks the length against the limit
    *before* allocating, then reads the payload.
  - It reuses one internal buffer, so **the returned payload is only valid
    until the next `Read()`**. Decode or copy it before reading again.
  - EOF in the middle of a payload is reported as `io.ErrUnexpectedEOF`. A
    clean EOF between frames is plain `io.EOF`, which lets a caller tell "peer
    finished" from "connection cut".
- The frame layer does not know what any type means. It carries `MsgType` as a
  byte and leaves interpretation to the caller.

## 2. Messages: `message.go`

`MsgType` constants:

| Value | Constant | Codec today? |
|---|---|---|
| 1 | `TypeHello` | yes |
| 2 | `TypeOffer` | yes |
| 3 | `TypeAccept` | not yet |
| 4 | `TypeReject` | not yet |
| 5 | `TypeData` | not yet |
| 6 | `TypeDone` | not yet |
| 7 | `TypeError` | not yet |

**Primitive helpers**
- `decoder` is a cursor over a byte slice with a **sticky error**. Its methods
  `u8`, `u16`, `u32`, `u64` and `str` return zero values once any read has
  failed. A codec can therefore read all its fields in a row and check
  `d.finish()` once at the end. `finish()` returns the first error, or
  `ErrTrailingBytes` if bytes are left over.
- `appendString` writes `[u16 length][bytes]` and errors over 65535 bytes.
  This is the protocol's `str` type.

**HELLO**: `Hello{Version, DeviceID, Name}`
- Layout: magic `"FRRY"`, `u16 version`, `str device_id`, `str name`.
- `Marshal()` and `UnmarshalHello()` check the magic and reject trailing
  bytes.

**OFFER**: `Offer{Entries []Entry}`, with `Entry{Path, Kind, Size, Mode}`
- Layout: `u32 count`, then per entry `str path`, `u8 kind`, `u64 size`,
  `u32 mode`.
- `Kind` is `KindFile` (1) or `KindDir` (2). Paths are relative and use `/`.
- Both directions enforce the same rules: a non-empty path of at most
  `MaxPathLen` (4096), a valid kind, and mode bits within `0o777`
  (`ErrBadMode`).
- `UnmarshalOffer` treats the peer as hostile. It checks the declared count
  against `len(remaining) / minEntrySize` **before allocating**, so a tiny
  packet claiming 4 billion entries cannot make us allocate memory.
- `Marshal` also fails if the whole offer exceeds `MaxPayloadSize`
  (`ErrOfferTooLarge`).

## 3. The handshake: `handshake.go`

```go
Handshake(r *Reader, w *Writer, local Hello) (remote Hello, err error)
```

1. Marshal `local`, write it as a HELLO frame, `Flush()`.
2. Read one frame. It must be `TypeHello`, otherwise `ErrUnexpectedMessage`.
3. Unmarshal it. If `remote.Version != local.Version`, return
   `ErrVersionMismatch`.

Both sides run the same function and both write first, so neither waits on
the other. This is why the tests use a real loopback TCP pair: `net.Pipe` is
unbuffered, and two writers on it deadlock. `Version` (a `uint16` constant,
currently 1) is the *session* protocol version. It is unrelated to the
discovery packet's own `Version`.

## 4. Session flow

From `docs/PROTOCOL.md` section 5, with the status of each step:

```
Sender                                Receiver
  |  ---- TCP connect (TLS from M4) ---->  |
  |  ---- HELLO ------------------------>  |   implemented (Handshake)
  |  <--- HELLO -------------------------  |
  |  ---- OFFER ------------------------>  |   implemented
  |                                        |   (user approves, M4)
  |  <--- ACCEPT / REJECT ---------------  |   codec not written
  |  ---- DATA ... DATA ---------------->  |   codec not written
  |  ---- DONE (file n, hash) ---------->  |   codec not written
  |  ---- DONE (transfer complete) ------>  |
```

Planned details, taken from the M2 notes and not yet in code:
- ACCEPT carries a `u32 count` and a `u64 start_offset` per entry. They are
  all 0 until resume arrives in M5.
- REJECT carries `u16 reason` and `str`. ERROR carries `u16 code` and `str`.
- DATA carries `u32 file_index`, `u64 offset` and the raw bytes in 1 MiB
  chunks, sliced without copying.
- DONE carries `u32 file_index`, `u8 hash_alg` and a 32-byte SHA-256 digest,
  with a sentinel index meaning "the whole transfer is complete".
- Open questions: one ACCEPT entry per file or per entry, the REJECT reason
  codes, the DONE sentinel value, and whether ERROR shares a type with
  REJECT.

## 5. How it ties in with everything else

### Today (what is actually wired)

```
cmd/ferry/listen.go ──► discovery.Start (announce)
                    └─► transfer.Receiver.Serve   (M1 header path)

cmd/ferry/send.go   ──► discovery.Collect + Resolve ──► ip:port
                    └─► transfer.Sender.Send       (M1 header path)

internal/protocol   ── nothing imports it yet
```

The M1 path in `internal/transfer` is a different, much simpler format: a
`u16` name length, the name, a `u64` size, then raw bytes, with one file per
connection. It has no framing, no handshake, no folders and no integrity
check. Its safety checks (`isSafeName`: UTF-8, no separators, `filepath.IsLocal`)
and its `.part` file followed by a rename are the model for the receiver
that will replace it.

### Intended (the M2 transfer rewrite)

`internal/transfer` becomes the layer that *uses* this package:

- **`Sender.Send`**: dial the address, wrap the connection with
  `NewReader`/`NewWriter`, run `Handshake`, walk the files or folders into an
  `Offer`, send it, wait for ACCEPT or REJECT, then stream DATA frames and a
  DONE with the SHA-256 digest per file.
- **`Receiver`**: do the same handshake, read the `Offer`, sanitise every
  `Entry.Path` before touching the disk (no `..`, no absolute paths, Windows
  reserved names), decide ACCEPT or REJECT, write to a `.part` file, verify
  the digest, then fsync and rename.
- `protocol` stays purely a codec. It never opens a file or a socket. Path
  *validation for the local filesystem* belongs in `transfer`. The protocol
  only enforces what must hold for any wire message: non-empty, bounded
  length, valid kind and mode bits.

### Ties to the other packages

| Package | Relationship to the protocol |
|---|---|
| `discovery` | Finds the peer and returns `Peer.Addr` (`ip:port`). `send` dials that address, then speaks this protocol. The two packages share no code. They have separate `Kind`, `Version`, magic and error values. |
| `identity` | `LoadOrCreateID()` supplies `Hello.DeviceID`, the same ID discovery announces. In M4 it also produces the certificate and fingerprint. |
| `config` | `DeviceName()` supplies `Hello.Name`, the same name discovery announces. |
| `transfer` | The consumer. It will own the session logic and the filesystem work. |
| `trust` (M4, empty) | Will pin certificate fingerprints. The discovery `Fingerprint` is only a hint to check against. |
| `progress` (M5, empty) | Will report progress from DATA frames. |
| TLS (M4) | Wraps the TCP connection *below* the frame layer. `NewReader`/`NewWriter` take any `io.Reader`/`io.Writer`, so TLS needs no protocol change. |
| REJECT (M4) | The accept prompt and PIN pairing decide ACCEPT or REJECT. That is why the framed protocol comes before M4. |

### Trust model

Discovery data and `Hello` contents are **unauthenticated** until TLS and
pinning land in M4. A HELLO device ID or name is a claim, not proof. Every
field read from the wire is checked for size and shape before use, and
lengths are checked before allocation. Authentication is not part of this
package.

## 6. Docs that are out of date

`docs/PROTOCOL.md` sections 2 to 4 still say `TBD` for decisions that are
already made in code: length covers the payload only, `str` is
`[u16 length][bytes]`, the maximum frame size is 2 MiB, and the message-type
values are 1 to 7. The M2 plan calls for PROTOCOL.md v0.1 to be written once
the remaining codecs are done.

## Files

| File | Contents |
|---|---|
| `doc.go` | Package documentation |
| `frame.go` | `Writer`, `Reader`, `MaxPayloadSize`, `ErrFrameTooLarge` |
| `message.go` | `MsgType`, `decoder`, `Hello`, `Offer`, `Entry`, `Kind` and their codecs |
| `handshake.go` | `Handshake`, `Version`, `ErrVersionMismatch`, `ErrUnexpectedMessage` |
| `*_test.go` | Frame, HELLO, handshake and OFFER tests, plus fuzz tests for frame reading, HELLO and OFFER |
