socketchat

A two-person terminal chat written in Go. Messages are saved locally
and sync automatically when the two peers connect.

Use socketchat only on a trusted network. Messages are unencrypted,
and anyone who connects can request your outgoing message history.


Getting started

With Go 1.27.5 or later, build the program from the project directory.

  go build -o chat ./cmd/socketchat

Open two terminals in that directory. Start the listener in the first.

  ./chat -role listener -dir ./peer1

Start the dialer in the second.

  ./chat -role dialer -dir ./peer2

Type a message at either chat> prompt and press Enter. You can keep
typing messages while offline. The dialer retries every three seconds.


Chat commands

  /log       Show the conversation in chronological order.
  /status    Check whether the peer is connected.
  /help      List commands.
  /exit      Quit. Ctrl+C and EOF also work.

To send a message that starts with a slash, type it twice.
For example, //help sends the text /help.


Connecting two computers

Both addresses default to 127.0.0.1:9000 for use on one computer.
On a trusted local network, use the listener's address on both ends.
For example, if the listener's address is 192.168.1.20, run these
commands on the listener and dialer respectively.

  ./chat -role listener -listen 192.168.1.20:9000
  ./chat -role dialer -remote 192.168.1.20:9000


Message history

The -dir option selects the folder containing outgoing.log and
incoming.log. The default is ~/.p2pchat. Only one running copy of
socketchat should use a folder at a time.

Reuse your folder to resume a conversation. To start a separate
conversation, choose a fresh folder on both computers. Socketchat
does not verify who connects. Reusing one side's history can expose
old messages or cause new ones to be skipped as duplicates.


Debug mode

Add -debug to either launch command to see sequence numbers and
detailed timestamps. The other peer can stay in normal mode.

  ./chat -debug -role dialer -dir ./peer2

  push <message>   Save a message and send it if connected.
  pull             Request missing messages.
  log              Show message history.
  status           Show connection state and sequence numbers.
  help             List commands.
  exit             Quit.


Running tests

  go test -race ./...

The integration tests open local TCP sockets.
