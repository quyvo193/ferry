package transfer

import (
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/quyvo193/ferry/internal/protocol"
)

var (
	helloA = protocol.Hello{Version: protocol.Version, DeviceID: "aaa", Name: "alice"}
	helloB = protocol.Hello{Version: protocol.Version, DeviceID: "bbb", Name: "bob"}

	goodEntry = protocol.Entry{Path: "a.txt", Kind: protocol.KindFile, Size: 42, Mode: 0o644}
)

// tcpPair returns both ends of a real loopback TCP connection. net.Pipe is
// unbuffered, so two peers that both write first (HELLO) would deadlock on it.
// A deadline keeps a broken test from hanging forever.
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	type accepted struct {
		c   net.Conn
		err error
	}
	ch := make(chan accepted, 1)
	go func() {
		c, err := ln.Accept()
		ch <- accepted{c, err}
	}()

	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	acc := <-ch
	if acc.err != nil {
		a.Close()
		t.Fatal(acc.err)
	}
	b := acc.c

	deadline := time.Now().Add(5 * time.Second)
	a.SetDeadline(deadline)
	b.SetDeadline(deadline)
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

type peer struct {
	r *protocol.Reader
	w *protocol.Writer
}

func peerPair(t *testing.T) (peer, peer) {
	t.Helper()
	a, b := tcpPair(t)
	return peer{protocol.NewReader(a), protocol.NewWriter(a)},
		peer{protocol.NewReader(b), protocol.NewWriter(b)}
}

type negResult struct {
	acc protocol.Accept
	err error
}

type ansResult struct {
	offer protocol.Offer
	err   error
}

func goNegotiate(p peer, local protocol.Hello, entries []protocol.Entry) <-chan negResult {
	ch := make(chan negResult, 1)
	go func() {
		acc, err := negotiate(p.r, p.w, local, entries)
		ch <- negResult{acc, err}
	}()
	return ch
}

func goAnswer(p peer, local protocol.Hello) <-chan ansResult {
	return goAnswerVet(p, local, nil)
}

func goAnswerVet(p peer, local protocol.Hello, vet func(protocol.Offer) (uint16, error)) <-chan ansResult {
	ch := make(chan ansResult, 1)
	go func() {
		offer, err := answerOffer(p.r, p.w, local, vet)
		ch <- ansResult{offer, err}
	}()
	return ch
}

func send(t *testing.T, p peer, typ protocol.MsgType, payload []byte) {
	t.Helper()
	if err := p.w.Write(typ, payload); err != nil {
		t.Fatal(err)
	}
	if err := p.w.Flush(); err != nil {
		t.Fatal(err)
	}
}

// recv reads one frame and copies the payload, since the Reader reuses its buffer.
func recv(t *testing.T, p peer) (protocol.MsgType, []byte) {
	t.Helper()
	typ, payload, err := p.r.Read()
	if err != nil {
		t.Fatal(err)
	}
	return typ, slices.Clone(payload)
}

func handshake(t *testing.T, p peer, local protocol.Hello) {
	t.Helper()
	if _, err := protocol.Handshake(p.r, p.w, local); err != nil {
		t.Fatalf("raw peer handshake: %v", err)
	}
}

func TestNegotiateAnswerOfferHappyPath(t *testing.T) {
	s, r := peerPair(t)
	entries := []protocol.Entry{goodEntry}

	neg := goNegotiate(s, helloA, entries)
	ans := goAnswer(r, helloB)

	n, a := <-neg, <-ans
	if n.err != nil || a.err != nil {
		t.Fatalf("negotiate=%v answerOffer=%v", n.err, a.err)
	}
	if !slices.Equal(a.offer.Entries, entries) {
		t.Errorf("receiver got %+v, want %+v", a.offer.Entries, entries)
	}
	if !slices.Equal(n.acc.Offsets, []uint64{0}) {
		t.Errorf("offsets = %v, want [0]", n.acc.Offsets)
	}
}

func TestBadOfferIsRejected(t *testing.T) {
	tests := []struct {
		name    string
		entries []protocol.Entry
	}{
		{"two files", []protocol.Entry{goodEntry, {Path: "b.txt", Kind: protocol.KindFile, Mode: 0o644}}},
		{"directory", []protocol.Entry{{Path: "d", Kind: protocol.KindDir, Mode: 0o755}}},
		{"parent traversal", []protocol.Entry{{Path: "../x", Kind: protocol.KindFile, Mode: 0o644}}},
		{"nested path", []protocol.Entry{{Path: "a/b.txt", Kind: protocol.KindFile, Mode: 0o644}}},
		{"huge size", []protocol.Entry{{Path: "big", Kind: protocol.KindFile, Size: math.MaxUint64, Mode: 0o644}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := peerPair(t)
			neg := goNegotiate(s, helloA, tt.entries)
			ans := goAnswer(r, helloB)

			n, a := <-neg, <-ans

			var rej *RejectedError
			if !errors.As(n.err, &rej) {
				t.Fatalf("negotiate err = %v, want *RejectedError", n.err)
			}
			if rej.Code != protocol.RejectBadOffer {
				t.Errorf("reject code = %d, want %d", rej.Code, protocol.RejectBadOffer)
			}
			if rej.Message == "" {
				t.Error("reject message is empty")
			}
			if a.err == nil {
				t.Error("answerOffer returned nil error for a bad offer")
			}
		})
	}
}

func TestAnswerOfferMalformedOffer(t *testing.T) {
	s, r := peerPair(t)
	ans := goAnswer(r, helloB)

	handshake(t, s, helloA)
	send(t, s, protocol.TypeOffer, []byte{0xff, 0xff})

	typ, payload := recv(t, s)
	if typ != protocol.TypeReject {
		t.Fatalf("reply type = %d, want reject", typ)
	}
	rej, err := protocol.UnmarshalReject(payload)
	if err != nil {
		t.Fatal(err)
	}
	if rej.Code != protocol.RejectBadOffer || rej.Message != "malformed offer" {
		t.Errorf("reject = %+v, want bad_offer / %q", rej, "malformed offer")
	}
	if a := <-ans; a.err == nil {
		t.Error("answerOffer returned nil error for a malformed offer")
	}
}

func TestAnswerOfferPeerError(t *testing.T) {
	s, r := peerPair(t)
	ans := goAnswer(r, helloB)

	handshake(t, s, helloA)
	payload, err := protocol.ErrorMsg{Code: protocol.ErrCodeIO, Message: "disk on fire"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, protocol.TypeError, payload)

	var re *protocol.RemoteError
	a := <-ans
	if !errors.As(a.err, &re) {
		t.Fatalf("err = %v, want *protocol.RemoteError", a.err)
	}
	if re.Code != protocol.ErrCodeIO || re.Message != "disk on fire" {
		t.Errorf("remote error = %+v", re)
	}
}

func TestAnswerOfferWrongMessageType(t *testing.T) {
	s, r := peerPair(t)
	ans := goAnswer(r, helloB)

	handshake(t, s, helloA)
	send(t, s, protocol.TypeAccept, []byte{0, 0})

	if a := <-ans; !errors.Is(a.err, protocol.ErrUnexpectedMessage) {
		t.Fatalf("err = %v, want ErrUnexpectedMessage", a.err)
	}
}

// readOffer plays the receiver's side up to the point where it has the offer.
func readOffer(t *testing.T, p peer) {
	t.Helper()
	handshake(t, p, helloB)
	if typ, _ := recv(t, p); typ != protocol.TypeOffer {
		t.Fatalf("got type %d, want offer", typ)
	}
}

func TestNegotiateDeclined(t *testing.T) {
	s, r := peerPair(t)
	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})

	readOffer(t, r)
	payload, err := protocol.Reject{Code: protocol.RejectDeclined, Message: "no thanks"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, r, protocol.TypeReject, payload)

	var rej *RejectedError
	n := <-neg
	if !errors.As(n.err, &rej) {
		t.Fatalf("err = %v, want *RejectedError", n.err)
	}
	if rej.Code != protocol.RejectDeclined || rej.Message != "no thanks" {
		t.Errorf("rejected = %+v", rej)
	}
}

func TestNegotiatePeerError(t *testing.T) {
	s, r := peerPair(t)
	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})

	readOffer(t, r)
	payload, err := protocol.ErrorMsg{Code: protocol.ErrCodeProtocol, Message: "nope"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, r, protocol.TypeError, payload)

	var re *protocol.RemoteError
	if n := <-neg; !errors.As(n.err, &re) || re.Code != protocol.ErrCodeProtocol {
		t.Fatalf("err = %v, want *protocol.RemoteError with ErrCodeProtocol", n.err)
	}
}

func TestNegotiateWrongOffsetCount(t *testing.T) {
	s, r := peerPair(t)
	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})

	readOffer(t, r)
	payload, err := protocol.Accept{Offsets: []uint64{0, 0}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	send(t, r, protocol.TypeAccept, payload)

	if n := <-neg; n.err == nil {
		t.Fatal("negotiate accepted 2 offsets for 1 entry")
	}
}

func TestNegotiateUnexpectedReply(t *testing.T) {
	s, r := peerPair(t)
	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})

	readOffer(t, r)
	send(t, r, protocol.TypeOffer, nil)

	if n := <-neg; !errors.Is(n.err, protocol.ErrUnexpectedMessage) {
		t.Fatalf("err = %v, want ErrUnexpectedMessage", n.err)
	}
}

func TestNegotiateVersionMismatch(t *testing.T) {
	s, r := peerPair(t)
	old := helloB
	old.Version = protocol.Version + 1

	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})
	ans := goAnswer(r, old)

	n, a := <-neg, <-ans
	if !errors.Is(n.err, protocol.ErrVersionMismatch) {
		t.Errorf("negotiate err = %v, want ErrVersionMismatch", n.err)
	}
	if !errors.Is(a.err, protocol.ErrVersionMismatch) {
		t.Errorf("answerOffer err = %v, want ErrVersionMismatch", a.err)
	}
}

func TestCheckOffer(t *testing.T) {
	file := func(path string) protocol.Entry {
		return protocol.Entry{Path: path, Kind: protocol.KindFile, Size: 1, Mode: 0o644}
	}
	tests := []struct {
		name    string
		offer   protocol.Offer
		wantErr error // nil means must succeed; errAny means any error
	}{
		{"valid", protocol.Offer{Entries: []protocol.Entry{file("a.txt")}}, nil},
		{"empty file", protocol.Offer{Entries: []protocol.Entry{{Path: "e", Kind: protocol.KindFile}}}, nil},
		{"max size", protocol.Offer{Entries: []protocol.Entry{{Path: "m", Kind: protocol.KindFile, Size: math.MaxInt64}}}, nil},
		{"no entries", protocol.Offer{}, errAny},
		{"two entries", protocol.Offer{Entries: []protocol.Entry{file("a"), file("b")}}, errAny},
		{"directory", protocol.Offer{Entries: []protocol.Entry{{Path: "d", Kind: protocol.KindDir}}}, errAny},
		{"empty name", protocol.Offer{Entries: []protocol.Entry{file("")}}, ErrInvalidName},
		{"dot", protocol.Offer{Entries: []protocol.Entry{file(".")}}, ErrInvalidName},
		{"dotdot", protocol.Offer{Entries: []protocol.Entry{file("..")}}, ErrInvalidName},
		{"parent traversal", protocol.Offer{Entries: []protocol.Entry{file("../x")}}, ErrInvalidName},
		{"absolute", protocol.Offer{Entries: []protocol.Entry{file("/etc/passwd")}}, ErrInvalidName},
		{"slash", protocol.Offer{Entries: []protocol.Entry{file("a/b")}}, ErrInvalidName},
		{"backslash", protocol.Offer{Entries: []protocol.Entry{file(`a\b`)}}, ErrInvalidName},
		{"invalid utf8", protocol.Offer{Entries: []protocol.Entry{file("a\xffb")}}, ErrInvalidName},
		{"size over int64", protocol.Offer{Entries: []protocol.Entry{{Path: "big", Kind: protocol.KindFile, Size: math.MaxInt64 + 1}}}, ErrInvalidSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkOffer(tt.offer)
			switch {
			case tt.wantErr == nil && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr == errAny && err == nil:
				t.Error("expected an error, got nil")
			case tt.wantErr != nil && tt.wantErr != errAny && !errors.Is(err, tt.wantErr):
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

var errAny = errors.New("any error")

func TestEntryFromInfo(t *testing.T) {
	dir := t.TempDir()

	path := filepath.Join(dir, "f.bin")
	if err := os.WriteFile(path, make([]byte, 1234), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil { // defeat the umask
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	e, err := entryFromInfo(fi)
	if err != nil {
		t.Fatal(err)
	}
	wantMode := uint32(0o640)
	if runtime.GOOS == "windows" {
		wantMode = uint32(fi.Mode().Perm()) // Windows reports synthetic bits
	}
	want := protocol.Entry{Path: "f.bin", Kind: protocol.KindFile, Size: 1234, Mode: wantMode}
	if e != want {
		t.Errorf("entry = %+v, want %+v", e, want)
	}

	t.Run("directory", func(t *testing.T) {
		fi, err := os.Lstat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entryFromInfo(fi); err == nil {
			t.Error("directory was accepted")
		}
	})

	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(path, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		fi, err := os.Lstat(link) // Lstat: describe the link itself
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entryFromInfo(fi); err == nil {
			t.Error("symlink was accepted")
		}
	})
}

func TestAnswerOfferVetRejects(t *testing.T) {
	s, r := peerPair(t)
	vet := func(protocol.Offer) (uint16, error) {
		return protocol.RejectExists, errors.New("already exists")
	}

	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})
	ans := goAnswerVet(r, helloB, vet)

	n, a := <-neg, <-ans

	var rej *RejectedError
	if !errors.As(n.err, &rej) {
		t.Fatalf("negotiate err = %v, want *RejectedError", n.err)
	}
	if rej.Code != protocol.RejectExists || rej.Message != "already exists" {
		t.Errorf("reject = %+v, want code %d and message %q", rej, protocol.RejectExists, "already exists")
	}
	if a.err == nil {
		t.Error("answerOffer returned nil error after vet rejected")
	}
}

func TestAnswerOfferVetAccepts(t *testing.T) {
	s, r := peerPair(t)
	called := false
	vet := func(o protocol.Offer) (uint16, error) {
		called = true
		return 0, nil
	}

	neg := goNegotiate(s, helloA, []protocol.Entry{goodEntry})
	ans := goAnswerVet(r, helloB, vet)

	n, a := <-neg, <-ans
	if n.err != nil || a.err != nil {
		t.Fatalf("negotiate=%v answerOffer=%v", n.err, a.err)
	}
	if !called {
		t.Error("vet was not called")
	}
}
