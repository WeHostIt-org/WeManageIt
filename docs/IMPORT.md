# Importing from Komodo, Portainer or Uptime Kuma

**Integrations → Import** brings an existing Komodo or Portainer installation into WeManageIt. It reads the source once, shows a plan of everything it found, and creates only the items you select. Existing WeManageIt resources are never changed.

Uptime Kuma is imported under **Status → Uptime Import**: see [Uptime Kuma](#uptime-kuma).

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

- Komodo's Periphery agents and Portainer agents are not compatible with WeManageIt. Enroll a WeManageIt agent on each server (**Infrastructure → Servers**), or connect its Docker engine, then map the server to it.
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
| Compose stacks | Stacks: inline files as editor stacks with their environment, Git stacks as Git Stacks (every Compose file, run directory, environment, env files, links, allowed extra arguments, ignored services, pre-pull, pre-build, destroy before deploy, webhook settings and automatic image updates; on a Server without the agent, a Git deployment of the first file), files on the server as host-file stacks | Compose stacks: stored files with their environment variables, Git stacks as Git Stacks with all their Compose files (a Git deployment on a Server without the agent) |
| Containers | Deployments, including their extra `docker run` arguments and images from builds | Standalone containers, from their inspection: ports, mounts, environment, labels, limits, capabilities, logging and more |
| Image builds | Builds on server builders, with registry, tags, build arguments and labels | — |
| Actions | Actions, with their arguments (review their scripts: Komodo's client is not available) | — |
| Procedures and schedules | Procedures with stack deploy/start/stop/down, build, repo pull and database backup steps, and their cron schedules | — |
| Alerters | Slack, Discord, ntfy and custom alerters, with alert types and resource lists | — |
| Users | Users, as disabled accounts with admin or operator roles | Users, as disabled accounts |

Imported users have a random password that nobody knows. Set a password or link single sign-on, then enable each account. Importing users needs a recent browser sign-in, like creating them.

Volume data, container writable layers and secrets the source does not return (Portainer passwords, Komodo stack secrets) are not copied. Komodo resource syncs, server templates, user groups, Swarm resources and maintenance windows, and Portainer custom templates, Edge stacks and groups, Swarm and Kubernetes stacks and identity provider settings have no equivalent and are listed in the notes. Komodo pre-deploy and post-deploy commands, Compose command wrappers, per-stack registry logins, config files edited in Komodo, build extra arguments and custom webhook secrets are not imported; each one gets a note naming the stack.

## 4. Apply

**Import N item(s)** runs an `import.apply` execution. It creates the selected items in dependency order: settings, environment tags, accounts, registries, shared values, repositories, checkouts, networks, volumes, stacks, builds, containers, Actions, Procedures, Alerters, users. Each one goes through WeManageIt's own API as you, so it is validated, encrypted and audited like a change made in the app. References resolve to what was just imported or already exists: a repository's account, a build's repository, a container's build, Procedure targets, Alerter resources.

With **Start containers and deploy stacks that were running at the source**, containers that ran are started after creation, and stacks that ran are deployed. A repository whose remote matches one already saved (the same address, written another way; see [One repository per remote](GIT.md#one-repository-per-remote)) is not added again: the plan shows it as existing, with a note, and Git Stacks that use it get the saved repository with their own branch and pinned commit. Workloads already running on the environment are adopted rather than redeployed. An adopted Git Stack keeps the directory its containers run from as its working directory, so relative bind mounts keep their data; see [Adopted Stacks](STACKS.md#adopted-stacks-and-their-working-directory). Komodo runs Stacks in `/etc/komodo/stacks` and Stacks from linked repositories in `/etc/komodo/repos`; allow the ones your Stacks use on each Server's agent with `install.sh --update-options --stack-dirs` ([Adopted Git Stacks](AGENT-SETUP.md)).

One item failing does not stop the others. Each result appears in the plan and in the execution output. An import can be applied again: imported items now show as *Already here*, and failed or new ones can be retried. Deleting an import removes its saved scan and secrets; imported resources stay.

## After importing: WeManageIt manages everything

What an import brings over is WeManageIt's from then on, whatever labels Komodo or Portainer left on the containers:

- **Imported Stacks** deploy, pull, start, stop, restart, edit, redeploy and are forgotten (with Tear Down first to remove their containers) like any other Stack, including Git Stacks whose checkout lives in Komodo's directory.
- **Their containers** belong to their Stack, so the Stack's actions apply to them, and container actions work as for a native Stack's containers.
- **Containers still labelled by Komodo, Portainer or Coolify that were not imported** are managed here too: a lone one is a standalone container (edit, duplicate, move, remove), and removal shows one warning line that the other tool may still manage it. A Compose project that is not a Stack yet can be taken over in one step with **Take Over**, from Compose Stacks › **Not Managed Yet** or from any of its containers; it is adopted where it runs, with its files and directory. See [Taking over a running project](STACKS.md#taking-over-a-running-project).

Imported Stacks keep running in the other tool's directory. To retire that directory, move them into WeManageIt's own with [Relocate Stacks](STACKS.md#relocating-a-stack).

While the other tool still runs, it can recreate containers or undo changes made in WeManageIt. Stop managing the imported Stacks and containers there once they are in WeManageIt.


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

## Uptime Kuma

**Status → Uptime Import** (administrators) brings Uptime Kuma's monitors, notifications, tags, proxies, maintenance windows and status pages into the [Status](STATUS.md) workspace. Like the imports above, it reads Kuma once, shows a plan, and changes nothing until you apply it. **Integrations → Import** links to it.

### Sources

| Source | What you need | What it reads |
|---|---|---|
| **Backup file** | Kuma 1.x's **Settings → Backup → Export** JSON | Monitors and notifications, with their secrets. Tags come from the monitors. Kuma's backup has no proxies, maintenance, status pages or history; a `proxyList` is read when the file has one (WeManageIt's export writes it). |
| **Live connection** | Kuma's address, an account's user name and password, and the 2FA code if Kuma asks for one | Everything: monitors, notifications, proxies, Docker hosts, remote browsers, tags, maintenance windows with their monitors and pages, and status pages with groups, custom CSS, footer, pinned incident and domains. Optionally heartbeat history over 1–365 days. Works with Kuma 1.x and 2.x. |
| **MariaDB** | Kuma 2.x's MariaDB host, port, database, and a user (read access is enough) | The same as the live connection, straight from Kuma's tables, in a read-only transaction. |

Kuma 2.x on its default **SQLite** database is read through the live connection. WeManageIt does not open `kuma.db` itself, and the page says so.

The live connection is the one Kuma's own web page uses. Core opens a WebSocket to `/socket.io/` (Engine.IO 4), signs in with the `login` event, and collects the lists Kuma sends after sign-in: `monitorList`, `notificationList`, `proxyList`, `dockerHostList`, `apiKeyList`, `maintenanceList`, `statusPageList` and, on 2.x, `remoteBrowserList`; tags through `getTags`, maintenance links through `getMonitorMaintenance` and `getMaintenanceStatusPage`, page settings through `getStatusPage`, and `getMonitorBeats` (monitor ID and hours) for history. Status page groups come from the page's public JSON. Every step has a time limit, so a wrong address fails within seconds.

The user name, password, 2FA code and database password are used for that read only and never stored. What Kuma returns, including its secrets, is saved encrypted with the import until you delete the import. The address is reached by Core, not your browser. When a read fails, the page says why: a wrong user name or password, a 2FA code that is needed or was not accepted, an address that does not answer like Kuma, or a database that cannot be reached.

### What maps, and what needs attention

Each item has a status:

- **New**: it will be created.
- **Already here**: a WeManageIt item has the same name, so it is skipped. Choose **Update** to replace its settings with Kuma's.
- **Needs attention**: it cannot be created as it is; the reason is shown.

Notes under an item say what changes on the way.

| Kuma | WeManageIt | Notes |
|---|---|---|
| Monitors of every type | Monitors of the same type, with every setting | Interval, retries, resend, timeout, upside down, accepted status codes, method, body and encoding, headers, redirects, TLS, IP family, cache busting, authentication (basic, NTLM, mTLS, OAuth 2 client credentials), keyword, JSON query, DNS record type, resolver and conditions, gRPC, database connection strings and queries, RADIUS, MQTT, Kafka with SASL, SNMP, RabbitMQ, SMTP, game servers, remote browsers, groups, tags with values, proxy, notifications and certificate expiry. Intervals under 20 seconds become 20, and timeouts over 80% of the interval are lowered. Secrets are sealed like any monitor's. |
| JSON query (`jsonPath`, `jsonPathOperator`) | JSONata query and operator | Kuma 1.x and 2.x both evaluate `jsonPath` with JSONata, so the expression is kept as it is. 1.x has no operator and compares for equality (`==`). |
| Push monitors | Push monitors with **Kuma's token** | Push clients keep working after changing only the host. |
| Docker hosts | Docker environments | Matched by name, or chosen under **Map before applying**. Container monitors of an unmapped host need attention. |
| Notifications | Alerters | Native kinds where they exist (Slack, Discord, Telegram, ntfy, Gotify, email, webhooks, Teams, Google Chat, Matrix, PagerDuty, Opsgenie, Pushover, Signal and the rest of [Appendix A](design/status-monitoring.md#appendix-a-notification-providers)), template presets for SMS and regional gateways, and Mattermost through its Slack-compatible webhook. Imported Alerters receive uptime alerts only and send recoveries. Kuma's **Default enabled** becomes **Tick on new uptime monitors**. |
| Apprise notifications | Apprise Alerters | Kuma ran Apprise itself; WeManageIt sends to an Apprise API server. Enter its address under **Map before applying**, and Kuma's Apprise URLs become its targets. |
| Tags, proxies | Tags, proxies | A proxy is named by its address. |
| Maintenance | Maintenance windows | Every strategy, time zone and schedule. A window on status pages covers those pages' monitors. Kuma's "same as server" time zone becomes UTC, with a note. |
| Status pages | Status pages | Slug, title, description, footer, theme, published, show tags, powered by, certificate expiry, refresh interval, the Google Analytics ID, groups with their monitors and clickable addresses, and custom CSS. The CSS is sanitized; CSS that is refused is left out with a note. Upload the logo again. |
| Pinned incident | An incident on its page | Opened as *investigating* and pinned. |
| Domains | Status page domains | Added as **pending**; each serves its page once its DNS is checked ([STATUS-PAGES.md](STATUS-PAGES.md)). |

These need attention:

- monitor types WeManageIt lacks, and Kafka with AWS IAM;
- notification providers with no destination here: add them as Apprise or template webhook Alerters by hand;
- notifications whose required settings are missing;
- status pages whose address is reserved.

Kuma's API keys are not imported; create [API keys](API-INTEGRATION.md) instead. Kuma's users and 2FA are replaced by WeManageIt accounts, MFA and roles.

### History

With **Also read heartbeat history**, a live or MariaDB read collects each monitor's beats over 1–365 days. **Import history**, when you apply, writes them to the monitors the import creates. Beats within Status's retention period become checks you can see, and all of them go into the minute, hour and day statistics, so uptime over 30 days and a year starts with Kuma's numbers. Imported beats are marked as coming from Kuma. Monitors that already existed keep their own history.

### Apply

**Apply N changes** runs an `uptime.import` execution with a line per item: created, updated, skipped, needs attention (with the reason) or failed. Items are made in dependency order: tags, proxies, Alerters, groups, monitors, maintenance, status pages, incidents, domains. Each goes through WeManageIt's API as you, so it is validated, encrypted and audited like a change made in the app. **Create monitors paused** avoids two sets of notifications while Kuma still runs.

An import can be applied again: what now exists is skipped, so nothing is created twice. Deleting an import removes what was read and its secrets; imported items stay.

### Export

**Export for Kuma** (and `GET /api/uptime/export`) writes a Kuma 1.x backup of WeManageIt's monitors, Alerters as notifications, tags, proxies and Docker hosts. Kuma imports it under **Settings → Backup**, and this page reads it back.

Secrets are **left out** unless you tick **Include secrets** (`?secrets=true`). Only administrators can export, and each export is recorded in Activity with whether secrets were included. Secrets are monitor passwords, headers, bodies and connection strings, Alerter tokens and webhook addresses, and proxy passwords. Push tokens are never included, because WeManageIt stores only their fingerprint; replace them in Kuma. Monitor types Kuma lacks (stacks, servers, Kubernetes, Swarm, Oracle, system services, PM2) and Alerter kinds with no Kuma provider are left out and listed under `wemanageit.skipped`.

### Uptime Kuma API

| Method | Path | |
|---|---|---|
| GET, POST | `/api/uptime/imports` | List imports; read Kuma: `{source: backup, file}`, `{source: live, address, username, password, token, historyDays}` or `{source: mariadb, host, port, database, username, password, tls, historyDays}` |
| GET, DELETE | `/api/uptime/imports/{id}` | The plan; delete what was read |
| PUT | `/api/uptime/imports/{id}/mapping` | `{dockerHosts: {kumaId: environmentId}, appriseUrl, version}` |
| POST | `/api/uptime/imports/{id}/apply` | `{actions: {key: action}, history, paused, version}`, where an action is create, update or skip → 202 Job |
| GET | `/api/uptime/export` | Kuma 1.x backup JSON; `?secrets=true` includes secrets |

All routes are for administrators.

### Uptime Kuma verification

Go tests map realistic fixtures written from Kuma's shapes. One is a 1.x backup with 27 monitors of 20 types and 20 notifications of 18 providers. The other is a 2.x live session with conditions, SNMP, RabbitMQ, SMTP, remote browsers, maintenance, a status page and history. The tests check every mapped field. They check that every provider maps to a registered Alerter kind and its fields, and that Alerters export and read back as the same kind.

The Socket.IO client is tested against an in-process Kuma: the Engine.IO handshake and pings, sign-in, a required and a wrong 2FA code, a wrong password, every list, tags, maintenance links, status pages and beats, and an unreachable, wrong or silent address. MariaDB is tested for its connection failures only.

The server test reads the backup, maps its Docker host and the Apprise address, and applies it. It checks monitors with their group, proxy, Alerters, tags and sealed secrets, a container monitor on the mapped environment, a push with Kuma's token, the results, a re-run that skips everything, and an update. It then reads the fake Kuma 2.x with 2FA and history and applies it paused with history. It checks beats and statistics, the status page with groups and CSS, the pending domain, the incident and the maintenance windows. Finally the export, without and with secrets, is read back as a plan in which everything already exists. Imports are for administrators only.

A live import from a real Kuma 1.x and 2.x (on SQLite and on MariaDB) is tracked by IMPORT-LIVE.
