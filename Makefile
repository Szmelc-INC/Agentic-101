VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/Szmelc-INC/Agentic-101/internal/cli.Version=$(VERSION)
PREFIX  ?= /usr/local

.PHONY: build test vet fmt completions install clean

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ctp ./cmd/ctp

test: vet
	go test ./...
	python3 -I harnesses/claude-code/statusbar/statusbar.py --self-test

vet:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "gofmt needed" && exit 1)
	go vet ./...

fmt:
	gofmt -w .

completions: build
	mkdir -p completions
	./bin/ctp completion zsh  > completions/_ctp
	./bin/ctp completion bash > completions/ctp.bash
	./bin/ctp completion fish > completions/ctp.fish

install: build completions
	install -Dm755 bin/ctp $(DESTDIR)$(PREFIX)/bin/ctp
	install -Dm755 harnesses/claude-code/statusbar/statusbar.py $(DESTDIR)$(PREFIX)/bin/statusbar-10k
	install -Dm644 completions/_ctp $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_ctp
	install -Dm644 completions/ctp.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/ctp
	install -Dm644 completions/ctp.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/ctp.fish
	mkdir -p $(DESTDIR)$(PREFIX)/share/agentic-101
	cp -r harnesses/claude-code/plugins $(DESTDIR)$(PREFIX)/share/agentic-101/

clean:
	rm -rf bin completions
