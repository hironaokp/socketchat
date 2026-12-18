package socketchat

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	PUSH uint8 = 0x01
	PULL uint8 = 0x02

	HeaderSize     = 21
	MaxPayloadSize = 1 << 20 // 1 MiB
)

type Packet struct {
	Type uint8
	// PUSH carries the message number. PULL carries the highest
	// message number received without gaps.
	Sequence  uint64
	Timestamp int64 // Unix milliseconds
	Payload   []byte
}

func validateHeader(typ uint8, length uint64) error {
	if typ != PUSH && typ != PULL {
		return errors.New("unknown packet type")
	}
	if length > MaxPayloadSize {
		return errors.New("payload too large")
	}
	return nil
}

// Encode derives the wire length from the payload.
func Encode(p Packet) ([]byte, error) {
	if err := validateHeader(p.Type, uint64(len(p.Payload))); err != nil {
		return nil, err
	}

	buf := make([]byte, HeaderSize+len(p.Payload))
	buf[0] = p.Type
	binary.BigEndian.PutUint64(buf[1:9], p.Sequence)
	binary.BigEndian.PutUint64(buf[9:17], uint64(p.Timestamp))
	binary.BigEndian.PutUint32(buf[17:21], uint32(len(p.Payload)))
	copy(buf[HeaderSize:], p.Payload)
	return buf, nil
}

// Decode reads exactly one packet, leaving any following packets in r.
func Decode(r io.Reader) (Packet, error) {
	var header [HeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return Packet{}, err
	}

	length := binary.BigEndian.Uint32(header[17:21])
	if err := validateHeader(header[0], uint64(length)); err != nil {
		return Packet{}, err
	}

	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Packet{}, err
	}
	return Packet{
		Type:      header[0],
		Sequence:  binary.BigEndian.Uint64(header[1:9]),
		Timestamp: int64(binary.BigEndian.Uint64(header[9:17])),
		Payload:   payload,
	}, nil
}
