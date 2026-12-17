# Infrastructure as Code

The **Infrastructure as code** area plans the OpenTofu or Terraform configuration kept in your Git repositories. A plan runs in a disposable, isolated container on a runner you choose, shows what would change and keeps a sealed plan file. Plans never change infrastructure: this phase has no apply.

The area is part of the full WeManageIt only. The standalone apps (Status, Observe, Vulnerabilities and Backup) do not include it.

## Pages

| Page | What it shows |
|---|---|
| IaC Overview | Counts of projects, environments, running and failed plans, and the newest runs |
| IaC Projects | Projects, each with its environments, variables and webhook |
| IaC Runs | Every plan, newest first, with its output, resource changes and plan file |
| IaC Runners | The tool images plans run from, and the area's limits |

## Getting Started

1. On **IaC Runners**, choose **Add Image**. Give an OpenTofu image with its tag, such as `ghcr.io/opentofu/opentofu:1.9.0`, choose a Server whose registry access to use and choose **Look Up Digest**: the image is pinned by its digest (`…@sha256:…`). Images that are not pinned are refused.
2. On **IaC Projects**, choose **New Project**. Pick a saved [Git repository](GIT.md), the branch (empty for the repository's own), the folder with the configuration, and the runner image. The folder must hold a `.terraform.lock.hcl`: plans install only the providers the lock file names, with the hashes it records.
3. Open the project and choose **Add Environment**: name it (such as `staging`), choose the runner, the network and the limits, and optionally a Credential.
4. Add variables, then choose **Start Plan** on an environment. The run opens on **IaC Runs**.

## Runners

A plan runs on the runner its environment chooses:

- **A Docker Server**: a Server reached through its agent or over TLS. Core's own Docker socket is never used, and a Server whose Docker engine is Core's (an agent on Core's host, say) is refused when a run starts, so a plan never runs on Core's host.
- **A Build Runner pool**: one of the pool's Servers is leased for the run, as image builds lease them ([Builders](BUILDERS.md)). Pools of temporary cloud instances run plans for administrators only.

Choosing a runner needs execute rights on its Server, or on every Server of the pool. They are checked when an environment is saved, and again when each run starts for the person the run acts as.

Each run gets a new container, removed when the run ends, fails, is stopped or when Core finds it left behind after a restart. The container:

- runs as an unprivileged user (UID 65534) with every capability dropped, privilege escalation off and a private IPC namespace;
- has no host mounts, no volumes, no devices and no container socket;
- has limits on CPU, memory (no swap), processes, open files, file size (the environment's disk limit) and time, and a small private `/tmp`;
- gets a disk quota too when the environment says the runner's Docker supports one (overlay2 on XFS with project quotas);
- has no network unless the environment names a network an administrator allowed for plans on that Server (IaC Runners, **Allowed Networks**). Allowing one asks the Server first: host networks and networks that belong to a stack or Compose project are refused, and are refused again when a run starts. On a network that reaches outside, the runner's firewall decides what the plan can reach: block cloud metadata addresses, Core and your internal networks there. Untrusted plans get no network unless the network is allowed **Also for Untrusted Plans**. An optional proxy (`http://host:port`, without a password) can carry the plan's downloads and provider calls;
- has its time limit enforced inside the container as well, so everything the run started is killed when it passes, whatever happens to Core; and its disk use is read while it runs and the run is stopped past the limit. Where the runner can neither enforce a disk quota nor report disk use, untrusted plans are refused.

Containers carry the run's label. Core removes labelled containers of runs that have ended, including ones it created just before a restart, and a project's next run waits until the previous run's container is confirmed gone or its own time limit has passed.

With no network, the providers and modules a plan needs must already be in the image or the commit; `init` fails otherwise.

## Tools and Licences

OpenTofu is licensed under MPL-2.0, which fits WeManageIt's AGPL-3.0 licence, and is the default tool. Terraform 1.6 and later is under the Business Source License 1.1 (BUSL-1.1): WeManageIt does not ship, download or recommend a Terraform image. You may add a Terraform image you obtain yourself, pinned by digest, where its licence allows how you use it. WeManageIt runs it the same way and shows its licence next to it.

## What a Plan Runs

Core prepares the commit before any runner sees it:

- The commit is read from Git without a checkout, so Git hooks never run, and Git data (`.git`) is never copied. The fetch has a time limit (**Git Fetch Time Limit**, 5 minutes by default) and a size limit (twice the repository size limit) and stops past either.
- Links that leave the repository, absolute links, hard links and devices are refused, as are paths with `..`.
- The repository, each file and the number of files have limits (IaC Runners, **Limits**).
- CLI configuration files (`.terraformrc`, `terraform.rc`, `.tofurc`, `tofu.rc`), `.terraform` folders and plugin folders (`terraform.d`, an implied local provider mirror) in the repository are dropped, and Core's own CLI configuration installs providers only from their registries: a repository cannot point the tool at other provider sources.
- Every configuration file (`.tf`, `.tf.json`, `.tofu`, `.tofu.json`) is parsed as the tool parses it, escapes included, and checked whole; one larger than 4 MB is refused. Module sources must be plain strings: local paths must stay inside the repository; absolute and home paths, `file::` and `file:` sources, and sources on loopback, private, link-local, cloud metadata or internal names (such as `localhost`, `*.internal`) are refused, as are names that resolve to such addresses. Provider sources that name such a host are refused too.

These checks are a first check, not the boundary. What keeps a plan from your internal services is the container and its network: run plans with no network, or on a network whose firewall blocks cloud metadata, Core and your internal addresses. Names can resolve differently when the plan runs than when Core checked them. Core parses configuration with the HCL library (`github.com/hashicorp/hcl/v2`, MPL-2.0, with `go-cty` under MIT), whose licences fit WeManageIt's AGPL-3.0.

The container then runs Core's own script, never one from the repository: `init -lockfile=readonly`, selecting the tool workspace if one is set (a plan never creates one: a missing workspace fails the run with a clear message; create it outside WeManageIt), `plan -detailed-exitcode -out` and `show -json`. Variables cannot add flags: they reach the tool as `TF_VAR_<name>` or as environment variables, and names that change how the tool or the shell behaves (starting `TF_`, `TF_CLI_ARGS`, `WMI_`, `LD_`, `DYLD_`, `GIT_`, `TOFU_`, and `PATH`, `HOME`, the proxy variables and similar) are refused.

**State.** With **Repository's Backend**, `init` uses the backend the configuration names, with the Credential's variables. With **No Backend**, the plan starts from empty state. A plan does not write state; it may take the backend's lock while it runs.

## Variables and Credentials

- **Variables** belong to a project, for all its environments or one (the environment's wins). A value can be typed, or a reference: a [Shared Value](SHARED-CONFIGURATION.md)'s name or a `bao://` reference the project's workspace may use (so a project needs a workspace for one), read each run. Adding a reference needs membership of the project's workspace, and the Shared Value must be one the workspace may use; a missing and a forbidden name get the same answer. Each run checks again for the person it acts as. Choosing a project's workspace needs membership of it.
- **Sensitive** variables are write-only: the API and the page never show them again. Their values are masked in output and in the plan's JSON.
- **Credentials**: an environment can name a **Runner Environment Variables** Credential (`iac_env`) of the project's workspace, holding one `NAME=value` per line, such as a cloud provider's keys. Naming a Credential needs use access to it ([Credentials](CREDENTIALS.md)). The Credential is used as the person who starts the plan, checked when the run starts; a webhook plan uses it as the person who set or last confirmed the webhook, and an approved merge request plan as its approver. Core never sends this Credential in a request. Its **Not Secret** field lists names, separated by commas, whose values may show in run output, such as `AWS_REGION`; every other value is masked.
- **Approved images**: a run that gets a Credential, a sensitive value or a reference uses only a runner image an administrator approved at its current digest (IaC Runners, **Approve**). Images administrators add are approved as they are added; a changed image needs approving again. An image used by a project you cannot see cannot be changed or removed by you.

Secrets reach the container in one file that the script reads once and deletes before the tool runs. They are never in the container's configuration, its command line, run output, errors or the kept resource changes: every value is masked wherever it would appear, and the plan's variables, configuration and prior state are dropped from what Core keeps. Masking covers each value as it is, escaped for JSON and URLs, and encoded in base64, in output whose lines arrive split across frames or interleaved with other output, and in resource addresses, names and keys of the kept changes. Values exist only for the run; for short-lived provider credentials, use a reference to a secret store that issues them, or keys your provider limits in time.

## Runs

Runs of one project run one at a time: a second run waits until the first ends. At most ten runs of a project may wait, whatever started them (429 otherwise). A run's states are Queued, Running, Changes Planned, No Changes, Failed and Cancelled. **Stop Run** removes a running plan's container.

A run shows:

- its **output**, with secrets masked;
- its **resource changes**: each resource with its action (create, update, replace, destroy, read, import) and its values before and after. Values the plan marks sensitive show as `(sensitive value)`, values not known until apply as `(known after apply)`, and text that holds a secret as `(masked)`. At most 1,000 changes are kept;
- its **outputs**, with sensitive ones hidden;
- its **plan file**, sealed with Core's key and kept for the hours set in **Limits** (24 by default). A plan file can hold secret values, so downloading it needs its own right, **Download plan files**, and every download is audited.

If Core restarts during a run, the run ends as Failed ("interrupted") and its container is removed; plans are never resumed half-way. Expired plan files are deleted.

## Webhooks

Choose **Set Webhook** on a project to get its address (`/hooks/iac/<project>`) and a secret, shown once. Add it to the repository's webhooks: GitLab sends the secret as its token; GitHub, Gitea and Forgejo sign deliveries with it. Deliveries that are not authenticated are refused, and a delivery whose ID was already received is ignored. Plans a webhook starts act as the person who set or last confirmed it, checked at each delivery and again when the run starts: while they are active, may start plans, see the project and run on its runners.

Changing a project's repository, branch, folder, image, workspace, access list or triggers, or adding, changing or removing an environment, **pauses** the webhook: deliveries are refused until someone who may plan the project and run on its runners chooses **Confirm Webhook**, and plans then act as them.

- **Pushes** to the project's branch plan the pushed commit only when the Git host confirms it is the branch's head; other deliveries are ignored.
- **Merge requests** to the branch plan the merge request's newest commit **without Credentials, sensitive variables or variables that read a secret store or Shared Value**: their code cannot read secrets. Nothing in a delivery, such as who wrote the merge request, makes a plan trusted. Merge requests from forks are planned only when **Plan Merge Requests From Forks** is on.

**Review and approve.** On an untrusted merge request run, **Review Commit** shows every file the commit changes against the branch and the diff of configuration files and the project's folder. Someone with the right to plan, execute rights on the runner and use of the environment's Credential can choose **Approve and Plan** after signing in again: it plans that exact commit with the Credential and secrets, acting as them, and the run shows who approved it. A new commit needs a new approval. Approvals are audited (`iac.plan.approve`).

A manual plan of a commit that is not on the project's branch is untrusted too.

One delivery starts at most one plan per environment, for at most ten environments.

## Rights

| Right | Covers |
|---|---|
| Read infrastructure as code (`iac.read`) | Projects, environments, variables (never a sensitive value), runner images, limits, runs with masked output and changes |
| Run infrastructure plans (`iac.plan`) | Starting and stopping plans and approving merge request commits, with read; runners also need execute rights on their Server |
| Manage infrastructure as code (`iac.manage`) | Projects, environments, variables, runner images, webhooks and limits, with read. Approving images and allowing networks are for administrators |
| Download plan files (`iac.plan_files`) | Downloading sealed plan files; separated from administration |

A project with an **Access** list (`user:<id>`, `group:<id>`) is shown only to the people and groups on it and to administrators; to everyone else it looks missing. An empty list shows it to everyone with an iac right. People who change an access list must keep themselves on it.

Infrastructure as code is closed inside [tenants](TENANCY.md): its tables are tenant-owned with row-level security, but no tenant role reaches the area.

## Settings

| Setting | Default | Range |
|---|---|---|
| Keep plan files | 24 hours | 1 to 168 |
| Repository size | 64 MB | 1 to 512 |
| File size | 16 MB | 1 to 256 |
| Files | 20,000 | 10 to 200,000 |
| Git fetch time limit | 5 minutes | 1 to 30 |

## Command Line

`wmi iac` lists projects, runs, runner images and allowed networks, starts plans, shows runs and shows what a merge request's commit changes (`wmi iac review`): see [CLI](CLI.md). Approving happens in the web app, after signing in again.

## Not Included Yet

Applying plans, policy checks, cost estimates, drift detection schedules and comments on merge requests are not part of this phase.
