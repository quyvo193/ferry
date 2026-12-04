package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

var ErrShortMessage = errors.New("protocol: message too short")
var ErrTrailingBytes = errors.New("protocol: trailing bytes after message")
var ErrStringTooLong = errors.New("protocol: string too long")
var ErrBadMagic = errors.New("protocol: bad magic")

type MsgType byte

type decoder struct {
	b   []byte
	err error
}

type Hello struct {
	Version  uint16
	DeviceID string
	Name     string
}

const (
	TypeHello  MsgType = 1
	TypeOffer  MsgType = 2
	TypeAccept MsgType = 3
	TypeReject MsgType = 4
	TypeData   MsgType = 5
	TypeDone   MsgType = 6
	TypeError  MsgType = 7
)

const helloMagic = "FRRY"

func (d *decoder) u16() uint16 {
	if d.err != nil {
		return 0
	}
	if len(d.b) < 2 {
		d.err = ErrShortMessage
		return 0
	}
	v := binary.BigEndian.Uint16(d.b[:2])
	d.b = d.b[2:]
	return v
}

func (d *decoder) u32() uint32 {
	if d.err != nil {
		return 0
	}
	if len(d.b) < 4 {
		d.err = ErrShortMessage
		return 0
	}
	v := binary.BigEndian.Uint32(d.b[:4])
	d.b = d.b[4:]
	return v
}

func (d *decoder) u64() uint64 {
	if d.err != nil {
		return 0
	}
	if len(d.b) < 8 {
		d.err = ErrShortMessage
		return 0
	}
	v := binary.BigEndian.Uint64(d.b[:8])
	d.b = d.b[8:]
	return v
}

func (d *decoder) str() string {
	if d.err != nil {
		return ""
	}
	if len(d.b) < 2 {
		d.err = ErrShortMessage
		return ""
	}
	n := int(binary.BigEndian.Uint16(d.b[:2]))
	d.b = d.b[2:]
	if len(d.b) < n {
		d.err = ErrShortMessage
		return ""
	}
	s := string(d.b[:n])
	d.b = d.b[n:]
	return s
}

func (d *decoder) finish() error {
	if d.err != nil {
		return d.err
	}
	if len(d.b) > 0 {
		return ErrTrailingBytes
	}
	return nil
}

func appendString(b []byte, s string) ([]byte, error) {
	if len(s) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: %d bytes", ErrStringTooLong, len(s))
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...), nil
}

func (h Hello) Marshal() ([]byte, error) {
	b := make([]byte, 0, len(helloMagic)+2+len(h.DeviceID)+len(h.Name)+4)
	b = append(b, helloMagic...)
	b = binary.BigEndian.AppendUint16(b, h.Version)
	b, err := appendString(b, h.DeviceID)
	if err != nil {
		return nil, err
	}
	b, err = appendString(b, h.Name)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func UnmarshalHello(b []byte) (Hello, error) {
	if len(b) < len(helloMagic) {
		return Hello{}, ErrShortMessage
	}
	if string(b[:len(helloMagic)]) != helloMagic {
		return Hello{}, ErrBadMagic
	}
	d := decoder{b: b[len(helloMagic):]}
	h := Hello{
		Version:  d.u16(),
		DeviceID: d.str(),
		Name:     d.str(),
	}
	if err := d.finish(); err != nil {
		return Hello{}, err
	}
	return h, nil
}
