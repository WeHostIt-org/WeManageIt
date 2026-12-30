# Databases

**Infrastructure → Databases** shows PostgreSQL, Valkey and Redis servers live: connections, transactions, cache hits, memory, keys and more, refreshed every 1 to 5 seconds while you watch and in the background otherwise. For PostgreSQL it also lists every session, who blocks whom and the busiest statements; for Valkey and Redis, every command's statistics, the connected clients, the slow log, latency events and pub/sub. It only reads. Nothing on this page changes a database, and the logins it uses cannot change one either.

The page is part of the full WeManageIt and of [WeObserveIt](WEOBSERVEIT.md).

## Which databases appear

| Status | What it means |
|---|---|
| **Core's Own** | Core's own PostgreSQL database, and its Valkey cache when Core uses one. Administrators only. |
| **Monitored** | A database with a saved monitoring login. It is sampled. |
| **Found, Not Monitored** | A PostgreSQL, Valkey or Redis container found on a managed server. Add a login to start sampling. |
| **Container Gone** | A found database whose container is no longer on its server. An administrator can remove it. |

Core looks for databases in the containers of every managed server once a minute. It recognises the official images (and images whose name ends in `postgres`, `postgresql`, `valkey` or `redis`) and leaves out tools such as exporters, backup images, poolers and admin consoles. Each status is shown in words with an icon, never by colour alone.

Above the list, **Search** finds a database by its name, container, image, stack or host, and **Host**, **Engine** and **Monitoring** narrow it to one of each.

WeObserveIt does not read servers' containers, so there you add each database by address.

## Add a database

**Add Database** (administrators):

| Field | Value |
|---|---|
| Name | How the page names it |
| Engine | PostgreSQL, Valkey or Redis |
| Host and Port | The address Core connects to. The port defaults to 5432 or 6379 |
| Connect Through the Server's Agent | Connects to the port on that server's loopback through its agent instead. The agent needs `-tunnel` ([Agent setup](AGENT-SETUP.md)) |
| Allow Private Addresses | Core refuses private and loopback addresses unless this is on, like every outbound connection it makes. Databases found in containers have it on |
| TLS Mode | `require` by default. `verify-full` also checks the certificate's name |
| User and Password | The monitoring login. The password is write-only: it is sealed like other credentials, never shown again and never written to the audit trail or the log. Leave it empty when editing to keep it |
| Background Interval | Seconds, 5 to 300. Empty uses the default from **Settings** |

**Settings** (administrators) sets the default background interval and the two PostgreSQL thresholds, **Long Running Query** and **Idle in Transaction** (seconds, 60 by default). Changes are audited as `databases.settings`.

A found database keeps its server and container: **Add Login** only saves the login.

## Make a read-only monitoring login

Open the database: administrators see **Monitoring Login Setup** with commands to copy.

**PostgreSQL** (run as a superuser):

```sql
CREATE ROLE wmi_monitor LOGIN PASSWORD '<password>';
GRANT pg_monitor TO wmi_monitor;
```

`pg_monitor` reads statistics only, never table data. Every session WeManageIt opens is read-only, named `WeManageIt Monitor`, and has short statement and lock timeouts. For Core's own database, the page offers `GRANT pg_monitor TO <Core's user>;` if Core's user cannot already read every session.

**Valkey and Redis** (Valkey 8 and later, Redis 7 and later):

```
ACL SETUSER wmi_monitor on ><password> resetkeys resetchannels -@all +ping +info +dbsize +client|list +client|setname +slowlog|get +slowlog|len +latency|latest +latency|history +pubsub|channels +pubsub|numsub +pubsub|numpat +memory|stats
```

The login reads no keys and runs no other command. WeManageIt checks each command against the same list before sending it. Without ACL users, save the user name `default` and the server's password.

When the login lacks a permission, the page names what it cannot read and the command that grants it, under **Missing Permissions**.

## Watching live

Open a monitored database to watch it. **Refresh Every** chooses 1, 2 or 5 seconds. Everyone watching the same database shares one sampler, at the fastest interval anyone chose, so watching does not multiply the load. When everyone leaves, it keeps that pace for 3 minutes, then returns to the background interval. Opening a database that has no recent reading with sessions reads it at once, without waiting for the next tick. If a reading takes longer than the interval, the next one is skipped rather than queued.

- **Live** with **Updated N s ago**: the newest sample is fresh.
- **Stale**: no sample in three intervals. The last values stay visible, dimmed.
- **Sampling Failed**: the database did not answer. The reason is shown, and the values are from the last good sample.

Rates (per second) are worked out by Core from counters. The first sample, and the first after a restart, show a dash, never zero. Values the login cannot read show **Unknown**.

**Pause** freezes what the page shows, on every tab, so you can read a busy list; the state reads **Paused** with the time of the sample shown. **Resume** jumps to the newest sample. Sampling goes on while paused. Screen readers hear the state (Live, Stale, Sampling Failed, Paused) when it changes, not every update.

The summary for **PostgreSQL** shows connections against `max_connections` (Near Limit from 80%, Full from 95%), active and idle-in-transaction sessions, transactions per second, cache hit ratio, primary or standby, uptime and version. The tabs below it show the rest: see [PostgreSQL live view](#postgresql-live-view).

**Valkey and Redis** show used memory against `maxmemory` with the eviction policy (Filling from 80%, Nearly Full from 90%, or No Limit), operations per second, network in and out, clients and blocked clients, keys, hit ratio, evicted keys and rejected connections, uptime and version. The tabs below it show the rest: see [Valkey live view](#valkey-live-view).

A link to a database opens it directly: `#Databases?db=<id>`, with `&tab=<tab>` for a tab (for example `activity` or `slowlog`).

## PostgreSQL live view

A monitored PostgreSQL has five tabs under the summary, **History** among them ([History](#history)). Each tab is part of the Databases page: hiding **Infrastructure → Databases** in [Sections](SECTIONS.md) hides them all.

### Overview

| Panel | What it shows |
|---|---|
| **Connections** | Sessions in use against `max_connections` with **Near Limit** and **Full**, and how many are active, idle, idle in a transaction, or **Not Readable** (the login lacks `pg_monitor`) |
| **Throughput** | Transactions and rows returned, fetched, inserted, updated and deleted per second, from `pg_stat_database`, with a chart of the recent samples (transactions and rows written). The chart's **Show Data** lists the values |
| **Container Traffic** | The database container's network bytes in and out per second, from the container metrics agents send to Observe (`container_network_receive_bytes_total` and `container_network_transmit_bytes_total`, averaged over two minutes and read at most every 15 seconds). PostgreSQL has no network counters of its own, so this is the container's traffic, not PostgreSQL's. It says **Not available** for databases added by address, and until the server's agent sends metrics (Observe → Agents, every 15 seconds by default) |
| **Cache and Conflicts** | Cache hit ratio, temp files and temp bytes, deadlocks and recovery conflicts, and the size of every database the login may connect to (read every 30 seconds) |
| **Checkpoints and WAL** | Timed and requested checkpoints per minute (**More Than Timed** when requested ones outnumber them, a sign `max_wal_size` is small), buffers written by checkpoints and the background writer, WAL generated per second and full page images. PostgreSQL 17 and later read `pg_stat_checkpointer`; older servers `pg_stat_bgwriter` |
| **Vacuum and Wraparound** | Autovacuum workers running against `autovacuum_max_workers`, and the oldest transaction ID age against the wraparound limit (2^31): **Watch** from 50%, **Near Wraparound** from 75% |
| **Replication** | On a primary, each connected standby with its state, sync state, how far its replay is behind in bytes and its replay lag. On a standby, its receiver's status, the time since the last replayed transaction and how far replay is behind what was received |
| **I/O by Backend** | `pg_stat_io` (PostgreSQL 16 and later): reads, hits, writes, extends and evictions per second for each backend type and context |

### Activity

Every session in `pg_stat_activity` (up to 150, those in a transaction longest first; the count says when there are more), without WeManageIt's own reading and PostgreSQL's internal processes: PID, state, application, user, database, client address, what it waits for, how long its query and its transaction have run, and the query text.

- **Long Running** marks a query active for at least the **Long Running Query** threshold, **Idle in Transaction Too Long** an open transaction idle for at least the **Idle in Transaction** threshold. Both are 60 seconds by default; administrators change them in **Settings**. Other states read **Active**, **Waiting for a Lock**, **Blocked**, **Idle**, **Idle in Transaction** and **Idle in Failed Transaction**, each in words with an icon.
- **Blocking** appears when a session waits for a lock another holds: a tree from each holder down to the sessions waiting for it, with the lock and how long they have waited. It is built from `pg_blocking_pids` and `pg_locks`, read only for sessions waiting on a lock.
- **Show** narrows the list to active sessions, open idle transactions, waiting sessions or those over a threshold. **Group by Application** groups sessions by `application_name`, WeManageIt's own (names starting with `wemanageit`, such as Core's pool, the job dispatcher and the Flows listener) first.
- Without `pg_monitor` the tab says that other users' sessions are not readable, and **Missing Permissions** has the grant.

Nothing on this tab changes the database: WeManageIt does not cancel queries or end sessions.

### Statements

The busiest statements from the `pg_stat_statements` extension: the top 25 by total time, by mean time and by calls, with **Sort By** to choose. Each shows its calls and calls per second, total time and time per second, mean time and rows. Per second is the change since the previous reading; statements are read every 10 seconds while someone watches.

When the extension is not usable, the tab says why and lists the steps. WeManageIt never changes a database setting for you:

1. Add `pg_stat_statements` to `shared_preload_libraries` in `postgresql.conf`, or run `ALTER SYSTEM SET shared_preload_libraries = 'pg_stat_statements';` as a superuser.
2. Restart PostgreSQL.
3. In the database WeManageIt connects to, run `CREATE EXTENSION IF NOT EXISTS pg_stat_statements;` as a superuser.

With `pg_monitor`, the monitoring login sees every user's statements; without it, other users' text reads `<insufficient privilege>`.

### Connection

The database's address, login, background interval and, for administrators, the monitoring login setup.

### What it costs the database

While someone watches, each sample is one read-only transaction on one connection: a few catalog views, the session list (150 rows at most) and, every 10 seconds, `pg_stat_statements`. Database sizes are read every 30 seconds with a two second limit of their own; when that runs out, the page keeps the last size it read (or shows **Unknown**) and the rest of the sample is unaffected. With nobody watching, background samples read only the counters, not the session list or statements.

Everyone watching shares the same readings, so viewers cost the database nothing extra. Measured with `TestSamplerLoad` (50 seconds each, on PostgreSQL 16 with 150 sessions and 1,000 statements, and on Redis 7.0 with 150 clients, both on a small 4-core server):

| Engine | Every | Viewers | Readings | One reading takes | Processor time each | Share of one core |
|---|---|---|---|---|---|---|
| PostgreSQL | 1 s | 1 | 50 | 5.6 ms | 4.5 ms | 0.45% |
| PostgreSQL | 1 s | 50 | 51 | 4.4 ms | 3.8 ms | 0.39% |
| PostgreSQL | 5 s | 1 | 10 | 9.1 ms | 8.3 ms | 0.17% |
| PostgreSQL | 5 s | 50 | 11 | 7.5 ms | 7.0 ms | 0.15% |
| Redis | 1 s | 1 | 50 | 0.9 ms | 1.5 ms | 0.15% |
| Redis | 1 s | 50 | 50 | 1.4 ms | 1.7 ms | 0.17% |
| Redis | 5 s | 1 | 10 | 0.9 ms | 5.5 ms | 0.11% |
| Redis | 5 s | 50 | 11 | 1.2 ms | 5.3 ms | 0.12% |

No reading was skipped. The Redis processor time is the whole server's, including what it spends when idle (about 0.1% of a core), which is why it looks larger per reading at 5 seconds. A database with many more tables, statements or sessions costs more per reading.

## Valkey live view

A monitored Valkey or Redis has six tabs under the summary, **History** among them ([History](#history)). Like PostgreSQL's, they are part of the Databases page in [Sections](SECTIONS.md).

### Overview

| Panel | What it shows |
|---|---|
| **Memory** | Used memory against `maxmemory` (**Filling** from 70%, **Nearly Full** from 85%, earlier than the summary), the eviction policy, writes refused because memory is full (**Refusing Writes**), evicted keys (**Unexpected** on a `noeviction` server), fragmentation with resident memory, the peak, and a chart of the recent samples. With `noeviction`, a full server refuses writes rather than evicting, so a warning shows while it fills |
| **Operations and Traffic** | Operations per second and network bytes in and out, as the server reports them (`instantaneous_ops_per_sec`, `instantaneous_input_kbps` and `instantaneous_output_kbps`), with the rate over the interval and the running totals, charted. Clients against `maxclients`, blocked clients (**Waiting**) and rejected connections (**Refusing Clients**) |
| **Keys and Hits** | Keys and keys with an expiry across every database, the hit ratio over the interval, hits, misses and expired keys |
| **Persistence** | Whether the server keeps an append-only file, the last snapshot, changes since then, whether a save runs now, and **Last Save Failed** when a snapshot or append-only write failed |
| **Replication** | On a primary, each replica with its state, how far its offset is behind and its last contact. On a replica, the link to its primary (**Up** or **Down**), the last contact and how long the link has been down |
| **Pub/Sub** | Channels and patterns, and the channels with the most subscribers (up to 50). WeManageIt uses pub/sub on its own Valkey for change signals between Cores |
| **Latency** | `LATENCY LATEST`: each event with its latest and highest time. Empty while latency monitoring is off (`latency-monitor-threshold` 0, the default) |

### Commands

Every command from `INFO commandstats`: calls, calls per second (the change since the previous sample), total time, time per call, failed and rejected calls. **Sort By** chooses total time, calls, time per call or calls per second.

### Clients

`CLIENT LIST` (up to 200; the count says when there are more): ID, client name, address, last command, age, idle time, database, input and output buffers and subscriptions. **Group by Client Name** (on by default) puts WeManageIt's own connections (names starting with `wmi`, such as `wmi:public:core:a`) first. With more than 1,000 connections the list is not read, to keep each sample cheap, and the tab says so.

### Slow Log

The 32 newest `SLOWLOG` entries: the command and its arguments, how long it took, when, and the client's name and address, with how many entries the server keeps. The server logs commands slower than its `slowlog-log-slower-than` setting (10 milliseconds unless changed). The read-only login cannot read that setting, because reading settings also reveals the server's password.

### Connection

The address, login, background interval and, for administrators, the monitoring login setup.

### What it costs the server

Every sample runs `INFO all`. While someone watches it also runs `CLIENT LIST` (skipped past 1,000 connections), `SLOWLOG GET 32` and `SLOWLOG LEN`, `LATENCY LATEST`, and, when there are channels (up to 1,000), `PUBSUB CHANNELS` and `PUBSUB NUMSUB` for the first 50. None of them reads keys or blocks the server. `KEYS`, `SCAN`, `MONITOR`, `DEBUG` and `CONFIG` are never sent: Core checks each command against the monitoring list before sending it.

When the login may not run one of these commands, that part says so, the rest is shown, and **Missing Permissions** gives the ACL line.

## History

Where Observe runs (the full WeManageIt and WeObserveIt), the numbers of every monitored database are recorded in Observe's metrics store once per background interval, by the Core that samples it in the background. Watching a database live does not record more often. Each database's **History** tab charts them over a time range you choose (the last 24 hours at first), and **Open in Explore** opens a chart's query in [Explore](OBSERVABILITY.md). The **Observe** tab of a container that runs a monitored database shows the same charts under its own.

| Metric | What it is |
|---|---|
| `wmi_postgres_up`, `wmi_valkey_up` | 1 when the sample succeeded, 0 when it failed (the other metrics have a gap then) |
| `wmi_postgres_<name>`, `wmi_valkey_<name>` | A value as the server reports it, for example `wmi_postgres_connections`, `wmi_postgres_oldest_idle_in_transaction_seconds`, `wmi_postgres_replication_lag_bytes`, `wmi_postgres_xid_age_ratio`, `wmi_valkey_used_memory` or `wmi_valkey_memory_used_ratio` |
| `wmi_postgres_<name>_per_second`, `wmi_valkey_<name>_per_second` | A rate Core worked out from a counter, such as `wmi_postgres_transactions_per_second` or `wmi_valkey_evicted_keys_per_second`. A restart leaves a gap, never a spike. Ratios over the interval keep their name (`wmi_postgres_cache_hit_ratio`, `wmi_valkey_hit_ratio`) |

Each series is labelled `database_id`, `database_name`, `engine` and, for a discovered database, `container`, with `wmi_source="databases"` and the database's server as `wmi_environment`. Only numbers are recorded: never query text, command arguments, key or channel names, or addresses.

A PostgreSQL database writes about 40 series and a Valkey or Redis about 45, each one value per background interval (15 seconds by default, so 5,760 values a day). History is kept as long as Observe keeps metrics, and charts over long ranges read Observe's downsampled data ([Telemetry Storage](OBSERVABILITY.md)). A longer background interval in Databases Settings records less.

## Starter dashboards

**New Dashboard** in [Dashboards](DASHBOARDS.md) offers **PostgreSQL** and **Valkey**. Each charts every monitored database of its engine from its history, with a **Database** variable to pick some: connections, transactions, rows written, cache hits, idle transactions, lock waits, replication lag, transaction ID age and size for PostgreSQL; memory, operations, network, hit ratio, evictions, refused writes, clients and replication lag for Valkey and Redis.

## Alerts

**Databases Settings** (administrators) has starter alert rules. Each is off until you turn it on, and applies to every monitored database of its engine. They are checked at the background interval, by the Core that samples the database in the background. An alert has the type **Database alert rule** (`database`), so [Alerters](ALERTS.md) deliver it like any other; it names the database and links to its live view, and resolves on its own when the condition clears or the database is no longer monitored.

| Rule | Default threshold | Level |
|---|---|---|
| **Connections Near the Limit** (PostgreSQL) | 80% of `max_connections` | warning; critical from 95% |
| **Idle in Transaction** (PostgreSQL) | a session idle in an open transaction for 5 minutes | warning |
| **Blocked by a Lock** (PostgreSQL) | a session waiting for a lock for 2 minutes | warning |
| **Standby Behind** (PostgreSQL) | a standby's replay 100 MB behind | warning |
| **Transaction ID Age** (PostgreSQL) | 50% of the wraparound limit | warning; critical from 75% |
| **Memory Filling Up** (Valkey and Redis) | 80% of `maxmemory` | warning; critical 10 points higher. With `noeviction` the message says a full server refuses writes |
| **Writes Refused** (Valkey and Redis) | any write refused for memory, or any key evicted on a `noeviction` server | critical |
| **Blocked Clients** (Valkey and Redis) | 1 client waiting in a blocking command | warning |
| **Replica Behind** (Valkey and Redis) | a replica 10 MB behind | warning |

Changing the rules is audited as `databases.settings`.

## Who sees what

- Administrators see every database and make every change: adding, editing logins, removing and settings. Changes are refused through a raised (delegated) request.
- Anyone else sees the databases they hold a read permission on, of the kind **Databases** (Identity & Access → Permissions, with Applies To one database, all, or a pattern). Core's own databases stay with administrators.
- Query text and client addresses (of sessions and standbys) are sensitive: they can hold names, addresses and secrets. Administrators see them as they are. Anyone else sees query text with every value masked (strings, numbers and comments become `?`) and cut to 200 characters, marked **Values masked**, and client addresses as **Hidden**, unless they hold the right **Database sensitive data** (Identity & Access → Roles). Core masks before sending: the raw text never reaches their browser, the API or the live stream.
- On Valkey and Redis, slow log arguments hold key names and values, and channel names can hold people's names or IDs. Anyone without the right sees each argument as `?` (**Arguments masked**), no channel names (only the counts), and client and replica addresses as **Hidden**.
- People who may see the raw text can tick **Mask Query Text and Addresses** on the Activity tab, or **Mask Arguments and Addresses** on the Clients tab (`mask=1` in the API), for example while sharing their screen.
- Every time raw query text, arguments or addresses are sent (a live view opened, a sample read), the audit trail records `databases.query_text` with the database, never the text itself. They are shown live only: never stored, logged or written to Observe.

Every change is in the audit trail as `databases.add`, `databases.update`, `databases.remove` and `databases.settings`, with whether a login is saved and never the password.

## Inventory

Each database is a **Database** asset in the [inventory](INVENTORY.md), running on its container (or its server, when reached through the agent) and part of its stack.

### Which Stacks use a database

WeManageIt links a database to the Stacks that use it by reading their Compose definitions: a service of the same Stack named in `depends_on` or in an address-like setting (`DATABASE_URL`, `DB_HOST` and the like), or a setting with the host and port of a database added by address. When only the name of a container on the same Server matches, the link is a suggestion, marked **maybe**, until someone confirms it on the asset's inventory page. Only the setting's name and the host are kept, never its password. Settings that name a variable from elsewhere, and apps outside a Stack, are not found.

The database's **Connection** tab lists them under **Used By**, and the **Database Use** layer of the [Service Map](INVENTORY.md) draws them. You see the Stacks you may read; the others are only counted. `GET /api/inventory/database-use` answers the same.

## API and CLI

The routes are under `/api/databases` ([API](openapi.json)): list, add, read, change and remove, `/settings` (with `alertRules`), `/{id}/sample` for the newest sample, and `/{id}/live`, a server-sent event stream (`open`, then `sample` events). A PostgreSQL sample read while someone watches has `postgres` (`sessions`, `standbys` or `receiver`, `io` and `statements`) and `traffic`; a Valkey or Redis sample has `valkey` (`commands`, `clients`, `slowLog`, `latency`, `pubsub` and `replicas`). Both routes take `mask=1`. The `wmi` command line has the same operations, generated from the API ([CLI](CLI.md#any-api-operation)). For example, `wmi call readDatabaseSLatestSample <id>` prints the newest sample with the current sessions as JSON, and `wmi call readDatabaseSLatestSample <id> -q mask=1` prints it masked.
