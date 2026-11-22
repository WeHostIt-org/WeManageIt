# Fleets, Edge and environment groups

**Infrastructure → Fleets** manages many environments at once. Groups segment environments; fleet deployments, Edge jobs, governance policies, registry credentials and group-wide access then target a group instead of each environment. Source product names (Portainer's Edge groups, Edge stacks, Edge jobs and policies) identify requirements; this is not Portainer compatibility.

## Groups

A group holds the environments chosen explicitly plus those whose **tags** match (any or all of the listed tags), so new environments with the right tags join automatically. Tags stay a separate feature: a group is a named, governed target, a tag is a label.

- **Environment groups** segment by **stage** (development, staging, production), **customer**, **site**, **business unit** or **other**. Any Docker or Kubernetes environment can belong to several groups.
- **Edge groups** only ever hold agent-managed servers (standard and asynchronous agents). A tag match never pulls a directly connected engine into an Edge group, and choosing one is refused.
- **Group variables** are configuration for the group's environments, stored encrypted and substituted into fleet deployments. **Device variables** (each member's **Edit** under Device variables) belong to one environment and win over everything else.
- A group cannot be deleted while a fleet deployment, policy or Edge job targets it. Deleting a group never changes its environments.

### Group-wide access

**Access** on a group grants people a role on every environment it holds, now and as members change:

| Grant | Can |
|---|---|
| Viewer | See the group, its members, and the fleet deployments and Edge jobs on its environments (without definitions, scripts' secrets or variables). |
| Operator | Also deploy fleet deployments, run and cancel Edge jobs, and deploy applications from the catalog to the group's environments. |

A fleet deployment or Edge job can be run by a non-administrator only when they operate **every** environment it targets. Platform viewers never operate, whatever a grant says. Administrators always have full access, and only administrators create or change groups, deployments, jobs and policies.

## Fleet deployments

A fleet deployment is one Compose project on every Docker environment of its groups plus any environments chosen individually.

1. **New Deployment**: name, Compose project, targets, and the definition, inline or a file in a saved Git repository.
2. **Review Changes** renders the definition for each environment and compares it with the stack saved there: **create**, **update** (with a diff), **unchanged** or **blocked**. Blocked environments are Kubernetes clusters, environments where another fleet deployment owns the same project, substitution errors (`${NAME:?message}`) and environments where an enforced policy finds problems.
3. **Deploy Changes** saves each environment's rendered definition as its Compose stack and queues a deploy there, one execution per environment in **Executions**. Unchanged environments are skipped; asynchronous agents deploy at their next check-in.

Deployed stacks are ordinary Compose stacks: logs, services and operations work as usual. Deleting a fleet deployment forgets it and leaves the stacks and running services in place.

### Variables

The definition uses Compose syntax: `$NAME`, `${NAME}`, `${NAME:-default}`, `${NAME-default}`, `${NAME:+alternative}`, `${NAME:?message}` and `$$` for a dollar sign. Values layer, the later winning:

1. the deployment's own variables;
2. built-ins: `WMI_ENVIRONMENT` (the environment's name), `WMI_ENVIRONMENT_ID`, `WMI_DEPLOYMENT` and `WMI_GROUPS` (the targeted groups the environment is in);
3. for each targeted group the environment belongs to (in name order): the group's variables, then `groups/<group>.env` from the Git configuration directory;
4. the environment's device variables, then `devices/<environment>.env` from the Git configuration directory.

Names that are still unknown stay in the file for Compose to resolve when it runs, and the review lists them. Rendered definitions are what is saved and compared, so a change to any layer shows up as an update.

### From Git and reconciliation

Choose **From Git**, a saved repository, the Compose file's path and, optionally, a **configuration directory** holding `groups/*.env` and `devices/*.env`: per-group and per-device configuration managed in Git. **Review Changes** reads the branch head; **Deploy Changes** deploys the commit that was reviewed.

**Reconcile automatically** checks the branch and every target every 5 minutes. When the branch moved, or a target's saved stack no longer matches what the deployment rendered for it, the changed environments are deployed again. A deployment with executions still queued or running is left until they finish.

For reviewed, declarative changes, [Resource syncs](GITOPS.md) also target groups: `group = "stores"` on a `[[stack]]` deploys it to every Docker environment in the group, and `config_dir` supplies the same `groups/<group>.env` and `devices/<environment>.env` files.

## Edge jobs

An Edge job runs a shell script on every Docker server of its groups plus servers chosen individually, on demand (**Run Now**) or on a schedule (a five-field cron expression, or `@daily`, in a time zone). Each server's run is an execution with its own output and exit status; the job keeps the 50 latest runs. **Cancel Unfinished** cancels a run's executions that have not finished.

- By default the script runs with `sh -c` in a short-lived container of the job's image (`alpine:3.22` unless changed), pulled when the server lacks it. `WMI_EDGE_JOB` and `WMI_EDGE_RUN` are set.
- **Run on the host** runs it as root in the host: the container is privileged, shares the host's PID and network namespaces and runs the script with `chroot` in the host's root filesystem. Use it for host maintenance; it has the host's full authority.
- A server still running the job from an earlier run is skipped with that reason, as are Kubernetes clusters. Scheduled runs start once even with several Core replicas. Each run stops at its timeout (10 seconds to 24 hours, 10 minutes by default).

### Edge jobs and host scripts

A Script set to **Server Hosts** ([Actions](ACTIONS.md#scripts-on-server-hosts)) also targets Fleet groups, Server tags and Servers, but runs differently:

| | Edge job | Script on Server hosts |
|---|---|---|
| How it reaches the host | A privileged container through Docker (**Run on the host**: `chroot` into the host as root) | The agent's Host Scripts option, without Docker |
| Servers it needs | Docker servers | Servers whose agent runs on the host with `-host-scripts`; the others are skipped |
| User | root | **Run As**, limited by the agent's `-host-script-users` |
| Languages | `sh` in the image | POSIX Shell, Bash, Python, Perl, PowerShell on the host |
| Versions | The job's current script | Deployed versions, audited with the script's SHA-256 |
| Who runs it | Administrators, and operators of every target | Instance administrators with manage access to every target |

Use an Edge job for Docker hosts and container images; use a host script where Docker is restricted or absent, or where the script must run as a specific user.

## Governance policies

A policy applies rules to every environment in its groups. Several policies covering an environment combine, the strictest winning (allowed lists intersect).

| Rules | Checks |
|---|---|
| Registries | Images come from allowed registry hosts; images are pinned by digest; no `latest` tag. An image set from a variable cannot be verified and counts as a finding. |
| Docker setup | Compose services: no privileged mode or disabled security profiles, no host network/PID/IPC/UTS/user namespaces, no bind mounts outside allowed host paths, no devices, no added capabilities, no sysctls; a restart policy, a memory limit and required labels. |
| Kubernetes setup | Manifests and running workloads: allowed namespaces and not `default`, no privileged containers or privilege escalation, no host namespaces, no `hostPath` volumes, CPU and memory limits, non-root containers, allowed Service types and required labels. |
| Self-service guardrails | Catalog deployments by people who are not administrators: disabled, an approval requirement, a per-person limit, a name prefix and allowed catalogs. See [Application templates](TEMPLATES.md). |

**Report only** (the default) lists findings without blocking anything. **Enforce** blocks, on the group's environments:

- Compose deploys of any stack (including fleet deployments, Git deployments and Resource syncs), checking the definition and its inline override files before running Compose;
- image pulls for containers (registry rules);
- catalog deployments.

Host Compose files read on the server cannot be checked before the deploy.

**Check Now** (and a check every 5 minutes) evaluates the saved stacks of the groups' Docker environments and the Deployments, StatefulSets, DaemonSets, CronJobs and Services of their Kubernetes clusters (outside `kube-*` namespaces), and compares every fleet deployment with what is saved on its targets: **changed** (edited outside the deployment), **missing** (removed since it was deployed) or **pending** (never deployed there). **Remediate Drift** deploys the expected definitions again; **Remediate drift automatically** does it on every check. Rule findings need a change to the definition and are never "remediated" by redeploying it. **Test the Rules** checks a pasted Compose file or manifest against draft rules.

## Registry access by group

A [registry](REGISTRIES.md) can be limited to environment groups as well as environments. Its credentials then apply to every environment in those groups, now and as members change. An environment's own registry wins over a group's, which wins over a global one. Combined with an enforced policy's allowed registries, this governs both where images may come from and which environments can pull them with which credentials.

## API

Routes are under `/api/fleets` (`groups`, `preview`, `devices/{id}/variables`, `deployments`, `policies`, `edge-jobs`, `edge-runs`); see the [API reference](API.md) and `docs/openapi.json`.
