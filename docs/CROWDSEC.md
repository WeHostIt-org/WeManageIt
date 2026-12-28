# CrowdSec and Intrusion Protection

[CrowdSec](https://www.crowdsec.net/) detects attacks in logs and decides what to block; bouncers enforce its
decisions. WeManageIt reads CrowdSec on your agent-managed Servers and on CrowdSec Local APIs you connect, shows
decisions, alerts, bouncers, machines, hub items and allowlists, bans and unbans addresses, and raises alerts.

- **Security & Access → CrowdSec** is the fleet view: Servers and Local APIs, active decisions, alerts, bouncers and
  requests.
- **Security & Access → Intrusion Protection** shows what Fail2ban and CrowdSec block together, and the Never Ban list
  they share.
- Each agent-managed Server has a **CrowdSec** tab.

WeManageIt does not install CrowdSec. Besides reading, it makes only the changes described below, each audited. It
changes CrowdSec's hub items and configuration only through a plan you review first (see
[Hub and configuration](#hub-and-configuration)). Apart from restoring a backup you chose, it never edits profiles,
notification settings or credential files.

## How CrowdSec is read

**On a Server.** The agent runs fixed, read-only `cscli` commands (`decisions list`, `alerts list`, `bouncers list`,
`machines list`, `hub list`, `allowlists list` and `metrics`), either on the host (agent started with `-host-root`) or in
the first running container whose image name contains `crowdsec`. Bouncers, machines and allowlists are only listed
where the Local API runs. In the full edition the Server needs **host management** turned on; WeSecureIt reads every
agent-managed Server.

**Through a CrowdSec connection.** **Add Connection** on the CrowdSec page (administrators) connects a Local API by its
address, with one of:

| Credential | Reads | Can Ban and Unban |
|---|---|---|
| Bouncer API key (`cscli bouncers add`) | Active decisions | No |
| Machine login (`cscli machines add`) | Active decisions and alerts | Yes |

WeManageIt reaches the Local API directly, through the same outbound guard as other connections (cloud metadata
addresses are always refused), or through a chosen Server's agent when the Local API is on a private network. The
credential is sealed, is never shown again, and never appears in the audit trail, logs or alerts; leave it empty when
editing to keep it. Changing the address or the login needs the credential again.

Servers and connections are read every 5 minutes by default (a Server without CrowdSec once an hour). **Refresh**
reads one at once. When CrowdSec stops answering, what was last read stays shown, with when that was.

## What you see

- **Decisions**: the value (address or range), remedy (ban, captcha or throttle), scenario, origin, country and when it
  ends. Origins are shown in words: **Detected here**, **Manual**, **Community blocklist**, **Blocklist** and others.
  Search by address, range or scenario; searching a range also finds decisions inside it.
- **Alerts** of the last 24 hours: scenario, source address, country, network and how many events and decisions.
- **Bouncers, Machines and Hub**: each bouncer and when it last pulled decisions (**Not pulling** after an hour), each
  machine and its last heartbeat, and installed hub items with **Update available** or **Changed locally**.
- **Allowlists**: their entries, comments and expiry.
- **History**: decisions added and ended, and bans and unbans made from WeManageIt with who asked. Community
  blocklists, which come and go in thousands, are left out.
- The fleet page adds top scenarios and countries, decisions by origin and new decisions per day over 7 days.

## Ban and Unban

**Ban Address** adds a decision on one address or a range (at most a /8 for IPv4 or a /16 for IPv6) for a duration (4
hours by default; `30m`, `4h` or `7d`), as a ban, captcha or throttle, with an optional reason. On the fleet page you
choose the Servers and machine connections. **Unban** deletes the decisions on a value; from the fleet page it reaches
every Server and connection holding one.

Every Ban and Unban:

- needs the **Block and Unblock Addresses** right (`intrusion.block`). Administrators hold it; give it to operators in
  [Permissions](PERMISSIONS.md). Operators also need to be able to run things on the Server;
- asks you to confirm, naming the address and where;
- **refuses protected addresses**: the Never Ban list, WeManageIt's own addresses (its public address and the
  addresses of the machine it runs on) and your own address, and any range holding one of them;
- waits for an approval in [Approvals](APPROVALS.md) when the CrowdSec settings ask for one;
- asks you to confirm who you are when it reaches several places at once (a setting);
- is refused while the same request is still waiting or running;
- is kept as a request and audited, with each place's result.

Through a Local API, a ban is sent as CrowdSec's own manual decisions are (an alert carrying the decision, origin
`cscli`).

A Flow can ban too, after an Approval, with the same right, protection and audit:
[CrowdSec: Ban Address](flow-nodes/crowdsec-ban-address.md), for example to answer an alert that names an attacker.
Someone who may ban addresses can let it ban
[without an Approval](flow-nodes/crowdsec-ban-address.md#ban-without-an-approval) within limits. The approval policy
below still applies to those bans.

## Reviewed changes

On a Server's CrowdSec tab, administrators can ask for:

- **Allow Address** and **Stop Allowing**: add or remove an address or range on an allowlist, with a comment and an
  optional expiry;
- **Update Hub**: update the hub index and upgrade installed items, one by one. The [Change Calendar](CHANGE-CALENDAR.md) is
  asked first, as an **Updates** change;
- **Remove** a bouncer or a machine.

Each is confirmed by typing what it changes and waits for an approval unless the settings turn reviews off.

**Allow Address** needs a comment, kept with the entry. A range of a /16 or wider (a /32 or wider for IPv6) is broad:
CrowdSec never acts on any address in it, so you tick **Allow the Broad Range** as well. An IPv4 range written in IPv6
form (`::ffff:10.0.0.0/104`) counts as the IPv4 range; give IPv4 ranges in IPv4 form.

While hub items are held (see below), **Update Hub** leaves out each held item and every collection that includes one,
and upgrades the rest; the request says what it left out.

**Add Bouncer** registers a bouncer with the Server's Local API after you confirm who you are, and shows its API key
once. WeManageIt keeps no copy.

## Hub and configuration

Administrators find **Hub and Configuration** on every Server's CrowdSec tab where CrowdSec runs; there is no switch
per Server. Every change there is a **plan**: WeManageIt works out what would change, you review it, and you apply it
after confirming who you are with a recent sign-in in the browser. Only administrators in their own right, in a browser
session, read the configuration, apply plans, register machines or hold items: API keys, AI assistants and roles raised
through delegation cannot.

### Hub

The **Hub** view lists collections, parsers, scenarios, postoverflows, contexts and AppSec configurations and rules:
installed or the whole catalog, with versions, **Update available** and **Changed locally**. Choose **Install**,
**Upgrade** or **Remove** on items (up to 50), optionally **Refresh the Hub Index First**, then **Review Plan**. The
plan shows:

- each item and what `cscli` installs or removes with it (a collection's parsers and scenarios);
- the effect on detection, such as scenarios that stop or start detecting;
- items changed locally that the plan overwrites, including a collection's parsers and scenarios: apply only after
  ticking **Overwrite Local Changes**. Only the items named there are forced; nothing else is;
- warnings, such as removing the last parser of a log type.

**Hold** keeps an item out of upgrades made from WeManageIt and out of the hub update alert for 30 days by default
(**Hold Hub Items For** in the settings); **Renew Hold** starts the time again and **Let Go** ends the hold. A plan that
would upgrade a held item through a collection is refused. While a held item has an update, an information alert says
so, so a hold is not forgotten. Holds do not stop CrowdSec's own automatic upgrades if you run them.

### Configuration

The **Configuration** view reads CrowdSec live and keeps nothing:

- **Findings**: remediation that cannot work (a profile gives captcha decisions but no bouncer can show a captcha),
  AppSec listening without a bouncer that sends it requests, AppSec rules without an AppSec acquisition, and a Local or
  online API that cannot be reached. Findings are reported, never acted on.
- **Connectivity**: whether CrowdSec runs and reaches its Local API and the online API, and the AppSec listener.
- **Remediation**: each bouncer's type, whether it can show a captcha, and when it last pulled decisions.
- **Configuration Files**: `config.yaml` is not shown; `profiles.yaml`, acquisition, notification, whitelist,
  simulation and context files are shown read-only with every secret masked: comments are left out, anchors and
  aliases resolved first, and any value that is an address with a user, path or query, a database connection string or
  a header with a token is masked whatever its key. Notification files show their keys only. Credential files are never
  read out, and their fingerprints stay in WeManageIt.

**Add Log Source** writes an acquisition file WeManageIt owns, `acquis.d/wmi-<name>.yaml`, from a template: log files
below `/var/log`, a systemd journal unit, or container logs, with the log type parsers pick them by. **Remove Log
Source** removes one. Other acquisition files are never touched. Each is a plan with the file's diff.

**Add Notification** writes a notification WeManageIt owns, `notifications/wmi-<name>.yaml`: an **HTTP Webhook** (a JSON
`POST` of the alerts) or a **Slack Webhook**. The webhook address, and for HTTP an optional Authorization header, come
from secret [Shared Values](SHARED-CONFIGURATION.md) you name. Only the secrets an administrator turned on under
**Notification Shared Values** in the CrowdSec settings (**May Be Used By CrowdSec Notifications**) can be named; a
visible variable or any other secret is refused. The plan, its approval and the audit trail name each Shared Value with
its role (webhook address, Authorization header), and the plan shows the file with those values masked. The values are
the ones they held when the plan was made: if one changes, or stops being a secret, before the plan runs, the run is
refused and nothing is written. They are read only when the plan runs, straight into the file on the Server, always
root's and readable by root only, whatever the file had before: they are never part of the plan, its request, the audit
trail or a job log. A `wmi-` file WeManageIt did not write is neither overwritten nor removed. The address must be an
`https` URL with no user name or password in it, and not a loopback, link-local or cloud metadata address. CrowdSec sends alerts through the notification once a profile in
`profiles.yaml` names `wmi-<name>` under `notifications`; WeManageIt does not change profiles. **Remove Notification**
removes one of WeManageIt's notifications; take it out of `profiles.yaml` first, or CrowdSec's configuration test
fails and nothing changes. Editing other files by hand is not part of WeManageIt.

### Applying a plan

A plan is bound to what you reviewed: its own hash and a hash of CrowdSec's state (hub items and managed files) when it
was made. When applying:

1. the plan must be the one you reviewed (its hash is worked out again from what is stored), not applied before and
   not expired (4 hours by default, **Plans Can Be Applied For** in the settings);
2. you type the Server's name and confirm who you are;
3. the [Change Calendar](CHANGE-CALENDAR.md) is asked: plans that only upgrade hub items are **Updates**
   (`crowdsec.hub.upgrade`), plans that install or remove hub items and log sources are **Other**
   (`crowdsec.hub.change`, `crowdsec.config.change`) and restores are **Restores** (`crowdsec.restore`);
4. WeManageIt reads CrowdSec again. When anything changed since the plan was made, the plan is **stale** and you make
   a new one;
5. when **A Second Administrator Approves Every Plan** is on in the settings (off by default), the plan waits in
   [Approvals](APPROVALS.md) for another administrator. Approving needs a recent sign-in in the browser; API keys, AI
   assistants and roles raised through delegation cannot approve. When the approval comes, the plan's expiry and the
   Change Calendar are checked again before it runs.

One plan runs on a Server at a time. A plan waiting for approval holds that place until it expires; **Cancel Plan** in
the requests (by whoever asked for it, or an administrator) or **Cancel** in the plan ends it at once. CrowdSec is
always pinned: a plan made for CrowdSec on the host does not run against a container, and the reverse.

On the Server the agent then backs CrowdSec up (sealed in WeManageIt), checks the state once more, keeps a copy of
every hub item an upgrade or removal replaces, makes the changes, runs CrowdSec's own configuration test
(`crowdsec -t`) and only then reloads CrowdSec. It waits for CrowdSec's log to confirm the reload before checking its
health. When the test fails, CrowdSec is not reloaded; when it does not come back healthy (running, Local API
answering), the previous files are put back with their mode and owner, installed items removed, removed items installed
again and upgraded items put back from the copy kept, and CrowdSec is reloaded as it was. The request shows each step
and what was put back.

The agent keeps a journal of a change while it runs, readable by root only. When a change is cut short (the task was
cancelled, or the agent stopped), the agent puts everything back and starts CrowdSec again: at once when the task is
cancelled, and otherwise before the next CrowdSec task on that Server, which then says what it put back. Until the
agent has said so, no new plan runs on that Server.

### Backups

**Backups** lists sealed backups of a Server's CrowdSec, taken on a schedule (every 24 hours by default, 14 kept), on
demand with **Back Up Now**, and before every plan. By default a backup holds the configuration files, the installed
hub items, the decisions, allowlists and the names of bouncers and machines, and the Local API database (SQLite, up to
48 MiB). To copy the database consistently, CrowdSec is stopped for a few seconds and started again; the backup says
for how long. A Local API that keeps its data in PostgreSQL is dumped with `pg_dump` (custom format, up to 48 MiB)
while CrowdSec keeps running, when CrowdSec runs on the host and the host has `pg_dump`; otherwise the backup says the
database was left out. The connection comes from CrowdSec's `config.yaml`, each value checked, and the password is
passed to `pg_dump` in its environment, never on its command line, in a log or in the backup's notes. It is encrypted in WeManageIt's vault, bound to the Server, the tenant and the CrowdSec it was taken from
(the host, or its container): it can only be restored there, and its contents, the database and credentials are never
shown, logged or returned. Backups taken before changes are kept for 30 days, at most 20 per Server by default.

Scheduled backups run apart from reading CrowdSec, a few at a time, the Servers longest without a try first. A Server
whose backup failed is tried again an hour later; after 3 failures in a row (**Alert After Failed Backups in a Row**)
the **CrowdSec backup failed** alert opens. A Server whose agent is too old to back CrowdSec up is reported once and
left out until its agent is upgraded.

**Restore** makes a plan comparing the backup with CrowdSec now: each file added, changed or kept (credential files
named only), and hub items the backup had that are missing. **Also Restore the Local API Database** stops CrowdSec
while the database is replaced (its old `-wal` and `-shm` files removed with it); decisions and registrations made since
the backup are lost. A PostgreSQL dump is restored with `pg_restore` in one transaction, with CrowdSec stopped, after
a dump of the database as it is now is kept in the change's journal; when the restore fails, or CrowdSec does not come
back, that dump is put back. It needs `pg_dump` and `pg_restore` on the host, and is refused on a Local API that keeps
its data in SQLite (and the reverse). The plan names the PostgreSQL database it writes into (user, host, port and
database from the backup's `config.yaml`, never the password), and the restore is refused when `config.yaml` points
elsewhere when it runs. It is also refused when CrowdSec's database role is a PostgreSQL superuser, or when `psql` is
not there to check: **Restore Even If the Database Role Is a Superuser** makes a new plan that says so. The programs are
run by their full path on the host, with no home directory: root's `~/.pgpass` and client certificates are not used,
only the TLS files CrowdSec's `config.yaml` names (`sslcert`, `sslkey`, `sslrootcert`). Bouncers and machines removed since the backup would come back with their old keys: the plan
names them, and **Remove Them Again** makes the plan remove them right after the restore. Decisions and allowlists in
the backup are kept for reference and not restored one by one.

A backup of another CrowdSec (another container, or the host when CrowdSec now runs in a container) restores the
configuration files only: credentials, the main configuration and the database are not restored.

**Copy Backups To** in the settings copies every scheduled and on-demand backup to an S3
[Backup Repository](BACKUPS.md), with the repository's own keys, under `crowdsec-backups/<tenant>/<server>/` below its
prefix. The copy is the backup as WeManageIt keeps it, still sealed: the bucket alone cannot open it, and WeManageIt
opens it only for the Server, tenant and CrowdSec it came from. Each backup shows whether it was copied, or why not; a
failed copy leaves the backup in WeManageIt as it is. Backups past **Keep Backups per Server** that have a copy keep
only the copy, up to **Copies Kept per Server Past Keep Backups** (90 by default), and **Restore** reads it back from
the repository. The local backup goes only after its copy was read back and matches it exactly. Once a day each copy is
looked for in the repository; a copy that is gone is marked **missing** and opens the **CrowdSec backup failed** alert.
WeManageIt does not delete objects from the bucket: set the repository's own lifecycle rules for that, and keep objects
longer than the copies are kept here, or restores of older backups fail.
Backups taken before changes are not copied.

### Registrations

**Registrations** lists the bouncers and machines the Server's Local API had in the last 90 days, those it no longer
has first. After the Local API loses its database, **Register Again** registers a missing machine or bouncer and shows
its new credentials once; give them to the bouncer or machine. WeManageIt keeps no copy.

To hand the credentials over without anyone seeing them, fill in **Save to Shared Value**: the new key (or the
machine's credentials file) goes straight into that secret [Shared Value](SHARED-CONFIGURATION.md), sealed, and is not shown.
An existing Shared Value is replaced only with **Replace It If It Exists**. Then redeploy the stack or deployment that
binds it (for a bouncer in a container, its API key variable; for an agent, its credentials file) and check its
**Last Seen** here. This needs a recent sign-in in the browser; API keys and AI assistants cannot do it. If saving
fails, the credentials are shown once instead, so they are never lost. Only the Shared Value's name is audited.

## Intrusion Protection

**Intrusion Protection** lists every address or range Fail2ban or CrowdSec blocks on the Servers you can read,
blocked by both first, with where and why. Community blocklists are left out. **Unban in CrowdSec** lifts CrowdSec's
decisions; use the Fail2ban page to lift Fail2ban bans.

The **Never Ban** list is shared by Fail2ban and CrowdSec. Administrators edit it here or in the Fail2ban settings.
WeSecureIt has no Fail2ban, so this page shows CrowdSec only.

## Alerts

Delivered through your [Alerters](ALERTS.md)' rules, each open until it clears:

| Alert | Level | Clears when |
|---|---|---|
| **CrowdSec decision spike**: at least 20 new decisions in 15 minutes and 5 times the usual (community blocklists left out) | Warning, critical at four times the threshold | An hour without a spike |
| **CrowdSec banned a protected address** | Critical | No protected address is banned |
| **CrowdSec Local API unreachable** | Warning | The Local API answers |
| **CrowdSec bouncer not pulling** | Warning | Every bouncer pulls |
| **CrowdSec machine heartbeat stopped** | Warning | Every machine sends its heartbeat |
| **CrowdSec hub updates available** | Info | The hub is up to date |
| **CrowdSec stopped answering** | Warning | CrowdSec answers again |
| **CrowdSec held items have updates** | Info | No held item has an update |
| **CrowdSec backup failed**: scheduled backups failed several times in a row, the agent is too old, or a copy is missing from its Backup Repository | Warning | A backup succeeds |

## Privacy

Addresses are personal data. History, alerts and finished requests keep full addresses for 30 days; after that they
keep only the network (a /24 for IPv4, a /48 for IPv6), marked **network only**. Active decisions keep their full value
while CrowdSec holds them, so they can be lifted. History is removed after 90 days by default.

## Settings

**CrowdSec Settings** (administrators): how often to read, how long to keep history, the decision spike thresholds,
when bouncers and machines count as stale, hub update alerts, which requests need an approval and whether the asker may
approve, whether changes are reviewed, and whether acting in several places needs you to confirm who you are.

Under **Hub and Configuration**: whether a second administrator approves every plan (off), how long a plan can be
applied (4 hours, 1 to 72), how long a hold lasts (30 days, 1 to 365), whether to back up on a schedule (on), how often
(24 hours, 1 to 168), how many backups to keep per Server (14, 1 to 100), how many backups taken before changes to keep
(20, 1 to 200), after how many failed backups in a row to alert (3, 1 to 50), and whether backups include the Local API
database and the decisions, allowlists and registration names (both on). **Copy Backups To** picks an S3 Backup
Repository for copies of backups (none by default), and **Copies Kept per Server Past Keep Backups** how many backups
keep only their copy (90, 1 to 1000). **Notification Shared Values** lists the secret Shared Values; turn on **May Be
Used By CrowdSec Notifications** for those notification templates may name (none by default).

## Observe and inventory

Core's `/metrics` carries `wmi_crowdsec_active_decisions`, `wmi_crowdsec_alerts_24h`,
`wmi_crowdsec_bouncer_lag_seconds` and `wmi_crowdsec_decisions_by_scenario` (see [METRICS.md](METRICS.md)), which
Observe reads with WeManageIt's own metrics. The **CrowdSec** dashboard template starts a dashboard from them.

The inventory lists bouncers (running on the Server at their address) and machines (watching the Server whose logs
they read).

### Moving from the CrowdSec plugin

CrowdSec is built into WeManageIt, so the official CrowdSec plugin is [retired](PLUGINS.md#retired-plugins): the
Marketplace no longer offers it, and an installed one shows **Retired: Built into Core** but keeps working until you
uninstall it. To move, add the Local API the plugin used with **Add Connection** on **Security & Access → CrowdSec** (the
plugin's machine login works), check that its decisions and alerts appear, then uninstall the plugin under
**Integrations → Marketplace**. Uninstalling deletes the plugin's saved connection; CrowdSec itself is not changed.

While a CrowdSec plugin is installed, the CrowdSec page says so; WeManageIt reads CrowdSec itself and leaves the plugin
as it is.

## For other features

Other parts of WeManageIt list, add and remove CrowdSec decisions through `crowdsec.DecisionService`
(`internal/modules/crowdsec/decisions.go`), with the same right, protection, approvals and audit as the pages.

## API

| Call | What it does |
|---|---|
| `GET /api/environments/{id}/crowdsec` | A Server's CrowdSec |
| `GET /api/environments/{id}/crowdsec/events` | A Server's history (`limit`, `before`, `q`) |
| `POST /api/environments/{id}/crowdsec/refresh` | Read the Server now |
| `POST /api/environments/{id}/crowdsec/ban`, `.../unban` | Ban or unban `value` on this Server (`confirm` repeats it) |
| `POST /api/environments/{id}/crowdsec/changes` | Ask for a reviewed change (`op`, `name`, `value`, `confirm`) |
| `POST /api/environments/{id}/crowdsec/bouncers` | Add a bouncer; the key is returned once |
| `POST /api/environments/{id}/crowdsec/machines` | Register a machine again; its credentials are returned once (browser sign-in) |
| `GET /api/environments/{id}/crowdsec/config` | Hub catalog, masked configuration, health and findings (administrators, browser session) |
| `POST /api/environments/{id}/crowdsec/plans`, `GET .../plans/{plan}` | Make or read a plan (`kind` hub, template or restore) |
| `POST /api/environments/{id}/crowdsec/plans/{plan}/apply` | Apply a plan (`hash`, `confirm`, `forceTainted`; browser sign-in) |
| `POST /api/environments/{id}/crowdsec/plans/{plan}/cancel` | Cancel a plan not yet running (its requester or an administrator) |
| `PUT /api/environments/{id}/crowdsec/hub/holds` | Hold, renew or let go of a hub item (browser session) |
| `GET /api/environments/{id}/crowdsec/registrations` | Bouncers and machines seen in 90 days |
| `GET`, `POST /api/environments/{id}/crowdsec/backups` | List backups, or back up now |
| `GET /api/crowdsec/backup-repositories` | The S3 Backup Repositories backups can be copied to |
| `GET /api/crowdsec` | The fleet |
| `GET /api/crowdsec/decisions`, `/api/crowdsec/alerts` | Active decisions and alerts, searchable |
| `GET /api/crowdsec/requests` | Requests |
| `POST /api/crowdsec/ban`, `/api/crowdsec/unban` | Ban or unban on `servers` and `connections` |
| `GET`, `POST /api/crowdsec/connections`, `PUT`, `DELETE .../{id}`, `POST .../{id}/test`, `.../refresh` | CrowdSec connections |
| `GET`, `PUT /api/crowdsec/settings` | Settings (administrators) |
| `GET /api/intrusion`, `PUT /api/intrusion/never-ban` | Intrusion Protection and the Never Ban list |

WeManageIt reads the Local API as its v1 API describes it, and `cscli` as of CrowdSec 1.6. Allowlists need CrowdSec
1.6.8 or later.
