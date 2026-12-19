# Security analytics

Security analytics is the set of pages under **Security & Access** that look for trouble in what WeManageIt already
collects, help you work it, and report on it. Nothing in it bans, blocks or changes a Server on its own: it records,
alerts and lets people act.

This page explains how the parts fit together and what is off until someone turns it on. Each part has its own page
with the details.

## The parts

| Part | What it does | Reads |
| --- | --- | --- |
| [Detections](DETECTIONS.md) | Rules that turn records into hits, each hit an alert | Security events, traffic, the audit trail, file changes and logs |
| [Behaviour detectors](SECURITY-BEHAVIOUR.md) | Patterns over hours: beaconing, odd DNS, scanning, unusual outbound volume, sign-in attacks, compared with each Server's baseline | Flows, DNS records from the IDS add-ons and WeManageIt's sign-ins; log files offline |
| [File Integrity](FILE-INTEGRITY.md) | Watches files, users, groups, kernel modules and privileged containers on Servers for change | The agent on each Server where it is on |
| [Cases](CASES.md) | Investigations: hits, alerts, findings and notes gathered under one title, with an owner and a timeline | What people add |
| [Assessments](ASSESSMENTS.md) | Checks a Server's configuration against packs of checks and scores it | The agent on each Server where it is on |
| [Hunt](HUNTING.md) | Ad hoc searches over the same records rules read, to find what no rule caught yet | The same sources as Detections |
| [Secret Scanning](SECRET-SCANNING.md) | Finds passwords, keys and tokens written into logs and Flow data, and can mask them as logs arrive | Observe's logs and Flow data |
| [Security Reports](SECURITY-REPORTS.md) | A digest of hits, Cases, exposure, vulnerabilities and findings over 7 or 30 days | All of the above |

## How they fit together

1. **Records come in.** The firewall and its sources write security events, traffic collection writes traffic, every
   change writes the audit trail, File Integrity writes file changes and Observe keeps logs.
2. **Detections reads them.** Enabled rules run every minute on the active Core and record hits. A hit raises an alert
   through the Alerters, and its addresses are truncated after the full-address period like every other record.
3. **Hunt finds what rules miss.** A search that proves useful becomes a draft rule with **Make a Rule**.
4. **Cases hold the work.** Open a Case from a hit, an alert, a file change, a failed check or a secret finding, add
   more evidence, assign it and close it with what was learned. A Case can link an Incident.
5. **Assessments and Secret Scanning find standing problems.** A failed check or a secret in a log is a finding to fix,
   not an event; both can be put in a Case.
6. **Coverage shows the gaps.** Detections' **Coverage** tab maps rules to ATT&CK techniques, so you can see which
   techniques no enabled rule watches.
7. **Security Reports sums it up** for a period, to download or to send to the Alerters.

## Off until someone turns it on

| What | Default | Where to turn it on |
| --- | --- | --- |
| Detection rules | The starter pack is installed as drafts; no rule runs until it is enabled | Detections → Rules |
| File Integrity | Off on every Server | File Integrity → a Server's settings |
| Assessments | Off on every Server | Assessments → a Server's settings |
| Secret scanning of logs | Off | Secret Scanning → Settings |
| Masking secrets as logs arrive | Off | Secret Scanning → Settings |
| Weekly security digest | Off | Security Reports → Settings |
| Ban actions on Cases | Off | Cases → Settings |
| Traffic as a detection source | Off on every Server | Firewall → Traffic |
| Noisy behaviour detectors (rare top-level domains, new sign-in sources, privilege use) | Off | Detections → Behaviour → Behaviour Settings |

On by default: the detection engine (with no rule enabled it does nothing), the quieter behaviour detectors (they raise
alerts from medium findings and never block), Hunt for everyone who can sign in, Cases
for those with the **Security cases** right, and the digest to download.

## Who sees what

Everyone sees only the Servers they can read. Hits, file changes, findings, check results, hunts and the digest are
filtered by that, on the pages, in the [API](openapi.json), in the [`wmi security` commands](CLI.md) and in the
[MCP tools](MCP.md#security-analytics). Rules over the audit trail, the settings and the retention are for
administrators. The rights involved are:

| Right | Lets you |
| --- | --- |
| **Detection rules** (`detections.manage`) | Write, enable and tune rules; mark false positives; share hunts |
| **Security cases** (`cases.work`) | Open and work Cases |
| **File integrity collection** (`fim.collect`) | Turn File Integrity on and off for Servers you may change |
| **Configuration assessment** (`assessments.run`) | Turn Assessments on and off for Servers you may change |
| **Security analysis** (`security.analyze`) | Ask for check exceptions; mark secret findings on Servers you may change |

## Keeping data

How long hits, file changes, closed secret findings, assessment scores and sent reports are kept is set on Detections'
[Retention](DETECTIONS.md#retention) tab. By default they follow the firewall's **Keep Events** period (scores and sent
reports: a year). Open hits and open findings are never removed. Closed Cases follow the Case settings.

## From the command line and from assistants

- `wmi security` reads the overview, hits, rules, Cases, coverage, secret findings, the digest and the retention. See
  [CLI](CLI.md).
- The MCP endpoint offers the same reads as tools for AI assistants. See [MCP](MCP.md#security-analytics).

Both are read-only and use the rights of the key's owner.

## Editions

Everything here is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). WeSecureIt runs no Observe, so rules over
logs wait for their source there, Secret Scanning says the scanner is not available, and the MCP tools are not offered
(WeSecureIt serves no MCP endpoint; `wmi security` works). See [Editions](EDITIONS.md).
