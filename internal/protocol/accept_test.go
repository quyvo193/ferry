package protocol

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func TestAcceptWireFormat(t *testing.T) {
	got, err := Accept{Offsets: []uint64{0, 0, 500}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		0, 0, 0, 3,
		0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0x01, 0xF4,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wire bytes\n got %v\nwant %v", got, want)
	}
}

func TestAcceptRoundTrip(t *testing.T) {
	tests := map[string][]uint64{
		"one":         {0},
		"many zeros":  {0, 0, 0, 0},
		"mixed":       {0, 1, 1 << 20, 1 << 40},
		"max uint64":  {^uint64(0)},
		"above 2 MiB": {3 << 20, 10 << 30}, // offsets are positions in a file, not limited by MaxPayloadSize
	}
	for name, offs := range tests {
		t.Run(name, func(t *testing.T) {
			b, err := Accept{Offsets: offs}.Marshal()
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			got, err := UnmarshalAccept(b)
			if err != nil {
				t.Fatalf("UnmarshalAccept: %v", err)
			}
			if !reflect.DeepEqual(got.Offsets, offs) {
				t.Fatalf("got %v, want %v", got.Offsets, offs)
			}
		})
	}
}

func TestAcceptEmptyRoundTrip(t *testing.T) {
	b, err := Accept{}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, []byte{0, 0, 0, 0}) {
		t.Fatalf("empty accept = %v, want 4 zero bytes", b)
	}
	got, err := UnmarshalAccept(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Offsets) != 0 {
		t.Fatalf("got %v, want no offsets", got.Offsets)
	}
}

func TestAcceptMarshalTooLarge(t *testing.T) {
	// (MaxPayloadSize-4)/8 offsets fit exactly; one more does not.
	fits := (MaxPayloadSize - 4) / 8
	if _, err := (Accept{Offsets: make([]uint64, fits)}).Marshal(); err != nil {
		t.Fatalf("exactly-at-limit accept rejected: %v", err)
	}
	_, err := Accept{Offsets: make([]uint64, fits+1)}.Marshal()
	if !errors.Is(err, ErrAcceptTooLarge) {
		t.Fatalf("err = %v, want ErrAcceptTooLarge", err)
	}
}

func TestAcceptUnmarshalTruncated(t *testing.T) {
	full, _ := Accept{Offsets: []uint64{1, 2}}.Marshal()
	for n := 0; n < len(full); n++ {
		_, err := UnmarshalAccept(full[:n])
		if !errors.Is(err, ErrShortMessage) {
			t.Errorf("len %d: err = %v, want ErrShortMessage", n, err)
		}
	}
}

func TestAcceptUnmarshalTrailingBytes(t *testing.T) {
	b, _ := Accept{Offsets: []uint64{7}}.Marshal()
	_, err := UnmarshalAccept(append(b, 0))
	if !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("err = %v, want ErrTrailingBytes", err)
	}
}

func TestAcceptUnmarshalHostileCount(t *testing.T) {
	// Claims 4 billion offsets in a 4-byte message: must fail before allocating.
	_, err := UnmarshalAccept([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	if !errors.Is(err, ErrShortMessage) {
		t.Fatalf("err = %v, want ErrShortMessage", err)
	}
	// Claims 2 offsets but carries 1.
	_, err = UnmarshalAccept([]byte{0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 1})
	if !errors.Is(err, ErrShortMessage) {
		t.Fatalf("err = %v, want ErrShortMessage", err)
	}
}

func TestAcceptUnmarshalDoesNotAliasInput(t *testing.T) {
	b, _ := Accept{Offsets: []uint64{5}}.Marshal()
	a, err := UnmarshalAccept(b)
	if err != nil {
		t.Fatal(err)
	}
	for i := range b {
		b[i] = 0xFF
	}
	if a.Offsets[0] != 5 {
		t.Fatalf("decoded offsets changed when the input buffer was reused: %v", a.Offsets)
	}
}

func FuzzUnmarshalAccept(f *testing.F) {
	seed, _ := Accept{Offsets: []uint64{0, 0, 500}}.Marshal()
	f.Add(seed)
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := UnmarshalAccept(data)
		if err != nil {
			return
		}
		got, err := a.Marshal()
		if err != nil {
			t.Fatalf("decoded accept does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}
