package transfer

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/quyvo193/ferry/internal/protocol"
)

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// encode runs streamFile into memory and returns the exact bytes it put on the wire.
func encode(t *testing.T, index uint32, data []byte) []byte {
	t.Helper()
	var wire bytes.Buffer
	if err := streamFile(protocol.NewWriter(&wire), bytes.NewReader(data), index, uint64(len(data))); err != nil {
		t.Fatalf("streamFile: %v", err)
	}
	return wire.Bytes()
}

// frame is one hand-built wire frame, for tests that play a misbehaving sender.
type frame struct {
	typ     protocol.MsgType
	payload []byte
}

func dataFrame(t *testing.T, index uint32, offset uint64, b []byte) frame {
	t.Helper()
	p, err := protocol.Data{FileIndex: index, Offset: offset, Bytes: b}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return frame{protocol.TypeData, p}
}

func doneFrame(t *testing.T, d protocol.Done) frame {
	t.Helper()
	p, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return frame{protocol.TypeDone, p}
}

func validDone(t *testing.T, index uint32, data []byte) frame {
	return doneFrame(t, protocol.Done{FileIndex: index, HashAlg: protocol.HashSHA256, Digest: sha256.Sum256(data)})
}

func wireOf(t *testing.T, frames ...frame) []byte {
	t.Helper()
	var wire bytes.Buffer
	w := protocol.NewWriter(&wire)
	for _, f := range frames {
		if err := w.Write(f.typ, f.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return wire.Bytes()
}

// receive feeds wire to receiveFile and returns what it wrote to dst, what it
// sent back to the sender, and its error.
func receive(wire []byte, index uint32, size uint64) (got []byte, reply []byte, err error) {
	var dst, back bytes.Buffer
	err = receiveFile(protocol.NewReader(bytes.NewReader(wire)), protocol.NewWriter(&back), &dst, index, size)
	return dst.Bytes(), back.Bytes(), err
}

func TestStreamRoundTripOverTCP(t *testing.T) {
	sizes := []int{
		0,
		1,
		protocol.MaxChunkSize - 1,
		protocol.MaxChunkSize,
		protocol.MaxChunkSize + 1,
		2*protocol.MaxChunkSize + 17,
	}
	for _, size := range sizes {
		t.Run("size_"+strconv.Itoa(size), func(t *testing.T) {
			data := randomBytes(t, size)
			s, r := peerPair(t)

			errc := make(chan error, 1)
			go func() { errc <- streamFile(s.w, bytes.NewReader(data), 3, uint64(size)) }()

			var dst bytes.Buffer
			if err := receiveFile(r.r, r.w, &dst, 3, uint64(size)); err != nil {
				t.Fatalf("receiveFile: %v", err)
			}
			if err := <-errc; err != nil {
				t.Fatalf("streamFile: %v", err)
			}
			if !bytes.Equal(dst.Bytes(), data) {
				t.Error("received bytes differ from sent bytes")
			}
		})
	}
}

func TestReceiveDetectsCorruptedByte(t *testing.T) {
	data := randomBytes(t, 100_000)
	wire := encode(t, 0, data)
	wire[len(wire)/2] ^= 0xff // lands inside the DATA payload

	got, reply, err := receive(wire, 0, uint64(len(data)))
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v, want hash mismatch", err)
	}
	if bytes.Equal(got, data) {
		t.Error("corruption was not applied to the received bytes")
	}

	// The receiver should have told the sender why.
	typ, payload, rerr := protocol.NewReader(bytes.NewReader(reply)).Read()
	if rerr != nil {
		t.Fatalf("reading reply: %v", rerr)
	}
	if typ != protocol.TypeError {
		t.Fatalf("reply type = %d, want error", typ)
	}
	em, err := protocol.UnmarshalErrorMsg(payload)
	if err != nil {
		t.Fatal(err)
	}
	if em.Code != protocol.ErrCodeHashMismatch {
		t.Errorf("error code = %d, want %d", em.Code, protocol.ErrCodeHashMismatch)
	}
}

func TestReceiveWrongDigest(t *testing.T) {
	data := randomBytes(t, 10)
	wire := wireOf(t,
		dataFrame(t, 0, 0, data),
		doneFrame(t, protocol.Done{FileIndex: 0, HashAlg: protocol.HashSHA256}), // zero digest
	)
	if _, _, err := receive(wire, 0, uint64(len(data))); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v, want hash mismatch", err)
	}
}

func TestReceiveStreamCutOff(t *testing.T) {
	wire := encode(t, 0, randomBytes(t, 5000))
	_, _, err := receive(wire[:len(wire)-10], 0, 5000) // lose the end of DONE
	if err == nil {
		t.Fatal("cut-off stream was accepted")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		t.Errorf("err = %v, want an EOF error", err)
	}
}

func TestReceiveTruncatedTransfer(t *testing.T) {
	// The sender finishes cleanly after 100 bytes, but we were promised 200.
	wire := encode(t, 0, randomBytes(t, 100))
	if _, _, err := receive(wire, 0, 200); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("err = %v, want truncated transfer", err)
	}
}

func TestReceiveOverrun(t *testing.T) {
	// The sender sends 100 bytes but we only agreed to 50.
	wire := encode(t, 0, randomBytes(t, 100))
	got, _, err := receive(wire, 0, 50)
	if err == nil || !strings.Contains(err.Error(), "overrun") {
		t.Fatalf("err = %v, want overrun", err)
	}
	if len(got) != 0 {
		t.Errorf("wrote %d bytes of an overrunning chunk, want 0", len(got))
	}
}

func TestReceiveWrongIndex(t *testing.T) {
	data := randomBytes(t, 10)
	tests := []struct {
		name string
		wire []byte
	}{
		{"data", wireOf(t, dataFrame(t, 1, 0, data), validDone(t, 0, data))},
		{"done", wireOf(t, dataFrame(t, 0, 0, data), validDone(t, 1, data))},
		{"transfer complete sentinel", wireOf(t, dataFrame(t, 0, 0, data),
			doneFrame(t, protocol.Done{FileIndex: protocol.TransferComplete, HashAlg: protocol.HashSHA256}))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := receive(tt.wire, 0, uint64(len(data))); err == nil {
				t.Error("wrong file index was accepted")
			}
		})
	}
}

func TestReceiveWrongOffset(t *testing.T) {
	data := randomBytes(t, 10)
	tests := []struct {
		name string
		wire []byte
	}{
		{"skipped ahead", wireOf(t, dataFrame(t, 0, 5, data[:5]), validDone(t, 0, data))},
		{"repeated chunk", wireOf(t,
			dataFrame(t, 0, 0, data[:5]),
			dataFrame(t, 0, 0, data[:5]),
			validDone(t, 0, data))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := receive(tt.wire, 0, uint64(len(data))); err == nil || !strings.Contains(err.Error(), "offset") {
				t.Fatalf("err = %v, want an offset error", err)
			}
		})
	}
}

func TestReceiveUnknownHashAlgorithm(t *testing.T) {
	data := randomBytes(t, 10)
	wire := wireOf(t,
		dataFrame(t, 0, 0, data),
		doneFrame(t, protocol.Done{FileIndex: 0, HashAlg: protocol.HashSHA256 + 1, Digest: sha256.Sum256(data)}),
	)
	if _, _, err := receive(wire, 0, uint64(len(data))); err == nil || !strings.Contains(err.Error(), "hash algorithm") {
		t.Fatalf("err = %v, want unknown hash algorithm", err)
	}
}

func TestReceivePeerError(t *testing.T) {
	p, err := protocol.ErrorMsg{Code: protocol.ErrCodeIO, Message: "disk on fire"}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	wire := wireOf(t, dataFrame(t, 0, 0, []byte("abc")), frame{protocol.TypeError, p})

	_, _, err = receive(wire, 0, 10)
	var re *protocol.RemoteError
	if !errors.As(err, &re) || re.Code != protocol.ErrCodeIO || re.Message != "disk on fire" {
		t.Fatalf("err = %v, want *protocol.RemoteError{IO, disk on fire}", err)
	}
}

func TestReceiveUnexpectedMessage(t *testing.T) {
	wire := wireOf(t, frame{protocol.TypeAccept, []byte{0, 0}})
	if _, _, err := receive(wire, 0, 10); !errors.Is(err, protocol.ErrUnexpectedMessage) {
		t.Fatalf("err = %v, want ErrUnexpectedMessage", err)
	}
}

func TestReceiveEmptyFile(t *testing.T) {
	wire := wireOf(t, validDone(t, 0, nil))
	got, _, err := receive(wire, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("wrote %d bytes for an empty file", len(got))
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestReceiveDestinationWriteFails(t *testing.T) {
	data := randomBytes(t, 10)
	wire := encode(t, 0, data)
	err := receiveFile(protocol.NewReader(bytes.NewReader(wire)), protocol.NewWriter(io.Discard), failWriter{}, 0, uint64(len(data)))
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want the destination's write error", err)
	}
}

func TestStreamSourceShorterThanSize(t *testing.T) {
	var wire bytes.Buffer
	err := streamFile(protocol.NewWriter(&wire), bytes.NewReader(make([]byte, 10)), 0, 100)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short source: err = %v, want ErrUnexpectedEOF", err)
	}

	err = streamFile(protocol.NewWriter(&wire), bytes.NewReader(nil), 0, 100)
	if !errors.Is(err, io.EOF) {
		t.Errorf("empty source: err = %v, want EOF", err)
	}
}

func TestStreamDestinationWriteFails(t *testing.T) {
	err := streamFile(protocol.NewWriter(failWriter{}), bytes.NewReader(make([]byte, 10)), 0, 10)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want the connection's write error", err)
	}
}

func TestStreamEmitsFramesInOrder(t *testing.T) {
	data := randomBytes(t, 2*protocol.MaxChunkSize+5)
	r := protocol.NewReader(bytes.NewReader(encode(t, 7, data)))

	var offset uint64
	for i := 0; i < 3; i++ {
		typ, payload, err := r.Read()
		if err != nil || typ != protocol.TypeData {
			t.Fatalf("frame %d: type=%d err=%v, want data", i, typ, err)
		}
		d, err := protocol.UnmarshalData(payload)
		if err != nil {
			t.Fatal(err)
		}
		if d.FileIndex != 7 || d.Offset != offset {
			t.Errorf("frame %d: index=%d offset=%d, want 7/%d", i, d.FileIndex, d.Offset, offset)
		}
		offset += uint64(len(d.Bytes))
	}
	if offset != uint64(len(data)) {
		t.Errorf("DATA frames covered %d bytes, want %d", offset, len(data))
	}

	typ, payload, err := r.Read()
	if err != nil || typ != protocol.TypeDone {
		t.Fatalf("last frame: type=%d err=%v, want done", typ, err)
	}
	done, err := protocol.UnmarshalDone(payload)
	if err != nil {
		t.Fatal(err)
	}
	if done.FileIndex != 7 || done.HashAlg != protocol.HashSHA256 || done.Digest != sha256.Sum256(data) {
		t.Errorf("done = %+v", done)
	}
	if _, _, err := r.Read(); !errors.Is(err, io.EOF) {
		t.Errorf("after DONE: err = %v, want EOF", err)
	}
}
