# Contributing
## Develop and verify locally

Read [AGENTS.md](../AGENTS.md) before making changes. Use a branch based on an
up-to-date main and Conventional Commits. The module declares the patched Go
toolchain. From the repository root:

```bash
cd backend
go mod verify
go test ./...
go test -race -count=1 ./...
go vet ./...
go build -trimpath -o /tmp/pelican-mc-router ./cmd/server
```

Use [the testing guide](TESTING.md) for browser, Docker/Podman and real engine
checks. Run integration against disposable SQLite, loopback fixtures and
synthetic credentials. Keep production state out of the test environment.

The root Makefile provides `make verify`, `make test`, `make race`,
`make vet`, `make build` and `make compose`. Override `GO` or `BINARY`
for a different local toolchain executable or build destination.
