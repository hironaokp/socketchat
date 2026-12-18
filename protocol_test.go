package socketchat

import (
	"fmt"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"
)

func startPeer(t *testing.T, store *Storage, conn net.Conn) *Peer {
	t.Helper()
	peer := NewPeer(store, conn)
	done := make(chan error, 1)
	go func() { done <- peer.Run() }()
	t.Cleanup(func() {
		conn.Close()
		<-done
	})
	return peer
}

func waitForMessages(t *testing.T, log MessageLog, count int) []Packet {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		got, err := log.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == count {
			return got
		}
		if len(got) > count || time.Now().After(deadline) {
			t.Fatalf("got %d messages, want %d", len(got), count)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPushDelivery(t *testing.T) {
	a, b := localPeers(t)
	left := openTestStorage(t, t.TempDir())
	right := openTestStorage(t, t.TempDir())
	sender := startPeer(t, left, shortWriteConn{a})
	startPeer(t, right, b)
	before := time.Now().UnixMilli()
	if err := sender.Push([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	got := waitForMessages(t, right.Incoming, 1)[0]
	if got.Type != PUSH || got.Sequence != 1 || string(got.Payload) != "hello" ||
		got.Timestamp < before || got.Timestamp > time.Now().UnixMilli() {
		t.Fatalf("unexpected packet %+v", got)
	}

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			if err := sender.Push([]byte(fmt.Sprint(i))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	want := waitForMessages(t, left.Outgoing, 11)
	all := waitForMessages(t, right.Incoming, 11)
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("received %v, want %v", all, want)
	}
	for i, p := range all {
		if p.Sequence != uint64(i+1) {
			t.Fatalf("unexpected sequence %d", p.Sequence)
		}
	}
}

func TestOfflineRecoveryBothDirections(t *testing.T) {
	dir := t.TempDir()
	left := openTestStorage(t, dir)
	right := openTestStorage(t, t.TempDir())
	offline := NewPeer(left, nil)
	for _, text := range []string{"one", "two", "three"} {
		if err := offline.Push([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	left = openTestStorage(t, dir)
	history := waitForMessages(t, left.Outgoing, 3)
	for _, i := range []int{0, 2} {
		if err := right.Incoming.Append(history[i]); err != nil {
			t.Fatal(err)
		}
	}

	failed, _ := localPeers(t)
	failed.Close()
	if err := NewPeer(right, failed).Push([]byte("saved despite failure")); err == nil {
		t.Fatal("expected send failure")
	}
	reply := waitForMessages(t, right.Outgoing, 1)
	a, b := localPeers(t)
	startPeer(t, left, a)
	startPeer(t, right, b)
	if got := waitForMessages(t, left.Incoming, 1); !reflect.DeepEqual(got, reply) {
		t.Fatalf("unexpected reply %v", got)
	}
	want := []Packet{history[0], history[2], history[1]}
	if got := waitForMessages(t, right.Incoming, 3); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected recovered history %v", got)
	}
}

func TestPullOrderAndDuplicates(t *testing.T) {
	store := openTestStorage(t, t.TempDir())
	for _, seq := range []uint64{3, 1, 2} {
		if err := store.Outgoing.Append(message(seq)); err != nil {
			t.Fatal(err)
		}
	}
	for _, seq := range []uint64{1, 3} {
		if err := store.Incoming.Append(message(seq)); err != nil {
			t.Fatal(err)
		}
	}
	a, b := localPeers(t)
	startPeer(t, store, a)
	pull, err := ReceivePacket(b)
	if err != nil || pull.Type != PULL || pull.Sequence != 1 || len(pull.Payload) != 0 {
		t.Fatalf("initial pull %+v, %v", pull, err)
	}
	for _, p := range []Packet{message(1), message(2), message(2), {Type: PULL, Sequence: 1}} {
		if err := SendPacket(b, p); err != nil {
			t.Fatal(err)
		}
	}
	checkPacket(t, b, message(2))
	checkPacket(t, b, message(3))
	got := waitForMessages(t, store.Incoming, 3)
	if !reflect.DeepEqual(got, []Packet{message(1), message(3), message(2)}) {
		t.Fatalf("unexpected incoming history %v", got)
	}
}

func TestSimultaneousReplayWithoutBuffering(t *testing.T) {
	left := openTestStorage(t, t.TempDir())
	right := openTestStorage(t, t.TempDir())
	for _, store := range []*Storage{left, right} {
		if err := store.Outgoing.Append(message(1)); err != nil {
			t.Fatal(err)
		}
	}
	// Each write blocks until the other side reads it.
	a, b := net.Pipe()
	startPeer(t, left, a)
	startPeer(t, right, b)
	for _, store := range []*Storage{left, right} {
		got := waitForMessages(t, store.Incoming, 1)
		if !reflect.DeepEqual(got[0], message(1)) {
			t.Fatalf("unexpected message %+v", got[0])
		}
	}
}
