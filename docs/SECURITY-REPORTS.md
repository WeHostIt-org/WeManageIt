# Security Reports

**Security & Access → Security Reports** is the security digest: one page that says how the last 7 or 30 days went,
built from what the security pages already keep. Download it as Markdown or CSV, or, as an administrator, send it to
the Alerters by hand or every week. Nothing new is collected for it.

While the digest is being built, the page says for how long. It stops waiting after 60 seconds and offers **Retry**. If
building again fails, the last digest stays, with the time it was read.

## What the digest holds, and where it comes from

| Part | What it says | From |
| --- | --- | --- |
| Detections | Hits in the period against the period before, by severity; marked false positives; hits open now; the 10 rules with the most hits | [Detections](DETECTIONS.md) |
| Cases | Opened, closed, open now and overdue; **mean time to acknowledge** and mean time to resolve | [Cases](CASES.md) |
| Exposure | Open exposure findings at the start and now (the exposure delta), opened and resolved | [Firewall Management](FIREWALL.md#findings) |
| Vulnerabilities | The **burn-down**: open findings at the end of each day, new and fixed | [Vulnerabilities](VULNERABILITIES.md) |
| Secrets | Secrets seen in logs: new and open | [Secret Scanning](SECRET-SCANNING.md) |
| Files | File changes, and those outside package updates | [File Integrity](FILE-INTEGRITY.md) |
| Configuration | Average assessment score at the start and now | [Assessments](ASSESSMENTS.md) |

- **Acknowledging** a Case is moving it out of **New**, the moment its response target is met. Alerts have no
  acknowledgement of their own, so the mean time to acknowledge is measured on Cases. It counts the Cases
  acknowledged in the period.
- The vulnerability burn-down counts findings as the Vulnerabilities dashboard does: findings disputed or covered by an
  exception today are left out of every day, so the last day matches the open count now.

Vulnerabilities keeps its own weekly [vulnerability report](VULNERABILITIES.md#reports) with priorities, owners and
due dates; the digest only takes the burn-down from it.

## Who sees what

Anyone signed in may open the digest. It counts the Servers they may read, as each page does: Cases they may see,
and vulnerability findings only of Servers they may see in Vulnerabilities (the part says "Not included" when there
are none). Records of no Server count for administrators only.

The digest **sent to the Alerters** is built over every Server, since its readers are whoever the routing rules
reach. Sending it is for administrators.

## Downloads

**Download Markdown** and **Download CSV** save the digest as you see it. The CSV has one row per figure (section,
metric, value), then the top rules; cells that a spreadsheet could read as a formula are quoted. In the Markdown,
rule names are written as plain text: characters Markdown reads as links, images, emphasis, code, table cells or HTML
are escaped. Downloads are audited (`security.report.download`). The API also returns it as JSON.

## Sending and the weekly digest

**Send to Alerters** sends the digest as a **Security report** alert (`security_report`, info) through the routing
rules, at most once a minute. Under **Schedule**, administrators can send the last 7 days every week, on a day and hour
in a time zone (Monday 08:00 UTC by default). The weekly digest is **off** by default. Every sent report is listed
under **Sent** for administrators, by hand or by schedule, and audited (`security.report.send`, `security.report.settings`).
The list keeps a year of sent reports by default ([Retention](DETECTIONS.md#retention): 30 to 1,095 days).

A notification channel gets the digest as Markdown, cut at 30,000 characters.

## API

| Method | Path | What it does |
| --- | --- | --- |
| `GET` | `/api/security-reports/digest?days=7\|30&format=json\|md\|csv` | The digest |
| `POST` | `/api/security-reports/send` | Send it to the Alerters (administrators) |
| `GET` | `/api/security-reports/deliveries` | Sent reports (administrators) |
| `GET`, `PUT` | `/api/security-reports/settings` | The weekly schedule (administrators) |

## Editions

Security Reports is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). Parts whose page an edition does not
serve show zero or "Not included".
