# Performance layer

Core keeps some of its work in Valkey so pages answer at once and PostgreSQL takes fewer writes. PostgreSQL stays the source of truth: everything in Valkey can be rebuilt from it, or read again from the system it came from. Without Valkey, or while it does not answer, Core reads and writes PostgreSQL directly, as before, only slower.

The layer has three parts:

- **Answers from other systems** (Proxmox clusters, container registries, cloud providers, reverse DNS) are kept for a short, configurable time, for pages only.
- **Agents' last-seen times and usage samples** are kept in Valkey and written to PostgreSQL in batches.
- **Live Server state** (each Server's latest usage and the active usage alerts) is read from Valkey. Container lists and other Docker state already are ([CACHE.md](CACHE.md)).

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
| Last-Seen Times Every | 10 s | 0–15 | How often kept last-seen times are written; 0 writes each at once |
| Usage Samples Every | 10 s | 0–60 | How often kept samples are written; 0 writes each at once |
| Serve Live Server State From Valkey | On | | Off: pages read the latest usage and alerts from PostgreSQL |
| Cache Share of Valkey Memory | 50% | 10–90 | Above it, Core caches nothing new (see [Memory and eviction](#memory-and-eviction)) |

A lifetime of 0 reads that kind live every time. Changes take effect within a few seconds on every Core: each Core reads the settings again at most every 5 seconds, one request at a time, while its other requests keep the settings it had. Every change is audited (`performance.settings`).

The card also shows what the layer does now: how Core reaches Valkey (password, TLS, a separate cache instance), the cache's memory and policy, and this Core's counts since it started (answers from the cache and read live per kind, last-seen times and samples kept or written at once, the last batched write, writes that failed or were dropped, and the kind of the last Valkey error: timeout, connection refused, connection lost, authentication, TLS or other, never an address or a message).

## When answers come from the cache

Only pages use cached answers: requests made by a person's browser, desktop client or API call to read something (`GET`). Background work always reads live and refreshes the cache with what it read: alert checks, polls, scheduled jobs, upgrades and every change. So an alert or a decision is never based on a cached answer.

- A **Refresh** button reads live and keeps the new answer (Proxmox, a cloud connection's **Refresh**, and **Refresh Repositories** or opening a repository again when browsing a registry). API callers send `X-WMI-Refresh: 1` or `Cache-Control: no-cache` for the same.
- A change made through Core (starting a Guest, deleting a volume, removing a verification's temporary Guest) forgets that system's cached answers at once, in every tenant, and so does a Proxmox task finishing.
- Changing or removing an integration's token, a registry's credential or a cloud connection's token forgets its answers, and every answer also names the credential it was read with, so an answer read with an earlier one is never served.
- A failed answer is never kept: the next page reads live again.
- When several pages ask for the same answer at once, Core reads it once. That read runs on its own time limit, so a page that is closed neither stops it for the others nor counts as Valkey failing.

Forgetting does not look through Valkey's keys: each scope (an integration, a credential, a connection) has a random generation, every answer carries the one it was read under, and forgetting replaces it.

## Batched writes

An agent request that reports nothing new only refreshes the agent's last-seen time in Valkey. Core writes the agents table at once when the request reports something new (version, options, trust, peer address) and at least every 20 seconds in any case. Every 10 seconds (the setting), one statement writes the kept times, on its own schedule apart from samples. The write:

- never moves a time backwards, and writes a time ahead of the database's clock as the database's now;
- never writes a revoked agent;
- writes only agents of the tenant the time was kept for. An agent it skips (moved to another tenant, revoked or removed since) is not counted as written and gets a full write at its next request.

**What reads `last_seen`.** The agents table's `last_seen` decides more than what pages show: whether Core sends an agent a task, whether a running task is still supervised or ends with an unknown outcome, whether a host script may run, and whether a Server counts as connected for its operations. Because Core writes every connected agent's row at least every 20 seconds, whatever Valkey holds or loses, that value never falls outside the 60-second online window while the agent is connected, and batching never lets one of those decisions see an agent as gone. Pages move the time forward with the one kept in Valkey, under the same rules. A Server is shown online only from a verified request it made, so batching cannot make an agent look online or healthy when it is not.

Usage samples are checked when they arrive (numbers in range, at most 64 disks, names without NUL or control characters) and wait in Valkey for the next batched insert. Their alerts are decided when the sample arrives, never later, so batching never delays or loses an alert. When one tenant's batch fails, its samples are inserted one by one; a sample the database still refuses is dropped and counted, and the other samples and tenants are written as usual. The live usage upsert does the same.

Waiting values are listed in one set per kind, so a flush reads them without looking through Valkey's keys; a listed value that expired leaves the list at the next flush.

**What a restart can lose.** If Valkey restarts (it keeps nothing on disk), the times and samples not yet written are lost: at most the batch interval of last-seen times (the next request writes them again) and of history samples (a short gap in the usage chart). Core writes what it kept once more when it stops. No other data waits in Valkey.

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
- **They cannot forge or move a value.** Each value is sealed for its own key and tenant: a value copied to another key or another tenant, or written by someone without the master key, does not open and is ignored (the card counts these as rejected). Permissions are never cached by this layer: every request is authorised from PostgreSQL before anything cached is used.
- **They can replay a value Core sealed for the same key earlier.** Each value carries the time it was made and is served only within its lifetime, so a replayed answer or live value is at most as old as the lifetime allows, a replayed last-seen time is older than the one written (the write never moves a time backwards), and an alert list kept before an alert changed lives under a generation nobody reads any more.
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

## Several Cores

Every Core writes batches, as each keeps its own requests; writes are idempotent, so two Cores writing the same time is harmless. Cached answers and live state are shared: an answer one Core read serves pages on all of them.

## Desktop client

The desktop client shows the same Performance settings and status through the API (`GET` and `PUT /api/performance/settings`, `GET /api/performance/status`), and sends `X-WMI-Refresh: 1` from its Refresh buttons.
