# Cost

**Cost** (in the Overview area) shows what your infrastructure costs: per Server, Stack, provider, tag and
Environment, with month to date, a forecast for the month and a 13-month trend. Budgets warn through your
[Alerters](ALERTS.md) before a month runs over, and every Server's cost is split over its Stacks and their
containers by what they use. Servers and Stacks have a **Cost** tab of their own.

Totals are in one **reporting currency** (EUR unless you change it) and exclude tax, unless **Include tax the
providers report in totals** is on. Both are on the Cost page's **Settings** tab, which the rest of this page means by
Settings.

## Where costs come from

| Source | What it sends |
| --- | --- |
| Provider [plugins](PLUGINS.md#costs) | Invoice, estimate and forecast lines per resource, read every few hours (OVHcloud, Hetzner, DigitalOcean, AWS, once each declares `contributes.costs`) |
| Manual costs | Licences, a colocation rack, support contracts, hardware, a fixed monthly cost for a Server, or a Proxmox node's monthly cost |

A plugin source is read for the current and previous month on every run, for every month it says is still open, and
for its whole history (13 months unless it says otherwise) the first time. A month is replaced as a whole when it is
read again, so a provider's corrections and late invoices land without duplicates. When an invoice arrives for a
month, the estimates it replaces are kept for comparison but no longer counted.

A source that fails for 24 hours raises a **Cost budget or cost source** alert, so stale costs do not pass a budget
check unnoticed. **Refresh** on the Overview's Sources panel reads a source at once.

### What the figures stand on

The Overview starts with **What These Figures Stand On**: how many provider plugins report and when they were last
read, the currency, how much of the month is tied to a Server, what each provider reported, what was added by hand and
what is an estimate. Each line links to where you change it. People who see only their own Servers' costs get the
currency, coverage and estimate lines.

## How a cost finds its Server

Each line names the resource it is for. WeManageIt ties it to a Server, first match wins:

1. an **Assign To Server** you made on the Unattached tab;
2. the [inventory](INVENTORY.md) asset the plugin reports, followed to the Server it was merged with;
3. one relationship away: a volume, IP address or snapshot that is stored on, runs on or routes to a Server.

Everything else is **unattached**: account-level costs (AWS is account-level only), resources WeManageIt does not
know, and manual costs with no target. Costs are tied again whenever the inventory or the lines change, so a Server
added later picks up its past costs.

## Splitting a Server's cost

A Server's cost (its lines, manual costs on it, and its share of tag and Proxmox node costs) is spread over the days of
the month. Each day it is split over the Stacks that ran, by what Observe's container metrics say they used:

| Basis | A Stack's share |
| --- | --- |
| Half CPU, half memory (default) | half its share of CPU time plus half its share of memory |
| CPU | its share of CPU time |
| Memory | its share of memory (working set) |
| Even split | an equal share for every Stack that ran |

Containers outside a Compose project count as **No Stack**. A Stack's share is split over its containers half by CPU,
half by memory. Days without metrics (Observe off, agent down) are split evenly, and the Cost tab says how many.

**Idle capacity** is spread over the Stacks by default, so every unit of a Server's cost lands on a Stack. With
**Show as an Idle row**, Stacks get their share of the Server's capacity and the rest shows as **Idle**.

A manual cost on a **Proxmox node** is split over the node's Guests by their configured CPU, memory or evenly, and
each Guest's share goes to the Server it is. A manual cost on a **tag** is split over the Servers carrying the tag.

## Month to date and forecast

Month to date counts the month's invoice and estimate lines, and manual costs pro-rated to today (yearly costs count a
twelfth a month; one-off costs in their month). The forecast uses a source's own forecast lines when it sends them;
otherwise it extends the month's estimates to the end of the month, with fixed monthly costs counted once.

## Currencies

Lines keep their own currency; they are converted when shown. WeManageIt reads the European Central Bank's daily
reference rates through its outbound guard (turn this off in Settings on an air-gapped instance) and you can add
**rate overrides** that replace the ECB's rate from a date. A closed month uses the average of its days' rates; the
current month uses the latest. Every total says which rates it used. A cost in a currency with no rate is left out of
totals, and the page says which currencies are missing.

## Budgets

A budget is a monthly amount for all costs, a provider, a source, a Server, a Stack, a tag or an Environment. It warns
at **Warn At** (80 % by default) and alerts at **Alert At** (100 %); with **Warn early** on, it also warns when the
month's forecast reaches Alert At. Turn off **Raise alerts through Alerters** for a budget that should only show its
state on the Budgets tab. Budgets are checked every five minutes; each month's result is kept, so the Budgets
tab shows how the last months went.

Budget alerts have the type **Cost budget or cost source**, so Alerter rules, Incidents and Flows pick them up like any
other. One alert opens per budget and month and resolves when the month ends or the budget is archived. Alerts give
percentages only, because everyone who sees alerts sees them; **Show amounts in budget alerts** in Settings adds the
amounts.

Budgets are archived, not deleted: an archived budget keeps its history.

## Environments

A Server's Environment is the value of its `env` tag: a Server tagged `env:production` (or `env=production`) is in
**production**. Change the tag key in Settings.

## Manual costs

**Manual Costs** lists costs you enter, with their category, what they are counted on, cadence (monthly, yearly or
once) and the months they run. **End** stops a cost after a month; the months it ran keep it. Manual costs are never
deleted.

## Who sees what

| Right | Sees |
| --- | --- |
| Administrators, and **Manage costs** | Everything: every dimension, unattached and account-level costs, manual costs, the CSV export of every line, and Settings; can add budgets and manual costs, assign costs and refresh sources |
| **View costs** | The Cost page and Cost tabs for the Servers and Stacks they can read, and the budgets on them; not account-level or unattached costs |

Everyone else sees that they need View Costs. Saving Settings asks you to confirm it's you, since it changes every
figure. Budgets, manual costs, assignments, refreshes and settings changes are in the [audit trail](AUDIT.md).

The page and tabs update live when costs are read, budgets change or settings are saved.

## API

| Method | Path | Does |
| --- | --- | --- |
| GET | `/api/costs/summary?month=` | Totals, sources, top Servers and Stacks, biggest changes |
| GET | `/api/costs/breakdown?by=&month=` | One dimension: `server`, `stack`, `provider`, `source`, `service`, `tag`, `environment`, `unattached` |
| GET | `/api/costs/trend?months=&by=` | Monthly spend, split by a dimension |
| GET | `/api/costs/servers/{id}`, `/api/costs/stacks/{id}` | A Server's or Stack's costs, split and trend |
| GET | `/api/costs/options` | The reporting currency, known currencies, and what budgets and manual costs can be counted on |
| GET | `/api/costs/lines?month=&format=csv` | Every stored line of a month (Manage costs) |
| GET, POST, PUT | `/api/costs/budgets`, `/api/costs/budgets/{id}` | Budgets; `POST …/{id}/archive` archives one |
| GET, POST, PUT | `/api/costs/manual`, `/api/costs/manual/{id}` | Manual costs; `POST …/{id}/end` ends one |
| POST | `/api/costs/assignments` | Tie an unattached resource's costs to a Server |
| POST | `/api/costs/sources/{id}/refresh` | Read a plugin source now |
| GET, PUT | `/api/costs/settings` | Settings (PUT needs the version read, 0 the first time, and a recent sign-in) |

Amounts are decimal strings with their currency, such as `{ "amount": "12.50", "currency": "EUR" }`.
