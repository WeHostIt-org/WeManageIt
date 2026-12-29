# Running a public demo

A demo is a Core that shows a complete WeManageIt over invented data. Anyone can look around without signing in, nobody can change anything, and it reaches no other system. Use it to show WeManageIt to people who have no installation, or as the source of screenshots.

A demo is always an installation of its own, with its own database. To look at sample data inside your own installation, use [Sample data](SAMPLE-DATA.md) instead.

## Set it up

`compose.demo.yaml` runs the demo, its database and an HTTPS proxy. You need a Linux host with Docker, a DNS name that points at it (this page uses `demo.example.com`), and ports 80 and 443.

1. In a directory of its own on the host, download `compose.demo.yaml` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

   ```sh
   curl -fLO https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.demo.yaml
   ```

2. Beside it, write a `.env` file. Take the proxy image's digest from its registry and check it yourself:

   ```sh
   WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit
   WMI_VERSION=1.0.0
   DEMO_HOST=demo.example.com
   CADDY_IMAGE=caddy:2-alpine@sha256:<digest>
   ```

   When the image names in your registry start with a prefix (`<registry>/wemanageit-server` instead of `<registry>/server`), also set `WMI_IMAGE_PREFIX`, here to `wemanageit-`.

3. Make a database password and start it:

   ```sh
   (umask 077; mkdir -p .secrets; openssl rand -hex 32 > .secrets/demo_db_password)
   docker compose -f compose.demo.yaml up -d
   ```

The first start takes a minute or two while the sample data is made. `/readyz` answers once the demo is up.

## Settings

| Variable | Default | What it does |
|---|---|---|
| `WMI_DEMO` | off | `on` runs Core as a demo |
| `WMI_DEMO_RESET_HOURS` | `6` | Hours until the sample data is made afresh, 0 to 168. `0` keeps it until Core restarts |
| `WMI_DEMO_RATE` | `600` | API requests a minute for each visitor, 30 to 6000. An IPv6 visitor is counted by their /64 network |
| `WMI_DEMO_LINK` | none | An https address for the banner's **Get WeManageIt** button. Without it there is no button |
| `LISTEN_ADDR` | `127.0.0.1:8080` | Where the demo listens. It serves plain HTTP, so put an HTTPS proxy in front |
| `TRUSTED_PROXIES` | none | The proxy's address, so visitors are counted by their own address and not the proxy's |

A demo needs PostgreSQL and nothing else: no Valkey, no Docker socket, no data volume and no `master.key`.

## What visitors see

Every page has a banner that says this is a read-only demo and when its data starts afresh. The data is an invented online shop: five servers with their Stacks and usage history, monitors with a status page, executions, incidents with an on-call schedule, a Work project with a sprint, a Docs space, dashboards, costs, backups and vulnerabilities. Names are made up, addresses come from the ranges reserved for documentation, and domains are `example.com`. The vulnerability IDs begin with `DEMO-` and exist in no database.

Buttons that change something are still shown, because the demo shows what WeManageIt can do. Using one answers *This is a read-only demo with sample data, so nothing can be changed here*.

The [welcome page](ONBOARDING.md), What's New and the tours do not open by themselves, because a demo cannot remember who has seen them. They are in the Help menu, and the banner's **Take the Tour** shows [the main pages](ONBOARDING.md#the-main-pages).

## What keeps it safe

- **Only reads are answered.** A gate in front of Core refuses every method but `GET` and `HEAD`, request bodies and sockets. It answers a read only when that read is on a reviewed list (`internal/demo/reads.txt`), so a new part of WeManageIt stays closed until somebody has looked at it. Reads that would return a credential, download in bulk or ask another system are not on the list. Cookies and keys are dropped before Core sees the request.
- **The database refuses writes.** After the sample data is made, every database session is read-only, so PostgreSQL itself refuses a change whichever part of Core tries it.
- **Nothing runs.** No schedules, executions, monitors, notifications, plugins or AI calls. The servers are simulated inside the process.
- **Nothing is reached.** Every connection Core can open goes through one guard, which refuses all of them in a demo: by name or by address, to databases, brokers, directories and servers alike. Name lookups are refused too, and no other program can be started. `compose.demo.yaml` adds the outer wall: the demo is on an internal network with no route out, and its database has no network at all.
- **There is nothing to steal.** The vault's key is random, lives in memory and is gone after a restart. No account has a usable password.
- **One visitor cannot shut out the others.** Each visitor may make a limited number of requests a minute and 12 at once, an IPv6 visitor counted by their /64 network. An answer that takes longer than 20 seconds is given up, and a visitor who reads it too slowly is cut off. When very many visitors come, the demo forgets the ones seen longest ago and still lets new ones in.
- **The reset is on a timer only.** The demo ends itself when the time comes and Docker starts it again. No request can cause it.
- **It cannot harm a real installation.** A demo erases its database when it starts, so it only accepts an empty one or one that an earlier demo marked as its own. An ordinary Core refuses a demo's database.

Keep the demo on a host of its own, or at least away from your real installation's networks and volumes.

## Screenshots for docs

Take documentation pictures from a demo and not from a real installation, so no real name or address appears in them. The IDs in the sample data stay the same after a reset, so a link into the demo keeps working.
