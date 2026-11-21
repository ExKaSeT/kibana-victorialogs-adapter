# Security policy

Report vulnerabilities through your organization's private security reporting channel. Include the affected version, impact, and a minimal reproduction with synthetic data.

## Access to the adapter

Run the adapter on a trusted network. Its Elasticsearch security endpoints return compatibility responses for Kibana. Enforce authentication, authorization, and TLS at the reverse proxy. Restrict access to `GET /_savedobjects/backup` as strictly as access to the database file itself.

- Tenant rules set VictoriaLogs `AccountID` and `ProjectID` headers according to the index pattern. Anyone who can select an index can select its matching route. Enforce tenant access before requests reach the adapter.
- Configure request limits at the trusted reverse proxy and restrict direct connections to the adapter.
- Keep logs, configurations, snapshots, and credentials on access-controlled storage. The Docker image runs as UID/GID `1001:1001` and requires a writable database directory.
- Restrict outgoing connections to the configured VictoriaLogs backend.

## Reviewing changes

Review changes to request handling, query translation, security stubs, and saved objects for data exposure.
