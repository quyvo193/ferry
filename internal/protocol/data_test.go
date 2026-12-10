package protocol

import (
	"bytes"
	"errors"
	"testing"
)

func TestDataWireFormat(t *testing.T) {
	got, err := Data{FileIndex: 1, Offset: 0, Bytes: []byte("abc")}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		0, 0, 0, 1,
		0, 0, 0, 0, 0, 0, 0, 0,
		'a', 'b', 'c',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wire\n got %v\nwant %v", got, want)
	}
}

func TestDataWireFormatBigValues(t *testing.T) {
	got, err := Data{FileIndex: 0x01020304, Offset: 0x1122334455667788, Bytes: []byte{9}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		0x01, 0x02, 0x03, 0x04,
		0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88,
		9,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wire\n got %v\nwant %v", got, want)
	}
}

func TestDataRoundTrip(t *testing.T) {
	tests := []Data{
		{FileIndex: 0, Offset: 0, Bytes: []byte("hello")},
		{FileIndex: 7, Offset: 1 << 20, Bytes: []byte{0, 0, 0}},
		{FileIndex: 0xFFFFFFFE, Offset: 10 << 30, Bytes: []byte{1}}, // offset > 4 GiB
		{FileIndex: 3, Offset: ^uint64(0), Bytes: []byte{1, 2, 3}},
		{FileIndex: 0, Offset: 0, Bytes: bytes.Repeat([]byte{0xAB}, MaxChunkSize)},
	}
	for _, in := range tests {
		b, err := in.Marshal()
		if err != nil {
			t.Fatalf("idx %d: Marshal: %v", in.FileIndex, err)
		}
		out, err := UnmarshalData(b)
		if err != nil {
			t.Fatalf("idx %d: Unmarshal: %v", in.FileIndex, err)
		}
		if out.FileIndex != in.FileIndex || out.Offset != in.Offset || !bytes.Equal(out.Bytes, in.Bytes) {
			t.Fatalf("idx %d: round trip mismatch (offset %d vs %d, %d vs %d bytes)",
				in.FileIndex, out.Offset, in.Offset, len(out.Bytes), len(in.Bytes))
		}
	}
}

func TestDataEmptyChunk(t *testing.T) {
	b, err := Data{FileIndex: 2, Offset: 5}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 12 {
		t.Fatalf("len = %d, want 12 (header only)", len(b))
	}
	got, err := UnmarshalData(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.FileIndex != 2 || got.Offset != 5 || len(got.Bytes) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestDataChunkLimitBoundary(t *testing.T) {
	atLimit := make([]byte, MaxChunkSize)
	b, err := Data{Bytes: atLimit}.Marshal()
	if err != nil {
		t.Fatalf("exactly MaxChunkSize rejected: %v", err)
	}
	if len(b) != 12+MaxChunkSize {
		t.Fatalf("payload len = %d", len(b))
	}
	if _, err := UnmarshalData(b); err != nil {
		t.Fatalf("exactly MaxChunkSize rejected on decode: %v", err)
	}

	over := make([]byte, MaxChunkSize+1)
	if _, err := (Data{Bytes: over}).Marshal(); !errors.Is(err, ErrChunkTooLarge) {
		t.Fatalf("Marshal err = %v, want ErrChunkTooLarge", err)
	}
	// A hostile peer can send a frame the framing layer allows (< 2 MiB) but the
	// chunk limit forbids.
	payload := make([]byte, 12+MaxChunkSize+1)
	if _, err := UnmarshalData(payload); !errors.Is(err, ErrChunkTooLarge) {
		t.Fatalf("Unmarshal err = %v, want ErrChunkTooLarge", err)
	}
}

func TestDataFitsInOneFrame(t *testing.T) {
	if 12+MaxChunkSize > MaxPayloadSize {
		t.Fatalf("a full DATA message (%d bytes) does not fit in MaxPayloadSize (%d)", 12+MaxChunkSize, MaxPayloadSize)
	}
}

func TestDataUnmarshalTruncatedHeader(t *testing.T) {
	full, _ := Data{FileIndex: 1, Offset: 2, Bytes: []byte("x")}.Marshal()
	for n := 0; n < 12; n++ {
		if _, err := UnmarshalData(full[:n]); !errors.Is(err, ErrShortMessage) {
			t.Errorf("len %d: err = %v, want ErrShortMessage", n, err)
		}
	}
	// 12 bytes is a complete header with an empty chunk, which is legal.
	if _, err := UnmarshalData(full[:12]); err != nil {
		t.Errorf("len 12: err = %v, want nil", err)
	}
}

func TestDataMarshalDoesNotAliasInput(t *testing.T) {
	src := []byte("abc")
	b, _ := Data{Bytes: src}.Marshal()
	src[0] = 'Z'
	if b[12] != 'a' {
		t.Fatalf("Marshal output changed when the caller reused its buffer: %v", b)
	}
}

// DATA decode is zero-copy by design: Bytes points into the payload.
func TestDataUnmarshalAliasesInput(t *testing.T) {
	b, _ := Data{Bytes: []byte("abc")}.Marshal()
	d, err := UnmarshalData(b)
	if err != nil {
		t.Fatal(err)
	}
	b[12] = 'Z'
	if d.Bytes[0] != 'Z' {
		t.Fatal("UnmarshalData copied; expected a subslice of the payload")
	}
}

// The Reader reuses one buffer, so appending to Bytes must reallocate
// instead of writing into the Reader's spare capacity.
func TestDataUnmarshalCapacityCapped(t *testing.T) {
	buf := make([]byte, 15, 64)
	d, err := UnmarshalData(buf)
	if err != nil {
		t.Fatal(err)
	}
	if cap(d.Bytes) != len(d.Bytes) {
		t.Fatalf("cap(Bytes) = %d, len = %d; spare capacity leaks into the reader's buffer", cap(d.Bytes), len(d.Bytes))
	}
	_ = append(d.Bytes, 99)
	if buf[:cap(buf)][15] != 0 {
		t.Fatal("append wrote into the reader's buffer")
	}
}

// Through the real framing layer: what the receiver loop will actually do.
func TestDataThroughFrames(t *testing.T) {
	var wire bytes.Buffer
	w := NewWriter(&wire)

	chunk := bytes.Repeat([]byte{0x5A}, 4096)
	p, err := Data{FileIndex: 4, Offset: 8192, Bytes: chunk}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(TypeData, p); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}

	typ, payload, err := NewReader(&wire).Read()
	if err != nil {
		t.Fatal(err)
	}
	if typ != TypeData {
		t.Fatalf("type = %d, want TypeData", typ)
	}
	d, err := UnmarshalData(payload)
	if err != nil {
		t.Fatal(err)
	}
	if d.FileIndex != 4 || d.Offset != 8192 || !bytes.Equal(d.Bytes, chunk) {
		t.Fatalf("mismatch: idx %d off %d len %d", d.FileIndex, d.Offset, len(d.Bytes))
	}
}

func FuzzUnmarshalData(f *testing.F) {
	seed, _ := Data{FileIndex: 1, Offset: 2, Bytes: []byte("abc")}.Marshal()
	f.Add(seed)
	f.Add(make([]byte, 12))
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 1})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := UnmarshalData(data)
		if err != nil {
			return
		}
		got, err := d.Marshal()
		if err != nil {
			t.Fatalf("decoded data does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}
