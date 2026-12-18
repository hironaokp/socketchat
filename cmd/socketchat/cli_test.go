package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"socketchat"
)

func TestShell(t *testing.T) {
	store, err := socketchat.OpenStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Incoming.Append(socketchat.Packet{Type: socketchat.PUSH, Sequence: 1, Timestamp: 1, Payload: []byte("old\nmessage")}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := shell{store: store, out: &out, manager: socketchat.NewConnectionManager(store, socketchat.ConnectionConfig{})}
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
