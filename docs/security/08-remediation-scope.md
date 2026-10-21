# 8. Remediation plan scope

Audit finding **MH3** (remediation runs touch servers outside the approved plan), with the
related findings on Procedure substitution and maintenance-window overrides.

## What was wrong

- A step found its servers when it ran, from the image's SBOM. Servers that run the same image
  share one SBOM, so a plan approved for one server also redeployed the image on every other
  server that used it, including servers in other workspaces or outside the approver's scope.
  Where a step ran was neither part of the approval nor of the staleness check.
- `POST /api/vulnerabilities/plans/{id}/runs` took `procedures` (a Procedure run instead of a
  step) and `override` (a reason to run outside the required maintenance windows) per run, so
  neither was ever approved.
- Automatic rules approved steps whose scope was not limited to the server they were made for.

## What changed

- **Pinned places.** When a plan is made (by a person or an automatic rule), each step records
  `places`: the servers in the plan's scope (its server filter, or every server when the plan
  has none) that run its images, with the containers on each. A run changes only the pinned
  places that still run the images, never anything else.
- **Staleness.** A step is stale, and does not run, when its images now run on a server or in a
  container in the plan's scope that is not pinned, and when it was planned before places were
  recorded (`places` null). A dry run reports the same. The pinned places are also part of the
  step's inputs digest. A substituted Procedure skips the check of a step's findings, as before,
  but not the check of its places.
- **Approval text.** The approval's description and the plan's dialog list, for each step, the
  servers and containers it changes, the Procedure substituted for it, and the override reason
  with who set it.
- **Substitutions and override are part of the plan.** New
  `PUT /api/vulnerabilities/plans/{id}/amendment` (admin; the *Remediation approval* right)
  takes `{procedures, override}`. Saving returns the plan to draft (an open approval no longer
  counts), so it is reviewed or approved again. A run uses the plan's approved values; a run
  request with other `procedures` or `override` is refused (409), and a queued or scheduled run
  whose values do not match the plan fails.
- **Four eyes.** With `patching.approval.noSelfApproval`, whoever set an override or
  substitutions cannot review them (409) or approve them in Approvals (the answer is recorded as
  a rejection). The policy checkbox now applies in both approval modes.
- **Automatic rules** only approve steps pinned to exactly the server the rule ran for, with no
  change on another server.

## Upgrading

Schema version 11 of the vulnerabilities module adds `procedures`, `override` and `amended_by`
to `vuln_plans`. Plans made before the upgrade have no pinned places: their executable steps
are stale, so make them again. Runs that relied on a run-time override need the reason set on
the plan and approved.

## API changes (for regenerating the OpenAPI document and clients)

- New: `PUT /api/vulnerabilities/plans/{id}/amendment`, body `PlanAmendment`
  `{procedures: map<string,string>, override: string}`, returns `RemediationPlan`.
- `RemediationPlan` gains `procedures`, `override`, `amendedBy`; `PlanItem` gains `places`
  (`PlanPlace[]`: `environmentId`, `environment`, `containers`).
- `POST …/plans/{id}/runs`: `override` and `procedures` must match the plan's (or be omitted).
- `PUT …/plans/{id}/review`: 409 under four eyes for the person who set the amendment.

## Tests

- `internal/modules/vulnerabilities/scope_test.go`: pinning, unplanned places, automatic-rule
  pinning and the approval text.
- `internal/server/remediationscope_test.go` (needs `TEST_DATABASE_URL`): two servers run the
  same image; an approved plan for one redeploys only there; a run-time override or
  substitution is refused; setting an override returns the plan to draft and needs another
  administrator under four eyes; a container that starts using the image makes the step stale.
- `internal/server/remediation_test.go`: the lifecycle sets its override on the plan.
