# Data tables

Each [automation workspace](WORKSPACES.md) can have **data tables**: a PostgreSQL database for the workspace's own data, such as orders, inventories, audit trails and job state. Runs query it with parameterized SQL, and **Automation → Data Tables** (Database Studio) explores and edits it.

## Choosing the database

A workspace admin chooses one of the workspace's PostgreSQL [connection resources](AUTOMATION-RESOURCES.md) and its **schemas**:

- The credentials stay in the resource: sealed per workspace, rotatable, optionally from a [secret backend](AUTOMATION-RESOURCES.md#external-secret-backends) or signed in with a [cloud identity](AUTOMATION-RESOURCES.md#cloud-database-identities). This is the one place they are managed.
- The schemas are the **search path**, first first. Unqualified table names in queries resolve in these schemas, and Database Studio works within them.
- Queries use the resource as the admin who chose it, and their access is checked each time.

Give the resource a database user that owns only the workspace's schemas: the SQL console and runs can reach anything that user can.

## Who can do what

| | Viewers and operators | Developers and workspace admins | Runs |
|---|---|---|---|
| See the database and each table's history | Yes | Yes | — |
| Browse schemas and rows, edit rows, change schemas, use the SQL console | No | Yes | — |
| Query with `wmi.datatable` | — | — | Runs of operators and above |
| Choose the database | Workspace admins | Workspace admins | — |

## Querying from runs

In TypeScript Actions on Deno:

```ts
await wmi.datatable.exec("INSERT INTO orders(item, qty) VALUES ($1, $2)", "chair", 4);
const rows = await wmi.datatable.query<{ item: string; qty: number }>(
  "SELECT item, qty FROM orders WHERE qty >= $1 ORDER BY item", 4);
```

- `query` returns rows as objects; `exec` returns the number of rows changed.
- Values are always parameters (`$1`, `$2` …), never pasted into the SQL.
- Each call is one statement in its own transaction, with a 30-second timeout and at most 1000 rows.
- Other runtimes call `POST /api/workspaces/$WMI_WORKSPACE_ID/datatables/query` with the run's token and `{ "sql": …, "params": [ … ] }`.
- Flow steps and app backends, which are Actions, query the same way.

## Database Studio

- **Tables**: the workspace's schemas with their tables and views.
- **Data**: a table's rows, 100 at a time in key order. **Add Row** and the edit and delete buttons change one row at a time by its primary key; an update or delete that does not match exactly one row changes nothing. Values are sent as text and converted by PostgreSQL. Tables without a primary key are edited in the SQL console.
- **Structure**: columns with their types, nullability and defaults, and **Add Column**, drop column and **Drop Table**.
- **New Table**: columns, types (from a list), defaults (from a list), nullability and the primary key.
- Every schema change shows its SQL first (**Preview SQL**) and runs only when you choose **Run It**. Names are checked and quoted; nothing typed becomes SQL except in the console.
- **SQL**: a console for any single statement, with parameters as a JSON list.
- **History**: each table's recorded reads and writes.

## Tables as assets

Core counts how often each table is read and written through WeManageIt (Database Studio, the console and runs), and which run or person did so last. Tables are found in each statement's text: `FROM` and `JOIN` are reads, and `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `TRUNCATE`, `CREATE`, `ALTER` and `DROP` are writes. Tables reached through views, functions or dynamic SQL are not seen.

## API

| Route | Does |
|---|---|
| `GET/PUT/DELETE /api/workspaces/{id}/datatables` | The database resource and search path. |
| `POST /api/workspaces/{id}/datatables/query` | One statement with parameters; `readOnly` uses a read-only transaction. |
| `GET /api/workspaces/{id}/datatables/schema` | Schemas, tables, columns and primary keys. |
| `GET/POST/PUT/DELETE /api/workspaces/{id}/datatables/rows` | Browse, insert, update and delete rows. |
| `POST /api/workspaces/{id}/datatables/change` | Schema changes from checked names and offered types; `preview` returns the SQL. |
| `GET /api/workspaces/{id}/datatables/assets` | Each table's reads and writes. |

## Not included yet

- MySQL and other databases as data tables. SQL Actions reach those through [connection resources](AUTOMATION-RESOURCES.md).
- Indexes, constraints other than the primary key, and views from the form; use the console.
- Exporting and importing rows.

## Verification

- `internal/modules/datatables` tests cover which tables a statement reads and writes (comments, literals, quoted names, schemas, deletes) and the schema-change statements (names, offered types and defaults, the workspace's schemas).
- `internal/server` `TestDataTables` uses a real PostgreSQL database. It covers:
  - choosing the database and its schemas, and who may;
  - previewed and applied schema changes;
  - the schema listing with keys;
  - inserting, updating (exactly one row) and browsing rows;
  - parameterized and read-only queries;
  - a Deno run using `wmi.datatable.exec` and `query`;
  - the tables' recorded reads and writes with the run;
  - dropping.
- `web/tests/data-tables.mjs` drives Database Studio against a real PostgreSQL database. It chooses the database, creates a table from the form with its SQL previewed, adds and edits a row, checks the structure, runs a parameterized query in the console, reads the history and checks the phone layout.

## Desktop app

The desktop app shows the Database Studio as the web does: choosing the database, the schema tree, rows (added and edited by primary key), structure, New Table and Add Column with their SQL previewed, the SQL console and the history are native. Dropping a table or column and deleting a row open the browser.
