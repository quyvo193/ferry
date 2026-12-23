package transfer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/quyvo193/ferry/internal/protocol"
)

func streamFile(w *protocol.Writer, src io.Reader, index uint32, size uint64) error {
	buf := make([]byte, protocol.MaxChunkSize)
	h := sha256.New()

	var sent uint64
	for sent < size {
		n := min(size-sent, uint64(len(buf)))
		_, err := io.ReadFull(src, buf[:n])
		if err != nil {
			return fmt.Errorf("read file: %w", err)
		}
		chunk := buf[:n]
		h.Write(chunk)

		payload, err := protocol.Data{FileIndex: index, Offset: sent, Bytes: chunk}.Marshal()
		if err != nil {
			return fmt.Errorf("encode data: %w", err)
		}
		if err := w.Write(protocol.TypeData, payload); err != nil {
			return fmt.Errorf("send data: %w", err)
		}
		sent += n
	}

	done := protocol.Done{FileIndex: index, HashAlg: protocol.HashSHA256}
	copy(done.Digest[:], h.Sum(nil))
	payload, err := done.Marshal()
	if err != nil {
		return fmt.Errorf("encode done: %w", err)
	}
	if err := w.Write(protocol.TypeDone, payload); err != nil {
		return fmt.Errorf("send done: %w", err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("send done: %w", err)
	}
	return nil
}

func receiveFile(r *protocol.Reader, w *protocol.Writer, dst io.Writer, index uint32, size uint64) error {
	h := sha256.New()
	var received uint64

	for {
		typ, payload, err := r.Read()
		if err != nil {
			return fmt.Errorf("read frame: %w", err)
		}

		switch typ {
		case protocol.TypeData:
			d, err := protocol.UnmarshalData(payload)
			if err != nil {
				return fmt.Errorf("decode data: %w", err)
			}
			if d.FileIndex != index {
				return fmt.Errorf("data for file %d, want %d", d.FileIndex, index)
			}
			if d.Offset != received {
				return fmt.Errorf("data at offset %d, want %d", d.Offset, received)
			}
			if uint64(len(d.Bytes)) > size-received {
				return fmt.Errorf("data overruns file: %d bytes at offset %d, size %d", len(d.Bytes), received, size)
			}
			if _, err := dst.Write(d.Bytes); err != nil {
				return fmt.Errorf("write file: %w", err)
			}
			h.Write(d.Bytes)
			received += uint64(len(d.Bytes))

		case protocol.TypeDone:
			done, err := protocol.UnmarshalDone(payload)
			if err != nil {
				return fmt.Errorf("decode done: %w", err)
			}
			if done.FileIndex != index {
				return fmt.Errorf("done for file %d, want %d", done.FileIndex, index)
			}
			if done.HashAlg != protocol.HashSHA256 {
				return fmt.Errorf("unknown hash algorithm %d", done.HashAlg)
			}
			if received != size {
				return fmt.Errorf("truncated transfer: got %d bytes, want %d", received, size)
			}

			var sum [protocol.DigestSize]byte
			copy(sum[:], h.Sum(nil))
			if sum != done.Digest {
				if p, merr := (protocol.ErrorMsg{Code: protocol.ErrCodeHashMismatch, Message: "hash mismatch"}).Marshal(); merr == nil {
					if w.Write(protocol.TypeError, p) == nil {
						w.Flush()
					}
				}
				return errors.New("hash mismatch")
			}
			return nil

		case protocol.TypeError:
			em, err := protocol.UnmarshalErrorMsg(payload)
			if err != nil {
				return fmt.Errorf("decode error message: %w", err)
			}
			return &protocol.RemoteError{Code: em.Code, Message: em.Message}

		default:
			return fmt.Errorf("%w: got %d, want data or done", protocol.ErrUnexpectedMessage, typ)
		}
	}
}
