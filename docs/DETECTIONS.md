# Detections

**Security & Access → Detections** runs detection rules over what WeManageIt already keeps: the security events of
[Firewall](FIREWALL.md) (host firewall, Fail2ban, CrowdSec, Pangolin, Traefik and Cloudflare), the traffic it samples,
WeManageIt's own audit trail, the changes [File Integrity](FILE-INTEGRITY.md) finds and, where Observe runs, the logs
Observe collects. Rules are written here or imported from
Sigma, tested against the last hours, then enabled. Each new hit raises an [alert](ALERTS.md), so it reaches the alert
rules, channels and incidents you already have.

To explore the same records before writing a rule, use [Hunt](HUNTING.md); its **Make a Rule** opens this page's rule
editor with a draft.

Nothing here collects new data, and nothing here acts on a Server. A hit never bans, blocks or isolates anything: to
ban an address, use [CrowdSec](CROWDSEC.md) or [Fail2ban](FAIL2BAN.md), with their own rights, protected addresses and
approvals.

The **Behaviour** tab holds the [behaviour detectors](SECURITY-BEHAVIOUR.md): beaconing, odd DNS, scanning, unusual
outbound volume and sign-in attacks, found by patterns over hours rather than by rules.

## Sources

| Source | What a record is | Needs |
| --- | --- | --- |
| Security events | One event of the firewall's event store: a blocked connection, a ban, a refused sign-in, a WAF action | Firewall Management reading the Server, its proxies or Cloudflare |
| Traffic | One minute of traffic between a Server and a remote address, port and process | Traffic collection turned on for the Server (Firewall → Traffic) |
| Audit trail | One audited action in WeManageIt, such as a sign-in or a rights change | Nothing; rules over it are for administrators |
| Logs | One log line Observe keeps, such as a journal or auth log line | Observe (not in WeSecureIt). Without it, rules over logs wait and say why |
| File integrity | One change File Integrity found: a file added, modified, re-permissioned or removed, or a new user, group, kernel module or container with host access | File Integrity turned on for the Server (Security & Access → File Integrity) |

Each source's fields are listed in the rule editor (**Fields of …**). Addresses are compared as addresses: `srcIp in
(10.0.0.0/8)` matches any address in the network, and a truncated address (see below) matches the addresses inside it.

## Rules

A rule has a name, a severity (Informational, Low, Medium, High or Critical), a source, a condition and a kind:

- **Match**: every record meeting the condition is a hit. Matches of the same Server and group, within the window,
  gather into one hit.
- **Threshold**: a hit when, within the window, every count is reached, per Server and group. A count is records
  meeting the rule's condition (and, optionally, one of its own), or with **Distinct Values Of**, how many different
  values of a field they show: 20 different ports from one address in 5 minutes is a port scan.
- **New value**: a hit when a Server shows a combination of the chosen fields that it has not shown within the
  baseline (1 to 90 days). The first run learns the baseline from the stored history, so enabling such a rule does not
  report everything at once.

Hits are always kept per Server; **Group By** adds up to four fields, such as `srcIp` or `actor`. A hit stays open
while the rule keeps matching its group within the window, and its count and samples grow. When nothing matches for a
whole window, the hit closes and its alert resolves.

Rules have a lifecycle: **Draft** (saved, not running), **Enabled**, **Enabled, Tuned** (running with an active
suppression) and **Disabled**. Every change saves a new version; the rule's dialog lists them. Changing an enabled
rule's definition closes its open hits and, for a new value rule, learns the baseline again.

### The condition language

Conditions are parsed and checked before they are saved; they are never passed to SQL or a shell.

| Write | Means |
| --- | --- |
| `action = "block"`, `action != "allow"` | Equal or not equal, ignoring case |
| `port >= 1024 and port < 2048` | Numeric comparisons on number fields |
| `path contains "/wp-"`, `startswith`, `endswith` | Text containment, ignoring case |
| `userAgent like "curl/*"` | Wildcards: `*` any text, `?` one character |
| `userAgent matches "^python-requests/"` | A regular expression (at most 512 bytes, 16 per condition) |
| `srcIp in (10.0.0.0/8, 192.168.0.0/16)`, `geo in ("NL", "DE")` | One of a list (at most 256 values) |
| `"Failed password"` | A keyword anywhere in the record's text (the line, for logs) |
| `and`, `or`, `not`, `( )` | Combinations; `not` binds tightest, then `and`, then `or` |

Logs also have `label.<name>` for Observe's labels, such as `label.unit = "ssh.service"`, and `bodyIp`, the first
address in the line. A condition is at most 4 KiB, 1,024 parts and 32 levels deep.

### Testing

**Test Rule** runs the rule, as it stands in the editor, over the last 1 to 168 hours of the Servers you can read: at
most 200,000 records and 20 seconds. Thresholds are counted in consecutive windows; a new value rule learns from the
first quarter of the period and reports the rest. With an existing rule, its active suppressions apply. A test changes
nothing.

## The starter pack

WeManageIt installs these rules as drafts, once for each tenant: every tenant has its own copy, which only it can
change. They run only once you enable them, and your changes to them are kept.

| Rule | Source | Kind |
| --- | --- | --- |
| SSH Brute Force | Logs | Ten failed SSH sign-ins from one address in 10 minutes |
| SSH Sign-in After Failures | Logs | A sign-in after five failures from the same address in 15 minutes |
| Administrator Sign-in From a New Country or Network | Audit trail | New value of country and network per administrator (needs GeoIP) |
| Sudo or Su Failures | Logs | Three failures in 10 minutes |
| Container Started with Privileged Flags | Logs | A logged docker, podman or nerdctl command line with privileged or host flags |
| Windows Brute Force | Logs | Ten failed sign-ins from one address on a Windows server in 10 minutes |
| Windows Sign-in After Failures | Logs | A sign-in after five failures from the same address in 15 minutes |
| New Windows Account | Logs | An account created |
| New Windows Administrator | Logs | A new member of Administrators, Remote Desktop Users, Domain Admins or a similar group |
| Windows Security Log Cleared | Logs | The Security log cleared |
| New Windows Service | Logs | A service installed (needs log collection set to everything) |
| Docker Socket Access | Logs | A log line naming `docker.sock`, such as an audit rule watching it |
| New Listening Port Receiving Traffic | Traffic | New value of port and protocol for incoming traffic |
| Outbound Traffic to a New Country | Traffic | New value of country for outgoing traffic (needs GeoIP) |
| Mass Deletion in WeManageIt | Audit trail | Twenty deletions by one person in 10 minutes |
| New API Key | Audit trail | An API key created |
| Rights or Role Changed | Audit trail | Permissions granted or revoked, or a role changed |
| Secret Revealed | Audit trail | A backup key or other secret revealed |
| Pangolin Sign-in Failures | Security events | Twenty refused Pangolin sign-ins from one address in 10 minutes |
| Cloudflare WAF Spike | Security events | Two hundred blocked or challenged requests for one host in 15 minutes |
| SSH Authorized Keys Changed | File integrity | An `authorized_keys` file added, changed, re-permissioned or removed |
| New User or Group | File integrity | A user or group added |
| Cron or Systemd Unit Changed | File integrity | A cron table or systemd unit changed outside a package update |
| System Binary Changed Outside a Package Update | File integrity | A program in a `bin` or `sbin` directory added or changed outside a package update |
| Sudoers Changed | File integrity | The sudo configuration changed outside a package update |
| New Kernel Module Loaded | File integrity | A kernel module loaded that was not at the previous scan |
| Container with Host Access | File integrity | A container started, or changed, with privileged mode, host namespaces, dangerous capabilities or a sensitive mount |

The two container rules read log lines, so they see only what a Server logs: WeManageIt does not watch process
creation. Test them against your logs before enabling them.

## Importing Sigma rules

**Import Sigma** converts a [Sigma](https://sigmahq.io/) rule into a draft. The rule keeps its title, description,
references, tags (ATT&CK techniques such as `attack.t1110` become links), author, license and its original YAML.

| Sigma log source | Becomes |
| --- | --- |
| `category: firewall` | Security events (`src_ip`, `dst_ip`, `dst_port`, `action`) |
| `category: webserver` or `proxy` | Security events of Traefik, Pangolin and Cloudflare (`c-uri`, `cs-method`, `c-useragent`, `sc-status`…) |
| `product: linux` and other services | Logs; keywords and fields match the line |
| `product: wemanageit`, `service: audit` | Audit trail |

Selections, lists, the modifiers `contains`, `startswith`, `endswith`, `all`, `re`, `cidr`, `gt`, `gte`, `lt`, `lte`
and `exists`, conditions with `and`, `or`, `not`, `1 of`, `all of` and `them`, and `count()` with `by` and
`timeframe` convert. Rules WeManageIt cannot answer are refused with the reason: process creation, Windows and cloud
log sources, other modifiers (such as `base64`) and correlation rules. Fields it cannot map are refused too, rather than
silently ignored; the conversion lists anything it changed as notes.

## Hits

**Hits** lists hits, latest first, filtered by state, severity and rule. A hit shows its Server, group, count, first and
last match, the rule's ATT&CK techniques and up to five sample records.

You see hits of the Servers you can read. Hits tied to no Server (from the audit trail, or Cloudflare events not
linked to a Server) are shown to administrators only, and so are rules' counts of them.

### Tuning

- **Mark False Positive** records that a hit was not a threat, with a note. The rule's false-positive count shows how
  noisy it is.
- **Suppress Similar** keeps records meeting a condition, suggested from the hit's group, out of the rule for 1 hour
  to 90 days, with a reason. Each record kept out is counted on the suppression, and you can end it early.

### What the counts cover

The overview says what its counts rest on under **What These Counts Cover**: the sources that are available, how many rules run, the rules and sources that do not count, and the time the figures were read. **Show Open Hits** and **Show False Positives** open the hits behind them.

## Coverage

**Coverage** maps the rules to the MITRE ATT&CK matrix: the tactics from Initial Access to Impact, with the techniques
that can happen on Linux Servers, containers and WeManageIt itself (Reconnaissance and Resource Development happen
outside your Servers and are left out). A rule counts toward the techniques its `attack.tNNNN` tags name; a
sub-technique such as `attack.t1548.003` counts toward its technique. Each technique says, in words and with an edge
colour that only repeats it:

- **Covered by N rules**: an enabled (or enabled and tuned) rule names it.
- **Rules not enabled**: rules name it, but none is enabled, such as the starter pack's drafts.
- **Gap**: no rule names it.

It also shows each technique's hits in the last 30 days on the Servers you can read, and lists techniques rules name
outside the matrix. **Show** narrows it to gaps, covered techniques or those with hits. Coverage says what rules look
for, not how well: a covered technique can still be missed by a rule's condition. To fill a gap, write a rule, convert
a Sigma rule, or make one from a [hunt](HUNTING.md).

ATT&CK is a registered trademark of The MITRE Corporation.

## Alerts

Each new hit raises an alert of type **Detection rule hit** (`security_detection`), unless the rule has **Raise an
Alert** off. Informational and Low hits raise info alerts, Medium warnings, High and Critical critical alerts. The alert
names the rule, Server, group and ATT&CK techniques, stays open while the hit is open, and resolves when it closes or
the rule is disabled or changed. Route these alerts to channels or [incidents](INCIDENTS.md) with alert rules like any
other.

## Cases

A rule's **Case** option turns its hits into [security Cases](CASES.md#from-a-detection-rule): **No Case** (the default),
**Open a Case per Hit**, or **Add to the Open Case**, which adds each new hit to the rule's open Case for that Server and
opens one when there is none. A rule opens at most 100 Cases in a day. From a hit's dialog, **Open Case** and **Add to Case** do the same by hand.

A rule records at most **Hits per Rule per Run** hits each run (100 by default), so a noisy rule cannot flood alerts;
its last error says how many it left out.

## Privacy and retention

Hits follow the firewall's settings: their samples and groups keep full addresses for **Keep Full Addresses** days
(30 at most), then only the address's /24 or /48 network, in samples and in log text alike. Closed hits are removed
after **Keep Events** days unless the **Retention** tab sets a period of their own. Values a new value rule remembers
are removed once older than its baseline.

## Retention

Administrators choose under **Retention** how long Security analytics keeps each kind of data it makes. The hourly
upkeep on the active Core applies the periods.

| Data | Kept | Choices |
| --- | --- | --- |
| Closed detection hits | As long as security events (the firewall's **Keep Events**, 90 days by default) | That, or 7 to 730 days |
| [File changes](FILE-INTEGRITY.md) | As long as security events | That, or 7 to 730 days |
| Resolved and false-positive [secret findings](SECRET-SCANNING.md) | As long as security events | That, or 7 to 730 days |
| Daily [assessment](ASSESSMENTS.md) scores | 365 days | 30 to 1,095 days |
| Sent [security reports](SECURITY-REPORTS.md) | 365 days | 30 to 1,095 days |

Open hits and open secret findings are never removed, however old. Closed [Cases](CASES.md) follow the Case settings'
own period, which the tab shows. Addresses are truncated to their network after the full-address period whatever is
chosen here. Changes are audited (`security.retention`) with the periods before and after.

## Settings

Administrators set, under **Settings**:

- **Run Detection Rules**: the engine's switch. Off, no rule runs; hits already recorded stay.
- **Run Every**: 30 to 600 seconds (60 by default).
- **Hits per Rule per Run**: 1 to 1,000.

Rules run on the active Core only. Each run reads what is new since the last one (security events and the audit trail
by position, traffic and logs by time with a 2-minute overlap for late records), so a backlog is read over the next
runs, not skipped.

## Who can do what

| Action | Needs |
| --- | --- |
| Read the overview, hits, rules, coverage and fields; test a rule | Sign-in; hits, coverage and tests cover the Servers you can read |
| Write, import, enable and disable rules; add and end suppressions; mark false positives | The **Detection rules** right (`detections.manage`) or administrator |
| Write, test or change rules over the audit trail | Administrator |
| Change the settings and the retention | Administrator |

Every change is audited (`detections.rule.create`, `detections.rule.save`, `detections.suppression.add`,
`detections.suppression.end`, `detections.hit.false_positive`, `detections.settings`, `security.retention`).

## Editions

Detections is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). WeSecureIt runs no Observe, so rules over logs
are listed as waiting for their source there.

## API

The routes are under `/api/detections` in the [API reference](openapi.json): the overview, hits, rules with their
versions and suppressions, tests, Sigma conversion, fields, ATT&CK coverage, settings and retention
(`/api/detections/retention`). [Hunting](HUNTING.md) is under `/api/hunt`. Request bodies are limited (128 KiB for a rule
with its Sigma YAML, 64 KiB otherwise).
