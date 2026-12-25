# Resource syncs — declarative configuration from Git

A **resource sync** reads TOML resource definitions from a Git repository, compares them with WeManageIt's current configuration, and applies the reviewed difference as a queued execution. Git becomes the source of truth for the resources it declares; everything else in the workspace is unaffected.

Every change follows the same path: **refresh** (fetch and plan, changes nothing) → **review** (per-resource actions and diffs) → **apply** (queued, ordered, stops at the first failure). Apply re-fetches exactly the commits that were reviewed and refuses to run if Git or the current configuration produce a different plan, so what you approve is what runs.

## Getting started

1. Under **Integrations → Git Repositories**, add an account (if the repository is private) and the repository that will hold your definitions.
2. Commit one or more `.toml` files, for example under `resources/`. **Export TOML** on the **Automation → Resource Syncs** page renders your current repositories, saved Compose stacks and sync-managed deployments as a starting point.
3. Under **Resource Syncs**, **Add Sync**: choose the repository and a path. A file path reads that file; a directory path merges every `.toml` file beneath it, in path order. `.` is the repository root.
4. **Refresh Plan**, then **Review Plan**. Each resource shows its action, target environment, whether it deploys, its ordering dependencies, notes and a line diff.
5. Confirm the review and **Apply**. Progress, the reviewed commit and each step are recorded in **Executions**.

Add `#:schema https://<your-host>/schemas/resource-sync.json` as the first line of a file for autocomplete and validation in editors that support JSON Schema for TOML (for example Taplo / Even Better TOML). The schema is served without a session because it documents the format only.

## File format

```toml
#:schema https://wemanageit.example.org/schemas/resource-sync.json

[[repository]]
name = "apps"                                   # created or updated by name
url = "https://git.example.org/team/apps.git"
provider = "gitlab"                             # github, gitlab, gitea, forgejo, bitbucket, generic
account = "Work GitLab"                         # saved account name; omit for public repositories
branch = "main"                                 # default main; `commit` pins a full SHA

[[deployment]]
name = "db"                                     # container name unless `container` is set
environment = "data-host"                       # environment or server name
image = "postgres:18"
restart = "unless-stopped"                      # default
env = ["POSTGRES_PASSWORD_FILE=/run/secrets/db"]
ports = [{ host = 5432, container = 5432, bind = "127.0.0.1" }]
mounts = [{ source = "pgdata", target = "/var/lib/postgresql" }]
# start = true, pull = true by default

[[stack]]
name = "web"                                    # Compose project unless `project` is set
environment = "edge"
repository = "apps"                             # read `file` from this repository...
file = "web/compose.yaml"                       # ...or from the sync's own repository if omitted
after = ["db"]                                  # or "deployment:db"; works across servers

[[stack]]
name = "monitoring"
environment = "edge"
deploy = false                                  # save the definition without deploying
compose = """
services:
  agent:
    image: busybox:1.37
"""

[[pangolin_blueprint]]
name = "shop"
connection = "Edge"                             # one of the Pangolin plugin's connections
file = "pangolin/shop.yaml"                     # in the sync's repository, or blueprint = """…"""
after = ["stack:web"]
```

A stack can target an [environment group](FLEETS.md) instead of one environment: `group = "stores"` plans and deploys it on every Docker environment in the group, one step each, and adding an environment to the group adds a step on the next refresh (leaving the group leaves its stack to pruning). `config_dir` names a directory in the sync's repository whose `groups/<group>.env` and then `devices/<environment>.env` supply variables substituted into the Compose file per environment (`${NAME}`, `${NAME:-default}`; `WMI_GROUP` and `WMI_ENVIRONMENT` are built in, and unknown names are left for Compose):

```toml
[[stack]]
name = "pos"
group = "stores"
config_dir = "fleet"                            # fleet/groups/stores.env, fleet/devices/<server>.env
file = "pos/compose.yaml"
```

Decoding is strict: unknown keys, duplicate names (within a kind, across all files), invalid container settings and unresolved references fail the plan with the file and resource named. Names are case-sensitive; `kind:name` references disambiguate a name used by more than one kind.

**No credentials belong in these files.** Repositories refer to accounts by name; tokens and CA material stay encrypted in WeManageIt. Environments are referenced by name. Compose definitions and deployment `env` values are stored as written, so treat the repository's access control accordingly and prefer secrets mounted on the host.

## What apply does

| Kind | Create / update | Deploys when |
|---|---|---|
| `repository` | Saves the Git repository configuration (version-checked). Saving clears its previous snapshot, as an edit in the UI does. Webhook secrets are still generated in the UI. | Never. A repository's own Sync/Deploy actions are unchanged. |
| `stack` | Deploys first, then saves the Compose definition for that environment/project. A failed deployment leaves the saved definition unchanged, so the next plan shows it again. | The definition differs from the saved one, or is new, and `deploy` is not `false`. Uses `docker compose up -d --remove-orphans`. |
| `pangolin_blueprint` | With the [Pangolin plugin](https://git.wehostit.org/wehostit_public/wemanageit-plugins/-/blob/main/plugins/pangolin/README.md#blueprints-labels-and-configuration-owners) installed: applies the Pangolin blueprint through the Integration API and records the resources it declares as owned by it. Pangolin creates and updates resources by identifier and never deletes undeclared ones. A plan fails when the blueprint declares a resource that WeManageIt publishing or Compose labels manage. | The blueprint differs from the one this sync last applied, or Pangolin drifted from it. |
| `deployment` | Creates the container, or replaces an existing container with that name using the staged replacement of [Container deployments](CONTAINERS.md): the old container is kept stopped as a backup, unmanaged settings and volumes are preserved, and handled failures attempt recovery. | The declaration differs from the one this sync last applied, or this sync has not applied it yet. |

Resources are applied in dependency order. `after` lists resources that must finish first; a stack reading a file from a declared repository implicitly runs after that repository. Cycles and self-references are rejected. Without dependencies, the order is repositories, deployments, then stacks, in declaration order. Steps run one at a time and the apply stops at the first failure, reporting what completed.

**Repositories are synced before dependent resources.** A stack's source repository is fetched during planning at its branch head (or pin), the plan records that commit, and apply re-fetches the same commit. Before the first dependent stack, apply records it as the repository's last synced commit and, when the repository has a Compose path, its snapshot.

## Review guarantees

- The plan stores the sync commit, every source-repository commit, each step and digests of current and desired content. Its SHA-256 digest is what an administrator approves.
- Apply requires the reviewed digest, re-fetches the reviewed commits (later pushes are ignored), recomputes the plan against current configuration and refuses to run on any difference. Nothing is changed in that case. Refresh and review the new plan.
- Editing a sync discards its plan. Queued executions recheck the sync version.
- Each step leases the resource it changes through Jobs & Executions: `compose:<endpoint>:<project>` for stacks and `containers:<endpoint>` for deployments, the same keys used by direct Compose and container jobs. A step fails rather than overlapping work already pending or running on that resource; while it runs, new jobs for that resource are rejected.

## Ownership and pruning

A resource applied by a sync is owned by that sync. A second sync declaring the same repository, stack (environment + project) or deployment (environment + container) fails to plan. Existing resources not yet owned are adopted, and the plan says so.

When a declaration is removed from Git:

- **Pruning off (default):** the plan shows `retain`; nothing changes and the sync keeps ownership.
- **Pruning on:** repositories are forgotten (`delete`); saved stack definitions are forgotten (`delete`) — **running services are not torn down**; deployments are released — **the container is left in place**; Pangolin blueprints are released — **their resources stay in Pangolin**, no longer owned by the blueprint. Resources already removed outside the sync are `release`d.

Forgetting a sync removes only the sync and its ownership records. A Git repository used by a sync cannot be deleted until the sync is forgotten.

## Access, storage and audit

All routes require administrators. Viewers and operators cannot read plans because Compose definitions and deployment environment values can contain secrets. Plans, deployment state and job payloads are encrypted with the workspace master key. Applies run as the administrator who submitted them; the worker rechecks that this account is still an administrator. Repository, stack and job changes are audited under that account; plan reads and exports are audited too.

## API

All under `/api/gitops`, administrator-only, with the normal session and mutation protection header:

| Route | Purpose |
|---|---|
| GET, POST /syncs | List syncs with plan/apply status, or create `{name, repositoryId, path, prune}` |
| PUT, DELETE /syncs/{id} | Version-checked edit (discards the plan), or forget |
| POST /syncs/{id}/refresh | Queue a plan; 202 Job + Location |
| GET /syncs/{id}/plan | The saved plan: commit, files, sources, ordered steps, summary, digest |
| POST /syncs/{id}/apply | `{digest}` of the reviewed plan; 202 Job, or 409 if it is not the current plan |
| GET /export | `{toml}` rendering of current repositories, saved stacks and sync-managed deployments |

`GET /schemas/resource-sync.json` serves the JSON Schema without authentication.

## Limits and boundaries

- Up to 64 TOML files, 1 MiB in total and 200 resources per sync; Compose files up to 256 KiB. The sync and source repositories use the existing isolated, no-checkout Git fetch.
- Planning and applying are manual unless automated: [Git webhooks](WEBHOOKS.md) can refresh a plan or apply a reviewed one on push, and [GitOps automation](GITOPS-AUTOMATION.md) polls for new commits and reconciles on a schedule (optionally applying automatically). Drift alerts for syncs are not implemented.
- Declarable kinds are repositories, Compose stacks, single-container deployments and kinds plugins add (such as Pangolin blueprints). Environments, servers, accounts, users, settings, Swarm and Kubernetes resources are not declarable.
- Deployment changes are detected against what the sync last applied, not the live engine; edits made directly on the engine are not reported as drift. Stacks are compared with their saved definitions.
- Apply is sequential and is not a transaction: earlier steps stay applied when a later step fails. Inspect the reported state, fix the cause, then refresh and apply again.
- Deleting a resource only ever forgets configuration; no workload, container or volume is removed.

## Verification and deployment acceptance

Automated tests cover strict parsing, defaults, ordering, cycles, schema/format parity and export round-trips; PostgreSQL-backed plan/apply with ordered execution, reviewed-commit pinning, stale plan rejection, ownership conflicts, prune/retain, failure handling, repository sync records, role checks and export; job lease exclusion; container create-or-replace by name; and real HTTPS Git tree listing, reading and fetching a reviewed commit after the branch moved. A browser walkthrough against the built server, a local HTTPS Git server and PostgreSQL covered creating a sync, planning, review, apply, convergence, stale-plan refusal, export and the 390 px layout.

Still to verify in your deployment:

1. Commit definitions to your Git server, including a private repository through a saved account and a stack file from a second repository. Refresh, review and apply.
2. Apply a stack and a deployment to a disposable Docker host and an agent-managed server with `after` between them; confirm order, services, volumes and the retained backup container.
3. Push a change after reviewing a plan and confirm the reviewed commit is what deploys. Edit a stack in the UI after review and confirm apply refuses.
4. Enable pruning, remove a declaration, and confirm only the configuration is forgotten.

### Shared deployment configuration

Deployment declarations accept `bindings = { ENV_KEY = "SHARED_NAME" }`. Plans and exports retain names; apply resolves values when the deployment step executes. Shared-value rotation alone does not trigger an unchanged declaration. A container whose shared values only its label names, such as one from before Core recorded them, is not adopted or moved until someone saves it under **Edit** in Containers. See [Shared configuration](SHARED-CONFIGURATION.md).

## Desktop app

The desktop app shows Resource Syncs as the web does: Add Sync, Edit, Refresh Plan, Review Plan (each step with its diff, then Apply once reviewed) and Export TOML are native. Forget opens the page in the browser, because it removes the sync for good.
