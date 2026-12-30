# Cases

A Case is a security investigation: a title, a severity, a status, an assignee and a timeline of the evidence that
led to it, the notes and tasks of the people working on it, and how it ended. Open **Security & access > Cases**.

## Cases and Incidents

An [Incident](INCIDENTS.md) is the operational response to something broken: it pages the on-call person, escalates,
updates status pages and ends with a review. A Case is the investigation behind a security event: what was seen,
where, by whom, what was done about it and why it was closed. They work together rather than replace each other:

- A Case can **link an Incident** (or create one with **Create Incident**) when the investigation needs paging,
  on-call or a status page. The Incident stays where it is; the Case shows it only to people who may open it.
- An Incident does not hold evidence; the Case does, with copies that keep their own privacy rules.
- Postmortem documents and recovery plans are added to a Case as **links**, to an in-app page or an https address.

## Opening a Case

- **From a detection hit**: **Open Case** or **Add to Case** in the hit's dialog on [Detections](DETECTIONS.md).
- **From an alert**: **Open Case** on an alert of a Server you can read.
- **From an address, host or user**: **New Case** with an indicator, or **Add Evidence** on an open Case.
- **From a detection rule**: see below.

Opening a Case needs the **Security cases** right (`cases.work`) or an administrator. If you are not an administrator,
you are put on the Case's sharing list, so a Case you open without a Server stays visible to you.

### From a detection rule

A rule's **Case** option opens Cases from its hits: **Open a Case per Hit**, or **Add to the Open Case**, which adds
each new hit to the rule's open Case for that Server and opens one when there is none. These Cases take the rule's
severity and ATT&CK techniques and are opened by **Detections**. A rule opens at most 100 Cases in a day; past that its
hits are still recorded as detections and alerts, and the rule's last run says why no Case opened.

## The timeline

Everything on a Case is an entry on its timeline, oldest first:

| Entry | What it holds |
| --- | --- |
| Detection hit | The hit's rule, group, counts and samples, copied when added |
| Alert | The alert's type, level, title and message |
| Record | A stored security event, traffic sample, file change, log line or (administrators) audit entry, found with **Add Evidence > Search Records** |
| Indicator | An address, host name, user or Server |
| Note | Text, up to 20,000 characters |
| Task | A to-do with a done mark |
| Link | An https address or an in-app page, such as a postmortem document or a recovery plan |
| File | An uploaded file (below) |
| Response | A ban, an isolated Server, a rotated secret or a closed account that was asked for here, with its live state |
| Activity | Status, severity, assignment, sharing, merge and Incident changes, by whom |

Evidence is append-only: entries are not edited or removed, so the timeline stays a record of the investigation. A
Case holds at most 2,000 entries. A closed Case takes only notes.

**Search Records** reads the last 1 to 168 hours of one source over the Servers you can read (or one of them), with an
optional condition in the [detection rules' language](DETECTIONS.md#the-condition-language). It reads at most 20,000
records and shows the latest 200.

## Status, closing and merging

A Case moves through **New**, **Investigating**, **Contained** and **Closed**. Closing needs a closure: **Resolved**,
**False Positive**, **Benign**, **Duplicate** or **Other**, and can record lessons learned.

**Merge** moves a Case's evidence, notes, tasks and files into another open Case, adds its Servers, sharing and tags
there, and closes it as a duplicate that points to the Case it went into.

## Response and resolution targets

Each severity has a target to respond (leave New) and to resolve (close), set in **Settings**:

| Severity | Respond within | Resolve within |
| --- | --- | --- |
| Critical | 1 hour | 24 hours |
| High | 4 hours | 3 days |
| Medium | 24 hours | 7 days |
| Low | 3 days | 30 days |
| Informational | 7 days | none |

A Case past a target shows **Overdue** and raises a **Security Case overdue** alert (`security_case_overdue`) at its
severity's level, which resolves when the Case responds or closes. Route it like any other [alert](ALERTS.md).
Changing the severity moves the targets, counted from when the Case was opened.

## Who sees what

A Case is shown to:

- administrators;
- its assignee and the people it is shared with;
- people who may read **every** Server tied to it.

A Case tied to no Server is for administrators unless it is assigned or shared. Adding evidence of a Server ties the
Case to it, so evidence can narrow who sees a Case; you can only add evidence of Servers you can read. Sharing shows
the whole Case, evidence included, so share it only with people who may see it.

| Action | Needs |
| --- | --- |
| See a Case, export it, download its files | As above |
| Open a Case | The **Security cases** right (`cases.work`) or administrator |
| Change, add to, assign, share, merge, link an Incident | The Security cases right, the Case's assignment, or administrator |
| Search the audit trail for evidence | Administrator |
| Change the settings | Administrator |

Each change is on the timeline and audited (`cases.create`, `cases.update`, `cases.item.add`, `cases.task`,
`cases.share`, `cases.merge`, `cases.incident`, `cases.response`, `cases.upload`, `cases.settings`), and so are
exports (`cases.export`) and file downloads (`cases.upload.download`).

## Privacy

Evidence is copied into the Case when added, so it outlives the records it came from. The copies follow the
[firewall's](FIREWALL.md#privacy-and-retention) **Keep Full Addresses** setting like the records do: after it, the
addresses in copied hits, alerts, records, indicators and notes keep only their /24 or /48 network, and the entry says
so. Passwords, tokens and keys in free text (paths, messages, notes) are masked when copied: values given to
secret-looking names (such as `DB_PASSWORD=` or `Authorization: Basic`), passwords in addresses (`https://user:…@`) and
on command lines (`--password`, `mysql -p`), bearer tokens, JWTs, cloud and Git hosting keys, private keys and long
opaque strings. Masking is a safety net, not a guarantee; uploaded files are kept as uploaded.

Closed Cases are removed after **Keep Closed Cases** days (365 by default, 30 to 3,650), files included.

## Files

**Upload File** adds a file of up to 10 MB, up to 250 MB for all of a Case's files, with an optional note: PDF, PNG, JPEG, GIF, packet captures (pcap,
pcapng), ZIP, gzip and text files such as logs, CSV and JSON. The type is checked from the contents, not the name;
programs, scripts and HTML are refused. Files are stored encrypted in the binary data store (Core's disk or the S3
repository [Flows](FLOWS.md) use) and are only ever downloaded, never shown or run in the browser.

## Exports

**Export** downloads the Case as a PDF, with the product's logo at its head, or as JSON: its facts, summary, lessons and timeline as you see them. Files are
listed, not included.

## Responses

Responses are **off** by default. With **Offer Responses on Cases** on in **Settings**, a Case you may change has a
**Respond** panel. A Case only records what was asked for and shows its state on the timeline; each action keeps the
rights, preview, confirmation, approvals and audit of the module that does it.

| Action | What happens | Who |
| --- | --- | --- |
| **Ban Address** | Opens the dialogs of the CrowdSec and Fail2ban pages, with their protected addresses | The **Block and unblock addresses** right |
| **Isolate Server** | Cuts one of the Case's Servers off from everything but WeManageIt and management access, with a preview, confirmation and rollback; the same button ends it. See [Isolating a Server](FIREWALL.md#isolating-a-server) | The **Firewall Rule Changes** right, on Servers you may run things on |
| **Rotate Secret** | Starts the rotation set up for a secret under **Secrets** | Administrators |
| **Close Account** | **Suspend** signs the account out and refuses sign-in until it is made active again; **Disable** also deletes its API keys for good. It needs a reason, the name typed back and a recent sign-in, and **another administrator must approve it** before anything happens | Administrators; for an administrator's account, super administrators |

You cannot close your own account. A Fail2ban ban offers the jails the chosen Server actually runs, as the Fail2ban page
last read them. When that Server runs no jails, or they could not be read, the dialog says so and you choose another
Server or CrowdSec.

## Work issues

A Work project's **Alert Intake** can open an issue for each new Case (**Security Cases** as a source; see [Work](WORK.md#alert-intake)). The issue holds the Case's number, title and summary as plain text and links to the Case; evidence stays here. Status and severity changes and closing are posted to the issue as comments. A change to a Case that has no open issue opens none: only a new Case does. Intake takes only the Cases its acting person may open here, as **Who sees what** describes.

## Editions

Cases are in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). WeSecureIt has no Incidents, so Cases there do
not link to one, and bans through Fail2ban are not offered there.

## API

The routes are under `/api/cases` in the [API reference](openapi.json). Request bodies are limited (64 KiB, 10 MB for
a file); lists return at most 500 Cases.
