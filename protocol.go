package socketchat

import (
	"cmp"
	"net"
	"slices"
	"sync"
	"time"
)

// Peer manages one chat. Use one Peer per store at a time.
type Peer struct {
	store     *Storage
	conn      net.Conn
	writeMu   sync.Mutex
	onMessage func(Packet)
}

// NewPeer accepts a nil connection for offline use. For a live connection,
// start Run once on each end. Close the connection to stop Run.
func NewPeer(store *Storage, conn net.Conn) *Peer {
	return &Peer{store: store, conn: conn}
}

// Push saves a new message even when offline or transmission fails.
func (p *Peer) Push(payload []byte) error {
	_, err := p.push(payload)
	return err
}

func (p *Peer) push(payload []byte) (Packet, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()

	seq, err := p.store.NextOutgoingSequence()
	if err != nil {
		return Packet{}, err
	}
	msg := Packet{Type: PUSH, Sequence: seq, Timestamp: time.Now().UnixMilli(), Payload: payload}
	if err := p.store.Outgoing.Append(msg); err != nil {
		return Packet{}, err
	}
	if p.conn == nil {
		return msg, nil
	}
	return msg, p.send(msg)
}

// Caller holds writeMu. A failed write may leave a partial packet on the wire.
func (p *Peer) send(packet Packet) error {
	if p.conn == nil {
		return net.ErrClosed
	}
	err := SendPacket(p.conn, packet)
	if err != nil {
		p.conn.Close()
	}
	return err
}

func (p *Peer) Pull() error {
	seq, err := p.store.HighestConsecutiveReceived()
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return p.send(Packet{Type: PULL, Sequence: seq, Timestamp: time.Now().UnixMilli()})
}

func (p *Peer) replay(after uint64) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()

	messages, err := p.store.Outgoing.After(after)
	if err != nil {
		return err
	}
	slices.SortFunc(messages, func(a, b Packet) int {
		return cmp.Compare(a.Sequence, b.Sequence)
	})
	for _, msg := range messages {
		if err := p.send(msg); err != nil {
			return err
		}
	}
	return nil
}

// Run initiates synchronization and receives packets until an error or EOF.
// Replay runs separately so both peers can drain large histories concurrently.
func (p *Peer) Run() error {
	if p.conn == nil {
		return net.ErrClosed
	}
	// Close on the first error to unblock reads and writes in the other goroutines.
	var once sync.Once
	var firstErr error
	stop := func(err error) {
		once.Do(func() {
			firstErr = err
			p.conn.Close()
		})
	}

	var writes sync.WaitGroup
	writes.Go(func() {
		if err := p.Pull(); err != nil {
			stop(err)
		}
	})
	for {
		packet, err := ReceivePacket(p.conn)
		if err != nil {
			stop(err)
			break
		}
		switch packet.Type {
		case PUSH:
			if err := p.store.Incoming.Append(packet); err == nil {
				if p.onMessage != nil {
					p.onMessage(packet)
				}
			} else if err != ErrDuplicate {
				stop(err)
			}
		case PULL:
			writes.Go(func() {
				if err := p.replay(packet.Sequence); err != nil {
					stop(err)
				}
			})
		}
	}
	writes.Wait()
	return firstErr
}
