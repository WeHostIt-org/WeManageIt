# Proxmox Backup Server

Proxmox Backup Server (PBS) is built into WeManageIt again, as part of the Proxmox area. Open it from **Backup & Recovery → Proxmox Backup Server**, or from **Backup Servers** on **Infrastructure → Proxmox**. It replaces the official Proxmox Backup Server plugin (`wemanageit.pbs`), which is retired: everything the plugin did is here, its connections are carried over under the same IDs, and its Flows, triggers, alerts and webhook address keep working.

PBS stays authoritative for its datastores, retention (prune jobs), verification and garbage collection; WeManageIt never translates them into restic options. Proxmox VE's own backups (vzdump), to PBS storage or any other, are on the cluster's **Backups** tab, described in [PROXMOX.md](PROXMOX.md).

The page is in the full app and in the WeRecoverIt edition.

## Adding a backup server

**Add Backup Server** asks for:

- **Name**, how WeManageIt shows it.
- **Address**, the server's HTTPS address with its port and no path, such as `https://pbs.example.org:8007`.
- **API Token ID** and **Token Secret**. Make the token in PBS under **Configuration → Access Control → API Token**. Give it the **Audit** role on `/` to read, and **DatastoreAdmin** on `/datastore` (or **Admin** on `/`) where WeManageIt may change things. The secret is kept encrypted and never shown again.
- **Certificate Fingerprint**, for a self-signed certificate: the SHA-256 fingerprint from PBS's Dashboard (**Show Fingerprint**). Then only that certificate is trusted.
- **Proxmox Cluster**, optional: the cluster that backs up to this server. The cluster's guests then show which backup groups protect them.
- **Cluster Datastore** and **Cluster Namespace**, with a cluster: where the cluster's backups are. Only groups there, and only of the cluster's own guests (`vm/<id>` for a virtual machine, `ct/<id>` for a container), count as protecting them. Empty reads every datastore.
- **Reach Through**, optional: a Server whose agent reaches PBS when Core cannot, and that you may run things on. A pinned fingerprint cannot be checked through an agent, so the two are refused together: give PBS a certificate the agent's system trusts.
- **Allow Changes**, off by default. Off, WeManageIt only reads.

Changing the address, the Server it is reached through or the fingerprint drops the saved token secret: enter it again, so a token is never sent somewhere it was not entered for. Those changes, and turning **Allow Changes** on, need a recent sign-in and are recorded in Activity with the old and new values. Changing a server's settings needs an administrator: permissions and rights never raise someone to it. The same holds for a Proxmox VE cluster's address and fingerprint.

**Test Connection** reads the version and the datastores the token may see, and says when the token lacks the Audit role.

Every connection to the server passes WeManageIt's outbound address guard: an address you typed may be on a private network, a cloud metadata address never. Each server keeps one set of connections, closed when its address or fingerprint changes or it is removed. Answers are read up to a fixed size and shown as plain text.

## What the page shows

- **Overview**: health, version, each datastore's space and PBS's forecast of when it is full, failing jobs and the tasks that failed in the last day, and the subscription.
- **Datastores**: state, space, garbage collection; start garbage collection, verify, prune with a dry run, and maintenance mode.
- **Snapshots**: every snapshot with its verification, protection and encryption; verify, protect, remove protection and forget.
- **Jobs**: verify, prune and sync jobs and garbage collection schedules, with their last result and next run; run now, pause, resume and remove.
- **Tasks** and their logs; stop a running task.
- **Remotes** and **traffic control**, and **Tape** drives, media and backup jobs.
- **Access**: users, API tokens and permissions; enable, disable and remove. WeManageIt refuses to disable or remove its own token, or the user it belongs to.
- **Notifications**: targets and matchers; send a test, remove.
- **Server**: status, certificates, services, updates, disks and SMART reports, the subscription, and the system report.
- **Events**: what the health poll and the notifications webhook reported, and what each did.
- **API Console**: a call to any PBS API path with the server's token. A change (anything but GET) asks you to type the method and path, such as `POST /admin/datastore/store1/gc`, and the console never changes the token WeManageIt uses or its user.

Everything else the plugin offered (namespaces, groups, notes, owners, file browsing and downloads up to 5 MiB, creating and changing jobs, remotes, rules, users, tokens and notification targets, removable datastores, certificates and the subscription key) is an operation of `POST /api/proxmox-pbs/<server ID>/call/<operation>`; `GET /api/proxmox-pbs-handlers` lists them all.

## Changes and safety

- A server only reads until **Allow Changes** is on in its settings; then the token's own roles still limit what it may do.
- Changes that remove something (forget a snapshot or group, prune for real, delete a namespace, job, remote, rule, user, token, permission, target or matcher, power off or reboot) ask you to type what they remove, with the datastore and namespace it is in: `vm/100/2026-10-11T02:00:00Z in store1/team`, or for a whole datastore or namespace `store1/team`.
- A prune's dry run changes nothing, so it is a read: it needs neither Allow Changes nor the Change Calendar, and is still recorded in Activity.
- Downloads (an archive, a file from a snapshot, a task's log, the system report) are recorded in Activity with the datastore, snapshot, path and size, never what they hold.
- Adding remotes, users, tokens and notification targets, changing permissions and passwords, setting the subscription key, power, and changes through the API Console need a recent sign-in.
- Every change passes the [Change Calendar](CHANGE-CALENDAR.md) as `proxmox.pbs.<operation>` and is recorded in Activity under the same name, with the inputs it had (secrets and notification target addresses left out). These kinds are in the same change class as the plugin's `plugin.wemanageit.pbs.<operation>`, so freezes and overrides written for the plugin still hold.
- Plugins can never be granted the backup server routes below `/api/proxmox-pbs/` or the carry-over.
- Only administrators use the page. A tenant never sees backup servers: they are shared infrastructure.
- The WeRecoverIt edition has the page and its API, with the clusters' vzdump backups; its contract, API key scopes and CLI name them, and the cluster inventory poll runs there too.

## Alerts and events

Every five minutes WeManageIt reads each server's jobs, the backups clients sent since the last read (500 at a time, as many pages as there are), each datastore's space and state, and the certificate. The next read starts where this one ended only when every part of it was read; after a failure it reads the same time again, and an event already seen is not reported twice. The same read keeps the groups a linked cluster's guests are in, so the cluster's Guests tab reads no backup server. Each condition raises one alert and resolves it when it clears:

| Event | Alert | When |
| --- | --- | --- |
| `jobFailed` | Warning | A verify, prune, sync or garbage collection job's last run failed. |
| `backupFailed` | Warning | A client's backup to PBS failed; the next good one resolves it. |
| `datastoreSpace` | Warning | A datastore is 85% full or more; reported again every 5% as it fills. |
| `datastoreUnavailable` | Critical | A datastore reports an error, or a removable one is not mounted. |
| `certificateExpiring` | Warning | PBS's certificate expires within three weeks. |
| `notificationError` | Warning | PBS sent an error notification to the webhook. |
| `notification` | None | PBS sent any other notification. |

The events and alerts keep the plugin's names (`plugin:wemanageit.pbs:<event>`), so silences, incident rules, **Plugin event** triggers and Flows made for the plugin keep matching. Their section is **Backup & Recovery → Proxmox Backup Server**. Each event is recorded once, and kept for 30 days.

### Notifications webhook

PBS 3.3 and later send notifications to a webhook. On the **Events** tab, **Make Secret** shows a secret once with the address and body to use. In PBS add **Configuration → Notifications → Add → Webhook** with method POST, that address, the header `Authorization: Bearer {{ secrets.token }}` and the secret `token`, and the body shown, then add a matcher that sends the events you want to it. A request without the secret is refused and counted. The bearer word may be in any case. At most 16 notifications are taken at once; more are answered 429, and PBS sends them again.

## Flow steps

Flows keep the plugin's steps, now answered by Core:

- **Run a PBS job** (`plugin:wemanageit.pbs:run-job`): a verify, prune or sync job now, optionally waiting up to 100 seconds.
- **Collect garbage on a PBS datastore** (`garbage-collection`) and **Verify a PBS datastore** (`verify`).
- **Read a PBS datastore's space** (`datastore-usage`): used, free and total bytes and the used percentage.

The step's connection is the backup server's name or ID. Steps that change something need the server's Allow changes, run as the administrator running the Flow and pass the Change Calendar.

## Moving from the plugin

When Core starts, it carries over:

1. **Every connection of the Proxmox Backup Server plugin**, under the same ID, with its address, token, secret, fingerprint, Allow changes, agent, webhook secret and the events it had already seen, so nothing alerts twice.
2. **Every server saved before the plugin**, from the earlier built-in page (the `pbs_servers` table), under the same ID and read-only.

A name already in use gets a number. Nothing of the plugin or the old table is deleted, and running it again leaves carried servers as they are. The start-up carry-over runs once for the installation, and a server carried over once is never carried over again: remove it and it stays removed. The page shows anything still waiting, with **Carry Over Now**; `GET /api/proxmox-pbs-migration` reports the same and `POST` runs it.

While the plugin is installed it keeps working as before, and WeManageIt does not poll the servers itself, so nothing is reported twice. When the page says everything is built in, uninstall the plugin under **Integrations → Marketplace**. The official catalog has retired the plugin (**Retired: Built into Core**): the Marketplace lists it only while it is installed and offers no **Install**, and its last version (1.1.0) stays available, so an installation keeps updating and uninstalling as before. WeManageIt 1.35 and earlier, which read the catalog's frozen channel, still offer it. The plugin's webhook address (`/hooks/plugin-events/wemanageit.pbs/notifications/<connection>`) keeps working afterwards, so PBS servers sending to it need no change.

Scripts, Schedules and Actions that call the plugin's route, `POST /api/plugins/wemanageit.pbs/call/<handler>` with `{"connection": "<server ID or name>", "args": {…}}`, keep working once the plugin is removed: Core answers with the built-in operation of the same name, under the same rules (administrators only, Allow changes, a recent sign-in, the Change Calendar, and `confirmed` holding the typed confirmation where one is asked for). An API key with scopes needs the scope of the built-in route as well as the plugins' one. New scripts use `POST /api/proxmox-pbs/<server ID>/call/<handler>` with `{"args": {…}, "confirm": "…"}`; the server ID is the old connection's ID.

## AI Clients

The Proxmox Backup Server page is a page of the [AI permission tree](AI.md). AI clients and the assistant never add, change, test or remove a backup server, set its webhook secret or move servers from the plugin: those calls carry the server's token and are for people ([MCP](MCP.md)).

## Verification

`TestProxmoxBackupServer` in `internal/server` runs against a simulated PBS: adding, reading, refusing changes until Allow changes and destructive ones until confirmed, the health poll's alerts (once), the notifications webhook, carrying over the plugin's connections and the earlier servers, the plugin's Flow step, event and webhook address after the plugin is removed, and the guests a backup server protects. The security review's fixes are covered there and in `internal/modules/proxmox/pbsreview_test.go`: typed confirmations, the console's guard, dry runs as reads, masked target addresses, download records, one transport per server, the poll cursor, the bearer word and key scopes on the old route. The web model is covered by `web/src/modules/proxmox/pbs/model.test.ts`.
