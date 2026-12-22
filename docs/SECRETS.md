# Secrets

**Security & Access → Secrets** lists every password, key and token WeManageIt keeps or refers to, shows what uses
each one, and points out the ones that need attention. The inventory is for administrators; everybody else sees
[My Access](#ask-for-access) there. It never lists a value: the one place that shows one is
[Reveal](#reveal-a-secret), which needs a reason and is recorded.

Secrets Management is not another store. Values stay where they are: in
[Shared Configuration](SHARED-CONFIGURATION.md), in [Credentials](CREDENTIALS.md), in a
[secrets backend](AUTOMATION-RESOURCES.md#external-secret-backends), or in the part of WeManageIt that owns them. The page holds only metadata about them.

## The inventory

| Kept in | What is listed |
| --- | --- |
| Shared Configuration | Values marked as secret, and references into a backend |
| Credentials | Each Credential, and Credentials kept in a backend |
| Secrets backend | Every backend address something refers to |
| Access to WeManageIt | API keys, webhook tokens, agent keys, metrics tokens and sign-in providers |
| Connections | Registries, Git accounts, cloud accounts, AI providers, notification sources, backup repositories, plugins and private CAs |

For each secret the page shows its owner, purpose, sensitivity, when it was created, last changed, last used and
expires, and how many things use it. You write the owner, the purpose, the sensitivity and an expiry of your own under
**Edit Details**; the rest is read from where the secret is kept. A date WeManageIt does not know reads **Unknown**.

Core scans every 15 minutes, and at once with **Scan Now**. A secret that disappears from its source is kept as
**Deleted**, with its history; **Show Deleted** lists it.

### Create a secret

**Create Secret** saves a new secret in Shared Configuration. Core can generate the value (16 to 256 characters); a
generated value is never shown when it is made. Use the secret by name in a Stack, a container or automation as
described under [Shared Configuration](SHARED-CONFIGURATION.md).

### Owner and production

An owner is a person, a group, a project, a host group or a tenant, chosen under **Edit Details**, or plain text. A
**host group** is every Server with the same tag. The owner is told when the secret is revealed: the person, the
members of the group, the members of the group that owns the project, or the tenant's Owners. An owner given as text is
told when it is somebody's username. A host group has nobody to tell. Turn this off with **Tell the Owner About Each Reveal** under **Settings**.

**Used in Production** marks a secret for the [second administrator](#require-a-second-administrator).

## Who may use a secret

Administrators may use every secret. Anybody else who may save a Stack, a container or an event trigger on a Server
can name a secret in it only with access to that secret. **Give Access** on the secret's page gives a person or a group:

| Right | Allows |
| --- | --- |
| Use | Naming it as the input of a run |
| Bind | Naming it in a Stack, a container, an event trigger or infrastructure code, and using it |
| Reveal | Asking to see the value, see [below](#reveals-somebody-else-asks-for) |
| Manage | Changing its purpose, sensitivity and expiry. Not its owner or production mark, and nothing with the value |

**Use and bind never show the value.** Compose or the container gets it when it is deployed, and output hides it. A
person who may change what runs there can still make the workload pass its values on, so bind is trust in that person for
that place.

**Applies To** limits use and bind to one workspace, Server, host group, Stack or project, or allows them anywhere.
Reveal and manage are about the secret itself and always apply anywhere. Access can have an end date.

- A Stack and a container get only the secrets they name. Saving one that already names a secret works without access to
  it; naming another one does not.
- API keys, AI clients and delegated administrators count as the person they belong to: they need access as well.
- Ending access does not take a secret out of what was already deployed.
- The group Everyone cannot get reveal or manage.

### Ask for access

**My Access** lists what you may use. **Ask for Access** names a secret, the rights, where they apply, for how many
hours and why. An administrator answers under [Approvals](APPROVALS.md), never the person who asked. The access ends by
itself; the longest time is 720 hours unless an administrator changes it under **Settings**.

### Broader than needed

The scan reports a secret as **Broader Than Needed** when:

- a Stack is given it in a variable its Compose file never names;
- a workspace may use it and nothing there does;
- a group may use or bind it anywhere, without an end.

## What uses a secret

The **Usage Map** joins secrets to what uses them: Stacks, containers, Flows, Procedures and the Schedules that run
them, Actions, apps, event triggers, Credentials, remote connections, SSH servers, infrastructure code, Git
repositories and backup repositories. Filter it by Server to see every secret a Server holds a use of.

- **Needs a redeploy**: Stacks and containers get a copy when they are deployed, so a new value reaches them only at
  the next deployment.
- **Is read on the next run**: everything else reads the value each time it runs.

The map covers what WeManageIt manages. It cannot see a value someone copied by hand into a file or another system. The
containers of a Server that does not answer keep the uses the last scan found.

## Findings

| Finding | When |
| --- | --- |
| Expired, Expires Soon | The expiry has passed, or is within 30 days |
| Not Rotated | The value has not changed for 180 days. For a value whose age is unknown, days count from when the inventory first saw it |
| Unused | Nothing has used it for 90 days and nothing refers to it |
| Shared Too Widely | More than 10 things use it |
| Reused | Two secrets have the same value |
| Weak | The value is short, common or has little variety |
| Broader Than Needed | More may use it than does, see [above](#broader-than-needed) |

The limits are under **Settings**. Core finds reused values by comparing keyed fingerprints, which no page, API answer
or log contains. Weak and reused are judged for Shared Configuration and Credentials.

Three [alerts](ALERTS.md) follow from them, sent by your routing rules: **Secret expired or expiring** (one per
secret), **Secrets not rotated** and **Secrets unused** (one for all). They name secrets, never values.

## Reveal a secret

**Reveal** shows the value of a secret kept in Shared Configuration. It needs:

1. an administrator in their own right, signed in through a browser. API keys, AI clients and delegated administrators
   cannot reveal;
2. a sign-in within the last few minutes; WeManageIt asks for it when it is older;
3. a written reason.

An administrator can also allow [others to ask](#reveals-somebody-else-asks-for).

The reveal is recorded in the [audit trail](AUDIT.md) with the reason, before the value is read. The value disappears
from the page after 30 seconds. An administrator can reveal at most ten secrets a minute.

### Require a second administrator

**Require a Second Administrator** under **Settings** has three choices: never (the default), for production secrets, or
for every secret. Where it applies, **Reveal** first asks for approval. Another
administrator answers under [Approvals](APPROVALS.md); the person who asked cannot. Once it is approved, the person who
asked opens the value from the secret's page, once, within 15 minutes.

The rotations of those secrets wait for another administrator too, because a rotation signs in with the value where its
policy says. The person who starts a rotation, or who saved the policy of a scheduled one, cannot approve it. The
approval names the host, account or Credential the rotation uses: check it before you approve.

The setting limits administrators, so one alone cannot loosen it. Turning it off, narrowing it to production secrets,
allowing break-glass next to it, or turning off **Rotations Someone Starts Need a Second Administrator**, needs a recent sign-in, a reason and the approval of another administrator within
24 hours. It stays on until then; other settings you changed are saved at once. Taking the **Used in Production** mark
off a secret needs the same.

With only one active administrator nobody can approve, so nobody can reveal a secret while it is on. That administrator
can turn it off with a recent sign-in and a reason. This is recorded in the audit trail as `secret.settings.unapproved`,
and every administrator gets a notification, also one whose account is disabled at that time.

### Break-glass

With **Allow Break-Glass** on, an administrator can choose **Break Glass** on a secret that needs a second
administrator, and see the value at once. It is off by default. It still needs an administrator in their own right, a
recent sign-in and a reason. Each use:

- is recorded as `secret.break_glass`, apart from other reveals;
- opens a critical [alert](ALERTS.md), **Secret revealed with break-glass**, for a day;
- sends a notification to every administrator and to the owner.

Rotate the secret afterwards.

### Reveals somebody else asks for

With **People With the Reveal Right May Ask for a Value** on, a person with the reveal right on a secret can ask for
its value under **My Access**. It is off by default. An administrator approves each one, whatever the second
administrator setting says, and the person opens the value once. The same rules hold: a browser, a recent sign-in, a
reason, and a record.

## Rotate a secret

Rotating replaces a secret's value with a new one, everywhere it is used, without anybody seeing it. It works for
secrets kept in Shared Configuration. Open the secret and choose **Set Up Rotation**, then **Rotate Now**.

### How it is rotated

| Rotator | What it does | Old and new both work during the grace period |
| --- | --- | --- |
| Generated Value | Makes a random value that only the things using it have to agree on, such as a signing key | No |
| Supplied Value | You change the value at its source and give the new one here | No |
| PostgreSQL Password | Changes a role's password through a second account, named as a Credential in the default workspace. The server only receives a verifier, so the password is never in its log. Needs verified TLS and SCRAM, see below | No |
| SSH Key | Makes a new Ed25519 key, adds it to the account's `authorized_keys` and removes the old one at the end. Options in front of the old key, such as `from=` or `restrict`, are kept for the new one. Needs the host key's fingerprint | Yes |

To check a PostgreSQL password, Core signs in as the role. So that the password cannot reach another server:

- set **TLS** to `verify-full` in the admin Credential. The server needs a certificate for its host name from an
  authority that Core's operating system trusts;
- let the role sign in with `scram-sha-256` in `pg_hba.conf`. Core refuses a server that asks for the password itself or
  its MD5 hash, or that asks for nothing.

Without both, the rotation fails before anything is changed.

An SSH key can only be rotated when the account's `~/.ssh/authorized_keys` has a line with the current key.

When a value is a connection string such as `postgres://app:...@db.example.com/shop`, only the password in it is
replaced. PostgreSQL keeps one password per role, so what signs in between the change and its own deployment fails until
it is deployed.

### What happens

1. Core scans again for what uses the secret, and checks that the current value works. Nothing has changed yet.
2. It creates the new value, sets it at its source and verifies it.
3. It saves it in Shared Configuration.
4. It deploys the Stacks and containers that hold a copy again, a few at a time, and waits until each runs and is
   healthy. What is stopped stays stopped and gets the new value when you start it by a deployment.
5. It verifies again. After the grace period it revokes the old value.

**If any step fails, everything goes back**: the source, Shared Configuration and whatever was already deployed get the
old value again. **Rotate Now** lists the steps before anything starts, and the history keeps each step with its outcome,
never a value.

### The policy

| Setting | Meaning |
| --- | --- |
| Rotate on a Schedule | Every so many days |
| Rotate When the Owner Leaves | When the account whose username is the secret's owner is disabled or deleted |
| Wait for Approval | On by default: a rotation nobody started waits for an administrator under [Approvals](APPROVALS.md). Turning it off needs a recent sign-in; rotations then run as the administrator who saved the policy |
| Grace Period | How long the old value is kept, up to 7 days. Within it you can roll back |
| Deploy at a Time, Pause Between | How many Stacks and containers are deployed together, and the wait before the next ones |

Starting a rotation by hand needs an administrator in their own right, a recent sign-in and a reason. Under
**Settings**, **Rotations Someone Starts Need a Second Administrator** makes those wait for another administrator too;
[Require a Second Administrator](#require-a-second-administrator) does so for every rotation.
A freeze window of the [Change Calendar](CHANGE-CALENDAR.md) that covers one of the Servers holds rotations; a scheduled one is
tried again every hour. Being an administrator does not lift a freeze: it takes an override with a reason or an approved
change request, and each is recorded in the calendar like for any other change.

### After an incident

**Rotations → Rotate After an Incident** asks for a Server and lists every secret something on it uses: the ones it can
rotate, which are those with a policy, and the ones left for you to change where they are kept. Nothing starts until you
give a reason and confirm.

### When a rotation is stuck

A rotation is stuck when it changed something and could then neither finish nor go back, or when Core stopped in the
middle of one. A critical alert says so, the secret cannot be rotated or deleted, and Core keeps both values, encrypted,
until you decide. Open the secret, choose **Decide** on the rotation and look at the last step:

1. **The old value could not be restored at its source.** Make the source reachable again, for example start the
   database or repair the admin Credential. Then choose **Roll Back**.
2. **A consumer could not be deployed with the old value.** Repair that Stack or container, then choose **Roll Back**
   again. It deploys every consumer again.
3. **The old value could not be revoked.** The new one is in use everywhere. Repair the source and choose **Revoke Old
   Value**.
4. **Someone else changed the value in the meantime.** Decide which value is right, put it in place at the source and in
   Shared Configuration yourself, and choose **Close Without Changes**.
5. **It was interrupted.** Choose **Roll Back** when in doubt: it is safe to repeat.

**Close Without Changes** forgets both kept values and touches nothing else.

Core repeats the alert every day. After 14 days without a decision it destroys both kept values, so that a replaced
secret does not stay readable for ever; the value in Shared Configuration is not touched. Then only **Close Without
Changes** is left: check first that the value in Shared Configuration works at its source, and set a new password there
if it does not. Change the number of days (1 to 90) under **Settings**, **Keep a Stuck Rotation's Values For**.

## Delete a secret

**Delete Secret** scans again and lists what still uses it. When nothing does, type its name, give a reason and it is
deleted. While something uses it, the delete waits for another administrator's approval, because those things fail at
their next deployment or run. Shared Configuration refuses to delete a value that is in use too.

Secrets kept elsewhere are deleted where they are kept.

## Permissions and audit

| Action | Who | Audit entry |
| --- | --- | --- |
| Read the inventory and the usage map | Administrators | |
| Edit details, scan, create | Administrators in their own right | `secret.update`, `secret.scan`, `secret.create` |
| Change settings | The same | `secret.settings` |
| Give access, end access | The same | `secret.access.grant`, `secret.access.revoke` |
| Ask for access | Everybody, for themselves | `secret.access.request` |
| Change purpose, sensitivity and expiry | People with the manage right too | `secret.update` |
| Take the production mark off | Administrators in their own right; with a second administrator required, a reason and another administrator's approval | `secret.production.request`, `secret.production`, `secret.production.unapproved` |
| Loosen the second administrator | Administrators in their own right, with a recent sign-in, a reason and another administrator's approval | `secret.settings.request`, `secret.settings`, `secret.settings.unapproved` |
| Reveal | The same, with a recent sign-in and a reason. People with the reveal right may ask, when it is allowed | `secret.reveal`, `secret.reveal.request` |
| Break-glass | Administrators in their own right, with a recent sign-in and a reason, when it is allowed | `secret.break_glass` |
| Change a rotation policy | The same | `secret.rotation.policy` |
| Rotate, settle a rotation | The same, with a recent sign-in and a reason | `secret.rotate`, `secret.rotate.request`, `secret.rotate.rollback`, `.revoke`, `.close` |
| Delete | The same, with a recent sign-in and a reason | `secret.delete`, `secret.delete.request`, `secret.delete.forced` |

The page covers the platform's own secrets. A tenant's data is not in it: tenants keep their own secrets on their own [Secrets](TENANTS.md#secrets) tab.

## In the API

`GET /api/secrets`, `/api/secrets/usages`, `/api/secrets/{id}`, `/api/secrets/{id}/impact`, `/api/secrets/{id}/rotation` `/api/secret-access` and `/api/secret-rotations` answer with metadata only. `wmi secrets` prints the same on the [command line](CLI.md).
See the [API reference](API.md). The desktop client does not have this page yet; use the web interface.
