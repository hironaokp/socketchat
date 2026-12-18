package socketchat

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"testing"
	"time"
)

func unusedAddress(t *testing.T) string {
	t.Helper()
	l, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func startManager(t *testing.T, m *ConnectionManager) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := m.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Run returned %v", err)
		}
	}()
	stop := func() {
		t.Helper()
		cancel()
		select {
		case <-done:
			if m.Connected() {
				t.Fatal("connection still active after shutdown")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("shutdown timed out")
		}
	}
	t.Cleanup(stop)
	return stop
}

func waitConnected(t *testing.T, m *ConnectionManager, want bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for m.Connected() != want {
		if time.Now().After(deadline) {
			t.Fatalf("expected connected = %v", want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestConnectionRecovery(t *testing.T) {
	addr := unusedAddress(t)
	left := openTestStorage(t, t.TempDir())
	right := openTestStorage(t, t.TempDir())
	dialer := NewConnectionManager(left, ConnectionConfig{Role: Dialer, Address: addr, RetryInterval: 20 * time.Millisecond})
	listener := NewConnectionManager(right, ConnectionConfig{Role: Listener, Address: addr})
	startManager(t, dialer)
	// Leave the port closed across several retry intervals.
	time.Sleep(80 * time.Millisecond)
	if dialer.Connected() {
		t.Fatal("connected without listener")
	}
	if err := dialer.Push([]byte("before startup")); err != nil {
		t.Fatal(err)
	}
	stop := startManager(t, listener)
	waitConnected(t, dialer, true)
	waitConnected(t, listener, true)
	waitForMessages(t, right.Incoming, 1)

	// A second connection must be closed without displacing the first.
	extra, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := ReceivePacket(extra); err != io.EOF {
		t.Fatalf("unexpected duplicate connection result: %v", err)
	}
	if err := listener.Push([]byte("online")); err != nil {
		t.Fatal(err)
	}
	waitForMessages(t, left.Incoming, 1)

	stop()
	waitConnected(t, dialer, false)
	if err := dialer.Push([]byte("offline left")); err != nil {
		t.Fatal(err)
	}
	if err := listener.Push([]byte("offline right")); err != nil {
		t.Fatal(err)
	}
	startManager(t, listener)
	for _, pair := range [][2]MessageLog{{left.Outgoing, right.Incoming}, {right.Outgoing, left.Incoming}} {
		want := waitForMessages(t, pair[0], 2)
		got := waitForMessages(t, pair[1], 2)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestCancelRetry(t *testing.T) {
	m := NewConnectionManager(openTestStorage(t, t.TempDir()), ConnectionConfig{Role: Dialer, Address: unusedAddress(t)})
	if m.config.RetryInterval != 3*time.Second {
		t.Fatal("wrong default retry interval")
	}
	stop := startManager(t, m)
	time.Sleep(50 * time.Millisecond)
	stop()
}

func TestListenerAcceptsAfterDisconnect(t *testing.T) {
	addr := unusedAddress(t)
	store := openTestStorage(t, t.TempDir())
	m := NewConnectionManager(store, ConnectionConfig{Role: Listener, Address: addr})
	startManager(t, m)
	for range 2 {
		deadline := time.Now().Add(2 * time.Second)
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		for err != nil && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			conn, err = net.DialTimeout("tcp", addr, time.Second)
		}
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(deadline)
		packet, err := ReceivePacket(conn)
		conn.Close()
		if err != nil || packet.Type != PULL {
			t.Fatalf("expected PULL, got %v, %v", packet, err)
		}
		waitConnected(t, m, false)
	}
}
