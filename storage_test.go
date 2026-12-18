package socketchat

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func openTestStorage(t *testing.T, dir string) *Storage {
	t.Helper()
	s, err := OpenStorage(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func message(seq uint64) Packet {
	return Packet{Type: PUSH, Sequence: seq, Timestamp: 123, Payload: []byte("hello")}
}

func TestStorageRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := openTestStorage(t, "")
	checkSequences := func(next, received uint64) {
		t.Helper()
		if n, err := s.NextOutgoingSequence(); err != nil || n != next {
			t.Fatalf("next = %d, %v, want %d", n, err, next)
		}
		if n, err := s.HighestConsecutiveReceived(); err != nil || n != received {
			t.Fatalf("received = %d, %v, want %d", n, err, received)
		}
	}
	checkSequences(1, 0)
	for _, log := range []MessageLog{s.Outgoing, s.Incoming} {
		for _, seq := range []uint64{3, 1} {
			if err := log.Append(message(seq)); err != nil {
				t.Fatal(err)
			}
		}
	}
	s = openTestStorage(t, filepath.Join(home, ".p2pchat"))
	checkSequences(4, 1)
	for _, log := range []MessageLog{s.Outgoing, s.Incoming} {
		if err := log.Append(message(1)); !errors.Is(err, ErrDuplicate) {
			t.Fatalf("duplicate returned %v", err)
		}
		all, err := log.ReadAll()
		if err != nil || !reflect.DeepEqual(all, []Packet{message(3), message(1)}) {
			t.Fatalf("all = %v, %v", all, err)
		}
		after, err := log.After(1)
		if err != nil || !reflect.DeepEqual(after, []Packet{message(3)}) {
			t.Fatalf("after = %v, %v", after, err)
		}
	}
	if err := s.Incoming.Append(message(2)); err != nil {
		t.Fatal(err)
	}
	checkSequences(4, 3)
	for _, p := range []Packet{{Type: PULL, Sequence: 4}, message(0)} {
		if err := s.Outgoing.Append(p); err == nil {
			t.Fatal("accepted invalid message")
		}
	}
}

func TestStorageConcurrentAppend(t *testing.T) {
	dir := t.TempDir()
	a, b := openTestStorage(t, dir), openTestStorage(t, dir)
	results := make(chan error, 16)
	for i := range 8 {
		for _, s := range []*Storage{a, b} {
			go func() { results <- s.Incoming.Append(message(uint64(i + 1))) }()
		}
	}
	duplicates := 0
	for range 16 {
		err := <-results
		if errors.Is(err, ErrDuplicate) {
			duplicates++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if n, err := a.HighestConsecutiveReceived(); err != nil || n != 8 || duplicates != 8 {
		t.Fatalf("received %d, duplicates %d, error %v", n, duplicates, err)
	}
}

func TestStorageDamagedRecord(t *testing.T) {
	for _, damage := range []string{"header", "payload", "checksum", "bit flip"} {
		t.Run(damage, func(t *testing.T) {
			dir := t.TempDir()
			log := openTestStorage(t, dir).Incoming
			for _, seq := range []uint64{1, 2} {
				if err := log.Append(message(seq)); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(log.path)
			if err != nil {
				t.Fatal(err)
			}
			second := len(data) / 2
			switch damage {
			case "header":
				data = data[:second+1]
			case "payload":
				data = data[:second+HeaderSize+1]
			case "checksum":
				data = data[:len(data)-4]
			case "bit flip":
				data[second+HeaderSize] ^= 1
			}
			if err := os.WriteFile(log.path, data, 0600); err != nil {
				t.Fatal(err)
			}
			log = openTestStorage(t, dir).Incoming
			got, err := log.ReadAll()
			if err == nil || !reflect.DeepEqual(got, []Packet{message(1)}) {
				t.Fatalf("got %v, %v", got, err)
			}
			if err := log.Append(message(3)); err == nil {
				t.Fatal("appended to damaged log")
			}
			after, err := os.ReadFile(log.path)
			if err != nil || !bytes.Equal(data, after) {
				t.Fatalf("damaged log changed: %v", err)
			}
		})
	}
}
