package socketchat

import (
	"io"
	"net"
)

// Listen starts a TCP listener at a host:port address. Call Accept on the
// returned listener for each incoming peer and Close when finished.
func Listen(address string) (net.Listener, error) {
	return net.Listen("tcp", address)
}

// Dial connects to a peer at a host:port address. The caller closes the connection.
func Dial(address string) (net.Conn, error) {
	return net.Dial("tcp", address)
}

// SendPacket writes one packet. Serialize sends on the same connection.
// A receive can run concurrently. Close the connection after a write error
// because the peer may have received only part of the packet.
func SendPacket(conn net.Conn, p Packet) error {
	data, err := Encode(p)
	if err != nil {
		return err
	}
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// ReceivePacket reads one packet. Use one reader per connection.
// io.EOF means the peer finished sending at a packet boundary.
func ReceivePacket(conn net.Conn) (Packet, error) {
	return Decode(conn)
}
