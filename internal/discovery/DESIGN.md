# Discovery layout (M3)

Plan: `docs/plan/04-m3-discovery.md`. This note explains how discovery is split across files and
sketches the exported API of `internal/discovery`. Signatures only; nothing here is implemented yet.

## Comparison with CHAT

CHAT keeps everything in `package main`, and `startDiscovery` is a method on `p2pNode`. Ferry splits
discovery into a library package (`internal/discovery`) and thin CLI commands (`cmd/ferry`).

## Where each piece lives

### `internal/discovery/`

All discovery logic, with no CLI or flag parsing.

- **Packet codec** (`packet.go`): the message struct plus encode/decode. The plan wants a versioned
  packet with a magic value, a kind (ANNOUNCE, QUERY, BYE), device ID, name, TCP port and cert
  fingerprint. It is size-capped (< 512 B), and decoding must never panic on garbage. CHAT's JSON
  message has no kind field. Ferry needs one so `peers` can send a QUERY and listeners answer
  immediately.
- **Announcer** (`announce.go`): CHAT's `announce`, but it sends immediately, then every ~2 s with
  jitter, sends a BYE on shutdown, and takes a `context.Context` so it stops cleanly (CHAT's loop
  never exits).
- **Listener** (`listen.go`): CHAT's `listenForAnnouncements`, but it only parses, drops its own ID
  and malformed packets, answers QUERYs, and updates the table. CHAT's "connect if my ID is lower"
  logic does not belong here, because Ferry holds no persistent peer connections.
- **Peer table** (`table.go`): `map[deviceID]Peer` behind an RWMutex, with `LastSeen`, a TTL sweeper,
  `Snapshot()`, and removal on BYE. It replaces CHAT's `n.peers`. The clock is injectable for tests.
- **Start/stop entry point** (`discovery.go`): the equivalent of `startDiscovery`. It sets up the
  sockets, launches the goroutines, and returns a handle with `Stop()` and `Peers()`.
- **Resolver** (`resolve.go`): turns a `<peer>` argument into an address. It tries an exact name,
  then a device-ID prefix, then a literal `ip:port`, and errors with the candidate list if ambiguous.

The current `discovery.go` has `peer` and `node` types copied from CHAT. They carry a `net.Conn`,
which discovery doesn't need, and they get replaced by the table above.

### Other packages

- **`internal/config/`**: device name, defaulting to `os.Hostname()`, overridable with `--name`.
- **`internal/identity/`**: the device ID. Use a placeholder now (random, persisted) and switch in M4
  to an ID derived from the cert fingerprint. Discovery calls identity and never generates its own.
- **`internal/transfer/`**: untouched. It only ever sees an address string.

### `cmd/ferry/` (thin glue)

- **`listen.go`**: after the TCP listener is up, call `discovery.Start` with the same port, and
  `Stop()` on exit (this is where BYE is sent).
- **`peers.go`**: short-lived. It starts a listener, sends a QUERY, waits `--wait` (default 3 s),
  prints `Snapshot()`, and exits. It does not need a running `listen`.
- **`send.go`**: if the argument isn't a literal `ip:port`, do a short discovery and call the
  resolver. The final `Sender.Send(addr, path)` call doesn't change.
- **`main.go`**: no change expected.

## Flow

```
listen ──► discovery.Start(id, name, tcpPort) ──► announcer ─► UDP multicast
                                               └► listener  ◄─ UDP multicast ─► peer table
peers  ──► discovery listener + QUERY, wait, table.Snapshot() ─► print
send   ──► resolver(arg, table snapshot) ─► addr ─► transfer.Sender.Send
```

## Differences from CHAT to plan for

- Anything the CLI needs must be exported, and the types shouldn't hang off a "node" that also owns
  the TCP side.
- `peers` and `listen` can run on the same machine, so both must bind the discovery port. That needs
  address reuse (`SO_REUSEADDR` / `SO_REUSEPORT`), which differs on macOS, Linux and Windows. If
  stdlib `ListenMulticastUDP` isn't enough, use `golang.org/x/net/ipv4`.
- Send and listen on all suitable interfaces (iterate `net.Interfaces()`, skip down, loopback and
  VPN), not just the default one. **Implemented**, see "Interface selection" below.
- Use the packet's source IP as the peer address, never a self-reported IP.
- Discovery is unauthenticated. Treat it as a hint. M4's TLS pinning is the real check.

## Interface selection

The stdlib can't choose the outgoing multicast interface portably, and with `nil` it joins the group on
whichever interface the OS picks. On the hosted macOS runner that choice was unusable: the send failed
with `write: broken pipe`. Choosing the interface explicitly is the standard fix, and it is why
`golang.org/x/net/ipv4` is now a dependency.

The hosted Windows runner failed too (packets sent, nothing received), but interface selection turned
out not to be the cause: with both usable interfaces joined and written to without errors, it still
received nothing, and so did a bare socket pair that used no ferry code, even with the firewall off.
The real-multicast test is therefore skipped on Windows CI. Discovery has not been verified on a
real Windows machine yet.

- `interfaces.go`: `usableInterfaces` is a pure filter (up, multicast, not loopback or point-to-point,
  has a non-link-local IPv4 address). It takes an `addrs` function so tests can fake interfaces.
  `systemInterfaces` applies it to `net.Interfaces()`.
- `announce.go`: the sender uses one unconnected UDP socket wrapped in an `ipv4.PacketConn`. For each
  usable interface it calls `SetMulticastInterface` and writes. A mutex serialises sends, because
  setting the interface is socket-wide state and the announcer and `Query` run concurrently.
  Errors are joined; `send` fails only if every interface failed. With no usable interface it writes
  plainly and lets the OS choose. The interface list is a field (`ifaces`) so tests can replace it.
- `listen.go`: `ListenMulticastUDP` is kept for the socket (it sets address reuse, which lets `listen`
  and `peers` share the port). It joins on the first usable interface; `joinGroups` joins the rest and
  logs and skips failures. If the first interface is refused, it retries with `nil` (OS picks).
- A `QUERY` that can't be sent is not fatal: `Collect` logs a warning and keeps listening, since
  devices announce periodically anyway.

Not done: re-joining when interfaces change after startup (the sender already re-reads the list on
every send; the listener joins once).

## Exported API sketch

```go
package discovery

import (
	"context"
	"net"
	"time"
)

// ---- Packet (packet.go) ----

type Kind uint8

const (
	KindAnnounce Kind = iota + 1
	KindQuery
	KindBye
)

const (
	Version       = 1
	MaxPacketSize = 512
)

// Packet is the decoded wire message.
// Wire: magic "FRRY" | u8 version | u8 kind | str device_id | str name | u16 tcp_port | str fingerprint
type Packet struct {
	Kind        Kind
	DeviceID    string
	Name        string
	TCPPort     uint16
	Fingerprint string // empty until M4
}

// Encode serialises p. Errors if the result would exceed MaxPacketSize.
func (p Packet) Encode() ([]byte, error)

// Decode parses untrusted input. Must never panic.
func Decode(b []byte) (Packet, error)

// ---- Peer table (table.go) ----

type Peer struct {
	DeviceID    string
	Name        string
	Addr        *net.TCPAddr // packet source IP + advertised TCP port
	Fingerprint string
	LastSeen    time.Time
}

type Table struct{ /* unexported */ }

type Clock func() time.Time

func NewTable(ttl time.Duration, now Clock) *Table

// Upsert adds or refreshes a peer and sets LastSeen.
func (t *Table) Upsert(p Peer)

// Remove deletes a peer immediately (BYE).
func (t *Table) Remove(deviceID string)

// Sweep drops entries older than the TTL and returns the removed peers.
func (t *Table) Sweep() []Peer

// Snapshot returns a copy of the current peers, sorted by name.
func (t *Table) Snapshot() []Peer

// ---- Lifecycle (discovery.go) ----

// Config describes this device and the discovery behaviour.
type Config struct {
	DeviceID    string
	Name        string
	TCPPort     uint16 // 0 for query-only clients such as `peers`
	Fingerprint string
	Group       string        // default "239.255.0.1:9000"
	Interval    time.Duration // default ~2s, jitter applied internally
	TTL         time.Duration // default ~3x Interval or more
	Announce    bool          // false for `peers`/`send`: listen and query only
}

// Service is a running discovery instance.
type Service struct{ /* unexported */ }

// Start opens the sockets and launches the announcer, listener and sweeper.
// All goroutines stop when ctx is cancelled or Stop is called.
func Start(ctx context.Context, cfg Config) (*Service, error)

// Stop sends BYE (if announcing), closes sockets and waits for goroutines.
func (s *Service) Stop() error

// Peers returns a snapshot of the live peer table.
func (s *Service) Peers() []Peer

// Query sends a QUERY so listeners answer immediately instead of waiting for their next announce.
func (s *Service) Query() error

// Collect queries, waits for the given duration (or ctx cancellation), then returns the snapshot.
// Convenience used by `peers` and by `send` when resolving a name.
func (s *Service) Collect(ctx context.Context, wait time.Duration) ([]Peer, error)

// ---- Resolver (resolve.go) ----

// AmbiguousError lists every candidate that matched.
type AmbiguousError struct {
	Query      string
	Candidates []Peer
}

func (e *AmbiguousError) Error() string

var ErrNotFound error

// Resolve maps a user-supplied target to a dialable "host:port".
// Order: exact name, then device-ID prefix, then literal ip:port passthrough.
func Resolve(target string, peers []Peer) (string, error)
```

## Tests this layout makes possible

- Codec round-trip and fuzz (`packet_test.go`)
- Table with a fake clock: add, refresh, expire, BYE (`table_test.go`)
- Resolver: exact name, prefix, ambiguous, `ip:port` passthrough (`resolve_test.go`)
- Manual: two machines over Ethernet and Wi-Fi, with `listen` and `peers` on the same host
