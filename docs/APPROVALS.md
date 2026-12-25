# Approvals

Durable workflows and Flows can pause until someone approves, or until another system sends a resume event. A waiting run holds no worker and no coordinator; it continues once the approval is answered.

## In a durable workflow

```ts
import { approval, approvalUrls, step } from "./workflow.ts";

export async function main() {
  // Links are known before the workflow waits, to send to people or systems.
  const links = await step("links", () => approvalUrls("deploy"));
  const ok = await approval<{ reason: string }>("deploy", {
    title: "Deploy release 1.2?",
    description: "Check the **release notes** first.",
    form: { type: "object", properties: { reason: { type: "string" } }, required: ["reason"] },
    timeoutSeconds: 86400,
    disallowSelfApproval: true,
    groups: ["release"],
  });
  return { reason: ok.payload.reason, approvedBy: ok.approver };
}
```

Python has `approval(name, title=…, description=…, form=…, timeout_seconds=…, require_auth=…, disallow_self_approval=…, groups=…)` and `approval_urls(name)` in `wmi_workflow`.

- `approval()` returns `{approved: true, payload, approver, message}`. A rejection, an expired approval or a cancelled one throws `TaskError` with the reason (for example "Rejected by kim: not today"), which the workflow can catch.
- Names are unique in a run.
- The run's diagram shows the approval as a call; selecting it shows the prompt.

## In a Flow

**Add a step → Approval** adds a pass-through step that waits for an approval; **Options → Wait for an approval after this step** makes any step wait after it runs. This is OpenFlow's `suspend` on a step: `timeout`, `resume_form.schema`, `user_auth_required`, `user_groups_required` (a static list of group names or an expression), `self_approval_disabled` and WeManageIt's `description`.

- The step's result becomes `{approved, payload, approver, message}`, with the step's own result under `result` for steps that are not pass-through. Later steps read it as `results.<id>`, and the last response's payload as `resume`.
- Earlier steps read the approval links as `resume_urls.<id>` (`page`, `resume` and `cancel`), to send them on.
- Waiting ends the Flow's execution. Once the approval is answered or expires, the run resumes on a new execution: steps that finished keep their results and do not run again, including steps in loops and in parallel branches that finished before the wait. The run keeps its ID and shows both executions (**View output** and **Latest execution**).
- A rejection or expiry fails the step; **Continue when it fails** lets the Flow go on.
- **Cancel the run** in the run view stops a waiting run and closes its approvals.

## Remediation plans

[Vulnerability remediation plans](VULNERABILITIES.md#remediation-plans) can wait here too, when the vulnerability policy approves plans in Approvals. They need sign-in, only Core administrators may answer them (an approval's `roles`), and answering one marks the plan reviewed or rejected. They have no resume links.

## Runbooks

A [Runbook](RUNBOOKS.md#steps)'s Approval step waits here. It can be limited to workspace groups and to Administrators or Operators, and whoever asked for it never answers it. Approving lets the run go on; rejecting fails the step, which can be retried.

## AI clients

An [AI client](MCP.md#propose-and-act-tools)'s propose and act tools wait here as one Approval each (kind `ai`), naming the client (a self-registered client's name reads "name chosen by the client"), the person it acts for, its tier and every argument it runs with, in full, in a scrollable box, with invisible and bidirectional characters shown as `[U+202E]` and the like. A request too large to show in full (over 32,000 bytes) is never opened. It needs a recent sign-in. Only that person and administrators see it (in lists, counts and by its address) and may answer it; other members of its workspace do not, and an AI key or OAuth token never can. It raises no Approval Approved or Rejected event. It waits 24 hours. Approving runs it as the person, after checking that what the approver was shown is exactly what was recorded (by digest), that a run is still of the same Action or Flow version in the same workspace, and again that the kill switch is off, the AI permission rules and the client's tier and scopes still allow it, the person still holds the rights to connect AI clients and the key or approval is still live.

The built-in [AI assistant](AI-ASSISTANT.md) asks the same way, as the client "WeManageIt assistant". The assistant cannot answer an Approval. A reply that is stopped or fails, and a conversation that is cleared, cancel the Approvals it opened that still wait; approving one whose conversation was cleared fails without running.

## Scripts on Server hosts

Each run of a [Script on Server hosts](ACTIONS.md#approval-and-run-without-approval) waits here as one Approval (kind `hostscript`) naming the script, its version or draft, its SHA-256 (and the SHA-256 of what each host runs, when inputs add a `set --` line), its inputs by name and value (values cut at 200 characters, about 3,000 characters in all), the user it runs as and every Server it will run on. It needs sign-in and a recent sign-in to approve. The script's **Approvers** groups answer it, or else the workspace's administrators; whoever started the run never answers it unless the script allows it. It waits 24 hours, then the run fails. Approving starts the run as whoever started it, after checking that the deployed version, the inputs stored with the run (all of them, by hash, whatever the description shows), the Servers able to run it and their permissions are what was approved; if any changed, the run fails without running anywhere. Rejecting ends the run as **Rejected**.

## Change requests

When a [freeze window](CHANGE-CALENDAR.md#freeze-windows) requires an approval, a refused change can ask for one with a reason. The request waits here as **Change During Freeze**, numbered `CHG-<n>`, with the freeze's approvers; requesters never approve their own unless the freeze allows it. Once approved, the same change may start once within the freeze's pass time.

## Recovery runs

Where the [Recovery settings](RECOVERY.md#settings) ask for one, starting a recovery run waits here (kind `recovery-run`), and so does each approval step of a running plan (kind `recovery-step`). Their titles and descriptions name nothing from the plan, since whoever lists Approvals may not see it: the approver opens the run, which shows its details once Recovery checked they may see it. Both need a recent sign-in, go to the Recovery **Approver Groups** (or any approver), and are answered only by an administrator or a holder of `recovery.approve` who may see the whole plan, never by whoever started the run. Rejecting a start, or letting it expire, ends the run as **Not Approved**; a step whose Approval is rejected, cancelled or expired fails, and retrying it asks for a new Approval. A break-glass start skips the start Approval and is recorded.

## Work

A [Work workflow](WORK.md#workflows) transition with an approval waits here (kind `work`) as **Work status change** and the transition's name. It names no issue and no project, and it lists only for people who may browse the issue now, in the issue's own tenant, administrators included; the issue's page links here. It raises no approval Event for Flows, since a Flow's owner may not see the issue. It is answered only by someone who may see the issue (and, where the transition names approver groups, belongs to one), never by whoever asked unless the transition allows it.

Approving makes the change as whoever asked, as they are now: still active, still a member of the tenant, with the rights their tenant role gives them. It happens only if nothing it was asked for has changed: the issue's workflow and its published version, the transition as it was defined, the status it leaves and the one it leads to, and the issue itself (any edit while it waits). Otherwise the change closes as failed with a short note and nothing moves; ask again. Rejecting, letting it expire, or withdrawing it leaves the issue where it is, and the issue's history says so. An approval that expired or was withdrawn closes its change as soon as the issue is read, and a sweeper closes the rest every half minute.

## Teleport access requests

With a [Teleport](TELEPORT.md#access-requests-in-approvals) cluster connected and **Access Requests** on, each pending Teleport access request waits here as a **Teleport access request**, until the request expires. Answering it approves or denies the request in Teleport.

## Who may respond

| Option | Effect |
|---|---|
| Open (the default) | Anyone with the link, and every member of the workspace in the app. |
| Require sign-in | Only signed-in members of the workspace (and administrators). |
| No self-approval | Not whoever started the run. Implies sign-in. |
| Groups | Only members of these [workspace groups](WORKSPACES.md#groups). Implies sign-in. |

These options are for the approvals you set up in workflows and Flows. Every other kind (CrowdSec and Fail2ban bans, firewall, intrusion detection, Cloudflare and Cloud changes, Change During Freeze, compliance, remediation plans, incidents, Runbooks, scripts on Server hosts, plugins, IaC applies, Remote Access, Teleport, Recovery and AI clients) says itself who answers it and always needs sign-in: it has no resume links.

### Rules for every approval

Whatever the kind, and whichever way it is answered (the Approvals page, a run view, the desktop client, the API):

- **A person approves.** Approving needs a person signed in to the web app or the desktop client. An API key, a personal or service account token, an Action run's or a plugin's token, and calls Core makes for a Flow, a Docs block, a plugin or MCP cannot approve; neither can an AI client, ever. The exception is an open workflow or Flow approval (none of the options above), which its resume link answers anyway, so keys may answer it too.
- **A person rejects too.** Rejecting follows the same rule as approving, for every kind: a person in the app, with their own role; API keys, run and plugin tokens and AI clients are refused wherever they could not approve. Rejecting needs no recent sign-in. Whoever asked may still withdraw their own request as before.
- **Your own role.** Who may answer goes by the role you hold. A role raised for one request by a permission or a right does not count; a temporary elevation you were granted does.
- **Not your own.** "Whoever started it" is compared by account, so renaming an account does not let its owner approve their own request, and a new account given an old name is someone else.
- **The only administrator.** Where another administrator has to approve and there is none (for plugins' actions and guarded settings, and for the settings below), the only administrator may approve their own request, once that is turned on. It is off on every installation until then, and a request it holds up says where to turn it on. They approve in the app, with a recent sign-in and a written reason of 10 to 1,000 characters. The audit entry (`approval.approved`, with the reason) and the notice are kept before anything runs; when either cannot be, nothing is approved.

  With another active administrator the second approver stays required. So it does with anyone else who could answer that request: a member of the workspace holding a role it names, a member of its groups, or someone with a temporary elevation. Service accounts, accounts still waiting to be let in, invitations nobody accepted and a tenant's own administrators do not count as administrators of the installation. **Emergency accounts do not count either**, since they are for outages and not for daily approvals; the settings name the ones there are. Who else could approve is decided when the request opens and again as it is approved, in one step with the approval: a request opened while someone else could approve keeps waiting for them, and a new administrator ends the exception for requests that wait.

  **Removing the other administrator does not help.** For 7 days (1 to 90, a setting) after an administrator was suspended, demoted, deleted, expired or made an emergency account, by a person, SCIM, a directory or the command line, the one left cannot approve their own requests, turn the rule on, choose another Alerter or shorten the wait. The refusal names who was removed, when, and until when it holds. Administrators suspended before an upgrade to this version count as well where the date is known; ones demoted or deleted before it do not.

  **Automation > Approvals > Approval Settings** shows administrators all of this and changes it:

  | Setting | |
  |---|---|
  | **The Only Administrator May Approve Their Own Requests** | Off by default. |
  | **Days to Wait After an Administrator Is Removed** | 7 by default. |
  | **Tell People Through** | The Alerter that gets each notice outside the app. The rule needs one that is turned on and got a **Send Test Notice** since it last changed; editing the Alerter means testing it again. Every administrator also gets the notice in the app, whatever their notification settings. A test shows that the destination accepted the notice, not that someone read it: choose a place other people see. |

  A change needs a recent sign-in, a reason and, when there is another administrator, their approval within 72 hours. If that administrator is gone meanwhile, a new change replaces the one that waits. Changes are audited (`approval.settings`) and announced to the Alerter before and after.
- **A recent sign-in.** Approving any kind except workflow and Flow approvals needs a sign-in in the last five minutes, or confirming it's you with your second factor or password when asked. A Flow approval needs one when its node's **Require Recent Sign-In** is on (off by default on **Approval** nodes, which then also need a signed-in member, so the resume link cannot answer them). Nodes that change infrastructure (**Run Action**, **Run Procedure**, **Stack**, **Run Command on Server**, [Create Proxmox Guest](flow-nodes/create-proxmox-guest.md), [CrowdSec: Ban Address](flow-nodes/crowdsec-ban-address.md), [SSH](flow-nodes/ssh.md) and [SFTP](flow-nodes/sftp.md)) always ask for it, and show the switch on and locked; Flows saved before keep working, their approvers are simply asked for a recent sign-in. CrowdSec: Ban Address alone can [go without an Approval](flow-nodes/crowdsec-ban-address.md#ban-without-an-approval), within limits set after a recent sign-in.
- **Who sees it.** Approvals are listed to members of their workspace and to administrators. Approvals of a Flow, a workflow or a script on Server hosts are hidden from members who may not read that Flow or Action.

Each approval waits up to 30 days (7 by default) and then expires. Responses are checked against the form: a form field marked required must be filled, and types must match.

## Where people respond

- **Automation → Approvals**: what waits in the selected workspace, with **you can respond** or **view only**, and **Recent** for answered ones. Workspace members who are not administrators see it too.
- The workflow run view and the Flow run view show the prompt inline.
- The approval page (`/approve/…` with its token) works without the app. When the approval needs sign-in, it uses the signed-in session or asks the person to sign in.
- Other systems `POST` the resume link with a JSON object as the response (or the cancel link, optionally with `{"message": …}`), for workflow and Flow approvals open to anyone. Links are derived from a per-run secret with HMAC-SHA256, so they cannot be guessed or reused for another run.

## API

| Route | Does |
|---|---|
| `GET /api/approvals` | Approvals in your workspaces: waiting by default, `state=all` for recent ones; `workspace` and `run` filter. `canRespond` and `why` say whether you may answer. |
| `GET /api/approvals/{id}` | One approval, with its `urls`. |
| `GET /api/approvals/settings` | Whether the only administrator may approve their own requests, whether there are others, the Alerters, a recent removal and a change that waits. Administrators. |
| `PUT /api/approvals/settings` | `{soleAdministrator, changeDays, alerterId, reason, version}`; a person's session with a recent sign-in. 200 when saved, 202 when another administrator has to approve it. |
| `POST /api/approvals/settings/test` | `{alerterId}`: sends a test notice, which the rule needs. |
| `POST /api/approvals/{id}/approve` | `{payload}`, and `reason` when `soleAdmin` is true; needs a person's session (see [Rules for every approval](#rules-for-every-approval)) and, for every kind but workflow and Flow, a recent sign-in. 403 when you may not respond, 409 when already answered or expired. |
| `POST /api/approvals/{id}/reject` | `{message}`; needs a person's session like approving (403 for API keys and tokens where they could not approve), but no recent sign-in. |
| `GET /hooks/approvals/{kind}/{run}/{key}?token=` | What the approval page shows. |
| `POST /hooks/approvals/{kind}/{run}/{key}/resume?token=` | Approve with the body as the response. |
| `POST /hooks/approvals/{kind}/{run}/{key}/cancel?token=` | Reject. |
| `POST /api/flow-runs/{job}/cancel` | Cancel a Flow run, waiting or running. |

Responses are audited (`approval.approved`, `approval.rejected`), with "resume link" as the actor for links.

## Not included

- Several approvals for one step (`required_events` above 1).
- Notifications by email or chat when an approval opens: send the links from a step before it.
- Approvals in Procedures.
