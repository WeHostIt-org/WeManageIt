# Database backup and restore

Core keeps everything in PostgreSQL: users, environments, stacks, credentials, settings, execution history and the audit log. **Backup & Recovery → Backups → Core Database** takes compressed snapshots of that database, keeps the newest on Core and restores them from the command line. To back up servers' files, volumes and databases, see [Backup policies](BACKUP-POLICIES.md).

## Snapshots

A snapshot is a gzip-compressed SQL script of Core's schema: sequences and tables, every row (as `COPY` blocks), then constraints, indexes and sequence positions. Core writes it itself, without `pg_dump`, so it works with any PostgreSQL server and the same code serves the CLI on any operating system. Because it is plain SQL, `gunzip -c snapshot.sql.gz | psql` also loads it into an empty schema.

- A snapshot is read in one repeatable-read transaction, so it is consistent while Core keeps working.
- The last line records the table and row counts and the Core version. A cut or damaged file is refused before anything changes.
- Only the objects Core creates are covered: tables, sequences, constraints and indexes. If the schema contains views, functions, triggers, custom types, generated columns or row-level security policies other than the tenant policies Core puts back on every start, the backup fails and names the object, rather than leaving it out of the snapshot.
- **Observe's telemetry is not in it.** Metrics, logs and traces stored in PostgreSQL live in their own schema, `<schema>_telemetry` (`public_telemetry` by default), with their own retention, and `pg_trgm` lives in `wmi_ext`. A restored Core creates its telemetry schema again, empty. Add-on engines (VictoriaMetrics and the others) keep their own data; see [Core add-ons](ADDONS.md).
- **Indexes that name an extension's schema are left out**: Search's `*_wmi_trgm` indexes (`pg_trgm`) and the vector stores' `*_wmi_vec` indexes (pgvector). Core builds them again: Search's when it starts, a vector store's on its next search. Flows' vector stores and their chunks are in the snapshot like any other table; embeddings are a plain `real[]` column, so a snapshot restores into a database with or without pgvector ([Retrieval in Flows](FLOWS-RAG.md#snapshots)). Chunk text stays encrypted with `master.key`, like Credentials.
- **[Sample data](SAMPLE-DATA.md) is not in it.** It lives in schemas of its own, `<schema>_sample` and `<schema>_sample_telemetry`, that Core drops when it ends. A `pg_dump` of the whole database that you run yourself takes them too, while they exist.
- Credentials stay encrypted in the snapshot. Reading them on another installation needs `master.key` from Core's data directory (`/data` in the Docker image), or the file `MASTER_KEY_FILE` names. Keep a copy of that file somewhere safe, separate from the snapshots. After [replacing the master key](MASTER-KEY.md), snapshots from before need the old file and later ones the new. [Disaster recovery](DISASTER-RECOVERY.md) lists everything to keep and how to rebuild Core.

Snapshots are stored in `$DATA_DIR/backups` (`/data/backups` in the image), named after their UTC time, such as `wemanageit-20261009-030000.sql.gz`, with a small `.json` file describing each one. A snapshot appears under its final name only once complete.

## Taking backups

- **Back Up Now** on the Core Database tab queues a `database.backup` execution. Progress and the result are saved in **Automation → Executions**.
- **Procedures** have a **Back up the Core database** step (target: *Core database*). Put it before an application backup, or after a deployment.
- **Daily Core database backup**: on its first start with this version, Core creates a Procedure with that step and a Schedule that runs it at 03:00 UTC every day. Existing installations get it too, once an active administrator exists. Edit the Schedule to change the time, or delete it. A deleted default is not created again.
- After every snapshot, the oldest beyond the **retention** count (default 14, 1–365) are deleted. Set it under **Retention** on the same tab (**Save Retention**).

Only one backup runs at a time. Snapshots can be downloaded from the Backups page or deleted there; both are audited.

## Restoring

Restoring replaces every table, so it runs from the command line while Core is stopped. The CLI refuses while a Core server holds the database's execution lock. With Docker Compose:

```sh
docker compose stop app
docker compose run --rm --entrypoint wmi app admin database restore --latest
docker compose start app
```

- Name a snapshot instead of `--latest` to restore an older one: `wmi admin database restore wemanageit-20261008-030000.sql.gz`. A bare name refers to the backup directory; a path works too.
- The command shows the snapshot's date, version and table count, then asks for `yes`. Add `--yes` for scripts.
- The restore runs in one transaction. Any error leaves the database as it was.
- That transaction holds about 18,000 locks, more than PostgreSQL allows by default (`max_locks_per_transaction` 64, times `max_connections`). The PostgreSQL in `compose.yaml`, the Swarm stack and the Kubernetes manifests starts with `max_locks_per_transaction=256`; installations from before that change need it added and PostgreSQL restarted ([upgrade notes](UPGRADES.md#upgrade-notes)). If the restore fails with *out of shared memory*, raise `max_locks_per_transaction` to 256 on the PostgreSQL server (the `db` service's `command` in Compose, or `postgresql.conf`), restart PostgreSQL and run the restore again.
- Stop every Core on the database first, standby ones too. If something else still uses the tables for a moment (a report, a monitoring query), the restore waits for it, and gives way and tries again when the two block each other. If it still ends with *deadlock detected*, nothing changed: stop what uses the database and run it again.
- Restore with the same Core version or a newer one. On startup, Core applies any newer migrations to the restored schema.
- Restoring on another installation: copy the snapshot into its backup directory and `master.key` into its data directory before starting Core.

## From another machine (CLI)

With an administrator API key, the CLI takes and fetches snapshots through Core's API:

```sh
wmi backups create              # queue a snapshot and wait for it
wmi backups list
wmi backups download latest --out wmi.sql.gz
```

With database access (the `DATABASE_URL` variable, or the Compose defaults inside the Core container), it works on the database directly:

```sh
wmi admin database backup [--dir DIR] [--keep N]    # into the backup directory
wmi admin database backup --out file.sql.gz          # or --out - for stdout
wmi admin database restore <file> | --latest [--yes]
wmi admin database copy --to postgres://user:pass@new-host/wemanageit [--yes]
```

`copy` streams a snapshot from the current database into another one, replacing its tables. Use it to move Core to a new PostgreSQL server. It also refuses a destination that a running Core uses.

## API

| Method | Path | Access |
|---|---|---|
| GET | `/api/backups` | admin: snapshots, retention, backup schedules |
| POST | `/api/backups` | admin: queue a snapshot |
| PUT | `/api/backups/settings` | admin: `{retention, version}` |
| GET | `/api/backups/{name}/download` | admin: the gzip file (audited) |
| DELETE | `/api/backups/{name}` | admin (audited) |

## Verification

Go tests check that a snapshot and its restore reproduce the structure, every row and the sequence positions of a test schema. That includes tricky text (tabs, newlines, backslashes, `\.`, Unicode), partial unique indexes, foreign keys with cascades, and replacing existing tables. They also check that truncated, summary-less and foreign files change nothing, and that views are refused. The server tests cover:

- the default Procedure and Schedule
- manual and Procedure snapshots, retention and pruning
- permissions, download validation and audit entries
- remote CLI create, list and download
- restore refused while Core runs, cancelled without confirmation, then reverting later changes
- direct backups with `--keep`
- a copy that a second Core starts on and signs in to

A manual check loaded a snapshot with `psql` into a fresh schema and compared the data, sequence and indexes. Browser checks take, download and delete a snapshot and save retention. Live acceptance is tracked by BACKUP-LIVE.
