# Data tables and Database Studio

> **Status:** Built (v1.19.0, the Automation stack !137 merged through !190). User docs: [Data tables](../../AUTOMATION-DATA-TABLES.md).

Checklist: WMI-0867–0875. Reference: Windmill [data tables](https://www.windmill.dev/platform/datatables), read 2026-10-21.

## Decisions

- **A resource, not a managed database.** Windmill provisions a PostgreSQL database for each workspace. WeManageIt instead lets a workspace admin choose one of the workspace's PostgreSQL resources. Creating databases and roles needs superuser rights that an installation's database user should not have, and resources already give sealed credentials, rotation, secret backends and cloud identities (WMI-0868).
- **The search path is the workspace's scope.** The configured schemas are sent as the connection's `search_path`, so unqualified names resolve there (WMI-0874). Database Studio's browse, row and schema-change endpoints refuse other schemas. The console and runs reach what the database user may, which is why the docs ask for a database user limited to the workspace's schemas.
- **As whoever chose it.** As with storage, every connection resolves the resource as the admin who chose it, checked each time.
- **Parameters only.** `wmi.datatable.query/exec` and the API take one statement with `$n` parameters. Studio builds DML and DDL from checked names, an allow-list of types and defaults, and parameters. Schema changes are previewed as SQL and run only on confirmation.
- **Bounded.** Each request has a 30-second `statement_timeout`, at most 1000 rows, its own transaction, and an optional read-only mode.
- **Assets from SQL text.** Reads and writes per table are counted from the statement's text (WMI-0875): `FROM`/`JOIN` reads, DML and DDL targets writes, with comments and literals stripped. The limitation, that views, functions and dynamic SQL are invisible, is documented. Reading PostgreSQL's plan would be exact but costs a round trip and does not see DDL.

## Interface

- **Database** facts panel with **Choose a database / Change** for workspace admins.
- **Database Studio** for developers: a table tree beside tabs for Data (grid, add, edit and delete by key, pager), Structure (columns, add and drop column, drop table), SQL (console with JSON parameters) and History (reads and writes). Viewers and operators see the history table only.
- Schema changes open a dialog with **Preview SQL**, then **Run it**.
