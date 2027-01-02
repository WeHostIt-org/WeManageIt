# Work

The **Work** area tracks work as issues in projects. Each project has a key, a lead and its own rights; issues have a key such as `OPS-12`, a type, a status, fields your team adds, comments, files, time logged and links to the infrastructure they are about.

Work is part of the full WeManageIt only. The standalone apps (Status, Observe, Vulnerabilities and Backup) do not include it, and it is not opened inside tenants yet: only the platform's people use it.

## Pages

Work has two levels. The sidebar holds what spans projects; everything about one project is in that project, as tabs.

### The Sidebar

| Page | What it shows |
|---|---|
| Home | What needs you first: approvals you may answer, comments that mention you, and your issues that are late or flagged. Under it, the issues assigned to you, those you watch and those you viewed, what is due and planned today, and the projects, boards, filters and dashboards you starred or opened lately. The number beside **Home** counts what needs you |
| Projects | Projects you may browse, and **Create Project** |
| Starred Projects | The projects you starred, one click away |
| Starred Views | The boards, filters and dashboards you starred |
| Recent Projects | The projects you opened last that are not starred |
| Filters | Search with WQL or the basic builder; the built-in **All Issues** filter; saved, shared and subscribed filters; export and bulk changes |
| Dashboards | Dashboards of gadgets: statistics, filter results, tables, created vs resolved, burndown and more |
| Plans | Projects and teams planned together, with scenarios, capacity and risks (see [Planning](#planning)) |
| Goals | Outcomes with a target date and the progress of the issues that deliver them |
| Teams | The people who plan together, their hours a week, and absences |
| Work Settings | What every project shares: issue types, statuses, link types, priorities, resolutions, custom fields, screens, workflows, automation rules, SLA calendars, customers, canned responses, imports and the area's limits |

**Create** in the header creates an issue from any Work page, in the project that is open or the one you opened last.

### A Project

A project opens with its name and key over these tabs. Star it with the star beside its name; stars are your own. The menu beside the star opens **Project Settings**. Boards, filters and dashboards have a star beside their picker, which lists the starred ones first.

| Tab | What it shows |
|---|---|
| Summary | What is open, created, done, due soon, overdue and unassigned; issues by status, priority, type and person; what is due next and what changed lately (see [Project Summary](#project-summary)) |
| Timeline | Planned work over weeks, months or quarters: issues with start and due dates, progress, blockers, sprints and releases |
| Backlog | A board's ranked backlog, with a scrum board's sprints, the epics, the versions and retrospectives |
| Board | The project's issues in columns: kanban boards, and scrum boards' active sprints |
| List | The project's issues, with search, filters, groups, a query box and saved views (see [A Project's List](#a-projects-list)) |
| Calendar | Due dates, sprints and releases by month, the issues with no due date, and a subscription for calendar apps |
| Reports | Burndown, burnup, velocity, sprint reports, flow, cycle time, age and workload charts of a board |
| Queues | Service projects only: the desk's queues of customer requests, with counts and SLAs (see [Service Desk](#service-desk)) |
| Project Settings | From the project's menu: Details, People and Access, Security Levels, Issue Templates, Components, Versions, Workflows, Boards, Notifications, Service Desk, Automation and Integrations. **Advanced**, under the list, also lists Security Levels, Statuses, Fields, Automation and Integrations; the browser remembers it, and a link to one of them always opens it. People who do not administer the project see only what they may read |

On a narrow window the tabs scroll sideways, with a button at each end, and the sections of a settings page become a list to choose from.

Each section of Work Settings says what it applies to: every Work project, every service desk, the projects an entry names, or, for canned responses, your own account and the desks you share one with. Each section of Project Settings names the project, except releases across projects and automation rules, which name their own projects. A form shows **Unsaved changes** until you save it or put the values back.

**An issue beside the page.** Choosing an issue on a project's tab opens it in a panel beside the tab, so the board, backlog or list stays in view. Read it, change its fields, comment and move it on there; the page behind follows. **Escape** or **Close** closes the panel, and so does the browser's Back. **Open Full Page** opens the issue at `#work/<KEY>`, as does holding Ctrl (Command on a Mac) for a new tab. Where there is no room for a panel, such as on a phone, the issue opens on its own page at once.

Drag the bar between the page and the panel to make the panel wider or narrower, or focus the bar and use the arrow keys; Work remembers the size. To read issues in a popup over the page instead, choose **Open Issues in a Popup** in the issue's menu. **Open Issues in the Side Panel** changes it back. The choice is yours alone and goes with your account.

**Links.** A tab's address is `#work-project/<KEY>/<tab>`, such as `#work-project/OPS/board`, with its board, filters or open issue (`?issue=OPS-12`) after it, so a view can be shared or pinned. Addresses from before projects had tabs still work: `#Work boards`, `#Backlog` and the like open the project they name, else the one you opened last, else **Projects**; `#Issues` with filters but no project opens **All Issues**.

### Project Summary

**Summary** counts the project's issues, without the trash. **Created**, **Done** and **Due Soon** cover 7 days. Each bar names its part and says its count and share in words; choose one to list those issues. **Recent Activity** shows who created, moved, assigned, dated or resolved what.

## Getting Started

1. On **Projects**, choose **Create Project** and pick a [template](#project-templates): by kind of work, or by a word such as *campaign*. It shows the statuses, issue types, fields and request forms it sets up. Or choose **Custom Project** and [set it up yourself](#custom-projects).
2. Give the project a name and a key: 2 to 10 capital letters and digits, starting with a letter. The key starts every issue key and never changes. The project opens on the tab its template is for.
3. Under **Project Settings**, **People and Access**, add rules to share the project (see [Rights](#rights)). Until you do, only you (the lead) and administrators see it.
4. Choose **Create** in the header.

### Project Templates

A template sets up a project's issue types, workflow, first [board](#boards), and for some its custom fields and support portal with request forms. Everything can be changed later under **Project Settings**.

| Template | Issue types | Workflow | Opens on | Fields |
|---|---|---|---|---|
| **Software Development** | | | | |
| Scrum | Epic, Story, Task, Bug, Sub-task | Scrum | Backlog |  |
| Kanban | Epic, Task, Bug, Sub-task | Kanban | Board |  |
| Bug Tracking | Epic, Bug, Task, Sub-task | Bug Triage | List |  |
| Software | Initiative, Epic, Story, Task, Bug, Sub-task | Scrum | Board |  |
| DevOps | Epic, Story, Task, Bug, Incident, Sub-task | DevOps | Board | Environment |
| Product Roadmap | Idea, Epic, Task | Product Roadmap | Timeline | Impact, Effort |
| Cross-Team Planning | Initiative, Epic, Milestone, Task | Simple | Timeline |  |
| Release Management | Release, Task, Bug, Sub-task | Release | Board | Release Date, Release Notes |
| Acceptance Testing | Test Case, Bug, Task | Acceptance Testing | Board | Expected Result, Test Environment |
| **IT and Service** | | | | |
| Service Desk | Task, Incident, Problem, Change, Sub-task | Simple | Queues |  |
| IT Service Management | Service Request, Incident, Problem, Change, Task, Sub-task | Service Request | Queues |  |
| General Service Desk | Service Request, Task, Sub-task | Service Request | Queues |  |
| Customer Support | Service Request, Bug, Task, Sub-task | Service Request | Queues |  |
| HR Service Desk | Service Request, Task, Sub-task | Service Request | Queues |  |
| Facilities Requests | Service Request, Task, Sub-task | Service Request | Queues | Location |
| Legal Requests | Service Request, Task, Sub-task | Legal Request | Queues | Needed By, Other Party |
| Incidents | Incident, Problem, Change, Task, Sub-task | Incident | Board |  |
| **Project Work** | | | | |
| Project Management | Epic, Milestone, Task, Sub-task | Simple | Timeline |  |
| Task Tracking | Task, Sub-task | Simple | List |  |
| Work Breakdown | Epic, Deliverable, Task, Sub-task | Simple | List |  |
| Event Planning | Milestone, Task, Sub-task | Event Planning | Calendar | Supplier, Cost |
| Procurement | Purchase, Task, Sub-task | Procurement | Board | Supplier, Cost, Delivery Date |
| Document Approval | Document, Task, Sub-task | Document Approval | Board | Document Link |
| Policy Management | Policy, Task, Sub-task | Document Approval | List | Next Review, Document Link |
| **Marketing and Design** | | | | |
| Campaign Management | Campaign, Task, Sub-task | Campaign | Timeline | Channel, Budget |
| Content Calendar | Content, Task, Sub-task | Content | Calendar | Channel, Published At |
| Product Launch | Epic, Milestone, Task, Sub-task | Simple | Timeline |  |
| Web Design | Epic, Page, Task, Bug, Sub-task | Web Design | Board | Design Link |
| Asset Creation | Creative, Task, Sub-task | Content | Board | Format, Design Link |
| **Sales, People and Finance** | | | | |
| Sales Pipeline | Deal, Task, Sub-task | Sales Pipeline | Board | Company, Deal Value, Expected Close |
| Lead Tracking | Lead, Task, Sub-task | Lead | Board | Company, Lead Source |
| Recruitment | Candidate, Task, Sub-task | Recruitment | Board | Position, Candidate Source |
| Employee Onboarding | New Hire, Task, Sub-task | Onboarding | Board | First Day, Department |
| Performance Reviews | Review, Task, Sub-task | Performance Review | List | Review Period |
| Budgeting | Budget Item, Task, Sub-task | Approval | List | Department, Amount |
| Month-End Close | Milestone, Task, Sub-task | Month-End Close | Calendar |  |
| Expense Tracking | Expense, Task | Expense | List | Amount, Expense Type, Expense Date |

The templates under **IT and Service**, except Incidents, turn the [service desk](#service-desk) on. All but **Service Desk** bring request forms too.

- **What is added.** Issue types, statuses and workflows a template needs are added to Work when its first project is made, and shared after that. One of the same name you already have is used as it is. A template's custom fields show only in the projects made from it.
- **Approvals.** In Procurement, Document Approval, Policy Management, Budgeting and Expense Tracking, an operator or administrator approves before the work goes on (see [Workflows](#workflows)).
- **Your own templates.** **Save as Template**, under **Project Settings**, **Details**, keeps a project's issue types, workflows, boards, screens, choice of fields, components, request forms and notices. Issues, people, rights, the assets offered on forms and plugin forms are left out. Everyone who may create projects finds it first in **Create Project**, with the names it holds, such as its components. Its author and administrators remove it there; projects made from it stay as they are. There can be 50. A later change to the project does not change the template.

### Custom Projects

**Custom Project**, above the templates in **Create Project**, starts from three statuses and the Task type, all yours to change. You set the project up on its own board:

- **Columns.** Each column is a status, up to 20. Name it, move it with the arrows, remove it, or add another. **Counts as** says whether its issues are to do, in progress or done, for reports and progress. New issues start in the first column.
- **Issue Types.** Choose any that Work has or a template brings. Administrators also add **New Type**; it becomes one of Work's shared issue types.
- **Fields.** Up to 50 [custom fields](#custom-fields), each with a name and a type, and its choices with commas between. The example card shows them.
- **Options.** The tab the project opens on; [Move Freely](#moving-freely), on to begin with; **Sprints**, for a Scrum board with a backlog; and **Support Portal**, for the [service desk](#service-desk).

The statuses, fields and workflow are [the project's own](#a-projects-own-setup), so its administrators change them under **Project Settings** and no other project is affected. The workflow has no rules: with **Move Freely** off, issues still go from any status to any other until someone adds rules to it. To use the set-up again, save the project as a template.

### Keyboard Shortcuts

Press **?** anywhere in Work for the list, which also turns single keys off for you. Keys do nothing while you type or while a dialog is open.

| Key | Does |
|---|---|
| C | Create an issue |
| / | Go to the page's search box |
| J, K | Go to the next or the previous issue; Enter opens it |
| A | Assign the open issue |
| I | Assign the open issue to you |
| L | Change the open issue's labels |
| W | Watch the open issue, or stop |
| M | Write a comment |
| E | Edit the open issue |
| . | Open the issue's actions |
| Z | Show the board full screen, or leave it |
| ? | Show the shortcuts |

## Rights

Projects are private by default. The project's lead and WeManageIt administrators hold every right in it. Everyone else gets rights from the project's rules:

| Right | Lets a person |
|---|---|
| Browse | See the project and its issues. Every other right needs it |
| Create Issues | Create issues |
| Edit Issues | Everything in **Edit Fields**, **Schedule Issues**, **Link Issues**, **Attach Files** and **Log Work**, and add references, flags and participants, and press rule buttons |
| Edit Fields | Change issues' fields, such as the summary, priority, labels, parent, estimates and custom fields |
| Schedule Issues | Change start and due dates, move issues between the backlog and planned sprints, and rank them |
| Link Issues | Link issues to each other, and remove links |
| Attach Files | Attach files, and remove their own |
| Log Work | Log time, and change or remove their own entries |
| Assign | Change who an issue is assigned to |
| Change Status | Move issues to another status |
| Change Reporter | Change who reported an issue |
| Delete Issues | Move issues to the trash and restore them |
| Comment | Everything in **Add Comments**, **Edit Own Comments** and **Delete Own Comments** |
| Add Comments | Comment and react to comments |
| Edit Own Comments | Change their own comments |
| Delete Own Comments | Remove their own comments |
| Edit All Comments | Change anyone's comments |
| Delete All Comments | Remove anyone's comments |
| Delete All Files | Remove files anyone attached |
| Edit All Work Logs | Change or remove anyone's time entries |
| Manage Watchers | Add and remove other people as watchers |
| Manage Sprints | Create, start and complete sprints, change an active sprint's issues, and write retrospectives |
| Manage Boards | Create, change and remove the project's boards |
| Manage Components | Add, change and remove components |
| Manage Versions | Add, change, release, merge and remove versions |
| Manage Forms | Add, change and remove forms, and their public links |
| Administer | Everything above, plus the project's details, rights and other settings |

**Edit Issues** and **Comment** are wide: each includes its parts, now and when a part is added. Give the parts alone for less, such as Browse, Add Comments and Attach Files. Every other right stands by itself.

A rule applies to a person, a group, a project role or everyone signed in, and gives a set of rights. **Viewer**, **Commenter**, **Member** and **Admin** are ready-made sets; **Change Rights** changes what a rule gives. A **deny** rule takes every right away from whoever it names, whatever other rules say.

A rule can also be for **The Issue's Reporter** or **The Issue's Assignee**: it adds rights on the issues someone reported, or has assigned to them, such as Edit Own Comments for reporters and Change Status for assignees. These people still need Browse from another rule. Such a rule gives only rights about issues, never one about the project, and it cannot deny. Lists and boards offer what a person may do in the whole project; what the reporter or the assignee may do besides is offered in the issue.

### Project Roles

A project role, such as Developer, Tester or Release Manager, has one name in every project and its own people in each. Administrators add, rename and remove roles in **Work Settings**, **Project Roles**. Project administrators choose the people and groups that hold each one under **Project Settings**, **People and Access**. Give a role its rights with a rule. A shared scheme whose rules name roles gives projects the same rights and still lets each one choose its own people. A role that a project's rules name cannot be removed until those rules are.

**Preview Rights**, under the rules, shows what one person could do in the project: each right, whether they would have it, and why (the rule that gives or denies it, the wider right that includes it, that it is only for issues they reported or are assigned, or that they lead the project or administer WeManageIt). It reads the rules as you see them, unsaved changes included, and saves nothing.

Someone without Browse never learns a project or its issues exist: a key they may not see answers "not found", searches leave them out, links to them are hidden and nobody is told about them.

**Security levels** keep single issues from part of a project's people. Project administrators add them under **Project Settings**, **Security Levels**: a name and the people and groups it lets in. An issue with a level is seen only by them, by its reporter and assignee, by the project lead and by WeManageIt administrators; for everyone else it does not exist, in lists, searches, boards, counts, links, calendars, the support portal and notifications alike. Set the level when you create or edit an issue, among the levels that let you in. A child issue starts with its parent's level, and one level can be the default for new issues. A level only narrows what the project's rules give. Chat posts, outbound webhooks and the Change Calendar leave these issues out; Flows start only for owners the level lets in. Sprint totals, reports, capacity and SLA figures count only what the reader may see, so two people can read different numbers. Project administrators may change who a level lets in, themselves included; the audit log keeps the members before and after, and says when people added themselves. Archive a level to stop using it: its issues stay restricted.

Who may create projects is a setting (**Work Settings**, **General**): everyone signed in, operators and administrators, or administrators only (the default is operators and administrators). Whoever creates a project leads it unless they name another lead, and then keeps Administer.

## Issues

An issue has a summary, a type, a status, a priority (highest to lowest), an assignee, a reporter, labels, components, fix and affected versions, a due date, a start date, story points, a sprint, estimates, a parent and the custom fields that apply to it. Its description and comments are Markdown.

**Creating and editing.** **Create Issue** asks for the type first, unless the project has only one, and then for the fields of the project's **Create** [screen](#screens), and takes files too; components, versions and sprints show when the project has some to choose from. **Labels** offers the labels in use, and **Parent** finds the issues one level above by key or summary. A sprint needs **Edit Issues**, and the active one also **Manage Sprints**. **Edit** changes the same fields and the type, to another type at the same level; the type can also be changed in place under **Details**. Project administrators also change the reporter. Tick **Create Another** to keep the form open after an issue is created: the next one starts with the same fields, without the summary, description and files.

**Changing one thing.** The pencil beside the summary, the description or a field under **Details** changes just that, in place: Enter saves and Escape puts it back. Fields without a value are behind **Show More Fields**.

**The next step.** The top of an issue shows how far along its workflow it is, with a button for the next step, such as **Move to In Review**. **Change Status** lists every transition you may use. When another issue still blocks this one, a line there says which.

**Keys.** Issue numbers come from the project in order and are never reused, even for issues in the trash.

**Hierarchy.** Each issue type has a level: sub-tasks (level -1) sit under standard issues (level 0), standard issues under epics (level 1), and epics under higher levels such as Initiative (level 2) up to the highest level the settings allow. A parent is always one level above. Sub-tasks and standard issues have a parent in their own project; an epic may be in an initiative of any project you may browse, and keeps its own project, key, workflow and rights.

**Statuses.** Every status belongs to a category: to do, in progress or done. Moving an issue to a done status asks for a resolution (Done, Won't Do, Duplicate or Cannot Reproduce) and records when it was resolved; moving it back clears both. Which status may follow which is set by the project's workflow; see [Workflows](#workflows).

**Editing at the same time.** Every save names the version of the issue it started from. If someone saved in between, the save is refused so nothing is overwritten: reload the issue and make the change again.

**History.** Every change, by whom and when, is kept on the issue's **History** tab. Changes to fields you may not see are left out. **All** shows the comments and the history as one list. **Oldest First** or **Newest First** above them turns the order around, and this browser remembers it.

**Details.** An issue's fields, custom fields included, stand under **Details**. Choose a value or its pencil to change it there; **Show More Fields** shows the empty ones. An issue with an estimate or logged work also shows a time bar: what was logged, what is left and what went over the estimate. The pin beside the heading chooses fields that come first on every issue you open, also while they are empty.

**Trash.** Moving an issue to the trash hides it; nothing is deleted. People with Delete Issues see it on the project's **List** tab, or under **Filters**, **All Issues**, with the status filter **In the Trash** and can restore it. An issue with child issues cannot be moved to the trash.

**Templates.** **Project Settings**, **Issue Templates** holds what new issues start with: a summary, description, priority, labels and custom field values, for one type or every type. **Create Issue** offers them under **Template**; what you had typed in those fields is replaced, and everything stays yours to change.

**Writing.** Descriptions and comments are Markdown. **Visual** edits the formatted text instead, with the same buttons; **Write** goes back to the Markdown. Paste or drop an image on an existing issue to attach it and show it in the text.

**Files.** Images attached to an issue show as thumbnails; choose one to enlarge it in a popup, where you can zoom, move and download it. Other files download.

**Cloning.** **More**, **Clone** on an issue copies its fields into a new issue of the project, linked to the original; choose whether its files, links and child issues (at most 100) come too. Comments, votes, work logs and history stay with the original. You need Create Issues.

**Moving to another project.** **More**, **Move to Project** needs Delete Issues in the issue's project and Create Issues in the other. Before anything changes it shows the types to choose from, the fields the other project requires and what stays behind: components and versions follow only when the other project has them by name, and the sprint, the parent and fields the project does not use are left. The issue gets the project's next key and its sub-tasks move with it; its old key keeps opening it. It keeps its status when the new workflow has it, and otherwise starts in the first one. An issue with a security level asks for a level of the new project, or none. Portal requests stay on their desk, and an issue with child issues or a waiting approval cannot move.

**Flags.** **More**, **Add Flag** marks an issue as stuck, with a note saying why. It shows on the issue, in lists and on its card, and changes no status. Find them with `flagged = true`.

**Archiving issues.** **More**, **Archive** takes an issue in a done status out of lists, boards, the calendar and searches. It stays in reports, its key still opens it, read-only, and **Bring Back** undoes it. List them with the status filter **Archived**, or search with `archived = true`. Archiving needs Delete Issues.

**Archived projects** keep their issues, read-only. Restore the project to work on them again.

## Comments, Watchers and Votes

Comments are **internal** (your team) or **public** (also for customers, in a project with a [service desk](#service-desk)). **Visible To** can also limit an internal comment to a group you are in, to people who may edit issues, or to project administrators. Its author, the project lead and administrators always read it; for everyone else it does not exist, and it tells nobody but the people it mentions who may read it. An image pasted into a comment follows the comment: only you see it until you post, and then the people who may read the comment do. If you do not post within a day, the image is removed; add it again. Their authors and project administrators can edit or remove them; a removed comment is hidden, not erased. Reactions are a fixed set of six.

Mention someone with `@username` in a description or comment. They get a notification only if they may browse the project when it is sent. People also hear when an issue is assigned to them. Who else hears of a change is set per project: see [Notifications](#notifications).

You watch the issues you create. Anyone who may browse an issue can watch it or vote for it. **More**, **Show Watchers** lists who watches it, and **Show Voters** who voted for it.

## Work Log

**Log Work** records time spent, written as `1d 2h 30m`, `90m` or `1.5h`. A day is 8 hours and a week 5 days unless **Work Settings** says otherwise. The issue's remaining estimate goes down by the same amount. The person who logged it, or a project administrator, can change a log's time, date and note, or remove it.

## Files

Files attach to an issue up to the size set in **Work Settings** (10 MB by default), and only of the types listed there. Pages, scripts, programs, shortcuts and Office files with macros (such as `.html`, `.mhtml`, `.svg`, `.js`, `.php`, `.exe`, `.dll`, `.lnk`, `.reg` and `.docm`) are never accepted, whatever the list says. A file's type is read from its bytes, and files always download; they never open as a page in the browser. At most 100 files an issue; images in comments you have not posted do not count, and you can have 50 of those. A person moves at most three files at once (uploads and downloads), and the server a dozen; past that, try again shortly. A removed file is hidden, not erased.

## Related Issues and Infrastructure

**Related** on an issue lists, in one place, the issues it is linked to and what it is about. **Add** there links another. Issues are connected with a link type: Blocks, Relates, Duplicates and Clones exist, and administrators add more. Linking needs Edit Issues on this issue and Browse on the other.

The names of linked assets, alerts, Runbooks and Actions are read for each reader with their own rights; someone who may not read one sees only its ID, marked not available. History names a linked issue only to readers who may browse it. 

**Related** also shows the infrastructure the issue is about, live and as you are allowed to see it:

- **Inventory assets** with their current health. An asset you may not read shows as not available.
- **Alerts** linked to the issue, and open alerts on its linked assets.
- **Actions**. **Run** on an [Action](ACTIONS.md) you may run asks for its inputs, starts the deployed version with your own access, and shows the execution. Someone who may not run Actions sees only that one is linked.
- **Runbooks**, **deployments** and **development items** (branches, commits, merge requests and pipelines), with a title and an address. **Start Run** on a Runbook you may run starts a run of its published version, with your own access, and opens it. Development items and deployments come in by themselves from **GitLab Events** (see [Webhooks](#webhooks)).

Assets, alerts, Runbooks and Actions are checked as you when you add them: you can only link what you can see.

### In Other Workspaces

Infrastructure, Security & Access and Observe can have an **Issues** tab of their own under [Related Activity](WORKSPACE-SWITCHER.md#related-activity). It lists the open issues that belong to the workspace, from every project you may browse, and **All Workspaces** lists the rest. An issue belongs to a workspace when:

- its project names it in **Project Settings → Details → Also Show In**;
- it was created in that workspace's tab;
- it links to an asset or alert of the workspace.

An issue you open from the tab opens over the workspace you are in, with **Open in Work** to move. Who may browse a project does not change.

## Custom Fields

On **Work Settings**, **Priorities and Resolutions**, administrators rename, reorder and add priorities and resolutions, at most 20 of each. The order of the priorities, highest first, is how lists sort. Nothing is removed: an archived one is no longer offered, and the issues that have it keep it. The built-in ones keep their meaning under a new name, and alerts, imports and automation may still set them when they are archived.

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

### Calculated Fields

A custom field of type **Calculated** shows a number worked out from the issue's other fields. Nobody fills it in, and it is always up to date. Write its **Formula** with numbers, `+`, `-`, `*`, `/` and brackets, and with fields in braces:

| Formula | Gives |
|---|---|
| `{Reach} * {Impact} / {Story Points}` | A score from custom fields and story points |
| `round({Remaining Estimate} / 8, 1)` | Days of work left |
| `days({Start Date}, {Due Date})` | Days between two dates |
| `if({Due Date} < today(), 1, 0)` | 1 for a date that has passed |
| `count(done()) / count() * 100` | The percentage of child issues that are done |
| `sum({Time Spent})` | Hours logged on the child issues |

A formula reads Story Points, Original Estimate, Remaining Estimate, Time Spent, Votes, Start Date, Due Date, Created, Updated and Resolved, and custom fields of type Number, Money, Duration, Date, and Date and Time. Times are in hours, and money counts as its amount, whatever its currency. A calculated field cannot read another one.

The functions are `if(condition, then, otherwise)`, `min`, `max`, `first` (the first value that is not empty), `abs`, `round(number, places)`, `days(from, to)`, `today()`, `done()`, `empty({Field})`, `and`, `or`, `not`, and, over the child issues, `sum`, `average` and `count`. Conditions compare with `=`, `!=`, `<`, `<=`, `>` and `>=`. Child issues you may not see are not counted, so two people can read different numbers.

A calculation with an empty field gives no value, as does dividing by 0; use `first({Field}, 0)` to count an empty field as 0. Results are rounded to four decimals. The field shows in issues and in list columns, and WQL compares it as a number, such as `"Score" > 10`. Lists do not sort by it. It is hidden from whoever may not see a field it reads. Renaming a field keeps formulas working.

## Screens

A screen lists the fields a form shows, in order: the **Create**, **Edit**, **View** and **Status Change** forms. Under **Work Settings**, **Screens**, choose a form and, optionally, a project and an issue type, then add, order and remove fields. The most specific screen applies: a project and type's, then a project's, then a type's, then the one for all projects. Without any, a built-in screen lists every field. Project administrators may set their own project's screens through the API.

## Workflows

A workflow is the statuses an issue moves through and the transitions between them. Each project follows a default workflow and may choose another for some issue types: **Project Settings**, **Workflows** (project administrators). Changing a project's workflow moves its issues onto it at once; an issue whose status the new workflow lacks goes to the workflow's first status, and its history says so. At most 10,000 issues move in one change. Changing an issue to a type that follows another workflow is for project administrators, and waits until no status change of the issue waits for an approval.

Seven workflows come built in: **Simple**, **Scrum**, **Kanban**, **Bug Triage**, **Incident**, **Change** (with an approval before work starts and a change freeze check) and **Service Request**. [Project templates](#project-templates) add more when you first use them. A new project follows the one its template suggests.

**Using a workflow.** On an issue, **Change Status** lists the transitions you may use from its status now. A transition asks for what it needs first: a resolution when it ends in a done status, custom fields a validator requires, and an optional comment. A field you may not see is never named: the transition says only that a field is not available to you. A transition with an approval does not happen at once: linked and child issues are checked when you ask, then the issue shows **Waiting for Approval** until someone approves it under [Approvals](APPROVALS.md), and the person who asked may **Withdraw** it. One change waits per issue. When it is approved, the change is made as the person who asked, as they are now, and only if the issue, its workflow version and the transition are as they were when they asked; otherwise it closes with a note and nothing moves. An approval that expires or is withdrawn closes the change too.

### Moving Freely

To place issues as you see fit, turn on **Move Freely** in **Project Settings**, **Workflows** (project administrators); a [custom project](#custom-projects) starts with it on. In that project an issue then moves from any status to any other the project uses: those of its workflows, its own, and any that a column or backlog of its boards holds. Nothing has to be filled in or approved first, and the workflows' actions do not run. An issue may also change to any of the project's types, at another level too, once it has no child issues; its parent is then cleared, and one in a sprint leaves the sprint before it becomes an epic or a sub-task. Everyone still needs the right to do it, such as **Change Status** or **Edit Issues**, and a field its type requires stays required. A change already waiting for an approval closes when it is answered. Other projects on the same workflows are not affected. Turning it off brings the rules back: an issue whose status its workflow lacks goes to the workflow's first status.

**Editing a workflow** (administrators, under **Work Settings**, **Workflows**). Choose **Edit Draft**: the draft holds your changes while issues keep following the published version. Add statuses, choose the one issues start in, and add transitions. Each transition goes from some statuses (or from any status) to one status and may have:

- **Conditions**, which decide who sees it: the assignee, the reporter, the project lead or project administrators, people in chosen groups or with a chosen right in the project, or a field's value. A condition on a field only project administrators may see still decides for everyone, without telling anyone else why; the editor warns you.
- **Validators**, checked when it is used: required fields, linked issues done, child issues done, the [customer's approval](#working-requests), no change freeze in [Change Calendar](CHANGE-CALENDAR.md), and a change's [post-implementation review](#problems-and-changes) recorded.
- **Actions**, run after it, with the rights of the person using it: set a field, assign, clear the resolution, add a comment, create a linked issue, change related issues, notify people, call a webhook (https and public addresses only) or run a [Flow](FLOWS.md). Webhooks and Flows run shortly after the change, from a queue: at most 60 a minute and 1,000 waiting per tenant. A Flow runs only if the person using the transition may run it themself, and never when a Flow led to the change or three Flows already did. A failed or skipped webhook or Flow is noted in the issue's history; the status change stands.
  **Change Related Issues** sets a field of the issue's parent, its children or issues linked to it, or moves them to a status, shortly after the change. It works as the person using the transition: issues they may not see are left out, and one their rights, its workflow or a needed field do not allow stays as it is, which the history says. It changes at most 50 issues, and a change it makes never changes further issues.
- **An approval**: who may approve, for how long, and whether the person asking may approve their own change. Approving it follows the [Approvals](APPROVALS.md) rules: a person signed in to the web app or the desktop client, with their own role and a recent sign-in; API keys, tokens and AI clients cannot approve.

The **Diagram** lays the statuses out in to do, in progress and done columns; choose a status (or Tab to it and press Enter) to see its transitions. The **Text** view shows the same as lists. **Simulate** walks a path of statuses and says which transition each step uses and what it checks.

**Publishing.** Save the draft, then **Publish**. Publishing asks for a recent sign-in and checks the [Change Calendar](CHANGE-CALENDAR.md) first: during a freeze that blocks other changes, or one that would need an approval, it is refused with the freeze's reason; publish once the freeze ends. The draft becomes the next version for every issue on the workflow at once. When the version drops statuses that still hold issues, choose where those issues go (at most 10,000 at once); each move is in the issue's history. Approvals waiting on an older version close as failed when answered. **Versions** lists what was published, when, by whom and how many issues moved. **Download Markdown** and **Download Image** export the workflow for documents; webhook addresses show only their host.

### A Project's Own Setup

A project uses the shared statuses, custom fields and workflows that administrators keep in **Work Settings**. It can also have its own, which its project administrators run without asking anyone, as in a Jira team-managed project:

- **Project Settings**, **Statuses**: statuses for this project alone. A name may repeat a shared one's, or another project's.
- **Project Settings**, **Fields**: custom fields for this project alone, with the same types and options as shared ones. Its screens can show them; other projects' cannot.
- **Project Settings**, **Workflows**: under the project's choice of workflows, **This Project's Own Workflows**. **Create Workflow** starts from To Do, in Progress and Done, or from a copy of a shared workflow. It uses the shared statuses and the project's own. Edit the draft, publish it, then choose it above, for the whole project or for one issue type.

Other projects never see or use these, and people who may not browse the project do not see them either. Administrators can change them too. Only administrators add **Call a Webhook** and **Run a Flow** actions to a workflow, a project's own included, since those reach outside the project; a copy a project administrator makes leaves them out. Each project can own up to 100 of each kind, archived ones included.

A project saved as a template gives a new project copies of what it owns, again without webhooks and Flows. A project with a workflow of its own cannot give its workflows to a shared scheme.

## Boards

A project's **Board** tab shows its issues in columns, a line between each two. A new project comes with one. Project administrators add more with **Create Board** (here, or in **Project Settings**, **Boards**) and pick a kind:

- **Kanban**: a continuous flow. Cards resolved more than **Days Done Cards Stay** ago (14 by default) leave the board.
- **Scrum**: the board shows its active sprint; plan sprints in **Backlog**.

A new board has a column per status of the project's workflows. **Board Settings** (project administrators) changes:

- **Columns**: 1 to 20, each holding one or more statuses. **Minimum Cards** and **Maximum Cards** (0 for none, up to 1,000) are work-in-progress limits: a column outside them shows **Over Limit** or **Under Minimum**. Limits warn; they never stop a move. **Column Colour** tints the column and marks its name, in red, amber, green, blue, violet or grey.
- **Swimlanes**: none, or rows by assignee, epic or priority (see [Epics and sub-tasks](#board-epics)), or **Queries**: up to 10 named swimlanes, each a [WQL](#wql) query. A card goes in the first swimlane it matches; the rest go in **Everything Else**.
- **Board Filter**: a WQL query the cards must also match, such as `labels = frontend`. It runs with the rights of whoever looks at the board. When a board filter or swimlane query stops working (a field it names was removed, say), the board loads without it and its administrators see a notice naming it.
- **Other Projects** (kanban): up to 20 more projects whose issues the board shows. Each person sees the cards of the projects they may browse, and moves a card with their rights in its project and through its workflow. Name every project's statuses in the columns. Cards keep the rank they have in their own project. The board's reports, and **Create Issue** in its columns, stay with its own project.
- **Backlog Statuses** (kanban): statuses kept off the board, in a list on the **Backlog** tab. Rank the issues there and move them to a column when they are ready.
- **Parallel Sprints** (scrum): lets the board run up to 5 sprints at once. The board shows one at a time; choose it above the columns.
- **Card Colours**: up to 10 rules, each a name, a [WQL](#wql) query and a colour. A card takes the first rule it matches, and shows the rule's name beside the colour.
- **Quick Filters**: up to 20 buttons over the board, each on a field: assignee (`me`, `none` or a person's ID), label, priority, issue type, component, epic, or updated in the last days.
- **Card Fields**: what each card shows besides its key and summary. A card's epic and labels stand under its summary, above its key.
- **Estimation**: story points, time, T-shirt sizes or issue count. It is the unit of sprint totals and reports.
- **Issue Types**: the types whose issues are cards; none chosen is every type but epics (and levels above) and sub-tasks. Choose those too for a board of epics, or for a team that moves each sub-task by itself.

<a id="initiative-boards"></a>**Initiatives and epics beside the board.** An outline left of the board lists the initiatives of the project with their epics. Choose one to see its board, in the columns of the board you are on:

- **All Issues** is the board itself, as described here.
- **All Initiatives** has a card for each initiative. **Open Epic Board** on a card, or its name in the outline, shows its epics as cards, and **Open Issue Board** on an epic shows its issues. The path over the board leads back up.
- **No Initiative** shows the epics that are in none.

Each card and name says how much of what it holds is done. Drag an epic onto an initiative in the outline to put it there, or onto **No Initiative** to take it out; an epic card's menu does the same (**Put in**). This needs **Edit Issues** in the epic's project. **Create** in a column makes an initiative, an epic in the open initiative, or an issue in the open epic. Moving a card changes that card alone: an initiative does not finish with its last epic.

An initiative may hold epics of other projects, marked with their project's key. Each person sees, and has counted, only the epics of projects they may browse. An epic of another project moves by its own workflow: a status that no column names stands in the first column with statuses of its category (the last one, for done). The other project's outline lists the initiative too.

These boards show what the outline holds whatever the board's filter, limits and sprint, which are about its issues. Done initiatives, and done epics in none, leave after the days done cards stay. The outline opens by itself when the project uses an issue type above epics and the window has room; the **Initiatives and Epics** button over the board shows or hides it.

<a id="board-epics"></a>**Epics and sub-tasks.** Only stories, tasks, bugs and other standard issues are cards. An epic holds work in several columns at once, so it groups cards instead, and column limits and the board's reports do not count it:

- Each card names its epic, in the epic's colour, when **Epic** is among the board's **Card Fields**.
- **All Epics** over the board narrows it to one epic's cards. It lists the open epics, also those without a card.
- **Group by Epic** gives each epic a row that folds away, with how many of its issues are done and a link to the epic. A kanban board also lists its open epics without cards, folded; a scrum board shows the epics of its sprint.
- **Epics and Versions** in the [Backlog](#backlog-and-sprints) lists the epics for planning.

Sub-tasks stay in their parent's card, which says how many are done; choose that line to list them with their statuses.

**Moving cards.** Drag a card to another column, or focus it, press Space, move it with the arrow keys and press Space again (Escape cancels). The menu on each card does the same with single clicks: **Move to In Progress** and so on. Click a card, or press Enter on it, to open the issue beside the board. Moving to another column changes the issue's status: it uses the workflow transition that leads there and needs **Change Status**. While you hold a card, the columns it cannot move to are greyed out. When the workflow has no such transition, or it needs fields, a comment or an approval, the card goes back and a message over the board says why, until you dismiss it or move another card. A status you add is in no workflow until someone puts it there, so its column takes no cards; [Move Freely](#moving-freely) lifts that. Moving within a column ranks the card and needs **Edit Issues**. A move someone else beat you to asks you to reload. Other people's moves show within seconds.

Choose **Select** above the board to move several cards together or take them out of the sprint: click the cards, choose where they go, then **Done**. Cards that could not move stay selected. **Create Issue** in a column asks for a type and adds an issue there (and, for people with **Manage Sprints**, to the active sprint). In a swimlane it also takes the lane's assignee, epic or priority. When the workflow does not let a new issue go straight to that column, the issue is created in its first status and the board says why it did not move.

**Group By** beside the filters turns the board into swimlanes for you alone, until you leave the board; the board's own **Swimlanes** setting stays as it is. Choose a swimlane's name to fold it away.

**Collapsing finished work.** The heading of a column whose statuses all count as done has a **Collapse** button. It shrinks the column to a strip with its name and number of cards, which leaves more room for the other columns. Choose the strip to open it again. Cards can still be moved to a collapsed column, also by dropping them on the strip. Your browser remembers the choice for each board; it changes nothing for anyone else.

A board shows its first 5,000 cards; narrow larger boards with a quick filter or fewer issue types.

## Backlog and Sprints

The **Backlog** tab belongs to a scrum board, or to a kanban board that keeps statuses in its backlog. Drag an issue to rank it, or onto a sprint or a version; the menu beside each issue does the same. **Versions** lists the unreleased versions with their progress: choose one to see only its issues.

For a scrum board it lists the sprints not yet closed, then the backlog: open issues in no sprint, in rank order. **Move to Top**, **Move Up**, **Move Down**, **Move to Bottom** and the other **Move to** choices in each issue's menu rank issues and move them between sprints and the backlog. Tick several issues to move them together with **Move Selected To**. **Create Issue** under a sprint or the backlog adds one there. **Split Issue** in an issue's menu creates new issues from it, one for each line you write, with its type, priority, labels, components, parent and sprint; the issue itself stays as it is. Moving issues in and out of future sprints needs **Edit Issues**; adding to or taking out of the active sprint changes its scope and needs **Manage Sprints**. An issue moved to the trash leaves its active sprint (a scope change) and comes back when restored.

People with **Manage Sprints** choose **Create Sprint** and give it a name, a goal, dates and a capacity. Each sprint shows its issues, its estimate, what is done and, past its capacity, **over capacity**. **Start Sprint** starts one future sprint; a board has one active sprint at a time, unless **Parallel Sprints** is on. **Complete Sprint** closes it and moves the issues not done to the backlog, a new sprint or a future sprint you choose. Completing keeps a sprint report: what was committed at the start, added, removed, completed and not completed.

Closed sprints list under **Closed Sprints**, with their **Sprint Report** and a **Retrospective**: what went well, what to improve and actions.

**Work per Person** in a sprint lists each assignee with their issues and their share of the estimate. Choose an issue's status, priority or assignee in the backlog to change it there.

**Epics and Versions** shows or hides the panel beside the backlog. Its **Epics** list the project's open epics with how many of their issues are done; choose one to show only its issues.

## Estimation

Every issue has **Story Points** (0 to 10,000), a **Size** (XS, S, M, L, XL or XXL) and the **Estimate** in time, all under **Edit**. A board counts the one its **Estimation** names. T-shirt sizes count as 1, 2, 3, 5, 8 and 13 in totals; issue count counts each issue as 1.

## Reports

A project's **Reports** tab charts a board's work. Each counts only issues you may browse, and **What This Report Counts** under it names the board, the unit, the period and what is left out.

| Report | What it shows |
|---|---|
| Sprint Burndown | Work left in a sprint, day by day, against a guideline from what was committed to nothing |
| Sprint Burnup | Work done in a sprint against its scope |
| Velocity | Work committed and completed in the last seven closed sprints |
| Sprint Report | What a sprint committed, added, removed and completed |
| Cumulative Flow | Issues in each board column, day by day |
| Control Chart | Cycle time: days each issue resolved in the period took from starting work (or being created) to resolved, with the average of the last 10 |
| Created vs Resolved | Issues created and resolved, day by day |
| Average Age | The average age of open issues, day by day |
| Time in Status | Average days issues spent in each status |
| Workload by Assignee | Open work by assignee |
| Release Burndown | Work left in a release (a version), day by day |
| Epic Report, Version Report | Work done against all the work in an epic or version, with a forecast |
| Time Logged | A timesheet: time logged by person and day, by project, and by issue against its estimate |
| Delivery | Deployments a week, lead time for changes, change failure rate and time to restore |

A forecast takes the pace of the last six weeks: the likely day, the days at the best and slowest pace, and a warning when the likely day is past the version's release date or the epic's due date. Issues without an estimate count for nothing, and the report says how many there are.

**Time Logged** covers this project or all you may browse, one person or everyone, for a week, a month or dates you choose; **Export CSV** downloads the entries. **Delivery** reads the deployments the project's Git [webhooks](#webhooks) reported. Both belong to the project and need no board.

Sprint reports are for scrum boards. Flow reports cover the last 7 to 180 days (30 by default) and read the newest 50,000 issues open in that period; a report cut short says so. Each person may ask for 30 reports a minute.

## Search and WQL

**Filters** finds issues across every project you may browse. **All Issues** is built in: a list of them all, narrowed by project, assignee, status and type. **Basic** builds a query from a project, status, assignee, priority and words; **WQL** takes a query in the Work query language. Issues you may not browse never show up, by key, by words or in a count.

### WQL

A query is clauses joined with `AND`, `OR` and `NOT`, with parentheses, then an optional `ORDER BY`:

```text
project = OPS AND assignee = currentUser() AND statusCategory != Done ORDER BY priority, updated DESC
```

| Part | What there is |
|---|---|
| Fields | `project`, `key`, `summary`, `description`, `text` (words anywhere in the issue's text), `type`, `status`, `statusCategory`, `priority`, `resolution`, `assignee`, `reporter`, `watcher`, `labels`, `component`, `fixVersion`, `sprint`, `parent`, `epic`, `asset`, `created`, `updated`, `resolved`, `due`, `storyPoints`, `size`, `flagged`, `archived` (`true` or `false`; without it, archived issues are left out), those under [More Fields](#more-fields), and custom fields by their name in quotes |
| Operators | `=`, `!=`, `~` (contains words), `!~`, `IN (…)`, `NOT IN (…)`, `IS EMPTY`, `IS NOT EMPTY`, `>`, `>=`, `<`, `<=` |
| History | `WAS`, `WAS NOT`, `WAS IN (…)`, `WAS NOT IN (…)` and `CHANGED`, for `status`, `assignee`, `reporter`, `priority`, `resolution`, `type` and `sprint` |
| Functions | `currentUser()`, `openSprints()` (not closed), `activeSprints()`, `closedSprints()`, `now()`, `startOfDay()`, `startOfWeek()`, `startOfMonth()`, `startOfYear()`, `endOfDay()`, `endOfWeek()`, `endOfMonth()`, `endOfYear()`, `standardIssueTypes()`, `subtaskIssueTypes()`, `assetsOf("search")` |
| People | `membersOf("name")`, the members of a team or group, for every field that names a person. Groups match only for their members and administrators. |
| Issues | For `key IN`: `linkedIssues("OPS-1")` or `linkedIssues("OPS-1", "blocks")`, `watchedIssues()`, `votedIssues()`, `pendingApprovals()`, `myApprovals()` for the changes you may approve, `childIssuesOf("OPS-1")` for every level under an issue, `issueHistory()` for those you opened lately, and `updatedBy(ada)` for those a person changed, with up to two dates: `updatedBy(ada, -14d, -7d)` |
| Versions and sprints | `releasedVersions()`, `unreleasedVersions()`, `latestReleasedVersion()`, `earliestUnreleasedVersion()` (of the issue's project, or of one you name) and `futureSprints()` |
| Leads | `projectsLeadByUser()` for `project` and `componentsLeadByUser()` for `component`: yours, or those of a person you name |
| Dates | `2026-12-01`, or relative: `-7d`, `-2w`, `-1h`, `-30m`, at most about ten years either way. Dates are in UTC; days and weeks are whole calendar days. |

#### More Fields

| Field | What it finds |
|---|---|
| `creator`, `voter`, `votes` | Who created the issue, who voted for it, and how many did. `watcher` also takes a number: `watchers > 3` |
| `comment` | Words in a comment you may read: `comment ~ "disk full"` |
| `attachments` | `IS EMPTY`, `IS NOT EMPTY`, or part of a file's name: `attachments ~ ".log"` |
| `timeSpent`, `originalEstimate`, `remainingEstimate` | Time such as `90m`, `2h` or `"1d 4h"`. A day has 8 hours and a week 5 days. |
| `workRatio` | Time spent as a percentage of the original estimate |
| `worklogAuthor`, `worklogDate`, `worklogComment` | Who logged work, on what day, and words in the note |
| `affectedVersion`, `start`, `level`, `hierarchyLevel` | The affected versions, the start date, the security level, and the level of the issue's type (`-1` for sub-tasks, `1` for epics) |
| `issueLinkType` | Issues with a link of a type, or one side of it: `issueLinkType = "is blocked by"` |
| `lastViewed` | When you last opened the issue, for the 50 you opened last |
| `form` | The form that opened the issue, by name |
| `requestType`, `organisation` | A service desk request's type and its customer's organisation |
| `sla` | Service level goals: `sla = breached()`, `atRisk()`, `running()`, `paused()` or `completed()`, for any goal. For one goal, put its name in quotes: `"First Reply" = breached()` |
| `filter` | The issues of a saved filter you may open: `filter = "My Bugs" AND priority = high` |

**Coming from another tracker.** The names in Jira's queries work too: `issue`, `issuetype`, `duedate`, `resolutiondate`, `"Epic Link"`, `"Story Points"`, `"Start date"`, `resolution = Unresolved`, `Flagged = Impediment`, and `&&`, `||` and `!`. A custom field of the same name comes first.

History clauses find issues by what they were. `WAS` takes `BY`, `AFTER`, `BEFORE` and `DURING (from, to)`; `CHANGED` also takes `FROM` and `TO`:

```text
status WAS "In Progress" BEFORE -7d AND status CHANGED TO Done BY currentUser() AFTER startOfWeek()
```

A status, type or sprint is matched by the name it had at the time.

Values with spaces go in double quotes. As you type, the editor suggests fields, operators, values you may see and keywords: the arrow keys choose, Tab or Enter takes one, and Ctrl+Enter searches. A query that does not parse says where and what may have been meant. A query holds at most 2,000 characters, 50 clauses, 100 values in a list, 500 values in all and three `assetsOf()` lookups. Each query runs read-only and stops after 5 seconds; a slower one asks you to narrow it down. Each person may search 120 times and ask for 600 suggestions a minute. Custom fields only administrators may read are offered, matched and hinted at only for people who administer a project.

`ORDER BY` takes the fields a list can sort by, `component`, `fixVersion`, `labels`, `sprint`, `votes`, `timeSpent`, the estimates and `rank` among them. An issue with several labels, components or versions sorts by the first by name.

### Search in Your Own Words

When an administrator allows AI for Work issues, **Ask** turns a sentence such as "my overdue bugs in OPS" into a WQL query and puts it in the editor for you to check and run. The sentence and the names of your projects, statuses, types, priorities and resolutions go to the AI provider; no issue does. The query finds only what you may browse.

### Columns, Sorting and Editing in Lists

Every issue list and search shows the columns you choose. Choose Columns to add, remove and order them, custom fields included; the choice is yours alone and every list uses it. Choose a heading to sort by it, and again to turn the order round. In search results a chosen heading takes the place of the query's `ORDER BY`.

Status, priority, assignee, labels, dates, story points and size can change in the list: choose the value, change it, and press Enter or leave the cell to save; Escape keeps the old value. You need the same rights as on the issue. A status change that needs an approval or more fields has to be made on the issue.

Tick issues to change them together with Bulk Change. On a wide screen, Split View under **Filters** opens the issue you choose beside the list.

### A Project's List

The **List** tab shows one project's issues, those not done unless you choose otherwise.

- **Group By** keeps issues together by status, assignee, priority, type or sprint. Choose a group's heading to fold it. **Parent** makes a tree: child issues stand under their parent, and the arrow beside a parent folds them.
- **Query** opens a WQL box in place of the search and filters, starting from what they show. The query always stays within the project.
- **Rank** is one of the columns. While the list is sorted by it and not grouped, drag an issue by its handle to rank it, or focus the handle and press the up or down arrow key. The backlog and the boards use the same order.
- Choose a summary to change it in place; the key opens the issue. **Create Issue** under the list adds one there.
- **Save as New View** in the **View Actions** menu keeps the filters or query, the groups, the order and the columns under a name. Choose it again under **View**. A view is a [saved filter](#saved-filters), so it is shared, subscribed to and removed in the same way, and is also listed under **Filters**. Its owner can change it with **Save View**.

The address holds everything the list shows, so a link or the Back button brings the same list.

### Saved Filters

**Save Filter** keeps the query with a name and description. A filter is yours until you share it with **Everyone** or chosen people and groups. Sharing shares the query, never issues: each person sees only the issues they may browse. Only the owner changes or removes a filter, and only the owner sees who it is shared with. Each person keeps at most 100 filters.

**Subscribe** sends a filter's results to your notifications every hour, day or week, or only when the number of results changed. Each run is worked out with your rights in that organisation at that moment; when the filter is no longer shared with you, or you left the organisation, the subscription ends. Each person has at most 20 subscriptions.

### Export and Bulk Changes

**Export CSV**, **Export Spreadsheet** (an `.xlsx` file) and **Export JSON** download the results, at most 10,000 issues. **Print** prints the first 200 as a table. In a CSV file, cells that a spreadsheet would read as a formula, even after leading spaces, start with an apostrophe. Each export is audited, and each person may export 10 times a minute.

**Bulk Change** makes one change to a search's issues, at most 200 at once: status (through each issue's workflow), priority, assignee, labels, dates, story points, component, fix version, a custom field, the flag, watching, moving to another project, archiving or the trash. People, components and versions are offered when the issues shown are all of one project. Each issue changes as if you had done it yourself, with its own rights check, history and audit entry; issues that cannot change are listed with the reason. When one part of the change is refused, the parts before it stay and the list says **Partly changed**. AI clients may not change issues in bulk.

**Ctrl+K** also finds issues by key or words, under **Work**.

### Find Duplicates

**Filters**, **Find Duplicates** lists issues that look like the same one, in groups, for all projects you may browse or one of them:

- **Same Source**: an import made them from the same issue, for example because it was imported twice. These groups start ticked.
- **Same Title**: open issues of the same level with the same title. Sub-tasks are compared only within one parent, so "Write tests" under ten stories is no duplicate.
- **Similar Text**: open issues whose titles or descriptions share most of their words. Titles that differ in a number, such as "Node 3" and "Node 4", are never put together.

In each group, **Keep** marks the copy that stays; one is suggested. **Not Duplicates** takes a group off the list for everyone, and **Undo** brings it back.

**Clean Up Ticked** handles the other copies of every ticked group on the page:

- **Move to Trash** hides them and needs Delete Issues. **Close as Duplicate** moves them through their workflow to a done status, with the resolution Duplicate and a link to the copy that is kept.
- **Bring Over What Is Missing** adds the comments, files, links and watchers that only an extra copy has to the copy that is kept. The comments become **internal**, under their author's name. Logged work is not brought over. A copy whose security level the kept one does not have is refused, so nothing it protects is shown to more people.
- Child issues of an extra copy always move to the copy that is kept.

Each copy is cleaned up as if you had done it yourself, with your rights, history and audit entries. A copy that cannot be cleaned up stays as it was and is listed with the reason; the others go on. **Undo**, shown after a clean-up until you leave the page, restores the copies and takes back what was brought over. AI clients may not clean up duplicates.

## Dashboards

**Dashboards** holds dashboards of gadgets. **Create Dashboard** names one and shares it as filters are shared; only the owner changes it. Each gadget reads a saved filter or its own WQL query, and shows only what the person looking may browse; a gadget whose saved filter is not shared with them says so.

| Gadget | What it shows |
|---|---|
| Statistics | Issues grouped by a field, as a bar chart, a pie chart (the six largest groups, with the rest as Other), a share of total or a table. The total counts every matching issue once; grouped by labels, an issue counts under each of its labels, as the gadget notes. |
| Filter Results | The first issues a query finds |
| Two-Dimensional Table | Issue counts by two fields; as a heat map, a cell is the stronger the more it counts |
| Created vs Resolved | Issues created and resolved, day by day |
| Sprint Burndown | A scrum board's active sprint |
| Assigned to Me | Your open issues |
| Activity Stream | The latest changes to the issues a query finds |
| Due Dates | Open issues overdue, due today, this week, later or without a date |
| Asset Health | The assets open issues name, with their health, as you may read them |
| Sprint Health | Each active sprint of a scrum board: days left, time used, work done, scope change and flagged issues |
| Days Remaining in Sprint | The days each active sprint of a board has left, or how far it is over |
| Time in Status | The average days issues spent in each status, over the days you choose |
| Resolution Time | The average days from creation to resolution, week by week |
| Workload | Open issues, story points and remaining hours of each assignee |
| Text | Words you write, in Markdown |
| Quick Links | Up to 20 links, to pages here or elsewhere |

A line under each gadget says where its issues come from, how many it counted and for what time; **Show Issues** opens them in Filters when a saved filter or a query names them. 
**Layout** stands the gadgets in one, two or three columns, two columns with a wide left or right one, or as many as fit. The owner drags a gadget by its handle to another place or column, or moves it with the arrow keys while the handle has the focus; it is saved at once. In the editor, **Move Up** and **Move Down** set the order.

**Wallboard** shows the dashboard alone, in larger text, for a screen on a wall; its numbers follow changes by themselves. Its address (`&wall=true`) opens it at once. With two or more starred dashboards, it can go round them every 30 seconds, minute or 5 minutes. **Leave Wallboard** or Escape ends it.

A dashboard holds at most 20 gadgets; each person keeps at most 50 dashboards.

## Notifications

**Project Settings**, **Notifications** says who hears of each change: the assignee, the reporter, the watchers or the project lead. By default comments, status changes and resolutions reach the assignee, the reporter and the watchers; other changes reach the watchers; a new issue reaches nobody. Project administrators change the rules; **Use Defaults** puts them back.

- Nobody hears of their own change.
- **Wording** gives a project's notices their own title and text, for staff and for customers. Both may hold `{key}`, `{summary}`, `{actor}`, `{project}` and `{status}`; leave one empty to keep the usual words. Mail to customers can come from [the desk's own address](#turning-it-on); other mail leaves from the address set for WeManageIt.
- Assignment and mentions always reach the person named, even when other rules do not.
- **Mute This Project for Me** stops a project's notices to you, except assignment and mentions. `wmi work mute <PROJECT>` does the same.
- Each notice is checked when it is sent: people who may no longer browse the issue get nothing.
- Notices go through your own [notification preferences](NOTIFICATIONS.md) (channels, quiet hours and digests), as `work.issue.<event>`. They never go to shared routes, and they carry the issue's key and summary, not comment text.

## Automation

An automation rule does something by itself when something happens in Work. Administrators make them under **Project Settings**, **Automation**, for one project, or **Work Settings**, **Automation Rules**, for any. A rule acts as the person who saved it, with their rights.

**New Rule** offers ready-made rules to start from, such as Assign New Bugs, Close Stale Issues, Close When Merged and Escalate, or an empty one. A rule has three parts:

| Part | Choices |
|---|---|
| **When** | An issue is created, changed (any field, or one), moved to another status, resolved, commented on, linked, moved to another project, deleted, has work logged, or passes its due date or a service goal; a branch, commit, merge request, build or deployment names it; a sprint starts or ends; a version is made or released; on a schedule, every hour, day or Monday, for the issues a [WQL](#search-and-wql) query finds (up to 200 a run); or someone runs it from the issue |
| **If** | The issue's type, priority, status, labels, components, assignee or reporter is, or is not, what you choose, and a WQL query it must match. All must hold |
| **Then** | Move, assign or label the issue, set its priority, comment, create a sub-task or an issue, send an [alert](ALERTS.md), or send what happened to a URL as JSON; up to 10, in order. The rule stops at one that fails |

- Texts may hold words in braces, such as `{key}`, `{summary}` or `{actor}`, which the rule fills in.
- **Button on the Issue** puts **Run Rule** with the rule's name in the issue's menu, for people who may edit the issue and only while its conditions hold. The rule still acts as the person who saved it.
- Moving an issue names a transition or the status it leads to. The workflow must offer it, and one that needs an approval asks for it.
- A rule's own changes do not start it again, and chains of rules stop after 5.
- Development events need the project's [Git webhook](#webhooks).

**Rules are Flows.** Each rule is a [Flow](FLOWS.md): its runs, versions and errors are there, and so is everything the builder does not offer, such as branches or other systems. The **WeManageIt Event** trigger has the Work [events](FLOWS-WMI-NODES.md#wemanageit-event-trigger), and the **Work Issue** node changes issues (see [Work Issue](flow-nodes/work-issue.md)). A rule starts only if the person who saved it may browse the issue, and the event holds the key, summary, status and similar fields, never comment or description text.

The list shows every Flow that uses Work events or the Work Issue node, with the projects it names, what starts it, what it does and its last five audit entries. **Edit** opens the rule builder, or Flows for a rule that has become more than the builder can show. **Turn Off** keeps a rule without running it. A project lists the rules that name it and those that name none, which may act in any project.

## Alert Intake

**Project Settings**, **Automation**, **Alert Intake** opens an issue for each alert, for each recovery run that needs someone, and for each security case:

- **Alerts**, **Recovery Runs** and **Security Cases** choose the sources; **Lowest Alert Level** narrows alerts and cases (a case's severity counts as critical when high or critical, warning when medium, info when low) and **Alert Types** narrows the alerts. Security detections are alerts, so they can be chosen by type.
- One alert is one issue: a repeat or an escalation comments on the open issue instead of opening another. The issue holds the alert's title, level and text (as a code block) and links to the alert and, when the alert is about a Server the acting person may read in Inventory, to that Server's inventory asset.
- **Act As** is the person whose rights are used; they must be able to create issues here. It is you, unless you are an instance administrator, who may choose someone else. Only alerts and recovery runs that person may read are taken (alerts about Servers, stacks, swarms and monitors they can reach; account security and quota alerts only for instance administrators), and only from the tenant the project is in.
- Everyone who may browse the project sees what the acting person sees in these issues, so only instance administrators set up alert intake.
- What intake does is recorded as the acting person "via work.intake:<project>" in the audit log and the issue history. At most 20 issues open a minute per project; past that the acting person gets one note a minute. An issue that went to the trash lets the next alert open a new one. The issue is assigned to whoever is on call in **Assign From On-Call Schedule**, or left unassigned.
- A security case is taken only when the acting person may open it on the Cases page (its Servers, its assignment or its sharing list), and the issue links to the case, not its evidence. A change of the case's status adds a comment to the issue; a closed or merged case counts as resolved.
- When the alert resolves, the recovery run ends or the security case closes, the issue gets a comment and, if **When Resolved, Use Transition** names one the person may use, moves on.

## Chat

An instance administrator can post a project's issue events to a chat channel in **Project Settings**, **Integrations**. Posts go through an Alerter set up under [Alerts](ALERTS.md) (Slack, Teams, Mattermost and the other chat kinds), so there is no separate chat set-up. Choose the Alerter and the events: created, status changed, resolved, commented, updated, past due and major incidents (see [Major Incidents](#major-incidents)). Only chat Alerters are offered. A post names the issue, its summary and status and who acted, with a link; it never carries descriptions or comment text. Text people wrote is posted as plain text: link, emphasis and code characters are replaced by look-alikes, web addresses are removed and mention characters are neutralised. A project posts at most 60 times a minute; posts are sent after the change is saved and a failed post is logged.

## Webhooks

**Project Settings**, **Integrations** (project administrators) holds webhooks. Each has a secret shown once, when it is made or renewed with **New Secret**; it is kept encrypted.

- **GitLab Events**: point a GitLab project's webhook at the address shown, with the secret as its token. Pushes, merge requests, pipelines and deployments that name an issue key (`OPS-12`) in a branch, title or commit message are listed under that issue's **Related**.
- **GitHub Events**: the same for GitHub, Gitea and Forgejo, with the secret as the webhook's secret and `application/json` as its content type. Send pushes, pull requests, workflow runs and deployment statuses.
- **From Delivery Metrics**: takes the events of a GitLab or GitHub [webhook source of Delivery Metrics](DELIVERY-METRICS.md#webhook-sources), so one webhook at the Git server serves both. Only instance administrators see these connections and choose one, since a source may carry any repository's events. It has no address or secret of its own, and pauses while the source is off. At the Git server, also turn on the events listed above.
- **Incoming (Signed)**: other systems create issues or comment, posting JSON with three headers: `X-WMI-Timestamp` (Unix seconds), `X-WMI-Delivery` (a unique ID) and `X-WMI-Signature: sha256=<hex>`, the HMAC-SHA256 of `<timestamp>.<body>` with the secret. Deliveries older than 5 minutes are refused, and a delivery ID is taken once (a repeat answers 409).
- **Outgoing (Signed)**: the project's issue events are posted to an `https` address with the same three headers, so the receiver can check them the same way. A failed delivery is tried again 5 times, waiting 2, 4, 8, 16 and 32 minutes.

**Development Rules** move issues when Git does: choose a status for a branch created, a merge request opened, a merge request merged or a deployment succeeded (in any environment, or one you name). The issue moves as the webhook's person, only through a transition they may use that needs no approval and no more fields. A finished issue stays finished.

What Git told is listed on the project's [Development](#development) tab.

**Create Branch** under an issue's **Related** makes a branch for it at the Git server: choose the repository, keep the issue's key in the name, and the branch starts from the repository's own branch and is linked at once. An instance administrator chooses the project's repositories under **Create Branch** in **Project Settings**, **Integrations**, from the [Git repositories](GIT.md) that have an account at GitLab, GitHub, Gitea or Forgejo. The account must be allowed to write to the repository, and everyone who may edit the project's issues can then make branches with it (10 a minute each, audited). Without any repository, **Create Branch** shows the command to run instead.

Incoming webhooks act as the person in **Act As** (you, unless an instance administrator chose someone else), with their rights; nothing in a delivery is taken as an identity. Their changes are recorded as that person "via work.hook:<id>" in the audit log and the issue history. Git hooks need a person who may edit issues, and one delivery links at most 20 issues; `X-Gitlab-Event-UUID` and `X-GitHub-Delivery` are taken once. A wrong secret, an unknown webhook and one turned off all answer the same "not found". Deliveries are limited to 256 KB and 60 a minute per webhook.

An incoming webhook's address is `/hooks/work/<id>`; a reverse proxy with a sign-in of its own must let it through. Addresses given out earlier begin with `/api/work/hooks/`. Core refuses those with 403 "Missing request protection header" unless the sender adds the header `X-WMI-Request: 1`, so give the sender the address the **Integrations** tab shows now. The secret stays the same.

## Email In

**Integrations** also takes email. Use an **Email** trigger in a Flow and a **Work Issue** node with the operation **email**: each message creates an issue, or comments on the issue its subject names (`[OPS-12]`) or whose thread it answers.

- Only **Allowed Senders** (addresses, or domains as `@example.com`) are taken.
- DKIM or DMARC must pass for the sender's domain. Only `Authentication-Results` headers written by the servers in **Trusted Mail Servers** (their authserv-id, such as `mx.example.com`) count, since anyone can add such a header. **Take Mail Without DKIM or DMARC** turns this off; only instance administrators may, and forged senders are then taken too.
- A reply joins an issue only when its sender first wrote it by email, reported it or watches it; otherwise it opens a new issue.
- Automatic replies, mailing lists and mail marked as spam are skipped; each sender may send 10 a minute and each project takes 30 a minute. Handing mail to a project needs a project administrator, so the Flow must be saved by one.
- Quoted history and signatures are cut. The sender's address is recorded in the text, marked as not verified; the issue is made by the person who saved the Flow.

## Development

A project's **Development** tab lists what its [Git webhooks](#webhooks) told about its issues: **Merge Requests**, **Builds**, **Deployments**, **Branches** and **Commits**. Each line links to the Git server and names its issues with their status. Choose what to show and its state, or search by title or issue key. The last deployment to each environment is above the list.

- Only what names an issue of the project is listed: put a key, such as `OPS-12`, in the branch, the title or the commit message. A deployment that names none is found through its commit.
- What names only issues you may not see is left out.
- An entry shows its newest state. Commits and branches have none.
- The [Delivery report](#reports) counts deployments and how long changes take.

## Forms

A form asks people for what an issue needs, in your words. Every project has
a **Forms** tab, not only service desks. Each answer opens an issue there.

- **Fill In** opens a form for anyone who may create issues in the project.
  They become the issue's reporter and get a link to it, where they can attach
  files. The form's own address can be shared with them.
- Project administrators choose **New Form**: a name, the issue type, and the
  questions, with a preview beside them. The summary is always asked. Other
  questions are Description, Priority, Due Date, Components and the project's
  custom fields of type text, long text, link, number, date, choice and
  checkbox. Assets, people and groups are not asked.
- Each question has its own wording and hint. It can be required, filled in
  beforehand, hidden from people (the issue then takes the value you give), or
  asked only when an earlier question has a certain answer.
- **Answers** lists the issues a form opened. In a search, that is
  `form = "Report a Problem"`, also as an automation rule's query.
- **Stop Taking Answers** closes a form and keeps it. Removing one keeps the
  issues it opened.

### Public Forms

A form has no public link until a project administrator turns it on, for that
form alone: **More**, **Public Link**, **Turn On Public Link**. Anyone with
the link can then fill in the form without an account, at
`/public/forms/<key>`.

- The page shows the form's name, introduction and questions, with the choices
  of the fields it asks. It shows nothing else of the project, and the person
  is not told the issue's key.
- The issue names who answered, when the form asks for a name and email, and
  the form it came from. A name given there is not checked. Text from a public
  form mentions and notifies nobody.
- Answers use the right to create issues of the administrator who turned the
  link on. When they lose it, or their account ends, the link stops working;
  another administrator can turn it on again.
- One address sends at most 5 answers a minute, and a form takes at most 30 a
  minute. Files cannot be attached. Programs that fill in every field are
  ignored.
- **Make New Link** ends the old address. **Turn Off**, **Stop Taking
  Answers**, archiving the project and removing the form end it too. Turning a
  link on or off is audited as `work.form.publish` and `work.form.unpublish`.

The link is outside WeManageIt's sign-in, so the server must be reachable by
the people you send it to. Search engines are told not to list it.

## Service Desk

A project can take requests from customers through the **support portal** at `/support/`. Agents work each request as an ordinary issue; customers see only what is meant for them.

### Turning It On

In **Project Settings**, **Service Desk**, **Settings**, a project administrator:

- turns on **Open the Desk on the Portal**, and may give it a **Portal Name** and an **Introduction**;
- chooses who may use it: **Every Customer Account May Use It**, or organisations and customers added under **Who May Use It**. People who may browse the project may always use it;
- may name a **Knowledge Base Space**: the key of a public Docs space whose pages the portal offers as help articles;
- may turn on **Ask Customers to Rate Resolved Requests**;
- may turn on **Answer Questions From the Knowledge Base**: customers ask a question and AI answers from the space's published articles, which it lists. Only those articles and the question are sent, with the AI rights of the administrator who turned it on. When the articles hold no answer, or AI is not available, customers see the closest articles;
- may write an **Announcement**, shown over the desk's portal pages until a date you choose, as information or as a warning;
- may give statuses **Customer Status Names**, which customers read in place of the statuses' own names, on the portal and in notices;
- may turn on **Show Staff Replies as From Support**: customers then see every staff reply as from Support. Otherwise they see the member of staff's display name (or Support when they have none), never a username;
- shows **Email Customers From**: the address email to the desk's customers comes from, under the portal's name, such as `support@example.com`. Only instance administrators set it, and the mail server must be allowed to send from it (its domain's SPF, DKIM and DMARC records included). A mail server that refuses the address gets the message from WeManageIt's own address instead, with the desk's address for replies. Take replies in with [Email In](#email-in). Digests always come from WeManageIt;
- sets the desk's limits: **Files per Customer (MB)** (200 by default), **Files for This Desk (MB)** (10240 by default) and **New Requests per Minute** for the whole desk (30 by default). Files staff show on the portal do not count.

A project made from a template under **IT and Service**, except Incidents, starts with the desk turned on.

### Customers and Organisations

Customer accounts reach only the support portal and their own account; the rest of WeManageIt refuses them. Instance administrators add them on **Work Settings**, **Customers** (with an emailed link to choose a password; **Send Set-Up Link** sends a new one, and earlier links stop working), or let new single sign-on users become customers with **Customers** in an identity provider's sign-in policy (OIDC, Google, GitHub or SAML). Those customers come only as far as the instance's sign-up mode and the provider's provisioning allow, and wait for an administrator's approval unless the provider's approval is set to **Activate Immediately**, which the policy warns about.

A customer cannot take the display name or username of a member of staff. Wherever staff see a customer (as reporter or as the author of a comment), they are marked **Customer**.

Organisations group customers. A customer may share a request with an organisation they belong to; its other members then see it under **My Requests**. Only instance administrators change organisations. Each one is also a company in the [Business](BUSINESS.md) workspace, with its members as contacts.

Customer email addresses are masked for agents who do not administer the project; instance administrators see them in full. On **Work Settings**, **Customers**, instance administrators see every customer and organisation; administrators of a desk see only those on their own desks' **Who May Use It** lists.

### Request Types

**Request Types** are what customers choose on the portal, grouped into a catalogue. Each names the issue type it opens, a group, an icon, and the form's fields, taken from the project's custom fields (text, long text, URL, number, date, select, multi-select, checkboxes and inventory assets). An asset field offers only the assets listed on the form, under names you give them, so customers never see the rest of the inventory. A field may be required, hidden (it takes its default) or shown only when an earlier field has a given value. A request type in use cannot be removed; hide it instead.

### The Portal

Customers sign in at `/support/` with their account or single sign-on. They:

- pick a desk and a request type, and fill in its form. While they type the summary, matching knowledge base articles are suggested;
- follow **My Requests**: their own, those they take part in and those shared with their organisations;
- add **Participants** to a request they raised, by whole username or email address: members of one of their own organisations who may use the same desk. Agents can add anyone who may use the desk. A participant sees the request, replies and hears of replies, and may leave. The answer is the same for an unknown name and for someone who cannot be added;
- read and add public comments, attach files and download the files agents show on the portal;
- rate a resolved request from 1 to 5, when the desk asks for ratings;
- read help articles as plain text and say whether each helped.

The portal is limited per person: 10 new requests, 30 comments, 10 files and 120 reads a minute, and by each desk's own limits. Everything people wrote is shown as text, never as markup, and nothing customers write mentions anyone: an `@name` in a request or a customer's comment notifies nobody.

The portal takes signed-in browser sessions only. API keys and access tokens are refused there, whoever holds them; staff work requests through the issue routes.

The person who raised a request, and its participants, hear of new public replies, status changes and its resolution, and may reply by email when [Email In](#email-in) is set up for the project. A reply from the address of the request's customer, of a participant, or of a member of the organisation it is shared with, becomes their public reply, authored as them; agents do not see the address. Mail to a request with a security level joins it only while its sender may see the request; otherwise it opens a new issue.

### Working Requests

A request opens like any issue, with a **Customer Request** panel: who raised it, their organisation, their other requests, its **Participants** (people with **Edit Issues** add and remove them) and the SLAs. Comments are internal by default; choosing **The Customer Too (Public)** says so plainly and asks before the reply is sent. **Canned Response** inserts a saved reply. A file is hidden from the customer until **Show on Portal** is ticked on it.

**What a plugin knows about the customer.** Below that panel, a plugin such as Hosting Platform can show the customer's services, servers and unpaid invoices to agents who may edit the request, and link the server a new request is about under **Related**. An instance administrator adds the plugin to **Plugins with Customer Context** (**Work Settings**, **General**), and the project's **Plugin Panels** switch must be on. The plugin gets the customer's name, email address and organisation and the request's summary, and finds the customer by that address. An address the customer typed into their own account is not looked up until an administrator saves it for them.

Every public reply from staff, whether from the issue view or the portal, counts as the first response for the SLAs and tells the customer. An internal note stays internal: editing it to public is refused; post a new public reply instead.

**Raise a Request** on the project's **Queues** tab raises one for a customer, after a phone call for example: name them by their whole username or email address, and fill in the same form as the portal's. They are its reporter and are told; the history shows who raised it. It needs **Create Issues**.

**Customer Approvals**, in the same panel, asks the person who raised the request, or somebody else who sees it on the portal, to approve something. They answer **Approve** or **Decline** there, once, with a note; the assignee and whoever asked hear of it. A workflow transition may require it (the **Customer Approved** validator): at least one question, and every one that was not withdrawn approved. AI clients cannot answer.

Once a request is resolved, **Draft Article** saves a draft in the knowledge base from its description and public replies, never internal notes. Drafts wait under the space's **Article Drafts From Requests** page, which Docs keeps from everyone but the space's administrators (a deny for everyone), so customers, public readers, public sites and exports never see them. A space administrator reviews a draft and moves it out of that page to publish it. You need the right to add pages to the space.

**Canned responses** are kept on **Work Settings**, **Canned Responses**. Your own are only yours; one shared with a desk is offered to its agents.

### Queues

**Queues** (in Project Settings, Service Desk) are named WQL filters within the project, with the columns to show. The project's **Queues** tab lists the desk's queues with their counts, and the chosen queue's requests with their SLAs.

### SLAs

An **SLA** sets a goal for the time to the first public reply from an agent, or to resolution. It applies to the request types and priorities you choose (none means all), may pause while a request is in chosen statuses, and warns at a percentage of its target. The assignee, or the project lead when nobody is assigned, hears when a goal is at risk and when it is breached; a breach also starts Flows on the `work.issue.sla_breached` event, for escalation. Removing an SLA removes its timers.

A goal starts counting when it starts to apply: when the request is raised, or, for a new SLA or a change of priority or request type that makes a goal match, at that moment. It is never backdated, so a new SLA never sends breach notices for time already past, and a goal whose moment has passed (a request already answered or resolved) is not timed. Each timer keeps when it is next due, and the check every minute reads only due timers, fairly across tenants.

An SLA counts all hours unless it names an **SLA calendar** (**Work Settings**, **SLA Calendars**, for administrators): working hours for each day of the week, holidays, and a time zone such as America/Toronto, with daylight saving time handled.

The **Report** tab shows, for requests raised in the last 7, 30 or 90 days, how many met and breached each goal, the average rating, and the feedback on each help article.

### On Call

Service desks use the on-call schedules and escalation policies of [Incidents](INCIDENTS.md#paging); there are no separate ones for a desk. A request raised from an alert through [Alert Intake](#alert-intake) is assigned from on-call as described there.

**On-Call Schedule** in **Project Settings**, **Service Desk** assigns each new portal request to whoever is on call on that schedule when it arrives, as long as they may browse the project; otherwise the request waits unassigned. The schedule must exist, and only staff who may read on-call schedules choose one. The tab shows project administrators who is on call now.

**Escalation Policy** beside it pages on-call for the requests you tick under **Page On-Call For**: new requests of chosen request types, such as Outage, and requests that miss an SLA. Each opens a SEV2 [incident](INCIDENTS.md#paging) with that policy, which pages its steps until someone acknowledges. While a request's incident is open, the same request pages nobody again, and one desk opens at most 20 incidents in 10 minutes. The incident names the request and its request type or SLA, never what the customer wrote, because incidents have their own readers. Resolving the request leaves the incident to whoever is on call.

### Portal Branding

Each desk's portal pages can carry its own look, set in **Project Settings**, **Service Desk**:

- **Portal Accent**: Default, Calm, Warm or Plain. Each is a tone of the theme, so contrast holds in every theme, including high contrast.
- **Portal Footer**: plain text under the desk's pages, such as opening hours.
- **Portal Logo**: a PNG or JPEG of at most 200 KB, 16 to 1024 pixels a side. It is stored re-encoded as PNG and shown only to people who may use the desk.

### Problems and Changes

Work keeps problem records and change requests beside incidents. Every organisation gets, once, the **Problem** and **Change** issue types, the **Causes** (causes / is caused by) and **Fixes** (fixes / is fixed by) link types and the built-in **Problem** workflow. Names already in use are left alone, and what an administrator later renames, archives or removes stays so.

- **Problems.** A problem is the underlying cause of one or more incidents. Link it to them with **Causes** (the problem causes the incident), and to the change that removes it with **Fixes**. The Problem workflow goes Open, Investigating, Known Error (the cause is known and a workaround is recorded), Resolved and Closed.
- **Change requests.** A change request is an issue of the **Change** type, or one that follows the built-in **Change** workflow or a copy of it. The Change workflow goes Draft, Awaiting Approval, Scheduled, Implementing, Verifying and Closed: **Approve** goes through [Approvals](APPROVALS.md), and **Start Implementing** is refused during a change freeze in the [Change Calendar](CHANGE-CALENDAR.md). **Cancel** closes a change that has not started (Draft, Awaiting Approval or Scheduled); a change that is Implementing or Verifying is closed by **Close** or **Back Out**, both only once its review is recorded. An open change request with a start date (or, without one, a due date) shows on the Change Calendar as a planned change on that day, for administrators.
- **Post-Implementation Review.** A change request shows a **Post-Implementation Review** panel. People who may edit the issue record its **Outcome** (Successful, Successful with Issues, Failed or Backed Out) and **Notes**; recording it again replaces it. By default this may be the person who implemented the change. To have someone else review it, tick **Review by Someone Else** under **Reviews** in the workflow's editor: the issue's assignee is then refused. It is kept in the issue's history and audited (`work.issue.review`); AI clients cannot record one. The workflow validator **Post-Implementation Review Recorded** refuses a transition until the review is recorded: the built-in Change workflow's **Close** and **Back Out** have it in organisations that start using Work from now on; elsewhere, add it to the Close transition of your Change workflow.
- **New projects.** Projects made from the **Incidents**, **Service Desk** and **IT Service Management** templates offer the Problem and Change types, with the Problem and Change workflows for them.

### Major Incidents

An incident (an issue of the **Incident** type, or one following the built-in Incident workflow or a copy of it) shows a **Major Incident** panel. People who may edit the issue can **Declare Major Incident**; AI clients cannot.

- **Commander and timeline.** Declaring names a **Commander**: you, or a person who may see the project. **Add to Timeline** adds a note; **New Commander** hands over command to another such person. The timeline holds up to 200 entries, each with its time and who added it; after that, end the major incident and continue in the postmortem (ending always fits).
- **Status page.** Tick **Status Pages** when declaring to open a pinned incident on them. Its **Public Title** and **Public Message** are asked for (the issue's summary is never used, as it may be internal), and before anything is published a confirmation names the pages and shows the exact public text. **Update Status Page** posts Investigating, Identified or Monitoring with a public update. Status page changes are made as you, with your own rights to post status incidents: without them the declaration or update is refused and nothing is published or saved. An update keeps the incident's pages and title as they are on the status page now, so changes made there are kept.
- **War room.** When the project's [Chat](#chat) posts **Major Incidents**, the declaration, a change of commander, each status page update and the end are posted to its chat Alerter, as critical. Plain timeline notes are not posted. WeManageIt does not create channels: use the channel the Alerter posts to.
- **Ending.** **End Major Incident** resolves the status page incident (with the **Public Resolution Message**). When that incident was already resolved or removed on the status page, the end still goes ahead and the timeline says so. With a **Postmortem Space**, a postmortem page is started there as you once the end is saved: the timeline as plain text, with headings for the impact, the root cause and what changes now. Everyone who may read that space sees the whole timeline, with every note and who wrote it. If the page cannot be written, the end stands and the timeline says why. Anyone who may edit the issue may end it; when it is not the commander, the timeline and the audit entry say so. The issue itself keeps its status: move it on its workflow as usual. A major incident can be declared again later; its earlier timeline is kept.
- **Records.** Declaring and ending show in the issue's history; every action is audited as `work.issue.major`. A person takes at most 20 major-incident actions a minute. While one action waits on the status page or Docs, others on the same incident are refused for up to two minutes.

Changes to the status page and Docs are made outside WeManageIt's own save, and the save follows. If that save fails after the status page incident was opened, the incident stays: close it on the status page.
## Planning

### Dates

An issue may have a **Start Date** as well as a **Due Date** (its **Edit** dialog). The start is never after the due date. Changes to either are kept in the issue's history.

### Timeline

A project's **Timeline** tab shows the issues you may browse that have a start or due date, as bars over the days you choose, from initiatives and epics down to every issue (**Level**), for this project or all (**Project**). Each bar shows:

- its progress: the share of its children that are done, or its own status when it has none;
- **late** (a red edge) when its due date has passed and it is not done;
- **blocked** (a dashed edge) when another issue blocks it with a Blocks link, with a line from that issue when both are shown; the line is red and dashed when the blocked issue starts before the other ends;
- the releases of its projects, as dashed lines, and today.

**Show** sets the scale: days, weeks, months or quarters. A row over the issues shows the sprints.

To reschedule, drag a bar, or drag one of its ends to change only that date. With the keyboard, focus a bar and press the left or right arrow key to move it a day; Shift with an arrow moves only the due date. Enter, or a click, opens **Reschedule** to type both dates and to choose an issue that this one **Blocks**. Or drag the dot after a bar onto another bar: the first then blocks the second. **Order** lists issues by date or by rank; by rank, drag an issue by its handle, or press the up or down arrow key on it, to change its rank. The create button under the chart adds an issue at the level shown, dated from today for two weeks, to move from there. Only issues you may edit move. On a narrow screen the chart scrolls sideways inside its own frame.

### Teams and Absences

Administrators add teams on **Teams**: their members and each member's hours a week. A component may name its lead and assign new issues to them: with **Assign New Issues to the Lead** on, an issue created with that component and no assignee goes to the lead, when they may work on the project's issues. A component may also name the team that owns it (**Project Settings**, **Components**). Everyone records their own **Absences** there; administrators may record anyone's. Notes on absences are shown only to the person and to administrators.

Who sees the dates of an absence is set on **Work Settings**, **General**, **Who Sees Absence Dates**:

- **Team and Administrators** (the default): the person, administrators, and people who share a team with them;
- **Everyone**: everyone in Work.

**Capacity** shows a team's hours over the next two weeks, less absences, against the remaining estimates of the open issues assigned to its members. Work you may not browse is left out of the numbers. A member whose absences you may not see is shown as **A Team Member**, with the numbers but without a name.

### Plans

A **plan** (on **Plans**) groups projects and teams. It shows a roll-up of dates, estimates, points, unscheduled and late issues, a timeline, each team's capacity, and **risks** (likelihood and impact from 1 to 5, whose product is the score, up to 25, a status, and an optional tracking issue). A plan never widens anyone's rights: each person sees only the projects of it they may browse, and a plan that is not shared is seen by its owner only, administrators included, as with a private filter. A person owns at most 200 plans and 500 goals; archive old ones and reuse them.

A **scenario** tries dates without touching the issues: choose it on the plan's timeline, and moving bars changes the scenario only. Each move changes one issue in the scenario and remembers the issue as it was then.

**Schedule Automatically** makes a scenario for you. From the day you choose, each open issue starts after the issues that block it, on working days, and takes its remaining estimate from the hours of the person it is assigned to: a member's hours a week in the plan's teams, or the day set in Work Settings, less the absences you may see. An unassigned issue takes the usual day and competes with nobody; one without an estimate keeps its length, or takes a day. Epics span their children. Look the scenario over, move bars, then apply it.

**Apply to the Issues** asks you to confirm, then writes the moved dates to the issues, as you:

- only the date a move changed is written; a date the move left alone stays;
- issues you may not edit are listed as skipped;
- issues changed since they were moved, or whose start would come after the due date, are left and listed.

An archived plan cannot be applied. A scenario is archived, not erased. The plan's owner changes it, and administrators do too once the plan is shared.

### Goals

A **goal** (on **Goals**) names an outcome, a target date, a status (On Track, At Risk, Off Track or Done) and the issues that deliver it, usually epics. Its progress comes from those issues. Only issues you may browse are named or counted, and you may link only issues you may browse.

### Calendar

A project's **Calendar** tab shows, by month, the due dates of issues, the starts and ends of sprints, and the release dates of this project, or of all you may browse (**Project**). On a narrow screen the month is a list of its days.

Drag an issue to another day to change its due date, or focus it and press Shift with an arrow key: left and right move it a day, up and down a week. The plus on a day creates an issue due then. **Undated Issues** lists open issues with no due date: drag one onto a day or type its date, and drag an issue back there to take its date away. Only issues you may edit move.

**Subscribe** gives calendar apps an address: it uses your secret calendar address from the [Change Calendar](CHANGE-CALENDAR.md), so one address serves both feeds, and making a new one replaces it for both. You may make one here without access to the Change Calendar. The feed is built with your rights each time it is read, and stops while you may not open the Work Calendar. Its links use the public address set for WeManageIt. Service desk requests are left out of calendar apps unless the desk's settings choose **Include Requests in Calendar App Feeds**.

Every date in Work is between 1970 and 2200, and an issue's start date is never after its due date, however it is changed: the Edit dialog, the API, the command line, bulk changes or Flows. A timeline reads at most two years at a time.

## Imports

Administrators bring issues from other trackers into a project on **Work Settings**, **Imports**. The guides [Migrating From Jira](MIGRATING-FROM-JIRA.md) and [Migrating From GitLab Issues](MIGRATING-FROM-GITLAB.md) walk through a whole move.

| Source | What it reads |
| --- | --- |
| GitLab Issues | A project through GitLab's API: milestones, issues, comments, related merge requests and uploaded files |
| Jira site | A project through Jira's API, on Jira Cloud or your own server: versions, issues with everything the JSON export has, and attached files |
| Jira CSV, JSON or XML export | Issues with their types, statuses, priorities, people, labels and components, comments, fix versions, parents, work logs, watchers, links and custom fields |
| Trello board (JSON) | Cards with their list as status, labels, members, comments and checklists |
| Linear CSV export | Issues with their status, priority, people, labels, cycles and other columns |
| GitHub issues (JSON) | Issues from the API or the command line, with labels, people, milestones and comments; pull requests are left out |

An import goes in three steps:

1. **New Import** reads the source in the background: a file of at most 64 MB (read for at most five minutes), a GitLab address, project path and a token with read_api, or a Jira address, project key and token (with the email it belongs to on Jira Cloud). Only two sources are read at once; when both slots are busy, try again shortly. The token is kept sealed while the import needs it and dropped when it is done, fails, is closed, or sits idle for 24 hours; it is never shown again. A source on a private network needs **Allow a Private Address** (audited); loopback, link-local, cloud metadata and Core's own addresses are always refused.
2. **Check Import** is a dry run. Choose what the source's people, statuses, issue types and extra fields become, and whether milestones become versions, sprints (on a scrum board) or labels. A source person whose email matches a person's email here is shown as a suggestion; **Use Suggestions** fills them in, and only people you choose are mapped. The check lists counts, a sample of the keys issues get and the problems found, and creates nothing.
3. **Review Import** shows what the last check found: what is created, people nobody was chosen for, and problems. It asks for another check if you changed a choice since. **Run Import** creates the issues in the background as you, one at a time. Only one run of an import goes at once. Running a stopped import again skips the issues already made. A new import of the same source does too: **Check Import** says how many of its issues are already in Work and in which projects, and **Skip Them** is chosen. **Import Them Again** makes a second copy of each. An issue in the trash does not count as being in Work. **Stop Import** stops a running import after the issue it is making.

What an imported issue keeps:

- its summary, description, type, status, priority, labels, due date and its created, updated and resolved times;
- its reporter and assignee when they are matched to people here; otherwise their names are added to the description and the issue is unassigned;
- its comments, always as **internal** comments, since the source's audience is not known. They are written by you and named "<author> (imported by <you>)", whatever the mapping; the history says who imported the issue;
- its parent, when the parent was imported too and is one level up in the same project; otherwise the problems list says why it was left out;
- its work log (Jira site, CSV and JSON): up to 500 entries an issue, recorded as yours and named "<author> (imported by <you>)", like comments, with the time added to the time spent;
- its watchers (Jira CSV and JSON), when they are matched to people here who may browse the project;
- its other links (Jira: blocks, relates, duplicates and the rest), when both ends were imported and a link type here has the same name or wording; otherwise the problems list says why it was left out;
- links to merge requests (GitLab), and the address it came from;
- attachments: copied from GitLab and a Jira site, one at a time after the issue is made, when **Copy Attachments** is chosen and the file's type and size are allowed in Work Settings; otherwise linked from the description under "Attachments not copied".

**Keep the Source's Numbers** gives issues the source's numbers (ABC-12 becomes KEY-12) when the project has no issues yet and the numbers do not repeat.

Old addresses and keys lead to the new issues: `/api/work/imports/resolve?go=1&from=` followed by the old address or key opens the issue for people who may browse it; when several imports kept the same old key, the newest one you may browse wins. A reverse proxy in front of the old tracker's address can send its issue links there. **Close Import** drops the stored copy of the source; the issues stay. The stored copy is also dropped after **Keep Import Sources (Days)** in Work Settings (14 by default).

## Performance

Work's lists are measured against a test project of 20,000 issues plus four of 5,000 (`WMI_PERF=1 go test ./internal/modules/work -run TestWorkPerformance`). Each read must stay under 750 ms; the median of five runs on a developer machine:

| Read | Time |
| --- | --- |
| Issue list, newest first | 14 ms |
| Issue list, by created time | 27 ms |
| Issue list, open and mine | 10 ms |
| Issue list, by status | 6 ms |
| Issue list, text search | 9 ms |
| Issue list, all projects | 13 ms |
| Issue view | 14 ms |
| Board with 2,000 open cards | 185 ms |
| Timeline | 34 ms |

The issue list picks a page of issues first and reads their details after, so a large project lists as fast as a small one. A board shows at most 5,000 cards and says when there are more.

## Configuration as YAML

A project's configuration can be kept in Git, or shared as a template:

- **Export Configuration**, on a project's Settings, downloads its key, name, description, template, category, issue types, components and the workflow of each issue type, with those workflows. People, rights, boards, issues and versions are not part of it.
- **Download YAML**, on a workflow, downloads the workflow alone.

Files name statuses, issue types, link types and groups by name, so they move between organisations and instances. People are never part of a file: an action that assigns to a person becomes "assign to no one", with a note. A group the file names must exist here, or the file is refused. Webhook addresses and Flows are left out, because they may hold credentials or belong to one instance; set them again after importing.

On **Work Settings**, **Imports**, **Projects and Workflows From YAML**:

- **Check File** says what the file would make and writes nothing.
- **Make Project** makes a new project from a project file, with the key and name you give or the file's. Published workflows with the same name are used as they are; the file's other workflows are made and published for it, which needs an administrator. A draft or archived workflow with the same name is refused before anything is made. If making the project fails part-way, everything it made is taken back.
- **Make Workflow** makes a workflow from a workflow file as a draft to review and publish. A workflow with the same name, published, draft or archived, is refused; rename it in the file.

Everything goes through the same checks, rights and audit as the screens.

## Plugin Panels

Plugins written for plugin API 13 may add a panel to issues ([Plugins](PLUGINS.md#work-issue-panels-api-13)). It runs for the person looking, only when they may browse the issue, and is given the issue's key, project, type, status, labels and summary, never its description, comments or fields.

Two switches decide where panels show:

- **Plugins with Issue Panels** (**Work Settings**, **General**) lists the plugins allowed a panel. None are allowed until an administrator adds them.
- **Plugin Panels** (**Project Settings**, **Integrations**, for project administrators): **Default** shows them when everyone signed in may browse the project and hides them in restricted projects; **Always** and **Never** decide it for the project.

Each person runs one plugin's panels at most 60 times a minute.

### More Plugin Extensions

Plugins written for plugin API 16 may also add ([Plugins](PLUGINS.md#work-extensions-api-16)):

- **Field types**: a custom field of type **Plugin Field Type** names the plugin's type, such as example-plugin/serial. Its values are text up to 255 characters, checked by the plugin when a person sets them. A plugin field has no default and is not offered on the portal.
- **Card badges**: short labels on board cards, such as a deploy state. The plugin reads each card's key, type, status, labels and summary. Every plugin is asked at once; one that has not answered within 10 seconds is left out.
- **Dashboard gadgets**: a **Plugin Gadget** names the plugin's gadget and a project key. Only people who may see the dashboard and browse that project see it.
- **Request forms**: a request type's **Plugin Form** adds the plugin's questions on the portal. The plugin checks the answers, which are added to the request's description. Each customer may send up to 10 such forms a minute, within the desk's own limit.

Each kind has its own list in **Work Settings**, **General** (**Plugins with Field Types**, **Card Badges**, **Dashboard Gadgets**, **Request Forms**, and from API 24 **Customer Context**), and shows only in projects whose plugin switch is on. Taking a plugin off a list stops it everywhere at once: its fields refuse new values, its badges and gadgets disappear and its request types leave the portal.

## Releases

**Release** on a version (**Project Settings**, **Versions**) shows what is not done, linked merge requests still open and issues whose latest pipeline failed. Choose whether the issues not done move to another version, leave the version or stay, then release. The warnings do not stop a release. **Merge Into** puts a version's issues in another version and archives the first. Both also change issues whose security level hides them from you, since the version leaves them all; the number you are told leaves them out, and the audit log counts them apart.

**Releases Across Projects**, below the versions, ties versions of several projects into one release with one date. People see the versions of the projects they may browse; those who administer every project in it change it. **Release All** releases every version in it; issues not done stay in their versions.

**Release Notes** on a version (**Project Settings**, **Versions**) gives Markdown of the resolved issues with that fix version that you may browse, grouped by issue type. `wmi work notes <VERSION-ID>` prints the same. Versions with a release date that are not released yet show on the [Change Calendar](CHANGE-CALENDAR.md) as planned releases; only administrators see them there, as they name no Server or Stack.

## Settings

**Work Settings**, **General**, for administrators:

- **Who May Create Projects.**
- **Largest File (MB)**, 1 to 100.
- **File Types Issues May Hold**, as extensions.
- **Highest Issue Level**, 1 (epics) to 5; 2 by default, for initiatives. It cannot go below a level an issue type uses.
- **Keep Import Sources (Days)**, 1 to 365; 14 by default.
- **Plugins with Issue Panels**, as plugin IDs.
- **Plugins with Customer Context**, which tell agents about a request's customer ([Working Requests](#working-requests)).
- **Let Cloud Models Read Internal Comments**, off by default ([AI Helpers](#ai-helpers)).

### Shared Schemes

**Work Settings**, **Shared Schemes**, for administrators: a scheme keeps the rights, notifications (with their wording), workflows and screens of one project under a name. **New Scheme** takes the parts you choose from a project. **Apply** writes them to the projects you pick, replacing those settings there; the list says which projects use a scheme and which are **Behind** because the scheme changed since. A project's own settings can still be changed afterwards, and applying again replaces them. A project that could not take everything says why: applying needs the same rights as changing the project itself, and a new workflow moves its issues as described in [Workflows](#workflows).

## Command Line

```text
wmi work projects [--json]
wmi work issues [--project KEY] [--q TEXT] [--assignee me|none|ID] [--open] [--json]
wmi work issue <KEY> [--json]
wmi work create --project KEY --type NAME --summary TEXT [--description TEXT] [--priority P]
wmi work comment <KEY> --body TEXT [--public]
wmi work move <KEY> --status NAME|--transition ID [--resolution R]
wmi work transitions <KEY> [--json]
wmi work boards [--project KEY] [--json]
wmi work sprints <BOARD-ID> [--state future|active|closed] [--json]
wmi work rank <KEY> --before KEY|--after KEY
wmi work search <WQL> [--filter ID] [--limit N] [--json]
wmi work filters [--json]
wmi work notes <VERSION-ID> [--json]
wmi work mute|unmute <PROJECT>
```

The commands act with your rights, like the API.

## AI Helpers

An issue's **Helpers** panel offers AI helpers once an administrator allows AI for Work issues in [AI permissions](AI.md#permissions) (the Issues node under Work). Each helper goes through the AI permission engine, the provider policy, redaction, budgets and usage like the [AI Assistant](AI-ASSISTANT.md), and changes nothing by itself:

| Helper | Needs | Gives |
| --- | --- | --- |
| Summarise | Browse; AI explain | A few bullet points: the problem, what was tried, where it stands and what is next |
| Suggest Assignee and Component | Edit; AI propose | A person who worked on the project lately and a component, with **Apply Suggestion** |
| Draft Reply | Comment; AI propose | A reply to the reporter, placed in the comment box as internal for you to edit before adding |
| Explain Alert | Browse; AI explain | What an alert or failure in the ticket likely means and the first checks to make |
| Break Down | Create; AI propose | Up to 10 child issues to pick, edit and create |

Only the helpers you may use are shown. Ticket text is sent as data, never as instructions, and the answer is shown as plain text. Internal comments go to local models; cloud models get them only when **Let Cloud Models Read Internal Comments** is on in Work Settings, and the answer says when they were left out. A reply draft never uses internal comments, whatever the model. Up to the 30 newest comments are sent, within 20,000 bytes in all: when the ticket is long, the oldest comments are left out first.

**Possible Duplicates**, in the same panel, needs no AI: it lists up to 10 open issues you may browse whose text is close to the summary. To look through all issues at once, use [Find Duplicates](#find-duplicates). Each person runs at most 30 such searches a minute.

**Turn a Thread Into an Issue**, in **Create Issue**, sends a pasted email thread or chat (at most 20,000 characters) and fills in the summary and description for you to check. Images and web addresses are taken out of the draft, and links keep only their text. It needs the right to create issues in the project and AI propose.

Each person runs at most 20 helpers a minute. A helper counts as an AI answer being written, under the same limits per person and for the installation as the AI Assistant, and at most two run on one issue at once. Helpers are offered only when a provider you may use is set up. Every call is audited as `work.ai.<helper>`. Helpers are not available inside tenants.

## AI Clients

AI clients connected over [MCP](MCP.md) may read Work with the rights of the person they act for: `wmi_work_search_issues`, `wmi_work_get_issue` and `wmi_work_my_work`. Issue text is masked for secrets and marked as data. AI clients cannot create, change, comment on or move issues, and never approve a status change.

## API

Everything above is in the API under `/api/work` (see the [API reference](openapi.json)). Every change is audited.
