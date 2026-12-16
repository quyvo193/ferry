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

type RemoteError struct {
	Code    uint16
	Message string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("protocol: peer error (code %d): %s", e.Code, e.Message)
}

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
	if typ == TypeError {
		em, err := UnmarshalErrorMsg(payload)
		if err != nil {
			return Hello{}, err
		}
		return Hello{}, &RemoteError{Code: em.Code, Message: em.Message}
	}
	if typ != TypeHello {
		return Hello{}, fmt.Errorf("%w: got %d, want %d", ErrUnexpectedMessage, typ, TypeHello)
	}

	remote, err := UnmarshalHello(payload)
	if err != nil {
		return Hello{}, err
	}
	if remote.Version != local.Version {
		msg := fmt.Sprintf("version mismatch: we speak %d, you speak %d", local.Version, remote.Version)

		if p, merr := (ErrorMsg{Code: ErrCodeVersion, Message: msg}).Marshal(); merr == nil {
			if w.Write(TypeError, p) == nil {
				_ = w.Flush()
			}
		}
		return Hello{}, fmt.Errorf("%w: peer %d, ours %d", ErrVersionMismatch, remote.Version, local.Version)
	}
	return remote, nil
}
