package socketchat

import (
	"errors"
	"io"
	"net"
	"reflect"
	"testing"
	"time"
)

func localPeers(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	listener, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	client, err := Dial(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })

	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })

	for _, conn := range []net.Conn{client, server} {
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	return client, server
}

// Limit each write to exercise the send loop even on fast local connections.
type shortWriteConn struct{ net.Conn }

func (c shortWriteConn) Write(data []byte) (int, error) {
	if len(data) > 3 {
		data = data[:3]
	}
	return c.Conn.Write(data)
}

func TestBidirectionalTCP(t *testing.T) {
	client, server := localPeers(t)
	for i := uint64(1); i <= 2; i++ {
		push := Packet{Type: PUSH, Sequence: i, Timestamp: 1234, Payload: []byte("hello")}
		pull := Packet{Type: PULL, Sequence: i, Payload: []byte{}}

		if err := SendPacket(shortWriteConn{client}, push); err != nil {
			t.Fatal(err)
		}
		if err := SendPacket(server, pull); err != nil {
			t.Fatal(err)
		}
		checkPacket(t, server, push)
		checkPacket(t, client, pull)
	}
}

func checkPacket(t *testing.T, conn net.Conn, want Packet) {
	t.Helper()
	got, err := ReceivePacket(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestTCPDisconnect(t *testing.T) {
	client, server := localPeers(t)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReceivePacket(server); err != io.EOF {
		t.Fatalf("got %v, want EOF", err)
	}
	if err := SendPacket(client, Packet{Type: PUSH}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("got %v, want closed connection error", err)
	}
}

func TestTCPTruncatedPacket(t *testing.T) {
	client, server := localPeers(t)
	if _, err := client.Write([]byte{PUSH}); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReceivePacket(server); err != io.ErrUnexpectedEOF {
		t.Fatalf("got %v, want unexpected EOF", err)
	}
}
