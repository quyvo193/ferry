package transfer

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/quyvo193/ferry/internal/protocol"
)

type RejectedError struct {
	Code    uint16
	Message string
}

var (
	ErrInvalidName = errors.New("invalid file name")
	ErrInvalidSize = errors.New("invalid file size")
)

const maxNameLen = 255

// reservedNames are Windows device names. They are reserved case-insensitively
// and with any extension, so "con.txt" is as unusable as "CON".
var reservedNames = func() map[string]struct{} {
	m := map[string]struct{}{"CON": {}, "PRN": {}, "AUX": {}, "NUL": {}}
	for i := '1'; i <= '9'; i++ {
		m["COM"+string(i)] = struct{}{}
		m["LPT"+string(i)] = struct{}{}
	}
	return m
}()

// isSafeName reports whether name is a single path component that is safe to
// create on every supported OS. The Windows rules apply everywhere, because a
// file received on Linux may later be copied to a Windows machine.
func isSafeName(name string) bool {
	if !utf8.ValidString(name) ||
		name == "." ||
		len(name) > maxNameLen ||
		!filepath.IsLocal(name) ||
		strings.ContainsAny(name, `/\<>:"|?*`) ||
		strings.HasSuffix(name, ".") ||
		strings.HasSuffix(name, " ") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return !isReservedName(name)
}

func isReservedName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	_, reserved := reservedNames[strings.ToUpper(strings.TrimRight(base, " "))]
	return reserved
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("rejected (code %d): %s", e.Code, e.Message)
}

func negotiate(r *protocol.Reader, w *protocol.Writer, local protocol.Hello, entries []protocol.Entry) (protocol.Accept, error) {
	if _, err := protocol.Handshake(r, w, local); err != nil {
		return protocol.Accept{}, fmt.Errorf("handshake: %w", err)
	}

	payload, err := protocol.Offer{Entries: entries}.Marshal()
	if err != nil {
		return protocol.Accept{}, fmt.Errorf("encode offer: %w", err)
	}
	if err := w.Write(protocol.TypeOffer, payload); err != nil {
		return protocol.Accept{}, fmt.Errorf("send offer: %w", err)
	}
	if err := w.Flush(); err != nil {
		return protocol.Accept{}, fmt.Errorf("send offer: %w", err)
	}

	typ, reply, err := r.Read()
	if err != nil {
		return protocol.Accept{}, fmt.Errorf("read reply: %w", err)
	}

	switch typ {
	case protocol.TypeAccept:
		acc, err := protocol.UnmarshalAccept(reply)
		if err != nil {
			return protocol.Accept{}, fmt.Errorf("decode accept: %w", err)
		}
		if len(acc.Offsets) != len(entries) {
			return protocol.Accept{}, fmt.Errorf("accept has %d offsets for %d entries", len(acc.Offsets), len(entries))
		}
		return acc, nil
	case protocol.TypeReject:
		rej, err := protocol.UnmarshalReject(reply)
		if err != nil {
			return protocol.Accept{}, fmt.Errorf("decode reject: %w", err)
		}
		return protocol.Accept{}, &RejectedError{Code: rej.Code, Message: rej.Message}
	case protocol.TypeError:
		em, err := protocol.UnmarshalErrorMsg(reply)
		if err != nil {
			return protocol.Accept{}, fmt.Errorf("decode error message: %w", err)
		}
		return protocol.Accept{}, &protocol.RemoteError{Code: em.Code, Message: em.Message}
	default:
		return protocol.Accept{}, fmt.Errorf("%w: got %d, want accept or reject", protocol.ErrUnexpectedMessage, typ)
	}
}

func checkOffer(o protocol.Offer) error {
	if len(o.Entries) != 1 {
		return errors.New("only one file per transfer is supported")
	}
	e := o.Entries[0]
	if e.Kind != protocol.KindFile {
		return errors.New("only files are supported, not directories")
	}
	if !isSafeName(e.Path) {
		return fmt.Errorf("%w: %q", ErrInvalidName, e.Path)
	}
	if e.Size > math.MaxInt64 {
		return fmt.Errorf("%w: %d", ErrInvalidSize, e.Size)
	}
	return nil
}

func sendReject(w *protocol.Writer, code uint16, msg string) error {
	payload, err := protocol.Reject{Code: code, Message: msg}.Marshal()
	if err != nil {
		return fmt.Errorf("encode reject: %w", err)
	}
	if err := w.Write(protocol.TypeReject, payload); err != nil {
		return fmt.Errorf("send reject: %w", err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("send reject: %w", err)
	}
	return nil
}

func answerOffer(r *protocol.Reader, w *protocol.Writer, local protocol.Hello,
	vet func(protocol.Offer) (code uint16, err error)) (protocol.Offer, error) {
	if _, err := protocol.Handshake(r, w, local); err != nil {
		return protocol.Offer{}, fmt.Errorf("handshake: %w", err)
	}
	typ, payload, err := r.Read()
	if err != nil {
		return protocol.Offer{}, fmt.Errorf("read offer: %w", err)
	}

	switch typ {
	case protocol.TypeOffer:
	case protocol.TypeError:
		em, err := protocol.UnmarshalErrorMsg(payload)
		if err != nil {
			return protocol.Offer{}, fmt.Errorf("decode error message: %w", err)
		}
		return protocol.Offer{}, &protocol.RemoteError{Code: em.Code, Message: em.Message}
	default:
		return protocol.Offer{}, fmt.Errorf("%w: got %d, want offer", protocol.ErrUnexpectedMessage, typ)
	}

	offer, err := protocol.UnmarshalOffer(payload)
	if err != nil {
		err = fmt.Errorf("decode offer: %w", err)
		if serr := sendReject(w, protocol.RejectBadOffer, "malformed offer"); serr != nil {
			return protocol.Offer{}, errors.Join(err, serr)
		}
		return protocol.Offer{}, err
	}

	if err := checkOffer(offer); err != nil {
		if serr := sendReject(w, protocol.RejectBadOffer, err.Error()); serr != nil {
			return protocol.Offer{}, errors.Join(err, serr)
		}
		return protocol.Offer{}, err
	}

	if vet != nil {
		code, err := vet(offer)
		if err != nil {
			if serr := sendReject(w, code, err.Error()); serr != nil {
				return protocol.Offer{}, errors.Join(err, serr)
			}
			return protocol.Offer{}, err
		}
	}

	acc, err := protocol.Accept{Offsets: make([]uint64, len(offer.Entries))}.Marshal()
	if err != nil {
		return protocol.Offer{}, fmt.Errorf("encode accept: %w", err)
	}
	if err := w.Write(protocol.TypeAccept, acc); err != nil {
		return protocol.Offer{}, fmt.Errorf("send accept: %w", err)
	}
	if err := w.Flush(); err != nil {
		return protocol.Offer{}, fmt.Errorf("send accept: %w", err)
	}
	return offer, nil
}

func entryFromInfo(fi os.FileInfo) (protocol.Entry, error) {
	if !fi.Mode().IsRegular() {
		return protocol.Entry{}, fmt.Errorf("%s: not a regular file", fi.Name())
	}
	if !isSafeName(fi.Name()) {
		return protocol.Entry{}, fmt.Errorf("%w: %q", ErrInvalidName, fi.Name())
	}
	return protocol.Entry{Path: fi.Name(), Kind: protocol.KindFile, Size: uint64(fi.Size()), Mode: uint32(fi.Mode().Perm())}, nil
}
