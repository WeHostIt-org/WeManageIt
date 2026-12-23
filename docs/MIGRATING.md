# Migrating to WeManageIt

Moving from another tool goes the same way each time: run both side by side, bring over what can be imported, check it, and only then turn the old tool off. Nothing on this page needs an outage of what you run.

## Guides

| Coming from | How it comes over | Guide |
|---|---|---|
| Komodo | Importer: reads its API or its TOML files | [Migrating from Komodo](MIGRATING-FROM-KOMODO.md) |
| Portainer | Importer: reads its API | [Migrating from Portainer](MIGRATING-FROM-PORTAINER.md) |
| Uptime Kuma | Importer: backup file, live connection or MariaDB, with history | [Migrating from Uptime Kuma](MIGRATING-FROM-UPTIME-KUMA.md) |
| Windmill | Importers for scripts and Flows; the rest by hand | [Migrating from Windmill](MIGRATING-FROM-WINDMILL.md) |
| Grafana | Migration of dashboards, contact points and policies, and an importer for alert rules; data sources by hand | [Migrating from Grafana](MIGRATING-FROM-GRAFANA.md) |
| Novu | By hand | [Migrating from Novu](MIGRATING-FROM-NOVU.md) |
| Wiki.js | Importer: API, Git or archive | [Migrating from Wiki.js](MIGRATING-FROM-WIKIJS.md) |
| Jira | Importer: API, CSV or a backup | [Migrating from Jira](MIGRATING-FROM-JIRA.md) |
| GitLab issues | Importer: API | [Migrating from GitLab issues](MIGRATING-FROM-GITLAB.md) |
| Pterodactyl | Nothing moves: a plugin works with your panel | [Using Pterodactyl with WeManageIt](MIGRATING-FROM-PTERODACTYL.md) |
| Vaultwarden | Nothing moves: WeManageIt is not a password manager | [Keeping Vaultwarden beside WeManageIt](MIGRATING-FROM-VAULTWARDEN.md) |

[Comparison](COMPARISON.md) sets the tools side by side, with what WeManageIt does not do.

## The general plan

1. **[Install](INSTALL.md) WeManageIt** beside the old tool, on another port or host. Look around with [sample data](SAMPLE-DATA.md) first if you like.
2. **Connect your servers.** An [agent](AGENT-SETUP.md) can run next to the old tool's agent.
3. **Import** and read the plan before you apply it. Every importer shows what it leaves out.
4. **Check** a few things you know well: a Stack, a monitor, a dashboard.
5. **Stop the old tool from changing things**, so two tools do not manage the same containers or send the same alert twice.
6. **Keep a backup of the old tool** until you have not needed it for a few weeks.

An import never changes the tool it reads from.
