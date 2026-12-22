# Git integration

Implemented on 2026-09-29. The module supports multiple repositories, accounts and HTTPS provider addresses concurrently. Accounts are selected per repository, so two repositories on the same server can use different identities. GitHub, GitLab, Bitbucket, Gitea, Forgejo and generic/self-hosted Git servers use their standard HTTPS Git transport. Provider-specific OAuth, account discovery and SSH are not implemented.

## Accounts and repositories

In **Integrations → Git Repositories**, use **Accounts** and **Add Account** to add a named account with its HTTPS server address, optional group path, username and read-access token. A custom PEM CA certificate is optional for self-hosted servers. Certificate verification remains enabled. An account's address is immutable; add a new account for another address. Tokens/CA material are encrypted at rest and never returned by list/edit APIs. Omit token/CA on update to retain them; explicit empty values clear them. Account removal is blocked while repositories reference it (see [What uses a repository](#what-uses-a-repository-or-account)).

Add each repository with its direct HTTPS clone URL, provider, selected account (or public access), short branch name, and optional full 40-character commit SHA. A pin overrides the branch. Credentials cannot be embedded in URLs; HTTP, SSH, file transports and redirects are rejected. The repository URL must remain inside its account's exact host/port and optional path scope. Use the username/token convention required by your provider. No provider account is created or changed by this module.

**Sync** queues a fetch, resolves the exact commit and optionally reads a selected Compose file. The latest commit and encrypted file snapshot are saved. **Snapshot** shows the saved revision and file to administrators. Saving repository settings increments their version and clears the previous snapshot; the form warns about it when the repository has a snapshot, and about pending jobs when it has any. Jobs reject obsolete/deleted configurations before fetching and recheck after fetch; a deployment already underway may still finish after an edit or deletion.

### What uses a repository or account

A repository card shows **Deploy** (when it has a deployment) and **Sync**. **More** has **Edit**, **Snapshot**, the moves and the conversion, and in a red group at the end **New Webhook Secret** and **Delete**, which name the repository before anything happens. An account card has **Edit Account**, with **Remove Account** under **More**.

Each repository card has a **Used By** section listing what references it, grouped by kind with a link to each: Stacks (with their Server), Checkouts, Builds, Fleet Deployments, Resource Syncs, Git Webhooks and Websites. An account's users are its repositories. Items you may not open are counted ("2 items you can't view") but not named.

Deleting a repository or account first checks what uses it. While anything does, the delete dialog lists those items and **Delete** stays off: point them at another repository (or move the repositories to another account) or remove them first. The API refuses such a delete with 409, a message such as "42 Stacks and 6 Checkouts" and the same list (`usages`).

### One repository per remote

Two saved repositories can point at the same remote, for example when an import added its own record for a repository you already had. Addresses are compared without their scheme, user, default port, the case of the server name, a trailing slash and `.git`, so `git@git.example.org:team/compose.git` and `https://git.example.org/team/compose` match. Such a card says **Same remote as** the other repository, with **Merge Into** that repository.

**Move Everything To Another Repository** on a repository card, **Merge Into**, and **Change Repository** for the Stacks ticked on Compose Stacks all open the same dialog. Choose the repository to move to and press **Preview**. Each item shows one of three states:

- **Matches**: the target has the Stack's Compose files and additional env files at its run directory on the branch it would follow (its current branch when the target has it, otherwise the target's branch).
- **Needs Changes**: a file is missing there, or the Stack's pinned commit is not in the target. Change the row's **Branch** and **Run Directory** and press **Check Again**.
- **Cannot Move**: for example the Stack already uses the target, you may not change it, or the target cannot be read.

A target with the same remote is a straight swap: no paths are checked and the deployed commit is kept. **Move N Items** saves only the items that match; the rest stay where they are.

Moving redeploys nothing; everything keeps running as it is. A Stack keeps its deployed commit when the target has it; otherwise it shows as needing a deploy. Credentials are never copied: moved items use the target's own account, so check it can read the repository. Moving everything from a repository also moves its Checkouts, Builds, Fleet Deployments, Resource Syncs (which are planned again), Git Webhooks (pushes must then arrive at the target's webhook address) and Websites; their paths and branches are not checked unless the remote is the same. A repository's own deployment (set on the repository) is not moved.

When nothing uses a source repository afterwards, the dialog says so and offers **Delete** with the usual confirmation. It is never removed for you. The desktop app has the same dialog; there the button is **Merge Into Same Remote** (it opens with the repository of the same remote chosen), and deleting the emptied repository is done in the browser, as other repository deletes are. Moving needs administrator rights, write access to each item and read access to the target. Each moved item is audited as `git.repository.move`, naming both repositories. The API is `POST /api/git/repository-moves`: `target`, either `from` (a repository) or `stacks` (Stack ids), optional `overrides` (`id`, `branch`, `runDirectory` per Stack) and `apply`; without `apply` it is a preview.

The worker uses temporary bare Git repositories, an isolated Git environment, verified HTTPS and disabled redirects. It does not check out files or run repository hooks, filters, submodules or LFS helpers. Credentials are supplied through the child process environment, not URL arguments or persisted Git config. Remote Git output is suppressed so credentials cannot be echoed into progress/errors. Temp repositories are removed on normal completion/cancellation; abrupt process termination may leave temporary files for operator cleanup. Repository objects are temporary plaintext disk data; PostgreSQL credentials, job payloads and saved Compose snapshots are encrypted. Git objects fetched from configured servers should be trusted; there is no repository transfer/disk quota yet.

## Git Stacks

For several Compose files, a run directory, an environment and env files, deploy steps, image updates, polling and per-Stack webhooks, deploy from a **Git Stack**: a Compose Stack whose source is a repository saved here. See [Git Stacks](STACKS.md#git-stacks). A repository a Git Stack deploys from cannot be deleted. **Convert to Git Stack** turns a repository deployment (below) into one; after that the repository keeps only its source settings and webhook, and pushes to `/hooks/git/{id}` deploy its Git Stacks that have webhooks on. A Git Stack's **Info** tab shows the commit deployed and the branch's latest, how far behind it is, and its Compose and env files at both, fetched by Core, and its config drift; see [A Stack's page](STACKS.md#a-stacks-page) and [Git Stacks in Compliance](COMPLIANCE.md#git-stacks). When a Stack differs from its repository, **Deploy From Git** makes the Server match it, and **Keep Server Changes** proposes files changed on the Server to the Stack's branch as a merge or pull request through the repository's account, which needs a token ([Bringing a Stack back in line with Git](COMPLIANCE.md#bringing-a-stack-back-in-line-with-git)).

## Deploying Compose from Git

Set a repository-relative Compose file path, Docker environment and project name. **Deploy** fetches the configured branch/pin and passes that exact fetched file to the existing Compose worker. It runs `up -d --remove-orphans`; the UI asks for confirmation. A saved snapshot alone does not deploy anything. A configured project may adopt/update an existing project with the same name.

By default only the Compose file is sent: a single self-contained, image-based file up to 256 KiB. Regular files only: symlinks, directories and submodules are rejected. Companion files, `.env`, relative build contexts, includes, LFS and submodule content are not supplied. Absolute bind paths still refer to the Docker host. To use relative paths, deploy with the repository's files (below).

### Deploying with the repository's files

Turn on **Deploy with the repository's files** (`repositoryFiles`) to deploy the whole commit. Core fetches the commit and sends it as an archive; the files are kept in a project directory on the server, and Compose runs the Compose file there. Relative bind mounts (`./conf/nginx.conf:/etc/nginx/nginx.conf`), `env_file`, `.env` interpolation, `configs`, `include` and build contexts then resolve.

- **Where:** on agent servers, `<-projects directory>/<project>` (the agent must run with `-projects`; see [AGENT-SETUP.md](AGENT-SETUP.md#projects-with-repository-files)). With Core's local engine socket, `$DATA_DIR/projects/<environment>/<project>` on Core; when Core runs in a container, that directory must be mounted at the same path on the host so the engine sees it. Remote Docker connections over TLS cannot hold the files and are refused when saving.
- **Updates:** each deployment rewrites changed files in place, so a container bind-mounting a single file sees the new content; files deleted upstream are removed; files the containers created in the directory (data, caches) are kept. `.wmi-project.json` records the commit and its files.
- **Restrictions:** environment security restrictions are checked against the Compose file with the project's `.env` values.
- **Limits:** up to 2 GiB and 200,000 files per commit. Submodules and LFS content are still not included, and symbolic links may not point outside the repository. Resource Syncs set it with `repository_files = true`.

Use the existing Compose configuration conventions and verify your workload during deployment testing.

Repository jobs with a deployment target use the existing endpoint/project resource lock, including sync-only jobs for that repository. They conflict with ordinary Compose jobs targeting that same project. Repositories without deployment targets use a repository-ID lock. Different endpoints/projects can run concurrently. Locks do not coordinate external Docker/Git clients or endpoint aliases.

## Vulnerability fixes

A [vulnerability fix](VULNERABILITIES.md#apps-plugins-stacks-and-git) for a stack deployed from a repository never changes the stack in WeManageIt: it commits the new image to a new branch and opens a merge or pull request, and the findings are verified once it is merged and deployed. Merge requests use the repository account's token on GitLab, GitHub, Gitea and Forgejo; elsewhere the branch is pushed and the step links to opening one.

## GitHub Apps and GitLab project access tokens

An account can also be a **GitHub App** installation, for which Core mints short-lived installation tokens, or a **GitLab project** whose project access token Core creates and rotates. See [Delivery](DELIVERY.md#credentials-github-apps-and-gitlab-project-access-tokens). Workspaces also keep their Actions, Flows, Apps and other definitions in Git, committing deployments and deploying commits; see [Git sync](DELIVERY.md#git-sync).

## Push webhooks

Turn on **Enable push webhooks** on a repository, save, then choose **More** › **New Webhook Secret** to generate a secret. The UI displays the secret once and shows `/hooks/git/{repository-id}`. Configure a publicly reachable HTTPS URL, JSON payloads and push events in your provider. Generating a replacement secret immediately invalidates the old one. Saving a repository does not automatically register a webhook at the provider.

- GitHub: HMAC-SHA256 in `X-Hub-Signature-256`.
- GitLab: secret token in `X-Gitlab-Token`.
- Gitea: HMAC-SHA256 in `X-Gitea-Signature`.
- Forgejo: HMAC-SHA256 in `X-Forgejo-Signature`, with Gitea-compatible headers also accepted.

Only push events for the configured branch are accepted. Deleted branches, other event types/branches and pinned repositories are ignored. Events trigger sync by default; a repository converted to Git Stacks deploys those Stacks instead (see [Git Stacks](STACKS.md#updates-polling-and-webhooks)). Enabling **Automatically deploy** authorizes matching pushes to deploy the selected project, including replacing/removing orphan services. People who can push that branch can thereby change its Docker workloads.

Authentication is checked before processing payload content. Payloads are limited to 1 MiB. A hash of each accepted body is deduplicated transactionally with queue insertion; replaying it returns the original job ID without scheduling again, even after completion. Conflicting active jobs return 409 and are not recorded as delivered. There is no automatic coalescing, provider retry management or catch-up for webhook deliveries ([GitOps automation](GITOPS-AUTOMATION.md) can poll the branch instead): check delivery results and manually sync/redeploy after a conflict if needed. Jobs fetch the branch's current head when executed, rather than promising the exact commit in a webhook body. The repository's last-saving administrator owns webhook jobs; role revocation prevents new webhook jobs and queued jobs are rechecked by the worker.

Webhook routes are outside `/api` and use webhook authentication instead of browser session/CSRF headers. All account, repository, snapshot, manual action and secret-management APIs require administrator access. Job transitions are transactionally audited; other configuration actions follow the existing audit model. Deduplication/history retention and audit export remain future work.

## API

All paths below start with `/api/git` and require the normal authenticated session and mutation protection header:

| Route | Purpose |
|---|---|
| GET, POST /accounts | List metadata or add account |
| PUT, DELETE /accounts/{id} | Edit/rotate credentials or remove unused account (409 with `usages` while repositories use it) |
| GET /accounts/{id}/usages | The repositories that use the account |
| GET, POST /repositories | List repositories or create configuration |
| PUT, DELETE /repositories/{id} | Version-checked edit or forget configuration (409 with `usages` while anything uses it) |
| GET /repositories/{id}/usages | What uses the repository: `items` (`kind`, `id`, `name`, `detail`, `route`) and `hidden` |
| GET /repositories/{id}/snapshot | Decrypted saved Compose snapshot and commit |
| POST /repositories/{id}/sync | Queue fetch and snapshot; 202 Job + Location |
| POST /repositories/{id}/deploy | Queue fetch and Compose deployment; 202 Job + Location |
| POST /repositories/{id}/webhook-secret | Generate/rotate secret; returned once |
| POST /repositories/{id}/convert | Convert the repository's deployment to a Git Stack; nothing is deployed |

Repository fields: `name`, `url`, `provider`, `accountId`, `branch`, `commit`, `composePath`, `environmentId`, `project`, `webhook`, `autoDeploy`, `repositoryFiles`. Updates also require the current `version`. Empty account ID means public access; empty deployment environment/project means sync only. Lists include `lastCommit` and `syncedAt`. Snapshot success means fetch success, not deployment health; use execution history for deployment status.

`POST /hooks/git/{id}` requires provider authentication headers, not a session. Responses: 202 accepted Job or ignored event, 200 duplicate with jobId, 401 invalid secret/signature, 403 revoked owner, 404 disabled/unknown webhook, 409 active resource conflict, 413 oversized payload. Do not blindly retry manual job submission after a lost response; inspect history first.

## Verification and deployment acceptance

Automated tests cover account/repository multiplicity, address scoping, secret retention/encryption, role checks, optimistic edits, stale job rejection, snapshots, deployment handoff/project locking, provider signature checks, concurrent delivery deduplication, secret rotation, owner revocation, cancellation, and an actual Git HTTPS fetch with Basic authentication and custom CA trust. Browser tests cover management, queued sync/cancellation, webhook setup, secret hiding and responsive layout.

Live-provider and Docker deployment verification remains pending. On your test deployment:

1. Configure at least two accounts and repositories, including your self-hosted GitLab address. Sync a public and private repository; confirm credentials never appear in lists or execution logs.
2. Change branches and pin a commit; verify the recorded SHA and snapshot. Rotate a token and test the next sync.
3. Deploy a self-contained image-based Compose file to a disposable project; verify the resulting services and persistent volume data.
4. Configure provider push webhooks; test a matching branch, an ignored branch, duplicate delivery and secret rotation. Enable automatic deployment only after manual deployment passes.
5. Test cancellation, server restart with queued work, and busy-project conflicts. Record results before marking original WMI provider/deployment acceptance complete.

Protocol references: [Git configuration](https://git-scm.com/docs/git-config), [GitHub signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries), [GitLab webhook events](https://docs.gitlab.com/user/project/integrations/webhook_events/), [Gitea webhooks](https://docs.gitea.com/usage/repository/webhooks).

## Resource syncs

Resource syncs read TOML definitions from a saved repository and can create or update repository configurations declared there. They use the same isolated fetch, credentials and scope checks, and record a repository's commit before stacks that read files from it. A repository read by a sync cannot be deleted until the sync is forgotten. See [GITOPS.md](GITOPS.md).
