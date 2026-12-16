.PHONY: build test integration verify fmt-check

build:
	go build -o bin/jmux ./cmd/jmux

test:
	go vet ./...
	go test ./...

integration: build
	python3 integration/test_jmux.py

fmt-check:
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	if [ -n "$$files" ]; then echo "Run gofmt on $$files"; exit 1; fi

verify: fmt-check test integration
	go mod verify
