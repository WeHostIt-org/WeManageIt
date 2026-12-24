# Deploy Policies

**Security & Access → Deploy Policies** holds rules that every stack and container is checked against before it is deployed: no privileged containers, a memory limit on every service, images from your own registry. A rule can warn, ask for an approval, or block. The same rules report what already runs, without touching it.

## Start

1. Open **Deploy Policies** and choose **New Policy**. Start from a pack (**Baseline Hardening**, **Production** or **Game Servers**) or from an empty policy.
2. A pack's rules only warn. Save it, choose **Check What Runs**, and look at **Violations** to see what the rules would have stopped.
3. Fix what you can, add an exception for what has to stay, then change the rules you rely on to **Require Approval** or **Block**.

## Rules

| Rule | What it asks |
| --- | --- |
| No Privileged Containers | `privileged` is off |
| No Host Network | `network_mode: host` is not used |
| No Host Namespaces | The host's PID, IPC, UTS, user and cgroup namespaces are not shared |
| Pinned Image Tags | Images name a version: no missing tag and none of the tags you list, such as `latest` |
| Images by Digest | Images are pinned with `@sha256:` |
| Allowed Registries | Images come from a registry, or a path in one, that you list |
| Memory Limit, CPU Limit | Every service has one |
| Health Check | Every service has one that is not switched off |
| Required Labels | Every service carries the labels you list, such as `owner` and `tier`, as `NAME` or `NAME=value` |
| Forbidden Mounts | The host paths you list, and what is below or above them, are not mounted, such as the Docker socket |
| No Host Devices | No device of the host is passed through |
| Forbidden Capabilities | None of the capabilities you list is added; adding `ALL` always counts |
| Restart Policy | One of the policies you list is set |
| Published Ports | At most this many ports per service; a range counts every port |
| Allowed Networks | Shared networks are ones you list; a stack's own networks are always allowed |
| Files That Can Be Checked | Nothing the stack uses is kept where it cannot be read before the deployment: `include`, `extends` from another file, files on the server, or a deploy command of its own |

Each rule has a mode:

| Mode | Before a deployment |
| --- | --- |
| Off | Not checked |
| Warn | The deployment goes on; the warning is in its output and under **Decisions** |
| Require Approval | The deployment stops and an [approval](APPROVALS.md) is asked for. Once approved, the same content may be deployed on the same server for the time set in Compliance |
| Block | The deployment stops |

When several policies cover a stack, all their rules count, so the strictest wins. A policy can only add rules. It never loosens a server's own restrictions, a tenant's limits or another policy.

For rules of your own, write a [compliance policy](COMPLIANCE.md#policies) in CEL. It is checked at the same moments and shares approvals, waivers and the log.

## What a policy covers

An empty scope covers every server. Narrow it with servers, server groups, server tags, projects, and service labels (`stage` or `stage=production`); everything you fill in has to match. A label narrows a policy to the services that carry it.

**Tenants** is off at first: a policy then covers only your own stacks and containers. Choose every tenant, or some, to add its rules to theirs. The built-in limits of a tenant always stay. A tenant sees which rule its work breaks, and never the policy's name. The page itself is closed to tenants.

## When it is checked

- Deploying or creating a stack, from the page, the API, the CLI, a webhook, a Git poll, a template, an import or a Flow.
- Creating or changing a container, and moving one to another server.
- A [GitOps](GITOPS-AUTOMATION.md) sync. Its plan shows what the policies say about each step, and one blocked deployment stops the sync before its first change.

The policies work beside the [supply chain rules](SUPPLY-CHAIN.md#what-is-checked), which ask who signed an image. Both are checked, the policies first, and either can stop a deployment. An exception or override here does not skip the supply chain rules.

Core reads the stack's own Compose files as Compose would, with variables, anchors, `extends` in the same file, and overrides. What it cannot read (`include`, `extends` from another file, files kept on the server) is listed as not checked. Turn on **Files That Can Be Checked** to refuse such stacks.

Values of variables never appear in results, the log or alerts.

## Check Policy

**Check Policy** in the stack editor shows what the policies say about what you typed, before you save or deploy. The page's **Check Policy** tab does the same for any Compose file, against every policy or one you choose. Nothing is changed or recorded.

In a pipeline:

```sh
wmi policy check compose.yaml --name shop --server web-1
wmi policy check compose.yaml --policy policy.yaml
```

The first asks Core. The second needs no Core: it reads the rules from a file you keep beside the Compose file. The command ends with status 1 when a rule asks for an approval or blocks; `--fail-on warn` or `--fail-on block` changes that. `--env-file` fills in variables and `--json` prints the whole result.

```yaml
name: Hardening
rules:
  - rule: privileged
    mode: block
  - rule: registries
    mode: block
    values: [registry.example.com]
  - rule: published-ports
    mode: warn
    max: 3
```

The names of the rules are `privileged`, `host-network`, `host-namespaces`, `image-tag`, `image-digest`, `registries`, `memory-limit`, `cpu-limit`, `health-check`, `labels`, `mounts`, `devices`, `capabilities`, `restart-policy`, `published-ports`, `networks` and `checkable`.

## Violations

**Violations** lists what already runs and breaks a policy, on the servers you may read, with the fix and a link to the stack or container. It is a report: nothing is stopped or changed. What runs is checked every six hours, after a stack is deployed, after a policy is saved, and with **Check What Runs**. It needs the agent on the server.

A new violation raises an alert like any other compliance finding, so your alert rules and notification settings decide who hears of it. A violation resolves by itself once the container is fixed or gone.

## Exceptions

An exception lets the stacks or containers you name (`stack shop`, `container shop-web-1`) break a policy, or one rule of it, until a day you choose. It needs a reason and has an owner, who is reminded before it ends. How long it may last follows the Compliance settings, at most a year. After that the rule counts again. End one early under **Exceptions**.

WeManageIt's own Core and agent containers mount the Docker socket. If you deploy them as stacks, add an exception for them before you block **Forbidden Mounts**.

## Override

In an emergency an administrator can let one held deployment through. Under **Decisions**, choose **Override** on it and write why. You are asked to confirm it is you. The override covers exactly that content on that server, for one hour. It raises an alert and is in the audit log with the reason. Roles, API keys of other people and AI agents cannot override.

## Who may do what

| Who | What |
| --- | --- |
| Viewers | Read policies, and violations, decisions and exceptions on the servers they may read; use Check Policy |
| Operators | Also **Check What Runs** |
| Manage deploy policies (`deploypolicy.manage`) | Also create, change and delete policies and exceptions |
| Administrators | All of this, and the override |

Every change is in the audit log.

## Limits

- A policy judges what is deployed through WeManageIt. Containers started on the server by hand are only reported.
- A volume that was created earlier with a bind to a host path is not opened, so **Forbidden Mounts** does not see it in a Compose file that only names it.
- Starting a stack or container that was created before is not checked again: creating it was.
- Automatic image updates, vulnerability fixes and work sent to agents pass the same check, as they deploy through WeManageIt. Agents deploy nothing by themselves.
- Restoring a backup, moving a stack to another directory on the same server and WeManageIt's own upgrade bring back or replace what already ran and are not checked. **Violations** still reports them.
- Swarm services and Kubernetes workloads are not covered: their schedulers and other clients change them without WeManageIt. Kubernetes has its own [admission policies](KUBERNETES.md).

## API, CLI and MCP

`/api/deploy-policies` lists, creates and changes policies; `/rules`, `/check`, `/run`, `/violations`, `/decisions` and `/exceptions` follow it. The CLI has `wmi policy list`, `check`, `violations` and `decisions`. AI agents can read policies, violations and decisions with `wmi_deploy_policies_list`, `wmi_deploy_policies_violations` and `wmi_deploy_policies_decisions`.
