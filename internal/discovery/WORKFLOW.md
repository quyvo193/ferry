# Discovery workflow

Order of work for M3. Hours come from `docs/plan/04-m3-discovery.md`; the order follows the dependency chain.
How the pieces fit together: `ARCHITECTURE.md`. Why they look this way: `DESIGN.md`.

Nothing outside discovery has to be finished first. Discovery only produces an address string, and
`transfer.Sender.Send(addr, path)` already takes one. M2 and M4 don't block it.

## 0. Prep (~1 h)
1. Read the two ⭐ items: the Syncthing Local Discovery v4 spec and the LocalSend protocol.
2. Skim the `net.ListenMulticastUDP` doc comment, which says when to use `x/net/ipv4` instead.

## 1. Spike (throwaway, ~1.5–3 h)
1. Write a scratch program (outside `internal/`) that sends and receives one multicast packet.
2. Test two things:
   - **Two real machines.** Try Wi-Fi and Ethernet, and note what breaks.
   - **`listen` and `peers` on the same host.** Check that both can bind the port on macOS, Linux and Windows.
3. Decide whether stdlib is enough or you need `golang.org/x/net/ipv4`. Only add the dependency if the spike hits a real problem.
4. Delete the spike code.

## 2. Supporting stubs (~1 h)
1. `internal/identity`: add a placeholder `LoadOrCreateID()` that generates a random ID once and persists it. M4 replaces it with an ID derived from the cert fingerprint.
2. `internal/config`: add the device name (`os.Hostname()`, overridable with `--name`).

## 3. Pure logic, no sockets (~3 h)
Do these first because they're easy to test.
1. **`packet.go`**: `Packet`, `Encode` and `Decode`, with the magic, version, kind, size cap and bounds checks.
   - Tests: round-trip, plus a fuzz target to prove garbage never panics.
2. **`table.go`**: `Table` with an injectable clock, `Upsert`, `Remove`, `Sweep` and `Snapshot`.
   - Tests: add, refresh, expire, BYE.
3. **`resolve.go`**: `Resolve` tries an exact name, then a device-ID prefix, then an `ip:port` passthrough, and returns `AmbiguousError` or `ErrNotFound` when needed.
   - Tests: all of those paths.

## 4. Networking (~3–4 h)
1. Delete the old CHAT code in `discovery.go`.
2. **`listen.go`** (the listener): parse each packet, drop your own device ID and malformed or oversized packets, take the peer address from the packet's source IP, answer a QUERY, and update the table.
3. **`announce.go`** (the announcer): send immediately, then every ~2 s with jitter, on all suitable interfaces (skip down, loopback and point-to-point ones). Send BYE on shutdown.
4. **`discovery.go`**: `Config`, `Start`, `Stop`, `Peers`, `Query`, `Collect`, plus the sweeper goroutine. Everything is driven by a `context.Context`.
5. Check it works: run two instances and watch peers appear and expire in the logs.

## 5. CLI glue (~3 h)
1. **`cmd/ferry/listen.go`**: call `discovery.Start` after `net.Listen`, and `Stop()` on Ctrl-C so BYE gets sent.
2. **`cmd/ferry/peers.go`**: add `--wait` (default 3 s), then start a query-only service, `Collect`, and print the table.
3. **`cmd/ferry/send.go`**: if the argument isn't a literal `ip:port`, run a short `Collect` and then `Resolve`.

## 6. Verify and document (~1.5 h)
1. Run `go test ./... -race` and `go vet`.
2. Manual checks:
   - Two machines see each other within ~3 s.
   - A killed peer expires after the TTL, and a Ctrl-C'd peer disappears immediately.
   - `ferry send "<name>" ./file` works end to end.
   - Behavior on a multicast-blocked network is noted.
3. Update `PROTOCOL.md` §9 and the README if needed, then tag `m3`.

## Habits to keep
- Commit after each step so a bad socket change is easy to roll back.
- Log received packets at debug level only.
- Run with `-race`, since the table is shared between goroutines.
