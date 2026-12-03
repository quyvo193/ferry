# Ferry Wire Protocol

> **Status: draft.** Sections marked `TBD` get filled in as milestones land
> (M2: framing + messages, M3: discovery packet, M4: TLS + pairing, M5: resume + parallel).

Protocol version: `1` (draft)

## 1. Overview

Ferry has two channels:

| Channel | Transport | Purpose |
|---|---|---|
| Discovery | UDP multicast | Announce presence on the LAN |
| Session | TCP, wrapped in TLS 1.3 (from M4) | Handshake, offer/accept, file data |

All multi-byte integers are **big-endian**. Strings are UTF-8.

## 2. Conventions

- `u8`, `u16`, `u32`, `u64`: unsigned integers, big-endian
- `str`: `[u16 length][bytes]` (TBD: confirm encoding)
- Paths on the wire are relative and use `/` as the separator

## 3. Framing

```
+----------------+------------+---------------------+
| length (u32)   | type (u8)  | payload             |
+----------------+------------+---------------------+
```

- `length`: TBD. Decide whether it covers `type + payload` or only `payload`.
- Maximum frame size: TBD (e.g. 16 MiB). Receivers MUST reject larger frames.
- Unknown `type`: TBD (error vs. ignore)

## 4. Message types

| Type | Value | Direction | Description |
|---|---|---|---|
| HELLO  | TBD | both | Version + identity exchange |
| OFFER  | TBD | sender → receiver | List of files with sizes |
| ACCEPT | TBD | receiver → sender | Approves the offer (+ resume offsets) |
| REJECT | TBD | receiver → sender | Declines the offer, with reason |
| DATA   | TBD | sender → receiver | File bytes |
| DONE   | TBD | sender → receiver | End of file (+ hash) / end of transfer |
| ERROR  | TBD | both | Fatal error, connection closes after |

### 4.1 HELLO
TBD: magic, protocol version, device ID, device name.

### 4.2 OFFER
TBD: transfer ID, entries (path, type file/dir, size u64, mode?, mtime?), totals.

### 4.3 ACCEPT / REJECT
TBD: per-file start offsets (resume), stream count (parallel). REJECT reason codes.

### 4.4 DATA
TBD: file index, offset, bytes.

### 4.5 DONE
TBD: file index + hash algorithm + digest; final DONE for the whole transfer.

### 4.6 ERROR
TBD: error code (u16) + message.

## 5. Session flow

```
Sender                                Receiver
  |  ---- TCP connect + TLS ---------->  |
  |  ---- HELLO ---------------------->  |
  |  <--- HELLO -----------------------  |
  |  ---- OFFER ---------------------->  |
  |                                      |  (user approves)
  |  <--- ACCEPT / REJECT -------------  |
  |  ---- DATA ... DATA -------------->  |
  |  ---- DONE (file 0, hash) -------->  |
  |  ---- DATA ... DONE (file n) ----->  |
  |  ---- DONE (transfer) ------------>  |
  |  <--- result / ERROR --------------  |
```

TBD: final confirmation from the receiver (all hashes verified?).

## 6. Integrity

TBD: hash algorithm (SHA-256 / BLAKE3), what is hashed (whole file vs. chunks), behavior on mismatch.

## 7. Resume

TBD: how the receiver reports offsets, how stale `.part` files are detected.

## 8. Parallel streams

TBD: how secondary connections join a transfer, range assignment.

## 9. Discovery

Discovery uses IPv4 UDP multicast. It only finds addresses; trust comes from TLS (see §10).

- Group / port: `239.255.0.1:9000` (`discovery.DefaultGroup`).
- Announce interval: 2 s, with ±20% jitter so devices don't announce in lockstep.
- Peer TTL: 3 × interval (6 s). A peer not heard from within the TTL is dropped by a sweep that runs every interval.

### Packet

All integers are big-endian. Strings are a 1-byte length followed by UTF-8 bytes.

| Field | Size | Notes |
|---|---|---|
| magic | 4 | ASCII `FRRY` |
| version | 1 | currently `1` |
| kind | 1 | `1` ANNOUNCE, `2` QUERY, `3` BYE |
| device ID | 1 + n | non-empty |
| name | 1 + n | display name, defaults to the hostname |
| TCP port | 2 | where the device accepts transfers |
| fingerprint | 1 + n | certificate fingerprint; empty until M4 |

Limits: the whole packet is at most 512 bytes, each string at most 255 bytes, and strings must be valid UTF-8 without control characters (below 0x20, or 0x7f). A decoder rejects bad magic, an unknown version or kind, truncated data, trailing bytes and oversized packets. It never panics on garbage; the decoder is fuzzed.

### Behaviour

- **ANNOUNCE:** sent immediately on start, then every interval. The receiver upserts a peer keyed by device ID. An ANNOUNCE with TCP port `0` is ignored.
- **QUERY:** sent by `peers` and `send`. Every announcing device answers with an immediate ANNOUNCE, so results arrive in about a second instead of one interval.
- **BYE:** sent on clean shutdown (Ctrl-C). Receivers remove the peer at once instead of waiting for the TTL.
- **Own packets:** a device ignores packets carrying its own device ID.
- **Peer address:** the packet's source IP plus the advertised TCP port. An IP written inside a packet is never trusted.
- **Resolving a target:** a literal `ip:port` is used as is; otherwise an exact name (case-insensitive), then a device-ID prefix. Several matches are an error that lists the candidates.

### Interfaces

A device does not rely on the OS to pick a network interface. It uses every *usable* interface: up, multicast-capable, not loopback, not point-to-point (VPN tunnels), and with at least one non-link-local IPv4 address.

- **Sending:** every packet is written once per usable interface. The list is re-read on each send, so an interface that appears or disappears (Wi-Fi reconnecting, a VPN) is picked up on the next announcement. A send counts as successful if at least one interface worked. Multicast loopback is on, so two processes on the same host see each other.
- **Receiving:** the socket joins the group on every usable interface, once, when discovery starts.
- **Fallback:** if no interface qualifies, or the list can't be read, the OS chooses the interface, as a plain UDP socket would.

### Known limits

- Interfaces are joined for receiving only at startup. An interface that comes up after `ferry listen` started is used for sending but is not joined until it restarts.
- A peer on several shared networks may be heard on more than one interface. The packets are identical and the peer table is keyed by device ID, so this only means duplicates; its address is the source IP of the most recent packet.
- Networks that block multicast (some guest Wi-Fi, client isolation) will show no peers; use `ferry send <ip:port>` there.

## 10. Security

TBD: TLS settings, certificate pinning, PIN derivation, threat model.
Discovery packets are unauthenticated and are only hints. Trust comes from the TLS certificate fingerprint.

## 11. Versioning

TBD: what happens on version mismatch in HELLO.

## 12. Error codes

| Code | Name | Meaning |
|---|---|---|
| TBD | | |
