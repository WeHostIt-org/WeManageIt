# Readiness

**Readiness** (Infrastructure workspace, `#readiness`) shows whether each service is ready for production. A service gets a scorecard: checks that are met or not, a score from 0 to 100, a level, and what to do about each gap.

A service here is an asset of the kind **Service** in the [inventory](INVENTORY.md). Its team is its owner there, its tier is its criticality (1 is the most critical), and what it is made of comes from the relationships on the service map. Connect a service to its stacks, containers and monitors first; without them most checks have nothing to look at.

## The checks

| Check | Met when | Weight |
|---|---|---|
| Owner | A team owns the service | 10 |
| Documentation | A Docs page describes it, or its inventory entry links to documentation | 5 |
| Monitoring | An active uptime monitor watches it or a part of it | 15 |
| Routed alerts | A monitor or SLO alert reaches a working alerter, or an escalation policy is set | 10 |
| Service level | An [SLO](OBSERVABILITY.md#slos) is defined for it | 5 |
| Runbook | A runbook is attached to it | 10 |
| On-call | Its team has an on-call schedule, or an escalation policy is set on it | 10 |
| Recent backup | All of its data has a successful backup within 48 hours | 15 |
| Restore test | A backup of all of its data was restored or verified within 90 days | 10 |
| Resource limits | Every container has a memory limit | 5 |
| Health check | Every container has a health check | 5 |
| No critical vulnerabilities | Its images were scanned and have no open critical finding | 15 |
| No unexpected exposure | Its Servers have no open [exposure](FIREWALL.md) finding | 10 |
| Valid TLS | The certificates on its addresses verify and last at least 14 more days | 10 |
| Secrets rotated | Does not apply until WeManageIt manages the service's secrets | 5 |

Weights and times are the ones a new installation starts with. All of them can be changed.

Each check answers one of these:

- **Met** or **Not Met**.
- **Unknown**: WeManageIt could not tell, for example because an image was never scanned. It counts as not met, so a score is never better than what is known.
- **Does Not Apply**: the service has nothing the check is about, such as a service that stores no data. It is left out of the score.
- **Exempt**: someone took the service out of the check until a day. It is left out of the score.
- **Not Visible to You**: you may not read what the check reads.

Checks run every hour. **Evaluate Now** runs them at once. Changes to levels, weights and exemptions show right away, without a new evaluation.

## Score and levels

The score is the weight of the checks that are met out of the weight of those that apply, rounded down.

A level needs a score and can also require checks, whatever the score is. A service must reach every level below it too. The first three levels are placeholders:

| Level | Score | Requires |
|---|---|---|
| Bronze | 40 | Owner |
| Silver | 70 | Owner, monitoring, recent backup |
| Gold | 90 | Owner, monitoring, routed alerts, recent backup, restore test, no critical vulnerabilities |

Under **Levels and Weights** you can rename them, change what they need, and keep 1 to 10 of them. A weight of 0 turns a check off.

## The overview

**What This Score Counts** says which services and checks the average counts, what is left out and when it was evaluated, with links to the services. A service's scorecard has the same for its own score.

- **Average Score by Team and Tier**: open a number to see its services.
- **Top Gaps**: the checks that most services do not meet.
- **Slipped This Week**: services with a lower score or level than a week ago, with the checks they lost.
- **Average Score Over Time**: one point per day, for the last 90 days.

**Export** saves the scorecards as CSV, with the filters of the **Services** tab when that is open. Exports are in the audit log.

## A service's scorecard

Open a service to see **What Is Missing**, the heaviest check first, with how to fix it and a link to the place. Below it are all checks, the score over time and the exemptions.

## Exemptions

Some services do not need every check. Choose **Exempt This Service** in the menu of a check, give a reason and set when it ends, at most a year ahead. The check is then left out of the score until that time, and counts again by itself afterwards. **End** stops an exemption early. Everyone who can see the service can see who gave it and why, also after it ended.

## Custom checks

### From the inventory

A check asks about the service itself, or about what it is made of (every part, any part or no part must match). It holds up to 10 conditions, and all of them must hold. Conditions can use the kind, name, key, stage, tier, owner, project, source, description, tags and any fact of an asset, such as `image` or `state`. **Matches the pattern** takes a regular expression in RE2 syntax.

**Try It** shows what the check answers for each service before you save it.

Example: to require pinned images, ask about **What It Is Made Of**, kind `container`, **No Part Matches**, with the fact `image` that matches the pattern `:latest$`.

### From a Flow

A [Flow](FLOWS.md) can answer for all services at once. Only administrators can save such a check. The Flow runs every 24 hours (1 to 720 can be set) with the rights of the administrator who saved the check last. If that person is no longer an active administrator, the Flow does not run and the check says so.

The Flow starts with this input:

```json
{
  "check": "Change records",
  "services": [
    { "id": "…", "key": "…", "name": "Shop", "ownerId": "…", "owner": "Payments", "tier": 1, "stage": "production", "project": "" }
  ]
}
```

It must end with a result that names each service's ID:

```json
{
  "results": {
    "<service id>": true,
    "<another service id>": { "pass": false, "detail": "No change record this quarter" }
  }
}
```

A service without an answer is **Unknown**. Details are cut to 200 characters. Everyone who can see the service can read them, so do not put secrets in them.

## Rules

A rule says that the services of some tiers must reach a level. A service that does not is marked everywhere it is listed. Two more things happen only when you turn them on:

- **Raise an alert** opens a **Service below its readiness rule** alert for administrators. It resolves by itself when the service reaches the level. To get a task instead, let a [Work](WORK.md) project take in alerts of this type.
- **Block deployments** refuses to deploy, create, start or restart the stacks, to create or replace the containers, to move either to another server, and to deploy to a Swarm or a Kubernetes cluster, when such a service is made of them. It does not matter who or what started the deployment, and an approved deployment is refused too. The error names the rule and the level.

Nothing is blocked before the first evaluation. A blocked service cannot deploy an update that would fix it, either. To deploy one, exempt the service from a check, or turn the rule off.

If WeManageIt cannot tell whether a rule applies, for example because its database does not answer, the deployment is refused.

What a blocking rule covers:

| Covered | Not covered, and why |
|---|---|
| Stacks: deploy, create, start and restart (which also starts stopped containers), from the page, the API, the CLI, a webhook, a Git poll, a Flow, a Procedure, a Fleet or a [GitOps](GITOPS-AUTOMATION.md) sync | **Stop** and **Down**, which take a service away |
| Containers: create and replace, also by a GitOps sync, a plugin, an import, an automatic image update or a vulnerability fix | Starting or restarting a container that exists already: nothing new is deployed |
| Moves to another server, before anything stops | Moving a stack to another directory on the same server, and restoring a backup: they bring back what ran before |
| Work an agent does for WeManageIt: it is checked before it is sent, and agents deploy nothing by themselves | What someone runs on the server by hand |
| Docker Swarm: deploying a stack, and creating, changing or rolling back a service of a stack that belongs to the service | Scaling and restarting, and what other clients of the Swarm do |
| Kubernetes: workloads sent from the application form, YAML, a template, Helm, a GitOps deployment, an image webhook and kubectl through WeManageIt | Scaling and restarting, previews, and what other clients of the cluster do. To hold those, add an [admission policy](KUBERNETES.md#admission-policies) |
| | A Compose project that a Git repository deploys without a saved stack: the inventory has no stack to connect to the service |
| | WeManageIt's own upgrade |

**Levels and Weights** can also raise a **Service lost a readiness level** alert when a service loses a level within a week. It is off by default.

## Who can do what

| Action | Needs |
|---|---|
| Read scorecards, the overview, exemptions and exports | Seeing the service in the inventory |
| Change levels, weights, exemptions, inventory checks and rules, and evaluate now | Administrator, or the **Manage readiness** right (`readiness.manage`) |
| Save or try a check about what services are made of | The same, and seeing every Server |
| Save a check that runs a Flow | Administrator |

A scorecard holds counts and times, never the names of the monitors, images, findings or backups behind them. The state of the vulnerability and exposure checks is hidden from people who may not read those pages, or who may see only some Servers. The score is the same for everyone, so it still counts them.

AI assistants can read scorecards. They cannot change settings, checks, exemptions or rules.

Every change, evaluation on request and export is in the audit log. Readiness is not available inside a [tenant](TENANCY.md), because the service catalog belongs to the platform.

## Elsewhere

- **Flows**: [Get Readiness](flow-nodes/get-readiness.md) sends items on by a service's score or level.
- **Dashboards**: the **Readiness** widget lists the least ready services.
- **CLI**: `wmi readiness list`, `show`, `overview`, `export` and `evaluate`. See [CLI](CLI.md).
- **MCP**: `wmi_readiness_overview`, `wmi_readiness_list` and `wmi_readiness_get`. See [MCP](MCP.md).
- **API**: `/api/readiness/…`, in the [API reference](API.md).
