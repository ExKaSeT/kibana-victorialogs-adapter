# Contributing

Read [AGENTS.md](AGENTS.md) for engineering rules and commit format. Use the Go version from `go.mod`, GoImports, golangci-lint and Docker.

## Local checks

```sh
make fmt vet lint
go test ./... -cover -race
make openapi-lint  # when docs/openapi.yaml changes
docker build -t kibana-victorialogs-adapter .
```

## Integration checks

Use a disposable VictoriaLogs backend. Confirm the live tests actually execute, since they skip when the backend is unavailable.

```sh
docker compose -f docker/docker-compose.test.yml up -d victorialogs
go test -count=1 -v -tags=integration ./tests/integration/...
docker compose -f docker/docker-compose.test.yml down
```

See [Testing](docs/compatibility/TESTING.md) for the pinned Kibana comparison and local `pr` run. Include the checks performed in the pull request. Report vulnerabilities through the private channel in [Security](SECURITY.md).
