# Firewall

**Security & Access → Firewall** is one place to see, and carefully change, how your agent-managed Servers are
protected. It shows the host firewall of each Server (which engines run, which one is in control, the rules in their own
words and in one common form), the addresses blocked across every source, and firewall events such as blocked
connections. It also reads the access logs of Traefik and Pangolin in front of your services, Cloudflare's security
events for your zones, and, where you turn it on, which addresses, ports, processes and containers each Server talks to.
**Intrusion Detection** shows what Suricata and Zeek see on the network. **Exposure** compares what each Server is
declared to expose with what it actually exposes, raises findings with an owner and an expiry, and can test it from
outside with an external scan. **Investigate**, **Logs**, **Reports** and **Alerts** bring it together: everything kept
about one address, Server or person; a search through every security event with saved hunts and exports; reports to
download or receive on a schedule; and the firewall's open alerts.

Use it to answer three questions: what is reaching my Servers, what is open that should not be, and what blocks the
addresses that attack them.

Reading changes nothing. This page changes only five things, each off until an administrator turns it on:
WeManageIt's own rules on a Server, in a place of their own in the engine you choose, through
[Rule Sets and Changes](#rule-sets-and-changes); WeManageIt's own rules on
[appliances and cloud firewalls](#appliances-and-cloud-firewalls); WeManageIt's own Suricata rule files, through [intrusion detection rule changes](#rule-changes); bans made by
[Active Response](#active-response), which go only through the [CrowdSec](CROWDSEC.md) and [Fail2ban](FAIL2BAN.md)
modules' own checks; and [Cloudflare changes](#cloudflare-changes): IP access rules and Under Attack mode that
WeManageIt made, each with an end date. No other rule is ever changed or removed: not UFW's, firewalld's, Docker's or
yours, nothing in a proxy, and nothing else in a Cloudflare zone. The [external scan](#external-scan) is
off until an administrator turns it on and only connects to ports. Everything else on the page, investigations, hunts,
reports, notes and the command line included, only reads.

This guide starts with the tabs, what is off by default and how changes are kept safe. Then it follows what is read and
each tab, and ends with privacy, rights, limits, settings, the command line and troubleshooting.

## Tabs

The tabs stand in groups: the overview, then rules, traffic, threats, records and setup. Tabs that do not fit are under
**More** at the end of the row, under their group's name.

| Tab | What it shows | Who |
| --- | --- | --- |
| Overview | Servers read, Servers that cannot be read, Servers with conflicts, blocked addresses and blocks in 24 hours; each Server's state, controlling engine, engines, rule count and freshness; blocked and allowed events per hour; engine health; top blocked sources and ports; recent events; the [posture score](#posture-score) and what lowers it; what WeManageIt can do with each engine | Everyone who sees the Firewall |
| Blocks | Every blocked address or range, merged across sources, with the Servers and sources blocking it and why (the chain, set or jail). Search for an address or a range, such as `203.0.113.0/24`, or filter by source. A source that does not answer is named above the list | Everyone |
| Rules | One Server at a time: its engines with their versions and default policies, its rules in evaluation order with counters and the native rule, the ports Docker publishes, [conflicts](#conflicts), its recent events, and **Managed Rules** (see [Applying a change](#applying-a-change)). | Read access to the Server |
| Devices | Appliances and cloud firewalls, their rules and their rule set; see [Appliances and Cloud Firewalls](#appliances-and-cloud-firewalls) | Administrators |
| Traffic | Who each Server talks to, with saved views; see [Traffic](#traffic) | Everyone, for Servers they may read |
| Pangolin and Proxy | Proxies read, requests, server errors, refused requests and the mean response time; each Server's proxy state, log and freshness, and **Collection**; requests per minute (last hour) or per hour (24 hours or 7 days), answered and refused; routers with their rates, 5xx share and response time; top paths, user agents and refused clients; warnings when server errors or refused sign-ins jump well above their usual level (at least 20 in 15 minutes and five times the previous day's rate); the latest refused requests. See [Pangolin and Traefik](#pangolin-and-traefik) | Everyone |
| Exposure | Findings, the map and its table, expected ports and external scans; see [Exposure](#exposure) | Everyone |
| Network Paths | How each listening service is reached (proxy, proxy with sign-in, mesh, direct, local only or internal), its declared intent, findings where they differ, and how Servers and Proxmox guests reach out; see [Network Paths](NETWORK-PATHS.md) | Everyone, for Servers they may read; intents and accepting need the Exposure Review right |
| Rule Sets | Rule sets, the Servers and groups they are bound to and recent changes; **Compare Servers** (see [Comparing Servers](#comparing-servers)); see [Rule Sets and Changes](#rule-sets-and-changes) | Everyone; changes need the right |
| Intrusion Detection | Suricata and Zeek alerts, signatures, fingerprints, DNS anomalies and rule changes; see [Intrusion Detection](#intrusion-detection) | Everyone, for Servers they may read |
| Threat Intel | Feeds, their state and entries, the standing of networks and countries, recent matches and **Look Up**; see [Threat Intel](#threat-intel) | Everyone |
| Active Response | Rules with their mode and last run, bans in force, and every response (banned, would ban, protected, held, expired, undone) with **Undo**; it updates as bans happen, and **Pause** stops that. See [Active Response](#active-response) | Everyone, for rules they may read |
| Investigate | An address, a Server or a person, and the top attackers; see [Investigate](#investigate) | Everyone; a person is for administrators |
| Logs | Hunts through every security event, saved hunts and exports; see [Logs](#logs) | Everyone |
| Reports | Reports to build now or on a schedule, and kept reports; see [Reports](#reports) | Everyone; schedules need the right |
| Alerts | Open firewall, CrowdSec and Fail2ban alerts; see [Alerts](#alerts) | Everyone |
| Cloudflare | Connections and their zones with status, plan and security level; blocked, challenged and rate-limited requests and their hourly trend over 24 hours; top rules, countries, hosts, paths and sources; the latest events; [bot scores and a DNS audit](#bot-scores-and-dns-audit) of each zone; [Cloudflare changes](#cloudflare-changes) and the rules WeManageIt made | Administrators |
| Log Inputs | Firewalls that only send logs; see [Log Inputs](#log-inputs) | Administrators |
| Settings | See [Settings](#settings) | Administrators |

The Firewall page is one Section (`security-access/firewall`): administrators hide or lock it, with all its tabs, like
any other page. Its alerts and report notifications belong to the same Section.

### Posture Score

The Overview scores how well each Server's firewall is set up, from 0 to 100, and shows the average. Every Server starts
at 100, and each reason takes points off:

| Reason | Points |
| --- | --- |
| Incoming traffic that no rule allows is let in | 30 |
| Each open [exposure finding](#findings): high, medium, low | 15 (at most 45), 5 (at most 15), 1 (at most 5) |
| WeManageIt's rules are missing from the Server | 15 |
| The rules on the Server differ from its rule set | 10 |
| [Conflicts](#conflicts) between firewall engines | 10 |
| The firewall could not be read for a day | 10 |

It judges the setup, not the attacks: being attacked costs nothing. A Server whose firewall was never read has no score
and does not count towards the average. You see only the Servers you may read, so your average may differ from someone
else's.

### Conflicts

The page warns when:

- UFW and firewalld are both active;
- Docker publishes ports while UFW or firewalld controls the host (Docker's rules come first, so those ports are open
  whatever UFW or firewalld say);
- legacy iptables rules sit beside nftables rules (both apply, in an order that is hard to see);
- UFW is installed on a Proxmox VE host (both write the same tables; remove UFW from Proxmox hosts).

On a Proxmox VE host the Proxmox VE firewall is named the controlling engine; the nftables or iptables rules it writes,
and WeManageIt's own table, are not counted as a second manager.

## Off by Default

Reading the host firewall, its log, the proxies' access logs and the security events starts as soon as a Server meets
[what the agent needs](#what-the-agent-needs). Everything below stays off until someone turns it on:

| What | Turn it on | Who |
| --- | --- | --- |
| Traffic sampling | **Collection** on the Server: **Sample Traffic** (see [Traffic](#traffic)) | **Firewall Data Collection** right and write access to the Server |
| Names from DNS answers | **Collection**: **Note Names From DNS Answers** | As above |
| Country and network lookups | Settings: **GeoIP** (see [GeoIP](#geoip)) | Administrators |
| External scans | Settings: **External Scans** and a **Vantage Point** whose agent runs with `-exposure-scanner` (see [External scan](#external-scan)) | Administrators turn it on; the **External Exposure Scans** right starts scans |
| Rule changes | Settings: **Rule Changes**, and the agent started with `-firewall-manage` (see [Rule Sets and Changes](#rule-sets-and-changes)) | Administrators turn it on; the **Firewall Rule Changes** right applies |
| Changes on appliances and cloud firewalls | Settings: **Rule Changes**, and **Allow Changes** on the device (see [Appliances and Cloud Firewalls](#appliances-and-cloud-firewalls)) | Administrators |
| Log inputs | **New Log Input** (see [Log Inputs](#log-inputs)) | Administrators |
| Active response bans | Settings: **Active Response** (rules start in **Dry Run**; see [Active Response](#active-response)) | Administrators turn it on; the **Firewall Active Response** right enforces rules |
| Cloudflare changes | Settings: **Cloudflare Changes**, and **Allow Changes** on a connection (see [Cloudflare changes](#cloudflare-changes)) | Administrators |
| Threat intel feeds | **Add Feed**, then turn the feed on (see [Threat Intel](#threat-intel)) | Administrators |
| Intrusion detection | Install the Suricata (and Zeek) add-on on a Server (see [Setting it up](#setting-it-up)) | Who may install add-ons |
| Intrusion detection rule changes | Settings: **Rule Changes for Intrusion Detection**, and the agent started with `-ids-manage` (see [Rule changes](#rule-changes)) | Administrators turn it on; the **Intrusion Detection Rules** right applies |
| Packets behind alerts | **Collection**: **Keep Packets** | **Firewall Data Collection** right and write access to the Server |
| Reverse DNS lookups | Settings: **Allow Reverse DNS Lookups** (see [Investigate](#an-address)) | Administrators turn it on; the **Firewall Investigations** right looks up |
| Scheduled reports | **Schedule Report** on the Reports tab (see [Scheduled reports](#scheduled-reports)) | **Firewall Investigations** right |

Traffic, the proxy access log and intrusion detection can also be turned off per Server in **Collection**, and every
event source can be turned off in the settings.

## Safety Model for Changes

Every change this page can make goes through the same guards. Which ones apply to each kind of change (changes on
[appliances and cloud firewalls](#appliances-and-cloud-firewalls) follow the rule changes column, with the differences
named there):

| Guard | Rule changes | IDS rule changes | Active response | Cloudflare changes | External scans |
| --- | --- | --- | --- | --- | --- |
| Off until an administrator turns it on (the kill switch) | **Rule Changes** | **Rule Changes for Intrusion Detection** | **Active Response** | **Cloudflare Changes** and the connection's **Allow Changes** | **External Scans** |
| The agent must allow it, and Core cannot turn that on | `-firewall-manage` | `-ids-manage` | The engine's own module | | `-exposure-scanner` |
| Preview first, changing nothing | **Preview Change**: the exact difference | **Preview Change** and its digest | **Dry Run** and **Preview** | Preview of each zone | **Preview** of every address and port |
| Typed confirmation | The Server's and rule set's names | The Server's and rule set's names | The rule's name | The address, zone or connection | Every address |
| Recent sign-in (step-up) | Yes | Yes | Yes | Yes | Yes |
| [Change Calendar](CHANGE-CALENDAR.md) | `firewall.rules.apply`, except isolating a Server | Yes | Each ban | Yes | `firewall.exposure.scan` |
| [Approvals](APPROVALS.md) | Broad changes (a setting) | Broad changes (a setting) | Enforcing, always by default | Changes that block more, always by default | Broad scans and addresses proven one way only |
| Lock-out check | Management paths checked by Core and again by the agent | Refused when Suricata runs inline | Never Ban and protected addresses | Never Ban and protected addresses | Only Core-verified public addresses |
| Rollback window | The agent restores the previous rules unless confirmed | The agent restores the previous rules unless confirmed | **Undo**; bans end with their duration | Every rule has an end date | **Stop** |
| Audit | Request, approval, apply, confirmation and rollback, with the difference | Every change, with a bounded diff | Every ban and undo | Each zone's outcome | Every step |

By default whoever asks for a change cannot approve it. Turning a kill switch off refuses changes that wait, rolls back
rule changes still in their window and stops pushing to Cloudflare; what was already done ends as usual (bans with their
duration, Cloudflare rules at their end date).

The protected addresses are the same everywhere: the Never Ban list, the management networks, WeManageIt's public
address, the addresses of the machine Core runs on, the public addresses your Servers' agents report or connect from,
the addresses administrators and operators signed in from in the last day, and Cloudflare's edge ranges.

Nothing in Investigate, Logs, Reports, Alerts, the command line or the MCP tools can change a Server or an outside
service. **Block in** with the name of a Cloudflare connection, on an address page, opens the same guarded Cloudflare dialog as the Cloudflare tab.

[Detections](DETECTIONS.md) runs detection rules over the events and traffic described here, and keeps its hits for as
long as, and with addresses truncated like, the events.

## What Is Read

The agent reads, on the host:

| Engine | How | What |
| --- | --- | --- |
| nftables | `nft -j list ruleset` | Tables, chains with their hooks and default policies, rules, sets and their members |
| UFW | `/etc/ufw/ufw.conf`, `/etc/default/ufw`, `user.rules`, `user6.rules` | Whether UFW is on, its default policies, its rules and their comments |
| iptables and ip6tables | `iptables-save -c`, `ip6tables-save -c` | Chains, default policies, rules and their counters, and the backend (nf_tables or legacy) |
| firewalld | `firewall-cmd --state`, `--list-all-zones` | Active and default zones with their target, services, ports, sources and rich rules |
| Docker | Docker's chains in the rules above, and the containers' published ports | Ports Docker publishes past the host firewall |
| Proxmox VE firewall | `/etc/pve/firewall/cluster.fw`, the node's `/etc/pve/nodes/<node>/host.fw`, each Guest's `/etc/pve/firewall/<vmid>.fw`, and whether `pve-firewall` or the nftables-based `proxmox-firewall` runs | Enable state, default policies and log levels per level (datacenter, node, Guest, shown as scopes), rules with security groups expanded, IP sets and aliases |
| Fail2ban, CrowdSec | Detected only | Their bans come from the Fail2ban module and the [CrowdSec](CROWDSEC.md) module |

Every command is fixed and read-only, run without a shell. Rules the common form cannot fully express (a negated
match, an unusual statement) are shown in their own words and marked **Not fully expressed**.

The agent also reads new lines of the firewall log (`/var/log/pve-firewall.log` on Proxmox VE hosts, `/var/log/ufw.log`, else `kern.log`, `messages` or `syslog`) from
where it stopped last time, at most 1 MiB and 500 lines per read; when there are more, it keeps an even sample and
each kept line counts for the ones left out.

The Proxmox VE firewall is changed from the cluster's **Firewall** tab on the Proxmox page, with its lockout guard and
the agent's automatic rollback (see [Proxmox VE](PROXMOX.md#firewall)); this page only reads it. When no inbound log
level is set, the Proxmox VE engine says logging is off and no events come from it.

See [Firewall Engines](FIREWALL-ENGINES.md) for engine support and for adding sources.

### What the Agent Needs

- **Host management** turned on for the Server (the Server's **Host** tab).
- The agent started with `-host-root`, and in the host's network namespace: run its container with
  `network_mode: host`, `pid: host` and `cap_add: [NET_ADMIN]` (listing rulesets needs it), or use the native agent. In
  its own network namespace the agent would read its container's firewall, not the host's, so the page says **Cannot be
  read** and how to fix it.
- An agent of this version. An older agent answers that it does not know the request, and the page says to upgrade it.

## How Fresh It Is

Live views stay within 5 seconds of the Server:

- While you look at **Overview**, a Server's **Rules** or **Traffic**, the page asks again every 1, 2, 3 or 5 seconds
  (2 by default; your choice is kept in this browser). Each time, Core reads a Server again when what it has is older
  than your interval (traffic: 5 seconds at the most, the agent's own limit being one sample every 4 seconds). **Pause**
  stops this; the page also stops while its browser tab is hidden.
- Every Server is also read in the background every minute (a setting).
- Each view shows **Updated N s ago**. Past 5 seconds it says **Stale** and why: not read yet, the agent is offline,
  the Server cannot be read, or live reads are off in the settings.

**Read Now** on the **Rules** tab reads the Server at once. It changes nothing, so read access to the Server is enough.

When a read fails, the last rules stay on the page, marked with the failure and when they were read.

Sources with their own schedule (Fail2ban and CrowdSec reads, Cloudflare, external scans, threat intel syncs, GeoIP
updates and reports) say how fresh they are; see [Firewall Engines](FIREWALL-ENGINES.md#freshness).

## Security Events

Firewall log lines, ruleset changes, Fail2ban's bans and expiries, and other sources' events are kept in one event
store, each with its time, source, action, addresses, port, rule and Server. The **Recent Events** panels and
`GET /api/firewall/events` read it, newest first by when the event happened (an event that arrives late takes its
place by time). `before` takes the ID of the last event shown to read the next page.

CrowdSec's active decisions (left out: simulated ones and community blocklists) appear on **Blocks** and as `ban`
events. Refused proxy requests are `traefik` or `pangolin` events (`denied`, `auth_failed`, `rate_limited`) with the
host, method, path and status; Cloudflare's are `cloudflare` events (`block`, `challenge`, `rate_limited`, `allow`,
`log`) with the rule that matched. New destinations are `netflow` events (`new_destination`).

Each source has a budget of events per minute (6,000 by default); beyond it, events are sampled and each kept event
counts for the ones left out. Each source can be turned off in the settings.

## Pangolin and Traefik

On each Server with host management, the agent reads Traefik's access log, which Pangolin writes too (Pangolin runs
Traefik). It looks, in order, at:

1. the file chosen for the Server (see **Collection** below);
2. the usual places: `/var/log/traefik/access.log`, `/var/log/traefik/access.json`, `/var/log/traefik.log` and
   `/opt/traefik/logs/access.log`, read through `-host-root` (for Pangolin, choose the file its Traefik writes);
3. the output of a running Traefik container (Traefik writes its access log to standard output by default).

A file is read only when neither it nor a directory on the way to it is a symbolic link, so that whoever may write below a
log directory does not choose what the agent reads. Give the path the link leads to instead.

Both of Traefik's formats are read: JSON (`accessLog.format=json`, read best) and the common log format. Turn the access
log on in Traefik's static configuration (`accessLog: {}`); headers are not needed, though `User-Agent` is shown when
Traefik keeps it (`accessLog.fields.headers.names.User-Agent=keep`). If a `fosrl/pangolin` container runs on the
Server, its requests are Pangolin's.

Each read starts where the last one stopped (a file is followed by its inode and offset, so rotation is noticed) and
takes at most 4 MiB. The agent sends:

- per-minute counts per router (a Pangolin resource or Traefik router): requests, 2xx to 5xx, denied (403), sign-ins
  refused (401), rate limited (429), bytes and response time;
- the most frequent paths, user agents and refused clients each minute (ten of each);
- refused requests (401, 403 and 429) as security events, at most 500 per read, an even sample beyond that.

Query strings are dropped from paths before anything leaves the Server, and whole log lines never leave it.

Proxy metrics use the prefix `wmi_proxy_`; see [Metrics](METRICS.md).

### Collection

**Collection** on the **Pangolin and Proxy** tab chooses, per Server, whether the access log is read (on by default)
and from which file. The file must be below `/var/log`, `/opt` or `/srv` and end in `.log` or `.json`; links are
refused. The dialog lists what changes and asks before saving. Changing it needs write access to the Server and the
**Firewall Data Collection** right (or administrator), is refused when someone else changed it since you opened it,
and is audited. A new file is read from its end.

## Cloudflare

Administrators add a **Cloudflare connection** on the **Cloudflare** tab: a name and an API token with **Zone Read**
and **Analytics Read** on the zones to watch. The token is stored encrypted, never shown again, never written to the
audit trail or the logs, and only ever sent to `api.cloudflare.com`; private and internal addresses are refused.

Every 5 minutes (a setting), Core reads each connection's zones (status, plan, paused) and their security level, and
the zone's security events from Cloudflare's GraphQL Analytics API (the `firewallEventsAdaptive` dataset): WAF and
custom rule matches, rate limits, bot and security level challenges, with the client address, country, network, host,
path, rule and action. The first read goes back an hour; later reads continue where the last stopped, at most a day
back. Each event is kept once, by its Ray ID. Cloudflare keeps these events for a time that depends on the zone's plan.

**Read Now** reads a connection at once. A token Cloudflare refuses is shown as **Read failed** with the reason.

### Bot Scores and DNS Audit

Once an hour WeManageIt also reads, for the zone chosen under **Zone** on the Cloudflare tab:

- **Bot Scores**: how many of the last 24 hours' requests were automated, likely automated, likely human, known good
  bots or not scored. Cloudflare gives scores only with its Enterprise Bot Management; without it the panel says so.
- **DNS Audit**: what looks wrong in up to 5,000 of the zone's records, at most 200 findings. It names records that point
  to a name that no longer exists (somebody else could register it), records that show the address behind a proxied one,
  private addresses, wildcards, and missing or weak SPF, DMARC and CAA records. To find names that no longer exist, Core
  looks up at most 200 of them in DNS.

Both only read.

### Cloudflare Changes

With **Cloudflare Changes** on in the settings and **Allow Changes** on for a connection (confirmed by typing its
name, after a recent sign-in), administrators can, on the **Cloudflare** tab:

- **Block Address**: add an IP access rule that blocks or challenges an address or a range on chosen zones, for 1 to
  720 hours (24 by default). Cloudflare takes single addresses, IPv4 /16 and /24, and IPv6 /32, /48 and /64.
- **Under Attack**: turn on Under Attack mode on chosen zones for up to 24 hours (a setting, at most 168). Every visitor
  sees a check first, so API clients and monitors that cannot pass it fail meanwhile.
- **Push CrowdSec Bans**: keep CrowdSec's active bans as access rules on chosen zones, at most 1,000, each removed when
  CrowdSec's decision ends. Simulated decisions, community blocklists, protected addresses and ranges wider than an
  IPv4 /24 or an IPv6 /48 are left out (use **Block Address** for a wider range). A ban Cloudflare refuses, such as an
  address the zone already has its own rule for, is asked for again only after an hour. CrowdSec also offers its own
  Cloudflare bouncer, which uses Cloudflare Workers; use one or the other on a zone.
- **Remove**: remove access rules WeManageIt made, restore a zone WeManageIt put in Under Attack mode, or stop pushing.

Every change shows a preview first and is confirmed by typing the address, the zone or the connection it names. It
needs a recent sign-in, the change calendar and, for changes that block more, an approval (always by default; a
setting). Addresses on the Never Ban list, your own, WeManageIt's, Core's, your Servers', those administrators and
operators signed in from, the management networks and Cloudflare's own edge ranges are never blocked; a block that
waited for approval is checked again before it runs. Each zone's outcome is audited.

Every access rule WeManageIt makes carries a note starting `WeManageIt` with its own ID and end date. At the end date,
WeManageIt removes the rule, but only while the note is unchanged: a rule edited or removed in Cloudflare is left
alone and marked **Changed in Cloudflare**. Under Attack mode is restored to the level it replaced, but only while the
zone is still in Under Attack mode. Nothing else in a zone is ever changed.

The token then needs **Zone Firewall Services Edit** (access rules) and **Zone Settings Edit** (security level) as
well as the read permissions above. Turning **Cloudflare Changes** or a connection's **Allow Changes** off is the kill
switch: changes waiting are refused and pushing stops. Rules already made stay until their end date, when they are
removed as usual. A connection with WeManageIt rules still active cannot be removed.

## Traffic

The **Traffic** tab shows who each Server talks to: totals and a per-minute or per-hour series, the remote addresses
with the most traffic (with the names DNS gave them, their country and network, and their ports), the busiest ports,
processes, container egress, countries and networks, new destinations, and a flow explorer you can narrow by address
or range, port and process. Choose a period of an hour, 24 hours or 7 days, and move **Window Ends** back to see an
earlier window. **Talks To** on a Server narrows the tab to that Server.

Traffic is **off by default** on every Server. Turn it on per Server with **Collection** (on the **Traffic** or
**Pangolin and Proxy** tab): **Sample Traffic**, **Sample Every** (5 to 60 seconds, 15 by default) and **Note Names
From DNS Answers**. The same rules apply as for the access log: write access to the Server and the **Firewall Data
Collection** right, a list of what changes, a check that no one else changed it meanwhile, and an audit entry.

### Saved Views

**Save View** keeps the period, Server, direction and filters of the Traffic tab under a name, at most 50 per person.
Choose it under **View** to see the same again. Holders of the **Firewall Investigations** right and administrators can
share a view. A shared view shows each person only Servers they may read, and a view of a Server someone may not read is
not listed for them.

### How It Is Sampled

Each sample, the agent reads, without a shell and with fixed arguments:

- the kernel's connection tracking table (`/proc/net/nf_conntrack`, else `conntrack -L -o extended`), with byte and
  packet counters when the kernel keeps them;
- the socket tables (`/proc/net/tcp`, `tcp6`, `udp`, `udp6`) and, at most every 30 seconds, which process and
  container own each socket (`/proc/<pid>/fd`, `comm` and `cgroup`);
- Docker's container list, to name published ports' containers (`project/service` for Compose);
- with **Note Names From DNS Answers**, the DNS answers the Server receives (UDP source port 53 only, filtered in the
  kernel), keeping only name and address pairs. This needs `CAP_NET_RAW` and runs only on Linux.

It sends per-minute totals per direction (outgoing, incoming, local or forwarded), protocol, remote address, port,
process and container. Packet contents never leave the Server, and nothing is captured but DNS answers.

The sampler has hard limits on the agent, whatever Core asks: at most 2,000 records and 500 names per sample, 50,000
tracked connections, 32 MiB of connection table, 250 ms of work per sample (the rest of the table waits for the next
one), and one sample every 4 seconds. DNS watching keeps at most 4,096 names, reads at most 200 answers a second, and
stops by itself when Core has not asked for a while. When a sample hits a limit, the tab says totals may be low.

Core samples each Server at its interval. While someone watches the Traffic tab with the window ending now, it samples
every 5 seconds, and the tab shows how fresh it is, with **Pause** and **Resume**; it stops while the browser tab is
hidden.

Without byte counters (`net.netfilter.nf_conntrack_acct=0`, the default on many systems) the tab counts connections
only and says so. Turn them on with `sysctl -w net.netfilter.nf_conntrack_acct=1`.

### New Destinations

For the first day after sampling starts, the Server's destinations are learnt. After that, a network (/24 for IPv4,
/48 for IPv6) and port a Server has not talked to before is a `new_destination` event from the `netflow` source, with
the process or container that opened it; at most 50 per sample.

### Metrics

Traffic metrics use the prefix `wmi_netflow_` (`wmi_flow_` belongs to Automation Flows); see [Metrics](METRICS.md).

## Exposure

The **Exposure** tab answers one question per Server: what can the internet reach, and is that what you meant?

### What Is Observed

- **Listening ports.** Every 5 minutes (a setting), and every 5 seconds while someone presses **Read Now**, the agent
  reads the host's socket tables (`/proc/net/tcp`, `tcp6`, `udp`, `udp6`) with the process and container that own each
  listening socket, and the addresses of the network interfaces that are up. No command runs; at most 2,000 sockets
  and 256 addresses are sent. It needs the same as the firewall read: host management, `-host-root` and the host's
  network namespace.
- **Published ports**, from the firewall read: what Docker publishes and on which address.
- **Traefik routers**, from the labels of the Server's containers: each router's `Host(...)` names and whether it
  serves TLS.
- **Pangolin routes**, from the plugins that report which workloads they expose, and at which level.
- **Cloudflare DNS records**: the A and AAAA records of each zone, read with the Cloudflare connection. The token needs
  **DNS Read** for this; without it the zone says so and the rest of Cloudflare still works.
- **Open from outside**, from the latest [external scan](#external-scan) of the last 30 days.

### What Is Declared

- **Expected Ports**: the ports you say a Server is meant to expose, with a note. Change them with **Expected Ports**
  on the Server (the **Exposure Review** right and write access to the Server, or administrator; audited).
- The proxy's own entry: ports 80 and 443 on a Server where Traefik or Pangolin runs.

### The Map and Its Table

The map draws the internet, DNS names (proxied through Cloudflare or DNS only), each Server's verified addresses, its
ports and the process or container behind each port, and proxy routes to containers. Every port says in words whether
it is **Declared and Observed**, **Observed Only** or **Declared Only** (on the map, shortened to **Expected**,
**Unexpected** or **Not Seen**, and a declared port that is not seen is outlined); colour only repeats it. The map
works with the keyboard (arrow keys move between nodes), and **Table** shows the same in rows: Server, port, bound to,
process, observed, declared, status and the latest result from outside.

### Findings

| Finding | When | Severity |
| --- | --- | --- |
| Unexpected Open Port | The external scan found a port open that is not expected | High |
| Unexpected Listening Port | A Server with a public address listens on every address, or a public one, on a port that is not expected (and the latest scan did not find it closed) | Medium |
| Service Exposed Outside the Proxy | Docker publishes a container's port on a reachable address on a Server where a proxy fronts services, so the port bypasses the proxy | Medium; high when the container also has a proxy route |
| Certificate Expiring | A certificate the scan read expires within 21 days (a setting) | Medium; high once expired |
| DNS Reveals the Origin | A DNS-only A or AAAA record points at a Server's verified address while proxied records hide the same Server | High |

A finding stays open while it is observed and is resolved when it no longer is; it opens again if it comes back. Each
finding has an **owner**, a **status** (open, acknowledged, suppressed or resolved) and a note. **Acknowledge** (with an
optional end date) and **Suppress** (with an end date, at most a year ahead) hold it; when the end date passes, or the
finding becomes more severe (a port that only listened is found open from outside), it opens again. Changing a finding
needs the **Exposure Review** right and execute access to the Server (or administrator), the version you opened, and is
audited. An open finding raises a **Firewall exposure finding** alert (critical for high, warning for medium); it is
resolved when the finding is resolved, acknowledged or suppressed. See [Alerts](ALERTS.md).

### External Scan

The external scan connects, from outside, to the ports of your own Servers' public addresses and reports which answer.
It is **off by default**.

**Where it runs from.** One Server, the **vantage point**, chosen in the settings, makes the connections through its
agent. That agent must be started with `-exposure-scanner` (see [Agent setup](AGENT-SETUP.md#external-exposure-scans)),
which WeManageIt cannot turn on. Core never scans by itself: it usually sits inside the same network as the Servers it
manages, so what it reaches says little about the internet. "External" means as seen from the vantage point, so put
it somewhere the internet's view is honest: a small server at another provider, outside your Servers' networks and
firewalls' allow lists. The scan shows the address it scanned from, and the preview warns when the vantage point shares
a /24 (IPv4) or /48 (IPv6), or a network (with GeoIP), with a target: results may then show internal reachability. The
vantage point never scans itself.

**What it may target.** Only public addresses Core verified as a Server's own, never an address or a name someone
types:

- **Connection**: the Server's agent connected to Core from that address directly (HTTPS ending at Core, no proxy in
  between) in the last 10 minutes. A TCP handshake from the address reached Core, so it routes to the Server. Behind a
  reverse proxy the connecting address is the proxy's, so it is not kept.
- **Interface**: the authenticated agent reports the address on one of the Server's network interfaces that is up.

Only an address proven both ways is the Server's own beyond doubt. A scan with an address proven one way only always
waits for approval, whatever the policy: whoever controls a Server could make its agent report an interface address
that is not its own, and an address seen only as where the agent connects from may be a NAT gateway or load balancer
that other hosts share (behind a cloud provider's one-to-one NAT the public address is seen only this way).

An address two Servers claim is refused. Private, loopback, link-local, shared (carrier-grade NAT), documentation,
benchmarking, multicast, reserved, NAT64, 6to4, Teredo, IPv4-compatible (`::a.b.c.d`) and IPv4-translated addresses,
IPv6 protocol assignments (`2001::/23`) and segment routing, and cloud metadata and platform services (such as
169.254.169.254 and 168.63.129.16) are refused by one explicit list that Core and the agent both apply.

**Names cannot redirect it.** Nothing in the scan resolves a name. Names from Cloudflare records and Traefik routers
are sent only as the TLS server name, to read the right certificate; the agent connects to IP addresses only and
refuses a name as a target. When each Server's turn comes, Core checks its addresses again (a fresh read of its
interfaces; the agent's direct connection in the last 10 minutes) and skips any address for which a proof the preview
showed no longer holds, or whose interfaces cannot be read again then. The scan runs at the rate and concurrency the
preview showed. Only what the vantage point reports for the addresses and ports asked about is kept.

**Starting one.** **Scan From Outside** on the Exposure tab:

1. Choose Servers and ports: **Common** (48 well-known ports), **Observed** (what the Server listens on, publishes or
   expects, with 80 and 443 behind a proxy) or **Custom** (at most 1,024).
2. **Preview** lists every address with its proof, ports and TLS names, what is refused and why, the port count, how
   long it takes at the rate, and whether it needs approval.
3. **Start Scan** asks you to confirm every address by name, then for a recent sign-in. The change calendar is asked
   (kind `firewall.exposure.scan`), and a broad scan (more than one Server or more than 100 ports), a scan with an
   address proven one way only, or any scan when the policy says **Always**, waits for [Approvals](APPROVALS.md); by
   default whoever started it cannot approve it.

One scan runs at a time. The vantage point's agent scans one Server at a time, with at most 20 connections a second
(10 by default), 8 at once (4 by default), 3 seconds per connection and 180 seconds per Server, at most 16 addresses
and 1,024 ports an address; these limits hold on the agent whatever Core asks. It makes a TCP connection and, with
**Read Banners**, reads the first line a service sends; on TLS ports it completes a handshake to read the certificate.
It sends nothing else.

**Stopping.** **Stop** on a scan stops it within about 5 seconds. Turning **External Scans** off in the settings is the
kill switch: every waiting and running scan stops, and no new one starts. The request, denials, approval or rejection,
start, each Server's turn, addresses skipped and why, stop and finish are all in the audit trail.

The **External Exposure Scans** right lets someone who is not an administrator preview, start and stop scans of Servers
they may run things on, from a vantage point they may run things on.

## Rule Sets and Changes

A **rule set** is the rules you want on a Server, declared in WeManageIt. Each rule set is written for one engine, and
WeManageIt keeps its rules in a place of their own there:

| Engine | Where WeManageIt's rules are | After a restart |
| --- | --- | --- |
| WeManageIt's own nftables table (the default) | The table `inet wmi_managed` | Gone until applied again |
| iptables and ip6tables | The chains `WMI-INPUT`, `WMI-OUTPUT` and `WMI-DOCKER`, jumped to first from `INPUT`, `OUTPUT` and Docker's `DOCKER-USER` | Gone until applied again, unless you save the ruleset yourself |
| CSF, APF | The same chains, loaded again by the engine's own hook script | Loaded again with CSF or APF |
| UFW | Marked lines in `/etc/ufw/before.rules` and `before6.rules`, after UFW's own first rules and before yours | Loaded again with UFW |
| firewalld | Two policies, `wmi-managed-in` and `wmi-managed-out` | Loaded again with firewalld |

In its own table, loopback and established connections are always allowed, and the output chain allows by default.
Because every table must allow a packet for it to pass, this table can only narrow what the Server's other firewalls
allow, never open what they drop. In the other engines WeManageIt's rules come first, and traffic none of them decides
goes on to the engine's own rules and default. There an allow rule does open a port that the engine would refuse.

**Ports Docker publishes** are forwarded traffic, which rules for incoming traffic never see. Choose **Published
Container Port** for a rule to filter them: WeManageIt's own table does so in its forward chain, and iptables, CSF and APF
through `DOCKER-USER`. UFW and firewalld do not filter those ports, so a rule set for them refuses such a rule. Without
one, a published port stays open whatever the rule set says, and the preview warns about it.

### Rule Sets

**Rule Sets** (a tab) lists rule sets with each rule in words, the Servers and groups each is bound to and whether each
Server is **In Sync**, **Not Applied**, **Drifted**, **Missing** or **Changing**. A Server has one rule set; binding it
to another moves it. A rule allows, drops or rejects traffic coming in, going out or going to containers, by protocol (TCP, UDP, ICMP, ICMPv6 or any),
ports and port ranges, remote addresses and networks, and interface; each has an ID and an optional comment. Every
value is checked: nothing typed reaches the Server as text, and at most 500 rules, 64 addresses and 32 port ranges a
rule are allowed. Saving a rule set changes nothing on any Server.

Templates to start from:

- **Default Deny Inbound**: incoming traffic to the host no rule allows is dropped; SSH on port 22 (from the
  management networks when set), ping, IPv6 neighbour discovery and containers reaching the host are allowed.
- **SSH From Management Addresses**: SSH on port 22 from the management networks only; everything else unchanged.
- **Game Server Ports**: default deny inbound with a TCP and UDP port range open, such as a game server's allocations.
- **Pangolin and NetBird Ports**: default deny inbound; web (80 and 443), WireGuard (UDP 51820 and 21820), SSH on port 22
  from the management networks, ping and containers.

None of them filters ports Docker publishes (see above); add rules for containers yourself. They allow SSH on port 22 only: on a Server whose sshd listens
on another port, add that port, or the change is refused because it would block SSH.

A rule set bound to no Server can be archived. It is kept, not deleted.

**Groups.** A rule set can be bound to a group of Servers (the Fleet groups, chosen by hand or by tag) when you may run
things on every Server in it. Every Server in the group then has it, those that join later included. A Server bound by
hand keeps its own rule set, and one in several bound groups has the rule set of the group bound first. Binding changes
nothing on any Server: a joining Server shows **Not Applied** until someone applies the rule set.

**Several Servers at once.** **Apply to Several** previews the change for up to 100 Servers and names those that already
have the rules or cannot take them. After one confirmation the changes run one after the other: the next starts only
when the last one was confirmed, and the first that fails or goes back cancels those still waiting.

### Comparing Servers

**Compare Servers** on the Rule Sets tab puts the rules of 2 to 100 Servers, or of a group, side by side: every rule any of
them has, in the same words whatever the engine, and which Servers have it. What differs comes first. Rules that are not
WeManageIt's are marked **Read only here**, and rules other programs write by themselves, such as Docker's, Fail2ban's and
CrowdSec's, come last. It uses what each agent last read and shows only Servers you may read.

### Applying a Change

On a Server's **Rules** tab, **Managed Rules** shows the bound rule set, what WeManageIt's table on the Server holds,
and the change under way. **Preview Change** reads the Server again and shows, without changing anything:

- the exact difference between the table now and after, line by line;
- each **management path** checked against the resulting rules: SSH on the ports in the settings and those sshd listens
  on, from the management networks and from your own address (from everywhere when neither is known); loopback;
  established connections; IPv6 neighbour discovery;
- warnings, such as a Server running Docker whose containers the rules would cut off;
- whether the change is broad and waits for approval.

A change that would block a management path is refused, by Core and again by the agent. To apply, type the Server's
name and the rule set's name (or `remove` to remove WeManageIt's table). Applying also needs a recent sign-in, the
[change calendar](CHANGE-CALENDAR.md)'s consent (kind `firewall.rules.apply`) and, for a broad change (a new default for
incoming traffic, a drop or reject from every address, a removal, or more than 20 changed lines), an approval from
someone who may also run things on the Server. One change runs at a time on a Server, and applying what is already
there is recorded as **Unchanged**.

### Automatic Rollback

The agent, not Core, protects the Server:

1. It checks the rule set again, renders the rules itself and refuses them if they differ from the ones previewed, and
   checks its own management paths against the result: its connection to Core, DNS, loopback, established connections,
   IPv6 neighbour discovery and SSH.
2. It saves the rules it replaces to disk (readable only by the agent), makes a dry run where the engine has one
   (nftables, iptables, CSF and APF), loads the new rules and reads them back.
3. Unless Core confirms the change within the window (120 seconds by default, 30 to 600), it restores the saved rules
   by itself.

With **Confirm** set to **Automatic**, Core confirms once the agent answers a request sent after the change, and the
agent keeps the change only after it also opens a new connection to Core (the request itself may travel over a
connection opened before the change, which the table always lets through). That proves the agent still reaches Core,
and nothing more: not that SSH works from where you are, nor that anyone else can reach the Server. Those are checked
only against the rules, before the change. With **By Hand**, you press **Keep Rules** within the window, so you can
first open a new SSH session to the Server and check it works. **Roll Back Now** restores the previous table at once.

When the change cuts the agent off, when Core never answers, or when the agent restarts during the window (even
without `-firewall-manage`), the previous table comes back when the window ends. The window is timed on the agent's
monotonic clock, so setting the clock back does not stretch it. A saved table is checked again before it is restored;
if it fails, or nft refuses it, the agent removes WeManageIt's table instead, which can only allow more. Turning
**Rule Changes** off also stops confirmations: a change still in its window is rolled back, never kept.

nftables tables live in memory: when the Server restarts, WeManageIt's table is gone (the Server shows **Missing**)
until a rule set is applied again. If the Server restarts during the window, the agent restores the previous table when
it starts.

What the checks cannot see, and only the window protects against, is listed under
[What is and is not covered](#what-is-and-is-not-covered).

The request, approval, apply, confirmation and rollback are each audited with the difference.

### Isolating a Server

During an attack, **Isolate Server** on the Rules tab, or on a [Case](CASES.md#responses), cuts a Server off from
everything but the way to manage it. It stays reachable for SSH from the management networks and from where you are now,
and it can reach only WeManageIt and DNS. Open connections are cut too. Without management networks in the settings, SSH
stays open to everyone, and the preview says so.

It is a rule change like any other: previewed, confirmed by typing the names, approved under the same policy, audited,
and rolled back by the agent unless Core still reaches it. One guard differs: a change freeze does not hold it back,
because containing an attack does not wait. **End Isolation** brings back the rules WeManageIt had there before.

- WeManageIt's own table also cuts off containers. In another engine, containers may stay reachable or keep opening
  connections; the preview says which. Stop them, or remove WeManageIt's rules there first so that its own table is used.
- In WeManageIt's own table, a restart of the Server ends the isolation. A critical alert opens whenever
  the rules of an isolated Server are gone or changed.

### Windows Firewall

A rule set written for **Windows Firewall** becomes a group of Windows rules of its own, named **WeManageIt**. Rules of
Windows and of other programs are never changed.

- Windows has no order of rules, and a block always wins. WeManageIt therefore narrows each block by what the rules
  above it allow, so the result is the one the list describes. A block that Windows or another program made still wins
  over an allow of yours.
- It can allow or drop, in or out. Windows has no reject, no rules for container networks, and logs per network profile
  rather than per rule, so the editor does not offer those.
- The checks keep Remote Desktop open from the management addresses in place of SSH, and SSH too where its server
  listens on the computer.
- Templates are written for Windows when it is chosen: Remote Desktop instead of SSH, and no container rules.
- The rules stay after a restart. A change that is not confirmed is rolled back as on Linux, also when the computer
  restarted in between.
- It needs the agent's option **Firewall Rules**, Windows Firewall on, and no Group Policy that ignores local rules. The
  page says which of them is missing.

### Drift and Adopting

When the table on a Server differs from what was last applied (someone edited it, or another tool replaced it), the
Server shows **Drifted** and a **Firewall Rules Drifted** alert opens; **Missing** when the table is gone, such as after
a restart that flushed the ruleset. **Adopt Observed** makes what is on the Server the rule set (the bound one when only
this Server uses it, otherwise a new rule set named after the Server); **Reapply Declared** previews applying the rule
set again. A table changed in a way WeManageIt cannot read is replaced whole, and a rollback then removes it.

### What the Agent Needs to Change Rules

The agent changes the host firewall only when started with `-firewall-manage` (or `WMI_FIREWALL_MANAGE=true`), which
Core cannot turn on, with `-host-root`, in the host's network namespace, with `nft` installed. Older agents and Servers
waiting for approval are refused with a message saying so. On Windows it is the option **Firewall Rules**. See [Agent Setup](AGENT-SETUP.md).

The **Firewall Rule Changes** right lets someone who is not an administrator manage rule sets and apply changes on
Servers they may run things on.

## Appliances and Cloud Firewalls

**Devices** (a tab, for administrators) connects firewalls that are not on a Server. Core reads their rules through their
own API every 10 minutes, or at once with **Read Now**, and can write a rule set to them.

| Device | What it needs | What its rules can say | An unconfirmed change goes back |
| --- | --- | --- | --- |
| OPNsense | An API key and secret | Allow, drop or reject, in or out, by interface | By itself on versions with savepoints, otherwise by Core |
| pfSense | The REST API package, version 2, and an API key | Allow, drop or reject, in or out, by interface | By Core |
| MikroTik RouterOS 7 | A user with REST access | The same, and traffic passed on to what is behind it | By itself |
| OpenWrt | `uhttpd-mod-ubus` and a user of its web interface | As MikroTik, without logging per rule | By itself |
| Hetzner Cloud | An API token of the project | Allow only: everything else is refused already | By Core |
| DigitalOcean | An API token | Allow only: everything else is refused already | By Core |
| OVHcloud Edge Network Firewall | An application key, application secret and consumer key | Allow or drop incoming IPv4, single ports, at most 20 rules an address | By Core |

**Add Device** asks for the address and credentials and reads the device at once. Credentials are stored encrypted and
never shown again, and a new address asks for them again. Appliances are reached over HTTPS only and their certificate is
always checked; for a private one, paste its certificate authority.

A device is read only until you turn **Allow Changes** on for it, with **Rule Changes** on in the settings. Bind a rule
set written for that kind of device, then **Apply**. The change follows the same path as on a Server: a preview from a
fresh read, the management paths checked, the names typed back, a recent sign-in, the change calendar, approvals and a
confirmation window. For a cloud firewall, reaching its API says nothing about reaching the machines behind it, so
there you confirm by hand unless you choose otherwise.

WeManageIt changes only its own rules, puts them first and leaves all others where they are. It knows them by their
description. DigitalOcean and OVHcloud keep none, so there they are the rules equal to what WeManageIt wrote last.
**Where Core takes a change back, it must still reach the device.** If it cannot, it goes on trying every minute and the
change shows **Restoring** until the previous rules are read back.

The OVHcloud firewall keeps no state for connections, so WeManageIt adds a rule for replies, which counts towards the 20.
These connections are tested against stand-ins for each API, not against real devices; try a change on a device you can
reach another way first.

## Log Inputs

**Log Inputs** (a tab, for administrators) turns the logs of firewalls that only send logs into security events. The
lines come through [Observe](OBSERVABILITY.md): send the firewall's syslog there, then choose **New Log Input**:

- **Product**: FortiGate, Sophos Firewall, Palo Alto Networks, OPNsense and pfSense, UniFi, OpenWrt and other Linux
  firewalls, or any product that sends CEF, `name=value` or JSON. Under **Field Names** you say which field holds what
  when the template's own names do not fit.
- **Lines With These Labels**: at least one label, such as `host=fw-1`. A line belongs to the first input it fits.
- **Server**: ties the events to a Server. Events without one are shown to administrators only.
- **Keep Allowed Traffic Too**: by default only refused traffic is kept.

**Try It** shows what pasted lines, or the newest lines with those labels, would be kept as and why others are left out.
It keeps nothing. The events use the source **Log inputs** and appear in Logs, Investigate, Threat Intel and
Detections like any other. Each input counts the lines it matched, the events it kept, the lines it could not read and
the lines that came too fast. At most 50 inputs are kept. Removing one leaves its events and the lines in Observe.

## Threat Intel

**Threat Intel** (a tab) keeps lists of addresses known for attacks, called feeds, and shows which of those addresses
your Servers, proxies and Cloudflare zones have seen. A feed never bans anything by itself.

### Feeds

Administrators add feeds with **Add Feed**:

| Feed | Where from | Default action | Confidence | Synced every |
| --- | --- | --- | --- | --- |
| Spamhaus DROP | `drop_v4.json` and `drop_v6.json` from spamhaus.org | Block | 95 | 12 hours |
| Tor Exit Nodes | The Tor Project's bulk exit list | Alert | 50 | 1 hour |
| AbuseIPDB Blocklist | AbuseIPDB's blocklist (confidence 90 and above), with your own API key | Block | 90 | 24 hours |
| Spamhaus ASN-DROP | `asndrop.json` from spamhaus.org: whole networks, by AS number. Needs [GeoIP](#geoip) | Alert | 90 | 24 hours |
| CrowdSec Blocklist | A Raw IP List integration in your own CrowdSec Console account, with its name and password | Block | 90 | 24 hours |
| Your Own Feed | Any HTTPS address serving one address, range, AS number (`AS64500`) or country (`country:NL`) per line, or JSON lines with a `cidr`, `ip` or `asn` field, optionally with a bearer token | Alert | 70 | 6 hours |
| Your Own List | Up to 1,000 addresses and ranges kept in WeManageIt, each with a note and an optional end date | Block | 80 | |

Each feed has:

- **Action**: **Alert** raises a **Firewall Threat Intel Match** alert when one of its addresses is seen; **Block** lets
  [active response rules](#active-response) use the feed (it raises no match alert itself).
- **Confidence**, 1 to 100: how sure you are that what it lists is hostile. Rules can ask for a minimum.
- **Sync Every**, 60 to 10,080 minutes. A sync that fails is tried again after the same time. Providers limit how often their lists may be downloaded: Spamhaus asks for at
  most once an hour, AbuseIPDB's free plan allows a few downloads a day, and CrowdSec's free plan one.
- **Entries Expire**, 1 to 720 hours: an entry not seen again in a successful sync stops counting after this long, so a
  feed that cannot be downloaded fades out instead of matching forever.

A feed is turned off until you turn it on. **Sync Now** downloads it at once. Downloads go over HTTPS only, at most
16 MiB, and never to private or internal addresses. With a token (AbuseIPDB's key, or your own feed's bearer token),
redirects are refused, so the token reaches only the address you gave. Tokens are stored encrypted, never shown again,
never written to the audit trail or the logs.

At most 50 feeds and 100,000 entries per feed are kept. A failed download's message, which everyone signed in sees,
never names your own feed's address. Entries that do not read, ranges wider than a /8 (IPv4) or /16 (IPv6), and
private, shared, loopback, link-local and multicast ranges are skipped and counted, so a feed listing `10.0.0.0/8` or
`0.0.0.0/0` cannot match your own networks.

A feed that is not offered here, but that you are licensed to use, can be added as **Your Own Feed**.

### Networks and Countries

The tab also shows the standing of the networks (AS numbers) and countries whose addresses your Servers saw in the last
24 hours, or up to 7 days:

| Standing | Means |
| --- | --- |
| Listed by a Feed | A feed that is on lists the whole network or country |
| Poor | At least 3 of its addresses, and at least half, were refused, banned or listed |
| Mixed | Some were |
| Nothing Known | None were |

It comes from what your own Servers saw, not from a rating service. It needs [GeoIP](#geoip), counts the 50,000 busiest
addresses, lists up to 50 networks and 50 countries, and shows only what Servers you may read saw.

### Matches

Every 10 seconds, new security events and each finished minute of [traffic](#traffic) are compared with the live
entries of the feeds turned on. A match keeps the address, the feed and the narrowest range that listed it, the
Servers and sources it was seen on, the number of hits, and when it was first and last seen. Matching starts when the
first feed is turned on; older events are not matched.

**Look Up** on the tab shows which feeds list an address now.

### Match Alerts

An alerting feed with a match raises one **Firewall Threat Intel Match** alert (warning), counting the addresses it
matched in the last hour. It resolves after an hour without a match. See [Alerts](ALERTS.md).

## Active Response

An active response rule bans an address that keeps being refused. For example: an address refused 20 times in 10
minutes, by at least 2 sources, is banned for 4 hours by CrowdSec on the web Servers.

A rule counts refusals (`block`, `ban`, `denied`, `auth_failed`, `rate_limited`, and optionally `challenge`, `reject`
and `drop`) from the sources you choose, within a window of 1 to 1,440 minutes. It can also require that a blocking
[threat intel](#threat-intel) feed lists the address with a minimum confidence. Only single, full addresses are banned:
never a whole feed, a range or a truncated address. It bans through one or more of:

- **CrowdSec**: a decision on chosen Servers and Local API connections, through the CrowdSec module's
  [Block Address](CROWDSEC.md) path, with the rule's duration.
- **Fail2ban**: a ban in a named jail on chosen Servers, through the Fail2ban module's [Ban Address](FAIL2BAN.md) path.
  Fail2ban bans for the jail's own ban time; WeManageIt lifts the ban when the rule's duration ends.
- **Cloudflare** (administrators): an access rule on chosen zones, as in [Cloudflare changes](#cloudflare-changes),
  ending with the ban.

### Dry Run, Then Enforce

A new rule is in **Dry Run**: every 30 seconds it records whom it would ban and whom it spared, and bans nothing.
**Preview** shows the addresses its condition holds for now, where it would ban and what to watch out for.

**Enforce** needs **Active Response** on in the settings (off by default), the preview's digest, the rule's name typed
back, a recent sign-in, the change calendar and, by default, an approval from someone else with the right. Whoever
enforces a rule owns its bans: each ban goes through the engine's own checks as that person (the CrowdSec or Fail2ban
right, the Servers they may run things on, the engine's approval policy). If the owner is disabled or loses the right or
access, the rule pauses itself and raises a **Firewall Active Response Problem** alert.

A rule that enforces cannot be changed; **Back to Dry Run** first. Each ban asks the change calendar again; a ban it
refuses is recorded as **Held**.

### Limits

- Addresses on the Never Ban list, the management networks, WeManageIt's public address, the addresses of the
  machine Core runs on, the public addresses your Servers' agents report or connect from, the addresses administrators
  and operators signed in from in the last day, and Cloudflare's edge ranges are never banned; they are recorded as
  **Protected**.
- A rule made or last changed by someone who is not an administrator counts only the events of its own Servers. An
  administrator's rule counts every Server's events and Cloudflare's. A response is shown to those who may read the
  rule's Servers and the Servers whose events made it.
- A rule whose threat intel feed was removed, turned off or switched to Alert keeps running on its other feeds (or
  matches nothing); its preview and its last run say so, and an enforcing rule raises an alert.
- A rule bans at most its hourly cap (50 by default, 1 to 1,000). At the cap it stops for the hour and raises an
  alert.
- A ban lasts 1 minute to 30 days. An address a rule acted on is not acted on again until that ends.
- **Undo** lifts a ban at once through each engine, as the person undoing it, after they type the address.
- Turning **Active Response** off is the kill switch: rules stop banning, and bans already made end with their
  duration.

### What a Ban Covers

CrowdSec's firewall bouncer and Fail2ban usually ban in the host's input chain. Ports Docker publishes are forwarded,
not input, so such a ban does not stop traffic to containers unless the bouncer or the jail's action also writes the
`DOCKER-USER` chain. Check your bouncer and jail configuration; the preview says so too.

### Forged Addresses

Some sources record an address that anyone can forge, so a rule built only on them can be made to ban an address
that never attacked you:

| Source | Forgeable | Why |
| --- | --- | --- |
| Host firewall (`host_fw`), IDS (`ids`), traffic (`netflow`) | Yes | They log single packets (a dropped SYN, a UDP packet) before any connection exists. |
| Traefik, Pangolin | When the proxy trusts forwarded headers | The client is read from `X-Forwarded-For` when the proxy is set to trust it; trust it only from your own load balancers or Cloudflare. |
| Fail2ban, CrowdSec | As their logs are | SSH and other logins need a connection; web logs behind a proxy are as good as the proxy's forwarded header setting. |
| Cloudflare | No | Cloudflare records the address that connected to it. |

The preview warns when forgeable sources alone can meet a rule's condition. Ask for a second source that needs a
connection (**Seen by at Least (Sources)** 2) or a threat intel feed.

## Intrusion Detection

The **Intrusion Detection** tab shows what the [Suricata and Zeek add-ons](ADDONS.md#the-catalog) see on your Servers:
alerts by signature and severity, flows, and DNS, TLS and HTTP records. Both run as passive sensors: they watch a copy of
the traffic on one network interface and **block nothing**. Bans stay with Fail2ban, CrowdSec and Cloudflare, through
[Active Response](#active-response).

### What It Covers

Suricata and Zeek watch the interface you choose when installing them, usually the one with the Server's public address.

- They see traffic to ports Docker publishes, before Docker forwards it.
- They do not see traffic between containers on the same Docker network: it never crosses that interface.
- They see encrypted traffic only as metadata: the TLS server name and fingerprints, not the content.

The tab says this above its panels.

### Setting It Up

1. Install **Suricata** (and, if you want DNS, TLS and HTTP records from it too, **Zeek**) from
   **Marketplace → Core Add-Ons** on each Server to watch. Both are privileged: they run in the host's network
   namespace, so installing them asks you to sign in again and is audited.
2. In the Server's **Collection** on this tab, keep **Intrusion Detection** on (it is on by default). The agent reads
   the JSON logs the add-ons write to `/var/log/wmi-suricata` and `/var/log/wmi-zeek` every background interval, keeps
   only what is new, and removes log files older than 24 hours from those folders. The add-ons write those folders,
   so the agent never follows a link there: it opens each folder and file without following symlinks, reads and
   removes only regular files with one link whose names match its own patterns (`eve-YYYYMMDD-HH.json`, Zeek's
   `dns.log`, `ssl.log`, `http.log` and its rotated logs), and skips links, FIFOs and devices. One read takes at most
   8 MiB of log, 200,000 lines and 20 seconds; lines over 1 MiB, or that are not JSON, are counted as unparsed.
3. Optionally:
   - **Flows for Traffic**: use Suricata's flows for the [Traffic](#traffic) tab instead of sampling. It cannot be on
     together with traffic sampling.
   - **Keep Packets**: keep the packet behind each alert (at most 16 KiB, 50 a read) so it can be downloaded as a pcap
     file. Packets may hold payloads; they are kept for **Keep Packets** days (7 by default) and never longer than full
     addresses.

Each Server keeps at most 20,000 alerts, 100,000 DNS, TLS and HTTP records and 1,000 packets a day (UTC), and one read
at most 500 alerts, 1,000 records and 50 packets, whatever the agent sends. Past that, what arrives is counted as
dropped, not kept, and the Server shows **Capped** until the day ends; its intrusion detection alert is still raised.

### What the Tab Shows

- **Servers**: each Server's engines, their state and mode, the interface, freshness and the bound rule set, with
  **Collection**, **Preview Change**, **Keep** and **Roll Back**.
- Alerts in the period by severity (high, medium, low), and over time.
- **Alerts**: the newest alerts, filtered by Server, severity, signature or address. **Details** shows the alert with
  the DNS, TLS and HTTP records of the same addresses around it, and **Download Packet** when a packet was kept.
- **Signatures**: the signatures that fired most, with how many alerts, Servers and source addresses.
- **TLS Fingerprints**: JA3, JA3S and JA4 fingerprints seen, marked **New** when first seen in the last day on a
  Server watched for longer.
- **DNS Anomalies**: names over 100 characters or with a label over 50, names whose first label looks random (at least
  20 characters and 3.8 bits of entropy a character), and bursts of at least 50 names that do not exist from one
  address in one read.
- **Rule Sets** and **Changes**: see [Rule changes](#rule-changes) below.

Long lists show their first 25 rows (5 on a phone, where rows are cards); **Show All** opens the rest. A Server past
its daily storage cap shows **Capped**.

It updates as alerts arrive; **Pause** stops that.

Each alert is also a security event with the source `ids`. When a Server has alerts of the severity set in **Alert
on Severity** (high by default), it raises a **Firewall intrusion detection alert**; it is resolved after an hour
without one.

### Rule Changes

An **intrusion detection rule set** turns off ET Open rule groups or single signatures, sets thresholds and
suppressions, and adds custom signatures. Custom signatures are typed fields (protocol, addresses, ports, content,
message, SID from 1,000,000): WeManageIt writes the rule text itself, and every custom signature only alerts. Free
rule text is refused.

Applying a rule set to a Server uses the same guarded path as [firewall rule changes](#applying-a-change):

- **Rule Changes for Intrusion Detection** is off until an administrator turns it on; turning it off cancels changes
  waiting and rolls back changes in their window.
- **Preview Change** shows what changes, whether it is broad (it turns off a whole group, more than 50 signatures at
  once, or suppresses a signature for a network wider than a /24 or /48) and a digest. Applying needs the digest and the
  Server's and rule set's names typed back, a recent sign-in, the change calendar and, when the policy asks, an
  approval.
- It is refused when Suricata runs inline (a rule could then drop traffic), when it is not running, or when the
  Server's agent does not allow it (`-ids-manage`).
- The agent writes only WeManageIt's own files in `/etc/wmi-suricata`, merges them with `suricata-update` and reloads
  Suricata's rules, with fixed commands and no shell. It keeps the previous rules and restores them by itself unless
  Core confirms the change in time over a fresh connection, or if Suricata loads no rules.
- **Keep** confirms a change set to wait for you; **Roll Back** restores the previous rules while it waits.

Every change is audited with a bounded diff.

## Investigate

**Investigate** (a tab) answers "what do we know about this?" for an address or range, a Server, or (administrators)
a person. With nothing chosen it shows the **Top Attackers**: the addresses refused or blocked most in the last hour,
24 hours or 7 days, with their events, Servers, sources, country and network. Choose one to investigate it. Nothing
on this tab changes a Server.

### An Address

Type an address or a range (at most an IPv4 /16 or an IPv6 /32). The page shows, from the Servers you may read:

- events, first and last seen, country and network, names DNS answers gave it, and its events by source, action,
  rule (jails and scenarios included) and port, side by side;
- the Servers that saw it, its traffic with each (ports, bytes and connections), its HTTP requests through the proxies
  and its most recent events;
- whether something blocks it now (blocks, active response bans and, for administrators, Cloudflare access rules),
  the threat intel feeds that list it and their matches, and its intrusion detection alerts;
- for administrators, whether it is **Protected**, that is never banned (see [Active Response](#limits));
- its [timeline](#timeline), the [Cases](CASES.md) that name it and the [detections](DETECTIONS.md) it set off.

Events older than the full-address period hold only the address's network; the page says how many of those there are
and leaves them out of the totals. **Open in Logs** opens the [Logs](#logs) tab filtered to the address.

**Block in** with the name of a Cloudflare connection (administrators, with
[Cloudflare changes](#cloudflare-changes) on) opens the usual block dialog with the address filled in: its preview, typed confirmation, sign-in, change calendar, approval and never-ban
protection all apply. Bans through CrowdSec and Fail2ban stay with their modules and [Active Response](#active-response).

**Notes.** Holders of the **Firewall Investigations** right and administrators see and add notes on an address (at
most 2,000 characters, 50 shown an address). What looks like a password or a token pasted into a note is masked as
`[redacted]` when it is saved. A note is shown as plain text. Its author or an administrator archives it; a note is
kept, not deleted. After the full-address period a note keeps only the address's network, and addresses written in its
text are shortened the same way. Adding and archiving are audited.

**Reverse DNS.** With **Allow Reverse DNS Lookups** on in the settings (off by default), holders of the right may ask
Core's resolver for a public address's names: at most 30 lookups an hour each and 300 an hour for everyone together,
3 seconds each, audited. Private, loopback, link-local, shared (carrier-grade NAT), multicast and embedded-address
(NAT64, 6to4, Teredo) addresses are refused, so the lookup cannot reveal names from Core's own network. The answer is
written by whoever owns the address: only names made of letters, digits, hyphens, underscores and dots, at most 253
characters and 10 names, are shown, as text, and they are not kept or used for anything else. The address's DNS
servers see the question, which can tell its owner that someone looked.

### A Server

Choose a Server you may read: its firewall state, controlling engine and rule count, its managed rule set and drift,
events and refusals in 24 hours, blocked addresses, intrusion detection alerts and top signatures, active bans,
traffic, open exposure findings, top attackers, recent rule changes, its [timeline](#timeline), linked Cases,
detections and file changes.

### Timeline

The timeline puts everything kept about an address or a Server in one list, newest first: security events, intrusion
detection alerts, detections, file changes, bans, rule changes, Cases and notes. The same kind of firewall event within
ten minutes is one line with its count. Narrow it by kind, choose the period, and choose **Show Older** for more. It
shows only what you may read in each of those places: a Case you may not open does not appear.

### A Person

Administrators can look up what a person did to the firewall over 30 days, from the audit trail: rule changes, bans,
Cloudflare changes, notes, exports and reports. The page counts them, shows each kind in words with its audit key, and
lists each action with what it acted on and whether it was done. Only administrators can open it, on the page and
through the API.

## Logs

**Logs** (a tab) hunts through every security event you may read. Filter by sources, address or range, port, Server,
rule, text (host, path or user agent), HTTP status and period (an hour, 24 hours, 7 days or 30 days). The results show
how many events match, counted by source, action and Server, and the newest events; **Load More** reads older ones.
Every filter is a parameter of a fixed query, so nothing typed becomes part of the query itself.

Each person runs at most two hunts at once and everyone together eight; more are asked to try again in a moment. A
hunt's queries stop after 20 seconds.

**Export CSV** and **Export JSON** download at most 10,000 matching events and 16 MiB; an export cut short says so in
the `X-WMI-Export-Truncated` header. Each export is audited with its row count. Values a spreadsheet would run as a
formula, also behind spaces, non-breaking spaces or invisible characters and in their full-width forms, are prefixed
with `'`.

### Saved Hunts

**Save Hunt** keeps the filters under a name, with a description, at most 100 per person. **Run** applies one again;
its owner or an administrator changes or archives it. Holders of the **Firewall Investigations** right and
administrators can share a hunt with everyone who sees the firewall. A shared hunt always runs with the visibility of
whoever runs it, so it never shows anyone a Server they may not read. A saved hunt a report schedule uses cannot be
archived until the schedule is.

## Reports

**Reports** (a tab) builds a report now or on a schedule:

| Report | What |
| --- | --- |
| Attacks | Events and refusals by day, by source and action, top attackers, top ports and top rules |
| Exposure | Findings found and resolved in the period, open now, and each finding with its Server, severity and status |
| Bans | Bans by day and source, and active responses by rule and state; for administrators, Cloudflare access rules |
| Saved Hunt | The events a saved hunt matches in the period (at most 30 days), counted and listed |

Choose a period of 1, 7, 30, 90 or 365 days. Totals for periods longer than the events are kept come from **hourly
summaries**: counts by hour, Server, source and action, without addresses, kept for **Keep Hourly Summaries** (365
days by default). **Build Report** shows it on the page; **CSV**, **PDF** and **HTML** download it. Each report is built
with your access, names its scope, carries a SHA-256 of its content in the `X-WMI-Report-SHA256` header, and is audited.

Downloads are attachments that browsers may not guess another type for. The HTML report escapes every value and is
served with a policy that lets it run no script and load nothing, even if opened from the downloads folder. The PDF is
built from text and the product's logo only. CSV cells are guarded as in [Logs](#logs).

### Scheduled Reports

Holders of the **Firewall Investigations** right and administrators schedule a report daily, weekly (Mondays) or
monthly (the 1st), at 06:00 UTC. Each run is built as the schedule's owner, with the owner's access at that moment: their
role, the Servers they may read now and whether they still hold the right. A run whose owner is disabled, or no longer
holds the right, is skipped and says so. A run is kept 90 days (at most 1 MiB; longer tables are cut and say so) and
raises a **Firewall Report Ready** notification that carries only counts, never addresses (an address written in a
schedule's or hunt's name is replaced with "an address"); see [Notifications](NOTIFICATIONS.md). Kept reports'
addresses are shortened to networks after the full-address period. **Run Now** runs a schedule at once. Schedules are
archived, not deleted. Their owner or an administrator changes them.

A kept report can be read by administrators and by its owner, but by the owner only while they may still read every
Server it was built from (and Cloudflare's events, when it held them); otherwise it answers that it covers Servers you
may no longer read. Nobody else can open it, whatever its ID.

## Alerts

**Alerts** (a tab) lists the open alerts the firewall raises (exposure findings, drift, threat intel matches,
intrusion detection and active response problems) and those of CrowdSec and Fail2ban, for the Servers you may read:
the most severe first, counted by level and by Server. Acknowledge and resolve them in [Alerts](ALERTS.md).

## What Is and Is Not Covered

**Ports Docker publishes.** Docker rewrites the destination of a published port before the input hook and hands the
traffic to the forward hook. So:

- A rule set's incoming rules do not reach published ports. Only its **Published Container Port** rules do, in
  WeManageIt's own table, iptables, CSF and APF (see [Rule Sets and Changes](#rule-sets-and-changes)). Or bind the port
  to `127.0.0.1` in the Compose file.
- UFW and firewalld do not either: Docker's rules come first (see [Conflicts](#conflicts)).
- Bans by CrowdSec's firewall bouncer and Fail2ban stop such traffic only when they also write `DOCKER-USER` (see
  [What a ban covers](#what-a-ban-covers)).
- Suricata and Zeek do see it, before Docker forwards it.
- **Service Exposed Outside the Proxy** findings point out published ports that bypass the proxy.

**Containers on the same Docker network** talk to each other without crossing the host's interface, so no firewall
rule, sensor or traffic sample on the host sees that traffic.

**Forged sources.** Single-packet sources can be forged; see [Forged addresses](#forged-addresses).

**What only the rollback window protects.** The checks before a rule change cannot see these; only the window, and
confirming by hand after you test, protect against them:

- SSH reached through a source address WeManageIt does not know (a VPN, a jump host, NAT other than your browser's
  address);
- sshd started by systemd socket activation on a port other than 22;
- IPv6 neighbour discovery from addresses other than link-local ones;
- a name for Core that resolves to other addresses later;
- anything outside WeManageIt's own rules: other tables, Docker, the cloud provider's firewall.

**Encrypted traffic** is seen only as metadata: TLS server names and fingerprints.

## Privacy and Retention

Addresses can be personal data, so they are kept whole only for a short time:

- Full IP addresses are kept for **30 days** (a setting from 1 to 30). After that, they are stored truncated: IPv4 to
  its /24 network and IPv6 to its /48. Events older than that when they arrive are stored truncated at once.
- Events are kept 90 days (a setting from 7 to 365).
- Per-minute proxy counts and top paths, user agents and clients are kept 7 days (a setting from 1 to 30); refused
  client addresses there are never kept longer than full addresses.
- Per-minute traffic is kept as long as per-minute proxy counts; hourly traffic as long as events. Remote addresses in
  traffic are truncated like events after the full-address period, merging the records of a network, and names from
  DNS answers are kept no longer than full addresses. Known destinations are kept by network only.
- Threat intel matches are truncated like events after the full-address period, merging the matches of a network,
  and kept as long as events.
- Active responses and Cloudflare change records that have ended are truncated the same way after the full-address
  period and kept as long as events. A ban in force keeps its full address until it ends.
- Intrusion detection alerts, records and DNS anomalies are truncated like events after the full-address period and
  kept as long as events; packets behind alerts are kept for **Keep Packets** days (1 to 30, never longer than full
  addresses), and each download is audited.
- Notes on addresses and kept reports are shortened to networks after the full-address period; kept reports are
  removed after 90 days.
- Hourly summaries hold no addresses and are kept for **Keep Hourly Summaries** (365 days by default, 30 to 730).
- Report notifications carry counts only.
- Searching for an address still finds truncated events in its network.

Query strings are dropped from proxy paths on the Server, whole log lines never leave it, and packet contents are kept
only for intrusion detection alerts, when **Keep Packets** is on.

## GeoIP

With **Look Up Country and Network** on, Core downloads DB-IP's free country and ASN databases once a month and adds a
country and network (AS number and owner) to addresses. They are never bundled with WeManageIt. **Mirror** points the
download at another HTTPS address holding the same files; private and internal addresses are refused.

[IP Geolocation by DB-IP](https://db-ip.com), licensed under
[Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/).

## Who Sees What

Overview, Blocks, Traffic, Pangolin and Proxy, and events show only Servers you may read; a Server's rules need read
access to it. Cloudflare events belong to no Server, so only administrators see them, on the Cloudflare tab and in the
event list. Cloudflare connections and Settings are for administrators.

Exposure shows Servers you may read, their findings and their scans (a scan only when you may read every Server it
covers and its vantage point). DNS records pointing at no Server of yours are for administrators only.

Rule sets list only the bound Servers you may read; changes are listed only for Servers you may read.

Intrusion detection shows only Servers you may read, and their alerts, records, fingerprints and anomalies.

Everyone signed in sees the threat intel feeds, without their addresses, and may look an address up. Matches are shown
only when seen on Servers you may read; a match seen only in Cloudflare events is for administrators. Adding, changing,
syncing and removing feeds is for administrators.

Investigate, Logs, Reports and Alerts show only events, Servers and alerts you may read; Cloudflare's events, protected
status and Cloudflare access rules are for administrators. A person's audit history is for administrators.

Active response rules and their responses are shown when you may read every Server the rule bans on; rules that ban
only on Cloudflare zones or Local API connections are for administrators. Cloudflare changes are for administrators.

### Rights

A right never widens what its holder may do on a Server; each also checks the Server. See [Permissions](PERMISSIONS.md).

| Right | Lets its holder | On which Servers |
| --- | --- | --- |
| Firewall Data Collection | Choose what is collected: the proxy access log and its file, traffic sampling, names from DNS answers, intrusion detection and packets | Write access to the Server; reading the settings needs read access |
| Exposure Review | Declare expected ports; acknowledge, suppress, assign or reopen findings | Write access for expected ports, execute access for findings |
| External Exposure Scans | Preview, start and stop external scans | Servers and a vantage point they may run things on |
| Firewall Rule Changes | Manage rule sets, preview, apply, keep or roll back changes, adopt observed rules | Servers they may run things on |
| Firewall Active Response | Manage active response rules, enforce them and undo bans | Run access to the rule's Servers |
| Intrusion Detection Rules | Manage intrusion detection rule sets and their changes | Run access to the Server |
| Intrusion Detection Evidence | Download the packet behind an alert | Read access to the Server |
| Firewall Investigations | Read and write notes, share hunts, schedule reports, look up reverse DNS | None needed: what each shows stays limited to the Servers they may read |

Administrators hold every right. Settings, Cloudflare connections and changes, threat intel feeds and the person page
are for administrators only.

## Limits and Caps

| What | Limit |
| --- | --- |
| Firewall log per read | 1 MiB and 500 lines, sampled beyond |
| Proxy access log per read | 4 MiB; 500 refused requests, sampled beyond |
| Events per minute per source | 6,000 by default (100 to 100,000), sampled beyond |
| Traffic sample | 2,000 records, 500 names, 50,000 connections, 32 MiB table, 250 ms, one every 4 seconds |
| DNS watching | 4,096 names, 200 answers a second |
| Listening ports read | 2,000 sockets and 256 addresses |
| Rule set | 500 rules; 64 addresses and 32 port ranges a rule |
| Rule change window | 30 to 600 seconds (120 by default) |
| External scan | 20 connections a second, 8 at once, 3 seconds a connection, 180 seconds a Server, 16 addresses, 1,024 ports an address |
| Threat intel | 50 feeds, 100,000 entries a feed, 16 MiB a download; 1,000 entries in your own list |
| Active response | 50 bans an hour by default (1 to 1,000); bans of 1 minute to 30 days |
| Cloudflare | Rules of 1 to 720 hours; Under Attack up to 24 hours (at most 168); 1,000 pushed CrowdSec bans |
| Intrusion detection per Server and day | 20,000 alerts, 100,000 records, 1,000 packets |
| Intrusion detection per read | 500 alerts, 1,000 records, 50 packets of 16 KiB; 8 MiB, 200,000 lines, 20 seconds |
| Address page | A range of at most an IPv4 /16 or IPv6 /32; 50 rows a list |
| Notes | 2,000 characters; 50 shown an address |
| Reverse DNS | 30 lookups an hour a person, 300 in all, 3 seconds each |
| Hunts | 1,000 events a page; 2 at once a person, 8 in all; 20 seconds a query; periods of 1, 24, 168 or 720 hours |
| Exports | 10,000 events and 16 MiB |
| Saved hunts | 100 a person |
| Saved Traffic views | 50 a person |
| Applying to several Servers | 100 Servers |
| Comparing Servers | 2 to 100 Servers |
| Log inputs | 50; 20,000 lines waiting to be read, counted as lost beyond (Observe still keeps them) |
| Rules on an appliance or cloud firewall | 1,000; 20 an address at OVHcloud |
| Networks and countries | 50 of each, from the 50,000 busiest addresses |
| Reports | 200 rows a table; periods of 1, 7, 30, 90 or 365 days |
| Report schedules | 20 a person; runs kept 90 days, at most 1 MiB each |

### How Much It Holds

`TestFirewallLoad` fills a database with 50 Servers, 5.07 million security events, 3.5 million per-minute and
2.9 million hourly traffic records, then runs the jobs and opens the pages while events keep arriving. Measured on
2026-12-28 with PostgreSQL, Core and the test on one machine with 4 processor cores and 15 GB of memory:

| What | Time | Limit in the test |
| --- | --- | --- |
| One minute of new events counted, the slowest of the run | 0.4 s | 20 s |
| Shortening addresses, removing old events and traffic, all together | 2.6 s | 20 s each |
| Overview | 1.0 s | 2 s |
| Traffic: 1 hour, 24 hours, 7 days | 0.1 s, 0.4 s, 2.5 s | 2 s, 2 s, 10 s |
| An address | 1.3 s | 2 s |
| Attackers: 24 hours, 7 days | 0.9 s, 3.8 s | 2 s, 10 s |
| A saved hunt over 7 days | 0.9 s | 10 s |
| A report | 4.9 s | 10 s |

The test runs with fewer records in every pipeline; `WMI_FIREWALL_LOAD=full go test ./internal/modules/firewall -run
TestFirewallLoad -v` runs it at this size and needs about 5 GB of free disk space.

## Settings

| Setting | Default | Range |
| --- | --- | --- |
| Live Reads | On | Off means Servers are read only in the background |
| Background Interval | 60 s | 30–3,600 s |
| Read Firewall Logs | On | |
| Keep Events | 90 days | 7–365 |
| Keep Full Addresses | 30 days | 1–30 |
| Events per Minute per Source | 6,000 | 100–100,000 |
| Keep Hourly Summaries | 365 days | 30–730; counts without addresses, for long reports |
| Keep Per-Minute Counts | 7 days | 1–30; per-minute proxy counts and traffic |
| Read Cloudflare Every | 300 s | 60–3,600 s |
| Event Sources | All on | Host firewall, Fail2ban, CrowdSec, Pangolin, Cloudflare, Traefik, intrusion detection, log inputs, traffic. Turning off traffic stops all sampling. Turning off Traefik and Pangolin stops proxy reads; turning off Cloudflare keeps zone health but stops reading its events. |
| GeoIP | Off | |
| Read Listening Ports Every | 300 s | 60–3,600 s |
| Certificate Warning | 21 days | 1–90 days before expiry |
| External Scans | Off | The kill switch; turning it off stops every scan. Turning it on needs a vantage point |
| Vantage Point | None | A Server whose agent runs with `-exposure-scanner` |
| Scan Rate | 10 a second | 1–20 |
| Connections at Once | 4 | 1–8 |
| Scans Need Approval | When broad | When broad, always or never (a scan of an address proven one way only, by its interface or by the agent's connection, always waits) |
| Approval Groups | Administrators and operators | Up to 20 groups |
| Starter May Approve | Off | |
| Rule Changes | Off | The kill switch: turning it off cancels changes waiting and rolls back changes in their window |
| Confirmation Window | 120 s | 30–600 s |
| Rule Changes Need Approval | When broad | When broad, always or never |
| Rule Change Approval Groups | Administrators and operators | Up to 20 groups |
| Requester May Approve Rule Changes | Off | |
| Management Networks | None | Up to 32 addresses or networks SSH must stay open from; none means from everywhere |
| SSH Ports | 22 | Up to 8, besides the ports sshd is seen listening on |
| Active Response | Off | The kill switch: off, rules only run in Dry Run |
| Enforcing Needs Approval | Always | Always or never |
| Active Response Approval Groups | Administrators and operators | Up to 20 groups |
| Owner May Approve | Off | |
| Cloudflare Changes | Off | The kill switch: turning it off refuses changes waiting and stops pushing CrowdSec's bans |
| Cloudflare Changes Need Approval | Always | Always or never; only changes that block more wait |
| Cloudflare Approval Groups | Administrators | Up to 20 groups |
| Requester May Approve Cloudflare Changes | Off | |
| Longest Under Attack Period | 24 hours | 1–168 |
| Rule Changes for Intrusion Detection | Off | The kill switch: turning it off cancels changes waiting and rolls back changes in their window |
| Intrusion Detection Changes Need Approval | When broad | When broad, always or never |
| Intrusion Detection Approval Groups | Administrators and operators | Up to 20 groups |
| Requester May Approve Intrusion Detection Changes | Off | |
| Keep Packets | 7 days | 1–30, at most Keep Full Addresses |
| Alert on Severity | High | High, high and medium, or all |
| Allow Reverse DNS Lookups | Off | 30 lookups an hour per person (300 in all), public addresses only, for holders of Firewall Investigations |

Saving needs the version you opened (another administrator's change in between is refused) and is audited, as is
**Update GeoIP Now**.

## Command Line

```sh
wmi firewall status            # every Server's firewall state
wmi firewall blocks [address]  # blocked addresses, optionally in a range
wmi firewall watch [--server NAME] [--interval 2]  # live, until Ctrl+C
wmi firewall traffic [--server NAME] [--hours 24]  # traffic totals and top talkers
wmi firewall exposure [--server NAME]  # verified addresses and ports, declared against observed
wmi firewall findings [--server NAME] [--status open]  # exposure findings
wmi firewall rulesets          # rule sets, their Servers and drift
wmi firewall changes [--server NAME]  # recent rule changes and their outcome
wmi firewall feeds             # threat intel feeds and their state
wmi firewall responses [--rule NAME]  # active response rules and recent responses
wmi firewall ids [--server NAME] [--hours 24]  # intrusion detection sensors, alerts and top signatures
wmi firewall ip ADDRESS        # investigate an address or range
wmi firewall host NAME         # investigate a Server
wmi firewall attackers [--hours 24]  # top attackers
wmi firewall hunt [--source S] [--action A] [--address A] [--port N] [--server NAME] [--rule R] [--hours 24] [--format csv|json]
wmi firewall hunts             # saved hunts
wmi firewall report KIND [--days 7] [--hunt NAME] [--format csv|pdf|html|json] [--out FILE]  # build a report
wmi firewall reports           # report schedules and kept reports
```

The command line only reads; applying a change, enforcing a rule, changing Cloudflare, notes and schedules need the
page. A PDF report needs `--out`. `watch` follows every event source, refused proxy requests and Cloudflare events
included. Tables leave out control characters, so text a log or an attacker wrote cannot steer your terminal.

### MCP

The [MCP server](MCP.md) offers read-only tools for the same questions: `firewall_blocks`,
`firewall_exposure_findings`, `firewall_top_attackers` and `firewall_investigate_ip`. Each calls the API as the
client, so it returns exactly what the API returns to that person, limited to the Servers they may read. There is no
MCP tool that changes a rule, a ban or Cloudflare.

## Troubleshooting

| What you see | Why, and what to do |
| --- | --- |
| **Cannot be read** on a Server | The agent runs in its own network namespace or without `-host-root`. Run its container with `network_mode: host`, `pid: host` and `cap_add: [NET_ADMIN]`, or use the native agent (see [What the agent needs](#what-the-agent-needs)) |
| A message to upgrade the agent | The agent is older than this page's requests. Upgrade it |
| **Stale** on a view | Not read yet, the agent is offline, the Server cannot be read, or **Live Reads** is off |
| No proxy requests | Traefik's access log is off (`accessLog: {}`), or the file is elsewhere: choose it in **Collection** |
| Traffic counts connections only | Byte counters are off: `sysctl -w net.netfilter.nf_conntrack_acct=1` |
| Traffic totals may be low | A sample hit the agent's limits; see [How it is sampled](#how-it-is-sampled) |
| A published port stays open after a rule change | The rule set has no **Published Container Port** rule for it; see [Rule Sets and Changes](#rule-sets-and-changes) |
| A rule change is refused | It would block a management path, such as SSH on a port the rule set does not allow; add that port or a management network |
| The Server shows **Missing** | The Server restarted and nftables tables live in memory; apply the rule set again |
| An intrusion detection Server shows **Capped** | It passed its daily storage cap; what arrives is counted as dropped until the day ends (UTC) |
| A scheduled report says **Skipped** | Its owner is disabled or no longer holds the **Firewall Investigations** right |
| A kept report says it covers Servers you may no longer read | Your access changed since it was built; build the report again with **Build Report** |
| A hunt asks you to try again in a moment | Two of your hunts, or eight in all, are running |
| **Look Up Reverse DNS** is missing | It is off in the settings, you lack the right, or the address is not public |
| A Cloudflare connection says **Read failed** | Cloudflare refused the token; check its permissions |

## Not Yet Included

What you might expect from a firewall manager but will not find in this version:

- **Reapplying WeManageIt's own table at boot.** After a restart it is **Missing** until a rule set is applied again.
  The rules in UFW, firewalld, CSF and APF are loaded again with those engines.
- **sshguard and pf.** See [Firewall Engines](FIREWALL-ENGINES.md#tiers).
- **External scan results in the Exposure report.** The report lists findings, which include ports found open from
  outside, but not each scan's table of results; see them on the Exposure tab.
- **A map of where attacks come from.**
- **The firewall pages in the desktop app.** Use the web app.

## Editions

Firewall is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). In WeSecureIt, which has no Fail2ban module,
Fail2ban's bans are not a source and active response bans through CrowdSec and Cloudflare only.
