# Permissions and roles

Every account has an instance role: **viewer**, **operator** or **administrator**. Groups, resource permissions, rights and role templates refine that: they give people more on particular resources and features, and in resource mode they decide which servers, stacks and other resources people who are not administrators can reach at all. Administrators manage them under **Security & Access → Identity & Access → Groups & Permissions**.

Everything here is enforced on the server, once per request, before any module runs: browser sessions, API keys, Action run tokens, the CLI and WebSockets go through the same decision.

Hiding a workspace or page ([Sidebar and sections](SECTIONS.md)), even Always Hidden by an administrator, is a preference and not part of this: it changes what the app shows and which notifications arrive, never what someone may do.

## Groups

A group (team) holds people. Each membership records where it comes from:

| Source | Changed by |
| --- | --- |
| Manual | Administrators and the group's **managers** (people named on the group, who need not be administrators) |
| `provider:<id>` | [Role mappings](AUTHENTICATION.md) of a sign-in or directory provider, at sign-in and synchronization |
| `scim:<id>` | A [SCIM connector](AUTHENTICATION.md#scim-provisioning) |

Each source changes only its own memberships: removing a provider-managed membership by hand is refused, and a manual membership is never removed by a provider.

- **Instance role.** A group can carry a role. Members get at least that role while they belong to it; the role is then owned by the group (`group:<id>`), like a provider-granted role, so it falls back (to the next group's role, or viewer) when they leave. A role set by hand or by a provider is never lowered by a group, and the last active administrator is always kept. Only super administrators create or delete groups that grant administrator, change whether a group grants it, and change its members (renaming such a group or changing its managers is not limited yet; see [security record 1](security/01-authorization-boundary.md#not-covered-here-follow-ups)), and provider rules that add people to them need `allowAdmin` and a second administrator's approval.
- **Everyone** is a group every account belongs to. It cannot be removed or given a role; its permissions and role templates are the **default permissions** for all people.
- **Managers** add and remove manual members of their groups. They never add themselves, and cannot change groups that grant administrator.

## Resource permissions

A permission gives a person or a group a **level** on resources of one kind:

| Level | Allows |
| --- | --- |
| **Read** | Reading the resource and its details |
| **Execute** | Read, and running it: deploy, start, stop, restart, pull, build, run, test |
| **Write** | Execute, and changing or deleting it |

It names its resources as:

- one resource, by ID;
- every resource of the kind, `*` (a type-wide permission);
- the resources whose name (or ID) matches a regular expression, `re:^prod-`.

| Kind | Covers |
| --- | --- |
| Servers | The server, its containers, images, networks, volumes, host details and terminals. On a Kubernetes cluster, read, execute and write give the helpdesk, operator and cluster administrator roles ([Kubernetes access](KUBERNETES.md#access-and-tenancy)) |
| Compose stacks | The stack and its logs |
| Builds, Git repositories, checkouts, Procedures, registries, backup policies | The resource and its runs |
| Docker Swarms | The Swarm, its nodes, services, tasks, stacks, configs, secrets, networks and volumes ([Docker Swarm](SWARM.md#access)) |
| Uptime monitors | The monitor and its history. Execute checks, pauses, resumes and sets a manual monitor; write changes, deletes and clones it, replaces its push token and reads saved responses ([Status](STATUS.md#who-can-do-what)) |
| Status pages | The page. Write lets someone who is not an administrator edit its content, design and files ([Status pages](STATUS-PAGES.md#who-can-do-what)) |
| Sites and prefixes | What the [Network Inventory](NETWORK-INVENTORY.md#who-can-do-what) has in the site or the prefix. Execute reserves addresses, write changes. Settings, discovery and DNS stay with administrators |
| Databases | Watching the database live on the Databases page. Adding, changing and removing databases stay with administrators, and Core's own databases are never covered ([Databases](DATABASES.md#who-sees-what)) |

Write on a server lets its holder save Stacks and containers there, not use every secret in them: each secret needs its own [access](SECRETS.md#who-may-use-a-secret).

Servers, stacks and Docker Swarms also have **specific permissions**, needed on top of the level (servers have all five, stacks Logs, Swarms Logs and Inspect):

| Permission | Allows |
| --- | --- |
| Logs | Container, service and pod logs (read level) |
| Inspect | Docker inspections and image history (read level) |
| Processes | A container's process list (`docker top`, read level) |
| Terminal | Opening terminals and one-off commands, and attaching to your own terminals (execute level) |
| Attach | Attaching to other people's terminals on the server (execute level); not to [Remote Access](REMOTE-ACCESS.md#who-can-open-what) terminals that reach another host through it. Watching sessions and replaying their recordings is Remote Access's own [Watch access](REMOTE-ACCESS.md#watch-access), not this permission |

Permissions can expire. Several permissions on the same resource add up: the highest level and every specific permission count.

### What a permission allows

When an operation acts on one resource (its path names the resource, or for terminals, the terminal's server), the person's level there is compared with what the operation needs: read for reads, execute for runs, write for everything else. Host file contents, container definitions, host updates and Compose sources need write. When it is enough, the request runs with the role the operation needs (for logs and inspections, the role chosen in Settings → People & Access → Container Access): a viewer with execute on one stack can deploy that stack, and nothing else. The request is marked as raised:

- the audit trail records the permission that allowed it and the person's own role;
- a raised request never reveals masked environment values;
- executions it queues record the permission, and Jobs checks it again when they start, so revoking a permission stops queued work too;
- if the body names a server (`environmentId`), the person needs execute there as well, so a stack cannot be pointed at a server they cannot run things on.

Creating a stack, checkout or backup policy needs write on the server the body names; opening a terminal needs execute and Terminal there.

[Dashboards](DASHBOARDS.md) belong to their owner alone, administrators included. Their widgets read data as the person viewing them, through the same permission checks and filtering as every other page.

[Web views](WEB-VIEWS.md) boards belong to their owner alone, administrators included. Finding a server's web interfaces (`GET /api/environments/{id}/web-apps`) needs read on that server, and setting the address browsers reach it at needs write there. What people may embed is set by the embed policy, not by permissions.

Lists of servers, stacks, builds, repositories, checkouts, Procedures, registries, backup policies and terminals, and the resource catalog and search, are filtered to what the person may read when the permission opened the list or in resource mode.

## Modes

**Roles mode** (the default) keeps roles as they were: viewers and operators reach every resource their role allows, and permissions add to it.

**Resource mode** makes permissions the boundary for people who are not administrators: without a permission on a resource (directly, through a group, Everyone or a role template), they cannot reach it, even when their role would allow the operation. Operations that do not act on one of the resource kinds keep their role rules.

**Transparent mode** (with resource mode) lets everyone read every resource; running and changing them still need permissions.

API keys whose role is below their account's role are never raised by permissions; keys at the account's role carry its permissions.

## Rights

Rights grant features rather than resources:

| Right | Covers |
| --- | --- |
| Identity administration | Users, groups, permissions, role templates, providers, mappings, invitations, reviews and sessions. Never makes administrators or super administrators, never changes the authentication policy, and never grants its holder more. |
| Infrastructure administration | Servers, agents, enrollment keys, hosts and their updates, clusters, Docker Swarms, Proxmox, registries, monitoring, fleets and certificates |
| Deployment operations | Reading and running stacks, containers, builds, checkouts, repositories and Procedures, without changing their definitions |
| Security analysis | Vulnerability and [compliance](COMPLIANCE.md) findings, SBOMs, scans, triage, exceptions, waiver requests, drift and reports; not approving or running remediation, or changing policies |
| Compliance approval | Approving changes compliance policies hold, waivers and host baselines |
| Compliance remediation | Running approved compliance remediation plans |
| Backup operations | Backup policies, repositories, snapshots, holds, checks and restore tests; not destructive restores, deletion or recovery material |
| Recovery view | Recovery readiness, coverage and objectives of the services its holder may see, and the [recovery plans](RECOVERY.md) that refer only to those |
| Recovery runs | Starting runs of published recovery plans and working through their steps, each with its holder's own rights |
| Recovery drills | Starting and scheduling drills of published recovery plans on drill targets |
| Recovery management | Recovery objectives, coverage checks, and building, importing, publishing and archiving recovery plans; not the Recovery settings or drill targets |
| Recovery plan approval | Approving that a plan is published, a run starts or a step continues; never a run its holder started |
| Database sensitive data | Query text and client addresses on the Databases pages you may read, unmasked; without it they are masked and hidden before they leave Core ([Databases](DATABASES.md#who-sees-what)) |
| Inventory management | Manual assets, hardware, lifecycle and warranty fields, ownership, projects, relationships, identity matches and CSV imports in the [inventory](INVENTORY.md), and the whole plan of the [Network Inventory](NETWORK-INVENTORY.md); no power over the resources themselves |
| Block and unblock addresses | Ban and unban addresses and ranges with [CrowdSec](CROWDSEC.md) on the Servers its holder may run things on and through CrowdSec connections; protected addresses are always refused and the approval policy still applies |
| Firewall data collection | Choosing what [Firewall Management](FIREWALL.md) collects on the Servers its holder may change (write access to the Server): whether the proxy access log is read and from which file, and whether traffic is sampled, how often, and whether names are noted from DNS answers. It changes nothing in any firewall or proxy |
| Detection rules | Writing, importing, enabling and disabling [detection rules](DETECTIONS.md), adding and ending their suppressions, and marking hits as false positives. Rules over the audit trail and the detection settings still need an administrator; hits only raise alerts. Also shares [hunting](HUNTING.md) queries and marks [secret findings](SECRET-SCANNING.md) |
| File integrity collection | Turning [file integrity monitoring](FILE-INTEGRITY.md) on or off on the Servers you may change, choosing the paths, exclusions, sensors and budgets, and starting a scan. Scans read metadata and hashes only and change nothing; the kill switch still needs an administrator |
| Configuration assessment | Turning [configuration assessment](ASSESSMENTS.md) on or off on the Servers you may change, choosing its packs and how often it runs, and starting an assessment. Assessments read settings only, never secret values, and change nothing; exceptions need **Security analysis** or an operator, and the kill switch an administrator |
| Security cases | Opening [security Cases](CASES.md) and working on the Cases you can see: changing them, adding evidence of the Servers you may read, notes, tasks and files, assigning, sharing, merging and linking Incidents. A Case's assignee may work on it without this right; bans from a Case still need **Block and unblock addresses** |
| Exposure review | Declaring the ports each Server is expected to expose (write access to the Server), and acknowledging, suppressing, assigning or reopening [exposure findings](FIREWALL.md#findings) on Servers its holder may run things on. It changes nothing in any firewall |
| External exposure scans | Previewing, starting and stopping [external scans](FIREWALL.md#external-scan) of the public addresses Core verified as the Servers' own, on Servers its holder may run things on and from a vantage point they may run things on. Scans stay off until an administrator turns them on, and each needs a recent sign-in, the change calendar and, when the policy asks, an approval |
| Firewall rule changes | Creating and changing [rule sets](FIREWALL.md#rule-sets-and-changes), binding them to Servers, previewing and applying them, keeping or rolling back a change and adopting what a Server has, on Servers its holder may run things on. Only WeManageIt's own nftables table is written. Changes stay off until an administrator turns them on, and each needs a recent sign-in, the change calendar and, when the policy asks, an approval by someone who may run things on the Server |
| Firewall active response | Creating and changing [active response rules](FIREWALL.md#active-response) that ban addresses through CrowdSec or Fail2ban on Servers its holder may run things on, previewing them, enforcing them or returning them to Dry Run, and undoing their bans. Bans go only through those modules' own guarded paths, as the person who enforced the rule, and never touch the Never Ban list, the management networks or WeManageIt's own addresses. Rules stay in Dry Run until an administrator turns active response on, and enforcing one needs a recent sign-in, the change calendar and, when the policy asks, an approval. Rules on Cloudflare zones or CrowdSec Local API connections are for administrators |
| Intrusion detection rules | Creating and changing Suricata [rule sets](FIREWALL.md#rule-changes) (groups and signatures turned off, thresholds, suppressions and alert-only custom signatures), binding them to Servers, previewing and applying them, and keeping or rolling back a change, on Servers its holder may run things on. Only WeManageIt's own rule files are written, and only while Suricata runs as a passive sensor. Changes stay off until an administrator turns them on, and each needs a recent sign-in, the change calendar and, when the policy asks, an approval |
| Intrusion detection evidence | Downloading the packet behind an [intrusion detection](FIREWALL.md#intrusion-detection) alert as a pcap file, on Servers its holder may read. Each download is audited |
| Firewall investigations | Writing [notes](FIREWALL.md#investigate) on addresses, sharing saved [hunts](FIREWALL.md#logs), scheduling [firewall reports](FIREWALL.md#reports) and looking up reverse DNS names when the firewall settings allow it. It changes nothing on any Server and needs no Server access: every page, hunt and report still shows only the Servers its holder may read, and a scheduled report is built with its owner's access |
| Auditing | Reading, verifying and exporting the [audit trail](AUDIT.md) and service logs |
| Worker management | Worker groups, tokens and events, and service log settings |
| Observability administration | Data sources and their credentials, ingest tokens, scrape jobs, agent log collection, correlations, telemetry storage and retention, and Grafana migrations in [Observe](OBSERVABILITY.md) |
| Network quality | [Network Quality](NETWORK-QUALITY.md) groups, the address each Server is reached at, capturing network paths, and the page's settings, for every Server whatever the holder's other permissions |
| Errors | [Errors](ERROR-TRACKING.md) of applications: one right reads every project's issues and events, the other also works with issues and changes projects, keys, releases and source maps |
| Web analytics | [Web Analytics](WEB-ANALYTICS.md): one right reads the reports of every site, the other also changes sites, secrets, share links and imports. Neither lets the holder choose a Server's access log |
| Business | [Business](BUSINESS.md): two rights read or manage companies with their contacts, two read or manage the directory of people who work here, two read or manage contracts and quotes, two read or manage purchasing, stock and expenses, and two read or manage invoices, margin and budgets. None of them changes an account or what it may do |
| Advertising | [Advertising](ADVERTISING.md): one right sees every ad account, the other also adds the networks' apps, signs in, chooses accounts, decides who may use each, sets spending limits and approvals, and lifts Pause All Ads. People without either see only the accounts they or their groups were given |
| CI pipelines | [CI Pipelines](CI-PIPELINES.md): one right reads the pipelines and job logs of every project the connected Git accounts can see, the other also retries, cancels and approves them as those accounts, which can start deployments |
| Delivery metrics | [Delivery Metrics](DELIVERY-METRICS.md) of every service whatever the holder's other permissions, what counts as a deployment or a failure, services, webhook sources with their secrets, and sending the report |
| Alerting and SLOs | Alert and recording rules, silences, SLOs and organization-wide annotations in Observe |
| Read SLOs (`slo.read`) | [Service Level Objectives](OBSERVABILITY.md#slos), their error budgets, breaches and reports; never one about a monitor, Flow, Action or backup policy its holder could not otherwise read |
| Manage readiness (`readiness.manage`) | Levels, weights and settings, exemptions, custom checks over the inventory, and rules in [Readiness](READINESS.md); not checks that run a Flow, and no service its holder could not otherwise see |
| Manage deploy policies (`deploypolicy.manage`) | Creating, changing and deleting [Deploy Policies](DEPLOY-POLICIES.md) and their exceptions; not the emergency override, which only administrators have |
| Manage SLOs (`slo.manage`) | Creating, changing and deleting SLOs, excluding times and incidents from them, and choosing which ones status pages may show; not alert rules or silences |
| Incident management | Incident rules, inbound integrations, on-call schedules, escalation policies, paging providers, asset incident settings and runbooks across every team ([Incidents](INCIDENTS.md)); it never shows incidents its holder could not otherwise see |
| Read notifications | The [Notifications](NOTIFICATIONS.md) workspace: its overview, event types and events; it never shows events about servers or resources its holder could not otherwise read |
| Read instance settings | General, HTTPS, encryption status, telemetry, terminal, job, audit and permission settings, read-only |
| Create servers | Adding servers, enrollment keys, clusters and Docker Swarms |
| Create builds | Adding image builds |
| Change management | Creating, changing, disabling, archiving and restoring freeze windows on the [Change Calendar](CHANGE-CALENDAR.md); not overriding them |
| Freeze override | Opening and revoking emergency overrides of freeze windows, with a reason; every override is audited and sent to Alerters |
| View costs | The [Cost](COST.md) page and the Cost tabs of the Servers and Stacks its holder can read, and budgets on them; not account-level or unattached costs, manual costs or settings |
| Manage costs | Every cost, including account-level and unattached costs; manual costs, budgets, assigning costs to Servers, currency rates and Cost settings |
| Tenant administration | Turning [tenancy](TENANTS.md) on or off; creating, editing, suspending, resuming, archiving and exporting tenants; their members, invitations and activity. Platform staff only |
| Tenant support access | Entering a tenant read-only, as a viewer, for 15 minutes to 8 hours with a reason the tenant sees in its activity. Platform staff only |
| Tenant plans and quotas | Creating and changing [plans](TENANTS.md#plans-quotas-and-usage), setting each tenant's plan and limits, and reading every tenant's usage and the usage API. Platform staff only |
| Tenant billing links | Linking tenants to an outside [billing system](BILLING-INTEGRATION.md): their customer and subscription references, the usage export, billing signals and their signing secret, automatic suspension and its grace period, and holding or clearing a tenant's overdue status. Whoever holds it can make the signing secret and so sign billing signals: with automatic suspension on, that can suspend tenants after their grace period. Never prices or payment data, which WeManageIt does not hold. Platform staff only |
| View cloud | The [Cloud](CLOUD.md) page: provider connections (never their tokens), catalogs, rails and settings, and the cloud servers linked to Servers its holder can read. Changes nothing; connections, the kill switch and settings stay with administrators |
| Create cloud servers | On provider connections an administrator allowed changes on: create servers within the connection's rails, with a recent sign-in, the change calendar and Approvals when Cloud settings ask; protect servers; cancel one's own waiting changes. Destroying needs the next right |
| Read infrastructure as code | The [Infrastructure as code](IAC.md) projects its holder may see: environments, variables (never a sensitive value), runner images, limits, and runs with their output and resource changes, secrets masked. Not plan files |
| Run infrastructure plans | Starting and stopping plans of the projects its holder may see. Plans run in disposable containers and never apply; the environment's Credential is used as the person who starts the plan |
| Manage infrastructure as code | Projects, environments, variables, runner images, webhooks and limits of the projects its holder may see |
| Download plan files | Separated. Downloading a run's sealed plan file while it is kept; plan files can hold secret values, so every download is audited |
| Destroy cloud servers | Separated. Destroy a server WeManageIt created, with its name typed and a recent sign-in, on a connection that allows destroying, after WeManageIt proves from the provider's tags that it created it. Never servers found in an account, protected servers or servers with data volumes; at most five an hour per connection |

A right that acts on Servers never widens what its holder may do on a Server. Each route it opens also checks the Server: write access to change what is collected there or its expected ports, execute access to change its firewall or intrusion detection rules, scan it or ban through it, and read access to see it. Lists and views show only the Servers the person may read.

Fifteen rights are **separated from administration**: destructive restores, cloud server destroy, plan file downloads ([Infrastructure as code](IAC.md)), backup deletion, recovery-material export (backup downloads and repository passwords), remediation approval (reviewing and running vulnerability remediation plans), compliance approval, compliance remediation, freeze override, the authentication policy (the security policy, authentication settings and the permission mode), tenant administration, tenant support access, tenant plans and quotas, tenant billing links and [HR records](BUSINESS.md#private-details). With **Separate duties** on, administrators need these rights too; super administrators keep them so nobody is locked out. Nobody but a super administrator gives themselves a separated right.

## Role templates

A role template bundles rights and permissions, and is assigned to people and groups (until an optional expiry). The built-in templates are:

| Template | Gives |
| --- | --- |
| Identity administrator | Identity administration |
| Infrastructure administrator | Infrastructure administration, create servers and builds; write on every server with inspect, logs and processes |
| Deployment operator | Deployment operations and incident management; execute on every server (with logs), stack (with logs), build and Procedure |
| Security analyst | Security analysis and auditing |
| Backup operator | Backup operations |
| Auditor | Auditing |
| DevOps | Auditing, worker management, read instance settings and incident management |
| Incident manager | Incident management |

Built-in templates cannot be changed or removed; custom templates can combine any rights and up to 50 permissions. Templates with identity administration or the authentication policy are created, changed and assigned only by super administrators.

## Super administrators

Super administrators are administrators who alone can:

- make someone an administrator (creating one, changing a role to administrator, or a group that grants it);
- change, suspend, disable, delete, offboard, reset the factors of or set the emergency status of another administrator;
- make or unmake super administrators;
- hand out identity administration and the authentication policy.

The first account is a super administrator. When an installation upgrades, its administrators become super administrators if none exists. At least one active super administrator always remains, and `wmi admin promote` on Core makes an account an active super administrator when none is left. Super administrators keep separated rights when duties are separated.

**DevOps** is a switch on a person's page that assigns the built-in DevOps template: settings, the audit trail and service logs read-only, worker management, and incident routing and on-call, without administering the instance.

## Service accounts

A service account is an automation identity, listed under **Identity & Access → Service Accounts** and marked *Service account* among users. It never signs in interactively: it has no password, provider, factor or session, cannot be given a password by email reset or `wmi admin reset-password`, and acts only through its keys, trusted JWTs and exchanged CI tokens. Each has:

- an **accountable owner**, an active person (never another service account);
- a **purpose** (5–500 characters) and an optional **expiry**;
- a role, and like people, groups, permissions and role templates (principal `user:<id>`); administrator service accounts need a super administrator;
- **last used**, from its keys and tokens.

**Suspending** a service account stops every key and token at once, without removing them; reactivating restores them. Lowering its role lowers its keys.

Keys are made by administrators (identity administrators too) for 1–365 days, never past the account's expiry and never above its role, and are shown once. A key carries the assurance of the session that made it. **Rotate** issues a replacement with the same name and role and shortens the old key to an **overlap** of 0–168 hours, so deployments can switch over before it stops. Every create, rotate, revoke, suspension and change is audited.

### Keys that manage access

A super administrator can turn on **Its keys may manage groups and roles** for a service account, so that [Terraform and Ansible](MANAGE-FROM-CODE.md#groups-and-roles) can keep groups, permissions and role templates in code. It is off by default. The account's own keys can then read and change groups and their manual members, permissions, and role templates and their assignments, and look an account's ID up by its name. Nothing else about accounts opens to them.

- A key gives away only what its service account **holds itself**: rights, permissions, and a group role up to the account's own. Adding someone to a group counts, so the account must hold everything the group gives. An administrator service account is no exception: give it the rights and permissions it may hand out.
- It never reaches administrators, groups that grant administrator, the service account's own access, or templates with identity administration or the authentication policy.
- The key needs the account's own role. Keys made for a lower role, keys traded for CI tokens, trusted JWTs, people's own keys and a super administrator's service account do not have it.
- While it is on, only super administrators change the account or make and rotate its keys. Every change is audited under the service account's name.

Treat such a key like a password to access itself: give the account the least it needs, use it for that code only, and turn the switch off when it is no longer used.

## Trusted token issuers

External systems can call the API with JWTs they sign themselves (`Authorization: Bearer <jwt>`), acting as a service account. Nothing is trusted by default; each issuer under **Service Accounts → Trusted Token Issuers** names:

- the exact **issuer** (`iss`, https) and **audience** (`aud`): a value only these tokens carry. An audience that is a sign-in provider's client ID is refused, and tokens with a `nonce` (as OpenID Connect ID tokens have) are refused, so sign-in ID tokens can never be used as API credentials;
- where its **keys** come from: a JWKS URL, the issuer's OpenID discovery document, or a static JWKS of public keys. Fetched keys are cached for an hour and fetched again (at most once a minute) when a token names a key ID the cache does not have, so the issuer can rotate keys;
- the **algorithms** it may use (RS256 and ES256 by default; never `none` or HMAC);
- the **longest token life** (1–1440 minutes): `exp` and `iat` are required, `nbf` is honoured, with a minute of clock skew;
- **rules**, in order: a subject (exact, or a prefix ending in `*`) and claim conditions (equals, contains, present) decide which service account a token acts as, optionally at a lower role.

A token that matches no rule, or whose service account is suspended or expired, is refused. **Revocations** refuse one token (`jti`) or every token of a subject until a time. **Test a token** shows which rule and account a token maps to, with its claims redacted, without using it. Requests from tokens are never raised by permissions above their role, and never reach account security operations.

## CI/CD workload federation

GitHub Actions and GitLab CI issue short-lived OIDC tokens to pipelines. A **GitHub** or **GitLab** issuer trusts them for chosen repositories:

| Condition | GitHub (`token.actions.githubusercontent.com`) | GitLab (`gitlab.com` or your instance) |
| --- | --- | --- |
| Repository | `repository` (owner/name) | `project_path` |
| Refs, such as `refs/heads/main`, `refs/tags/v*` | `ref` | `ref` with `ref_type` |
| Environments | `environment` | `environment` |
| Pull and merge requests (refused unless allowed) | `event_name` `pull_request`, `pull_request_target` | `pipeline_source` `merge_request_event` |
| Protected refs only (optional) | — | `ref_protected` |

Pull-request and merge-request pipelines can run code from forks, so they are refused unless a rule explicitly allows them.

A pipeline trades its token once for a short-lived key, then uses the key as usual (`WMI_API_KEY` for `wmi`):

```yaml
# GitHub Actions
permissions:
  id-token: write
steps:
  - run: |
      TOKEN=$(curl -sS -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=https://wmi.example.com" | jq -r .value)
      KEY=$(curl -sS -X POST -H 'Content-Type: application/json' -H 'X-WMI-Request: 1' \
        -d "{\"token\":\"$TOKEN\"}" https://wmi.example.com/api/auth/federation/token | jq -r .key)
      echo "::add-mask::$KEY"
      WMI_URL=https://wmi.example.com WMI_API_KEY=$KEY wmi stacks deploy production
```

`POST /api/auth/federation/token` accepts each token once (by its `jti`) and issues a key of the service account its rule names, lasting at most the issuer's exchange time (1–60 minutes, 15 by default), the requested `minutes` and the token's own expiry. Exchanges are rate-limited per address and audited. In a job with `wmi`, `WMI_API_KEY=$(wmi ci-token)` does the exchange with the token in `WMI_ID_TOKEN`; the [GitLab CI components](MANAGE-FROM-CODE.md#gitlab-ci) use it. Revoking a subject or token also removes the keys exchanged from it, and removing the issuer removes all of them.

## Who can do what

- **Who Can Access** (a tab of Identity & Access) shows who can reach a resource. A person's page lists their groups (with where each membership comes from), every permission and right with its source and expiry, and the super administrator and DevOps switches. `GET /api/iam/users/me/effective` gives anyone their own.
- `GET /api/iam/access?kind=server&id=…` lists everyone who can reach one resource, their level, specific permissions and where each comes from.
- To check one person and one operation, choose **An operation** on the same tab, find the operation and use **Check One Person**: pick the person and, where the operation is on one item, the item. The answer is **allowed** or **denied**, the rule that decided it, where the person has it from and, for a denied operation, what would allow it. Core asks the same checks a real request takes and runs nothing. The rules are:
  - **Role**: the person's role is enough.
  - **Right**: a [right](#rights) allows it.
  - **Permission**: a [resource permission](#resource-permissions) allows it.
  - **Workspace Role**: their role in a workspace allows it.
  - **Filtered List**: the list opens and shows only what they may read.
  - **Separation of Duties** or **Resource Mode**: the [mode](#modes) refuses what the role alone would allow.
  - **Account Status**: the account is suspended, expired or not active.
  - **No rule allows it**: nothing gives them the operation.
- An operation can still ask for more when it runs, such as a recent sign-in or an Approval.
- The **Permissions** tab can be searched by person, group or resource, and narrowed to people or groups and to one kind.
- Every change to groups, members, permissions, templates, assignments and settings is audited with before and after values, and rotates the session tokens of the people it reaches (not the person making it).

## API

| Operation | Purpose |
| --- | --- |
| `GET`/`PUT /api/iam/settings` | Mode, transparent mode, separation of duties |
| `GET /api/iam/catalog` | Kinds, levels, specific permissions and rights |
| `GET /api/iam/principals?name=…&kind=…` | An account (`user`, the default) or `group` by its exact name |
| `GET`/`POST /api/iam/groups`, `PUT`/`DELETE …/{id}` | Groups |
| `GET …/{id}/members`, `PUT`/`DELETE …/{id}/members/{user}` | Manual members |
| `GET`/`POST /api/iam/permissions`, `DELETE …/{id}` | Permissions |
| `GET`/`POST /api/iam/roles`, `PUT`/`DELETE …/{id}`, `POST …/{id}/assignments`, `DELETE …/{id}/assignments/{principal}` | Role templates |
| `PUT /api/iam/users/{id}/super-admin`, `PUT …/devops`, `GET …/effective` | People |
| `GET /api/iam/access` | Who can reach a resource |
| `GET /api/iam/users/{id}/trace?method=…&path=…` | Whether a person may do an operation, and the rule that decided it; `server` names the Server a new item would go on |
| `GET`/`POST /api/iam/service-accounts`, `PUT …/{id}`, `GET`/`POST …/{id}/keys`, `POST …/{id}/keys/{key}/rotate`, `DELETE …/{id}/keys/{key}` | Service accounts and their keys |
| `GET`/`POST /api/iam/jwt-issuers`, `PUT`/`DELETE …/{id}`, `POST …/{id}/test`, `GET`/`POST …/{id}/revocations` | Trusted token issuers |
| `POST /api/auth/federation/token` | Exchange a CI token for a key (public) |

These need a browser session (not an API key or token) and, for changes, a sign-in within five minutes, except for [keys that manage access](#keys-that-manage-access); the exchange is public and authenticates with the token itself.

## Limits

- Resource kinds are those listed above. Workspace items (Actions, Flows, apps, Procedures and Schedules in workspaces) follow their [workspace roles and folder and item permissions](WORKSPACES.md#who-can-do-what); Procedures take the higher of both.
- A raised request checks the servers its body names in `environmentId`, `targetEnvironmentId`, `serverId`, `environmentIds` and `environments`; other references are checked by the module as for an administrator.
- [Guest accounts](APPS.md#guests) are outside these permissions: they keep the viewer role and reach only the apps that admit them.
- Background work that runs as a saved owner (automation, fleets) still needs that owner to be an administrator. Schedules and HTTP routes of Flows and Actions run as their owner raised for that one item ([Schedules](SCHEDULES.md
