# DuckDB

DuckDB runs analytical SQL over files, the workspace's storage and its data tables, without a database server of its own. A **DuckDB SQL** Action runs in a container (`duckdb/duckdb:1.5.6` by default) or on a [worker](WORKERS.md) that has `duckdb` on its PATH.

A script that asks for nothing runs in an empty, in-memory DuckDB. Comments at the top, and paths, connect it to the workspace:

```sql
-- @attach data
-- @use time_helpers
CREATE TABLE data.analytics.daily AS
SELECT bucket_day(at) AS day, count(*) AS events
FROM 'storage://events/*.parquet'
GROUP BY 1;
```

| In the script | What it gives |
|---|---|
| `'storage://path'` (or Windmill's `'s3:///path'`) | A file, or a pattern of files, in the [workspace's storage](AUTOMATION-STORAGE.md), to read and to write with `COPY … TO`. |
| `-- @attach data` | The [data tables](AUTOMATION-DATA-TABLES.md) as `data.<schema>.<table>`, to read and write. |
| `-- @attach lake` | The workspace's DuckLake tables as `lake.<table>`. |
| `-- @use name, name` | Macro libraries. |

## Inputs and results

Each input is a variable: `getvariable('region')`. A file input holds the file's storage path, so `read_parquet(getvariable('orders'))` reads it. Other objects and lists arrive as JSON. `COPY (…) TO '/work/result.json' (FORMAT json, ARRAY true)` sets the run's result.

## Macro Libraries

**Automation → Pipelines → Macro Libraries** keeps DuckDB macros that many scripts share. A library is one or more `CREATE MACRO` statements and nothing else. A script that starts with `-- @use time_helpers` can call its macros. Developers edit libraries and everyone in the workspace reads them. A change applies to the next run of every script that uses the library.

## DuckLake

DuckLake keeps tables as Parquet files in the workspace's storage, with their catalog in the data tables database. Each change is a transaction. A workspace admin turns it on under **Automation → Pipelines**, once the workspace has storage and data tables, by choosing the folder and the catalog's schema. The panel lists the tables with their rows, files and size.

[Pipelines](AUTOMATION-PIPELINES.md#duckdb-models) build DuckLake tables by replacing, appending or merging. A script with `-- @attach lake` reads and writes them directly.

## What a script can reach

Core sets up the connections, then locks them. The script can use them but cannot read their passwords, attach other databases, install extensions or change the settings. It reads and writes the workspace's storage, its own input and result, and addresses on the web. Storage goes through Core with the run's own token, so no storage key reaches the container or worker.

- Whoever the run acts as must be an operator, developer or admin of the workspace. A viewer's run is refused.
- Commands of DuckDB's shell (`.read`, `.shell`) are refused in a script that is connected to the workspace.
- The container or worker needs to reach WeManageIt at its public address, and the data tables database.
- DuckDB downloads its `httpfs`, `postgres` and `ducklake` extensions from `extensions.duckdb.org` at the first run. A Docker server keeps them in the volume `wemanageit-duckdb-extensions`, a worker in `/tmp/.duckdb`. Without access to that address, use an image that already has them in `/wmi-duckdb`.

## API

| Method | Path | |
|---|---|---|
| GET, POST | `/api/workspaces/{id}/duckdb-macros` | List, create |
| PUT, DELETE | `/api/workspaces/{id}/duckdb-macros/{library}` | Change, delete |
| GET, PUT, DELETE | `/api/workspaces/{id}/ducklake` | The DuckLake's settings and tables |

## Verification

`TestDuckLake` (internal/server, with `DUCKDB_BIN` set to the folder that holds `duckdb`) runs DuckDB itself with its own extensions on a worker: storage, data tables, macros, the lake, what a script cannot reach, and a pipeline that replaces, appends, merges and backfills DuckLake tables. `TestDuckDBWorkspace` (internal/server) covers macro libraries, DuckLake settings and catalog, a run on a worker with everything connected, and the storage gateway with a run's token. `TestDuckDBModels` and `TestLakeScripts` (internal/modules/pipelines) cover the pipeline's scripts, and `web/tests/dbt-projects.mjs` the page.
