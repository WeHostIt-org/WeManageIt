# Sidebar and sections

You can collapse the sidebar to give pages more room, and hide the workspaces and pages you do not use. Hidden sections leave the sidebar and stop sending you notifications, except critical alerts. Administrators can decide for everyone, a group or one person that a section is always shown or always hidden.

Hiding is a preference, not a permission. It changes what the app shows and which notifications reach you; it never changes what you may do. See [Security](#security).

## Collapse the sidebar

The button at the top left of every page, beside the search box, collapses the sidebar to a narrow rail of icons and expands it again. In the rail, each icon shows its page's name when you point at it, and screen readers read the name as before. The page uses the freed width.

Your choice is saved to your account, so it follows you to every browser, and is applied before the page draws, so nothing jumps while it loads. On a phone (800 pixels wide or less) the sidebar is a drawer behind the menu button as before, and the collapse button is not shown. When you ask for less motion (the operating system's setting, or **Motion: Minimal** in **Appearance & Reading**), the sidebar changes width without sliding.

## Hide sections

Open **Settings → Your Account → Sections**. It lists every workspace you can open, each with its pages, and a **Shown** or **Hidden** switch for each. A change is saved at once; **Undo** puts back the one before, and **Show All Sections** brings back everything you hid.

- Hiding a workspace hides all its pages. Showing it again shows the pages you had not hidden one by one.
- New pages appear in the list on their own, shown.
- **Settings** is never in a section, so you can always get back here.

A hidden section leaves:

- the sidebar and the workspace menu (a workspace whose pages you all hid leaves the menu);
- the command palette and search results (pages, results that list on a hidden page, and commands that open one);
- dashboard widgets that read its data, which say **Hidden in your sections** instead;
- counts and badges in the sidebar;
- your notifications: the inbox under the bell and its unread count, the Alerts list, and emails, chat, push and digests that routes send you. See [Notifications](#notifications);
- the event types offered when you add a row to your notification preferences.

When you have hidden anything, **Show Hidden Sections** at the bottom of the sidebar opens this page.

A link to a hidden page (from a message, a bookmark or a colleague) still opens it, with a line at the top saying it is hidden and a **Show It** button. If you hide the workspace the sidebar is showing, the sidebar moves to the first workspace you still see.

### Locked sections

An administrator may have set some sections to **Always Shown** or **Always Hidden** for you. Their switches are locked and say why, for example **Always shown for your group Ops** or **Hidden by your administrator for everyone**. A link to a page an administrator hid shows **Hidden By Your Administrator** in its place.

## For administrators: master control

Open **Security & Access → Identity & Access → Sections** (also linked from **Settings → People & Access**). Choose who it applies to in **Applies To**: **Everyone (Instance Default)**, a group, or a person. Entries already set are marked with a dot. Each workspace and page then has one of:

| Setting | Means |
|---|---|
| **User's Choice** | The default: this level does not decide, and the person's own switch does unless another level decides. |
| **Always Shown** | Shown, and the person cannot hide it. A page that is Always Shown keeps its workspace shown too. |
| **Always Hidden** | Hidden, and the person cannot show it. A workspace that is Always Hidden hides all its pages. |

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
| Server resource usage | Infrastructure → Monitoring |
| Server offline or unreachable | Infrastructure → Environments |
| Container stopped or unhealthy | Infrastructure → Containers |
| Stack unhealthy, deployed, pulled or failed | Infrastructure → Compose Stacks |
| Image update found or available | Infrastructure → Image Updates |
| Swarm degraded or down | Infrastructure → Docker Swarm |
| Proxmox problems | Infrastructure → Proxmox |
| Backup runs, repository maintenance, backup succeeded, partly failed, failed or interrupted | Backup & Recovery → Backups |
| Vulnerability reports | Security & Access → Vulnerabilities |
| Compliance findings | Security & Access → Compliance |
| Fail2ban | Security & Access → Fail2ban |
| Uptime monitors, certificates and domains, unreachable services | Status → Monitors |
| Incidents and incidents nobody could be paged for | Incidents → Incidents |
| Observe alert rules | Observe → Alert Rules |
| Observe data sources failing | Observe → Data Sources |
| Scheduled dashboard reports | Observe → Snapshots |
| Executions | Automation → Executions |
| Procedures, Runbooks, Approvals, Flows | Automation → the page of that name |
| Change freezes | Automation → Change Calendar |
| AI usage limits | Automation → AI Usage |
| Unreviewed runs blocked | Automation |
| Cost budgets | Overview → Cost |
| Notification sources rejecting requests | Notifications → Sources |
| Plugin alerts | Integrations |

Account security alerts, Core and worker failures, OpenBao sealed, and events from Notifications sources you added yourself (such as a GitLab webhook) belong to no section and are never silenced. Each event type's section is in `GET /api/notify/event-types` as `section`.

Notifications silenced this way are not sent later when you show the section again. In a route's trace, a silenced delivery is **suppressed** with "does not see" and the section. Alerts sent to shared channels (a team's Slack channel, say) are not anyone's own, so hiding does not change them.

## Security

Hiding a section is a preference, not a security boundary:

- Permissions and roles still decide what someone may see and do. Someone who may open a hidden page can still open it from a link, and the API answers exactly as before.
- **Always Hidden** shows **Hidden By Your Administrator** instead of the page in the web app, but it is not a permission either: to stop someone using a part of WeManageIt, change their role or permissions ([Permissions](PERMISSIONS.md)).
- Hiding never removes data and never stops anything running.

## API

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/api/me/sections` | everyone | Your hidden sections, the collapsed sidebar and the locks that apply to you. Also in `GET /api/me` as `sections`. |
| PUT | `/api/me/sections` | everyone | Save `hidden` (section names) and `sidebarCollapsed`. |
| GET | `/api/sections/policies` | administrators | Every Always Shown and Always Hidden setting. |
| PUT | `/api/sections/policies` | administrators | Set `modes` (section to `shown`, `hidden` or `choice`) for `scope` `instance`, `group` or `user` and its `scopeId`. Audited. |
| GET | `/api/sections/people/{id}` | administrators | What decides one person's view. |

A section is named by its workspace's id (`observe`) or as workspace/page in lowercase with hyphens (`observe/alert-rules`, `security-access/identity-access`). `GET /api/alerts` leaves out alerts below critical from your hidden sections unless you add `include=hidden`.

## WeManageIt Desktop

The desktop app does not have the collapsed sidebar or hidden sections yet. Notifications are filtered by Core, so its notifications already follow your sections.
