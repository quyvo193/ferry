package discovery

import (
	"bytes"
	"errors"
	"testing"
)

func TestEncodeGolden(t *testing.T) {
	p := Packet{Kind: KindAnnounce, DeviceID: "abc123", Name: "laptop", TCPPort: 9000}
	want := []byte{
		'F', 'R', 'R', 'Y', 1, 1,
		6, 'a', 'b', 'c', '1', '2', '3',
		6, 'l', 'a', 'p', 't', 'o', 'p',
		0x23, 0x28,
		0,
	}
	got, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got % x\nwant % x", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, k := range []Kind{KindAnnounce, KindQuery, KindBye} {
		in := Packet{Kind: k, DeviceID: "abc123", Name: "laptop", TCPPort: 9000, Fingerprint: "fp"}
		b, err := in.Encode()
		if err != nil {
			t.Fatal(err)
		}
		out, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		if out != in {
			t.Fatalf("got %+v want %+v", out, in)
		}
	}
}

func TestDecodeTruncated(t *testing.T) {
	b, _ := Packet{Kind: KindAnnounce, DeviceID: "abc123", Name: "laptop", TCPPort: 9000}.Encode()
	for i := 0; i < len(b); i++ {
		if _, err := Decode(b[:i]); err == nil {
			t.Fatalf("expected error for %d-byte prefix", i)
		}
	}
}

func FuzzDecode(f *testing.F) {
	good, _ := Packet{Kind: KindAnnounce, DeviceID: "abc123", Name: "laptop", TCPPort: 9000}.Encode()
	f.Add(good)
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Decode(b)
		if err != nil {
			return
		}
		again, err := p.Encode()
		if err != nil {
			t.Fatalf("decoded packet won't re-encode: %v", err)
		}
		if !bytes.Equal(again, b) {
			t.Fatalf("round trip mismatch")
		}
	})
}

func TestDecodeErrors(t *testing.T) {
	valid := func() []byte {
		b, err := Packet{Kind: KindAnnounce, DeviceID: "abc123", Name: "laptop", TCPPort: 9000}.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	tests := []struct {
		name string
		in   func() []byte
		want error
	}{
		{"nil input", func() []byte { return nil }, ErrTooShort},
		{"header cut short", func() []byte { return valid()[:5] }, ErrTooShort},
		{"bad magic", func() []byte { b := valid(); b[0] = 'X'; return b }, ErrBadMagic},
		{"bad version", func() []byte { b := valid(); b[4] = 2; return b }, ErrBadVersion},
		{"kind zero", func() []byte { b := valid(); b[5] = 0; return b }, ErrBadKind},
		{"kind too big", func() []byte { b := valid(); b[5] = 9; return b }, ErrBadKind},
		{"cut inside device id", func() []byte { return valid()[:10] }, ErrTooShort},
		{"port missing", func() []byte { return valid()[:20] }, ErrTooShort},
		{"trailing byte", func() []byte { return append(valid(), 0) }, ErrTrailing},
		{"empty device id", func() []byte {
			return []byte{'F', 'R', 'R', 'Y', 1, 1, 0, 0, 0x23, 0x28, 0}
		}, ErrEmptyID},
		{"too large", func() []byte { return make([]byte, MaxPacketSize+1) }, ErrTooLarge},
		{"escape in name", func() []byte {
			return []byte{'F', 'R', 'R', 'Y', 1, 1, 1, 'a', 1, 0x1b, 0x23, 0x28, 0}
		}, ErrBadText},
		{"invalid utf8 in name", func() []byte {
			return []byte{'F', 'R', 'R', 'Y', 1, 1, 1, 'a', 1, 0xff, 0x23, 0x28, 0}
		}, ErrBadText},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.in())
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
