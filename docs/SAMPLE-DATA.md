# Sample data

Sample data lets an administrator look around a complete WeManageIt before connecting anything: invented servers, monitors, incidents, Work issues and docs. It is read-only and never mixes with your own data.

## Look around

1. Open **Settings → Updates & Platform → Sample Data** and choose **Make Sample Data**. It takes a minute or two.
2. Choose **Explore With Sample Data**. Your browser now shows the sample data, with a banner on every page.
3. Choose **Leave Sample Data** in the banner to go back to your own installation.

Only the browser that opened it sees the sample data. Everyone else, your other browsers included, keeps working with the real installation, which runs on as usual.

## Remove it

Choose **Remove Sample Data** on the same card. Sample data also removes itself after two hours without use and when Core restarts.

## How it is kept apart

- The data is in a database schema of its own, named after Core's with `_sample` added. Removing the sample data drops that schema. Core only drops one that carries the sample data's own marker.
- A second process serves it, started from the same program as the read-only [demo](DEMO.md). It gets the database's address and nothing else of Core's settings: not `master.key`, not the Docker socket's address, no other secret. It refuses every change and reaches no other system.
- Your browser is let in by a cookie with a random value that is made for each start and given only to administrators. It is not your session, and your session is not passed on.
- While you look at sample data, Core refuses every change your browser sends, so nothing meant as a try-out can reach your real servers.

Making and removing sample data are in the audit log as `sample-data.start` and `sample-data.remove`.

## Where it is not available

- With [high availability](HIGH-AVAILABILITY.md), because the second process runs beside one Core only.
- In the [standalone apps](EDITIONS.md), because it shows the full WeManageIt.
- When the database user may not create schemas. The card says so.

The second process uses memory of its own while it is on, so remove it on a small host when you are done.

## API

| Method | Path | What it does |
|---|---|---|
| GET | `/api/sample-data` | Its state: `off`, `starting`, `ready` or `failed` |
| POST | `/api/sample-data` | Make it |
| POST | `/api/sample-data/enter` | Show it in this browser |
| DELETE | `/api/sample-data` | Remove it |

All of them are for administrators.
