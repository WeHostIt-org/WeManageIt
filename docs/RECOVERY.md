# Recovery

**Backup & Recovery → Recovery** says how ready the services you can see are to come back after a failure, and
**Recovery Objectives** sets each service's targets and shows what stands between it and them. **Recovery Plans**
holds the plans that bring services back, checked with a dry run and published as versions, and **Recovery Runs** runs
them: step by step, through the code that already restores backups and runs Actions, Procedures, Flows and Runbooks,
with a live view of where the run stands. Recovery reads what WeManageIt already knows about backups, restore tests and
the service map; only a run changes anything on Servers. A run can also switch DNS records or routes through a plugin
(see [Cutover](#cutover)), and **Generate Failback** drafts the plan that goes back (see [Failback](#failback)).

Recovery is in the full WeManageIt and in WeRecoverIt. Without the inventory (WeRecoverIt), only Servers are listed.
WeRecoverIt runs restore, check, wait and manual steps; a plan with a step type the edition cannot run does not start
and says which.

## Objectives and coverage

Each service has two objectives, both optional:

- **RPO** (recovery point objective): the most data you can lose, so how old the newest copy may be.
- **RTO** (recovery time objective): how long the service may be down. [Drills](#measured-rto-and-rpo) measure it;
  until a drill has, it shows as **Not measured**.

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
judge there is no score. **What This Score Counts** says where the facts come from, how many services were judged and left
out, and when they were evaluated.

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

**Review Objectives** shows each service's objectives before and after, the policies that back it up, and which services
would miss the new RPO at once. Nothing is saved until **Save Objectives**.

Each edit carries the objective's version; if someone changed it in the meantime, saving answers "Someone else changed
the objectives of a service; reload and try again" and nothing is saved. Changing several services is all or nothing.

Objectives are never deleted. Clear the RPO and RTO to unset them, or mark the service **Out of Scope**. Marking a
service out of scope and setting its site change how it is judged, so only administrators do either; others keep what
an administrator set.

## Alerts

Three alert types follow the alert rules and Alerters like any other alert:

| Type | When | Resolves when |
| --- | --- | --- |
| `recovery_rpo_breach` | A service with an RPO has no copy newer than it | Recovery judges it again and the newest copy is within the RPO |
| `recovery_untested` | A service with objectives has data with no restore evidence, or none within the setting | Every piece has recent evidence |
| `recovery_drill_failed` | A drill of a plan did not succeed, or a drill left something on its target | The next drill of that plan succeeds; for leftovers, when it is resolved by hand |

Only services with objectives raise alerts. A service that turns unknown keeps its alerts open. Alerts name Servers and
stacks, which alerts already hide from people who may not read them; for databases, Proxmox guests and Kubernetes
namespaces the alert says only the kind of service, and **Recovery Objectives** shows which to those who may see it.
Both types can be turned off in the settings and silenced by hiding **Recovery Objectives**.

## Settings

**Recovery → Settings** (administrators): the kinds of service in scope, how often coverage is evaluated (5 to 1440
minutes, 30 by default), how recent restore evidence must be (90 days by default), the two alert switches and the site
of each backup location. **Evaluate Now** collects the facts at once instead of at the next interval.

**Approvals** asks for an Approval before a plan is published, and separately before a run starts. **Approver Groups** limits who may answer to
groups of the Default workspace (empty lets any approver answer), and **Let Whoever Asked Approve** allows the person who
asked, or who last changed the draft, to answer too; it is off by default. Approver groups must exist when the settings
are saved. **Most Plans Kept** caps the number of plans, archived ones included (500 by default, up to 10000).

**Cutover DNS Servers** are the 1 to 5 public DNS servers a cutover asks to check its change from outside (1.1.1.1,
8.8.8.8 and 9.9.9.9 by default).

**Runs**: **Most Active Runs** caps the runs that are not over, across all plans (20 by default, 1 to 200), and **Send
Run Notifications** (on by default) sends the run notifications described under [Notifications](#run-notifications).

**Drills**: **Drill Tag** (`recovery-drill` by default) is the tag a Server needs to be a drill target, **Longest Drill**
stops a drill after 10 to 2880 minutes (240 by default) and cleans it up, and **Send Drill Notifications** (on by
default) sends Recovery Drill Failed, Recovery Drill Leftovers and Recovery Drill Schedule Paused.

## Recovery plans

**Backup & Recovery → Recovery Plans** lists the plans you can see. A plan has stages that run in order; the steps of a
stage may run side by side unless one waits for another. **Start Run** on a published plan starts a run (see
[Running a plan](#running-a-plan)).

Start a plan with **New Plan** (empty, or drafted from services: one stage per level of the service map, with what
others depend on first and a restore step wherever a backup policy you may use protects the service), **Import YAML**
or **Import Runbook**.

### Steps

| Type | Does | Refers to |
| --- | --- | --- |
| Restore | Restores a service from a backup policy onto a Server | Backup policy, target Server, optional Credential |
| Action, Procedure, Flow | Runs it, with arguments | The item, optional target Server and Credential |
| Runbook | Works through a published Runbook | The Runbook |
| Check | Checks that a service or Server answers, and with an uptime monitor that its check passes | Service, Server or uptime monitor |
| Wait | Waits a number of minutes | |
| Manual | A task for a person, with instructions | Optional service or Server |
| Approval | Waits for an Approval from someone other than the person who runs the plan | Optional service or Server |
| Notify | Sends its message as a Recovery Plan Message notification | Optional service or Server |
| Cutover | Switches DNS records or routes to new values (see [Cutover](#cutover)) | DNS or route provider, its records |
| Maintenance | Shows or takes away a maintenance page in front of records | DNS or route provider, its records |
| Verify | Shows a backup restores: a Proxmox guest backup, or a database probe in a restore test (see [Verify steps](#verify-steps)) | Proxmox cluster and guest, or backup policy, Server and database path |

Each step may wait for steps in its stage or earlier ones, have a timeout and be optional. It may also have:

- an **Owner**, by user name, who does a manual step and is told when it waits (empty takes the stage's **Stage
  Owner**);
- **Retries** (0 to 5) for Action, Procedure, Flow, Restore, Check and Notify steps, tried again after 30 seconds per
  attempt; a timeout is never retried;
- **Runs When**: empty runs it once what it waits for succeeded or was skipped, `always` runs it whatever happened,
  `failed` only when one of them failed, and a test such as `vars.site == b` or `vars.site != b` on a plan variable;
  a step whose condition does not hold is skipped and says why;
- **Destructive** with **What It Replaces**, for an Action, Procedure, Flow, Runbook or Manual step that overwrites or
  removes something.

A restore step restores **Next to the Original** by default: into a new directory on the target Server
(`/var/lib/wemanageit/recovery/<run>/<step>-<attempt>`), overwriting nothing. **Replace the Original** first takes a
safety backup with the step's backup policy, then restores over the original location; it is destructive. The snapshot a
restore step restores is chosen when the run starts: the policy's newest snapshot that no recovery safety backup made.
Start Run shows it, the run keeps it on the step, and every attempt restores that same snapshot.

A **Rollback Stage** runs only when someone rolls a run back; rollback stages come after the others and their steps
wait only for other rollback steps. **Allow Parallel Runs** lets a plan have more than one active run. Steps refer to Credentials
by ID and never hold a secret. A value that looks like a secret is refused: in a variable or environment value, an
argument, instructions, a title, a description or the name of a stage or environment, and also a plain value given under
a name that says what it is (a variable `db_password`, an argument `api_key`, text such as `password=...`). Secrets in an
imported runbook are masked. The check looks for known key and token shapes and for values named as secrets; it cannot
recognise a password given under an ordinary name (a variable `x` set to a password), so keep every secret in a
Credential. A plan is at most 512 KiB.

To move a step, drag it, or use its **Move Up** and **Move Down** buttons or its stage list; stages have the same
buttons. Every move works by keyboard.

### Verify steps

A **Verify** step shows that a backup restores, without touching what the plan recovers. Choose what it verifies:

- **Proxmox Backup Restore**: the guest's newest backup on any backup storage of the cluster, a Proxmox Backup Server
  datastore included, is restored to a temporary guest in the cluster's **Drill Storage** and drill guest ID range
  (Proxmox, Administration), its configuration and disks are checked, and it is removed, as **Verify** on the Backups
  tab does. The guest is never started; in the same change that marks it, it is kept from starting on boot and from
  the network (a VM's network devices get their link down, a container's are removed), and if that fails the step
  says so. The restore runs on the cluster the step names, which may be production, not on the drill target: the
  **Start Drill** preview says so, and marking the integration production-only keeps drills off it. Only an
  administrator may put this step in a plan and run it, the cluster needs a drill storage, and one verification runs at
  a time per cluster. The guest need not exist any more: a lost guest's
  backup is what a recovery restores. A temporary guest that lost its mark is left in place and reported.
- **SQLite Database**, **PostgreSQL Dump**, **MySQL or MariaDB Dump** and **PostgreSQL Data Directory**: a database
  integrity probe. The snapshot of the step's backup policy is chosen when the run starts, as for a restore step. Only
  the **Database Path** is restored, in a Backups restore test on the **Restore Test Server** (a drill's target in a
  drill), into a temporary directory that the test removes; the probe then reads what came back:

| Probe | Always checks | With the database's own tool on the Server |
| --- | --- | --- |
| SQLite Database | The header, the page size, and that the file holds the pages its header counts | `sqlite3 -readonly` `PRAGMA integrity_check` answers ok |
| PostgreSQL Dump | A custom or directory archive has pg_dump's header; a plain dump ends with its completion line | `pg_restore --list` reads the table of contents |
| MySQL or MariaDB Dump | The dump, plain or gzip, ends with `-- Dump completed` | |
| PostgreSQL Data Directory | `PG_VERSION` and an 8192-byte `global/pg_control` | `pg_controldata` gives the cluster state |

A probe only reads: no database server starts, and it runs no command a policy chose, so it needs no
`-backup-commands`. It follows no links. The policy's variables and check hooks do not run in a verify step's restore
test, since they expect the whole backup. Each answer says how deep it went (whether the tool was there), and shows as
**Database probe** among the restore test's checks. An agent too old to know probes fails the test instead of passing
it unprobed.

A verify step changes nothing it does not remove again, so it is not destructive, and it may be retried. A failback
plan verifies again. A live run still needs its Approval, Change Calendar check and confirmation as a whole.

The probes were tested against files written to match each format, and the Proxmox verification against a simulated
Proxmox API; neither has been checked against a live database server or cluster yet (unverified).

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

### Documentation

**Documentation** on a plan links up to 10 pages that explain it: a page of the Docs workspace as
`#docs/space/page.md`, or an https address. The links are part of the plan's versions and show on the plan page, and the
[quarterly report](#quarterly-report) lists those of the plans run in its quarter.

## Running a plan

### Starting a run

**Start Run** on a published plan asks for the reason, then **Review Run** shows what the run involves before anything happens: the version it runs, the steps
that replace data and what each replaces, whether an Approval or a Change Calendar freeze holds it, and anything that
stops it from starting (a published version changed in the database, dry-run errors in the chosen environment, references you may not use, step types this edition
cannot run, a run of the plan that is not over), and the backup each restore step restores. Starting needs:

- a **Reason**, the first entry of the run's record (no secrets);
- the plan's name typed back when a step is destructive;
- a recent sign-in in the browser (so API keys and the CLI cannot start runs);
- the Recovery run right (`recovery.run`) or an administrator.

When the Recovery settings ask for an Approval, the run waits for someone else to approve it; whoever started it never
approves it. A Change Calendar freeze that covers the plan's Servers holds the run. **Break-Glass**, for administrators
and people who hold both `changes.override` and `recovery.approve`, starts it at once without the Approval and during a freeze; it is recorded and
audited. Each execution a step starts still passes the Change Calendar on its own.

When a version is published, Core stores its hash, signed with a key Core holds, and each entry of a run's record has a
number and a keyed hash. A version whose stored definition no longer matches its signed hash cannot start, and a run whose
version no longer matches is stopped; a record changed in the database shows as **Record Problem** on the run. A run copies the published version it runs, with its hash: publishing a
newer version or archiving the plan never changes it. Starting locks the plan until the run is recorded, so an archive or a
new version cannot slip in between. A plan has one run that is not over at a time unless it allows
parallel runs; two people starting at once get one run.

### Checking with an uptime monitor

A Server whose agent answers does not show that the service on it works. Pick an **Uptime Monitor** in a Check step and
the step also runs that monitor's check once, with the monitor's own settings, and passes only when the check does.
Nothing about the monitor changes: no heartbeat, status or alert comes from it. Push, group and manual monitors, and
those only agents check, cannot be used.

The step's evidence says what the check found and links to the monitor. A real browser monitor also leaves a **picture of
the page**, and so does a browser journey that keeps screenshots, whether it passes or fails. Pictures are kept sealed
with the run, up to 2 MB each and 100 for each run. Whoever may see the run sees them, except a browser journey's: it
shows what the journey's own account saw, so it needs write permission on the monitor, and each view is audited.

### How a run moves

Stages run in order; a stage starts once every step of the one before finished, and a failed step that is not optional
stops every later stage. In a stage, steps start side by side as soon as what they wait for finished and their condition
holds. Every step runs as the person who started the run, through the code that already does that work (restores
through Backups, Actions, Procedures and Flows through their own runs, Runbooks as Runbook runs worked through in
Runbooks, Approvals through Approvals, notifications through Notifications). Their rights are checked again as each
step starts, never with a higher role than they had when they started the run: someone who lost the right to run plans,
their account or the use of what a step refers to stops the next step, which fails and says why. Steps that need an
administrator's execution (most executions do) fail honestly when the person is not one.

A step with a timeout that runs over it is asked to stop, through the delegation that started it, and marked failed, as it
may have partly run. When it could not be stopped, the step says so and the run keeps an eye on it: no retry and no
rollback starts until that work ends. A check step with nothing to check fails (see [Checking with an uptime monitor](#checking-with-an-uptime-monitor)). A step whose start ends with an error that
does not show the work did not begin waits for a person to decide, like an interrupted one.

An Action, Procedure, Flow or restore step without a timeout of its own is given one of 24 hours, so nothing waits on
lost work forever. When its execution ends without an outcome (its Server went offline or its agent stopped reporting
during the work, or Core restarted under it), it may have run partly, fully or not at all: it is never retried on its
own, even with retries left, and waits for a person to decide, as above. In a drill, whose work only touches the drill
target, such a step fails as interrupted and may run again. A safety backup that ends without an outcome fails the
restore step, since nothing was restored.

A step whose work comes in two parts (a restore over the original: the safety backup, then the restore) starts its second
part as a new start: the run must still be running in the same mode, the claim is taken again, the person's rights are
checked again, and a unique key makes sure the second part never starts twice; if it may already have started, a person
decides.

An approval step asks for an Approval that names nothing from the plan; the approver opens the run to see it. Only an
Approval that was approved passes it: rejected, cancelled, expired or anything else fails the step, and **Retry** asks for
a new Approval. The person who started the run never skips an approval step or marks it done; an administrator or a holder
of `recovery.approve` may, with a reason and a recent sign-in, and it is audited. A manual step
waits for its owner (or anyone who runs the plan, when it has none, or an administrator) to mark it **Done** or **Could
Not Be Done**.

Runs are kept in the database: a run goes on after Core restarts, and with several Cores each step is claimed by one
of them at a time, with a fence so that a Core that lost its claim writes nothing. A step that Core stopped while
starting is started again only when that is safe (wait, manual and check steps); any other may or may not have run, so it
waits for a person to decide: **It Ran: Mark Done**, **It Did Not Run: Run Again** or **Mark Failed**. A run that waits for
its Approval without one (Core stopped before asking) asks again. When someone cancels a run while a step is starting, a
step whose work begins after all is asked to stop at once and says it may have started. Each pass of the
engine looks at up to 50 runs, starts up to 10 steps and reads up to 25 per run, every few seconds.

### The run view

**Backup & Recovery → Recovery Runs** lists the runs you can see. A run's page shows, at the top, the one thing to do
next (wait, resume, decide, retry, complete a step, roll back, or nothing); the current step with its instructions and log
link; the elapsed time against the tightest RTO of the plan's services and, per service, how long it took to come back
(once every step naming it succeeded: a skipped step never counts as the service being back) against its RTO; every stage and step with its state, attempts, owner, times,
message, log links and evidence; and the run's record of who did what and when, which is only ever added to.

A run **Succeeded** only when every step succeeded or was skipped on purpose (by a person, or because its condition did
not hold). A run that finished with steps skipped because of a failure, or an optional step that failed, is **Finished
with Skipped Steps**. The page says when what it shows may be out of date, with **Reload**.

**Pause** stops new steps from starting; running steps finish. **Resume** goes on in the run's mode: the plan, or its
rollback. **Skip** (with a reason) passes a step that has not run, failed or waits for a decision; a manual step with a
named owner is skipped only by that owner, an approver or an administrator. When a step fails, the steps waiting for it are
skipped as **Skipped After a Failure**; a retry, a decision or a skip of the failed step looks at them again. **Retry** runs a failed step again; a destructive one needs its
title typed back and a recent sign-in. **Cancel Run** (with a reason) stops what runs and says honestly what finished
(cancelling undoes nothing; destructive steps are named as not undoable), what was stopped and may have partly run, and
what never started, for the plan's steps and its rollback steps alike; work that could not be stopped is named. **Roll
Back** runs the rollback stages after a run failed, needs someone, finished with skipped steps or was cancelled, once no
step still runs; it needs a recent sign-in, and the plan's name typed back when a rollback step is destructive.

### Run notifications

With **Send Run Notifications** on, Notifications receives Recovery Run Started, Recovery Run Needs Someone, Recovery
Step Waits (with the step owner's user name as a field) and Recovery Run Finished. They link to the run and name no plan,
step or service, since whoever reads them may not see those. Notify steps send their own message as Recovery Plan
Message, whatever the setting. Route them like any notification event.

A run's record is append-only: each event has a number and a keyed hash of its contents, and the run page shows
**Record Problem** when an event was changed, removed or numbered out of order in the database. All of this is read in
one snapshot of the database.

When a run ends, and with each action a person takes on it, Core seals its record: the run keeps the number of events
sealed and a seal, a keyed hash of the run, that number and the last event's hash, and the audit trail gets a copy
(`recovery.run.seal`). What the seal proves, against someone who can write the database but does not hold Core's
signing key:

- An event changed, removed or added shows, and so do the last events removed together with the run's count, up to
  the newest seal: the seal cannot be made again without the key.
- A seal changed by hand shows. A seal put back to an older one of the same run shows while the audit trail still
  holds the newer copy; the audit trail is a hash chain of its own and can be forwarded out of Core, where it cannot
  be rewritten.

What it does not prove: events written after the newest seal are covered by their own hashes only, so the newest of
them can be removed with the count without a trace; a run deleted as a whole is gone with its seal; and someone who
holds Core's signing key can make any seal. When audit retention removes old audit entries, the seal on the run stays,
so a shortened record still shows; only the check against a seal put back to an older one ends with the copies.

## Cutover

A **Cutover** step switches production traffic to the recovery site: it changes DNS records or routes at a provider. Core
names no provider. A plugin that contributes cutover handlers (plugin API 12, see [PLUGINS.md](PLUGINS.md#dns-and-route-cutover-api-12))
offers its configured connections as **DNS or Route Providers**; without such a plugin the step types say so and runs
refuse them. WeRecoverIt has no plugins, so it offers neither Cutover nor Maintenance steps.

In the plan editor, an administrator chooses the provider and **Choose Records** from what it has now, and gives each
record its new value (it may use `{{vars.name}}`) and, optionally, a TTL of 30 to 86400 seconds (0 keeps the record's
own). A step changes 1 to 50 records and never touches any other record or zone, and a record is switched by one cutover
step of a plan only: a plan where two steps switch the same record is refused when saved. A **Maintenance** step shows a
maintenance page in front of the chosen records (**On**) or takes it away (**Off**), where the provider can.

**Before the run.** **Start Run** shows administrators every record each cutover changes: its value and TTL now, which the run saves, and
the value and TTL it gets, and how long caches may keep the old value. A plan with cutover or maintenance steps always
needs the run's Approval (Break-Glass does not skip it) and an administrator to start it; the plan's name is typed back,
since a cutover is destructive. A record that changed between the preview and the start stops the start. Others who
may run the plan see only which steps switch traffic, and AI clients see no records or values; the providers' answers
are reused for 20 seconds, so opening Start Run again does not call them each time. The run's signed record keeps a key
of the records it saved, and every apply and revert checks the saved records against that key and the signed plan: a
change made to them in the database stops it.

**During the run.** As the step starts, it checks again that each record still holds the saved value (or already holds the
new one, after a retry) and changes nothing when one does not. It saves the records, and a maintenance step saves that
the page is shown, before calling the provider, so Revert works even when the provider fails or Core stops meanwhile.
A record that is the only one of its name and type must also no longer answer its old value. It then checks
from outside: records public DNS shows as they are (A, AAAA, CNAME and TXT records no proxy stands in front of) are asked
of every DNS server in **Cutover DNS Servers** (Settings: 1 to 5 public addresses, 1.1.1.1, 8.8.8.8 and 9.9.9.9 by
default) every 30 seconds until all answer the new value; other records are read back from the provider, and the step
says they were not checked from outside. Steps after it wait until the check passes.

**Time estimates follow the TTLs.** A cutover waits up to twice the longest TTL involved (old or new) plus two minutes,
between 2 and 120 minutes, then fails and leaves the records as they are. Lower a record's TTL a day ahead of a planned
cutover so caches let go of the old value sooner; the TTL a cutover sets only matters for the next change.

**Revert.** **Revert** on a cutover step (administrators, with a reason and a recent sign-in) puts back, in one step, the
values the run saved. It checks every record first: if one now holds neither value, nothing is changed and the page says
which. Only records the run changed are touched. On a maintenance step, Revert takes the step back. Cancelling a run, a
timeout or a failure never reverts: the step's message says the records stay switched, and the run page shows
**switched now** and offers Revert whatever state the step is in, as long as its records are applied and not reverted.

**Run Again, Skip and decisions** on cutover and maintenance steps need an administrator with a recent sign-in. Running a
reverted step again is a new round: it checks the records again, switches them again and shows Revert again; the run page
lists the earlier rounds. Each apply and each revert is sent to the provider with its own key, so a provider never takes
one for an earlier one. Every apply and revert is in the audit log with its records and values, and so is every refusal.
**Cutover DNS Servers** are public addresses that name themselves (not shared, documentation, benchmarking, reserved,
translation or tunnel ranges); AI clients cannot change Recovery settings.

**Drills** never run cutover or maintenance steps: a drill with one is refused before it starts.

## Failback

**Generate Failback** on a plan (`recovery.manage`) drafts **Failback: plan name** from its published version (or its
draft), to go back to the original site once it works again:

- stages and steps run in reverse order, each step waiting for the steps that waited for it; rollback stages are left
  out;
- a cutover switches back to the values saved by the newest live run whose records of that step are switched and not
  reverted; when no run has any, or a saved value looks like a secret (a TXT token, say), it becomes a manual step
  listing the records to set back by hand;
- a maintenance page shown is taken away, and the other way round;
- a restore becomes a manual **Re-sync** step: data written at the recovery site since the cutover is not at the original
  site, and WeManageIt does not copy it back by itself. The step says how: stop writes, back up or replicate from the
  recovery site, restore at the original site, check the data, and only then switch traffic back;
- Actions, Procedures, Flows and Runbooks become manual **Undo** steps that say what to look at, since what undoes them
  depends on what they did.

The draft's description lists what to check. It is an ordinary draft: review it, then publish it as any plan.

## YAML

**Export YAML** downloads a version as `recovery-plan.yaml` (kind `wemanageit.recovery-plan/v1`) for keeping in Git.
**Import YAML** takes one such document of up to 512 KiB, 12 levels deep, without anchors or aliases, with only known
fields and step types. References are IDs, so a file imports only where they exist.
## Drills

A drill rehearses a published plan on a **drill target**, never on the Servers the plan names, and measures how long
recovery takes. **Recovery → Recovery Drills** lists the targets, the schedules, recent drills and what they measured.
Start a drill with **Start Drill** on a published plan.

### Drill targets

A drill target is a Server set apart for rehearsals. Only an administrator adds or changes one, with **Add Target**:
give it a name and choose the Server; the target records who approved it and when (the drill tag alone is not
enough). Two choices go with it:

- **May Receive Repository Credentials**: drill restores hand the drill target's Server the credentials of the backup
  repositories they read, as **Browse** on another Server does. A drill with restore steps is refused until an
  administrator confirmed this for the target; moving the target to another Server asks again.
- **Run Policy Variables and Check Hooks**: off by default, drill restores run without the backup policy's variables
  and check hooks; turn it on only for a target where those may run.

Targets are never deleted; turn one off to stop using it. Targets list the Server only for people who may see it.
WeManageIt drills on a target only when it can show the target is set apart, and checks that when the drill starts,
before every step and on every engine pass:

- the target is turned on, an administrator approved it and its Server still exists;
- the Server carries the drill tag of the settings;
- the Server is not the source of any backup policy;
- Recovery's facts are no older than two collection intervals;
- the Server runs no service Recovery protects, and the Server itself has no RTO or RPO;
- no recovery plan names that Server or a service on it.

When any of these cannot be shown, the drill is refused, or stops if it is under way, and says why.

#### What drills run on

**Drills Run On** says what a target is:

| Kind | What a drill runs on |
| --- | --- |
| Server Set Apart | The chosen Server, checked as above. |
| Ephemeral Cloud Server | A new server for each drill, from a Cloud connection, server type, location and image the administrator chose. The drill asks Cloud for it as the person it runs as, waits until its agent enrolls, runs its steps there, and asks Cloud to destroy it when it ends. |
| Docker Network on a Host | The chosen host, checked as above, plus an internal Docker network and a sandbox container made for each drill and removed after it. |

An ephemeral cloud server goes through everything a create from **Cloud** does: the connection's rails (sizes, server
count, monthly cost), the Change Calendar and, where the Cloud settings ask for one, the create Approval; its destroy
goes through the destroy checks, the hourly cap and the destroy Approval. The connection must allow both creating and
destroying servers, and the person the drill runs as needs the **Create Cloud Servers** and **Destroy Cloud Servers**
rights, so the drill can remove its server again. A new server shows it is set apart by how it was made: it ran nothing
before, and no backup policy, plan or objective names it. While the drill runs, it must stay up as the Server it started
on and must not become the source of a backup policy. The drill records that it made a cloud server, on which
connection, when it starts, so its removal and cost do not follow later changes to the target; a server Cloud created
but the drill did not get to record (Core stopped between the two) is found by its name. The drill's own teardown is
exempt from the Change Calendar and Cloud's hourly destroy cap, and may be asked for while Cloud is paused (it is sent
when Cloud resumes); the exemption is audited, and the destroy Approval still applies. The server is destroyed once the
steps' work is cleaned up, or when cleanup gives up on that work after an hour; while it is still there after the hour,
the drill stays in cleanup, keeps asking Cloud to destroy it and counting its cost, and a critical
`recovery_drill_failed` alert names the server and what it cost so far.

A Docker sandbox is an internal network, which Docker gives no route out of the host, and one container attached to it
alone, from the **Sandbox Image** that must already be on the host (a drill never pulls images; a plain image name,
with no registry host). The container runs as an unprivileged user with the image's entrypoint cleared, read-only, with
no capabilities, no new privileges, no host paths and small memory and process limits; a tenant's network or container
is never taken for a drill's; everything is
labelled with the drill and named `wmi-drill-` with the start of its run ID, and removal touches only what carries the
drill's label. Before each step the host's agent shows the network is still internal and the sandbox runs on it alone.
Restore tests and probes still run through the host's agent into a temporary directory on the host itself, not in
the sandbox, so the host must be set apart as a Server target is. Docker targets
need the Containers module and an agent that knows drill sandboxes; older agents are refused.

**Minutes to Prepare** (5 to 240, default 30) is how long a drill waits for its server or sandbox; a drill that waits
longer stops, and what it asked for is removed. Starting a drill on, or saving a schedule for, a cloud or Docker target
needs a recent sign-in, as it makes a server or container. One drill runs on a target at a time, and a drill whose
server or sandbox is still being removed counts. Saving a target in a way that weakens it (another kind, the network
check off, an endpoint or port taken off, a higher cost cap) needs a recent sign-in; its endpoints and ports are shown to
administrators only.

> Unverified: ephemeral cloud servers and Docker sandboxes are built to Cloud's and Docker's documented interfaces and
> tested against stand-ins; they have not been run against a live provider account or Docker engine.

#### Cost caps

A cloud target pays for each drill's ephemeral server, so it needs a **Cost Cap per Drill** and a **Cost Cap per
Month** (calendar month, UTC), in the Cloud connection's currency. Caps are per target: two targets on one connection
each have their own; the month cap is at least the drill cap. Cost counts
every started hour at the server's hourly price (its monthly price divided by 730, rounded up), as providers bill.

- Before a drill starts, its estimate is the catalog price of the target's server type and location for every hour it may
  prepare, run and clean up (the target's minutes to prepare, the longest drill the Recovery settings allow, the hour
  cleanup may wait and 15 minutes to destroy the server). A drill is
  refused when the estimate passes the cap per drill, or what is left of the month's cap, or when the price is not known.
  The **Start Drill** preview shows the estimate and what drills on the target cost this month.
- While it prepares and runs, the drill records what its server cost so far, at the price Cloud reports for the server
  it made. When that reaches either cap the drill stops, and its cleanup destroys the server (which may add part of an
  hour). The drill's record shows what it cost; the target's row shows this month's total.
- Cloud's own rails (most servers, sizes and monthly cost per connection) still apply on top.

> Unverified: prices come from Cloud's stored catalog and the server Cloud reports; they are estimates, not the
> provider's bill, and have not been compared with a live account.

#### Network isolation

With **Check Network Isolation** on (the default for every target), each drill shows, before its first step, that the
Server it runs on cannot open a connection to production. That Server's agent tries a TCP connection to:

- each Server the plan names or runs its services on, at the address its agent last connected to Core from directly,
  on the target's **Ports on the Plan's Servers** (up to 16; by default 22, 80, 443, 3306, 5432, 6379 and 27017);
- the **Production Endpoints** listed on the target (up to 32 IP addresses with a port, for example `10.0.0.20:5432`),
  for dependencies that are not Servers, or Servers whose agents reach Core through a proxy.

The agent dials IP addresses only, sends nothing on a connection and closes it at once; it never tries loopback,
unspecified or multicast addresses, nor the drill's own Server's address, and tries at most 64 endpoints. If any
connection opens, the drill stops and names the endpoint; if none can be tried (no address is known, or the agent is too
old), the drill stops too, since isolation cannot be shown. The drill's record says what the check showed. The **Start
Drill** preview says how many endpoints will be tried, or that none is known. An administrator may turn the check off
for a target; drills there record and preview that it was not checked.

#### Production-only credentials

**Production-Only Credentials** on **Recovery Drills** (administrators, with a recent sign-in) marks credentials,
backup repositories, Proxmox integrations and Cloud connections that serve production only. A drill is refused, and one
under way stops, when a step names a production-only credential, restores from (or verifies) a backup policy that uses a
production-only repository, whose credentials a drill would hand to the drill target, verifies a Proxmox backup on a
production-only integration, or its target makes servers on a production-only Cloud connection. As each restore step
starts, the backup chosen for it is checked too: one in a production-only repository does not start, even when the
policy has since moved to other repositories. Changes are audited.

The list does not cover what a drill does not name: credentials a restored application reads from its own files,
secrets inside the backup itself, or production systems reached by name rather than by a listed credential. Network
isolation and the drill target's own checks are what keep those apart.

> Unverified: the network check runs through the agent against stand-ins in tests; it has not been run on a live
> network.

### What a drill does

- **Restore** steps run as Backups restore tests on the drill target: the backup is restored into a temporary directory
  there, verified and removed. Restores that would replace data in place are refused. Starting a drill with restore
  steps, or saving a schedule of one, needs a recent sign-in and the right to use each step's backup policy; the
  **Start Drill** preview says that the target receives the repositories' credentials and whether the policies'
  variables and check hooks run there. Before restoring, the agent checks the directory's file system has room for
  what the path restores, with a margin.
- **Check** steps check the drill target. A step's uptime monitor checks the address it is set to, so give the step a
  monitor that points at the drill target; it is shown as evidence and never counts as a restore test.
- **Approval** steps ask as in a run.
- **Verify** steps run their database probe in a restore test on the drill target, with the same rules as a drill
  restore (recent sign-in, the right to use the backup policy, a target that may receive the repositories'
  credentials). A **Proxmox Backup Restore** is the one drill step that works outside the drill target: only in the
  cluster's drill storage and drill guest ID range, which an administrator set apart, never starting the guest and
  removing it again; the drill must run as an administrator, and cleanup reports a temporary guest that was left.
- **Notify** steps are not sent; the run record says so.
- **Action**, **Procedure**, **Flow** and **Runbook** steps, and any step that changes or removes data, cannot be part of a
  drill: they act on what their own definitions name, which a drill cannot confine.

A drill needs no run Approval, Change Calendar check or typed confirmation, since it changes nothing outside its target.
It never holds back a live run and does not count towards **Most Active Runs**; one drill runs at a time per Server,
whichever target names it. Holders of `recovery.drill` complete the manual steps of their drills, and see drills but
not live runs.

### Cleanup

When a drill ends, however it ends (succeeded, failed, cancelled or stopped by **Longest Drill**), WeManageIt cleans up:
it stops the work of every attempt of each step (a retried step keeps the job of each earlier attempt) and checks again
on the next pass that a stopped job ended, then removes what the restore tests left. Removal never follows links and
stays on the file system of the test directory. The agent also removes restore test directories an earlier test left
(only its own, only real directories it owns) when it starts and before each test. Anything it cannot remove within an
hour is reported as a leftover on the drill and raises a `recovery_drill_failed` alert for the target. A cloud server
or Docker sandbox the drill made is removed then anyway (see [What drills run on](#what-drills-run-on)).

### Measured RTO and RPO

For each service a drill restores or checks, WeManageIt measures:

- **RTO**: from the start of the drill to the end of that service's last step;
- **RPO**: from the time of the oldest backup restored for it to the start of the drill.

Each result says how it was measured. A service counts only when all of its steps succeeded by their own work and a
restore test of it passed: a skipped step, a step someone marked as done, or a service verified only by a check that the
drill target's agent answers is shown as not counted, with the reason. A step that failed and then succeeded when
retried counts; the run shows who retried it apart from who did it. Counted results are compared with the service's objectives. A drill that does not succeed
raises `recovery_drill_failed` for its plan; the next one that succeeds resolves it.

### Scheduled drills

**Add Schedule** (`recovery.drill`) runs a plan's drill on a target every 1 to 366 days. A schedule runs as the person who
last saved it. Their account and `recovery.drill` right are checked again each time and at every step; if they lose
one of them, or the plan or target can no longer be used, the schedule pauses with the reason and a drill under way stops.
Saving the schedule again resumes it. A busy target delays the drill to the next time instead. Changing a schedule
needs sight of the plan it drills now as well as of the one it is changed to.

### Drill notifications

With **Send Drill Notifications** on, drills send their own events, never the live run ones: Recovery Drill Started,
Recovery Drill Needs Someone, Recovery Drill Step Waits, Recovery Drill Finished, Recovery Drill Failed, Recovery Drill
Leftovers and Recovery Drill Schedule Paused. Their titles and text say Drill. With the setting off, drills send none.

## Quarterly report

**Recovery → Recovery Reports** shows one quarter (in UTC) at a time; choose another under **Quarter**. It holds:

- **Summary**: drills that ended and how many succeeded, live runs, how many counted drill results met their RTO and RPO,
  the services drilled out of those with objectives, and runs whose record was changed.
- **Gaps**, worst first: a run whose record was changed in the database, a service whose longest recovery or largest data
  loss was over its objective, a drill that failed or was cancelled, a service with objectives that no counted drill
  measured, a drill result that did not count (and why), and a drilled service without objectives.
- **Trend**: drills, counted results, the share that met RTO and RPO, and the median recovery time and data loss, for
  the quarter and the three before it.
- **Services**: each drilled service's RTO and RPO, its longest recovery and largest data loss in the quarter, and whether
  they met the objectives.
- **Runs and Drills** that ended in the quarter, each marked when its record was changed, and **Related Evidence**: the
  documentation of the plans run, and the Compliance controls the report was recorded for (shown to people who may read
  Compliance).

**Download PDF** gives auditors the same report under the product's logo, with who generated it and when on every page; **Download CSV** gives
the services, gaps and trend as tables. Both are audited (`recovery.report.export`), and each person may download up
to 30 reports an hour. The report holds only what its reader may see, like every other Recovery page: someone who
holds only `recovery.drill` reads a report of drills, with live runs left out of every part of it. A quarter that has
not started has no report.

Lists are newest first. A report reads at most 500 runs and 20,000 drill results; past that it says **Truncated** on
the page, in the PDF, the CSV and the evidence, and counts the newest. A report is reused for 30 seconds per person and
quarter, so a change can take that long to show.

**Record as Evidence** saves a summary of the report, with a link to it, as the evidence of one Compliance control for
that quarter (see [Compliance](COMPLIANCE.md#evidence-from-other-modules)). The summary holds counts only, never a
service or plan name, because **everyone who may read Compliance reads its evidence**, whatever they may see in
Recovery; the link leads to the report, which shows each reader only their part. Compliance's rules apply: it needs an
operator or administrator by their own role, and it replaces evidence already recorded for that control and quarter.
Recovery marks the evidence it records, and finds it by that mark; evidence typed on the control later replaces it and
clears the mark. AI clients cannot record it. Editions without Compliance (WeRecoverIt) do not offer it.

From the command line, `wmi recovery report` prints the report and `wmi recovery report --format pdf --out FILE` saves
the PDF (see [CLI](CLI.md#recovery)). AI clients read it with the `wmi_recovery_report` tool (see [MCP](MCP.md)).

## Recovery in the Knowledge store

With the AI [Knowledge store](AI-ASSISTANT.md#knowledge-store) on, each published plan that is not archived is indexed as one item: its name and description, its stages with each step's title and type, its documentation titles, and, for the quarter of the plan's last finished run and the three before it, how many drills and live runs ended and how many succeeded, with how the last one ended (the figures the [quarterly report](#quarterly-report) counts for that plan). Cutover and maintenance steps come without their records, values or variables, as everywhere AI reads plans.

- A passage reaches a person only when they may read the plan (`GET /api/recovery/plans/{id}` as them) and the AI rules allow reading state at **Backup & Recovery → Recovery**.
- A plan published again, archived or with a new run changes its item, so its old passages are not used and the store indexes it again. A new calendar quarter alone changes nothing, so the store is not indexed again all at once.
- Search them with `sources=recovery` (`GET /api/ai/knowledge/search`); helpers that use the Knowledge store find them too.

## Rights and visibility

| Right | Gives |
| --- | --- |
| `recovery.view` | Recovery, Recovery Objectives, Recovery Plans and Recovery Reports, with dry runs, versions and YAML export |
| `recovery.manage` | The same, plus editing objectives, Evaluate Now, and building, importing, publishing and archiving plans |
| `recovery.run` | Starting runs of plans that refer only to what its holder may use, and pausing, resuming, cancelling, rolling back, skipping, retrying and deciding about their steps |
| `recovery.drill` | Starting drills of plans its holder may see and use, scheduling them, and working the steps of drills |
| `recovery.approve` | Approving the publish of a plan, the start of a run and a run's approval steps, where asked |

AI clients and the assistant never start, approve or decide runs or drills, and never answer their Approvals, whatever
rights their person holds; they may read them where the AI rules allow. Administrators have both and the settings. Every list, count, score and alert covers only the services the person may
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

A plan holds references, never rights. When a plan runs, each step is checked again as the person who started the run,
as it starts, and refused if they may not use what it refers to. Runs of a plan someone may not see are hidden from
them like the plan: not listed and answered as not found. A step's owner who holds only `recovery.view` may complete
their manual step and nothing else. Run records, step messages and evidence have values that look like secrets masked,
and links in them only open pages of WeManageIt.
Inside tenants, Recovery is closed for now.

### AI Clients and the Assistant

AI clients and the assistant never start, approve, decide, pause, cancel or roll back recovery runs or drills, and never change plans or objectives: those calls are refused through MCP whatever the person's rights. A run's approvals and decisions are always a person's.

They never read where production traffic is switched to. In a plan's draft, waiting version, published versions,
comparisons and YAML export, cutover and maintenance steps come without their records, on or off, and the values of
the variables those records use. In a run, those steps' messages, evidence and events read in neutral words, such as
"The step switched what it changes.", and their saved records are left out.

## API

`GET /api/recovery/overview`, `GET /api/recovery/services`, `PUT /api/recovery/objectives`,
`POST /api/recovery/evaluate`, `GET` and `PUT /api/recovery/settings`, `/api/recovery/plans` and its routes (create, import,
read, change, archive, restore, validate, suggestions, publish, withdraw, versions, diff, export, run-preview, runs),
`GET /api/recovery/catalog`, `GET /api/recovery/runs`, `GET /api/recovery/runs/{id}`, and
`POST /api/recovery/runs/{id}/` pause, resume, cancel and rollback, and `steps/{step}/` complete, skip, retry and
decide. Drills: `GET` and `POST /api/recovery/drill-targets`, `PUT /api/recovery/drill-targets/{id}`, `GET` and
`POST /api/recovery/drill-schedules`, `PUT /api/recovery/drill-schedules/{id}`, `GET /api/recovery/plans/{id}/drill-preview`,
`POST /api/recovery/plans/{id}/drills` and `GET /api/recovery/drill-results`; `GET /api/recovery/runs?kind=drill` lists drills.
Cutover and failback: `GET /api/recovery/cutover-providers`, `GET /api/recovery/cutover-providers/{id}/records`,
`POST /api/recovery/runs/{id}/steps/{step}/revert` and `POST /api/recovery/plans/{id}/failback`. Reports:
`GET /api/recovery/reports/quarter` (JSON, CSV or PDF) and `POST /api/recovery/reports/quarter/evidence`. See the
[API catalogue](API.md).
