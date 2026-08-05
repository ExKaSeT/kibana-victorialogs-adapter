# Security Policy

## Reporting a Vulnerability

Report security issues privately — **do not open a public GitHub issue**. Email
the maintainers at `security@ekarisky` with a description and, if possible, a
reproduction. You will receive an acknowledgement within 3 business days. Please
do not disclose the issue publicly until a fix has been released.

## Scope

This policy covers the `kibana-victorialogs-adapter` binary — the API gateway
that lets Kibana / OpenSearch Dashboards use VictoriaLogs as a log backend.

## Threat Model and Posture

The adapter is a **trusted-side translation proxy**. It is designed to sit
**behind an ingress / load balancer** that handles authentication, authorization,
TLS termination, and network policy. It is not designed to be exposed directly
to untrusted networks.

| Concern | Posture |
|---|---|
| Authentication / authorization | **None in-process.** The `/_security/*` endpoints are stubs that always succeed so Kibana's auth probes pass. Enforce authn/authz at the ingress. |
| TLS | **Terminated at the ingress / LB**, not in the adapter (plain HTTP on the wire). mTLS termination in the adapter is on the backlog. |
| VictoriaLogs tenant isolation | Per-index-pattern routing (`PROXY_TENANTS`) sets `AccountID` / `ProjectID` headers; rely on VL's tenant separation. **Tenancy is enforced by the backend**, not by the adapter — a tenant rule is a routing hint, not an access-control decision. |
| Rate limiting | Optional per-client-IP token bucket (`PROXY_RATE_LIMIT_RPS`, XFF-aware). **Per-replica**, not cluster-wide. |
| Secrets | None are stored. Config is env / YAML; never commit secrets. Logs are structured `slog` and never log secrets or PII. |
| Input trust | Request bodies are parsed as ES Query DSL / NDJSON at the HTTP boundary and translated; logs from VictoriaLogs are re-serialized as ES JSON. |
| Saved objects | Stored in BoltDB (single-writer, one replica) or etcd (HA, last-write-wins; optimistic CAS is on the backlog). Backup endpoint exposes the BoltDB file — protect it like the data it contains. |
| Supply chain | Deps are pinned in `go.sum`; `.github/workflows/security.yml` runs `govulncheck` on every change. No deprecated / beta / unmaintained libraries (per AGENTS.md). |

## Operational Hardening Recommendations

- Deploy **behind an authenticated ingress** with mTLS or OIDC; never expose
  port 9200 directly to the internet.
- Restrict egress to only the VictoriaLogs / etcd endpoints the adapter needs.
- Run as a non-root user with a read-only root filesystem (the Helm chart
  supports a persistent volume for the BoltDB file).
- Protect `GET /_savedobjects/backup` at the ingress — it returns the raw
  saved-object store.
- If `PROXY_RATE_LIMIT_RPS > 0`, set the same value on every replica and put a
  cluster-wide limiter at the ingress (the in-process limiter is per-replica).
- Rotate the BoltDB file behind a volume snapshot policy, or use the etcd
  backend with `etcdctl snapshot save` for HA deployments.

## Security Reviews

Material changes to the request path, the translator, the security stubs, or
the storage engines are security-reviewed before merge. Run
`govulncheck ./...` locally before proposing a change.
