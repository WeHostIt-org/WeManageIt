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

With a default OpenBao or HashiCorp Vault backend, **Keep It In** offers that backend next to Core; see
[where a secret is kept](#where-a-secret-is-kept).

### Owner and production

An owner is a person, a group, a project, a host group or a tenant, chosen under **Edit Details**, or plain text. A
**host group** is every Server with the same tag. The owner is told when the secret is revealed: the person, the
members of the group, the members of the group that owns the project, or the tenant's Owners. An owner given as text is
told when it is somebody's username. A host group has nobody to tell. Turn this off with **Tell the Owner About Each Reveal** under **Settings**.

**Used in Production** marks a secret for the [second administrator](#require-a-second-administrator).

## Who may use a secret

Administrators may use every secret. Anybody else who may save a Stack, a container or an event trigger on a Server
can name a secret in it only with access to that secret. An administrator can lift that for binding under **Settings →
Operators Need a Grant to Bind a Secret** (on by default). **Give Access** on the secret's page gives a person or a group:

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

A host group is a server tag. Every tag counts unless **Host Groups Are Tags That Begin With**, under **Secrets → Settings**, names a
beginning, such as `group-`. Access for a tag that is no host group any more stops working at once.

A Server or Stack that joins the host group or project **after** the access was given waits: the access does not count
there until an administrator chooses **Approve** next to it, with a recent sign-in and a reason. When the secret needs a
second administrator, so does this. One that leaves and comes back waits again.

- A Stack and a container get only the secrets they name. Saving one that already names a secret works without access to
  it; naming another one does not.
- API keys, AI clients and delegated administrators count as the person they belong to: they need access as well.
- An administrator of a [tenant](TENANCY.md) has no part in this: secrets, config files and secrets backends are the platform's.
- Ending access does not take a secret out of what was already deployed.
- The group Everyone cannot get reveal or manage.

### Ask for access

**My Access** lists what you may use. **Ask for Access** names a secret, the rights, where they apply, for how many
hours and why. An administrator answers under [Approvals](APPROVALS.md), never the person who asked. The access ends by
itself; the longest time is 720 hours unless an administrator changes it under **Settings**.

You are not told whether there is a secret of the name you typed: a wrong name waits for a day like one nobody answers.
Check the spelling when that happens. Guests and service accounts cannot ask, and a person can have 10 requests waiting.

### Broader than needed

The scan reports a secret as **Broader Than Needed** when:

- a Stack is given it in a variable its Compose file never names;
- a workspace may use it and nothing there does;
- a group may use or bind it anywhere, without an end.

## What uses a secret

The **Usage Map** joins secrets to what uses them: Stacks, containers, Flows, Procedures and the Schedules that run
them, Actions, apps, event triggers, Credentials, remote connections, SSH servers, plugin settings, infrastructure
code, Git repositories, the files in them and backup repositories. Filter it by Server to see every secret a Server
holds a use of.

- **Needs a redeploy**: Stacks and containers get a copy when they are deployed, so a new value reaches them only at
  the next deployment.
- **Is read on the next run**: everything else reads the value each time it runs.

**Containers.** WeManageIt records in its database which shared values it made each container with. The container also has
a label that says so, but that is for people: an image can carry the label, and so can a container somebody made on the
Server. A container that has only the label shows **Not confirmed** in the map and gets no value. Choose **Edit** on it,
check the names under **Shared Values** and save to confirm them. Until then it cannot be updated automatically, and a
rotation leaves it as it is and says so. When WeManageIt is updated to the version that keeps this record, it confirms
the containers its own executions show somebody asked for; the others wait for you. A container deployed from Git is
confirmed when its declaration changes and is synced.

The map covers what WeManageIt manages. It cannot see a value someone copied by hand into a file or another system. The
containers of a Server that does not answer keep the uses the last scan found.

A file in a Git repository counts when it names a secret as `$var:NAME`, `${secret:NAME}`, `$res:NAME` or a backend
address. Repositories are read by the search under [Exposed Values](#exposed-values), not by the scan, so the map shows
them as of the last search. After you remove a name from a file, search again.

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
or log contains. Weak and reused are judged for Shared Configuration and Credentials. That two values are equal says
something about both, so the finding is shown only to an administrator who could reveal both without a second one. Nobody
else sees that there is one.

Three [alerts](ALERTS.md) follow from them, sent by your routing rules: **Secret expired or expiring** (one per
secret), **Secrets not rotated** and **Secrets unused** (one for all). They name secrets, never values.

## Exposed values

**Exposure** lists places where a secret's value was found although it does not belong there: in Git repositories, in a
Stack's own Compose text and environment files, and in containers' environment and small mounted files. It names the
place, the variable or file and the line, never the value. Remove it there, then
[rotate the secret](#rotate-a-secret): what was once in a repository stays in its history.

Containers that get a secret as an environment variable on purpose are listed apart, because everybody who may inspect
the container can read it. [Bound values as files](STACKS.md#bound-values-as-files) and
[config files](CONFIG-FILES.md) keep a value out of the environment.

Core searches every 24 hours; **Search Now** does it at once. Change the hours under **Settings**, or set 0 to never
search. Very short and very common values are not searched for. Places Core could not read are named.

You see the variable, the line and the exact time only for secrets that you could [reveal](#reveal-a-secret) alone. For the
others (where a second administrator is required, and the secrets kept elsewhere) Exposure names the place and the day,
because two secrets on the same line would have the same value. Variables bound on purpose are always named.

This search looks
at the current files of a repository ([new commits](#secrets-in-commits) have a scan of their own), and at running and stopped containers of the platform's own Servers,
not of tenants.

### Secrets in commits

The search above knows only the values in the inventory. The scan of commits finds others: it reads the lines that each new
commit adds to the platform's Git repositories, and reports what looks like a private key, an access key, a token, a
password, a connection string or a random string. It is off until you turn on **Scan New Commits for Secrets** under
**Settings**, because it fetches every repository regularly.

- **When.** Right after a push that a [webhook](GIT.md) announces, for repositories and for Stacks from Git, and otherwise
  every 15 minutes. **Scan Now** does it at once.
- **What.** The branch the repository is set to. The first scan reads the last 200 commits, and the files as they were
  before those. Later scans read only what is new. A push with more commits than that, or with very large changes, is read in
  part, and the list of repositories says so. Other branches, binary files and Git LFS files are not read.
- **What it shows.** Under **Exposure**, the kind, the repository, the path, the line and the commit. Core never stores,
  shows or logs the value: it keeps a keyed fingerprint, so the same value in the same file is reported once.
- **What to do.** [Rotate](#rotate-a-secret) the secret. Deleting the line is not enough, because the value stays in the
  history. Then **Mark** the finding as **Rotated**, **Not a Secret**, or **Accepted** with a note. It stays marked when the
  repository is read again.

An [alert](ALERTS.md) for each repository stays open while a finding is open. Lock files, certificates, public keys,
checksums and encrypted values are not reported. If it still reports too much, add paths to **Paths to Leave Out**, turn off
**Report Random-Looking Strings**, or **Leave Out** a repository. A scan by pattern misses some secrets, so do not take an
empty list as proof.

### Secrets in logs

Turn on **Look for Secrets From the Inventory** under [Secret Scanning](SECRET-SCANNING.md#secrets-from-the-inventory), and
Core also looks for these values in new lines of Observe's logs. **Exposure** then lists the secret, the Server and the
container or service, for 30 days after it was last seen. Set the days under **Settings**. The entry goes away earlier when
you rotate the secret.

When you save a Docs page or a Work issue that seems to have a secret in it, the page warns and names the line before it
is saved. You can save it anyway.

## Reveal a secret

**Reveal** shows the value of a secret kept in Shared Configuration. It needs:

1. an administrator in their own right, signed in through a browser. API keys, AI clients and delegated administrators
   cannot reveal;
2. a sign-in within the last few minutes; WeManageIt asks for it when it is older;
3. a written reason.

An administrator can also allow [others to ask](#reveals-somebody-else-asks-for).

The reveal is recorded in the [audit trail](AUDIT.md) with the reason, before the value is read. The value disappears
from the page after 30 seconds. If you copied it with **Copy Value**, the clipboard is cleared then too, as soon as you are
back on the page and unless you copied something else since. An administrator can reveal at most ten secrets a minute.

### Require a second administrator

**Require a Second Administrator** under **Settings** has three choices: never (the default), for production secrets, or
for every secret. Where it applies, **Reveal** first asks for approval. Another
administrator answers under [Approvals](APPROVALS.md); the person who asked cannot. Once it is approved, the person who
asked opens the value from the secret's page, once, within 15 minutes.

The approval is for the value the secret had when you asked. If it changed since, ask again.

The rotations of those secrets wait for another administrator too, because a rotation signs in with the value where its
policy says. The person who starts a rotation, or who saved the policy of a scheduled one, cannot approve it. The
approval names the host, account or Credential the rotation uses: check it before you approve.

The same goes for every place that would show the value to whoever may open it: binding such a secret to a Stack or a
container, moving a Stack with its secrets to another Server, and naming it in [config files](CONFIG-FILES.md) or
assigning those. The save is refused and another administrator is asked. The approval covers these secrets at
this place, for exactly what you wanted to save, and one save: save the same again within 15 minutes.

**Stacks.** What a Stack runs decides where the values go: another image or command could send them on. So the approval of
a Stack is kept with it and holds for exactly that content. When the content changes, nothing is deployed until another
administrator has agreed again, whoever or whatever changed it: a person, a Resource Sync, a Fleet, a refresh from a
repository, a move to another repository or a conversion to a Git Stack. A Stack can always be stopped and taken down.
Secrets that need no second administrator are checked for the place only, as before.

- **Git Stacks**: the approval is for the repository and the branch, not for one commit. Whoever may write to that branch
  decides what gets the values, now and later, and so counts as somebody who has them. The approval says so. Protect the
  branch.
- **Files on the Server**: WeManageIt does not see when they change. Whoever may change them counts the same way.
- **Pinned commits**: a Git Stack pinned to a commit is agreed to for that commit, and asked about again only when the pin
  changes. Deploying, or a new commit on the branch, does not ask again.
- **Rotations** check first that every Stack to deploy again is agreed to. If one is not, the rotation ends before
  anything has changed.
- **After an update** to the version that keeps these approvals, a Stack that has such a secret already waits once, at
  its next deployment. Deploy those Stacks yourself once, before the next scheduled rotation. WeManageIt does not know
  who last changed such a Stack, and the approval says so.

What runs code or sends a value on could give it to whoever wrote the code. So another administrator also agrees to each
consumer before it gets such a secret. The run fails and says so, and the administrator is asked in the name of the
person it runs for. Approve it, then run it again. Whoever wrote or last changed what runs does not count as the other
administrator, and neither does the person who gave the runner their access. An approval that was rejected is not asked
again for a day.

The approval is for one secret, one consumer and what decides where the value goes. It holds until that changes. The
approved uses are listed under **Access → Approved Uses**, where an administrator can revoke one: the next run then asks
again. The files in memory of a Stack are removed from its Server when its approval is revoked.

| Consumer | When it is checked | Asked again when this changes |
| --- | --- | --- |
| Stack | On saving and at each deployment | Its Compose files, env file, commands and other settings, the secrets it names, or its Server. For a Git Stack also the repository and the branch, but not each commit |
| Container, move to another Server | On saving | Its image, command or any other setting, the secrets it names, or the place |
| Config files and their assignment | On saving | The secrets they name, or the place |
| [Workspace](WORKSPACES.md) value list | On saving, for each value you add | The list, when a value is added |
| Action or script: variables, secret inputs, connection resources, also those its code reads while it runs | At each run, also of a draft | Code, settings, shared modules, dependencies; for an Action with secret inputs also its arguments |
| Step of a Flow | At each run | The step or the Flow |
| Flow: Credentials and connection resources of its nodes | At each run, also of a draft | The Flow, its sub-Flows, their steps, or the Credential's own settings, such as its address |
| Infrastructure plan and apply: variables that refer to a secret, the environment's Credential | At each run | The commit, folder, image, runner, network or variables |
| GitOps source: secrets its deployments and Stacks name | At each sync that applies them | What the repository says about that deployment or Stack |
| Plugin connection | At each call | The plugin's version or code, or the connection's settings |
| Credential or connection resource used by Core itself, such as for an AI provider or a file connection | When it is opened | The settings of the Credential, such as its address |
| Event trigger | When it connects | Its source's settings |
| [Journey](JOURNEYS.md) monitor that uses a Credential | At each run, separately for Core and for each agent that runs it | Its steps, hosts, proxy or browser runner |
| Backup repository | At each backup, restore and test | Its address and settings |
| CrowdSec notification | On planning and on applying it | The notification, or the Server |
| Private package registry, dependency cache in a bucket | When dependencies are installed | The registry's address, or the bucket's settings |
| [App](APPS.md) table | When the app uses the table. It is asked for in the name of whoever deployed the app | The table, its database kind, operations and columns, the name of its connection, or who may open the app |
| [Rotation](#rotate-a-secret), export, move to a backend | Before each one starts | Every time |

Anything else in WeManageIt that asks for such a secret without saying what for is refused.

A secret that Core reads from another backend by its path cannot be told from a production secret, so it counts as one.

**A super administrator is trusted.** The second administrator guards against one administrator acting alone, not against
a super administrator. Only a super administrator can make somebody an administrator, change another administrator or
disable one, and WeManageIt does not check those steps against this rule. So a super administrator can get around it: by
making a second administrator account and approving with it, by resetting another administrator's sign-in, or by disabling
the other administrators. Give that right to few people. New accounts and role changes are in the [audit trail](AUDIT.md).

When you turn the setting on, what runs by itself stops at such a secret until somebody has run it once and another
administrator has agreed.

**Output.** The values a run was given are masked in its output, in the run data of a Flow and in the output of a plan,
also when they are escaped for JSON or a URL or encoded in base64. The result of a run that was given a secret that needs
a second administrator is masked too, so a later step gets the masked text. Code can still disguise a value: read it
before you approve.

The setting limits administrators, so one alone cannot loosen it. Turning it off, narrowing it to production secrets,
allowing break-glass next to it, turning off **Rotations Someone Starts Need a Second Administrator**, or turning on
**People with the Reveal Right May Ask for a Value** or **Let AI Clients Read Config Files**, needs a recent sign-in, a reason and the approval of another
administrator within 24 hours. It stays on until then; other settings you changed are saved at once. Taking the **Used in Production** mark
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

With **People with the Reveal Right May Ask for a Value** on, a person with the reveal right on a secret can ask for
its value under **My Access**. It is off by default. An administrator approves each one, whatever the second
administrator setting says, and the person opens the value once. The same rules hold: a browser, a recent sign-in, a
reason, and a record.

Where the secret needs a second administrator, whoever gave the person their right does not count as one: they could be
the same person. That is who gave or approved the access, and who put the person in the group that has it, or who approved a Server for it later. Another
administrator approves.

## Where a secret is kept

A Shared Configuration secret is kept in Core, encrypted, or in a
[backend](AUTOMATION-RESOURCES.md#external-secret-backends): the default OpenBao or HashiCorp Vault one, an Azure Key Vault,
or AWS Secrets Manager. Core then holds only a reference to it, and the backend is the store of record. You choose this for
each secret. Its name, owner, uses and access stay the same.

| Action | What it does |
| --- | --- |
| **Create Secret** with the backend under **Keep It In** | Writes a new key at the [path you give](#paths-in-each-backend). It never replaces one that exists |
| **Set a New Value** | Writes a new version, given or generated. The other keys at the path stay. Only for values [Core may change](#values-core-did-not-create) |
| **Let Core Change It** | Lets Core change and delete a [value it did not create](#values-core-did-not-create) |
| **Move to Backend** | Writes the value to a new key, reads it back, and only then replaces the value in Core by the reference |
| **Move to Core** | Reads the value back into Core. The copy in the backend stays |
| **Delete Secret** with **Also Delete the Value in the Backend** | Deletes the key there too, unless another secret reads the same key. Only for values Core may change |

Each needs an administrator in their own right, a recent sign-in and, except for creating, a reason. **Move to
Backend shows the value to whoever may read that path in the backend**, so it follows the rules of a
[reveal](#reveal-a-secret): where a second administrator is required, one has to approve it, and the owner is told. The
approval names the backend, its address (and the account, for AWS) and the path. If the backend changed since, nothing is
sent. Creating a secret in
the backend, or giving one there a new value, needs no approval, because Core never kept that value. **Settings → New
Values in a Backend Need a Second Administrator** (off by default) changes that: the request names the secret and the
path, Core keeps no value while it waits, and you give the value again once it is approved.

Core sends a value only over https with a certificate it can verify. An OpenBao or Vault backend with an `http` address can
still be read, as before, but not written to. Azure Key Vault and AWS Secrets Manager are neither read nor written over
`http`: such an address cannot be saved, and a backend that an earlier version saved with one shows **Refused** until you
change it. **Reveal** works for values in Core; look at a value in the backend there. A deleted value
stays recoverable in the backend for as long as its KV version 2 mount keeps old versions, for the vault's retention period
in Azure, and for 30 days in AWS. Until then Azure and AWS do not let the name be used again.

### Values Core did not create

A reference that somebody typed can name anything the backend's account can reach. So Core only reads such a value: **Set a
New Value** and **Also Delete the Value in the Backend** are for values that Core created there itself. To manage another
one here, choose **Let Core Change It**. It needs an administrator in their own right, a recent sign-in, a reason and
[another administrator's](#require-a-second-administrator) approval, whatever the settings say. If there is no other
administrator, it goes ahead and is recorded. Once it is approved, choose it again.

The permission is for that reference and that backend's address. It ends when either changes, and when the secret is
deleted.

Versions before this one did not note who created a value. The update marks those that Core's records show it created or
moved there: the last entry in the audit trail for the secret is that change, its reference is still the same, and so is
the backend's address. For a secret that was created in a backend, no backend may have been saved, removed or reinstalled since
either. All others need **Let Core Change It** once, also those whose entries are no longer kept.

### Paths in each backend

| Backend | Path | Reference |
| --- | --- | --- |
| OpenBao, HashiCorp Vault | `mount/path#key` | `bao://secret/shop/api#token` |
| Azure Key Vault | The name: letters, digits and dashes | `azurekv://main/shop-api-token` |
| AWS Secrets Manager | The name, optionally with `#field` for one field of a JSON secret | `awssm://main/shop/api#token` |

The word after `azurekv://` and `awssm://` is the backend's name in WeManageIt. The references work wherever `bao://` ones do.
A backend that a secret is kept in cannot be renamed or removed.

- **Azure Key Vault** makes a new version for each value, and keeps the content type and the tags. The secret of a certificate
  is not changed. A new value has no expiry and no start date, even if the one before had. Key Vault cannot check that nobody
  else wrote at the same moment, but every version stays in its history. So Core lists a secret's versions before it creates
  one and again after. If somebody else created the same name at that moment, Core makes their value current again, with its
  dates, and disables its own. Without the **List** permission on secrets it could not tell, so it creates nothing.
- **AWS Secrets Manager** gets a new version, which becomes the current one only if nobody changed the secret since Core read
  it. Other fields of a JSON secret stay. Binary secrets are not supported.

When Core cannot finish what it began, it deletes the copy it just wrote, but only while that is still the current version.
If somebody changed it since, Core leaves it and says where it is.

Only one request at a time creates a secret at the same place in a backend, over all Cores. Others wait for up to 30 seconds.
One person can have four such requests at a time on each Core.
For whoever writes there without Core, the message says what is there now:

- Somebody else wrote at the same moment, and Core's value could be read in their secret, or still can. Rotate that value
  where it is in use, or choose another one.
- Core's value is still the current one in their secret, because it could not be put right. Do that there first.
- The backend did not answer, or not clearly. Core looks whether the value arrived and deletes it again. If it cannot, it
  names the place where a copy may be left, which nothing in Core refers to.

## Secrets backends

Under **Integrations → Shared Configuration → Secret Backends** the list shows for each backend what Core can do with it
and how it is:

| Backend | Read | Write | Rotate | Database accounts | Transit |
| --- | --- | --- | --- | --- | --- |
| OpenBao | Yes | Yes | Yes | Yes | Yes |
| HashiCorp Vault | Yes | Yes | Yes | Yes | Yes |
| Azure Key Vault | Yes | Yes | Yes | No | No |
| AWS Secrets Manager | Yes | Yes | Yes | No | No |

What Core can do still depends on what its account is allowed there. In Azure, give the app the role **Key Vault Secrets
Officer** on the vault, or **Key Vault Secrets User** to only read. With access policies it needs Get, List, Set and Delete on
secrets. In AWS, allow `secretsmanager:GetSecretValue`, and to write
also `CreateSecret`, `PutSecretValue`, `UpdateSecretVersionStage` and `DeleteSecret`, on the names Core may use. For OpenBao and
Vault it is the policy of the token or AppRole:

```hcl
path "secret/data/*"      { capabilities = ["create", "read", "update", "delete"] }
path "secret/metadata/*"  { capabilities = ["list", "read"] }
path "database/creds/app" { capabilities = ["read"] }
path "sys/leases/renew"   { capabilities = ["update"] }
path "sys/leases/revoke"  { capabilities = ["update"] }
path "auth/token/create"  { capabilities = ["update"] }
path "transit/encrypt/wemanageit"     { capabilities = ["update"] }
path "transit/decrypt/wemanageit"     { capabilities = ["update"] }
path "transit/rewrap/wemanageit"      { capabilities = ["update"] }
path "transit/keys/wemanageit/rotate" { capabilities = ["update"] }
```

The [OpenBao add-on](ADDONS.md#openbao) sets up the first two lines. One that was initialised by an earlier version may only create and
read: add `update` and `delete` to its `wmi-core` policy yourself. For database accounts and transit, enable those
engines in OpenBao and add their lines.

Core connects to OpenBao and Vault directly, with one exception: if Core has an outgoing proxy (`HTTPS_PROXY` or `HTTP_PROXY`),
reading a [`$secret:` reference](AUTOMATION-RESOURCES.md#external-secret-backends) goes through it. List the backend's host in
`NO_PROXY`, or give the backend its CA certificate: Core then goes there directly and trusts only that CA. Over `https` a
proxy sees only the host name, unless Core's system trusts a certificate the proxy made. Over `http` it can read Core's
token and every value, so use `https`.

### Health

Core checks every backend each 5 minutes, and at once with **Check Now**. It reports whether a backend answers, is sealed
and accepts Core's sign-in, and when Core's own token there ends. A token that can be renewed is renewed when half its life is over.

The **Secrets backend needs attention** [alert](ALERTS.md) opens when a backend is sealed, refuses Core, or does not answer twice in a
row, and 7 days before a token ends. It closes by itself. Change the interval and the days under **Secrets → Settings**.
To see whether a sign-in works, Core has to send it, so for an `http` address it does not check that part.

### Database accounts for a run

A PostgreSQL, MySQL or SQL Server resource can do without a stored password. With **Authentication** `dynamic`, Core
borrows a short-lived account from a database role in OpenBao or HashiCorp Vault for each run of a Flow, an Action or a
plugin that uses the resource:

1. Set up the role in the backend's database secrets engine.
2. List it in the backend's **Database Roles**, as `mount/role`, and allow the workspace there. Without both, no run gets
   an account, not even an administrator's.
3. In the resource, set **Authentication** to `dynamic` and give the backend's name and the role. The connection has to
   check the server's certificate: `verify-full` for PostgreSQL, **TLS** for MySQL, encryption for SQL Server.

All steps of one run share one account. Core renews its lease while the run lasts and revokes it when the run ends. An
account borrowed by a test or a page has no run and ends with its lease. **Lent Database Accounts** lists them, never with
the user or the password, and **Revoke** ends one at once. Passwords are hidden in output. If the backend does not answer
when an account should end, Core tries again until the lease ends by itself, and after about a minute the **Secrets backend
needs attention** alert opens.

Core notes an account before it asks for it, and has it lent to a token of its own that lasts no longer than needed. If Core
stops at the wrong moment, it takes the account back by that token when it runs again. This needs `auth/token/create` in the policy.
Without it such an account is shown as **Not Known**, raises the alert, and ends with its lease.

An account is renewed for at most 24 hours, however long the run takes. Change that under **Secrets → Settings → Renew a
Lent Database Account For (Hours)**.

### Workspace keys wrapped by transit

Each workspace has its own [encryption key](AUTOMATION-RESOURCES.md#workspace-key), encrypted with Core's
master key. **Wrap Workspace Keys** encrypts them once more with a transit key of an OpenBao or HashiCorp Vault backend. The database and the
master key together then no longer open a Credential. The backend sees only the encrypted form, so it cannot open one either.

- **Rotate Transit Key** makes a new version and moves each workspace key to it. Older versions keep working, so nothing
  stops meanwhile. Workspace keys can still be rotated too.
- **Stop Wrapping** goes back to the master key alone. It needs a reason and another administrator's approval, whatever the
  settings say: choose it again within 15 minutes of that. With no other active administrator it is done at once, and every
  administrator is told.
- Each needs an administrator in their own right and a recent sign-in. A key that could not be moved is counted: do it again.

Credentials then open only while the backend answers; Core remembers an unwrapped key for 5 minutes. **Losing the
transit key loses every Credential.** Back up the backend, and restore it before you restore Core. A backend that wraps
keys or has accounts lent cannot be removed.

## The master key

**Master Key** replaces the key that seals every secret Core stores, while Core keeps running. It can be interrupted and
undone until it is committed. [The master key](MASTER-KEY.md) has the steps, the recovery and what does not move.

## Config files

Files with references to secrets, kept in trees and delivered into the memory of Servers. See [Config files](CONFIG-FILES.md).

## Rotate a secret

Rotating replaces a secret's value with a new one, everywhere it is used, without anybody seeing it. It works for
secrets kept in Shared Configuration, for one field of a Credential, and for the signing secrets of webhooks and HTTP routes. Open the secret and choose **Set Up Rotation**, then **Rotate Now**.

### How it is rotated

| Rotator | What it does | Old and new both work during the grace period |
| --- | --- | --- |
| Generated Value | Makes a random value that only the things using it have to agree on, such as a signing key | No |
| Supplied Value | You change the value at its source and give the new one here | No |
| PostgreSQL Password | Changes a role's password through a second account, named as a Credential in the default workspace. The server only receives a verifier, so the password is never in its log. Needs verified TLS and SCRAM, see below | No |
| MySQL or MariaDB Password | Changes an account's password through a second account, named as a Credential in the default workspace. The server is sent only a hash, and Core checks a password by comparing hashes. Needs TLS and the right to alter the account and read `mysql.user` | No |
| Redis or Valkey Password | Adds the new password to an access control (ACL) user through a second user, and removes the old one at the end. Only hashes are sent. Needs TLS | Yes |
| SSH Key | Makes a new Ed25519 key, adds it to the account's `authorized_keys` and removes the old one at the end. Options in front of the old key, such as `from=` or `restrict`, are kept for the new one. Needs the host key's fingerprint | Yes |
| Generated Value, Set Through an API | Makes a random value and sends it with one HTTPS request to whoever has to know it, such as the sender of a webhook | No |

A Credential has a policy for one of its fields. It cannot be rotated by **Generated Value**, and neither can a webhook's
secret, because nobody at the other end would learn the new value. Flows and Actions read a Credential each time they run, so
nothing is deployed again.

**Set Through an API** sends the new value to the address in the policy, in the JSON field you name. The address needs
`https` and a certificate Core can verify, and a redirect is not followed. A Credential of the type HTTP API gives the
`Authorization` header, only for its own host. Who approves a rotation sees the address. The receiver has the new value a moment
before Core does, so a webhook that arrives in between is refused; most senders try again.

A plugin can add more, for tokens its provider issues: it makes a new token, and the old one is ended after the grace
period. The plugin and the provider get the value, so such a rotation needs a second administrator wherever a reveal
does. The plugin cannot be updated or uninstalled while such a rotation is under way. For plugin authors: [Rotating provider tokens](PLUGINS.md#rotating-provider-tokens-api-23).

To check a PostgreSQL password, Core signs in as the role. So that the password cannot reach another server:

- set **TLS** to `verify-full` in the admin Credential. The server needs a certificate for its host name from an
  authority that Core's operating system trusts;
- let the role sign in with `scram-sha-256` in `pg_hba.conf`. Core refuses a server that asks for the password itself or
  its MD5 hash, or that asks for nothing.

Without both, the rotation fails before anything is changed.

For MySQL and MariaDB the account must sign in with `caching_sha2_password` or `mysql_native_password`, and keeps that. Give the
account's host when it is not `%`: `'app'@'10.0.0.%'` is another account than `'app'@'%'`.

For Redis and Valkey the admin user may run `ACL`. The change is saved to the server's ACL file, or without one to its
configuration file with `CONFIG REWRITE`. A server that can do neither would forget the new password when it restarts, so
the rotation then fails before anything is changed. Replicas and Sentinel have passwords of their own: change those
yourself.

Redis and Valkey keep a password as a plain SHA-256 hash. Whoever may read the server's users, such as the admin user of
the Credential, can test guesses against it. A password Core made is too long to guess, but one a person chose may not be:
until the first rotation, and until its grace period has ended, treat that hash like the password. A user with more than
64 passwords is refused; remove the old ones first.

An SSH key can only be rotated when the account's `~/.ssh/authorized_keys` has a line with the current key.

When a value is a connection string such as `postgres://app:...@db.example.com/shop`, only the password in it is
replaced. PostgreSQL keeps one password per role, so what signs in between the change and its own deployment fails until
it is deployed.

### What happens

1. Core scans again for what uses the secret, and checks that the current value works. Nothing has changed yet.
2. It creates the new value, sets it at its source and verifies it.
3. It saves it where Core keeps the secret.
4. It deploys the Stacks and containers that hold a copy again, a few at a time, and waits until each runs and is
   healthy. What is stopped stays stopped and gets the new value when you start it by a deployment.
5. It verifies again. After the grace period it revokes the old value.

**If any step fails, everything goes back**: the source, the value in Core and whatever was already deployed get the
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
   Core yourself, and choose **Close Without Changes**.
5. **It was interrupted.** Choose **Roll Back** when in doubt: it is safe to repeat.

**Close Without Changes** forgets both kept values and touches nothing else.

Core repeats the alert every day. After 14 days without a decision it destroys both kept values, so that a replaced
secret does not stay readable for ever; the value in use is not touched. Then only **Close Without
Changes** is left: check first that the value Core has now works at its source, and set a new password there
if it does not. Change the number of days (1 to 90) under **Settings**, **Keep a Stuck Rotation's Values For**.

### In a Flow

The [Secret node](flow-nodes/secret.md) gives a Flow a secret's reference or asks for a rotation. It never gets a value, and
a rotation it asks for waits for an administrator unless the policy says otherwise.

## Reports

**Reports** answers an auditor's questions for the last 30 days to a year, on the page and as CSV:

| Report | Has |
| --- | --- |
| Rotation Compliance | Every secret with its policy, when it was last changed and whether that is overdue |
| Access Review | Who may do what with which secret, where, why and until when |
| Reveals | Who saw which value, when, why and who approved |
| Exceptions | Break-glass, reveals and rotations without a second administrator, forced deletes and failed rotations |

They are for administrators and never have a value.

### Texts checked before they are saved

An issue or a page is checked for secrets before it is saved: by pattern, and against the strong values of the inventory. The
answer says which line, never the value. Every Core reads those values as often as it scans the inventory and keeps them
in memory only. An administrator's check reads them again when they are more than a minute old; nobody else can make Core
open secrets that way.

## Export and import

**Reports → Export** writes the secrets of Shared Configuration to one file, encrypted with a passphrase of at least 14
characters (Argon2id and AES-256-GCM). Core does not keep the passphrase: without it the file is lost.

It needs an administrator in their own right, a recent sign-in and a reason.

- **Details only**: names, owners, purpose, sensitivity, expiry and where each is kept.
- **With values**: the file shows every value to whoever has it and the passphrase. That counts as revealing each of them: where
  a reveal needs another administrator's approval, so does the export. Each secret gets an audit entry,
  and owners are told as for a reveal. Values kept in a backend are left out.

**Import** opens such a file and first shows what it would do: create, replace, take only the details over, or skip, each
with the reason. A secret that exists already stays as it is, value and details, unless you choose to replace existing secrets.
Even then what the file leaves out stays, the owner too, and a production mark is never taken off.

This is for moving secrets between installations. It is not a [backup](BACKUPS.md).

## Delete a secret

**Delete Secret** scans again and lists what still uses it. When nothing does, type its name, give a reason and it is
deleted. While something uses it, the delete waits for another administrator's approval, because those things fail at
their next deployment or run. Shared Configuration refuses to delete a value that is in use too.

Deleting a secret that is kept in a backend removes its reference from Core. Tick **Also Delete the Value in the Backend** to
delete the value there too. Other secrets are deleted where they are kept.

## Permissions and audit

| Action | Who | Audit entry |
| --- | --- | --- |
| Read the inventory and the usage map | Administrators | |
| Edit details, scan, create | Administrators in their own right | `secret.update`, `secret.scan`, `secret.create` |
| Change settings | The same | `secret.settings` |
| Give access, end access | The same | `secret.access.grant`, `secret.access.revoke` |
| Give a secret to an Action, a Flow or another [consumer](#require-a-second-administrator) that needs a second administrator | Another administrator in their own right, who did not write it | `secret.handover.request`, `secret.handover`, `secret.handover.revoke` |
| Approve what joined a host group or project later | The same, with a recent sign-in and a reason, and a second administrator where one is needed | `secret.target.request`, `secret.target.approve` |
| Ask for access | Everybody, for themselves | `secret.access.request` |
| Change purpose, sensitivity and expiry | People with the manage right too | `secret.update` |
| Take the production mark off | Administrators in their own right; with a second administrator required, a reason and another administrator's approval | `secret.production.request`, `secret.production`, `secret.production.unapproved` |
| Loosen the second administrator | Administrators in their own right, with a recent sign-in, a reason and another administrator's approval | `secret.settings.request`, `secret.settings`, `secret.settings.unapproved` |
| Reveal | The same, with a recent sign-in and a reason. People with the reveal right may ask, when it is allowed | `secret.reveal`, `secret.reveal.request` |
| Break-glass | Administrators in their own right, with a recent sign-in and a reason, when it is allowed | `secret.break_glass` |
| Change a rotation policy | The same | `secret.rotation.policy` |
| Rotate, settle a rotation | The same, with a recent sign-in and a reason | `secret.rotate`, `secret.rotate.request`, `secret.rotate.rollback`, `.revoke`, `.close` |
| Move a secret to a backend or to Core | The same, with a recent sign-in and a reason, and another administrator's approval where a reveal needs it | `secret.store`, `secret.store.request` |
| Set a new value in a backend | The same, with a recent sign-in and a reason; another administrator's approval when the settings ask for it | `secret.value`, `secret.backend.value.request` |
| Let Core change a [value it did not create](#values-core-did-not-create) | The same, with a recent sign-in, a reason and another administrator's approval | `secret.adopt`, `secret.adopt.request` |
| Replace the [master key](MASTER-KEY.md) | The same, with a recent sign-in and a reason; another administrator's approval to start and to commit where a reveal needs it | `secret.master_key.*` |
| Manage and check backends, end a lent account | Administrators in their own right | `secret.backend.save`, `.delete`, `.test`, `.check`, `secret.lease`, `secret.lease.revoke` |
| Scan commits, leave a repository out, mark a finding | Administrators in their own right | `secret.commit.scan`, `secret.commit.repository`, `secret.commit.status` |
| Search for exposed values, make a report | Administrators | `secret.search`, `secret.report` |
| Export and import | Administrators in their own right; with a recent sign-in and a reason; with values also another administrator's approval where a reveal needs it | `secret.export`, `secret.export.request`, `secret.import` |
| Change, assign and release [config files](CONFIG-FILES.md) | Administrators in their own right; assigning and releasing with a recent sign-in and a reason, production releases with another administrator's approval | `secret.files.*` |
| Wrap workspace keys with transit | The same, with a recent sign-in | `secret.backend.transit` |
| Delete | The same, with a recent sign-in and a reason | `secret.delete`, `secret.delete.request`, `secret.delete.forced` |

The page covers the platform's own secrets. A tenant's data is not in it: tenants keep their own secrets on their own [Secrets](TENANTS.md#secrets) tab.

## Known limits

- **Values are not bound to their row everywhere.** Values that older modules sealed with the master key do not say where they
  belong. Somebody who can write in the database, and cannot read the master key, could copy one to another row, where it
  opens as if it belonged there. Newer values are bound to their row. The next pass that seals everything again, such as a
  [replacement of the master key](MASTER-KEY.md), is planned to bind the others too, to their row and their tenant.
- **Keys stay in Core's memory** while it runs, and are not overwritten when they are no longer needed. Somebody who can
  read the memory of the process, or a dump of it, can read them. Turn core dumps off on Core's server.
- **The first data key stays.** Replacing the master key seals values again under a new key, and wraps the first data key
  again without replacing it. When that key itself may have been read, [rotate](#rotate-a-secret) the secrets as well.
- **An Operator of a tenant** who may deploy a Stack can read the secrets of that tenant that the Stack names, because the
  Stack decides what is done with them. See [Tenants](TENANTS.md#secrets).

## In the API

`GET /api/secrets`, `/api/secrets/usages`, `/api/secrets/{id}`, `/api/secrets/{id}/impact`, `/api/secrets/{id}/rotation` `/api/secret-access`, `/api/secret-handovers`, `/api/secret-exposures`, `/api/secret-commits`, `/api/secret-reports/{kind}`, `/api/secret-backends`, `/api/secret-leases` and `/api/secret-rotations` answer with metadata only. `wmi secrets` prints the same on the [command line](CLI.md).
See the [API reference](API.md). The desktop client does not have this page yet; use the web interface.
