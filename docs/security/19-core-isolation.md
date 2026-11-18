# 19. Core isolation from workspace scripts and resources

Fixes for the two Critical findings of the November 2026 security review (C-1, C-2) and the related M-4.
Before these fixes, a workspace developer, a role below instance administrator, could reach Core itself:
its master key, or its own database as superuser.

## Sandbox host paths (C-1)

**What was wrong**
- A sandbox profile, on an Action or on a Flow Code node in runtime mode, could list host paths to read or write.
- They were refused only when they exactly equalled a short list (`/`, `/proc`, …).
- So `readPaths: ["/data"]` was accepted. `/data` is Core's data directory, holding `master.key` and Core's database snapshots.
- Anyone who could save an Action, workspace developers included, could choose the paths.
- `network: full` gave Deno a bare `--allow-net`.

**What changed** (`internal/sandbox/sandbox.go`, `cmd/server/main.go`, `internal/modules/actions/isolation.go`)
- **The path check is now by containment, not equality.** A path is refused when it is a protected path, lies inside one, or contains one. So `/srv` is refused when `/srv/wmi/data` is protected, and `/var` is refused because it contains `/var/run/postgresql`.
- **Symbolic links are checked where they lead,** both when a profile is saved and when a run starts.
- **Protected paths:**
  - Always: `/proc`, `/sys`, `/dev`, `/boot`, `/etc`, `/root`, `/run`, `/var/run`, `/var/lib/docker`, `/var/lib/containerd`, `/var/lib/postgresql`, `/var/lib/wemanageit`.
  - On Core, added at startup by `sandbox.Protect`:
    - `DATA_DIR` and `MASTER_KEY_FILE`
    - `WEB_DIR` and `AGENT_DIR`
    - the env file and Core's own binary
    - a socket `DATABASE_HOST`
    - `DATABASE_PASSWORD_FILE` and the TLS files
- **Delegated editors** (workspace developers acting through a workspace role, not instance administrators):
  - They may keep host paths an administrator already gave an Action.
  - They cannot add host paths, to an Action or to a Flow step.
- **Full network for a sandboxed Deno run** now also passes `--deny-net` for cloud metadata addresses (AWS, GCP, Azure, Alibaba, ECS) and loopback. Loopback stays allowed when the WeManageIt API itself is on loopback, because the client must reach it.

**What users notice**
- A profile listing `/etc`, `/var`, `/run`, Docker's data or Core's data directory is refused with a message naming the protected path.
- Developers see "Only instance administrators can give a sandbox host paths…" when they add paths.

**Known limits**
- **Network:** Deno matches `--deny-net` by the name or address a script uses, so a DNS name that resolves to a metadata or loopback address is not caught. Other private networks stay reachable with full network. Use an allowlist or no network for untrusted code.
- **Symlink timing:** a symbolic link swapped between the check and bubblewrap's bind is not caught. Bind targets should be folders that only administrators can write.

**Tests:** `TestProtectedPaths`, `TestDeniedHosts` (sandbox) and `TestMayIsolate` (actions).

## Database resources and Core's database socket (C-2)

**What was wrong**
- A PostgreSQL Connection Resource with an empty host built `postgres://user:@:5432/db`.
- pgx then used its default socket directory, `/var/run/postgresql`. In the shipped Compose file that is Core's own database socket, which the Postgres image trusts for local connections.
- `wmi` is the database superuser. So a SQL Action or a Flow Database node could change any account or run `COPY … TO PROGRAM`.

**What changed**
- `connresources.DSN` (`internal/modules/connresources/connect.go`) refuses, for PostgreSQL, MySQL and SQL Server, a host that is:
  - empty
  - a path
  - anything with characters that could carry socket paths or connection parameters (`/ \ @ ? # & = %`, whitespace, comma)

  Every Connection Resource consumer builds its connection string here: SQL Actions, data tables and the Flow Database node.
- `compose.yaml` sets `POSTGRES_INITDB_ARGS=--auth-local=scram-sha-256`, so a newly created database asks for the password on its socket too. Core already sends it.

**Existing installs** keep the `pg_hba.conf` that `initdb` wrote, which trusts local connections. To require the password on the socket, change the `local` lines in `pg_hba.conf` (in the `postgres-data` volume) from `trust` to `scram-sha-256` and reload Postgres:

```sh
docker compose exec postgres sh -c "sed -i 's/^local\(.*\)trust$/local\1scram-sha-256/' \"\$PGDATA/pg_hba.conf\" && psql -U wmi -d wemanageit -c 'SELECT pg_reload_conf()'"
```

**Tests:** `TestDSNRefusesLocalSockets` (connresources).

## Private networks from Flow integration nodes (M-4)

**What was wrong**
- Object Storage and Send Email dialled through the probe guard with private networks always allowed.
- The Database node dialled with no guard at all.
- That broke the rule the HTTP, SSH, Git and broker nodes keep: private networks only for resources an administrator saved, or for the Flow settings' private hosts.

**What changed**
- All three nodes now dial through `graphRun.egressDialer`, with the resource's `AdminSaved`:
  - **Database** (`flows/dbnode.go`): pgx `DialFunc`, the MySQL connector's `DialFunc`, the SQL Server connector's `Dialer`.
  - **Send Email** (`flows/emailnode.go`): the SMTP dialer.
  - **Object Storage** (`flows/storagenode.go`, `flows/integrations.go`): the HTTP transport. Backup repositories are administrator-configured and keep private access.
- Metadata addresses are never reachable.

**What users notice:** a resource saved by a workspace developer that points at a private or loopback address is refused at connect time. An administrator can re-save the resource, or add the host to the Flow settings' private hosts.

**Follow-up fix (2026-11-16)**
- **What was wrong:** only Credential types recorded who saved them. Saves of database, object storage, mail and broker resources were never recorded, so `AdminSaved` was always false and none of them could reach a private address, even after an administrator re-saved one.
- **What changed:** saves of those types are recorded too (`connresources/resources.go`).
- **On upgrade:** a one-time migration (`connresources` version 5) marks an existing resource of those types as administrator-saved when its last editor is an active administrator now. Resources last saved by anyone else stay refused until an administrator re-saves them.
- **Known limit:** the old rows hold only the last editor's username, so the migration cannot tell an administrator's own save from one made by a run with that administrator's delegated access. New saves do make that distinction.
