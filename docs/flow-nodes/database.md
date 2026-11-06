# Database

Database runs SQL on a PostgreSQL, MySQL, MariaDB or SQL Server database. It can run a query you write, with values bound as parameters, or select, insert, update, upsert and delete rows of a table without writing SQL. Rows become items.

The database is a Connection Resource of the workspace, of type `postgresql`, `mysql` (also for MariaDB) or `mssql`. Pick it in the node's **Database** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Database (slot `credential`) | Required. A `postgresql`, `mysql` or `mssql` Connection Resource you may use. | none |
| Operation (`operation`) | `executeQuery`, `select`, `insert`, `update`, `upsert` or `delete`. | `executeQuery` |
| Query (`query`) | With `executeQuery`: the SQL. It is never an expression: mark values with placeholders and give them under **Query parameters**. | none |
| Query parameters (`queryParameters`) | With `executeQuery`: rows of `{value}`, bound to the placeholders in order. Each value can be an expression, such as `{{ $json.id }}`; an expression can also give the whole list. | none |
| Run the query (`queryMode`) | With `executeQuery`: `once`, with the first item's parameters, or `perItem`. | `once` |
| Schema (`schema`) | For the table operations: the table's schema. Empty uses the connection's default. | none |
| Table (`table`) | For the table operations: the table, or `schema.table`. | none |
| Columns (`columns`) | With `select`: the columns to read. Empty reads every column. | none |
| Conditions (`where`) | With `select` and `delete`: rows of `{column, operator, value}`, all of which must hold. Operators are `equals`, `notEquals`, `gt`, `gte`, `lt`, `lte`, `like`, `notLike`, `isNull` and `isNotNull`. Delete needs at least one. | none |
| Sort (`sort`) | With `select`: `[{field, order}]`, `ascending` or `descending`. | none |
| Limit (`limit`) | With `select`: the most rows for each item, 1 to 10,000. | `100` |
| Values (`dataMode`) | With `insert`, `update` and `upsert`: `autoMap` (every field of the item, each a column), `columns` (the item fields named under **Fields**) or `mapping` (a value for each column under **Column values**). | `autoMap` |
| Fields (`dataColumns`) | With `columns`: the item fields to write, named like their columns. | none |
| Column values (`mapping`) | With `mapping`: rows of `{name, value}`, the column and its value. | none |
| Match on (`matchColumns`) | With `update` and `upsert`: the columns that find the row. | none |
| Insert (`insertMode`) | With `insert`: `perItem` (one statement for each item) or `batch` (up to 100 rows in each statement). | `perItem` |
| One transaction (`transaction`) | Run all of the node run's statements in one transaction, rolled back if one fails. | on |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. On PostgreSQL it is also the server's `statement_timeout`. | `30` |

Placeholders are the database's own:

| Database | Placeholders |
|---|---|
| PostgreSQL | `$1`, `$2`, … |
| MySQL and MariaDB | `?` |
| SQL Server | `@p1`, `@p2`, … |

Values are always bound, never written into the SQL. Table, schema and column names are checked (letters, digits, `_` and `$`, starting with a letter or `_`, up to 128 characters) and quoted for the database: `"name"` on PostgreSQL, `` `name` `` on MySQL and MariaDB, and `[name]` on SQL Server.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

| Operation | Items |
|---|---|
| Execute Query | Each row a query returns, one item per row, across every result set. A statement that changes data gives `{"affectedRows": n}` instead, unless it has `RETURNING` or `OUTPUT`, when its rows become items. |
| Select | Each row, one item per row. |
| Insert, Update, Upsert | `{"affectedRows": n, "row": {…}}` for each item, with the values written. A batch insert gives one `{"affectedRows": n, "rows": n}` for each statement. |
| Delete | `{"affectedRows": n}` for each item. |

Items pair with the input item they came from. Dates are written in ISO form, JSON columns are parsed, and binary columns become base64 text. PostgreSQL `numeric` and SQL Server `decimal` stay text, so no precision is lost.

How values are bound:

- Whole numbers bind as integers, other numbers as floating point.
- Text, `true`, `false` and `null` bind as themselves.
- Objects and lists bind as JSON text.

**Upsert** inserts the row, or updates the row its match columns find:

- PostgreSQL: `INSERT … ON CONFLICT (match columns) DO UPDATE`, or `DO NOTHING` when the item has no columns besides the match columns. The match columns need a unique index or constraint.
- MySQL and MariaDB: `INSERT … ON DUPLICATE KEY UPDATE`. It matches on the table's primary and unique keys, whatever **Match on** says.
- SQL Server: `MERGE … WITH (HOLDLOCK)` on the match columns.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it: by default workspace operators, developers and admins, and anyone it or its folder is shared with to run.
- It connects as the resource says: its TLS mode (`sslmode` on PostgreSQL, `tls` on MySQL and MariaDB, `encrypt` on SQL Server), and AWS IAM or Entra ID sign-in when the resource uses a cloud identity.
- The resource's password, connection string and access tokens are hidden in the run's records and output, and never reach items or expressions.
- Each node run's use of the resource is audited once, as `credential.use`.
- A node run that may change data also writes `flow.node.database.<operation>`, with the table, the number of statements, the rows changed, whether it ran in one transaction, and whether it succeeded. That is every operation but Select, and an Execute Query whose first word (after any leading comments) is not `SELECT`, `SHOW`, `EXPLAIN`, `DESCRIBE`, `DESC`, `VALUES` or `TABLE`, or that holds more than one statement.

## Examples

**A query per item.** On PostgreSQL, **Query** `SELECT id, name FROM customers WHERE region = $1 AND active = $2`, **Query parameters** `{{ $json.region }}` and `{{ true }}`, **Run the query** `perItem`.

**Insert items.** Items `[{"id": 1, "name": "web1"}, {"id": 2, "name": "web2"}]`, **Operation** `insert`, **Table** `servers`, **Values** `autoMap`. Two rows go in, each with `id` and `name`.

**Keep a table in step.** **Operation** `upsert`, **Match on** `id`: rows with a new `id` are inserted, and existing ones updated.

## Limits and Errors

- At most 10,000 rows for each node run, and 16 MiB of rows. Add a limit or conditions for more.
- An item is at most 1 MiB, as for every node.
- The whole node run times out after **Timeout**, at most 300 seconds.
- A query with `{{ }}` in it is refused when the Flow is saved: values go in **Query parameters**.
- Delete without a condition is refused when the Flow is saved, and so are Update and Upsert without **Match on**.
- Update needs a value for each match column and at least one other column. A match column whose value is `null` matches with `IS NULL`.
- Rows are returned as JSON fields; the node does not put files under `binary`. Binary columns come back as base64 text, which [Convert to File](convert-to-file.md) with **Format** `base64` can turn into a file.
- A failing statement fails the node, naming the item when there are several. With **One transaction**, nothing the node run did is kept.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
