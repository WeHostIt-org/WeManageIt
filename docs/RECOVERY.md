# Recovery

**Backup & Recovery → Recovery** says how ready the services you can see are to come back after a failure, and
**Recovery Objectives** sets each service's targets and shows what stands between it and them. **Recovery Plans**
holds the plans that bring services back, checked with a dry run and published as versions. Recovery reads what
WeManageIt already knows about backups, restore tests and the service map; it collects nothing new from Servers and
changes nothing on them. Running plans, drills and cutover come in later releases.

Recovery is in the full WeManageIt and in WeRecoverIt. Without the inventory (WeRecoverIt), only Servers are listed.

## Objectives and coverage

Each service has two objectives, both optional:

- **RPO** (recovery point objective): the most data you can lose, so how old the newest copy may be.
- **RTO** (recovery time objective): how long the service may be down. RTO is recorded now and shown as **Not
  measured**; recovery drills measure it in a later release.

A service is a Server, a Compose stack, a database, a Proxmox guest or a Kubernetes namespace. For each, Recovery finds
the separate pieces of data it needs back and what copies each:

| Service | Its data | What counts as a copy | What counts as restore evidence |
| --- | --- | --- | --- |
| Server | Files a backup policy copies from it (paths, commands, the machine) and its Docker volumes | A successful backup policy snapshot | A passed restore test |
| Stack | The data mounts of its running containers | As for Servers | As for Servers |
| Database | The data mounts of its container | As for Servers | As for Servers |
| Proxmox guest | Its disks | A successful Proxmox backup started from WeManageIt | A successful verification (a restore to a temporary guest) or restore |
| Kubernetes namespace | Its persistent volumes | A successful protection plan snapshot | A successful drill or restore |

A repository integrity check is **not** restore evidence: it says the repository is sound, not that the data comes
back.

**Restore evidence** is per piece of data: a service counts as restore-tested only when every piece has its own. The
**newest copy** of a service is that of its stalest piece, because that is how old the data would be after a restore.

### Unknown is not ready

When Recovery cannot tell what protects a service, the service is **Unknown** and loses every point. That happens when
a Server is offline or has no agent, a stack has no running containers, a database runs outside a container on a
Server, a source could not be read, or the facts are more than three collection intervals old. An offline Server never
reads as fine and never clears an alert.

**No data** (stateless) is a service whose containers mount no volumes or bind mounts. **Out of scope** is a service
an administrator excluded on its objectives. Neither is scored.

## Readiness score

Each judged service starts at 100 points and loses points for each finding, in this order, never below 0:

| Finding | Points |
| --- | --- |
| Protection unknown | 100 |
| No backup known to WeManageIt | 100 |
| Part of the data not backed up | 70 |
| Covered, but never backed up successfully | 90 |
| Last copy older than the RPO (or no copy to restore) | 40 |
| No RPO set | 15 |
| Never restore-tested | 30 |
| Restore test older than the setting allows | 15 |
| Only one copy | 15 |
| Every copy at the service's own site | 15 |
| Site of a copy (or of the service) not known | 5 |

The readiness score is the average over the services you can see that are judged. **Points Lost** lists every
finding with the points it took from the average; the points add up to exactly what the score lost. With nothing to
judge there is no score.

### Copies and sites

A copy is the newest successful copy of a piece of data in one place: a backup repository, a Proxmox storage or a
cluster's volume snapshots. **Copies** is the fewest places any piece is kept.

Sites come from the settings: each backup location can be given a site. A copy in a local repository, or a volume
snapshot, is on the machine it protects, so it is at the service's own site. A service's site is the one on its
objectives, else the inventory's site attribute. A copy counts as **off site** only when its site is known and differs
from the service's; a service whose site is not set can never be off site.

## Setting objectives

On **Recovery Objectives**, open a service to see its findings and points, then **Edit Objectives**. To set the same RPO
and RTO for several services, select them and choose **Set Objectives**: their sites and notes stay as they are.

Each edit carries the objective's version; if someone changed it in the meantime, saving answers "Someone else changed
the objectives of a service; reload and try again" and nothing is saved. Changing several services is all or nothing.

Objectives are never deleted. Clear the RPO and RTO to unset them, or mark the service **Out of Scope**. Marking a
service out of scope and setting its site change how it is judged, so only administrators do either; others keep what
an administrator set.

## Alerts

Two alert types follow the alert rules and Alerters like any other alert:

| Type | When | Resolves when |
| --- | --- | --- |
| `recovery_rpo_breach` | A service with an RPO has no copy newer than it | Recovery judges it again and the newest copy is within the RPO |
| `recovery_untested` | A service with objectives has data with no restore evidence, or none within the setting | Every piece has recent evidence |

Only services with objectives raise alerts. A service that turns unknown keeps its alerts open. Alerts name Servers and
stacks, which alerts already hide from people who may not read them; for databases, Proxmox guests and Kubernetes
namespaces the alert says only the kind of service, and **Recovery Objectives** shows which to those who may see it.
Both types can be turned off in the settings and silenced by hiding **Recovery Objectives**.

## Settings

**Recovery → Settings** (administrators): the kinds of service in scope, how often coverage is evaluated (5 to 1440
minutes, 30 by default), how recent restore evidence must be (90 days by default), the two alert switches and the site
of each backup location. **Evaluate Now** collects the facts at once instead of at the next interval.

**Publishing Plans** asks for an Approval before a plan is published. **Approver Groups** limits who may answer to
groups of the Default workspace (empty lets any approver answer), and **Let Whoever Asked Approve** allows the person who
asked, or who last changed the draft, to answer too; it is off by default. Approver groups must exist when the settings
are saved. **Most Plans Kept** caps the number of plans, archived ones included (500 by default, up to 10000).

## Recovery plans

**Backup & Recovery → Recovery Plans** lists the plans you can see. A plan has stages that run in order; the steps of a
stage may run side by side unless one waits for another. Nothing on this page runs a plan.

Start a plan with **New Plan** (empty, or drafted from services: one stage per level of the service map, with what
others depend on first and a restore step wherever a backup policy you may use protects the service), **Import YAML**
or **Import Runbook**.

### Steps

| Type | Does | Refers to |
| --- | --- | --- |
| Restore | Restores a service from a backup policy onto a Server | Backup policy, target Server, optional Credential |
| Action, Procedure, Flow | Runs it, with arguments | The item, optional target Server and Credential |
| Runbook | Works through a published Runbook | The Runbook |
| Check | Checks that a service or Server answers | Service or Server |
| Wait | Waits a number of minutes | |
| Manual | A task for a person, with instructions | Optional service or Server |

Each step may wait for steps in its stage or earlier ones, have a timeout and be optional. Steps refer to Credentials
by ID and never hold a secret. A value that looks like a secret is refused: in a variable or environment value, an
argument, instructions, a title, a description or the name of a stage or environment, and also a plain value given under
a name that says what it is (a variable `db_password`, an argument `api_key`, text such as `password=...`). Secrets in an
imported runbook are masked. The check looks for known key and token shapes and for values named as secrets; it cannot
recognise a password given under an ordinary name (a variable `x` set to a password), so keep every secret in a
Credential. A plan is at most 512 KiB.

To move a step, drag it, or use its **Move Up** and **Move Down** buttons or its stage list; stages have the same
buttons. Every move works by keyboard.

### Variables and environments

Steps use a plan variable as `{{vars.name}}` in arguments and instructions. An environment (such as a drill target or a
second site) overrides some values; the others keep their defaults.

### Suggested order

**Suggested Order** lists where the service map says a step should wait for another: an app after its database, a
stack after its Server or a stack it calls. **Apply** adds the wait. A suggestion that needs a step to move to an
earlier stage says so.

### Dry run

**Run Dry Run** checks the saved draft in an environment without running anything:

- every Action, Procedure, Flow, Runbook, Credential, backup policy, Server and service still exists, and whether you
  may use it (whoever runs the plan must be able to);
- Runbooks have a published version;
- each restore step's backup has a copy, with a warning when it was never restore-tested;
- target Servers are known, with a warning when their state is unknown;
- every variable used has a value in that environment;
- the suggested order is kept.

Errors block publishing; warnings do not. When the coverage facts are missing or old, backups and targets are not
checked and the dry run says so rather than passing them.

### Versions and publishing

**Publish** turns the saved draft into the next version, with a change note, once the dry run finds no errors in any
environment, and only by someone who may use everything the plan refers to. Published versions never change and are never
deleted; **Compare** lists what changed between a version and the draft, with each changed value before and after
(values that look like secrets masked). Where the settings ask for an Approval, the version waits and the draft is
locked: the page shows the waiting version, and its dry run checks that version, so the approver reviews exactly what
will be published. It is published when an administrator or a holder of `recovery.approve` who may see the whole plan
approves it, never by the person who asked or who last changed the draft unless the settings allow it. The approval is
refused while something the plan refers to is missing or the dry run of the waiting version finds errors, and a waiting
version that changed after it was asked for is dropped rather than published. **Withdraw** cancels the request and
unlocks the draft. Archiving a plan withdraws
a waiting publish; **Restore** brings an archived plan back.

### YAML

**Export YAML** downloads a version as `recovery-plan.yaml` (kind `wemanageit.recovery-plan/v1`) for keeping in Git.
**Import YAML** takes one such document of up to 512 KiB, 12 levels deep, without anchors or aliases, with only known
fields and step types. References are IDs, so a file imports only where they exist.
## Rights and visibility

| Right | Gives |
| --- | --- |
| `recovery.view` | Recovery, Recovery Objectives and Recovery Plans, with dry runs, versions and YAML export |
| `recovery.manage` | The same, plus editing objectives, Evaluate Now, and building, importing, publishing and archiving plans |
| `recovery.approve` | Approving the publish of a plan, where the settings ask for an Approval |

Administrators have both and the settings. Every list, count, score and alert covers only the services the person may
read, by the same rules as the inventory (or, without it, the Servers they may read). A service someone may not see is
answered as not found, whether or not it exists. A backup policy that protects a service but that the person may not
open is counted as "1 you cannot open", without its name. A right gives no visibility of its own.

A plan that refers to anything the person may not see (a service, Server, backup policy, Action, Procedure, Flow,
Runbook or Credential) is not shown to them at all: not listed, not counted, not exported, and answered as not found.
Putting a reference in a step needs the right to use it (run an Action, Procedure or Flow, use a Credential, see the
rest). A step left unchanged keeps what it refers to, so moving a reference into another step, importing or copying a
plan never gains a right. A step counts as changed when a variable or environment value it uses, its stage, its order or
what it waits for changes. A plan naming a service that is no longer in the coverage facts is shown only to
administrators. The plan list shows 100 plans at a time; **Show More** loads the next.

A plan holds references, never rights. When plans run (a later release), each step is checked again as the person who
runs the plan, at run time, and refused if they may not use what it refers to.
Inside tenants, Recovery is closed for now.

### AI Clients and the Assistant

AI clients and the assistant never start, approve, decide, pause, cancel or roll back recovery runs or drills, and never change plans or objectives: those calls are refused through MCP whatever the person's rights. A run's approvals and decisions are always a person's.

## API

`GET /api/recovery/overview`, `GET /api/recovery/services`, `PUT /api/recovery/objectives`,
`POST /api/recovery/evaluate`, `GET` and `PUT /api/recovery/settings`, `/api/recovery/plans` and its routes (create, import,
read, change, archive, restore, validate, suggestions, publish, withdraw, versions, diff, export) and
`GET /api/recovery/catalog`. See the [API catalogue](API.md).
