# Update proposals

**Infrastructure → Update Proposals** finds newer versions of the images you pin and opens each one as a change to review: a merge or pull request in your Git provider for files in Git, or a proposal inside WeManageIt for Stacks and containers it keeps itself. Nothing is applied until a person says so, unless you turn that on for one source.

It works beside [Image updates](IMAGE-UPDATES.md), which asks another question:

| | Question | Example | What it changes |
|---|---|---|---|
| Image Updates | Was the tag you run rebuilt? | `web:1.4` has a new digest | Pulls the same reference again |
| Update Proposals | Is there a newer version? | `web:1.4.0` can become `web:1.5.0` | The reference in the file |

## Add a source

Choose **Add Source** (administrators) and what to follow:

- **Git Repository**: a saved repository of a [Git account](GIT.md) with a token. GitLab, GitHub, Gitea and Forgejo are supported. The bot reads one branch and finds images in Compose files, Dockerfiles, Kubernetes manifests and Helm values.
- **Compose Stack**: a saved Stack whose Compose file WeManageIt keeps. A Stack that deploys from Git, or that a repository manages, is followed through its repository instead. A Stack that uses files on its Server cannot be changed from here.
- **Server**: its containers outside Compose projects, one proposal per container.

A source scans as the administrator who last saved it. When that person is no longer an active administrator, scans stop and the source says so; save it again to take it over.

### What is read

- Only files that can name an image are read, at most 1000 files of 256 KB and 500 images per repository. **Only These Paths** and **Skip These Paths** narrow that down.
- An image built from a variable or a YAML anchor is listed as **Not Followed**, with why. The bot changes only references it can replace exactly; comments, order and formatting stay as they are.
- A moving tag (`latest`, `postgres:16`) is not followed, since it has no version to raise. Pin a version, or add a rule that pins its digest.
- A tag's variant stays: `16.1-alpine` becomes `16.4-alpine`, never `16.4`. Pre-releases are never proposed for a release.

### Registries

Versions are looked up with the credentials saved under [Registries](REGISTRIES.md). Registries without a saved account are asked only when they are on the list of public registries under **Settings**. Images from any other host are not looked up, so a file in a repository cannot make WeManageIt call an address of its choice.

For a repository, choose whether the accounts saved for every Server are used, or also those of one Server.

## Policy

Each source has its own policy.

| Setting | Default | |
|---|---|---|
| Updates | Patch and minor | The biggest change proposed |
| Digests | Only where one is written | Or pin every image to its digest |
| One proposal for | Each image | Or each file, or everything together |
| Major updates | On their own | Kept apart from smaller ones |
| Open at once, new per day | 5 and 5 | The rest wait, the most exposed images first |
| When new proposals open | Any time | Days and hours in a time zone, such as a weekly batch |
| Reviewers by Owner | | Git only. User names at the Git provider for a team, asked besides the other reviewers when the team owns something the update restarts |
| Branch prefix, title, commit message, labels, reviewers | | Git only. Titles and messages take `{summary}`, `{image}`, `{from}`, `{to}`, `{change}`, `{count}` and `{source}` |

### Rules

**Rules** change this for matching images. The first enabled rule that matches wins, and what it leaves empty comes from the source. A rule can limit the change, pin digests, allow only tags that match a regular expression, and put images in one group so they are proposed together.

`postgres` and `docker.io/library/postgres` are the same image; `*` stands for anything.

**Ignored Images** leaves out an image, or one version of it, with a reason and an end date.

## What a proposal says

- The version change, the file and the line.
- The digest of the new image: exactly the content that was looked up and reviewed, also when the file keeps only the tag.
- Known vulnerabilities now and after, from [Vulnerabilities](VULNERABILITIES.md). An image that was not scanned says **Not scanned**, never that it is clean.
- A link to the code and release notes, when the image's publisher names them. The link itself is never opened by WeManageIt.
- The release notes of the new version, when an administrator turned on **Read release notes from GitHub, GitLab.com and Codeberg** under **Settings** and the image says its code is on one of them. Core then asks that host for the release named like the tag, with or without a `v` and without a variant such as `-alpine`. No other host is asked, and private projects have none to show. The text is a stranger's, so it is quoted as it was written: nothing in it links, mentions anyone or runs a command, and it is cut after 4,000 characters.
- Whether an [environment group's image policy](FLEETS.md) refuses the new image.
- The Stacks it restarts, their open alerts, the team that [owns](INVENTORY.md) them and the monitors that watch them.
- What the [deploy policies](DEPLOY-POLICIES.md) find in each saved Stack as the update would leave it: refused, needs approval, or a warning. Files of the repository that name no image are not read, so a rule about something only they set can show here and pass at the deployment.
- The [readiness](READINESS.md) level and score of the services each Stack belongs to.
- The interruption to expect, from how long earlier updates of the source took.
- How to go back.

A proposal stays current. A newer version updates the same request, and with **Bring the branch up to date** the branch is rewritten when its files change on the base branch. As soon as someone else commits to the branch, the bot leaves it alone. Close a proposal to say no: the same versions are not proposed again, the next ones are.

## Apply an update

**Merge** or **Apply** (administrators) refuses when:

- a policy refuses the image, or a deploy policy refuses the Stack as it would become;
- the [backup gate](BACKUP-POLICIES.md#backup-gate-before-updates) blocks it, or **Apply only after a recent backup** is on and there is none;
- a [freeze](CHANGE-CALENDAR.md) covers what it changes;
- in Git, its checks failed or still run, it conflicts, or someone else committed to the branch;
- in Git, the request no longer asks for what the bot opened: another project, source branch or target branch. It is marked **Request Changed**, an alert goes out, and WeManageIt never merges it, also when it is changed back. Close it at the provider; the next scan opens a new one;
- the registry now has other content behind the new tag than was reviewed. The next scan proposes the new content.

An administrator can override a freeze as anywhere else. The [change calendar](CHANGE-CALENDAR.md) records the override with the update or merge.

**In Git**, the request is merged at exactly the commit the bot wrote. Your [automation](GITOPS.md) then deploys it. The affected Stacks are watched for 15 minutes (or as set). When a container that was fine before turns unhealthy, the proposal fails and, unless you turn it off, a revert is opened for review. A revert is never merged automatically.

**For Stacks and containers**, WeManageIt saves the new version, pulls exactly the reviewed content by its digest, restarts what uses it and watches it for the health window of Image Updates. If it does not stay healthy, the previous Compose file and images are put back at once. When the new version could have written data, a [data decision](IMAGE-UPDATES.md) waits as after any rolled-back update.

When the health window is 0 seconds, health is not checked: the proposal says so, nothing is put back by itself, and automatic updates wait.

**Roll Back** does the same later, for an update that was applied. It refuses when the container or Stack no longer runs the image the update put there, so a later change is not undone by mistake. **Propose Revert** opens a request with the previous versions.

### Apply automatically

**Apply updates automatically** is off, and is set per source. With it on, a proposal is applied without a person when all of these hold:

- it is no bigger than the change you allow (patch by default);
- the time is inside **When Updates Are Applied**;
- in Git, its checks passed. A request without any checks waits, unless you allow it;
- for a Stack or container, the health window is longer than 0 seconds;
- everything in the list above holds.

All of this is asked again at the moment of applying, with the rules, ignored images, windows and freezes as they are then. Changing a rule or ignoring an image also scans the sources again. Until then the proposal says what it waits for.

### How often requests are read

Open requests are read every 5 minutes (**Read Open Requests Every** under **Settings**). One that cannot be read is asked less and less often, up to every 6 hours. When a Git provider says that its rate limit is reached, WeManageIt leaves it alone until the time it gives. A slow provider does not hold up the others.

When Core stops in the middle of applying, the proposal is settled after it starts again: as applied when the request was merged, or open again.

## Numbers and news

The page counts what waits for review, images behind by size of change, images behind for over 30 days, those with critical or high findings, and the mean time from first seeing a version to running it. **Activity** lists what the bot did.

News goes out as the **Image Update Proposal** alert type, so [notification rules](ALERTS.md) decide who hears of it: opened and applied as information, held back as a warning, failed or rolled back as critical.

## Access and security

- Operators and administrators read this page; only administrators change anything. Every change is audited. What the bot does by itself (pushing a branch, merging, applying) is in the audit log as `update-bot`, with the source, the policy and the administrator that allowed it.
- Tokens and registry passwords stay encrypted in Git accounts and Registries. They never appear in proposals, requests, commit messages, executions or the audit log.
- For Git, use a token of a dedicated user or project that can push branches and open requests, and nothing more. The bot pushes only branches it created, with the configured prefix, and never forces over a commit that is not its own.
- Tags, digests and labels from registries are untrusted. They are checked strictly before they reach a file or a request, and no shell sees them.
- The page belongs to the instance. [Tenants](TENANCY.md) do not have it, because it works with the instance's Git accounts, registry credentials and engines, and their Stacks, repositories and Servers cannot be followed. On a Server that tenants share, their containers are left out.

## Editions

The full edition has everything. [WeSecureIt](WESECUREIT.md) follows Servers' containers; it has no Git repositories, Compose Stacks or change calendar.

## API, command line and AI tools

- The API is under `/api/update-bot`; see [API](API.md).
- `wmi updates list` lists proposals, and `wmi updates apply|close|rollback ID` decides them; see [CLI](CLI.md).
- The MCP tool `wmi_updates_list_proposals` lets an AI assistant read proposals. It cannot apply them.
