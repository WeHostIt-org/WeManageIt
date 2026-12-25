# Tenants

Tenants let one WeManageIt installation serve several customers or teams, each with its own people, sign-in address, security policy and audit trail. The people who run the installation are the **platform**; everyone else belongs to one or more tenants and never sees the platform or another tenant.

Tenancy is off until you turn it on. Until then, and until you create a tenant, nothing changes: everyone signs in and works as before, as the platform's people.

A tenant's members see their tenant's overview, members, invitations, activity and security policy, their own notifications and API keys for the tenant, and the sections their owners chose for them. Pages update themselves when something in the tenant changes; they never hear about changes in another tenant or on the platform. Servers, stacks and the rest of WeManageIt become available inside tenants as each part is made tenant-aware in later releases; until then they do not exist for a tenant's members, in the pages or the API. The engineering record is [TENANCY.md](TENANCY.md).

## Who Can Do What

| Who | What |
| --- | --- |
| Platform staff with the **Tenant Administration** right (administrators have it unless duties are separated) | Turn tenancy on, create, edit, suspend, resume, archive and export tenants, manage any tenant's members and invitations, offer servers to tenants |
| Platform staff with the **Tenant Support Access** right | Enter a tenant for a limited time, with a reason the tenant sees |
| Platform staff with the **Tenant Plans and Quotas** right | Create and change plans, set each tenant's plan and limits, read every tenant's usage |
| Platform staff with the **Tenant Billing Links** right | Link tenants to an outside billing system, export usage for billing, turn billing signals and automatic suspension on or off, and hold or clear a tenant's overdue status |
| **Tenant Owner** | Everything about their tenant, including other owners and which sections each role sees |
| **Tenant Admin** | Members, invitations, the security policy, sections, links and announcements, secrets, branding and domains of their tenant; not owners |
| **Operator** | Read their tenant's overview and members; their own notifications; API keys that read and change |
| **Billing** | Read their tenant's overview, members, servers, logs, metrics, usage and billing status; their own notifications; read-only API keys |
| **Viewer** | Read their tenant's overview and members; their own notifications; read-only API keys |

Inside a tenant nobody is a platform administrator, whatever their platform role: Owners, Admins and Operators act with operator rights on what the tenant owns, Billing and Viewers read.

An API key made in a tenant never manages it: a key with the operator role acts as an Operator and a viewer key as a Viewer, even when an Owner or Admin made it. Members, invitations, the security policy and sections are changed in the browser. A key follows its maker: when their role is lowered the key is lowered at once, and when they leave the tenant it stops working there.

All four rights are separated from administration when duties are separated ([Permissions](PERMISSIONS.md)): grant them to whoever runs tenants. Platform staff are the people who existed before tenants, and anyone you add the usual ways; people who join through a tenant invitation belong to that tenant only.

## Turn Tenancy On

1. Open **Security & access → Tenants**.
2. Select **Turn On Tenancy**. You may be asked to confirm your sign-in.

Turning it off later stops new tenants from being created. Existing tenants and their members stay as they are.

## Create a Tenant

1. On **Tenants**, select **Create Tenant**.
2. Give it a **Name** and a **Slug**. The slug is the tenant's short name in its sign-in address, `/t/<slug>`: 3 to 40 lower-case letters, digits and single hyphens, starting with a letter. Some names are reserved, such as `admin`, `api`, `www` and `platform`. A slug never changes and is never given to another tenant, even after the tenant is archived.
3. Leave **Invite the First Owner** on to get an invitation link for the tenant's first owner. The link is shown once: copy it and send it to them privately.

## Invitations

An invitation link is for one tenant and one role, works once, and lasts 1 to 30 days (7 by default). It is not tied to an email address: anyone who has the link can use it, so send it privately and revoke it if it leaks. Whoever opens it either creates a new account, which belongs to that tenant only, or, when already signed in, adds the tenant to their own account.

- Platform staff invite from a tenant's **Invitations** tab; Tenant Owners and Tenant Admins from their own **Invitations** tab. Only owners invite owners.
- Revoke an open invitation with **Revoke**.
- Invitations to a suspended tenant cannot be used until it is resumed; archiving a tenant revokes them.

You can also add someone who already has an account: on the tenant's **Members** tab select **Add Member** and give their username. Platform staff added to a tenant stay platform staff. Someone who is already a member keeps their role; change it on the **Members** tab instead.

## Signing In

People can sign in two ways:

- **At the usual address.** After signing in, someone with one tenant goes straight to it; someone with several chooses one; platform staff go to the platform. Switch tenants at any time with the tenant name at the top of the page.
- **At the tenant's own address**, `https://<your instance>/t/<slug>`. Signing in there takes the person straight into that tenant. Someone who is not a member gets the same message as for a wrong password, so the address says nothing about who belongs where. Platform staff can use `/t/platform`.
- **At the tenant's own domain**, when it has one ([Your Own Domain](#your-own-domain)). The sign-in page shows the tenant's name, logo and sign-in text, and only the tenant's members can sign in, with a password and second factor. Single sign-on, passkey-only sign-in and creating an account stay at the usual address.

Inside a tenant, its members see the tenant's own pages: **Overview**, **Servers**, **Stacks**, **Secrets**, **Logs**, **Web Analytics**, **Errors**, **Network** (your own [plan of prefixes, addresses and devices](NETWORK-INVENTORY.md#in-a-tenant)), **Notifications**, **Members**, **ChatOps** and **API Keys** for everyone, and **Invitations**, **Activity**, **Security Policy** and **Sections** for Tenant Owners and Tenant Admins. Overview also shows the links and announcements the tenant's Owners and Admins keep there with **Edit Links** ([Start page](START-PAGE.md#tenants)). **Your Account** holds their password, second factor, passkeys and signed-in sessions. Someone who opens an invitation link while signed out can create an account, or choose **I Already Have an Account**, sign in, and join the tenant straight away. People who belong only to tenants cannot sign in to File Sharing's WebDAV, SFTP or FTP, which serve the platform's shares.

## Getting Started

A new tenant's **Overview** shows its Owners and Admins a **Get Started** list: see the servers your provider offers, run your first Stack, invite your team, require a second factor, add your branding and connect your domain. Each step is ticked from what the tenant has, whoever did it. Steps for sections your provider withheld are left out. **Dismiss Checklist** hides the list for every Owner and Admin of the tenant.

The **Welcome** tab opens by itself at each member's first visit. It says where to start for their role and has a short tour. Owners and Admins write the tenant's own welcome message and links there. See [Welcome page and tours](ONBOARDING.md#in-a-tenant).

## Branding

Tenant Owners and Tenant Admins brand their tenant on its **Branding** tab:

- **Logo**: a PNG or JPEG of up to 256 KB, 16 to 1024 pixels a side and at most eight times as wide as it is tall. It shows beside WeManageIt's mark at the top of your pages and on your domain's sign-in page.
- **Icon**: a square PNG or JPEG, 16 to 512 pixels, shown as the browser tab's icon on your pages.
- **Light theme accent** and **Dark theme accent**: the colour of links in each theme (focus rings, checked controls, tabs and buttons keep WeManageIt's own colours), as `#rrggbb`. Each must reach a contrast of 4.5:1 on every background of its theme, so text stays readable; the tab says by how much a colour falls short. Leave one empty to keep WeManageIt's.
- **Sign-in text**: up to 500 characters of plain text for your domain's sign-in page, such as who to ask for access. Control characters and invisible formatting characters (such as right-to-left overrides) are refused.

Images are checked and stored again as PNG; anything else is refused. Changes need a recent sign-in in the browser and are recorded in your **Activity**. The tenant's name is the one your provider gave it, and WeManageIt's own name always stays. Branding shows only to your members and on your own domain, never on the usual sign-in page or at `/t/<slug>`. Your provider can withhold Branding; it then shows nowhere.

## Your Own Domain

Tenant Owners and Tenant Admins can give their members their own address for WeManageIt, such as `panel.example.com`, on the **Domains** tab:

1. Ask your provider to route the domain to WeManageIt with TLS. Your provider decides whether and how.
2. Select **Add Domain** and give the domain. You can have up to 5.
3. At your DNS provider, add the TXT record the tab shows: the name `_wemanageit-tenant.<domain>` with the value `wmi-tenant=…`.
4. Select **Verify**. DNS changes can take a while to appear; try again later if the record is not found yet.

Once verified, everything at that domain is your tenant: people sign in there as your members only, and every page and API request there acts in your tenant, whatever else it names. Only the pages, sign-in and the API work there. **Remove** disconnects a domain at once; adding it again needs a new record. A domain that another tenant, or your provider, already uses cannot be connected, nor can a name under or above your provider's own address, or a shared suffix such as `co.uk` or `github.io`.

A sign-in on your domain works on that domain only: the same browser session does not open the usual address or another domain, and it ends when the domain is removed or disconnected.

Only your members use your domain:

- People who work for your provider (platform staff) cannot use it at all, even when they are also your members, and your provider's support access works at the usual address only.
- People who also belong to other tenants need a second factor (an authenticator app or a passkey) to use your domain. Without one they see a message asking them to set one up at the usual address.
- Nobody changes their password, second factors, passkeys or recovery codes on your domain: do that at the usual address. Whoever controls a domain's DNS could point it at a copy of these pages.

**Keep the TXT record.** WeManageIt checks it again every day. If it is missing or wrong, your Owners and Admins and your provider are told, and the Domains tab shows since when it has failed. If it is still missing 7 days after the first failure, the domain is disconnected: it goes back to waiting for verification, and nothing else is removed. Put the record back and select **Verify** to connect it again.

**Names that need approval.** An internationalised name (one with letters outside a to z, which can look like another name) or a name that looks like your provider's own address, or holds it in any part (such as `provider-login.example.org`), waits for your provider's approval as well as its TXT record; the tab says so. Your provider approves it on your tenant's **Domains** tab.

Platform staff see each tenant's domains, removed ones included, on its **Domains** tab in **Security & access → Tenants**, and can **Disconnect** one; withholding the Domains section disconnects them all. A domain that waits for approval shows why, with **Approve** (a recent sign-in is needed): check that the name is not meant to pass for your own address or another organisation's before approving it. Route only domains shown as verified to WeManageIt in your reverse proxy, with the Host header unchanged; do not route other names to WeManageIt (no catch-all route or on-demand certificates), since any other name is served as the usual address. WeManageIt reads the Host header only, never `X-Forwarded-Host`, and issues no certificates for tenant domains.

## Notifications

The **Notifications** tab is your inbox in this tenant: mark items read or unread, archive them, or mark everything read. Notifications of another tenant you belong to show only in that tenant, and the platform's only on the platform.

## Servers

The **Servers** tab lists the servers your provider offers your tenant: **Shared** ones, where other tenants run work too, and **Dedicated** ones, for your tenant alone. Each shows whether its agent is connected and whether it can run your work yet. Select a server to see your own containers on it: their names, images, state, Compose project and ports. Other tenants' containers and the provider's own never show, and nothing about the server itself (its address, operating system or what else runs there) is shown. A server that is not offered to your tenant answers **Server not found**, exactly as one that does not exist.

Operators, Admins and Owners can also act on their containers there:

- **Start**, **Stop** and **Restart** a container.
- **Remove** a container: type its name to confirm. Choose **Also Remove Its Volumes** to remove the named volumes it uses as well; a volume another container still uses is kept.
- **New Container**: a name, an image that is already on the server, memory, CPU and process limits (all required), and optionally published ports (1024 and above), environment variables, a command, a restart policy, a network and named volumes. WeManageIt makes the network and volumes for your tenant when they do not exist yet, then creates and starts the container.

Your provider may cap, per server, how many containers your tenant has there, the total memory and CPU they may use, and the disk your containers and volumes take. Once your tenant reaches its disk cap on a server, new containers and Stack deploys there are refused until you remove containers or volumes. Disk use is measured again at most every few minutes while you are under the cap, and at once when you are at or over it. A container or Stack that would pass a cap is refused with a message saying which one; stopped containers count too. Your provider may also pause changes on a server for a while (for maintenance); actions are then refused until the pause ends.

Images are not downloaded for tenants: use the images your provider has put on the server, and ask them for others.

Your containers' networks reach the internet, but not the server's own addresses and services, private network ranges (other tenants' and your provider's containers, the provider's local network) or the cloud's instance metadata service. DNS works as usual. Your containers' logs are rotated: if you set no logging, WeManageIt keeps at most three files of 10 MB for each container; you may choose up to ten files of 100 MB (the `json-file` driver with `max-size`, or the `local` driver).

## Stacks

The **Stacks** tab lists your Compose Stacks, by server, with their services. Viewers and Billing members can open a Stack to read its Compose file. Operators, Admins and Owners can:

- **New Stack**: choose a server, a name and paste a Compose file. WeManageIt checks the file, saves it and deploys it.
- **Install App**: install one of the apps your provider offers, with its settings. The server needs the app's images already; the form names them. It becomes a Stack like the others. Shown only when your provider offers apps.
- **Edit**: change the Compose file and deploy it again.
- **Deploy**, **Start**, **Stop** and **Restart** a Stack.
- **Remove** a Stack: type its name to confirm. This takes its containers and networks down and forgets the Stack; choose **Also Remove Its Volumes** to remove its named volumes too.

A Stack's Compose file is checked before anything runs. Every service needs `mem_limit`, `cpus` and `pids_limit` (or the same under `deploy.resources.limits`), and must use an image already on the server. These are refused: host paths and the Docker socket as volumes, privileged services, added capabilities (`NET_RAW` included: WeManageIt drops it from every service), devices and GPUs, host networking and the server's other namespaces, security options, sysctls and ulimits, other runtimes, ports below 1024 or on one of the server's addresses, ports another container already publishes, external networks and volumes, `extends`, `include`, `build`, `env_file`, secrets and configs, a project `name`, labels starting with `io.wemanageit.` or `com.docker.`, and labels of reverse proxies, schedulers and updaters (`traefik.`, `caddy`, `swag`, `com.github.nginx-proxy.`, `ofelia.`, `com.centurylinklabs.watchtower.`, `sablier.`), YAML anchors, merge keys, duplicate keys and tags, variables other than [secrets](#secrets) (write a dollar sign as `$$`), environment variables without a value, volume subpaths, health checks more often than once a second, a process limit above 100,000, more than 100 containers in one file (replicas together) and more than 100 published ports (ports the server chooses and replicas included). Your tenant has at most 8 networks on one server. Containers created on the Servers tab follow the same rules. A refused file is not saved, and the message says what to change. Stacks your provider made with other sources (bundles, files on the server or Git) are not shown in your tenant.

## Secrets

The **Secrets** tab holds your tenant's passwords, tokens and keys. Every member sees their names, what uses them and when they last changed. Nobody sees a value in the list, and your provider's secrets and other tenants' are never listed or usable here.

Owners and Admins can:

- **Create Secret**: give a name and a purpose, then enter a value or have a random one generated. A generated value is not shown. A tenant keeps up to 200 secrets of at most 32 KB each.
- **Edit Secret**: change the purpose or the value. The name stays, because Stacks refer to it.
- **Reveal**: see the value, after a recent sign-in and with a written reason. Who asked, when and why are recorded in **Activity**, never the value. The value hides itself after 30 seconds.
- **Require a Second Admin to Reveal**: every reveal then waits until another Owner or Admin approves it on this tab. The person who asked opens the value once, within 15 minutes of the approval. An unanswered request expires after a day. One Owner or Admin alone cannot turn it off: give a reason, and another one approves the request on this tab. If there is no other active Owner or Admin, it is turned off at once. Every Owner and Admin gets a notification when it is turned off.
- **Delete Secret**: only when no Stack uses it. Type its name to confirm.

To use a secret in a Stack, write its name as the value of an environment variable:

```yaml
services:
  shop:
    environment:
      DB_PASSWORD: ${secret:DB_PASSWORD}
```

The Compose file keeps the reference. WeManageIt puts the value in only while it deploys the Stack, and removes it from the output and errors it shows, also where a program escaped it for JSON, YAML or a shell. References work in `environment` and nowhere else in the file. A Stack that names a secret you do not have is refused. After you change a value, deploy the Stacks that use it.

Operators can put any of the tenant's secrets in a Stack, and what runs in the Stack can read them. Make someone an Operator only if they may use the secrets. Secrets cannot be changed or revealed with an API key.
## Logs

The **Logs** tab searches the lines your containers wrote, newest first, on the servers offered to your tenant. Narrow it by server, by container or by text, and choose how far back to look (up to seven days). Only your own containers' lines are ever read: WeManageIt adds the filter itself, from which tenant created each container, and never from anything a container writes. Logs show only when your provider has Observe turned on.

For scripts, `GET /api/tenant/metrics?query=<PromQL>` returns your containers' metrics (such as CPU and memory) the same way: the filter to your containers is added to every part of the query, and queries that could reach anything else are refused. A query may cover up to seven days and run for up to 30 seconds; one that would need too much work (a very long window at a fine step, for example) is refused with a message saying so: use a shorter range, a larger step or a shorter window.

Logs and metrics stay with the servers offered to your tenant: when a server stops being offered, its lines and series no longer show, and they show again if it is offered once more.

## API Keys

On the **API Keys** tab, make a key for a script or tool that works with this tenant: give it a name, choose **Read Only** or **Read and Change** (Operators, Admins and Owners), and how many days it lasts (1 to 365). The key is shown once. A key made in a tenant works in that tenant only and never does more than your role there allows. Revoke a key with **Revoke**. Making a key needs a recent sign-in.

## Sections

Tenant Owners and Tenant Admins choose, on the **Sections** tab, which sections Operators, Billing members and Viewers see. Overview, Sections and Your Account are always shown, and Invitations, Activity and Security Policy are only ever for Owners and Admins. Hiding a section tidies the view; it does not take away what the role may do.

Platform staff can also **withhold** sections from a tenant, on the tenant's **Sections** tab in **Security & access → Tenants**. A withheld section is gone for every member of that tenant, Owners included, in the pages and the API. Withholding needs a recent sign-in, and both the platform's and the tenant's Activity record it.

## Members and Roles

On the **Members** tab, change someone's role or remove them. A tenant always keeps at least one owner. Removing someone takes them out of the tenant on their next click; someone removed from their only tenant is signed out everywhere. The record of their membership is kept; how far they were with the welcome page and tours here is deleted.

## Security Policy

Tenant Owners and Tenant Admins set their tenant's policy on its **Security Policy** tab:

- **Require a Second Factor**: members without an authenticator app or passkey can only set one up until they have.
- **Session Lifetime**: sign members out after this many hours (1 to 720). Leave it at 0 to keep the platform's.
- **Allowed Networks**: up to 50 addresses or networks, such as `203.0.113.0/24`. Members elsewhere are refused; they can still switch to another of their tenants. Your own address must be on the list when you save it.

The policy applies to every member from their next request.

## Suspend and Resume

Suspend a tenant (for example, an unpaid invoice) from its page with **Suspend**, giving a reason its members will see. From the next click of every open session the tenant is read-only: members can look but not change anything, including their notifications, API keys and sections, and its servers and running work keep going. API keys made in the tenant still read. **Resume** makes it active again.

## Archive

Archive closes a tenant for good: nobody can enter it, its invitations are revoked, support access ends and its members leave it. Its work stops: its Flows, Schedules, queued executions and infrastructure code runs no longer run, whatever triggers them, no task of it reaches any server, and its running containers are stopped on every server, within a few minutes and again every 15 minutes if one starts again (a server that is offline or under a Change Calendar freeze is stopped once it can be). Nothing is deleted: Flows, containers, volumes, Stacks and their history are kept. Choose how long its data is kept (30 to 3650 days, 90 by default) and type the tenant's slug to confirm. Archiving needs a recent sign-in in the browser.

## Export

**Export** downloads a JSON file with the tenant, its members, invitations (never their links), security policy, support access and activity.

## Support Access

To help a tenant, platform staff with the Tenant Support Access right select **Support Access** on the tenant's page, choose how long (15 minutes to 8 hours) and give a reason, then **Enter Tenant**. Support access is read-only: you see what the tenant's Viewers see and change nothing. A banner shows while you are inside, with **End Support Access**. The tenant's owners and admins see who entered, why and until when in their **Activity**. Support access is not held to the tenant's network list or session lifetime; it is recorded instead. It works only after **Enter Tenant**, so the tenant always sees when it was used.

## Plans, Quotas and Usage

A **plan** is a named set of limits you give tenants. For each quantity it has a **warning level**, which tells the tenant's owners and the platform, and a **limit**, past which new ones are refused. A tenant can also have its own limits, which replace its plan's for those quantities. A tenant with no plan and no limits of its own has no limits, and the platform never has any.

| Quantity | At the limit |
| --- | --- |
| Members, Servers, Stacks, Flows, API Keys | New ones are refused, from every page, the API, imports and restores from the trash. Restoring a database snapshot of WeManageIt loads everything in it |
| Flow Runs per Month | New runs are refused until the month ends (UTC) |
| API Requests per Minute | Requests answer 429 until the minute ends, on each WeManageIt server. Only requests WeManageIt lets through count; your support access is never limited |
| Error Events per Month | Further errors of the tenant's applications are refused until the month ends (UTC) |
| Web Analytics Events per Month | Further visits and events of the tenant's sites are not counted until the month ends (UTC) |
| Source Map Storage, Imported Web Analytics Rows | A source map or an import that would pass it is refused; without a limit here, the platform's own under **Platform Limits** on the Errors and Web Analytics pages applies. Source maps are in bytes |
| Backup Storage, AI Tokens per Month, Signed-In Sessions | Owners and the platform are told; nothing is refused |
| Containers per Server, Container Memory per Server, Container CPUs per Server, Container Disk per Server | A new container, or a Stack deployed, that would pass the cap on that server is refused; for disk, once the tenant's containers and volumes there take the limit, new ones are refused. These have a limit only, no warning level, and are counted on each server when the tenant makes a change there, so the Usage tabs do not show them. Memory and disk are in bytes and CPUs in thousandths of a CPU |

Lowering a limit below what a tenant uses never removes or stops anything: what exists keeps running, and only new ones are refused. If WeManageIt could not put a limit in place in its database (for example while the database was busy at start), **Instance Health** warns until a restart does.

To set them, open **Security & access → Tenants**:

- **Plans**: create a plan, or open one to change it. Tenants on a plan get its new limits at once, and their Activity records it. Archive a plan to stop offering it: tenants already on it keep it and its limits until you give them another. Plans are never deleted.
- **Usage**: the tenants using most of each quantity, with their limits.
- A tenant's **Quota** tab: its plan, its own limits and its use. **Change Plan and Limits** needs a recent sign-in, and both trails record it.

Use is counted from what each tenant has, every 15 minutes, and kept for 400 days. When a tenant first reaches a warning level or a limit, its Owners get a notification in the tenant, and platform administrators get a **Tenant Quota Reached** notification ([Notifications](NOTIFICATIONS.md)).

Inside a tenant, Owners, Admins and Billing members see the **Usage** tab: the plan's name, each quantity's use against its limits, and the last 90 days. They never see other tenants. Billing systems read `GET /api/tenancy/usage/daily` or the usage export below; WeManageIt itself holds no prices or invoices.

## Billing

WeManageIt does not bill. A billing system you choose prices usage and collects payment; WeManageIt holds no prices, invoices or payment details. Platform staff with the **Tenant Billing Links** right connect the two on the **Billing** tab of the Tenants page and on each tenant's **Billing** tab. The billing system's side is described in [Connecting a billing system](BILLING-INTEGRATION.md).

- **Edit Link** on a tenant's Billing tab stores the billing system's customer reference (and subscription reference, if any) for the tenant and gives it a link ID. References are identifiers, never names or addresses, and no two tenants share them. Plans are still set on the Quota tab.
- **Usage export**: `GET /api/tenancy/billing/usage?month=2026-11` gives each tenant's usage for the month, by ID and link, in numbers only. A platform staff API key may read it.
- **Billing signals**: the billing system tells WeManageIt that a tenant is paid up, overdue or cancelled with a signed request. Cancelled is treated like overdue: the same grace period, then read-only, never deleted; plan changes stay yours. **Accept Signals From** in **Edit Settings** can limit signals to the billing system's addresses. **Make Secret** shows the signing secret once; **Edit Settings** turns signals on. If the secret may have leaked, turn signals off, make a new secret (made while signals are off, it replaces the old one at once), and turn them on again. Unsigned, stale, repeated or unknown signals change nothing.
- **Automatic suspension** is off until you turn it on in **Edit Settings**. Then a tenant overdue for longer than the grace period (14 days unless you change it, 1 to 90) is suspended as by hand: read-only, with its servers and running work still going, and nothing deleted. Its members see "Payment overdue since" and the date, and platform administrators are notified. Turning it on, or shortening the grace period while it is on, starts every grace period again from that moment, so nobody is suspended the day you turn it on; each tenant's Billing tab shows when it would be. At most 10 tenants are suspended automatically in 24 hours (the **Brake** in **Edit Settings**, 1 to 1000): if more are due, the rest wait and you get a critical alert, because a billing system that suddenly marks many tenants overdue is more likely broken or compromised. Check it first.
- **Billing webhook**: WeManageIt can tell the billing system, with signed requests to its https address, when a linked tenant's billing or tenant status changes and when each month's usage is complete. **Make Webhook Secret** shows its own secret once; **Edit Webhook** sets the address and turns it on. Undelivered events are tried 10 times over about a day and a half, then you are alerted.
- **Override**: **Hold** postpones automatic suspension for 1 to 90 days, **Mark Current** clears the overdue status, and **Resume** on the tenant works as always. Each resumes a tenant billing suspended, needs a reason and is recorded in both trails. A suspension you made for another reason is never lifted by billing.

Inside a tenant, Owners, Admins and Billing members see the **Billing** tab, read-only: the plan's name, whether billing is current, overdue or cancelled, and from when the tenant would become read-only. They never see references or other tenants. The platform can withhold the tab like any section.

## Servers for Tenants

A server takes no tenant work until platform staff with **Tenant Administration** offer it, on the **Servers** tab of the Tenants page:

- **Platform Only**: the default for a server nobody has offered. No tenant work runs on it.
- **Offered to Tenants**: dedicated to one tenant, which you choose. Only that tenant runs work there. This is the default way to offer a server; use it for tenants that need private images, fixed ports or guaranteed capacity.
- **Share Between Tenants**: tick it to let every tenant run work on the server instead. Tenants then share one kernel, disk and image cache: a container escape would reach every tenant on the server.

On every offered server, shared or dedicated, each tenant's containers, networks and volumes are named and labelled for it, every container must set memory, CPU and process limits and a bounded log size (WeManageIt sets 3 files of 10 MB when the tenant sets none), and anything that reaches the server itself (privileged containers, host paths, the Docker socket, host networking, devices, extra capabilities, other tenants' objects) is refused; tenant containers run without `NET_RAW`, so they cannot forge addresses. The agent also fences tenant networks off: tenant containers cannot reach the server's own addresses and services, private ranges (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 and their IPv6 counterpart), other tenants' networks and every container network on the server, or link-local and cloud metadata addresses (169.254.169.254, 168.63.129.16 and the like); DNS to the server's own resolvers and IPv6 neighbour discovery still work. The fence is an nftables table of the agent's own, `wmi_tenants`, so it needs `nft` on the server, the agent's `-host-root` and the server's own network namespace (the native agent, or a container with `network_mode: host`, `pid: host` and `NET_ADMIN`): an agent without them takes no tenant work. After a reboot, containers that restart on their own run unfenced until the agent starts and loads the fence; connections they opened then are cut once it does. The **Container Disk per Server** limit in a plan caps the disk a tenant's containers and volumes take on each server. See the threat model in [TENANCY.md](TENANCY.md#shared-nodes-threat-model-tn5).

**Tenant Shares** (on a shared server): give each tenant a share of the server, as at most so many containers, so much container memory, so many CPUs and so much disk there. A tenant's limit on the server is then the lower of its plan's limit per server and its share. A share is a fixed ceiling: what one tenant leaves unused is not lent to the others, so no tenant's room depends on what the others run. Leave a field empty for no share of that kind. Shares apply only while the server is shared and come back if it is shared again; each change needs a recent sign-in and is recorded in the platform's trail and the tenant's Activity.

Before saving, WeManageIt asks the server's agent what runs there, so the server must be online. A server with another tenant's containers cannot be dedicated. Ending a dedication, or taking a server back, while tenant containers run there asks you to type the server's name; those containers keep running. Each change needs a recent sign-in and is recorded in the platform's trail and in the Activity of a tenant that gains or loses a dedication.

Tenant containers run only from images already on the server: tenants cannot pull images, so a tenant cannot make a server fetch from an internal address, and the platform's registry credentials never reach a tenant's work. Pull the images a tenant needs as the platform first.

A tenant's changes on a server follow the **Change Calendar**: while a freeze that blocks or asks for approval covers the server, the tenant's container and Stack actions there are refused (tenants cannot ask for approvals). A freeze in warning mode lets them through.

Tenant work goes only to servers whose agent enforces the tenant rules; the Servers tab marks older agents, and agents run without `-host-root`, **Needs an upgrade for tenants**. Upgrade the agent and run it with `-host-root`, in the server's network namespace, on a server that has `nft`.

## Activity

Every change to a tenant is recorded twice: in the platform's audit trail and in the tenant's own **Activity**, which its Owners and Admins read. A tenant's Activity never names another tenant.

## From the Command Line

Platform staff can list, create, suspend, resume, invite to and export tenants, and list a tenant's sections (`wmi tenant sections <tenant>`), read a tenant's usage (`wmi tenant usage <tenant>`) and list plans (`wmi tenant plans`), with `wmi tenant` and an API key made on the platform ([CLI](CLI.md)). A key made inside a tenant acts in that tenant only.

## API

Every action is in the API ([API.md](API.md), `GET /api/openapi.json`): `/api/tenants…` for platform staff, `/api/tenant…` for a tenant's own pages, and `/api/tenancy/…` for choosing a tenant, accepting invitations and a domain's sign-in branding. An API key acts in the tenant it was made in and needs no tenant header; a header naming any other tenant is refused. A browser session may send the `X-WMI-Tenant` header to name a tenant for one request; it is accepted only for tenants the person may enter.
