# Comparison

What WeManageIt covers of the tools people often run side by side, and what it does not. It describes the other tools by what they are for, as of December 2026, and not every version or paid plan. Check a feature you depend on in its own documentation. Corrections are welcome: [Contributing](../CONTRIBUTING.md).

## At a glance

| Area | WeManageIt | Tools made for it |
|---|---|---|
| Containers and Compose | [Stacks](STACKS.md), Git Stacks, [containers](CONTAINERS.md), [image updates](IMAGE-UPDATES.md), [builds](BUILDS.md), Swarm, Kubernetes | Komodo, Portainer |
| Uptime and status pages | [Status](STATUS.md) with checks from several places, [status pages](STATUS-PAGES.md) | Uptime Kuma |
| Metrics, logs, traces | [Observe](OBSERVABILITY.md), [dashboards](DASHBOARDS.md), alert rules | Grafana with Prometheus, Loki and Tempo |
| Scripts and workflows | [Actions](ACTIONS.md), [Flows](FLOWS.md), [schedules](SCHEDULES.md), [apps](APPS.md) | Windmill, n8n |
| Notifications | [Routes, templates, audiences](NOTIFICATIONS.md) for operations | Novu, for notifications inside your own product |
| Issues and planning | [Work](WORK.md): boards, sprints, service desk | Jira, GitLab issues |
| Docs | [Docs workspace](DOCS-WORKSPACE.md) with public sites | Wiki.js |
| Backups | [Policies](BACKUP-POLICIES.md) with restore tests, built on restic | restic, or a backup product |
| Game servers | A [plugin](PLUGINS.md#pterodactyl) for a panel you run | Pterodactyl |
| Passwords | Not covered | Vaultwarden |

The point of one tool is what lies between the rows: a failed check opens an incident on the Stack behind it, the on-call person approves a fix, and the same audit log holds all of it. If you need one row only, the tool made for it is usually smaller and simpler.

## Containers

| | WeManageIt | Komodo | Portainer |
|---|---|---|---|
| Compose Stacks from an editor or Git | Yes | Yes | Yes |
| Agents connect outbound, no open port | Yes | Depends on the setup | Edge agents |
| Kubernetes | Yes | No | Yes |
| Docker Swarm | Yes | Yes | Yes |
| Declarative configuration from Git | [Resource syncs](GITOPS.md) | Resource syncs | Stacks from Git |
| Image builds | Yes | Yes | Basic |
| Roles and single sign-on | Included | Included | Some in the paid edition |
| Services it runs | Core, PostgreSQL, Valkey | Core, a database | One container |

## Monitoring

| | WeManageIt | Uptime Kuma | Grafana |
|---|---|---|---|
| Uptime checks | Yes | Yes | With an exporter |
| Checks from several places, with a majority | Yes | No | With an exporter |
| Status pages | Yes | Yes | No |
| Dashboards over many kinds of data source | [Most of the common ones](GRAFANA-PARITY.md#data-sources) | No | Yes, by far the most |
| Metrics and logs of servers without extra collectors | Yes, through the agent | No | No |
| On-call and escalation | Yes | No | A separate product |
| Panel plugins from a community | No | No | Yes |

## Automation

| | WeManageIt | Windmill |
|---|---|---|
| Scripts in many languages with typed inputs | [Yes](ACTIONS.md#supported-languages) | Yes, with more languages |
| Flows | Yes | Yes |
| Apps on top of scripts | Yes | Yes, with a richer builder |
| Community hub of scripts and types | No | Yes |
| Works on your servers and Stacks without wiring | Yes | No |
| Large worker fleets | Workers and groups | Its main strength |

## Work and docs

| | WeManageIt | Jira | GitLab issues | Wiki.js |
|---|---|---|---|---|
| Boards, sprints, reports | Yes | Yes | Boards | No |
| Custom workflows and fields | Yes | Yes, more of them | Limited | No |
| Service desk with SLAs | Yes | A separate product | Basic | No |
| App marketplace | Small, its own | Very large | No | Modules |
| Issues beside the code | Links to Git hosts | Links | Yes | No |
| Docs with rights and history | Yes | A separate product | A wiki | Yes |

## Where WeManageIt is not the right choice

- You want **one small container** for one job. Core needs PostgreSQL and Valkey, and 2 GB of memory at the least.
- You need **commercial support** with response times. Support is by the community, [as time allows](SUPPORT.md).
- You need a **large ecosystem** of ready-made plugins, panels or integrations.
- You want a **password manager**, a **game server panel**, or notifications **inside your own product**.
- You need a **certified** product. WeManageIt has no compliance certification of its own.
- You manage **Windows servers** as your main platform. Agents there do [backups only](AGENT-SETUP.md#platforms).

## Cost and licence

WeManageIt is [AGPL-3.0](DISTRIBUTION.md) with every feature included. There is no paid edition. The other tools have their own licences, and some have paid plans.

[Migrating](MIGRATING.md) has a guide for each of them.
