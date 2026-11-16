# Security hardening (audit 2026-10-20)

Records of the fixes from the October 2026 security audit. Each workstream landed as its own
merge request on the integration branch `security/master`, which merged into `main` (!138,
2026-10-21); the later workstreams and follow-up requests merged the same way. Every workstream
below is on `main`. Each record describes what changed and why; its follow-ups list what was
left for later.

| # | Workstream | Status |
|---|---|---|
| 1 | [Authorization boundary](01-authorization-boundary.md) (request fields, server endpoint/security, raised roles) | Merged (!144; identity administrator boundaries !158) |
| 2 | [Code execution on Core](02-core-exec.md) (Action sandbox, app builds, kubectl output formats) | Merged (!152; run access for admin Actions !168) |
| 3 | [HTTP routes](03-http-routes.md) (raw responses, signed-in routes, signed route scope) | Merged (!154) |
| 4 | [Release integrity and CI](04-release-integrity.md) (signed images, verified self-upgrade, pinned images, non-root image) | Merged (!153; bubblewrap in the Core image !159) |
| 5 | [Sign-in rate limiting and authentication hardening](05-auth-limits.md) | Merged (!156) |
| 6 | [Audit log secret redaction](06-audit-redaction.md) | Merged (!143) |
| 7 | [Uptime agent trust and consensus](07-uptime-agents.md) | Merged (!163) |
| 8 | [Remediation plan scope](08-remediation-scope.md) | Merged (!155) |
| 9 | [Plugin runtime hardening](09-plugin-runtime.md) | Merged (!157) |
| 10 | [Plugin catalog integrity](10-catalog-integrity.md) | Merged (!148) |
| 11 | [Resource-mode scoping and live sockets](11-resource-mode.md) | Merged (!150) |
| 12 | [Agents and transport](12-agents-transport.md) | Merged (!164; API contracts for agent approval and CA rotation !165) |
| 13 | [Public data and probe SSRF](13-public-data-probe-ssrf.md) | Merged (!151) |
| 14 | [Robustness and remaining fixes](14-robustness.md) | Merged (!160) |
| 15 | [Workspace and workflow authorization](15-workspace-authorization.md) | Merged (!161) |
| 19 | [Core isolation from workspace scripts and resources](19-core-isolation.md) (review 2026-11: C-1, C-2, M-4) | In progress |
| 20 | [Sign-in and session hardening](20-auth-hardening.md) (review 2026-11: M-6, M-7, L-1, L-3, L-4, L-22) | In progress |
| 21 | [Secrets, outbound requests and dependencies](21-secrets-ssrf-deps.md) (review 2026-11: M-3, M-13, M-17, L-12, L-13, L-14, L-16, L-21, I-5, I-6) | In progress |

Generated files (`docs/openapi.json`, `clients/`, `internal/cli/operations.json`) were
regenerated once on the integration branch after the workstreams merged, not in each merge request.
