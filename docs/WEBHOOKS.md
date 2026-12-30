# Git webhooks and continuous deployment

Administrators can connect authenticated GitHub, GitLab, Gitea and Forgejo push events to queued operations from **Integrations → Git Webhooks**. Each trigger has one saved source repository, its configured branch, one action, an enabled state, an owner and its own encrypted secret. Multiple triggers can use the same repository.

| Action | Behavior |
| --- | --- |
| Fetch repository | Fetch an isolated snapshot at the push's exact commit and update the saved snapshot. Both initial fetch and later refresh use this operation; there is no persistent host checkout. |
| Deploy repository Compose | Fetch the pushed commit and deploy the source repository's single Compose file to its configured environment/project. |
| Deploy Git Stack | Deploy a [Git Stack](STACKS.md#git-stacks) that deploys from this repository, at the pushed commit, through the Stack's own pipeline (run directory, Compose files, environment and deploy steps). |
| Refresh saved Stack | Replace an editor stack's base Compose definition from the pushed commit, preserving overrides, environment settings and bindings. The environment/project must match the source repository. Does not deploy. Host-file stacks are excluded. |
| Refresh resource sync plan | Plan against the pushed commit of the sync's source repository. Additional source repositories retain their configured refs. Does not apply. |
| Apply reviewed resource sync plan | Apply only the saved, administrator-approved plan digest for the exact incoming commit. Existing drift/ownership checks still apply. Review a newer plan and update the trigger before it can apply that plan. |
| Build image | Build the pushed commit with a saved [image build](BUILDS.md) of this repository. A push arriving while an earlier build from the same build is queued or running cancels it, so only the newest commit finishes. |
| Pull checkout | Pull the pushed commit into a [checkout](CHECKOUTS.md) of this repository and run its scripts. On a [Builder](BUILDERS.md) with a saved command, clone afresh on a server the Builder chooses and run that command. |
| Run Flow | Run the saved [Flow](FLOWS.md) with its inputs' defaults, as one execution with its steps as child executions. |
| Run Action | Run an [Action](ACTIONS.md)'s deployed version, once for each push, so runs can overlap. Its inputs named `commit`, `branch` and `repository` get the full commit SHA, the branch and the saved repository's name; other inputs keep their defaults. The Action runs as the trigger's owner, and is refused when somebody who is not an administrator changed it since. |
| Run Procedure | Submit the existing Procedure with its normal immutable target snapshots, ordered stages and cancellation behavior. Its Git steps retain their configured refs; the incoming SHA is not injected into those steps. |

Repository build scripts are not available. Polling and drift reconciliation are provided by [GitOps automation](GITOPS-AUTOMATION.md), not by triggers, and deliveries are never retried automatically.

## Provider setup

1. Save an unpinned source in **Integrations → Git Repositories**, with an explicit branch. Configure Compose/environment/project if deploying or refreshing a stack.
2. Create a trigger in **Git Webhooks**. For reviewed apply, inspect the current plan in **Automation → Resource Syncs**, then approve that exact plan in the trigger editor.
3. Select **Set Up**, then **Generate Secret**. Copy the URL and secret; the secret is displayed only once. Use the externally reachable HTTPS URL if the current browser origin is an internal address.
4. In the provider, create a webhook for push events only, JSON content, with TLS verification enabled. Set the Secret (GitHub/Gitea/Forgejo) or Secret token (GitLab). The endpoint is `POST /hooks/automation/{trigger-id}`.
5. Push to the configured branch. Inspect **Deliveries**, then **View Execution** for actual completion. HTTP 202 with a job means accepted, not successfully deployed.

**Change windows:** when [GitOps automation](GITOPS-AUTOMATION.md) for the target has change windows, deploy (`git.deploy`) and Resource Sync apply deliveries outside a window are recorded as **deferred** (HTTP 202 `{"status":"deferred"}`) and nothing is queued. The automation applies the branch head when the next window opens. A redelivery inside a window is processed normally.

| Provider | Authentication | Event / delivery headers |
| --- | --- | --- |
| GitHub | HMAC-SHA256 of the exact body, `X-Hub-Signature-256: sha256=…` | `X-GitHub-Event: push`, `X-GitHub-Delivery` |
| GitLab | Constant-time comparison of `X-Gitlab-Token` | `X-Gitlab-Event: Push Hook`, `X-Gitlab-Event-UUID` |
| Gitea | HMAC-SHA256 hex, `X-Gitea-Signature` | `X-Gitea-Event: push`, `X-Gitea-Delivery` |
| Forgejo | HMAC-SHA256 hex, `X-Forgejo-Signature` (Gitea fallback accepted) | `X-Forgejo-Event: push`, `X-Forgejo-Delivery` (Gitea fallback accepted) |

The receiver matches the configured HTTPS repository against `repository.clone_url` (GitHub/Gitea/Forgejo) or `project.git_http_url` (GitLab), and requires `ref: refs/heads/<configured-branch>` plus a full 40-character `after` SHA. Deleted branches, other refs, other repositories and non-push events are recorded as ignored after authentication. Pinned repositories cannot create triggers. See provider guidance for [GitHub signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries) and [GitLab push events](https://docs.gitlab.com/user/project/integrations/webhook_events/).

## Delivery and retry behavior

- 202: queued job (with Location) or an explicit ignored-event result. 200 with `status: duplicate` returns the already accepted job ID.
- 400: malformed payload, commit or delivery ID. 401: invalid secret/signature. 403: owner is no longer an active administrator. 404: missing/disabled trigger.
- 409: target busy, stale configuration, unreviewed plan or delivery-ID conflict. Review history, wait for active work, correct the configuration and redeliver if appropriate. A blocked receipt can become accepted on retry. There is no internal retry scheduler.
- 413: body exceeds 1 MiB. 429: intake concurrency limit reached. 503: temporary storage/queue failure.

Exact body SHA-256 and provider delivery ID deduplicate accepted events within each trigger. Missing delivery IDs use the body digest. Reusing a delivery ID with different content is rejected. This is transport deduplication: a differently serialized payload with a new delivery ID can represent a new delivery even at the same commit. An accepted event stays accepted after failure or cancellation; use a manual operation if another execution is intended.

Acceptance locks and rechecks trigger, source, owner and target versions, then atomically commits the job, receipt and audit record. Jobs keep existing project/resource locks. Payload snapshots, credentials and webhook secrets are encrypted using the workspace vault. History stores bounded metadata, not raw request bodies or signatures; it is paginated in groups of 50 and retained until trigger deletion. Configure reverse-proxy rate limits and database retention/backups for your traffic volume.

Saving a trigger transfers ownership to the saving administrator. Disabling or rotating prevents future acceptance; it does not cancel already accepted work. Deletion removes its delivery history but preserves jobs. Use **Executions** to cancel pending/running work. Secret rotation immediately invalidates the old secret and increments the trigger version.

## Management API and compatibility

Admin-only session/API-key endpoints: `GET/POST /api/webhooks`, `PUT/DELETE /api/webhooks/{id}`, `POST /api/webhooks/{id}/secret`, and `GET /api/webhooks/{id}/deliveries?before=<sequence>`. Mutations require `X-WMI-Request: 1`; update/delete/rotate require the current version. See [OpenAPI](openapi.json) and the API explorer. These management endpoints also work through the existing WebSocket request transport.

Existing `/hooks/git/{id}` and Procedure webhook endpoints retain their behavior and secrets. A Git Stack also has its own endpoints, `/hooks/stack/{id}/deploy` and `/hooks/stack/{id}/refresh` (see [Git Stacks](STACKS.md#updates-polling-and-webhooks)). Configure only the desired endpoints at the provider to avoid intentional duplicate automation across independent triggers.

## Verification

Automated PostgreSQL tests cover four provider signatures, encrypted secrets/snapshots, commit pinning, duplicate concurrency, delivery-ID conflicts, busy retry, stale versions, owner revocation and migration reconciliation. Adapter tests cover project locks, deployment handoff, stack settings preservation and exact reviewed Resource Sync commits. `web/tests/webhooks.mjs` uses a disposable database and real server with its queue paused; it covers management UI, signed receiver requests, history, execution links, action routing and desktop/mobile layout.

Live provider delivery/retry policies, HTTPS reverse-proxy behavior, real private-repository access, agent-managed refresh and Docker deployment remain the WH-LIVE acceptance gate. Local tests use signed fixtures and mocked workload adapters, not production providers or Docker hosts.
