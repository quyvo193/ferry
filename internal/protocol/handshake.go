package protocol

import (
	"errors"
	"fmt"
)

const (
	Version uint16 = 1
)

var ErrVersionMismatch = errors.New("protocol: version mismatch")

var ErrUnexpectedMessage = errors.New("protocol: unexpected message type")

func Handshake(r *Reader, w *Writer, local Hello) (Hello, error) {
	payload, err := local.Marshal()
	if err != nil {
		return Hello{}, err
	}
	if err := w.Write(TypeHello, payload); err != nil {
		return Hello{}, err
	}
	if err := w.Flush(); err != nil {
		return Hello{}, err
	}

	typ, payload, err := r.Read()
	if err != nil {
		return Hello{}, err
	}
	if typ != TypeHello {
		return Hello{}, fmt.Errorf("%w: got %d, want %d", ErrUnexpectedMessage, typ, TypeHello)
	}

	remote, err := UnmarshalHello(payload)
	if err != nil {
		return Hello{}, err
	}
	if remote.Version != local.Version {
		return Hello{}, fmt.Errorf("%w: peer %d, ours %d", ErrVersionMismatch, remote.Version, local.Version)
	}
	return remote, nil
}
