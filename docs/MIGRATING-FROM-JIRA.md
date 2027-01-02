# Migrating From Jira

This guide moves a Jira project into a [Work](WORK.md) project. You need to be a WeManageIt administrator. Nothing is created until you run the import, and you can check it as often as you like first.

## Before You Start

1. **Make the project in Work.** Choose a template close to the Jira project (Software, Kanban, Task Tracking, Incident or Service Desk) under **Projects**, **Create Project**. To keep Jira's issue numbers, leave the new project empty until the import has run.
2. **Make the statuses and issue types you need.** Under **Work Settings**, add any Jira status or issue type you want to keep that Work does not have yet, and put the statuses in the project's workflows (**Work Settings**, **Workflows**). Statuses not in a workflow fall back to its first status, or its first done status for resolved issues.
3. **Make custom fields** for Jira custom fields you want to keep as fields (text, long text, URL, number, date or label fields). Everything else can go into the description.
4. **Add the people.** People are matched by username or email. Anyone not matched is named in the issue's text instead.

## Export From Jira

Any of these works; the JSON and XML exports carry more than the CSV:

- **CSV**: in Jira's issue search, choose the project's issues and export all fields as CSV.
- **JSON**: the issues of the project from Jira's REST search, saved as one file with an `issues` list.
- **XML**: in Jira's issue search, export as XML.

One file holds at most 20,000 issues and 64 MB. Split larger projects by date or by type and import each file in turn.

## Import

On **Work Settings**, **Imports**:

1. **New Import**: choose the Jira export type, the Work project and the file. **Read the Source** reads it at once.
2. **Map** what the file holds:
   - **People**: each Jira person becomes a person here, or nobody.
   - **Statuses** and **Issue Types**: each Jira value becomes one of yours. Matching names are chosen for you.
   - **Fields**: each Jira custom field goes into one of your custom fields, into the description, or is left out.
   - **Milestones Become**: fix versions become versions, sprints on a scrum board, labels, or nothing.
3. **Check Import** shows how many issues, comments and attachments there are, a sample of the keys they get, and any problems. Change the mapping and check again until it looks right. Issues an earlier import already made are skipped, unless you choose **Import Them Again**.
4. **Review Import**, then **Run Import**. Progress shows on the page. If it stops, fix the cause and run it again: issues already made are skipped.

## What Moves and What Does Not

| Moves | Does not move |
| --- | --- |
| Summary, description, type, status, priority, labels and components (as labels), due date | Jira workflows, screens and permission schemes: set them up in Work |
| Reporter and assignee, when matched | Votes |
| Comments, as internal comments | Attachments: they are linked from the description, since Jira's files need Jira's sign-in |
| Created, updated and resolved times | Sprint history |
| Parents (epics and sub-tasks), fix versions | Work logs and watchers from an XML export (use CSV or JSON) |
| Custom field values you map | Links to issues that were not imported |
| Work logs (CSV and JSON), recorded as yours with the author named | |
| Watchers who are matched and may browse the project (CSV and JSON) | |
| Links between imported issues, when a link type here has the same name or wording | |

Comments become internal because Jira's export does not say who could see them. Make one public from the issue when it should be.

## After the Import

- Old Jira addresses and keys lead to the new issues: `/api/work/imports/resolve?go=1&from=` followed by the old address or key. A reverse proxy at Jira's old address can redirect `/browse/KEY-1` there.
- **Close Import** drops the stored copy of the export once you are happy; the issues stay.
- Rebuild boards, filters and dashboards in Work, and point integrations at Work's [webhooks](WORK.md#webhooks) and [API](WORK.md#api).

See [Work](WORK.md#imports) for the import screens in full.
