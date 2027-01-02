# Compliance and drift

**Security & Access → Compliance** scores servers, containers, clusters and TLS endpoints against hardening benchmarks and against policies you write in CEL. It also detects configuration drift, holds or blocks changes that break policies, records accepted risk as waivers with owners and expiry dates, fixes findings through reviewed plans, and produces reports for auditors. The design is in [design/compliance-drift.md](design/compliance-drift.md).

> Automated checks support framework controls; they do not establish compliance. Control owners and auditors decide.

## Scans and benchmarks

| Benchmark | Assets | How it is checked |
|---|---|---|
| Linux server hardening L1 / L2 | servers | Facts from the server's agent (SSH settings, accounts, sudo rules, kernel parameters, mounts, units, firewall, listening ports), evaluated in Core |
| [Windows hardening L1](WINDOWS.md#security-baseline) | servers and workstations with Windows | Facts from the agent: sign-in and password rules, SMB, Remote Desktop, Microsoft Defender, Windows Firewall and what the Security log records |
| Docker host and daemon (L1 / L2) | servers | `daemon.json`, `docker info`, socket permissions |
| Docker containers (L1 / L2) | containers | Each container's inspect: privileged mode, host namespaces, capabilities, mounts, limits, user, seccomp, health check, pinned image |
| Kubernetes cluster (L1 / L2) | clusters | RBAC, Pod Security labels and levels, network policies, tokens and pinned images, through the cluster's connection (agent clusters too) |
| Kubernetes CIS (kube-bench) | clusters | kube-bench as a Job (namespace `wmi-compliance`, `hostPID`, read-only host mounts), or on a node's agent when the cluster is reached through one |
| Lynis, OpenSCAP | servers | Run on the server when installed and the agent runs with `-compliance-tools` |
| TLS endpoints | endpoints | Certificate days left, host name, chain, key, signature, protocol versions, weak suites, HSTS and OCSP stapling, through Core's guarded prober |
| Assessment packs (SSH, kernel, Docker, sudo, files, time, audit, Windows) | servers | The same agent facts, plus the Linux audit rules; run from [Assessments](ASSESSMENTS.md) on the Servers where it is on |

On first start, Core creates default assignments: Linux L1, Windows L1, Docker host, Docker containers, Kubernetes cluster and TLS endpoints, each running daily. Change them on the **Benchmarks** tab. A check about another system never runs: a Windows computer gets those of Windows, and the others none of them. Servers waiting for approval are never scanned.

The assessment packs are built-in benchmarks named **Assessment: …**. Their results, findings and waivers are ordinary Compliance ones, so they count towards framework controls here; you can also assign them on the **Benchmarks** tab. [Assessments](ASSESSMENTS.md) turns them on per Server, ranks Servers by risk and is where WeSecureIt, which has no Compliance pages, shows them.

**Agent facts are read-only and allowlisted.**

- Password hashes are reduced to a state (`locked`, `password`, `no-password`).
- SSH keys are reduced to their fingerprints.
- Environment variables are reported by name only.
- Configuration is redacted on the agent, and again in Core.
- Facts that need the host's files require `-host-root`.

`-compliance-tools` lets the agent run Lynis, OpenSCAP and kube-bench as root. They must be installed by you, owned by root and not writable by others; the agent never downloads them.

## Scores

A score is the weighted share of passing checks: critical 10, high 5, medium 3, low 1. Checks that are not applicable or could not be evaluated are left out.

- **Effective** counts waived findings as neither passing nor failing.
- **Raw** counts them as failures.

**What This Score Counts**, under the figures of the overview, names the benchmarks the score comes from, how many of the servers, clusters and endpoints that scans can reach were assessed, how many checks ran, what is left out (waived findings, checks that do not apply and checks that could not run) and when the results were read. **Show Open Findings**, **Show Waived Findings**, a severity, a framework and an asset all open the findings behind them; the address of a filtered list can be shared.

Scores for a server, project or framework are the mean of their assets' scores. History is kept daily. People with server-scoped access see scores recomputed on what they may see.

Projects come from the service map's project label or, until it is installed, from a `project:<name>` tag.

## Frameworks

Built in, cited by identifier with WeManageIt's own short titles:

- CIS Controls v8
- SOC 2 Trust Services Criteria
- ISO/IEC 27001:2022 Annex A
- CIS Linux, Docker and Kubernetes benchmark sections

A control is **passing** when every direct check passes, **failing** when any mapped check fails, and **manual** for organisational controls. Record evidence for manual controls per period. Administrators import custom frameworks as JSON (`PUT /api/compliance/frameworks/{id}`).

## Policies

A policy is a [CEL](https://cel.dev) condition that is true when the subject passes, with a message expression. The subjects are:

- `compose`, `container`, `manifest`, `image`
- `server`, `endpoint`, `asset`
- `promotion`, `flow`, `action`

Templates cover common rules: privileged containers need an approval, approved registries, backups for prod, certificates with more than 14 days left, and every Fleets and Kubernetes rule. **Preview on inventory** shows which assets would fail before you save.

At admission, each policy has one of these modes:

| Mode | Effect |
|---|---|
| off | Not evaluated at admission |
| audit | Recorded in the admission log |
| warn | The change goes ahead with a warning in its output |
| approve | The change waits for an approval of exactly that content (its digest), valid for 24 hours on that server only. Deploy again once it is approved. The approval also waives the resulting finding for 30 days. |
| enforce | Refused, unless an admission waiver covers it. A policy that cannot be evaluated refuses the change. |

Admission covers:

- Compose deploys (including fleet deployments, Git and Resource Syncs);
- container image pulls and builds;
- Kubernetes manifests (forms, YAML, Helm, GitOps, kubectl proxy);
- delivery promotions.

It runs after Fleets governance and the vulnerability gate. [Deploy Policies](DEPLOY-POLICIES.md) are ready-made rules for stacks, containers, Swarm services and Kubernetes workloads that need no CEL; they are checked at the same moments, and before Swarm deployments, and share approvals, waivers and this log.

Continuous policies are evaluated after scans, every 6 hours, and when you save them. Fleets governance policies are shown read-only. **Convert** creates equivalent CEL policies, but only when they report the same as Fleets on current stacks, and then switches the Fleets policy to report only.

## Drift

| Detector | Compares |
|---|---|
| stack | Saved Compose definitions with running containers: missing and extra services, image, privileged mode, restart policy, declared environment names, published ports |
| git-stack | Git Stacks with their repository: how far behind the branch they run, the commit their directory holds, each tracked file on the Server (by Git blob hash) and their env files key by key. See [Git Stacks](#git-stacks) |
| gitops | Resource Syncs with Git, in a plan that is computed but never applied |
| kube-git | Kubernetes Git deployments with the cluster, by dry run (deployments with *heal* are skipped) |
| helm | Releases with their deployed revision and source |
| fleet | Fleet deployments' drift, from Fleets |
| host | A server with its approved baseline: packages, accounts, privileged groups, sudo rules, listening ports, enabled units, SSH keys and firewall |
| policy-object | In-cluster admission policies that WeManageIt had to restore |

Package versions changed by reviewed host update plans or remediation runs advance the baseline automatically. Any other change is either undone or accepted into the baseline. A scan that reads only part of a server, such as one for a single benchmark, is compared in the sections it read; the others keep what the last scan found.

### Git Stacks

The git-stack detector compares each Git Stack with its repository, on the drift schedule, right after each successful deploy, and on **Check Now** on the Stack's Info tab:

- **Behind origin**: the branch head is newer than the deployed commit ("Behind origin by 3 commits"). A pinned Stack is never behind, but a deploy other than the pin is reported.
- **Running config differs from Git**: the Server's agent reads the Stack's directory read-only (its working directory, such as Komodo's `/etc/komodo/repos/…` or `/etc/komodo/stacks/…`, below `WMI_STACK_DIRS`; otherwise its project directory in `WMI_PROJECTS`) and sends back the Git blob hash of each tracked file and, for env files, an HMAC of each value with a nonce chosen for that check. File contents and env values never leave the Server; only which files and keys differ. Files the repository does not track (data, uploads) are ignored.
- A Stack WeManageIt has not deployed yet (adopted from Komodo) is compared with the commit its `.git` holds.

The stack detector still compares its running containers (images, privileged mode, restart policy, environment names, ports, and missing and extra services) with the definition deployed. It reads the definition as Compose does: override files merged, variables filled in from the `.env`, and different ways to write the same port or restart policy treated as equal. Services with a profile and one-off containers are not differences, and where a service comes from another file (`extends`, `include`) only what the read files say is compared. A Stack whose definition lives in files on the Server is not compared this way. Drift opens a finding only once it has lasted the grace period (**Minutes Git Stack drift lasts before it is a finding** in Compliance's settings, 10 by default); behind origin is low severity unless it lasts longer than **Hours behind origin before it is a medium finding**. Severities can be set per category with `git-stack.behind`, `git-stack.commit`, `git-stack.files`, `git-stack.env` and `git-stack.unchecked` in `driftSeverity`. The Info tab's Drift panel shows each item with **View Diff** (Running vs Deployed Commit, or Running vs Branch Head; env files masked on both sides, each read audited) and the ways to resolve it (below). Servers reached only through their Docker API, and agents older than this check, show the Stack as not checked.

#### Bringing a Stack back in line with Git

The Compose Stacks list marks the Stack **Drifted From Git**. **Review Git Differences** is in a notice on the Stack (its page, and the Stack open on the list), and beside the Stack's first row in Compliance's **Drift** tab. It opens the Stack's differences: each item with **View Diff**, and two ways to resolve them.

- **Deploy From Git** makes the Server match the repository. One line, always shown, says what it overwrites and what it keeps ("Deploy From Git overwrites 2 changed files and resets 1 env key. Files Git does not track, such as data and uploads, are kept."). Its confirmation lists what is overwritten (changed files rewritten, missing files written back, env keys set as Git and the Stack say, services recreated to match, the directory moved to the branch head or pin) and what a deploy cannot fix, with why: a directory standing where Git has a file in a Stack's working directory (move it away on the Server first), a file that could not be read, or files not checked at all (for example a Server without `WMI_PROJECTS` or `WMI_STACK_DIRS`). For a Stack adopted from another tool whose containers run from another directory and that has no working directory yet, it offers **Use** *directory* **as the Stack's working directory** (on by default), recorded before the deploy, so the deploy writes the files there and keeps the containers' data instead of stopping with "Not deployed: … containers run from …". It runs the normal deploy, with change windows and approvals.
- **Keep Server Changes** is there when tracked files were changed on the Server: it proposes the Server's versions of the files you tick to the Stack's branch, committed on a new branch `wemanageit/<stack>-server-changes-<time>` with a merge request (GitLab) or pull request (GitHub, Gitea, Forgejo) opened through the repository's account, which needs a token (`POST /api/stacks/{id}/drift/propose`, audited as `stack.drift.propose`). Nothing changes on the Server or on the Stack's branch until the request is merged; then Deploy From Git deploys it without changing those files. Env files are never proposed, since their values are secrets, and a file missing on the Server cannot be kept this way.

A successful deploy of a Git Stack checks it for drift at once, so the marker on the list, the notice and Compliance clear without a reload when the deploy fixed everything. To fix several Stacks, use **Select Drifted Stacks** on the Compose Stacks list, then **Deploy** ([Acting on several Stacks at once](STACKS.md#acting-on-several-stacks-at-once)).

## Waivers

A waiver needs a reason, a kind (accept, compensating, false positive, admission), an owner and an expiry date. Waivers last at most 365 days, and at most 90 for critical findings. High and critical waivers wait for an approval by someone else.

- Owners are reminded 14 days and 1 day before expiry.
- On expiry the findings reopen.
- Waivers whose owner left are flagged.
- Vulnerability exceptions are listed read-only beside waivers.

**Review Waiver** lists the findings the waiver covers, counts those on resources you may not see, and says whether it needs an approval, before you request it. Approving, rejecting and revoking a waiver show the same review.

## Remediation

**Fix Selected** builds a plan with one step per asset and fix. A step can be:

- a Procedure (for example *Compliance: harden-sshd*);
- an Action;
- a reconcile action (stack redeploy, Kubernetes sync);
- adopting a change into a baseline;
- a fix by hand.

Creating a plan, requesting its approval and running it each start with a review of the resources it changes, the approval state and the last dry run. **Scan Now** and **Assign to All** list the resources they scan first.

The plan then goes through these stages:

1. **Dry run.**
2. **Request approval.**
3. **Run.** Administrators run it, with step-up.
4. **Verify.** Each step is verified by rescanning the checks it fixed. A step whose findings changed since the plan was built is skipped as stale.

## Alerts and incidents

Assets with critical open findings raise one alert of type `compliance` each. The alert carries the labels severity, source, check, asset, project and stage, and resolves when the findings are fixed or waived. Incident rules turn these alerts into incidents. Blocked changes can also raise an alert (`alerts.onBlocked`).

## Reports

The **Reports** tab downloads framework, asset, waivers, drift, admissions and executive reports in PDF, CSV (a ZIP when there are several tables) or JSON. A PDF starts with the product's logo.

- Reports are generated as you, so they cover only the assets you may see.
- Each download is recorded with its SHA-256, so an auditor can match a file to its record.
- CSV cells that start with `=`, `+`, `-` or `@` are escaped.

### Evidence from other modules

Other parts of WeManageIt can record their own reports as the evidence of a control for a period, as if you had typed
it on the control: **Record as Evidence** on **Recovery Reports** saves a quarter's recovery report, with a link to it,
for the control you choose (an ISO/IEC 27001 business continuity control, say). The same rules apply as on the control:
an operator or administrator by their own role, a period, up to 4000 characters and an optional https link, and it
replaces evidence already recorded for that control and period. It is audited as `compliance.evidence.save`.

Evidence is read by everyone who may read Compliance, so what other modules record holds counts and a link, never the
names of what they cover. The module that recorded evidence marks it as its own; evidence typed on the control later
replaces it and clears the mark.

## Permissions

| Who | May |
|---|---|
| Viewers | Read scores, findings, drift, policies, waivers, admissions and reports for what they may see |
| Operators (and the **Security analysis** right) | Scan, check drift, request waivers, test policies, propose baselines, build plans and dry runs, request approvals |
| Administrators | Policies, assignments, frameworks and settings; approve baselines, waivers and plans; run plans |

Two [rights](PERMISSIONS.md#rights) are separated from administration under separation of duties: **Compliance approval** (waivers, baselines, held changes) and **Compliance remediation** (running plans). Step-up is required by default for these operations: changing compliance settings, deleting policies or baselines, running plans and saving assignments.

## API

See the [OpenAPI contract](openapi.json), `/api/compliance/*`.
