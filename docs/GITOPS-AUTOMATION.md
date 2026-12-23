# GitOps automation

**Automation → GitOps Automation** (administrators only) keeps Git repositories, [Git Stacks](STACKS.md#git-stacks) and [Resource Syncs](GITOPS.md) in step with Git without anyone clicking:

- **Polling** watches the branch for new commits.
- **Reconciliation** re-applies the desired state on a schedule, correcting drift.
- **Change windows** limit when automatic changes may happen.
- **Git-only** blocks hand edits of the resources the source manages.

It works alongside [Git webhooks](WEBHOOKS.md) and manual runs. Source product names identify requirements; this is not Komodo or Portainer compatibility.

## What runs automatically

| Source | Automatic action |
|---|---|
| Git repository with a Compose file, environment and project | **Deploy**: fetch the branch head and `docker compose up -d` the project. |
| Other Git repository | **Sync**: fetch the branch head and record its snapshot. |
| Git Stack | With automatic deploys on (**Deploy new commits automatically** in the Stack's settings), **Deploy** the Stack at the new commit; otherwise the status shows that a new commit is available. Reconciliation needs automatic deploys. See [Git Stacks](STACKS.md#updates-polling-and-webhooks). |
| Resource Sync | **Plan** the branch head for review. With **Apply changes automatically**, plan and apply in one execution (reconcile), applying nothing when current configuration already matches. |

Runs are ordinary executions, visible in Executions and in the automation's status. They use the same credentials, locks and snapshots as manual runs. They act as the administrator who last saved the automation; if that account is disabled or demoted, automatic runs stop until another administrator saves it again.

## Polling and reconciliation

- **Poll for new commits** (1–1440 minutes) checks the branch head with `git ls-remote`, which fetches no objects. The action runs when the head differs from the last synced commit (repositories), applied commit (auto-applying syncs) or planned commit (review-only syncs).
- **Failed runs:** a run for a commit that fails is not retried on every poll. Reconciliation or the next commit retries it.
- **Pinned repositories** cannot poll, because they never change.
- **Reconcile** (5–10080 minutes) runs the action on a schedule even without new commits:
  - for repositories, a redeploy that restores stopped, removed or changed services in the Compose project;
  - for Resource Syncs, a plan that detects configuration drift, applied when automatic apply is on.

  Reconciliation counts from the last automatic or manual run through automation.
- **Scheduling:** Core evaluates automation every 30 seconds. A database lock ensures only one Core process acts at a time. Only one automatic run per source is queued at a time.

## Change windows

Add weekly windows (days, start and end time) in an IANA time zone. A window whose end is before its start runs past midnight, so Saturday 22:00–02:00 ends on Sunday.

- **Outside a window**, a change found by polling, reconciliation or a webhook **waits**: the status shows "Waiting for window", and the change runs at the start of the next window, at the branch head at that moment.
- **Webhooks:** for deploy triggers (`git.deploy`) and Resource Sync apply triggers, deliveries are recorded as **deferred**. When the window opens, the automation deploys, or for a sync reconciles (or only plans, if automatic apply is off; apply the reviewed plan yourself).
- **Not limited:** fetch-only and refresh triggers, Procedures and schedules.
- **Manual runs**, including **Run now**, are never limited by windows. Administrators remain able to act in an emergency, and those runs are audited.

[Freeze windows](CHANGE-CALENDAR.md) also hold automatic GitOps changes: they wait (status **waiting**) or are skipped, as the freeze says, and run once it ends. The Change Calendar shows each automation's windows.

## Deploy policies

A Resource Sync's plan checks each Stack it would change against the [deploy policies](DEPLOY-POLICIES.md) and shows what it breaks. A policy that blocks stops the whole sync before its first change, automatic runs included, and the run's output names the policy. A policy that needs an approval stops it the same way until someone approves that exact change.

## Git-only resources

With **Git-only**, resources the source manages can only change through Git. The API and UI refuse manual changes (HTTP 409 naming the source):

- **Git repository automation:** saving, deploying, starting, stopping or taking down a saved stack with the repository's environment and project, and creating, replacing or removing containers in that Compose project.
- **Resource Sync automation:** editing or deleting repositories the sync owns, the same stack operations on stacks it owns, and creating, replacing or removing the containers it deploys (by name or Compose project).

Starting, stopping and restarting individual containers, viewing logs and terminals remain available for operations. Validation never changes anything and is allowed. Removing the automation, or turning Git-only off, lifts the lock.

## API

See the [OpenAPI contract](openapi.json):

- `GET /api/gitops/automations`;
- `PUT /api/gitops/automations/{kind}/{id}` (`kind` is `repository`, `sync` or `stack`; `version` 0 creates);
- `DELETE /api/gitops/automations/{kind}/{id}`;
- `POST /api/gitops/automations/{kind}/{id}/run`.

## Not included

- Kubernetes: manifests and Helm charts from Git are kept in step from the cluster's **GitOps** tab instead (see [Kubernetes](KUBERNETES.md#gitops)).
- Edge device configuration (WMI-0378).
- Per-team approvals for automatic apply. Any administrator can enable it.
- Pull requests or commit statuses written back to Git.

## Verification

- `internal/modules/automation` unit tests cover change windows (weekdays, exclusive ends, overnight windows, time zones, invalid zones) and validation.
- `internal/modules/git` `TestRealGitHTTPSFetch` reads branch heads from a real authenticated Git server over HTTPS, including a missing branch and a wrong token.
- `internal/modules/webhooks` checks that a deferred delivery records `deferred` without queuing work, and that redelivery inside the window is accepted.
- `internal/server` `TestGitOpsAutomation` runs the full server against a real Git server over HTTPS:
  - validation;
  - polling that deploys new commits, and does not re-run unchanged heads or retry a failed run on every poll;
  - Git-only refusal of the deployed Compose project;
  - a change window that holds a new commit until it opens;
  - Run now outside the window, and webhook deferral rules;
  - Resource Sync reconcile creating a managed repository, then refusing manual edits and deletes;
  - scheduled reconciliation correcting a manual change, and a no-op reconcile;
  - plan-only automation, and removal lifting the lock;
  - audit records.
- `web/tests/automation.mjs` (`npm run test:automation`) covers:
  - the listing, and repository automation with an overnight change window and Git-only;
  - the saved owner and windows, the lock refusing a stack, and validation;
  - Resource Sync automatic apply, Run now, and removal;
  - viewer restrictions and the 390px layout.

Live acceptance (`GA-LIVE`) still requires polling against GitHub, GitLab and self-hosted providers over long periods, real Compose redeploys and drift, windows across daylight-saving changes, and several Core replicas.

## Desktop app

The desktop app shows GitOps Automation as the web does: Automate, Edit (polling, reconciling, applying without review, Git-only and change windows) and Run Now are native. Remove Automation opens the page in the browser.
