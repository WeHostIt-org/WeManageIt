# Server state cache

Core keeps the last known state of each Server in [Valkey](https://valkey.io/). This covers the Server's containers, images, volumes and networks, and its host facts. Pages answer from that state at once instead of waiting on the Server. A Server reached through its agent takes at least one round trip per Docker request, and a slow or offline one used to hold every page that showed it for as long as it took to fail.

Valkey is **required** from this version on. Core refuses to start without it (see [Configuration](#configuration)). Every install path in this repository runs one beside Core. An in-app upgrade of a Docker or Docker Compose install that has no Valkey adds one before it replaces Core ([Valkey and in-app upgrades](UPGRADES.md#valkey-and-in-app-upgrades)); other installs add it by hand ([Upgrade notes](UPGRADES.md#upgrade-notes)).

## What is cached

| Kind | Read from the engine | Feeds |
|---|---|---|
| `containers` | `GET /containers/json?all=true` | Containers page (`/containers`, `/containers/page`), and the container counts on the Images and Volumes pages |
| `images` | `GET /images/json` | Images page |
| `volumes` | `GET /volumes` | Volumes page (without `sizes=true`) |
| `networks` | `GET /networks` plus an inspect of each network | Networks page |
| `host` | `GET /info`, `/version` and `/plugins` | Server details, engine health |

Each entry holds the raw engine answer, not a response rendered for one person. Handlers filter, sort, page and check permissions on every request, exactly as they do on live data.

**Not cached, and why:**

- **Single objects** (a container's inspect, logs, stats, top, files, an image's history, a network's inspect). They are opened one at a time, often to act on, so they must be current.
- **Volume sizes** (`sizes=true`). This is an explicit, slow measurement someone asked for.
- **Kubernetes, Swarm services and cloud environments.** These have their own readers and their own paging.
- **Image update checks and alerts.** They compare against registries and raise alerts, so they keep reading live (`ListLive`). A cached copy that missed a change would delay an alert.
- **Sessions and rate limits.** Auth costs one indexed query per request and was not a cause of slow pages, so they stay where they were (Postgres, and the shared state in [ADDONS.md](ADDONS.md#what-core-uses-valkey-for)).

## How a read is answered

1. **A hit** returns the cached state at once. When it is older than 5 seconds, the read also starts one background refresh.
2. **A miss** reads the Server live and stores the result. Concurrent misses for the same Server share one read. A first read waits at most 10 seconds. After that, the API answers **503** with `Retry-After: 2`, and the read goes on in the background.
3. **When the refresh fails**, the last known state still comes back, together with the error.

Every cached response carries these headers:

| Header | Meaning |
|---|---|
| `X-WMI-State-Source` | `cache` (from the cache), `live` (read for this request) or `direct` (Valkey was unavailable, so the state was read live) |
| `X-WMI-State-At` | When the state was read from the Server (RFC 3339, UTC) |
| `X-WMI-State-Age` | Its age in whole seconds |
| `X-WMI-State-Error` | The last refresh's error, when it failed after `X-WMI-State-At` |

## Refreshing

The state is refreshed in the background:

- **When read**, if it is older than 5 seconds.
- **On an interval**: every 15 seconds for each Server and kind that someone has read in the last 5 minutes. Servers nobody looks at are not polled.
- **On agent events**: an asynchronous agent's check-in stores the containers and images it sends, and the agent's queued work is handed over at once.
- **After writes**:
  - Every successful API write under `/api/environments/<id>/` (container, image, volume and network operations and the like) forgets that Server's entries, so the next read is live.
  - When an execution that may change Servers ends (stacks, apps, templates, Swarm, updates, backups, moves and similar), Core forgets the entries of the Servers it touched. When it cannot tell which Servers those were, it refreshes the state someone is looking at.
  - Writes to stacks, apps, templates, Swarm, add-ons and updates refresh the state someone is looking at.

Several Cores share the work. Before reading a Server, a Core takes a short lock in Valkey (`SET NX PX`, with a TTL of 60 seconds at most), so only one Core reads it at a time. An invalidation that arrives during a read wins: the older result is not stored over it.

## Change signals

When a refresh finds that a Server's state differs from what was stored, Core sends a change signal. For containers, the comparison ignores the "Up 5 minutes" status text, so a container's uptime alone is not a change. Signals go through Valkey pub/sub to every Core, and from each Core to browsers on the existing live channel (`GET /api/events`, see [LIVE-UPDATES.md](LIVE-UPDATES.md#server-state)):

```json
{"kind":"state","id":"/environments/<id>/containers","resource":"containers"}
```

`id` is the API path, without `/api`, whose data changed. It is one of `containers`, `images`, `volumes`, `networks` or `host`. Each signal is checked against the reader's permissions like every other event (`CanReadPath`), so a user who may not read the Server never receives it. A signal carries no state: the browser refetches the path. If Valkey pub/sub is unavailable, Core falls back to Postgres `NOTIFY`.

## Keys

Every key starts with `wmi:<schema>:`, so several WeManageIt installations can share one Valkey. Every key has a TTL.

| Key | Holds | TTL |
|---|---|---|
| `wmi:<schema>:state:v1:<kind>:<server>` | `{at, hash, data, err}`: when it was read, a hash of the normalized state, the state sealed with Core's vault, and the last refresh error | 24 hours |
| `wmi:<schema>:state:v1:lock:<kind>:<server>` | The refresh lock | 60 seconds at most |

`v1` is the entry format version. A Core with another format reads none of these keys and leaves them to expire.

The TTL keeps the cache bounded. There is at most one entry per Server and kind (five per Server), plus short-lived locks. Each write of an entry sets its TTL again. State that nobody reads is not refreshed, so it expires 24 hours after its last refresh, and a removed Server's entries expire the same way. The cache never holds more than the latest state of each Server.

## Sizing Valkey

Core's Valkey runs with `maxmemory` (256 MB by default: `VALKEY_MEMORY` in Compose, `valkey.maxMemory` in Helm, the `--maxmemory` argument elsewhere) and `maxmemory-policy noeviction`. It never evicts, because the same Valkey holds the sign-in rate limit counters, and an evicted counter would reset a limit early. When Valkey is full, it refuses new writes:

- The state cache treats a refused write as a miss. That state is not cached, reads of it go live (as without the cache), and entries already cached are still served.
- Core logs `State cache: Valkey is at its memory limit` at most once a minute, with how many writes were refused.
- Valkey stays in use for everything else. Rate limits fall back to each Core's own count for the writes Valkey refuses ([ADDONS.md](ADDONS.md#what-core-uses-valkey-for)).

Each entry is the engine's JSON, sealed (AES-GCM, base64), so about 1.4 times the raw size. These are estimates from typical Docker answers, not measurements of your Servers:

| Per Server | About |
|---|---|
| Each container | 3 KB (more with many labels, mounts or networks) |
| Each image or volume | 0.7 KB |
| Each network (with its attached containers) | 2 KB |
| Host facts | 15 KB |

A typical Server with 30 containers, 30 images, 20 volumes and 10 networks takes about 160 KB. Size `maxmemory` at about twice the sum over your Servers, which leaves room for Valkey's own overhead, rate limits and the live-update channel:

| Servers (typical, as above) | `maxmemory` |
|---|---|
| Up to 500 | 256 MB (the default) |
| 1,000 | 384 MB |
| 2,500 | 1 GB |

Servers with hundreds of containers count for several. Valkey's `INFO memory` (`used_memory_human`) shows the real figure, and **Infrastructure → Databases** shows it for Core's Valkey. Raise the limit before it is reached. With Compose, set `VALKEY_MEMORY` (such as `512mb`) and run `docker compose up -d valkey`. Restarting Valkey empties the cache, which costs one live read per Server.

Cached answers from other systems, batched writes and live Server state ([PERFORMANCE.md](PERFORMANCE.md)) share this Valkey. Core stops writing cached answers above their share of `maxmemory`, so they never crowd out the state cache, rate limits or batched writes, and they can have a Valkey of their own that evicts (`VALKEY_CACHE_URL`).

## Security

- **Permissions** are checked on every request before cached state is used, exactly as on live data. In resource mode, a user without read on the Server gets the same 403 or 404 whether or not the state is cached. The cache never holds a response rendered for one person.
- **No secrets.** The cached Docker list answers do not hold environment variables: `/containers/json` has no `Env`, and no inspect is cached. Values are still sealed with Core's vault (AES-GCM, with the master key in `/data`) before they leave Core, so names, labels and addresses are unreadable in Valkey and its memory.
- **Valkey itself** has a password, is not published outside its private network, and keeps nothing on disk (no RDB snapshots and no append-only file). A restart empties it, which costs one live read per Server.
- **Change signals** carry only a path and a kind.

## Configuration

| Variable | Meaning |
|---|---|
| `VALKEY_ADDR` | `host:port`, such as `valkey:6379` |
| `VALKEY_URL` | Instead of `VALKEY_ADDR`: `valkey://[user:password@]host:port[/db]`, or `valkeys://` for TLS (`redis://` and `rediss://` are accepted too) |
| `VALKEY_PASSWORD_FILE` | A file that holds the password. Default: `/run/secrets/valkey_password` when it exists |
| `VALKEY_PASSWORD` | The password itself, when there is no file |
| `VALKEY_USERNAME` | An ACL user, when it is not the default user |
| `VALKEY_DB` | The database number, 0 to 15 (default 0) |
| `VALKEY_TLS` | `on` connects with TLS, verified against the system's authorities |
| `VALKEY_TLS_CA_FILE` | An authority to verify the server with instead |
| `VALKEY_TLS_SERVER_NAME` | The name to verify, when it is not the address's host |

At start, Core pings Valkey for up to 30 seconds, because it may be starting beside Core. Core then refuses to start in any of these cases, and the error names the variable or address:

- neither `VALKEY_ADDR` nor `VALKEY_URL` is set;
- the address cannot be reached;
- the password is wrong.

Without a password, Core logs a warning.

A Valkey that an in-app upgrade added is reached by its container name (`VALKEY_ADDR=<project>-valkey-1:6379` or `wmi-valkey:6379`), with the password in `/run/wmi-valkey/password` from its own volume. `WMI_VALKEY_PROVISIONED` marks such a Core: Settings → Updates & Platform → Versions then asks for the `valkey` service in the Compose file until Core is recreated from a file that has it.

**Once Core is running**, a Valkey that goes away does not stop it. Pages read Servers live, as before the cache. Core logs one warning, retries every 5 seconds, and logs when Valkey answers again. Each Valkey command has a 1 second timeout, so a hung Valkey costs a page at most that.

Core's Valkey also takes the place of the Valkey add-on, which is retired ([ADDONS.md](ADDONS.md#valkey-retired-built-into-core)): Core always uses it for the shared state described there. `GET /api/addons/valkey/core` reports `configured: true`, and `PUT` answers 409.

## Client

Core talks to Valkey with its own small RESP client (`internal/platform/valkey`, under 500 lines with its connection pool). It covers the commands Core uses: `AUTH`, `SELECT`, `GET`, `SET` with `PX`/`NX`, `DEL`, `PUBLISH`, `SUBSCRIBE` and `INFO`, and `MGET` and `SCAN` for the performance layer. This avoids a new dependency for a handful of commands. It was already used for the shared state and has a fake server for tests (`valkeytest`).

## Measured

Against an engine that answers every request after 60 ms (about one agent round trip), with 300 containers, 60 images, 120 volumes and 25 networks, the page APIs answer from the cache in 0.5–6 ms, measured with the in-process backend the tests use; Valkey adds one `GET` per kind. Live reads took 68–490 ms. With a Server that takes 3 seconds per request, a cached page still answers within a few milliseconds instead of after 3 to 24 seconds. See `internal/server/speed_test.go` (`WMI_SPEED=1`).
