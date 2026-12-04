package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"
)

func mustMarshalOffer(t *testing.T, o Offer) []byte {
	t.Helper()
	b, err := o.Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestOfferWireFormat(t *testing.T) {
	got := mustMarshalOffer(t, Offer{Entries: []Entry{
		{Path: "a/b.txt", Kind: KindFile, Size: 258, Mode: 0o644},
		{Path: "d", Kind: KindDir},
	}})
	want := []byte{
		0, 0, 0, 2, // count
		0, 7, 'a', '/', 'b', '.', 't', 'x', 't', 1, 0, 0, 0, 0, 0, 0, 1, 2, 0, 0, 1, 0xA4,
		0, 1, 'd', 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("wire bytes\n got %v\nwant %v", got, want)
	}
}

func TestOfferRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		o    Offer
	}{
		{"empty offer", Offer{}},
		{"single file", Offer{Entries: []Entry{{Path: "f", Kind: KindFile, Size: 1, Mode: 0o600}}}},
		{"tree", Offer{Entries: []Entry{
			{Path: "dir", Kind: KindDir, Mode: 0o755},
			{Path: "dir/sub", Kind: KindDir, Mode: 0o755},
			{Path: "dir/sub/file.bin", Kind: KindFile, Size: 5 << 30, Mode: 0o644},
			{Path: "dir/empty.txt", Kind: KindFile, Size: 0, Mode: 0o644},
		}}},
		{"unicode", Offer{Entries: []Entry{{Path: "tài liệu/ảnh 📷.png", Kind: KindFile, Size: 9}}}},
		{"max path", Offer{Entries: []Entry{{Path: strings.Repeat("p", MaxPathLen), Kind: KindFile}}}},
		{"size above 4 GiB", Offer{Entries: []Entry{{Path: "big", Kind: KindFile, Size: 1<<63 + 5}}}},
		{"many entries", func() Offer {
			var o Offer
			for i := 0; i < 10000; i++ {
				o.Entries = append(o.Entries, Entry{Path: "dir/file-" + strings.Repeat("x", i%20), Kind: KindFile, Size: uint64(i)})
			}
			return o
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalOffer(mustMarshalOffer(t, tt.o))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Entries, tt.o.Entries) {
				t.Errorf("entries differ: got %d, want %d", len(got.Entries), len(tt.o.Entries))
			}
		})
	}
}

func TestOfferMarshalRejects(t *testing.T) {
	tests := []struct {
		name string
		o    Offer
		want error
	}{
		{"path too long", Offer{Entries: []Entry{{Path: strings.Repeat("p", MaxPathLen+1), Kind: KindFile}}}, ErrPathTooLong},
		{"kind zero", Offer{Entries: []Entry{{Path: "a"}}}, ErrBadKind},
		{"kind unknown", Offer{Entries: []Entry{{Path: "a", Kind: 9}}}, ErrBadKind},
		{"bad entry in the middle", Offer{Entries: []Entry{
			{Path: "ok", Kind: KindFile}, {Path: "bad", Kind: 7}, {Path: "ok2", Kind: KindFile},
		}}, ErrBadKind},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.o.Marshal(); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOfferMarshalErrorNamesEntry(t *testing.T) {
	o := Offer{Entries: []Entry{{Path: "ok", Kind: KindFile}, {Path: "bad", Kind: 7}}}
	_, err := o.Marshal()
	if err == nil || !strings.Contains(err.Error(), "entry 1") {
		t.Errorf("error should name entry 1: %v", err)
	}
}

// An offer larger than one frame must fail in Marshal with ErrOfferTooLarge,
// not later in Writer.Write.
func TestOfferMarshalTooLarge(t *testing.T) {
	var o Offer
	path := strings.Repeat("p", MaxPathLen)
	for len(o.Entries)*(MaxPathLen+15) <= MaxPayloadSize {
		o.Entries = append(o.Entries, Entry{Path: path, Kind: KindFile})
	}
	_, err := o.Marshal()
	if !errors.Is(err, ErrOfferTooLarge) {
		t.Errorf("err = %v, want ErrOfferTooLarge", err)
	}
}

func TestOfferUnmarshalTruncated(t *testing.T) {
	full := mustMarshalOffer(t, Offer{Entries: []Entry{
		{Path: "dir", Kind: KindDir, Mode: 0o755},
		{Path: "dir/file.txt", Kind: KindFile, Size: 42, Mode: 0o644},
	}})
	for n := 0; n < len(full); n++ {
		if _, err := UnmarshalOffer(full[:n]); err == nil {
			t.Errorf("prefix of %d/%d bytes: expected an error", n, len(full))
		}
	}
	if _, err := UnmarshalOffer(full); err != nil {
		t.Errorf("full message: %v", err)
	}
}

func TestOfferUnmarshalTrailingBytes(t *testing.T) {
	b := append(mustMarshalOffer(t, Offer{Entries: []Entry{{Path: "a", Kind: KindFile}}}), 0)
	if _, err := UnmarshalOffer(b); !errors.Is(err, ErrTrailingBytes) {
		t.Errorf("err = %v, want ErrTrailingBytes", err)
	}
}

// A hostile count must be rejected from the length alone. If the decoder
// allocated from the count first, this would try to allocate ~200 GB.
// (20 bytes hold at most one 15-byte entry, so any count above 1 is a lie.)
func TestOfferUnmarshalHostileCount(t *testing.T) {
	for _, n := range []uint32{2, 1000, 0x7FFFFFFF, 0xFFFFFFFF} {
		b := binary.BigEndian.AppendUint32(nil, n)
		b = append(b, make([]byte, 20)...)
		if _, err := UnmarshalOffer(b); !errors.Is(err, ErrShortMessage) {
			t.Errorf("count %d: err = %v, want ErrShortMessage", n, err)
		}
	}
}

func TestOfferUnmarshalRejects(t *testing.T) {
	entry := func(path string, kind byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, 1)
		b = binary.BigEndian.AppendUint16(b, uint16(len(path)))
		b = append(b, path...)
		b = append(b, kind)
		b = append(b, make([]byte, 12)...) // size + mode
		return b
	}
	tests := []struct {
		name string
		in   []byte
		want error
	}{
		{"kind zero", entry("a", 0), ErrBadKind},
		{"kind unknown", entry("a", 3), ErrBadKind},
		{"path too long", entry(strings.Repeat("p", MaxPathLen+1), 1), ErrPathTooLong},
		{"valid", entry("a", 1), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UnmarshalOffer(tt.in)
			if !errors.Is(err, tt.want) && err != tt.want {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func FuzzUnmarshalOffer(f *testing.F) {
	seed, _ := Offer{Entries: []Entry{
		{Path: "dir", Kind: KindDir, Mode: 0o755},
		{Path: "dir/a.txt", Kind: KindFile, Size: 3, Mode: 0o644},
	}}.Marshal()
	f.Add(seed)
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		o, err := UnmarshalOffer(data)
		if err != nil {
			return
		}
		got, err := o.Marshal()
		if err != nil {
			t.Fatalf("decoded offer does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}

func TestOfferEmptyPathAndModeRejected(t *testing.T) {
	// Marshal side.
	for _, tt := range []struct {
		name string
		e    Entry
		want error
	}{
		{"empty path", Entry{Path: "", Kind: KindFile}, ErrEmptyPath},
		{"setuid", Entry{Path: "a", Kind: KindFile, Mode: 0o4755}, ErrBadMode},
		{"setgid", Entry{Path: "a", Kind: KindFile, Mode: 0o2755}, ErrBadMode},
		{"sticky", Entry{Path: "a", Kind: KindDir, Mode: 0o1777}, ErrBadMode},
		{"file type bits", Entry{Path: "a", Kind: KindFile, Mode: 0o100644}, ErrBadMode},
		{"high bit", Entry{Path: "a", Kind: KindFile, Mode: 1 << 31}, ErrBadMode},
	} {
		t.Run("marshal/"+tt.name, func(t *testing.T) {
			if _, err := (Offer{Entries: []Entry{tt.e}}).Marshal(); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}

	// Unmarshal side: hand-build the bytes so Marshal cannot refuse first.
	raw := func(path string, kind byte, mode uint32) []byte {
		b := binary.BigEndian.AppendUint32(nil, 1)
		b = binary.BigEndian.AppendUint16(b, uint16(len(path)))
		b = append(b, path...)
		b = append(b, kind)
		b = binary.BigEndian.AppendUint64(b, 0)
		return binary.BigEndian.AppendUint32(b, mode)
	}
	for _, tt := range []struct {
		name string
		in   []byte
		want error
	}{
		{"empty path", raw("", 1, 0o644), ErrEmptyPath},
		{"setuid", raw("a", 1, 0o4755), ErrBadMode},
		{"sticky", raw("a", 2, 0o1777), ErrBadMode},
		{"high bit", raw("a", 1, 1<<31), ErrBadMode},
	} {
		t.Run("unmarshal/"+tt.name, func(t *testing.T) {
			if _, err := UnmarshalOffer(tt.in); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOfferAllowedModes(t *testing.T) {
	for _, mode := range []uint32{0, 0o400, 0o600, 0o644, 0o755, 0o777} {
		o := Offer{Entries: []Entry{{Path: "a", Kind: KindFile, Mode: mode}}}
		got, err := UnmarshalOffer(mustMarshalOffer(t, o))
		if err != nil || got.Entries[0].Mode != mode {
			t.Errorf("mode %#o: got %+v, err %v", mode, got, err)
		}
	}
}

// A message cut off inside an entry must report ErrShortMessage, not a
// misleading "empty path" caused by the zero values of the failed reads.
func TestOfferTruncatedIsShortNotEmptyPath(t *testing.T) {
	full := mustMarshalOffer(t, Offer{Entries: []Entry{{Path: "abc", Kind: KindFile, Size: 1, Mode: 0o644}}})
	for n := 4; n < len(full); n++ {
		_, err := UnmarshalOffer(full[:n])
		if errors.Is(err, ErrEmptyPath) || errors.Is(err, ErrBadMode) || errors.Is(err, ErrBadKind) {
			t.Errorf("prefix %d: got misleading error %v", n, err)
		}
	}
}
