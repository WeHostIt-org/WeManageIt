# Config files

**Secrets → Config Files** keeps an application's configuration files in trees, fills in secrets and values when it
delivers them, and writes them into the **memory** of the Servers they are assigned to. What Core stores has references
only. A container reads the finished files from a folder it mounts.

Use it for programs that want a file, such as a web server, a mail server or a program without environment variables. For
environment variables, or a file with nothing but one secret in it, [bind the secret to the Stack](STACKS.md#bound-values-as-files)
instead.

## Set it up

1. **On each Server**, let the agent write the files. Start it with `-secret-files /run/wemanageit-files`
   (`WMI_SECRET_FILES`). It is off by default, and WeManageIt cannot turn it on
   ([Agent setup](AGENT-SETUP.md#config-files-with-secrets)).
2. **Create a tree** and add files to it.
3. **Assign the tree** to a Server, a host group or a Stack.
4. **Mount the folder** in the container, read only:

   ```yaml
   services:
     web:
       volumes:
         - /run/wemanageit-files/shop:/etc/shop:ro
   ```

   Mount the folder and not a single file: a changed file is put in place of the old one, and a mount of the file itself
   would keep showing the old one.

   After a restart of the Server the folder is empty until the agent has asked Core. A container that started first
   sees the files as soon as they are there; give it a restart policy when it ends without them.

## Trees

A tree has files, values and an optional parent. It takes everything of its parent over and can replace each file and
value, or leave a file of the parent out. A chain has at most 8 trees. For example:

| Tree | Has |
| --- | --- |
| `shop` | `app.conf`, `LOG_LEVEL=info` |
| `shop/staging` | `LOG_LEVEL=debug` |
| `shop/production` | `DB_HOST=db.example.com`, its own `limits.conf` |

**What Is Delivered** shows the result, which tree each file comes from and what it refers to.

In a file, and in a value, write:

| Text | Becomes |
| --- | --- |
| `${secret:DB_PASSWORD}` | The Shared Configuration secret of that name, also when it is kept in a [backend](SECRETS.md#secrets-backends) |
| `${secret:bao://default/secret/shop#password}` | A field of a secret in a backend, with any [reference](AUTOMATION-RESOURCES.md) Core knows |
| `${value:DB_HOST}` | A value of the tree or its parents |
| `$${secret:DB_PASSWORD}` | The text `${secret:DB_PASSWORD}` itself |

Every other `$` stays as it is. The secret is put in as it is, without quotes or escaping for the file's format.

Core refuses to save a file in which it recognizes a secret, and a value always. Mark the file as **sensitive** if there
is no other way, such as for a private key: its content is then encrypted like every version, and never shown again, not
in a comparison either. To make it readable again its content has to be given anew.

A file has at most 128 KB, and an assignment 100 files and 512 KB.

### Versions and checkpoints

Every save makes a version. **Compare** shows what differs from the current one. **Checkpoint** gives a version a name.
**Restore** saves an old version as a new one, so nothing is lost. Renamed and archived trees keep their versions.
Someone who changed an older version than the current one is asked to reload.

## Assignments

An assignment gives a tree's files to a target under a folder name, with the owner's user and group ID and an optional
end date. It needs an administrator in their own right, a recent sign-in and a reason.

- **Server**: that Server.
- **Host group**: every Server with that [tag](SECRETS.md#who-may-use-a-secret), also ones that get it later, see
  [Servers that join later](#servers-that-join-later). An
  [onboarding key](AGENT-SETUP.md#install-command) that gives the tag and is limited in time and number of uses brings
  new Servers into the group. A Server that loses the tag loses the files.
- **Stack**: the Server the Stack is on. When the Stack is moved, assign the tree again.

Whoever may open the target can read the values, so naming a secret here counts as showing it. When a referenced secret
needs a [second administrator](SECRETS.md#require-a-second-administrator), so do an assignment, production or not, and a
change to a tree that adds the reference, also through a value or a parent. A `bao://` place that Core does not know yet
needs one as well. Save again after the approval.

Who may read the files on a Server is decided by their owner and mode there. Everything in the assigned files can be
read by whoever is root on that Server or may start containers on it.

### Production

Changes to a **production** assignment wait: Servers keep the versions that were released until an administrator chooses
**Release**, with a recent sign-in and a reason. A second administrator has to approve it, unless **Settings →
Production Releases Need a Second Administrator** is off; turning that off needs a second administrator too. A freeze of
the [Change Calendar](CHANGE-CALENDAR.md) that covers the target holds a release. The folder of a production assignment can only be used for production again.

A new value of a secret is not a change to the files. It is delivered at once, so that a
[rotation](SECRETS.md#rotate-a-secret) can finish.

### Servers that join later

More people may set tags than may decide who gets a secret. So a Server that joins a host group later waits when the
assignment is production, or when a secret in its files needs a second administrator. The page shows it under the
assignment. **Approve** needs an administrator in their own right, a recent sign-in and a reason, and a second
administrator under the same rule as a release. Until then the Server gets nothing. A Server that leaves the group and
comes back waits again. Other assignments reach new Servers at once.

### Tell a container

Give a container's name to tell it after its files changed: with a signal, such as `HUP` for programs that read their
configuration again, or by a restart. Core does not tell it when nothing changed.

## Delivery

Core compares every Server with what it should have every 5 minutes, when an agent connects, after a change and after a
rotation. **Check Servers** does it now.

| State | Meaning |
| --- | --- |
| Delivered | The Server has exactly these files |
| Not Delivered | The message says why: a secret that is missing, an agent without `-secret-files`, a folder on a disk |
| Offline | The agent is not connected. It gets the files when it is |

- **All or nothing.** If one reference cannot be filled in, nothing is delivered and the Server keeps what it has.
- **Drift.** When somebody changed, added or removed a file in the folder, Core puts it right and shows when. Do not edit
  files there.
- **End.** When an assignment ends or its end date passes, the files are removed. The agent knows the end date and keeps
  to it without Core. Secrets the application already read are not removed: [rotate](SECRETS.md#rotate-a-secret) them when somebody must not have them any more.
- **Without Core.** An agent that hears nothing from Core for 24 hours removes the files, so a lost Server does not keep
  them. The number of hours is in the settings; 0 keeps them until the Server restarts.
- **Without the agent.** An agent that is stopped removes the files that are marked sensitive or hold a secret, also at a
  restart or an upgrade; they are back once it has reached Core. A container that starts in between does not find them:
  turn **Remove Sensitive Files When the Agent Stops**, under [Settings](#settings), off where that matters more. The other files stay, and
  what ran out is removed when the agent starts again. **Remove All Files When the Agent Stops** removes them too. An agent
  that was killed or crashed removes them when it starts again; under systemd they go at once. [Uninstalling the agent](AGENT-SETUP.md#uninstall) removes them always.

### Where the files are

The agent writes only below its own folder, and only when that is a `tmpfs`, so nothing reaches a disk. It follows no
links. It tells Core which folder that is, so that no plugin can mount it in a container. A Server with **swap** can still move memory to a disk: the page says so. Use encrypted swap or none.

The delivery is a signed task over the agent's mutually authenticated connection, like every other. Its content is not
logged.

## Settings

Under **Secrets → Settings**: whether production releases need a second administrator, how often Servers are checked (1 to
1,440 minutes), how long files stay without Core (0 to 8,760 hours) and which of them go when the agent stops.

### AI clients

An AI client of an administrator ([MCP](MCP.md)) sees which trees, files, values and secrets there are by name, and what
is wrong with a delivery. It gets no text and no value, because passwords end up there however often one says not to put
them in. **Let AI Clients Read Config Files**, under **Secrets → Settings**, allows both, but for files marked as sensitive. Turning it on needs a reason, a
recent sign-in and another administrator, when there is one. AI clients never change config files.

## Secrets that files use

A secret's **Used By** list and the usage map show the trees' assignments with the Servers they go to, so
deleting or rotating it warns about them.

## Audit

`secret.files.create`, `.update`, `.archive`, `.restore`, `.checkpoint`, `.assign`, `.unassign`, `.release`, `.deliver` and
`.remove`. `secret.target.approve` records Servers that joined later. They name files, versions, secrets, Servers and people, never content. `secret.disclose` and
`secret.disclose.request` record where a second administrator agreed to a secret's use.

## On the command line

```sh
wmi secrets files                # the trees
wmi secrets deliveries           # what each Server has, and why one does not
wmi secrets deliveries shop      # of one folder
```

The API is under `/api/config-trees`, `/api/config-assignments` and `/api/config-deliveries` ([API reference](API.md)).

## Limits

Agent-managed Linux Servers only. Tenants have no config files of their own yet. The desktop client does not have this
page yet.
