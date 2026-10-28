# Pipelines

> **Status:** Built (v1.19.0, the Automation stack !137 merged through !190); the DuckDB, DuckLake and macro-library items (WMI-0881, WMI-0882, WMI-0891) stay open as decided below. User docs: [Pipelines](../../AUTOMATION-PIPELINES.md).

Checklist: WMI-0876–0895. Reference: Windmill [data pipelines](https://www.windmill.dev/docs/core_concepts/data_pipelines) and [assets](https://www.windmill.dev/docs/core_concepts/assets), read 2026-10-21.

## Decisions

- **PostgreSQL, not DuckDB.** Windmill transforms with DuckDB and materializes DuckLake tables. WeManageIt builds into the workspace's data tables database, which already has sealed credentials, a search path and Database Studio. DuckDB would add a native dependency to Core and workers, and a second store for the same data. WMI-0881, WMI-0882 and WMI-0891 (DuckDB, DuckLake and macro libraries) stay open.
- **Models are SQL Actions in a folder.** A pipeline is a folder plus settings, not a new kind of script. Models keep Actions' editor, versions, approvals and permissions, and annotation comments say what each builds (WMI-0876).
- **Dependencies from reads.** A model depends on the models whose tables appear in its `FROM`/`JOIN` (WMI-0877). This uses the same literal- and comment-aware scanner as data tables' asset tracking, so a `JOIN` is never mistaken for an alias.
- **Stage, check, publish in one transaction.** Every model builds into a temporary staging table. Contracts and data tests run on the staged rows, and publishing happens only if all pass (WMI-0887, WMI-0888, WMI-0895). A failure rolls the transaction back, so the old table stays exactly as it was.
- **Versions are table copies.** Each publication copies the table to `<table>__v<N>` and records it after the commit (WMI-0883, WMI-0884). Five are kept. Copies cost storage, but they need no extension and stay queryable with plain SQL. A rollback publishes the old rows as a new version, so history only moves forward.
- **Merge needs a key index.** `merge` creates a unique index on the key when it is missing, so rolled-back or hand-made tables still merge.
- **SCD2 by key** with `valid_from`, `valid_to` and `is_current` columns (WMI-0885).
- **Lineage from the select list.** Qualified references resolve through the query's aliases to source tables (WMI-0886). Expressions without column references have no lineage. This is documented, not guessed.
- **Partitions are parameters.** `{{partition_start}}`/`{{partition_end}}` (or `{{partition}}`) become bind parameters, never text (WMI-0889). Backfills are bounded to 366 partitions (WMI-0890).
- **Automatic runs act as a person.** Auto refresh (WMI-0894) and source-change triggers (WMI-0878) run as whoever last saved the pipeline. As with every other automatic run in WeManageIt, that person's access is checked again when the run starts. A pipeline never runs twice at once.
- **The semantic layer is declared SQL.** Measures are aggregate expressions written by developers and checked for length and `;`. Viewers choose measures and dimensions by name, and they run in a read-only transaction with a row limit (WMI-0892).
- **Freshness is age since the last success** against `@freshness` (WMI-0893).

## Interface

- **Pipeline** picker and a facts panel: models, sources, refresh mode, who automatic runs act as. Primary action **Run pipeline**; **Settings** for editors.
- **Graph**: sources (dashed) and models in columns by depth. Each node shows the materialization, rows and freshness with its icon and words, not colour alone. Selecting a model opens the **inspector**: facts, tests, contract, column lineage, partitions with **Backfill partitions**, **Versions** and **Run with downstream**.
- **Versions** dialog: a table of versions with **View rows** and **Roll back**.
- **Semantic layer**: measures and dimensions as checkboxes, and the result grid shared with Database Studio.
- **Runs** table; each run opens its steps with rows and per-test results.
- Phone width: panels stack and the graph scrolls inside its panel.
