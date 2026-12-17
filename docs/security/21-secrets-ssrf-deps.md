# 21. Secrets, outbound requests and dependencies

Fixes from the November 2026 security review for stored secrets, requests Core makes on someone's behalf, and dependencies: M-3, M-13, M-17, L-12, L-13, L-14, L-16, L-21, I-5 and I-6. I-13 followed in a separate commit. The release-path items (L-19, L-20, I-14) followed on 2026-11-17, as described at the end.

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

Later raised for the `govulncheck` CI job: `emersion/go-smtp` 0.25.1 (GO-2026-7029), OpenTelemetry `otel/sdk` and `otel/trace` 1.47.0 (GO-2026-6974), `gobwas/ws` 1.5.0 (GO-2026-6940), `crewjam/saml` 0.5.2 (GO-2026-6909), `go-git/go-billy` 5.9.0 (GO-2026-5597, GO-2026-5490), and `gorilla/websocket` pinned to commit `d67f41855da4` (GO-2026-6278), because no tagged release has that fix yet. Move it to a tag once one ships.

**Still open:** nothing that our code calls. The Go builder images are now 1.26.12, pinned by digest (see L-19 below).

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

## Web dev dependencies (I-13)

vite is 7.3.8, and `npm audit fix` raised source-map-js and fast-uri. `npm audit` in `web/` reports none.

## Release path follow-up (2026-11-17)

L-19, I-14 and L-20 were deferred from the first pass because they needed the registries' current digests and a change to the release job.

### Images pinned by digest (L-19, I-14)

**What was wrong:** the release path ran on moving tags. CI built the release tool, the agents and the web app with `golang:1.26` and `node:24-alpine`, buildx started whatever `moby/buildkit:buildx-stable-1` was that day, and the Compose files pulled the bundled database by tag. A changed or compromised tag would have reached a signed release, or every new install. The Dockerfiles' Go image was also older than 1.26.11.

**What changed:** each of these is now `tag@sha256:<multi-platform index>`:

| Image | Where |
|---|---|
| `golang:1.26.12` | every Go job in `.gitlab-ci.yml` (was `golang:1.26`) |
| `golang:1.26.12-alpine` | `Dockerfile`, `Dockerfile.agent`, `Dockerfile.runner` (was an older 1.26) |
| `node:24-alpine` | every Node 24 job in `.gitlab-ci.yml`, `Dockerfile` |
| `moby/buildkit:buildx-stable-1` | the release job's builder (`docker buildx create --driver-opt image=…`) |
| `rust:1-bookworm` | the desktop jobs, whose installers the release publishes |
| `pgvector/pgvector:0.8.6-pg18-bookworm` | `compose.yaml`, `deploy/swarm/stack.yaml`, the CI test database, `scripts/smoke-image.sh` |

Already pinned and unchanged: `docker:28` and `docker:28-dind`, `tonistiigi/binfmt`, and the Dockerfiles' Alpine and docker CLI images.

**Refreshing a pin:** look up the tag's current index digest, then replace the digest everywhere the same tag appears (`git grep '<image>:<tag>@'`), so one tag has one digest across files. Use the index, not one platform's manifest:

```
docker buildx imagetools inspect golang:1.26.12 --format '{{json .Manifest}}'   # its "digest"
```

Without Docker, the registry gives the same digest anonymously: get a pull token from `https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/golang:pull`, then `HEAD https://registry-1.docker.io/v2/library/golang/manifests/1.26.12` with that token and `Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json`. The `Docker-Content-Digest` header is the pin. For a Go patch release, change the tag too (`golang:1.26.13`).

**Known limits**
- Core's own images in the shipped Compose files stay on tags (`server:latest`, `agent:latest`, `server:1`): they change with every release. Pin one with the signed digest from the release notes.
- Core's database move (`internal/pgmaint`, `WMI_POSTGRES_IMAGE`) and the Kubernetes manifest (`deploy/kubernetes/postgres.yaml`) still name the pgvector image by tag.
- Jobs that publish nothing stay on tags: `rust:1`, `python:3.12-slim`, `node:22`, `ubuntu:24.04`, and GitLab's scanning templates.
- Pins don't update themselves. Base-image fixes arrive only when someone refreshes them.

### Signing what was built (L-20)

**What was wrong:** `scripts/release-sign.sh` signed whatever `<image>:<version>` pointed to after the push. Something that could push to the registry between the build and the signing could have had its own index signed.

**What changed**
- Each per-platform `docker buildx build --push` writes `--metadata-file`, and the job reads the digest it produced (`containerimage.digest`).
- The index is created from those digests (`<image>@sha256:…`), not from the per-platform tags.
- `scripts/release-check-index.sh` reads each built digest. With an attestation, that is a small index of the image manifest and its attestation manifest, which is why the final index's entries are not the digests buildx reports. The script requires the pushed index to hold exactly those manifests, no more and no fewer, and prints the index digest. Every read is by digest, so the digest printed names the content that was checked.
- `release-sign.sh` signs `SERVER_DIGEST` and `AGENT_DIGEST`, the checked digests, and fails without them. It no longer resolves a tag.
- Test: `TestReleaseJobPassesVersionToSigning` (cmd/release) runs the job's script with docker stubbed. It checks that the index is made from the built digests, checked against them, and that signing gets the checked digests.

**Known limits**
- Not yet run in a real release. The job and the check were tried with docker stubbed and against a fake registry. The first release after this merge is the real test: a failure stops the job before signing.
- The tags (`<version>`, `<minor>`, `<major>`, `latest`) move when the index is created, before the check. If the check fails, they point to an unsigned index. In-app upgrades refuse it, but `docker compose pull` does not check signatures.
- The release job now installs `jq`, unpinned, from Alpine's repository, as it already did `git` and `curl`.
