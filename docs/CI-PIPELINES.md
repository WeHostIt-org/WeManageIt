# CI Pipelines

**Automation → CI Pipelines** (`#CI%20pipelines`) shows the pipelines of all your projects in one place, live: what runs, what waits for a person, what failed and what finished. It reads GitLab (gitlab.com and your own), GitHub (and GitHub Enterprise), Gitea and Forgejo, side by side.

It is about pipelines that run on those servers. Data pipelines are on Automation's own **Pipelines** page, and how often and how well you deploy is in [Delivery Metrics](DELIVERY-METRICS.md).

## Connect a Git account

The page uses the accounts under **Integrations → Git Repositories** ([Git](GIT.md)). An account needs a token, and the token decides what the page can do:

| Server         | To look                                                                                               | To retry, cancel and approve too                                |
| -------------- | ----------------------------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| GitLab         | An access token with the `read_api` scope                                                             | The `api` scope, and at least the Developer role in the project |
| GitHub         | A fine-grained token with read access to **Actions** and **Metadata**, or a classic token with `repo` | Write access to **Actions**, and to **Deployments** to approve  |
| Gitea, Forgejo | A token that reads the repositories                                                                   | Write access to the repositories                                |

A token that only clones is not enough: `read_repository` alone cannot read pipelines. A GitHub App account shows the repositories its installation may see, and needs the same **Actions** permission. A server of your own is recognized by what its API answers. An account without a token is left out.

Projects are the ones the token's user is a member of, the most recently active 200 of each account.

## My Projects

**Choose Projects** picks what the page opens with, up to 50 projects. Only you see your choice, and it follows you to every device. With nothing chosen, the page shows all projects. **All Projects** shows the 50 most recently active ones, and says how many it leaves out.

**Add projects by themselves when I start a pipeline in them** needs your usernames on the Git servers. When you open the page, a project among the ten most recently active ones joins yours if one of them started a pipeline there in the last 24 hours.

## Two layouts

- **By What Is Happening**: Running Now, Needs You, Finished Today and Earlier. **Needs You** holds pipelines that wait for a person, and today's failures, except those whose branch has a newer pipeline that passed or is on its way.
- **By Project**: a card for each project with its last ten pipelines as bars, as tall as they took long, and its latest pipelines.

The page remembers which one you used last. Pipelines that were skipped as a whole do not show.

While a pipeline runs, its bar compares the time so far with how long it usually takes: the median of the project's latest pipelines that passed, of the same workflow, and of the same branch when there are three.

## One pipeline

Open a pipeline for its jobs. The end of the first failed job's log shows by itself, and **Log** shows that of any other job: the last 300 lines, without colors and time stamps. The whole log is on the Git server, one click away.

|         | GitLab                                | GitHub                                           | Gitea, Forgejo |
| ------- | ------------------------------------- | ------------------------------------------------ | -------------- |
| Retry   | The failed and canceled jobs          | The failed jobs                                  | The whole run  |
| Cancel  | Yes                                   | Yes                                              | Not from here  |
| Approve | Start a job that waits (a manual job) | Approve the environments the account may approve | Not from here  |

They are done as the Git account, not as you: the Git server's own history names the account. WeManageIt's [audit trail](AUDIT.md) names you.

## How current it is

Nothing about a pipeline is stored. Core asks the Git servers while someone has the page open: every 10 seconds for a project where something runs, every minute otherwise, and shares the answer with everyone who looks. When a server asks for a pause because of its request limit, the page keeps what it last read and says so.

## Who sees what

Administrators see and do everything. For others there are two [permissions](PERMISSIONS.md):

- **Read CI pipelines** (`cipipelines.read`) sees every project the connected accounts can see, with job logs. It does not matter what the person may see on the Git server, so give it with care when an account reads private projects.
- **CI pipelines** (`cipipelines.manage`) also retries, cancels and approves, which can start a deployment.

The page belongs to the platform. Tenants do not see it.

## API

All routes are under `/api/ci-pipelines` and need one of the two permissions, or an administrator.

| Route                                           | What it does                                                  |
| ----------------------------------------------- | ------------------------------------------------------------- |
| `GET /api/ci-pipelines`                         | Your projects' latest pipelines; `scope=all` for all projects |
| `GET /api/ci-pipelines/projects`                | The projects you can choose from                              |
| `PUT /api/ci-pipelines/preferences`             | Your projects, layout and usernames                           |
| `GET /api/ci-pipelines/pipeline`                | One pipeline with its jobs (`project`, `id`)                  |
| `GET /api/ci-pipelines/log`                     | The end of a job's log (`project`, `job`)                     |
| `POST /api/ci-pipelines/{retry,cancel,approve}` | Act on a pipeline                                             |

## Limits

- The latest 20 pipelines of a project are read, and the stages of the unfinished ones and of the last five that finished within a day.
- Pipelines that a GitLab pipeline starts in other projects show under those projects, not inside the one that started them.
- Reading was tested against a real GitLab. GitHub, Gitea and Forgejo were tested against simulated answers of their APIs only.
