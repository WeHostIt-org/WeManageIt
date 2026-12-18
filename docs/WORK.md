# Work

The **Work** area tracks work as issues in projects. Each project has a key, a lead and its own rights; issues have a key such as `OPS-12`, a type, a status, fields your team adds, comments, files, time logged and links to the infrastructure they are about.

Work is part of the full WeManageIt only. The standalone apps (Status, Observe, Vulnerabilities and Backup) do not include it, and it is not opened inside tenants yet: only the platform's people use it.

## Pages

| Page | What it shows |
|---|---|
| Your Work | Open issues assigned to you, issues you watch and issues you opened lately |
| Work Projects | Projects you may browse; project leads and administrators manage them here |
| Issues | Every issue you may browse, with search and filters; an issue opens over it at `#work/<KEY>` |
| Work Settings | Issue types, statuses, link types, custom fields, screens, workflows and the area's limits |

## Getting Started

1. On **Work Projects**, choose **Create Project**. Give it a name and a key: 2 to 10 capital letters and digits, starting with a letter. The key starts every issue key and never changes.
2. Pick a template. It decides the issue types the project starts with:

   | Template | Issue types |
   |---|---|
   | Software | Initiative, Epic, Story, Task, Bug, Sub-task |
   | Kanban | Epic, Task, Bug, Sub-task |
   | Tasks | Task, Sub-task |
   | Incidents | Incident, Task, Sub-task |

   You can enable other types later under **Manage**, **Details**.
3. Under **Manage**, **Rights**, add rules to share the project (see [Rights](#rights)). Until you do, only you (the lead) and administrators see it.
4. On **Issues**, choose **Create Issue**.

## Rights

Projects are private by default. The project's lead and WeManageIt administrators hold every right in it. Everyone else gets rights from the project's rules:

| Right | Lets a person |
|---|---|
| Browse | See the project and its issues. Every other right needs it |
| Create Issues | Create issues |
| Edit Issues | Change issues' fields, log work, attach files, link issues and add references |
| Assign | Change who an issue is assigned to |
| Change Status | Move issues to another status |
| Comment | Comment and react to comments |
| Delete Issues | Move issues to the trash and restore them |
| Manage Watchers | Add and remove other people as watchers |
| Administer | Everything above, plus the project's details, rights, components and versions |

A rule applies to a person, a group or everyone signed in, and gives a set of rights. **Viewer**, **Commenter**, **Member** and **Admin** are ready-made sets you can change. A **deny** rule takes every right away from whoever it names, whatever other rules say.

Someone without Browse never learns a project or its issues exist: a key they may not see answers "not found", searches leave them out, links to them are hidden and nobody is told about them.

Who may create projects is a setting (**Work Settings**, **General**): everyone signed in, operators and administrators, or administrators only (the default is operators and administrators). Whoever creates a project leads it unless they name another lead, and then keeps Administer.

## Issues

An issue has a summary, a type, a status, a priority (highest to lowest), an assignee, a reporter, labels, components, fix and affected versions, a due date, estimates, a parent and the custom fields that apply to it. Its description and comments are Markdown.

**Keys.** Issue numbers come from the project in order and are never reused, even for issues in the trash.

**Hierarchy.** Each issue type has a level: sub-tasks (level -1) sit under standard issues (level 0), standard issues under epics (level 1), and epics under higher levels such as Initiative (level 2) up to the highest level the settings allow. A parent is always one level above, in the same project.

**Statuses.** Every status belongs to a category: to do, in progress or done. Moving an issue to a done status asks for a resolution (Done, Won't Do, Duplicate or Cannot Reproduce) and records when it was resolved; moving it back clears both. For now any status may follow any other; workflows come later.

**Editing at the same time.** Every save names the version of the issue it started from. If someone saved in between, the save is refused so nothing is overwritten: reload the issue and make the change again.

**History.** Every change, by whom and when, is kept on the issue's **History** tab. Changes to fields you may not see are left out.

**Trash.** Moving an issue to the trash hides it; nothing is deleted. People with Delete Issues see it under **Issues** with the status filter **In the Trash** and can restore it. An issue with child issues cannot be moved to the trash.

**Archived projects** keep their issues, read-only. Restore the project to work on them again.

## Comments, Watchers and Votes

Comments are **internal** (your team) or **public** (also for customers, once a service desk exists). Their authors and project administrators can edit or remove them; a removed comment is hidden, not erased. Reactions are a fixed set of six.

Mention someone with `@username` in a description or comment. They get a notification only if they may browse the project when it is sent. People also hear when an issue is assigned to them.

You watch the issues you create. Anyone who may browse an issue can watch it or vote for it.

## Work Log

**Log Work** records time spent, written as `1d 2h 30m`, `90m` or `1.5h` (a day is 8 hours). The issue's remaining estimate goes down by the same amount. A log can be removed by the person who logged it or a project administrator.

## Files

Files attach to an issue up to the size set in **Work Settings** (10 MB by default), and only of the types listed there. Pages, scripts, programs, shortcuts and Office files with macros (such as `.html`, `.mhtml`, `.svg`, `.js`, `.php`, `.exe`, `.dll`, `.lnk`, `.reg` and `.docm`) are never accepted, whatever the list says. A file's type is read from its bytes, and files always download; they never open as a page in the browser. At most 100 files an issue. A person moves at most three files at once (uploads and downloads), and the server a dozen; past that, try again shortly. A removed file is hidden, not erased.

## Links and the Infrastructure Panel

**Linked Issues** connects issues with a link type: Blocks, Relates, Duplicates and Clones exist, and administrators add more. Linking needs Edit Issues on this issue and Browse on the other.

The names of linked assets, alerts and Runbooks are read for each reader with their own rights; someone who may not read one sees only its ID, marked not available. History names a linked issue only to readers who may browse it. 

The **Infrastructure** panel shows what the issue is about, live and as you are allowed to see it:

- **Inventory assets** with their current health. An asset you may not read shows as not available.
- **Alerts** linked to the issue, and open alerts on its linked assets.
- **Runbooks**, **deployments** and **development items** (branches, commits, merge requests and pipelines), with a title and an address.

Assets, alerts and Runbooks are checked as you when you add them: you can only link what you can see.

## Custom Fields

Administrators add fields under **Work Settings**, **Custom Fields**. A field has a type, which never changes once saved:

| Type | Holds |
|---|---|
| Short Text, Long Text | Text, with an optional maximum length |
| Number, Duration | A number with optional limits; a duration is whole minutes |
| Date, Date and Time | A date, or a moment |
| Select List, Multi-Select List, Checkboxes | One or several options |
| Cascading Select | An option and an optional second-level option under it |
| Person, Group | Someone, or a group |
| Labels | Words without spaces |
| Web Address | An `http` or `https` address |
| Version | One of the project's versions |
| Inventory Asset, Alert, Runbook | Something the person setting it may see |
| Money | An amount and a three-letter currency |

Each field applies to the projects and issue types you choose, or to all. It can be **required** when an issue is created (Create Issues is enough to fill it in then), have a default, and be visible or changeable only by project administrators. Changing an issue's type brings the new type's fields: its required fields need a value, its defaults are filled in, and values of fields that do not apply to the new type are cleared (the history keeps them). Options are never deleted: disable them instead, and archive a field to hide it from forms while issues keep their values.

## Screens

A screen lists the fields a form shows, in order: the **Create**, **Edit**, **View** and **Status Change** forms. Under **Work Settings**, **Screens**, choose a form and, optionally, a project and an issue type, then add, order and remove fields. The most specific screen applies: a project and type's, then a project's, then a type's, then the one for all projects. Without any, a built-in screen lists every field. Project administrators may set their own project's screens through the API.

## Workflows

A workflow is the statuses an issue moves through and the transitions between them. Each project follows a default workflow and may choose another for some issue types: open the project under **Work Projects**, then **Workflows** (project administrators). Changing a project's workflow moves its issues onto it at once; an issue whose status the new workflow lacks goes to the workflow's first status, and its history says so. At most 10,000 issues move in one change. Changing an issue to a type that follows another workflow is for project administrators, and waits until no status change of the issue waits for an approval.

Seven workflows come built in: **Simple**, **Scrum**, **Kanban**, **Bug Triage**, **Incident**, **Change** (with an approval before work starts and a change freeze check) and **Service Request**. A new project follows the one its template suggests.

**Using a workflow.** On an issue, **Change Status** lists the transitions you may use from its status now. A transition asks for what it needs first: a resolution when it ends in a done status, custom fields a validator requires, and an optional comment. A field you may not see is never named: the transition says only that a field is not available to you. A transition with an approval does not happen at once: linked and child issues are checked when you ask, then the issue shows **Waiting for Approval** until someone approves it under [Approvals](APPROVALS.md), and the person who asked may **Withdraw** it. One change waits per issue. When it is approved, the change is made as the person who asked, as they are now, and only if the issue, its workflow version and the transition are as they were when they asked; otherwise it closes with a note and nothing moves. An approval that expires or is withdrawn closes the change too.

**Editing a workflow** (administrators, under **Work Settings**, **Workflows**). Choose **Edit Draft**: the draft holds your changes while issues keep following the published version. Add statuses, choose the one issues start in, and add transitions. Each transition goes from some statuses (or from any status) to one status and may have:

- **Conditions**, which decide who sees it: the assignee, the reporter, the project lead or project administrators, or a field's value. A condition on a field only project administrators may see still decides for everyone, without telling anyone else why; the editor warns you.
- **Validators**, checked when it is used: required fields, linked issues done, child issues done, and no change freeze in [Change Calendar](CHANGE-CALENDAR.md).
- **Actions**, run after it, with the rights of the person using it: set a field, assign, clear the resolution, add a comment, create a linked issue, notify people, call a webhook (https and public addresses only) or run a [Flow](FLOWS.md). Webhooks and Flows run shortly after the change, from a queue: at most 60 a minute and 1,000 waiting per tenant. A Flow runs only if the person using the transition may run it themself, and never when a Flow led to the change or three Flows already did. A failed or skipped webhook or Flow is noted in the issue's history; the status change stands.
- **An approval**: who may approve, for how long, and whether the person asking may approve their own change.

The **Diagram** lays the statuses out in to do, in progress and done columns; choose a status (or Tab to it and press Enter) to see its transitions. The **Text** view shows the same as lists. **Simulate** walks a path of statuses and says which transition each step uses and what it checks.

**Publishing.** Save the draft, then **Publish**. The draft becomes the next version for every issue on the workflow at once. When the version drops statuses that still hold issues, choose where those issues go (at most 10,000 at once); each move is in the issue's history. Approvals waiting on an older version close as failed when answered. **Versions** lists what was published, when, by whom and how many issues moved. **Download Markdown** and **Download Image** export the workflow for documents; webhook addresses show only their host.
## Settings

**Work Settings**, **General**, for administrators:

- **Who May Create Projects.**
- **Largest File (MB)**, 1 to 100.
- **File Types Issues May Hold**, as extensions.
- **Highest Issue Level**, 1 (epics) to 5; 2 by default, for initiatives. It cannot go below a level an issue type uses.

## Command Line

```text
wmi work projects [--json]
wmi work issues [--project KEY] [--q TEXT] [--assignee me|none|ID] [--open] [--json]
wmi work issue <KEY> [--json]
wmi work create --project KEY --type NAME --summary TEXT [--description TEXT] [--priority P]
wmi work comment <KEY> --body TEXT [--public]
wmi work move <KEY> --status NAME|--transition ID [--resolution R]
wmi work transitions <KEY> [--json]
```

The commands act with your rights, like the API.

## AI Clients

AI clients connected over [MCP](MCP.md) may read Work with the rights of the person they act for: `wmi_work_search_issues`, `wmi_work_get_issue` and `wmi_work_my_work`. Issue text is masked for secrets and marked as data. AI clients cannot create, change, comment on or move issues, and never approve a status change.

## API

Everything above is in the API under `/api/work` (see the [API reference](openapi.json)). Every change is audited.
