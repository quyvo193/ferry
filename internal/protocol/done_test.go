package protocol

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"
)

func digestOf(s string) [DigestSize]byte { return sha256.Sum256([]byte(s)) }

func TestDoneWireFormat(t *testing.T) {
	sum := digestOf("hello")
	got, err := Done{FileIndex: 0, HashAlg: HashSHA256, Digest: sum}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 37 {
		t.Fatalf("len = %d, want 37", len(got))
	}
	want := append([]byte{0, 0, 0, 0, 1}, sum[:]...)
	if !bytes.Equal(got, want) {
		t.Fatalf("wire\n got %x\nwant %x", got, want)
	}
	// Known SHA-256("hello"), so the test does not only compare the code with itself.
	const hello = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if x := bytesToHex(got[5:]); x != hello {
		t.Fatalf("digest bytes = %s, want %s", x, hello)
	}
}

func bytesToHex(b []byte) string {
	const hexd = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, hexd[c>>4], hexd[c&0xF])
	}
	return string(out)
}

func TestDoneRoundTrip(t *testing.T) {
	tests := []Done{
		{FileIndex: 0, HashAlg: HashSHA256, Digest: digestOf("hello")},
		{FileIndex: 1, HashAlg: HashSHA256, Digest: digestOf("abc")},
		{FileIndex: 0xFFFFFFFE, HashAlg: HashSHA256},
		{FileIndex: TransferComplete, HashAlg: HashSHA256},
		{FileIndex: 3, HashAlg: 0xFF, Digest: digestOf("x")}, // unknown alg must still decode
	}
	for _, in := range tests {
		b, err := in.Marshal()
		if err != nil {
			t.Fatalf("%d: Marshal: %v", in.FileIndex, err)
		}
		out, err := UnmarshalDone(b)
		if err != nil {
			t.Fatalf("%d: Unmarshal: %v", in.FileIndex, err)
		}
		if out != in {
			t.Fatalf("got %+v, want %+v", out, in)
		}
	}
}

func TestDoneIsComplete(t *testing.T) {
	if !(Done{FileIndex: TransferComplete}).IsComplete() {
		t.Fatal("sentinel index not reported complete")
	}
	if TransferComplete != 0xFFFFFFFF {
		t.Fatalf("TransferComplete = %#x, want 0xFFFFFFFF", uint32(TransferComplete))
	}
	for _, i := range []uint32{0, 1, 0xFFFFFFFE} {
		if (Done{FileIndex: i}).IsComplete() {
			t.Fatalf("index %d reported complete", i)
		}
	}
}

func TestDoneUnmarshalTruncated(t *testing.T) {
	full, _ := Done{FileIndex: 1, HashAlg: HashSHA256, Digest: digestOf("abc")}.Marshal()
	for n := 0; n < len(full); n++ {
		_, err := UnmarshalDone(full[:n])
		if !errors.Is(err, ErrShortMessage) {
			t.Errorf("len %d: err = %v, want ErrShortMessage", n, err)
		}
	}
}

// Extra bytes must be an error. A decoder that returns (Done{}, nil) here would
// look like "file 0 done, all-zero digest".
func TestDoneUnmarshalTrailingBytes(t *testing.T) {
	b, _ := Done{FileIndex: 1, HashAlg: HashSHA256, Digest: digestOf("abc")}.Marshal()
	got, err := UnmarshalDone(append(b, 0))
	if !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("err = %v (result %+v), want ErrTrailingBytes", err, got)
	}
}

func TestDoneUnmarshalErrorReturnsZeroValue(t *testing.T) {
	got, err := UnmarshalDone(make([]byte, 36))
	if err == nil {
		t.Fatal("expected an error for a 36-byte DONE")
	}
	if got != (Done{}) {
		t.Fatalf("got %+v on error, want zero Done", got)
	}
}

func TestDoneDigestDoesNotAliasInput(t *testing.T) {
	sum := digestOf("abc")
	b, _ := Done{FileIndex: 1, HashAlg: HashSHA256, Digest: sum}.Marshal()
	d, err := UnmarshalDone(b)
	if err != nil {
		t.Fatal(err)
	}
	for i := range b {
		b[i] = 0xFF
	}
	if d.Digest != sum {
		t.Fatal("digest changed when the input buffer was reused")
	}
}

func TestDoneThroughFrames(t *testing.T) {
	var wire bytes.Buffer
	w := NewWriter(&wire)
	in := Done{FileIndex: TransferComplete, HashAlg: HashSHA256}
	p, _ := in.Marshal()
	if err := w.Write(TypeDone, p); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	typ, payload, err := NewReader(&wire).Read()
	if err != nil || typ != TypeDone {
		t.Fatalf("typ %d err %v", typ, err)
	}
	out, err := UnmarshalDone(payload)
	if err != nil || !out.IsComplete() {
		t.Fatalf("out %+v err %v", out, err)
	}
}

func FuzzUnmarshalDone(f *testing.F) {
	seed, _ := Done{FileIndex: 1, HashAlg: HashSHA256, Digest: digestOf("abc")}.Marshal()
	f.Add(seed)
	f.Add(make([]byte, 37))
	f.Add(make([]byte, 38))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := UnmarshalDone(data)
		if err != nil {
			return
		}
		got, err := d.Marshal()
		if err != nil {
			t.Fatalf("decoded done does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %x\nwant %x", got, data)
		}
	})
}
