# Discovery design notes (M3)

Plan: `docs/plan/04-m3-discovery.md`. This file records *why* discovery looks the way it does:
decisions, trade-offs and platform findings. For *how the pieces fit together* (types, goroutines,
data flow), read `ARCHITECTURE.md`. For the exported API, read the doc comments in the code.

## Comparison with CHAT

CHAT keeps everything in `package main`, and `startDiscovery` is a method on `p2pNode`. Ferry splits
discovery into a library package (`internal/discovery`) and thin CLI commands (`cmd/ferry`). The
differences that shaped the design:

- **A packet kind.** CHAT's JSON message has none. Ferry needs ANNOUNCE, QUERY and BYE so `peers` can
  send a QUERY and listeners answer immediately.
- **No persistent peer connections.** CHAT's "connect if my ID is lower" logic doesn't belong in
  Ferry, so the listener only parses packets, drops its own ID and malformed packets, answers
  QUERYs and updates the table.
- **A clean shutdown.** The announcer takes a `context.Context` and sends BYE on exit. CHAT's loop
  never exits.
- **A peer table instead of connections.** CHAT's `peer` and `node` types carry a `net.Conn`, which
  discovery doesn't need. Ferry's table holds only the address, name and `LastSeen`.
- **Exported types.** Anything the CLI needs is exported, and nothing hangs off a "node" that also
  owns the TCP side.

## Decisions

- **Shared port.** `peers` and `listen` can run on the same machine, so both must bind the discovery
  port. That needs address reuse (`SO_REUSEADDR` / `SO_REUSEPORT`), which differs on macOS, Linux and
  Windows. `ListenMulticastUDP` sets it, so stdlib is enough for the socket. `golang.org/x/net/ipv4`
  is needed only for choosing the outgoing interface (see below).
- **All suitable interfaces**, not just the default one: skip down, loopback and point-to-point
  interfaces.
- **Peer address from the packet's source IP**, never a self-reported IP. Only the TCP port is taken
  from the packet.
- **Discovery is unauthenticated.** Treat it as a hint. M4's TLS pinning is the real check.
- **The device ID comes from `identity`.** Discovery never generates its own. It is a random
  persisted placeholder now and changes in M4 to an ID derived from the cert fingerprint.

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
