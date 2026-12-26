VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/Szmelc-INC/Agentic-101/internal/cli.Version=$(VERSION)
BUDGET_LDFLAGS := -s -w -X github.com/Szmelc-INC/Agentic-101/internal/budget/cli.Version=$(VERSION)
AGENTIC_LDFLAGS := -s -w -X github.com/Szmelc-INC/Agentic-101/internal/agentic/cli.Version=$(VERSION)
CENTRALA_LDFLAGS := -s -w -X github.com/Szmelc-INC/Agentic-101/internal/centrala/cli.Version=$(VERSION)
PREFIX  ?= /usr/local
UNITDIR ?= $(PREFIX)/lib/systemd/user

.PHONY: build test vet fmt completions install clean

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ctp ./cmd/ctp
	go build -trimpath -ldflags '$(BUDGET_LDFLAGS)' -o bin/claude-budget ./cmd/claude-budget
	go build -trimpath -ldflags '$(AGENTIC_LDFLAGS)' -o bin/agentic ./cmd/agentic
	go build -trimpath -ldflags '$(CENTRALA_LDFLAGS)' -o bin/centrala ./cmd/centrala

test: vet
	go test ./...
	python3 -I harnesses/claude-code/statusbar/statusbar.py --self-test
	python3 -I -c "import ast,sys; ast.parse(open(sys.argv[1]).read())" harnesses/claude-code/budget-hook/budget_hook.py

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
	./bin/claude-budget completion zsh  > completions/_claude-budget
	./bin/claude-budget completion bash > completions/claude-budget.bash
	./bin/claude-budget completion fish > completions/claude-budget.fish
	./bin/agentic completion zsh  > completions/_agentic
	./bin/agentic completion bash > completions/agentic.bash
	./bin/agentic completion fish > completions/agentic.fish
	./bin/centrala completion zsh  > completions/_centrala
	./bin/centrala completion bash > completions/centrala.bash
	./bin/centrala completion fish > completions/centrala.fish

install: build completions
	install -Dm755 bin/ctp $(DESTDIR)$(PREFIX)/bin/ctp
	install -Dm755 harnesses/claude-code/statusbar/statusbar.py $(DESTDIR)$(PREFIX)/bin/statusbar-10k
	install -Dm644 completions/_ctp $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_ctp
	install -Dm644 completions/ctp.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/ctp
	install -Dm644 completions/ctp.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/ctp.fish
	install -Dm755 bin/claude-budget $(DESTDIR)$(PREFIX)/bin/claude-budget
	install -Dm644 completions/_claude-budget $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_claude-budget
	install -Dm644 completions/claude-budget.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/claude-budget
	install -Dm644 completions/claude-budget.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/claude-budget.fish
	install -Dm755 bin/agentic $(DESTDIR)$(PREFIX)/bin/agentic
	install -Dm644 completions/_agentic $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_agentic
	install -Dm644 completions/agentic.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/agentic
	install -Dm644 completions/agentic.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/agentic.fish
	install -Dm755 bin/centrala $(DESTDIR)$(PREFIX)/bin/centrala
	ln -sf centrala $(DESTDIR)$(PREFIX)/bin/hq
	install -Dm644 completions/_centrala $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_centrala
	install -Dm644 completions/centrala.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/centrala
	ln -sf centrala $(DESTDIR)$(PREFIX)/share/bash-completion/completions/hq
	install -Dm644 completions/centrala.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/centrala.fish
	install -Dm644 packaging/systemd/agentic-backup.timer $(DESTDIR)$(UNITDIR)/agentic-backup.timer
	install -Dm644 harnesses/claude-code/budget-hook/budget_hook.py $(DESTDIR)$(PREFIX)/lib/claude-budget/budget_hook.py
	install -Dm644 packaging/systemd/claude-budget-watch.timer $(DESTDIR)$(UNITDIR)/claude-budget-watch.timer
	mkdir -p $(DESTDIR)$(UNITDIR)
	sed 's|%h/.local/bin/claude-budget|$(PREFIX)/bin/claude-budget|' packaging/systemd/claude-budget-watch.service \
		> $(DESTDIR)$(UNITDIR)/claude-budget-watch.service
	sed 's|/usr/bin/agentic|$(PREFIX)/bin/agentic|' packaging/systemd/agentic-backup.service \
		> $(DESTDIR)$(UNITDIR)/agentic-backup.service
	install -Dm644 packaging/systemd/agentic-autopilot.timer $(DESTDIR)$(UNITDIR)/agentic-autopilot.timer
	sed 's|/usr/bin/agentic|$(PREFIX)/bin/agentic|' packaging/systemd/agentic-autopilot.service \
		> $(DESTDIR)$(UNITDIR)/agentic-autopilot.service
	mkdir -p $(DESTDIR)$(PREFIX)/share/agentic-101
	cp -r harnesses/claude-code/plugins $(DESTDIR)$(PREFIX)/share/agentic-101/

clean:
	rm -rf bin completions
