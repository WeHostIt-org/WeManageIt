# Fail2ban

[Fail2ban](https://github.com/fail2ban/fail2ban) bans addresses that keep failing to sign in. WeManageIt reads it on
your agent-managed Servers and shows each Server's jails, banned addresses and ban history, with **Ban** and **Unban**
on one Server or across the fleet, and alerts when bans spike, when a protected address is banned or when Fail2ban
stops answering.

- **Security & Access → Fail2ban** is the fleet view: Servers running Fail2ban, addresses banned across
  them and Ban and Unban requests.
- Each Server has a **Fail2ban** tab with that Server's jails, bans and history.

WeManageIt does not install or configure Fail2ban, and changes nothing in its jails or filters: it only reads it, and
bans or unbans one address in one jail when someone asks.

## How Fail2ban is read

Fail2ban is read on Servers with an [agent](AGENT-SETUP.md) and **host management** turned on (the Server's **Host**
tab). The agent runs fixed, read-only `fail2ban-client` commands, either:

- **on the host**, when the agent was started with `-host-root` and the host has `fail2ban-client`; or
- **in a container**, the first running container whose image name contains `fail2ban`.

Core reads every such Server every 5 minutes, and a Server where Fail2ban was not found once an hour. **Refresh** on
the Server's Fail2ban tab reads it at once (it changes nothing on the Server, so read access is enough). Without
`-host-root` and without a Fail2ban container, the tab says how to start the agent; when Fail2ban stops answering, the
tab keeps the jails and bans from the last successful read and says when that was.

Pages and dialogs update live as new reads arrive.

## A Server's Fail2ban tab

- **Summary**: Fail2ban's state and version (and the container it runs in), how many jails, how many addresses are
  currently banned and when it was last read.
- **Jails**: per jail, addresses banned now and in total, failures, and the jail's ban time, find time and max retry.
- **Bans**: bans per hour over the last 7 days.
- **Banned Addresses**: every banned address with its jail, when it was banned and when the ban ends
  (**Permanent** for a ban without an end), searchable and filtered by jail, with **Unban** per row.
- **History**: bans, unbans and ban ends, each marked as made by Fail2ban or by WeManageIt (with who asked).
- **Ban and Unban Requests**: the latest requests on this Server and their state.

**Ban Address** bans one IPv4 or IPv6 address (not a range) in a jail this Server runs. Fail2ban blocks it at once, for
the jail's ban time.

## The fleet page

**Fail2ban** shows how many Servers run Fail2ban, how many addresses are banned, bans in the last 24 hours and how many
Servers have a ban spike, then:

- **Servers**: each Server's Fail2ban state, jails, banned addresses, bans in 24 hours and last read; open one to go to
  its Fail2ban tab.
- **Bans**: bans per hour across the fleet over the last 7 days.
- **Banned Addresses**: addresses banned anywhere, most widely banned first, with the Servers and jails that ban them.
  Search for an address or a range (such as `203.0.113.0/24`). **Unban** (or **Unban Everywhere** for an address
  banned on several Servers) lifts the ban wherever it is.
- **Ban and Unban Requests**: the latest requests across the fleet.

**Ban Everywhere** bans an address in one jail on the Servers you choose; Servers without that jail are skipped.

You see the Servers you can read; Ban Everywhere and Unban Everywhere reach only the Servers you may run things on.

## Ban and Unban

Ban and Unban are open to administrators and operators with **execute** access to the Server (see
[Permissions](PERMISSIONS.md)). They run as Fail2ban requests, not as Executions, so operators can use them too. Each
request:

- **refuses protected addresses**: the **Never Ban** list in the settings, WeManageIt's own address (from its public
  URL) and the address of the person asking;
- **waits for an approval** in [Approvals](APPROVALS.md) when the Fail2ban settings ask for one;
- asks for a **recent sign-in** before banning or unbanning on several Servers at once (unless the settings turn that
  off);
- runs one jail at a time, records each ban or unban in the Server's history and in the [Audit](AUDIT.md) log, then
  reads the Servers again so their tabs show the result.

A request is **Waiting for approval**, **Queued**, **Running**, **Done**, partly failed (**2 of 5 failed**), **Failed**
or **Not approved** (the approval was rejected, expired or cancelled; the reason is shown). Unbanning without naming a jail lifts the
ban in every jail that has it. One request reaches at most 2,000 jails.

## Alerts

Fail2ban raises alerts of type **Fail2ban ban spike or stopped**, delivered through your [Alerters](ALERTS.md)' rules:

| Alert | Level | Clears when |
| --- | --- | --- |
| **Ban spike** in a jail: at least the spike minimum of bans in 15 minutes, and that many times the jail's usual (its median 15-minute count over 7 days) | Warning, critical at four times the threshold | No 15-minute window of the last hour reaches the threshold |
| **Protected address banned**: Fail2ban banned an address on the Never Ban list or WeManageIt's own | Critical | No protected address is banned |
| **Fail2ban stopped answering** on a Server where it answered before | Warning | Fail2ban answers again |

## Settings

**Fail2ban Settings** on the fleet page (administrators):

| Setting | Default | What it does |
| --- | --- | --- |
| **Never Ban** | Empty | Addresses and ranges, one per line (up to 500), never banned through WeManageIt: your servers and admin networks. WeManageIt's own address and yours are always protected. Shared with [CrowdSec](CROWDSEC.md), and also edited on **Intrusion Protection**. |
| **Ban spike: at least this many bans in 15 minutes** | 20 | The smallest number of bans that counts as a spike. |
| **Ban spike: and this many times the usual** | 5 | How far above the jail's usual a spike must be. |
| **Keep history (days)** | 30 | How long bans, unbans and ban ends are kept (7 to 365). Ban history holds addresses, which are personal data. |
| **Keep ban counts (days)** | 90 | How long the counts behind the charts are kept (7 to 730). |
| **Approval needed for** | No request | **Unban requests** or **Ban and Unban requests** wait for an approval by an administrator or operator. |
| **Approvals wait (hours)** | 24 | How long an approval waits before it expires (1 to 720). |
| **Whoever asks may not approve their own request** | Off | Someone else must approve. |
| **Confirm who you are before banning or unbanning on several Servers at once** | On | Asks for a recent sign-in for fleet-wide requests. |

Saving the settings is audited; if someone else saved them since you opened them, reload and try again.

## API

| Route | What it does |
| --- | --- |
| `GET /api/environments/{id}/fail2ban` | A Server's Fail2ban: state, jails, banned addresses, bans per hour and latest requests |
| `GET /api/environments/{id}/fail2ban/events` | A Server's ban history (`limit`, `before`, `q`) |
| `POST /api/environments/{id}/fail2ban/refresh` | Read the Server's Fail2ban now |
| `POST /api/environments/{id}/fail2ban/ban`, `.../unban` | Ban or unban `address` in `jail` on this Server |
| `GET /api/fail2ban` | The fleet: Servers, totals and bans per hour |
| `GET /api/fail2ban/addresses` | Addresses banned across the fleet (`q` for an address or range) |
| `GET /api/fail2ban/requests` | Ban and Unban requests (`environment` for one Server) |
| `POST /api/fail2ban/ban`, `/api/fail2ban/unban` | Ban or unban `address` (in `jail`) on `servers` |
| `GET`, `PUT /api/fail2ban/settings` | The Fail2ban settings (administrators) |

Ban and unban answer `202` with the request; follow it on `GET /api/fail2ban/requests`.
