CFLAGS ?= -std=c11 -Wall -Wextra -O2

chat: main.c
	$(CC) $(CPPFLAGS) $(CFLAGS) $(LDFLAGS) -o $@ $< $(LDLIBS)

.PHONY: clean
clean:
	rm -f chat
