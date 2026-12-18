# socketchat

A two-peer TCP chat application written in Go using only the standard library. Each peer saves messages locally and automatically requests missing messages whenever the connection opens.

**Use this project on a trusted network.** Messages travel in plaintext. The application assumes the same peer returns each time and does not authenticate connections. Anyone who connects can request your outgoing history.

## Build

From the project root, use Go 1.27.5 or later.

```sh
go build -o chat ./cmd/socketchat
```

## Try it on one computer

Open two terminals in the project root. Give each process its own storage directory.

In the first terminal, start the listener.

```sh
./chat -role listener -listen 127.0.0.1:9000 -dir ./peer1
```

At the prompt, send a message before starting the other peer.

```text
chat> push Hello from the listener!
```

The listener saves the message locally. In the second terminal, start the dialer.

```sh
./chat -role dialer -remote 127.0.0.1:9000 -dir ./peer2
```

The saved message should appear automatically as `[in]`. Reply from the second terminal.

```text
chat> push Got it!
chat> status
chat> log
```

Both peers can use every command. The roles only determine who opens the connection. To try reconnection, exit one peer, send another message from the other, then restart the first peer with its original command.

## Commands

| Command | Action |
| --- | --- |
| `push <message>` | Save a message locally and send it if connected. |
| `pull` | Request missing messages from the connected peer. |
| `log` | Show incoming and outgoing messages together in timestamp order. |
| `status` | Show connection state, the next outgoing sequence number, and the highest consecutive incoming sequence number. |
| `help` | List commands. |
| `exit` | Shut down. Ctrl+C and EOF also work. |

`[in]` marks received messages, `[out]` marks locally saved messages, and `[chat]` marks notifications. An `[out]` entry alone does not confirm delivery.

## Flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `-role` | `listener` | Choose `listener` or `dialer`. |
| `-listen` | `127.0.0.1:9000` | Local address and port for the listener. |
| `-remote` | `127.0.0.1:9000` | Listener address and port for the dialer. |
| `-dir` | `~/.p2pchat` | Local directory for this conversation. |

For two computers on a trusted LAN, use the listener's LAN address and the same port for both `-listen` and `-remote`. The default loopback address only works on one computer. The dialer retries every three seconds after a failed attempt or disconnection.

## Keeping conversations separate

Each directory contains two append-only binary files, `outgoing.log` and `incoming.log`. Each direction has its own sequence numbers starting at 1. Reuse the same directory to resume a conversation. Only one running process should use a given directory.

**For an independent conversation, choose a fresh directory on both ends.** Changing `-dir` on just one side can cause the other peer to resend old messages or treat new messages as duplicates. Directory names are local and do not identify users.

On connection, each peer sends a PULL with the highest sequence number received without gaps. For example, if it has messages 1 and 3, it requests everything after 1. The other peer replays 2 and 3 in order, and the receiver ignores the duplicate 3.

## Tests

```sh
go test -race ./...
```

The integration tests open local TCP sockets.
