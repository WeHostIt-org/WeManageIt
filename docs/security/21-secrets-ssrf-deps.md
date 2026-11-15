# 21. Secrets, outbound requests and dependencies

Fixes from the November 2026 security review for stored secrets, requests Core makes on someone's behalf, and dependencies: M-3, M-13, M-17, L-12, L-13, L-14, L-16, L-21, I-5 and I-6. I-13 followed in a separate commit. The release-path items (L-19, L-20, I-14) are deferred, as described at the end.

## Audit-trail redaction gaps (M-3)

**What was wrong:** the audit trail stored some write-only secrets as sent. It is readable by administrators and forwarded to syslog and SIEM destinations. The fields:
- a GKE service account key on `POST /api/kubernetes/cloud` and on environments (`tls.cloud.serviceAccountJson`);
- connection resources' Azure `accountKey`, GCS `serviceAccountKey`, and custom types' password fields;
- paging providers' `destination.fields`, where SMS gateways keep their keys.

**What changed**
- `platform.AuditBodyPaths` names a route's write-only paths from the body itself, so it works when stored entries are re-redacted, where there is no request. Connection resources use it: the password-format fields of the built-in or plugin type the body names. For a custom type, an unknown type or no type, every value field is redacted.
- Environments, the managed-cluster import and paging providers declare their fields (`audit_secrets.go` in each module). Paging providers share the alerters' list (`alerts.DestinationSecrets`).
- The name rules also catch `serviceAccountJson`/`serviceAccountKey` and keys ending in `accountKey`, `accessKey`, `hashKey`, `sharedKey`, `signingKey`, `masterKey`, `encryptionKey` and `clientKey`.
- `RedactionVersion` is 3, so the next start redacts stored entries again (see `internal/modules/audit/hardening.go`).
- Test: `TestAuditSecretsNeverReachTheTrail` (internal/server) covers each route.

## Web-view page probe (M-13)

**What was wrong:** any viewer could have Core fetch an address and learn its status, title and favicon, including private and loopback addresses.

**What changed** (`internal/modules/webviews/probe.go`)
- The probe's dialer refuses private addresses (`probe.IsPrivate`) unless the caller is an administrator or the host is one the web view already allows.
- Each redirect is checked against the policy again, and the private-address permission does not carry across a redirect.

## Vulnerable dependencies (M-17)

Raised to fixed versions: `golang.org/x/net` 0.62.0, `klauspost/compress` 1.20.2, `pgx` 5.9.2, `grpc` 1.83.1, OpenTelemetry 1.45.0, and others (`go mod tidy`).

**Still open:**
- `crewjam/saml` has no upstream fix.
- The Go builder image should be pinned to 1.26.11 or later by digest (see L-19).

## Paging hosts checked only when saved (L-12)

**What was wrong:** a paging provider's SMTP host, and Apprise contact methods' targets, were checked against private addresses only when saved. A name could resolve elsewhere later.

**What changed**
- Paging providers record whether an administrator saved them (`admin_saved`, incidents migration 5). Existing rows take their creator's current role.
- SMTP connections for a provider an administrator did not save use a guarded dialer (`alerts.WithSMTPDialer`). That dialer refuses metadata addresses always, and private addresses unless the host is listed in Incident settings.
- Apprise targets are checked again at send time. The Apprise API resolves names itself, so this narrows the window rather than closing it.
- Test: `TestSMTPDialerFromContext` (alerts).

## Address classification (L-13)

`probe.IsPrivate` and `IsMetadata` now also treat these as private:
- "this network" (0/8), IETF assignments (192.0.0/24), benchmarking (198.18/15) and class E (240/4);
- Teredo;
- NAT64 and 6to4 addresses, by the IPv4 address they carry.

Test: `TestIsPrivateSpecialRanges`.

## Uptime export with secrets (L-14)

`GET /api/uptime/export?secrets=true` now needs a recent browser sign-in (step-up), like other secret exports.

## Master key (L-16)

`LoadKey` refuses a `master.key` that is not 32 bytes (raw, hex or base64). Before, any length was silently hashed.

**Deferred:** master-key rotation.

## Database TLS in the examples (L-21)

`sslmode=prefer` falls back to plain text without saying so, and the bundled PostgreSQL serves no TLS.
- The native example now connects over the Unix socket. It notes the `pg_hba.conf` line password sign-in needs, and to use `verify-full` for a remote database.
- The Kubernetes example says `sslmode=disable` for the bundled, NetworkPolicy-restricted database, and `verify-full` for any other.

## SSH Action host keys (I-5)

**What was wrong:** an SSH Action whose secret had no `fingerprint:` accepted any host key. An on-path attacker could receive the password, the script and the variables exported to it.

**What changed:** without a fingerprint the run stops before signing in. The error names the key the host showed, so it can be checked on the host and added.

**Upgrade note:** existing SSH Actions without `fingerprint:` fail until it is added. Docs: WORKERS.md, ACTIONS.md.

## Trigger tokens at rest (I-6)

Event Grid and SMTP trigger tokens are sealed with the vault, bound to their trigger (`triggers.token`).
- Tokens stored in the clear are sealed at start.
- Comparisons are constant-time, including the SMTP recipient check.
- The API still shows them in the trigger's address or endpoint.

## Deferred

- **L-19, I-14:** pin the release path's images (`golang:1.26`, the BuildKit builder, `node:24-alpine`) and the Compose tags by digest. This needs the current digests from the registries.
- **L-20:** sign the digests the build produced rather than what the tag points to after the push. Each per-platform push carries an attestation manifest, so the index's entries are not the digests `buildx build` reports. The check has to be built and tried in the release pipeline.

## Web dev dependencies (I-13)

vite is 7.3.8, and `npm audit fix` raised source-map-js and fast-uri. `npm audit` in `web/` reports none.
