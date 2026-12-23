# 6. Audit log secret redaction

Audit finding **MH1** (secrets in the audit trail in plain text) and the Low finding
"the audit chain head isn't anchored externally".

## The problem

Before an API operation runs, the audit trail records its JSON body. Redaction matched
key names only (`password`, `token`, `secret` …), so write-only values under other names
were stored, and forwarded to syslog and SIEM destinations, in plain text: Slack, Discord
and Teams webhook addresses, Apprise targets, header values such as `X-API-Key`,
PagerDuty routing keys, monitor database connection strings, request bodies and headers,
SNMP communities and v3 keys, gRPC metadata, backup repository variables such as
`B2_ACCOUNT_KEY`, rclone secret options, and whole Uptime Kuma backups.

## The fix

### Write-only fields declared per operation

A module declares the write-only fields of each operation's request body next to its
handlers:

```go
var _ = platform.AuditSecrets("POST /api/alerters", "destination.url", "destination.targets", "destination.headers.*")
```

Routes are the API catalog's `METHOD /api/path/{id}`; paths are dot-separated JSON names
where `*` matches any key or array element. The audit trail redacts those paths whatever
they are called (`platform.RedactRoute`), then applies the name rules below. Declarations
live in a small `audit_secrets.go` file in each module. A test in `internal/server`
checks that every declared route exists in the catalog, and that alerter, monitor, backup
repository and policy, registry, plugin connection and Kuma import secrets never reach
the stored details.

Routes that deploy or run a workload declare their environment values, commands, arguments,
Compose and env files, and variables, since any of them may hold a password: containers
(create, replace, run a command), Stacks, Swarm services and stacks, Kubernetes
applications, Helm values and manifests piped to kubectl, container groups, builds, fleets,
templates, add-ons, terminal commands, Actions, checkouts and backup policy hooks. The entry still says who did what to which
resource. The kubectl shell records its command line on purpose, so a password typed there
is stored: pass secrets as input. `TestAuditWorkloadEntries` covers new and already stored entries.

Bodies whose keys are names people choose stay in the `unrecorded` list (Kubernetes
Secrets and manifests), and their handlers record a summary.

### Wider name rules (backstop)

`platform.Redact` also replaces:

- values under `connectionString`, `dsn`, `community`, `authKey`, `privKey`,
  `routingKey`, `integrationKey`, `api-key`, `webhookUrl` and `webhook`;
- `url`, `urls`, `target` and `targets` under a `destination(s)`, `webhook(s)`,
  `notification(s)` or `apprise` object;
- every header value under `headers` (maps, `name`/`value` lists, or raw header text);
  header names stay readable.

### Entries already stored

On start, Core brings stored entries up to the current rules once per
`audit.RedactionVersion` (raise it whenever the rules widen):

1. It takes the sealer's lock, seals what is finished and verifies the chain.
2. It redacts every entry's details (a recorded request's body by its route's declared
   fields, then everything by name). Numbers keep their exact value.
3. **When the chain verifies**, the entries from the first changed one on are sealed
   again, continuing from the unchanged digest before it. An `audit.redact` entry records
   the head it replaced (sequence number and digest), where resealing started and the new
   head, and a signed head (`audit.head`) is exported straight after.
4. **When the chain does not verify**, sealing again would hide whatever broke it. The
   entries are redacted but keep their digests, so **Verify** reports each one as changed,
   and `audit.redact` lists their sequence numbers (up to 1000) to explain it.

Trade-off: rewriting sealed entries in place removes the secrets from the database, the
Activity page and later exports, at the cost of the old digests. We chose this over
"store a redacted copy and delete the originals later" because that keeps the plain-text
secrets in the database until retention removes them, and needs a second table that the
chain, exports and forwarding would all have to understand. Resealing needs the master
key and only runs over a chain that verified first. The `audit.redact` entry and the
signed heads that destinations already hold show when and from where the chain was
resealed, so a collector holding an older head can tell a re-redaction from tampering.

**Copies already forwarded to destinations, and exports, are not changed.** Rotate the
secrets they carried: alerter webhooks and keys, monitor credentials, backup repository
keys, registry passwords.

### Chain hardening

- **Signed heads.** Every hour, when the chain has grown, Core signs the head (sequence
  number, digest, time) with an Ed25519 key derived from the master key and records it as
  an `audit.head` entry. That entry is forwarded to every destination of the trail
  whatever its categories, and the head is also written to the service log. **Verify**
  reports the public key (`signingKey`); `audit.VerifyHead` checks a head. A collector
  that keeps heads can later show that history up to each one was not changed or cut,
  even by someone who holds the database.
- **Keyed anchor.** The anchor (where verification starts after retention) carries an
  HMAC with the chain key. Moving it to pass removed entries off as pruned is reported as
  "the anchor was moved without the key". The anchor in place at upgrade is trusted once.
- **Stale entries.** Requests recorded as `started` more than 24 hours ago (left by a
  replica that stopped) are marked `interrupted` hourly, so they are sealed. A stream still
  open after a day keeps running, but its entry no longer changes when it ends.

## API changes

- `AuditVerification` gains `signingKey` (string): the Ed25519 public key that signs
  `audit.head` entries.
- New audit actions: `audit.redact`, `audit.head`. No new routes.
- Schema: `audit_settings` gains `anchor_mac` and `redaction_version` (module migration
  `audit` version 2).
