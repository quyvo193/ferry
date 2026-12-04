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
