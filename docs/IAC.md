# Infrastructure as Code

The **Infrastructure as code** area plans the OpenTofu or Terraform configuration kept in your Git repositories, and checks and runs Ansible playbooks on your Servers ([Ansible](#ansible)). A plan runs in a disposable, isolated container on a runner you choose, shows what would change and keeps a sealed plan file. A plan never changes infrastructure; an **apply** runs exactly one approved plan file, after its Approvals and inside the Change Calendar.

The area is part of the full WeManageIt only. The standalone apps (Status, Observe, Vulnerabilities and Backup) do not include it.

## Pages

| Page | What it shows |
|---|---|
| IaC Overview | Counts of projects, environments, running and failed plans, and the newest runs |
| IaC Projects | Projects, each with its environments, variables, webhook, state and outputs |
| IaC Runs | Every plan, check and apply, newest first, with its output, resource changes or host results, cost estimate, policy results, plan file and Approvals |
| IaC Drift | What environments' scheduled plans and checks found to differ from the configuration, to reconcile or accept |
| IaC Resources | The resources built-in state manages, by environment, with the cloud server each one is |
| IaC Policies | Administrators' Rego policies that plans must pass before they are applied, and their waivers |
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

Ansible (`ansible-core`) is licensed under GPL-3.0. WeManageIt does not ship or download an Ansible image: add one you build or obtain yourself, pinned by digest, with `ansible-playbook` on its path. WeManageIt only runs it in a separate container.

Scan images (tflint, MPL-2.0; Checkov and Trivy, Apache-2.0) are yours to add as well; see [Configuration Scans](#configuration-scans). So are Pulumi images (the Pulumi CLI, Apache-2.0, with the language runtimes your programs use); see [Pulumi](#pulumi).

OpenTofu is licensed under MPL-2.0, which fits WeManageIt's AGPL-3.0 licence, and is the default tool. Terraform 1.6 and later is under the Business Source License 1.1 (BUSL-1.1): WeManageIt does not ship, download or recommend a Terraform image. You may add a Terraform image you obtain yourself, pinned by digest, where its licence allows how you use it. WeManageIt runs it the same way and shows its licence next to it.

## What a Plan Runs

Core prepares the commit before any runner sees it:

- The commit is read from Git without a checkout, so Git hooks never run, and Git data (`.git`) is never copied. The fetch has a time limit (**Git Fetch Time Limit**, 5 minutes by default) and a size limit (twice the repository size limit) and stops past either.
- Links that leave the repository, absolute links, hard links and devices are refused, as are paths with `..`.
- The repository, each file and the number of files have limits (IaC Runners, **Limits**).
- CLI configuration files (`.terraformrc`, `terraform.rc`, `.tofurc`, `tofu.rc`), `.terraform` folders and plugin folders (`terraform.d`, an implied local provider mirror) in the repository are dropped, and Core's own CLI configuration installs providers only from their registries: a repository cannot point the tool at other provider sources.
- Every configuration file (`.tf`, `.tf.json`, `.tofu`, `.tofu.json`) is parsed as the tool parses it, escapes included, and checked whole; one larger than 4 MB is refused. Module sources must be plain strings: local paths must stay inside the repository; absolute and home paths, `file::` and `file:` sources, and sources on loopback, private, link-local, cloud metadata or internal names (such as `localhost`, `*.internal`) are refused, as are names that resolve to such addresses. Provider sources that name such a host are refused too.

These checks are a first check, not the boundary. What keeps a plan from your internal services is the container and its network: run plans with no network, or on a network whose firewall blocks cloud metadata, Core and your internal addresses. Names can resolve differently when the plan runs than when Core checked them. Core parses configuration with the HCL library (`github.com/hashicorp/hcl/v2`, MPL-2.0, with `go-cty` under MIT), whose licences fit WeManageIt's AGPL-3.0.

The container then runs Core's own script, never one from the repository: `init -lockfile=readonly`, selecting the tool workspace if one is set (a plan never creates one: a missing workspace fails the run with a clear message; create it outside WeManageIt), and `plan -detailed-exitcode -out`. Only the plan file comes back from that container. A second, fresh container from the same image is then given the sealed plan file (checked by its SHA-256) and the commit, and runs only `init -backend=false -lockfile=readonly` and `show -json` (and `infracost` when the environment estimates costs): the JSON that the diff, the policies and the estimate are made from never comes from a container where repository code ran, and nothing a plan left running or wrote can change it. What the repository can still influence there: the providers and modules it pins (with their versions and lock-file hashes), which `show` installs and asks for their schemas, and of course the plan file's content, which is the plan itself. Variables cannot add flags: they reach the tool as `TF_VAR_<name>` or as environment variables, and names that change how the tool or the shell behaves (starting `TF_`, `TF_CLI_ARGS`, `WMI_`, `LD_`, `DYLD_`, `GIT_`, `TOFU_`, and `PATH`, `HOME`, the proxy variables and similar) are refused.

**State.** With **Repository's Backend**, `init` uses the backend the configuration names, with the Credential's variables. With **Built-In State**, WeManageIt keeps the state (see [Built-In State](#built-in-state)). With **No Backend**, the plan starts from empty state. A plan does not write state; it may take the backend's lock while it runs.

## Variables and Credentials

- **Variables** belong to a project, for all its environments or one (the environment's wins). A value can be typed, or a reference: a [Shared Value](SHARED-CONFIGURATION.md)'s name or a `bao://` reference the project's workspace may use (so a project needs a workspace for one), read each run. Adding a reference needs membership of the project's workspace, and the Shared Value must be one the workspace may use; a missing and a forbidden name get the same answer. Each run checks again for the person it acts as. Choosing a project's workspace needs membership of it.
- **Sensitive** variables are write-only: the API and the page never show them again. Their values are masked in output and in the plan's JSON.
- **Credentials**: an environment can name a **Runner Environment Variables** Credential (`iac_env`) of the project's workspace, holding one `NAME=value` per line, such as a cloud provider's keys. Naming a Credential needs use access to it ([Credentials](CREDENTIALS.md)). The Credential is used as the person who starts the plan, checked when the run starts; a webhook plan uses it as the person who set or last confirmed the webhook, and an approved merge request plan as its approver. Core never sends this Credential in a request. Its **Not Secret** field lists names, separated by commas, whose values may show in run output, such as `AWS_REGION`; every other value is masked.
- **Approved images**: a run that gets a Credential, a sensitive value or a reference uses only a runner image an administrator approved at its current digest (IaC Runners, **Approve**). Images administrators add are approved as they are added; a changed image needs approving again. An image used by a project you cannot see cannot be changed or removed by you.

Secrets reach the container in one file that the script reads once and deletes before the tool runs. They are never in the container's configuration, its command line, run output, errors or the kept resource changes: every value is masked wherever it would appear, and the plan's variables, configuration and prior state are dropped from what Core keeps. Masking covers each value as it is, escaped for JSON and URLs, and encoded in base64, in output whose lines arrive split across frames or interleaved with other output, and in resource addresses, names and keys of the kept changes. Values exist only for the run; for short-lived provider credentials, use a reference to a secret store that issues them, or keys your provider limits in time.

## Runs

Runs of one project run one at a time: a second run waits until the first ends. At most ten runs of a project may wait, whatever started them (429 otherwise). A run's states are Queued, Running, Changes Planned (for an Ansible check, Changes Expected), No Changes, Failed and Cancelled. **Stop Run** removes a running plan's container.

A run shows:

- its **output**, with secrets masked;
- its **resource changes**: each resource with its action (create, update, replace, destroy, read, import) and its values before and after. Values the plan marks sensitive show as `(sensitive value)`, values not known until apply as `(known after apply)`, and text that holds a secret as `(masked)`. At most 1,000 changes are kept;
- its **outputs**, with sensitive ones hidden;
- its **plan file**, sealed with Core's key and kept for the hours set in **Limits** (24 by default). A plan file can hold secret values, so downloading it needs its own right, **Download plan files**, and every download is audited.

If Core restarts during a run, the run ends as Failed ("interrupted") and its container is removed; plans are never resumed half-way. Expired plan files are deleted.

## Applies

On a plan with changes, **Ask for Apply** asks to apply exactly that plan file. Only a person can ask: API keys and AI clients cannot ask for or approve an apply. Asking needs the **Apply infrastructure changes** right, a recent sign-in, the plan to be trusted (not an unapproved merge request plan) and its plan file still kept. A plan that destroys resources needs the environment's name typed to confirm. A plan gets at most one apply; to apply again, plan again.

1. The apply waits for its **Approvals** ([Approvals](APPROVALS.md)). The environment sets how many: one, or two given by two different people. The person who asked never approves their own apply, except on an environment an administrator marked **Safe**, which allows one approval only. **Approver Groups** limit who may approve to groups of the project's workspace; approvers need the apply right and must see the project. The Approval lasts until the plan file expires, at most seven days. The rule in force when the apply was asked for governs all its Approvals; if the environment's rule becomes stricter in the meantime (more approvals, no longer Safe, narrower approver groups), the stricter one applies. Approvers are told apart by account, so one person never gives both approvals, even under another name.
2. When approved, the apply waits for the project's queue and the [Change Calendar](CHANGE-CALENDAR.md): an apply held by a freeze window fails with the calendar's reason and nothing is applied.
3. Before running, Core checks that nothing changed since the plan: the commit, the project's repository, branch and folder, the environment's runner, network, proxy, limits, backend and workspace, every variable and the Credential, the runner image's digest and, with built-in state, the state version. Any change fails the apply ("changed since the plan"), and a new plan is needed.
4. The apply runs the sealed plan file in a new container with the same isolation as a plan, then records the outputs. With built-in state, the state is locked for the whole apply and the new state is stored as a new version. The plan file is deleted as soon as the apply container starts. Each apply runs once: a second execution of the same apply finds nothing to run.

An apply that is waiting for Approvals, or approved but not yet started, can be cancelled by someone with the **Apply infrastructure changes** right (a plan by someone with **Run infrastructure plans**). An apply that has started cannot be stopped from IaC Runs, Executions or anywhere else.

**Outcome unknown.** If Core restarts or loses the runner while an apply runs, or the container ends without a result, the apply ends as **Outcome Unknown**: resources may or may not have changed. It is never run again by itself. With built-in state, the state stays locked, and whatever state the apply left is read back from its stopped container before the container is removed (also after a time limit, a lost runner connection or a Core restart) and kept as a version marked **from an interrupted apply**. When no state can be read back, the apply also ends as Outcome Unknown. Check the resources at the provider, upload the state the provider shows if needed, unlock the state and plan again. Unlocking a state an apply kept locked needs the **Apply infrastructure changes** right and a recent sign-in.

**Apply on merge.** With **Ask for an Apply When a Plan of the Branch Has Changes** on, a push plan of the branch (such as after a merge request is merged) asks for an apply by itself, acting as the webhook's person, who must hold the **Apply infrastructure changes** right; otherwise no apply is asked for. It still waits for its Approvals and the Change Calendar; plans that destroy resources are never asked for this way.

Lowering an environment's approvals, changing its approver groups or marking it safe needs an administrator. When someone who is not an administrator changes where or how a **Safe** environment applies (its name, Credential, runner, network, proxy, backend or workspace, and for Ansible its Servers, tags, SSH Login, Check Login, Automatic Checks On Hosts or Show Diffs) or a variable that holds a secret (sensitive, or a reference), the environment is no longer Safe until an administrator marks it again.

## Built-In State

With the **Built-In State** backend, WeManageIt keeps the environment's state: sealed with Core's key, one version per change, with a lock. The repository's own backend block is replaced for WeManageIt's runs, and a repository override file (`override.tf`, `*_override.tf`) that sets a backend is refused. Plans of untrusted commits and runner images that are not approved are refused on such environments, because the state holds secret values.

Choose **State** on an environment to see:

- its **outputs** from the newest apply. Sensitive outputs are never shown. Reading outputs needs the **Read infrastructure outputs** right and is audited;
- its **lock**: who holds it and since when. **Unlock** frees it; unlock only when nothing is writing the state;
- its **versions**: serial, where each came from (apply, interrupted apply, import, client or rollback), who stored it and when. **Download** and **Roll Back** (the version becomes the newest again with the next serial; resources change only at the next apply);
- **Import State File**: a state as `tofu state pull` prints it. It must continue the newest version (same lineage, higher serial; the same serial only with the same content) unless **Replace** is chosen. Replace never keeps a state with the newest serial and other content;
- **state tokens** for clients outside WeManageIt, shown once. A token lasts 90 days unless another lifetime (1 to 365 days) is chosen; **Renew** extends it from now, and the person who renews it becomes the one it depends on. A token stops working when that person loses the **Handle infrastructure state** right or no longer sees the project.

Downloading, importing, rolling back, unlocking and tokens need the **Handle infrastructure state** right and a recent sign-in in a browser session (never an API key or an AI client), and are audited, refused downloads too. An environment with state versions can be removed only by an administrator who confirms by its name.

**Moving state from another backend** (local files, S3 and others):

1. In a checkout that uses the old backend, run `tofu state pull > terraform.tfstate`.
2. On the environment, choose **State**, then **Import State File**. The state must not be locked.
3. Plan the environment. When nothing else uses the old backend, remove its block from the repository.

**HTTP backend for other clients.** Tools outside WeManageIt reach the state over the HTTP backend protocol (OpenTofu and Terraform `http` backend) at `https://wmi.example.com/hooks/iac-state/<environment>`, with any user name and a state token as the password:

```hcl
terraform {
  backend "http" {
    address        = "https://wmi.example.com/hooks/iac-state/<environment>"
    lock_address   = "https://wmi.example.com/hooks/iac-state/<environment>"
    unlock_address = "https://wmi.example.com/hooks/iac-state/<environment>"
    username       = "wmi"
  }
}
```

Give the token as `TF_HTTP_PASSWORD`. Writing needs the lock held by the same token with the same ID, the same lineage and a higher serial (the same serial only with the same content). A client never frees or writes under a lock another client or an apply holds; when the state is locked, the backend names who holds it, never the lock's ID. Lock IDs starting with `run:` are WeManageIt's own and refused. Deleting state over the backend is refused. Every state write, from clients, imports, rollbacks and applies, is checked and stored in one step.

## Ansible

A project whose runner image is an Ansible image runs a playbook instead of planning. Give the project the folder with the playbook, its roles and group variables, and the playbook's file name (**Playbook**, such as `site.yml`). Playbook projects need no lock file and keep no state.

**Hosts.** On each environment, choose the Servers the playbook runs on: by **Server Tags** (any of them), by name, or both, and the **SSH Login** it logs in as. Saving names Servers only when you may run commands on each. When a run starts, Core builds its inventory as the person the run acts as:

- Servers they may not run commands on are left out, and so are Servers without [SSH certificates](ADDONS.md#step-ca) set up, or where no rule lets them log in as the login without a recent sign-in. The run's output lists who was left out and why; when no Server is left, the run fails.
- Each host is named after its Server and grouped by tag (`tag_<tag>`), kind (`kind_<kind>`) and the Stacks it runs (`stack_<name>`). An inventory holds at most 500 Servers.
- A Server is also left out when the address Core knows for it is not a valid host name or IP address, or when another Server of the run has the same address and port.
- The run gets one new SSH key with a certificate signed by step-ca for that run only, just before its container starts. The certificate lasts the environment's time limit plus five minutes, at most an hour: an environment whose time limit is longer than 55 minutes cannot run playbooks, and asking for such a run is refused with that reason. The certificate names one principal per Server, `login@<Server ID>`, which the agent lists for that Server only, so it is valid on the run's own Servers and nowhere else. Agents set up before this change list only the login: set SSH certificates up again on those Servers (**Server > SSH Certificates**) after updating the agent.
- Each host's key is checked against the SSH host CA and the Server's own pinned key, under that Server's address only, never a wildcard. The key reaches the run's container only, read-only, and the key and each of its lines are masked in its output.
- **Repository variables can override connection settings.** Inventory variables, `group_vars`, `host_vars`, play keywords and `set_fact` in the repository could change how Ansible connects. Core passes its connection settings last, as extra variables, which win over all of these: an SSH connection (never a local one) as the run's login, with the run's key and certificate, strict host key checking against the run's own known hosts, and no proxy command. A task that delegates to `localhost` therefore also connects over SSH, and fails.

**A check is not read-only.** A check runs the playbook in check mode (`--check`). It connects to the hosts, gathers facts, runs lookups and delegated tasks, and runs tasks the playbook marks to run in check mode (`check_mode: false`) for real. So how a check reaches the hosts is set apart:

- **Check Login** (optional, on the environment) is the login checks connect as, meant to be an unprivileged account such as `ansible-check`. A check a person starts connects as the Check Login.
- Without a Check Login, a check connects to no host: it checks the playbook's syntax and lists its hosts and tasks (`--syntax-check`, `--list-hosts --list-tasks`). The run shows **Not Checked on Hosts**, and its Approval says that what the playbook changes is not known.
- **Check On Hosts** (in the Start Check dialog) connects with the environment's **SSH Login**. Only a person with the **Apply infrastructure changes** right asks for one, and it goes through the same [Approvals](#applies) and Change Calendar as a playbook run, once. AI clients and Flows cannot ask for one.
- Webhooks, schedules and Flow nodes only ever use the Check Login, and only when an administrator turned on **Automatic Checks On Hosts** for the environment (off by default; it needs a Check Login). Otherwise their checks connect to no host. Only an administrator turns it on or changes its Check Login.
- **Show Diffs in the Output** (off by default) adds `--diff`. Diffs can print the contents of files and templates, secrets included, into the run's output. Without it, Core's own output callback prints one line per task result (status, host, task and a failure's short message) and the recap.

**Check, then run.** **Start Check** checks the playbook as above. Optionally limit it to **Hosts** (host or group names) and **Tags**, separated by commas. A check with changes shows **Changes Expected**. A check shows each host's counts (OK, changed, failed, unreachable, skipped) and groups failures and changes by task and message, failures first. Only a task's name, status and a short message are kept, never its data, and nothing from tasks marked `no_log`. A check with failures cannot be run. The results come from Core's results callback, which runs inside the playbook's own process; a playbook can write to the same results, so they are advisory, and the run's Approval says so. The callback's name is new for each run, so a repository's `callback_plugins` folder cannot stand in for it.

On a check with changes, **Ask to Run Playbook** runs the playbook for real, on the same hosts with the same limit and tags, as an apply: through its [Approvals](#applies) and the Change Calendar, once. If the commit, a variable (Ansible variables and vault passwords included), the Credential, the runner image, the SSH Login, Show Diffs or the inventory (the hosts, their addresses and groups) changed since the check, nothing runs and a new check is needed. A check as the Check Login seals the same hosts as a run as the SSH Login.

How a run ends follows ansible-core's exit statuses (checked against its 2.17 source): 0 ran; 2 hosts failed; 4 hosts were unreachable (or the playbook could not be parsed); 5 bad options; 8 a play stopped on failures; 1, 99 and 250 errors, an interrupt and an unexpected error. A run that started tasks and then failed, on any status, is **failed partway**, with its results showing failed and unreachable hosts: what it changed before it stopped stays changed. Only a run that never started a task (options or parse errors with no results) ended before it ran. One that is interrupted is Outcome Unknown and never run again by itself.

**Variables.** **Ansible Variable** reaches the playbook as an extra variable; names starting `ansible_` (connection settings) or `wmi_` are refused. **Vault Password** opens files encrypted with Ansible Vault, by vault ID (`default` for files encrypted without one); it is always sensitive. **Environment Variable** reaches the run as for other tools; names starting `ANSIBLE_` and `PYTHON` are refused too. Core writes its own `ansible.cfg` and results callback: the repository's `ansible.cfg` is never read.

**Untrusted commits** (merge requests, and commits not on the branch) are only checked for syntax (`--syntax-check`), with no hosts, no SSH key, no vault passwords and no Credentials. A syntax check can still run repository code inside the run's sandboxed container (for example a repository's own plugins as they load), never on Core or on a host.

## Pulumi

A project whose runner image is a **Pulumi** image previews and updates a Pulumi stack instead of planning. Add one runner image per Pulumi version (tool **Pulumi**), pinned by its digest, with the Pulumi CLI and the language runtime your programs need; give the project the folder that holds `Pulumi.yaml`. Pulumi projects need no `.terraform.lock.hcl`, and a project keeps its kind: a Pulumi project cannot take another image, nor another project a Pulumi one.

- **Stacks and state.** Each environment names its **Stack**: `stack`, `project/stack` or `organization/project/stack`. The state stays in the stack's own backend, named by `Pulumi.yaml` or by environment variables such as `PULUMI_BACKEND_URL` and `PULUMI_ACCESS_TOKEN` (give them as sensitive **Environment Variables** or through the environment's Credential). Built-in state, cost estimates and configuration scans are not offered for Pulumi environments. Give the passphrase of a passphrase secrets provider as the sensitive environment variable `PULUMI_CONFIG_PASSPHRASE`.
- **Variables.** Only **Environment Variables** reach a Pulumi run; Terraform variables and WeManageIt's tags (`wmi_tags`) do not. Stack configuration comes from the stack (`Pulumi.<stack>.yaml`) as usual.
- **Previews.** A plan runs `pulumi preview` on the stack in one container, with the environment's limits and network, and saves an update plan (`--save-plan`). Only that saved plan comes out of the container, and Core reads the run's resource changes from it: each resource by its URN, with the operation and the inputs the update is held to, masked like a plan's (secret values show as `[secret]`). Nothing the program prints is read, so it cannot show approvers or policies another diff than the one that is applied. The stack itself and unchanged resources are left out, a replacement counts once, and a provider's inputs (which hold its settings and keys) are never shown. The plan does not hold the inputs before the change, so changes show what they set, not what they replace. Each change lists every planned operation, and the options that change what an update may do when they are set (aliases, protect, retainOnDelete, deleteBeforeReplace). A plan whose operations for a resource are not a create, update, delete, read, import or replacement is refused. Policies see the same changes.
- **Values decided at apply.** An input the program cannot know until the update runs (such as the ID of a resource it creates) shows as `(known after apply)`, its change is marked **Values Decided at Apply**, and the run and the apply dialog say how many changes have such values. These values are not bound by the saved plan: the update decides them. Policies see `unknown` on such a change and `summary.deferred` on the run, so a policy can refuse them.
- **Plugins and packages.** Pulumi's home is on the run's own disk, within its disk limit, so provider plugins can run; plugins the image ships in its Pulumi home are kept. Plugins, packages and language dependencies a program downloads as it runs need a network that reaches them, and **are not pinned** by WeManageIt as OpenTofu providers are by the lock file: pin them in the program and its dependency files, or ship them in the image.
- **Applies.** An apply goes through its [Approvals](#applies) and the Change Calendar like any other, and runs `pulumi up --plan` with the saved update plan only, so it does no more than the plan allows; Pulumi refuses it when the stack changed since. The stack's outputs are kept after it, secret ones without their value.
- **Untrusted commits** (merge requests, and commits not on the branch) are not previewed, as a preview runs the program with the stack's backend: approve the commit to preview it.

Update plans are an experimental Pulumi feature (`PULUMI_EXPERIMENTAL`). This was built and tested against Pulumi's documented CLI and update plan format with a stand-in engine; it has not yet been run against a real Pulumi image.

## Schedules

**Plan Every (Hours)** (for Ansible, **Check Every (Hours)**) on an environment plans or checks the branch's newest commit every 1 to 168 hours; 0 turns it off. A scheduled run:

- acts as the person who saved the schedule, with their rights checked again at each run. When they may no longer start plans of the project or run on its runner, the schedule pauses with the reason, shown on the environment, until someone who may saves the environment again;
- is taken over by whoever else changes where or on what it runs (the runner, network, Credential, Servers, tags or logins, or the project's repository, folder, image or playbook) when they may plan the project and run on its runner; otherwise it pauses with a note naming who changed it. Server tags are checked against the rights of the person saving them, as named Servers are;
- for Ansible, connects to hosts only as the Check Login and only with **Automatic Checks On Hosts**;
- never applies or runs a playbook for real: applies are always asked for by a person;
- waits when the project already has a run; each pass starts at most one scheduled run per project, five per tenant and 50 in all.

A scheduled run shows **Schedule** as what started it. Schedules are part of the environment: changing one pauses the project's webhook like any other change.

## Drift

A schedule is how WeManageIt looks for **drift**: resources that no longer match the configuration on the project's branch, because someone changed them by hand or outside WeManageIt. When a scheduled plan finds changes (for Ansible, when a scheduled check on the hosts finds tasks that would change something), the environment has drifted:

- a **drift report** on **IaC Drift** lists what differs, by resource address and action (or task and host), up to 50 of them, with the run that found it;
- an **Infrastructure Drift Detected** alert (`iac_drift_detected`, warning) opens for the environment. It names the project, the environment and how many resources differ, never values or resource names, so notifications stay safe to send anywhere;
- the same drift found again keeps the same report and alert; a different drift replaces the report;
- when a scheduled run finds nothing different, the report and the alert resolve.

On a report:

- **Reconcile** starts a plan of the environment as you (the right to plan the project and execute rights on its runner). Review it and ask for its apply as usual: the apply waits for its Approvals and the Change Calendar. Drift is never applied by itself.
- **Accept** records why the drift is fine for 1 to 90 days. It needs **Apply infrastructure changes**. If the report changed since you opened it (another scheduled run found something else), accepting is refused and nothing closes: look again. The alert closes; it opens again when the time ends and the drift is still there, or at once when what differs changes. Accepting is audited (`iac.drift.accept`), as is reconciling (`iac.drift.reconcile`).

An Ansible environment looks for drift only when its scheduled checks reach the hosts, which needs a Check Login and **Automatic Checks On Hosts**; a check that connects to no host cannot see drift. Untrusted runs never count as drift checks.

## Policies

**Policies** are rules every plan must pass before it is applied, such as "nothing is destroyed in production" or "every database is encrypted". They are written in [Rego](https://www.openpolicyagent.org/docs/policy-language), the language of Open Policy Agent and Conftest, and evaluated by Core's own evaluator, never by running code from a repository:

- each policy is compiled and evaluated in a short-lived child process (Core's own program in a policy-evaluation mode) with an empty environment, at most 512 MB of memory and 2 seconds; Core stops it at the limit, says which limit it was, and runs at most two at once. On a busy host the process may take up to 10 seconds more to start, which does not count against the policy. On Linux the process can open no file or socket once it has read its input; on Windows its memory is limited by a job object. Where no such limit exists, policies are not evaluated and enforced ones fail;
- a policy may call only pure functions: comparisons, numbers, aggregates, arrays, sets, objects and JSON data, strings, `glob` and `regex` (RE2, linear time), types and time. Everything else (`http.send`, `net.*`, `opa.runtime`, `json.match_schema`, `json.verify_schema`, `io.jwt.*`, `crypto.*` and the like) is refused when the policy is saved and when it is evaluated; `print` calls are dropped;
- a policy is at most 64 KB and reports at most 20 messages;
- a policy sees **every** resource change of the plan with every sensitive value already replaced, its outputs (sensitive ones masked), the cost estimate, and the project, environment and run. It never sees variables, Credentials, state or the plan file.

A policy is a module with `package wmi` and rules named `deny` and `warn` that give messages:

```rego
package wmi

deny contains msg if {
	some c in input.changes
	c.action == "delete"
	input.environment.name == "production"
	msg := sprintf("%s is destroyed in production", [c.address])
}

warn contains msg if {
	to_number(input.cost.diff) > 100
	msg := "This plan adds more than 100 a month"
}
```

`input.changes` holds each resource's `address`, `type`, `name`, `provider`, `action` (create, update, replace, delete, read or no-op), `before` and `after`, and `cut`: the values (such as `after.user_data`) that were replaced because they were larger than 16 KB or held a secret, so a policy can refuse what it cannot see; `input.valuesCut` counts the changes with such a value; `input.complete` is false (and `input.truncated` true) when the plan is too large to give in full (its masked changes over 16 MB, or more than 1,000 outputs): then no policy is evaluated, every enforced policy fails and advisory ones warn, saying why on the run; `input.summary` the counts; `input.cost` the estimate (`monthly`, `past`, `diff`, `currency`); for Ansible checks, `input.hosts` and `input.tasks`.

**Administrators' policies.** On **IaC Policies**, administrators add policies, each with an **Enforcement**:

- **Block Applies When It Fails** (`deny`): a policy whose deny rules give a message, or that cannot run (a time-out or an error), fails, and the plan is not applied;
- **Warn Only** (`warn`): its messages are shown on the plan but block nothing.

**Environments** are the environments a policy applies to, ticked from the list and kept by their ID (renaming an environment, or another project having one of the same name, changes nothing); none ticked applies it everywhere. This is how policy sets differ per environment. At most 50 policies are on at once: saving one more is refused, and a plan that would need more fails rather than skip any. **Try Policy** runs a draft on a recent plan before you save it; it is for administrators, at most 10 times a minute each. AI clients cannot add, change, remove or try policies, or waive them or revoke waivers.

**Repository policies.** A project may bring its own policies as `.rego` files in a `policy` folder inside its folder (not in subfolders; `_test.rego` files are skipped; at most 20). They are read from the commit that was planned and evaluated the same way, inside Core. They can only **add** failures: every deny message blocks the apply, nothing they say can lift an administrator's policy, and they are never waived. Files that cannot be read block the apply too.

**When policies run.** Every plan (and Ansible check) runs the policies in force when it is made, before it shows as planned, and its results appear on the run; a policy added later applies to later plans. A plan whose enforced policies fail can still be reviewed; asking for its apply is refused with the names of the failing policies, and they are checked again when an approved apply starts, so a waiver that ended or was revoked in between stops it.

**Waivers.** An administrator can **waive** a failing administrator's policy for one environment, with a reason, until a date at most 90 days ahead. While the waiver lasts, the policy's failures show as **Waived** and do not block. Revoking a waiver blocks again at once, also for plans already made. Waivers are audited (`iac.policy.waive`, `iac.policy.waiver_revoke`), as are policy changes (`iac.policy.create`, `.update`, `.delete`). AI clients cannot waive policies or revoke waivers.

## Configuration Scans

An environment can run **tflint**, **Checkov** and **Trivy** on the configuration with each plan of an OpenTofu or Terraform project, and show their findings with the policy results.

- **Scan images.** On **IaC Runners**, add an image for each scanner with the tool **Scan: tflint**, **Scan: Checkov** or **Scan: Trivy**, pinned by its digest, with the scanner and a shell (`/bin/sh`) on its path. WeManageIt does not ship or download these images: tflint is under MPL-2.0, Checkov and Trivy under Apache-2.0, and you use images you build or obtain yourself. A scan runs only from an image an administrator approved at that digest; otherwise its result is an error. A scan image cannot be a project's image, and a plan image cannot become a scan image.
- **Choosing scans.** In an environment's settings, **Configuration Scans** ticks at most one image per scanner. **Findings Fail the Plan From** is the lowest severity (Low, Medium, High or Critical) whose findings fail the plan; **Never** lets findings only warn. tflint's errors count as High, its warnings as Medium and its notices as Low; findings without a severity count as Medium.
- **How a scan runs.** After the plan, each scan runs in a fresh container on the environment's runner, with the same limits as the plan, from the commit only: no variables, no Credentials, no state, no plan file and no network. The copy it gets leaves out the scanners' own settings and ignore files (`.tflint.hcl`, `.tflint.d`, `.checkov.yaml`, `.checkov.yml`, `trivy.yaml`, `.trivyignore`), and the inline suppressions (`tflint-ignore`, `checkov:skip`, `trivy:ignore`, `tfsec:ignore`) are defused in every file, whatever its name. Links, and files over 4 MB, are left out of the scan. The scanner runs from an empty folder of WeManageIt's, with WeManageIt's own configuration (empty skip lists), no plugins (tflint runs its bundled Terraform rules) and the project folder as its argument; Checkov and Trivy run their built-in checks (Trivy without updating them, as the scan has no network). Only the scanner's findings come back, at most 8 MB.
- **What is scanned.** The project folder and the folders under it. Modules outside the project folder (elsewhere in the repository, or from a registry) are not scanned.
- **Results.** Each scanner is one result on the run, under **Configuration Scan**: Pass, Warn, Fail or Error, with up to 200 findings (severity, rule, file and line, message; masked like the run's output). Findings a scanner still reports as skipped or suppressed are listed as **Suppressed in the Repository** and count like any other. A scan that could not parse a file, or whose scanner reported an error, is an Error, never a Pass. A failing scan, or one that could not run when the environment fails on findings, blocks the apply as a failing policy does, and is checked again when an approved apply starts. Scan results are never waived: change the configuration, or the environment's settings.

This was built and tested against the scanners' documented JSON output with a stand-in engine; it has not yet been run against real scanner images.

**Other checkers.** Other tools are not run by Core. Use them in your repository's own CI, or build them into your runner image and your configuration; WeManageIt never runs repository code outside the plan's sandbox.

## Cost Estimates

Turn on **Estimate Costs After Each Plan** on an OpenTofu or Terraform environment to get an estimated monthly cost with every plan. After the plan, the fresh container that makes the plan's JSON from the sealed plan file (see [What a Plan Runs](#what-a-plan-runs)) runs `infracost breakdown` on it, when the runner image has `infracost` on its path; an estimate left by the plan's own container is never read. Core reads back the result (Infracost's JSON format, at most 4 MB) and keeps the monthly cost after the plan, before it, the change, and the 20 costliest resources. The run shows them under **Cost Estimate**, and policies can use them.

- Build or choose a runner image with both the tool and `infracost`; WeManageIt does not ship one.
- Give infracost's settings as **environment variables** of the project or environment, such as `INFRACOST_API_KEY` (sensitive) or `INFRACOST_PRICING_API_ENDPOINT` for a self-hosted pricing service, and a network that reaches it.
- An estimate that is missing or cannot be read never fails the plan: the run's output says why.
- Prices come from the pricing service and are estimates only.

## Flows

Two [Flow](FLOWS.md) nodes start runs as the Flow's owner, with their rights: **Run Plan** plans an environment, and **Run Playbook** checks an Ansible environment, optionally limited to hosts and tags. Neither applies: they return the run and a link to it. See [Run Plan](flow-nodes/run-plan.md) and [Run Playbook](flow-nodes/run-playbook.md).

## Webhooks

Choose **Set Webhook** on a project to get its address (`/hooks/iac/<project>`) and a secret, shown once. Add it to the repository's webhooks: GitLab sends the secret as its token; GitHub, Gitea and Forgejo sign deliveries with it. Deliveries that are not authenticated are refused, and a delivery whose ID was already received is ignored. Plans a webhook starts act as the person who set or last confirmed it, checked at each delivery and again when the run starts: while they are active, may start plans, see the project and run on its runners.

Changing a project's repository, branch, folder, image, workspace, access list or triggers, or adding, changing or removing an environment, **pauses** the webhook: deliveries are refused until someone who may plan the project and run on its runners chooses **Confirm Webhook**, and plans then act as them.

- **Pushes** to the project's branch plan the pushed commit only when the Git host confirms it is the branch's head; other deliveries are ignored.
- **Merge requests** to the branch plan the merge request's newest commit **without Credentials, sensitive variables or variables that read a secret store or Shared Value**: their code cannot read secrets. Nothing in a delivery, such as who wrote the merge request, makes a plan trusted. Merge requests from forks are planned only when **Plan Merge Requests From Forks** is on.

**Review and approve.** On an untrusted merge request run, **Review Commit** shows every file the commit changes against the branch and the diff of configuration files and the project's folder. Someone with the right to plan, execute rights on the runner and use of the environment's Credential can choose **Approve and Plan** after signing in again: it plans that exact commit with the Credential and secrets, acting as them, and the run shows who approved it. A new commit needs a new approval. Approvals are audited (`iac.plan.approve`).

A manual plan of a commit that is not on the project's branch is untrusted too.

One delivery starts at most one plan per environment, for at most ten environments.

**Merge request comments.** With **Post Each Plan's Summary on Its Merge Request** on, a merge request plan posts a comment with its counts (to add, change, destroy) and the run's state, using the repository's saved token. Comments never hold output, values or resource names.

## Resources

Each time built-in state is written, WeManageIt indexes the managed resources it holds: their address, type, provider and IP addresses, and the provider's ID for cloud resource types (servers, volumes, addresses and load balancers of Hetzner Cloud, DigitalOcean, AWS, Google Cloud, Azure and Proxmox). Other resources' `id` attributes, such as those of `random_*` resources, can hold anything and are never stored. Attributes the state marks sensitive are never read. Text is stored cleaned: control characters are dropped and long values are cut on a character boundary, and an address longer than 512 bytes keeps its start and a hash of the whole. At most 2,000 resources an environment are indexed, and a new state version replaces the index.

Indexing never fails a state write: if it fails, the state is still stored, the environment shows as not indexed, and the next state version, or Core's next start, indexes it again. State kept elsewhere is not indexed. **IaC Resources** lists the index for administrators, searchable and by environment.

**Tags.** Every OpenTofu or Terraform run gets the variable `wmi_tags`, a map of `wmi_managed`, `wmi_project`, `wmi_environment` and `wmi_environment_id`, with values usable as cloud labels (lower case letters, digits, `.`, `-` and `_`). Declare it and add it to your resources' labels or tags:

```hcl
variable "wmi_tags" {
  type    = map(string)
  default = {}
}

resource "hcloud_server" "web" {
  labels = var.wmi_tags
}
```

`wmi_tags` is set by WeManageIt: a project variable cannot have that name, and it is not part of what an apply checks against its plan, so plans made before it existed still apply.

**Inventory.** Each environment is an **IaC Environment** asset, and each indexed resource an **IaC Resource** provisioned by it. People see them with **Read infrastructure as code**, and change them with **Manage infrastructure as code**, only for projects whose Access list shows them the project. What state says is the repository's word, not the provider's: a cloud server's ID and an IP address from state **suggest** a match with the server [Cloud](CLOUD.md) found (**Inventory → Matches**), and never merge it by themselves. When a limit cuts the list, assets it left out are kept.

**Cloud.** On the Cloud page a server shows **Managed by IaC**, with its project, environment and address, when an environment's state holds it **and** the provider's own labels (or tags) carry that environment's `wmi_environment_id`. Only people with Read infrastructure as code who see the project get the badge; to others every server looks unmanaged. The **Infrastructure as Code** filter shows only managed servers, or only the ones no IaC environment manages, to find what was made by hand (`wmi iac unmanaged`).

**README.** A trusted plan of the project's branch reads the README (`README.md`) in the project's folder, at most 16 KB, and the project page shows it as text, without NUL or control characters; a longer one is cut on a character boundary with a note that the rest is in the repository. Plans of merge requests and commits off the branch never replace it. **Copy Docs Live Block** copies an **IaC Project** [live block](DOCS-WORKSPACE.md#live-blocks) to paste into a Docs page, which shows the project, its environments, its last run and the README to each reader with their own rights.

## Cloud Pools

A [Cloud pool](CLOUD.md#autoscaling) can scale through an OpenTofu or Terraform environment that keeps its state in WeManageIt (built-in state) instead of creating servers itself: choose **Scales Through** Infrastructure as Code, the environment and the **Count Variable** that holds the number of servers. When the pool needs more (or, with scale-in on, fewer) servers it starts a plan of the environment with that variable set to the new count, as the person who last saved the pool and with their rights. The run shows **Cloud Pool, as** them and the variable it set.

- **Never applied by the pool.** The plan waits for its review, Approvals and the Change Calendar like any other.
- **One at a time.** The pool starts no plan while an autoscale plan is queued, running or waiting to be applied, or while any apply of the environment waits for Approvals, is queued or runs. Two Cores never both ask: the evaluation is claimed first, and the check is made again when the plan is queued.
- **Counted from state and Cloud together.** The pool's servers are those the environment's built-in state holds whose labels carry the environment's `wmi_environment_id`. The pool decides nothing while the state is not indexed, or while the state and Cloud disagree on the servers (a new server Cloud has not seen yet, a server without the label).
- **Checked plans.** An autoscale plan whose changes do not go the way the pool asked (a scale-out that destroys or a scale-in that adds anything, or more changes than the number of servers) is flagged on the run and in **Ask for Apply**, and is applied only with the environment's name typed, like a plan that destroys.
- **Repository values win.** A `.tfvars` file in the repository (such as `terraform.tfvars` or `*.auto.tfvars`) that sets the count variable overrides the pool's value. When a plan for a count changes nothing, the pool waits until its servers change instead of planning again after every cooldown.
- **Scaling in** needs the connection to allow destroying servers and the person the pool acts as to hold **Destroy Cloud Servers**.
- **When planning fails.** If the person lost a right, or the environment is gone or no longer keeps its state in WeManageIt, the pool stops until an administrator saves it again. A full queue or another passing error only waits for the next evaluation.

## Metrics

Core's metrics endpoint exposes, per project and environment:

| Metric | What it counts |
|---|---|
| `wmi_iac_run_finished_total` | Finished runs by kind and state |
| `wmi_iac_run_active` | Runs queued or running |
| `wmi_iac_run_duration_seconds_sum`, `_count` | Time finished runs took |
| `wmi_iac_run_last_success_timestamp_seconds` | When the last run succeeded |
| `wmi_iac_drift_open` | Open drift reports |

Every series has the `project_id` and `environment_id` labels. The `project` and `environment` labels (names) are added only for projects without an Access list, since the metrics endpoint does not read through it. The metrics count the runs WeManageIt keeps: when old runs are removed, the totals fall.

## AI Clients

An [AI client](MCP.md#read-tools) with the **Infrastructure as Code** domain may list projects (without variables), runs, a run with its masked output, drift reports and indexed resources. AI clients cannot start plans, ask for or approve applies, or read state, outputs or plan files.
## Rights

| Right | Covers |
|---|---|
| Read infrastructure as code (`iac.read`) | Projects, environments, variables (never a sensitive value), runner images, limits, runs with masked output and changes |
| Run infrastructure plans (`iac.plan`) | Starting and stopping plans and approving merge request commits, with read; runners also need execute rights on their Server |
| Manage infrastructure as code (`iac.manage`) | Projects, environments, variables, runner images, webhooks and limits, with read. Approving images and allowing networks are for administrators |
| Download plan files (`iac.plan_files`) | Downloading sealed plan files; separated from administration |
| Apply infrastructure changes (`iac.apply`) | Asking for, approving and cancelling applies, and accepting drift; separated from administration |
| Handle infrastructure state (`iac.state`) | Downloading, importing, rolling back and unlocking built-in state, and state tokens; separated from administration |
| Read infrastructure outputs (`iac.outputs`) | Reading the outputs of the newest apply, sensitive ones never |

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

`wmi iac` lists projects, runs (plans and applies), runner images, allowed networks, policies, waivers and drift reports, starts plans and Ansible checks (`wmi iac plan --limit --tags`), shows runs with their host results, shows what a merge request's commit changes (`wmi iac review`), shows an environment's state versions and lock (`wmi iac state`) and its outputs (`wmi iac outputs`), lists indexed resources (`wmi iac resources`) and cloud servers no IaC environment manages (`wmi iac unmanaged`): see [CLI](CLI.md). Asking for and approving applies happens in the web app, after signing in again.

## Not Included Yet

Policies are written in Rego only, and run on the plan's masked changes; other policy tools run outside WeManageIt. Ansible runs reach Servers over their SSH address; reaching them through the agent's tunnel is not included yet. Applies cannot be asked for from the command line. Only built-in state is indexed for resources.
