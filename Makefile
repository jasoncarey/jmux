.PHONY: build sidebar controller modal preview test integration verify fmt-check lint

build:
	go build -o bin/jmux ./cmd/jmux

sidebar:
	go build -o bin/sidebar/jmux ./cmd/jmux

controller modal:
	go build -o bin/$@/jmux ./cmd/jmux

preview:
	go build -o bin/jmux-preview ./cmd/jmux

test:
	go vet ./...
	go test ./...

integration: build
	python3 integration/test_jmux.py

fmt-check:
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	if [ -n "$$files" ]; then echo "Run gofmt on $$files"; exit 1; fi

data_home := $(or $(XDG_DATA_HOME),$(HOME)/.local/share)
node_bin := $(lastword $(wildcard $(data_home)/nvm/v*/bin))
lint_path := $(PATH):$(data_home)/nvim/mason/bin$(addprefix :,$(node_bin))

lint:
	@export PATH="$(lint_path)"; \
	golangci-lint run ./... && \
	ruff check --no-cache integration && \
	pyright integration && \
	markdownlint-cli2 '*.md'

verify: fmt-check lint test integration
	go mod verify
