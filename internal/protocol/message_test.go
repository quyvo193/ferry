package protocol

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func mustMarshal(t *testing.T, h Hello) []byte {
	t.Helper()
	b, err := h.Marshal()
	if err != nil {
		t.Fatalf("marshal %+v: %v", h, err)
	}
	return b
}

func TestMarshalStringLimit(t *testing.T) {
	ok := strings.Repeat("x", 65535)
	if _, err := (Hello{Version: 1, DeviceID: ok, Name: ok}).Marshal(); err != nil {
		t.Errorf("65535-byte strings must be accepted: %v", err)
	}
	tooLong := strings.Repeat("x", 65536)
	for name, h := range map[string]Hello{
		"device id": {Version: 1, DeviceID: tooLong},
		"name":      {Version: 1, Name: tooLong},
	} {
		if _, err := h.Marshal(); !errors.Is(err, ErrStringTooLong) {
			t.Errorf("%s: err = %v, want ErrStringTooLong", name, err)
		}
	}
}

func TestHelloWireFormat(t *testing.T) {
	got := mustMarshal(t, Hello{Version: 1, DeviceID: "ab", Name: "pc"})
	want := []byte{
		'F', 'R', 'R', 'Y',
		0, 1,
		0, 2, 'a', 'b',
		0, 2, 'p', 'c',
	}
	if !bytes.Equal(got, want) {
		t.Errorf("wire bytes\n got %v\nwant %v", got, want)
	}
}

func TestHelloRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		h    Hello
	}{
		{"typical", Hello{Version: 1, DeviceID: "dev123", Name: "Binh's laptop"}},
		{"empty strings", Hello{Version: 1}},
		{"max version", Hello{Version: 65535, DeviceID: "x", Name: "y"}},
		{"unicode", Hello{Version: 1, DeviceID: "id", Name: "máy tính 💻"}},
		{"embedded NUL", Hello{Version: 1, DeviceID: "a\x00b", Name: "n"}},
		{"long name", Hello{Version: 1, DeviceID: "id", Name: strings.Repeat("n", 60000)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalHello(mustMarshal(t, tt.h))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.h {
				t.Errorf("got %+v, want %+v", got, tt.h)
			}
		})
	}
}

// Every proper prefix of a valid message must be rejected, never panic.
func TestUnmarshalHelloTruncated(t *testing.T) {
	full := mustMarshal(t, Hello{Version: 1, DeviceID: "device", Name: "name"})
	for n := 0; n < len(full); n++ {
		if _, err := UnmarshalHello(full[:n]); err == nil {
			t.Errorf("prefix of %d/%d bytes: expected an error", n, len(full))
		}
	}
	if _, err := UnmarshalHello(full); err != nil {
		t.Errorf("full message: %v", err)
	}
}

func TestUnmarshalHelloTrailingBytes(t *testing.T) {
	b := append(mustMarshal(t, Hello{Version: 1, DeviceID: "a", Name: "b"}), 0)
	_, err := UnmarshalHello(b)
	if !errors.Is(err, ErrTrailingBytes) {
		t.Errorf("err = %v, want ErrTrailingBytes", err)
	}
}

func TestUnmarshalHelloBadMagic(t *testing.T) {
	b := mustMarshal(t, Hello{Version: 1, DeviceID: "a", Name: "b"})
	b[0] = 'X'
	if _, err := UnmarshalHello(b); !errors.Is(err, ErrBadMagic) {
		t.Errorf("err = %v, want ErrBadMagic", err)
	}
}

// A string length that points past the end of the payload.
func TestUnmarshalHelloLengthLies(t *testing.T) {
	b := []byte{'F', 'R', 'R', 'Y', 0, 1, 0xFF, 0xFF, 'a'}
	_, err := UnmarshalHello(b)
	if !errors.Is(err, ErrShortMessage) {
		t.Errorf("err = %v, want ErrShortMessage", err)
	}
}

func TestDecoderPrimitives(t *testing.T) {
	d := decoder{b: []byte{
		0x01, 0x02,
		0x01, 0x02, 0x03, 0x04,
		0, 0, 0, 0, 0, 0, 0x01, 0x00,
		0, 3, 'f', 'o', 'o',
	}}
	if v := d.u16(); v != 0x0102 {
		t.Errorf("u16 = %#x", v)
	}
	if v := d.u32(); v != 0x01020304 {
		t.Errorf("u32 = %#x", v)
	}
	if v := d.u64(); v != 256 {
		t.Errorf("u64 = %d", v)
	}
	if v := d.str(); v != "foo" {
		t.Errorf("str = %q", v)
	}
	if err := d.finish(); err != nil {
		t.Errorf("finish: %v", err)
	}
}

// After the first error every read returns zero and the error sticks.
func TestDecoderStickyError(t *testing.T) {
	d := decoder{b: []byte{1}}
	if v := d.u16(); v != 0 {
		t.Errorf("u16 on 1 byte = %d, want 0", v)
	}
	if v := d.u32(); v != 0 {
		t.Errorf("u32 after error = %d, want 0", v)
	}
	if v := d.str(); v != "" {
		t.Errorf("str after error = %q, want empty", v)
	}
	if err := d.finish(); !errors.Is(err, ErrShortMessage) {
		t.Errorf("finish = %v, want ErrShortMessage", err)
	}
}

func FuzzUnmarshalHello(f *testing.F) {
	seed, err := Hello{Version: 1, DeviceID: "id", Name: "name"}.Marshal()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	f.Add([]byte("FRRY"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := UnmarshalHello(data)
		if err != nil {
			return
		}
		// Anything that decodes must re-encode to the same bytes.
		got, err := h.Marshal()
		if err != nil {
			t.Fatalf("decoded message does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}
