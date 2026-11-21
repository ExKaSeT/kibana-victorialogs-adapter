# AGENTS.md

## Project

Go adapter for Kibana and VictoriaLogs. See [README](README.md) for verified versions, [architecture](docs/architecture.md) for package responsibilities and [API](docs/API.md) for request behavior and limits.

## Commands

```sh
docker build -t kibana-victorialogs-adapter .
go test ./...
go test ./internal/query/ -run TestTranslate
```

See [Contributing](CONTRIBUTING.md) for the local gate and live VictoriaLogs test command. See [Testing](docs/compatibility/TESTING.md) for the pinned comparison stacks. Update [scenario status](docs/compatibility/TEST-SPEC-STATUS.md) after comparative runs.

### Config

See [Setup](docs/SETUP.md#configuration) for environment variables and defaults.

## Engineering standards

- Plan non-trivial work before changing code. Use sub-agents for parallel research when the work benefits from it. Start with a failing test when changing behavior, fix the root cause and verify the result.
- Return early. Prefer flat, idiomatic Go, functions under 50 lines and files under 300 lines. Avoid circular dependencies, duplication and dead code. Keep refactors behavior-preserving.
- Check happy paths, edge cases, errors and idempotency. Target at least 70% coverage of business logic and 90% for critical paths. Keep the suite under 300 cases and remove obsolete tests with the code they covered.
- Keep secrets out of source and logs. Validate input at trust boundaries. Follow the [deployment security policy](SECURITY.md) and use maintained dependencies.
- Avoid destructive filesystem operations. Ask the user before running commands that require `sudo`. Prefer the Read tool for files and avoid printing sensitive content. Put product documentation under `docs/` and record changes in `.claude/CHANGELOG.md`.

## Git and commits

Use read-only Git commands unless the user explicitly authorizes Git writes. Preserve their changes and leave work for review. Keep commits small, atomic and sequential. Run the local checks first. Omit docs or plans from commits and omit `Co-authored-by` lines. Avoid backward-compatibility shims.

```text
[component] action: description
- Why change
- Closes #123
```

Keep [architecture](docs/architecture.md), [Setup](docs/SETUP.md) and [API](docs/API.md) aligned with structural changes.
