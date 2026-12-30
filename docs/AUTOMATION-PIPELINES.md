# Pipelines

A **pipeline** builds data models into a workspace's [data tables](AUTOMATION-DATA-TABLES.md). Each model is a SQL or DuckDB Action in one folder whose header says which table it builds and how. WeManageIt works out the order from the tables each model reads. It tests each result before publishing it and keeps earlier versions, so you can query or roll back to them. **Automation → Pipelines** shows the graph, each model's freshness, tests and lineage, its versions, the runs and the pipeline's measures.

Pipelines run on the workspace's data tables database (PostgreSQL). Choose that database first.

## Models

A model is a SQL Action (PostgreSQL dialect) in the pipeline's folder. It starts with annotation comments, followed by one `SELECT`:

```sql
-- @model analytics.customer_totals
-- @materialize merge key=customer_id
-- @test unique customer_id
-- @test not_null customer_id, total
-- @test accepted_values region: eu, us
-- @test relationship customer_id -> analytics.customers.id
-- @contract customer_id integer, total numeric
-- @requires orders(customer_id, total)
-- @freshness 1h
SELECT c.id AS customer_id, c.region, sum(o.total) AS total
FROM orders o JOIN customers c ON c.id = o.customer_id
GROUP BY 1, 2
```

| Annotation | Meaning |
|---|---|
| `@model schema.table` | The table it builds. Unqualified names use the first schema of the search path. Required. |
| `@materialize` | `table` (replace, the default), `view`, `append`, `merge key=…` (insert or update by key) or `scd2 key=…` (keep history). |
| `@partition day\|month\|key column` | Build one partition at a time. In the SQL, filter with `{{partition_start}}` and `{{partition_end}}` (or `{{partition}}` for keys). |
| `@test` | Data tests run before publishing: `unique`, `not_null`, `accepted_values column: a, b` and `relationship column -> schema.table.column`. |
| `@contract column type, …` | The columns and types this model promises to publish. |
| `@requires table(columns)` | The columns this model needs from a table it reads (a consumer contract). |
| `@freshness 30m\|1h\|1d` | How old the table may get before it is stale. |
| `@engine duckdb` | Optional, for DuckDB SQL Actions. |
| `@use library, …` | DuckDB [macro libraries](DUCKDB.md#macro-libraries) the model calls. |

SQL Actions in the folder without an `@model` header are ignored. Those whose header or SQL can't be used are listed under **Scripts that are not models**, with the reason.

### DuckDB models

A **DuckDB SQL** Action with the same header is a model too. DuckDB reads the data tables by their usual names, files in the [workspace's storage](AUTOMATION-STORAGE.md) and DuckLake tables, and its result becomes the model's table:

```sql
-- @model analytics.daily_events
-- @materialize append
-- @use time_helpers
-- @test not_null day
SELECT bucket_day(at) AS day, count(*) AS events
FROM 'storage://events/*.parquet'
GROUP BY 1
```

Tests, contracts, versions and rollback work as they do for SQL models. DuckDB models run in a container on a Docker server, not on a worker.

A model named `lake.<table>` builds a [DuckLake](DUCKDB.md#ducklake) table instead, with `table` (replace), `append` or `merge key=…`. It is tested and published in one transaction of the lake, so a failing test leaves the table as it was.

Models with DuckDB and models in PostgreSQL can read each other's tables in one pipeline. A DuckLake table is read by DuckDB models only.

## Order, graph and lineage

A model that reads another model's table runs after it. Tables that no model builds are the pipeline's **sources**. Reads come from the SQL's `FROM` and `JOIN` clauses. The graph shows sources on the left and models in dependency order to the right, each with its materialization, rows and freshness.

**Column Lineage** traces each output column back to the source columns it comes from, read from the select list (`c.region` → `customers.region`; `sum(o.total) AS total` → `orders.total`). Columns built only from expressions without column references show no source.

## Runs

**Run Pipeline** builds every model. **Run With Downstream** (in a model's inspector) builds one model and everything that depends on it. Each model runs in its own transaction:

1. The `SELECT` runs into a staging table.
2. The consumer contracts (`@requires`) of the tables it reads are checked, then its own `@contract`.
3. The data tests run on the staged rows. If any test fails, nothing is published, and the table keeps its previous version.
4. The rows are published according to the materialization.
5. A copy of the table is kept as a new **version**, with its row count and columns.

If a model fails, the models downstream of it are skipped. A pipeline runs one run at a time; while one is running or queued, another is refused. Each run shows its steps, with each step's rows and test results, and the reason the run started.

### Materializations

- **table** replaces the table.
- **view** replaces a view. No versions are kept.
- **append** inserts the rows.
- **merge** inserts new keys and updates existing ones. The table gets a unique index on the key.
- **scd2** keeps each key's history: rows that changed or disappeared get a `valid_to` and `is_current = false`, and new versions are inserted with `valid_from` and `is_current = true`.

### Partitions and backfills

A model with `@partition day created_at` builds one day at a time. A run without partitions builds today's (or this month's, in UTC) partition. Key-partitioned models build only the keys a run names (`partitions` in the API) and are skipped otherwise. **Backfill Partitions** rebuilds a range of days or months, at most 366 at once, with the models downstream. Each partition replaces only its own rows (for `table` models) and is listed with its rows and build time.

## Versions

Each publication keeps the table as a version. The last five are kept. **Versions** lists them with rows, columns and what produced them. **View Rows** queries an old version. **Roll Back** publishes an old version's rows as a new version, so a rollback can itself be rolled back.

## Freshness and automatic runs

A model with `@freshness` is **fresh** while its last successful build is younger than that, and **stale** after. In a pipeline's settings:

- **Refresh models when their freshness lapses** checks every minute and runs the stale models (and those never built) with their downstream models.
- **Run models when a table they read is written through Data tables** runs the models that read a table as soon as a query or Database Studio writes to it.

Automatic runs act as whoever last saved the pipeline. Their access is checked when each run starts, and nothing runs once that person is no longer active.

## Semantic layer

A pipeline can declare canonical **measures** (aggregates) and **dimensions** (columns to group by) over its models, so everyone asks for "revenue by region" the same way:

```json
{
  "measures": [{ "name": "revenue", "model": "analytics.region_totals", "sql": "sum(total)" }],
  "dimensions": [{ "name": "region", "model": "analytics.region_totals", "column": "region" }]
}
```

The **Semantic Layer** panel queries measures by dimensions, in a read-only transaction. The measures and dimensions in one query must be over the same model.

## Who can do what

| | Viewers | Operators | Developers and workspace admins |
|---|---|---|---|
| See pipelines, graph, lineage, runs and versions; query versions and measures | Yes | Yes | Yes |
| Run, run with downstream, backfill | No | Yes | Yes |
| Create, change and delete pipelines; roll back | No | No | Yes |

Item permissions on a pipeline (Folders and sharing) narrow or widen this for one pipeline. Operators run as a delegation of their workspace role, which the worker checks again when the run starts. Pipelines are workspace items: they appear in the workspace catalog, can be moved to folders, and go to the trash when deleted.

## API

| Method | Path | |
|---|---|---|
| GET, POST | `/api/pipelines?workspaceId=` | List, create |
| GET, PUT, DELETE | `/api/pipelines/{id}` | Detail (models, sources, problems, recent runs), change, delete |
| POST | `/api/pipelines/{id}/run` | `{models, downstream, partitions}` |
| POST | `/api/pipelines/{id}/backfill` | `{model, from, to}` |
| GET | `/api/pipelines/{id}/runs/{run}` | A run with its steps |
| GET | `/api/pipelines/{id}/snapshots?model=` | Versions |
| GET | `/api/pipelines/{id}/snapshots/rows?model=&version=` | An old version's rows |
| POST | `/api/pipelines/{id}/rollback` | `{model, version}` |
| POST | `/api/pipelines/{id}/metrics` | `{measures, dimensions}` |

## Limits

- Data tables are PostgreSQL. DuckDB models run on a Docker server that reaches it.
- DuckDB models cannot be views. DuckLake models also cannot be `scd2`, and keep no versions to roll back to.
- Reads and lineage come from the SQL text. Tables reached only through views, functions or dynamic SQL are not seen as dependencies.
- Each statement of a model may take up to the run's timeout.

## Verification

`TestPipelines` (internal/server) runs a pipeline on real PostgreSQL. It covers dependency order; table, merge, SCD2 and day-partitioned models with backfills; failing tests that keep the previous version; contracts; versions and rollback; lineage; measures; runs by an operator, refused for a viewer; and runs started by source changes and freshness. `web/tests/pipelines.mjs` drives the page in a browser. The live check is `PIPELINES-LIVE`.

## Desktop app

The desktop app shows Pipelines as the web does, natively: New Pipeline and Settings, Run Pipeline and following the run, the sources and models in dependency order (as a table, since it has no graph view), the semantic layer's measures, a model's freshness, tests, contract, lineage and partitions with Run with Downstream, Backfill Partitions and Versions (View Rows, Roll Back), and each run's steps.
