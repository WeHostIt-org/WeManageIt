# Alerting

**Alerts** (in the Overview area) lists problems with servers, containers, stacks, monitors and everything else below. **Alerters** deliver them to Slack, Discord, Telegram, ntfy, Gotify, Apprise, email or your own webhook, each with its own rules. Every alert change is also recorded as an event in the [Notifications](NOTIFICATIONS.md) workspace.

## What raises an alert

| Type | Level | Opens when | Resolves when |
|---|---|---|---|
| Server CPU usage, Server memory usage, Server disk usage | warning or critical | The server crosses that monitoring threshold (see [Monitoring](MONITORING.md)); a type each, so a Channel can take only disk, for example | Usage falls below the warning level |
| Server offline or unreachable | critical | An agent misses its check-ins (60 seconds, or twice the interval plus a minute for asynchronous agents), or a directly connected engine fails two checks in a row | It connects or answers again |
| Container stopped or unhealthy | critical when it stops with a non-zero exit code, keeps restarting or is dead; warning when it stops cleanly or fails its health check | A standalone container that was running and healthy changes | It runs and is healthy again, or is removed |
| Stack unhealthy or down | warning when some services are not running; critical when none are | A saved stack that was healthy changes (ignored services do not count) | Every service runs again, or the stack is removed |
| Image update found | info | The image update check finds a new digest | One-time event |
| Image update proposal | info, warning or critical | An [update proposal](UPDATE-PROPOSALS.md) is opened or applied (info), held back (warning), or failed or rolled back (critical) | One-time event |
| Vulnerability report | info | An administrator sends a vulnerability report, or the weekly report is due (see [Vulnerabilities](VULNERABILITIES.md#reports)) | One-time event |
| Backup run | critical when a [backup policy](BACKUP-POLICIES.md)'s run fails; warning when it is only partly saved | The run finishes (after its reconnection attempts) | The policy's next run succeeds. Each successful run is also an info event |
| Repository maintenance | critical when an integrity check finds a repository damaged; warning when maintenance fails | The check or maintenance finishes | An integrity check passes. Finished checks, measurements and catalog syncs are info events |
| Recovery RPO missed, Recovery not restore-tested | warning when a service with [recovery objectives](RECOVERY.md#alerts) has no copy newer than its RPO, or data with no recent restore evidence | Recovery evaluates coverage | Recovery judges the service again and the condition cleared; an unknown service keeps the alert open |
| Remote Access break-glass | critical when someone uses [break-glass](REMOTE-ACCESS.md#break-glass) on a connection, with the connection, the person and their reason | Remote Access, at each use | Already resolved: one notification per use, kept in the history |
| A plugin's alerts | Types an installed [plugin](PLUGINS.md) declares, such as the [Pangolin plugin](PANGOLIN.md)'s **Pangolin sites and targets**, at the level the plugin raises | The plugin raises it, or (plugin API 4) reports an event of a type that declares an alert, such as **Invoice overdue** | The plugin resolves it, or reports the event cleared |
| Infrastructure drift detected | warning when an [IaC environment's scheduled plan or check](IAC.md#drift) finds resources that differ from the configuration; names the project, environment and count only | A scheduled run finds drift | A scheduled run finds nothing different, or the drift is accepted |
| Proxmox cluster, node or storage problem | critical when a [Proxmox VE](PROXMOX.md#alerts) cluster is unreachable or without quorum, or a node is down; warning when a storage is 85 % full (critical at 95 %) or an HA resource is in error | Proxmox polling finds it | It clears |
| Fail2ban ban spike or stopped | warning for a ban spike (critical at four times the threshold) or Fail2ban no longer answering; critical when a protected address is banned | A Server's [Fail2ban](FAIL2BAN.md#alerts) poll | It clears |
| CrowdSec decision spike, protected address banned, Local API unreachable, bouncer not pulling, machine heartbeat stopped, hub updates available, CrowdSec stopped answering | warning; critical for a protected address banned or a spike four times the threshold; info for hub updates | A Server's or Local API's [CrowdSec](CROWDSEC.md#alerts) read | It clears |
| Detection rule hit | info for Informational and Low rules, warning for Medium, critical for High and Critical | An enabled [detection rule](DETECTIONS.md#alerts) records a new hit | No new match for the rule's window, or the rule is disabled or changed |
| Security Case overdue | follows the Case's severity, as for detection rule hits | A [security Case](CASES.md#response-and-resolution-targets) passes its response or resolution target | The Case responds, closes or gets a later target |
| Secret seen in logs | critical for private keys, cloud, Git hosting, payment, API and WeManageIt keys; warning for other kinds | [Secret Scanning](SECRET-SCANNING.md#alerts) records a new finding, or one that was resolved is seen again (at most the settings' alerts a day) | The finding is marked resolved or a false positive |
| Security report | info | An administrator sends the [security digest](SECURITY-REPORTS.md), or the weekly digest is due | One-time event |
| Secret expired or expiring | critical when expired; warning before | A [secret](SECRETS.md#findings) reaches its expiry, or is within the settings' days of it | The secret is rotated or its expiry changes |
| Secrets not rotated, Secrets unused | warning | [Secrets](SECRETS.md#findings) finds secrets not changed, or not used, for the settings' days; one alert for all, naming up to ten | No secret is |
| Secret revealed with break-glass | critical | An administrator used [break-glass](SECRETS.md#break-glass) instead of waiting for a second one | By itself after a day |
| Secret in a Git commit | critical for keys and tokens, else warning | New commits of a repository hold values that [look like secrets](SECRETS.md#secrets-in-commits), when that scan is on | When every one is marked, or the repository is left out |
| Secret rotation failed | critical when stuck; warning otherwise | A [rotation](SECRETS.md#rotate-a-secret) failed, was rolled back, could not start, or is stuck and needs a decision | The secret is rotated, or the stuck rotation is closed |
| Firewall exposure finding | critical for a high finding, warning for a medium one | A [Firewall Exposure](FIREWALL.md#findings) finding opens: an unexpected open or listening port, a service exposed outside the proxy, a certificate expiring or expired, or a DNS record revealing the origin | The finding is resolved, acknowledged or suppressed |
| Firewall threat intel match | warning | An address an alerting [threat intel feed](FIREWALL.md#threat-intel) lists is seen in security events or traffic; one alert per feed, counting the addresses matched in the last hour | An hour passes without a match |
| Firewall intrusion detection alert | critical for high severity, otherwise warning | Suricata on a Server raised alerts of the severity set in **Alert on Severity** ([Intrusion Detection](FIREWALL.md#intrusion-detection)); one alert per Server | An hour passes without one |
| Firewall active response problem | warning | An [active response rule](FIREWALL.md#active-response) reached its hourly cap, could not ban everywhere, or paused because the person who enforced it lost the right or access | The rule returns to Dry Run |
| Firewall rules drifted | warning | WeManageIt's [firewall table](FIREWALL.md#drift-and-adopting) on a Server differs from what was last applied, or is gone | The table matches what was applied again: the rule set is applied again or what is there is adopted |
| Database alert rule | warning or critical, by rule | A [Databases starter alert rule](DATABASES.md#alerts) turned on in Databases Settings: connections, idle transactions, lock waits, replication or transaction ID age on PostgreSQL; memory, refused writes, blocked clients or replication on Valkey and Redis | It clears, or the database is no longer monitored |
| Secrets backend needs attention | critical; warning for a token | A [secrets backend](SECRETS.md#health) is sealed, refuses Core's sign-in or does not answer twice in a row, the [OpenBao add-on](ADDONS.md#sealed-and-unsealed) stays sealed or unreachable for 5 minutes, or Core's token in a backend ends soon | The backend answers again, or a new token is saved |
| Change freeze started or overridden | info when a [freeze window](CHANGE-CALENDAR.md#freeze-windows) starts; warning for an [emergency override](CHANGE-CALENDAR.md#emergency-overrides) | The freeze starts, or someone opens an override | The freeze ends; the override ends or is revoked |
| Swarm degraded or down | warning when a [Docker Swarm](SWARM.md#health) is degraded (a manager server, node or manager node unreachable, a service below its desired tasks, a paused update); critical when it is down (no manager answers, no leader, quorum lost) | The Swarm check, every minute and whenever its page is opened | The Swarm is healthy again |
| Uptime monitor down | critical | An [uptime monitor](STATUS.md#notifications) goes down (after its retries) | It is up again. Reminders while it stays down are info events |
| Certificate or domain expiring | warning; critical at the shortest warning day or once expired | A monitored certificate or domain registration crosses its first warning day (later days are reminders) | It is renewed |
| Core or worker failure | critical or warning; see [Instance health](#instance-health) | A check of Core or its workers fails | The check passes again |
| Account security | as the event | An account-security event, such as a new authenticator, a role change or an unfamiliar sign-in (see [Authentication](AUTHENTICATION.md)) | One-time event |
| Tenant quota reached | warning at a warning level, critical at a limit | A tenant reached a warning level or a limit of its plan ([Tenants](TENANTS.md#plans-quotas-and-usage)); administrators only | One-time event |
| Critical compliance findings | critical | An asset has critical open [compliance](COMPLIANCE.md#alerts-and-incidents) findings, one alert per asset | The findings are fixed or waived |
| Incident nobody could be paged for | critical | An [incident](INCIDENTS.md#paging)'s escalation reached nobody who acknowledged | Someone takes the incident |
| Observe alert rule | the instance's `severity` label (`critical`, `warning` or `info`; warning otherwise) | An [Observe alert rule](OBSERVABILITY.md#alerting) fires; its labels and annotations are in the alert's details as `label.<name>` and `annotation.<name>` | The rule stops firing |
| Network quality | warning when a link is degraded, critical when it is down | A link of a [Network Quality](NETWORK-QUALITY.md#alerts-and-objectives) group that raises alerts stays past a limit, or stops answering, for several rounds; one alert for a Server when most of its links are in trouble | The links recover, or are no longer measured |
| Application error | the project's choice, warning by default | An error of an application in [Errors](ERROR-TRACKING.md#alerts) is new, is back after it was resolved, happens as often in an hour as its project says, or there are far more than usual | Sent once |
| Web analytics report | info | The weekly or monthly report of a site in [Web Analytics](WEB-ANALYTICS.md#reports-by-message), when it is turned on | Sent once |
| Delivery metrics report | info | The weekly [Delivery Metrics](DELIVERY-METRICS.md#weekly-report) report, when it is turned on, or Send Report Now | Sent once |
| Observe data source failing | warning | An Observe [data source](OBSERVABILITY.md#data-sources) fails three health checks in a row | It is healthy again |
| Scheduled dashboard report | info | A [scheduled report](OBSERVABILITY.md#snapshots) runs; it goes only to the Alerters the report names, whatever their minimum level, and email attaches its CSVs | One-time event |
| Cost budget or cost source | warning at a budget's Warn At, or when the forecast reaches Alert At; critical at Alert At. A cost source failing for 24 hours is a warning | A [budget](COST.md#budgets) is checked (every five minutes), or a plugin cost source keeps failing | The month ends, the budget is archived or spend falls back; the source is read again |
| Cloud provisioning needs attention | warning | A [Cloud](CLOUD.md) provider connection has failed to answer for an hour | The provider answers again |
| Model server down, GPU memory high | critical when a [local model server](AI-LOCAL-MODELS.md#alerts-and-observe) that answered before stops answering; warning when its loaded models use its alert share of the GPU memory | The model server check, every minute | It answers again; the loaded models use less |

Core checks every Docker environment once a minute, four at a time. Containers and stacks alert only on a change from a good state. A container that was already stopped when Core started is not reported; one that stops while Core watches is. Unreachable servers are always reported, but after Core restarts, agents first get a full check-in window to reconnect. Compose containers are covered by their stack, and the stopped backups that container redeploys keep (`wmi-backup-…`) are ignored.

Backup alerts carry **details**: the policy, run and execution, each repository's result, and the error; for maintenance, the repository, server, action and check mode. Notifications list them after the message, the webhook's `alert.details` has them as fields, and the Alerts page shows them. To be told about every successful backup, set an Alerter's minimum level to info; otherwise only failures arrive.

Each condition has at most one open alert. When the level rises (warning to critical), Alerters are notified again; when it falls, they are not. Operators and administrators can resolve an alert by hand. If the problem is still there at the next check, a new alert opens. Resolved alerts are kept for 90 days.

Uptime monitors choose their Alerters: an alert about a monitor goes to the Alerters ticked on it, whatever their rules select (each still applies its minimum level and send-resolved setting), and to Alerters by their rules only when the monitor ticks none. See [Status](STATUS.md#notifications).

## From a check to a page

Alerts sit in the middle of WeManageIt's signal path:

1. **Checks find a problem.** [Status](STATUS.md) monitors, Core's own pollers (servers, containers, stacks, backups, Swarms), plugins, [compliance](COMPLIANCE.md) and [Observe alert rules](OBSERVABILITY.md#alerting) (with their [silences](OBSERVABILITY.md#alerting)) each raise an alert of their type.
2. **Alerts are recorded and delivered.** Each alert appears under Alerts and in people's inboxes, and [Alerters](#alerters) deliver it to chat, push, email or webhooks by their rules (or, for uptime monitors, to the Alerters ticked on the monitor).
3. **Incident rules decide who owns it.** Every alert also goes through the [incident rules](INCIDENTS.md#where-incidents-come-from), which can open an incident (deduplicated and grouped), suppress it or ignore it. Inbound events from Alertmanager, Grafana or PagerDuty-style senders, failed executions and vulnerability findings enter here too.
4. **On-call is paged.** An incident's [escalation policy](INCIDENTS.md#paging) pages the people and schedules on each step through their own contact methods until someone acknowledges. Maintenance windows (Status → Maintenance) hold back paging, and an incident nobody can be paged for raises an **Incident nobody could be paged for** alert.
5. **Visitors are told.** An incident can be published to a [status page](STATUS-PAGES.md#incidents) as a Status Page Incident.

Alerters and incidents are independent: without any incident rule turned on, alerts are delivered by Alerters exactly as before.

## Instance health

Core checks itself and its workers every 30 seconds. A failing check raises a **Core or worker failure** alert (type `instance_health`). Alerters deliver it like any other alert, and it reaches people's inboxes. Administrators also see it in a **banner on every page** until they **Acknowledge** it. Acknowledging hides the banner for that administrator only. The alert stays open, and listed in Alerts, until the check passes, and then it resolves on its own. The **Instance Health** panel on Alerts (administrators) lists every failing check with what to do about it. The banner and the panel show the same report: the current reading of each check, not the one from when the alert opened, with when it was checked.

| Check | Level | Fails when |
|---|---|---|
| Database connections | critical | Every pooled database connection has been in use for a minute: Core's work is starved and will stop answering (see `DATABASE_MAX_CONNS`). |
| Execution dispatcher | critical | The dispatcher is not running two minutes after Core started, or has not looked for work for three poll intervals (at least a minute). No execution starts while it fails. |
| Data volume | critical below 5% or 1 GiB free; warning below 10% | The volume holding `DATA_DIR` (backups, Core database snapshots, caches) is nearly full. |
| Worker group *name* | critical | Executions wait for the group, and it has had no live worker for two minutes. |
| | warning | Some of its workers stopped responding in the last hour; their running executions failed as interrupted. |
| Executions tagged *tag* | critical | Executions have waited five minutes for a tag that no worker group has and Core does not run. |
| Executions interrupted | warning, one-time | A restart of Core or the loss of a worker interrupted executions since the last check. They are not retried. |
| step-ca | warning; critical for agent certificates | With the [step-ca add-on](ADDONS.md#alerts): step-ca has not answered for 5 minutes (warning), a Server's agent certificate expires within 3 days (critical), or SSH host certificates expire within 3 days (warning). |

The **Database connections** and **Execution dispatcher** checks link to the live view of Core's own PostgreSQL (**Open Live View**) where the edition has the [Databases](DATABASES.md) page, to see which sessions hold the connections.

To be told only about these, give an Alerter the type **Core or worker failure** and the minimum level **critical**.

The API is `GET /api/health/instance` (the checks as this Core last saw them, and the open alerts with who acknowledged them) and `POST /api/health/instance/alerts/{id}/acknowledge` (administrators, audited as `health.acknowledge`).

## Alerters

Alerters are the **Channels** of the [Notifications](NOTIFICATIONS.md) workspace. Administrators add them under **Notifications → Channels → Add Channel** (they used to be a tab of the Alerts page):

| Destination | Settings |
|---|---|
| Slack or Mattermost | Incoming webhook URL |
| Discord | Webhook URL (mentions are disabled) |
| Telegram | Bot token and chat ID; optionally a self-hosted Bot API URL |
| ntfy | Topic URL; an access token or user name and password. Priority follows the level. |
| Gotify | Server URL and application token |
| Apprise | Apprise API notify URL (`/notify/<key>`, optionally with a tag), or `/notify` with Apprise URLs. Put credentials in the address (`http://user:password@host/notify/<key>`). The type follows the level (info, warning, failure) and resolutions are sent as success. The [Apprise add-on](ADDONS.md#apprise) runs an Apprise API for you. |
| Email | SMTP host, port, STARTTLS, TLS or none (local relays), optional user name and password, sender and up to 20 recipients |
| ChatOps Channel | A channel of a [ChatOps](CHATOPS.md) connection. The connection's bot posts the alert with Acknowledge, Silence and Resolve buttons, keeps updates in its thread and edits it when it resolves. |
| Custom webhook | URL, optional headers, and optional signing secret |

Every notification ends with an **Open** link to Alerts once the instance's public address is set. ntfy shows it as a button.

A custom webhook receives `POST` JSON with `event` (`open`, `resolve` or `test`), `title`, `body`, `alert` (type, level, environment, resource, message and times), `links` and `sentAt`. The header `X-WMI-Event` is `alert.<event>`. With a signing secret, `X-WMI-Signature` is `sha256=` followed by the hex HMAC-SHA256 of the body. See [Notification recipes](NOTIFICATION-RECIPES.md) for example payloads and recipes for Slack, Discord, n8n and Zapier.

### Destinations

Besides the destinations above, Alerters reach every service Uptime Kuma supports. Pick one under **Add Channel**; the form shows its settings, hints and a link to the provider's own setup page. Tokens, keys, passwords and webhook addresses that carry a token are stored encrypted and never returned.

| Group | Native destinations |
|---|---|
| Chat | Microsoft Teams (Workflows webhooks, Adaptive Cards), Google Chat, Matrix, Rocket.Chat, Nextcloud Talk (bots), Pumble, Zoho Cliq, Feishu / Lark (optionally signed), DingTalk (optionally signed), WeCom, LINE, Threema Gateway, Signal (signal-cli REST API), KOOK, Bale, Stackfield |
| Incident response | PagerDuty, Opsgenie, Jira Service Management, Splunk On-Call (VictorOps), Squadcast, GoAlert, Grafana OnCall, Alerta, SIGNL4, Keep: each alert keeps one incident, closed when the alert resolves. ClickUp (a task per alert) and Home Assistant (a notify service) |
| Push | Pushover, Pushbullet, Bark, Gorush |
| SMS | Twilio, Alibaba Cloud SMS (signed requests), Teltonika routers |
| Email | SendGrid, Resend, Brevo, besides SMTP |

A **Template webhook** sends any HTTP request: method, address, headers and body are Go templates over the alert (`{{.Title}}`, `{{.Body}}`, `{{.Level}}`, `{{.Event}}`, `{{.Details}}`…, with `json`, `urlquery`, `truncate`, `upper`, `lower` and `default`). **Presets** fill it in for: 360messenger, 46elks, AlertNow, Amoot SMS, BearSMS, Bitrix24, CallMeBot, Cellsynt, ClickSend SMS, EgoSMS, Evolution API, FlashDuty, Flowtriq, Fluxer, Free Mobile, Google Sheets (an Apps Script web app), GTX Messaging, HaloPSA, Heii On-Call, Indigo, LunaSea, Max, Milky, Notifery, NotifyApp, Octopush, OneBot, OneChat, Onesender, Ooredoo, OpenWA, PagerTree, Pinglet, Plivo, PromoSMS, PushDeer, PushPlus, Pushy, ServerChan, SerwerSMS, seven.io, Signalgrid, SMSC, SMSEagle, SMS Gateway for Android, SMS.ir, SMS Manager, SMS Partner, SMSPlanet, Spug Push, Techulus Push, Telnyx, turboSMTP, VK, VK Teams, WAHA, Whapi, Wpush, WxPusher and YZJ. Presets were checked against each provider's published API, not against live accounts (NOTIFY-LIVE).

**Nostr** is reached through Apprise (`nostr://` URLs). **Web Push** reaches people's own browsers and phones: see [Push notifications](NOTIFICATIONS.md#push-notifications).

`GET /api/alerters/kinds` lists every destination with its settings.

Webhook URLs, tokens, passwords, Apprise URLs, signing secrets and headers are encrypted and never returned. Leave them empty when editing to keep the saved values. **Send a test** delivers immediately and shows the destination's error if it fails.

### Rules

Each Alerter chooses:

- **Alert types**: all, or a selection. CPU, memory and disk usage are a type each: `server_usage_cpu`, `server_usage_memory` and `server_usage_disk`. They were one type, `server_usage`, before; Alerters, routes, preferences, templates, incident rules, runbooks and Work intake that had it now have all three, and the API still takes it in lists of types, for all three. A Flow, a script or a template's or filter step's own condition that compares an alert's type with `server_usage` needs the new names.
- **Minimum level**: info, warning or critical.
- **Allowlist**: when not empty, only alerts about these environments, stacks, containers, uptime monitors or monitor tags are sent. An environment covers everything on it, and a tag covers every monitor carrying it.
- **Blocklist**: alerts about these resources are never sent.
- **Also send when an alert resolves.**
- **Enabled**: pause an Alerter without deleting it.
- **Tick on new uptime monitors**: new uptime monitors start with this Alerter chosen. **Add to every monitor** in Status Settings chooses it on every existing monitor.
- **Include technical details in uptime messages**: off for chat channels (Slack, Discord, Telegram, Teams and the like) and on for everything else, ChatOps channels included, until you choose. See [Plain uptime messages](#plain-uptime-messages).
- **Let everyone send their AI ops digests through it** (off by default): people who are not administrators may choose this Alerter for their [AI ops digests](AI-ASSISTANT.md#ops-digests). Administrators may choose any enabled Alerter. Digests are sent straight to the Alerter and never appear in the alerts list.

### Plain uptime messages

A chat channel is often one that customers read. Without technical details, uptime messages say only which service is affected, whether it works and since when:

> 🔴 **Shop is down**
> The service is currently unavailable.
> Time: 2026-12-29 09:00 UTC

> ✅ **Shop is back up**
> The service is working normally again. It was unavailable for 4 minutes.
> Time: 2026-12-29 09:04 UTC

Error texts, the checked address, response times, vantage points, server names, related changes, runbooks and links into WeManageIt are left out. The same goes for certificate, monitoring and watcher messages. The monitor's name is shown, so give public services names that customers know. A [notification template](NOTIFICATIONS.md) keeps its own title and text. External subscribers always get plain uptime messages. Alerts in the app keep every detail.

Alerts of other types (servers, containers, backups and so on) are for the team and are not changed: choose the alert types of a public channel accordingly.

## Delivery

Notifications are queued with the alert and sent by Core's worker within a few seconds. A failed delivery is retried with **exponential backoff**: 30 seconds after the first failure, then twice as long each time (1, 2, 4, 8, 16, 32 minutes), never more than an hour apart, for at most **8 attempts**. A delivery is:

- **pending**: queued, not tried yet;
- **failed**: an attempt failed and it will be retried at its next attempt time;
- **exhausted**: all 8 attempts failed; it stays until an administrator retries it;
- **sent**.

**Notifications → Deliveries** (administrators) lists deliveries by state with their counts, attempts, next attempt and last error; **Retry now** sends a failed or exhausted delivery again with a fresh set of attempts. Each alert also lists its deliveries, and each Alerter shows its last delivery and last error. Error messages never include the destination address, which can hold a token. Deliveries of routes (not of alerts) are kept as long as [Notification Settings](NOTIFICATIONS.md#settings) say: 90 days by default, with their message text for 7.

## Notification inbox

Besides Alerters, every person has an **inbox** under the bell in the header: each alert that opens or resolves is added to the inbox of everyone it concerns, with an **unread count** on the bell. The badge stops at 99+; the panel and the bell's accessible name give the exact number and how many need attention. Opening a notification marks it read and shows the alerts; **Mark All Read** clears the count. Each person chooses what reaches them on **My Notifications** (see [NOTIFICATIONS.md](NOTIFICATIONS.md#the-inbox-and-my-notifications)): by default, warning and critical alerts of every type. Alerts about a server or resource you cannot read are left out of your inbox. Notifications are personal: reading one marks it read only for you. They are kept with their alert, for 90 days.

## Triage

The **Alerts** page lists open alerts, critical first and then the newest.

- **Counts.** Above the list are the open alerts in all and by severity. Each severity is a button that lists exactly the alerts it counts; press it again for every severity. The counts follow the other filters.
- **Filters.** **Search** finds words in the title, message, details, resource and Server name. **Severity**, **Server** and **Resource or Service** narrow the list, and **Show** adds resolved alerts (**Open and recent**). The filters are kept in the address, such as `#Alerts?level=critical`, so a filtered list can be bookmarked or shared.
- **Groups.** Alerts of the same rule about the same resource are one row, with how many there are and when the first and the last opened. "3 earlier" counts resolved ones that match the filters too. Opening the row lists each alert, resolved ones included, to resolve one by one. A rule is the alert type, and for Observe, database, detection and response rules the rule itself. An alert that never repeated is a plain row.
- **Group Repeats** switches grouping off, for a row an alert. The choice is saved to your account, so it follows you to other browsers, apart from the same switch on [Events](NOTIFICATIONS.md#the-events-page) and [Executions](JOBS.md#grouped-by-job).

- **In other workspaces.** Infrastructure, Backup & Recovery, Security & Access, Observe and Status have an **Alerts** tab of their own under **Related Activity** in the sidebar. It is the same page over the same alerts, opened on those that belong to that workspace: an alert belongs to the workspace of the page its type is about ([the list](SECTIONS.md#notifications)). **All Workspaces** at the top shows every alert, with a **Workspace** column. Both buttons say how many alerts match the other filters.

Core filters, sorts, groups and counts, 50 rows a page, so the numbers are exact however many alerts are open. Alerts about a server or resource you cannot read are neither listed nor counted.

## What Changed Before an Alert

**What Changed** under an alert lists the changes shortly before it, to what it is about or near it on the service map. They are likely related, not the cause. An administrator can also have new alerts list the top ones in their notifications. See [Recent Changes](CHANGE-TIMELINE.md#what-changed).

## Roles

Everyone can see alerts. Operators and administrators can resolve them. Only administrators manage Alerters. Changes, tests and manual resolutions are recorded in Activity.

## API

| Method | Path | Access |
|---|---|---|
| GET | `/api/alerts?state=open\|all&limit=` | any role |
| GET | `/api/alerts/triage?state=&level=&environment=&resource=&q=&workspace=&grouped=&group=&limit=&offset=`: the Alerts page's list, with counts and groups; `workspace` is a workspace's ID, such as `infrastructure`, and `workspaces` in the answer counts the matching alerts of each | any role |
| GET | `/api/notifications?tab=all\|unread\|archived&level=&type=&attention=&limit=&before=` (`limit` 0–200, default 30): your inbox, with exact unread counts by level and type | any role |
| GET | `/api/alert-deliveries?state=unsent\|pending\|failed\|exhausted\|sent` | admin |
| POST | `/api/alert-deliveries/{id}/retry` | admin |
| POST | `/api/notifications/{id}/read`, `/api/notifications/read` (all, or those `level`, `type` and `attention` choose) | any role |
| POST | `/api/notifications/{id}/unread`, `/archive`, `/unarchive`, `/snooze` (`minutes`, default 60) | any role |
| GET, PUT | `/api/notifications/settings` (`minLevel`, `types`) | any role |
| POST | `/api/alerts/{id}/resolve` | operator |
| GET, POST | `/api/alerters` | admin |
| PUT, DELETE | `/api/alerters/{id}` | admin |
| POST | `/api/alerters/{id}/test` | admin |

## Verification

Go tests cover rule matching (types, levels, allowlists and blocklists for environments, stacks and containers) and container state classification. They also cover opening, escalation and resolution, and delivery to every destination against local HTTP and SMTP servers: message format, ntfy and Gotify priorities and authentication, Telegram's Bot API path, Apprise types, webhook HMAC signatures, and SMTP authentication and headers. Retry, backoff and give-up are tested, as is keeping tokens out of error messages.

`TestTriage` covers the Alerts page's list on PostgreSQL: grouping, order, each filter, pages, and a critical count that equals the critical rows under every filter; what a person may not read is neither listed nor counted, and a workspace lists only its own alerts. `TestInboxCountsAndFilters` covers exact unread counts above 1,000, what needs attention, and marking a filtered list read. `web/src/modules/alerts/triage.test.tsx` and `npm run test:list-states` cover the page, the bell and the grouping switch, and `npm run test:in-place` the tabs in other workspaces.

`internal/server` `TestInstanceHealth` covers the instance health checks on PostgreSQL. A worker group with waiting work and no workers is raised after two minutes; an unserved tag is raised at once once its executions have waited five minutes, and a younger one is not; a stopped dispatcher is raised. It also covers the report, per-administrator acknowledgement (403 for viewers), resolution when the conditions clear (404 when acknowledging a resolved alert), interrupted executions reported once, and the audit record.

The poller tests check that conditions present at startup are not reported, then cover container stop and recovery, stack degradation and escalation, removal, unreachable engines needing two failures, offline agents and usage transitions. Server tests cover the API: validation, write-only secrets, version conflicts, synchronous tests, delivery state, resolution and permissions. Browser checks create a signed webhook Alerter, test it and edit it without re-entering its secret. Live delivery to real services is tracked by ALERT-LIVE.
