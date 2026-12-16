package protocol

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type hsResult struct {
	remote Hello
	err    error
}

// tcpPair returns both ends of a real loopback TCP connection. net.Pipe is
// unbuffered, so two peers that both write before reading would deadlock on
// it; TCP's socket buffers absorb the small HELLO, as in production.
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
	t.Cleanup(func() { a.Close(); acc.c.Close() })
	deadline := time.Now().Add(5 * time.Second)
	a.SetDeadline(deadline)
	acc.c.SetDeadline(deadline)
	return a, acc.c
}

// runHandshake runs Handshake on both ends at the same time.
func runHandshake(t *testing.T, a, b Hello) (hsResult, hsResult) {
	t.Helper()
	ca, cb := tcpPair(t)

	run := func(c net.Conn, local Hello) <-chan hsResult {
		ch := make(chan hsResult, 1)
		go func() {
			remote, err := Handshake(NewReader(c), NewWriter(c), local)
			ch <- hsResult{remote, err}
		}()
		return ch
	}
	chA, chB := run(ca, a), run(cb, b)
	return <-chA, <-chB
}

func TestHandshakeSuccess(t *testing.T) {
	a := Hello{Version: 1, DeviceID: "aaa", Name: "alice"}
	b := Hello{Version: 1, DeviceID: "bbb", Name: "bob"}

	ra, rb := runHandshake(t, a, b)
	if ra.err != nil || rb.err != nil {
		t.Fatalf("errors: a=%v b=%v", ra.err, rb.err)
	}
	if ra.remote != b {
		t.Errorf("a saw %+v, want %+v", ra.remote, b)
	}
	if rb.remote != a {
		t.Errorf("b saw %+v, want %+v", rb.remote, a)
	}
}

func TestHandshakeWrongFirstFrame(t *testing.T) {
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	ca.SetDeadline(time.Now().Add(5 * time.Second))
	cb.SetDeadline(time.Now().Add(5 * time.Second))

	// The peer ignores HELLO and sends an OFFER first. Drain our HELLO so
	// the unbuffered pipe does not block our side.
	go func() {
		w := NewWriter(cb)
		r := NewReader(cb)
		go r.Read()
		w.Write(TypeOffer, []byte("x"))
		w.Flush()
	}()

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if !errors.Is(err, ErrUnexpectedMessage) {
		t.Errorf("err = %v, want ErrUnexpectedMessage", err)
	}
}

func TestHandshakeGarbageHello(t *testing.T) {
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	ca.SetDeadline(time.Now().Add(5 * time.Second))
	cb.SetDeadline(time.Now().Add(5 * time.Second))

	go func() {
		w := NewWriter(cb)
		go NewReader(cb).Read()
		w.Write(TypeHello, []byte("not a hello"))
		w.Flush()
	}()

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if err == nil {
		t.Fatal("expected an error for a malformed HELLO")
	}
}

func TestHandshakePeerClosesWithoutHello(t *testing.T) {
	ca, cb := net.Pipe()
	defer ca.Close()
	ca.SetDeadline(time.Now().Add(5 * time.Second))

	go func() {
		io.Copy(io.Discard, cb) // swallow our HELLO
	}()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cb.Close()
	}()

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if err == nil {
		t.Fatal("expected an error when the peer closes without a HELLO")
	}
}

func TestHandshakeOverlongName(t *testing.T) {
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()

	big := make([]byte, 70000)
	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: string(big)})
	if !errors.Is(err, ErrStringTooLong) {
		t.Errorf("err = %v, want ErrStringTooLong", err)
	}
}

func TestHandshakeVersionMismatch(t *testing.T) {
	a := Hello{Version: 1, DeviceID: "aaa", Name: "alice"}
	b := Hello{Version: 2, DeviceID: "bbb", Name: "bob"}

	ra, rb := runHandshake(t, a, b)
	for name, r := range map[string]hsResult{"a": ra, "b": rb} {
		if !errors.Is(r.err, ErrVersionMismatch) {
			t.Errorf("%s: err = %v, want ErrVersionMismatch", name, r.err)
		}
	}
	// Both numbers must appear so a log line explains the failure.
	if ra.err != nil {
		msg := ra.err.Error()
		if !strings.Contains(msg, "1") || !strings.Contains(msg, "2") {
			t.Errorf("a: message lacks both versions: %v", ra.err)
		}
	}
}

func TestHandshakeWrongTypeMessage(t *testing.T) {
	ca, cb := tcpPair(t)
	go func() {
		w := NewWriter(cb)
		w.Write(TypeOffer, []byte("x"))
		w.Flush()
	}()
	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if !errors.Is(err, ErrUnexpectedMessage) {
		t.Fatalf("err = %v, want ErrUnexpectedMessage", err)
	}
	if !strings.Contains(err.Error(), "2") {
		t.Errorf("message does not mention the received type: %v", err)
	}
}

// sendHello writes a HELLO frame with the given version from a raw peer.
func sendHello(t *testing.T, w *Writer, version uint16) {
	t.Helper()
	p, err := Hello{Version: version, DeviceID: "peer", Name: "peer"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(TypeHello, p); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestHandshakeMismatchSendsErrorFrame(t *testing.T) {
	ca, cb := tcpPair(t)

	done := make(chan error, 1)
	go func() {
		_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
		done <- err
	}()

	// Raw peer speaking version 2: send HELLO, then read what we sent back.
	sendHello(t, NewWriter(cb), 2)
	r := NewReader(cb)

	typ, _, err := r.Read()
	if err != nil || typ != TypeHello {
		t.Fatalf("first frame = %d, %v; want HELLO", typ, err)
	}
	typ, payload, err := r.Read()
	if err != nil {
		t.Fatalf("reading ERROR frame: %v", err)
	}
	if typ != TypeError {
		t.Fatalf("second frame type = %d, want ERROR (%d)", typ, TypeError)
	}
	em, err := UnmarshalErrorMsg(payload)
	if err != nil {
		t.Fatal(err)
	}
	if em.Code != ErrCodeVersion {
		t.Errorf("code = %d, want %d", em.Code, ErrCodeVersion)
	}
	if !strings.Contains(em.Message, "1") || !strings.Contains(em.Message, "2") {
		t.Errorf("message lacks both versions: %q", em.Message)
	}
	if err := <-done; !errors.Is(err, ErrVersionMismatch) {
		t.Errorf("err = %v, want ErrVersionMismatch", err)
	}
}

// If the peer vanishes right after its HELLO, writing the ERROR frame may
// fail; the caller must still get ErrVersionMismatch, not a write error.
func TestHandshakeMismatchPeerGone(t *testing.T) {
	ca, cb := tcpPair(t)
	sendHello(t, NewWriter(cb), 2)
	cb.Close()
	time.Sleep(50 * time.Millisecond) // let the FIN/RST arrive

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if !errors.Is(err, ErrVersionMismatch) {
		t.Errorf("err = %v, want ErrVersionMismatch", err)
	}
}

func TestHandshakeRemoteError(t *testing.T) {
	ca, cb := tcpPair(t)
	go func() {
		p, _ := ErrorMsg{Code: ErrCodeVersion, Message: "go away"}.Marshal()
		w := NewWriter(cb)
		w.Write(TypeError, p)
		w.Flush()
	}()

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	var re *RemoteError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v, want *RemoteError", err)
	}
	if re.Code != ErrCodeVersion || re.Message != "go away" {
		t.Errorf("got %+v", re)
	}
	if errors.Is(err, ErrUnexpectedMessage) {
		t.Error("a peer ERROR frame must not be reported as an unexpected message")
	}
}

func TestHandshakeMalformedRemoteError(t *testing.T) {
	ca, cb := tcpPair(t)
	go func() {
		w := NewWriter(cb)
		w.Write(TypeError, []byte{0x01}) // too short for code + string
		w.Flush()
	}()

	_, err := Handshake(NewReader(ca), NewWriter(ca), Hello{Version: 1, DeviceID: "a", Name: "a"})
	if err == nil {
		t.Fatal("expected an error for a malformed ERROR frame")
	}
	var re *RemoteError
	if errors.As(err, &re) {
		t.Errorf("malformed frame must not yield a RemoteError: %v", err)
	}
}
