# 14. Robustness and remaining fixes

Fixes from the October 2026 audit that don't belong to another workstream.
Each section names what changed, what users or integrators will notice, and the tests.

## Expressions (JSONata, goja) and alert templates

**Probe JSON queries and flow expressions** (`internal/probe/jsonquery.go`, `internal/modules/flows/expr.go`)
- `regexp2.DefaultMatchTimeout` is 1s, so a backtracking regex can't run forever. A match that times out counts as no match.
- These builtins throw a RangeError for results over 1 MiB: `String.prototype.repeat`, `padStart`, `padEnd`, `concat` and `Array.prototype.join`. JSONata's `$pad` and `$join` go through `join`.
- Probe documents over 1 MiB and expressions over 10,000 characters are refused.
- Evaluation runs on its own goroutine. At the deadline the caller interrupts the VM and returns a timeout, even if native work is still going.
- While 4 or more abandoned evaluations are still running, new ones are refused.
- Known limit: repeated `+` concatenation in a flow expression is bounded only by the 1s interrupt. Only admins write flow expressions.

**Alert templates** (`internal/modules/alerts/template.go`)
- `{{$x = ...}}` assignments are refused when a template is saved. `:=` declarations are still allowed.
- `replace` with an empty `old` is refused.
- Every string-producing function refuses values over 64 KiB, even values only stored in a variable.
- Each run binds the functions to a deadline guard. Past the deadline, every function call and write fails, so the execution goroutine ends.

## Action dependency lock

`actions/depsrun.go` takes the install lock with `platform.LockConn`. The lock is held on a dedicated connection outside the pool, scoped by `current_schema()`, with a 10-minute bounded wait.

## Webhooks

- **Automation deliveries:** the hook reads the body and checks the signature before taking an intake slot. An unknown, disabled or unsigned trigger and a bad signature all get the same `404 Trigger unavailable`; a bad signature used to get 401.
- **Pushed commits:** for every provider, the commit in a delivery must be the configured branch head or one of its ancestors.
  - The check fetches the branch's last 200 commits and runs `git merge-base --is-ancestor`.
  - A commit not on the branch gets 422 and is recorded as ignored.
  - A failed check gets 503 and is recorded as blocked.
- **Kubernetes, Helm and GitOps hooks:**
  - The token is read from `Authorization: Bearer`, then `X-WMI-Token`, then `X-Gitlab-Token` (Helm and GitOps only).
  - `?token=` is used only when no header is sent.
  - The 5-second reuse window is a single conditional UPDATE.
- **Event Grid triggers:**
  - New `POST /api/triggers/{id}/token` rotates the token of an Event Grid or SMTP email trigger.
  - The hook accepts the token from a header.
  - A repeated event (same source and `id`) is answered 200 and skipped for 24 hours. The dedupe table is `event_trigger_events`.
- **Workspace Git hook:**
  - The secret is sealed with the Vault. Old plain values still work and are sealed on first use.
  - New `POST /api/workspaces/{id}/git/secret` rotates it.
  - The hook accepts the secret from `Authorization: Bearer`, `X-WMI-Token` or `X-Gitlab-Token`, or as a body signature in `X-Hub-Signature-256`, `X-Gitea-Signature` or `X-Forgejo-Signature`.
  - Pulls of one workspace are serialized and coalesced.

## SCIM

- Emails are validated and checked with `freeEmail`. userName, externalId and email conflicts are checked before anything is written, and all give the same 409.
- `externalId` can't change once it is set.
- An email change bumps `auth_epoch`, ends sessions, voids pending password resets and tells the old address.
- SCIM-managed accounts can't request or confirm a password reset, and can't set a local password.
- At first sign-in, `scimMatch` links only viewer accounts. Linking a higher role needs an admin, through the existing link flow.

## Federation

- Keys minted by a JWT exchange are always marked capped.
- GitHub rules can require `repositoryId` and `repositoryOwnerId`. GitLab rules can require `projectId` and `namespaceId`.
  - When set, the matching claim must equal it.
  - A rule needs the name or the ID.
  - Use the IDs: names can be reused after a rename.
- Concurrent checks of the same token share one verification, and concurrent key fetches for an issuer share one call.
- Key fetches keep their once-a-minute backoff even when nothing is cached. `last_error` is written at most once a minute per issuer.
- JWT bearer verification is limited to 600 a minute per client address. An address is blocked for the rest of the minute after 20 untrusted tokens.

## Backups

- **Browsing, downloads and restore plans:**
  - By default they use only the server that made the snapshot, while it is online.
  - Using another server needs `environmentId` and `confirmServer` set to that server's name, because it receives the repository's credentials.
  - Restore plans onto another server must be confirmed by typing its name.
- **Streaming downloads:**
  - The write deadline is extended while streaming.
  - The audit entry records the real outcome.
  - A failure after the stream started aborts the response, so the client doesn't save a truncated file.
- **Repository environment:**
  - Each backend has its own allow-list of variables (`internal/backupenv`), checked by Core on save and again by the agent before every restic run.
  - rclone options that run commands or programs, or point to config files or remote control, are refused.
  - Stored repositories with other variables fail until they are edited.

## Secrets that follow a host change

When the destination host of an alerter, an uptime monitor or the vulnerability AI `baseUrl` changes, the saved secret must be re-entered or cleared, or the save returns 400. The helper is `platform.SameHost`.

## Workers

- On its first heartbeat, a worker gets its own secret (`wms_…`), sent in the new `X-Worker-Secret` header.
  - The secret stays pending until the worker sends it back. From then on, every worker request must carry it.
  - Workers older than this change keep working without it.
- **Recovery:** issuing a new group token clears the secrets of that group's workers.
- **Storage:** the worker keeps its secret in `WMI_WORKER_SECRET_FILE`, or under the user config directory.
- **Package paths:** worker package file paths are checked with `filepath.Rel`, and so are result and workflow paths. A bad path now fails the run instead of being skipped.

## Compose host-file guard

With "Deny bind mounts" on, `CheckCompose` also refuses:
- `secrets` and `configs` with `file:`
- `env_file`
- `extends` with `file:`
- `include`
- local `build` contexts. Remote git and http contexts are still allowed.
- named volumes whose `driver_opts` bind a host path
