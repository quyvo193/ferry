package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// rawFrame builds a frame by hand so the tests do not depend on Writer.
func rawFrame(typ MsgType, payload []byte) []byte {
	b := make([]byte, HeaderSize+len(payload))
	binary.BigEndian.PutUint32(b[:4], uint32(len(payload)))
	b[4] = byte(typ)
	copy(b[HeaderSize:], payload)
	return b
}

func TestFrameRoundTrip(t *testing.T) {
	big := bytes.Repeat([]byte{0xAB}, MaxPayloadSize)
	frames := []struct {
		name    string
		typ     MsgType
		payload []byte
	}{
		{"empty payload", 1, nil},
		{"small", 2, []byte("hello")},
		{"type 255", 255, []byte{0, 1, 2}},
		{"max size", 3, big},
	}

	var buf bytes.Buffer
	w := NewWriter(&buf)
	for _, f := range frames {
		if err := w.Write(f.typ, f.payload); err != nil {
			t.Fatalf("%s: write: %v", f.name, err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}

	r := NewReader(&buf)
	for _, f := range frames {
		typ, payload, err := r.Read()
		if err != nil {
			t.Fatalf("%s: read: %v", f.name, err)
		}
		if typ != f.typ {
			t.Errorf("%s: type = %d, want %d", f.name, typ, f.typ)
		}
		if !bytes.Equal(payload, f.payload) {
			t.Errorf("%s: payload mismatch (got %d bytes, want %d)", f.name, len(payload), len(f.payload))
		}
	}
	if _, _, err := r.Read(); err != io.EOF {
		t.Errorf("after last frame: err = %v, want io.EOF", err)
	}
}

func TestWriterNeedsFlush(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(1, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("bytes reached the writer before Flush: %d", buf.Len())
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if want := rawFrame(1, []byte("x")); !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("wire bytes = %v, want %v", buf.Bytes(), want)
	}
}

func TestWriteTooLarge(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	err := w.Write(1, make([]byte, MaxPayloadSize+1))
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v, want ErrFrameTooLarge", err)
	}
	w.Flush()
	if buf.Len() != 0 {
		t.Errorf("a rejected frame still wrote %d bytes", buf.Len())
	}
}

func TestReadTooLarge(t *testing.T) {
	// Only the header: the reader must reject on the length alone,
	// without trying to read or allocate the payload.
	hdr := make([]byte, HeaderSize)
	binary.BigEndian.PutUint32(hdr[:4], MaxPayloadSize+1)
	hdr[4] = 1

	_, _, err := NewReader(bytes.NewReader(hdr)).Read()
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v, want ErrFrameTooLarge", err)
	}

	// A hostile length near 4 GiB must be rejected the same way.
	binary.BigEndian.PutUint32(hdr[:4], 0xFFFFFFFF)
	_, _, err = NewReader(bytes.NewReader(hdr)).Read()
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("0xFFFFFFFF: err = %v, want ErrFrameTooLarge", err)
	}
}

func TestReadTruncated(t *testing.T) {
	full := rawFrame(7, []byte("0123456789"))
	tests := []struct {
		name string
		in   []byte
		want error
	}{
		{"empty stream", nil, io.EOF},
		{"one header byte", full[:1], io.ErrUnexpectedEOF},
		{"partial header", full[:HeaderSize-1], io.ErrUnexpectedEOF},
		{"header only, payload missing", full[:HeaderSize], io.ErrUnexpectedEOF},
		{"partial payload", full[:HeaderSize+4], io.ErrUnexpectedEOF},
		{"complete", full, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := NewReader(bytes.NewReader(tt.in)).Read()
			if err != tt.want {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// The payload slice is reused between reads, so a caller that keeps it
// must copy. This pins that contract down.
func TestReadBufferReuse(t *testing.T) {
	var in bytes.Buffer
	in.Write(rawFrame(1, []byte("first")))
	in.Write(rawFrame(2, []byte("other")))

	r := NewReader(&in)
	_, first, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	kept := append([]byte(nil), first...)
	if _, _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	if string(kept) != "first" {
		t.Errorf("copied payload changed: %q", kept)
	}
}

// Frames split across many tiny reads must still decode (TCP gives no
// message boundaries).
func TestReadOneByteAtATime(t *testing.T) {
	var in bytes.Buffer
	in.Write(rawFrame(9, []byte("slow")))
	in.Write(rawFrame(10, nil))

	r := NewReader(io.Reader(&oneByteReader{r: &in}))
	typ, p, err := r.Read()
	if err != nil || typ != 9 || string(p) != "slow" {
		t.Fatalf("first: typ=%d p=%q err=%v", typ, p, err)
	}
	typ, p, err = r.Read()
	if err != nil || typ != 10 || len(p) != 0 {
		t.Fatalf("second: typ=%d p=%q err=%v", typ, p, err)
	}
}

type oneByteReader struct{ r io.Reader }

func (o *oneByteReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return o.r.Read(p[:1])
}

func FuzzReadFrame(f *testing.F) {
	f.Add(rawFrame(1, []byte("hello")))
	f.Add(rawFrame(0, nil))
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF, 1})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := NewReader(bytes.NewReader(data))
		for {
			_, p, err := r.Read()
			if err != nil {
				return
			}
			if len(p) > MaxPayloadSize {
				t.Fatalf("payload %d exceeds max", len(p))
			}
		}
	})
}
