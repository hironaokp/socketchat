package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"socketchat"
)

const prompt = "chat> "
const help = `push <message>  Save and send a message
pull            Request missing messages
log             Show message history
status          Show connection and sequence numbers
help            List commands
exit            Quit`

type shell struct {
	store   *socketchat.Storage
	manager *socketchat.ConnectionManager
	out     io.Writer
	mu      sync.Mutex
	waiting bool
}

func state(connected bool) string {
	if connected {
		return "connected"
	}
	return "disconnected"
}

func formatMessage(direction string, p socketchat.Packet) string {
	return fmt.Sprintf("[%s] %s #%d %q", direction, time.UnixMilli(p.Timestamp).Format("2006-01-02 15:04:05.000"), p.Sequence, string(p.Payload))
}

func (s *shell) notify(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting {
		fmt.Fprintln(s.out)
	}
	fmt.Fprintln(s.out, text)
	if s.waiting {
		fmt.Fprint(s.out, prompt)
	}
}

// Keep terminal input separate so Ctrl+C can interrupt an idle prompt.
func (s *shell) loop(ctx context.Context, in io.Reader) error {
	lines := make(chan string)
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, socketchat.MaxPayloadSize+1024)
	go func() {
		defer close(lines)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		s.mu.Lock()
		s.waiting = true
		fmt.Fprint(s.out, prompt)
		s.mu.Unlock()
		var line string
		var ok bool
		select {
		case <-ctx.Done():
		case line, ok = <-lines:
		}
		s.mu.Lock()
		s.waiting = false
		if !ok {
			fmt.Fprintln(s.out)
		}
		s.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !ok {
			return scanner.Err()
		}
		line = strings.TrimSpace(line)
		if line == "exit" {
			return nil
		}
		if err := s.command(line); err != nil {
			s.notify("[chat] " + err.Error())
		}
	}
}

func (s *shell) command(line string) error {
	switch line {
	case "":
		return nil
	case "help":
		s.notify(help)
	case "pull":
		if err := s.manager.Pull(); err != nil {
			if errors.Is(err, net.ErrClosed) {
				return errors.New("disconnected")
			}
			return err
		}
		s.notify("[chat] requested missing messages")
	case "status":
		next, err := s.store.NextOutgoingSequence()
		if err != nil {
			return err
		}
		received, err := s.store.HighestConsecutiveReceived()
		if err != nil {
			return err
		}
		s.notify(fmt.Sprintf("[chat] %s | next outgoing %d | consecutive incoming %d", state(s.manager.Connected()), next, received))
	case "log":
		return s.history()
	case "push":
		return errors.New("usage: push <message>")
	default:
		text, ok := strings.CutPrefix(line, "push ")
		if !ok {
			return errors.New("unknown command — type help")
		}
		msg, sent, err := s.manager.PushMessage([]byte(strings.TrimSpace(text)))
		if msg.Sequence != 0 {
			s.notify(formatMessage("out", msg))
			if !sent {
				s.notify("[chat] saved locally, disconnected. Will sync on reconnect.")
			}
		}
		return err
	}
	return nil
}

func (s *shell) history() error {
	type entry struct {
		packet    socketchat.Packet
		direction string
	}
	var entries []entry
	out, err := s.store.Outgoing.ReadAll()
	if err != nil {
		return err
	}
	in, err := s.store.Incoming.ReadAll()
	if err != nil {
		return err
	}
	for _, p := range out {
		entries = append(entries, entry{p, "out"})
	}
	for _, p := range in {
		entries = append(entries, entry{p, "in"})
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return cmp.Compare(a.packet.Timestamp, b.packet.Timestamp) })
	if len(entries) == 0 {
		s.notify("[chat] no messages")
	}
	for _, e := range entries {
		s.notify(formatMessage(e.direction, e.packet))
	}
	return nil
}
