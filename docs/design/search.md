# Search: one box for everything WeManageIt knows

> **Status:** Built (v1.20.0, merged in !198 with the other core features). User docs: [Search](../SEARCH.md).

Status: approved on 2026-10-22, with the review answers recorded in [§14](#14-decisions). It is built in phases (see [§11](#11-phases-and-merge-requests)), each phase its own merge request.

**Goal.** One search box, opened with **Ctrl+K**, finds anything in WeManageIt. That covers every server, container, stack, workload, route, domain, certificate, website, backup, monitor, user, workspace, Action, Flow, Procedure, plugin, plugin page, settings page and doc. The same box jumps to pages and runs commands. A full search page adds structured queries and saved searches. It also searches the large text WeManageIt keeps: service and container logs, execution output, the audit log, and alert and incident history. That search has filters, highlighting and a live tail.

Five rules shape the design:

1. **Search never tells you about something you cannot open.** The caller's scope goes into the SQL `WHERE`, before ranking, `LIMIT`, counts and facets, so a hidden resource leaves no trace. That means no name, no count, no "N more", no facet value, no suggestion, and no context string naming a parent you cannot see (§9).
2. **Postgres first.** Everything in this document runs on the PostgreSQL 18 that Core already needs, plus one contrib extension (`pg_trgm`). An optional log engine is described, with the scale at which it pays off (§2). Nothing else becomes a dependency.
3. **The index is derived data.** It can be dropped and rebuilt at any time. It is not in Core's backup snapshot, and losing it degrades search speed, never correctness (§5).
4. **Sealed stays sealed.** Execution output, scripts and flow definitions are sealed with the Vault today. Search never writes their plaintext into Postgres. It uses a keyed blind token index and decrypts only the candidate rows the caller may already read (§4.4).
5. **One log query layer.** The Observability workspace owns log storage and the log query engine. Search calls that engine in process and never keeps a second copy of log lines (§3.6).

## Contents

1. [Where search is today](#1-where-search-is-today)
2. [Engine decision](#2-engine-decision)
3. [What is searched and how](#3-what-is-searched-and-how)
4. [Schema, indexes, migrations and partitioning](#4-schema-indexes-migrations-and-partitioning)
5. [Indexing pipeline, HA, reindexing, backup and restore](#5-indexing-pipeline-ha-reindexing-backup-and-restore)
6. [Query language](#6-query-language)
7. [API](#7-api)
8. [UI](#8-ui)
9. [Authorization](#9-authorization)
10. [Plugins](#10-plugins)
11. [Phases and merge requests](#11-phases-and-merge-requests)
12. [Test plan](#12-test-plan)
13. [Interlocks with sibling designs](#13-interlocks-with-sibling-designs)
14. [Decisions](#14-decisions)

## 1. Where search is today

| What | How it searches today | Problem at 500 servers |
|---|---|---|
| `GET /api/search` (`internal/modules/resources/search.go`), opened by `GlobalSearch.tsx` with Ctrl+K or `/` | ILIKE over the `catalog` CTE: a 14-way `UNION ALL` of resource tables joined to `resource_metadata`. Websites come in through the `Sites` hook, and Compose services are matched in Go (administrators only). Containers are found by a live fan-out to every reachable Docker engine, with a 4 s deadline | Every keystroke scans every resource table with leading-wildcard ILIKE. Contacting 500 engines takes up to 4 s, with `unreachable` noise. Many types are missing: routes, domains, certificates, backups, monitors, users, workspaces, plugins, settings, docs |
| Service logs (`servicelogs.go:266`) | `message ILIKE '%q%'` on `service_logs`, which has no text index | A sequential scan of every line kept (7 days by default) |
| Container logs (`containers/logs.go`) | Fetched live from the engine (1–10,000 tail lines) and matched in Go. Nothing is stored | It cannot search history, or across servers |
| Execution output (`jobs/history.go:68`) | Decrypts up to 2,000 recent rows in Go and matches substrings, with a cursor to continue | Output is sealed, so SQL cannot help. Older history is effectively unsearchable |
| Workspace content (`workspaces/search.go`) | Loads and decrypts every Action, Flow, App, Procedure and Schedule in the caller's workspaces, then does substring matching | Linear in the size of all scripts, on every query |
| Audit (`audit.go:311`) | A six-column ILIKE that includes `details::text` | A sequential scan. The audit table is the largest in the database (`record_reads` is on by default) |
| Uptime monitors (`uptime/monitors.go:695`), websites (`websites.go:285`), resources catalog (`resources.go:161`) | ILIKE | Fine at today's sizes; inconsistent ranking |
| Agent logs | Not collected. They stay in `journalctl` on each host | Not searchable from Core |

There are about 16 ILIKE queries in total, with no `pg_trgm`, no `tsvector` and no table partitioning anywhere (grep confirms none). Streaming is polling: `/api/ws` re-runs allowlisted GETs every 2 s, and the log views poll every 1.5–3 s.

## 2. Engine decision

### 2.1 What has to be served

| Corpus | Size at the target scale (500 servers) | Shape |
|---|---|---|
| **Entities** (servers, containers, stacks, routes, certificates, monitors, users, and so on) | Servers 500. Containers ≈ 25,000 (50 per server). Stacks ≈ 3,000. Routes and domains ≈ 5,000. Monitors ≈ 3,000. Automation items ≈ 5,000. Plugin documents ≈ 20,000. **About 70,000 documents**, each under 2 KiB of text | Short names; prefix and typo-tolerant matching; ranking; facets |
| **Records** (audit, alerts, incidents, monitor alerts) | Audit: about 3–30 M rows over 30 days, depending on `record_reads`. Alerts: 90 days, ≈ 100,000. Incidents: small | Semi-structured; field filters plus words in a text field |
| **Sealed text** (execution output, workspace scripts) | Jobs: ≈ 200,000 rows within retention, each up to 64 KiB of output (sealed) | Whole-word search with an exact check after decryption |
| **Logs** (service, agent, container) | **≈ 50 M lines hot over 30 days**, ≈ 1.7 M a day, about 20 lines/s on average with bursts of 2–5,000/s. Average line ≈ 200 B | Append-only, time-ordered, label filters plus substring or regex |

### 2.2 Options

| Option | Fits entities | Fits records | Fits logs | Operations cost | Verdict |
|---|---|---|---|---|---|
| **Postgres `tsvector` + GIN** | Yes, for word search | **Yes**: expression indexes on the source tables, with no copy | Poor for substrings (ids, paths, IPs split badly), good for words | None: Postgres is already required | **Use** for records and entity bodies |
| **Postgres `pg_trgm` + GIN** | **Yes**: prefix, infix and fuzzy (`similarity`) matching on names | Yes, for short fields | **Yes**: `LIKE '%x%'` and regex with index support, per daily partition | One trusted contrib extension (`CREATE EXTENSION pg_trgm`, available without superuser since PG 13 and present in `postgres:18-alpine` and every major managed Postgres) | **Use** for names and log lines |
| **Postgres declarative partitioning** (by day) | n/a | Optional for very large audit tables, after the benchmark (decision 3) | **Yes**: retention by `DROP PARTITION`; a bounded index per day; newest-first scans | None | **Use** for logs |
| Meilisearch | Excellent typo tolerance | No (it is not a log store) | No | A second stateful service plus an index sync. Single-node only, RAM-heavy | **Not needed**: 70,000 documents is trivial for trigram GIN |
| Typesense | Same as Meilisearch, and it keeps its index in RAM | No | No | Same, with more RAM | **Not needed** |
| Quickwit (Tantivy) | Possible | Possible | Good at very large scale | It wants object storage, a metastore and several services. Heavy for a modest VPS | **No**. Too much machinery below 1 B lines |
| Tantivy embedded | Possible | Possible | Possible | It needs cgo or Rust in the Core build. Its index files sit outside the database, so HA replicas would need shared disk | **No**. It breaks the "one database, many Cores" HA model |
| **VictoriaLogs** | No | No | **Excellent**: columnar, compresses about 10–30×, LogsQL, single binary, a few hundred MB of RAM | One optional binary. Owned by Observability | **Optional, logs only** (§2.4) |

### 2.3 Estimates for Postgres at the target scale

These are estimates from known Postgres characteristics, not measurements. Phase A ships a benchmark harness (§12.5) that measures them on a 4 vCPU / 8 GiB VPS-class machine before phase E commits to log targets.

| Corpus | Heap | Index | Query, p95 target | Basis |
|---|---|---|---|---|
| Entities, 70,000 docs | ≈ 60 MB | Trigram GIN on `name` ≈ 15 MB; `tsvector` GIN on body ≈ 30 MB | **< 30 ms** in SQL, **< 100 ms** for the whole palette request | It fits in shared_buffers; GIN lookups are microseconds |
| Audit, 10 M rows | as today | `tsvector` expression GIN ≈ 1.5–2.5 GB | Selective words over 30 days: **< 300 ms**. Common words: newest-first with a 2 s budget, then `partial` | GIN posting lists, then a bitmap heap scan bounded by `created_at` |
| Jobs blind index, 200,000 rows | `int4[]` of about 1,500 unique tokens per job ≈ 1.2 GB | GIN ≈ 0.6–1 GB | **< 400 ms** for the top 50, including decrypting ≤ 200 candidates | Decrypt ≈ 0.2 ms per 64 KiB (AES-GCM) |
| Logs, 50 M lines over 30 days | ≈ 12–14 GB (200 B lines plus a 40 B tuple and labels; TOAST does not compress rows this small) | Trigram GIN ≈ 1–1.3× the text ≈ 12–16 GB in total, 0.4–0.5 GB per day | Last 24 h (one or two partitions): **< 1 s p95** for any term (Observability's guarantee). 30 days, selective term: < 3 s. 30 days, common term: newest-first, time-boxed to 3 s, then `partial` plus a continue cursor | Per-partition GIN; `ORDER BY at DESC LIMIT` stops early on common terms |
| Logs ingest, 5,000 lines/s burst | | GIN `fastupdate` pending list; batched `COPY`/`unnest` inserts (as `servicelogs.flush` does) | Indexing within 2 s | A few thousand rows per second is well within one Postgres |

**About 25–30 GB for 30 days of logs in Postgres** is the one number that is heavy for a modest VPS. Everything else is small. This is the raised configuration. Observability's default log retention is 7 days, about 6–7 GB at the same ingest rate (§3.6).

**Measured (2026-10-23, `cmd/searchbench`, PostgreSQL 18 on the shared build machine).** The run used 500 servers, 25,000 containers, 3,000 stacks, 5,000 Actions (33,500 documents) and 1,000,000 audit entries, with pg_trgm. Each figure is 40 queries:

| Operation | p50 | p95 |
|---|---|---|
| Palette, plain word, administrator | 46 ms | 196 ms |
| Palette, plain word, viewer | 43 ms | 197 ms |
| Palette, prefix | 24 ms | 50 ms |
| Search page with facets, administrator | 32 ms | 336 ms |
| Search page with facets, viewer | 47 ms | 375 ms |
| Audit, selective words, 30 days | 63 ms | 3.0 s (time budget: partial results) |
| Audit, field filters, 24 hours | < 1 ms | 1 ms |

The machine was shared with about a dozen other builds while this ran, so the p95 figures carry that noise.

Two findings changed the build:

1. **Parallel workers.** Interactive searches run on their own small pool with `max_parallel_workers_per_gather=0` and a statement timeout. Starting a parallel worker cost seconds on a loaded host, while the queries themselves take milliseconds.
2. **Scope encoding.** The scope is sent as "permission kinds reached wholly" plus a short key list, instead of every allowed key. That took a viewer's palette from about 10 s to 43 ms.

Logs were not measured here, because their store belongs to Observability.

### 2.4 Recommendation

**Postgres first, for everything.** Use `pg_trgm` and `tsvector` GIN indexes, daily partitions for logs, and retention by dropping partitions. There are no new services.

**Make VictoriaLogs an optional log backend, owned by Observability.** Search stays agnostic because it goes through the query layer (§3.6). Recommend switching when any of these holds:

- **more than about 150 M hot log lines** (about 5,000 lines/s sustained), or more than about **40 GB** of log heap plus index in Postgres;
- the Postgres disk is shared with the rest of Core on a small VPS and logs push it over about 50 % of the disk;
- the hot window must exceed 30 days without archiving.

At the 50 M-line target, Postgres is adequate. VictoriaLogs' 10–30× compression would bring 26 GB down to about 1–2.5 GB, which is why it is the first upgrade. Entities and records never need another engine at this product's scale. Meilisearch and Typesense are rejected, not deferred. Quickwit and embedded Tantivy are rejected because of the HA model.

If `pg_trgm` cannot be created (a locked-down managed database), search still works without it: it falls back to `tsvector` plus the existing ILIKE, with a warning on the Search status page (decision 1).

## 3. What is searched and how

### 3.1 Search types

Every searchable thing is a **type** in a registry (`internal/search/registry.go`). A type declares:

- the source of its documents;
- its fields, each with a name, a kind (`text`, `keyword`, `number`, `time` or `enum`) and whether it can be faceted;
- how the caller's scope applies to it (its ACL mapping, §9.2);
- its link (a hash route in the web app);
- its icon;
- its corpus: `entity`, `record` or `logs`.

Core modules register their types at start, and plugins register theirs through their manifest (§10).

| Type | Corpus | Source | ACL mapping (§9.2) |
|---|---|---|---|
| `server` | entity | `environments` | `server/<id>` |
| `container` | entity | Service-map inventory snapshot (§13.1); until that ships, the agent's last container list | `server/<server id>` |
| `stack`, `service` | entity | `stacks` plus their declared services | `stack/<id>` (a service needs `stack/<id>`; its server is a reference, §9.4) |
| `workload` (Kubernetes) | entity | Inventory snapshot of clusters | `server/<cluster env id>` |
| `route`, `domain` | entity | `routes`, `websites.domains` | The route's server; websites use the website's access rules (`Sites`) |
| `certificate` | entity | `certificates` | admin, or the server it is deployed on |
| `website` | entity | `websites` | The existing website access rules |
| `backup-policy`, `recovery-point` | entity | `backup_policies`, recovery points | `backup-policy/<id>` |
| `monitor`, `status-page` | entity | `uptime_monitors`, pages | `uptime-monitor/<id>`, `status-page/<id>` |
| `user`, `group` | entity | `users`, `iam_groups` | admin or the identity right; everyone finds themselves |
| `workspace`, `folder` | entity | `workspaces`, folders | workspace member (`ItemLevel` ≥ 1) |
| `action`, `flow`, `procedure`, `app`, `schedule`, `connection`, `pipeline` | entity, plus sealed body | workspace kinds | workspace item level (§9.3); in resource mode also the `action`, `flow` and `procedure` grants |
| `repository`, `checkout`, `build`, `builder`, `sync`, `registry`, `webhook` | entity | as in today's `catalog` | as today's `permissionKinds`; otherwise admin |
| `plugin`, `plugin-page` | entity | installed plugins and manifest pages and tabs | admin (plugin pages: the page's own access) |
| `<plugin>:<type>` | entity | plugin documents (§10) | mapped to a Core permission kind, or admin |
| `page`, `setting`, `doc` | static | build-time JSON in the web app (§8.4) | client-side, by role; names only |
| `command` | static plus server | the command registry (§8.2) | the authorizer's pre-check (§9.6) |
| `audit` | record | `audit` | the same as `GET /api/audit` (admin, or the audit right) |
| `alert`, `monitor-alert` | record | `alerts`, `monitoring_alerts` | as `GET /api/alerts` after the resource-mode fix (server, stack, swarm or monitor; Core alerts stay visible) |
| `incident`, `incident-update` | record | the Incidents design's tables, plus `uptime_incidents` | the Incidents design's rules; for status-page incidents, write on every page and execute on every monitor (`acl_all`) |
| `execution` | sealed record | `jobs` | as `GET /api/jobs` (the job's resource reach plus role) |
| `log` | logs | Observability's log store | label `server` → `server/<id>`; `source=core` → admin |

### 3.2 Entities: one table, many types

Entities live in a single table, `search_docs` (§4.1), so that one query ranks across types and one predicate scopes them. The table holds only what is needed to match and display a result: the name, short keywords (image, domain, tag, address), a short body (a description of at most 2 KiB), facet values, ACL keys, references and the link. It never holds secrets or sealed fields. The registry declares an allowlist of fields per type, and the indexer refuses any field not on the list (§9.5).

### 3.3 Records: indexes on the source tables

Audit, alerts and incidents are already plain text in their own tables. Search **adds expression GIN indexes to those tables** instead of copying the rows:

- there is no lag and no second copy;
- retention stays the source table's retention;
- the audit hash chain is untouched, because an index changes no row and no digest.

Each record type registers a SQL fragment for "match the words" and "apply the scope" against its own table. The search handler runs one query per selected record type, merges the results by time, and returns them under one cursor.

### 3.4 Sealed text: a blind token index

Execution output (`jobs.output`), Action scripts, Flow definitions and App sources are sealed. Search adds a side table, `search_blind(kind, id, tokens int4[], at)`:

- **Tokens.** Lower-cased words of 2–64 characters, split on Unicode letters and digits plus `._-/:@`, so `nginx:1.27`, `10.0.0.5` and `/var/lib` survive as single tokens.
- **Hashing.** Each token becomes `HMAC-SHA256(key, token)` truncated to 4 bytes, where `key = vault.Derive("search-blind-v1")`. Each document keeps its unique tokens only.
- **Querying.** The query is tokenized and hashed the same way. `tokens @> $hashes` (GIN) finds candidates, and the scope predicate narrows them. Then, for at most 200 newest candidates, Search **decrypts the row with `Vault.Open`**, checks the real match (phrases and case included), and cuts the snippet. False positives from collisions are removed here.
- **What leaks.** The index reveals only that two documents share a token, and how often a token occurs. It reveals no plaintext. Masked values (`job_masks`) are already scrubbed from output before it is sealed, so they never become tokens.
- **Key rotation.** When the master key rotates, `search-blind-v1` becomes `-v2` and a background rebuild follows (§5.4).
- **Limits.** This answers whole words only, not substrings inside a word. Prefix matching (`ngin*`) is not supported for sealed text in v1 (decision 4).

This replaces the decrypt-and-scan paths in `jobs/history.go` and `workspaces/search.go`. Those endpoints keep their shapes and call the new index.

### 3.5 Pages, settings and docs: static and client-side

Page names, settings sections and doc headings are not secrets. They are the same for everyone of a role, and they change only with a release. The web build emits `search-static.json`: page and setting titles, keywords and routes from `web/src/lib/workspaces.ts` and the settings registry, plus the headings of `docs/*.md` with their anchors. The palette matches it in the browser with no request. Admin-only pages are dropped by the role the client already knows. This is cosmetic, since the server still enforces every page's API.

### 3.6 Logs: the shared log query layer, owned by Observability

This boundary was agreed with the Observability design (shared note `obs-search-query-layer.md`):

| | Owner | What it is |
|---|---|---|
| Log store `internal/telemetry/logs` | **Observability** | One daily-partitioned table, `obs_logs`, with its streams in `obs_log_streams`, in Postgres; or the optional VictoriaLogs. It holds Core service logs (today's `service_logs` move here or become a view onto it), **agent logs** (newly shipped by agents) and **container and workload logs**. Agent and container collection defaults to **errors only** (warnings and errors, decision 5); admins can widen it per server. Labels: `wmi_environment` (Search's `server`), `wmi_tenant` (Search's `workspace`), `source`, `level`, `container`, `compose_project` (Search's `stack`) and `service` |
| Log query engine `internal/telemetry/query` | **Observability** | A LogQL subset: label selectors, line filters, json and logfmt parsers, `count_over_time`, `rate`. It powers Explore, log panels and logs-as-metrics |
| The Search log provider | **Search** | Turns Search's query language (§6) into a `query.LogQuery`, calls the query layer in process, renders the results in the search page's Logs tab, and deep-links to Explore |

The contract (Observability design §4.2 and §6.3):

```go
query.Logs(ctx, reach, LogQuery{Text, Labels, From, To, Limit, Cursor}) (LogPage{Lines, Stats, Partial, Cursor}, error)
query.Tail(ctx, reach, LogQuery) (<-chan LogLine, error)
// LogLine.Matches []struct{Start, End int}: byte offsets
```

Search's requirements for the layer, all agreed with Observability:

1. **The scope is applied inside the store query**, before `ORDER BY`/`LIMIT` and before stats. In Postgres it is a predicate on `obs_log_streams.environment_id`/tenant, through the list of stream ids. In VictoriaLogs it is a mandatory stream filter that Core adds, never the client. Stats (`count_over_time` for the histogram) are computed on the scoped set only.
2. **Hot window and time-boxing.** The trigram index covers every partition inside the hot window. The hot window equals log retention, capped at 30 days. **The default retention on Postgres is 7 days**, to protect disk on a small VPS; admins can raise it to 30 after the Storage page shows the disk cost. The 30-day figures in §2 are therefore the raised configuration, not the default. Queries scan newest first under a time budget and return `Partial` plus `Cursor` rather than running long. The p95 is < 1 s over 24 h.
3. **Match offsets.** `LogLine.Matches` are byte offsets computed in Go from the line filters, so the palette, the search page and Explore highlight identically.
4. **One tail.** The ingest writer feeds an in-process hub. Other replicas learn of new rows through `NOTIFY obs_logs` (the stream ids plus the batch's latest timestamp) and read them by `(stream_id, ts > cursor)`. Both Search's live tail and Explore's live mode use `query.Tail` (§5.3).

Until Observability's store ships, the Logs tab covers `service_logs` (with a `pg_trgm` index added in phase D, §4.3) and live container logs through the existing `containers.ReadLogs` (one server at a time, labelled "live, not history").

## 4. Schema, indexes, migrations and partitioning

Migrations follow the existing per-module pattern. `New()` takes `pg_advisory_xact_lock(hashtext(current_schema()||':wmi.search.schema'))`, checks `module_migrations` for `('search', n)`, and runs the DDL in the same transaction. The new module is `internal/modules/search`.

### 4.1 `search` v1: the extension and the entity documents

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;           -- trusted; skipped with a warning if refused (§2.4)

CREATE TABLE search_docs(
  type        text NOT NULL,                     -- registry type, e.g. 'container', 'plugin:netbird:peer'
  id          text NOT NULL,                     -- the source id
  name        text NOT NULL,
  keywords    text[] NOT NULL DEFAULT '{}',      -- image, domains, tags, addresses: exact and prefix matches
  body        text NOT NULL DEFAULT '',          -- at most 2 KiB, allowlisted fields only
  facets      jsonb NOT NULL DEFAULT '{}',       -- {"state":"running","server":"<id>","tag":["prod"]}
  acl_any     text[] NOT NULL,                   -- visible if the caller reaches any of these (§9.2)
  acl_all     text[] NOT NULL DEFAULT '{}',      -- and all of these
  min_role    text NOT NULL DEFAULT 'viewer',    -- viewer | operator | admin
  refs        text[] NOT NULL DEFAULT '{}',      -- 'server/<id>', shown as context only when the caller can see them (§9.4)
  link        text NOT NULL,                     -- '#containers/<env>/<id>'
  source      text NOT NULL DEFAULT 'core',      -- 'core' or 'plugin:<id>'
  generation  integer NOT NULL,                  -- the rebuild generation (§5.4)
  updated_at  timestamptz NOT NULL DEFAULT now(),
  tsv tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', name), 'A') ||
        setweight(to_tsvector('simple', array_to_string(keywords,' ')), 'B') ||
        setweight(to_tsvector('simple', body), 'C')) STORED,
  PRIMARY KEY(type, id));
CREATE INDEX search_docs_name_trgm ON search_docs USING gin (lower(name) gin_trgm_ops);
CREATE INDEX search_docs_keywords  ON search_docs USING gin (keywords);
CREATE INDEX search_docs_tsv       ON search_docs USING gin (tsv);
CREATE INDEX search_docs_acl       ON search_docs USING gin (acl_any);
CREATE INDEX search_docs_facets    ON search_docs USING gin (facets jsonb_path_ops);

CREATE TABLE search_outbox(seq bigserial PRIMARY KEY, type text NOT NULL, id text NOT NULL,
  op text NOT NULL CHECK (op IN ('upsert','delete')), at timestamptz NOT NULL DEFAULT now());

CREATE TABLE search_state(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
  generation integer NOT NULL DEFAULT 0, cursor bigint NOT NULL DEFAULT 0,
  rebuilding boolean NOT NULL DEFAULT true, last_reconcile timestamptz, last_error text NOT NULL DEFAULT '');
INSERT INTO search_state DEFAULT VALUES;
INSERT INTO module_migrations VALUES('search',1);
```

- The `'simple'` configuration is used on purpose. Infrastructure names are not English prose, and stemming `postgres` to `postgr` helps nobody. Prose bodies (descriptions) still match by word.
- `search_docs.tsv` is a generated column, so the indexer cannot forget to set it. Backup snapshots skip `search_*` tables entirely (§5.5), so the snapshot writer never has to deal with a generated column.

### 4.2 `search` v2: saved searches and recents

```sql
CREATE TABLE search_saved(id uuid PRIMARY KEY, owner_id text NOT NULL, name text NOT NULL,
  query text NOT NULL CHECK (length(query) <= 2000), scope text NOT NULL DEFAULT 'all',  -- all | entities | records | logs
  shared_with text[] NOT NULL DEFAULT '{}',        -- 'group:<id>' | 'workspace:<id>' (decision 7)
  pinned boolean NOT NULL DEFAULT false, version integer NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX search_saved_name ON search_saved(owner_id, lower(name));

CREATE TABLE search_recent(user_id text NOT NULL, type text NOT NULL, id text NOT NULL,
  hits integer NOT NULL DEFAULT 1, last_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(user_id, type, id));
-- At most 200 rows per user, trimmed on write. Used only to boost the user's own results.
INSERT INTO module_migrations VALUES('search',2);
```

Saved searches store **query text only**, never results. They are evaluated as the viewer every time (§9.7). `search_saved` is user data and is part of the backup. `search_recent` is derived, so it is skipped.

### 4.3 Indexes added to other modules' tables (each in its owning module's next migration)

| Module (migration) | Index | Why |
|---|---|---|
| `audit` v3 | `CREATE INDEX audit_search ON audit USING gin (to_tsvector('simple', actor||' '||action||' '||resource||' '||outcome||' '||address||' '||COALESCE(details::text,'')))` plus `audit_created_brin ON audit USING brin(created_at)` | Replaces the six-column ILIKE. The index changes no row and no digest. It is built `CONCURRENTLY` on existing installs (§4.5) |
| `alerts` v-next | GIN on `to_tsvector('simple', title||' '||message||' '||resource_name)` | Alert history search |
| `monitoring` v-next | GIN on the `monitoring_alerts` text | |
| `uptime` v-next | GIN on `uptime_incidents.title` and `uptime_incident_updates.body` tsvectors, and trigram on `uptime_monitors.name` | Status-page incidents; monitor lookups (`monitors.go:695`) |
| `servicelogs` v2 (interim, until Observability's store) | `CREATE INDEX service_logs_trgm ON service_logs USING gin (message gin_trgm_ops)` | Makes the existing `ILIKE '%q%'` indexable as is. It is dropped when `service_logs` moves to `obs_logs` |
| `jobs` v-next | `search_blind` rows for jobs (owned by search, keyed `('execution', job id)`) | Sealed output (§3.4) |
| `resources` | none. The `catalog` CTE stays for `/api/resources`, and `/api/search` moves to `search_docs` | |

Every one of these uses only the immutable `to_tsvector(regconfig, text)` and `gin_trgm_ops`, so plain expression indexes work. No triggers are created.

### 4.4 `search` v3: the blind index

```sql
CREATE TABLE search_blind(type text NOT NULL, id text NOT NULL, key_version integer NOT NULL,
  tokens int4[] NOT NULL, at timestamptz NOT NULL, acl_any text[] NOT NULL, acl_all text[] NOT NULL DEFAULT '{}',
  min_role text NOT NULL DEFAULT 'viewer', PRIMARY KEY(type, id));
CREATE INDEX search_blind_tokens ON search_blind USING gin (tokens);
CREATE INDEX search_blind_at ON search_blind (type, at DESC);
INSERT INTO module_migrations VALUES('search',3);
```

When `jobs.RunRetention` deletes jobs, it also deletes their `search_blind` rows in the same batch. The jobs module gains a `Forget(ctx, tx, ids)` hook for this.

### 4.5 Partitioning and retention

- **Logs:** daily range partitions of `obs_logs`, owned by Observability. Retention is 7 days by default and up to 30 days. Partitions are created 2 days ahead and dropped when past retention (and archived, when the archive is on, as `servicelogs.prune` already guards). Search requires only that the store scan newest first.
- **search_docs / search_blind:** not partitioned. They are small or bounded by the source's retention.
- **Audit:** not partitioned in this design. Its hash chain and `seq` make converting it to a partitioned table invasive, and a GIN index plus BRIN is enough below about 50 M rows. Partitioning the audit table waits for the benchmark (decision 3).
- **Building indexes on large existing tables.** Migrations in a transaction cannot run `CREATE INDEX CONCURRENTLY`. So for `audit` and `service_logs`, the migration records "index wanted", and the active Core builds it afterwards with `CREATE INDEX CONCURRENTLY IF NOT EXISTS`, reporting progress on the Search status page. Until the index exists, those searches use the old ILIKE path.

## 5. Indexing pipeline, HA, reindexing, backup and restore

### 5.1 Triggers or async jobs: an application outbox, with ACL changes synchronous

| Option | For | Against |
|---|---|---|
| DB triggers on every source table | Never misses a change | Core's backup snapshot **refuses schemas with triggers it does not create** (`internal/backup`). Triggers spread search logic into other modules' tables. A trigger cannot reach live data (agent container lists) or plugins |
| **App outbox plus an async indexer (chosen)** | It fits the module pattern, and the outbox row is written in the same transaction as the change, so nothing is lost. The indexer is batched and can enrich (resolve names, read inventory) | Lag (target < 2 s p95) |
| Periodic full scans only | Simple | Lag in minutes, wasted work |

Write paths, in each module:

- **Content changes** (a rename, a new description, a container state) call `search.Touch(ctx, tx, type, id)`. It inserts into `search_outbox` in the caller's transaction. The indexer drains the outbox in batches of 500, reads the source through the type's `Load(ctx, ids)`, and upserts `search_docs`.
- **ACL-relevant changes run synchronously in the same transaction**: moving an item to another workspace or folder, restricting a folder, deleting a resource, or changing the server of a route or container. The module calls `search.Sync(ctx, tx, type, id)`, which recomputes `acl_any`/`acl_all`/`min_role` (or deletes the row) before commit. Content may lag; **who may see a document never lags**. Grants themselves are not indexed (§9.1), so granting or revoking access is immediate without any reindex.
- **Inventory types** (containers, workloads) are rewritten from the service-map inventory's change feed (§13.1) instead of one outbox row per container heartbeat.
- **Reconcile.** Every 10 minutes, the indexer compares each type's `(count, max(updated_at))` against its source. On drift, it re-loads that type. This repairs anything a missed `Touch` left behind, and failures are reported on the status page.

### 5.2 HA replicas

- The indexer, the reconcile loop, concurrent index builds and rebuilds run in `leaderWork` (`cmd/server/main.go`), on the **active Core only**, like every other background loop. The outbox and `search_state.cursor` live in Postgres, so a standby that takes over resumes exactly where the old leader stopped. Draining is idempotent: an upsert of the current source state.
- `Touch` and `Sync` run on whichever Core handles the request. Standbys forward requests to the active Core anyway, and both write only to the shared database.
- Queries read the primary. There are no Postgres read replicas today, and none are required. If read replicas are added later, search can safely read from them, because the index is derived and replica lag only delays content. **ACL checks** (§9) still read grants from the primary.

### 5.3 Live tail

- `GET /api/search/tail` is a **Server-Sent Events** stream. It is the first general SSE endpoint, following `routes/stream.go`. It is served by the active Core, where `query.Tail` subscribes to the in-process ingest hub. A standby forwards the request (streaming proxies are already supported for terminals). Rows written by other replicas reach the hub through `NOTIFY obs_logs` (§3.6).
- Limits:
  - 2 tails per user and 32 in total;
  - 200 lines/s per stream, after which lines are sampled with a "skipped N" marker;
  - a 15-minute lifetime, like `/api/ws`.
- **Authorization is re-checked every 30 s, and on every grant change** (a `grants.version` bump). The stream closes with a reason when the caller's scope narrows.
- When VictoriaLogs is the backend, Observability's layer uses its `/select/logsql/tail`, with the scope filter added by Core.

### 5.4 Reindexing

- `search_state.generation` increments when a rebuild is started: on first install, after a restore, after a schema or type change, after a blind-index key rotation, or when an admin clicks **Rebuild index**.
- A rebuild writes rows with the new generation alongside the old rows, type by type, then deletes `generation < new`. Search keeps answering from the old rows during a rebuild, so there are no empty results. While `rebuilding` is set, the palette shows a quiet "Index rebuilding: results may be incomplete" note.
- Estimated time: 70,000 entities in about 30 s. 200,000 jobs for the blind index in about 5–10 minutes (decrypt, tokenize, insert), throttled to stay under 25 % of one CPU. A per-type order puts the cheap entity types first.
- `POST /api/search/rebuild` is admin only and audited. It is not destructive, so it needs no step-up, but it is rate-limited to one an hour.

### 5.5 Backups and restore

- `search_docs`, `search_outbox`, `search_blind`, `search_recent` and `search_state` are **excluded** from Core's snapshot (`internal/backup` gains a list of derived tables, with its tests). This keeps snapshots smaller by the index's size and avoids restoring an index that no longer matches its sources. `search_saved` **is** backed up.
- After a restore, `search_state` is missing or reset, so the next active Core starts a rebuild (§5.4). Until it finishes, search uses the legacy ILIKE paths behind the same API (the fallback in §2.4), so restore never leaves search broken.
- **Expression indexes on audit, alerts and the others** are recreated by the snapshot like any index, in the "constraints and indexes" stage. That adds restore time: about 1–3 minutes for a 10 M-row audit table. DISASTER-RECOVERY.md gains a line about it.
- **The extension.** The snapshot writer emits `CREATE EXTENSION IF NOT EXISTS pg_trgm` before the tables when the source database has it. When the target refuses it, restore continues without trigram indexes and logs the fallback. This also needs an exception in the snapshot's "unknown objects" check for `pg_trgm`'s functions and operator classes, which belong to the extension, not to the public schema.
- **Logs** follow Observability's decision. The recommendation is that `obs_logs` partitions are excluded from Core's snapshot by default, because the S3 log archive is their backup.

## 6. Query language

One grammar is used everywhere: the palette (where free text is the norm), the search page, saved searches, and the Logs tab (where it compiles to a LogQL subset).

### 6.1 Syntax

```
query    := or
or       := and ( "OR" and )*
and      := unary ( ["AND"] unary )*          -- juxtaposition means AND
unary    := ("NOT" | "-") unary | primary
primary  := "(" or ")" | field ":" value | value
value    := word | word"*" | "\"phrase\"" | range | compare | "/regex/"     -- regex: logs and keyword fields only
range    := "[" bound " TO " bound "]" | bound ".." bound
compare  := (">" | ">=" | "<" | "<=") bound
bound    := number | duration | date | "now" | "*"
duration := -?\d+(s|m|h|d|w)                  -- relative to now: at:>-15m
```

Examples:

| Query | Means |
|---|---|
| `nginx` | Any type: name prefix, trigram similarity, or a word in keywords or body |
| `type:container state:exited server:web-01` | Exited containers on a server called web-01 |
| `type:certificate expires:<14d` | Certificates expiring within 14 days |
| `tag:prod -type:stack (postgres OR mysql)` | Prod-tagged resources other than stacks, mentioning either word |
| `in:audit actor:alice action:stack.* at:>-24h outcome:failure` | Alice's failed stack operations in the last day |
| `in:logs server:db-* level:error "connection refused" at:2026-10-20..2026-10-22` | An error-log phrase over a date range |
| `in:logs source:agent /timeout after \d+s/` | Agent logs matching an RE2 regex |
| `in:executions "exit status 137" state:failed` | Failed runs whose output contains the phrase |

### 6.2 Fields

The fields `type:`, `in:` (entities, audit, alerts, incidents, executions or logs), `tag:`, `server:`, `workspace:`, `at:`, `level:`/`severity:`, `source:`, `state:`, `name:`, `is:` (`is:mine`, `is:pinned`) and `has:` (`has:link`, `has:description`) are common. Each type adds its own fields from the registry, for example `image:`, `port:`, `domain:`, `expires:`, `actor:` and `action:`.

- **Unknown fields** are an error with a suggestion ("Unknown field `sever:`. Did you mean `server:`?"). They never silently become text.
- **Fields that name other resources** (`server:`, `workspace:`, `stack:`) resolve in two steps. The value is resolved to ids **within the caller's scope**, then those ids filter the results. A `server:` value naming a server the caller cannot see therefore resolves to nothing, and the response is the same as for a name that does not exist (§9.4).

### 6.3 Compilation and limits

- The query is parsed into an AST (`internal/search/query`), validated against the registry, and compiled to SQL with **parameters only**. There is never string interpolation. Field names map to registry-declared columns or JSON paths, never to user text.
  - Text terms become `lower(name) % $n` / `LIKE $n||'%'` (trigram), `tsv @@ websearch_to_tsquery('simple', $n)`, or `keywords @> ARRAY[$n]`. The results are combined into a rank (§6.4).
  - In the Logs tab, the AST compiles to a LogQL subset for Observability's engine: labels become a selector, text becomes `|= "…"` / `|~ "…"`, and `NOT` becomes `!=` / `!~`.
- Limits:
  - 2,000 characters;
  - 32 clauses;
  - nesting depth 6;
  - regex: RE2 only, 256 characters, and only with a label or time filter for logs;
  - leading wildcards (`*nginx`) are refused for entities (trigram already gives infix matching) and allowed for logs.
- **Errors carry a position** (`{"error":"…","at":17}`) so the UI can underline the bad part.

### 6.4 Ranking (entities)

```
score = 8·exact_name + 4·name_prefix + 3·similarity(lower(name), q) + 2·keyword_hit
        + ts_rank_cd(tsv, query, 32) + 1.5·recent_for_user(type,id) + type_weight(type)
```

- `recent_for_user` decays over 14 days from `search_recent`.
- `type_weight` favours servers, stacks and websites slightly over containers, so that "web" lists the server before its 40 containers.
- Ties sort by `lower(name)`.
- Records and logs are sorted by time, newest first, and never by relevance.

## 7. API

All endpoints are in the API catalog (`internal/modules/api/spec.go`) with `user` access. Each handler scopes its own results (§9). None of them is in `listRoutes`, and `GET /api/search` is removed from it (§9.1). The handlers live in `internal/modules/search`.

| Method and path | What it does |
|---|---|
| `GET /api/search` | The **palette** query (kept, new implementation, response shape extended compatibly). `q` is 1–200 characters; one character searches only the user's recents and commands. Optional `kinds`. Returns up to 8 hits per group, with the commands that match. Target < 100 ms |
| `GET /api/search/results` | The full search page for entities. Parameters: `q`, `cursor`, `limit` (≤ 100) and `facets=1`. Returns hits with highlights, plus facet counts **computed after scoping** |
| `GET /api/search/text` | Records, sealed text and logs. Parameters: `q` (must include or imply `in:`), `from`, `to`, `cursor`, `limit` (≤ 500) and `histogram=1`. Returns time-ordered lines or records with `matches` spans, `partial` and `nextCursor` |
| `GET /api/search/tail` | SSE live tail of `in:logs` (and `in:audit`) queries (§5.3) |
| `GET /api/search/types` | The registered types and fields the caller may use, for the query builder and autocomplete |
| `GET /api/search/suggest` | Value suggestions for `field` and `prefix`, scoped, at most 20 |
| `GET /api/search/commands` | The commands the caller may run here, already authorized (§9.6) |
| `GET /api/search/saved` | The caller's saved searches and those shared with them |
| `POST /api/search/saved`, `PUT /api/search/saved/{id}`, `DELETE /api/search/saved/{id}` | Manage the caller's own saved searches (version-checked, 409 on conflict) |
| `POST /api/search/recent` | Record a result the user opened (a fire-and-forget boost) |
| `GET /api/search/status` | Admin: index generation, lag, outbox depth, rebuild progress, pending concurrent index builds, and whether `pg_trgm` is present |
| `POST /api/search/rebuild` | Admin: start a rebuild (§5.4) |

### 7.1 `spec.go` entries

```go
{"GET", "/api/search", "Search everything", "", "SearchResults", "user", 200, "q of 1–200 characters in the search query language (docs/SEARCH.md); optional kinds (comma-separated types). Returns up to 8 matches per type from the caller's scope, ranked, with matching commands. Results never include resources the caller cannot open, and counts and truncation are computed after scoping."},
{"GET", "/api/search/results", "Search resources", "", "SearchPage", "user", 200, "q, cursor, limit (1–100, default 25), facets (1 to include facet counts). Facets and totals count only resources in the caller's scope."},
{"GET", "/api/search/text", "Search logs, executions, audit and alert history", "", "TextSearchPage", "user", 200, "q with in: (logs, executions, audit, alerts, incidents), from and to (RFC 3339 or relative such as -24h), cursor, limit (1–500), histogram. Newest first. Time-boxed: partial is true when the budget ran out, and nextCursor continues the scan."},
{"GET", "/api/search/tail", "Follow matching log lines", "", "", "user", 200, "Server-Sent Events stream of lines matching q (in:logs or in:audit). At most 2 per user, 200 lines/s, 15 minutes. Permissions are re-checked every 30 seconds; the stream ends with a reason when they no longer cover the query."},
{"GET", "/api/search/types", "List searchable types and fields", "", "SearchTypes", "user", 200, "Only types the caller may search."},
{"GET", "/api/search/suggest", "Suggest field values", "", "SearchSuggestions", "user", 200, "field and prefix; up to 20 values from the caller's scope."},
{"GET", "/api/search/commands", "List commands", "", "SearchCommands", "user", 200, "Commands the caller is authorized to run, for the command palette. Running one calls its own endpoint, with its own checks and step-up."},
{"GET", "/api/search/saved", "List saved searches", "", "SavedSearchList", "user", 200, "The caller's saved searches and those shared with them. Results are always evaluated as the viewer."},
{"POST", "/api/search/saved", "Save a search", "SavedSearchInput", "SavedSearch", "user", 201, "name, query, scope, shared_with (groups or workspaces the caller belongs to)."},
{"PUT", "/api/search/saved/{id}", "Update a saved search", "SavedSearchInput", "SavedSearch", "user", 200, "Owner only. version must match (409 otherwise)."},
{"DELETE", "/api/search/saved/{id}", "Delete a saved search", "", "", "user", 204, "Owner only."},
{"POST", "/api/search/recent", "Record an opened result", "SearchRecentInput", "", "user", 204, "type and id of a result the caller opened; used only to rank the caller's own results."},
{"GET", "/api/search/status", "Search index status", "", "SearchStatus", "admin", 200, "Generation, lag, outbox depth, rebuild progress, index builds, pg_trgm availability."},
{"POST", "/api/search/rebuild", "Rebuild the search index", "", "SearchStatus", "admin", 202, "Rebuilds every type in the background; search keeps answering from the current index. At most once an hour."},
```

Per-path query parameters are added in `Specification()` as for other routes. New schemas (`SearchResults`, `SearchPage`, `TextSearchPage`, `SearchTypes`, `SearchSuggestions`, `SearchCommands`, `SavedSearch`, `SavedSearchInput`, `SavedSearchList`, `SearchRecentInput`, `SearchStatus`) are registered in `schemas()`, and `docs/openapi.json` and the generated clients are refreshed (`TestContractReferencesAndExport`, `TestClientsFresh`). `/api/ws`'s `resourcePath` keeps `/api/search` for compatibility.

### 7.2 Shapes (abridged)

```jsonc
// GET /api/search?q=web
{ "groups": [
    { "type": "server", "label": "Servers", "hits": [
        { "type":"server","id":"…","name":"web-01","link":"#servers/…",
          "context":[{"type":"group","name":"Production"}],     // only refs the caller can see (§9.4)
          "detail":"10.0.0.5","highlight":[[0,3]] } ],
      "more": true } ],                                          // more is computed in scope
  "commands": [ { "id":"server.restart-agent","title":"Restart agent on web-01","target":{"type":"server","id":"…"},"confirm":"step-up" } ],
  "rebuilding": false }

// GET /api/search/text?q=in:logs level:error "refused"&from=-24h
{ "items":[{"at":"…","source":"agent","server":{"id":"…","name":"db-02"},"level":"error",
            "line":"dial tcp 10.0.0.9:5432: connect: connection refused","matches":[[31,49]],"link":"#observe/explore?…"}],
  "histogram":{"step":"15m","counts":[…]}, "partial": false, "nextCursor": "…" }
```

Cursors are opaque and signed (`vault.Derive("search-cursor")` HMAC). They carry the last `(at, id)` and the query hash, so a cursor cannot be replayed with a different query to probe beyond the scope.

## 8. UI

The UI follows the Graphite contract (`docs/design/graphite-evolution`): visible focus, no meaning carried by colour alone, a keyboard path for everything, and support for reduced motion.

### 8.1 Command palette (replaces the dropdown in `GlobalSearch.tsx`)

- **Opening.** Ctrl/Cmd+K, or `/` when focus is not in a text field. It opens a centred modal (`role="dialog"`, a `combobox` with a `listbox` for the results), keeping the header box as the click target. Esc closes it.
- **Empty state.** Recent items (from `search_recent`), pinned saved searches, and "Jump to…" suggestions for the current page.
- **Typing.** Static pages, settings and docs match instantly on the client. The server request (`GET /api/search`) is debounced by 120 ms and the previous request is aborted. Results are grouped by type with the type's icon; the group order follows the ranking, and each group has a "more in Search" row.
- **Prefixes change the mode:**
  - `>` searches commands only;
  - `#` searches pages and settings;
  - `?` searches docs;
  - `@` searches people and groups;
  - anything containing `field:` is passed straight through as a structured query.
- **Keys:**
  - ↑/↓ move between results; Enter opens one;
  - **Ctrl+Enter** opens the full search page with this query;
  - Tab on a result shows its actions (Open, Copy ID, Open logs, Open in Service map, and the commands for it).
- **Notes** appear when the index is rebuilding, and "Showing results you have access to" appears on hover of the info icon. There is never a hidden-results count.

### 8.2 Commands

Commands live in a registry (`web/src/lib/commands.ts` for the client-only ones, and `/api/search/commands` for the server-checked ones). Each command has an id, a title, a target type, the API operation it calls (`method`, `path`) and a `confirm` value (`none`, `confirm`, or `step-up` for destructive operations).

- **Global commands:** "Go to Settings → Audit", "New stack", "Add server", "Toggle theme", "Sign out".
- **Contextual commands,** when a result is selected: "Restart container", "Redeploy stack", "Run Action…", "Open terminal", "Silence monitor 1 h".
- **Running a command** calls its normal endpoint, so step-up auth, approvals and audit all happen exactly as from the page. The palette shows the step-up prompt in place.

### 8.3 Search page (`#search?q=…`)

- **Layout:**
  - **Query bar** with syntax highlighting, autocomplete for fields and values (`/types`, `/suggest`), and error underlining at the reported position;
  - **Left rail** with facets (type, server, tag, state, workspace) whose counts come from the scoped set; clicking a facet edits the query text, so the query is always the source of truth;
  - **Results**, as rows with an icon, the name with highlights, the visible context, a detail line and quick actions;
  - **Tabs:** *Resources* · *Logs* · *Executions* · *Audit* · *Alerts & incidents*. A tab sets `in:`.
- **Saved searches** are a dropdown with save, rename, share (with people, groups and workspaces the caller belongs to), pin to the palette, and "Use as dashboard widget" (§13.4).
- **The URL holds the whole state,** so a link reproduces the search for anyone. They see their own scope's results.

### 8.4 Static index

`npm run build` generates `search-static.json` from:

- the page registry (`web/src/lib/workspaces.ts`);
- settings sections, each with keywords (for example "SMTP", "mail" and "SSO" for Settings → Authentication);
- `docs/*.md` H1–H3 headings, with deep links into the in-app docs viewer, which the web build bundles from `docs/*.md` (decision 6).

### 8.5 Logs tab, a light log explorer

The Logs tab is the light, search-first view. Observability's Explore is the power tool.

- **Header:** the time range picker shared with the dashboard workspace (relative and absolute), source and server pickers, and a level filter.
- **Histogram** of matches over time, from `count_over_time` on the scoped set. Dragging on it zooms the time range.
- **Lines** in a virtualized list (Grid), with monospace text, match highlights from `matches`, level shown by both icon and word, and the server name only where visible. Expanding a line shows **±20 lines of context** from the same stream.
- **Live** toggles the SSE tail. A "Paused: N new lines" bar appears when the user scrolls up, and "Skipped N" markers appear under sampling.
- **Partial results:** "Showing the newest matches; the search stopped after 3 s." with a **Search older** button that follows `nextCursor`.
- **Open in Explore** carries the compiled LogQL (`#observe/explore?ds=wmi-logs&q=…&from=&to=`).
- The Executions tab reuses `jobs/LogView.tsx` for the expanded output view.

## 9. Authorization

This section is the critical one. It follows the audit's model: `serveAs`, resource mode through `Reach`, workspace roles through `ItemLevel`, sealing, step-up, and redaction.

### 9.1 Principles

1. **The search handlers run as the caller, never raised.** `GET /api/search` is removed from `listRoutes`, so `authorize` never wraps it in `serveAs` with a list filter. That filter buffers and post-filters the response, which gets truncation and counts wrong. Search endpoints are listed in the catalog as `user`, so they are not refused in resource mode. To be safe, handlers read the **real** role through `workspaces.Caller(ctx)` (`platform.DelegationFrom`), never `CurrentUser(r).Role`. A test asserts that a delegated context never widens search.
2. **The scope is computed at query time from live grants.** It is never stored per user in the index. The index stores only **ACL keys** that describe what a document needs (`acl_any`, `acl_all` and `min_role`). Revoking a grant takes effect on the next query, with no reindex.
3. **Filter before you rank, count or limit.** Every SQL statement over `search_docs`, `search_blind`, record tables and logs includes the scope predicate. Facets, `more`, totals, histograms, suggestions and `unreachable` are all computed on the scoped set.
4. **Defence in depth.** After SQL returns the page (≤ 100 rows), each hit is re-checked in Go against `Reach` and `ItemLevel` through the type's `Visible(ctx, caller, ids)`. A mismatch drops the hit, **logs a `search.acl_mismatch` warning with the type and id only** (no name), and marks the document for a synchronous re-sync. The "more" flag is not recomputed, but a mismatch should be impossible and is alarmed in tests.

### 9.2 ACL keys and the scope predicate

A document carries keys in the existing permission vocabulary:

| Key | Meaning | Caller reaches it when |
|---|---|---|
| `server/<id>`, `stack/<id>`, `uptime-monitor/<id>`, `backup-policy/<id>`, `repository/<id>`, … | A resource-mode permission kind | `Reach("server", id)` at `read` (the existing `Reaching(r,"read")`) |
| `ws/<workspace id>` | Workspace membership | The caller is a member (role ≥ viewer), or an instance admin |
| `wsf/<folder id>` | A restricted folder | `ItemLevel` on the folder ≥ 1 |
| `item/<kind>/<id>` | An item-level `workspace_permissions` grant | Grant ≥ read |
| `role/admin`, `right/<name>` | Admin-only types, or ones gated by a right (audit, identity) | Real role, or the held right |
| `site/<id>` | Website access rules | The `Sites` rule |
| `public` | Everyone signed in (for example a user's own `user/<self>` document) | Always |

**Building the scope.** For each request, Search computes the caller's **reachable key set** once:

- **Admins:** `NULL`, which means unrestricted.
- **Roles mode, non-admin:** the role-allowed kinds plus workspace keys.
- **Resource mode:** the grant expansion. A server grant yields `server/<id>`, and so on. **Transparent** mode lists kinds, not ids.

The set is cached per `(user, grants.version, workspace-membership.version)` for 30 s. It is typically 10–1,000 keys. The predicate is:

```sql
($scope::text[] IS NULL OR (d.acl_any && $scope AND d.acl_all <@ $scope))
AND role_rank(d.min_role) <= $caller_rank
```

`&&` uses the GIN index on `acl_any`. For large scopes (more than 5,000 keys, a big resource-mode estate), the planner already prefers the text index and then filters, which is fine at 70,000 documents.

**Workspace items: matching `ItemLevel` exactly.** An item visible through "member of the workspace and not in a restricted folder" gets `acl_any = {ws/<w>, item/<kind>/<id>}`. An item in a restricted folder gets `acl_any = {wsf/<f>, item/<kind>/<id>}`, with no `ws/` key. The scope builder adds `wsf/<f>` for folder owners and for workspace admins and developers (as `ItemLevel` does). The `ItemLevel` test table (§12.2) is run against both and must agree on every row.

**Multi-resource documents.** A status-page incident needs write on every page and execute on every monitor. It gets `acl_all = {status-page/<p1>:write, uptime-monitor/<m1>:execute, …}`, and the scope builder emits level-suffixed keys for those kinds. Execution records use the job's resource plus the role rules of `GET /api/jobs`.

### 9.3 Records, sealed text and logs

| Corpus | Scope predicate |
|---|---|
| Audit | `GET /api/audit`'s rule: admin, or the audit-read right under separation of duties. If the caller has neither, `in:audit` is an **unknown source** error, the same as for a mistyped source, so the error does not reveal that audit search exists for others. `details` are already redacted at write (sec-06) |
| Alerts | The alert's `environment_id`/`resource_kind`/`resource_id` mapped to keys, matching the resource-mode fix for `/api/alerts`. Core alerts get `public` |
| Executions | `search_blind.acl_*`, copied from the job's `resource`. The decrypt-and-verify step runs only on rows that already passed the predicate, so **sealed content is never decrypted for a caller who cannot read the job** |
| Logs | Passed to `query.Logs(ctx, reach, …)` as server (`wmi_environment`) and workspace (`wmi_tenant`) keys. `source=core` lines need `role/admin`. Observability turns the scope into the store predicate (§3.6), so lines are never post-filtered |

### 9.4 Names that leak through context and references

A result's context ("on web-01", "in Production") names **another** resource. The index stores `refs` (keys), not names. At render, refs are resolved to names **only for keys in the caller's scope**, and are otherwise dropped. A stack visible through a stack grant, on a server the caller cannot see, shows no server name.

The same rule applies:

- to field filters (`server:web-01` resolves within the scope, §6.2);
- to suggestions;
- to facet values;
- to the "unreachable" note, which is gone entirely now that containers come from the inventory.

> Note: today's `catalog` CTE returns the environment's name as a stack's `context` while it scopes only on the stack. A stack grant is **not** meant to imply reading its server (decision 9), so that is a leak today. A separate security merge request fixes it in the existing endpoint. Search's `refs` rendering is leak-free on its own, whatever that fix does.

### 9.5 What never enters the index

- Sealed fields: secrets, scripts, flow definitions, job output and payloads. Sealed content goes only into the blind index (§3.4).
- Masked values, environment variables, connection strings, header values, tokens and webhook URLs with their query strings.
- Settings **values**. Settings pages are indexed by title and keywords only.

Each type's `Doc(...)` builder takes a typed struct whose fields are listed in the registry. A unit test reflects over every registered type and fails if a field tagged `secret` or `sealed`, or matching the audit redaction patterns, can reach `name`, `keywords` or `body`. The indexer also runs the audit's redactor over `body` as a last line of defence.

### 9.6 Commands

`GET /api/search/commands` asks the auth module's new `Can(ctx, user, method, path, target) bool`. It runs the same `authorize` steps without serving the request, and it includes resource-mode permits and workspace roles. Only commands the caller may run are returned. Running a command calls the real endpoint, so the server checks again, step-up applies to destructive operations, and approvals apply to new servers. A command list never reveals target names outside the scope, because commands are built from scoped results.

### 9.7 Saved searches

- Saved searches store query text. Results are always computed **as the viewer**: sharing never lends the owner's access, as with dashboards.
- Sharing is limited to **groups and workspaces** the owner belongs to: no individual users, no "everyone" (decision 7). The share list shows names only to people who could already see them.
- A query's text can still contain a name, for example `server:secret-box`. The share dialog warns: "People you share with see this query's text." The query is shown, but `server:secret-box` resolves to nothing for viewers outside the scope.

### 9.8 Abuse, auditing and side channels

- **Rate limit.** 10 requests/s per user on the palette (burst 20) and 2/s on text search, with the existing limiter and a 429 when exceeded. Each query has a 3 s statement timeout (`SET LOCAL statement_timeout`).
- **Audit.** Search requests are audited like other reads (`record_reads`), but the `q` parameter passes through the audit redactor, so pasted tokens are masked. Admins can turn query-text recording off (`search.audit_query_text`, default on, redacted).
- **Timing.** Scoped and unscoped queries for a name differ in cost by at most index noise, because the scope is in the same SQL statement. The rate limit and the statement timeout are the whole defence against timing probes, and there is no padding (decision 8).
- **SSRF.** Search makes no outbound calls. Plugin live providers (§10.3) run in the plugin sandbox, under its network policy and `internal/probe/guard.go`.

## 10. Plugins

### 10.1 Declaring searchable types (manifest)

```jsonc
"contributes": {
  "search": [{
    "type": "peer",                          // becomes "plugin:<id>:peer"
    "label": "NetBird peers", "icon": "network",
    "fields": [{"name":"ip","kind":"keyword"},{"name":"os","kind":"enum","facet":true},{"name":"online","kind":"enum","facet":true}],
    "access": {"kind":"server","from":"serverId"},     // or {"admin":true} (the default), or {"kind":"connection","from":"connectionId"}
    "link": "#plugins/<id>/peers/{id}",
    "mode": "indexed"                        // or "live" (§10.3)
  }]
}
```

- `access` can only name **existing Core permission kinds**: server, stack, connection resource, or workspace item. A plugin cannot invent an ACL or mark documents public. Without `access`, documents are admin-only.
- The manifest is validated at install (catalog integrity, sec-10), and the plugin API gains `search` in the contribution kinds (`contributions.go`, `pluginkit.Contributes`).

### 10.2 Indexed mode: the host API

- **Calls:** background handlers call `wmi.search.upsert([{id, name, keywords, body, fields, serverId}])` and `wmi.search.remove(ids)` through the host API.
- **Limits:**
  - 500 documents per call;
  - 50,000 documents per plugin;
  - 2 KiB of body per document.
- **Validation:** the host validates fields against the manifest and maps `access.from` to an ACL key. It rejects a `serverId` that does not exist, or that the plugin's connection is not bound to.
- **Storage:** documents are stored in `search_docs` with `source='plugin:<id>'`.
- **Lifecycle:** uninstalling the plugin deletes them; disabling it hides them by the predicate `source NOT IN $disabled`; upgrading it with a changed type schema triggers a per-plugin rebuild.

### 10.3 Live mode

For data the plugin cannot copy, a `search(query)` handler is called with a 300 ms budget and `limit` 8. It runs only for admins, or for callers with the declared `access` kind, and only when the plugin is enabled. Results are shown in the palette under the plugin's group, marked "live". They never appear in facets or the search page totals. A plugin that keeps timing out is skipped for 5 minutes.

### 10.4 Plugin assets and pages

Manifest pages, tabs and sections are indexed automatically as `plugin-page` documents (titles only), with the page's own access. Plugin table rows remain the plugin's own UI (`"search":"server"`), and nothing about them changes.

## 11. Phases and merge requests

Each MR is shippable behind `search.engine` (`legacy` or `indexed`, default `legacy` until phase B is merged), so main is never broken.

| Phase | MR | Contents | Depends on |
|---|---|---|---|
| **A: Foundation** | A1 | The `search` module skeleton, migrations v1 (`pg_trgm` with fallback), `search_state`, and the backup exclusion list plus extension handling in `internal/backup`, with tests | — |
| | A2 | The `internal/search/query` parser and compiler, with golden SQL tests and fuzzing | — |
| | A3 | The scope builder (§9.2), the auth module's `Can`, and the `Caller` rule; the authorization oracle tests (§12.2) | A1 |
| | A4 | Registry, outbox, `Touch`/`Sync`, indexer and reconcile on the leader, and the ported catalog types (environments … webhooks) plus websites, monitors, routes, certificates, backups, users and workspaces | A1–A3 |
| | A5 | `GET /api/search` on the index behind the flag; `/api/search` removed from `listRoutes`; `refs` context; the benchmark harness | A4 |
| **B: Palette** | B1 | The palette modal replacing the dropdown, keyboard and a11y, recents, and `search-static.json` (pages, settings, docs) | A5 |
| | B2 | Commands: the registry, `/api/search/commands`, and contextual commands with step-up | B1, A3 |
| | B3 | Flip the default to `indexed`; remove the live container fan-out (inventory types from §13.1, or the agent's last list) | B1 |
| **C: Search page** | C1 | `/api/search/results`, facets, `/types`, `/suggest`, the search page | B3 |
| | C2 | Saved searches (v2), sharing, and pinning to the palette | C1 |
| **D: Records and sealed text** | D1 | Expression GIN indexes on audit (concurrent build), alerts, monitoring alerts and status-page incidents; `/api/search/text` for records; the Audit and Alerts tabs | A2, A3 |
| | D2 | The blind index (v3) for executions and workspace content; `jobs/history.go` and `workspaces/search.go` moved onto it; the Executions tab | D1 |
| | D3 | `service_logs` trigram index (interim) and the Logs tab over `service_logs` plus live container logs | D1 |
| **E: Logs via the query layer** | E1 | The Search log provider on `internal/telemetry/query`, histogram, context lines and the Open in Explore link | Observability's log store and query phases |
| | E2 | `/api/search/tail` SSE and Live in the Logs tab | E1, Observability's `query.Tail` |
| **F: Plugins and siblings** | F1 | The `search` contribution, the host API, live mode and plugin-page indexing (plugin API version bump) | A4 |
| | F2 | Incident types, service-map inventory types and compliance findings as search types (§13) | Those designs' phases |

User docs: `docs/SEARCH.md` (query language, palette, permissions) arrives with B1 and grows each phase. `docs/HIGH-AVAILABILITY.md` and `docs/DISASTER-RECOVERY.md` get notes in A1 and A4.

## 12. Test plan

### 12.1 Unit tests

- **Parser:**
  - a table of valid and invalid queries, with error positions;
  - `go test -fuzz` on the parser and compiler, asserting no panic and that every user value reaches SQL as a parameter (a compiled statement contains no user bytes);
  - golden SQL per type and field.
- **Ranking:** a fixed corpus with expected order, for example `web` puts the server before its containers, and an exact name is first.
- **Blind index:**
  - tokenizer cases (IPs, image tags, paths, Unicode);
  - collisions removed by verification;
  - key rotation, with a rebuild that drops the old `key_version`.
- **The field allowlist reflection test** (§9.5).

### 12.2 Authorization tests (the gate for every phase)

- **The oracle.** For each corpus, an oracle computes the visible set the slow way: for every candidate document, the existing per-item check (`Reach`, `ItemLevel`, `Sites`, the `/api/jobs` rules and the `/api/alerts` rules). The matrix is:
  - mode: roles, resources or transparent;
  - role: viewer, operator, developer or admin;
  - workspace membership: none, viewer or developer;
  - folders: restricted and owned;
  - grants at item level, server level and expired;
  - separation of duties: on or off;
  - delegated contexts (`serveAs` raised).

  The test asserts that **every search endpoint returns exactly the oracle's set**. That covers hits, `more`, totals, facet values and counts, suggestions, commands, saved-search evaluation, the histogram and tail.
- **The canary test.** Resources that the test user must not see are created with unique canary names (`cnry-<random>`) in every type, every context reference and every facet value. A run issues about 500 generated queries, including field filters naming the canaries, prefixes of them, regexes and saved searches shared by an admin. It then asserts **the canary bytes never appear in any response body, header, error or SSE frame**.
- **Freshness.** A grant is revoked and the next query no longer shows the item, with no reindex. An item is moved to a restricted folder, and the same transaction makes it invisible (the `Sync` path).
- **Delegation.** A request raised by a workspace role (`serveAs`) gets no wider search than the caller's real role.
- **Property test.** Random grant sets and random documents (1,000 iterations) must agree with the oracle.

### 12.3 Pipeline, HA and backup tests

- **Outbox.** The outbox is drained after commit, and a rolled-back transaction leaves no outbox row. Reconcile repairs a deliberately skipped `Touch`.
- **HA.** Two Cores share one database (the existing HA test harness). The leader is killed mid-batch, and the standby takes over and finishes with no loss and no duplicates. A query on the standby is forwarded and returns the same results.
- **Backup.** The snapshot excludes `search_*` except `search_saved`. A restore into an empty database triggers a rebuild, search answers through the fallback during it, and the results match after it. Restore into a database without `pg_trgm` succeeds and falls back.
- **Concurrent index builds** on a 1 M-row audit table while writes continue.

### 12.4 API and UI tests

- `spec_test.go` covers the new routes, `docs/openapi.json` and the clients.
- Web unit tests cover the palette keyboard model, prefixes, the abort-on-type behaviour, and highlight rendering from spans.
- Browser tests (the websites suite's harness) cover:
  - Ctrl+K → type → Enter opens a server;
  - Ctrl+Enter opens the search page;
  - a facet click edits the query;
  - a saved search round-trips;
  - Live tail shows a new line within 2 s;
  - axe has no violations on the palette and the search page.

### 12.5 Performance tests

A benchmark harness (`cmd/searchbench`) seeds a Postgres 18 under `G:\wmi-tmp\search-bench` in development, and a CI-sized variant at a tenth of the scale. It seeds:

- 500 servers and 25,000 containers, and the rest of the entities from §2.1;
- 10 M audit rows;
- 200,000 jobs with 64 KiB of output;
- 50 M log lines over 30 daily partitions, with a realistic vocabulary (Zipf).

Assertions, on a 4 vCPU / 8 GiB machine:

| Operation | Target |
|---|---|
| Palette (`/api/search`), p95, warm | < 100 ms |
| Search page with facets, p95 | < 200 ms |
| Audit, selective term, 30 days, p95 | < 300 ms |
| Executions, top 50, p95 | < 400 ms |
| Logs, 24 h, p95 | < 1 s |
| Logs, 30 d, selective term, p95 | < 3 s; common terms partial within 3 s |
| Indexing lag, p95 | < 2 s |
| Tail latency | < 2 s |
| Entity rebuild | < 30 s |

The results go into this document's §2.3 table, replacing the estimates, before phase E starts. Any target missed by more than 2× reopens the engine decision for that corpus only.

## 13. Interlocks with sibling designs

The sibling documents are being written at the same time, and these are the agreed or proposed seams.

### 13.1 Service map and inventory (`docs/design/service-map-inventory.md`)

- The inventory owns the stored snapshot of containers, workloads, ports, images and dependencies. Search does **not** query agents live.
- Search registers the `container`, `workload` and `service-node` types, whose `Load` reads the inventory tables. The inventory's change feed (or `search.Touch` on each snapshot diff) drives the indexer.
- The ACL keys come from the inventory's server and cluster ownership.
- Results get an "Open in Service map" action, and the service map's own filter box uses `/api/search/results?q=type:…` instead of inventing a second query syntax.

### 13.2 Incidents and on-call (`docs/design/incidents-oncall.md`)

- Incidents own their tables and visibility rules. Search adds an `incident`/`incident-update` record type with a tsvector GIN index in the Incidents module's migration. Its ACL keys come from the Incidents design's rules (affected services, servers and on-call teams), and status-page incidents use `acl_all`.
- Commands: "Declare incident", "Acknowledge", "Page on-call" (step-up as Incidents defines).
- An incident timeline can embed a saved log search. It stores the query and is evaluated as each viewer, so responders without log access see "Not available to you".

### 13.3 Observability workspace (`docs/design/observability-workspace.md`)

- Observability **owns** the log store and log query layer (§3.6), including VictoriaLogs and logs-as-metrics. Search **owns** the global box, the entity index, ranking, the query language's text form and the Logs tab.
- The shared contract is `query.Logs` and `query.Tail` with a scope argument, match spans and partial results.
- The Search query language compiles to their LogQL subset. Explore's query box accepts LogQL and offers "Search everything" in its header.

### 13.4 Dashboard workspace and compliance

- **Dashboard.** A "Saved search" widget renders a saved search's count or its top N results as the viewer, through the dashboard's batched resolver. It fits rule 1 of the dashboard design.
- **Compliance and drift** (`docs/design/compliance-drift.md`). Findings and drift items register as a `finding` type (record corpus), with the compliance design's ACL. `is:drifted` and `has:finding` become fields on server, stack and container types.

## 14. Decisions

The user answered every review question on 2026-10-22.

1. **No `pg_trgm`.** Fall back to `tsvector` plus ILIKE, with a warning on the Search status page and in the startup log.
2. **Query text in the audit log.** Record it, passed through the audit redactor, with an admin switch (`search.audit_query_text`, on by default).
3. **Audit partitioning.** Wait for the benchmark. Ship GIN plus BRIN plus retention first.
4. **Blind index.** Whole words only in v1, with no prefix search over execution output.
5. **Container and agent log collection.** Errors only (warnings and errors) by default. This is Observability's setting, and the same decision is recorded there.
6. **Docs target.** Doc hits deep-link into the existing in-app docs viewer, which the web build bundles from `docs/*.md`.
7. **Saved-search sharing.** With groups or workspaces only. No individual users and no "everyone".
8. **Timing probes.** The per-user rate limit plus the 3 s statement timeout is enough. No padding.
9. **Stack grant → server read.** Not intended. The existing leak is fixed by its own security merge request in a separate session. Search's `refs` rendering (§9.4) never shows a reference outside the caller's scope, independently of that fix.
