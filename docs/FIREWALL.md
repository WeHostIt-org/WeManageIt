# Firewall

**Security & Access → Firewall** shows the host firewall of each of your agent-managed Servers: which engines run,
which one is in control, the rules in their own words and in one common form, the addresses blocked across every
source, and firewall events such as blocked connections.

This version only reads. WeManageIt changes nothing in any Server's firewall: no rule is added, removed or
reordered, and no address is blocked or unblocked from this page. Banning and unbanning stay on the
[Fail2ban](FAIL2BAN.md) and [CrowdSec](CROWDSEC.md) pages, with their own checks.

## What is read

The agent reads, on the host:

| Engine | How | What |
| --- | --- | --- |
| nftables | `nft -j list ruleset` | Tables, chains with their hooks and default policies, rules, sets and their members |
| UFW | `/etc/ufw/ufw.conf`, `/etc/default/ufw`, `user.rules`, `user6.rules` | Whether UFW is on, its default policies, its rules and their comments |
| iptables and ip6tables | `iptables-save -c`, `ip6tables-save -c` | Chains, default policies, rules and their counters, and the backend (nf_tables or legacy) |
| firewalld | `firewall-cmd --state`, `--list-all-zones` | Active and default zones with their target, services, ports, sources and rich rules |
| Docker | Docker's chains in the rules above, and the containers' published ports | Ports Docker publishes past the host firewall |
| Fail2ban, CrowdSec | Detected only | Their bans come from the Fail2ban module and the [CrowdSec](CROWDSEC.md) module |

Every command is fixed and read-only, run without a shell. Rules the common form cannot fully express (a negated
match, an unusual statement) are shown in their own words and marked **Not fully expressed**.

The agent also reads new lines of the firewall log (`/var/log/ufw.log`, else `kern.log`, `messages` or `syslog`) from
where it stopped last time, at most 1 MiB and 500 lines per read; when there are more, it keeps an even sample and
each kept line counts for the ones left out.

### What the agent needs

- **Host management** turned on for the Server (the Server's **Host** tab).
- The agent started with `-host-root`, and in the host's network namespace: run its container with
  `network_mode: host`, `pid: host` and `cap_add: [NET_ADMIN]` (listing rulesets needs it), or use the native agent. In its own network namespace the agent would read its
  container's firewall, not the host's, so the page says **Cannot be read** and how to fix it.
- An agent of this version. An older agent answers that it does not know the request, and the page says to upgrade it.

## How fresh it is

Live views stay within 5 seconds of the Server:

- While you look at **Overview** or a Server's **Rules**, the page asks again every 1, 2, 3 or 5 seconds (2 by default;
  your choice is kept in this browser). Each time, Core reads a Server again when what it has is older than your
  interval. **Pause** stops this; the page also stops while its browser tab is hidden.
- Every Server is also read in the background every minute (a setting).
- Each view shows **Updated N s ago**. Past 5 seconds it says **Stale** and why: not read yet, the agent is offline,
  the Server cannot be read, or live reads are off in the settings.

**Read Now** on the **Rules** tab reads the Server at once. It changes nothing, so read access to the Server is enough.

When a read fails, the last rules stay on the page, marked with the failure and when they were read.

## Tabs

- **Overview**: Servers read, Servers that cannot be read, Servers with conflicts, blocked addresses and blocks in 24
  hours; each Server's state, controlling engine, engines, rule count and freshness; blocked and allowed events per
  hour; engine health; top blocked sources and ports; recent events.
- **Blocks**: every blocked address or range, merged across sources, with the Servers and sources blocking it and why
  (the chain, set or jail). Search for an address or a range, such as `203.0.113.0/24`, or filter by source. A source
  that does not answer is named above the list.
- **Rules**: one Server at a time: its engines with their versions and default policies, its rules in evaluation order
  with counters and the native rule, the ports Docker publishes, conflicts, and its recent events.
- **Settings** (administrators): see below.

### Conflicts

The page warns when:

- UFW and firewalld are both active;
- Docker publishes ports while UFW or firewalld controls the host (Docker's rules come first, so those ports are open
  whatever UFW or firewalld say);
- legacy iptables rules sit beside nftables rules (both apply, in an order that is hard to see).

## Security events

Firewall log lines, ruleset changes, Fail2ban's bans and expiries, and other sources' events are kept in one event
store, each with its time, source, action, addresses, port, rule and Server. The **Recent Events** panels and
`GET /api/firewall/events` read it, newest first by when the event happened (an event that arrives late takes its
place by time). `before` takes the ID of the last event shown to read the next page.

CrowdSec's active decisions (left out: simulated ones and community blocklists) appear on **Blocks** and as `ban`
events.

Each source has a budget of events per minute (6,000 by default); beyond it, events are sampled and each kept event
counts for the ones left out. Each source can be turned off in the settings.

## Privacy and retention

- Full IP addresses are kept for **30 days** (a setting from 1 to 30). After that, they are stored truncated: IPv4 to
  its /24 network and IPv6 to its /48. Events older than that when they arrive are stored truncated at once.
- Events are kept 90 days (a setting from 7 to 365).
- Searching for an address still finds truncated events in its network.

## GeoIP

With **Look Up Country and Network** on, Core downloads DB-IP's free country and ASN databases once a month and adds a
country and network (AS number and owner) to addresses. They are never bundled with WeManageIt. **Mirror** points the
download at another HTTPS address holding the same files; private and internal addresses are refused.

[IP Geolocation by DB-IP](https://db-ip.com), licensed under
[Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/).

## Settings

| Setting | Default | Range |
| --- | --- | --- |
| Live Reads | On | Off means Servers are read only in the background |
| Background Interval | 60 s | 30–3,600 s |
| Read Firewall Logs | On | |
| Keep Events | 90 days | 7–365 |
| Keep Full Addresses | 30 days | 1–30 |
| Events per Minute per Source | 6,000 | 100–100,000 |
| Event Sources | All on | Host firewall, Fail2ban, CrowdSec, Pangolin, Cloudflare, Traefik, intrusion detection |
| GeoIP | Off | |

Saving needs the version you opened (another administrator's change in between is refused) and is audited, as is
**Update GeoIP Now**.

## Who sees what

Overview, Blocks and events show only Servers you may read; a Server's rules need read access to it. Settings are for
administrators.

## Command line

```sh
wmi firewall status            # every Server's firewall state
wmi firewall blocks [address]  # blocked addresses, optionally in a range
wmi firewall watch [--server NAME] [--interval 2]  # live, until Ctrl+C
```

## Editions

Firewall is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). In WeSecureIt, which has no Fail2ban module,
Fail2ban's bans are not a source.

See [Firewall Engines](FIREWALL-ENGINES.md) for engine support and for adding sources.
