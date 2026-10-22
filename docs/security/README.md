# Security hardening (audit 2026-10-20)

Integration branch `security/master` for the fixes from the October 2026 security audit.
Each workstream lands as its own merge request targeting this branch; this branch then
merges into `main` once all of them are in and the full pipeline passes.

| # | Workstream | Status |
|---|---|---|
| 1 | Authorization boundary (request fields, server endpoint/security, raised roles) | open |
| 2 | Code execution on Core (Action sandbox, app builds, kubectl output formats) | open |
| 3 | HTTP routes (raw responses, signed-in routes, signed route scope) | open |
| 4 | Release integrity and CI (signed images, verified self-upgrade, pinned images, non-root image) | open |
| 5 | Sign-in rate limiting and authentication hardening | open |
| 6 | Audit log secret redaction | open |
| 7 | Uptime agent trust and consensus | open |
| 8 | Remediation plan scope | open |
| 9 | Plugin runtime hardening | open |
| 10 | Plugin catalog integrity | open |
| 11 | Resource-mode scoping and live sockets | open |
| 12 | Agents and transport | open |
| 13 | Public data and probe SSRF | open |
| 14 | Robustness and remaining fixes | open |

Generated files (`docs/openapi.json`, `clients/`, `internal/cli/operations.json`) are
regenerated once on this branch after the workstreams merge, not in each merge request.
