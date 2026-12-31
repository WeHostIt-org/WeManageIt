# Connecting a billing system

WeManageIt does not bill tenants. For tenants it holds no prices, invoices, payment methods, card data or payment tokens, and it never computes an amount of money. A billing system of your choice does that, outside WeManageIt, and is connected in two directions:

- **Usage out.** The billing system reads each tenant's metered usage for a period from the usage export and prices it itself.
- **Status in.** The billing system tells WeManageIt that a tenant is paid up (current) or overdue, with a signed billing signal. With automatic suspension on, an overdue tenant becomes read-only after a grace period; its servers and executions keep running and nothing is deleted.

The [Business workspace](BUSINESS.md#services-and-quotes) is a separate thing. There, the company that runs WeManageIt keeps its own prices, quotes, contracts and suppliers' bills, and hands invoices to its own accounting system. It takes and makes no payments, and nothing in it reaches a tenant.

Everything here needs tenancy on ([Tenants](TENANTS.md)) and the platform right **Tenant billing links** (`tenants.billing`). The design and its safeguards are in [TENANCY.md](TENANCY.md#what-tn7-puts-in-place).

## 1. Link each tenant

Open **Tenants**, choose a tenant, open its **Billing** tab and choose **Edit Link**. Enter the billing system's identifiers for the tenant:

- **Customer Reference**: the customer's ID in the billing system, such as `cus_42`. Required.
- **Subscription Reference**: the subscription's ID, if you bill per subscription. Optional.

References are identifiers, never names or addresses: up to 100 letters, digits, dots, colons, underscores and hyphens. No two tenants share the same references. The first save gives the tenant a **link ID**, such as `wmibl_3k7q…`, which never changes. Store it in the billing system next to the customer: signals name the tenant by it.

The same through the API (a platform staff API key may do this):

```http
PUT /api/tenants/42/billing
Content-Type: application/json

{"customerRef": "cus_42", "subscriptionRef": "", "version": 0}
```

The answer's `link` is the link ID. `version` is the link's version; send the one you read when you change it again.

A tenant's plan is set as before, under **Quota** (`PUT /api/tenants/{id}/quota`). The plan holds limits only; what a plan costs is the billing system's business.

## 2. Read usage

```http
GET /api/tenancy/billing/usage?month=2026-11
Authorization: Bearer <platform staff API key>
```

Or `from=2026-11-01&to=2026-11-30` (at most 366 days), and `tenant=42` for one tenant. The export comes a page at a time: up to `limit` tenants (1 to 200, 100 by default) in order of tenant ID. When `next` is not `null`, ask again with `after=<next>` and the same period until it is. The answer:

```json
{
  "from": "2026-11-01",
  "to": "2026-11-30",
  "generatedAt": "2026-12-01T00:05:00Z",
  "tenants": [
    {
      "tenantId": 42,
      "link": "wmibl_3k7q...",
      "customerRef": "cus_42",
      "subscriptionRef": "",
      "planId": 2,
      "billingStatus": "current",
      "usage": [
        {"kind": "servers", "unit": "count", "days": 30, "max": 5, "last": 4, "daySum": 128, "total": null},
        {"kind": "flow_runs", "unit": "count", "days": 30, "max": 310, "last": 120, "daySum": 4200, "total": 4200},
        {"kind": "ai_tokens", "unit": "count", "days": 30, "max": 950000, "last": 950000, "daySum": 14100000, "total": 950000}
      ]
    }
  ],
  "next": null
}
```

Only tenants with recorded usage in the period are listed, so a page may hold fewer tenants than `limit`, or none, and still have a `next`. The figures are WeManageIt's daily usage records, taken every 15 minutes and kept 400 days:

| Field | Meaning |
| --- | --- |
| `days` | Days in the period with a record |
| `max` | The highest daily value (for counts, the most at once) |
| `last` | The value of the last day with a record |
| `daySum` | The sum of the daily values. For counts it is unit-days: 3 servers for 10 days is 30 |
| `total` | For `flow_runs`, the runs started in the period. For `ai_tokens`, each calendar month's highest month-to-date figure, added up (exact for whole months). `null` for other kinds |

Kinds are those of [plans and quotas](TENANTS.md#plans-quotas-and-usage): `members`, `servers`, `stacks`, `flows`, `flow_runs`, `api_keys`, `backup_storage` (bytes), `ai_tokens`, `web_events`, `error_events`, `web_imported_rows`, `error_source_maps` (bytes), `docs_files` (bytes), `sessions`, `api_requests`, and the container caps where set. The export holds IDs and numbers only: no tenant names, people, addresses or prices. A month is complete once the next month's first meter round has run.

## 3. Send billing signals

### Turn signals on

In **Tenants**, open **Billing**, choose **Make Secret**, and copy the signing secret into the billing system. It is shown once; WeManageIt keeps it sealed. Then choose **Edit Settings** and turn on **Billing Signals**.

**Rotate Secret** makes a new one; while signals are on, the one before keeps working for 24 hours, so you can update the billing system without losing signals. Turning signals off ends that overlap, and a secret made while signals are off replaces the one before at once. The secret is never shown again after it is made, and cannot be chosen by hand.

### The request

```http
POST /api/tenancy/billing/signal
Content-Type: application/json
X-WMI-Request: 1
X-WMI-Billing-Timestamp: 1796115600
X-WMI-Billing-Signature: v1=<signature>

{"id":"evt_0001","link":"wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa","customer":"cus_42","subscription":"","status":"overdue","occurredAt":"2026-12-01T09:00:00Z"}
```

| Field | Meaning |
| --- | --- |
| `id` | Your unique ID for this signal, 8 to 100 letters, digits, dots, colons, underscores and hyphens. Use the billing system's event ID |
| `link` | The tenant's link ID |
| `customer`, `subscription` | The references stored for the tenant, exactly (`""` when it has no subscription reference) |
| `status` | `current` (paid up), `overdue` or `cancelled` (the subscription ended or lapsed) |
| `occurredAt` | When it happened in the billing system (RFC 3339), within the last 400 days |

No other field is accepted, and no field may appear twice. The body is at most 8 KB. Like every request to the API that changes something, it carries `X-WMI-Request: 1` (403 without it).

### The signature

1. Take the current Unix time in seconds, `t`. WeManageIt accepts signals within five minutes of its own clock.
2. Compute HMAC-SHA256 with the signing secret as the key over `t`, a full stop and the raw body, byte for byte as sent.
3. Send `X-WMI-Billing-Timestamp: t` and `X-WMI-Billing-Signature: v1=` followed by the hex digest (64 digits; lower case is usual, upper case is accepted).

Send each header once. The timestamp is plain digits only: no sign, spaces, fraction or leading zero. One signature per request: a second header, or several signatures in one, is refused (401).

Worked example, with the dummy secret `wmibs_example-secret-do-not-use`, `t` = `1796115600` and the body above (no spaces, no final newline):

```text
signed text: 1796115600.{"id":"evt_0001","link":"wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa","customer":"cus_42","subscription":"","status":"overdue","occurredAt":"2026-12-01T09:00:00Z"}
signature:   v1=39b13545cd556bc54889e7396d9eccc2ab9e653cb4e877058e001f3f0d5f2450
```

In a shell:

```sh
secret='wmibs_example-secret-do-not-use'
t=1796115600
body='{"id":"evt_0001","link":"wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa","customer":"cus_42","subscription":"","status":"overdue","occurredAt":"2026-12-01T09:00:00Z"}'
printf '%s.%s' "$t" "$body" | openssl dgst -sha256 -hmac "$secret" | sed 's/^.*= /v1=/'
```

WeManageIt's own test checks this example (`TestSignBilling`), so it stays correct.

### Answers

| Status | Body | Meaning |
| --- | --- | --- |
| 200 | `{"outcome": "applied", "status": "overdue"}` | The tenant's billing status changed |
| 200 | `{"outcome": "unchanged", ...}` | It already had that status |
| 200 | `{"outcome": "ignored", ...}` | Older than a signal already applied, or the tenant is archived |
| 200 | `{"outcome": "duplicate", "original": "applied"}` | This `id` was received before; nothing changed |
| 400 | `{"error": ...}` | The body is not a valid signal |
| 401 | `{"error": ...}` | Bad signature, or a timestamp missing, stale or in the future |
| 404 | `{"error": "Unknown billing reference"}` | The link, customer or subscription does not match what is stored. Also 404 while signals are off |
| 409 | `{"error": ...}` | This `id` was used for a different body |
| 403 | `{"error": "This address may not send billing signals"}` | The sender's address is not on the allow-list (see below) |
| 413 | | The body is over 8 KB |
| 429 | | More than 60 signals a minute from one address or 300 in all; retry after `Retry-After` seconds |

Retry 5xx, 429 and network errors with the same `id` and body (sign again with a new timestamp): a signal is applied once, however often it arrives. Do not retry 400, 401, 404 or 409 without fixing the cause.

## What a signal does

- **Overdue** starts the grace period when WeManageIt receives it. Nothing else happens yet.
- With **Automatic Suspension** on, a tenant still overdue when the grace period ends (14 days unless changed, 1 to 90) is suspended: read-only for its members, with its servers, Stacks and executions still running. Its members see the reason "Payment overdue since" and the date. Platform staff get an alert. Nothing is ever deleted.
- **Cancelled** is treated exactly like overdue: the same grace period, then the same read-only suspension, never a deletion. Its members see "Subscription cancelled or unpaid since" and the date. Going from overdue to cancelled, or back, keeps the grace period running from when it began. A cancelled subscription never changes the tenant's plan: plan changes stay with platform staff.
- **Current** ends the overdue period and resumes the tenant if billing suspended it. A suspension that platform staff made for another reason stays.
- **Turning Automatic Suspension on** (or shortening the grace period while it is on) restarts every grace period from that moment, so no tenant is suspended the day you turn it on. Each tenant's **Billing** tab shows when it would be.
- **At most 10 tenants a day** are suspended automatically, unless you change the **Brake** in **Edit Settings** (1 to 1000 tenants in any 24 hours). If more are due, the rest wait and platform staff get a critical alert, "Automatic Suspension Held Back": a billing system that suddenly marks many tenants overdue is more likely broken or compromised than right. Keep the brake low.

Whoever holds the signing secret can mark every linked tenant overdue. Keep the secret in the billing system's secret store only. If it may have leaked, turn **Billing Signals** off at once (signals then answer 404), make a new secret while they are off (the leaked one then stops working at once, with no 24-hour overlap), give it to the billing system, and turn signals on again.

**Accept Signals From** in **Edit Settings** limits which addresses may send signals: IP addresses or ranges such as `192.0.2.0/24`, one per line, at most 50. Empty accepts signed signals from any address. Behind a reverse proxy, WeManageIt reads the sender's address from the proxy only when the proxy is listed in Trusted Proxies (Settings), so set that first. A refused address is counted with the other refusals.

A signal cannot change references, plans or anything but the billing status, and cannot reach a tenant except through the link the platform gave it.

Platform staff can always step in from the tenant's **Billing** tab: **Hold** postpones automatic suspension for 1 to 90 days and resumes a tenant billing suspended; **Mark Current** ends the overdue period. **Resume** on the tenant resumes it as before and is not undone in the same overdue period. Each needs a reason and is recorded in the platform's and the tenant's Activity.

## 4. Receive webhooks

WeManageIt can also tell the billing system what changed on its side, so it learns of suspensions, resumptions and overrides it did not cause, and of each month's usage without asking for it.

In **Tenants**, open **Billing**, choose **Make Webhook Secret** in **Billing Webhook** and copy it into the receiver: it is shown once and kept sealed. Then choose **Edit Webhook**, give an `https` address of the billing system and turn on **Send Webhooks**. **Rotate Webhook Secret** makes a new one, used at once.

Each event is a `POST` of JSON to that address, signed exactly like a signal (the same two headers and the same HMAC-SHA256 of `t`, a full stop and the body) but with the webhook secret, and with `X-WMI-Billing-Event` holding the event's ID. Check the signature and the timestamp before you trust an event, and use its `id` to ignore repeats: an event may arrive more than once.

| Type | When | Fields |
| --- | --- | --- |
| `billing.status` | A linked tenant's billing status (`current`, `overdue`, `cancelled`) or its own status (`active`, `suspended`, `archived`) changes, by a signal, an override, automatic suspension or platform staff | `id`, `type`, `occurredAt`, `tenantId`, `link`, `customerRef`, `subscriptionRef`, `billingStatus`, `tenantStatus`, `billingSuspended`, `cause` (`signal`, `override`, `automatic` or `staff`) |
| `usage.period` | A calendar month (UTC) closed, from 01:00 on the next month's first day; one event per tenant with usage in it | `id`, `type`, `occurredAt`, `period` (`YYYY-MM`), `from`, `to`, and `tenant`: the tenant's entry of the usage export for that month |

Events hold IDs, statuses and numbers only, never names, addresses or money. Months that closed before you turned the webhook on are not sent; read them from the usage export.

Answer `2xx` once you have the event. Anything else, or no answer within 10 seconds, is tried again with each usage round, waiting 15 minutes, then twice as long each time up to 6 hours, 10 tries in all; then the event is given up and platform staff are alerted. Redirects are not followed. WeManageIt never sends to loopback, private, link-local or cloud metadata addresses, whatever the name resolves to. The **Billing Webhook** panel shows how many events wait, the last error, how many were given up in 30 days and when the last one was delivered.

## Checking it works

The **Billing** tab on the Tenants page shows whether signals are on, when the secret was made, how many signals were refused before their signature was checked and why the last one was. Each tenant's **Billing** tab lists its 20 latest signals with their outcome. Every signal that passed its signature is in the Audit Log as `tenancy.billing.signal`.
