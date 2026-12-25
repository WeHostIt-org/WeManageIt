# High availability

Several Cores can share one database, so WeManageIt keeps running when a Core, its machine or its database server fails.

- **One Core is active.** It runs executions, schedules, the agents' connections, terminals and every background task.
- **The others are standbys.** A standby forwards every request it receives to the active Core, so a load balancer can send traffic to any Core. This includes the [live updates](LIVE-UPDATES.md) stream, which carries changes made by any Core, worker or agent, since they are published through the database.
- **A standby takes over within seconds** when the active Core stops or loses the database.

Workers scale on their own: add [worker groups](WORKERS.md) to run more executions at once. Core replicas add availability, not capacity: two active Cores cannot share agents, terminals or the execution dispatcher, which live in the active Core's memory.

## Turning it on

Give every Core:

- `WMI_HA=on`
- the same `DATABASE_URL`
- the same `DATA_DIR/master.key`. Copy it from the first Core. A Core whose key differs refuses to start and names both keys' fingerprints.
- an address the other Cores can reach. Core uses its first non-loopback address and `LISTEN_ADDR`'s port; set `WMI_ADVERTISE_URL` (such as `https://10.0.0.5:9387`) when that is not the one, for example behind NAT.

Then:

1. Start the Cores. The first to start becomes active; its log says "This Core is now the active Core". The others log that they wait as standbys.
2. Put a load balancer or a Kubernetes Service in front of them.
3. Check **Settings → Updates & Platform → Core Replicas**. It lists every Core with its role, version, start time and last heartbeat (every 5 seconds). A Core unseen for 20 seconds is shown as not responding. Its entry is removed after an hour, or when a Core starts again at its address.

The first-run setup token is the same on every Core when `WMI_HA=on`, whichever Core prints it.

### Health checks

- `/livez` answers on every Core.
- `/readyz` answers 200 on the active Core when its database, dispatcher and schedules are healthy. On a standby it answers 200 with `"status": "standby"` while an active Core is known.
- `/readyz?active` answers 200 only on the active Core. Use it for load balancers that should send traffic only there, to save the forwarding step.

## How takeover works

- The active Core holds a PostgreSQL advisory lock (`:wmi.core.leader`) on a connection of its own. It pings that connection every 5 seconds.
- Standbys try to take the lock every 3 seconds.
- **When the active Core stops**, PostgreSQL releases the lock and a standby takes it at its next try. The standby then:
  - starts the background work
  - marks the old Core's running executions as interrupted (they are not retried; see [Jobs](JOBS.md))
  - marks audit entries cut off by the old Core as interrupted
  - takes the agents' new connections (agents reconnect on their own)
- **When a Core starts while another one is serving**, preparing its tables can deadlock with the serving Core's work (PostgreSQL reports `deadlock detected`). PostgreSQL rolls the starting Core's step back, and the Core tries again, up to five times, before it gives up.
- **When the active Core loses its lock connection**, for example because the database failed over, it stops its work and exits with status 1. Its service manager or orchestrator starts it again, as a standby.

Standbys forward requests over HTTPS and check that the active Core serves the certificate stored in the database. Every Core serves that one certificate unless `TLS_CERT_FILE` gives each its own copy of the same files. Each forwarded request is signed with a key derived from the master key. The active Core checks the signature and records the original client's address in the audit trail, rate limits and loopback checks. Without a valid signature it refuses the request.

[File sharing](FILE-SHARING.md#sftp-and-scp)'s SFTP listener runs on every Core too. A standby forwards each SFTP connection to the active Core the same way (an HTTPS upgrade to `/files-tunnel/sftp`, signed), so the active Core sees the client's address. Publish the SFTP port on every Core. WebDAV (`/dav/`) and public links (`/s/…`) are ordinary HTTPS requests, forwarded like the rest of the app; anonymous connection and bandwidth limits are counted on each Core.

Let's Encrypt works on any Core: its account, certificates and http-01 answers are kept in the database. tls-alpn-01 challenges are answered only by the active Core, so behind a load balancer use `HTTP_REDIRECT_ADDR` (port 80) for http-01.

## The database

Core's availability is the database's.

**Recommended managed or operated PostgreSQL:**

- Amazon RDS or Aurora Multi-AZ, Azure Database for PostgreSQL with high availability, or Google Cloud SQL with high availability. Each keeps one address that moves on failover.
- On Kubernetes, CloudNativePG or Crunchy PGO. Point Core at the operator's read-write Service (such as `wemanageit-db-rw`).
- On servers, Patroni with HAProxy or a virtual IP in front, or list the hosts in `DATABASE_URL` and let Core find the primary:

```
DATABASE_URL=postgres://wmi:…@db1:5432,db2:5432,db3:5432/wemanageit?target_session_attrs=read-write&connect_timeout=5
```

Core connects to the first host that accepts writes.

**During a failover:**

- Requests fail for a few seconds, and Core reconnects to the new primary.
- The active Core's lock connection breaks, so it exits and comes back as a standby, and a Core takes over on the new primary.
- Use synchronous replication (`synchronous_commit` with `synchronous_standby_names`) if a failover must not lose the last committed changes.
- Back up the database as usual ([Backups](BACKUPS.md)). Replication is not a backup.

**pgvector and text indexes.** With `WMI_HA=on`, Core never moves its database to another image, as it does for a single Compose install. For indexed search in Flows' vector stores, install pgvector on the database server yourself; without it vector stores search exactly ([PostgreSQL](DEPLOYMENT.md#postgresql)). When the database starts ordering text differently (another C library, such as moving from an Alpine to a Debian image, or a C library upgrade that changes the collation version), the first Core to start rebuilds the text indexes while the others wait, all showing the progress page ([Database updates before Core starts](UPGRADES.md#database-updates-before-core-starts)); a Core already running restarts within 10 seconds of the change.

## Shared files

- `DATA_DIR/master.key` must be the same everywhere. To replace it on every Core, see [The master key](MASTER-KEY.md).
- Store `DATA_DIR`'s other contents on storage every Core reaches when you use features that keep files there: database backups (`DATA_DIR/backups`), Actions code (`DATA_DIR/actions`) and the Deno cache. On Kubernetes, use a ReadWriteMany volume. With Docker or native installs, use NFS or SMB.
- Without shared storage, those files exist only on the Core that wrote them. Executions run on the active Core, so they reach only that Core's files.

## Shared state (optional)

Every Core needs the same Valkey (`VALKEY_ADDR`, required from this version; [CACHE.md](CACHE.md)) on a private address every Core reaches. Through it, the Cores share the cache of each Server's state (one Core refreshes a Server at a time, under a lock in Valkey), and change signals reach the browsers of every Core. It also shares sign-in rate limits between Cores, carries live updates for API changes and wakes the execution dispatcher as soon as an execution is queued, as the retired [Valkey add-on](ADDONS.md#valkey-retired-built-into-core)'s **Use for Core** did. While it is unreachable, each Core reads Servers live and keeps that shared state in process, as described above.

## Kubernetes

Run Core as a Deployment with 2 or 3 replicas, `WMI_HA=on`, and (the image listens on 8080):

- `DATA_DIR` on a ReadWriteMany volume, or `master.key` from a Secret mounted at `DATA_DIR/master.key` with the rest on the shared volume
- `WMI_ADVERTISE_URL` built from the pod's IP:

```yaml
env:
  - name: WMI_HA
    value: "on"
  - name: POD_IP
    valueFrom: { fieldRef: { fieldPath: status.podIP } }
  - name: WMI_ADVERTISE_URL
    value: "https://$(POD_IP):8080"
readinessProbe:
  httpGet: { path: /readyz, port: 8080, scheme: HTTPS }
livenessProbe:
  httpGet: { path: /livez, port: 8080, scheme: HTTPS }
```

- a PodDisruptionBudget with `minAvailable: 1`
- pod anti-affinity across nodes or zones

Standbys are ready, so rolling updates proceed. When the active pod is replaced, a standby takes over.

## Docker Swarm and Compose

- **Swarm:** set `replicas: 2` or more with `WMI_HA=on`, and keep `master.key` in a Swarm secret or on shared storage. Swarm's routing mesh sends traffic to any Core.
- **Compose:** run two Core services on different machines against the same database, behind your load balancer. Compose on one machine adds no availability against that machine failing.

## Limits

- One Core is active at a time. Standbys add availability, not throughput; add worker groups for more executions.
- A takeover interrupts what the old Core was running. Executions in progress fail as interrupted, open terminals close, and agents reconnect.
- All Cores should run the same version. **Core Replicas** warns when they differ. Upgrade them together, standbys first, so the last takeover lands on the new version.
- The in-app upgrade (Settings → Updates & Platform → Versions) replaces only the Core it runs on. With several Cores, upgrade them through your orchestrator.
- Browsers keep the web app they loaded. After an upgrade, a page whose code moved with the new version shows **New Version Available** with **Reload Page**, instead of a blank screen.

## Verification

- `internal/platform` `TestLead` runs two Cores against one database: only one is active, and the other takes over within a retry once the first steps down.
- `internal/server` `TestHighAvailability`:
  - Two Cores share a database. Setup and signing in work through the standby, which forwards to the active Core.
  - The replicas list shows one active Core and one standby. The audit trail records the client's address.
  - `/readyz` is ready on the standby, and `/readyz?active` is not.
  - A forged forwarded request is refused, and so is a Core with another master key.
  - When the active Core stops, the standby takes over and the stopped Core leaves the list.
- `internal/modules/replicas` `TestAccept` checks forwarded-request signatures: path, age and key.
- `internal/modules/certificates` `TestSharedCertificate`: two Cores starting at once serve the same stored certificate, and a standby picks up a renewal.
- Failing over a real PostgreSQL cluster under load is the live check `HA-LIVE`.
