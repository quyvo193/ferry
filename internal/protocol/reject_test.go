package protocol

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRejectErrorWireFormat(t *testing.T) {
	want := []byte{0x00, 0x01, 0x00, 0x02, 'h', 'i'}

	got, err := Reject{Code: 1, Message: "hi"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Reject wire\n got %v\nwant %v", got, want)
	}

	got, err = ErrorMsg{Code: 1, Message: "hi"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("ErrorMsg wire\n got %v\nwant %v", got, want)
	}
}

func TestRejectRoundTrip(t *testing.T) {
	tests := []Reject{
		{Code: RejectDeclined, Message: "declined"},
		{Code: RejectTimeout, Message: "no answer in 30s"},
		{Code: RejectUntrusted, Message: ""},
		{Code: RejectBadOffer, Message: "entry 3: path escapes target"},
		{Code: 0, Message: "zero code"},
		{Code: 5, Message: "reserved code"},
		{Code: 0xFFFF, Message: "unknown code from a newer peer"},
		{Code: 1, Message: "héllo ✓ 日本語"},
	}
	for _, in := range tests {
		b, err := in.Marshal()
		if err != nil {
			t.Fatalf("%+v: Marshal: %v", in, err)
		}
		out, err := UnmarshalReject(b)
		if err != nil {
			t.Fatalf("%+v: Unmarshal: %v", in, err)
		}
		if out != in {
			t.Fatalf("got %+v, want %+v", out, in)
		}
	}
}

func TestErrorMsgRoundTrip(t *testing.T) {
	tests := []ErrorMsg{
		{Code: ErrCodeVersion, Message: "version 2 not supported"},
		{Code: ErrCodeHashMismatch, Message: "file 1: digest mismatch"},
		{Code: ErrCodeIO, Message: ""},
		{Code: ErrCodeProtocol, Message: "unexpected DATA before ACCEPT"},
		{Code: 0xFFFF, Message: "unknown code"},
	}
	for _, in := range tests {
		b, err := in.Marshal()
		if err != nil {
			t.Fatalf("%+v: Marshal: %v", in, err)
		}
		out, err := UnmarshalErrorMsg(b)
		if err != nil {
			t.Fatalf("%+v: Unmarshal: %v", in, err)
		}
		if out != in {
			t.Fatalf("got %+v, want %+v", out, in)
		}
	}
}

// REJECT and ERROR share a layout; only the frame type byte tells them apart.
func TestRejectAndErrorShareLayout(t *testing.T) {
	r, _ := Reject{Code: 7, Message: "same"}.Marshal()
	e, _ := ErrorMsg{Code: 7, Message: "same"}.Marshal()
	if !bytes.Equal(r, e) {
		t.Fatalf("payloads differ: %v vs %v", r, e)
	}
}

func TestRejectErrorEmptyMessage(t *testing.T) {
	b, err := Reject{Code: 3}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, []byte{0, 3, 0, 0}) {
		t.Fatalf("got %v, want code + zero-length string", b)
	}
}

func TestRejectErrorMessageLimit(t *testing.T) {
	ok := strings.Repeat("x", 65535)
	b, err := Reject{Code: 1, Message: ok}.Marshal()
	if err != nil {
		t.Fatalf("65535-byte message rejected: %v", err)
	}
	got, err := UnmarshalReject(b)
	if err != nil || got.Message != ok {
		t.Fatalf("65535-byte message did not round-trip: %v", err)
	}

	tooLong := strings.Repeat("x", 65536)
	if _, err := (Reject{Code: 1, Message: tooLong}).Marshal(); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("Reject err = %v, want ErrStringTooLong", err)
	}
	if _, err := (ErrorMsg{Code: 1, Message: tooLong}).Marshal(); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("ErrorMsg err = %v, want ErrStringTooLong", err)
	}
}

func TestRejectErrorUnmarshalTruncated(t *testing.T) {
	full, _ := Reject{Code: 1, Message: "hello"}.Marshal()
	for n := 0; n < len(full); n++ {
		if _, err := UnmarshalReject(full[:n]); !errors.Is(err, ErrShortMessage) {
			t.Errorf("Reject len %d: err = %v, want ErrShortMessage", n, err)
		}
		if _, err := UnmarshalErrorMsg(full[:n]); !errors.Is(err, ErrShortMessage) {
			t.Errorf("ErrorMsg len %d: err = %v, want ErrShortMessage", n, err)
		}
	}
}

func TestRejectErrorUnmarshalTrailingBytes(t *testing.T) {
	b, _ := Reject{Code: 1, Message: "hi"}.Marshal()
	b = append(b, 0)
	if _, err := UnmarshalReject(b); !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("Reject err = %v, want ErrTrailingBytes", err)
	}
	if _, err := UnmarshalErrorMsg(b); !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("ErrorMsg err = %v, want ErrTrailingBytes", err)
	}
}

// A length prefix longer than what is left must fail, not read past the end.
func TestRejectErrorUnmarshalLyingLength(t *testing.T) {
	b := []byte{0, 1, 0xFF, 0xFF, 'a'}
	if _, err := UnmarshalReject(b); !errors.Is(err, ErrShortMessage) {
		t.Fatalf("err = %v, want ErrShortMessage", err)
	}
}

// The decoded message must not alias the reader's reusable buffer.
func TestRejectUnmarshalDoesNotAliasInput(t *testing.T) {
	b, _ := Reject{Code: 1, Message: "abc"}.Marshal()
	r, err := UnmarshalReject(b)
	if err != nil {
		t.Fatal(err)
	}
	for i := range b {
		b[i] = 'Z'
	}
	if r.Message != "abc" {
		t.Fatalf("message changed with the input buffer: %q", r.Message)
	}
}

func FuzzUnmarshalReject(f *testing.F) {
	seed, _ := Reject{Code: 1, Message: "declined"}.Marshal()
	f.Add(seed)
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := UnmarshalReject(data)
		if err != nil {
			return
		}
		got, err := r.Marshal()
		if err != nil {
			t.Fatalf("decoded reject does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}

func FuzzUnmarshalErrorMsg(f *testing.F) {
	seed, _ := ErrorMsg{Code: 2, Message: "digest mismatch"}.Marshal()
	f.Add(seed)
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		e, err := UnmarshalErrorMsg(data)
		if err != nil {
			return
		}
		got, err := e.Marshal()
		if err != nil {
			t.Fatalf("decoded error does not re-encode: %v", err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encode mismatch\n got %v\nwant %v", got, data)
		}
	})
}
