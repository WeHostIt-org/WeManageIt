# Design: Moving Core's PostgreSQL to pgvector, Automatically

Status: approved by Kyle and built (2026-11-05), in `internal/pgmaint`. The page mock is [mock.html](mock.html); the built screen keeps its steps and wording on the existing Upgrade Progress card. User documentation: [UPGRADES.md](../../UPGRADES.md#database-updates-before-core-starts).

Kyle's decision: use `pgvector/pgvector`, migrate in place, with no user input, and show progress in the web UI.

## What Changes for an Install

The bundled database moves from `postgres:18-alpine` to `pgvector/pgvector:0.8.6-pg18-bookworm`. Both run PostgreSQL 18, so the data directory opens as it is. Two things differ, and the migration deals with both:

1. **Text ordering (collation).** Alpine's musl orders text by code point; Debian's glibc orders `en_US.utf8` linguistically. Indexes on text built under musl are in the wrong order under glibc. PostgreSQL reports no error, but unique checks and lookups can quietly go wrong. Every index whose order depends on collation must be rebuilt before Core writes anything.
2. **The postgres user ID.** It's 70 on Alpine and 999 on Debian. The official entrypoint, when started as root as in Compose and Swarm, hands the data directory to the new user. The Kubernetes StatefulSet keeps `runAsUser: 70`, which the Debian image supports, so nothing changes owner there.

## Two Parts

### A. Collation Guard (every install)

This runs on every Core start, before any module migration. It works the same wherever PostgreSQL comes from: a swapped image, a hand-edited compose.yaml, a re-applied Kubernetes manifest, or a later revert to Alpine.

- Core reads a fingerprint of the database's collation: the locale provider, `datcollate`, the libc family (`musl` or `glibc`, from `version()`) and `pg_database_collation_actual_version()`.
- It compares the fingerprint with the one stored in `core_collation` (one row: fingerprint, `rebuilt_at`). On a first start, or when no row exists yet, it stores the current fingerprint and does nothing else.
- When they differ, Core enters **maintenance**. It rebuilds the affected indexes one at a time with plain `REINDEX INDEX`, largest last, then runs `ALTER DATABASE … REFRESH COLLATION VERSION` and stores the new fingerprint. Only then does it start normally.
  - Affected indexes are those with a non-C, non-POSIX, non-builtin collation in `pg_index.indcollation`. That covers text keys, `lower(name)` uniques and pg_trgm GIN indexes. Indexes on IDs, numbers and times are skipped, so the large telemetry tables cost only their few text indexes.
  - A plain REINDEX needs free disk roughly the size of the index being rebuilt, never all of them at once.
  - Progress comes from `pg_stat_progress_create_index` (blocks and tuples done) and the bytes of indexes already rebuilt.
- In HA, the Core holding a new advisory lock does the rebuild. The other Cores wait, show the same page, and read progress from `core_collation_progress`.

### B. Image Switch (Compose, Core has the Docker socket)

Core's new version runs this step when all of the following hold:

- Core runs in a container with the Docker socket (`selfupgrade.OwnContainer()`).
- PostgreSQL lacks `vector` in `pg_available_extensions`.
- The database's container is found through the Compose labels: the same `com.docker.compose.project`, service `db`.
- That container's image is `postgres:18-alpine` (or another `postgres:18*` official tag).
- `WMI_HA` is off.

Otherwise, for Swarm, Kubernetes, Helm, the operator, native installs and RDS, the new manifests already name the pgvector image. Applying them is the update, and Part A handles the collation automatically. Bring-your-own PostgreSQL gets docs for installing pgvector.

The steps, all shown on the page:

1. **Check the database.** PostgreSQL version, libc, whether pgvector is missing, and the size of the indexes to rebuild.
2. **Download PostgreSQL with pgvector.** `docker pull pgvector/pgvector:0.8.6-pg18-bookworm` (multi-arch), with byte progress. The database is still running.
3. **Back up the database.** A Core snapshot to `/data/backups`, the same as an in-app upgrade takes. This step is skipped when that upgrade already took a snapshot in the last hour.
4. **Restart the database.** `containers.SwapImage` recreates `db` with the new image and the same config, volumes, network, labels and restart policy, as `selfupgrade` does for Core. Core waits for `pg_isready` (the container's health check), then reconnects. If the database doesn't become healthy, Core puts the Alpine container back (the same `rollback` path) and starts normally without pgvector. Nothing in the data directory has changed except its owner, which the Alpine entrypoint hands back.
5. **Rebuild text indexes** (Part A).
6. **Turn on pgvector.** `CREATE EXTENSION vector WITH SCHEMA wmi_ext`, which MR 11's `detectVector` already does.
7. **Start WeManageIt.** The usual migrations, then ready. The page reloads into the app.

Once the new container is healthy, the old one is removed, as `selfupgrade` removes Core's old container. Its data lives in the volume, so nothing is lost. A second stopped container with the same Compose labels would make `docker compose` treat the service as scaled to two.

### If It Fails

- **Pull or backup fails:** nothing has changed. Core starts normally without pgvector (vector stores search exactly). It tries again on the next start of a newer version, not on every restart. The log and Settings → Versions say why.
- **Database doesn't start:** the Alpine container comes back, as above.
- **A rebuild fails:** this is very rare. It happens only if two names that differed under musl's `lower()` become equal under glibc and collide in a unique index. Core stops the rebuild, swaps Alpine back, rebuilds the indexes already done under musl again (Part A sees the fingerprint change back), and starts normally. The log names the index and the clashing values' row IDs, never the values. Settings → Versions says an administrator needs to rename one of them.

## What Users See

- The browser loads the normal web app, which Core serves from disk without the database. The app asks `GET /api/maintenance` (public, no session; it gives only steps, counts, bytes and an estimate, with no names). While maintenance is on, the app shows the **Updating the Database** screen in place of the sign-in or workspace. It polls every 2 seconds, so the page live-updates, and reloads into the app when Core is ready. See [mock.html](mock.html).
- The existing Upgrade Progress page (`#/upgrade/{id}`) gets the same steps inside its **Start the new version** step, and no longer calls a long rebuild "slow" while progress is moving.
- Every other `/api/*` answers `503 {"maintenance": true}`. Agents and Flows triggers retry, as they do during a restart.
- `/readyz` answers **200** with `"status": "migrating"`. A 503 would make Docker mark Core unhealthy and the in-app upgrade helper roll Core back mid-rebuild, and Kubernetes would stop routing to the page. `/livez` is unchanged.
- TLS works throughout. Core loads its certificate from `core_tls` before the database restarts and keeps it in memory.
- Afterwards, when Core was swapped in Compose: a notice in Settings → Versions says *Your compose.yaml still names postgres:18-alpine. Change the db image line to pgvector/pgvector:0.8.6-pg18-bookworm, or the next `docker compose pull` puts Alpine back.* Core can't edit the file on the host. If Alpine does come back, Part A rebuilds the indexes again and Part B switches again, so data stays correct, at the cost of the rebuild time.

## Files

- `internal/pgmaint/`: the collation guard, finding the Compose `db`, pull, swap and rollback (on top of `selfupgrade.Replace`), and the run with its progress.
- `internal/server/maintenance.go`: the maintenance HTTP handler (the web app's files, `/api/maintenance`, `/readyz`, 503 for the rest), and the hand-off to the full app.
- `cmd/server/main.go`: run maintenance between `OpenDatabase` and `NewWithOptions`, serving on the same listeners.
- `web/src/components/DatabaseMaintenance.tsx` (after approval), and a step in `UpgradeProgress.tsx`.
- `compose.yaml`, `deploy/swarm/stack.yaml`, `deploy/kubernetes/postgres.yaml`: the new image. Kubernetes keeps `runAsUser`/`fsGroup` 70.
- `docs/UPGRADES.md`, `docs/FLOWS-RAG.md`, `docs/BACKUPS.md`.

## Tests

- Unit: fingerprint comparison, the affected-index query against a schema with C, default and expression collations, and the progress maths.
- Server (any PostgreSQL): fake a fingerprint change and check that only collation-dependent indexes are rebuilt. Check the 503 for other APIs, `/readyz` 200 "migrating", and that `/api/maintenance` gives no names.
- CI Docker job `TestPostgresImageSwitch`: Compose with `postgres:18-alpine` and seeded Core data (including non-ASCII names), then start the new Core. Check that the db is swapped, the owner is 999, `amcheck`'s `bt_index_check` passes on every index, pgvector is in `wmi_ext`, TestRAG's indexed path works, and the snapshot exists. Then revert to Alpine and check that the indexes are rebuilt and `amcheck` passes again.
- Release acceptance (`RELEASE-LIVE`): an in-app upgrade of a real Compose install with a few GB of telemetry, timed.

## Size and Order

Size **M–L**: two backend packages, a maintenance mode in startup, one new screen, a CI Docker test and docs. I suggest it as its own branch stacked on MR 11 (`claude/av2-11b-pgvector-migration`), so MR 11 can merge as it is. Vector stores already work without pgvector.

## Decisions for Kyle

1. Approve the **Updating the Database** screen ([mock.html](mock.html)) and the Settings → Versions notice.
2. Its own branch stacked on MR 11 (recommended), or part of MR 11?
3. Should Swarm get the automatic image switch too, through a `docker service update` from Core on a manager? Or is the new stack file enough, with Part A covering the collation?
