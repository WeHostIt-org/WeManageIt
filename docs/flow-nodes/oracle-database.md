# Oracle Database

Oracle Database runs SQL or a PL/SQL block on an Oracle Database, with values bound as parameters. Rows become items. It works as the [Database](database.md) node's **Execute Query** does, with Core's pure-Go Oracle driver, so no Oracle client needs to be installed.

The database is a Connection Resource of the workspace, of type `oracledb`: host, port, service name, user, password and TLS. Pick it in the node's **Database** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Database (slot `credential`) | Required. An `oracledb` Connection Resource you may use. | none |
| Query (`query`) | Required. One SQL statement or PL/SQL block, never an expression. Mark values with `:1`, `:2` … and give them under **Query parameters**. | none |
| Query parameters (`queryParameters`) | Rows of `{value}`, bound to the placeholders in order. Each value can be an expression, such as `{{ $json.id }}`; an expression can also give the whole list. | none |
| Run the query (`queryMode`) | `once`, with the first item's parameters, or `perItem`. | `once` |
| One transaction (`transaction`) | Run all of the node run's statements in one transaction, rolled back if one fails. Statements that commit by themselves, such as `CREATE TABLE`, still commit. | on |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

Oracle refuses a SQL statement that ends with a semicolon, so the node drops a final `;`. A PL/SQL block (starting with `BEGIN`, `DECLARE` or `CREATE … FUNCTION`, `PROCEDURE`, `PACKAGE`, `TRIGGER` or `TYPE`) keeps it. Values are always bound, never written into the SQL; placeholders bind by position, whatever their names.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

| Query | Items |
|---|---|
| `SELECT` | Each row, one item per row, with the column names Oracle gives (upper case unless quoted). |
| Anything else | `{"affectedRows": n}` for each run of the query. |

Items pair with the input item they came from. Dates and timestamps are written in ISO form and `BLOB` columns as base64 text; other values come as the driver reads them. Values bind as the Database node's do: whole numbers as integers, other numbers as floating point, text, `true`, `false` and `null` as themselves, and objects and lists as JSON text. A query gives at most 10,000 rows, and 16 MiB of rows in all.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it. With **TLS** on, it connects over TCPS with TLS 1.2 or later and checks the server's certificate.
- Core dials the database through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed the host in **Settings → Flows**.
- The resource's password is hidden in the run's records and output, and never reaches items or expressions. The session shows as `WeManageIt Flows` in `V$SESSION`.
- Each node run's use of the resource is audited once, as `credential.use`. A query whose first word is not `SELECT`, or that holds a `;` (such as a PL/SQL block), also writes `flow.node.oracle.executeQuery`, with the statements, the rows changed and whether it ran in one transaction.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a database outside WeManageIt.

## Examples

**A query per item.** **Query** `SELECT order_id, status FROM orders WHERE customer_id = :1 AND status = :2`, **Query parameters** `{{ $json.customer }}` and `OPEN`, **Run the query** `perItem`.

**Call a procedure.** **Query** `BEGIN billing.close_period(:1); END;`, **Query parameters** `{{ $json.period }}`.

---

[Flow Nodes](README.md) · [Database](database.md) · [Flows](../FLOWS.md)
