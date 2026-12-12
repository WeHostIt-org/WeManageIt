# CrowdSec and Intrusion Protection

[CrowdSec](https://www.crowdsec.net/) detects attacks in logs and decides what to block; bouncers enforce its
decisions. WeManageIt reads CrowdSec on your agent-managed Servers and on CrowdSec Local APIs you connect, shows
decisions, alerts, bouncers, machines, hub items and allowlists, bans and unbans addresses, and raises alerts.

- **Security & Access → CrowdSec** is the fleet view: Servers and Local APIs, active decisions, alerts, bouncers and
  requests.
- **Security & Access → Intrusion Protection** shows what Fail2ban and CrowdSec block together, and the Never Ban list
  they share.
- Each agent-managed Server has a **CrowdSec** tab.

WeManageIt does not install CrowdSec and never edits its configuration, profiles, acquisition or scenarios. Besides
reading, it only makes the changes described below, each audited.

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

## Reviewed changes

On a Server's CrowdSec tab, administrators can ask for:

- **Allow Address** and **Stop Allowing**: add or remove an address or range on an allowlist, with a comment and an
  optional expiry;
- **Update Hub**: update the hub index and upgrade installed items. The [Change Calendar](CHANGES.md) is asked first;
- **Remove** a bouncer or a machine.

Each is confirmed by typing what it changes and waits for an approval unless the settings turn reviews off.

**Add Bouncer** registers a bouncer with the Server's Local API after you confirm who you are, and shows its API key
once. WeManageIt keeps no copy.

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

## Privacy

Addresses are personal data. History, alerts and finished requests keep full addresses for 30 days; after that they
keep only the network (a /24 for IPv4, a /48 for IPv6), marked **network only**. Active decisions keep their full value
while CrowdSec holds them, so they can be lifted. History is removed after 90 days by default.

## Settings

**CrowdSec Settings** (administrators): how often to read, how long to keep history, the decision spike thresholds,
when bouncers and machines count as stale, hub update alerts, which requests need an approval and whether the asker may
approve, whether changes are reviewed, and whether acting in several places needs you to confirm who you are.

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
| `GET /api/crowdsec` | The fleet |
| `GET /api/crowdsec/decisions`, `/api/crowdsec/alerts` | Active decisions and alerts, searchable |
| `GET /api/crowdsec/requests` | Requests |
| `POST /api/crowdsec/ban`, `/api/crowdsec/unban` | Ban or unban on `servers` and `connections` |
| `GET`, `POST /api/crowdsec/connections`, `PUT`, `DELETE .../{id}`, `POST .../{id}/test`, `.../refresh` | CrowdSec connections |
| `GET`, `PUT /api/crowdsec/settings` | Settings (administrators) |
| `GET /api/intrusion`, `PUT /api/intrusion/never-ban` | Intrusion Protection and the Never Ban list |

WeManageIt reads the Local API as its v1 API describes it, and `cscli` as of CrowdSec 1.6. Allowlists need CrowdSec
1.6.8 or later.
