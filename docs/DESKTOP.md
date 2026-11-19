# WeManageIt Desktop

WeManageIt Desktop is a native app for Windows and Linux, with macOS to follow. It runs your day-to-day operations without a browser: servers, containers, Compose stacks, executions, alerts, notifications and terminals. It talks to WeManageIt Core through the same API as the web app, so everything you do in it follows the same permissions and appears in the same audit log. Pages the app does not have yet open in your browser.

The app is not a web page in a window. It draws its own Graphite interface, keeps your sign-ins in the operating system's keychain and works with several Core servers.

## Installing

Each WeManageIt release that built the app lists its installers under **Assets** on the release page; see [WeManageIt Desktop installers](RELEASES.md#wemanageit-desktop-installers).

- **Windows** (x64): run the `.msi`. The app appears in the Start menu as WeManageIt Desktop.
- **Linux** (x86_64 or arm64): download the `.AppImage`, make it executable (`chmod +x`) and run it. The pipeline also builds `.deb` and `.rpm` packages. Linux builds need glibc 2.36 or newer (Debian 12, Ubuntu 23.04, Fedora 37 or later).
- **macOS**: not yet. The macOS build needs a Mac build runner, which does not exist yet.

The installers are not signed yet, so Windows SmartScreen asks you to confirm the first time you run the app (**More info**, then **Run anyway**).

## Adding a server and signing in

The first time you open the app it asks for a server. Enter the address you use for WeManageIt in a browser and choose **Check**. The app checks that the address uses HTTPS, which Core version it runs and whether that version works with this app. Then sign in in one of three ways:

- **Continue in Browser** (the usual choice). The app opens your browser at the server's **Allow WeManageIt Desktop?** page. Sign in there as you normally do, with single sign-on, a passkey, or your password and second factor, and approve. The browser hands the sign-in back to the app, which never sees your password.
- **Sign In With Password**: for accounts on the server itself or its directory. Enter your user name and password, then the code from your authenticator app or a recovery code if the account has one.
- **Use an API Key**: for automation or a restricted account. An API key cannot open account and identity pages, and the app says so where it falls short.

Sign-ins are kept only in the operating system's keychain (Windows Credential Manager, the macOS Keychain or the Linux Secret Service), never in the settings file or a log. Sessions renew themselves as you work and end when you choose **Sign Out** in the account menu or when the server ends them. Desktop sign-ins appear on the **Sessions** page of your account in the web app, where you can also sign them out.

To add another server, open the server switcher at the top left and choose **Add a Server**. Each saved server keeps its own sign-in.

## Confirm It's You

Actions that need a fresh confirmation in the web app need one here too. The **Confirm It's You** dialog asks for a code from your authenticator app or your password, or offers **Confirm in Browser** for passkeys and single sign-on. Once you confirm, the action goes ahead.

## The window

- **Sidebar**: the pages, grouped as in the web app. Under Infrastructure, **Platforms** (Docker Swarm, Kubernetes, Proxmox, Azure Containers) and **Inventory & Maps** (Hosts, Inventory, Hardware, Monitoring, Service Map, App Templates) fold open when you choose them. **Operations** has Backups, Status, Incidents, On-Call, Change Calendar and Approvals. **Security & Access** has its pages as listed below. The pages under **Later Phases** are on their way to the app; until then they open the same page in your browser.
- **Top bar**: the server switcher, search, the notifications bell and your account menu.
- **Search** (`Ctrl+K`, or `⌘K` on a Mac): type to search servers, stacks, containers, executions and more. Use the arrow keys and `Enter` to open a result. Servers, containers and stacks open in the app, and anything else opens in your browser. `Ctrl+Enter` opens the full search page in your browser.
- **Status bar**: whether live updates are connected, the server's version, and an update when one is ready.
- **Open in Browser** on every page opens the same page in the web app.

## Pages

| Page | What you can do |
| --- | --- |
| Overview | Counts of servers, containers and stacks, and the open alerts. |
| Infra Overview | Cards for servers online, containers running, Compose stacks running, waiting image updates and connected platforms. **Busiest Servers** lists each server's CPU (amber and red at its own thresholds), memory and containers, busiest first; `Enter` opens the server. **Needs Attention** lists offline servers, failing checks, image updates and failed deployments, each with a button that opens the server, the stack, a container's logs or the page in your browser. Usage refreshes every 10 seconds while the page is open. |
| Servers | Every server with its state, engine, container count, CPU and memory, agent version and last contact. Choose one for its page. **Overview** has cards for CPU, memory, the fullest disk and uptime (with a note when the server needs a restart), the host's details, and its recent changes from the inventory. **Host** lists the engine's settings, and **Hardware** lists its disks beside what the inventory knows about the machine: maker, model, serial, rack and warranty. Then come Containers, Compose Stacks and Executions, and **Open Terminal** for a host shell. The Images, Networks and Volumes tabs list what is on the server, with sizes and the containers using each; they are read-only, and `Enter` opens the same tab in your browser to pull, prune or remove. |
| Images | Every image on every server. The tabs are **All Images**, **Image Updates**, **Unused** (no container uses them) and **Dangling** (untagged layers). On **Image Updates**, each image whose registry has a newer image shows how it is pinned (with the risk when its tag moves), what it would redeploy, and a detail pane. Tick updates with `Space` or the checkbox, then **Update N Stacks** pulls the new images and redeploys, following the output live. **Check Now** asks every server's registries again. `Enter` opens the stack or server. Pulling, pruning and removing images stay in the browser. |
| Networks | Every network on every server, read-only. `Enter` opens the server's Networks tab. |
| Volumes | Every volume on every server with its size and users, read-only. `Enter` opens the server's Volumes tab. |
| Docker Swarm, Kubernetes, Proxmox, Azure Containers | Under **Platforms**, each lists its clusters; choose one for its page. Swarm has **Services**, **Nodes**, **Stacks** and **Tasks**; Kubernetes has **Workloads**, **Nodes**, **Services**, **Ingresses**, **Config Maps**, **Storage** and **Namespaces**; Proxmox has **Guests**, **Nodes** and **Storage**; Azure Containers has **Container Groups**. Choosing a row shows all its details beside the table. **Logs** (or `Enter`) follows a Swarm service's or a container group's logs. Proxmox is for administrators only. |
| App Templates | Templates from your template catalogs as cards; administrators also see templates in no catalog. Choose one to deploy it: give the stack a name, pick a server (or a Kubernetes cluster for Kubernetes templates) and fill in the template's values. **Generate** fills a secret with 32 random characters. The deploy's output follows live, or the app says when it waits for an administrator's approval. **View Compose File** shows the template before your values are filled in, for administrators. Values are sent once and never kept by the app. |
| Monitoring | **Checks** lists every health check (HTTP, TCP, container health, agent heartbeats and the rest), failing first, with a line of its recent response times and its latency. Choosing a check follows the logs of the stack or container it watches beside the list; checks without logs show their last result and uptime. **Service Logs** lists the stacks; choosing one follows every service's logs in one stream. Logs can be paused, filtered to the lines you want and copied. Checks refresh every 15 seconds; add and edit them in your browser. |
| Hosts | Every machine WeManageIt manages. `Enter` opens its page at the Overview tab. |
| Inventory | Every asset the inventory knows, with its kind, health, location, owner, project and tags. `Enter` opens the asset in your browser, where you edit, import and export. |
| Hardware | Physical machines and devices with their maker, model, serial, asset tag, site and rack, lifecycle and warranty end. Warranty dates turn amber 90 days before they end and red after, unless the machine is retired. `Enter` opens the asset in your browser. |
| Service Map | **Map** draws your services in boxes grouped by stack (or by the group the server gives them), with lines for what routes to, depends on or runs on what. Choosing a service, or moving with the arrow keys, highlights its connections and lists its kind, health, group, what reaches it and what it reaches beside the map. The filter jumps to the first service that matches, and `Enter` opens the service in your browser. **Table** lists the same services with their connections. |
| Backups | For administrators. **Overview** has cards for policies, the runs that succeeded and failed in the last 7 days and what is stored, the recent runs (choose one to follow its output) and **Needs Attention**, with **Run Now** for each policy there. **Policies** lists each policy with its last and next run; choose one to see its last 50 runs beside it, and **Run Now** queues a backup. **Snapshots** lists the newest 200 snapshots with their size, restore test and hold. **Restore…** (or `Enter`) opens the restore dialog: choose the server, the original location or another folder, the paths and what to do with existing files, then **Review Plan** shows what the server would restore. Type the word it asks for and choose **Restore**; the restore runs as an execution whose output follows live. **Restore Tests** lists the tests; choose one to follow its output. |
| Status | **Status Pages** lists each page with its monitors and whether it is published; `Enter` opens the public page in your browser. **Incidents** lists what is posted on them; choose one to see its updates beside it, then pick the next state, write an update and choose **Post Update**, or **Resolve** it. The list follows changes live. **Maintenance** lists the windows with their schedule and whether they are on now. **New Incident** and **Edit** open the browser. |
| Incidents | **Open**, **Mine**, **Resolved** and **All** list incidents with their severity, state and responders; **Acknowledge** and **Resolve** act on the chosen one, and the sidebar counts the open ones. `Enter` opens an incident's page: its state and severity in the heading, with **Acknowledge**, **Mitigated**, **Resolve** or **Reopen** shown only when you may do them. **Overview** lists its details, **Timeline** what happened (with a box to add a note), **Pages** each page sent and whether it arrived, and **Review** the post-incident review. Beside it, who each escalation step pages and who is working on it. **Post to Status Page** opens a short form (page, public title, first update). Changes follow live. |
| On-Call | **My On-Call** shows whether you are on call now, until when and who is next, then up to eight schedules across the coming seven days (your shifts in cyan, overrides in amber), your shifts for the next 30 days and, beside them, your open incidents and action items (`Enter` on an incident opens it). **Add Override…** goes to **Schedules**, which lists who is on call in each schedule now and next; choose one to see its coming overrides and cover a shift yourself with a start, an end (UTC) and a reason. **Escalation Policies** lists each policy's steps, delays and repeats. |
| Change Calendar | **Calendar** shows a week (UTC, Monday to Sunday; ‹ › and **Today** move it) of what changed, in green or red when a freeze refused it, and what is planned, with freeze windows drawn behind the days. Choose a change to see when, where and what a freeze will do to it. For a planned or refused change, **Request Change…** asks for it to go ahead, with a reason; it is approved on Approvals. **Open Schedule** opens what planned it. **Freeze Windows** lists each freeze, its mode and scope and whether it is on now. **Change Requests** lists requests; **Cancel Request** withdraws a pending one. **Overrides** lists break-glass overrides. Changes follow live. |
| Approvals | **Waiting** lists runs, changes and plugin steps waiting for approval and, for administrators, App Template deploys waiting for one, with who asked, how long it has waited and when it expires. Choose one to see what it asks and fill its own form (a list where it offers choices), add an optional message, then **Approve** or **Reject**. A change, a plugin step or an approval that asks for it opens Confirm It's You first. **Recent** lists the answers. The sidebar counts what is waiting, and a notification tells you when a new approval arrives; choosing it opens Approvals. |
| Containers | Every container on every server, with a filter. Use the row's **⋮** menu for **Logs**, **Open Terminal**, **Inspect**, **Start**, **Stop**, **Restart** and **Open in Browser**. |
| Compose Stacks | Every stack, with **Deploy**, **Pull and Redeploy**, **Pull Images** and **Stop**; each action's output follows live. Choose a stack for its page (below). |
| Executions | Every execution, with live output as it runs. **Copy Output** copies it, and **Cancel** stops one that is still running. |
| Procedures | Under **Automation**, for administrators; like the other workspace pages it reads one Automation workspace, and **Workspace: …** in the header moves to the next. Lists procedures with their stages, steps, webhook and version. Choose one for its stages and last run; **Run Now…** (pressed twice) runs it, and **Cancel** stops a run under way. |
| Runbooks | **Runbooks** lists step-by-step guides with their owner, published version, open runs and last run (with its progress). **Runs** lists runs with their subject, state and progress. |
| Schedules | Lists schedules with what they run, when, the next run and their state (with recent failures). Choose one for its recent runs. |
| Triggers | For administrators. Lists event triggers with what they watch, what they run and their state. |
| Workers | **Groups** lists worker groups with their workers and what they run. **Queue** lists the executions waiting for a worker. |
| Checkouts | For administrators. Lists Git checkouts with their repository, server, commit and last sync. **Pull** fetches the latest commit; **Run Command…** (pressed twice) runs the saved command. Their environment and commands are not shown. |
| Image Builds | For administrators. Lists image builds with their source, image, runner, last build and whether they push. **Build Now** builds one. |
| Build Runners | For administrators. Lists build runners (servers or cloud instances) with their slots and what is online or running. **Check** tests one. |
| GitOps Automation | For administrators. Lists what is kept in step with Git, how often, its head commit, last run and state. **Run Now…** (pressed twice) checks Git and applies as the automation is set up. |
| Resource Syncs | For administrators. Lists resource syncs with their folder, what the plan would change and when it was planned and applied. Choose one for its plan, item by item; **Refresh Plan** plans again without changing anything. |
| Changes & Promotion | For administrators. Lists promotion requests from the workspace with their items, status and reviews. **Refresh** compares again; **Approve…** and **Reject…** (each pressed twice) review an open one. |
| Delivery Settings | For administrators. Shows how the workspace promotes, what it protects and how it syncs with Git, as read-only settings. **Git Pull…** and **Git Push…** (each pressed twice) sync it with Git. |
| Connections | **Resources** lists connection resources with their type, folder and your access. **Credentials** lists sign-in credentials with their status and use. **Types** lists resource types. **Test** checks a resource or credential against the system it points at. Values, sealed fields and tokens are never shown. |
| Storage | Lists the first 200 files in the workspace's storage with their size, who wrote them and how often they are read. Contents are not downloaded. |
| Data Tables | Lists the tables and views in the workspace's database by schema, with an estimate of their rows. Choose one for its columns. Rows are not read. |
| Flows | **Flows** lists flows with their version, last run and the time they save. **Run…** (pressed twice) starts a flow with no inputs, and **Cancel** stops a run under way. **Insights** shows the last 7 days' runs, failures and time saved beside the week before. |
| Scripts | For administrators. Lists scripts with their runtime, version and last run. Choose one for its recent runs; **Run…** (pressed twice) runs it with its default arguments, and **Cancel** stops a run under way. |
| Dashboards | Under **Observe**. Lists your dashboards and the ones shared with you, with their widgets, tags and your access. Choose one for its widgets and a chart of its first time-series widget. **Range: …** in the header moves between the last hour, 6 hours, 24 hours and 7 days, here and on the other Observe pages that draw over time. |
| Explore | **Query History** lists the queries you ran in the browser's Explore; choose one to draw it again over the range, with each series' last and highest value. **Data Sources** lists the sources with their language and health. |
| Metrics | Lists every metric collected. Choose one to draw it over the range (counters as a rate), with its last, highest and lowest value. |
| Logs | A chart of lines by level over the range, and the latest 200 lines with their level and service. Choose a line for its labels. |
| Traces | Requests, error rate and the slowest p95 per service over the range, from the service map. Choose a service for the services it calls. |
| Profiles | Lists the profile types collected. Choose one to draw its total over the range. |
| Alert Rules | Lists alert and recording rules with how often they run, how many instances are firing or pending, their health and last evaluation. Choose one for its instances; **Pause…** (pressed twice) stops it and resolves the alerts it raised, and **Resume** starts it again. |
| Silences | Lists silences with what they match, their state, when they end and why. **Expire…** (pressed twice) ends one now; Core keeps it as expired. |
| SLOs | Lists service level objectives with their target and window. Choose one for its report: what it achieved, the error budget left and its burn rate over 1 hour, 6 hours, 1 day and 3 days, as a chart. |
| Cost | **Overview** shows this month's spend, forecast, last month and unattached costs, a chart of the last 13 months and the top servers and stacks. **Servers** and **Stacks** list this month's costs with the change from last month. **Budgets** lists budgets with what is spent and forecast. Amounts are shown as Core sends them. |
| Shares | Under **File Sharing**. **Active** and **Archived** list the shares with their source, protocols, usage, grants and links; stats count shares, grants, links and shares whose mount changed. Choose a share for who has access (people, groups, directory groups and Share Users, with their level and expiry) and its public links; **Revoke…** on a row (pressed twice) ends that grant or link at once. **Archive…** (pressed twice) stops every kind of access and revokes its links, keeping grants for **Restore**. **Confirm Mount…** accepts the disk now mounted at a share's path, and **Measure Usage** counts it again. |
| Share Users | Lists Share Users with how they sign in (local password, directory or single sign-on), their shares, last use, expiry and state. Choose one for their file access password and SSH keys, by name and fingerprint, never a value; **Revoke…** on a row (pressed twice) ends it. **Suspend…** (pressed twice) ends their sessions without removing anything, **Resume** brings them back, and **Send Invitation** emails a local Share User a set-up link. |
| Protocols | For administrators. **Protocols** lists SFTP and SCP, WebDAV and FTPS with their listen address, whether they are listening and how many sessions are open, and the SSH host key; **Turn On** and **Turn Off…** switch one, and **Rotate Host Key…** makes a new SFTP key (the old one answers for 7 more days). **LAN Connectors** lists the NFS connectors on servers with their addresses, allowed networks, shares and state, with **Turn On** and **Turn Off…**. **File Share Page** shows the page's title, path and File Share hostname with its TXT record, last check and certificate; **Verify Hostname** checks it again. **Anonymous Access** shows the limits on anonymous connections. Turning something on may ask you to confirm it's you. |
| File Connections | **File Connections** lists saved SFTP, FTPS and WebDAV connections with their address, Credential (by name), what uses them and their last check; **Test** connects as you and keeps the result as the last check. Administrators also see SSH Servers, read through. **Transfer Jobs** lists jobs with their mode, from and to, schedule, last and next run. Choose a job for its recent runs with what was transferred, skipped and failed; **Run Now** queues it as you (follow it in Executions). |
| Alerts | Open and resolved alerts, with buttons to open the server or container concerned. |
| Notifications | Your notification inbox. The bell shows the unread count; mark items read there or on this page. |
| Terminals | Host shells and container terminals, one tab each. Sessions live on the server, so **Detach** leaves one running to pick up later, and **Close Session** ends it. `Ctrl+Shift+C` copies and `Ctrl+Shift+V` pastes. |
| Fleets | Under Infrastructure. **Groups** lists groups of servers, how many they hold and how servers join them (chosen, or by tag); choose one to see its servers. **Deployments** lists fleet deployments with their source, servers, state (failed, drifted, deploying or in sync) and last deploy. **Review Plan** shows what deploying would do on each server: create, update, unchanged or blocked, with why (such as a missing variable, by name) and how many lines change. **Deploy…** reviews the plan first; **Deploy to N Servers** then deploys to the servers the plan changes, skipping blocked ones, and each deploy shows on Executions. **Edge Jobs** lists jobs with their schedule, next run and last run; **Run Now** starts one and **Cancel** stops what is still running. **Policies**, for administrators, lists governance policies with compliance and drift; **Check Now** checks one and **Remediate** deploys the expected definitions again. Variables are never shown. |
| Vulnerabilities | Under **Security & Access**. **Findings** lists open vulnerabilities by priority with the package and the version that fixes it, severity (and whether it is known to be exploited), the servers and resources it is on, its workflow and due date, with counts of critical, high, known exploited and overdue findings above. Choose one to see each resource; **Investigating** and **Fix Pending** set its workflow. **Exceptions** lists accepted, suppressed and mitigated exceptions; **Approve** and **Reject** decide a pending one. **Gate** lists recent build and deploy decisions with their reasons. **SBOMs** lists what was scanned with its components and open findings; **Check Now** checks one again. |
| Software | Every package found in images and hosts with its version, ecosystem, licenses and how many servers and stacks use it. Choose one to see up to 25 places it runs. Read-only. |
| Compliance | **Findings** lists open findings with their asset, severity, source and when they were first seen, with counts by severity above; choose one for its controls, rationale and fix, and **Scan Asset** scans that server again. **Waivers** lists waivers; **Approve** and **Reject** decide a pending one. **Drift** lists what changed on each asset; **Check Now** looks again. **Scans** lists recent benchmark scans. |
| Fail2ban | **Servers** lists each server's fail2ban with its state, jails, banned addresses and bans in the last day (marked when they spike); **Refresh** reads one again. **Banned Addresses** lists addresses banned now; choose one to see each server and jail, and **Unban Everywhere…** (pressed twice) unbans it from all of them, which may ask you to confirm it's you or wait for approval. **Requests** lists ban and unban requests and their progress. |
| Security & Sign-In | **Sessions** lists where you are signed in, with the device, address, sign-in method and assurance; **Sign Out Session…** (pressed twice) signs another session out. **API Keys** lists your keys with their role, scopes, last use and expiry, never the key. **Sign-In Methods** shows your password, authenticator app, recovery codes, passkeys and linked logins. Signed in with an API key, Core lists none of these. |
| Identity & Access | For administrators. **Users** lists accounts with their role (and where it comes from), status, second factor and last sign-in. **Providers** lists sign-in providers with their last directory sync and warnings; **Check Connection** checks one. **Access Reviews** lists reviews and how many people are decided. **Elevations** lists role elevation requests; **Approve** and **Deny** decide one (with Confirm It's You). **Sessions** lists everyone's sessions; **End Session…** (pressed twice) ends one. |

## A stack's page

Choosing a stack opens its page. The heading shows its state, its server, where its Compose file comes from (for a Git stack, the branch and deployed commit) and its version. **Redeploy**, **Pull Images** and **Stop** are at the top; each runs on the Executions tab, where its output follows live.

- **Overview**: state, running containers, health, the last deploy, the source and the services the Compose file declares. For a Git stack it also shows the branch, the deployed commit, and the latest commit when it isn't deployed yet.
- **Services**: each running service with its health, containers, image and status. `Enter` or **Logs** follows the service's logs.
- **Compose File**: the stack's Compose file, read-only. Edit it in your browser.
- **Environment**: the stack's variables. Values written in the stack are masked until you choose **Show Value** (or press `Enter`) on one; **Copy Value** copies a value without showing it. OpenBao references and Shared Value bindings show what they point to, since that isn't secret. The filter searches names only. Shown values are forgotten when you sign out. Edit variables in your browser.
- **Executions**: every execution of this stack, newest first. Selecting one follows its output.
- **History**: each deploy, newest first. For a Git stack these are its deploy records (commit, branch, who deployed it and when), and `Enter` shows the configuration it ran with every value masked; for other stacks they are its deploy executions.

**Open in Browser** opens the same stack in the web app.

## Notifications

New items in your notification inbox also appear as notifications from your operating system. On Linux, click one to open what it is about. The server decides what reaches your inbox, under **Settings › Notifications** in the web app.

## Appearance

Choose **Appearance** in the account menu to set the theme (**System**, **Light** or **Dark**), contrast (**Standard** or **More**) and density (**Comfortable** or **Compact**). These are kept on this computer; the web app keeps its own in your browser.

## Updates

After you sign in, and once a day, the app asks the server for the newest WeManageIt Desktop it knows of. When there is a newer one, the app downloads it through the server and checks it against the release's signed manifest. It keeps the download only if the signature and checksum match. The status bar then says an update is ready:

- on Windows and with an AppImage, it installs when you quit the app;
- otherwise the installer opens for you to finish.

The server only knows of a release once it has checked its release feed (**Settings › Versions** in the web app). About shows the app's version and the last update check.

## Settings file

The app keeps its settings (saved servers, the last server and appearance) in `settings.json`:

- Windows: `%APPDATA%\WeManageIt Desktop\settings.json`
- Linux: `~/.config/wemanageit-desktop/settings.json`

The Appearance page shows where it is on your computer. It never holds a password, session or key. `"noUpdateCheck": true` turns update checks off.

## Known limits

- No macOS build yet, and the installers are not signed.
- Executions can't be run again from the app yet: the API has no re-run for them.
- Ignoring one version of an image: the API has no way to do it yet, so Image Updates lists every waiting update. Updates show the new registry digest rather than a version number, because that is what the check compares.
- Exporting the inventory to CSV and editing assets happen in your browser: **Export in Browser** opens the Inventory page there. Host disks and uptime need host management on the server's agent.
- Monitoring's line shows the last 40 check results, not a full 24 hours, and Service Logs follows a whole stack rather than one chosen service.
- The Platforms pages are read-only: deploying, scaling, restarting, editing YAML and connecting clusters happen in your browser. Kubernetes has no cluster-wide events or pod logs here yet, because the API keeps them on each workload's own page.
- The Service Map has no zoom or **Fit**; scroll to see a large map. Very large inventories come back grouped, so the map then shows groups rather than every service, and it stops at 150 services.
- Backups: repositories, coverage, recovery of whole containers and machines, the Core database backup, browsing a snapshot's files and holds stay in the browser, and so does editing policies. The Overview shows counts rather than the 14-day chart.
- Status: creating and editing incidents, maintenance windows and status pages (design, domains, CSS) stay in the browser. Each update shows on one line in the side pane.
- Incidents: creating, editing and merging incidents, adding responders, proposals and writing the review stay in the browser (**Add Responder** opens it). Severity shows in the description rather than as a second tag. New incidents for you arrive as notifications through the inbox, as other alerts do.
- On-Call: editing schedules, rotations and policies, and adding overrides for someone else, stay in the browser. Escalation steps name schedules; people in a step are counted, since the policy API gives only their ids.
- Change Calendar: one week at a time, without the Servers and Stacks filters; creating freezes and overrides, and requests for a change that is not on the calendar, stay in the browser. Core accepts a change request only while a freeze holds that change for approval.
- Approvals: the app looks for new approvals every minute (and when the live stream reports a change to approvals), so a notification can take up to a minute. A Core "approval requested" event would replace this check later. The list has no Kind menu; type the kind in the filter instead.
- Fleets: creating and editing groups, deployments, Edge jobs and policies, device variables and group access stay in your browser (**Open Deployment** or **Open in Browser**). The plan shows how many lines each server's definition changes, not the changed lines, because they can hold variable values; the browser shows the diff. Drift comes from the policies' last check, so only administrators see **Drifted**; others see **Deployed**. The sidebar shows no count for Fleets.
- Vulnerabilities: remediation plans and runs, the policy and settings, uploading advisory data and SBOMs, downloading an SBOM, requesting an exception, owners, notes and due dates stay in the browser. Findings show the first 500 open ones.
- Software: exports (CycloneDX, SPDX) and a server's or stack's full package list stay in the browser. The list shows the first 1,000 packages.
- Compliance: frameworks, benchmarks, policies, admission, remediation plans, reports, settings and requesting waivers stay in the browser. Drift names what changed but not its values (they can hold configuration), and raw scan reports open in the browser.
- Fail2ban: banning an address and the settings (approvals, protected addresses) stay in the browser, because a ban can lock people out. Each server's ban history is in the browser too.
- Security & Sign-In: making and revoking API keys, passkeys, the authenticator app, recovery codes, your password and email, and linking logins stay in the browser.
- Identity & Access: creating, suspending and offboarding accounts, roles, groups, service accounts, SCIM, role mappings, invitations, lifecycle, security policy, deciding access-review items and closing reviews stay in the browser. Provider secrets never reach the app.
- Automation: enabling, disabling and editing procedures, runbooks, schedules, triggers, workers, checkouts, builds, runners, GitOps automations and flows stay in the browser, because Core takes the whole item back with its arguments and secrets, which the app never reads. So do starting and working through runbook runs, applying a resource sync or a promotion (where the diff is reviewed), closing and requesting promotions, saving delivery settings, the Git webhook and secret, connecting credentials, storage uploads, downloads and deletes, data table rows and SQL, and every delete.
- Flows and scripts that need inputs or arguments are run from the browser; the app runs a flow with no inputs and a script with its default arguments. Checkouts' environments, build arguments, script code, run inputs and results, and sealed connection fields are never shown.
- Observe: the dashboard grid, editing dashboards, writing new queries in Explore, label breakdowns and cardinality, LogQL search and live tail, trace search and waterfalls, flame graphs and profile comparisons, creating and editing alert rules, silences and SLOs, and every delete stay in the browser. Charts are drawn over the app's range, not a dashboard's own. Log lines are shown as Core sends them.
- Cost: budgets, manual costs, assignments, cost sources and settings stay in the browser, and Cost reads the current month only.
- File Sharing: adding and editing shares, grants, links, Share Users, LAN connectors, File Connections and Transfer Jobs, setting passwords and adding SSH keys, protocol listen addresses and options, the File Share page's title, text and hostname, anonymous limits, browsing a share's or connection's files, dry runs and a share's activity log stay in the browser.
- Adding template sources, editing templates and approving deploys happen in your browser.
- Pulling, pruning and removing images, networks and volumes, and the Infrastructure, Operations and Security pages beyond those listed above, open in your browser for now.
- **Copy** in a terminal copies the whole screen, because there is no mouse selection yet.
- On Windows, notifications may not show the app's own name yet.
- Websites, Web Views, plugin pages, status-page editors and the Flow and Action builders are web content by nature and stay in the browser.
