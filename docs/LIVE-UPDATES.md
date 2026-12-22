# Live updates

Open pages and dialogs update themselves when what they show changes, so nobody closes and reopens a window to see the result of a dry run, a run, a scan or someone else's edit. Core streams small change events to the browser. Each event says what changed, never the data, and the view fetches the data again through the API, with its usual permission checks.

## What publishes a change

Changes are published with PostgreSQL `NOTIFY` on the channel `wmi_live:<schema>`. Every Core that shares the database listens, so a change reaches every browser, whichever Core, worker or agent made it. Events for API writes and [Server state](#server-state) go through Core's Valkey ([CACHE.md](CACHE.md)) instead, falling back to `NOTIFY` while it is unreachable; background writes still use `NOTIFY`.

| Source | Event |
|---|---|
| Every successful API write (`POST`, `PUT`, `PATCH`, `DELETE` under `/api/`), once it has been served | `{kind: "api", id: <path without /api>}`, such as `/vulnerabilities/plans/<id>/review` |
| An execution's state changes (queued, running, succeeded, failed, cancelled), from a trigger on `jobs`. Output does not publish | `{kind: "job", id: <execution>, resource: <what it works on>}` |
| Remediation plans and runs, from triggers on `vuln_plans` and `vuln_runs` | `api` events for `/vulnerabilities/plans/<id>` and `/vulnerabilities/runs/<id>`; a run also publishes its plan |
| Findings, from a statement trigger on `vuln_findings` (scans and fix checks change many at once) | One `api` event for `/vulnerabilities/findings` per statement |
| Observe's background work, from `live.Publish` in the observability module (see below) | `api` events under `/observe/` |
| A Server's cached containers, images, volumes, networks or host facts change, found by a refresh of the [state cache](CACHE.md) | `{kind: "state", id: "/environments/<id>/<kind>", resource: <kind>}` (see below) |

Writes the API does not see (background work) need a trigger, or a call to `live.Publish(ctx, tx, path)` inside the writing transaction. Work that changes the same thing often publishes it at most once every 5 seconds, with a change inside that window published when it ends, so none is lost. `NOTIFY` is transactional, so nothing is published for a change that rolls back. Signing in and out, step-up and search's own bookkeeping publish nothing.

### Observe

Every Observe API write publishes its own path, such as `/observe/silences/<id>`. Background work publishes:

| Change | Path | How often |
|---|---|---|
| A rule instance appears, goes, changes state or is silenced, or the rule's error changes (evaluator) | `/observe/rules/<uid>`, and `/observe/slos/<id>` for an SLO's burn rules | Only on a change, at most every 5 s per rule |
| An SLO is saved or deleted (its burn rules change) | `/observe/rules` | In the same transaction |
| A data source's health changes (checks every 5 minutes) | `/observe/datasources/<uid>` | Only on a change |
| A scrape finds a target up, down or failing differently | `/observe/scrape-jobs/<id>` | Only on a change, at most every 5 s per job |
| An ingest token is used (recorded at most once a minute per token) | `/observe/ingest-tokens` | At most every 5 s |
| Silences end, snapshots expire (hourly) | `/observe/silences`, `/observe/snapshots` | When any did |
| Settings are saved, including when a history copy ends | `/observe/settings` and `/observe/storage` | Each save |
| A history copy to a new store progresses | `/observe/storage` (`migrationProgress` in `GET /observe/storage`) | At most every 5 s |
| A Grafana migration finishes reading | `/observe/migrations/<id>` | Once |

Pages subscribe by area: `api:/observe/rules`, `api:/observe/silences`, `api:/observe/slos`, `api:/observe/datasources`, `api:/observe/correlations`, `api:/observe/snapshots`, `api:/observe/history`, `api:/observe/agent-logs`, `api:/observe/ingest-tokens`, `api:/observe/scrape-jobs`, `api:/observe/settings` and `api:/observe/storage`; one record's views use `api:/observe/<area>/<id>`. Copy progress is kept by the Core running the copy.

### Server state

Core keeps each Server's containers, images, volumes, networks and host facts in its [state cache](CACHE.md) and refreshes them in the background. When a refresh finds a difference (ignoring a container's uptime text), it publishes through Valkey to every Core:

```json
{"kind":"state","id":"/environments/<id>/containers","resource":"containers"}
```

`resource` is `containers`, `images`, `volumes`, `networks` or `host`, and `id` is the API path, without `/api`, that serves it. `host` stands for `/environments/<id>/host` and the engine health. A state event goes only to people who may `GET` its path, checked like an `api` event. A page follows it by refetching that path, and the answer's `X-WMI-State-Age` header says how old the state is.

## The stream

`GET /api/events` is a Server-Sent Events stream for a signed-in person:

- `open` when it starts, and a `retry` of 3 seconds.
- `change` with a JSON list of events, gathered over 250 ms so a burst of changes arrives once and without duplicates.
- `resync` when changes may have been missed: Core's listening connection reconnected, or the stream fell behind. Every view fetches again.
- A keepalive comment every 15 seconds.

Each person hears only what they may read:

- `api` events for paths they may `GET`. For a path that is only written to, such as `…/review`, the nearest parent path that can be read decides.
- `state` events for the same paths as `api` events.
- `job` events for administrators, and for whoever started the execution.

Verdicts are remembered for 30 seconds per stream. A person may hold 4 streams, and a Core 512. Streams end after 30 minutes and the browser reconnects. Streams are re-checked with terminals and other live sockets, and close as soon as their person is suspended, signed out everywhere or loses the role that opened them.

With [high availability](HIGH-AVAILABILITY.md), standbys forward the stream to the active Core without buffering it, and the active Core listens. After a takeover, browsers reconnect to the new active Core and fetch everything again. A reverse proxy in front of Core must not buffer `text/event-stream`. Core sends `X-Accel-Buffering: no` for nginx.

## In the web app

`web/src/lib/live.ts` keeps one stream per browser tab, opened when the first view subscribes. It closes when the tab has been hidden for a minute and reopens when the tab is shown again. Views subscribe with `useLive(keys, reload, { dirty })`:

- `api:/vulnerabilities/plans/<id>`: an API path and everything below it.
- `job:<id>`: one execution. `job@<resource>`: executions working on a resource.
- A key ending in `*` matches by prefix.

`reload` is debounced and runs one at a time. While the stream is down (refused, buffered by a proxy, or still connecting after 10 seconds), views poll every 15 seconds instead.

Pages that refresh on a timer (the refresh interval in **Settings → General → Workspace**, a running execution's progress, clocks and "updated 4s ago" labels) pause while their browser tab is hidden, so a tab left open in the background sends no requests. When you come back to the tab, anything that fell due while it was hidden refreshes at once, then the usual interval carries on. In code, use `poll(fn, ms)` (inside an effect) or `usePoll(fn, ms)` from `web/src/lib/poll.ts` rather than `setInterval`. Two screens keep polling in the background on purpose: the database maintenance screen and the Core upgrade screen, which wait for Core to restart and reload the tab into the new version as soon as it answers.

These refreshes are quiet: they do not show the loading bar under the header or a spinner in a button. The bar is for pages you open and actions you start (see [Loading States](../DESIGN.md#loading-states)).

When a view holds unsaved input, `dirty` returns true. A change then does not overwrite the input; `LiveNotice` says the view was updated elsewhere and offers **Reload**.

Each page's code loads the first time the page is opened, so the first visit is quick: the sign-in page, the workspace's frame and Overview come first, and other pages follow when you go to them. While a page's code loads, its skeleton takes its place at once, so the footer stays at the bottom, and is drawn after a short pause, so a page that loads at once does not flash one. A list or table still loading its data shows grey placeholder rows, under the table's real column headings where it has them, so the page does not jump when the rows arrive. The placeholders sweep gently and stand still with **Reduce motion**; screen readers hear "Loading".

When a page or dialog fails to draw what it fetched, an error boundary (`web/src/components/ErrorBoundary.tsx`) shows **Something Went Wrong** with the error, **Try Again**, **Reload Page** and **Copy Details** in its place. The navigation, header and command palette keep working, and moving to another page clears it. When the cause is a web app older than the running Core, it says **New Version Available** and offers **Reload Page**.

## List states

A list or a count says only what Core has answered:

| State | What you see |
| --- | --- |
| Loading | Placeholder rows. A count reads "…", never 0. |
| Empty | "No … yet" or an invitation to add the first one, only after Core answered that there is nothing. |
| Not configured | What to set up first, where a page needs something before it can show data. |
| Error | The error and **Retry**. A count reads "Unknown". |
| Updating | The previous rows stay, with "Updating…" and the time they were read, until the new ones arrive. |
| Out of date | A read failed: the last good rows stay, with the error, the time they were read and **Retry**. |

When you change a page, tab or filter while an answer is still on its way, that answer is dropped when it arrives, so an older search never replaces a newer one. Rows of the previous filter stay while the new filter is read; if that read fails, they are removed, because they do not answer the new question. The state is announced to screen readers.

These pages work this way: Operations Overview, Containers, Images, Networks, Volumes, Hosts, Compose Stacks, Environments, Git Repositories, Vulnerabilities, the Marketplace, Security Reports and a website's Assets.

In code, `web/src/lib/liststate.ts` holds the model and `web/src/components/ListState.tsx` draws it:

- `useList(path)` reads through the [page cache](#page-cache). Use it for most lists.
- `useRead(key, load, options)` is for one view's own query, such as a filtered search: it aborts the previous request, drops late answers, and takes a `delay` and a `timeout`.
- `useKnownList(known, path)` is for a list the app's frame hands to the page, which may be empty only because it has not been read.
- `<ListState read loading empty>` draws the state around the rows, and `knownCount(read, n)` a count.

Tests: `web/src/lib/liststate.test.ts`, `web/src/components/ListState.test.tsx`, `web/src/modules/list-pages.test.tsx`, and `npm run test:list-states` in a browser, with delayed and failed answers.

## Page cache

Pages you have opened stay in the browser while you move around the app. Going back to Containers, Images, Volumes, Networks or Hosts shows the page at once, without placeholder rows, and a list comes back as you left it: its filters, sort, page and scroll position. The Containers list no longer reads on the refresh interval in **Settings → General → Workspace**; it follows changes instead. The page is read again only when something says it changed, and then quietly in place: no loading bar, and what you selected, opened, typed or filtered stays.

What makes a page read again:

- A change on the live stream that covers it: a write through the API (yours or someone else's), or a [Server state](#server-state) event that says the Server's containers, images, volumes, networks or host facts really changed. A write to a Server covers all of that Server's pages, because Core forgets its state after it. A change to containers also covers the Images and Volumes pages and the Server's health, which count containers.
- The stream missing changes (it reconnected, or Core asked every view to read again).
- Age, as a fallback: a Server's state is read again after 2 minutes on screen even with no change (1 minute while the live stream is down), which also keeps Core refreshing it. Data no signal covers is read again after 30 seconds, or as its page says. The API catalogue is kept for an hour.
- While the live stream is down, coming back to the window.

A page you are not looking at, or in a hidden tab, is only marked as changed and reads when you open it or show the tab. Two pages that need the same data share one request. After your own action (create, start, stop, remove), the page reads at once, so you see the change without waiting for the event.

**As Of.** When Core answers from its [state cache](CACHE.md) with a state more than a minute old, or its last read of the Server failed, the page says so quietly under its toolbar: "As Of 14:03", with the Server's problem when there is one. When a read fails and the page still shows what it had, it shows the error and "As Of" the last good read. A Server Core has never read yet (503 with `Retry-After`) shows **Waiting For The Server…** with placeholder rows, and the page tries again by itself; it is not an error. The time follows your [Date and time](DATE-TIME.md) settings, and the "?" beside it explains where the state comes from ([Server state cache](CACHE.md)).

**What can be out of date, and for how long.** A Server's pages follow its state cache, which Core refreshes every 15 seconds while someone looks at them, so a change on the Server usually shows within about 15 seconds. If the live stream cannot reach the browser (a proxy that buffers it), a page on screen reads again after a minute and when you come back to the window. Measured volume sizes are read again only when you ask, or after a change to volumes.

**Privacy.** The cache is held in memory only, never written to disk. Each entry is kept for the signed-in person (with their role) and Automation workspace. It is dropped when you sign out, when someone else signs in, when your role changes, and when roles, groups, permissions or elevations change. It holds at most 200 reads and about 8 MB; the least recently used go first.

In code: `useCached(path)` in `web/src/lib/pagecache.ts` reads through the cache and returns the data, the error, `waiting`, and the state headers; `cachedRead(path)` does the same outside a component. `useRemembered` and `useScrollMemory` in `web/src/lib/remember.ts` keep a page's filters and scroll position. `StateAge` (`web/src/components/StateAge.tsx`) shows **As Of** and **Waiting For The Server**; the time is formatted in `web/src/lib/asof.ts` through the shared formatter `web/src/lib/datetime.ts`. `useLive` keys that start with `api:` follow `state` events too.

**Still polling, and why:** Service Logs and a container's logs follow the log while it is open (every 3 seconds); a container's statistics; Monitoring usage; Overview's counts and the attention list; the notification bell, active freezes and instance health; and the Server list in the app's frame (`/environments`, `/settings`), whose last-seen times change without an event. All pause while the tab is hidden. Every environment's health is checked in the background too ([Environment health](#environment-health)).

The desktop client keeps a page cache of its own for Containers, Images, Volumes, Networks, Compose Stacks and a Server's page, with the same rules for what makes a page read again, **As Of** and **Waiting For The Server** ([DESKTOP.md](DESKTOP.md#page-cache-and-as-of)).

## Environment health

The app checks every environment's health in the background, for the Infrastructure overview, **Environments** and a Server's page. Each environment is checked on its own and shows as soon as it answers. A slow or unreachable one never holds up the page, the **Refresh** button or another environment.

- An environment that answers is checked every refresh interval, through the page cache above.
- One that does not answer shows **Unreachable** with the reason, and keeps its last known figures with the time they were read. It is checked again after 30 seconds, then after 1, 2 and 4 minutes, and from then on every 5 minutes. The first answer starts over.
- **Refresh** checks every environment at once, whatever its wait.
- Checks rest while the tab is hidden.

Administrators set the limits in **Settings → General → Workspace**: **Health Check Timeout** (5 seconds by default), **First Retry of an Unreachable Environment** (30 seconds) and **Longest Retry Wait** (300 seconds). An environment that answers more slowly than the timeout shows as unreachable until Core has its answer, so raise the timeout for slow links. Retries happen on the refresh interval, so a wait is never shorter than that interval.

In code: `web/src/lib/healthpoll.ts`; the route is described under [Environment health](API.md#environment-health) in the API guide.

## Errors and request IDs

When Core refuses or fails a request, the error message on the page ends with a smaller **Request ID** line and **Copy**. Where the error is a short line instead (a field's status, an upload in a list, a dashboard panel or variable, the command palette's notice), the ID follows the message in brackets: "(Request ID: …)". This holds on the File Share page, shared run links and searches too. Core names every request it answers (the `X-Request-ID` response header, and `request_id` in its JSON error body) and writes the same ID in its log, so quoting it in a bug report, or searching Core's log for it, finds exactly that request. A Core older than this web app sends no ID, and the message shows without one.

The web app also reports errors it did not handle itself to Core, which logs them: errors no code caught, promises nobody waited for, and the render errors that show **Something Went Wrong**. A report holds the error's message and stack, the components it happened in, the page (its path and the page's name only; never what follows `?`, record IDs or a shared link's token), the browser's user agent and the web app's build. Reports are sent only while someone is signed in, each distinct error once, and at most five per page load; a Core without the endpoint turns reporting off until the page is loaded again. They are also logged to the browser console. Core writes each report to its own log as a `warn` line named `Client error` with the person and request ID, not to the audit trail, which is for what people did ([Logs](LOGS.md)). In code: `web/src/lib/report.ts`, whose `CLIENT_ERRORS_PATH` (`POST /api/client-errors`) is the endpoint.

## What follows changes

- **Vulnerabilities:** the counts; the Remediation plan list; the open plan, which is fetched again when it opens and when it changes (dry run, run, review, approval, edit), with its runs; a finding and its fixes. The plan's override and substitutions, and a finding's workflow fields, keep unsaved input and offer Reload.
- **Execution Progress:** reads the execution again whenever its state changes, as well as polling its output while it runs.
- **Pages that start an execution** follow it and their own API area while the execution runs and after it ends.

- **Observe:** every page. Lists follow their area; an open rule follows its instances and history; an SLO's row follows its report; the Targets dialog follows its scrape job; Storage follows a store switch and a copy's progress; Explore and the browsers follow data sources and store switches. Edit dialogs (rules, silences, SLOs, data sources, correlations, agent collection, scrape jobs, retention, store) take a change made elsewhere while unedited, and while edited keep the input and offer **Reload**; they say so when their record is deleted. Records with a version (all but silences and the store) save with the version they started from, so a change made meanwhile is refused, not overwritten. In code, `useLoad(load, deps, { keys, dirty })` and `useLiveForm` in `web/src/modules/observe/pages/common.tsx`. Ingestion's write counters are read again every 15 seconds, since every write changes them. **Collectors** follows add-on installs and token use.
- **Other areas:** many other pages and dialogs follow their own API area the same way, among them the Core add-on pages (OpenBao, step-ca), **Cost**, the **Change Calendar** and its freeze dialog, **Runbooks** and their panels on incidents, Servers and Stacks, and an open incident. Those with unsaved input keep it and offer **Reload**.

Pages not yet listed move to live updates module by module.

## Inside WeManageIt Desktop

WeManageIt Desktop shows web pages inside its window and serves them itself, so a page cannot open `/api/events` directly. The desktop replaces `EventSource` in the page with one it feeds: it follows the stream for the page, with its own sign-in, and hands each event over. `lib/live.ts` works unchanged. The page also runs in embedded mode (`lib/embed.ts`): no sidebar, top bar or footer, and the desktop's theme. WebSockets are not bridged.
