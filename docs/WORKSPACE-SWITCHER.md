# Header and workspace switcher

The header is on every page. It says where you are, takes you anywhere else, and shows what waits for you and what is running. Its workspace button opens the switcher, which fills most of the screen with your workspaces and leaves the page you were on blurred around it.

Everyone gets them. If you prefer the header and menu from before, see [Use the classic header](#use-the-classic-header).

## The header

From left to right:

- **Collapse Sidebar** (on a phone, the menu button). See [Sidebar and sections](SECTIONS.md#collapse-the-sidebar).
- The **workspace button**: the icon and name of the workspace you are in. It opens the switcher.
- Where you are: the page, and what is open on it.
- **Search or Jump To**: opens the switcher with the cursor in its search. **Ctrl+K** (or **/** when you are not typing) does the same.
- **Add Environment**, on the pages that offer it and for those who may.
- **Quick Access**: your starred pages ([Quick Access](QUICK-ACCESS.md)).
- **Running Now**: your running executions with a count, and those that just finished ([Executions](JOBS.md)).
- The bell: see [Needs You](#needs-you).
- For administrators, while the Compose file lacks the cache service: a file icon, **Add Valkey to Your Compose File**. It says what to do, and **Acknowledge for 7 Days** puts it away for you, in every browser ([Valkey and in-app upgrades](UPGRADES.md#valkey-and-in-app-upgrades)).
- **Help**: What's New, the Welcome Page, the Setup Checklist and the tours ([Welcome Page, Tours and Setup Checklist](ONBOARDING.md)), then Docs and Wiki, Quick Access, Help for This Page, Show Explanations and Keyboard Shortcuts. Administrators also have **Version and Updates**, which opens the version and its release notes and says when an update is available.
- Your **account**: Account Settings, Sign-In and Security, Accessibility, the light or dark theme, Use Classic Header and Sign Out.

In a narrow window, or with large text, the names go first, then the less used buttons move into your account menu. Nothing is lost at 320 pixels.

## The switcher

Workspaces are in groups by what you come to do: **Start Here**, **Run**, **Protect**, **Watch**, **Publish**, **Team** and **Connect**. Each has a line about what it is for. The one you are in is marked **You Are Here**. Choose one to go to it. A plugin with a workspace area of its own is listed after them, under **Products**.

It lists only workspaces you may open and have not hidden in [Sections](SECTIONS.md). A workspace whose pages are all for administrators is not listed for anyone else. To use one you do not see, ask an administrator for access.

### The status lines

Under some workspaces a line says how things are now, for example **1 of 3 servers offline** or **All 12 monitors up**. A problem has an icon as well as a colour. The lines come from what WeManageIt knows at that moment and from what you may read:

| Workspace | The line is about |
|---|---|
| Infrastructure | Servers that do not answer |
| Automation | Approvals waiting for you, or your running executions |
| Infrastructure as Code | Runs that failed in 24 hours or are running, or the number of projects |
| Remote Access | Open sessions |
| Backup & Recovery | The last run of each backup policy (administrators) |
| Observe | SLOs low on, or out of, error budget |
| Status | Monitors that are down |
| Incidents | Open incidents |
| Notifications | Your unread notifications |
| Websites, Web Views, File Sharing, Integrations | How many you have |
| Work | Issues assigned to you |

A workspace without a line has nothing to report, or its answer could not be read. The lines are read when the switcher opens, and again at most every 30 seconds.

### Pin a workspace

Point at a workspace and choose the pin (**Pin Observe**, for example). Pinned workspaces are listed first, under **Pinned**, and stay in their own group too. Pins are saved to your account.

### Jump Back In

The last pages you opened in this browser, up to five.

### Search

Type to search workspaces, pages, servers and other resources, commands and the documentation. It is the same search as the [Search](SEARCH.md) page, with workspaces first. Clear the box to see the workspaces again.

### Needs You

Beside the workspaces, and under the bell:

- approvals you can answer;
- open incidents you may see, with their number beside **Incidents**;
- unread notifications that need attention.

The number on the bell counts the approvals and incidents. A dot means only unread notifications. Your whole [inbox](NOTIFICATIONS.md) is under the bell as well.

Below it are **Running Now** and **Learn**, with your team's Docs and this wiki. A running execution shows a turning ring, one that waits shows a clock, and one that reports its progress shows it with a bar, read again every 5 seconds while you look.

### The footer

Your name and **Account** open your account settings. Beside them are **Accessibility**, the light or dark theme, **Settings** and **Sign Out**. **Accessibility**, here and in your account menu, opens a panel with the display, text, spacing, motion and help settings, which apply at once. **Open Account Settings** at its foot opens the full settings ([Help and accessibility](ACCESSIBILITY.md#accessibility)). Escape closes only the panel.

## Items from other workspaces

A link never takes you out of your workspace. When you follow one to something that lives elsewhere, such as a Server from a Work issue, it opens as a full page where you are: the sidebar and the workspace button stay. The same goes for search results, notifications and plugins.

A bar over the page leads back to where you came from. **Open in Infrastructure** (or the item's own workspace) moves you there; the browser's Back button returns. You also move when you choose a workspace in the switcher, or a page in the sidebar or its **All Workspaces** list.

Reloading the page keeps the workspace it was open in. A link you share, or open in a new tab, opens in the item's own workspace.

### Related Activity

Some workspaces have their own tab of a page that lives in another, in the sidebar's **Related Activity** group. The tab shows what belongs to that workspace, and **All Workspaces** at its top shows the rest:

| Page | Lives in | Also in |
|---|---|---|
| [Alerts](ALERTS.md#triage) | Overview | Infrastructure, Backup & Recovery, Security & Access, Observe, Status |
| [Recent Changes](CHANGE-TIMELINE.md#find-a-change) | Automation | Infrastructure, Backup & Recovery, Security & Access |
| [Executions](JOBS.md#in-other-workspaces) (administrators) | Automation | Infrastructure, Backup & Recovery, Security & Access |
| [Incidents](INCIDENTS.md#in-other-workspaces) | Incidents | Infrastructure, Status, Observe, Security & Access |
| [Issues](WORK.md#in-other-workspaces) | Work | Infrastructure, Security & Access, Observe |
| [Docs](DOCS-WORKSPACE.md#in-other-workspaces) (its spaces) | Docs | Infrastructure, Backup & Recovery, Security & Access |
| [Runbooks](RUNBOOKS.md#in-other-workspaces) | Automation | Infrastructure, Incidents, Backup & Recovery |

Alerts and Recent Changes show from the start. The others are off until you turn them on, so the sidebar grows only by choice: **Choose Tabs** under Related Activity opens the switches. Without its tab, a page opened from a link still opens where you are, as above.

What belongs to a workspace comes from links that are stored, never from a guess at a name. An incident, issue, space or Runbook you make in a workspace's tab stays listed there.

Nothing is copied: it is one page and one list, with the same permissions. Each tab can be hidden on its own in [Sections](SECTIONS.md#tabs-in-several-workspaces).

## Keyboard

| Key | Does |
|---|---|
| **Ctrl+K**, **/** | Opens the switcher in its search. Ctrl+K closes it again |
| **Arrow keys** | Move through the workspaces, or the search results |
| **Home**, **End** | First and last workspace |
| **Enter** | Opens the workspace or result |
| **Ctrl+Enter** | Opens the Search page with what you typed |
| **Esc** | Clears the search, then closes the switcher |

Tab stays inside the switcher while it is open, and closing it returns you to where you were. On a Mac, use **⌘** for Ctrl. **Help → Keyboard Shortcuts** lists these too. With [motion set to Minimal](ACCESSIBILITY.md), nothing slides or fades.

## Use the classic header

Choose **Use Classic Header** in your account menu, or **Settings → Your Account → Workspace Switcher**, then **Classic** under **Header and Switcher**. It brings back both the header and the workspace menu from before. Choose **New** in the same setting to return.

To keep the new header but switch workspaces from the old drop-down menu, choose **New Header, Classic Menu**. The workspace button then opens that menu; **Ctrl+K** and **Search or Jump To** still open the search.

The choice is saved to your account, so it follows you to every browser.

### For administrators: the instance default

**Settings → General → Workspace** has **Header and Switcher**. It decides for everyone who has not chosen for themselves. It has the same three choices, and is **New** unless you change it.

## Security

The switcher shows and links to what you may already open; it gives no access. Each status line is a request made as you, so what you may not read is left out, not counted. Pins and the header choice are stored with your account's other section preferences (`PUT /api/me/sections`, `switcher` and `pinnedAreas`), and only you can change them.