package transfer

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quyvo193/ferry/internal/protocol"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

func startReceiver(t *testing.T, r *Receiver) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.Serve(ln) }()
	t.Cleanup(func() {
		ln.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return ln.Addr().String()
}

func writeRandom(t *testing.T, path string, size int) []byte {
	t.Helper()
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

// waitForEmptyDir polls because the receiver cleans up its .part file after it
// has already told the sender about the failure.
func waitForEmptyDir(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("dir still has %d entries (first: %s), want 0", len(entries), entries[0].Name())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dialReceiver connects a hand-driven fake sender to a running receiver.
func dialReceiver(t *testing.T, addr string) (net.Conn, peer) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { conn.Close() })
	return conn, peer{protocol.NewReader(conn), protocol.NewWriter(conn)}
}

// offerAndAccept plays a sender through HELLO, OFFER and ACCEPT.
func offerAndAccept(t *testing.T, p peer, e protocol.Entry) {
	t.Helper()
	handshake(t, p, helloA)
	payload, err := protocol.Offer{Entries: []protocol.Entry{e}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, p, protocol.TypeOffer, payload)
	if typ, _ := recv(t, p); typ != protocol.TypeAccept {
		t.Fatalf("reply type = %d, want accept", typ)
	}
}

// corruptingProxy relays one connection to target, flipping the byte at
// position at of the client-to-server stream.
func corruptingProxy(t *testing.T, target string, at int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		defer client.Close()
		server, err := net.Dial("tcp", target)
		if err != nil {
			return
		}
		defer server.Close()

		go io.Copy(client, server)

		buf := make([]byte, 32<<10)
		pos := 0
		for {
			n, err := client.Read(buf)
			if at >= pos && at < pos+n {
				buf[at-pos] ^= 0xff
			}
			pos += n
			if n > 0 {
				if _, werr := server.Write(buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				if cw, ok := server.(*net.TCPConn); ok {
					cw.CloseWrite()
				}
				// Let the server's reply drain to the client before closing.
				time.Sleep(200 * time.Millisecond)
				return
			}
		}
	}()
	return ln.Addr().String()
}

func TestLoopback(t *testing.T) {
	tests := []struct {
		name string
		file string
		size int
	}{
		{"10MiB", "random.bin", 10 << 20},
		{"one chunk exactly", "chunk.bin", protocol.MaxChunkSize},
		{"one byte over a chunk", "chunk1.bin", protocol.MaxChunkSize + 1},
		{"small", "small.bin", 1000},
		{"zero bytes", "empty.txt", 0},
		{"spaces", "my file (1).txt", 4096},
		{"unicode", "ảnh chụp 日本語.png", 4096},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srcDir, dstDir := t.TempDir(), t.TempDir()
			src := filepath.Join(srcDir, tt.file)
			data := writeRandom(t, src, tt.size)

			addr := startReceiver(t, &Receiver{Dir: dstDir})
			if err := (&Sender{}).Send(addr, src); err != nil {
				t.Fatalf("Send: %v", err)
			}

			got, err := os.ReadFile(filepath.Join(dstDir, tt.file))
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(got) != sha256.Sum256(data) {
				t.Fatalf("hash mismatch: got %d bytes, want %d", len(got), len(data))
			}

			entries, err := os.ReadDir(dstDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Fatalf("dst dir has %d entries, want 1", len(entries))
			}
		})
	}
}

func TestLoopbackDiscard(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	src := filepath.Join(srcDir, "random.bin")
	writeRandom(t, src, 1<<20)

	addr := startReceiver(t, &Receiver{Dir: dstDir, Discard: true})
	if err := (&Sender{}).Send(addr, src); err != nil {
		t.Fatalf("Send: %v", err)
	}

	entries, err := os.ReadDir(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("discard wrote %d entries", len(entries))
	}
}

func TestLoopbackDoesNotOverwrite(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	src := filepath.Join(srcDir, "a.txt")
	writeRandom(t, src, 4096)

	existing := []byte("keep me")
	dst := filepath.Join(dstDir, "a.txt")
	if err := os.WriteFile(dst, existing, 0o644); err != nil {
		t.Fatal(err)
	}

	addr := startReceiver(t, &Receiver{Dir: dstDir})
	_ = (&Sender{}).Send(addr, src)

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, existing) {
		t.Fatal("existing file was overwritten")
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part left behind: %v", err)
	}
}

func TestExistingFileIsRejectedBeforeAccept(t *testing.T) {
	for _, tc := range []struct{ existing, wantMsg string }{
		{"a.txt", `"a.txt" already exists`},
		{"a.txt.part", `"a.txt" is already being received`},
	} {
		existing := tc.existing
		t.Run(existing, func(t *testing.T) {
			srcDir, dstDir := t.TempDir(), t.TempDir()
			src := filepath.Join(srcDir, "a.txt")
			writeRandom(t, src, 4096)
			if err := os.WriteFile(filepath.Join(dstDir, existing), []byte("keep me"), 0o644); err != nil {
				t.Fatal(err)
			}

			addr := startReceiver(t, &Receiver{Dir: dstDir})
			err := (&Sender{}).Send(addr, src)

			var rej *RejectedError
			if !errors.As(err, &rej) {
				t.Fatalf("Send err = %v, want *RejectedError", err)
			}
			if rej.Code != protocol.RejectExists {
				t.Errorf("reject code = %d, want %d", rej.Code, protocol.RejectExists)
			}
			if rej.Message != tc.wantMsg {
				t.Errorf("reject message = %q, want %q", rej.Message, tc.wantMsg)
			}
			if strings.Contains(rej.Message, dstDir) {
				t.Errorf("reject message leaks receiver dir: %q", rej.Message)
			}
		})
	}
}

func TestDiscardSkipsConflictCheck(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	src := filepath.Join(srcDir, "a.txt")
	writeRandom(t, src, 4096)
	if err := os.WriteFile(filepath.Join(dstDir, "a.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	addr := startReceiver(t, &Receiver{Dir: dstDir, Discard: true})
	if err := (&Sender{}).Send(addr, src); err != nil {
		t.Fatalf("Send: %v", err)
	}
}

func TestLoopbackCorruptedByteLeavesNoFile(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	src := filepath.Join(srcDir, "c.bin")
	writeRandom(t, src, 300_000)

	recvAddr := startReceiver(t, &Receiver{Dir: dstDir})
	// Stream layout: HELLO, OFFER, then one DATA frame; byte 100000 is inside it.
	addr := corruptingProxy(t, recvAddr, 100_000)

	err := (&Sender{}).Send(addr, src)
	var re *protocol.RemoteError
	if !errors.As(err, &re) || re.Code != protocol.ErrCodeHashMismatch {
		t.Fatalf("Send err = %v, want a remote hash-mismatch error", err)
	}
	waitForEmptyDir(t, dstDir)
}

func TestReceiverRejectsBadOffer(t *testing.T) {
	dstDir := t.TempDir()
	addr := startReceiver(t, &Receiver{Dir: dstDir})

	_, p := dialReceiver(t, addr)
	handshake(t, p, helloA)
	payload, err := protocol.Offer{Entries: []protocol.Entry{
		{Path: "../escape", Kind: protocol.KindFile, Size: 1, Mode: 0o644},
	}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, p, protocol.TypeOffer, payload)

	typ, reply := recv(t, p)
	if typ != protocol.TypeReject {
		t.Fatalf("reply type = %d, want reject", typ)
	}
	rej, err := protocol.UnmarshalReject(reply)
	if err != nil {
		t.Fatal(err)
	}
	if rej.Code != protocol.RejectBadOffer {
		t.Errorf("reject code = %d, want %d", rej.Code, protocol.RejectBadOffer)
	}
	waitForEmptyDir(t, dstDir)
	if _, err := os.Stat(filepath.Join(filepath.Dir(dstDir), "escape")); err == nil {
		t.Error("receiver wrote outside its directory")
	}
}

func TestReceiverSenderDisconnectsMidFile(t *testing.T) {
	dstDir := t.TempDir()
	addr := startReceiver(t, &Receiver{Dir: dstDir})

	conn, p := dialReceiver(t, addr)
	offerAndAccept(t, p, protocol.Entry{Path: "cut.bin", Kind: protocol.KindFile, Size: 1000, Mode: 0o644})

	payload, err := protocol.Data{FileIndex: 0, Offset: 0, Bytes: make([]byte, 400)}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, p, protocol.TypeData, payload)
	conn.Close()

	waitForEmptyDir(t, dstDir)
}

func TestReceiverRequiresTransferComplete(t *testing.T) {
	dstDir := t.TempDir()
	addr := startReceiver(t, &Receiver{Dir: dstDir})

	data := randomBytes(t, 500)
	conn, p := dialReceiver(t, addr)
	offerAndAccept(t, p, protocol.Entry{Path: "full.bin", Kind: protocol.KindFile, Size: uint64(len(data)), Mode: 0o644})

	d := dataFrame(t, 0, 0, data)
	send(t, p, d.typ, d.payload)
	done := validDone(t, 0, data)
	send(t, p, done.typ, done.payload)
	// The file is complete and verified, but the sender never says the whole
	// transfer is complete.
	conn.Close()

	waitForEmptyDir(t, dstDir)
}

func TestReceiverRejectsWrongFinalDone(t *testing.T) {
	dstDir := t.TempDir()
	addr := startReceiver(t, &Receiver{Dir: dstDir})

	data := randomBytes(t, 500)
	conn, p := dialReceiver(t, addr)
	offerAndAccept(t, p, protocol.Entry{Path: "full.bin", Kind: protocol.KindFile, Size: uint64(len(data)), Mode: 0o644})

	d := dataFrame(t, 0, 0, data)
	send(t, p, d.typ, d.payload)
	done := validDone(t, 0, data)
	send(t, p, done.typ, done.payload)
	// Instead of the transfer-complete marker, repeat the file's own DONE.
	send(t, p, done.typ, done.payload)
	conn.Close()

	waitForEmptyDir(t, dstDir)
}

func TestSendRejectsDirectory(t *testing.T) {
	if err := (&Sender{}).Send("127.0.0.1:1", t.TempDir()); err == nil {
		t.Fatal("Send accepted a directory")
	}
}

// The sender has already sent everything, including the completion marker, by
// the time the receiver notices the bad hash. Closing with that marker unread
// can make the OS reset the connection and drop the ERROR frame in flight.
func TestReceiverReportsHashMismatchEvenWithUnreadData(t *testing.T) {
	dstDir := t.TempDir()
	addr := startReceiver(t, &Receiver{Dir: dstDir})

	data := randomBytes(t, 500)
	_, p := dialReceiver(t, addr)
	offerAndAccept(t, p, protocol.Entry{Path: "bad.bin", Kind: protocol.KindFile, Size: uint64(len(data)), Mode: 0o644})

	bad := slices.Clone(data)
	bad[0] ^= 0xff
	d := dataFrame(t, 0, 0, bad)
	send(t, p, d.typ, d.payload)
	done := validDone(t, 0, data) // digest of the original, not of what we sent
	send(t, p, done.typ, done.payload)
	// Let the receiver notice the mismatch and close before the marker arrives.
	time.Sleep(100 * time.Millisecond)
	complete := doneFrame(t, protocol.Done{FileIndex: protocol.TransferComplete, HashAlg: protocol.HashSHA256})
	p.w.Write(complete.typ, complete.payload) // may fail: the peer is already gone
	p.w.Flush()

	typ, payload := recv(t, p)
	if typ != protocol.TypeError {
		t.Fatalf("reply type = %d, want error", typ)
	}
	em, err := protocol.UnmarshalErrorMsg(payload)
	if err != nil {
		t.Fatal(err)
	}
	if em.Code != protocol.ErrCodeHashMismatch {
		t.Errorf("error code = %d, want %d", em.Code, protocol.ErrCodeHashMismatch)
	}
	waitForEmptyDir(t, dstDir)
}
