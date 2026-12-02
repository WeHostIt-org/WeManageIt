# Editions

WeManageIt runs as the full product or as one of four standalone apps. Each is an edition of the same server: one binary, one database schema, with the edition chosen when Core starts. An edition decides which parts of WeManageIt serve their API routes and run background work; everything else stays installed but inactive.

## The Five Editions

| Edition (`WMI_EDITION`) | Product | What it is |
|---|---|---|
| `full` | WeManageIt | Everything. This is the default. |
| `status` | WeMonitorIt, the Status edition of WeManageIt | Uptime monitors, status pages and vantage points |
| `observe` | WeObserveIt, the Observe edition of WeManageIt | Metrics, logs, traces and profiles, with dashboards |
| `vulnerabilities` | WeSecureIt, the Vulnerabilities edition of WeManageIt | Vulnerability scans of servers, containers and registries, the software inventory and remediation |
| `backup` | WeRecoverIt, the Backup edition of WeManageIt | Backup policies, repositories and restores of your servers' data |

Every edition also includes what any of them needs to run: sign-in, users and security, the audit trail, settings, executions with their procedures and schedules, live updates, alerts and notification channels, Core's own metrics, logs, traces, certificates, health and replicas, upgrades, the API, and Core's own database snapshots. The standalone apps that work with servers also include server enrollment through the agent.

## Choosing an Edition

Set `WMI_EDITION` in Core's environment to one of the IDs above. When it is not set, Core runs the edition its image was built for, which is `full` for every image published today. An unknown value stops Core at startup with an error that lists the valid IDs.

Advanced: `WMI_MODULES` adds modules to a standalone edition, as a comma-separated list of module IDs (such as `containers,hosts`); unknown IDs stop Core at startup.

## Switching Editions

All editions share one database schema: every edition runs every database migration. You can therefore switch an installation from one edition to another on the same database, for example from WeMonitorIt to full WeManageIt, by changing `WMI_EDITION` (or the image) and restarting Core.

Data that belongs to parts an edition does not run stays in the database, untouched but inactive: its API routes are not served and its background work does not run. For example, change-calendar freeze windows do not hold up executions in an edition without the change calendar. Switching back to an edition that includes those parts makes the data active again.

## What Clients See

Before sign-in, `GET /api/auth/status` says which edition Core runs: `edition` (the ID), `product` (the product name), `family` (always WeManageIt) and `modules` (the sorted IDs of the parts it serves). The OpenAPI contract at `GET /api/openapi.json` and the API key scopes list only what the edition serves.

## Availability

The standalone apps' images and Compose files are not published yet. Until they are, every published image runs the full edition unless you set `WMI_EDITION`. The web app and WeManageIt Desktop do not yet hide the pages of parts a standalone edition does not run; those pages show errors because their API routes are not served.
