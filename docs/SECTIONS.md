# Sidebar and sections

You can collapse the sidebar to give pages more room, and hide the workspaces and pages you do not use. Hidden sections leave the sidebar and stop sending you notifications, except critical alerts. Administrators can decide for everyone, a group or one person that a section is always shown or always hidden.

Hiding is a preference, not a permission. It changes what the app shows and which notifications reach you; it never changes what you may do. See [Security](#security).

Choosing an item in the sidebar always opens its main screen. If you are several pages into it, such as in a Flow or a Marketplace plugin, choose it again to go back to the start. Scripts, Flows and Apps ask first when you have unsaved changes.

## Collapse the sidebar

The button at the top left of every page collapses the sidebar to a narrow rail of icons and expands it again. In the rail, each icon shows its page's name when you point at it, and screen readers read the name as before. The page uses the freed width.

Your choice is saved to your account, so it follows you to every browser, and is applied before the page draws, so nothing jumps while it loads. On a phone (800 pixels wide or less) the sidebar is a drawer behind the menu button as before, and the collapse button is not shown. When you ask for less motion (the operating system's setting, or **Motion: Minimal** in **Appearance & Reading**), the sidebar changes width without sliding.

## The map of every workspace

Under the pages of the workspace you are in, **All Workspaces** lists every other workspace you can open. Choose one to see its pages, and a page to go there; the groups you open stay open in this browser. **Filter Pages** looks through every workspace at once, your current one included, by a page's name, its workspace or a word for what it does (`sbom` finds Software). In the box, **Enter** opens the first page found, the down arrow moves to the list and **Esc** clears the box.

Choose the **All Workspaces** heading to fold the list away, and again to bring it back. This browser remembers it.

Hidden sections are left out. In the collapsed rail the map makes way for the icons: use the workspace button, or **Ctrl+K** and `#`.

## Hide sections

Open **Settings → Your Account → Sections**. It lists every workspace you can open, each with its pages, and a **Shown** or **Hidden** switch for each. A change is saved at once; **Undo** puts back the one before, and **Show All Sections** brings back everything you hid.

- Hiding a workspace hides all its pages. Showing it again shows the pages you had not hidden one by one.
- New pages appear in the list on their own, shown.
- **Settings** is never in a section, so you can always get back here.

A hidden section leaves:

- the sidebar and the [workspace switcher](WORKSPACE-SWITCHER.md) (a workspace whose pages you all hid leaves it);
- the command palette and search (pages, commands that open one, and every result of a type that lists on a hidden page). See [Overview and search](#overview-and-search);
- **Needs Attention** on the Overview and dashboard, the summary counts, and the Infrastructure Overview's items and counts, except critical alerts;
- dashboard widgets that read its data, which say **Hidden in your sections** instead;
- counts and badges in the sidebar;
- your notifications: the inbox under the bell and its unread count, the Alerts list, and emails, chat, push and digests that routes send you. See [Notifications](#notifications);
- the event types offered when you add a row to your notification preferences;
- for **Artificial Intelligence → Assistant**, the floating assistant button on every page.

When you have hidden anything, **Show Hidden Sections** at the bottom of the sidebar opens this page.

A link to a hidden page (from a message, a bookmark or a colleague) still opens it, with a line at the top saying it is hidden and a **Show It** button. If you hide the workspace the sidebar is showing, the sidebar moves to the first workspace you still see.

### Tabs in several workspaces

Some pages also have a tab in [other workspaces](WORKSPACE-SWITCHER.md#related-activity). Each tab has a switch of its own, under **Related Activity** in its workspace's list. Alerts and Recent Changes are shown until you hide them. Executions, Incidents, Issues, Docs and Runbooks are hidden until you turn them on, or an administrator sets them to **Always Shown** for you; **Show All Sections** leaves them as they are. Hiding a page keeps its tabs in other workspaces, and hiding a tab keeps the page. Which notifications reach you follows the pages the events are about, never these tabs.

A page an administrator set to **Always Hidden**, itself or with its workspace, is hidden in every workspace, whatever its tabs are set to.

### Locked sections

An administrator may have set some sections to **Always Shown** or **Always Hidden** for you. Their switches are locked and say why, for example **Always shown for your group Ops** or **Hidden by your administrator for everyone**. A link to a page an administrator hid shows **Hidden by Your Administrator** in its place.

## For administrators: master control

Open **Security & Access → Identity & Access → Sections** (also linked from **Settings → People & Access**). Choose who it applies to in **Applies To**: **Everyone (Instance Default)**, a group, or a person. Entries already set are marked with a dot. Each workspace and page then has one of:

| Setting | Means |
|---|---|
| **User's Choice** | The default, except for [Advertising](ADVERTISING.md) and [Business](BUSINESS.md), which start **Always Hidden** for everyone: this level does not decide, and the person's own switch does unless another level decides. |
| **Always Shown** | Shown, and the person cannot hide it. A page that is Always Shown keeps its workspace shown too. |
| **Always Hidden** | Hidden, and the person cannot show it. A workspace that is Always Hidden hides all its pages. |

**Search Sections** finds a page or workspace by name, **In Workspace** keeps one workspace, and **Only what is set** keeps the sections with a setting. Each page names the workspace it is in, because several workspaces have a page of the same name.

Change the settings you want and choose **Save Sections**. Every save is in the audit log as `settings.sections`, with the settings before and after.

### Which setting wins

For each section, the first level that says Always Shown or Always Hidden decides:

1. The person's own setting.
2. Their groups' settings. When their groups disagree, **Always Shown** wins, and the person's Sections page says the groups disagree.
3. The instance default.
4. Otherwise the person's own choice.

When you pick a person, the table adds **Result**: whether they see each section, and which level decided it. Setting a level back to **User's Choice** hands the decision on.

## Notifications

When you hide a section, notifications that come from it no longer reach you, except:

- **Critical** events. Notifications have three levels, `info`, `warning` and `critical`; only `critical` gets through a hidden section. A critical alert still goes to your inbox and your contact methods, and its link still opens the page.
- **On-call pages**: a route's Send step to an on-call audience, and the pages Incidents send through escalation policies, always reach the person on call.
- **Required** Send steps, which an administrator marks to reach everyone they name.

Each event type belongs to the section of the page it is about:

| Events | Section |
|---|---|
| Server CPU, memory and disk usage | Infrastructure → Monitoring |
| Server offline or unreachable | Infrastructure → Environments |
| Container stopped or unhealthy | Infrastructure → Containers |
| Stack unhealthy, deployed, pulled or failed | Infrastructure → Compose Stacks |
| Image update found or available | Infrastructure → Image Updates |
| Image update proposed, applied, held back or failed | Infrastructure → Update Proposals |
| Swarm degraded or down | Infrastructure → Docker Swarm |
| Proxmox problems | Infrastructure → Proxmox |
| Backup runs, repository maintenance, backup succeeded, partly failed, failed or interrupted | Backup & Recovery → Backups |
| Vulnerability reports | Security & Access → Vulnerabilities |
| Compliance findings | Security & Access → Compliance |
| Fail2ban | Security & Access → Fail2ban |
| Tenant quota reached | Security & Access → Tenants |
| Remote Access break-glass | Remote Access → Access Requests |
| CrowdSec | Security & Access → CrowdSec |
| Intrusion protection | Security & Access → Intrusion Protection |
| Uptime monitors, certificates and domains, unreachable services | Status → Monitors |
| Incidents and incidents nobody could be paged for | Incidents → Incidents |
| Observe alert rules | Observe → Alert Rules |
| Observe data sources failing | Observe → Data Sources |
| Scheduled dashboard reports | Observe → Snapshots |
| Executions | Automation → Executions |
| Procedures, Runbooks, Approvals, Flows | Automation → the page of that name |
| Change freezes | Automation → Change Calendar |
| Changes made in Core, for people with permission in it | Automation → Recent Changes |
| AI usage limits | Artificial Intelligence → Usage |
| Unreviewed runs blocked | Automation |
| Cost budgets | Overview → Cost |
| Notification sources rejecting requests | Notifications → Sources |
| Plugin alerts | Integrations |

Account security alerts, Core and worker failures, OpenBao sealed, and events from Notifications sources you added yourself (such as a GitLab webhook) belong to no section and are never silenced. Each event type's section is in `GET /api/notify/event-types` as `section`.

Notifications silenced this way are not sent later when you show the section again. In a route's trace, a silenced delivery is **suppressed** with "does not see" and the section. Alerts sent to shared channels (a team's Slack channel, say) are not anyone's own, so hiding does not change them.

## Overview and search

Core leaves your hidden sections out of what it sums up for you, with the same rule as notifications: anything **critical** still shows.

- **Needs Attention** (`GET /api/attention`): an alert belongs to its event type's section (the table above); other items belong to the page they open: approvals to Automation → Approvals, vulnerabilities to Security & Access → Vulnerabilities, failed executions to Automation → Executions, expiring server certificates to Infrastructure → Servers. Items about Core's own certificate and encryption open Settings and always show.
- **Summary counts** (`GET /api/summary`): open and critical alert counts leave out warnings from your hidden sections. The counts of a hidden page are left out: Environments, Servers (and expiring certificates), Image Updates, Executions, GitOps Automation, Schedules and Backups.
- **Infrastructure Overview** (`GET /api/infrastructure/overview`): items belong to the page they open (Servers, Monitoring, Containers, Kubernetes, Compose Stacks, Docker Swarm, Proxmox, Image Updates, Executions). Critical, warning and firing counts are made from the items you see, failed deployments count only when Executions shows, and image updates only when Image Updates shows.
- **Search**: every search result type belongs to the section of the page its results list on, and Core leaves out every result of a type whose section you hid: in the command palette, the Search page, its totals and facets, and the type list (`GET /api/search/types`, which gives each type's `section`). Plugin result types, including plugins' live results, belong to Integrations.

| Search results | Section |
|---|---|
| Servers | Infrastructure → Environments |
| Compose stacks, stack services | Infrastructure → Compose Stacks |
| Containers | Infrastructure → Containers |
| Docker Swarms | Infrastructure → Docker Swarm |
| Inventory | Infrastructure → Inventory |
| Git repositories, registries, Git webhooks | Integrations → the page of that name |
| Plugins | Integrations → Marketplace |
| Plugin pages and plugin result types | Integrations |
| Checkouts, image builds, build runners, resource syncs, HTTP routes | Automation → the page of that name |
| Actions, flows, apps, procedures, schedules, pipelines | Automation → the page of that name |
| Connection resources | Automation → Connections |
| Workspaces | Automation |
| Websites | Websites → Sites |
| Backup policies | Backup & Recovery → Backups |
| Uptime monitors, status pages | Status → the page of that name |
| Users, groups | Security & Access → Identity & Access |

The administrator pages that show every event (Notification Events, a route's trace) and direct links are unchanged.

## Quick Access

Pages you starred for [Quick Access](QUICK-ACCESS.md) follow one rule. Your own hiding never hides a favourite: a page you starred stays in the Quick Access menu, the sidebar's Favourites block and search after you hide its section, while the page itself leaves the page list. An administrator's **Always Hidden** always wins: the favourite does not show while its page or workspace is Always Hidden for you. It is kept, not deleted. Every new workspace page can be starred by its section name, so a page added to Sections can be starred too. The same rule applies to pinned views, by the page they belong to.

**Default Favourites**, under the section settings in Identity & Access, use the same **Applies To** (everyone, a group or a person) to give people favourites. See [Quick Access](QUICK-ACCESS.md#default-favourites).

## Security

Hiding a section is a preference, not a security boundary:

- Permissions and roles still decide what someone may see and do. Someone who may open a hidden page can still open it from a link, and the page's own API answers exactly as before; only the summaries above and search leave it out.
- **Always Hidden** shows **Hidden by Your Administrator** instead of the page in the web app, but it is not a permission either: to stop someone using a part of WeManageIt, change their role or permissions ([Permissions](PERMISSIONS.md)).
- Hiding never removes data and never stops anything running.

## API

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/api/me/sections` | everyone | Your hidden sections, the collapsed sidebar, the lists you group (`grouped`), the size in percent you dragged each pane to (`panes`) and the locks that apply to you. Also in `GET /api/me` as `sections`. |
| PUT | `/api/me/sections` | everyone | Save `hidden` (section names), `sidebarCollapsed`, `grouped` (`alerts`, `events` or `executions` to true or false; lists left out keep their choice) and `panes` (such as `scripts/results`, 1 to 99 percent; panes left out keep their size). |
| GET | `/api/sections/policies` | administrators | Every Always Shown and Always Hidden setting. |
| PUT | `/api/sections/policies` | administrators | Set `modes` (section to `shown`, `hidden` or `choice`) for `scope` `instance`, `group` or `user` and its `scopeId`. Audited. |
| GET | `/api/sections/people/{id}` | administrators | What decides one person's view. |

A section is named by its workspace's id (`observe`) or as workspace/page in lowercase with hyphens (`observe/alert-rules`, `security-access/identity-access`). `GET /api/alerts` leaves out alerts below critical from your hidden sections unless you add `include=hidden`.

## WeManageIt Desktop

The desktop app has the collapse button and a **Sections** page in its account menu, saved to your account as here, so both follow one choice. It hides the same sections from its sidebar, area switcher and search, honours the locks your administrator set (and says why a section is locked), and shows **Show Hidden Sections** in the sidebar while something is hidden. A page your administrator hid shows **Hidden by Your Administrator**. Hiding and locking sections for everyone stays in the browser. Notifications are filtered by Core, so its notifications follow your sections too. See [WeManageIt Desktop](DESKTOP.md#sidebar-and-sections).
