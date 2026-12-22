# Secrets

**Security & Access → Secrets** lists every password, key and token WeManageIt keeps or refers to, shows what uses
each one, and points out the ones that need attention. It is for administrators. It never lists a value: the one place
that shows one is [Reveal](#reveal-a-secret), which needs a reason and is recorded.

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

The reveal is recorded in the [audit trail](AUDIT.md) with the reason, before the value is read. The value disappears
from the page after 30 seconds. An administrator can reveal at most ten secrets a minute.

### Require a second administrator

With **Require a Second Administrator** on (under **Settings**), **Reveal** first asks for approval. Another
administrator answers under [Approvals](APPROVALS.md); the person who asked cannot. Once it is approved, the person who
asked opens the value from the secret's page, once, within 15 minutes. Turning the setting off needs a recent sign-in.

With only one administrator in WeManageIt nobody can approve, so nobody can reveal a secret while it is on.

## Delete a secret

**Delete Secret** scans again and lists what still uses it. When nothing does, type its name, give a reason and it is
deleted. While something uses it, the delete waits for another administrator's approval, because those things fail at
their next deployment or run. Shared Configuration refuses to delete a value that is in use too.

Secrets kept elsewhere are deleted where they are kept.

## Permissions and audit

| Action | Who | Audit entry |
| --- | --- | --- |
| Read the inventory and the usage map | Administrators | |
| Edit details, scan | Administrators | `secret.update`, `secret.scan` |
| Create, change settings | Administrators in their own right | `secret.create`, `secret.settings` |
| Reveal | The same, with a recent sign-in and a reason | `secret.reveal`, `secret.reveal.request` |
| Delete | The same, with a recent sign-in and a reason | `secret.delete`, `secret.delete.request`, `secret.delete.forced` |

The page covers the platform's own secrets. A [tenant's](TENANTS.md) data is not in it.

## In the API

`GET /api/secrets`, `/api/secrets/usages`, `/api/secrets/{id}` and `/api/secrets/{id}/impact` answer with metadata only.
See the [API reference](API.md). The desktop client does not have this page yet; use the web interface.
