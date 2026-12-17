.PHONY: verify test race vet build compose

GO ?= go
BINARY ?= /tmp/pelican-mc-router

verify: test race vet build

test:
	cd backend && $(GO) mod verify
	cd backend && $(GO) test ./...

race:
	cd backend && $(GO) test -race -count=1 ./...

vet:
	cd backend && $(GO) vet ./...

build:
	cd backend && $(GO) build -trimpath -o "$(BINARY)" ./cmd/server

compose:
	docker compose --file docker-compose.yml config
