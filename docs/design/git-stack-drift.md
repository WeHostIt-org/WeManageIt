# Design: Git Stack config drift

> **Status:** Built (v1.22.0). Approved by Kyle 2026-11-01 and built on branch `claude/ns-git-drift-a66be1`. User docs: [Compliance › Git Stacks](../COMPLIANCE.md#git-stacks). "As built" at the end records where the build differs from the design below.

## 1. What exists today (and what this builds on)

- **Git Stack Info** (`internal/modules/git/stackinfo.go`, `GET /api/stacks/{id}/git`, UI `web/src/modules/stacks/GitInfo.tsx`) already shows the deployed and latest commit, "N commits behind" (partial fetch, up to 500 commits), the Compose and env files at both commits (env values masked), deploy history, and a Services panel with running image digests.
- **Deploy records** (`stacks/deployrecord.go`, `stack_deployments`, sealed, last 10): commit, actor, the Compose files, env keys, and the masked `docker compose config` rendered on the Server just before `up`.
- **Latest commit tracking**: `stacks.git_commit` (deployed) and `stacks.git_latest` (last seen), updated by deploys, webhook `stack.refresh` and the Info page. GitOps **automation** can already poll a Stack's branch head (`gitops_automations`, `target_kind='stack'`), and says "New commit … is available" when auto-apply is off.
- **Compliance drift** (`compliance/drift.go`): detectors `stack`, `gitops`, `kube-git`, `helm`, `fleet`, `host`, `policy-object` write `compliance_drift` rows plus findings `drift.<detector>`, checked every `driftMinutes` by the continuous loop. The existing `stack` detector compares the *saved definition* with the running containers (image, privileged, restart, env names, ports, missing and extra services). Open findings become one Alert per asset through `syncAlert`, and Alerts reach Alerters.
- **Adopted directories**: Stacks imported from Komodo with "Adopt Running Directories" have `WorkingDirectory` set (e.g. `/etc/komodo/stacks/blog` or `/etc/komodo/repos/infra/blog`); deploys write the commit **in place** (`treesync.SyncInPlace`, manifest `.wmi-project.json`) and keep untracked files. Other Git Stacks live in the projects directory (`WMI_PROJECTS` on agents, `data/projects/<env>/<name>` on Core). An imported Komodo Stack has **no deployed commit** (`git_commit` empty) until WeManageIt deploys it, but Komodo's checkout usually has a `.git` directory.

What is missing: nothing looks at the **files on the Server**, nobody compares the running containers with **the commit**, as opposed to the saved definition, nothing alerts on "behind", and there is no single drift summary or "Redeploy from Git".

## 2. What counts as drift

There are two independent dimensions, shown separately:

**A. Behind origin (Git moved).** The branch head is newer than the deployed commit. Reported as "Behind origin by 3 commits" or "Behind origin by more than 500 commits". A pinned Stack is never behind; if its pin differs from the deployed commit, that is reported as "Deployed commit differs from the pin". This is a normal state, not a fault: it is a **low** severity finding, and it does not alert by default (see §5).

**B. Running config differs from Git (the Server moved).** Compared with the **deployed commit**. When nothing has been deployed by WeManageIt (Komodo imports), the comparison uses the commit the directory's `.git` says, and then the branch head. Each item has a category:

| Category | Compared | Example item |
|---|---|---|
| Files | Each file the commit tracks under the Stack's repository root vs the file on disk (git blob SHA-1 computed on the Server). Untracked files (data, `./data`, uploads) are ignored. | `compose.yaml: modified on the Server`, `nginx/site.conf: missing` |
| Commit | The checked-out commit on disk (`.wmi-project.json`, else `.git/HEAD`) vs the deployed commit | `Directory is at 1a2b3c… but 9f8e7d… was deployed` |
| Rendered config | `docker compose config` now (masked) vs the masked config in the last deploy record | `services.web.command changed` |
| Images | Each running service's image ref and digest vs the image the commit declares and the digest pulled at deploy | `web: runs nginx:1.25 (sha256:ab…), Git says nginx:1.27` |
| Environment | Env file **keys**, plus a per-key "value differs" flag (see §6), for the Stack's env file and tracked/additional env files | `.env: DB_PASSWORD value differs`, `.env: key LOG_LEVEL added on the Server` |
| Services | Missing and extra services (reuses the current `StackDrift` logic, against the commit's Compose files rather than the saved definition) | `service worker: no container` |

Not drift: a tag whose registry digest moved upstream (that is an image *update*, already covered by the update checks), untracked files, containers stopped by the user (Stack status covers that), and `.env` written by WeManageIt when its content equals the Stack's environment.

The headline on the Stack is built from B's categories: "Running config differs from Git: 2 files, 1 image". When both A and B apply, both lines show.

## 3. Detection points (polling + events)

1. **Git side (cheap, Core only).** `git ls-remote` for the branch head. The behind count (`behind()`, a partial fetch) is recomputed only when the head or the deployed commit changed, and cached in a new `stack_git_state` row (`stack_id, head, deployed, behind, unknown, checked_at`). Triggers:
   - **Webhooks** (push → `stack.refresh` or deploy): immediate, no polling needed for repositories with webhooks.
   - **GitOps automation polling** of the Stack, when configured: reuses `head_commit`.
   - **Compliance drift loop** (`driftMinutes`, default 60) as the fallback for Stacks without a webhook or automation.
2. **Server side (one agent task per Server).** A new read-only agent task `stack-drift` (and the same code for Core's local engine) gets, for every Git Stack on that Server, its directory, the Compose arguments, and the expected `path → blob SHA` list Core read from the commit (Core has the repository, the agent does not). It returns per Stack: the checked-out commit, mismatched/missing paths, masked rendered config, running image refs and digests, and env key/value-hash results. Contents are never sent unless asked for (see diff view below). Triggers:
   - the compliance drift loop (same interval), batched per Server;
   - 2 minutes **after each deploy** (so a fresh deploy proves clean, and a deploy that half-failed shows up);
   - **Check Now** on the Stack page or the Compliance Drift tab.
   - Async (check-in) agents run it on their next check-in. Agents too old for the task show "Upgrade the agent to check this Server's files", and only A and the container-based categories are reported.
3. **Webhook vs polling decision:** webhooks drive A where they exist; polling is the guaranteed fallback for A and the *only* way to see B (nothing on the Server notifies Core when someone edits a file). Watching files with inotify on the agent is out of scope (it would need a long-running watcher and an extra protocol message); polling every `driftMinutes` is enough for config drift.

Deploy records gain the running **image digests** captured after `up` (`docker compose images --format json`), so "Images" can compare digest-to-digest. Older records without digests compare by ref only.

## 4. Komodo-adopted and projects-directory Stacks

- **Directory to inspect:** `WorkingDirectory`'s repository root (`repositoryRoot`) when set, which must be below `WMI_STACK_DIRS` as for deploys; otherwise the project directory under `WMI_PROJECTS` (`projectSubdir`). The agent resolves and checks it with the existing `allowedDirectory` rules, so it reads nothing outside those directories. A Server without either is reported as "Can't check files: set WMI_PROJECTS or WMI_STACK_DIRS" (one finding, not an error per Stack).
- **Which commit is on disk:** `.wmi-project.json` after a WeManageIt deploy. Before that (Komodo, `/etc/komodo/repos/<repo>` or `/etc/komodo/stacks/<name>` with a `.git`), the agent reads `.git/HEAD`, the ref file and `packed-refs` **without running git** (the agent may not have it). If the directory has no `.git` and no manifest, the commit is "unknown" and files are compared with the branch head.
- **Untracked files** (Komodo `.env` written by Komodo, data directories) are ignored, except the Stack's configured env file paths, which are compared key by key.
- **Komodo-imported Stacks with no deployed commit** show "Not yet deployed by WeManageIt; directory is at 1a2b3c… (from .git)". "Behind" is counted from that commit.

## 5. Findings, Compliance and alerting via Alerters

- New detector **`git-stack`** in Compliance (added to `detectors`, `driftFixes["git-stack"] = {"redeploy"}`), asset `stack:<id>`, written through the existing `recordDrift`. Keys are `commit`, `behind`, `file <path>`, `image <service>`, `env <file>: <KEY>`, `service <name>`, `config`. So history, first seen, resolved, waivers, reports, scores and search all work unchanged.
- The existing **`stack`** detector stays for non-Git Stacks; for Git Stacks it is skipped (git-stack covers it against the commit), so the same difference is not reported twice.
- **Severities (defaults, editable in Compliance Settings per category):** behind = low, commit/files/config/env = medium, images = medium, missing service = high, extra service = low. `privileged` turned on outside Git = high (as today).
- **Alerting** reuses `syncAlert`: one Alert per Stack, at or above Compliance's alert minimum severity, then routed to Alerters by the existing Alert rules. Two additions in Compliance Settings → Drift:
  - **"Alert when behind for longer than"** (hours, off by default): raises the behind finding to medium after that time, so "forgot to deploy" alerts without alerting on every push.
  - **Grace period** (default 2 checks or 10 minutes): an item must persist that long before it opens a finding, so deploys in progress (the deploy job holds `compose:<endpoint>:<name>`; checks skip a Stack while that job runs) and short edits don't page anyone.
- Resolved automatically when a check no longer reports the item (e.g. after Redeploy from Git).

## 6. Secrets

- Env **values never leave the Server in clear**. For each key, the agent sends `HMAC-SHA256(nonce, value)`, using a per-check random nonce Core sends with the task; Core compares it with the same HMAC of the expected value (the Stack environment, decrypted only inside Core, and the env file at the commit). The UI shows "value differs" and keys only. Admins with reveal rights (the existing `reveal` rule: admin, Settings allow, audited) may see the **expected** value from Git and the Stack, never the on-Server value.
- File diffs of **env-kind files** are always key-masked (`MaskEnv`), even on reveal. Other tracked files are diffed in full; `redactString` is applied as for every drift diff, and diffs are capped at 64 KiB.
- File contents for the diff view are fetched **on demand** (a second, single-file agent task when the user opens a file's diff), not stored, and only for paths the commit tracks. Every fetch is audited (`stack.drift.file`).
- Nothing in job output or logs contains values; the task output lists paths and counts only.

## 7. UI

**Stack page, Git tab (`GitInfo.tsx`)**: a new **Drift** panel at the top:
- Status line: "In sync with origin/main at 9f8e7d1", or the two headlines: "Behind origin by 3 commits" and "Running config differs from Git: 2 files, 1 image", with "Checked 4 minutes ago" and **Check Now**.
- A table grouped by category (Commit, Files, Images, Environment, Services, Rendered Config), with one row per item, its first seen time and a **View Diff** button.
- **Diff view** (dialog, reusing the existing deployed/latest diff component): a side-by-side diff with a selector for what to compare: **Running vs Deployed Commit** (what changed on the Server) or **Running vs Branch Head** (what a redeploy would change). For "behind" it lists the commits (subject, author, link via `CommitURL`) and the files changed between deployed and head.
- **Redeploy from Git** (primary when anything drifted): a confirm dialog titled "Redeploy from Git?" that summarises what it does: deploys the branch head (or pin), overwrites the N modified tracked files on the Server, keeps untracked files, pulls the images Git declares, and notes the working directory for adopted Stacks. It runs the normal deploy job (`Force Deploy`, so a same-commit redeploy still rewrites files), with the usual approvals and change windows. The job is shown live in the panel.
- **Stacks list**: a Drift column/chip ("Behind 3", "Drifted") and a **Drifted** filter.

**Compliance → Drift tab**: `git-stack` rows appear with the Stack name, category and diff (as other detectors do); its fix is **Redeploy from Git** (in place of Reapply), which goes through remediation plans like other fixes. The Overview drift counter includes them.

**Live updates**: drift checks publish `api:/stacks/<id>` and `api:/compliance/drift` change events whenever a Stack's drift state or `stack_git_state` changes. The Drift panel, the Stacks list and the Compliance Drift tab subscribe with `useLive`, and the redeploy and check jobs via `job:<id>`, so nothing needs reopening.

Copy follows the house rules: Title Case for panel titles, buttons, tabs and columns (Drift, Check Now, View Diff, Redeploy from Git, Running vs Branch Head); sentence case for status lines and messages; object types capitalised (Stack, Server, Alerter).

## 8. API

- `GET /api/stacks/{id}/drift`: summary + items (reader of the Stack; env values never included).
- `POST /api/stacks/{id}/drift/check` → 202 job (operator).
- `GET /api/stacks/{id}/drift/file?path=…&against=deployed|head` → on-demand diff (admin, audited; env files masked).
- Redeploy from Git uses the existing deploy endpoint with `force`.
- `GET /api/compliance/drift?detector=git-stack` works unchanged.
- OpenAPI spec entries and CLI operations are added for the new routes.

## 9. Build plan and tests

1. `stack_git_state` table and Git-side check (head, behind cache), hooked into webhook refresh, automation poll and the drift loop.
2. Agent protocol `StackDrift` task + agent and Core-local implementation (blob hashing, `.git/HEAD` reader, masked render, image digests, HMAC env compare) with capability negotiation for old agents.
3. `git-stack` detector, severities, grace period, behind alert threshold in Compliance Settings; skip `stack` detector for Git Stacks.
4. Deploy records capture image digests; a post-deploy check.
5. API routes, live-update events, UI (Drift panel, diff dialog, Redeploy from Git, list chip/filter, Compliance tab fix).
6. Tests: blob-hash and HEAD/packed-refs readers, HMAC env compare (no values in output), directory allow-list (Komodo `/etc/komodo/repos/...`, `WMI_PROJECTS`, refused paths), detector item→finding mapping and resolution, grace period, behind threshold, server-side tests for routes/authz and the redeploy flow, and web unit tests for the panel and live updates. Then `go vet`, `go build`, web build and unit tests.

## 10. Decisions

Kyle approved the design with the proposed answers: behind origin is low severity and alerts only past "Alert when behind for longer than"; Komodo directories WeManageIt has not deployed are compared with their `.git` commit; file diffs are read from the Server on demand and audited; checks run on Compliance's drift interval (`driftMinutes`).

## 11. As built

- **Rendered config and image digests.** No separate "Rendered config" category, and deploy records do not capture digests. The existing `stack` detector keeps running for Git Stacks and compares the running containers (images, privileged, restart, env names, ports, missing and extra services) with the definition deployed, which is the deployed commit's first Compose file. With the file and env checks of `git-stack`, this covers what the rendered config compares. The Stack's Services panel already shows the digests in use. Because the two detectors report different categories, the same difference is not reported twice. The Drift panel shows both detectors' items.
- **Post-deploy check.** Uses Compliance's existing "check a Stack five minutes after a Stack job" rather than a new two-minute timer.
- **No `stack_git_state` table.** The summary of each check lives in `compliance_stack_checks` (compliance schema v5). Behind counts are cached in memory per (repository, deployed commit, head), since they never change for a pair of commits.
- **Grace period.** Items are recorded (and shown as pending) at once. Findings, and so Alerts, open only for items older than `gitStacks.graceMinutes`.
- **Agent task** `stack-drift` (`internal/agentprotocol/stackdrift.go`, `internal/modules/stacks/probe.go`): read-only, below `WMI_STACK_DIRS` or in `WMI_PROJECTS` only. It reads `.git/HEAD`, loose refs and `packed-refs` without git, hashes files as Git blobs, sends env values as HMAC-SHA256 with a per-check nonce, and returns one tracked or env file for a diff (env masked).
- **Deploy From Git** (2026-12). Redeploy from Git is now **Deploy From Git**, opened from **Review Git Differences** wherever drift shows (list row, Stack notice, Compliance Drift tab). The "five minutes after a Stack job" check never ran, because the jobs queue reported finished executions without their resource; a successful `compose.deploy` of a Stack now queues its drift check at once (`compliance.StackJobEnded`, wired on the queue's `Ended`). Stacks whose containers run from another directory are offered that working directory before the deploy. **Keep Server Changes** proposes the Server's versions of changed tracked files (never env files) as a merge or pull request (`POST /api/stacks/{id}/drift/propose`).
- **What the running containers are compared with** (2026-12). The `stack` detector read only the first Compose file, as written, so a Git Stack with an override file, a variable or a port in another notation was reported as drifted when nothing had changed. It now compares with what a deploy would run (`stacks.Desired`): the files merged, variables filled in, and ports and restart policies in one form (`internal/modules/compliance/stackdrift.go`). A service it cannot work out fully (`extends`) is checked only for running at all, a Stack from host files is left out, and findings from before are closed.
