# Sample data

Sample data lets an administrator look around a complete WeManageIt before connecting anything: invented servers, monitors, incidents, Work issues and docs. It is read-only and never mixes with your own data.

## Look around

1. Open **Settings → Updates & Platform → Sample Data** and choose **Make Sample Data**. It takes a minute or two.
2. Choose **Explore with Sample Data**. Your browser now shows the sample data, with a banner on every page.
3. Choose **Leave Sample Data** in the banner to go back to your own installation.

Only the browser that opened it sees the sample data. Everyone else, your other browsers included, keeps working with the real installation, which runs on as usual.

## Remove it

Choose **Remove Sample Data** on the same card. Sample data also removes itself after two hours without use and when Core restarts.

## How it is kept apart

- **The data has its own database schema**, named after Core's with `_sample` added, and a second one for its metrics and logs. Removing the sample data drops both. Core only drops a schema that carries the sample data's own marker.
- **It has its own database role**, `wmi_sample_` and a code. The role owns those two schemas and has no privilege on anything else: it cannot read or change Core's tables, and cannot make roles, databases, schemas or extensions. Core makes it with a new random password each time and drops it with the sample data.
- **A second process serves it**, started from the same program as the read-only [demo](DEMO.md). It is told the database's address with that role's name and password, and nothing else of Core's settings: not Core's database password, not `master.key`, not the Docker socket's address, no other secret.
- **It opens no network connection** but the one to the database. Every other connection is refused inside the process, and it can start no programs. It has no port either: Core reaches it over a Unix socket in a directory that only Core's own user can open.
- **Your browser is let in by a cookie** with a random value that is made for each start and given only to platform administrators. It is not your session, and your session is not passed on.
- **Nothing you try out reaches your servers.** While you look at sample data, Core refuses every change your browser sends.

### What this does not promise

The second process runs in Core's container as Core's user. The points above keep sample data and real data apart and limit what a fault in the sample data can do. They are not a wall against somebody who can already run code as Core.

The role shares a database server with Core. Like every role it can see the names of databases, roles and tables, though not what is in them, and it can use the server's named locks and notification channels.

### Backups

Core's own [backups](BACKUPS.md) hold Core's schema only, so sample data is never in them. The installer's copy for an upgrade trial leaves it out too. A `pg_dump` of the whole database that you run yourself includes it while it exists: add `--exclude-schema='*_sample*'`, or remove the sample data first.

Making and removing sample data are in the audit log as `sample-data.start` and `sample-data.remove`.

## Where it is not available

- With [high availability](HIGH-AVAILABILITY.md), because the second process runs beside one Core only.
- In the [standalone apps](EDITIONS.md), because it shows the full WeManageIt.
- When Core's database user may not create roles and schemas. The user of the bundled database may. For another database, run as its administrator: `ALTER ROLE <Core's role> CREATEROLE; GRANT CREATE ON DATABASE <database> TO <Core's role>;`. The card says so when this is missing.

The second process uses memory of its own while it is on, so remove it on a small host when you are done. Its search finds words and parts of words, but does not forgive typing mistakes as Core's can.

## API

| Method | Path | What it does |
|---|---|---|
| GET | `/api/sample-data` | Its state: `off`, `starting`, `ready` or `failed` |
| POST | `/api/sample-data` | Make it |
| POST | `/api/sample-data/enter` | Show it in this browser |
| DELETE | `/api/sample-data` | Remove it |

All of them are for platform administrators. In an installation with [tenants](TENANCY.md), a tenant's administrators cannot use them.
