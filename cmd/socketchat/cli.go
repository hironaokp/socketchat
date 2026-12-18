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
	"unicode"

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
	debug   bool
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

func (s *shell) formatMessage(direction string, p socketchat.Packet) string {
	if !s.debug {
		who := "Peer"
		if direction == "out" {
			who = "You"
		}
		// Keep control characters from rewriting the terminal.
		text := strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) && r != '\u200d' {
				return '�'
			}
			return r
		}, string(p.Payload))
		return fmt.Sprintf("%s %s: %s", time.UnixMilli(p.Timestamp).Format("15:04"), who, text)
	}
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
		if (s.debug && line == "exit") || (!s.debug && line == "/exit") {
			return nil
		}
		if err := s.command(line); err != nil {
			s.notify("[chat] " + err.Error())
		}
	}
}

func (s *shell) command(line string) error {
	if !s.debug {
		switch {
		case line == "":
			return nil
		case line == "/help":
			s.notify("Press Enter to send. Use // to start a message with /.\n/log     Show history\n/status  Show connection state\n/exit    Quit")
			return nil
		case line == "/status":
			s.notify("[chat] " + state(s.manager.Connected()))
			return nil
		case line == "/log":
			return s.history()
		case strings.HasPrefix(line, "//"):
			return s.send(line[1:])
		case strings.HasPrefix(line, "/"):
			return errors.New("unknown command — type /help")
		default:
			return s.send(line)
		}
	}
	return s.debugCommand(line)
}

func (s *shell) debugCommand(line string) error {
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
		return s.send(strings.TrimSpace(text))
	}
	return nil
}

func (s *shell) send(text string) error {
	msg, sent, err := s.manager.PushMessage([]byte(text))
	if msg.Sequence != 0 {
		s.notify(s.formatMessage("out", msg))
		if !sent {
			s.notify("[chat] saved locally, disconnected. Will sync on reconnect.")
		}
	}
	return err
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
		s.notify(s.formatMessage(e.direction, e.packet))
	}
	return nil
}
