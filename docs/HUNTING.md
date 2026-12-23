# Hunting

**Security & Access → Hunt** searches the records [Detections](DETECTIONS.md) read: security events, traffic, the
audit trail, file changes and Observe's logs. Use it to answer a question a rule does not ask yet: which addresses
failed to sign in last night, what else one address did, or whether something happens more than last week. Hunting
only reads; it never collects anything new and never changes a Server.

**Flow Replay**, below the query, shows who one Server talked to over time, slot by slot; see [Flow replay](SECURITY-BEHAVIOUR.md#flow-replay).

## How it relates to the other pages

| | Hunt | [Detections](DETECTIONS.md) | [Cases](CASES.md) | [Observe](OBSERVABILITY.md) |
| --- | --- | --- | --- | --- |
| Asks | A question, now | The same question, every minute | What happened in one incident | Anything about metrics, logs and traces |
| Reads | The records Detections keep | The same records | Hits, alerts and records added as evidence | Observe's own stores |
| Leaves behind | Saved queries and exports | Hits, alerts and Cases | A timeline and a report | Dashboards and alert rules |

- A hunt uses the [condition language](DETECTIONS.md#the-condition-language) of detection rules, so a hunt that works
  becomes a rule with **Make a Rule**.
- Cases have their own evidence search for adding records to a Case; Hunt is for exploring before there is a Case.
- Observe's Explore is the place for general log queries (LogQL). Hunt reads the same logs through the same fields as
  rules (`body`, `bodyIp`, `label.<name>`), alongside the other sources.

## Running a hunt

Choose a **Source** (Security events, Traffic, Audit trail, File integrity or Logs), a **Period** (the last hour to
the last 7 days) and optionally one **Server**, and write a **Condition**, such as `action = "auth_failed" and port =
22`. An empty condition matches everything.

A hunt shows:

- **Matches** and how many records were read.
- **Over Time**: matches in 24 slices of the period. **Compare With the Period Before** adds the same slices of the
  period before and says how the count moved, such as "41 matches against 12 the period before, up 242%".
- **Top** values of up to three fields (the default fields when none are chosen): click a value to narrow the hunt to
  it.
- **Matches**: the newest 200, with credentials in free text masked. Open one to see every field.

Opening a record offers **pivots** on its addresses, people (`actor` in the audit trail), Servers, processes and
containers: **Only This**, **Leave Out**, or **Hunt in** another source with the same value in that source's field
(an address is `srcIp` in events, `remote` in traffic, `address` in the audit trail and `bodyIp` in logs).

## Saved queries

**Save Query** keeps the source, condition, period, Server and counted fields. Queries are your own unless shared:
**Share With Everyone Who Hunts** needs the **Detection rules** right or an administrator, and a shared query runs
over each reader's own Servers. Only its owner or an administrator changes or deletes one. Each person keeps up to
200.

## Exports and rules

- **Export CSV** and **Export JSON** download up to 10,000 matches, newest first, as you see them, and at most
  32 MiB. Credentials in free text are masked, and CSV cells that a spreadsheet could read as a formula are quoted,
  also after leading spaces. Exports are audited (`hunt.export`).
- **Make a Rule** opens the Detections rule editor with a draft: the same source and condition, grouped by the first
  counted field. Review the kind, window and severity, test it, then save it. Saving it needs the **Detection rules**
  right, like any rule.

## Who can hunt, and what they see

Anyone signed in may hunt, over the Servers they may read. Records of no Server, such as Cloudflare's, are for
administrators. The audit trail is for administrators only, as in Detections. Addresses older than the full-address
period (30 days by default) are kept truncated to their network, and hunts show them that way.

## Limits

- A hunt reads at most 200,000 records of the period (and as many of the period before when comparing) within 20
  seconds; past that it says the counts are of the newest records read, or stops and asks for a narrower hunt.
- Traffic over more than 24 hours is read per hour.
- Four hunts and exports run at once on each Core, and at most two of them for one person, so one person cannot
  keep others from hunting; past either limit you are asked to try again in a moment.
- A condition is at most 4 KiB.

## API

| Method | Path | What it does |
| --- | --- | --- |
| `POST` | `/api/hunt/run` | Run a hunt |
| `POST` | `/api/hunt/export?format=csv\|json` | Export a hunt |
| `GET`, `POST` | `/api/hunt/queries` | List or save queries |
| `PUT`, `DELETE` | `/api/hunt/queries/{id}` | Change or delete a query |

## Editions

Hunt is in the full WeManageIt and in [WeSecureIt](WESECUREIT.md). WeSecureIt runs no Observe, so a hunt over Logs
says the source is not kept there.
