# Tenants

Tenants let one WeManageIt installation serve several customers or teams, each with its own people, sign-in address, security policy and audit trail. The people who run the installation are the **platform**; everyone else belongs to one or more tenants and never sees the platform or another tenant.

Tenancy is off until you turn it on. Until then, and until you create a tenant, nothing changes: everyone signs in and works as before, as the platform's people.

A tenant's members see their tenant's overview, members, invitations, activity and security policy, their own notifications and API keys for the tenant, and the sections their owners chose for them: servers, stacks, secrets, Flows, plugins, logs, web analytics, errors, network, docs, on-call, a status page, runbooks and more. Pages update themselves when something in the tenant changes; they never hear about changes in another tenant or on the platform. What is not open inside tenants, such as Work, Remote Access, Terminals and Recovery, does not exist for a tenant's members, in the pages or the API. The engineering record is [TENANCY.md](TENANCY.md).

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

These five are built in. A tenant can add [roles of its own](#roles) and give roles through [groups](#groups).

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

Give an email address in **Send the link to** and the link is emailed in the tenant's name ([Email](#email)), up to 50 a day for each tenant. The link is still shown once, so you can send it yourself if the email does not arrive. This needs a mail server and the platform's public address.

## Signing In

People can sign in these ways:

- **At the usual address.** After signing in, someone with one tenant goes straight to it; someone with several chooses one; platform staff go to the platform. Switch tenants at any time with the tenant name at the top of the page.
- **At the tenant's own address**, `https://<your instance>/t/<slug>`. Signing in there takes the person straight into that tenant. Someone who is not a member gets the same message as for a wrong password, so the address says nothing about who belongs where. Platform staff can use `/t/platform`.
- **With the tenant's own identity provider**, when it has one ([Your Own Identity Provider](#your-own-identity-provider)): from the tenant's own address, or by typing a work address on the main page.
- **At the tenant's own domain**, when it has one ([Your Own Domain](#your-own-domain)). The sign-in page shows the tenant's name, logo and sign-in text, and only the tenant's members can sign in, with a password and second factor. Single sign-on, passkey-only sign-in and creating an account stay at the usual address.

Inside a tenant, its members see the tenant's own pages: **Overview**, **Servers**, **Stacks**, **Secrets**, **Flows**, **Plugins**, **Logs**, **Web Analytics**, **Advertising** (what [ads run for you](ADVERTISING.md#show-a-client-their-ads) cost and brought in), **Errors**, **On-Call** (your own [incidents, schedules and paging](INCIDENTS.md#inside-a-tenant)), **Network** (your own [plan of prefixes, addresses and devices](NETWORK-INVENTORY.md#in-a-tenant)), **Docs** (your own [spaces and pages](DOCS-WORKSPACE.md#tenants)), **Status Page** (a [public page for your customers](STATUS-PAGES.md#inside-a-tenant)), **Flows** (your own [automation](#flows)), **Runbooks** (your own [step-by-step guides](RUNBOOKS.md#inside-a-tenant)), **AI Knowledge** (a [search by meaning](AI-ASSISTANT.md#inside-a-tenant) over your Docs, Runbooks and incidents), **Email** (how your [emails and webhooks](#email) look), **Notifications**, **Members**, **ChatOps** and **API Keys** for everyone, and **Invitations**, **Activity**, **Sign-In**, **Security Policy** and **Sections** for Tenant Owners and Tenant Admins. Overview also shows the links and announcements the tenant's Owners and Admins keep there with **Edit Links** ([Start page](START-PAGE.md#tenants)). **Your Account** holds their password, second factor, passkeys and signed-in sessions. Someone who opens an invitation link while signed out can create an account, or choose **I Already Have an Account**, sign in, and join the tenant straight away. People who belong only to tenants cannot sign in to File Sharing's WebDAV, SFTP or FTP, which serve the platform's shares.

## Your Own Identity Provider

On the **Sign-In** page, under **People & Access**, a Tenant Owner connects the identity provider the organization uses, over OpenID Connect or SAML 2.0, beside or instead of the platform's sign-in. Tenant Admins see the page and change nothing on it.

1. Select **Add Identity Provider**, choose the kind, and register the addresses it shows at your provider: the redirect address for OpenID Connect; the ACS address and the entity ID for SAML.
2. Fill in the issuer address, client ID and client secret, or the metadata's address or XML. With an address, the certificates in the metadata stay current.
3. Choose whom it lets in. **New People Join As** makes new people Viewers or Operators, or nobody without an invitation. **Only People With a Verified Email Domain** also asks that the provider give an address in one of your [email domains](#email-domains).
4. Select **Add Provider**, then **Test Sign-In**. The test signs you in at the provider and says who it saw, in which groups, and what someone new like that would become. It changes nothing.
5. Turn on **Your Own Identity Provider** under **Ways to Sign In**. A button for it now shows at `https://<your instance>/t/<slug>`, and on your invitations.

Someone who is a member already keeps their account: they sign in as before and select **Connect** under **Your Account**. An account is never matched by its name or email address. A connected account belongs to this tenant only, so people who are in other tenants too cannot connect theirs.

**Platform Sign-In** can be turned off once your provider was tested or used. Members then have to come in through your provider, from their next click. Tenant Owners can always use the platform's sign-in, so that a broken provider locks nobody out.

**Groups From the Provider** gives a role to everyone in a group, by the group's exact name or ID. Name the claim that lists groups in **Groups Claim**. At each sign-in a person gets the highest role that matches. Groups never make, change or remove a Tenant Owner. Someone whose groups no longer match returns to the role new people get.

Removing the provider signs out the people who came in through it. Their accounts, roles and work stay. The provider's kind, issuer and client ID cannot be changed: another provider could use the same names for other people, so remove it and add it again.

The address must be public. Platform staff can let a tenant's provider be on a private network under **Security & access → Tenants**, the tenant, **Limits and Access**.

### Email Domains

Under **Email Domains**, add the domain of your people's addresses and publish the TXT record shown. It is checked every hour, then every day once it was found. Someone who types an address from a verified domain on the main sign-in page is sent to your provider. A domain belongs to one tenant only. When its record has been gone for 7 days it stops counting; nobody is signed out.

## Getting Started

A new tenant's **Overview** shows its Owners and Admins a **Get Started** list: see the servers your provider offers (or connect your first one), run your first Stack or install an app, invite your team, require a second factor, add your branding and connect your domain. Each step is ticked from what the tenant has, whoever did it. Steps for sections your provider withheld are left out. **Dismiss Checklist** hides the list for every Owner and Admin of the tenant.

The **Welcome** tab opens by itself at each member's first visit. It says where to start for their role and has a short tour. Owners and Admins write the tenant's own welcome message and links there. See [Welcome page and tours](ONBOARDING.md#in-a-tenant).

## Branding

Tenant Owners and Tenant Admins brand their tenant on its **Branding** tab:

- **Logo**: a PNG or JPEG of up to 256 KB, 16 to 1024 pixels a side and at most eight times as wide as it is tall. It shows beside WeManageIt's mark at the top of your pages and on your domain's sign-in page.
- **Icon**: a square PNG or JPEG, 16 to 512 pixels, shown as the browser tab's icon on your pages.
- **Light theme accent** and **Dark theme accent**: the colour of links in each theme (focus rings, checked controls, tabs and buttons keep WeManageIt's own colours), as `#rrggbb`. Each must reach a contrast of 4.5:1 on every background of its theme, so text stays readable; the tab says by how much a colour falls short. Leave one empty to keep WeManageIt's.
- **Sign-in text**: up to 500 characters of plain text for your domain's sign-in page, such as who to ask for access. Control characters and invisible formatting characters (such as right-to-left overrides) are refused.

Images are checked and stored again as PNG; anything else is refused. Changes need a recent sign-in in the browser and are recorded in your **Activity**. The tenant's name is the one your provider gave it, and WeManageIt's own name always stays. Branding shows only to your members and on your own domain, never on the usual sign-in page or at `/t/<slug>`. Your provider can withhold Branding; it then shows nowhere.

## Email

On the **Email** page, under **Settings**, Tenant Owners and Admins decide how the tenant's emails and webhooks look: invitations, and alerts to on-call people.

**Sender.** The sender name is the tenant's, or one you choose. **Replies Go To** is an address in one of your [email domains](#email-domains). The email carries your logo and accent from [Branding](#branding).

**Sent Through** is one of two:

- **The Platform's Mail Server.** The sender reads "Your Name via WeManageIt", from the platform's own address, so nobody mistakes the email for one from your own server.
- **Our Own Mail Server.** Your address, over STARTTLS or TLS only. The platform's allowed outgoing addresses apply, and private addresses are refused. The password is stored encrypted and never shown; changing the server or the user name drops it. If your server fails, alerts still go out through the platform's.

**Wording.** Change the subject and add an opening to each email. An invitation knows `{tenant}` and `{inviter}`, an alert `{tenant}` and `{title}`. The message, its link and the line saying who sent it always stay. **Send Me a Test** sends the email to your account's own address.

**Webhooks.** A webhook from a tenant names it, in the header `X-WMI-Tenant` and in the payload's `tenant`. **Create Signing Key** makes a key, shown once; from then on `X-WMI-Tenant-Signature` is `sha256=` and the HMAC-SHA256 of the body with that key, in hexadecimal. Compare it before you trust a request. **Replace Signing Key** takes effect at once.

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
- **New Container**: a name, an image on the server (or one you may pull), memory, CPU and process limits (all required), and optionally published ports (1024 and above), environment variables, a command, a restart policy, a network and named volumes. WeManageIt makes the network and volumes for your tenant when they do not exist yet, then creates and starts the container.

Your provider may cap, per server, how many containers your tenant has there, the total memory and CPU they may use, and the disk your containers and volumes take. Once your tenant reaches its disk cap on a server, new containers and Stack deploys there are refused until you remove containers or volumes. Disk use is measured again at most every few minutes while you are under the cap, and at once when you are at or over it. A container or Stack that would pass a cap is refused with a message saying which one; stopped containers count too. Your provider may also pause changes on a server for a while (for maintenance); actions are then refused until the pause ends.

Use the images your provider has put on the server. Your provider can also let you pull images from some registries; the Stacks tab then lists them, and WeManageIt pulls an image the server lacks before it creates your container or deploys your Stack. Only images anyone can pull work: no registry sign-in is used. At most 30 images are pulled for your tenant in an hour. For anything else, ask your provider.

### Connect a Server

When your provider allows it, Owners and Admins connect servers of their own:

1. On the **Servers** tab, select **Connect a Server**, give it a name and choose how long the command works.
2. Run the command as root on a Linux server with Docker. It is shown once and connects one server.

The server belongs to your tenant only: it shows as **Your own**, no other tenant can ever be offered it, and it counts against your tenant's limit of servers. When another server already has the name, yours gets your tenant's short name added. Commands nobody used yet are listed above the servers; **Cancel** makes one useless. Your provider runs the platform that manages the server, so its staff can see and change what runs there.

**Remove Server** ends the connection: type the server's name to confirm. What runs on it goes on running, and the agent stays installed until you remove it there.

Your containers' networks reach the internet, but not the server's own addresses and services, private network ranges (other tenants' and your provider's containers, the provider's local network) or the cloud's instance metadata service. DNS works as usual. Your containers' logs are rotated: if you set no logging, WeManageIt keeps at most three files of 10 MB for each container; you may choose up to ten files of 100 MB (the `json-file` driver with `max-size`, or the `local` driver).

## Stacks

The **Stacks** tab lists your Compose Stacks, by server, with their services. Viewers and Billing members can open a Stack to read its Compose file. Operators, Admins and Owners can:

- **New Stack**: choose a server, a name and paste a Compose file. WeManageIt checks the file, saves it and deploys it.
- **Install App**: install one of the apps your provider offers, with its settings. The app's images must be on the server or ones you may pull; the form names them. It becomes a Stack like the others. Shown only when your provider offers apps.
- **Edit**: change the Compose file and deploy it again.
- **Deploy**, **Start**, **Stop** and **Restart** a Stack.
- **Versions**: see whether the registries you may pull from have newer versions of the Stack's images. **Use Newer Versions and Deploy** writes them into the Compose file, leaving the rest as it was, and deploys it. **Pull Same Tags Again and Deploy** is for tags that move, such as `latest`. Images from other registries show **Not Checked**. Viewers see the versions without the two buttons.
- **Remove** a Stack: type its name to confirm. This takes its containers and networks down and forgets the Stack; choose **Also Remove Its Volumes** to remove its named volumes too.

A Stack's Compose file is checked before anything runs. Every service needs `mem_limit`, `cpus` and `pids_limit` (or the same under `deploy.resources.limits`), and must use an image that is on the server or that you may pull. These are refused: host paths and the Docker socket as volumes, privileged services, added capabilities (`NET_RAW` included: WeManageIt drops it from every service), devices and GPUs, host networking and the server's other namespaces, security options, sysctls and ulimits, other runtimes, ports below 1024 or on one of the server's addresses, ports another container already publishes, external networks and volumes, `extends`, `include`, `build`, `env_file`, secrets and configs, a project `name`, labels starting with `io.wemanageit.` or `com.docker.`, and labels of reverse proxies, schedulers and updaters (`traefik.`, `caddy`, `swag`, `com.github.nginx-proxy.`, `ofelia.`, `com.centurylinklabs.watchtower.`, `sablier.`), YAML anchors, merge keys, duplicate keys and tags, variables other than [secrets](#secrets) (write a dollar sign as `$$`), environment variables without a value, volume subpaths, health checks more often than once a second, a process limit above 100,000, more than 100 containers in one file (replicas together) and more than 100 published ports (ports the server chooses and replicas included). Your tenant has at most 8 networks on one server. Containers created on the Servers tab follow the same rules. A refused file is not saved, and the message says what to change. Stacks your provider made with other sources (bundles, files on the server or Git) are not shown in your tenant.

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
## Flows

**Flows** automates your tenant's work: something happens (a schedule, a webhook, a click), and a Flow does its steps. For example:

- restart a Stack every night;
- deploy a Stack when your build server calls the Flow's address;
- check a page of yours every ten minutes, and open an incident when it is wrong.

Select **New Flow**, give it a name and add nodes. Start with what sets it off, then connect what should happen. **Test** tries it with what is on the screen, and **Executions** shows every run with what each node did. A Flow acts as whoever last saved it, so it can do what that member can do and no more.

Owners, Admins and Operators make and run Flows; Viewers read them. What a Flow can hold, and how to sign webhooks and use your Secrets in requests, is in [Flows Inside a Tenant](FLOWS.md#inside-a-tenant).

## Plugins

**Plugins** adds pages for services you use, such as your DNS records or your status checks. Your provider chooses which
ones your tenant has.

- **With settings of your own.** An Owner or Admin opens the plugin, chooses **Add Connection** and types the service's
  address and key. WeManageIt keeps the key encrypted with your tenant's own key and never shows it again. A connection
  reaches public addresses only, and your provider may allow only some.
- **Shared by your provider.** You see the parts your provider gave you, with nothing to set up.

Viewers read a plugin's pages. Operators, Owners and Admins also use its actions; a plugin may keep some for Owners and
Admins. Some plugins let you watch a live console; you cannot type in it. What a plugin changes is in your tenant's **Activity**.

Administrators turn plugins on under **Tenants**, the tenant, **Limits and Access**, **Plugins**. Only a plugin whose
publisher made it for tenants can be turned on ([Plugins Inside Tenants](PLUGINS.md#plugins-inside-tenants-api-24)).
**Choose** gives the tenant parts of a shared connection; each part belongs to one tenant or one workspace. Turning a plugin
off keeps what the tenant set up.

## Metrics

The **Metrics** page draws the CPU, memory and network traffic of your own containers, for the last hour, 6 hours, 24 hours or 7 days. Narrow it to one server. Each chart draws the five busiest containers and says how many it leaves out; **Show Data** lists the numbers. It shows only when your provider has Observe turned on.

## Logs

The **Logs** tab searches the lines your containers wrote, newest first, on the servers offered to your tenant. Narrow it by server, by container or by text, and choose how far back to look (up to seven days). Only your own containers' lines are ever read: WeManageIt adds the filter itself, from which tenant created each container, and never from anything a container writes. Logs show only when your provider has Observe turned on.

For scripts, `GET /api/tenant/metrics?query=<PromQL>` returns your containers' metrics (such as CPU and memory) the same way: the filter to your containers is added to every part of the query, and queries that could reach anything else are refused. A query may cover up to seven days and run for up to 30 seconds; one that would need too much work (a very long window at a fine step, for example) is refused with a message saying so: use a shorter range, a larger step or a shorter window.

### Logs and Metrics You Keep

**Download** on the Logs and Metrics pages saves what the page's server, container and range cover as a file of JSON lines, up to a million lines of logs. Its last line says `"complete": true`; a file without it was cut off, so choose a shorter range and download again.

Owners, Admins and Billing members see on the **Usage** page how long logs and metrics are kept, what arrived today, what a limit kept out, and which metrics have the most series. Owners and Admins can also:

- **Change How Long** they are kept, up to what your plan and your provider allow. Older ones are deleted within an hour.
- **Delete Logs or Metrics** for good: all of them, those of one server or container, or those older than a number of days. It needs your tenant's short name and a recent sign-in, and Activity records it.

When your provider keeps logs and metrics in another system than WeManageIt's own, these are not offered: ask your provider.

Logs and metrics stay with the servers offered to your tenant: when a server stops being offered, its lines and series no longer show, and they show again if it is offered once more.

## API Keys

On the **API Keys** tab, make a key for a script or tool that works with this tenant: give it a name, choose **Read Only** or **Read and Change** (Operators, Admins and Owners), and how many days it lasts (1 to 365). The key is shown once. A key made in a tenant works in that tenant only and never does more than your role there allows. Revoke a key with **Revoke**. Making a key needs a recent sign-in.

Keys made on the platform (**Settings → Your Account → Sign-In and Security**) never work inside a tenant. There, a key with the Administrator role is marked **Platform Admin**.

### AI Tools

An AI tool that speaks the Model Context Protocol (MCP) can work with a tenant. Give it the address shown under **AI Tools** on the API Keys page (`https://<your address>/api/mcp`) and a key made there as the bearer token. It gets this tenant's own tools and no others:

| Tools | Need |
| --- | --- |
| `get_organization` | Any key |
| `list_servers`, `list_containers`, `list_stacks`, `get_stack` | The Servers and Stacks sections |
| `search_logs`, `query_metrics` | The Logs section |
| `list_errors`, `get_error`, `list_sites`, `search_network` | The Errors, Web Analytics and Network sections |
| `container_action`, `stack_action` | A **Read and Change** key whose maker may change Servers and Stacks |

`container_action` and `stack_action` start, stop, restart and deploy at once and appear in Activity; no tool creates or removes anything or reads a secret's value. When the platform stops all AI (its AI kill switch), AI tools stop in every tenant too.

## Search and Quick Access

Press **Ctrl+K** (or **/**) anywhere in the tenant view, or select **Search This Tenant** at the top. With nothing typed it lists your pages. From two letters on it finds pages, servers, containers, Stacks, secrets (names only), Docs pages, Runbooks, incidents, on-call schedules, errors, Web Analytics sites, the network plan and members. Use the arrow keys and Enter, or select a result, to open it.

You find what your own pages would show you and nothing more: a Docs space you may not read, a section hidden from your role and anything outside your tenant never appear, not even as a suggestion. When something cannot be read just now, such as the containers of a server that is offline, the search says which.

Select the star beside a page's title to keep the page under **Quick Access** at the top of the sidebar, and the button beside **Quick Access** to change the order. The list is yours alone and separate in each tenant.

## Sections

Tenant Owners and Tenant Admins choose, on the **Sections** tab, which sections Operators, Billing members and Viewers see. Overview, Sections and Your Account are always shown, and Invitations, Activity and Security Policy are only ever for Owners and Admins. Hiding a section tidies the view; it does not take away what the role may do.

Platform staff can also **withhold** sections from a tenant, on the tenant's **Sections** tab in **Security & access → Tenants**. A withheld section is gone for every member of that tenant, Owners included, in the pages and the API. Withholding needs a recent sign-in, and both the platform's and the tenant's Activity record it.

## Members and Roles

On the **Members** tab, change someone's role or remove them. A tenant always keeps at least one owner. Removing someone takes them out of the tenant on their next click; someone removed from their only tenant is signed out everywhere. The record of their membership is kept; how far they were with the welcome page and tours here is deleted.

## Roles

Owners and Admins make roles of the tenant's own on the **Roles** page, for people who should do less than an Operator or see less than a Viewer. **New Role** asks for a name, the built-in role it is based on (Operator or Viewer), and what it opens:

| Section | Allows at most |
| --- | --- |
| Servers and Stacks | Start, Stop and Update |
| Logs and Metrics | See |
| Secrets | See (the names, as for an Operator) |
| Web Analytics | See |
| Advertising | See |
| Errors | Resolve and Merge |
| Network | Edit |
| Docs | Create Spaces (rules on a space or page still decide who writes in it) |
| On-Call | Open and Handle Incidents, Page People |
| Status Page | Add Services, Post Updates |
| Runbooks | Write and Run |
| Flows | Write and Run |
| Plugins | Use What Changes Things |
| AI Knowledge | See |

A role based on Viewer changes nothing. No role of your own does more than the one it is based on, and none manages the tenant. The overview, the members list and the person's own account are open to every role. When a new kind of section arrives in WeManageIt, it stays closed in the roles you already have.

Your roles appear wherever a role is chosen: for a member, an invitation, a provider group or a group. A change applies from the next click of the people who have the role. A role that is still used cannot be removed. A tenant has at most 50.

## Groups

A group gives its members a role beside their own, on the **Groups** page (Owners and Admins). Each person can then do what their own role and all of their groups allow together, so a group never takes anything away.

- **Role**: Operator, Billing, Viewer or a role of your own. A group never makes someone an Owner or Admin.
- **Applies to**: everything, or some of your servers. On some servers, the group gives its role for those servers' containers, Stacks, logs and metrics, and nothing else. A member whose own role is closed there and who has only such a group sees those servers and no others.
- **Provider group**: the name of a group in [your identity provider](#your-own-identity-provider). Everyone who signs in with it belongs to this group too, without being listed.

Someone who is removed from the tenant leaves its groups. A tenant has at most 100 groups with 1,000 listed members each.

## Security Policy

Tenant Owners and Tenant Admins set their tenant's policy on its **Security Policy** tab:

- **Require a Second Factor**: members without an authenticator app or passkey can only set one up until they have.
- **Session Lifetime**: sign members out after this many hours (1 to 720). Leave it at 0 to keep the platform's.
- **Allowed Networks**: up to 50 addresses or networks, such as `203.0.113.0/24`. Members elsewhere are refused; they can still switch to another of their tenants. Your own address must be on the list when you save it.
- **Shortest Password**: 12 to 64 characters. Leave it at 0 to keep the platform's 12. WeManageIt never keeps how long a password is, so everyone signs in once more after you raise it; someone whose password is too short can only change it until they have. People who sign in through an identity provider are not held to it.
- **Longest API Key Lifetime**: 1 to 365 days. Leave it at 0 to keep the platform's 365. A key made longer ago than this stops working at once, and a new one cannot last longer.
- **Support Access Needs Our Approval**: platform staff can look inside only after an Owner or Admin approves (see [Support Access](#support-access)).

The policy applies to every member from their next request.

## Suspend and Resume

Suspend a tenant (for example, an unpaid invoice) from its page with **Suspend**, giving a reason its members will see. From the next click of every open session the tenant is read-only: members can look but not change anything, including their notifications, API keys and sections, and its servers and running work keep going. API keys made in the tenant still read. **Resume** makes it active again.

## Archive

Archive closes a tenant for good: nobody can enter it, its invitations are revoked, support access ends and its members leave it. Its work stops: its Flows, Schedules, queued executions and infrastructure code runs no longer run, whatever triggers them, no task of it reaches any server, and its running containers are stopped on every server, within a few minutes and again every 15 minutes if one starts again (a server that is offline or under a Change Calendar freeze is stopped once it can be). Nothing is deleted: Flows, containers, volumes, Stacks and their history are kept. Choose how long its data is kept (30 to 3650 days, 90 by default) and type the tenant's slug to confirm. Archiving needs a recent sign-in in the browser. Once the retention has ended, the tenant can be [erased](#erase-a-tenant).

## Health

The **Overview** of a tenant's page shows its health to platform staff: a score out of 100 with what takes points off. Core works it out every hour from what it knows already; **Check Now** does it at once. These take points off: no Owner or only one, members without a second factor, own servers that are offline or have no backup in the last 7 days, limits that are close or reached, many failed Flow runs, services down on its status page, open incidents, domains that no longer pass their check, and an overdue or cancelled bill. Each has a most it can cost. The score changes nothing by itself, and the tenant does not see it.

## A Tenant's Data

Under **Data** on a tenant's page, platform staff who manage tenants make signed zip files of what it has. The tenant's Owners find the same under **Activity** in the tenant, and its Admins can export the Activity there.

- **Export Everything** holds every record of the tenant and every file uploaded to it: `tenant.yaml` sums up its settings, `data/` has a file per kind of record (one JSON object per line), `files/` the uploaded files, `stacks/` the Compose files and `README.txt` says how to read it. Values of Secrets, passwords, tokens and keys are left out. So are logs and metrics, and what is inside containers and volumes: back those up on the server ([Backup Policies](BACKUP-POLICIES.md)).
- **Export Activity** holds the tenant's Activity on the days you choose, for an auditor.

An export is made in the background, kept for 7 days and then deleted. A tenant has at most 5 at a time, of at most 20 GiB each. Making, downloading and deleting one is recorded in the tenant's Activity. Whoever has the file can read what is in it, so keep it safe.

`manifest.json` lists every file with its SHA-256 digest, and `signature.json` signs that list with Core's Ed25519 key. To check a file, compare the digests, then verify the signature over the text `wemanageit-tenant-data`, a line feed and the bytes of `manifest.json`. Compare the public key with the one of an export you got from the same Core before: a file signed by another key was not made there.

## Erase a Tenant

An archived tenant can be erased once its retention has ended: **Erase Tenant** on its page shows what goes, asks for its slug and a recent sign-in, and cannot be undone. Core deletes every record and file of the tenant and its logs and metrics (when this Core keeps them), and destroys its encryption key, so its secrets in older backups of the platform can no longer be read. It goes on in the background and carries on after a restart. Then Core counts again and writes a signed report, which you download from the same place as proof and check like an export.

The report also says what remains: the tenant's name and slug, the platform's own Activity, the accounts of its members, earlier backups of the platform until they expire, and containers and volumes on the servers until you remove them there. The entries of the tenant's own Activity lose their words but keep their time and action, so the audit trail still verifies ([Audit](AUDIT.md#the-chain)).

## Import a Tenant

To move a tenant to another WeManageIt, export everything there, then choose **Import a Tenant** on the Tenants page here. Core checks the file and shows each part and what happens to it before anything is created; then give the name and slug. It becomes a new tenant:

- Members whose email address belongs to an account here join with it. The others get an invitation link, shown once at the end, for you to pass on.
- Settings, Docs with files and versions, Runbooks, On-Call, Flows and the status page are copied. Flows arrive turned off, and the status page unpublished with its checks paused, until you look at them.
- Secrets arrive as names. Type each value again; the last page lists them.
- Servers, Stacks and their volumes are not copied. Connect the servers again, and deploy the Stacks from the Compose files in the export.

A changed or incomplete file is refused. The signature shows that the file is whole, not who made it: import only files from a WeManageIt you trust.

## Support Access

To help a tenant, platform staff with the Tenant Support Access right select **Support Access** on the tenant's page, choose how long (15 minutes to 8 hours) and give a reason, then **Enter Tenant**. Support access is read-only: you see what the tenant's Viewers see and change nothing. A banner shows while you are inside, with **End Support Access**. The tenant's owners and admins see who entered, why and until when in their **Activity**. Support access is not held to the tenant's network list or session lifetime; it is recorded instead. It works only after **Enter Tenant**, so the tenant always sees when it was used.

A tenant can ask to approve it first, in its **Security Policy**. **Enter Tenant** then sends a request instead: the tenant's Owners and Admins see it at the top of every page, with the person, the reason and how long, and choose **Approve** or **Decline**. The time starts when they approve, and a request nobody answers lapses after 24 hours. Under **Platform Support** on the Security Policy page they see past visits and can **End** one at any moment. A suspended tenant can still answer requests.

## Plans, Quotas and Usage

A **plan** is a named set of limits you give tenants. For each quantity it has a **warning level**, which tells the tenant's owners and the platform, and a **limit**, past which new ones are refused. A tenant can also have its own limits, which replace its plan's for those quantities. A tenant with no plan and no limits of its own has no limits, and the platform never has any.

| Quantity | At the limit |
| --- | --- |
| Members, Servers, Stacks, Flows, Plugin Connections, API Keys, Status Page Services | New ones are refused, from every page, the API, imports and restores from the trash. Restoring a database snapshot of WeManageIt loads everything in it |
| Flow Runs per Month | New runs are refused until the month ends (UTC) |
| API Requests per Minute | Requests answer 429 until the minute ends, on each WeManageIt server. Only requests WeManageIt lets through count; your support access is never limited |
| Error Events per Month | Further errors of the tenant's applications are refused until the month ends (UTC) |
| Web Analytics Events per Month | Further visits and events of the tenant's sites are not counted until the month ends (UTC) |
| Source Map Storage, Imported Web Analytics Rows | A source map or an import that would pass it is refused; without a limit here, the platform's own under **Platform Limits** on the Errors and Web Analytics pages applies. Source maps are in bytes |
| Docs File Storage | A file that would pass it is refused until some are removed. In bytes; a file kept on two pages counts twice |
| Flow Runs at Once | Further runs wait in the queue. A Flow that another Flow called runs anyway, because its caller waits for it |
| AI Tokens per Month | AI steps of Flows are refused until the month ends (UTC). A step already running finishes, so use can pass the limit by one step |
| Signed-In Sessions | A new sign-in ends the same person's oldest session. Someone who has none is told the limit is reached. Owners can always sign in |
| Logs per Day | Lines past the limit are not kept until the day ends (UTC). Each WeManageIt server counts for itself and compares notes every 30 seconds, so a burst can pass the limit a little |
| Active Metric Series | New series are not kept; those already kept go on. A series counts until it has been quiet for an hour |
| Days Logs Are Kept, Days Metrics Are Kept | The longest the tenant can keep them. Older ones are deleted every hour |
| Backup Storage | Owners and the platform are told; nothing is refused, so that no backup is ever missed because of a limit |
| Containers per Server, Container Memory per Server, Container CPUs per Server, Container Disk per Server | A new container, or a Stack deployed, that would pass the cap on that server is refused; for disk, once the tenant's containers and volumes there take the limit, new ones are refused. These have a limit only, no warning level, and are counted on each server when the tenant makes a change there, so the Usage tabs do not show them. Memory and disk are in bytes and CPUs in thousandths of a CPU |

Lowering a limit below what a tenant uses never removes or stops anything: what exists keeps running, and only new ones are refused. If WeManageIt could not put a limit in place in its database (for example while the database was busy at start), **Instance Health** warns until a restart does.

Flow runs and other queued work are shared out fairly, with or without limits: when several tenants wait, the one with the fewest running goes first, and priority and age decide only within a tenant's turn. One that queues a thousand runs does not hold up another's.

To set them, open **Security & access → Tenants**:

- **Plans**: create a plan, or open one to change it. Tenants on a plan get its new limits at once, and their Activity records it. Archive a plan to stop offering it: tenants already on it keep it and its limits until you give them another. Plans are never deleted.
- **Usage**: the tenants using most of each quantity, with their limits.
- A tenant's **Quota** tab: its plan, its own limits and its use. **Change Plan and Limits** needs a recent sign-in, and both trails record it.

Use is counted from what each tenant has, every 15 minutes, and kept for 400 days. When a tenant first reaches a warning level or a limit, its Owners get a notification in the tenant, and platform administrators get a **Tenant Quota Reached** notification ([Notifications](NOTIFICATIONS.md)).

Inside a tenant, Owners, Admins and Billing members see the **Usage** tab: the plan's name, each quantity's use against its limits, and the last 90 days. They never see other tenants. Billing systems read `GET /api/tenancy/usage/daily` or the usage export below; WeManageIt itself holds no prices or invoices.

## Resellers

A reseller is a tenant that creates and runs its own customers. Each customer is a tenant of its own, apart from the reseller and from the reseller's other customers. It goes one level deep: a customer can't be a reseller.

Platform staff with **Tenant administration** turn it on, on the tenant's **Reseller** tab: how many customers it may have (archived ones don't count), and which plans it may give. The same tab lists the customers. A tenant that is not a reseller can be moved to one there, or away from it again.

The reseller's Owners and Admins then have a **Customers** page, where they:

- Create a customer, with a plan and a link for its first owner. The link is shown once and lasts 7 days; until someone has joined, **New Owner Link** makes another.
- See each customer's status, plan, use, servers, storage and members.
- Change its name, plan and what it may reach, suspend and resume it, or archive it. Archived customers' data is kept 90 days. A customer the platform or billing suspended can be resumed only by the platform.
- Enter it with [Support Access](#support-access), read-only, with a reason. The customer sees who came and why, approves it first if its Security Policy asks for that, and can end it. The access also ends when the person stops being an Owner or Admin of the reseller, or when the customer is moved.

What holds a customer:

- **Limits.** Its own plan, and the reseller's limits, which the reseller and all its customers share. Usage pages show how much of a reseller's use is its customers'.
- **Access.** It never reaches more than its reseller may: servers of its own, registries, outgoing addresses, private sign-in and plugins' addresses. What the platform later takes from the reseller, its customers lose at once.
- **Sections.** A section withheld from the reseller is withheld from its customers.

Suspending a reseller leaves its customers running; it only stops the reseller from changing them. A reseller with customers can't be archived or stop being a reseller until they are archived or moved.

## Billing

WeManageIt does not bill. A billing system you choose prices usage and collects payment; WeManageIt holds no prices, invoices or payment details. Platform staff with the **Tenant Billing Links** right connect the two on the **Billing** tab of the Tenants page and on each tenant's **Billing** tab. The billing system's side is described in [Connecting a billing system](BILLING-INTEGRATION.md).

- **Edit Link** on a tenant's Billing tab stores the billing system's customer reference (and subscription reference, if any) for the tenant and gives it a link ID. References are identifiers, never names or addresses, and no two tenants share them. Plans are still set on the Quota tab.
- **Usage export**: `GET /api/tenancy/billing/usage?month=2026-11` gives each tenant's usage for the month, by ID and link, in numbers only. A platform staff API key may read it.
- **Billing signals**: the billing system tells WeManageIt that a tenant is paid up, overdue or cancelled with a signed request. Cancelled is treated like overdue: the same grace period, then read-only, never deleted; plan changes stay yours. **Accept Signals From** in **Edit Settings** can limit signals to the billing system's addresses. **Make Secret** shows the signing secret once; **Edit Settings** turns signals on. If the secret may have leaked, turn signals off, make a new secret (made while signals are off, it replaces the old one at once), and turn them on again. Unsigned, stale, repeated or unknown signals change nothing.
- **Automatic suspension** is off until you turn it on in **Edit Settings**. Then a tenant overdue for longer than the grace period (14 days unless you change it, 1 to 90) is suspended as by hand: read-only, with its servers and running work still going, and nothing deleted. Its members see "Payment overdue since" and the date, and platform administrators are notified. Turning it on, or shortening the grace period while it is on, starts every grace period again from that moment, so nobody is suspended the day you turn it on; each tenant's Billing tab shows when it would be. At most 10 tenants are suspended automatically in 24 hours (the **Brake** in **Edit Settings**, 1 to 1000): if more are due, the rest wait and you get a critical alert, because a billing system that suddenly marks many tenants overdue is more likely broken or compromised. Check it first.
- **Reminder to decide**: **Remind Me to Decide After** in **Edit Settings** (off by default, up to 365 days) alerts platform administrators once when a tenant has been suspended for billing that long. The date shows on the tenant's Billing tab and, to its Owners, on their Billing page. WeManageIt never archives or deletes a tenant for an unpaid bill by itself: archive it, which starts the time its data is kept, or hold billing.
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

Tenant containers run only from images on the server. To let WeManageIt pull images for a tenant, open the tenant and list them under **Limits and Access → Images It May Pull**, one per line: `docker.io/library/*` for Docker's own images, `ghcr.io/acme/*` for one organization, or a registry's name alone for all of it. The list starts empty. Pulls use none of your saved registry sign-ins, so private images still have to be pulled as the platform first. List only registries you trust: the server fetches from wherever they point it.

**Outgoing Addresses It May Reach**, in the same place, names the only hosts WeManageIt connects to for the tenant's identity provider and chat connections: `login.example.com`, an IP address, or `*.example.com` for every name below a domain. Empty allows every public address. Private addresses are refused either way, except an identity provider's where you allow it.

**Servers of Its Own**, in the same place, lets the tenant connect servers itself ([Connect a Server](#connect-a-server)). Such a server appears on your Servers page like any other, and you can also make an onboarding key for one tenant through the API (`forTenant`). It can be taken back from the tenant (**Platform Only**) but never offered to another: its identity names the tenant. To use it elsewhere, revoke it and enroll it again.

A tenant's changes on a server follow the **Change Calendar**: while a freeze that blocks or asks for approval covers the server, the tenant's container and Stack actions there are refused (tenants cannot ask for approvals). A freeze in warning mode lets them through.

Tenant work goes only to servers whose agent enforces the tenant rules; the Servers tab marks older agents, and agents run without `-host-root`, **Needs an upgrade for tenants**. Upgrade the agent and run it with `-host-root`, in the server's network namespace, on a server that has `nft`.

## Activity

Every change to a tenant is recorded twice: in the platform's audit trail and in the tenant's own **Activity**, which its Owners and Admins read. A tenant's Activity never names another tenant.

## From the Command Line

Platform staff can list, create, suspend, resume, invite to and export tenants, and list a tenant's sections (`wmi tenant sections <tenant>`), read a tenant's usage (`wmi tenant usage <tenant>`) and list plans (`wmi tenant plans`), with `wmi tenant` and an API key made on the platform ([CLI](CLI.md)). A key made inside a tenant acts in that tenant only.

## API

Every action is in the API ([API.md](API.md), `GET /api/openapi.json`): `/api/tenants…` for platform staff, `/api/tenant…` for a tenant's own pages, and `/api/tenancy/…` for choosing a tenant, accepting invitations and a domain's sign-in branding. An API key acts in the tenant it was made in and needs no tenant header; a header naming any other tenant is refused. A browser session may send the `X-WMI-Tenant` header to name a tenant for one request; it is accepted only for tenants the person may enter.
