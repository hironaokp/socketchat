#include <arpa/inet.h>
#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#define PORT 5555

static void fail(const char *operation)
{
    perror(operation);
    exit(EXIT_FAILURE);
}

static void copy_bytes(int fd, const char *data, size_t len)
{
    while (len > 0) {
        ssize_t n = write(fd, data, len);
        if (n < 0) {
            if (errno == EINTR)
                continue;
            fail("write");
        }
        data += n;
        len -= n;
    }
}

static void chat(int peer)
{
    struct pollfd fds[] = {{STDIN_FILENO, POLLIN, 0}, {peer, POLLIN, 0}};
    char buf[4096];

    for (;;) {
        if (poll(fds, 2, -1) < 0) {
            if (errno == EINTR)
                continue;
            fail("poll");
        }
        for (int i = 0; i < 2; i++) {
            if (!fds[i].revents)
                continue;
            ssize_t n = read(fds[i].fd, buf, sizeof buf);
            if (n < 0)
                fail("read");
            if (n == 0) {
                if (i == 1)
                    return;
                // Keep receiving after local input ends.
                shutdown(peer, SHUT_WR);
                fds[0].fd = -1;
                continue;
            }
            copy_bytes(i == 0 ? peer : STDOUT_FILENO, buf, n);
        }
    }
}

int main(int argc, char **argv)
{
    if (argc != 2) {
        fprintf(stderr, "Usage: %s listen | <IPv4-address>\n", argv[0]);
        return 1;
    }

    signal(SIGPIPE, SIG_IGN);
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    if (fd < 0)
        fail("socket");
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(PORT)};

    if (strcmp(argv[1], "listen") == 0) {
        int yes = 1;
        setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof yes);
        addr.sin_addr.s_addr = htonl(INADDR_ANY);
        if (bind(fd, (struct sockaddr *)&addr, sizeof addr) < 0)
            fail("bind");
        if (listen(fd, 1) < 0)
            fail("listen");
        fprintf(stderr, "Waiting on port %d...\n", PORT);
        int peer = accept(fd, NULL, NULL);
        if (peer < 0)
            fail("accept");
        close(fd);
        fd = peer;
    } else {
        if (inet_pton(AF_INET, argv[1], &addr.sin_addr) != 1) {
            fprintf(stderr, "Invalid IPv4 address\n");
            return 1;
        }
        if (connect(fd, (struct sockaddr *)&addr, sizeof addr) < 0)
            fail("connect");
    }

    fprintf(stderr, "Connected. Press Ctrl-D to end the chat.\n");
    chat(fd);
    close(fd);
    return 0;
}
