.PHONY: build vet lint test test-race bench py-sync py-test

build:
	go build ./...

vet:
	go vet ./...

lint:
	staticcheck ./...

test:
	go test ./...

# Needs cgo, so on Windows it requires a C compiler; CI runs it.
test-race:
	go test -race ./...

bench:
	go test -run '^$$' -bench . -benchmem ./...

py-sync:
	uv sync --locked --project python/twin-ann

py-test:
	cd python/twin-ann && uv run pytest -q
