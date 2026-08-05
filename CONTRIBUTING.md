# Contributing

Thanks for contributing to the Kibana-VictoriaLogs Adapter. This guide covers
branches, commits, the test/lint gate, and where the project's design lives.
Read [AGENTS.md](AGENTS.md) before any non-trivial change — it is the canonical
source of truth for the package layout, route table, env vars, and engineering
standards.

## Project at a Glance

The adapter is a Go gateway that lets Kibana / OpenSearch Dashboards use
VictoriaLogs as a log backend — translating ES Query DSL to LogsQL, serving
saved objects from BoltDB / memory / etcd, and stubbing the ES cluster /
security surface so Kibana boots. See [docs/architecture.md](docs/architecture.md)
for the system design and [docs/RFC.md](docs/RFC.md) for the query / aggregation
coverage matrix and Kibana version support.

## Prerequisites

- Go 1.26+ (`go.mod` pins it).
- `golangci-lint` for `make lint`.
- Docker / Compose for the local dev stack and integration tests (optional).
- VictoriaLogs v1.52.0+ for integration tests (the structured-error matrix is
  pinned to v1.52.0).

## Branch Naming

- `feat/issue-{number}-{description}` — new features
- `fix/issue-{number}-{description}` — bug fixes
- `refactor/issue-{number}-{description}` — code improvements
- `docs/issue-{number}-{description}` — documentation changes

## Pre-commit Gate

All of these must pass before a PR can merge:

```bash
gofmt -w ./... && golangci-lint run && go vet ./... && go test ./... -cover -race
```

Or use the Makefile targets:

```bash
make fmt vet lint test
make openapi-lint    # if you changed docs/openapi.yaml
```

CI (`.github/workflows/ci.yml`) runs the same gate plus `make build` and a
Docker image build on `main`. The security workflow runs `govulncheck` and a
trufflehog secret scan.

## Engineering Standards

(From [AGENTS.md](AGENTS.md#engineering-standards).)

- **Code:** MVP → incremental → TDD (failing test first). Return early; small
  functions (<50 LOC) and files (<300 LOC); flat structure; no circular deps;
  no duplication. Self-documenting code — comment only non-obvious logic; no
  commented-out code, no double blank lines, no emojis.
- **Testing:** Structure each test as happy path / edge / error / idempotency.
  Coverage: business logic 70%+, critical paths 90%+. Keep the suite under 300
  cases; delete obsolete tests with the code they covered.
- **Dependencies:** Stable, maintained, current only. No deprecated / beta /
  >2yr-old libraries.
- **Refactors:** extract but never change logic.

## Commit Messages

Use semantic commits. Small, atomic, sequential — no skipped phases. Tests /
lint / build must pass first. No backward-compat shims — delete old code.

```
[component] action: description
- Why change 1
- Closes #123
```

- `feat:` / `fix:` / `refactor:` / `test:` / `docs:` / `chore:` for the action,
  or a package / route name (`[query]`, `[savedobjects]`, `[proxy]`) for the
  component.
- Keep the subject ≤ ~70 characters; wrap the body at ~72 columns.
- Reference the issue with `Closes #N` on its own line.

## Workflow

1. Open or pick an issue; create a branch from `main` (see Branch Naming).
2. Plan non-trivial work before touching code — sketch the design against
   [docs/architecture.md](docs/architecture.md) and the relevant ADRs.
3. Write the failing test first, then the implementation.
4. Ensure the full pre-commit gate passes locally.
5. Open a PR using the template; wait for CI and reviewer approval.
6. Squash-merge to `main`.

## Updating Docs

- Source-of-truth docs live under `docs/` (`PRD.md`, `RFC.md`,
  `architecture.md`, `API.md`, `SETUP.md`, `roadmap.md`, `openapi.yaml`).
- After a structural change (new package / route / file split, dep change,
  test-count shift), update [AGENTS.md](AGENTS.md) — package tables, commands,
  env vars, and any new gotcha.
- Keep `docs/openapi.yaml` consistent with the route table and the
  `PathClassifier` in `internal/proxy`. `make openapi-lint` must pass.
- Record a change summary in `.claude/CHANGELOG.md`.

## Reporting Security Issues

See [SECURITY.md](SECURITY.md) — report vulnerabilities privately, not via a
public issue.
