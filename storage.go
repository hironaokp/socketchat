package socketchat

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
)

type Storage struct {
	Outgoing MessageLog
	Incoming MessageLog
}

type MessageLog struct {
	path string
}

// Serialize the scan and append even across multiple handles in this process.
var storageMu sync.Mutex

var ErrDuplicate = errors.New("duplicate message sequence")

// OpenStorage uses ~/.p2pchat when dir is empty. Records are checked on read
// and before each append, so a damaged log can still return its valid prefix.
func OpenStorage(dir string) (*Storage, error) {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, ".p2pchat")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Storage{
		Outgoing: MessageLog{filepath.Join(dir, "outgoing.log")},
		Incoming: MessageLog{filepath.Join(dir, "incoming.log")},
	}
	for _, log := range []MessageLog{s.Outgoing, s.Incoming} {
		f, err := os.OpenFile(log.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func validateMessage(p Packet) error {
	if p.Type != PUSH || p.Sequence == 0 {
		return errors.New("expected PUSH with a positive sequence")
	}
	return nil
}

// Each record is an encoded packet followed by its big-endian CRC32.
func readRecord(r io.Reader) (Packet, error) {
	sum := crc32.NewIEEE()
	p, err := Decode(io.TeeReader(r, sum))
	if err != nil {
		return Packet{}, err
	}
	var trailer [4]byte
	if _, err := io.ReadFull(r, trailer[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Packet{}, err
	}
	if binary.BigEndian.Uint32(trailer[:]) != sum.Sum32() {
		return Packet{}, errors.New("checksum mismatch")
	}
	return p, validateMessage(p)
}

// Caller holds storageMu. Never skip a damaged record or truncate the file.
func (log MessageLog) scan(after uint64) ([]Packet, map[uint64]bool, error) {
	f, err := os.Open(log.path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	var messages []Packet
	seen := make(map[uint64]bool)
	for {
		p, err := readRecord(r)
		if err == io.EOF {
			return messages, seen, nil
		}
		if err == nil && seen[p.Sequence] {
			err = ErrDuplicate
		}
		if err != nil {
			return messages, nil, fmt.Errorf("%s record %d: %w", log.path, len(seen)+1, err)
		}
		seen[p.Sequence] = true
		if p.Sequence > after {
			messages = append(messages, p)
		}
	}
}

func (log MessageLog) Append(p Packet) error {
	if err := validateMessage(p); err != nil {
		return err
	}
	data, err := Encode(p)
	if err != nil {
		return err
	}
	data = binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(data))

	storageMu.Lock()
	defer storageMu.Unlock()
	_, seen, err := log.scan(math.MaxUint64)
	if err != nil {
		return err
	}
	if seen[p.Sequence] {
		return ErrDuplicate
	}

	f, err := os.OpenFile(log.path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// ReadAll returns messages in append order, including the valid prefix on error.
func (log MessageLog) ReadAll() ([]Packet, error) {
	return log.After(0)
}

func (log MessageLog) After(sequence uint64) ([]Packet, error) {
	storageMu.Lock()
	defer storageMu.Unlock()
	messages, _, err := log.scan(sequence)
	return messages, err
}

// Scan without retaining payloads.
func (log MessageLog) sequences() (map[uint64]bool, error) {
	storageMu.Lock()
	defer storageMu.Unlock()
	_, seen, err := log.scan(math.MaxUint64)
	return seen, err
}

// NextOutgoingSequence reports the next number without reserving it.
func (s *Storage) NextOutgoingSequence() (uint64, error) {
	seen, err := s.Outgoing.sequences()
	if err != nil {
		return 0, err
	}
	var highest uint64
	for seq := range seen {
		highest = max(highest, seq)
	}
	if highest == math.MaxUint64 {
		return 0, errors.New("outgoing sequence exhausted")
	}
	return highest + 1, nil
}

func (s *Storage) HighestConsecutiveReceived() (uint64, error) {
	seen, err := s.Incoming.sequences()
	if err != nil {
		return 0, err
	}
	var highest uint64
	for seen[highest+1] {
		highest++
	}
	return highest, nil
}
