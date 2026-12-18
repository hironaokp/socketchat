package socketchat

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
	"testing/iotest"
)

func TestWireFormat(t *testing.T) {
	p := Packet{Type: PUSH, Sequence: 0x0102030405060708, Timestamp: 1000, Payload: []byte("hi")}
	got, err := Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		0x01,
		1, 2, 3, 4, 5, 6, 7, 8,
		0, 0, 0, 0, 0, 0, 3, 0xe8,
		0, 0, 0, 2,
		'h', 'i',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	packets := []Packet{
		{Type: PUSH, Sequence: 42, Timestamp: 1700000000123, Payload: []byte("こんにちは")},
		{Type: PULL, Sequence: 41, Timestamp: -1},
	}
	var stream bytes.Buffer
	for _, p := range packets {
		data, err := Encode(p)
		if err != nil {
			t.Fatal(err)
		}
		stream.Write(data)
	}

	r := iotest.OneByteReader(&stream)
	for _, want := range packets {
		got, err := Decode(r)
		if err != nil {
			t.Fatal(err)
		}
		if got.Type != want.Type || got.Sequence != want.Sequence ||
			got.Timestamp != want.Timestamp || !bytes.Equal(got.Payload, want.Payload) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if _, err := Decode(r); err != io.EOF {
		t.Fatalf("got %v, want EOF", err)
	}
}

func TestInvalidPackets(t *testing.T) {
	for _, p := range []Packet{
		{Type: 0xff},
		{Type: PUSH, Payload: make([]byte, MaxPayloadSize+1)},
	} {
		if _, err := Encode(p); err == nil {
			t.Errorf("encoded invalid packet of type %x", p.Type)
		}

		header := make([]byte, HeaderSize)
		header[0] = p.Type
		binary.BigEndian.PutUint32(header[17:], uint32(len(p.Payload)))
		r := bytes.NewReader(append(header, p.Payload...))
		if _, err := Decode(r); err == nil || r.Len() != len(p.Payload) {
			t.Errorf("expected rejection before reading payload for type %x", p.Type)
		}
	}
}

func TestTruncatedPacket(t *testing.T) {
	data, err := Encode(Packet{Type: PUSH, Payload: []byte("hi")})
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n < len(data); n++ {
		if _, err := Decode(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Errorf("at %d bytes got %v, want unexpected EOF", n, err)
		}
	}
}
