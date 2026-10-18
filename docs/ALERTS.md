# Alerting

**Alerts** lists problems with servers, containers and stacks. **Alerters** deliver them to Slack, Discord, Telegram, ntfy, Gotify, Apprise, email or your own webhook, each with its own rules.

## What raises an alert

| Type | Level | Opens when | Resolves when |
|---|---|---|---|
| Server resource usage | warning or critical | A monitoring threshold is crossed (see [Monitoring](MONITORING.md)) | Usage falls below the warning level |
| Server offline or unreachable | critical | An agent misses its check-ins (60 seconds, or twice the interval plus a minute for asynchronous agents), or a directly connected engine fails two checks in a row | It connects or answers again |
| Container stopped or unhealthy | critical when it stops with a non-zero exit code, keeps restarting or is dead; warning when it stops cleanly or fails its health check | A standalone container that was running and healthy changes | It runs and is healthy again, or is removed |
| Stack unhealthy or down | warning when some services are not running; critical when none are | A saved stack that was healthy changes (ignored services do not count) | Every service runs again, or the stack is removed |
| Image update found | info | The image update check finds a new digest | One-time event |
| Vulnerability report | info | An administrator sends a vulnerability report, or the weekly report is due (see [Vulnerabilities](VULNERABILITIES.md#reports)) | One-time event |
| Backup run | critical when a [backup policy](BACKUP-POLICIES.md)'s run fails; warning when it is only partly saved | The run finishes (after its reconnection attempts) | The policy's next run succeeds. Each successful run is also an info event |
| Repository maintenance | critical when an integrity check finds a repository damaged; warning when maintenance fails | The check or maintenance finishes | An integrity check passes. Finished checks, measurements and catalog syncs are info events |
| A plugin's alerts | Types an installed [plugin](PLUGINS.md) declares, such as the [Pangolin plugin](https://git.wehostit.org/wehostit_public/wemanageit-plugins/-/blob/main/plugins/pangolin/README.md#health-events-and-audit)'s **Pangolin sites and targets**, at the level the plugin raises | The plugin raises it, or (plugin API 4) reports an event of a type that declares an alert, such as **Invoice overdue** | The plugin resolves it, or reports the event cleared |
| Swarm degraded or down | warning when a [Docker Swarm](SWARM.md#health) is degraded (a manager server, node or manager node unreachable, a service below its desired tasks, a paused update); critical when it is down (no manager answers, no leader, quorum lost) | The Swarm check, every minute and whenever its page is opened | The Swarm is healthy again |

Core checks every Docker environment once a minute, four at a time. Containers and stacks alert only on a change from a good state. A container that was already stopped when Core started is not reported; one that stops while Core watches is. Unreachable servers are always reported, but after Core restarts, agents first get a full check-in window to reconnect. Compose containers are covered by their stack, and the stopped backups that container redeploys keep (`wmi-backup-…`) are ignored.

Backup alerts carry **details**: the policy, run and execution, each repository's result, and the error; for maintenance, the repository, server, action and check mode. Notifications list them after the message, the webhook's `alert.details` has them as fields, and the Alerts page shows them. To be told about every successful backup, set an Alerter's minimum level to info; otherwise only failures arrive.

Each condition has at most one open alert. When the level rises (warning to critical), Alerters are notified again; when it falls, they are not. Operators and administrators can resolve an alert by hand. If the problem is still there at the next check, a new alert opens. Resolved alerts are kept for 90 days. Swarm alerts arrive with Swarm support.

Uptime monitors in [Status](STATUS.md) record their changes of state as events today; sending them through Alerters, chosen per monitor, comes with the Status notifications phase ([design](design/status-monitoring.md#6-notifications)).

## Alerters

Administrators add Alerters under **Alerts → Add Alerter**:

| Destination | Settings |
|---|---|
| Slack or Mattermost | Incoming webhook URL |
| Discord | Webhook URL (mentions are disabled) |
| Telegram | Bot token and chat ID; optionally a self-hosted Bot API URL |
| ntfy | Topic URL; an access token or user name and password. Priority follows the level. |
| Gotify | Server URL and application token |
| Apprise | Apprise API notify URL (`/notify/<key>`), or `/notify` with Apprise URLs |
| Email | SMTP host, port, STARTTLS, TLS or none (local relays), optional user name and password, sender and up to 20 recipients |
| Custom webhook | URL, optional headers, and optional signing secret |

A custom webhook receives `POST` JSON with `event` (`open`, `resolve` or `test`), `title`, `body`, `alert` (type, level, environment, resource, message and times) and `sentAt`. The header `X-WMI-Event` is `alert.<event>`. With a signing secret, `X-WMI-Signature` is `sha256=` followed by the hex HMAC-SHA256 of the body. See [Notification recipes](NOTIFICATION-RECIPES.md) for example payloads and recipes for Slack, Discord, n8n and Zapier.

Webhook URLs, tokens, passwords, Apprise URLs, signing secrets and headers are encrypted and never returned. Leave them empty when editing to keep the saved values. **Send a test** delivers immediately and shows the destination's error if it fails.

### Rules

Each Alerter chooses:

- **Alert types**: all, or a selection.
- **Minimum level**: info, warning or critical.
- **Allowlist**: when not empty, only alerts about these environments, stacks or containers are sent. An environment covers everything on it.
- **Blocklist**: alerts about these resources are never sent.
- **Also send when an alert resolves.**
- **Enabled**: pause an Alerter without deleting it.

## Delivery

Notifications are queued with the alert and sent by Core's worker within a few seconds. A failed delivery is retried with **exponential backoff**: 30 seconds after the first failure, then twice as long each time (1, 2, 4, 8, 16, 32 minutes), never more than an hour apart, for at most **8 attempts**. A delivery is:

- **pending**: queued, not tried yet;
- **failed**: an attempt failed and it will be retried at its next attempt time;
- **exhausted**: all 8 attempts failed; it stays until an administrator retries it;
- **sent**.

**Alerts → Deliveries** (administrators) lists deliveries by state with their counts, attempts, next attempt and last error; **Retry now** sends a failed or exhausted delivery again with a fresh set of attempts. Each alert also lists its deliveries, and each Alerter shows its last delivery and last error. Error messages never include the destination address, which can hold a token.

## Notification inbox

Besides Alerters, every person has an **inbox** under the bell in the header: each alert that opens or resolves is added to the inbox of everyone it concerns, with an **unread count** on the bell. Opening a notification marks it read and shows the alerts; **Mark all read** clears the count. Each person chooses, under **Settings** in the inbox, the minimum level (warning and critical by default) and the alert types that reach them (every type when none is ticked). Notifications are personal: reading one marks it read only for you. They are kept with their alert, for 90 days.

## Roles

Everyone can see alerts. Operators and administrators can resolve them. Only administrators manage Alerters. Changes, tests and manual resolutions are recorded in Activity.

## API

| Method | Path | Access |
|---|---|---|
| GET | `/api/alerts?state=open\|all&limit=` | any role |
| GET | `/api/notifications?unread=true&limit=` (0–200, default 30): your inbox and unread count | any role |
| GET | `/api/alert-deliveries?state=unsent\|pending\|failed\|exhausted\|sent` | admin |
| POST | `/api/alert-deliveries/{id}/retry` | admin |
| POST | `/api/notifications/{id}/read`, `/api/notifications/read` (all) | any role |
| GET, PUT | `/api/notifications/settings` (`minLevel`, `types`) | any role |
| POST | `/api/alerts/{id}/resolve` | operator |
| GET, POST | `/api/alerters` | admin |
| PUT, DELETE | `/api/alerters/{id}` | admin |
| POST | `/api/alerters/{id}/test` | admin |

## Verification

Go tests cover rule matching (types, levels, allowlists and blocklists for environments, stacks and containers) and container state classification. They also cover opening, escalation and resolution, and delivery to every destination against local HTTP and SMTP servers: message format, ntfy and Gotify priorities and authentication, Telegram's Bot API path, Apprise types, webhook HMAC signatures, and SMTP authentication and headers. Retry, backoff and give-up are tested, as is keeping tokens out of error messages.

The poller tests check that conditions present at startup are not reported, then cover container stop and recovery, stack degradation and escalation, removal, unreachable engines needing two failures, offline agents and usage transitions. Server tests cover the API: validation, write-only secrets, version conflicts, synchronous tests, delivery state, resolution and permissions. Browser checks create a signed webhook Alerter, test it and edit it without re-entering its secret. Live delivery to real services is tracked by ALERT-LIVE.
