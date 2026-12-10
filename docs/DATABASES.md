# Databases

**Infrastructure → Databases** shows PostgreSQL, Valkey and Redis servers live: connections, transactions, cache hits, memory, keys and more, refreshed every 1 to 5 seconds while you watch and in the background otherwise. It only reads. Nothing on this page changes a database, and the logins it uses cannot change one either.

The page is part of the full WeManageIt and of [WeObserveIt](WEOBSERVEIT.md).

## Which databases appear

| Status | What it means |
|---|---|
| **Core's Own** | Core's own PostgreSQL database, and its Valkey cache when Core uses one. Administrators only. |
| **Monitored** | A database with a saved monitoring login. It is sampled. |
| **Found, Not Monitored** | A PostgreSQL, Valkey or Redis container found on a managed server. Add a login to start sampling. |
| **Container Gone** | A found database whose container is no longer on its server. An administrator can remove it. |

Core looks for databases in the containers of every managed server once a minute. It recognises the official images (and images whose name ends in `postgres`, `postgresql`, `valkey` or `redis`) and leaves out tools such as exporters, backup images, poolers and admin consoles. Each status is shown in words with an icon, never by colour alone.

WeObserveIt does not read servers' containers, so there you add each database by address.

## Add a database

**Add Database** (administrators):

| Field | Value |
|---|---|
| Name | How the page names it |
| Engine | PostgreSQL, Valkey or Redis |
| Host and Port | The address Core connects to. The port defaults to 5432 or 6379 |
| Connect Through The Server's Agent | Connects to the port on that server's loopback through its agent instead. The agent needs `-tunnel` ([Agent setup](AGENT-SETUP.md)) |
| Allow Private Addresses | Core refuses private and loopback addresses unless this is on, like every outbound connection it makes. Databases found in containers have it on |
| TLS Mode | `require` by default. `verify-full` also checks the certificate's name |
| User and Password | The monitoring login. The password is write-only: it is sealed like other credentials, never shown again and never written to the audit trail or the log. Leave it empty when editing to keep it |
| Background Interval | Seconds, 5 to 300. Empty uses the default from **Settings** |

A found database keeps its server and container: **Add Login** only saves the login.

## Make a read-only monitoring login

Open the database: administrators see **Monitoring Login Setup** with commands to copy.

**PostgreSQL** (run as a superuser):

```sql
CREATE ROLE wmi_monitor LOGIN PASSWORD '<password>';
GRANT pg_monitor TO wmi_monitor;
```

`pg_monitor` reads statistics only, never table data. Every session WeManageIt opens is read-only, named `WeManageIt Monitor`, and has short statement and lock timeouts. For Core's own database, the page offers `GRANT pg_monitor TO <Core's user>;` if Core's user cannot already read every session.

**Valkey and Redis** (Valkey 8 and later, Redis 7 and later):

```
ACL SETUSER wmi_monitor on ><password> resetkeys resetchannels -@all +ping +info +dbsize +client|list +client|setname +slowlog|get +slowlog|len +latency|latest +latency|history +pubsub|channels +pubsub|numsub +pubsub|numpat +memory|stats
```

The login reads no keys and runs no other command. WeManageIt checks each command against the same list before sending it. Without ACL users, save the user name `default` and the server's password.

When the login lacks a permission, the page names what it cannot read and the command that grants it, under **Missing Permissions**.

## Watching live

Open a monitored database to watch it. **Refresh Every** chooses 1, 2 or 5 seconds. Everyone watching the same database shares one sampler, at the fastest interval anyone chose, so watching does not multiply the load. When everyone leaves, it keeps that pace for 3 minutes, then returns to the background interval. If a reading takes longer than the interval, the next one is skipped rather than queued.

- **Live** with **Updated N s ago**: the newest sample is fresh.
- **Stale**: no sample in three intervals. The last values stay visible, dimmed.
- **Sampling Failed**: the database did not answer. The reason is shown, and the values are from the last good sample.

Rates (per second) are worked out by Core from counters. The first sample, and the first after a restart, show a dash, never zero. Values the login cannot read show **Unknown**.

**PostgreSQL** shows connections against `max_connections` (Near Limit from 80%, Full from 95%), active and idle-in-transaction sessions, transactions per second, cache hit ratio, primary or standby, uptime and version.

**Valkey and Redis** show used memory against `maxmemory` with the eviction policy (Filling from 80%, Nearly Full from 90%, or No Limit), operations per second, network in and out, clients and blocked clients, keys, hit ratio, evicted keys and rejected connections, uptime and version.

## Who sees what

- Administrators see every database and make every change: adding, editing logins, removing and settings. Changes are refused through a raised (delegated) request.
- Anyone else sees the databases they hold a read permission on, of the kind **Databases** (Identity & Access → Permissions, with Applies To one database, all, or a pattern). Core's own databases stay with administrators.
- The right **Database sensitive data** will show query text and client addresses unmasked, once the page shows them.

Every change is in the audit trail as `databases.add`, `databases.update`, `databases.remove` and `databases.settings`, with whether a login is saved and never the password.

## Inventory

Each database is a **Database** asset in the [inventory](INVENTORY.md), running on its container (or its server, when reached through the agent) and part of its stack.

## API and CLI

The routes are under `/api/databases` ([API](openapi.json)): list, add, read, change and remove, `/settings`, `/{id}/sample` for the newest sample, and `/{id}/live`, a server-sent event stream (`open`, then `sample` events). The `wmi` command line has the same operations, generated from the API.
