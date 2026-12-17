# Recovery

**Backup & Recovery → Recovery** says how ready the services you can see are to come back after a failure, and
**Recovery Objectives** sets each service's targets and shows what stands between it and them. Recovery reads what
WeManageIt already knows about backups, restore tests and the service map; it collects nothing new from Servers and
changes nothing on them.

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

Objectives are never deleted. Clear the RPO and RTO to unset them, or mark the service **Out of Scope**.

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

## Rights and visibility

| Right | Gives |
| --- | --- |
| `recovery.view` | Recovery and Recovery Objectives |
| `recovery.manage` | The same, plus editing objectives and Evaluate Now |

Administrators have both and the settings. Every list, count, score and alert covers only the services the person may
read, by the same rules as the inventory (or, without it, the Servers they may read). A service someone may not see is
answered as not found, whether or not it exists. A backup policy that protects a service but that the person may not
open is counted as "1 you cannot open", without its name. A right gives no visibility of its own.

Inside tenants, Recovery is closed for now.

## API

`GET /api/recovery/overview`, `GET /api/recovery/services`, `PUT /api/recovery/objectives`,
`POST /api/recovery/evaluate`, `GET` and `PUT /api/recovery/settings`. See the [API catalogue](API.md).
