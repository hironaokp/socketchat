package socketchat

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

type Role string

const (
	Dialer   Role = "dialer"
	Listener Role = "listener"
)

type ConnectionConfig struct {
	OnMessage     func(Packet)
	OnConnection  func(bool)
	Role          Role
	Address       string        // Remote address for Dialer, local address for Listener.
	RetryInterval time.Duration // Zero defaults to three seconds.
}

// ConnectionManager owns one peer's store and at most one live session.
type ConnectionManager struct {
	config  ConnectionConfig
	mu      sync.Mutex
	peer    *Peer
	running bool
}

func NewConnectionManager(store *Storage, config ConnectionConfig) *ConnectionManager {
	if config.RetryInterval == 0 {
		config.RetryInterval = 3 * time.Second
	}
	return &ConnectionManager{config: config, peer: NewPeer(store, nil)}
}

// Push serializes sequence allocation across switches between live and offline peers.
func (m *ConnectionManager) Push(payload []byte) error {
	_, _, err := m.PushMessage(payload)
	return err
}

// PushMessage returns the saved packet (zero if persistence failed) and whether it was sent.
func (m *ConnectionManager) PushMessage(payload []byte) (Packet, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg, err := m.peer.push(payload)
	return msg, m.peer.conn != nil && err == nil, err
}

func (m *ConnectionManager) Pull() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peer.Pull()
}

func (m *ConnectionManager) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peer.conn != nil
}

// Run blocks until cancellation or a configuration or listener error.
func (m *ConnectionManager) Run(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return errors.New("connection manager already running")
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch m.config.Role {
	case Listener:
		return m.listen(ctx)
	case Dialer:
		if m.config.RetryInterval < 0 {
			return errors.New("negative retry interval")
		}
		return m.dial(ctx)
	default:
		return errors.New("expected dialer or listener role")
	}
}

func (m *ConnectionManager) dial(ctx context.Context) error {
	var d net.Dialer
	for ctx.Err() == nil {
		conn, err := d.DialContext(ctx, "tcp", m.config.Address)
		if err == nil {
			if peer := m.attach(conn); peer != nil {
				m.serve(ctx, peer)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.config.RetryInterval):
		}
	}
	return ctx.Err()
}

func (m *ConnectionManager) listen(ctx context.Context) error {
	l, err := Listen(m.config.Address)
	if err != nil {
		return err
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	var sessions sync.WaitGroup
	defer sessions.Wait()
	defer cancel()
	stop := closeOnCancel(ctx, l)
	defer stop()

	for ctx.Err() == nil {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if peer := m.attach(conn); peer != nil {
			sessions.Go(func() { m.serve(sessionCtx, peer) })
		}
	}
	return ctx.Err()
}

// Both Listen and DialContext above use TCP.
func (m *ConnectionManager) attach(conn net.Conn) *Peer {
	if err := conn.(*net.TCPConn).SetKeepAlive(true); err != nil {
		conn.Close()
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.peer.conn != nil {
		conn.Close()
		return nil
	}
	m.peer = NewPeer(m.peer.store, conn)
	m.peer.onMessage = m.config.OnMessage
	return m.peer
}

func (m *ConnectionManager) serve(ctx context.Context, peer *Peer) {
	// Close directly so cancellation also interrupts a Push blocked in Write.
	stop := closeOnCancel(ctx, peer.conn)
	defer stop()
	if notify := m.config.OnConnection; notify != nil {
		notify(true)
		defer notify(false)
	}
	peer.Run() // Starts PULL and closes the connection on any session error.
	m.mu.Lock()
	m.peer = NewPeer(peer.store, nil)
	m.mu.Unlock()
}

// Close the socket on cancellation or cleanup, and wait for Close to finish.
func closeOnCancel(ctx context.Context, socket io.Closer) func() {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		socket.Close()
		close(done)
	})
	return func() {
		if stop() {
			socket.Close()
		} else {
			<-done
		}
	}
}
