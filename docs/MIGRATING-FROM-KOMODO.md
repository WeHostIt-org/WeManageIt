# Migrating from Komodo

WeManageIt reads a Komodo installation through its API or from its TOML files, shows a plan, and creates what you select. Running Stacks are adopted where they are, without a restart. [Importing](IMPORT.md) describes every screen; this page is the order to do things in.

## What becomes what

| Komodo | WeManageIt |
|---|---|
| Server with a Periphery agent | Server with a WeManageIt [agent](AGENT-SETUP.md) |
| Stack (written in the app, from Git, or files on the server) | [Stack](STACKS.md), [Git Stack](STACKS.md) or host-file Stack |
| Deployment | [Container](CONTAINERS.md) |
| Repo | [Git repository](GIT.md) and, for one on a server, a [checkout](CHECKOUTS.md) |
| Build and server Builder | [Image build](BUILDS.md) |
| Procedure and its schedule | [Procedure](PROCEDURES.md) and [schedule](SCHEDULES.md) |
| Action | [Action](ACTIONS.md); its code must be changed, see below |
| Alerter | [Alerter](ALERTS.md) |
| Variables and secrets | [Shared values](SHARED-CONFIGURATION.md) |
| Resource Sync | [Resource sync](GITOPS.md), written again: `wmi import komodo` [converts the TOML](CLI.md#migrating-from-komodo-or-portainer) |
| Users | Disabled accounts, which you enable after setting a password or single sign-on |

## Steps

1. Make an API key and secret for an administrator in Komodo, among the API keys of your profile there.
2. Install the WeManageIt agent on each server. It runs beside Periphery. Allow the directories Komodo keeps its Stacks in with `--stack-dirs /etc/komodo/stacks,/etc/komodo/repos`.
3. Open **Integrations → Import**, read the source and map each Komodo server to its Server here.
4. Review the plan. Notes under an item say what is left out. Import.
5. Open a few Stacks and check that they show as running and unchanged.
6. In Komodo, turn off polling, automatic updates and schedules for what you moved. Then stop Periphery on each server.
7. When you are ready, move the Stacks out of Komodo's directories with [Relocate Stacks](STACKS.md#relocating-a-stack).

## What you gain

Backups with restore tests, uptime monitors and status pages, metrics and logs, vulnerability scans, approvals, on-call, a work tracker and docs, in one place with the same accounts and rights.

## What is different

- **One agent, outbound.** WeManageIt's agent connects to Core, so no port is open on the servers. Core does not connect to Periphery.
- **Actions.** Komodo's client library does not exist here. An Action calls WeManageIt's own [API](API-INTEGRATION.md), so review each script.
- **The database.** WeManageIt keeps its data in PostgreSQL. Nothing of Komodo's database is copied.

## What does not come over

Resource syncs, server templates, user groups and their rights, Swarm resources, maintenance windows, pre-deploy and post-deploy commands, Compose command wrappers, per-stack registry logins, extra build arguments and custom webhook secrets. The plan names each one it met. Execution history and logs stay in Komodo.
