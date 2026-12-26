# Editions

WeManageIt runs as the full product or as one of four standalone apps. Each is an edition of the same server: one binary, one database schema, with the edition chosen when Core starts. An edition decides which parts of WeManageIt serve their API routes and run background work; everything else stays installed but inactive.

## The Five Editions

| Edition (`WMI_EDITION`) | Product | What it is |
|---|---|---|
| `full` | WeManageIt | Everything, including [Remote Access](REMOTE-ACCESS.md) (see [Remote Access in the editions](#remote-access-in-the-editions)) and [Infrastructure as code](IAC.md). This is the default. |
| `status` | WeMonitorIt, the Status edition of WeManageIt | Uptime monitors, status pages, vantage points, the Start page, and [incidents](INCIDENTS.md) with on-call schedules, escalation policies and paging |
| `observe` | WeObserveIt, the Observe edition of WeManageIt | Metrics, logs and traces, with dashboards, alert rules, [host health](HOST-HEALTH.md), [right-sizing](RIGHT-SIZING.md) recommendations, external data sources, [Network Quality](NETWORK-QUALITY.md), [Web Analytics](WEB-ANALYTICS.md) and [Errors](ERROR-TRACKING.md) |
| `vulnerabilities` | WeSecureIt, the Vulnerabilities edition of WeManageIt | Vulnerability scans of servers, containers and registries, the software inventory, [Supply Chain](SUPPLY-CHAIN.md), remediation, [Update Proposals](UPDATE-PROPOSALS.md) for Servers' containers, [CrowdSec](CROWDSEC.md), read-only [Firewall Management](FIREWALL.md), [Detections](DETECTIONS.md), [File Integrity](FILE-INTEGRITY.md), [Cases](CASES.md), [Assessments](ASSESSMENTS.md), [Hunt](HUNTING.md), [Secret Scanning](SECRET-SCANNING.md) findings (the scanner needs Observe), [Secrets](SECRETS.md) and [Security Reports](SECURITY-REPORTS.md): all of [Security analytics](SECURITY-ANALYTICS.md), with its retention and `wmi security` commands (its MCP tools are in the full edition, which serves MCP) |
| `backup` | WeRecoverIt, the Backup edition of WeManageIt | Backup policies, repositories and restores of your servers' data |

Every edition also includes what any of them needs to run: sign-in, users and security (with the report of how each network path is encrypted), the audit trail, settings, executions with their procedures and schedules, live updates, alerts and notification channels, [ChatOps](CHATOPS.md) (with the commands whose modules the edition has), Core's own metrics, logs, traces, certificates, health and replicas, upgrades, the API, and Core's own database snapshots. The standalone apps that work with servers also include server enrollment through the agent.

## Choosing an Edition

Set `WMI_EDITION` in Core's environment to one of the IDs above. When it is not set (or empty), Core runs the edition its image was built for: `full` for the `server` image, `status` for the `wemonitorit` image, `observe` for the `weobserveit` image, `vulnerabilities` for the `wesecureit` image, `backup` for the `werecoverit` image. An unknown value stops Core at startup with an error that lists the valid IDs.

Each standalone app has its own image and Compose file, released with the server under the same version and the same signed manifest:

| App | Image | Compose file | Guide |
|---|---|---|---|
| WeMonitorIt | `wemonitorit` | `compose.status.yaml` | [Installing WeMonitorIt](WEMONITORIT.md) |
| WeObserveIt | `weobserveit` | `compose.observe.yaml` | [Installing WeObserveIt](WEOBSERVEIT.md) |
| WeSecureIt | `wesecureit` | `compose.vulnerabilities.yaml` | [Installing WeSecureIt](WESECUREIT.md) |
| WeRecoverIt | `werecoverit` | `compose.backup.yaml` | [Installing WeRecoverIt](WERECOVERIT.md) |

An app's image is the server's, built for its edition: the same Core, without the tools only the full WeManageIt uses (Trivy, Helm, kubectl and omnictl); WeSecureIt's image keeps Trivy, which its scans run. The in-app upgrade of a standalone app installs the newest signed image of the same app. Agents use the same `agent` image in every edition; it carries restic and rclone for backups.

Advanced: `WMI_MODULES` adds modules to a standalone edition, as a comma-separated list of module IDs (such as `containers,hosts`); unknown IDs stop Core at startup. A module that needs one of the left-out tools, such as `vulnerabilities` (Trivy, which only the `server` and `wesecureit` images carry) or `kubernetes` (Helm and kubectl), needs an image that has it. Only the four apps as published are documented and tested.

## Switching Editions

All editions share one database schema: every edition runs every database migration. You can therefore switch an installation from one edition to another on the same database, for example from WeMonitorIt to full WeManageIt, by changing `WMI_EDITION` (or the image) and restarting Core.

Data that belongs to parts an edition does not run stays in the database, untouched but inactive: its API routes are not served and its background work does not run. For example, change-calendar freeze windows do not hold up executions in an edition without the change calendar. Switching back to an edition that includes those parts makes the data active again.

**Moving up** (from a standalone app to the full WeManageIt) needs nothing more: switch the image to `server` (or set `WMI_EDITION=full`) and restart. Everything the app kept works as before, and the full WeManageIt's other parts start empty. [Installing WeMonitorIt](WEMONITORIT.md#move-to-the-full-wemanageit), [Installing WeObserveIt](WEOBSERVEIT.md#move-to-the-full-wemanageit), [Installing WeSecureIt](WESECUREIT.md#move-to-the-full-wemanageit) and [Installing WeRecoverIt](WERECOVERIT.md#move-to-the-full-wemanageit) walk through it with Compose.

**Moving down** (from the full WeManageIt, or from an app with more parts, to a standalone app) is allowed, but warns. Core records the edition it runs in the database (the `edition` setting). When a standalone app starts on a database that holds data of parts it does not run, such as Compose stacks, Kubernetes clusters, uptime monitors, risk acceptances and other vulnerability exceptions, Actions, Core add-ons, Flows or workspaces, Core:

- logs a warning at start-up that names those parts and the edition the database last ran;
- keeps an **Inactive data** warning open in Instance health, which administrators see in the health banner and through their alerters, until they acknowledge it, the data is gone, or Core runs an edition that serves it.

Nothing is deleted or changed: moving back up makes the data active again. Monitors of a type the app leaves out (stack, Kubernetes and Swarm monitors in WeMonitorIt) keep running as before, but cannot be created or edited there. In WeObserveIt, a signal the full WeManageIt stored in an engine keeps going there until an administrator moves it back to PostgreSQL, and dashboard widgets of parts it does not run stay on their dashboards, marked as not included. In every app, Procedures with steps of parts it does not run (such as deploying a stack) stay, but cannot be run, or saved with those steps, until the steps are removed. In WeSecureIt, remediation plans the full WeManageIt made keep their steps, but steps that change stacks, propose merge requests, update apps or plugins, run builds or run a substituted Procedure are left to a person when the plan runs there; backup run history is not pruned. In WeRecoverIt, the backup gate before updates keeps its settings for when updates consult it again.

## What Clients See

Before sign-in, `GET /api/auth/status` says which edition Core runs: `edition` (the ID), `product` (the product name), `family` (always WeManageIt) and `modules` (the sorted IDs of the parts it serves). The OpenAPI contract at `GET /api/openapi.json` and the API key scopes list only what the edition serves.

## In the Web App

The web app reads the edition from `GET /api/auth/status` and shows a standalone app as its own product. With the full edition nothing changes.

- **Logo and name.** The header, the sidebar, the loading screen, the sign-in page, first-run setup and pages opened by their own link show the app's own logo, such as WeMonitorIt's, with "Part Of WeManageIt" under it. It has one file for light and one for dark backgrounds, `/icons/logo-light.svg` and `/icons/logo-dark.svg`, and Core answers both addresses with the running edition's files, as it does for the icons. PDF reports start with the same logo. The browser tab has the app's name too, also before you sign in.
- **Icon.** The browser tab, the app when it is installed on a computer or phone, and push notifications show the app's own icon, and the installed app has the app's name. Core chooses them: `/icons/`, `/favicon.ico` and `/manifest.webmanifest` have the same addresses in every edition and answer with the running edition's files. The icons are the same in the light and the dark theme.
- **Sign-in and first-run setup.** The sign-in page shows the app's name. First-run setup reads "Set Up WeRecoverIt" (for example) and asks for the setup token from the server's log to create the first administrator.
- **Navigation.** The sidebar, the area menu and the command palette list only the pages of the parts the app runs. The app opens on its own main page: Monitors in WeMonitorIt, Dashboards in WeObserveIt, Vulnerabilities in WeSecureIt and Backups in WeRecoverIt (Servers for people who are not administrators). Every app keeps Procedures and Schedules, with the steps of the parts it runs: in WeSecureIt, image pulls, vulnerability scans and the Core database backup; in WeRecoverIt, the backup steps and the Core database backup. Automation workspaces, Websites, File Sharing and guest sign-ins for apps are not part of any standalone app; users, groups, sign-in providers and the rest of Identity & Access stay.
- **Not Included.** A link to a page the app does not run, such as a bookmark from the full WeManageIt, shows a Not Included card in the page's place instead of an error, with a link to this guide and a button back to the app's main page. Pages the app keeps leave out what belongs to parts it does not run: a Server's page in WeMonitorIt shows its overview without containers, host, telemetry or cost tabs (WeObserveIt keeps its telemetry tab); Observe in WeObserveIt has no Collectors or Profiles, no storage add-ons, no discovery from a Server's containers and no maintenance windows for alert rules; dashboards offer no Monitor list, Verdict, My approvals, Delivery metrics, Readiness or Servers widgets; Vulnerabilities in WeSecureIt offers no Procedure substitutions, backup before each step, build gate or backup coverage report, and Containers there offer no terminal or move to another Server; Backups in WeRecoverIt has no backup gate before updates and offers no new shared values for repositories; Recovery Plans in WeRecoverIt offer no Action, Procedure, Flow, Runbook, approval or notify steps, no runbook import and no Approval to publish or to start a run, and Recovery Runs there run only restore, check, wait and manual steps; Environments offers no Kubernetes clusters; Servers leaves out SSH certificates and SSH Servers; in WeRecoverIt, Servers, a Server's page and the onboarding key dialogs take a reduced, backup-first form: each Server's connection and backup state, Back Up Now, recovery points and the policies that back it up, without containers, metrics, resource use, uptime vantage points or Docker and Kubernetes instructions ([WeRecoverIt's Servers](WERECOVERIT.md#servers); every other edition keeps the usual Servers page); My Notifications, Routes and Subscribers leave out Flows, and on-call contact methods and escalation policies except in WeMonitorIt.
- **Product name.** Messages name the app: sign-in errors, password reset and test emails, authenticator apps (the TOTP issuer and passkey name), alerts about Core's own network and canaries, public status pages ("Powered by WeMonitorIt"), the built-in data sources ("WeObserveIt metrics") and the pages of the parts the app runs. Controls the app leaves out say so in the same way: monitor types for stacks, Kubernetes and Swarm in WeMonitorIt, and the backup policies on the Backups page of apps other than WeRecoverIt, which keep Core's own database snapshots.
- **About.** Settings has an About category with one card: what the app runs, that it is part of WeManageIt, and that you can move to the full WeManageIt on the same database (see [Switching Editions](#switching-editions)). The card only informs; nothing in it changes the installation.
- **Settings.** Cards and links for parts the app does not run are left out, such as Automation workspaces, Configuration as Code, Teleport, Flows and Search.

## Enforced by Core

Core, not only the web app, keeps an edition to its parts: routes of absent parts answer 404, their background work does not run, and the API contract and API key scopes list only what the edition serves. WeMonitorIt also refuses to save monitors that check what it does not manage (stacks, Kubernetes workloads, Swarm services, and containers on a Server rather than through a Docker socket host); Docker socket hosts, Servers and the agents' vantage points stay. WeObserveIt refuses to switch a signal to a storage engine (only back to PostgreSQL), answers OTLP over gRPC with a pointer to OTLP over HTTP, refuses scrape jobs that discover a Server's containers, does not read Server monitoring, Kubernetes or uptime history as metrics, and refuses to add dashboard widgets of parts it does not run (those already on a dashboard stay). Every standalone app refuses to save or run Procedures with steps of parts it does not run, and lists only the targets of its own steps. WeSecureIt fixes findings only by replacing containers' images and installing host packages: it refuses Procedure substitutions and a new backup before each step, leaves Compose projects to a person, and leaves steps that change stacks, propose merge requests, update apps or plugins or run builds to a person (in plans the full WeManageIt made). WeRecoverIt refuses to change or ask the backup gate before updates, which nothing it runs consults, and refuses shared values a repository does not already use (Shared configuration belongs to Stacks).

## Remote Access in the editions

Remote Access, with everything it brings (terminal, desktop, SFTP and port forward sessions, recordings, access policies, requests and reviews, shared typing and the `wmi remote` commands), is part of the full WeManageIt only. No standalone app runs it, and it stays closed inside tenants in every edition. An installation that moves down from the full WeManageIt keeps its connections, policies and recordings in the database, inactive, like other data of parts the app does not run.

Licences of what Remote Access runs:

| Part | Licence | How it runs |
|---|---|---|
| Apache Guacamole `guacd` (graphical gateway add-on) | Apache License 2.0 | A separate, pinned container image installed as an add-on, on an internal network; Core talks to it over its protocol and does not link it |
| SFTP and SSH (`github.com/pkg/sftp`, `golang.org/x/crypto/ssh`) | BSD-2-Clause and BSD-3-Clause | Linked into Core |
| Teleport (optional, for listing its sessions) | Teleport's own licence | Not shipped: Core reads a connected cluster's audit log through its API; the licence of the Teleport you run covers it |
| ClamAV (optional malware scan of downloads) | GPL-2.0 | Not shipped: Core sends files to a scanner you run, over its network protocol |

## Availability

WeMonitorIt's image (`wemonitorit`) and Compose file (`compose.status.yaml`), WeObserveIt's (`weobserveit`, `compose.observe.yaml`), WeSecureIt's (`wesecureit`, `compose.vulnerabilities.yaml`) and WeRecoverIt's (`werecoverit`, `compose.backup.yaml`) are built and released with every version; see [Installing WeMonitorIt](WEMONITORIT.md), [Installing WeObserveIt](WEOBSERVEIT.md), [Installing WeSecureIt](WESECUREIT.md) and [Installing WeRecoverIt](WERECOVERIT.md). WeManageIt Desktop does not yet trim its sidebar for a standalone edition; pages of parts the edition does not run show errors there because their API routes are not served.
