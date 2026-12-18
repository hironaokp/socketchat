package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"socketchat"
)

func main() {
	role := flag.String("role", "listener", "listener or dialer")
	listen := flag.String("listen", "127.0.0.1:9000", "local listening address")
	remote := flag.String("remote", "127.0.0.1:9000", "remote peer address")
	dir := flag.String("dir", "", "storage directory (default ~/.p2pchat)")
	flag.Parse()
	config := socketchat.ConnectionConfig{Role: socketchat.Role(*role), Address: *listen}
	if config.Role == socketchat.Dialer {
		config.Address = *remote
	}
	if err := run(config, *dir); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(config socketchat.ConnectionConfig, dir string) error {
	store, err := socketchat.OpenStorage(dir)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	s := &shell{store: store, out: os.Stdout}
	config.OnMessage = func(p socketchat.Packet) { s.notify(formatMessage("in", p)) }
	config.OnConnection = func(connected bool) { s.notify("[chat] " + state(connected)) }
	s.manager = socketchat.NewConnectionManager(store, config)

	done := make(chan error, 1)
	go func() {
		done <- s.manager.Run(ctx)
		cancel()
	}()
	err = s.loop(ctx, os.Stdin)
	cancel()
	managerErr := <-done
	if err != nil {
		return err
	}
	return managerErr
}
