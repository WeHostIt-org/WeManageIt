# Status: uptime monitoring

The **Status** workspace checks whether your services answer. It covers websites and APIs, ports, DNS, databases, message brokers, game servers, and the containers, stacks, servers, Kubernetes workloads and Swarm services WeManageIt already runs. It records every result and keeps uptime and response-time history. It is the built-in replacement for Uptime Kuma; the full plan, including what each later phase adds, is in [the design](design/status-monitoring.md).

Status is separate from [Monitoring](MONITORING.md), which measures the CPU, memory and disk of agent servers. Status asks whether a service answers, from the outside.

> **Where else to look.** This page describes the engine, the workspace, notifications, Docker hosts through a [socket proxy](#docker-socket-proxy) and checks verified by agents ([vantage points](#vantage-points)). [Status pages](STATUS-PAGES.md), their public incidents, custom domains and the page editor are described there, and [Uptime Kuma import](IMPORT.md#uptime-kuma) in IMPORT.md. A monitor that goes down raises an alert; [Alerts](ALERTS.md#from-a-check-to-a-page) explains how that reaches Alerters, [incidents](INCIDENTS.md) and the person on call.

> **Moving from Uptime Kuma?** **Status → Uptime Import** reads a Kuma backup file, a running Kuma 1.x or 2.x, or Kuma 2.x's MariaDB. It imports monitors (push tokens included), notifications as Alerters, tags, proxies, maintenance, status pages and, if you choose, history. **Export for Kuma** writes the other way. See [IMPORT.md](IMPORT.md#uptime-kuma).

## Pages

| Page | What it shows |
|---|---|
| **Status Overview** | A one-line verdict on the monitors (such as **All 8 monitors are up**), monitor counts by state, uptime over 24 hours, monitors that are down or retrying, certificates expiring within the warning days, maintenance now or within 7 days, and checks the scheduler had to skip |
| **Monitors** | Every monitor with its state, its last 30 checks, uptime over 24 hours and latest response time. Groups show their members beneath them. Search by name, address or host, and filter by state, type and tag. Select monitors to pause, resume or delete them together |
| **Monitor page** (`#monitor/<id>`) | State, uptime over 24 hours, 30 days and a year, average response time and certificate. **Overview** holds the last 100 checks, the response-time chart (1 hour to 1 year), the push URL or screenshot where they apply, and details. **Checks** shows each vantage point's latest result and the last decision. **Runs**, for [journeys](JOURNEYS.md#runs), shows each run step by step. **Events** lists changes of state. **Settings** is the editor |
| **Status Pages** | Public status pages and their editor (`#page/<id>`); see [Status pages](STATUS-PAGES.md) |
| **Status Page Incidents** | Incidents shown to visitors on status pages; see [Status pages](STATUS-PAGES.md#incidents). These are separate from the [Incidents](INCIDENTS.md) area, where people own and are paged for problems |
| **Maintenance** | One-off and recurring windows ([below](#maintenance)) |
| **Docker Sockets** | Administrators only: Docker hosts outside WeManageIt read through a read-only socket proxy, with each host's last test ([below](#docker-socket-proxy)) |
| **Vantage Points** | WeManageIt's network (canaries, degraded mode), the agents that run uptime checks with their freshness, plans and monitors, the watchers, and the defaults for choosing agents |
| **Status Settings** | History retention, certificate warning days, after how many minutes without a check status pages say they are out of date, how many checks run at once, the Chromium path, the canaries, the dead-man's switch, custom domains, notifications, tags and proxies |
| **Uptime Import** | Import from Uptime Kuma, and **Export for Kuma** ([IMPORT.md](IMPORT.md#uptime-kuma)) |

The beat bar draws each check by shape as well as colour: up is a filled bar, down a crossed bar, pending half filled, maintenance a dashed outline, and a slot with no check yet a dot. Hovering a mark shows its time, result, response time and message.

## Monitor types

Pick what to check under **What to Check**. Types are grouped as in the editor:

| Group | Types |
|---|---|
| In WeManageIt | **Container** (running and healthy), **Compose stack** (every service running), **Server** (agent connected, or the Docker engine or cluster answering), **Kubernetes workload** (ready replicas match), **Swarm service** (running tasks match). Picked from lists of what you may read, never typed |
| Web | **HTTP(s)**, **HTTP(s) keyword**, **HTTP(s) JSON query** (a [JSONata](https://jsonata.org) expression compared with an expected value), **Real browser** (Chromium loads the page; optional screenshot), **WebSocket upgrade**, **Journey** and **Browser Journey** (several steps in order, see [Journeys](JOURNEYS.md)) |
| Network | **TCP port** (optionally with a TLS handshake or an expected TLS alert), **Ping**, **DNS** (A, AAAA, CAA, CNAME, MX, NS, PTR, SOA, SRV, TXT, from any resolver), **SMTP** (none, STARTTLS or TLS), **SIP OPTIONS**, **SNMP** (v1, v2c, v3 with MD5/SHA/SHA-256 and DES/AES), **RADIUS**, **NTP** (stratum, offset and dispersion thresholds), **SFTP** (a path exists; host key pinning), **Globalping** (probes worldwide) |
| Databases and messaging | **PostgreSQL**, **MySQL/MariaDB**, **SQL Server**, **Oracle** (connect, then an optional query), **MongoDB** (a command, optionally with a JSONata check), **Redis** (PING), **Kafka producer**, **MQTT** (a message on a topic), **RabbitMQ** (no alarms), **gRPC** (the standard health check, or a call with a keyword in the reply) |
| Games | **Game server** through [GameDig](https://github.com/gamedig/node-gamedig) (hundreds of games), **Steam game server** |
| On an agent | **System service** (systemd or the Windows service manager), **PM2 process**, **Tailscale ping**: these run on agents with `-uptime` (see [Vantage points](#vantage-points)) |
| Other | **Push** (the service reports in), **Group**, **Manual** (set by hand with a note) |

HTTP checks also take a method, headers and a body (JSON, form, XML or raw), accepted status codes (`200-299`, `301`, …), how many redirects to follow, IPv4 or IPv6 only, a cache-busting query parameter, ignoring certificate errors, keeping the response body of failures, authentication and a proxy:

- **Authentication**: basic, bearer token, NTLM, OAuth 2 client credentials and client certificates (mTLS).
- **Proxies**: HTTP, HTTPS, SOCKS4, SOCKS5 and SOCKS5 with names resolved by the proxy. They are defined once under Status Settings, and a default proxy is chosen for new HTTP monitors.

Every check that makes a TLS connection records the certificate: subject, issuer, expiry and whether it is trusted. The earliest expiry in the chain counts.

### How a check becomes a state

Status follows Uptime Kuma's rules, so imported monitors behave the same:

- A failed check is **pending** while retries remain (checked again at the retry interval), then **down**. A successful check is **up** and resets the retries.
- **Upside down** turns success into failure and the other way round.
- A monitor in a maintenance window records **maintenance** and is not checked. A **paused** monitor records nothing.
- A change of state is an **event**: the first check, up to down, pending to down, down to up, and anything to or from maintenance. Events are listed on the monitor's page, and down and up are notified (see [Notifications](#notifications)).
- A **group** is down when any monitor in it is down, and reports which. A pending member leaves the group up.
- **Push** monitors are down when no push arrived within the interval. A new push monitor waits one interval for its first push.
- **Remind while down** (resend) sends a reminder every that many down checks.

Uptime counts pending as up and leaves maintenance out.

### Push

A push monitor shows its URL once, when it is created:

```sh
curl -fsS "https://manage.example.org/api/push/<token>?status=up&msg=OK&ping="
```

The path and parameters are Uptime Kuma's: `status` is `up` (the default) or `down`, `msg` is the message, and `ping` is a response time in milliseconds. `GET` and `POST` both work, and no sign-in is needed. Tokens are 32 random characters and are stored only as a digest. **Replace push token** in the monitor's menu issues a new one, and the old one stops working at once. An unknown token or a paused monitor answers 404 with `{"ok":false}`, and each token accepts at most 10 pushes a second.

## Notifications

Monitors notify through [Alerters](ALERTS.md), the same destinations every other WeManageIt alert uses, with the same retries, delivery list and inbox.

- **Per monitor:** the editor's **Notifications** section ticks the Alerters a monitor tells, as in Uptime Kuma. Alerters marked **Tick on new uptime monitors** start ticked on new monitors, and **Add to Every Monitor** (Status Settings → Notifications) ticks one on every existing monitor. A ticked Alerter receives the monitor's alerts whatever its own rules select, but still applies its minimum level and its send-resolved setting.
- **Before it is created:** **Review Monitor** lists every Alerter that will hear about a new monitor, ticked or by rule, and marks one **Public** when anyone can read its destination (a public channel, or a topic without a sign-in). It also names where the checks run from and which credentials are sent to the address, never their values. Nothing is checked or sent until **Create Monitor**.
- **By rules:** a monitor with no Alerters ticked goes by Alerters' rules. Choose the alert type **Uptime monitor down** (or **Certificate or domain expiring**) on an Alerter to receive every such monitor's alerts. Allow and block lists can name uptime monitors and monitor tags.
- **What is sent:**
  - **Down:** a critical alert, "Shop is down", with the result, response time and what was checked. Chat channels get a [plain message](ALERTS.md#plain-uptime-messages) without them, unless the Alerter includes technical details. It is resolved when the monitor is up again, and a resolution is sent to Alerters that send resolutions.
  - **Reminders while down:** one-time events, when **Remind while down** is set.
  - **Pending, maintenance and pause:** not notified, as in Kuma.
- **Expiry warnings:** for monitors that make TLS connections, the certificate's earliest expiry in the chain is compared with the warning days (Status Settings, default 7, 14 and 21). Crossing the first warning day opens a **Certificate or domain expiring** alert, critical at the shortest day or once expired. Each later day sends a reminder, and a renewed certificate resolves it. **Warn before the domain registration expires** does the same for the domain's registration, read once a day through [RDAP](https://about.rdap.org) from the registry IANA lists for its top-level domain. Domains whose registry publishes no RDAP service say so on the monitor.
- **Destinations:** besides Slack, Mattermost, Discord, Telegram, ntfy, Gotify, Apprise, email and webhooks, Alerters reach the services Uptime Kuma supports: native kinds for chat, incident-response, push, SMS and email services, and template webhooks with presets for the others. [ALERTS.md](ALERTS.md#destinations) lists them.
- **Prometheus:** `GET /api/uptime/metrics` answers with Uptime Kuma's metric names (`monitor_status`, `monitor_response_time`, `monitor_cert_days_remaining`, `monitor_cert_is_valid`) for scraping with an API key.
- **Dead-man's switch:** Status Settings take a heartbeat URL, such as healthchecks.io, Cronitor, Better Stack or an Uptime Kuma push monitor. WeManageIt requests it every 30–3600 seconds while it checks monitors, so an outside service tells you when WeManageIt itself stops. The address is stored encrypted, and the last result is shown.

## Vantage points

A **vantage point** is WeManageIt itself (Core) or an agent started with `-uptime` ([AGENT-SETUP.md](AGENT-SETUP.md#uptime-checks)) that an administrator **approved** on the **Vantage Points** page. An agent that posts results without approval is listed under *Waiting for approval* and its results are ignored; it gets no plan. Approved agents can also be **trusted**: only trusted agents receive monitors' credentials and can be watchers ([docs/security/07-uptime-agents.md](security/07-uptime-agents.md)). With agents, a monitor goes down only when its vantage points agree, so WeManageIt's own network trouble never reads as an outage of your services.

### Where a monitor is checked

The editor's **Vantage Points** section chooses:

- **Check from:** *WeManageIt only*, *Agents only* (for what only they can reach, such as a service on their private network), or *WeManageIt and agents*. The default is WeManageIt alone until an agent runs uptime checks, then WeManageIt and agents.
- **Which agents:** chosen servers, or *any N* of the uptime agents, optionally only those with a tag. Each monitor keeps the same agents while they last, and monitors are spread over the agents. The defaults (2 agents, every agent, majority) are set on the **Vantage Points** page.
- **Agreement:** *majority* (more than half fail, WeManageIt counted; the default), *all* (down only when every vantage point that answered fails) or *any* (one failure is enough, as Uptime Kuma does). Whatever the agreement, agents overrule WeManageIt's failed check only when at least two of them see the monitor up and they are a majority of the answers.
- **Share credentials with agents:** off by default. A monitor with credentials (passwords, tokens, headers, bodies, a proxy password) is then checked only by trusted agents, or by WeManageIt alone when none is trusted. Turning it on sends them to every agent that checks the monitor.

System service, PM2 and Tailscale ping monitors are always checked by agents. Push, group, manual and WeManageIt-resource monitors, containers, real browsers and GameDig are checked by WeManageIt only. Agents check [browser journeys](JOURNEYS.md#several-places) only when they are chosen for it and the monitor has a browser runner.

### How agents check

Core sends each approved uptime agent its **check plan**: the monitors it checks, with their settings (and their credentials only for trusted agents or monitors that share them). Core accepts results only for monitors in that agent's current plan, counts a result's time as when it arrived unless it is within the monitor's freshness, accepts late results only back to the agent's approval (at most 24 hours), and takes at most 10 posts per agent every 10 seconds. The plan is versioned, travels over the agent's signed, mutually authenticated connection as an `uptime-plan` task, and is sent again when anything in it changes. Asynchronous agents get it after their next check-in. The agent keeps the plan in its state directory, sealed with a key derived from its identity key and readable only by the agent (mode 0600), so it keeps checking across restarts and while Core is away.

The agent runs each check on its own schedule with the same checker code as Core and posts results every 5 seconds, at once when a monitor changes state. Results it cannot deliver wait in a buffer (the last 24 hours, at most 50,000) and are uploaded when Core answers again, marked **late**, so history has no gap. The agent binaries leave out the checkers with heavy drivers: databases (MySQL, MariaDB, SQL Server, Oracle, PostgreSQL), MongoDB, Kafka, MQTT, JSON query and GameDig. That keeps each agent at about 13 MB instead of about 48 MB. Each agent tells Core which types it runs, and Core gives it only monitors of those types; Core checks the others itself. To check those from an agent too, build it in full with `go build ./cmd/agent` (or `AGENT_TAGS=""` for `scripts/package-agents.sh` and the Dockerfiles).

When WeManageIt's own check of a monitor fails and its retries are used up, Core also asks the monitor's agents to check it now (`uptime-probe`) and waits up to 15 seconds for their answers.

### Consensus

An agent's answer counts while it is **fresh**: at most twice the interval plus 30 seconds old, from an agent that is online (seen within 60 seconds, the usual agent liveness). Offline and stale agents are no answer, never up or down.

| WeManageIt's check | Agents' fresh answers | Result | Notification |
|---|---|---|---|
| up | any | **up** | — |
| down | the agreement says up, at least two agents see it up and they are a majority of the answers | **up**, the check reads "Core's path failing: …" | an **Uptime path** alert at the monitor's own (critical) level, once per outage: "WeManageIt cannot reach api.example.org (connection timed out), but web-01 and edge-02 confirm it is up." It is resolved when WeManageIt's own check succeeds |
| down | the agreement says up, but fewer agents agree | **down**, marked "web-01 saw it up; at least 2 agents … must agree to overrule WeManageIt" | down |
| down | the agreement says down | **down** (after retries, as usual) | down, naming the vantage points that agree: "… (verified by 3 of 3 vantage points: WeManageIt, web-01, edge-02)" |
| down | none | **down**, marked "not verified: agents could not verify" | down |
| — (WeManageIt's network degraded) | the agreement says down | **down** | down, verified by agents |
| — (WeManageIt's network degraded) | fewer than two agents see it up | **unknown**, not down | the one network alert covers it |
| — (WeManageIt's network degraded) | none | **unknown**, not down | the one network alert covers it |

For **agents only** monitors WeManageIt does not check: the agents' agreement decides, and without a fresh answer the monitor is **unknown** and raises nothing until one arrives.

The monitor page's **Checks** tab lists each vantage point's latest result, whether it is fresh, and how the last decision was reached. Each decided check stores what every point said.

### When WeManageIt is the problem

- **Canaries.** WeManageIt checks a few independent targets every 30 seconds: by default its default gateway (by ping), `1.1.1.1:53` and `9.9.9.9:53` over TCP, and its public URL. Change them under **Status Settings → WeManageIt's Own Network**: `gateway`, `public`, `host:port` or an `http(s)` address. A canary that cannot be checked (no default gateway found, no public URL set) does not count.
- **Degraded mode.** When most canaries fail, or at least 30 % of WeManageIt's checks (5 at least) fail within a minute while agents report those monitors up, WeManageIt's network counts as **degraded**. Downs resting only on its own checks are held back (agent-verified downs still count), and one **Uptime core** alert says "WeManageIt's network is degraded; N monitors could only be checked by agents." It ends, and the alert is resolved, after two clean minutes. The **Vantage Points** page shows the canaries and the state. Only checks that at least two agents saw up count as failing. When the canaries alone say so (no agent corroborates it), the alert is **critical** and WeManageIt's own downs are held for at most **15 minutes**; after that they count again and a second critical alert says so.
- **Agents that cannot reach Core** show as stale or offline on the Vantage Points page; their monitors fall back to the other vantage points, the *Server offline* alert covers the agent itself, and their buffered results arrive on reconnect.
- **Dead-man's switch.** When everything is down, including the agents, the [dead-man's switch](#notifications) is the backstop: an outside service notices that WeManageIt stopped.

### Watchers

Watchers tell people when WeManageIt itself is down or unreachable, which WeManageIt cannot say about itself. On the **Vantage Points** page, administrators choose 1–3 trusted uptime agents in priority order and, for each, the Alerters it may use. Only Alerters that are one plain HTTPS request qualify: webhook, template webhook, ntfy, Gotify, Slack, Discord, Telegram, Teams, Google Chat, Matrix, Pushover, PagerDuty and Opsgenie; never email.

- A watcher that has had no answer from WeManageIt for **3 minutes** sends through its Alerters: "web-01 cannot reach WeManageIt (https://manage.example.org) since 14:03 UTC: connection refused. From web-01: 41 monitors up, 1 down (mail.example.org)."
- It sends again **every 6 hours** while the outage lasts, and **once more** when WeManageIt answers.
- To avoid three copies, watcher 2 waits 2 minutes more and watcher 3 four. Before sending, a watcher tries the other watchers' WeManageIt addresses from its own network. If WeManageIt answers there, the outage is the watcher's own path and it sends nothing. Otherwise it sends, saying that higher-priority watchers may already have. A duplicate in a real outage is acceptable; silence is not.

**The trade-off.** A watcher keeps copies of its Alerters' addresses and tokens in its sealed plan, on the server it runs on. Anyone who controls that server's agent could read them. Give watchers only Alerters made for outage notices (a dedicated webhook or ntfy topic) that you would trust to that server; withdrawing its trust or revoking the agent removes its plan from use, and changing an Alerter's token in WeManageIt sends watchers the new one.

## Checking at scale

One Core runs the scheduler at a time, under a database lock, so a second Core replica would wait rather than check twice.

- **Spread:** checks are spread over each monitor's interval, so a restart does not fire every monitor at once.
- **Limits:** at most 256 checks run together (**Checks at once**, 8–4096). Some types have their own limit: real browsers 2, browser journeys 2, journeys 32, GameDig 8, ping 64, each database type 32. No single host:port gets more than 4 checks at a time.
- **Skipped checks:** a check still running when its next one is due skips that turn. The overview counts these, so an overloaded scheduler is visible instead of silently late.
- **Writes:** results are written in batches every second. A change of state is written at once, with its event.

Real-browser checks start a local Chromium (**Status Settings**, or `UPTIME_CHROMIUM`) or use a remote browser such as browserless. The local browser is driven over a pipe, never a debugging port another local process could reach. On Windows Core, use a remote browser.

What a real-browser check reaches is decided outside the browser, as for [browser journeys](JOURNEYS.md#browser-runner):

- Every connection is checked against the address it really goes to, after its name is resolved: the page itself, its redirects, frames, scripts and WebSockets. Cloud metadata addresses are refused unless the monitor allows them. A page on a public address reaches no private one; a page on a private address may load from its own network.
- The local Chromium goes through a proxy inside WeManageIt that lasts as long as the check.
- With a remote browser, WeManageIt makes the page's requests itself. The address must therefore be reachable **from WeManageIt**, not from the browser's container, and WebSockets and event streams do not work there. The browser has to allow private windows with their own proxy, as Chromium does.
- Some browsers change `http://` addresses to `https://` in a private window. The check then says so; start that browser with `--disable-features=HttpsUpgrades,HttpsFirstModeIncognito,HttpsFirstBalancedMode`.

GameDig runs in Deno with network access to the game server only: no files, environment or subprocesses.

## History and retention

Every check is kept for **14 days** by default (1–365). Statistics are kept longer: by minute for 26 hours, by hour for 92 days and by day for 5 years. Uptime over 24 hours, 30 days and a year, and the charts, read these statistics, so long ranges stay fast with many monitors. Old checks are pruned hourly in small batches. **Clear history** on a monitor removes its checks, its events only, or its statistics too. The steps of [journeys](JOURNEYS.md#runs) have their own days: 3 for passed runs, 30 for failed ones.

## Maintenance

A window silences the monitors it names, and a group includes its members. It can be:

| When | Settings |
|---|---|
| On until turned off | Turn it on and off by hand |
| Once | A start and an end |
| Every week | Weekdays and a time span |
| Every month | Days of the month (or the last day) and a time span |
| Every few days | A first date, an interval in days and a time span |
| Cron | A five-field cron expression and a duration |

Times are in the window's time zone. A span that ends before it starts runs past midnight. Recurring windows can be limited to a date range.

Windows reach beyond monitors:

- **Incidents.** A window can also cover servers, stacks, services and incident rules. Incidents about what it covers still open, but nobody is paged while it is on, and incidents still open when it ends are paged then ([Incidents](INCIDENTS.md#paging)). The Maintenance page picks monitors only; `targets`, `suppressPaging` and `pageAfter` (both on by default) are set through `/api/uptime/maintenance`.
- **Observe alert rules** can be muted during chosen windows, from the rule's editor ([Observability](OBSERVABILITY.md#alerting)).

## Monitoring what WeManageIt runs

Choose **In WeManageIt** types to watch your own infrastructure without typing addresses. Choose the server, then the container, workload or service, or choose the stack or server directly. The lists show only what you may read. The monitor stores IDs, so it follows renames. When the resource is removed, the monitor reports it as gone until you change or delete it.

## Docker socket proxy

For Docker hosts that are not WeManageIt environments, such as a NAS, someone else's server or a customer's host, WeManageIt can watch the containers with read-only access through a Docker socket proxy. Add them under **Status → Docker Sockets** (administrators only). **Infrastructure → Add environment → Docker host through a read-only socket proxy** leads there too. These hosts can be watched but not managed, so they never appear in Infrastructure.

For hosts you control, an agent is the better choice: it connects out to Core with mutual TLS, needs no open port, and can manage the host as well ([AGENT-SETUP.md](AGENT-SETUP.md)).

### Setting up the proxy

Run [`wollomatic/socket-proxy`](https://github.com/wollomatic/socket-proxy) on the host with a path allow-list of exactly what WeManageIt reads. The **Add host** dialog has this snippet with a Copy button:

```yaml
services:
  docker-socket-proxy:
    # Pinned by digest; update it deliberately.
    image: wollomatic/socket-proxy:1.13.1@sha256:3935b709275e4ec35d6ed5a5c4a1f0d01ed31eec5e7234efc3357ecd47689002
    restart: unless-stopped
    user: "65534:999"          # nobody, and the docker group's ID (getent group docker)
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges]
    command:
      - -listenip=0.0.0.0
      - -allowfrom=10.0.0.2/32 # WeManageIt Core's address as this host sees it
      # Only these GET paths; every other path and method is refused.
      - '-allowGET=/(v1\.[0-9]+/)?(_ping|version|info|containers/json|containers/[a-zA-Z0-9][a-zA-Z0-9_.-]*/json)'
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
    ports:
      - "10.0.0.5:2375:2375"   # a private address of the host, never 0.0.0.0
```

The allow-list must name paths, not sections. Proxies that only switch whole sections on, such as `tecnativa/docker-socket-proxy` or `linuxserver/socket-proxy` with `CONTAINERS=1`, pass every `GET` under `/containers`. That includes `/containers/{id}/archive` (any file in a container), `/containers/{id}/export` (its whole filesystem) and `/containers/{id}/attach/ws` (its live output). Test connection reports them as failures.

Bind the port to a private address that Core can reach, such as a LAN, VPN or WireGuard address. To reach the host across the internet, publish the proxy on `127.0.0.1` only. Then put a TLS terminator in front that requires a client certificate, and save the host as `https://` with that certificate, its key and, unless the server certificate is publicly trusted, the CA. The dialog includes a Traefik TCP router (a `HostSNI` rule and TLS options with `clientAuthType: RequireAndVerifyClientCert`) and a stunnel configuration (`verifyPeer = yes`).

The client certificate, key and CA are stored encrypted and never shown again. Leaving a field empty keeps the stored value, and **Remove the stored value** clears it. Every change and every test is recorded in Activity.

### Least privilege on both sides

The proxy refuses everything but reads of containers. Core does not rely on that. Its transport for these hosts sends only `GET` requests to `/_ping`, `/version`, `/info`, `/containers/json` and `/containers/{id or name}/json`, with or without a `/v1.xx` API version prefix. Anything else is refused inside Core before it is sent, whatever the proxy would allow: other methods, other paths, encoded slashes, query strings other than `all=1` on the container list, request bodies and other hosts. Requests have hard time limits, redirects are never followed, and the environment's HTTP proxy settings are ignored.

Container details include environment variables, which often hold secrets. This is why plain `tcp://` to a public address is flagged. It also counts as a plain path on **Settings → Security → Encryption**, and plain TCP on a private network counts as a warning there.

### Test connection

**Test connection** (or **Save and test** in the dialog) runs these steps, each with its state and a message:

| Step | Good | Problem |
|---|---|---|
| Reach the proxy | `/_ping` answers | It does not answer, or refuses `/_ping` (set `PING=1`) |
| Docker version | `/version` reports API 1.41–1.47 | Another API version is a warning: checks may still work |
| List containers | The container count | Refused (set `CONTAINERS=1`) |
| Refuses `GET /secrets` | 403 | Any other answer: the proxy passed it (set `SECRETS=0`) |
| Refuses `GET /images/json` | 403 | Any other answer (set `IMAGES=0`) |
| Refuses container file reads, exports and attach | `GET /containers/wmi-probe-does-not-exist/archive`, `/export` and `/attach/ws` each get 403 | 404: the proxy passed them to Docker; use a path allow-list |
| Refuses writes | `POST /containers/wmi-probe-does-not-exist/start` gets 403 | 404: "This proxy allows writes; set POST=0" |
| Encryption | TLS with a client certificate | Plain `tcp://` to a public address is red. Plain TCP on a private address, or TLS without a client certificate, is a warning |

The refusal probes are the only requests outside the allowlist that Core ever sends to these hosts. They are sent only by the test, through a separate path in the code. They name a container that cannot exist. A proxy that lets the POST through reaches Docker, which answers 404, so nothing starts. The result and its time are stored and shown in the host list.

### Monitors

A **Container** monitor's **Server** list shows Docker socket hosts beside WeManageIt servers. Choose one, then the container. Each check reads `/containers/{name}/json` through the allowlist: the monitor is up while the container runs and, with a health check, is healthy. A host that monitors still use cannot be deleted. Only administrators can point monitors at socket hosts.

## Who can do what

| | Viewers | Operators | Administrators |
|---|---|---|---|
| See monitors, history, maintenance and settings | Yes | Yes | Yes |
| Check now, pause and resume, set a manual monitor | No | Yes | Yes |
| Create, change and delete maintenance windows | No | Yes | Yes |
| Create, change, clone and delete monitors; tags, proxies and settings | No | No | Yes |
| Test a journey; see its screenshots | No | No | Yes |
| Docker socket hosts: add, change, test and delete | No | No | Yes |
| See vantage points and watchers | Yes | Yes | Yes |
| Change watchers, vantage defaults and canaries | No | No | Yes |

**Uptime monitors** is also a [resource permission](PERMISSIONS.md) kind: read, execute (check, pause, resume, manual state) and write (change, delete, clone, push token, saved responses). A team can own its monitors without being administrators, and in resource mode people see only the monitors they may read.

Secret settings are stored encrypted and never returned: passwords, tokens, headers, bodies, connection strings, keys, community strings and remote-browser addresses. The editor shows that a value is stored. Leaving it empty keeps it, and **Remove the stored value** clears it. Saved response bodies are encrypted too, and only people who may change the monitor can read them. Every change is recorded in Activity.

## API

See the [OpenAPI contract](openapi.json) under *uptime*:

- `GET /api/uptime/overview`, `GET /api/uptime/types`
- `GET`/`POST /api/uptime/monitors`, `GET`/`PUT`/`DELETE /api/uptime/monitors/{id}`, `POST /api/uptime/monitors/bulk`
- `POST /api/uptime/monitors/{id}/{pause|resume|check|status|clone|push-token}`
- `GET /api/uptime/monitors/{id}/{beats|stats|events|response|screenshot}`, `DELETE /api/uptime/monitors/{id}/beats`
- `/api/uptime/tags`, `/api/uptime/proxies`, `/api/uptime/maintenance`, `/api/uptime/settings` (with `canaries`)
- `GET`/`POST /api/uptime/docker-hosts`, `PUT`/`DELETE /api/uptime/docker-hosts/{id}`, `POST /api/uptime/docker-hosts/{id}/test`, `GET /api/uptime/docker-hosts/{id}/containers`
- `GET`/`PUT /api/uptime/vantage` (vantage points; the defaults), `GET`/`PUT /api/uptime/watchers`, `GET /api/uptime/monitors/{id}/vantage`
- `GET /api/uptime/monitors/{id}/journey-runs`, `GET /api/uptime/monitors/{id}/journey-runs/{run}`, `POST /api/uptime/journeys/test` ([Journeys](JOURNEYS.md#api))
- Agents: `POST /agent/v1/uptime/results` (signed), and the tasks `uptime-plan` and `uptime-probe`
- `/api/uptime/imports` and `GET /api/uptime/export` (Uptime Kuma; see [IMPORT.md](IMPORT.md#uptime-kuma))
- `GET`/`POST /api/push/{token}` (public)

Monitor settings use Uptime Kuma's field names in `spec` (`url`, `keyword`, `jsonQuery`, `acceptedStatusCodes`, `hostname`, `port`, `dnsResolveType`, `databaseConnectionString`, …).

## Verification

**Checkers** (`internal/probe`) are tested against in-process fakes: HTTP and TLS servers (redirects, client certificates, expected TLS alerts, OAuth 2 token endpoints, NTLM negotiation, HTTP CONNECT and SOCKS proxies), and TCP, DNS, NTP, SIP, Steam (A2S), RADIUS, SNMP v1/v2c/v3 (including RFC 3414 key vectors), SMTP, SFTP, WebSocket and Globalping servers. Also:

- **Data and messaging:** a PostgreSQL wire-protocol fake, Redis, Kafka (kfake), MQTT (mochi), RabbitMQ and gRPC (health, reflection and unary calls).
- **Browsers and games:** a DevTools fake for real browsers, including the pipe transport and deadlines, and GameDig in real Deno against a fake Source server.
- **Docker and agent-only:** Docker container states and the agent-only commands, with fakes.

ICMP ping's live test needs a host where unprivileged ping sockets are allowed. MySQL, SQL Server, Oracle and MongoDB are tested for parsing, failures and secret redaction, not against real servers.

**Module** (`internal/modules/uptime`) tests cover Kuma's important-beat rules, every maintenance strategy (time zones, crossing midnight, last day of the month, intervals, cron, date bounds), secret splitting, container states and durations.

**Server** test `TestUptime` drives the API against PostgreSQL:

- validation, sealed secrets kept on save, and version conflicts;
- retries to pending then down, and recovery;
- events and uptime statistics;
- tag filters, roles, pause and resume;
- push with Kuma's answers, including a new push monitor waiting its first interval;
- manual and group monitors;
- containers on a fake Docker engine;
- maintenance, the overview, deleting groups, bulk delete and audit records.

**Vantage points** are tested in three places. The agent package tests the sealed plan (refusing another agent's plan, a wrong digest or an older version; sealing again after a key renewal), the schedule, the ring and late upload in chunks, and the watcher's timings with a fake clock. The module tests every row of the consensus table, how agents are chosen, and canaries and degraded mode with a fake clock. The server test `TestStatusVantage` runs a real agent with `-uptime` against Core over TLS: its plan, results, an on-demand probe when Core's path fails (up with an Uptime path warning), a down verified by both points, an agents-only monitor, late results, watchers, defaults, canaries and the install option.

**Live acceptance (UPTIME-LIVE)** still needs:

- real targets of every type;
- a load run with thousands of monitors;
- ICMP from the container image;
- a real Chromium and remote browser;
- GameDig against real game servers;
- a real Core outage watched by two agents, with real deliveries from the watchers.
