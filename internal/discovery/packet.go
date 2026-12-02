package discovery

import (
	"encoding/binary"
	"errors"
	"unicode/utf8"
)

type Kind uint8

const (
	KindAnnounce Kind = iota + 1
	KindQuery
	KindBye
)

const (
	Version       = 1
	MaxPacketSize = 512
)

type Packet struct {
	Kind        Kind
	DeviceID    string
	Name        string
	TCPPort     uint16
	Fingerprint string
}

var magic = [4]byte{'F', 'R', 'R', 'Y'}

var (
	ErrTooShort     = errors.New("discovery: packet too short")
	ErrTooLarge     = errors.New("discovery: packet too large")
	ErrBadMagic     = errors.New("discovery: bad magic")
	ErrBadVersion   = errors.New("discovery: unsupported version")
	ErrBadKind      = errors.New("discovery: unknown kind")
	ErrEmptyID      = errors.New("discovery: empty device id")
	ErrFieldTooLong = errors.New("discovery: field too long")
	ErrTrailing     = errors.New("discovery: trailing bytes")
	ErrBadText      = errors.New("discovery: invalid text")
)

func appendStr(b []byte, s string) []byte {
	b = append(b, byte(len(s)))
	return append(b, s...)
}

func (p Packet) Encode() ([]byte, error) {
	if p.Kind < KindAnnounce || p.Kind > KindBye {
		return nil, ErrBadKind
	}
	if p.DeviceID == "" {
		return nil, ErrEmptyID
	}
	for _, s := range []string{p.DeviceID, p.Name, p.Fingerprint} {
		if len(s) > 255 {
			return nil, ErrFieldTooLong
		}
	}
	if !validText(p.DeviceID) || !validText(p.Name) || !validText(p.Fingerprint) {
		return nil, ErrBadText
	}

	b := make([]byte, 0, 64)
	b = append(b, magic[:]...)
	b = append(b, Version, byte(p.Kind))
	b = appendStr(b, p.DeviceID)
	b = appendStr(b, p.Name)
	b = binary.BigEndian.AppendUint16(b, p.TCPPort)
	b = appendStr(b, p.Fingerprint)

	if len(b) > MaxPacketSize {
		return nil, ErrTooLarge
	}
	return b, nil
}

func readStr(b []byte) (string, []byte, error) {
	if len(b) < 1 {
		return "", nil, ErrTooShort
	}
	n := int(b[0])
	if len(b) < 1+n {
		return "", nil, ErrTooShort
	}
	return string(b[1 : 1+n]), b[1+n:], nil
}

func readU16(b []byte) (uint16, []byte, error) {
	if len(b) < 2 {
		return 0, nil, ErrTooShort
	}
	return binary.BigEndian.Uint16(b), b[2:], nil
}

func validText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f { // control characters
			return false
		}
	}
	return true
}

func Decode(b []byte) (Packet, error) {
	if len(b) > MaxPacketSize {
		return Packet{}, ErrTooLarge
	}
	if len(b) < 6 {
		return Packet{}, ErrTooShort
	}
	if [4]byte(b[:4]) != magic {
		return Packet{}, ErrBadMagic
	}
	if b[4] != Version {
		return Packet{}, ErrBadVersion
	}
	kind := Kind(b[5])
	if kind < KindAnnounce || kind > KindBye {
		return Packet{}, ErrBadKind
	}

	p := Packet{Kind: kind}
	rest := b[6:]
	var err error

	if p.DeviceID, rest, err = readStr(rest); err != nil {
		return Packet{}, err
	}
	if p.Name, rest, err = readStr(rest); err != nil {
		return Packet{}, err
	}
	if p.TCPPort, rest, err = readU16(rest); err != nil {
		return Packet{}, err
	}
	if p.Fingerprint, rest, err = readStr(rest); err != nil {
		return Packet{}, err
	}
	if len(rest) != 0 {
		return Packet{}, ErrTrailing
	}
	if p.DeviceID == "" {
		return Packet{}, ErrEmptyID
	}
	if !validText(p.DeviceID) || !validText(p.Name) || !validText(p.Fingerprint) {
		return Packet{}, ErrBadText
	}
	return p, nil
}
