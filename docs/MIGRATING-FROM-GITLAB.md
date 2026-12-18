# Migrating From GitLab Issues

This guide moves a GitLab project's issues into a [Work](WORK.md) project. You need to be a WeManageIt administrator. WeManageIt reads the project through GitLab's API; nothing is created until you run the import.

## Before You Start

1. **Make the project in Work** under **Work Projects**, **Create Project**. To keep GitLab's issue numbers (group/project#12 becomes KEY-12), leave it empty until the import has run.
2. **Plan the statuses.** GitLab issues are opened or closed. Open issues get the workflow's first status, closed ones its first done status, unless you map them to others.
3. **Choose what milestones become**: versions (the default), sprints on a scrum board of the project, labels, or nothing.
4. **Add the people.** GitLab people are matched by username or public email.
5. **Make a token** in GitLab with the read_api scope, for a person or bot who can see the project. A project or group access token with the Reporter role is enough.

WeManageIt must be able to reach GitLab's address. It does not follow redirects, so use the address GitLab answers on.

## Import

On **Work Settings**, **Imports**:

1. **New Import**: choose GitLab Issues and the Work project, then give GitLab's address (such as https://gitlab.example.com), the project path (such as group/project) and the token. **Read the Source** reads milestones, issues, comments, related merge requests and uploaded files in the background.
2. **Map** the people, statuses, issue types (issue, incident, task, test case) and milestones. Choose **Copy Attachments** to copy uploaded files whose types Work Settings allow; the others are linked.
3. **Check Import** shows the counts, a sample of the keys issues get and any problems. Nothing is created.
4. **Run Import**. If it stops, run it again: issues already made are skipped.

The token is kept sealed while the import needs it, never shown, and dropped once the import is done or closed.

## What Moves and What Does Not

| Moves | Does not move |
| --- | --- |
| Title, description, state, labels, due date, issue type | Issue boards, weights and time tracking |
| Author and assignee, when matched | Reactions, award emoji and confidential flags |
| Comments (not system notes), as internal comments | Epics of a group, iterations |
| Created, updated and closed times | Related issues other than merge requests |
| Milestones, as versions, sprints or labels | Issue templates: make [YAML templates](WORK.md#configuration-as-yaml) instead |
| Related merge requests, as development links | |
| Uploaded files, copied or linked | |

Confidential GitLab issues come in like any other issue; restrict the Work project's [rights](WORK.md#rights) before you import when the project holds them.

## After the Import

- Old GitLab issue addresses lead to the new issues: `/api/work/imports/resolve?go=1&from=` followed by the old address or the reference group/project#12.
- **Close Import** drops the stored copy of what was read.
- Keep linking merge requests to issues from GitLab: see [Links and the Infrastructure Panel](WORK.md#links-and-the-infrastructure-panel).

See [Work](WORK.md#imports) for the import screens in full.
