# Importing from Komodo or Portainer

**Administration → Import** brings an existing Komodo or Portainer installation into WeManageIt. It reads the source once, shows a plan of everything it found, and creates only the items you select. Existing WeManageIt resources are never changed.

## 1. Read the source

| Source | How | What you need |
|---|---|---|
| Komodo | Its API | Komodo Core's address, and an API key and secret from **Settings → Profile → API keys**. Use an administrator's key so secret variables, Git and registry tokens and users are included. |
| Komodo | Resource TOML | Komodo's export (**Settings → Export**) or resource sync files. Files carry no tokens, Docker networks, volumes, users or running state. |
| Portainer | Its API | Portainer's address and an access token from **My account → Access tokens**, from an administrator. |

Credentials are used for that read only. What the source returns, including secrets, is saved encrypted with the import until you delete it.

The address is read by WeManageIt Core, not your browser, so it must be reachable from Core's container: `localhost` there is the container itself. When a read fails, the page shows the source's error (wrong key or secret, refused connection, TLS or DNS failure), and Core's log records it as `Import: reading …`.

Redirects are not followed, so the API key never goes anywhere else. If the address redirects, the error says where to:

- **To HTTPS:** use the `https://` address.
- **To another host:** usually the sign-in page of a proxy in front of the source, such as Cloudflare Access, Pangolin or Authentik. Let API requests through without the sign-in (for Komodo, `POST /read`; for Portainer, `/api/`), or use an address that reaches the source directly, such as its internal address.
- **To another path on the same host:** a sign-in page or a different base path; check the address.

## 2. Map servers

Each Komodo server or Portainer environment is mapped to a WeManageIt Docker environment, automatically when the names match (ignoring case). Change or clear a mapping in the **Servers** table.

- Komodo's Periphery agents and Portainer agents are not compatible with WeManageIt. Enroll a WeManageIt agent on each server (**Servers → Add server**), or connect its Docker engine, then map the server to it.
- Map a server to the environment that runs the same Docker host, and the containers, networks, volumes and Compose projects already there are found and skipped. Map it to a new host, and the missing ones are created there.
- Items on unmapped servers wait (*Map its server*). Kubernetes environments are listed but not imported.

## 3. Review the plan

Items are grouped by type, each with a status:

- **New**: will be created. Selected by default, except users and settings.
- **Already here**: a resource with the same name exists. It is skipped.
- **Map its server**: the server is not mapped yet.
- **Not supported**: WeManageIt cannot import it here; the details say why.

Notes under an item, and the source notes at the top, list what is not carried over.

## What is imported

| WeManageIt | From Komodo | From Portainer |
|---|---|---|
| Workspace name | Core title | — |
| Environment tags | Server tags | Environment tags and group |
| Git accounts | Git provider accounts, with tokens (API) | Git credentials of stacks, without passwords |
| Registries | Image registry accounts, with tokens (API) | Registries with credentials, without passwords |
| Shared values | Variables, secret ones as secrets | — |
| Git repositories | Repos, and the repositories builds use | — |
| Checkouts | Repos assigned to a server, with their clone and pull commands | — |
| Networks and volumes | Networks and named volumes outside Compose (API) | The same, through Portainer's Docker proxy |
| Compose stacks | Stacks: inline files as editor stacks with their environment, Git files as Git deployments, files on the server as host-file stacks | Compose stacks: stored files with their environment variables, Git stacks as Git deployments |
| Containers | Deployments, including their extra `docker run` arguments and images from builds | Standalone containers, from their inspection: ports, mounts, environment, labels, limits, capabilities, logging and more |
| Image builds | Builds on server builders, with registry, tags, build arguments and labels | — |
| Actions | Actions, with their arguments (review their scripts: Komodo's client is not available) | — |
| Procedures and schedules | Procedures with stack deploy/start/stop/down, build, repo pull and database backup steps, and their cron schedules | — |
| Alerters | Slack, Discord, ntfy and custom alerters, with alert types and resource lists | — |
| Users | Users, as disabled accounts with admin or operator roles | Users, as disabled accounts |

Imported users have a random password that nobody knows. Set a password or link single sign-on, then enable each account. Importing users needs a recent browser sign-in, like creating them.

Volume data, container writable layers and secrets the source does not return (Portainer passwords, Komodo stack secrets) are not copied. Komodo resource syncs, server templates, user groups, Swarm resources and maintenance windows, and Portainer custom templates, Edge stacks and groups, Swarm and Kubernetes stacks and identity provider settings have no equivalent and are listed in the notes.

## 4. Apply

**Import N item(s)** runs an `import.apply` execution. It creates the selected items in dependency order: settings, environment tags, accounts, registries, shared values, repositories, checkouts, networks, volumes, stacks, builds, containers, Actions, Procedures, Alerters, users. Each one goes through WeManageIt's own API as you, so it is validated, encrypted and audited like a change made in the app. References resolve to what was just imported or already exists: a repository's account, a build's repository, a container's build, Procedure targets, Alerter resources.

With **Start containers and deploy stacks that were running at the source**, containers that ran are started after creation, and stacks that ran are deployed. Workloads already running on the environment are adopted rather than redeployed.

One item failing does not stop the others. Each result appears in the plan and in the execution output. An import can be applied again: imported items now show as *Already here*, and failed or new ones can be retried. Deleting an import removes its saved scan and secrets; imported resources stay.

## API

| Method | Path | |
|---|---|---|
| GET, POST | `/api/imports` | List imports; read a source (`{source, address, key, secret, token, files}`) |
| GET, DELETE | `/api/imports/{id}` | The plan; delete the saved scan |
| PUT | `/api/imports/{id}/mapping` | `{servers: {name: environmentId}, version}` |
| POST | `/api/imports/{id}/apply` | `{items: [keys], deploy, version}` → 202 Job |

All routes are for administrators. `wmi import` still converts Komodo and Portainer configuration into Resource Sync TOML for GitOps (see [CLI](CLI.md#migrating-from-komodo-or-portainer)).

## Verification

Go tests read a full Komodo export and check every mapping. That covers repos with hooks, inline, Git and host-file stacks, and deployments with ports, mounts, host networking and extra arguments. It also covers builds with registries, Actions with arguments, Procedures with supported and unsupported steps and six-field cron, Alerters with types and resource lists, and the notes.

A fake Komodo API checks the key and secret headers, API errors and redirects (to HTTPS, a sign-in proxy, another path, or nowhere), tokens, users, running state, and skipping default, Compose and anonymous networks and volumes. A fake Portainer API checks environments, tags and groups, registries, users, OAuth settings, Compose and Git stacks, Swarm stacks, custom templates, and Docker proxy networks, volumes and containers. Containers are translated from their inspection into run options, and an unreachable Edge environment becomes a note.

The server test scans a fake Komodo against a TLS Docker fixture: automatic and changed mappings, statuses, default selection, version conflicts and permissions. It then applies every kind and checks what was created in PostgreSQL and on the engine, including resolved references, the schedule, disabled users, the expected failure of a container whose build never ran, kept results and re-planning, and that tokens never leave the encrypted inventory. TOML uploads and a Portainer scan are covered too.

Browser checks read a fake Komodo with a wrong and then a right secret, map and unmap the server, select items, apply them, and review the results and the import list. Live imports from real Komodo and Portainer installations are tracked by IMPORT-LIVE.
