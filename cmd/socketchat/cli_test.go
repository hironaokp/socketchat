package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"socketchat"
)

func TestDebugShell(t *testing.T) {
	store, err := socketchat.OpenStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Incoming.Append(socketchat.Packet{Type: socketchat.PUSH, Sequence: 1, Timestamp: 1, Payload: []byte("old\nmessage")}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := shell{debug: true, store: store, out: &out, manager: socketchat.NewConnectionManager(store, socketchat.ConnectionConfig{})}
	input := "bad\nhelp\npush\npush hello world\npull\nstatus\nlog\nexit\npush ignored\n"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.loop(ctx, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"chat> ", "unknown command", help, "usage: push", "saved locally", "[chat] disconnected", "next outgoing 2", "consecutive incoming 1", `"old\nmessage"`, `"hello world"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.LastIndex(got, "[in]") > strings.LastIndex(got, "[out]") || strings.Contains(got, "ignored") {
		t.Error(got)
	}
	out.Reset()
	if err := s.loop(ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
}

func TestChatShell(t *testing.T) {
	store, err := socketchat.OpenStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := shell{store: store, out: &out, manager: socketchat.NewConnectionManager(store, socketchat.ConnectionConfig{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	input := "Hello there!\n\npull\nexit\n//help\n/help\n/status\n/unknown\n/log\n/exit\nignored\n"
	if err := s.loop(ctx, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	msgs, err := store.Outgoing.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Hello there!", "pull", "exit", "/help"}
	if len(msgs) != len(want) {
		t.Fatal(msgs)
	}
	for i, m := range msgs {
		if string(m.Payload) != want[i] {
			t.Errorf("unexpected message %q", m.Payload)
		}
	}
	got := out.String()
	if strings.Count(got, "You: Hello there!") != 2 || strings.Contains(got, "#1") {
		t.Fatal(got)
	}
	for _, part := range []string{"saved locally", "/log", "[chat] disconnected", "unknown command"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in %s", part, got)
		}
	}
	incoming := s.formatMessage("in", socketchat.Packet{Payload: []byte("hello\x1b\n")})
	if !strings.Contains(incoming, "Peer: hello") || strings.ContainsAny(incoming, "\x1b\n") {
		t.Fatal(incoming)
	}
}
