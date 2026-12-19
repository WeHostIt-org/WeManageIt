# Behaviour detectors

**Security & Access → Detections → Behaviour** finds behaviour that no single record shows: a Server calling the
same address every five minutes, a burst of failed DNS lookups, one address trying thirty ports, a Server sending far
more data than it usually does, or many failed sign-ins followed by a success. [Detection rules](DETECTIONS.md) match
records one by one; behaviour detectors look at patterns over hours and compare them with what is normal for each
Server.

A finding is a lead to check, not a verdict. Nothing here bans, blocks or changes a Server. If you want a finding to
block an address, set that response up yourself, for example with a [Runbook](RUNBOOKS.md) on the alert.

## The detectors

| Detector | Looks for | Reads | Noise | On by default |
| --- | --- | --- | --- | --- |
| Beaconing | Connections to the same address and port at regular intervals | Flows | Some | Yes |
| Algorithmic domain names | Several long, random-looking names from one client | DNS records | Some | Yes |
| Burst of failed lookups | Many lookups for names that do not exist | DNS records | Quiet | Yes |
| DNS tunnelling | Long labels and many subdomains under one domain | DNS records | Some | Yes |
| Rare top-level domain | Lookups under uncommon top-level domains | DNS records | Noisy | No |
| Blocked DNS activity | Repeated lookups a DNS filter refused | DNS records | Quiet | Yes |
| Scanning | One source trying many ports or many hosts | Flows | Quiet | Yes |
| Unusual outbound volume | A day's outbound bytes far above the Server's baseline | Flows and their baseline | Some | Yes |
| Success after failures | Failed sign-ins from one source, then a success | Sign-ins | Quiet | Yes |
| Password spraying | Failed sign-ins across many accounts from one source | Sign-ins | Quiet | Yes |
| Sign-in from a new source | An account signing in from an address it never used in the baseline | Sign-ins and their baseline | Noisy | No |
| Odd TLS certificate | Self-signed, very short-lived or mismatched certificates | Zeek certificate logs (offline) | Some | Yes |
| Cloud audit event | Root use, logging stopped, keys made, sign-ins without MFA | Cloud audit logs (offline) | Quiet | Yes |
| Repeated service crashes | Crash patterns in syslog or the journal | Syslog and journal files (offline) | Some | Yes |
| Repeated privilege use | Bursts of sudo and su | Syslog and journal files (offline) | Noisy | No |

Each detector's page in the Behaviour tab says what it cannot see. The Detectors table shows each one's state in the
last pass: **Ran**, **No Data** (nothing it reads was in the window), **Learning** (its baseline is not ready yet) or
**Off**.

### What Core reads

Core runs the detectors every hour over the last 24 hours (a setting) of what it already stores:

- **Flows** that the agents collect for [Firewall Management](FIREWALL.md) traffic collection.
- **DNS records** from the IDS add-ons (Zeek or Suricata) on Servers where they run.
- **WeManageIt's own sign-ins** from the audit trail. Failed sign-ins do not name the account, so Password Spraying and
  Success After Failures see WeManageIt's own sign-ins by source address only.

TLS certificates, cloud audit logs and syslog or journal files are read only by the offline hunt below.

### Severity

Detectors that rest on timing or volume alone (beaconing, failed lookups, tunnelling, blocked lookups, scanning,
outbound volume, crashes and privilege use) report **medium at most**. Regular traffic and large transfers have
innocent causes: backups, updates, monitoring. A finding is raised to high only when other evidence agrees, such as a
beacon to a name that also looks generated. Such a finding is marked **Capped** in the list and says so in its alert.

### Baselines and warm-up

Unusual Outbound Volume and Sign-In From a New Source compare the window with the days before it: 14 days by default
(7 to 90, a setting). They wait until half of the baseline has data, at least 3 days, and say **Learning** until
then. The Behaviour tab says how many days the baselines have.

### Noisy detectors and host groups

Noisy detectors are off until an administrator turns them on. Any detector can run for every Server or only for the
Servers in chosen [environment groups](FLEETS.md), so you can try a noisy one on a few Servers first. Sign-in detectors
always look at WeManageIt's own sign-ins.

### Exclusions

Leave out what you know is fine: your scanners, backup targets and monitoring (networks or single addresses), domains
(a domain covers its subdomains), Servers and accounts. Exclusions apply to every detector. A range shorter than /8
(IPv4) or /16 (IPv6), or a whole public suffix such as `com` or `co.uk`, leaves out a large part of the internet:
saving one needs **Allow Broad Exclusions**. Exclusions and detector groups say what is not watched, so only
administrators see them.

A destination counts as shared software (left out of beaconing) when many Servers reached it during the baseline, not
in the window: the same malware on many Servers does not hide itself.

## Findings

A finding is kept once per detector, Server, subject and peer, and where it helps one detail more: the port for
beaconing, the size (a power of ten of the bytes) for outbound volume, the program (sudo or su) for privilege use. Seen
again, it is updated and counts the passes it was seen in. Each finding shows what was seen, why the detector thinks it matters, what to check and the evidence: up to
20 rows of the records behind it.

- **Close as Reviewed** or **Mark False Positive** needs the Detection Rules right or an administrator, with an
  optional note, and is audited. A false positive stays closed when it is seen again for **False Positive Holds
  (Days)** (60 by default); after that, or at once when its severity rises, it opens again. A reviewed one opens again
  on new activity.
- **Export JSON** gives the finding with its evidence and `schema_version`, in the same layout as the offline hunt.
  **Export CSV** gives one row per evidence row, with a `schema_version` column. Exports are audited.
- **Replay Flows** opens Flow Replay in Hunt for the finding's Server and peer.
- A finding raises a **Security detection** alert when it first reaches the alert severity (medium by default; low,
  high or none is a setting) while open: when it is new, when its severity rises past the setting later, and when a
  reviewed finding opens again. Closing the finding resolves it. Alerts name the finding, never an address, in their
  key.
- Sign-in findings raise **Identity** alerts, which only administrators see, without the address or the account.
- One subject makes at most 10 new findings a pass; beyond that one alert says how many were left out.

People see findings on the Servers they may read. Findings about WeManageIt's own sign-ins are for administrators.

## Flow replay

**Security & Access → Hunt → Flow Replay** shows who a Server talked to over time, slot by slot: each peer's direction,
port, process, connections and bytes. Choose a Server, a window up to 7 days and optionally one peer. Each slot shows
at most 25 peers, busiest first; windows over a day read the hourly roll-up. Flow Replay only reads. It is a hunt: it
takes one of your hunt slots (two at once per person) and stops after 20 seconds.

## Offline hunt

`wmi security hunt <path>` runs the detectors over log files on a machine with no Core, for incident response on a
Server that is not enrolled yet. It reads only the path it is given (a file or a directory of up to 1,000 files) and
writes only to the screen or `--out`.

```sh
wmi security hunt /var/log                       # text summary of findings
wmi security hunt ./logs --format json --out findings.json
wmi security hunt ./zeek --detectors all --window 12h --exclude 10.0.0.0/8
```

It reads Zeek logs (TSV or JSON: conn, dns, ssl, x509), journal exports (`journalctl -o json`), syslog, dnsmasq and
Pi-hole logs, and CloudTrail JSON. Compressed files must be decompressed first. The window is the `--window` (24
hours by default) before `--until` (a time such as `2026-12-18T10:00:00Z`; now by default), never before the newest
record, so a line with a forged time cannot move it. What comes before the window is the baseline. Records dated more
than five minutes ahead of the machine's clock are left out and counted on standard error. Formats are `text`, `json`,
`csv` and `html`.

The offline hunt keeps at most 500,000 records from one file, 500,000 about one host and 2,000,000 in all; lines over
64 KiB are read past in chunks and skipped. Its memory is bounded by those records, one line and, for CloudTrail, one
document of 256 MiB. File names and errors are cleaned before they are printed.

## Limits

- Detectors see only what WeManageIt collects. Encrypted tunnels, DNS over HTTPS and traffic not collected by the
  agents are invisible to them.
- One pass reads at most 200,000 flows, 200,000 DNS records and 200,000 sign-ins, newest first. When a bound drops
  input, the Behaviour tab says so, and a baseline cut short never raises a finding's severity.
- A pass keeps at most 500 findings, shared fairly between detectors (each keeps its best first) and at most 25 about
  one subject, so one noisy client cannot hide what other detectors find. Group choices apply before that limit.
- A pass runs in the background, one at a time; every Core shows the last pass's state.
- Hostile log content is treated as data: lines over 64 KiB are skipped, state per key is bounded, and text in
  findings is cleaned before it reaches an alert.
- Past the [full-address period](FIREWALL.md) addresses in findings are cut to their /24 or /48 network and the
  evidence is dropped; this covers the subject, peer, summary and key, and IPv4-mapped addresses. Closed findings are
  kept as long as detection hits ([retention](DETECTIONS.md#retention)); open ones stay until they are closed.

## Settings

Administrators, in their own right (not through delegation), change these with **Behaviour Settings**:

| Setting | Default | Range |
| --- | --- | --- |
| Run Behaviour Detectors | On | |
| Look Back (Hours) | 24 | 1 to 168 |
| Baseline (Days) | 14 | 7 to 90 |
| Alert From | Medium and above | Low, medium, high or no alerts |
| False Positive Holds (Days) | 60 | 1 to 365 |
| Detectors | Noisy ones off | Each on for every Server or for chosen groups |
| Exclusions | None | Networks, domains, Servers and accounts, 1,000 values at most |
| Allow Broad Exclusions | Off | Needed to save very wide ranges or public suffixes; not kept |

Saving is audited and runs the next pass at once.

## Editions

Behaviour detectors are part of [Detections](DETECTIONS.md) in WeManageIt and in WeSecureIt.

## API

| Method | Path | |
| --- | --- | --- |
| GET | `/api/detections/behaviour` | Findings, detectors and settings |
| GET | `/api/detections/behaviour/{id}` | A finding with its evidence |
| GET | `/api/detections/behaviour/{id}/export?format=json\|csv` | Export a finding |
| POST | `/api/detections/behaviour/{id}/close` | Review a finding |
| GET, PUT | `/api/detections/behaviour/settings` | Settings (administrators) |
| GET | `/api/hunt/flow-replay?server=&from=&to=&peer=` | Flow replay |

See the [API reference](API.md) for the details.
