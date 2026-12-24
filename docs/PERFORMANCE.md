# Performance layer

Core keeps some of its work in Valkey so pages answer at once and PostgreSQL takes fewer writes. PostgreSQL stays the source of truth: everything in Valkey can be rebuilt from it, or read again from the system it came from. Without Valkey, or while it does not answer, Core reads and writes PostgreSQL directly, as before, only slower.

The layer has three parts:

- **Answers from other systems** (Proxmox clusters, container registries, cloud providers, reverse DNS) are kept for a short, configurable time, for pages only.
- **Agents' last-seen times and usage samples** are kept in Valkey and written to PostgreSQL in batches.
- **Live Server state** (each Server's latest usage and the active usage alerts) is read from Valkey. Container lists and other Docker state already are ([CACHE.md](CACHE.md)).
- **Kept results** that Core computes from its own data (people's permissions, summary pages, search results and the plugin catalogue) are kept per person until something they show changes.

Settings are in **Settings → Updates & Platform → Performance**, for administrators.

## What was measured

Before the layer, by reading the code paths every open page and every agent takes (no production metrics are collected from installations):

| Work | Writes or reads before | After |
|---|---|---|
| An agent's request (a poll that waits up to 20 seconds, so about three a minute when idle; a lease every 5 seconds while a task runs) | One `UPDATE agents` per request, plus the replay nonce | The `UPDATE` every 20 seconds, or at once when the agent reports something new; in between one Valkey `SET`. Every 10 seconds one statement writes all agents' times |
| Live usage, every 10 seconds per Server | One upsert into `host_metrics_live` per Server | One round trip for all Servers, and the value in Valkey |
| History samples, each collection | One `INSERT INTO host_metrics` per Server, in the alert transaction | Kept in Valkey; every 10 seconds one round trip inserts them all. Alerts are still decided in the transaction, at once |
| **Monitoring** overview, polled every 10 seconds by each open page | A lateral join over `host_metrics_live` and the active alerts per request | Latest usage from one Valkey `MGET`; active alerts kept 15 seconds and replaced as soon as one changes |
| **Servers** list | `last_seen` from the agents table | The same, moved forward by the time kept in Valkey |
| Proxmox, registry, cloud and reverse DNS reads behind a page | One request to the other system per page load | One per lifetime; a page's **Refresh** reads live |

The slowest pages before were those that wait on another system: a Proxmox cluster's inventory (one API call per node and Guest list), a registry's tags, and a cloud provider's server list, each hundreds of milliseconds to seconds. Served from Valkey, they take a few milliseconds. `pg_stat_statements` (Infrastructure → Databases, when installed) shows the effect on Core's own database: `UPDATE agents` and `INSERT INTO host_metrics_live` drop from the top statements by calls.

## Settings

| Setting | Default | Range | Meaning |
|---|---|---|---|
| Use the Performance Layer | On | | Off: Core reads and writes PostgreSQL directly, as without Valkey |
| Proxmox Clusters | 15 s | 0–120 | How long a cluster's answers are kept for pages. Guests change outside Core too, so this one stays short |
| Registry Browsing | 120 s | 0–3600 | A registry's repository list and tags |
| Image Version Checks | 300 s | 0–3600 | The tags and digests Core compares a running image with |
| Cloud Providers | 30 s | 0–3600 | A cloud provider's lists (servers, volumes, networks) |
| Reverse DNS | 600 s | 0–3600 | The names behind addresses in firewall investigations |
| People's Permissions | 5 s | 0–30 | A person's groups, rights, role templates and resource permissions, per tenant and tenant role |
| Summary Pages | 120 s | 0–3600 | The vulnerability overview, compliance posture, cost summary and service map |
| Search Results | 30 s | 0–3600 | A person's search, ended by any change |
| Plugin Catalogue | 300 s | 0–3600 | The plugin and add-on catalogue |
| Last-Seen Times Every | 10 s | 0–15 | How often kept last-seen times are written; 0 writes each at once |
| Usage Samples Every | 10 s | 0–60 | How often kept samples are written; 0 writes each at once |
| Serve Live Server State From Valkey | On | | Off: pages read the latest usage and alerts from PostgreSQL |
| Cache Share of Valkey Memory | 50% | 10–90 | Above it, Core caches nothing new (see [Memory and eviction](#memory-and-eviction)) |
| API Key Requests per Minute | 1200 | 0–1000000 | Per API key, for every Core together; 0 is no limit |
| Webhook Deliveries per Minute | 120 | 0–1000000 | Per incoming webhook trigger or alert integration; 0 is no limit |
| Requests per Minute on Tenant Domains | 300 | 0–1000000 | Per tenant domain and address, on the pages served there without sign-in; 0 is no limit |
| Duplicate Window | 60 s | 0–600 | How long a repeated webhook delivery or alert event is recognised; 0 turns it off |

A lifetime of 0 reads that kind live every time. Changes take effect within a few seconds on every Core: each Core reads the settings again at most every 5 seconds, one request at a time, while its other requests keep the settings it had. Every change is audited (`performance.settings`).

The card also shows what the layer does now: how Core reaches Valkey (password, TLS, a separate cache instance), the cache's memory and policy, and this Core's counts since it started (answers from the cache and read live per kind, last-seen times and samples kept or written at once, the last batched write, writes that failed or were dropped, requests over a shared limit, repeated deliveries answered without work, and the kind of the last Valkey error: timeout, connection refused, connection lost, authentication, TLS or other, never an address or a message).

## When answers come from the cache

Only pages use cached answers: requests made by a person's browser, desktop client or API call to read something (`GET`). Background work always reads live and refreshes the cache with what it read: alert checks, polls, scheduled jobs, upgrades and every change. So an alert or a decision is never based on a cached answer.

- A **Refresh** button reads live and keeps the new answer (Proxmox, a cloud connection's **Refresh**, and **Refresh Repositories** or opening a repository again when browsing a registry). API callers send `X-WMI-Refresh: 1` or `Cache-Control: no-cache` for the same.
- A change made through Core (starting a Guest, deleting a volume, removing a verification's temporary Guest) forgets that system's cached answers at once, in every tenant, and so does a Proxmox task finishing.
- Changing or removing an integration's token, a registry's credential or a cloud connection's token forgets its answers, and every answer also names the credential it was read with, so an answer read with an earlier one is never served.
- A failed answer is never kept: the next page reads live again.
- When several pages ask for the same answer at once, Core reads it once. That read runs on its own time limit, so a page that is closed neither stops it for the others nor counts as Valkey failing.

Forgetting does not look through Valkey's keys: each scope (an integration, a credential, a connection) has a random generation, every answer carries the one it was read under, and forgetting replaces it.

## Kept results

Some reads compute a result from many rows. Core keeps such a result in Valkey per tenant, tenant role, person and question, together with the **generations** it was computed under, and serves it only while those generations are unchanged and its lifetime has not run out. A generation is a token per area: one for people's permissions (for every tenant), and one per tenant for each summary page, search and the catalogue. Kept results are served only to page reads (`GET` and `HEAD`); a change, and every check Core makes in the background (jobs, live update streams re-checking who may hear what), reads PostgreSQL.

What replaces generations:

- **Changes to people's access are announced where they are made**, whoever makes them: every function that commits a change to groups or their members, resource permissions, role templates or their assignments, access settings, or the members of tenants, workspaces and websites replaces the permissions generation once it has committed. That covers changes through the API, single sign-on returns and the role mappings they apply, SCIM, invitations, Flow nodes, MCP and assistant tools, Docs and Work, and leader loops (entitlements that expire, directory syncs). A test walks the source and fails when a function that writes those tables does not.
- **Every change made through Core** (`POST`, `PUT`, `PATCH` or `DELETE`, over HTTP or in process) by a signed-in person replaces search and the summary pages that show the changed path, in that person's tenant and the platform, when its response starts and again when the handler has returned (a streamed answer starts before its change). Requests nobody signed in for, refused or failed requests (any 4xx) and read-only queries (Observe panels) change nothing.
- **Changes the live channel hears** (table triggers such as vulnerability findings, finished jobs, Docker state) replace the generations of the summary pages that show them, in the tenant the change belongs to; a change on the platform replaces every tenant's. When the live channel missed events, every generation is replaced.
- **Search**: each batch the search index commits replaces search, and an answer given while the index is rebuilding or has changes queued is not kept.
- **Core starting, and Valkey coming back** after it did not answer, replace every generation before anything kept is served: changes made meanwhile were not announced. A replacement that cannot be written stays pending, and while it is, that Core serves nothing kept (fail closed); it is retried every second and stays pending until it is written.
- A **Refresh** (`X-WMI-Refresh: 1`) computes afresh.

A summary page's background work that Core does not announce (a cost import outside a job, for example) shows within the Summary Pages lifetime. Results are computed when first read after a change, not ahead of time: they depend on who reads them.

Measured on a development machine against a shared, loaded test PostgreSQL (`TestMeasureKeptPermissions`, 300 checks): a permission check took 0.77 ms from PostgreSQL and 0.44 ms from a kept copy. The gain grows with the number of groups, role templates and permissions a person has, and with the load on PostgreSQL.

**People's permissions** are the most sensitive kept result:

- Only the person's groups, rights, role templates and resource permissions are kept, never their session, account state, sign-in elevation or step-up, which are read from PostgreSQL on every request. Signing out, revoking a session, suspending or disabling an account and step-up therefore take effect at once.
- Every change to them replaces the generation once committed (above). A grant or role assignment that ends at a set time ends the kept copy at that time too.
- The lifetime is short (5 seconds by default, at most 30) as a second bound. Lifetimes are clamped to their bounds whenever they are read.
- The kept copy is per tenant and tenant role; the tenant role itself is read on every request.
- Kept pages (summary pages, search, the catalogue) show what their reader may see, so they are kept no longer than the permissions lifetime either: a right that ends without a change (a grant that expires) stops showing within it.
- When Valkey does not answer, or a replacement could not be written yet, Core reads permissions from PostgreSQL (fail closed).

The remaining windows, each at most the permissions lifetime (30 seconds at most): another Core that reaches Valkey while the changing Core does not may serve a kept copy until its lifetime ends; and a Core started after a change that never saw the newer generation could be shown an older one put back by someone who can write Valkey.
## Batched writes

An agent request that reports nothing new only refreshes the agent's last-seen time in Valkey. Core writes the agents table at once when the request reports something new (version, options, trust, peer address) and at least every 20 seconds in any case. Every 10 seconds (the setting), one statement writes the kept times, on its own schedule apart from samples. The write:

- never moves a time backwards, and writes a time ahead of the database's clock as the database's now;
- never writes a revoked agent;
- writes only agents of the tenant the time was kept for. An agent it skips (moved to another tenant, revoked or removed since) is not counted as written and gets a full write at its next request.

**What reads `last_seen`.** The agents table's `last_seen` decides more than what pages show: whether Core sends an agent a task, whether a running task is still supervised or ends with an unknown outcome, whether a host script may run, and whether a Server counts as connected for its operations. Because Core writes every connected agent's row at least every 20 seconds, whatever Valkey holds or loses, that value never falls outside the 60-second online window while the agent is connected, and batching never lets one of those decisions see an agent as gone. Pages move the time forward with the one kept in Valkey, under the same rules. A Server is shown online only from a verified request it made, so batching cannot make an agent look online or healthy when it is not.

Usage samples are checked when they arrive (numbers in range, at most 64 disks, names without NUL or control characters) and wait in Valkey for the next batched insert. Their alerts are decided when the sample arrives, never later, so batching never delays or loses an alert. When one tenant's batch fails, its samples are inserted one by one; a sample the database still refuses is dropped and counted, and the other samples and tenants are written as usual. The live usage upsert does the same.

Waiting values are listed in one set per kind, so a flush reads them without looking through Valkey's keys; a listed value that expired leaves the list at the next flush.

**What a restart can lose.** If Valkey restarts (it keeps nothing on disk), the times and samples not yet written are lost: at most the batch interval of last-seen times (the next request writes them again) and of history samples (a short gap in the usage chart). Core writes what it kept once more when it stops. No other data waits in Valkey.

## Shared limits and duplicates

These hold whether or not the performance layer is on. With Valkey, every Core counts against the same limits and knows the last delivery any Core received; without it, with the layer off, or while Valkey does not answer, each Core counts and remembers on its own (so a limit allows that many a minute per Core). A request over a limit is answered `429` with `Retry-After: 60`. Settings saved before these existed, and requests from older clients that leave them out, keep their current values (the defaults for a new installation), never 0. Each Core's own counts are bounded per kind: when one kind is full, new keys are not counted until the minute ends, and nothing already counted is forgotten.

- **API keys**: requests with an API key, per key, before the request runs. Signed-in browser sessions are not counted here; sign-in has its own limits.
- **Incoming webhooks**: deliveries per trigger, after the signature is checked, so unsigned requests never use up a trigger's allowance. Alert integrations' events are counted per integration (with the per-integration limit Core already had).
- **Tenant domains**: requests that do work on the routes a tenant's domain serves without sign-in (signing in, password resets, accepting invitations; not reading the page or the brand), per domain and address, so a flood at one tenant's address cannot wear Core down for every tenant. Billing signals are limited per source.
- **Repeated deliveries**: an alert event whose integration and deduplication key match the latest event processed within the window, with the same content, is answered as `duplicate` and not queued again; a webhook delivery with the same delivery ID and content is answered with the job it started. Only the latest delivery per key is remembered, so an alert that triggers, resolves and triggers again is processed each time, and a delivery is remembered only once it is committed. Each mark carries its event's sequence and replaces a mark only when newer, so an event committed late never leaves its mark over a newer one; a mark that cannot be written removes the one standing, and a Core's own mark of a different event overrules a repeat. Without Valkey a repeat that reaches another Core is processed again (as before), never a new delivery dropped. Billing signals are not checked here: PostgreSQL already ignores a signal it has seen by its ID.

Two Cores receiving the same delivery at the same moment may both process it, as before; the outcome is the same as without the window.

**Log tails.** Following service logs reads the shared table once per batch written instead of once a second: each Core that writes log lines wakes the tails on every Core through Valkey (the message names the stream only). Without Valkey a tail wakes for this Core's own lines and still reads every second; with it, every 5 seconds in case a wake was lost. A tail reads at most once a second however many wakes arrive. Job and run progress already reaches every Core through the live channel.

## Memory and eviction

Core's Valkey runs with `maxmemory-policy noeviction` ([CACHE.md](CACHE.md#sizing-valkey)), because it also holds rate limit counters and the batched writes, which must not be evicted. A full Valkey with that policy refuses every write. So that cached answers can never crowd out the rest:

- Every cached answer and live value has an expiry (its lifetime, or a few minutes for live state); batched data expires after an hour if no Core writes it, and the lists of waiting values two hours after the last flush. Generations expire after a day (scopes) or an hour (live values); a lost generation is replaced by a new random one and only makes the next read live.
- Core reads `INFO memory` every 10 seconds and stops writing cached answers and live state when Valkey uses more than the **Cache Share** of its `maxmemory`. Batched writes and rate limits still fit. The card warns while this happens.
- A write Valkey refuses at its limit is a miss: the page reads live.

**A separate cache instance.** To let Valkey evict cached answers itself, give them their own Valkey with `maxmemory-policy allkeys-lru` and set `VALKEY_CACHE_URL`. Batched writes stay in Core's Valkey. A second logical database (`/1`) of the same Valkey does not help: memory and the eviction policy are per instance, not per database.

| Variable | Meaning |
|---|---|
| `VALKEY_CACHE_URL` | `valkey://[user:password@]host:port[/db]`, or `valkeys://` for TLS. Optional |
| `VALKEY_CACHE_PASSWORD_FILE` | A file that holds its password, when the URL has none |
| `VALKEY_CACHE_TLS_CA_FILE` | An authority to verify it with instead of the system's |

The cache instance must have a password; Core refuses to start without one. If it does not answer at start, Core logs a warning and pages read live until it does.

## Security

**Trust assumption.** Valkey is trusted not to be readable or writable by an attacker: Core requires a password for it (and for a separate cache instance), it is not published outside its private network and, where you configure it, Core reaches it over TLS. If someone on that network does reach it anyway:

- **Nothing they read is useful.** Values are sealed with Core's vault (AES-GCM, with the master key in `/data`); key names hold no names, addresses, paths or tokens, only keyed hashes (HMAC) of them, and agent and Server IDs. No secrets, passwords or tokens are ever cached: connection credentials stay in PostgreSQL, sealed; an answer names its credential only by a hash.
- **They cannot forge or move a value.** Each value is sealed for its own key and tenant: a value copied to another key or another tenant, or written by someone without the master key, does not open and is ignored (the card counts these as rejected). Sessions, account state, elevation and step-up are never kept.
- **They can replay a value Core sealed for the same key earlier.** Each value carries the time it was made and is served only within its lifetime, so a replayed answer or live value is at most as old as the lifetime allows, a replayed last-seen time is older than the one written (the write never moves a time backwards), and an alert list kept before an alert changed lives under a generation nobody reads any more.
- **They cannot raise anyone's rights.** Kept permissions are sealed for their key, which names the tenant, tenant role and person; a replayed copy carries the generation it was computed under, which is served only while that generation is current. A generation carries a number above the one it replaced, a random nonce and a keyed hash only Core can make, and each Core refuses a generation older than the newest it saw, so putting back an old generation (to make a copy from before a change match again) makes Core read PostgreSQL instead. The remaining window is a Core started after the change that never saw the newer generation, for at most the permissions lifetime (30 seconds at most); keep Valkey on a private network with a password, and TLS where it crosses hosts.
- **They can delete or fill Valkey, or replace generations**, which makes Core read live (slower), and loses waiting samples (a gap in the usage chart). It cannot make a Server look offline to Core's decisions: the agents table is written directly at least every 20 seconds. Filling a Valkey that does not evict also refuses rate limit writes; size and protect it accordingly ([CACHE.md](CACHE.md)).

**Tenants.** Every key carries the tenant it was kept for, and a value opens only for that tenant. A tenant's page never receives another tenant's cached answer, last-seen time or alert list.

## Keys

All keys are under `wmi:<schema>:perf:v1:`, so Cores of other installations sharing a Valkey never meet:

| Key | Holds | Expiry |
|---|---|---|
| `…:ans:t<tenant>:<kind>:<scope>:<hash>` | A cached answer, with its scope's generation | Its lifetime |
| `…:scope:<kind>:<scope>` | A scope's generation (random) | 1 day |
| `…:seen:t<tenant>:<agent>` | An agent's last-seen time | 10 minutes |
| `…:sample:t<tenant>:<server>:<time>-<n>` | A usage sample waiting for its insert | 1 hour |
| `…:pending:<seen or sample>` | The keys of waiting values (a set) | 2 hours after the last flush |
| `…:live:t<tenant>:<name>:<hash>` | A Server's latest usage, or the active alerts under their generation | 3 minutes, 15 seconds |
| `…:livegen:t<tenant>:<name>` | The active alerts' generation (random) | 1 hour |
| `…:cmp:t<tenant>:<kind>:<hash>` | A kept result (permissions, summary page, search, catalogue), with its generations | Its lifetime, or a grant's end |
| `…:limit:t<tenant>:<kind>:<hash>:<minute>` | A shared limit's count for one minute | 2 minutes |
| `…:seen:t<tenant>:<kind>:<hash>` | The latest delivery per trigger or alert key (its digest and answer, sealed) | The duplicate window |
| `…:gen:<area>` | An area's generation (a number, a nonce and a keyed hash; `<area>` is `access`, `all`, `*:<area>` or `t<tenant>:<area>`), in Core's own Valkey | None: a handful of keys, never evicted; a lost one is replaced |

## Several Cores

Every Core writes batches, as each keeps its own requests; writes are idempotent, so two Cores writing the same time is harmless. Cached answers and live state are shared: an answer one Core read serves pages on all of them.

## Time to usable data

Settings, Performance also shows how long each page takes until its data is usable, as the 50th and 95th percentile of **first visits** (the first since the app was opened or reloaded, which loads the page's code) and **repeat visits** (which can show data the page cache kept). A visit starts at the click that opened the page and ends when no loading placeholder is left and no request the page waits for is still running. A visit is not counted when you open another page or hide the tab first, or after 60 seconds.

The browser measures this for itself and keeps the last 100 visits of each kind per page in its own storage: page names and milliseconds only. Nothing is sent to Core or anywhere else, and **Clear Times** forgets them. To see where a slow page's time goes, open the browser's developer tools: each API response carries a `Server-Timing` header and a request ID.

## Desktop client

The desktop client shows the same Performance settings and status through the API (`GET` and `PUT /api/performance/settings`, `GET /api/performance/status`), and sends `X-WMI-Refresh: 1` from its Refresh buttons.
