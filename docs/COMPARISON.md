# Comparison

What WeManageIt covers, and what it does not, for people who weigh it against the tools they run now. This page says nothing about how other tools work or what they lack: read their own documentation for that. Corrections are welcome: [Contributing](../CONTRIBUTING.md).

## What it covers

| Area | In WeManageIt | Guide for people who come from |
|---|---|---|
| Containers and Compose | [Stacks](STACKS.md), Git Stacks, [containers](CONTAINERS.md), [image updates](IMAGE-UPDATES.md), [builds](BUILDS.md), Swarm, [Kubernetes](KUBERNETES.md), [declarative configuration from Git](GITOPS.md) | [Komodo](MIGRATING-FROM-KOMODO.md), [Portainer](MIGRATING-FROM-PORTAINER.md) |
| Uptime and status pages | [Status](STATUS.md) with checks from several places and a majority, [status pages](STATUS-PAGES.md) | [Uptime Kuma](MIGRATING-FROM-UPTIME-KUMA.md) |
| Metrics, logs, traces | [Observe](OBSERVABILITY.md), [dashboards](DASHBOARDS.md) over its own and [external data sources](GRAFANA-PARITY.md#data-sources), alert rules | [Grafana](MIGRATING-FROM-GRAFANA.md) |
| Alerts to people | [Notifications](NOTIFICATIONS.md), [on-call and escalation](INCIDENTS.md) | [Novu](MIGRATING-FROM-NOVU.md) |
| Scripts and workflows | [Actions](ACTIONS.md), [Flows](FLOWS.md), [schedules](SCHEDULES.md), [apps](APPS.md), [workers](WORKERS.md) | [Windmill](MIGRATING-FROM-WINDMILL.md) |
| Issues and planning | [Work](WORK.md): boards, sprints, custom workflows and fields, service desk with SLAs | [Jira](MIGRATING-FROM-JIRA.md), [GitLab issues](MIGRATING-FROM-GITLAB.md) |
| Docs | [Docs workspace](DOCS-WORKSPACE.md) with rights, history and public sites | [Wiki.js](MIGRATING-FROM-WIKIJS.md) |
| Firewall and security | [Firewall](FIREWALL.md) of every Server, [CrowdSec](CROWDSEC.md), [vulnerabilities](VULNERABILITIES.md), [detections](DETECTIONS.md), [file integrity](FILE-INTEGRITY.md), [supply chain](SUPPLY-CHAIN.md) | |
| Errors and web analytics | [Errors](ERROR-TRACKING.md) of your applications, and [visits](WEB-ANALYTICS.md) to your websites without cookies | |
| Remote access and files | [SSH, RDP and VNC](REMOTE-ACCESS.md) in the browser with recordings, and [shared folders](FILE-SHARING.md) | |
| Team chat | [ChatOps](CHATOPS.md) in Discord, Slack, Microsoft Teams and others | |
| AI | An [assistant](AI-ASSISTANT.md) behind Approvals, [agents](AGENT-LIBRARY.md) in Flows, [MCP](MCP.md), and [local models](AI-LOCAL-MODELS.md) | |
| Customers and invoices | [Business](BUSINESS.md), with invoices handed to QuickBooks or Xero, and [Advertising](ADVERTISING.md) at Meta, Google and TikTok | |
| Backups | [Policies](BACKUP-POLICIES.md) with restore tests, built on restic | |
| Game servers | A [plugin](PLUGINS.md#pterodactyl) for a panel you run | [Pterodactyl](MIGRATING-FROM-PTERODACTYL.md) |
| Passwords of people | Not covered | [Vaultwarden](MIGRATING-FROM-VAULTWARDEN.md) |

What one tool adds is between the rows: a failed check opens an incident on the Stack behind it, the on-call person approves a fix, and the same audit log holds all of it.

## Where WeManageIt is not the right choice

- You want **one small container** for one job. Core needs PostgreSQL and Valkey, and 2 GB of memory at the least.
- You need **commercial support** with response times. Support is by the community, [as time allows](SUPPORT.md).
- You need a **large ecosystem** of ready-made plugins, panels or integrations. WeManageIt has a small catalog of its own, and no community hub.
- You want a **password manager**, a **game server panel**, or notifications **inside your own product**.
- You need a **certified** product. WeManageIt has no compliance certification of its own.
- You manage **many Windows computers** with Group Policy, Intune or Configuration Manager. WeManageIt [covers Windows 10, 11 and Server 2019 and newer](WINDOWS.md) beside your other servers, but replaces none of those.

## Cost and licence

WeManageIt is [AGPL-3.0](DISTRIBUTION.md) with every feature included. There is no paid edition.
