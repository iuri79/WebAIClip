BINARY := bin/webaiclip
PREFIX ?= $(HOME)/.local

.PHONY: build test vet fmt install uninstall clean

build:
	@mkdir -p $(dir $(BINARY))
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o $(BINARY) ./cmd/webaiclip

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

install: build
	install -Dm755 $(BINARY) $(DESTDIR)$(PREFIX)/bin/webaiclip

uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/webaiclip

clean:
	rm -rf bin
