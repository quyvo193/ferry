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
var ErrOfferTooLarge = errors.New("protocol: offer too large")
var ErrPathTooLong = errors.New("protocol: path too long")
var ErrBadKind = errors.New("protocol: invalid entry kind")
var ErrEmptyPath = errors.New("protocol: empty path")
var ErrBadMode = errors.New("protocol: invalid mode bits")
var ErrAcceptTooLarge = errors.New("protocol: accept too large")
var ErrChunkTooLarge = errors.New("protocol: data chunk too large")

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

type Reject struct {
	Code    uint16
	Message string
}

type ErrorMsg struct {
	Code    uint16
	Message string
}

type Kind byte

const (
	KindFile Kind = 1
	KindDir  Kind = 2
)

const (
	RejectDeclined  = 1
	RejectTimeout   = 2
	RejectUntrusted = 3
	RejectBadOffer  = 7
	// 4-6 are reserved for future use.
)

const (
	ErrCodeVersion      = 1
	ErrCodeHashMismatch = 2
	ErrCodeIO           = 3
	ErrCodeProtocol     = 4
)

const MaxChunkSize = 1 << 20
const HashSHA256 uint8 = 1
const DigestSize = 32
const TransferComplete uint32 = 0xFFFFFFFF

type Entry struct {
	Path string // relative, always forward slashes on the wire
	Kind Kind
	Size uint64 // 0 for directories
	Mode uint32 // permission bits (e.g. 0644); ignored on Windows
}

type Offer struct {
	Entries []Entry
}

type Accept struct {
	Offsets []uint64
}

type Data struct {
	FileIndex uint32
	Offset    uint64
	Bytes     []byte
}

type Done struct {
	FileIndex uint32
	HashAlg   uint8
	Digest    [32]byte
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
const MaxPathLen = 4096
const minEntrySize = 15
const modeMask = 0o777

func (d *decoder) bytes(n int) []byte {
	if d.err != nil {
		return nil
	}
	b := d.b
	if len(b) < n || n < 0 {
		d.err = ErrShortMessage
		return nil
	}
	d.b = d.b[n:]
	return b[:n:n]
}

func (d *decoder) u8() uint8 {
	if d.err != nil {
		return 0
	}
	if len(d.b) < 1 {
		d.err = ErrShortMessage
		return 0
	}
	v := d.b[0]
	d.b = d.b[1:]
	return v
}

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

func (o Offer) Marshal() ([]byte, error) {
	b := make([]byte, 0, 4+len(o.Entries)*40) // capacity guess: avoids regrowing; length starts at 0
	b = binary.BigEndian.AppendUint32(b, uint32(len(o.Entries)))

	for i, e := range o.Entries {
		if e.Path == "" {
			return nil, fmt.Errorf("entry %d: %w", i, ErrEmptyPath)
		}
		if len(e.Path) > MaxPathLen {
			return nil, fmt.Errorf("entry %d: %w", i, ErrPathTooLong)
		}
		if e.Kind != KindFile && e.Kind != KindDir {
			return nil, fmt.Errorf("entry %d: %w", i, ErrBadKind)
		}
		if e.Mode&^modeMask != 0 {
			return nil, fmt.Errorf("entry %d: %w", i, ErrBadMode)
		}
		var err error
		b, err = appendString(b, e.Path)
		if err != nil {
			return nil, err
		}
		b = append(b, byte(e.Kind))
		b = binary.BigEndian.AppendUint64(b, e.Size)
		b = binary.BigEndian.AppendUint32(b, e.Mode)
	}
	if len(b) > MaxPayloadSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrOfferTooLarge, len(b))
	}
	return b, nil
}

func UnmarshalOffer(b []byte) (Offer, error) {
	d := decoder{b: b}
	n := d.u32()
	if d.err != nil {
		return Offer{}, d.err
	}
	if uint64(n) > uint64(len(d.b))/minEntrySize {
		return Offer{}, fmt.Errorf("%w: %d entries, %d bytes", ErrShortMessage, n, len(d.b))
	}
	o := Offer{Entries: make([]Entry, n)}
	for i := range o.Entries {
		e := &o.Entries[i]
		e.Path = d.str()
		e.Kind = Kind(d.u8())
		e.Size = d.u64()
		e.Mode = d.u32()
		if d.err != nil {
			return Offer{}, fmt.Errorf("entry %d: %w", i, d.err)
		}
		if e.Path == "" {
			return Offer{}, fmt.Errorf("entry %d: %w", i, ErrEmptyPath)
		}
		if len(e.Path) > MaxPathLen {
			return Offer{}, fmt.Errorf("entry %d: %w", i, ErrPathTooLong)
		}
		if e.Kind != KindFile && e.Kind != KindDir {
			return Offer{}, fmt.Errorf("entry %d: %w", i, ErrBadKind)
		}
		if e.Mode&^modeMask != 0 {
			return Offer{}, fmt.Errorf("entry %d: %w", i, ErrBadMode)
		}
	}
	if err := d.finish(); err != nil {
		return Offer{}, err
	}
	return o, nil
}

func (a Accept) Marshal() ([]byte, error) {
	size := 4 + len(a.Offsets)*8
	if size > MaxPayloadSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrAcceptTooLarge, size)
	}
	b := make([]byte, 0, 4+len(a.Offsets)*8)
	b = binary.BigEndian.AppendUint32(b, uint32(len(a.Offsets)))
	for _, offset := range a.Offsets {
		b = binary.BigEndian.AppendUint64(b, offset)
	}
	return b, nil
}

func UnmarshalAccept(b []byte) (Accept, error) {
	d := decoder{b: b}
	n := d.u32()
	if d.err != nil {
		return Accept{}, d.err
	}
	if uint64(n) > uint64(len(d.b))/8 {
		return Accept{}, fmt.Errorf("%w: %d offsets, %d bytes", ErrShortMessage, n, len(d.b))
	}
	a := Accept{Offsets: make([]uint64, n)}
	for i := range a.Offsets {
		a.Offsets[i] = d.u64()
		if d.err != nil {
			return Accept{}, fmt.Errorf("offset %d: %w", i, d.err)
		}
	}
	if err := d.finish(); err != nil {
		return Accept{}, err
	}
	return a, nil
}

func marshalCodeMsg(code uint16, msg string) ([]byte, error) {
	b := make([]byte, 0, 4+len(msg))
	b = binary.BigEndian.AppendUint16(b, code)
	var err error
	b, err = appendString(b, msg)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func unmarshalCodeMsg(b []byte) (uint16, string, error) {
	d := decoder{b: b}
	code := d.u16()
	msg := d.str()
	if err := d.finish(); err != nil {
		return 0, "", err
	}
	return code, msg, nil
}

func (r Reject) Marshal() ([]byte, error) {
	return marshalCodeMsg(r.Code, r.Message)
}

func UnmarshalReject(b []byte) (Reject, error) {
	code, msg, err := unmarshalCodeMsg(b)
	if err != nil {
		return Reject{}, err
	}
	return Reject{Code: code, Message: msg}, nil
}

func (e ErrorMsg) Marshal() ([]byte, error) {
	return marshalCodeMsg(e.Code, e.Message)
}

func UnmarshalErrorMsg(b []byte) (ErrorMsg, error) {
	code, msg, err := unmarshalCodeMsg(b)
	if err != nil {
		return ErrorMsg{}, err
	}
	return ErrorMsg{Code: code, Message: msg}, nil
}

func (d Data) Marshal() ([]byte, error) {
	if len(d.Bytes) > MaxChunkSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrChunkTooLarge, len(d.Bytes))
	}
	b := make([]byte, 0, 4+8+len(d.Bytes))
	b = binary.BigEndian.AppendUint32(b, d.FileIndex)
	b = binary.BigEndian.AppendUint64(b, d.Offset)
	b = append(b, d.Bytes...)
	return b, nil
}

func UnmarshalData(b []byte) (Data, error) {
	if len(b) < 12 {
		return Data{}, ErrShortMessage
	}
	d := Data{
		FileIndex: binary.BigEndian.Uint32(b[:4]),
		Offset:    binary.BigEndian.Uint64(b[4:12]),
		Bytes:     b[12:len(b):len(b)],
	}
	if len(d.Bytes) > MaxChunkSize {
		return Data{}, fmt.Errorf("%w: %d bytes", ErrChunkTooLarge, len(d.Bytes))
	}
	return d, nil
}

func (d Done) Marshal() ([]byte, error) {
	size := 4 + 1 + 32
	b := make([]byte, 0, size)
	b = binary.BigEndian.AppendUint32(b, d.FileIndex)
	b = append(b, d.HashAlg)
	b = append(b, d.Digest[:]...)
	return b, nil
}

func UnmarshalDone(b []byte) (Done, error) {
	d := decoder{b: b}
	idx := d.u32()
	alg := d.u8()
	digest := d.bytes(DigestSize)
	if err := d.finish(); err != nil {
		return Done{}, err
	}
	out := Done{FileIndex: idx, HashAlg: alg}
	copy(out.Digest[:], digest)
	return out, nil
}

func (d Done) IsComplete() bool {
	return d.FileIndex == TransferComplete
}
