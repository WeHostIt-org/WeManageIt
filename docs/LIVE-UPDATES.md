# Live updates

Open pages and dialogs update themselves when what they show changes, so nobody closes and reopens a window to see the result of a dry run, a run, a scan or someone else's edit. Core streams small change events to the browser. Each event says what changed, never the data, and the view fetches the data again through the API, with its usual permission checks.

## What publishes a change

Changes are published with PostgreSQL `NOTIFY` on the channel `wmi_live:<schema>`. Every Core that shares the database listens, so a change reaches every browser, whichever Core, worker or agent made it.

| Source | Event |
|---|---|
| Every successful API write (`POST`, `PUT`, `PATCH`, `DELETE` under `/api/`), once it has been served | `{kind: "api", id: <path without /api>}`, such as `/vulnerabilities/plans/<id>/review` |
| An execution's state changes (queued, running, succeeded, failed, cancelled), from a trigger on `jobs`. Output does not publish | `{kind: "job", id: <execution>, resource: <what it works on>}` |
| Remediation plans and runs, from triggers on `vuln_plans` and `vuln_runs` | `api` events for `/vulnerabilities/plans/<id>` and `/vulnerabilities/runs/<id>`; a run also publishes its plan |
| Findings, from a statement trigger on `vuln_findings` (scans and fix checks change many at once) | One `api` event for `/vulnerabilities/findings` per statement |

Writes the API does not see (background work) need a trigger, or a call to `live.Publish(ctx, tx, path)` inside the writing transaction. `NOTIFY` is transactional, so nothing is published for a change that rolls back. Signing in and out, step-up and search's own bookkeeping publish nothing.

## The stream

`GET /api/events` is a Server-Sent Events stream for a signed-in person:

- `open` when it starts, and a `retry` of 3 seconds.
- `change` with a JSON list of events, gathered over 250 ms so a burst of changes arrives once and without duplicates.
- `resync` when changes may have been missed: Core's listening connection reconnected, or the stream fell behind. Every view fetches again.
- A keepalive comment every 15 seconds.

Each person hears only what they may read:

- `api` events for paths they may `GET`. For a path that is only written to, such as `…/review`, the nearest parent path that can be read decides.
- `job` events for administrators, and for whoever started the execution.

Verdicts are remembered for 30 seconds per stream. A person may hold 4 streams, and a Core 512. Streams end after 30 minutes and the browser reconnects. Streams are re-checked with terminals and other live sockets, and close as soon as their person is suspended, signed out everywhere or loses the role that opened them.

With [high availability](HIGH-AVAILABILITY.md), standbys forward the stream to the active Core without buffering it, and the active Core listens. After a takeover, browsers reconnect to the new active Core and fetch everything again. A reverse proxy in front of Core must not buffer `text/event-stream`. Core sends `X-Accel-Buffering: no` for nginx.

## In the web app

`web/src/lib/live.ts` keeps one stream per browser tab, opened when the first view subscribes. It closes when the tab has been hidden for a minute and reopens when the tab is shown again. Views subscribe with `useLive(keys, reload, { dirty })`:

- `api:/vulnerabilities/plans/<id>`: an API path and everything below it.
- `job:<id>`: one execution. `job@<resource>`: executions working on a resource.
- A key ending in `*` matches by prefix.

`reload` is debounced and runs one at a time. While the stream is down (refused, buffered by a proxy, or still connecting after 10 seconds), views poll every 15 seconds instead.

When a view holds unsaved input, `dirty` returns true. A change then does not overwrite the input; `LiveNotice` says the view was updated elsewhere and offers **Reload**.

## What follows changes

- **Vulnerabilities:** the counts; the Remediation plan list; the open plan, which is fetched again when it opens and when it changes (dry run, run, review, approval, edit), with its runs; a finding and its fixes. The plan's override and substitutions, and a finding's workflow fields, keep unsaved input and offer Reload.
- **Execution Progress:** reads the execution again whenever its state changes, as well as polling its output while it runs.
- **Pages that start an execution** follow it and their own API area while the execution runs and after it ends.

Other dialogs move to live updates module by module.
