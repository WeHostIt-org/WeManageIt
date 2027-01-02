# Migrating From GitLab Issues

This guide moves a GitLab project's issues into a [Work](WORK.md) project. You need to be a WeManageIt administrator. WeManageIt reads the project through GitLab's API; nothing is created until you run the import.

## Before You Start

1. **Make the project in Work** under **Projects**, **Create Project**. To keep GitLab's issue numbers (group/project#12 becomes KEY-12), leave it empty until the import has run.
2. **Plan the statuses.** GitLab issues are opened or closed. Open issues get the workflow's first status, closed ones its first done status, unless you map them to others.
3. **Choose what milestones become**: versions (the default), sprints on a scrum board of the project, labels, or nothing.
4. **Add the people.** A GitLab person is suggested when their public email matches a person's email here; you confirm each suggestion. Usernames alone are never matched.
5. **Make a token** in GitLab with the read_api scope, for a person or bot who can see the project. A project or group access token with the Reporter role is enough.

WeManageIt must be able to reach GitLab's address. It does not follow redirects, so use the address GitLab answers on. Loopback, link-local, cloud metadata and WeManageIt's own addresses are always refused. A GitLab on a private network (such as 10.x or 192.168.x) needs **Allow a Private Address**, which is recorded in the audit log. When GitLab refuses a request, the import says what kind of failure it was (sign-in, not found, busy or a server error), not GitLab's reply.

## Import

On **Work Settings**, **Imports**:

1. **New Import**: choose GitLab Issues and the Work project, then give GitLab's address (such as https://gitlab.example.com), the project path (such as group/project) and the token. **Read the Source** reads milestones, issues, comments, related merge requests and uploaded files in the background.
2. **Map** the people, statuses, issue types (issue, incident, task, test case) and milestones. **Use Suggestions** fills in people whose email matches; check each. Choose **Copy Attachments** to copy uploaded files whose types and sizes Work Settings allow, one at a time after each issue is made; the others are linked in the description under "Attachments not copied".
3. **Check Import** shows the counts, a sample of the keys issues get and any problems. Nothing is created. Issues an earlier import already made are skipped, unless you choose **Import Them Again**. If the same issues were already imported twice, [Find Duplicates](WORK.md#find-duplicates) cleans them up.
4. **Review Import**, then **Run Import**. If it stops, run it again: issues already made are skipped. **Stop Import** stops a running import after the issue it is making.

The token is kept sealed while the import needs it, never shown, and dropped once the import is done, fails, is closed, or sits idle for 24 hours. The stored copy of what was read is dropped after the days set in **Work Settings**, **Keep Import Sources** (14 by default).

## What Moves and What Does Not

| Moves | Does not move |
| --- | --- |
| Title, description, state, labels, due date, issue type | Issue boards, weights and time tracking |
| Assignee, when mapped | Reactions, award emoji and confidential flags |
| Comments (not system notes), as internal comments written by you and marked with the GitLab author | Epics of a group, iterations |
| Created, updated and closed times | Related issues other than merge requests |
| Milestones, as versions, sprints or labels | Issue templates: make [YAML templates](WORK.md#configuration-as-yaml) instead |
| Related merge requests, as development links | |
| Uploaded files, copied or linked | |

Confidential GitLab issues come in like any other issue; restrict the Work project's [rights](WORK.md#rights) before you import when the project holds them.

## After the Import

- Old GitLab issue addresses lead to the new issues: `/api/work/imports/resolve?go=1&from=` followed by the old address or the reference group/project#12.
- **Close Import** drops the stored copy of what was read.
- Keep linking merge requests to issues from GitLab: see [Related Issues and Infrastructure](WORK.md#related-issues-and-infrastructure).

See [Work](WORK.md#imports) for the import screens in full.
