package protocol

import (
	"errors"
	"testing"
)

func TestDecoderBytesExactLength(t *testing.T) {
	d := decoder{b: []byte{1, 2, 3, 4, 5}}
	got := d.bytes(3)
	if string(got) != "\x01\x02\x03" {
		t.Fatalf("bytes(3) = %v, want [1 2 3] (must not return the whole remainder)", got)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if len(d.b) != 2 || d.b[0] != 4 {
		t.Fatalf("remaining = %v, want [4 5]", d.b)
	}
	if err := d.finish(); !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("finish = %v, want ErrTrailingBytes", err)
	}
}

func TestDecoderBytesConsumesAll(t *testing.T) {
	d := decoder{b: []byte{9, 8}}
	if got := d.bytes(2); len(got) != 2 || got[0] != 9 || got[1] != 8 {
		t.Fatalf("bytes(2) = %v", got)
	}
	if err := d.finish(); err != nil {
		t.Fatalf("finish = %v, want nil", err)
	}
}

func TestDecoderBytesZero(t *testing.T) {
	d := decoder{b: []byte{1}}
	if got := d.bytes(0); len(got) != 0 {
		t.Fatalf("bytes(0) = %v, want empty", got)
	}
	if d.err != nil {
		t.Fatalf("err = %v, want nil", d.err)
	}
	if len(d.b) != 1 {
		t.Fatalf("bytes(0) consumed input: remaining %v", d.b)
	}
}

func TestDecoderBytesTooShort(t *testing.T) {
	d := decoder{b: []byte{1, 2}}
	if got := d.bytes(3); got != nil {
		t.Fatalf("bytes(3) = %v, want nil", got)
	}
	if !errors.Is(d.err, ErrShortMessage) {
		t.Fatalf("err = %v, want ErrShortMessage", d.err)
	}
}

func TestDecoderBytesNegativeDoesNotPanic(t *testing.T) {
	d := decoder{b: []byte{1, 2, 3}}
	if got := d.bytes(-1); got != nil {
		t.Fatalf("bytes(-1) = %v, want nil", got)
	}
	if !errors.Is(d.err, ErrShortMessage) {
		t.Fatalf("err = %v, want ErrShortMessage", d.err)
	}
}

func TestDecoderBytesStickyError(t *testing.T) {
	d := decoder{b: []byte{1, 2, 3, 4}}
	d.bytes(10) // fails
	if got := d.bytes(1); got != nil {
		t.Fatalf("bytes after error = %v, want nil", got)
	}
	if !errors.Is(d.err, ErrShortMessage) {
		t.Fatalf("err = %v, want original ErrShortMessage kept", d.err)
	}
	if len(d.b) != 4 {
		t.Fatalf("failed reads must not consume input, remaining %v", d.b)
	}
}

// The slice aliases the input: DATA relies on this being zero-copy.
func TestDecoderBytesAliasesInput(t *testing.T) {
	src := []byte{1, 2, 3}
	d := decoder{b: src}
	got := d.bytes(2)
	src[0] = 42
	if got[0] != 42 {
		t.Fatal("bytes() copied; expected a subslice of the input")
	}
}

// Capacity must not leak past n, so appending to the result cannot
// overwrite the bytes that follow it in the reader's buffer.
func TestDecoderBytesCapacityCannotOverwriteNext(t *testing.T) {
	src := []byte{1, 2, 3, 4}
	d := decoder{b: src}
	got := d.bytes(2)
	_ = append(got, 99)
	if src[2] != 3 {
		t.Fatalf("append to result clobbered following bytes: %v", src)
	}
}
