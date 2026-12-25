# Search

Press **Ctrl+K** (or **/** when you are not typing), or choose **Search Or Jump To** in the header, to search everything WeManageIt knows: servers, containers, stacks and their services, workspaces and their Actions, Flows, Apps, Procedures, Schedules, connection resources and pipelines, websites, backup policies, uptime monitors and status pages, people and groups, Git repositories, checkouts, builds, builders, registries, webhooks, HTTP routes, Swarms, inventory assets, plugins and their pages, what plugins add, every page (Observe and Incidents pages included), settings sections and docs. The same box runs commands. **Ctrl+Enter** opens the full **Search** page (in the Overview area, `#Search?q=…`) with your query. Pages only administrators open are left out of everyone else's results.

The design is [docs/design/search.md](design/search.md).

## What you see

Search shows only what you can open. Your role, your workspaces and, in resource mode, your permissions decide it, at the moment you search. Revoking access takes effect on the next search. An Action, Flow or other workspace item in a restricted folder stays hidden from members who cannot open it, as an Inventory asset too.

Nothing you cannot open appears anywhere in a search response:

- not as a result;
- not in a count, a facet or a suggestion;
- not as the "server" or "workspace" shown next to a result.

A field that names a resource you cannot see (`server:secret-box`) finds nothing, exactly as for a name that does not exist.

## The palette

| Type | To |
|---|---|
| words | find anything whose name, keywords (image, domain, address, tag) or description match; names match inside words and, with PostgreSQL's pg_trgm, despite small typos |
| `>` restart | list commands only |
| `#` | list every page, by workspace |
| `#` backups | find pages and settings |
| `?` disaster recovery | find docs |
| `@` ann | find people and groups |

- **Keys:** ↑ and ↓ move, **Enter** opens, **Tab** shows a result's actions. On a page, setting or doc, **Tab** moves on to the controls after the box.
- **Commands** call the same endpoints as the pages, with the same checks. Destructive ones ask you to sign in again (step-up) or wait for an approval, as they do on their pages.
- **One character** searches your recent results.

## Levels of detail

**Detail** sets how much each result shows. It is under **Advanced**, which is folded and names the level in effect, below the search box in the palette and above the results on the Search page. Each level adds to the one before:

| Level | Shows |
|---|---|
| **Minimal** (the default) | the name and the type |
| **Basic** | where it is: its server, stack, workspace or folder |
| **Standard** | its status, such as Running, Exited, Up, Down, Paused, Enabled, Disabled or Active |
| **Detailed** | the text other than the name that matched, with the match in bold, and its tags |
| **Full** | its key fields (an image, a kind, a domain, a role), its description, its ID and when it last changed |

**Custom** shows exactly what you tick. **Choose Items**, also under **Advanced**, opens the list: what every result has (name, type, location, status, matched text, tags, description, ID, last changed), then each type's key fields, grouped by type. Picking a level ticks what it shows; changing a tick switches to Custom, and the name always shows. New types and fields, a plugin's included, appear in the list on their own.

Your choice is saved to your account, so it follows you to every browser. The same setting is in **Settings › Your Account › Search**, with a preview.

How results read:

- The name is larger and bold; the words you typed are bold and underlined wherever they appear, ignoring case and accents (`cafe` marks **Café**).
- The type is a quiet label beside the name, and results are grouped by type with how many there are.
- Everything else is smaller. A long value is cut short; the whole value shows when you point at it, and screen readers read it in full.
- Every row of a level is the same height, and times follow your [date and time settings](DATE-TIME.md).
- Screen readers announce a result as its name and type, then what the level shows.

Only Minimal asks Core for nothing extra, so it is the quickest. Status reads what search last indexed: containers and monitors as of their last check, servers have none. Last changed is when search last saw the item change, so after an index rebuild from a backup it starts again from then.

WeManageIt Desktop has the same levels in its search panel and the Custom checklist and preview on its Appearance page ([WeManageIt Desktop](DESKTOP.md#appearance)), saved to the same account setting.

For the API, `GET /api/search` and `GET /api/search/results` take `detail` (`minimal`, `basic`, `standard`, `detailed`, `full` or `custom`) and `fields` (`location`, `status`, `snippet`, `tags`, `keys`, `description`, `changed`); without either a result carries its location and description as before. `GET` and `PUT /api/me/search` read and save your choice.

## Query language

| Query | Means |
|---|---|
| `nginx` | Anything matching nginx |
| `"connection refused"` | The exact phrase |
| `ngin*` | Words starting with ngin |
| `type:container state:exited` | Exited containers |
| `server:web-01` | Things on the server web-01 (a name or an ID) |
| `tag:prod -type:stack` | Tagged prod, but not stacks |
| `postgres OR mysql` | Either word; `AND` is implied between terms |
| `NOT archived`, `-archived` | Without the word |
| `(a OR b) c` | Grouping |
| `port:[80 TO 443]`, `port:80..443` | Ranges |
| `expires:<14d`, `at:>-24h`, `at:2026-10-20..2026-10-22` | Comparisons and time ranges (s, m, h, d, w; now; dates; RFC 3339) |
| `is:recent`, `is:plugin`, `has:description`, `has:tag` | Flags (modules add more, such as `is:drifted` and `has:finding` on servers, stacks and containers, and `has:sbom` on servers and stacks with an indexed SBOM) |
| `type:asset` | [Inventory](INVENTORY.md) assets |
| `in:logs /timeout after \d+s/` | Regular expressions (RE2), in logs |

- **Unknown fields** are errors that point at the mistake ("Unknown field sever:. Did you mean server?").
- **Limits:** a query is at most 2,000 characters, 32 terms and 6 levels of parentheses.

## Logs, executions and history

`in:` searches large text instead of resources. You can search several sources at once (`in:audit in:alerts`), and results come newest first. The time range is the last 24 hours unless you give `at:`, from or to; `in:software` shows what runs now, so `at:` does not apply to it.

| Source | What | Who |
|---|---|---|
| `in:logs` | Core's service logs; a container's logs, read live, with `server:` and `container:`; and [Observe](OBSERVABILITY.md)'s log store when it is set up | Service logs: administrators. Container logs: whoever may read that container's logs |
| `in:executions` | Execution output | Administrators |
| `in:scripts` | Action scripts, Flow definitions and App sources | Whoever can read the item |
| `in:audit` | The audit trail (`actor:`, `action:stack.*`, `outcome:`, `resource:`, `category:`) | Administrators |
| `in:alerts` | Alert history (`level:`, `type:`, `state:open`) | As the alerts page |
| `in:incidents` | Status Page Incidents and their updates | Whoever can read every page and monitor an incident names |
| `in:oncall` | [Incidents](INCIDENTS.md) (the Incidents area), with `state:` and `severity:` | Whoever can see the incident, as on the Incidents list |
| `in:findings` | [Compliance](COMPLIANCE.md) findings, with `severity:`, `state:` and `check:` | As the Compliance page |
| `in:software` | The [software inventory](VULNERABILITIES.md#software-inventory): packages from the stored SBOMs, where they run now, with `name:`, `version:` (`3.0`, `3.0.*`, `>=3.0.0`), `ecosystem:`, `license:`, `purl:` and `server:`. Other words match the package name, source package or purl. Results open the Server's Software tab | Whoever may read the software inventory, for the Servers they can read |

**Searches are time-boxed to 3 seconds.** When the time runs out, you get the newest matches and **Search older** continues.

**Execution output and scripts are encrypted**, so they are searched by whole words (`137`, `exit`). Prefixes and regular expressions do not work on them. Search never stores their text: it keeps keyed hashes of their words, and decrypts only the matching items you may read.

**Live** in the Logs and Audit tabs follows new lines as they arrive:

- at most two live tails per person, for 15 minutes each;
- at most 200 lines a second, with the rest counted as skipped;
- your access is checked again every 30 seconds.

## Saved searches

- Save a query from the search page, and pin it to the palette.
- Share it with groups and workspaces you belong to. You cannot share with individuals or with everyone.
- People you share with see the query's text, and its results are computed with their access, not yours.

## Administration

**Settings → Search** shows:

- the index: its state (**Ready**, **Rebuilding**, **Degraded** or **Error**), documents per type, queued changes and their lag, and when it was last rebuilt and reconciled. **Degraded** means some types could not be indexed: they are listed with their error, and search still finds everything else;
- the indexes search adds to the audit, alert and service log tables;
- a warning when PostgreSQL's `pg_trgm` extension is not available.

**Rebuild the Index** reloads everything (at most once an hour). Search keeps answering from the current index while it runs.

**Record search text in the audit trail** is on by default. Searches are recorded with what looks like a password, token or key masked. Turn it off to record only that a search happened.

How the index behaves:

- The index is kept by the active Core.
- Changes made through the API appear within seconds. Everything is reconciled every 10 minutes, and container lists refresh every minute.
- The index is not part of database snapshots. After a restore it is rebuilt automatically, and the palette answers the old way until it is.
- Core creates `pg_trgm` in its own schema `wmi_ext` when the database allows it. Without it, search falls back to word and substring matching.

## For plugins

Plugins declare `contributes.search` in their manifest and send documents with `ctx.search.upsert(type, docs)` (host `search`). See [Plugins](PLUGINS.md) and §10 of the design.
