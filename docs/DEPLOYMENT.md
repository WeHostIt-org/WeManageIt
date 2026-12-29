# Deploying Core

WeManageIt Core is one server process plus PostgreSQL 18 and Valkey ([Server state cache](CACHE.md)). The same image runs everywhere. It runs as the unprivileged `wmi` user (uid and gid 10001), and its root filesystem can be read-only. It writes to `/data` (the vault's `master.key`, Core database snapshots and caches), `/tmp` and `/home/wmi`.

| Where | Files | Notes |
|---|---|---|
| Docker Compose | [`compose.yaml`](../compose.yaml) | The default: one host, PostgreSQL on a Unix socket. |
| Docker Swarm | [`deploy/swarm/stack.yaml`](../deploy/swarm/stack.yaml) | Manager nodes, encrypted overlay network. |
| Kubernetes with Helm | [`deploy/helm/wemanageit`](../deploy/helm/wemanageit) | Options for ingress, TLS and backup agents ([Backup administration](BACKUP-ADMINISTRATION.md)). |
| Kubernetes, plain manifests | [`deploy/kubernetes`](../deploy/kubernetes) | `kubectl apply -k`, no Helm. |
| AWS Fargate (ECS) | [`deploy/aws/fargate.yaml`](../deploy/aws/fargate.yaml) | CloudFormation: EFS, HTTPS load balancer, RDS elsewhere. |
| WeMonitorIt with Docker Compose | [`compose.status.yaml`](../compose.status.yaml) | The Status edition as an app of its own ([Installing WeMonitorIt](WEMONITORIT.md)); Docker only. |
| WeObserveIt with Docker Compose | [`compose.observe.yaml`](../compose.observe.yaml) | The Observe edition as an app of its own, telemetry in PostgreSQL ([Installing WeObserveIt](WEOBSERVEIT.md)); Docker only. |
| WeSecureIt with Docker Compose | [`compose.vulnerabilities.yaml`](../compose.vulnerabilities.yaml) | The Vulnerabilities edition as an app of its own, with Trivy and an optional agent for its own host's packages ([Installing WeSecureIt](WESECUREIT.md)); Docker only. |
| WeRecoverIt with Docker Compose | [`compose.backup.yaml`](../compose.backup.yaml) | The Backup edition as an app of its own, with an agent for its own host ([Installing WeRecoverIt](WERECOVERIT.md)); Docker only. |

The commands on this page run from a copy of the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

```sh
git clone https://github.com/WeHostIt-org/WeManageIt.git
cd WeManageIt
```

## Rules for every platform

- **Run one Core.** Its execution dispatcher holds a database lock, so a second Core against the same database waits instead of running work twice. Update by stopping the old Core before starting the new one: Swarm `order: stop-first`, Kubernetes `strategy: Recreate`, ECS `MinimumHealthyPercent: 0`. Workers ([Workers](WORKERS.md)) scale independently. To run several Cores for availability (one active, the others standbys), see [High availability](HIGH-AVAILABILITY.md).
- **The database role creates schemas.** Besides its own schema, Core keeps Observe's telemetry in `<schema>_telemetry` (`public_telemetry` by default) and creates PostgreSQL's `pg_trgm` extension in `wmi_ext` when it may, for Search and log search. The role needs `CREATE` on the database (owning it, as in every example here, is enough); without it Core does not start. Without `pg_trgm`, Search matches names without typo tolerance and says so. It creates pgvector's `vector` there the same way, when the server has it ([PostgreSQL](#postgresql)).
- **Valkey is required.** Core keeps each Server's last known state in it and sends change signals through it ([CACHE.md](CACHE.md)). Every install path here runs Valkey 9.1 beside Core, with a password, without persistence (`--save ''`, `--appendonly no`), with a 256 MB memory limit and `noeviction` (when full it refuses writes rather than drop sign-in rate limits; see [Sizing Valkey](CACHE.md#sizing-valkey)), and reachable only from Core. Core reads `VALKEY_ADDR` and `VALKEY_PASSWORD_FILE` (or `VALKEY_URL`) and refuses to start without them. To use your own Valkey or Redis 7+, point those variables at it.
- **Keep `/data`.** It holds the vault's master key. Without it, every stored secret is unreadable. Back it up with the database ([Database backup and restore](BACKUPS.md)).
- **HTTPS end to end.** Core serves HTTPS itself (`TLS=on`, the default), including behind a load balancer or ingress, so the last hop is encrypted too. Use `TLS=off` only when the proxy cannot reach Core over HTTPS, and then set `SECURE_COOKIES=true`. See [TLS](TLS.md).
- **Probes:** `/readyz` for readiness and startup (database, dispatcher and schedules), `/livez` for liveness. See [Health probes](API.md#health-probes).
- **Secrets** (the database password or `DATABASE_URL`, the Valkey password, registry credentials) come from the platform's secret store, never inline.

## Search engines

WeManageIt is an administration tool, so Core keeps what it serves out of search engines, whatever the address or domain (website previews included). Public status pages are the exception:

- `/robots.txt` answers `User-agent: *`, `Allow: /status/` and `Disallow: /`, turning crawlers away from everything but status pages.
- Every other response carries `X-Robots-Tag: noindex, nofollow`, so a page a search engine reaches through a link elsewhere is not listed either.
- A status page, at its address on Core or on its own domain, may be listed unless its **Hide from search engines** option is on ([Status pages](STATUS-PAGES.md)).

There is nothing else to set. A reverse proxy in front of Core should pass these through rather than serve a `robots.txt` of its own.

## Compression and caching

Core compresses and caches the web app's own files, so pages load quickly without a proxy's help:

- **Compression.** Text files (HTML, JavaScript, CSS, JSON, SVG and the like) of 1 KB or more are sent compressed to browsers that accept it: zstd when the browser accepts it, otherwise gzip. Images, fonts in compressed formats and other already-compressed files are sent as they are, and so are range requests. Responses carry `Vary: Accept-Encoding`, so caches keep the versions apart.
- **Caching.** The build's files under `/assets/` are named after a hash of their contents, so they are sent with `Cache-Control: public, max-age=31536000, immutable` and browsers keep them for a year. Everything else, `index.html` included, is sent with `Cache-Control: no-cache`: browsers check for a newer copy each time (usually a quick 304), so a new release reaches them as soon as Core restarts.
- **API answers are neither compressed nor cached.** They are sent with `Cache-Control: no-store`. Not compressing them is deliberate: an answer that holds a secret beside text someone else chose could leak it through its compressed size (the BREACH attack).

A reverse proxy that compresses on its own leaves Core's compressed files as they are; do not configure it to cache or compress `/api/`.

## Docker Swarm

```sh
docker node update --label-add wemanageit.data=true <manager>
printf '%s' "$(openssl rand -hex 24)" | docker secret create wemanageit_db_password -
printf '%s' "$(openssl rand -hex 24)" | docker secret create wemanageit_valkey_password -
TLS_HOSTNAMES=manage.example.org docker stack deploy -c deploy/swarm/stack.yaml wemanageit
docker service logs wemanageit_app 2>&1 | grep 'setup token'
```

Core and PostgreSQL run on the labelled manager, where their volumes live. Valkey runs on a manager too, on the same encrypted network, with no published port and no volume. They talk over an encrypted overlay network. Core publishes 9387 in host mode, so clients' addresses are kept. Through the manager's Docker socket, Core manages the Swarm it runs on ([Docker Swarm](SWARM.md)). Remove the socket mount to manage only remote engines. Updates stop the old Core first and roll back when the new one is not healthy within a minute.

## Kubernetes manifests

```sh
kubectl create namespace wemanageit
kubectl -n wemanageit create secret generic wemanageit-postgres --from-literal=password="$(openssl rand -hex 24)"
kubectl -n wemanageit create secret generic wemanageit-database \
  --from-literal=DATABASE_URL="postgres://wmi:<password>@postgres:5432/wemanageit"
kubectl -n wemanageit create secret generic wemanageit-valkey --from-literal=password="$(openssl rand -hex 24)"
kubectl -n wemanageit apply -k deploy/kubernetes
```

`wemanageit.yaml` defines the data PVC, the Core Deployment, a Service and an ingress-nginx Ingress. The Deployment is a single recreated replica with the wmi user, a read-only root, no capabilities and HTTPS probes. The Ingress reaches Core over HTTPS; edit its host and TLS secret. `postgres.yaml` is a single PostgreSQL 18 StatefulSet (with pgvector; see [PostgreSQL](#postgresql)), with a NetworkPolicy that lets only Core in. Leave it out of `kustomization.yaml` when `DATABASE_URL` points at a managed database or an operator-managed cluster. `valkey.yaml` is a single memory-only Valkey Deployment and Service, with the password from `wemanageit-valkey` and a NetworkPolicy that lets only Core in. To use your own Valkey, leave it out and change `VALKEY_ADDR` in `wemanageit.yaml`.

With Helm, the chart runs the same Valkey (`valkey.bundled: true`, the default) and generates its password into the Secret `<release>-wemanageit-valkey`, which it keeps across upgrades. To use your own, set `valkey.bundled: false`, `valkey.address` and `valkey.passwordSecret` (an existing Secret with the key `password`).

To manage the cluster Core runs in, add it under **Kubernetes** with the [in-cluster agent](KUBERNETES.md).

## AWS Fargate

```sh
aws cloudformation deploy --template-file deploy/aws/fargate.yaml --stack-name wemanageit --capabilities CAPABILITY_IAM \
  --parameter-overrides VpcId=vpc-… PublicSubnetA=subnet-… PublicSubnetB=subnet-… PrivateSubnetA=subnet-… PrivateSubnetB=subnet-… \
  CertificateArn=arn:aws:acm:… DatabaseUrlSecretArn=arn:aws:secretsmanager:… \
  ValkeyAddress=master.….cache.amazonaws.com:6379 ValkeyPasswordSecretArn=arn:aws:secretsmanager:…
```

The stack creates:

- an ECS cluster and Fargate service (one task, ARM64 by default)
- an encrypted EFS file system for `/data`, mounted with TLS through an access point owned by uid 10001, and kept when the stack is deleted
- an internet-facing Application Load Balancer that serves your ACM certificate and reaches Core over HTTPS, with `/readyz` as its health check and HTTP redirected
- security groups that let only the load balancer reach Core and only Core reach EFS
- a CloudWatch log group, where the first-run setup token appears

Valkey is yours too: an ElastiCache for Valkey cache with in-transit encryption and an AUTH token, reachable from the private subnets, with the token in Secrets Manager. Core connects with TLS (`VALKEY_TLS=on`). Set `maxmemory-policy` to `noeviction` in the cache's parameter group: ElastiCache's default (`volatile-lru`) can evict sign-in rate limit counters. Turn off its backups if you like: Core refills the cache from the Servers.

PostgreSQL is yours: RDS or Aurora PostgreSQL 18 (add pgvector for indexed vector search; see [PostgreSQL](#postgresql)), with `DATABASE_URL` in Secrets Manager. Use `sslmode=verify-full&sslrootcert=system` for a verified TLS connection.

Fargate has no Docker socket. This Core manages servers through agents, remote Docker engines, Kubernetes clusters and cloud environments, not the machine it runs on. To pull the image from a private registry, give `RepositoryCredentialsArn`.

## PostgreSQL
Core needs PostgreSQL 18. The PostgreSQL bundled in `compose.yaml`, the Swarm stack and the Kubernetes manifests is `pgvector/pgvector:0.8.6-pg18-bookworm`: PostgreSQL 18 with the [pgvector](https://github.com/pgvector/pgvector) extension, which gives Flows' vector stores indexed search ([Retrieval in Flows](FLOWS-RAG.md#pgvector)). pgvector is optional: without it, vector stores search exactly, up to 200,000 chunks a store, and everything else works the same.

Before it starts, Core checks its database ([Database updates before Core starts](UPGRADES.md#database-updates-before-core-starts)). On every installation it rebuilds its text indexes when PostgreSQL orders text differently than when they were built, such as after moving from an Alpine image to a Debian one. Only a Compose install with the Docker socket mounted has its database container moved to the pgvector image by Core. Everywhere else, Core leaves the database server as it is:

### Connection limits

Core's connection pool holds up to 40 connections (`DATABASE_MAX_CONNS`, 4 to 1000; `pool_max_conns` in `DATABASE_URL` takes precedence). On top of that, each Core holds about 10 connections outside the pool for locks it keeps for long (the job dispatcher, the uptime scheduler, leader election and similar loops) and up to 8 for search, so one Core can use about 60 connections at its busiest.

PostgreSQL allows 100 connections by default (`max_connections`, with 3 kept for superusers). One Core fits. The PostgreSQL bundled in `compose.yaml`, the other Compose files, the Swarm stack and the Kubernetes manifests ships with `max_connections=200`, which fits two Cores; an installation from before this change needs `"-c", "max_connections=200"` added to the `db` command and PostgreSQL restarted. When several Cores, a standby Core, other applications or monitoring tools share one PostgreSQL server, add up what each can open and set `max_connections` above the total, for example `postgres -c max_connections=200` in the `db` service's `command` (Compose), or in `postgresql.conf` or the managed database's parameter group. More connections use more memory on the server. If the server cannot take them, lower `DATABASE_MAX_CONNS` instead.

When PostgreSQL refuses Core for being over its limit, Core's start-up error names `max_connections` and `DATABASE_MAX_CONNS`. Once running, Core logs "Database pool: all connections are in use" when its own pool is full, and `wmi_db_pool_max_connections` shows the limit.
| Where | To get pgvector |
|---|---|
| Docker Compose with the socket (the default `compose.yaml`) | Nothing: Core moves a `postgres:18` container to the pgvector image itself. Afterwards change the `db` service's `image:` line, as Settings → Updates & Platform → Versions asks. |
| Docker Compose without the socket | Change the `db` service's `image:` line to `pgvector/pgvector:0.8.6-pg18-bookworm` and run `docker compose up -d db`. Core notices the new ordering, restarts and rebuilds its text indexes. |
| Docker Swarm | Deploy the current [`deploy/swarm/stack.yaml`](../deploy/swarm/stack.yaml) (`docker stack deploy -c deploy/swarm/stack.yaml wemanageit`). Core rebuilds its text indexes on its next start. |
| Kubernetes manifests | Apply the current [`deploy/kubernetes`](../deploy/kubernetes) (`kubectl -n wemanageit apply -k deploy/kubernetes`). `postgres.yaml` runs the new image as uid 70, which owns the data `postgres:18-alpine` wrote, so no file changes; Core rebuilds its text indexes on its next start. |
| A PostgreSQL you run yourself: native installs, RDS or Aurora, Cloud SQL, Azure, CloudNativePG or Crunchy | Install pgvector on the database server: the `postgresql-18-pgvector` package on Debian and Ubuntu, or the service's own option (RDS, Aurora and Cloud SQL offer `vector`; Azure needs `vector` in `azure.extensions`; with an operator, use an image that has it). Core creates the extension in `wmi_ext` on its next start when its role may; otherwise run `CREATE SCHEMA IF NOT EXISTS wmi_ext; CREATE EXTENSION vector WITH SCHEMA wmi_ext;` as a superuser. |
| [High availability](HIGH-AVAILABILITY.md) (`WMI_HA=on`) | As for a PostgreSQL you run yourself: Core never moves a database that several Cores share. |

Core logs what it found at start: `Flows: created pgvector …`, or `Flows: pgvector is not available (…)` with the reason. `GET /api/flows/ai/vector-stores` reports the same ([Vector Stores](FLOWS-RAG.md#vector-stores)). Embeddings are stored the same way with or without pgvector, so adding it later needs no migration.

## Verification

`internal/server` `TestDeploymentManifests` reads the Swarm stack, the Kubernetes manifests and the Fargate template. It checks that:

- every variable they set is one Core reads, found in Core's own source
- a single Core is stopped before the next starts
- the wmi user, a read-only root with its scratch mounts, and no capabilities are used
- the probes and health checks point at `/readyz` and `/livez` with the right scheme
- secrets are never inline
- the Service and Ingress reach the container's port
- the kustomization's files exist
- every CloudFormation `Ref`, `GetAtt`, `Sub`, condition and dependency resolves

Running them on real platforms is the live check `DEPLOY-LIVE`.
