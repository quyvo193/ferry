# `internal/discovery`: how the pieces fit together

Discovery has three layers: a wire format, I/O components, and a small public
API that ties them together. `discovery.go` owns the public API and creates
everything else.

## 1. The data types

**`packet.go`: the wire format.** It has no I/O.

- `Packet{Kind, DeviceID, Name, TCPPort, Fingerprint}` is the message.
- `Kind` is `KindAnnounce` ("I'm here"), `KindQuery` ("who's out there?") or
  `KindBye` ("I'm leaving").
- `Encode()` validates the packet and produces bytes: magic `FRRY`, version,
  kind, then length-prefixed strings and a big-endian port.
- `Decode()` does the reverse and is strict. It rejects a bad magic, bad
  version, bad kind, trailing bytes, control characters, an empty ID and
  anything over 512 bytes. This matters because anyone on the LAN can send you
  UDP.

**`table.go`: the peer table.** A thread-safe map from `DeviceID` to `Peer`.

- `Upsert` stamps `LastSeen`, `Remove` deletes, and `Sweep` deletes expired
  peers and returns them.
- `Snapshot` returns a sorted copy and filters out expired peers even if
  `Sweep` has not run yet.
- The `Clock` parameter exists so tests can fake time.

## 2. The I/O components

**`interfaces.go`: which network interfaces to use.** `usableInterfaces` is a
pure filter: up, multicast-capable, not loopback or point-to-point, and with a
non-link-local IPv4 address. `systemInterfaces` applies it to the real machine.
Both the sender and the listener use it.

**`announce.go`: the sending side, in two structs.**

- `sender` owns a UDP socket and a template `Packet` holding this device's
  identity.
  - `send(kind)` copies the template, sets the kind, encodes it, and writes it
    once per usable interface. It succeeds if at least one write worked.
  - A mutex serialises calls, because `SetMulticastInterface` mutates socket
    state.
- `announcer` drives the sender on a schedule.
  - `run` loops on a `select` with three cases: the jittered timer fires,
    `a.now` fires (see "announceNow" below), or the context is cancelled.
  - On cancel it sends BYE and exits.

**`listen.go`: the receiving side.**

- `newListener` joins the multicast group on every usable interface.
- `run` loops: read a datagram, `Decode` it (drop it if invalid), then call
  `handle`.
- `handle` ignores packets from our own device ID, then switches on the kind:
  - ANNOUNCE: `table.Upsert`, skipped if the port is 0.
  - QUERY: call `announceNow()` if it is not nil.
  - BYE: `table.Remove`.
- `handle` touches no sockets, which is why the tests can call it directly.

## 3. The public API

**`discovery.go`**

- `Config` holds the identity plus options. `Announce` is true for `listen` and
  false for `peers` and `send`.
- `Start` applies defaults, validates the config, and wires the pieces together:
  1. Create the `Table`.
  2. Create the `sender`.
  3. If `Announce` is set, create an `announcer` and take its `announceNow`
     method as a callback.
  4. Create the `listener`, handing it the table and that callback, which is
     nil for query-only clients.
  5. Start three goroutines under one `WaitGroup` and one cancellable context:
     `listener.run`, `announcer.run` (only if announcing) and `Service.sweep`,
     which calls `table.Sweep()` every interval.
- `Service` exposes `Peers()` (a table snapshot), `Query()` (sends a QUERY),
  `Collect(ctx, wait)` (query, wait, then snapshot) and `Stop()`. `Stop`
  cancels the context, waits for the goroutines and closes the socket. A
  `sync.Once` makes it safe to call twice.

**`resolve.go`** is separate from the machinery above. `Resolve(target, peers)`
turns what the user typed into an `ip:port`. A literal `ip:port` passes
straight through. Otherwise it tries a case-insensitive name match, then a
device-ID prefix match. More than one match gives an `AmbiguousError`, and no
match gives `ErrNotFound`.

## announceNow: the link between listener and announcer

A freshly started `ferry peers` would otherwise wait up to a full interval to
see anyone. So it sends a QUERY, and every listening peer announces
immediately in response.

- `Start` passes `ann.announceNow` to `newListener`. It stays nil when
  `Announce` is false, so query-only clients have nothing to trigger.
- `listener.handle` calls it on a QUERY packet. A packet from our own device ID
  is dropped earlier, so our own query never triggers it.
- `announcer.announceNow` does a non-blocking send on `a.now`, a channel with
  capacity 1. `run` has a `case <-a.now:` branch that calls `announce()`.
- The non-blocking send matters: it is called from the listener's receive loop,
  so it must never stall packet reading. If one trigger is already pending, new
  ones are dropped, so a burst of QUERYs collapses into one extra announce.
- A trigger does not reset the periodic timer, so two announces can land close
  together. That is harmless.

## How data flows

**Machine A runs `ferry listen`:**

```
announcer.run -timer-> sender.send(ANNOUNCE) -UDP multicast-> (the LAN)
```

**Machine B runs `ferry peers`:**

```
Collect -> sender.send(QUERY) -> (the LAN)
(the LAN) -> A's listener.run -> Decode -> handle(QUERY) -> announceNow() -> A's announcer sends ANNOUNCE now
(the LAN) -> B's listener.run -> Decode -> handle(ANNOUNCE) -> table.Upsert
Collect waits, then returns table.Snapshot()
```

**Expiry:**

- A peer that is killed is removed by `sweep` after the TTL, which is
  3 x interval.
- A peer that exits cleanly sends BYE, so `handle(BYE)` removes it at once.

**`ferry send alice file`:** `Resolve("alice", peers)` gives an `ip:port`, and
the TCP transfer takes over from there.

The listener does not know about the announcer, and the announcer does not know
about the listener. Only the callback links them, and `Start` is the only place
that wires it up.
