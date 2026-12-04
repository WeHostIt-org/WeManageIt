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

## In the Web App

The web app reads the edition from `GET /api/auth/status` and shows a standalone app as its own product. With the full edition nothing changes.

- **Name.** The sidebar, the loading screen and the window title show the app's name, such as WeMonitorIt, with "Part Of WeManageIt" under it.
- **Sign-in and first-run setup.** The sign-in page shows the app's name. First-run setup reads "Set Up WeRecoverIt" (for example) and asks for the setup token from the server's log to create the first administrator.
- **Navigation.** The sidebar, the area menu and the command palette list only the pages of the parts the app runs. The app opens on its own main page: Monitors in WeMonitorIt, Dashboards in WeObserveIt, Vulnerabilities in WeSecureIt and Backups in WeRecoverIt (Servers for people who are not administrators). Automation workspaces, Websites, File Sharing and guest sign-ins for apps are not part of any standalone app; users, groups, sign-in providers and the rest of Identity & Access stay.
- **Not Included.** A link to a page the app does not run, such as a bookmark from the full WeManageIt, shows a Not Included card in the page's place instead of an error, with a link to this guide and a button back to the app's main page. Controls the app leaves out say so in the same way: monitor types for stacks, Kubernetes and Swarm in WeMonitorIt, and the backup policies on the Backups page of apps other than WeRecoverIt, which keep Core's own database snapshots.
- **About.** Settings has an About category with one card: what the app runs, that it is part of WeManageIt, and that you can move to the full WeManageIt on the same database (see [Switching Editions](#switching-editions)). The card only informs; nothing in it changes the installation.
- **Settings.** Cards and links for parts the app does not run are left out, such as Automation workspaces, Configuration as Code, Teleport, Flows and Search.

## Availability

The standalone apps' images and Compose files are not published yet. Until they are, every published image runs the full edition unless you set `WMI_EDITION`. WeManageIt Desktop does not yet trim its sidebar for a standalone edition; pages of parts the edition does not run show errors there because their API routes are not served.
