# Plugins and the Marketplace

Plugins add integrations to WeManageIt. An installed plugin gets its own page under **Integrations**, such as **Integrations → Mailcow**, with a setup panel and tabs. Core draws the page from the plugin's manifest, and the data comes from the plugin's handlers: small TypeScript functions that run in a sandbox and reach only the hosts the plugin declares.

Plugins come from three places:

- **WeManageIt's official catalog**: plugins maintained by the WeManageIt project in the wemanageit-plugins repository (Mailcow, Cloudflare, Pangolin and Proxmox Backup Server). An installation lists it under Catalogs when its build or `WMI_OFFICIAL_CATALOG_URL` names its address.
- **Signed catalogs** an administrator adds.
- **Bundle files** an administrator uploads.

Everything here is for administrators.

The Marketplace also lists **Core add-ons** in a section of their own: services such as VictoriaMetrics or ntfy that WeManageIt deploys and uses itself. They are not plugins; see [Core add-ons](ADDONS.md).

## The Marketplace

**Integrations → Marketplace** has three tabs, **Discover**, **Installed** and **Updates**. Beside the list are its filters, which scroll on their own; on a phone they are a row above it.

- **Discover**: everything that can be installed. It opens on a spotlight, **Browse by Category** (a card per category with plugins: its name, how many plugins and what it covers; infrastructure first), then one shelf per category.
- **Installed** and **Updates**, with counts. With plugins of two or more categories, each can be narrowed to one. Both show your installed plugins without waiting for the catalogs. Updates says "Checking the catalogs for updates…" until they answer; if they cannot be read, it says that updates could not be checked and offers **Retry**.

Discover's filters are:

- **Core Add-Ons** and **Catalogs**: the services WeManageIt deploys itself, and where plugins come from.
- **Categories**, with counts, under four headings: Infrastructure, Security, Communication, and Business and Data (see [Categories](#categories)). A category without plugins is hidden; **Other** comes last, only when it has plugins.
- **Trust**: filters by where plugins come from.

A category's view says what the category covers. **Has a Page** shows the plugins that add a page; **Flow Nodes** those that only add Flow Builder nodes. With neither chosen, both show.

Search matches names, publishers, summaries, descriptions, keywords, categories, tabs, actions and Flow Builder nodes. Lists sort by **Category**, **Name** or **Trust**; catalogs carry no publication dates, so there is no sort by date.

Each card shows the plugin's icon (a Lucide icon it names, or once installed its own image; otherwise its initials), its publisher and trust, and where it lands: **Appears in Infrastructure** for a plugin placed in an area (see [Where a plugin appears](#where-a-plugin-appears)), else **Integrations › Mailcow**, or **Flow Nodes Only** for a plugin without a page of its own.

A plugin's page has three tabs:

- **Overview**: the description, a preview of the page it adds, and facts. Facts include the version, source, license and the first characters of the manifest's digest.
- **Permissions**: what the plugin can reach, described below.
- **What it adds**: its tabs, its actions, and what setup asks for.

### Trust

| Trust | Where it comes from |
| --- | --- |
| Official | Published and signed by the WeManageIt project in its official catalog. |
| Private catalog | A signed catalog your organization runs. |
| Community | A signed catalog you added. The WeManageIt project has not reviewed it. |
| Uploaded | A bundle file an administrator uploaded. |

For anything other than Official, the review warns that the WeManageIt project has not reviewed the plugin.

### Installing, updating and uninstalling

**Review & install** opens the review. It shows:

- what the plugin adds;
- which hosts it can reach;
- which secrets it stores;
- how many actions can change things;
- that it has no access to WeManageIt itself.

**Install** queues a `plugin.install` execution. It appears in Executions and Activity. The execution:

1. fetches the bundle (from a catalog, it checks the bundle's SHA-256 against the signed index);
2. checks that the bundle's manifest is exactly the one you reviewed;
3. installs it.

If the catalog changed after you opened the review, installing is refused and you review again.

When a catalog offers a newer version, the plugin appears under **Updates**. The update review lists what is new compared with the installed version: new hosts, new actions and new setup fields. An update keeps the plugin's connection and asks for a new connection test. Official plugins update when the WeManageIt project publishes a new version to the official catalog. WeManageIt reads every catalog again every six hours, or when you choose **Refresh**. The installed version keeps running until you install the update.

**Uninstall** removes the plugin's page and its saved connection, including secrets. Nothing the plugin changed in other systems is undone.

### Retired plugins

A catalog can retire a plugin it no longer offers, for example because WeManageIt now does what it did. A retired plugin is listed only while it is installed: its card and page say **Retired** with the reason (for the CrowdSec plugin, **Retired: Built into Core**), and its page says what to do instead. It has no **Review & Install**, and installing it anew is refused. An installation keeps working: it can still be updated to a newer version the catalog lists, and **Uninstall** removes it as usual. WeManageIt 1.35 and earlier read the frozen `v2` channel and still offer it.

Retired official plugins:

| Plugin | Reason | Instead |
|---|---|---|
| CrowdSec | Built into Core | [CrowdSec](CROWDSEC.md): add the Local API the plugin used with **Add Connection** on **Security & Access → CrowdSec**, check its decisions there, then uninstall the plugin. |
| Proxmox Backup Server | Built into Core | [Proxmox Backup Server](PBS.md): Core carries the plugin's connections over under the same IDs when it starts; check them on **Backup & Recovery → Proxmox Backup Server**, then uninstall the plugin. Its Flow steps, events, alerts and webhook address keep working. |

### Catalogs

**Marketplace → Catalogs** lists the official catalog and the ones you add.

### The official catalog

The WeManageIt project publishes the official catalog from the wemanageit-plugins repository to that repository's package registry. Installations read it without a token. If it cannot be read, the Marketplace says why, and **Refresh** under Catalogs tries again.

- **A token** is only needed when an installation reads a private mirror of the catalog. Set it with the key icon (**Access token**). It is encrypted, never shown again, and only sent to the catalog's own host.
- **The catalog's address and public keys** are part of WeManageIt. `WMI_OFFICIAL_CATALOG_URL` and `WMI_OFFICIAL_CATALOG_KEY` override them, for testing a catalog or before a build carries the official key. `WMI_OFFICIAL_CATALOG_KEY` may list several keys, separated by commas, for a key rotation.
- **Channels**: WeManageIt reads the `v3` channel, which lists every version of each official plugin, and offers the newest one it can run. WeManageIt 1.15 to 1.35 read `v2`, which is frozen: it keeps the plugins and versions it listed when `v3` began, so those installations keep a working catalog but see no newer plugins or versions, and their Marketplace notes `WeManageIt offers wemanageit.newer-plugins 1.0.0 needs plugin API 999; update WeManageIt to install it.` Update WeManageIt to see newer plugins. Until the official catalog first publishes `v3`, WeManageIt reads the frozen `v2` beside it, verified the same way; once it has read `v3` it never goes back to `v2`. WeManageIt before plugin API 2 reads `stable`, which lists only plugin API 1 versions, such as Mailcow 1.1.0 and Cloudflare 1.0.0.
- **The official catalog cannot be removed.**

### Other catalogs

To add one, choose **Add catalog** and enter:

- **Index address**: the catalog's `index.json` over HTTPS. Plain HTTP is accepted only for this machine, for testing.
- **Publisher's public key**: `ed25519:` followed by base64.
- **Trust**: Community, or Private for your organization's own catalog.
- **Access token** (optional): for a catalog behind authentication, such as another GitLab package registry. The token can be a GitLab deploy token, a GitLab personal, project or group access token, or a bearer token.

How a catalog is checked:

- **When it is added**: WeManageIt reads `index.json.sig` beside the index and refuses the catalog unless the signature matches the key.
- **Every six hours, and on Refresh**: the index is fetched and checked again. If that fails, the last verified index is kept, the error is shown under Catalogs, and WeManageIt tries again within about an hour.
- **Freshness**: an index names its channel, a serial and an expiry date. WeManageIt refuses an index with a lower serial than one it already read, one for another channel, and one that has expired. When the index it holds expires, its plugins are no longer offered until a newer one is read. Older indexes without these fields are accepted with a warning until 2027-04-01. See [security/10-catalog-integrity.md](security/10-catalog-integrity.md).
- **Downgrades**: installing an older version than the installed one is refused unless `allowDowngrade` is set.
- **Redirects**: a catalog's access token is never sent to another host, even when the catalog redirects there, and redirects to plain HTTP are refused.
- **Removing a catalog** leaves its installed plugins installed.

**Official IDs are reserved.** A catalog that offers a plugin with an official plugin's ID is ignored for that plugin, and a note says so; an upload with one is refused. Between other catalogs, the one added first keeps an ID.

**Install from file** uploads a `.wmip` bundle. It is checked and shown for review like any other plugin, and it stays staged for a day.

## Using an installed plugin

Installed plugins appear in the Integrations navigation with their page title. A plugin's address is `#plugin/<id>/<tab>`, so tabs can be linked to.

### Where a plugin appears

Integrations always lists every installed plugin. A plugin can also appear in one other workspace area, such as Infrastructure for a hypervisor or Backup & Recovery for a backup service:

- That area's sidebar gets a **Plugins** group at the bottom, listing the plugins placed there with their page title.
- Opening a plugin from there keeps you in that area: the area menu and sidebar stay on it, and the plugin is highlighted. Opened from Integrations, it stays in Integrations, and from a link elsewhere [it opens where you are](WORKSPACE-SWITCHER.md#items-from-other-workspaces).
- Under Integrations, a plugin placed elsewhere shows that area's icon beside its name. Point at the icon to see "Appears in" and the area.
- The plugin's manifest may suggest the area (`area`, plugin API 9). Without a suggestion it appears under Integrations only.
- A plugin of a whole product can have a workspace area of its own ([API 25](#an-area-of-its-own-api-25)). The workspace switcher lists it under **Products**, and its sidebar lists the plugin's tabs. An administrator can still place such a plugin in another area, or under Integrations only.
- An administrator chooses another with **Appears In**: on the plugin's page with its connection settings open, or on its Marketplace page. The list offers each area, marks the plugin's own choice **(Suggested by Plugin)**, and offers **Integrations Only**. **Save** applies it for everyone; it is recorded in Activity as `plugin.area` with the area before and after.
- Choosing the plugin's suggestion follows it, so an update that suggests another area moves the plugin. Any other choice stays through updates.
- A plugin someone may not open is never listed for them, in any area. An area someone cannot open (such as Websites without a site) leaves the plugin under Integrations for them.

- **Setup.** Until the plugin is connected, its page shows the setup panel.
  - **Before You Connect** lists what to have ready, what the plugin adds and the access it needs. Start with a login that can only read; the actions that need more are named.
  - **Save** keeps the settings. **Test Connection** then runs the plugin's connection test with what is saved, so it waits until your changes are saved.
  - Settings are encrypted at rest.
  - A secret is never shown again; leave it blank to keep it.
  - If the test fails, the panel stays open, shows the plugin's message and says that your settings are kept.
  - **Connection** in the header reopens the panel.
- **Connection status.** The header keeps three facts apart, each with its time: that the connection is saved, the last test you ran, and the last time the plugin read live data. The state beside the name follows the newest of them:
  - **Connected** when the last test passed or live data was read since. **Not tested** shows only when there is no test and nothing has been read yet.
  - **Last read failed** when the latest read failed, even after an earlier test passed.
  - **Connection failed** when the last test failed and nothing has been read since.
  - Open the line to see each tab on its own: **Works**, **Failed** with the reason, or **Not read yet**. One tab can fail while the others work, such as when an API key may not read it.
  - Core records this for every plugin, and starts again when the connection's settings change. A plugin needs no change for it.
- **Tables** read the plugin's data when they open.
  - **Refresh** reads it again, and **Search** filters the rows.
  - A table with **filters**, such as a log type or a DNS zone, reads when you choose **Show**.
  - Values that are not known show as a dash, never as zero.
- **Row actions** are in each row's **⋯** menu. A plugin can limit an action to some rows; for example, **Enable** appears only on disabled mailboxes. Actions that ask for input or confirmation open a dialog; others run at once and report their outcome above the table.
- **Forms** run a handler. A form that returns text, such as a CSV export, shows it with **Copy** and **Download**.
- **Charts** (API 4) draw a line chart over time or a bar chart per category, with **Show data** for the numbers.
- **Row details** (API 4): in a table whose first column is a link, choosing a row opens it in a dialog, such as a client with its services and invoices, or a ticket with its thread and a reply form. Replying or another action there refreshes the dialog.
- **Downloads** (API 4): an action can hand over a file, such as an invoice PDF or a ticket's attachment.
- **Events** (API 4): a tab lists where the plugin's events come from, each webhook's address and secret, and the latest events with their **Outcome**, what WeManageIt did about them (see [Events](#events)). On a phone each source and event is a card.

Every call to a handler that changes things is recorded in Activity as `plugin.call` with its outcome, and so is every file a handler hands over. Saving a connection, installing, uninstalling and catalog changes are recorded too.

## Official plugins

Their source, tests and release notes are in wemanageit-plugins.

### Mailcow

Manages a [mailcow](https://mailcow.email) installation through its API, and links mailboxes to a master mailbox.

Mailbox links, routing, allowed and blocked senders, send-as, the DNS check and the API console came in Mailcow 1.1.0, and **Reach mailcow through** in 1.2.0 (plugin API 2).

**Setup.** In mailcow, open **System → Configuration → Access → API**. Enable a **read-write** key, and add Core's address to the key's allowed IPs. In WeManageIt, enter mailcow's web address and the key. When only one of your servers can reach mailcow, such as mailcow on that server's private network, choose it under **Reach mailcow through**; its agent must run with `-plugin-relay`. Mailbox links need a direct IMAP connection, so they are off then.

For **mailbox links**, also set mailcow's Dovecot master user. Put `DOVECOT_MASTER_USER` and `DOVECOT_MASTER_PASS` in `mailcow.conf`, run `docker compose up -d`, and enter them under **Dovecot master user** and **password**. WeManageIt adds `@mailcow.local`, as mailcow names its master. The plugin signs in to Dovecot's IMAP (port 993 on mailcow's host, or the **IMAP port** you set) as `mailbox*master`. The connection test reports whether that login works. With **Reach mailcow through** set, the Overview shows links as off.

**Tabs:**

- **Overview**: version, containers, mail storage, and whether the master login for links works.
- **Domains**: add, enable, disable and delete, and **Set relayhost**: which relayhost a domain's outgoing mail uses, or 0 to deliver directly.
- **Mailboxes**: add, set the quota, change the password, set who the mailbox may send as, link it to a master mailbox, enable, disable and delete.
- **Linked mailboxes**: see below.
- **Aliases**: aliases and alias domains.
- **Routing**: relayhosts (sender-dependent transports such as smtp2go), transport maps, TLS policy maps, BCC maps and recipient maps.
- **DKIM**: each domain's key and the TXT record to publish, and key generation.
- **Quarantine**: release and delete.
- **Queue**: flush, and delete queued messages.
- **Logs**: Postfix, Dovecot, SOGo, Rspamd history, Netfilter, API, ACME, watchdog, autodiscover and rate limits.
- **Security**: Fail2ban settings and bans, and a domain's allowed and blocked senders.
- **Sync jobs**: IMAP sync jobs.
- **Tools**: what mailcow's own interface lacks:
  - import mailboxes from CSV (bad lines are reported and skipped), and export them as CSV without passwords;
  - set one quota for every mailbox in a domain;
  - a **DNS check**;
  - an **API console** for any call below `/api/v1/`.

**Linked mailboxes.** A linked mailbox stays a real mailbox, with its own address, password and storage. Linking it to a master, such as `kyle@example.net` to `kyle@example.org`, does three things:

1. Shares every folder of the linked mailbox with the master through IMAP ACLs (RFC 4314), as SOGo does when it shares a folder. **Read and change** grants lookup, read, flag, write, insert, post, create, delete and expunge. **Read only** grants lookup and read.
2. Subscribes the master to those folders. They appear under `Shared/<linked>/` in the master's account, in SOGo, Thunderbird and other IMAP clients that show shared folders. Most phone and Outlook clients do not; add the linked mailbox as its own account there.
3. With **send-as**, adds the linked address to the master's *Allow to send as* list. mailcow replaces that list on every change, so the plugin reads it, adds the address and writes it back. **Allowed to send as** on the Mailboxes tab keeps linked addresses when it replaces the list.

Some rules:

- Links go one way, and a mailbox has one master.
- An alias cannot be linked. Delete it and create a mailbox with the same address.
- mailcow has no links of its own, so a link is kept on the linked mailbox as mailcow custom attributes (`wmi_link_master`, `wmi_link_rights`, `wmi_link_send_as`). Its other custom attributes are kept.

Row actions:

- **Check** reads, from Dovecot, the master's rights on each folder and whether it is subscribed.
- **Change access** sets the rights or send-as.
- **Unlink** removes the rights, subscriptions, send-as and attributes, and keeps both mailboxes and their mail.

**Reconcile links** applies every link again. That shares folders created since and restores rights changed in SOGo. Plugins cannot schedule their own work yet. To reconcile on a schedule, have an Action call `POST /api/plugins/wemanageit.mailcow/call/reconcileLinks` from a Schedule.

**DNS check.** For a domain, it checks:

- MX;
- SPF, and whether it matches the domain's relayhost: an SPF record that only includes a relay fails at receivers while the domain has no relayhost, because mail then goes out directly;
- mailcow's DKIM key, including a value pasted inside another record;
- DMARC;
- `autodiscover` and `autoconfig`, which a proxied wildcard record often catches;
- the `_autodiscover._tcp` SRV record;
- the mail host's reverse DNS.

It asks Cloudflare's DNS-over-HTTPS resolver (`cloudflare-dns.com`, declared in the plugin's egress) because handlers cannot use the system resolver.

### Pangolin

Links [Pangolin](https://docs.pangolin.net)'s routing and access to your servers and containers: inventory and workload mapping, publishing, sites and connectors, blueprints in Resource Sync, reviewed changes and recoveries as Procedure steps, vulnerability containment, health alerts, events, and identity and role alignment. It uses plugin API 3, so it also appears under Containers, Identity & Access, Procedures, Resource Sync, Alerts and Vulnerabilities. See its README.

Pangolin used to be built into WeManageIt. Upgrading keeps the old tables; installing the plugin carries over the connections (under their old IDs), inventory, links, changes, recoveries, events and role alignment, and WeManageIt renames saved Procedure steps, alert types, role sources and mitigations to the plugin's. Turn event streaming on again afterwards: its address moved to `/hooks/plugins/wemanageit.pangolin/events/<connection>/<key>`.

### Proxmox Backup Server

Reads and manages [Proxmox Backup Server](https://pbs.proxmox.com) 3.x and 4.x through its API with an API token, pinning a self-signed certificate by its fingerprint: datastores, namespaces, snapshots and their files, verify, prune, sync and garbage collection jobs, tasks, remotes, traffic control, tape, access, notifications, certificates, the subscription and the server. It uses plugin API 4: alerts for failed jobs and backups, full or unavailable datastores and expiring certificates, a webhook for PBS's own notifications, and Flow steps. A connection only reads until **Allow changes** is on. See [PBS.md](PBS.md) and its README.

Proxmox Backup Server used to be built into WeManageIt. Upgrading keeps the saved servers, **Backups** says they wait for the plugin, and installing it carries each one over as a read-only connection under its old ID.

### Pterodactyl

Reads [Pterodactyl](https://pterodactyl.io) 1.x and Pelican game panels, one connection per panel, and offers guarded actions on their servers (version 4.8.0, plugin API 17; WeManageIt with plugin API 9 or earlier installs 1.0.1, which has only the Notifications source). Its page, suggested for the Infrastructure area, has these tabs:

- **Overview**: what needs attention, open events, server and node counts, and memory and disk given to servers against capacity.
- **Servers**: paged and searched, with each server's limits, live usage, ports and backups, and actions in each row's menu. A server's detail has a live **Console** ([API 12](#live-consoles-api-12)): watching needs **Watch Game Server Consoles** and the **Allow Watching Consoles** switch, typing needs **Game Server Console Commands** and **Allow Console Commands**. WeManageIt keeps the panel's console token, connects to the server's node and shows its output as plain text.
- **Nodes** and **Allocations**: nodes with their capacity, and free port ranges per node.
- **Users**: user name, role, two-step sign-in and server count only.
- **Locations** and **Eggs**.
- **API Health**: the last read, backoff, the request budget and what each key may read.

The connection takes an Application API key and, for live usage, an optional Client API key. WeManageIt holds both and adds each to its own API path, so the plugin never sees them. A private panel address is refused unless **Panel Is On A Private Network** is on. The panel is read every five minutes within a request budget. Servers appear in search for administrators; nodes, servers, eggs and ports appear in the service map. After each snapshot it compares the panel with the last one and records events: a server that stops or restarts without a stop or restart from WeManageIt, a crash loop, a failed install, a suspension outside WeManageIt, a server near its memory or disk limit, a node that does not answer, a node low on free ports and a Client API key due for rotation. The connection's **Alerts** setting chooses which of them raise an alert; all of them can start Flows. Live usage and node figures go to Observability as `ptero_*` series. The plugin also keeps its Notifications source from version 1.

Its actions are power (one server, or up to 10 with a dry run), console commands, suspend and unsuspend, reinstall, limits, ports, startup values and the image, schedules, creating, restoring, downloading and deleting backups, the presets Save And Stop and Announce And Restart, and deleting a server. Each kind is off until an administrator turns it on in the connection, and each needs one of the plugin's twenty-six rights, which role templates offer as **Pterodactyl: Game Server Power** and so on. WeManageIt enforces these as [guarded actions](#guarded-actions-api-11): it asks the Change Calendar, records who did what to which server, asks for the name typed and a recent sign-in before reinstalling, restoring, changing startup values or the image, or deleting, a recent sign-in before showing a backup's download link (which the panel issues; the file never passes through WeManageIt), and for another administrator's approval before deleting a server. The plugin also refuses a server that is not the connection's own, and changes nothing when the panel's answer is about another server. A job restarts a node's servers one at a time and stops at the first that does not come back. Pelican panels can move a server to another node; Pterodactyl's API has no call for it, so there the plugin gives an estimate and a link. A key table shows each key's age and rotation reminder, and alert rule templates come with Runbooks. A private panel can be reached through a server's agent. It has not been verified against a live panel. See its README.

A tenant can be given panel users (4.9.0): its people see those users' servers as cards with a page for each, and start, stop, restart, back up, restore and watch them as far as the connection's **Tenants May** says. Nothing is on at first. Kill, commands, files and limits are never offered to tenants. See [Plugins Inside Tenants](#plugins-inside-tenants-api-24).

### AMP

Reads CubeCoders [AMP](https://cubecoders.com/AMP) controllers (version 1.0.0, plugin API 17): targets, instances, players and usage, with events, alerts, `amp_*` series, the service map, search and a Flow Builder node. Power, console reading and commands, suspending, game updates and backups are guarded actions, each off until an administrator turns it on. AMP needs a sign-in for every instance, so the plugin's own code reads the password from the sealed connection. It has not been verified against a live AMP. See its README.

### Traefik

Shows where every request goes in [Traefik](https://doc.traefik.io/traefik/) 2 or 3, one connection per instance, and changes it through plans (version 1.0.0, plugin API 20). A plan shows its difference, needs a right, a switch and by default another administrator's approval, and is written to one file of WeManageIt's own on the server; when Traefik does not run it, the earlier file is put back. It has middleware templates and presets, routers and services, client certificates, a rule tester, traffic and alerts, and Traefik plugins with a maintenance window. See [Traefik](TRAEFIK.md).

### Cloudflare

Uses an API token with Zone:Read, DNS:Edit and Cache Purge:Purge. When Core cannot reach api.cloudflare.com itself, choose a server under **Reach Cloudflare through**; requests then leave from that server, whose agent must run with `-plugin-relay`. Its tabs:

- **Zones**: zones and their name servers, and purging a zone's cache.
- **DNS records**: list, add and delete the records of a zone you enter.
- **Cache**: purge chosen addresses.

## What a plugin can and cannot do

- **Network**: handlers reach only the hosts in the manifest's `egress`, each on one port (the one declared, else 80 for an `http://` setup address, else 443): fixed host names, or the host of an address entered in setup. Whatever a name resolves to, handlers never reach loopback, link-local or cloud metadata addresses, nor private ones unless setup names such a host (and, with API 10, the field's private switch is on when it has one). A host declared `via` an agent field is reached from the server chosen in setup, through its agent (see [Reaching services through an agent](#reaching-services-through-an-agent)). A host declared with `pin` is reached by Core, trusting only one certificate (see [Self-signed certificates](#self-signed-certificates)).
- **Inbound**: a webhook source (API 4) runs its handler only for requests that prove they know a secret WeManageIt generated and keeps; the handler never sees it. An API 3 hook runs only for requests to its connection's address, which carries a key WeManageIt generated; the handler may check the caller further. A hook acts for nobody unless its manifest asks (see `hooks` below).
- **Files**: handlers read only the plugin's own files. They cannot write files.
- **Environment**: handlers run in Deno with no environment variables, no subprocesses, no remote or npm imports, and a 512 MB heap. On Linux they run as the unprivileged user nobody, inside bubblewrap where it is installed (with no network when they reach no host).
- **When Core is busy**: before the first handler runs, Core tries out whether its Deno can keep plugins away from private and metadata addresses. If a busy server gives no answer in time, plugins that reach hosts directly do not run: their calls say so, and the next call after a short pause makes Core try again with more time. The pause starts at two seconds and never exceeds a minute. Nothing needs a restart. A Deno that is too old for this is asked again after ten minutes, so updating it is enough.
- **Secrets**: a plugin's connection values are passed only to its own handlers and are never returned to the browser.
- **Time and size**:
  - read handlers stop after 30 seconds and changes after 2 minutes; jobs (API 3) after their `timeout`, up to an hour;
  - a result can be up to 8 MiB;
  - a bundle can be up to 5 MiB, with up to 200 files of up to 1 MiB each.
- **WeManageIt**: a plugin calls only the API operations its manifest declares, and only as the administrator using it (see [Calling WeManageIt](#calling-wemanageit)). Without declared operations it has no access to servers, containers, stacks, secrets or other plugins. Host functions (API 3) are listed in the review the same way (see [Extending WeManageIt](#extending-wemanageit-api-3)). No plugin can manage plugins or reach account security routes. Every page is drawn by Core, so a plugin cannot run code in the browser.

Deno must be installed on Core. It is in the Core image; set `DENO_BIN` elsewhere.

## Writing a plugin

```sh
wmi plugin init my-plugin      # plugin.json and handlers/main.ts with a working example
wmi plugin check my-plugin     # validate the manifest and that every handler file exists
wmi plugin pack my-plugin      # write dev.example.my-plugin-0.1.0.wmip and print its sha256
wmi plugin install dev.example.my-plugin-0.1.0.wmip          # shows the review
wmi plugin install dev.example.my-plugin-0.1.0.wmip --yes    # installs it on Core
```

A plugin is a directory with `plugin.json` at its root and the files its handlers use. Hidden files are not packed.

### plugin.json

| Field | |
| --- | --- |
| `id` | 3–64 lowercase letters, digits, dots and hyphens. Use a domain you control, such as `dev.example.mailcow`. |
| `name`, `publisher`, `summary`, `description`, `license`, `homepage` | Shown in the Marketplace. |
| `version` | `major.minor.patch`. A higher version is offered as an update. |
| `category` | The Marketplace shelf, one of the ids in [Categories](#categories). `billing` and `support` need API 4; `cloud`, `security` and `access` API 6; `devops`, `events`, `crm`, `marketing`, `commerce`, `forms`, `productivity`, `content`, `data` and `utilities` API 9. `access` is deprecated: use `identity`. |
| `keywords` | Up to 10 other words people search for, such as `ssl` for a certificate service (API 9). Each is unique, up to 32 characters, lowercase letters and digits with spaces, `.`, `-`, `+` or `&` inside. |
| `api` | `1`; `2` to use `permissions`, agent fields or `via` egress; `3` for what [Extending WeManageIt](#extending-wemanageit-api-3) describes; `4` for what [Large integrations](#large-integrations-api-4) describes; `5` for what [Richer forms and large directories](#richer-forms-and-large-directories-api-5) describes; `6` for what [Plugins inside Core](#plugins-inside-core-api-6) describes; `7` for [Flow Builder nodes](#flow-builder-nodes-api-7); `8` for [Notifications](#notifications-api-8); `9` for what [Placement, keywords and categories](#placement-keywords-and-categories-api-9) describes; `10` for [Credentials per path and private addresses](#credentials-per-path-and-private-addresses-api-10); `11` for [Guarded actions](#guarded-actions-api-11); `12` for [Live consoles](#live-consoles-api-12); `13` for Work issue panels; `14` for `contributes.publish` and `contributes.mesh` (below); `20` for [Folders on a server and tools](#folders-on-a-server-and-tools-api-20); `21` for [A tour of the plugin's page](#a-tour-of-the-plugins-page-api-21); `22` for [DHCP leases and DNS records](#dhcp-leases-and-dns-records-api-22); `23` for [Rotating provider tokens](#rotating-provider-tokens-api-23); `24` for [Single sign-on for apps](#single-sign-on-for-apps-api-24); `28` for [On a person's page](#on-a-persons-page-api-28). WeManageIt leaves out catalog entries for a newer API than it implements and refuses such an upload, so a plugin targets the oldest API it needs. |
| `connection` | `fields` for the setup panel, and `test`, a read handler that checks them. |
| `egress` | Hosts handlers may reach: `api.example.com`, `api.example.com:8443`, or `{url}` for the host of the setup field `url`. API 7 adds `*.domain`, such as `*.amazonaws.com`: every host under the domain, at any depth, for the requests Core sends (declarative nodes and credential types). A handler never reaches a `*.domain` host, and it takes no `pin` or `via`. Add ` via {server}` to reach the host through the agent of the server chosen in the agent field `server` (API 2). |
| `permissions` | `operations`: the WeManageIt API operations handlers may call, by the names `wmi ops` lists, such as `listEnvironments` (API 2). |
| `handlers` | Name → `file`, `export`, `mode` (`read`, `write`, or `job` in API 3) and a `label` for write handlers. API 3 adds `timeout` (job seconds, up to 3600) and `stepUp` (require a recent sign-in). |
| `page` | `title` and `tabs`; each tab has an `id`, a `label` and `sections`. |
| `area` | The workspace area whose sidebar also lists the page (API 9; see [Where a plugin appears](#where-a-plugin-appears)): `dashboard`, `overview`, `infrastructure`, `automation`, `backup-recovery`, `security-access`, `integrations`, `websites`, `web-views`, `file-sharing`, `status`, `incidents`, `notifications`, `observe`, `remote-access` or, with `ownArea`, `own` (API 25). Needs a `page`. Leave it out for Integrations only; an administrator may choose another area. |

Unknown fields are refused, so typos are caught by `wmi plugin check`.

#### Categories

The Marketplace lists categories under four headings, then Other:

| Heading | `category` | Label | For |
| --- | --- | --- | --- |
| Infrastructure | `cloud` | Cloud | Public cloud and hosting providers and their managed services. |
| | `storage` | Storage | Object, block, file and backup storage, and file sync services. |
| | `dns` | DNS & Networking | DNS, CDNs, VPN and mesh networks, tunnels, routers and load balancers. |
| | `monitoring` | Monitoring | Metrics, logs, errors, uptime and product analytics. |
| | `devops` | DevOps | Source control, CI/CD, package registries, deploy platforms and engineering issue trackers. |
| Security | `security` | Security | SIEM, threat intelligence, incident response, certificates and secret vaults. |
| | `identity` | Identity | Identity providers, SSO, directories and remote access gateways. |
| Communication | `notifications` | Notifications | Team chat, community forums and event sources for Notifications. |
| | `mail` | Mail | Mail servers, mailboxes and transactional email sending. |
| | `support` | Support Desk | Help desks, ITSM, tickets and customer conversations. |
| | `events` | Meetings & Scheduling | Booking pages, meetings, webinars and event ticketing. |
| Business and Data | `billing` | Billing | Payments, subscriptions, invoicing and accounting. |
| | `crm` | CRM & Business | Customer records, sales pipelines, and business systems (HR, recruiting, ERP). |
| | `marketing` | Marketing | Email campaigns, audiences, lead finding, social posting and link tracking. |
| | `commerce` | Commerce | Online shops, orders, delivery and shipping. |
| | `forms` | Forms | Forms, surveys and their submissions. |
| | `productivity` | Productivity | Tasks, projects, docs, office suites, design and time tracking. |
| | `content` | Content | Headless and classic CMSs and website builders. |
| | `data` | Data | Hosted databases, spreadsheet-style databases, BI queries and no-code app data. |
| | `utilities` | Utilities | Small single-purpose APIs: documents and images, translation, lookups, media, personal and smart home. |
| | `other` | Other | Only when nothing above fits. |

- **`access` is deprecated.** It is still accepted, and listed under Identity; new plugins use `identity`.
- **A category WeManageIt does not list at all is shown as Other** instead of being refused, so a plugin written for a later WeManageIt's category still installs.
- `dns`, `storage`, `cloud`, `security`, `access` and `identity` change infrastructure: a Flow node's write without its own `action` needs an approval on every run there (see [Flow Builder nodes](#flow-builder-nodes-api-7)). The other categories do not.

**Fields** (in setup, action dialogs, forms and table filters):

- `id`, `label`, `type`, `required`, `hint`, `placeholder`, `options` (for `select`) and `default`.
- Types: `text`, `url`, `secret`, `number`, `select`, `textarea`, `boolean` and `email`; in the connection only, `agent` chooses an agent-managed server (API 2), `certificate` takes a PEM CA bundle that handlers' requests trust, `sharedValue` names a WeManageIt shared value whose value the handler receives (API 3), and `fingerprint` takes a certificate's SHA-256 fingerprint for a pinned host (API 4).
- `optionsFrom` (API 3) fills a `select`'s options from a read handler returning `[{ value, label }]`. The handler gets the section's input: a detail's bound values and, in a row action's dialog, the row values its `bind` names.
- Handlers receive numbers and booleans as such.
- API 5 adds `list`, `code` and `file` fields, selects taking several values, and fields shown only for some values (see [Fields](#fields-api-5)).

**Sections:**

- **`table`**:
  - `source`, a read handler that returns an array of rows;
  - `columns`;
  - `key`, the field naming a row;
  - `search`;
  - `filters`, fields whose values are added to the handler's input;
  - `toolbar` actions and row `actions`;
  - `empty`, the text shown when there are no rows;
  - `detail` (API 4), what opens for one row (see [Row details](#row-details)).
- **`facts`**: `source`, a read handler that returns an object, and `items`.
- **`view`** (API 3): `source`, a read handler that returns `{ blocks }` (see [Blocks](#blocks)).
- **`chart`** (API 4): `source`, `args` and `filters` as for a table, `chart`, `x`, `series` and `unit` (see [Charts](#charts)).
- **`form`**: `fields`, `handler`, `submit` and `help`. A `write` handler's `{ "message": "…" }` is shown as the outcome; a handler's `{ "text": "…" }` is shown with Copy and Download.

**Columns:**

- `key` and `label`.
- `format`: `text`, `mono`, `number`, `bytes`, `date` (ISO), `status`, `bool` or `list`.
- `tones` maps a status value to `good`, `warn`, `bad` or `neutral`. The words always show.

**Actions** call write handlers, or (API 4) read handlers that hand over a file. The input is built in order:

1. `args`: fixed values;
2. `bind`: input field to row key;
3. `fields`: what the dialog asks for.

`when` (row key to value) shows a row action only on matching rows. `confirm` asks first, and `danger` marks a destructive action.

### Handlers

```ts
type Ctx = {
  connection: { url: string; token: string };
  handler: string;
  wmi: Record<string, (params?: object, body?: unknown) => Promise<any>>;
};

export async function items(args: Record<string, unknown>, ctx: Ctx) {
  const res = await fetch(`${ctx.connection.url}/items`, {
    headers: { Authorization: `Bearer ${ctx.connection.token}` },
  });
  if (!res.ok) throw new Error(`The service answered ${res.status}`);
  return await res.json(); // rows for a table
}
```

How handlers behave:

- **Input**: a handler receives its input and a context holding the connection values.
- **Output**: it returns JSON.
- **Errors**: a thrown error becomes the message the page shows. Write it for the administrator reading it.
- **Logging**: `console.log` goes to the handler's logs, which the page shows only when the handler fails.
- **Imports**: handlers may import their own files (`./lib.ts`), but nothing remote.
- **No setup gate**: Core runs a handler only after every required setup field has a value.

### Calling WeManageIt

A plugin declares the API operations it needs, by the names `wmi ops` lists:

```json
"api": 2,
"permissions": { "operations": ["listEnvironments", "getEnvironment"] }
```

Handlers call them on `ctx.wmi`:

```ts
const servers = await ctx.wmi.listEnvironments();
const one = await ctx.wmi.getEnvironment({ id: servers[0].id });
```

- **Arguments**: `params` fill the path's `{placeholders}`; the rest become the query string. `body` is sent as JSON.
- **Results**: a call returns the parsed JSON. A refused call throws an error naming the operation and Core's message.
- **Who it acts as**: each handler call gets a token that lasts as long as the call. It acts as the administrator who made the call, with that administrator's role, and allows only the declared operations. Writes are recorded in Activity under that administrator.
- **Review**: the install and update review lists each operation as wider access. An operation this WeManageIt does not offer plugins (managing plugins, or a name it does not know) blocks the install.

### Reaching services through an agent

When a service is reachable only from one of your servers, such as an admin API bound to its private network, declare an agent field and route the host through it:

```json
"api": 2,
"connection": { "fields": [
  { "id": "url", "label": "Address", "type": "url", "required": true },
  { "id": "server", "label": "Server", "type": "agent" }
] },
"egress": ["{url} via {server}"]
```

- **Setup**: the administrator chooses an agent-managed server. Left empty, the host is reached directly from Core.
- **Handlers**: `fetch` works as usual. Core sends requests to a relayed host to the chosen server's agent, which makes the request and returns the response. Redirects are returned, not followed.
- **Limits**: a request body up to 2 MiB, a response body up to 8 MiB.
- **Agents**: the agent must be this version or newer and run with `-plugin-relay` (see [AGENT-SETUP.md](AGENT-SETUP.md#plugin-relays)). Otherwise the handler's request fails with the reason.

## Extending WeManageIt (API 3)

With `"api": 3`, a plugin can keep its own state, run in the background, receive events and appear in WeManageIt beyond its page. Pangolin is built this way. Every addition below is shown in the install and update review.

### Manifest additions

| Field | |
| --- | --- |
| `connection.multiple` | Several named connections, such as one per organization. The page gets a connection picker; handlers get the chosen one as `ctx.connection` and `ctx.connectionId`; schedules, start-up handlers and hooks run per connection. |
| `host` | Host functions the plugin may use beyond its storage: `alerts`, `audit`, `exposure`, `identity.read`, `identity.roles`, `containers`, `backups.restore` and `legacy` (official plugins only); API 6 adds `search`, `logs` and `metrics`; API 17 adds `backups.read`; API 20 adds `files`; API 27 adds `servers.read`. |
| `schedules` | `[{ "handler", "every" }]`: run a read or job handler every 1 minute to 24 hours, per connection. One instance claims each run. |
| `startup` | A handler run when Core starts, per connection, such as one marking interrupted work. |
| `install` | A handler run after each install or update, before there is a connection, as part of the install's Execution. Its `{ "message" }` is logged; a failure is reported and the plugin stays installed. |
| `hooks` | `[{ "id", "handler" }]`: public ingress at `POST /hooks/plugins/<plugin>/<hook>/<connection>/<key>` (`default` for a plugin with one connection); `ctx.hookUrl` gives the whole address. WeManageIt checks the key first. The handler receives `{ body, headers, address }` and returns `{ status, body }`. A hook acts for nobody: no `ctx.wmi`, no relayed hosts, no `Authorization` header and no secrets, identity, containers or backups host functions, unless it asks with `"authorization": true`, `"host": ["secrets", "identity", "containers", "backups"]` or `"actAs": "installer"` (the review shows each). |
| `contributes` | Places outside the plugin's page (below). |

### Contributions

| `contributes.` | Appears | Handlers |
| --- | --- | --- |
| `alerts` | Alert types `plugin:<id>:<type>`, with their `label` | Raised through `ctx.alerts` |
| `containerPanel` | A panel on every container, under its `label` | `source` (view), given `{ environmentId, container, project, service }` |
| `identityTab` | A tab under Identity & Access | `source` (view) |
| `personPanel` (API 28) | A panel on a person's page under Identity & Access; see [On a person's page](#on-a-persons-page-api-28) | `source` (view), given `{ userId }` |
| `procedureSteps` | Procedure steps `plugin:<id>:<step>` | `targets` (read, returns `[{ id, name }]`) and `run` (job, given `{ target }`) |
| `syncKinds` | Resource Sync tables, such as `[[pangolin_blueprint]]` | `plan` (read), `apply` (job) and `release` (write) |
| `exposure` | Ingress evidence for vulnerability priorities and [Network Paths](NETWORK-PATHS.md) | `source` (read, returns `{ workloads, incomplete }`; a workload may add `target`, the address the proxy sends to, and `tunnel: true` when the proxy reaches it through a tunnel agent) |
| `publish` (API 14) | A reverse proxy Core's **Expose** step publishes through ([Proxmox](PROXMOX.md#expose-through-the-proxy)), with its `label` and `right`, one of the plugin's rights that a person needs to publish | `options` (read, returns `{ authProviders, groups, targetModes, note }`, each a list of `{ id, label }`), `apply` (write, given `{ hostname, proto, port, exposure, authProvider, groups, targetMode, addresses, environmentId, guest }`, and `resourceId` when it updates a resource it made before; returns `{ resourceId, detail, tunnel: { state, note } }` with state `picked-up`, `pending`, `recreate` or `unknown`), `remove` (write, given `{ resourceId, hostname, guest }`, removes the resource; an error means it may still exist) and optionally `status` (read, given `{ resourceId, hostname }`, returns `{ exists, resourceId, tunnel }`; after a refused `apply` Core asks by hostname whether a resource was left). Core alone runs them, after its own checks and the right: calling them through `/api/plugins/{id}/call/{handler}` is refused |
| `mesh` (API 14) | A mesh VPN's peers, routes and groups for [Network Paths](NETWORK-PATHS.md) | `source` (read, returns `{ ranges, peers: [{ id, name, address, rules }], routes: [{ id, network, peer, rules, lastUsed }], groups: [{ id, name, rules }] }`; `rules` is how many access rules name it). Ranges must be private, shared or unique local space no wider than `/8` or `/32`, at most 32, and count only once an administrator approves the set. Core alone runs it |
| `containment` | A network-access mitigation for vulnerability exceptions, with its `fields` | `validate` (read), `apply` and `release` (write) |
| `apps` (API 5) | Apps the plugin manages, such as Mailcow, so a release that fixes [vulnerability findings](VULNERABILITIES.md#apps-plugins-stacks-and-git) can be offered: `id`, `label`, the Compose `project` and `images` it runs (path patterns such as `mailcow*` and `ghcr.io/mailcow/*`), and optionally `update`, one of its `procedureSteps` | `releases` (read, given `{ environmentId, project, services }`, returns `{ version, releases: [{ version, date, security, url, notes, images: { service: reference } }] }`); `update`'s `run` is given `{ target, version, environmentId }` |
| `images` (API 5) | The images the plugin's own deployment runs, `[{ service, reference }]`, so a newer catalog version that runs other images can fix their findings | |

Installing or updating to a version that adds `publish` or `mesh` (API 14) lists it for consent, as `publish` and `mesh`, like the Work places of API 16.

### The handler context

```ts
type Ctx = {
  connection: Record<string, unknown>; // the chosen connection's values
  connectionId: string; // "" unless connection.multiple
  caller: { id: string; username: string; role: string } | null; // null in schedules, start-up and hooks
  store: Store; // get, put (compare-and-set), delete, list
  secrets: Secrets; // get, put, delete; encrypted, never shown
  log(text: string): void; // a job's Execution log
  hookUrl(hook: string): string; // this connection's public hook address
  alerts; audit; exposureChanged; identity; containers; backups; legacy; // with the matching host entry
};
```

- **Store**: `get(key)` returns `{ value, version }`; `put(key, value, { version })` refuses a stale version (`0` creates); `list(prefix, { limit, after })`. Keys up to 200 characters, values up to 1 MiB, 64 MiB per plugin. Uninstalling deletes it.
- **Alerts**: `raise({ key, type, title, message, level })` with a declared type, and `resolve(key, message)`.
- **Audit**: entries are prefixed with the plugin's ID. One with an `actor` is recorded as `<Name>:<actor>`, outcome _external_, for what the service reports.
- **Identity**: `users()` and `providers()`; with `identity.roles`, `grant(userId, role, owner)` (viewer or operator, never administrator) and `revoke(userId, owner)`, which removes only what the same owner granted.
- **Containers**: `deploy(environmentId, spec)` creates or replaces a container the way the editor does, and `remove(environmentId, name)`; only for an administrator's call.
- **Backups**: `plan(id)` reads a reviewed restore plan and `restore(id, digest, confirm)` runs it once.
- **Legacy**: for official plugins that were part of an earlier WeManageIt: read its former tables (`tables`, `rows`, `unseal`) and recreate a connection under its old ID (`connection(id, name, values)`).

Functions that change something (`store.put` and `delete`, `secrets.put` and `delete`, `identity.grant` and `revoke`, `containers`, `backups` and `legacy.connection`) need an administrator when someone calls the handler, and a read handler someone calls cannot use them; read handlers that run in the background (schedules, Core's own reads) may still keep their storage. `containers.deploy` and `remove` change only servers the connection's agent fields name, the `environmentId` an administrator passed (from API 24 also a guarded Flow node's), or servers an administrator chose for the connection before, and refuse privileged containers, the host's namespaces and network, added capabilities and devices, folders of the server, and shared values (`bindings`): name a secret in the plugin's connection instead. A container may mount named volumes; the exact folders an administrator chose for this connection on that server ([`connection.folders`](#folders-a-connection-names), read-only when the folder has no `write`), not a folder inside one, and not one inside another folder of the connection the plugin may change; and `/etc/localtime`, `/etc/timezone` and `/etc/ssl/certs`, always read-only. A folder where the agent keeps files with secrets is refused even when it was chosen, and with an agent too old to say where that is, every chosen folder is. `legacy.unseal` opens only values the plugin's former tables hold.

Host functions travel over the handler's own stdin and stdout, so they need no network access and work in schedules and hooks.

### Blocks

A `view` section's handler returns `{ blocks: Block[] }`, which Core draws: `heading`, `text`, `callout`, `facts`, `table` (with row actions), `list`, `steps`, `code`, `badges`, `actions`, `form`, `group`, `tabs`, `link` and (API 4) `chart`. An action names a handler, its `args`, optional `fields`, `confirm` and `danger`, and `then`: `refresh` (the default), `open`, which shows the blocks the handler returns in a dialog, such as a plan to review, `replace` (API 4), which replaces the open dialog's blocks with them (such as a ticket thread after a reply; outside a dialog it opens one), or `none`. Forms take the same `then`. A result `{ download: { name, type, content } }` is offered as a text file; API 4 adds [files](#files) of any type.

### Publishing a catalog

```sh
wmi plugin keygen --out catalog.key     # once; prints the public key to share
wmi plugin pack my-plugin --out site/my-plugin-1.0.0.wmip
wmi plugin index site --key catalog.key --name "Example plugins"
```

`index` writes `site/index.json`, which lists each bundle with its manifest and SHA-256, and `site/index.json.sig`. Serve the directory over HTTPS. Administrators add `https://…/index.json` with your public key.

The index also names a channel (`--channel`, `stable` by default), a serial (the time it was written) and an expiry date (`--days`, 30 by default). Publish the index again before it expires, for example from a scheduled pipeline, or WeManageIt stops offering its plugins. Keep each catalog address on one channel: WeManageIt refuses an index for another channel, or one older than the last it read.

A catalog entry written for a newer plugin API than a WeManageIt implements is left out there, with a note asking to update WeManageIt. WeManageIt versions before plugin API 2 instead refuse the whole catalog, so publish newer plugins in a separate catalog, as the official one does with its `stable`, `v2` and `v3` channels.

An entry may also carry `retired`, a short reason (up to 40 characters), and `retiredNote`, what to do instead (up to 300): WeManageIt then treats the plugin as [retired](#retired-plugins). The official catalog marks every entry of a retired plugin in its `v3` channel; WeManageIt 1.35 and earlier ignore both fields.

To release a new version, pack it, run `index` again and upload both files. Keep the private key secret and backed up: losing it means administrators must add a new key.

## Large integrations (API 4)

With `"api": 4`, a plugin can integrate a whole business system, such as a billing system or a help desk: charts of its numbers, one record opened with everything about it, events that raise alerts and start Flows, steps that Flows run, and files to download. Everything from API 3 still applies, including [several connections](#manifest-additions) (`connection.multiple`), which the features below respect. The example in [web/tests/fixtures/plugin-api4](../web/tests/fixtures/plugin-api4) uses every feature without a real service; its handlers keep their data in `ctx.store`.

API 4 plugins are left out by WeManageIt versions that implement API 3 or older, as catalogs do with any newer API.

### Charts

```json
{ "type": "chart", "title": "Income", "source": "income", "chart": "line", "x": "month",
  "series": [{ "key": "paid", "label": "Paid" }, { "key": "unpaid", "label": "Unpaid" }], "unit": "USD" }
```

- The `source` handler returns rows, such as `[{ "month": "2026-05-01", "paid": 120, "unpaid": 0 }]`, up to 500 of them.
- `line`: `x` is a time, an ISO date or date-time, or milliseconds. Dates without a time of day are shown as they are, whatever the viewer's time zone.
- `bar`: `x` is a category, such as a status.
- One or two `series`, drawn as WeManageIt draws its own charts: the first solid cyan, the second dashed or hatched magenta, so colour is never the only difference. Each chart has a legend and **Show data**, a table of the numbers.
- A `chart` block takes the same fields with `rows` in place of `source`, for a chart inside a view.

### Row details

```json
"detail": {
  "title": "Ticket",
  "bind": { "ticketId": "id" },
  "sections": [
    { "type": "facts", "source": "ticket", "items": [...] },
    { "type": "table", "source": "thread", "columns": [...] },
    { "type": "form", "handler": "reply", "fields": [{ "id": "message", "label": "Message", "type": "textarea" }] }
  ]
}
```

- On a table, `detail` makes each row's first column a link. It opens a dialog named `<title>: <the row's first column>`.
- `bind` copies row values into the input of every handler the sections call: their sources, row actions and forms. Here each one gets `ticketId`.
- The sections are tables, facts, forms, charts and views, as in a tab. A detail's tables cannot open another detail.
- A form or a write action in a detail refreshes the detail's other sections, so a reply appears in the thread. Closing the detail refreshes the table.

### Files

A handler hands over a file by returning:

```ts
return { file: { name: "inv-7.pdf", type: "application/pdf", bytes: pdfBytes } }; // a Uint8Array
return { file: { name: "notes.txt", type: "text/plain", text: "…" } };
return { file: { name: "x.bin", type: "application/octet-stream", base64: "…" } };
```

Core checks each file before it leaves:
- it is at most 5 MiB;
- its name keeps only its last part, without control characters or quotes;
- a type a browser could run as a page, such as HTML, SVG, XML or JavaScript, is sent as `application/octet-stream`.

The browser downloads the file, whether it came from a table action, a form, a detail or a block action. Every call that hands over a file is recorded in Activity as `plugin.call`, with the file's name, type and size, even from a read handler. A table action may name a read handler for a download that changes nothing, such as an invoice PDF.

### Events

```json
"events": [
  { "id": "ticketOpened", "label": "New ticket", "fields": [{ "key": "ticketId", "label": "Ticket", "type": "string" }] },
  { "id": "ticketAwaitingReply", "label": "Ticket awaiting a reply for over 2 hours", "alert": { "level": "warning" } }
],
"sources": [
  { "id": "tickets", "label": "Ticket check", "poll": "pollTickets", "every": "5m" },
  { "id": "service", "label": "Hook from the service", "webhook": { "handler": "webhook", "verify": "hmac-sha256", "header": "X-Signature" } }
]
```

**Events** are what the service reports happening:
- An `id` is a name of letters, digits and `_`, used in alert types `plugin:<plugin>:<event>`.
- `fields` describe the event's data for whoever builds on it. Their types are `string`, `number`, `boolean`, `object` and `list`.
- `alert` raises a WeManageIt alert at that level for each event; an event that says `resolve: true` resolves it.

**Sources** are where WeManageIt learns of events, per connection:
- **Polling**: `poll`, a read handler, runs every `every` (1 minute to 24 hours). It is given the `cursor` it returned last, any JSON up to 4 KiB (`null` the first time), and returns `{ events, cursor }`. Several Core replicas run each poll once.
- **Webhooks**: each connection has a public address, `POST /hooks/plugin-events/<plugin>/<source>/<connection>` (`default` for a plugin with one connection).
  - The address answers 404 until an administrator makes a secret for it on the plugin's **Events** tab. **New secret** replaces it at once, needs a recent sign-in, and shows it once.
  - WeManageIt checks every request before the handler runs. With `verify: "hmac-sha256"`, the hex HMAC-SHA256 of the body with the secret must be in `header`, optionally prefixed `sha256=`. With `token`, the secret must be in `header`, by default `Authorization: Bearer <secret>`. With `query`, it must be in `?token=`, for services that only take an address.
  - The handler gets `{ body, headers, address }` (without the token header) and returns `{ events }`, optionally with the `status` and `body` to answer. `ctx.webhookUrl("<source>")` gives a handler the connection's address, such as for a setup snippet; the secret never reaches a handler.
  - Bodies are up to 1 MiB.

**An event** a source returns:

```ts
{ type: "ticketAwaitingReply", id: "awaiting-t2-1", key: "t2", title: "…", message: "…",
  data: { ticketId: "t2" }, resolve: false, environmentId: "…" }
```

WeManageIt records each event once per connection by its `id`, so an event that every poll repeats while a condition lasts counts once. Give it an `id` that changes only when the condition does, such as the last message's number. Events are kept 30 days. For each new event WeManageIt:

1. raises or resolves the event's alert, keyed by type, connection and `key`. There is at most one open alert per key; raising it again at the same level changes nothing.
2. starts the [triggers](TRIGGERS.md) of kind **Plugin event** that listen for it. Their Flow or Action gets the event: `plugin`, `pluginName`, `connection`, `connectionName`, `event`, `label`, `id`, `key`, `title`, `message`, `resolve`, `data` and `at`. A trigger can limit itself to one connection.
3. records it in Activity as `plugin.event`, with what it did.

An event type can also be a change in [Recent Changes](CHANGE-TIMELINE.md): see [Changes a plugin reports](#changes-a-plugin-reports-api-18).

A source returns at most 100 events at a time, with titles up to 200 characters, messages up to 2000 and data up to 64 KiB each. Requests without the secret are answered 401, counted on the Events tab, and recorded in Activity as `plugin.webhook.rejected` at most once a minute per source.

### Flow steps

```json
"contributes": { "flowSteps": [{
  "id": "create-order", "label": "Create an order", "description": "…", "handler": "createOrder",
  "inputs": [{ "id": "clientId", "label": "Client ID", "type": "text", "required": true },
             { "id": "product", "label": "Product", "type": "select", "options": [...] }],
  "outputs": [{ "key": "orderId", "label": "Order ID", "type": "string" },
              { "key": "total", "label": "Total", "type": "number" }]
}] }
```

Flows get a **Plugin step** for each one (OpenFlow `type: "plugin"`, `path: "plugin:<plugin>:<step>"`, and `x-wmi-connection` naming the connection by name or ID when the plugin has several).

- **Before the call**, WeManageIt checks the step's inputs against `inputs`: required inputs are given, numbers and booleans have their type (`"2"` becomes `2`), select values are options, and nothing undeclared is passed. A refused input never reaches the plugin.
- **The call** runs the handler, read or write but not a job, in the Flow's coordinator, as the administrator who started the run. That administrator must still be an active administrator. Retries, timeouts, mocks and skip conditions work as for other steps. Each call is recorded in Activity as `plugin.call`, with the Flow run and step.
- **After the call**, the result must be an object with each declared output of its declared type. Other keys pass through. Later steps read it as `results.<step>`.

For example, a trigger on **Order accepted** can start a Flow whose plugin steps create and accept the order, then whose Action steps provision its stack.

### Self-signed certificates

Deno does not trust a self-signed server certificate, even one given as its own CA, so the API 3 `certificate` field helps only with a private CA. For a service with its own self-signed certificate, pin it:

```json
"connection": { "fields": [
  { "id": "url", "label": "Address", "type": "url", "required": true },
  { "id": "pin", "label": "Certificate fingerprint", "type": "fingerprint", "hint": "SHA-256, as your browser shows it" }
] },
"egress": ["{url} pin {pin}"]
```

When a fingerprint is set, handlers' requests to the host go to Core, which makes them trusting only the certificate with that SHA-256 fingerprint. Deno is not given the host, so a handler cannot reach it without the pin. Redirects are not followed; request bodies are up to 2 MiB and responses up to 8 MiB. When the field is empty, the host is reached directly with the usual trust.

One entry can offer a pin and an agent, `"{url} pin {pin} via {server}"` in that order: a connection sets one of the two, and saving both is refused, since an agent's request would not use the pin. Each host is declared once in `egress`.

### What the review shows

The install and update review lists, as wider access:
- the events and their alerts;
- polling and webhooks, with how each webhook is verified;
- each Flow step and that it runs as whoever runs the Flow.

What it adds lists the Flow steps, the events triggers can listen for, and the alerts. An update lists events, alerts and sources that are new.

### Handler start-up

Each call still starts a Deno process: about a quarter of a second on a desktop. Core extracts each bundle once, into a directory named by the hash of its files, so Deno's cache keeps their compiled code and does not grow with every call. Copies unused for a week are removed. A pool of warm Deno workers is not used: workers would keep one call's module state for the next, and each call's network access and token are set when its process starts.

## Richer forms and large directories (API 5)

With `"api": 5`, a plugin's forms and tables can do what integrations with directories of thousands of objects need, such as a mesh network's peers and policies or an identity provider's users, flows and providers: fields that take several values, repeat or start at a row's values, results that open blocks or show a secret once, tables paged by the service, and tabs that depend on what the service offers. Everything from API 4 still applies. The example in [web/tests/fixtures/plugin-api5](../web/tests/fixtures/plugin-api5) uses every feature without a real service; [the design](design/plugin-api-5.md) records why each works as it does.

API 5 plugins are left out by WeManageIt versions that implement API 4 or older, as catalogs do with any newer API.

### Fields (API 5)

These work in action dialogs, form sections and row details; the connection keeps the API 4 types, and API 6 also allows `list`, `multiple` and `when` there.

```json
{ "id": "groups", "label": "Groups", "type": "select", "multiple": true, "optionsFrom": "groupOptions", "search": true },
{ "id": "ssh", "label": "SSH", "type": "boolean" },
{ "id": "sshUsers", "label": "SSH users", "type": "text", "when": { "ssh": true } },
{ "id": "rules", "label": "Rules", "type": "list", "min": 1, "max": 10, "fields": [
  { "id": "protocol", "label": "Protocol", "type": "select", "options": [...] },
  { "id": "ports", "label": "Ports", "type": "text", "when": { "protocol": ["tcp", "udp"] } }
] },
{ "id": "document", "label": "Policy", "type": "code", "language": "yaml" },
{ "id": "metadata", "label": "SAML metadata", "type": "file", "accept": ".xml", "maxBytes": 65536 }
```

| Field | The handler gets |
| --- | --- |
| `select` with `multiple: true` | `string[]`; `default` takes an array. Drawn as a checklist, searched when long. Also in table filters and Flow step inputs. |
| `search: true` (with `optionsFrom`) | The options handler gets `{ query }` as the person types, for lists too long to load at once. |
| `optionsArgs` | Fixed input for the options handler, such as `{ "designation": "authorization" }`. |
| `when` | The field shows only while each field it names (earlier in the same list or list item) has one of the values; booleans compare as `true` or `false`. A hidden field is neither sent nor required. |
| `list` with `fields`, `min`, `max` | `object[]`, one object per item (up to 100). Items cannot hold lists or files. Not in filters. |
| `code` with `language` | The text. `python`, `yaml`, `json`, `javascript`, `shell`, `sql` or `text`; JSON is checked before submit. |
| `file` with `accept`, `maxBytes` | `{ name, type, size, base64 }`, up to 1 MiB, read in the browser and not stored by WeManageIt. Action dialogs and forms only. |

Fields can start at current values:
- a row action's `values` maps its fields to row keys: `"values": { "name": "name", "groups": "groups" }`;
- a form's `values` names a read handler that gets the form's input (in a detail, the bound values) and returns `{ <field id>: value }`. It is read again after each write.

### Tables, actions and forms (API 5)

- **Paging by the source.** `"paging": "server"`, optionally `"pageSize": 10–500` (default 50). The source gets `page` (from 1) and `pageSize`, and after **Load more** the `cursor` it returned, and returns `{ rows, total?, next? }`. With `next` the table offers **Load more**; with `total` it shows Previous, Next and "Page 2 of 7"; with neither, Next stays available while a page is full.
- **Search on the server.** `"search": "server"` sends the search box's text as `query` once typing pauses, and starts again at page 1. `"search": true` still filters the loaded rows.
- **Link columns.** `"format": "link"` shows an `https://` address, or `{ href, label }`, opening in a new tab; a `#…` link stays in WeManageIt.
- **What follows an action.** `then` on a table action: `refresh` (the default for writes), `open` (the `{ blocks, title? }` the handler returns, in a dialog; closing it refreshes the table), `replace` (the same as `open` on a table) or `none`.
- **Results.** A table action or form shows `{ text }` with Copy and Download, and `{ secret: { label, value } }` once with Copy. A form opens returned `{ blocks }`. A block action shows a secret too.
- **A typed New flow.** A toolbar action asks for the kind and names a read handler returning that kind's form as blocks, with `then: "open"`; submitting the form closes the dialog and refreshes the table.
- **Danger forms.** `"danger": true` draws a form's button as a danger button; `"confirm": "…"` asks first.
- **A tab refreshes together.** A form, a view's action or a write action on a tab refreshes the tab's other sections, as in a row's detail.

### Secrets

```ts
return { message: "Created Servers", secret: { label: "Setup key for Servers", value: key } };
```

The secret is shown once, in a dialog with Copy. WeManageIt checks it (a label up to 80 characters, a value up to 16 KiB), keeps no copy, and records the call in Activity as `plugin.call` with "secret shown: <label>", never the value, even from a read handler. A job handler's result is not shown, so a job cannot show a secret.

### Tabs that depend on the service

```json
"page": { "title": "Mesh", "capabilities": "capabilities", "tabs": [
  { "id": "traffic", "label": "Traffic", "requires": "cloud", "sections": [...] },
  { "id": "settings", "label": "Settings", "sections": [{ "type": "form", "requires": "!cloud", ... }] }
] }
```

The `capabilities` read handler returns `{ <flag>: boolean }` for the chosen connection. It is read when the page opens and after the connection is saved or tested. A tab or section with `requires` shows only when the flag is true, or with `!flag` when it is not. If the handler fails, every tab and section shows, with a notice.

### Deep links

`#plugin/<id>/<tab>?detail=<key>` opens the tab and the detail of the row whose `key` matches, in its first table with a `detail`, such as from an Overview's `link` block or a link column. A row on another page opens with only its key, so bind details to the key.

### Alert levels from events

```json
"alert": { "levelFrom": "severity", "map": { "alert": "critical", "warn": "warning", "notice": "none" }, "level": "info" }
```

The level comes from the event's `data.severity`: `map` turns a value into `info`, `warning`, `critical` or `none` (the event is recorded and triggers fire, but no alert is raised); a value that is already a level is used as it is; anything else falls back to `level`, or `warning` without it. The review names the alert as "level from severity".

## Plugins inside Core (API 6)

`"api": 6` lets a plugin take part in Core's workspaces, approvals and features. Everything from API 5 still applies, and
API 6 plugins are left out by WeManageIt versions that implement API 5 or older. [The design](design/plugin-api-6.md)
records why each part works as it does; `wmi plugin init` writes `handlers/wmi-plugin.d.ts` with the types of `ctx`.

### Workspaces and scopes

An administrator enables a plugin with several connections for a workspace (the plugin's **Workspaces** settings, with
step-up; optionally letting its connections reach private networks). That workspace's administrators then keep their
own connections, and its members use them by their role there: operators run reads and writes marked
`"workspaceRole": "operator"`; other writes, step-up and approval actions need the workspace's admin role. A
workspace's connection never acts as the administrator who installed the plugin and never changes WeManageIt itself.

`connection.scopes: { label, source }` splits a connection into parts (UniFi sites, tailnets): the source handler lists
them, an administrator binds each to a workspace, and a call naming a scope is checked before the handler runs.
Handlers see `ctx.scope` and `ctx.workspace`.

### Approvals and confirmation

`"approval": { "approvers": "admins" | "workspace-admins" | "group:<name>", "when": "<read handler>", "expires": "24h" }`
on a write or job handler makes each call wait for someone else, who steps up to approve; it then runs as the person
who asked, with exactly the input the approver saw. `"confirmText": "{name}"` on an action or form makes the person type
the bound value, checked again by WeManageIt. `"type": "cidr"` fields are checked as address prefixes.

### Credentials WeManageIt holds

`connection.auth` names, per host, a `bearer`, `header`, `basic`, `query`, `oauth2-client-credentials` or `session`
credential from the connection's fields. Those fields never reach `ctx.connection`; WeManageIt adds them to requests to
that host, exchanges and caches OAuth tokens and sessions, and never follows a redirect with them. Egress may name list
items (`"{mgrs[].url} pin {mgrs[].pin}"`) and bounded selects (`"ec2.{regions}.amazonaws.com"`). A `new WebSocket()`
to a pinned host goes through WeManageIt, which trusts only the pinned certificate.

### Contributing to Core

| Manifest | Feeds |
| --- | --- |
| `contributes.assets` | The service map's inventory: asset types, relations and a collection handler |
| `contributes.search` | Search (indexed documents with `ctx.search.upsert`, or live) |
| `connection.share` | Observability data sources that reuse the connection's credential |
| `contributes.provisioners` | "Create with <plugin>" in Core's editors, such as backup repositories |
| `contributes.imports` | Core's import wizard: a scan Core plans and applies through its own API |
| `contributes.complianceFacts`, `complianceChecks`, `complianceBenchmarks` | Compliance facts and checks |
| `contributes.costs` | The [Cost](COST.md) view: a read handler Core calls for cost lines, month by month (see [Costs](#costs)) |
| host `logs`, `metrics` | `ctx.logs.write` and `ctx.metrics.write` into Observability |

Alerts and events may name a `resource` (`{ identifier: "hostname:web1" }`), `asset`, `cause`, `scope` and `labels`
for Incidents, and `ctx.alerts.acknowledge` reports an acknowledgement made in the service. A poll may return
`more: true` to run again at once.

### Costs

A plugin that reads a provider's bills declares a cost source, and Core reads it into the [Cost](COST.md) view:

```json
"contributes": {
  "costs": { "source": "costLines", "every": "6h", "months": 13, "currency": "account" }
}
```

`source` names a **read** handler. `every` is how often Core reads it (1 to 24 hours, 6 by default); `months` is how
much history Core reads the first time (1 to 25, 13 by default); `currency` is informational. The install review says
the plugin sends cost data, which people with View Costs see.

Core calls the handler per connection, as the plugin's installer, with `{ month: "YYYY-MM", cursor? }`, for the
current and previous month on every run, every month the plugin lists as open, and older closed months once. It
returns:

```ts
{
  lines: CostLine[];          // at most 1,000 a page
  cursor: string | null;      // the next page, or null
  months: { month: string; closed: boolean; source: "invoice" | "usage" }[];
  generatedAt: string;
}
type CostLine = {
  id?: string;                // a stable id for the line; otherwise Core hashes it
  ref: { provider: string; connection: string; scope: string; kind: string; id: string } | null;
  scope: string;
  month: string;              // the month asked for
  period?: { start: string; end: string };      // RFC 3339
  amount: { amount: string; currency: string }; // decimal, at most 6 decimals; ISO 4217
  tax?: { amount: string; currency: string };   // in the line's currency
  kind: "actual" | "estimate" | "forecast";
  source: "invoice" | "usage" | "pricing" | "manual";
  service: string;
  description: string;
  labels: Record<string, string>;
  invoice?: string;
};
```

`ref` is the resource the cost is for: `kind` is `<provider>:<type>` as the plugin's inventory assets use it, and
`connection` the connection Core called; `null` is an account-level cost. Core refuses a line that breaks these rules
and counts it on the source, without dropping the page. Pages are at most 4 MB, and a month at most 200 pages. A month
read again replaces the month's lines; `actual` lines replace that month's estimates, and `forecast` lines only feed
the forecast.

## Flow Builder nodes (API 7)

`"api": 7` lets a plugin add nodes to the Flow Builder. Everything from API 6 still applies. WeManageIt versions that
implement API 6 or older leave API 7 plugins out. [The design](design/plugin-api-7.md) records each choice, and the
plugins repository's *Writing node plugins* page walks through one.

API 7 adds three manifest keys:

- **`icon`:** an `.svg` in the bundle, or `lucide:<name>`. A node may have its own. An icon may hold only shapes,
  groups, gradients and clips: no scripts, event handlers, images, foreign objects or outside references. WeManageIt
  checks icons when it loads a bundle and serves them as sandboxed images.
- **`credentials`:** credential types the plugin adds to [Credentials](CREDENTIALS.md) as `plugin:<plugin>:<id>`.
  - `fields` is the form.
  - `hosts` lists the only hosts the credential is sent to, each also in `egress` (or under a `*.domain` entry there).
  - `auth` (`bearer`, `header`, `basic` or `query`) or `oauth2` says how WeManageIt adds the credential.
  - Secret fields never reach expressions or handlers.
- **`nodes`:** up to 50 nodes. Each has:
  - credential slots: the plugin's own types, a built-in type (`api_key`, `bearer_token`, `basic_auth`, `header_auth`,
    `oauth2`) or `connection`;
  - shared `parameters`;
  - a default `request`;
  - either `operations` or a `trigger`.

**Operations** are either declarative or run by a handler:

- **Declarative:** a `request` with `{{ }}` expressions over `$parameter`, `$json`, `$item` and the credential's
  non-secret fields. Parameters can `send` themselves to the query, body, a header or the path. The `response` gives
  `items`, a `map`, `errors` and `pagination` (offset, page, cursor, nextUrl or linkHeader). WeManageIt sends up to 4
  requests at once, retries 429 and 5xx responses, and refuses a host that neither the plugin nor the credential
  allows. An answer that is a file (a binary content type, such as a PDF or an image) becomes one item with the file as
  its `data`, kept in the binary data store as HTTP Request keeps one; `items`, `map`, `errors` and `pagination` are not
  used for it. Poll triggers and loaded options still refuse a file.
- **Handler:** a handler with `"mode": "node"`, which gets up to 100 items at a time and returns `{items}` or
  `{outputs}`.

Each operation's `action` sets how it is gated:

- `read` and `write` need the Flow's usual rights.
- `infra` asks for an [Approval](APPROVALS.md) on every run.

Without an `action`, an operation reads when it is a GET or a read handler. Otherwise it is `infra` in the dns,
storage, cloud, security, access and identity categories, and `write` in the rest.

An operation can also set `mode` (`perItem`, the default, sends one request per item; `once` sends one for the first
item), `batch` (`size` 1 to 16 requests at once, and an `interval` of up to 1m between groups) and `workspaceRole`
(`operator` or `admin`), the workspace role the run's owner needs, as for API 6 calls. [Evaluations](FLOW-EVALUATIONS.md)
skip every operation that isn't a `read`.

**Triggers** take exactly one of three forms:

- `poll`: a read handler that keeps its own state, or a request with `dedupe` or `since`. It runs every `every` (1m to
  24h, 5m by default). The first poll only records what is already there.
- `webhook`: WeManageIt gives the saved node a public address, `/hooks/plugin-nodes/{flow}/{node}`, and verifies each
  request with `hmac-sha256`, `hmac-sha1`, `timestamped-hmac-sha256`, `token` or `query`. The secret is shown once, when it is
  made, after a recent sign-in. Optional `subscribe` and `unsubscribe` handlers register the address with the service.
- `event`: one of the plugin's API 4 events.

`optionsFrom` loads a parameter's choices from a read handler or a request, with search and paging.

Plugins written for API 4–6 need no changes. Their Flow steps appear as nodes (`plugin:<id>:step:<step>`), and their
events appear as a trigger node (`plugin:<id>:events`).

`wmi plugin init --template node|node-handler|trigger` starts a node plugin with `plugin.schema.json` and the handler
types. `wmi plugin node <dir> <node> [operation] --input FILE` prints the request an operation would send, with
secrets redacted; `--send` sends it.

### How a credential type is sent

A credential type's `auth` entries say how WeManageIt adds it to each request to one of its `hosts`. Values are
templates over the credential's fields, such as `"Token {key}"`; a value that carries a secret must name a secret
field. Expressions never see secret fields, whichever way they are sent.

| `type` | Takes | WeManageIt adds |
| --- | --- | --- |
| `bearer` | `token` | `Authorization: Bearer …` |
| `header` | `name` (letters, digits and hyphens), `value` | that header |
| `query` | `name` (letters, digits, hyphens and underscores, such as `auth_token`), `value` | that query parameter |
| `basic` | `username` (may be left out for an empty one, as Lemlist wants), `password` | `Authorization: Basic …` |
| `body` | `name`, `value` | that field in a form or JSON object body (a POST with no body gets a form body); never in a GET |
| `token-exchange` | `exchange`, and optionally `in`, `name`, `prefix` | a short-lived token WeManageIt signs in for |
| `hmac` | `sign`, `name`, and optionally `in`, `prefix` | an HMAC of each request, made as it is sent |
| `jwt` | `sign`, and optionally `in`, `name`, `prefix` | a JWT signed for each request |
| `aws-sigv4` | `sign` | AWS Signature Version 4 |
| `azure-shared-key` | `sign` | Azure Storage, Table or Cosmos DB Shared Key |
| `snowflake-jwt` | `sign` | Snowflake's key-pair JWT |

A type may list up to 4 entries; WeManageIt applies them in order (a key ID header, then a signature, for example).

**Token exchange** signs in at `exchange.url` and sends the token it gets back with every request:

```json
"auth": [{
  "type": "token-exchange",
  "exchange": {
    "url": "{url}/api/v1/auth",
    "body": { "type": "normal", "username": "{username}", "password": "{password}" },
    "token": "auth_token"
  }
}]
```

- `url` is a fixed https address on one of the type's `hosts`, or starts with a url field that is one of them
  (`{url}/api/v1/auth`). Other fields may fill in its path, never its host.
- `method` is `POST` (the default), `PUT` or `GET`; `bodyType` is `json` (the default) or `form`. `body` and
  `headers` are templates over the type's fields, secrets included. `username` and `password` sign in with Basic
  auth (FileMaker).
- `token` is the path to the token in the JSON answer (`access_token`, `response.token`, `data.0.token`).
  `expiresIn` is the path to its lifetime in seconds; `ttl` (1m to 24h, 1h by default) bounds it.
- The token goes in a header, `Authorization` by default, after `prefix`, which is `"Bearer "` by default for
  `Authorization` and empty otherwise. `"in": "query"` with a `name` sends it as a query parameter instead.
- WeManageIt keeps the token sealed with the workspace key and signs in once for every replica. It signs in again when
  the token expires, after a 401 (and retries the request once), and whenever the Credential is saved. A failed
  sign-in shows on the Credential with its HTTP status, never the service's answer.

**Signing** (`hmac`, `jwt`) happens as each request leaves WeManageIt, after the other entries, so a signing entry
comes last and covers what they added. Unleashed signs its query string beside an ID header:

```json
"auth": [
  { "type": "header", "name": "api-auth-id", "value": "{apiId}" },
  { "type": "hmac", "name": "api-auth-signature", "sign": { "key": "{apiKey}", "message": "{request.query}" } }
]
```

Ghost's Admin API takes a short JWT signed with its `id:secret` key:

```json
"auth": [{ "type": "jwt", "prefix": "Ghost ",
  "sign": { "key": "{adminKey}", "keyEncoding": "hex", "split": ":", "audience": "/admin/" } }]
```

- `sign.key` names the secret field that holds the key. `keyEncoding` is `utf8` (the default), `hex` or `base64`;
  RSA and EC keys are unencrypted PEM. `split` divides the key into an ID (the JWT's `kid`) and the key.
- Templates in `sign` read the type's fields and the request's parts: `{request.method}`, `{request.host}`,
  `{request.path}`, `{request.query}`, `{request.body}`, `{request.url}`, `{request.timestamp}` (Unix seconds),
  `{request.timestampMs}`, `{request.date}` (an HTTP date) and `{request.nonce}`. A part is filled in once, so the
  body's own text never fills in a field.
- `sign.headers` are set before signing, such as `"X-Timestamp": "{request.timestamp}"`. Like JWT claims, they are
  sent as they are, so they may not name secret fields.
- `hmac`: `algorithm` is `sha256` (the default), `sha1` or `sha512`; `message` is what is signed; `encoding` is
  `base64` (the default), `hex` or `base64url`. The signature goes in the header or query parameter `name`, after
  `prefix` (empty by default).
- `jwt`: `algorithm` is `HS256` (the default), `HS384`, `HS512`, `RS256`, `RS384`, `RS512`, `ES256` or `ES384`.
  WeManageIt sets `iat` and `exp` (`ttl` later, 5m by default, at most 1h), and `keyId`, `issuer`, `subject`,
  `audience` and string `claims` as given. The token goes in `Authorization` after `"Bearer "` unless `name` and
  `prefix` say otherwise.

**Cloud signing** lets a plugin reach AWS, Azure Storage and Cosmos DB, and Snowflake without a Core node. These
entries set `Authorization` and their date headers themselves, so they take no `name`, `in` or `prefix`.

- `aws-sigv4`: `sign.accessKeyId`, `sign.key` (the secret access key) and optionally `sign.sessionToken`.
  `sign.region` and `sign.service` may be fixed, read a field (`{region}`), or be left out, when WeManageIt reads them
  from an AWS host (`dynamodb.eu-west-1.amazonaws.com`, `bucket.s3.us-east-2.amazonaws.com`; a global endpoint is
  `us-east-1`), so a node picks its region by the address it calls. The body is hashed and signed, and the path and
  query are sent in AWS's encoding, exactly as signed.
- `azure-shared-key`: `sign.account` and `sign.key` (the base64 account key). `sign.variant` is `storage` (the default:
  blobs, queues, files and Data Lake), `table` or `cosmos` (a Cosmos DB master key, which needs no account).
  `x-ms-version` is sent when the request gives none: `sign.version`, or 2023-11-03, 2019-02-02 and 2018-12-31.
- `snowflake-jwt`: `sign.account`, `sign.user` and `sign.key` (an unencrypted PEM private key). The token is issued
  by `ACCOUNT.USER.SHA256:<public key fingerprint>`, upper case and without an account locator's region, for 5
  minutes (`sign.ttl`, at most 1h), with `X-Snowflake-Authorization-Token-Type: KEYPAIR_JWT`.

```json
"auth": [{ "type": "aws-sigv4", "sign": { "accessKeyId": "{accessKeyId}", "key": "{secretAccessKey}", "region": "{region}" } }]
```

Webhook triggers may also verify `hmac-sha1` signatures (Taiga's), a hex HMAC-SHA1 of the body in the `header` given.

`oauth2`, instead of `auth`, makes the type an OAuth2 client: the manifest fixes the provider's addresses and scopes,
and the person creating the Credential brings a client ID and secret.

A provider whose addresses differ per tenant takes them from the type's fields. `authUrl` and `tokenUrl` may start
with a url field (HaloPSA's `{url}/auth/token`) or name text and select fields (Shopify's
`https://{shop}.myshopify.com/admin/oauth/access_token`). A text or select field must hold a host name or a part of
one, such as `acme`; anything else is refused when the Credential is saved, so a field can never point an address
somewhere its template does not. Secret fields may not fill in addresses. Changing a field that fills one in means
connecting the Credential again.

`scopes` may name fields the same way, each scope on its own: Microsoft Dataverse asks for
`"scopes": ["offline_access", "{url}/user_impersonation"]`, where `{url}` is the environment's address.

`tokenPrefix` replaces `Bearer` before the token in `Authorization` (Zoho's `Zoho-oauthtoken`). `tokenHeader` sends the
token in another header instead, with no prefix unless `tokenPrefix` gives one: Shopify's Admin API takes
`"tokenHeader": "X-Shopify-Access-Token"`. `tokenParams` adds up to 10 fixed fields to every token request, such as
Shopify's `{"expiring": "1"}`. They are plain text, never `{field}`s, and cannot replace a field Core sets (`grant_type`,
`code`, `redirect_uri`, `refresh_token`, `client_id`, `client_secret`, `code_verifier` or `scope`).

A service with several data centres names them with a select field. A host in `hosts` may be built from select
fields, such as `www.zohoapis.{dc}`; every choice must also be in `egress`, and a Credential is only sent to the host its
choice makes. The OAuth2 addresses take the same field: `https://accounts.zoho.{dc}/oauth/v2/token`.

## Notifications (API 8)

Plugin API 8 lets a plugin add to Notifications: event types for the catalog, kinds of source someone can add under
Notifications › Sources, Channel providers under Add Channel, and default templates for its event types. They go in
`contributes.notify`:

```jsonc
"api": 8,
"category": "notifications",
"contributes": {
  "notify": {
    "eventTypes": [
      { "key": "pterodactyl.server.offline", "label": "Server Offline", "severity": "critical",
        "fields": [{ "name": "server", "label": "Server" }], "example": { "title": "mc-1 is offline" } }
    ],
    "sources": [
      { "id": "panel", "label": "Pterodactyl Panel", "mode": "poll",
        "settings": [
          { "name": "url", "label": "Panel Address", "type": "url", "required": true, "egress": true },
          { "name": "apiKey", "label": "API Key", "type": "secret", "required": true }
        ],
        "poll": { "handler": "poll", "intervalSec": 60 },
        "setup": "docs/setup.md",
        "eventTypes": ["pterodactyl.server.offline"] }
    ],
    "providers": [
      { "id": "hookshot", "label": "Matrix Hookshot", "group": "chat", "formats": ["markdown", "text"],
        "fields": [
          { "name": "url", "label": "Webhook Address", "type": "url", "required": true, "egress": true },
          { "name": "token", "label": "Token", "type": "secret" }
        ],
        "send": "send" }
    ],
    "templates": [
      { "eventType": "pterodactyl.server.offline", "format": "markdown", "subject": "{{.title}}",
        "body": "**{{.fields.server}}** is offline." }
    ]
  }
}
```

**Event types** have dotted lowercase keys (`alert.` and `wemanageit.` are WeManageIt's own), a label, a default
severity (`info`, `warning` or `critical`) and the fields their events carry. They join the catalog when the plugin is
installed or updated, with origin Plugin.

**Sources** are `poll` or `webhook`, with up to 30 settings (`text`, `url`, `secret`, `number`, `select`, `boolean` or
`textarea`). Someone adding a source of the kind fills them in; secret settings are sealed and never shown again.

- A **poll** source names a read handler and how often it runs (`intervalSec`, 30–86400, default 60). The handler gets
  `{settings, state, source}` and returns `{events, state}`. `state` is what it returned last time (up to 64 KiB), so it
  can remember what it has seen. A poll that fails, or returns an event Core cannot read, shows as the source's last
  error.
- A **webhook** source has an endpoint like any other source. `webhook.verification` and `webhook.mapping` are
  Notifications' own (see [NOTIFICATIONS.md](NOTIFICATIONS.md)); Core checks them when the plugin is installed. A
  read `webhook.handler` may map requests instead: it gets `{body, headers, query, settings, source}` and returns
  `{events}`, none to drop the request.
- `setup` is a Markdown file in the plugin, shown on the source's Setup tab.

An event a handler returns is `{type, title, body, severity, link, subject: {kind, id, name}, fields, dedupKey,
resolve}`, up to 100 at a time, checked and trimmed as a mapping's output is. A field that is not a string is kept as
JSON.

**Providers** are kinds of Channel, named `plugin:<plugin>:<provider>`. The delivery worker, retries and the delivery
log treat them as built-in kinds. `group` sorts them in Add Channel (`chat`, `incident`, `push`, `sms`, `email`,
`automation` or `other`); the first of `formats` is the format Notifications renders templates in for them. The write
handler `send` gets `{message: {title, body, format, severity, event, key, links}, fields}` and should throw when the
service refuses the message, so the delivery is retried. `key` names the alert or event and is the same when it is
sent again or resolved, so tell those apart by `event`. It is empty for a test message, which is never a repeat.

**Templates** are default templates for the plugin's event types, one per event type and format. Each is added once;
someone may change it, and one moved to Trash is not added again.

### What Notifications handlers may do

Core runs poll, webhook and send handlers itself. They act for nobody, need no plugin connection, and call no
WeManageIt operations. A handler reaches **only the hosts in settings marked `egress`**, on the port the address names
(443 for https, 80 for http). Every provider marks the setting holding the address it sends to; an egress setting is a
required url or text setting naming one host. An address someone typed may be on a private network or this machine,
as with connection fields; cloud metadata addresses never are. Secret settings reach only the handler: they never
appear in Core's logs, and any error the handler throws has them replaced with `••••` before it is recorded.

Uninstalling a plugin leaves its sources and Channels in place. Its poll sources say the plugin is not installed, and
deliveries to its Channels fail until it is installed again.

Existing API 4 events and `ctx.alerts.raise` keep working: they arrive as events from the WeManageIt source.

## Placement, keywords and categories (API 9)

`"api": 9` adds three things to the manifest. Everything from API 8 still applies.

| Field | |
| --- | --- |
| `area` | The workspace area whose sidebar also lists the plugin's page, besides Integrations (see [Where a plugin appears](#where-a-plugin-appears)). Needs a `page`. |
| `keywords` | Other words people search the Marketplace for. |
| `category` | Ten more categories: `devops`, `events`, `crm`, `marketing`, `commerce`, `forms`, `productivity`, `content`, `data` and `utilities` (see [Categories](#categories)). |

A manifest with an earlier `api` that uses any of them is refused with what it needs, such as `area needs api 9`.

WeManageIt is lenient where a later version might add values: an `area` it does not know means Integrations only, and a category it does not list is shown as Other. A catalog entry it cannot use is left out with a note in the Marketplace instead of failing the whole catalog.

Which WeManageIt runs which plugin API:

| WeManageIt | Plugin API |
| --- | --- |
| 1.22 and earlier | 6 |
| 1.23 to 1.25 | 7 |
| 1.26 and 1.27 | 8 |
| 1.28 to 1.33 | 9 |
| Later versions | 11 |

WeManageIt leaves out catalog entries for a newer API than it implements, so a catalog can offer an API 10 version beside an API 9 one; each WeManageIt installs the newest it can run. Versions up to 1.27 refuse the whole catalog when an entry for an API they run is invalid for them, for example one with a category they do not know, so a plugin's API 8 and earlier versions keep the older categories and fields. WeManageIt reads catalog indexes up to 64 MiB from the release after 1.35, 32 MiB from 1.25 to 1.35, and 4 MiB in 1.24 and earlier. A larger index is refused before it is read in full, with the limit in the message, and the catalog keeps the last index it verified.

## Credentials per path and private addresses (API 10)

`"api": 10` adds two things to the connection. Everything from API 9 still applies, and WeManageIt versions that implement API 9 or older leave API 10 plugins out.

**A credential per part of an API.** A Core-held credential (`connection.auth`, API 6) may name a `path`. It is then added only to requests whose path starts with it. Some services take one key for their administration API and another for their user API on the same host, such as a game server panel:

```json
"auth": [
  { "host": "{url}", "type": "bearer", "token": "{appKey}", "path": "/api/application/" },
  { "host": "{url}", "type": "bearer", "token": "{clientKey}", "path": "/api/client/" }
]
```

- A path starts and ends with `/`, without `.` or `..` segments, a query or spaces. A session (`"type": "session"`) covers its whole host and takes no path.
- A request gets the entry with the longest path that starts its own path as sent. A request under neither path gets no credential, and so does a path a server may read differently than WeManageIt: one with an encoded slash, backslash or dot, a `.` or `..` segment, or an empty segment (`//`).
- A host may have several entries when each has its own path (or, as before, each has a `when`).
- For every Core-held credential, with or without a path: it is added only to requests with the scheme of the address typed (https for a fixed host), so a handler cannot send it over plain http, and only on that address's port. Core never follows a redirect with it.
- When someone changes a connection's address to another scheme, host or port, its saved secrets must be typed again: they are never sent to the new address unless re-entered.

**Private addresses only when an administrator says so.** By default, an address an administrator typed into a connection may be on a private network or this machine. A url field with `"private": "<field>"` may be only while that boolean connection field is on:

```json
{ "id": "url", "label": "Panel Address", "type": "url", "required": true, "private": "internal" },
{ "id": "internal", "label": "Panel Is On A Private Network", "type": "boolean" }
```

While the switch is off, Core refuses to connect to a private, loopback or shared address for that host, whatever its name resolves to: for requests Core sends (Core-held credentials, pinned hosts), the address is checked as Core connects; for a handler's own requests, an address literal is refused before the handler starts and Deno's deny list keeps the private ranges. Cloud metadata addresses are never reached, switch or not.

While the switch is on, requests Core sends still never reach this machine (loopback), an unspecified address or a link-local address through a name, in any spelling (IPv4-mapped, NAT64, 6to4); only an address typed as loopback, such as `http://127.0.0.1:8080`, reaches loopback. The check is made on the address Core connects to, so a name that resolves elsewhere later (DNS rebinding) changes nothing. Who may turn the switch on: instance administrators on instance connections; on a workspace's connection, its administrators, and the switch then counts only when an instance administrator allowed private networks for that workspace. Turning it on or off is recorded in Activity with the connection (`plugin.connection ... turned on internal`).

Limits an administrator should know: Deno's deny list takes IPv4 ranges only, so a handler's own requests (not those Core sends) to a name that resolves to a private, link-local or loopback IPv6 address are not refused by range. A private address an administrator allows may be another service of theirs, such as a database on the same private network; the switch allows the address typed, on its port, and nothing else.

## Guarded actions (API 11)

`"api": 11` lets a plugin ask Core to guard the actions that change another system, such as restarting or deleting a game server. Core enforces the guards on every call to a guarded handler, so a person cannot get past them by calling the handler some other way. They guard the handler, not the remote service: see [What Core guarantees and what a plugin author must still do](#what-core-guarantees-and-what-a-plugin-author-must-still-do). Everything from API 10 still applies, and WeManageIt versions that implement API 10 or older leave API 11 plugins out.

```json
"rights": [
  { "id": "power", "label": "Game Server Power", "description": "Start, stop, restart and kill game servers." }
],
"handlers": {
  "power": { "file": "handlers/actions.ts", "export": "power", "mode": "write", "label": "Power",
             "right": "power", "enabledBy": "allowPower", "change": true,
             "audit": ["server", "signal", "servers"], "bulk": { "arg": "servers", "max": 25 } }
}
```

- **`rights`**: up to 16 rights of the plugin's own (32 from API 15). Role templates offer each as `plugin:<plugin>:<id>`, labelled with the plugin's name. A plugin right covers no WeManageIt operation, only the plugin's handlers that name it. Like other rights for changing other systems, plugin rights are separated from administration: while separation of duties is on, an administrator who is not a super administrator needs the right granted too. Their tenancy scope is tenant-safe: a right only adds to what a person may already do with a connection they can use.
- **`right`**: whoever calls the handler must hold that right, as well as the role the call needs on the connection. A workspace member with the right may call it on their workspace's connections, never on others.
- **`enabledBy`**: a boolean connection field that must be on. It is off until someone who manages the connection turns it on (an instance administrator, or for a workspace's connection, that workspace's administrators), so each kind of action stays off on each connection until someone chooses it. Core reads it from the saved connection, which a plugin cannot change, and Activity records who turned it on.
- **`change`**: Core asks the Change Calendar before the handler runs, with the action and the audited inputs as the label. A freeze or a change window refuses it. In an edition without the Change Calendar there is nothing to ask.
- **`audit`**: up to 8 inputs recorded with the call in the audit trail, after the handler's name: `plugin/handler server=abc signal=restart`. Values are cut to 100 characters with control characters replaced, and a list names its first 10 items and how many there were. Do not name secret inputs.
- **`bulk`**: an input list capped at `max` items (1 to 100). A longer list, or a value that is not a list, is refused before the handler runs.

The guards apply to `write` and `job` handlers that a person calls. A handler with a `right`, `enabledBy` or `change` runs only after Core checked them for that person: from the plugin's page or the API (`POST /api/plugins/{id}/call/{handler}`), when an approved call runs, or when a queued job starts. Every other way Core runs handlers is refused for it, and the manifest check refuses a guarded handler named by a schedule, source, hook, install or startup handler, Flow step, provisioner, import, Notifications provider or Builder trigger. Typed confirmation (`confirmText`), `stepUp` and `approval` still apply as before. When a call waits for an approval, Core checks the switch, the right and the Change Calendar again when the call is approved, and a queued job checks them again when it starts, since any of them may have changed. An approved call runs once; resolving the approval again runs nothing.

An update that takes a `right`, `enabledBy` or `change` off an action asks for more than the installed version (its grants name `unguarded:<handler>:right`, `:switch` or `:change`), so it is installed only after an administrator allows it, and the update review lists the check it drops.

### What Core guarantees and what a plugin author must still do

Core guarantees, for every plugin, including one written by someone you do not trust:

- A guarded handler never runs without its checks for the person calling: the role on the connection, the right, the connection's switch, the bulk cap on the input Core passes to the handler, the Change Calendar, typed confirmation, step-up and approval. A right is checked on the person, never on the plugin, and an approved call runs as the person who asked, with exactly the input that was approved.
- The audit entry is written by Core from the call's input, not by the plugin, so a plugin cannot forge or suppress it. It records what Core passed to the handler, not what the handler then sent to the remote service.
- A plugin cannot grant rights: role templates are edited only by administrators, plugin rights are named `plugin:<plugin>:<right>` and never cover a WeManageIt operation, and plugin tokens cannot call `/api/iam`, `/api/auth` or `/api/plugins`.
- A Core-held credential is added only to requests to its host, scheme, port and path, never followed through a redirect, and the handler never sees it.
- `ctx.wmi` calls act with exactly the calling person's access, limited to the operations the manifest declares; the `X-WMI-Request` header the runtime sends does not widen them.

A plugin author must still:

- Put every change to the remote service behind a guarded handler, or, for a Flow, a guarded node operation (API 12). Core guards handlers, not the service: any handler of a plugin, read handlers included, can send any request the connection's credentials allow. Guards protect against people with partial access, not against the plugin's own code, which is why an administrator reviews a plugin before installing it.
- Check that the target belongs to the connection (a server the connection listed, not any ID the caller sends), read it back before changing it, and refuse an answer about another target.
- Ask `ctx.rights.holds` for the other rights an action's input implies (API 12), and refuse what the person does not hold.
- Count and de-duplicate the bulk list it uses; Core caps the list's length, not what each item means (a nested list or a comma-separated string inside one item counts as one).
- Never retry a change, and keep a repeat guard for destructive ones.
- Treat everything the remote service returns as untrusted text, and keep secrets out of the store, search documents, logs and results.
- Not name a secret input in `audit`.

What an administrator should know: the remote service's answers, including its error messages and response headers, reach the handler, so a service that echoes request headers back can show the handler the credential Core added. Choose connection addresses you trust; the connection's host is trusted by the administrator who types it.

## Live consoles (API 12)

`"api": 12` lets a plugin show a service's live console, such as a game server's, in a `console` section. Core relays it, not the plugin and not the browser: Core runs the console's open handler, dials the WebSocket it names, sends the browser plain lines and sends back the lines a person types. Everything from API 11 still applies, and WeManageIt versions that implement API 11 or older leave API 12 plugins out.

```json
"consoles": [
  { "id": "server", "label": "Console", "open": "consoleOpen", "ports": [443, 8080, 8443],
    "right": "console-view", "enabledBy": "allowConsoleView", "audit": ["server"],
    "input": { "right": "console", "enabledBy": "allowConsole", "max": 200, "perMinute": 20, "change": true } }
],
"page": { "tabs": [{ "sections": [{ "type": "table", "detail": { "bind": { "server": "identifier" },
  "sections": [{ "type": "console", "console": "server" }] } }] }] }
```

- **`open`**: a read handler that only Core runs, when a person opens the console and when its credential needs renewing. Calling it from the page or the API, a Flow, a schedule or anything else is refused, and it may not carry guards of its own. It gets the detail's bound values and returns the socket and its messages:

  ```json
  { "socket": "wss://node.example.com:8080/api/servers/abc/ws", "origin": "https://panel.example.com",
    "auth": { "event": "auth", "args": ["<token>"] }, "after": [{ "event": "send logs", "args": [null] }],
    "input": { "event": "send command", "args": ["{line}"] },
    "output": [{ "when": { "event": "console output" }, "text": "args.0" }, { "when": { "event": "status" }, "status": "args.0" }],
    "renew": [{ "event": "token expiring" }, { "event": "token expired" }] }
  ```

  Whatever it returns, such as a short-lived token, stays in Core. When a `renew` message arrives, Core runs the handler again (at most every 20 seconds) and sends the new `auth`; a renewed answer that names another host closes the console. Every string in `input` that is exactly `{line}` becomes the typed line, as a JSON string, so a line cannot change the message's shape.
- **`right`** and **`enabledBy`**: who may watch, as for a guarded action. Both are required. The `input`'s own right and switch say who may type, and with `change` each line asks the Change Calendar.
- **`audit`**: up to 8 of the open handler's inputs recorded with the console's entries: `plugin.console.open`, `plugin.console.end` (with how long it was open and how many lines were sent) and `plugin.console.input` for every line, written before the line is sent. The line is recorded with what looks like a credential masked (`password=…`, bearer tokens, keys, long opaque strings, as search does) and cut to 100 characters; the service still gets the line as typed. Masking is a safety net, not a guarantee: a password typed on its own, such as a short one, may still be recorded.

Core enforces, whatever the plugin returns:

- The browser asks for a single-use ticket valid for one minute (`POST /api/plugins/{id}/consoles/{console}/tickets`, after the connection's operator role, the right and the switch are checked), then opens `GET …/consoles/{console}/socket/{ticket}` with the `wmi.plugin-console.v1` subprotocol and a matching Origin. The ticket works once, for the person it was made for. Once the person's access is checked, a failure to open or reach the console reaches the page as the reason it closed, and is audited as a failed `plugin.console.open`.
- Core dials only an address the connection names, on that address's port, or a host the open handler names on one of the console's declared `ports` (up to 8, such as `[443, 8080, 8443]` for a game panel's nodes). A console without `ports` reaches only the connection's own addresses. Each port is a grant of its own (`console:<id>:port:<n>`), so the install review shows where each console may connect, and an update that adds a port asks consent again. Any other address or port closes the console before anything is dialled, so a plugin cannot use a console as a tunnel to another port, such as a database next to the panel.
- Core dials the socket through the same checked dialer as every request it makes for a plugin: never metadata addresses, never this machine or link-local addresses, private addresses only when the connection's private switch is on (API 10), and plain `ws://` only then. The address is resolved once and the checked address is dialled; a redirect on the handshake is refused. No Core-held credential, cookie or header other than the `origin` the handler names is sent. While the private switch is on, a console may reach a private host other than the address typed, on a declared port: that is wider than the API 10 rule for requests, and is why ports need consent.
- Output becomes plain text: terminal control sequences (colours, cursor moves; OSC strings such as window titles, hyperlinks and clipboard writes; DCS, SOS, PM and APC strings; the 8-bit C1 forms of all of these), control characters, direction marks and overrides, zero-width and other format characters, and line and paragraph separators are removed, and invalid UTF-8 is replaced. Each message is cleaned on its own, so a sequence cut across two messages shows the rest of it as text, never as a control. Each line is cut to 2,000 characters, at most 200 lines a second reach the browser, at most 1 MiB of output waits for a browser that reads slowly (the rest is counted in a notice), messages over 1 MiB close the console and a console closes after 64 MiB in all. The page shows the text as text, never as HTML or links, and keeps the last 2,000 lines.
- Limits on each WeManageIt: a person may have 8 tickets waiting and 4 consoles open, a plugin 32 consoles open, and 64 consoles in all; past them, a ticket is refused with 429 or the console closes with the reason before anything is dialled.
- A typed line is sent only if, at that moment, the person holds the input's right, its switch is on and the Change Calendar allows it. It must be one line without control characters, within `max` (1 to 1,000, 200 by default) and `perMinute` (1 to 60, 20 by default).
- The ticket is bound to the person, their browser session, the plugin as installed, the console, the connection and the open handler's input. It is 244 random bits, kept only in the memory of the WeManageIt that made it, and never logged: request logs name the route pattern, not the path, and the audit trail names the console, not the ticket. If a reverse proxy logs request paths, a ticket in its log is already used or expires within the minute, and works only with the person's own session cookie and an Origin of WeManageIt's own address.
- The watching checks (the role, the right, the switch, the connection, the person's session and account, and the plugin as installed) run again every 15 seconds, when the person's access changes, and before every typed line; the console closes when they fail, when the switch is turned off, when the session is signed out or revoked, when the plugin is updated, replaced or removed, after 30 minutes, or when either side closes. A restart of WeManageIt closes every console and forgets every ticket. With several WeManageIt servers behind one address, a ticket works only on the one that made it.
- A console names a host chosen by its plugin, so its grants name `console:<id>` and each declared port: adding one asks an administrator's consent, and the install and update reviews list each console and where it may connect.

What an administrator should know about a plugin with a console: while someone watches it, Core holds a WebSocket open to the host the open handler names, within the rules above, and sends it the handler's `auth` and `after` messages (up to five JSON text messages of up to 8 KiB each) and every line typed by people with the input right. The plugin chooses that host from what its service tells it, such as a game panel naming its nodes, so a service that lies can point the console at another host on a declared port; Core still keeps it off this machine, link-local and cloud metadata addresses, and off private addresses unless the connection's private switch is on. A failed handshake tells the person only that it failed and the HTTP status. Watching a console is not a change and does not ask the Change Calendar; with `change`, each typed line does, as a guarded action does.

The page's console section has Open Console, Pause and Resume (new lines wait while paused), Clear and Close Console, shows the server's state as words, and shows the Command box only to people who may type.

### Guarded Flow nodes and further rights (API 12)

API 11 guards keep a handler from running from a Flow: a guarded handler named by a Builder node or Flow step is refused. API 12 lets a Flow do such a change all the same, with the same guards, through a guarded node operation:

```json
"nodes": [{ "id": "server", "title": "Game Server",
  "credentials": [{ "name": "panel", "types": ["connection"], "required": true }],
  "operations": [{ "id": "power", "title": "Power", "action": "infra", "handler": "powerNode",
                   "right": "power", "enabledBy": "allowPower", "change": true }] }]
```

- **API 24:** `ctx.containers.deploy` and `remove` may change the server that an item's `environmentId` parameter names, when the run's owner is an administrator: the Approval names it. Without this a node reaches only the servers its connection names or an administrator chose before. Name the parameter `environmentId` for that.
- **`right`**, **`enabledBy`** and **`change`** on an operation mean what they mean on a handler, checked for the run's owner: whom the run acts as (who started it, or whoever last saved the Flow for its own triggers; see [Flows](FLOWS.md)). Core checks them before the operation asks for its Approval, so a run its owner could not do is refused before anyone is asked, and again when the handler runs, since a switch, a right or a freeze may change while the Approval waits. The Change Calendar hears `plugin.<plugin>.<node>.<operation>`.
- A guarded operation must be `infra`, so someone approves every run (by default someone other than whoever started it, signed in to the app as themselves), and a trigger, webhook or poll never runs it by itself.
- It runs a `node` handler that nothing else names (no other operation, `optionsFrom` or trigger), since Core finds the guards by the handler, and its node takes only the plugin's own connection (`"types": ["connection"]`), whose switch Core reads. Its node handler is refused when run any other way.
- The node handler's run is audited as `plugin.node` with the Flow, node and run; refusals are too.
- The Change Calendar hears a Flow's change as an automation's, so a freeze on automatic changes holds it, as it holds WeManageIt's own Flow nodes.
- An operation may name its own `approval` (`"required"`, or `{ "approvers": "admins" | "workspace-admins" | "group:<name>", "expires": "24h" }` without `when`), for a change the plugin's page sends only after another person approved it. A Flow then asks those approvers instead of the node's Approvers setting, and whoever started the run never approves it, whatever the node's Not Whoever Started setting says. A write operation with an `approval` is approved on every run too.
- Who may approve: anyone who may answer the Flow's Approvals (the node's Approvers setting, or the operation's own `approval`), signed in to the app as themselves (see [Approvals](APPROVALS.md#rules-for-every-approval)). The approver does not need the plugin's right: the right is checked for the run's owner, whom the run acts as. Each guarded node asks for its own Approval, so a Flow with two guarded nodes asks twice.
- An Approval of a plugin operation is bound to every item the node runs with, as evaluated when it asked: it names each of the first 20 items' parameters (a long or multi-line value is cut, with a hash of the whole) and a hash of all items' parameters and JSON. If the run resumes with anything different, the node stops instead of running. Each pass of a loop asks again.
- An update that takes a `right`, `enabledBy`, `change` or `approval` off a Flow operation asks for more than the installed version (its grants name `unguarded:node:<node>/<operation>:right`, `:switch`, `:change` or `:approval`), so it is installed only after an administrator allows it, and the update review lists the check it drops.

A guarded action may also need more than its own right when its input decides what it changes, such as a game server schedule whose tasks may stop the server. `await ctx.rights.holds("power")` tells a guarded action's run (a write or job handler with a `right`, `enabledBy` or `change`, or a guarded node operation's handler) whether its person also holds another of the plugin's declared rights. It answers only those runs, only about the person Core checked, and only for rights the manifest declares; anything else is refused. The plugin then refuses what the person may not do. Core does not know what the input means, so this check is the plugin's own, as checking that a target belongs to the connection is.

### DNS and route cutover (API 12)

`contributes.cutover` lets recovery plans switch production traffic through the plugin, such as DNS records at a DNS host or routes at a reverse proxy (see [RECOVERY.md](RECOVERY.md#cutover)). Core names no provider: any plugin that contributes cutover is offered as a **DNS or Route Provider**, once per configured connection.

```json
"contributes": { "cutover": { "label": "DNS records", "records": "cutoverRecords", "apply": "cutoverApply", "maintenance": "cutoverMaintenance" } }
```

- **`records`**, a read handler, lists what may be switched: `{ "zones": [{ "id", "name", "records": [{ "id", "type", "name", "content", "ttl", "outside" }] }] }`. `outside` says public DNS answers `content` as it is (no proxy stands in front of it), so Core checks a change through public DNS servers; otherwise Core reads the record back through this handler. At most 500 zones and 10,000 records; text is cut to 2,000 characters.
- **`apply`**, a write handler, gets `{ "key", "changes": [{ "zone", "id", "type", "name", "from", "to", "ttl" }] }` and changes exactly those records, each only while it still holds `from` (a `ttl` of 0 keeps the record's own). It answers `{ "results": [{ "zone", "id", "ok", "content", "ttl", "error" }] }`; Core matches each result to its change by zone and ID, and a change without a matching result counts as refused. `key` is the same when Core sends the same changes again for the same step attempt, and differs for other changes, a later attempt or a revert, so a plugin can answer each once.
- **`maintenance`**, an optional write handler, gets `{ "key", "on", "records": [{ "zone", "id", "name" }] }` and shows a maintenance page in front of those records, or takes it away.

Only Core runs them, for Recovery: the plugin's page, nodes, Flows, hooks, MCP and the call route cannot (`only WeManageIt runs it`). Core calls them only for records a published plan names, only in live runs (never in drills), only after the run's Approval and only for a run an administrator started. Core checks each record before asking for a change and saves its old value, so a revert puts it back in one step. A plugin should still refuse a change whose `from` no longer matches: Core's check and the change are separate calls.
## Work issue panels (API 13)

A plugin for API 13 may add a panel to [Work](WORK.md) issues:

```json
{
  "api": 13,
  "contributes": {
    "workIssuePanel": { "label": "Deployments", "source": "issuePanel" }
  }
}
```

`source` is a read handler. Core runs it for the person looking at the issue, after checking they may browse it, with these arguments: `issueKey`, `projectKey`, `type`, `status`, `labels` and `summary`. It never receives the issue's description, comments, fields or attachments. It answers blocks as a container panel does, and its actions are handler calls, which need an administrator. Panels are drawn below the issue's links and files, once per connection.

A panel shows only after an administrator adds the plugin to **Plugins with Issue Panels** in Work Settings, and only in projects whose plugin panel switch is on (by default, projects everyone signed in may browse). The install dialog says what the panel reads. Each person runs one plugin's panels at most 60 times a minute.

## More rights, console ports and guarded settings (API 15)

`"api": 15` adds five things.

- **Up to 32 rights**, so a plugin can give each kind of change its own right (tag sync, templates, plans) instead of sharing one.
- **Console ports per connection.** A console's `portsField` names a text field of the connection that lists, comma separated, which of the console's declared `ports` this connection may use. Core refuses any other port on a host other than the connection's own addresses, even one the plugin declares, and refuses to save a list naming a port the plugin does not declare. An administrator therefore opens only the ports each panel's nodes use.

  ```json
  "consoles": [{ "id": "server", "label": "Console", "open": "openConsole", "right": "console", "enabledBy": "allowConsole",
                 "ports": [443, 8080, 8443], "portsField": "consolePorts" }]
  ```

- **Guarded settings.** A connection field's `guards` names write handlers (from API 20 job handlers too) whose behaviour the field decides, such as a field mapping that names the request a platform's terminate sends. Whoever may change the connection could otherwise point a mild action (suspend, without approval) at a destructive request. A change to such a field therefore needs what those actions need (from API 20, a new connection that leaves the field at its declared default changes nothing, so a connection that only reads does not wait):
  - the connection's name typed (**Type the Connection Name to Confirm**: an existing connection's saved name, not a new one) and a recent sign-in, always;
  - another administrator's approval when one of the handlers it names needs an approval, given in the app with a recent sign-in like every plugin approval. Core keeps the change, sealed, opens an Approval that shows the field before and after, and saves exactly that change when someone else approves it. If the connection or the plugin changed meanwhile, or a check a save runs no longer passes for the person who asked, nothing is saved and the request says so. The approval is the strictest of the handlers' own: Core administrators when one of them asks for administrators, the groups they name, and the shortest wait; a workspace's administrators approve only when every one of those handlers allows them.

  A change to an existing connection's guarded field is saved on its own: saving it together with another field, a switch or a new name is refused, so the approver sees the whole change. A secret typed again, which a new address needs, may go with it: the approval says it was set, never its value. A new connection's approval lists its other settings, secrets as set but not shown. Values are shown in full in a code block they cannot close; a change too large to show in full is refused. Changes to other fields save as before. A secret field cannot be guarded, since nobody could see what changes.

- **The caller's own email.** A guarded write handler (one with a `right`) may set `"callerEmail": true` to get the calling person's own address in `ctx.caller.email`, such as for a test email that may go only to them. No other handler gets it, and installing or updating to a version that asks for it lists `caller-email:<handler>` for consent; the Marketplace's review says which actions get your address. It is given only for a person's own call from the page or the API, or a call approved for them, which uses the address of the person who asked; a Flow, a schedule, a hook or a run Core makes itself is refused. A person with no address on their account gets none. Core does not record whether an address was verified, so the address is whatever the account has.

- **Inputs an approval hides.** A handler's `approval` may list `"hide": ["confirmEmail"]`: the approver sees those input values as dots, such as a typed confirmation that repeats a person's email. Each key must be a text field marked `"confirms": true` on an action or form of that handler, never an audited key, and never every input of an action, so the approver still sees what runs. The approval still binds the exact input by its digest, and values whose names look like secrets are hidden as before.

## Work extensions (API 16)

API 16 adds four more Work extension points. Each needs its own grant in Work Settings (**Plugins with Field Types**, **Card Badges**, **Dashboard Gadgets** and **Request Forms**) and the project's plugin switch on, as issue panels do. Every handler is a read handler, runs for the person using it (request forms run for nobody, since customers are not staff: no `ctx.wmi`, and a read's time limit), and gets only what is listed here. Work extensions run only on an instance connection: the plugin's own, or its first configured named connection that no workspace owns; with none, they are refused. These handlers run only where Work shows them: the generic handler call route refuses them.

```json
{
  "api": 16,
  "contributes": {
    "workFieldTypes": [{ "id": "serial", "label": "Serial Number", "validate": "checkSerial" }],
    "workCardBadges": { "label": "Deploy State", "source": "badges" },
    "workGadgets": [{ "id": "deploys", "label": "Deploys", "source": "deployGadget" }],
    "workRequestForms": [{
      "id": "access", "label": "Access Details", "validate": "checkAccess",
      "fields": [{ "id": "team", "label": "Team", "type": "text", "required": true }]
    }]
  }
}
```

| Extension | Handler gets | Handler answers |
| --- | --- | --- |
| Field type | `value`, `field`, `projectKey` | `{ valid, message }`; Work keeps the value as text (up to 255 characters) only when valid and shows `message` otherwise |
| Card badges | `projectKey` and `cards`: up to 200 of `{ issueKey, type, status, labels, summary }` | `{ badges: { issueKey: { text, tone } } }`; text is cut to 20 characters, tone is neutral, info, success, warning or danger, and badges for cards not asked about are dropped |
| Gadget | `projectKey` | Blocks, as a panel's; actions are not offered |
| Request form | `values` (only the form's own fields), `requestType`, `projectKey` | `{ valid, message }`; the answers are added to the request's description as "Label: value" lines |

Up to 10 field types, gadgets and request forms each; ids are lowercase letters, digits and hyphens; labels up to 40 characters. A request form has 1 to 20 fields of type text, textarea, number, select, boolean, email or url, without `optionsFrom`: customers never run a plugin's handlers. Field types, gadgets and request forms are named `plugin/id` where Work asks for them, such as `example-plugin/serial`. Each person runs one plugin's extension at most 60 times a minute.

Installing or updating to a version that adds a Work place lists it for consent, one key each: `work-field-type:<id>`, `work-card-badges`, `work-gadget:<id>` and `work-request-form:<id>`. Consent lets the plugin offer it; an administrator still grants each in Work Settings.

Other Work extension points from the plan are reached through existing plugin features: workflow actions and service desk automation run [Flows](FLOWS.md), whose steps and nodes plugins add (API 4 and 7).

## Flow templates, backup state, form login and wider tables (API 17)

API 17 adds what game panels and similar services needed from Core. Everything earlier APIs give stays as it was.

### Flow templates a plugin ships

`contributes.flowTemplates` lists up to 16 templates, each an `id` (lowercase letters, digits and dashes) and a `file` in the bundle: a `.json` file up to 256 KB in the form the Builder copies nodes in (`{"kind": "wemanageit/flow-nodes", "name", "description", "fill", "nodes", "edges"}`).

```json
{
  "api": 17,
  "contributes": {
    "flowTemplates": [{ "id": "safe-update", "file": "templates/safe-update.json" }]
  }
}
```

Installing or updating the plugin adds them to the default workspace's template library **archived**, marked **From Plugin** ([Flows Builder](FLOWS-BUILDER.md#start-from-a-template-or-an-import)): none is offered until a developer of that workspace restores it. An update that changes a template's name, description or graph replaces it and archives it again; a template the new version no longer ships is archived. Uninstalling archives them all. Nothing is deleted, the library keeps no credentials from a template file, and nothing runs until someone makes a Flow of a template, saves it and turns it on. A file that is not a valid template is skipped and named in the install log. Each template is listed for consent (`flow-template:<id>`).

### A node's error output

A node handler's input also has `onError`, the node's **On Error** setting. When it is `errorOutput`, the handler should throw for a failed item, as it does with **Stop**: WeManageIt then sends the items down the node's error output, so a Flow can roll back (`continueOnFail` is still true for older handlers).

### Backup state a plugin reads

Host `backups.read` lets a plugin read backup coverage with `ctx.backups.state(servers?)`: for each server (every server when none is named, at most 200), its host, Docker volumes and containers, each with its status (`protected`, `unverified`, `stale`, `unprotected` or `stateless`), a reason code, the policies that cover it and when it was last copied and last passed a restore test, judged as the [backup coverage report](BACKUP-POLICIES.md#coverage) does by default (copied within 48 hours, restore-tested within 30 days). It never gives what a copy holds, a repository's address or credentials, or keys.

- It runs for an administrator calling the plugin, or for background work Core runs with nobody calling (a poll, a schedule, a queued job) on an instance connection. A workspace's connection, a person who is not an administrator, a hook, a Work request form, an event webhook, a login, and a console or contribution run are refused.
- Plugins get a trimmed answer: per resource its kind, name, status, policies, last copy, last passed restore test and a reason code (`no-policy`, `never-copied`, `copy-stale`, `not-restore-tested`, `no-data` or `mount-not-covered`; empty when protected). Mount points, images, uncovered paths and agent errors are left out; a server whose containers could not be listed has `error: "inventory-unavailable"`. Only the servers named are read, and an answer is kept for five minutes.
- A game panel plugin can show, beside each game server, whether the server's data is backed up, without its own copy of the backup schedule.

- **`ctx.backups.apps()`** (API 24) answers for the plugin's own apps only: each container whose image or Compose project `contributes.apps` names, with its `app`, `server`, protection and named `volumes`, each volume with a protection of its own. So a plugin finds the volume behind its service without asking for a server or reading other containers. Bind mounts count toward the container's protection and are not named. The rules on who may call it are the same.

### Form login

A Core-held credential (`connection.auth`) of type `form-login` signs in with a login form, for services whose administration pages use a session cookie, such as Vaultwarden's admin page:

```json
"auth": [{ "host": "{url}", "type": "form-login", "ttl": "20m",
  "form": { "url": "{url}/admin", "body": { "token": "{adminToken}" }, "cookies": ["VW_ADMIN"] } }]
```

- `form.url` is the entry's host followed by a path. `method` is `POST` (the default) or `PUT`; `bodyType` is `form` (the default) or `json`. `body` has 1 to 10 fields, templates over the connection's fields, and names at least one secret field. Fields it names are held by Core, as other Core-held credentials are: handlers never see them.
- `cookies` names the 1 to 10 cookies that make up the session. Core keeps only those, and signing in failed unless the service set at least one that has not already expired. Core never follows the login's redirect.
- By default only a 2xx answer counts as signed in. A service that answers a good sign-in with a redirect needs `success`: `"status": [302]` lists the statuses that count, and `"cookie": "VW_ADMIN"` (one of `cookies`) must be set by the answer with a value other than the one it had before; for that, Core reads the form's address first and sends the cookies it got back with the form.
- Core signs in once at a time per connection and entry. When the service refuses a session Core has only just made, Core does not sign in again for 5 minutes, then 10, doubling to 6 hours, and requests fail with "Signing in failed" meanwhile, so a wrong setting does not send the password over and over. A request that works again ends the pause. Each Core keeps its own pause.
- The login form goes to its host with that host's certificate pin, when the plugin's egress pins it.
- Core keeps the session sealed until the shorter of `ttl` (1m to 24h, 1h by default) and the cookie's own lifetime, adds the cookies to every request to that host (over the scheme and port typed, as every Core-held credential), and signs in again after a 401. A failed sign-in names the HTTP status only, never the service's answer.
- Like `session`, it covers the whole host and takes no `path`.

### Tables across connections and live search per connection

For a plugin with several connections (`connection.multiple`):

- A table section with `"connections": "all"` shows rows from every instance connection that is set up (the first 10; the table says when there are more), with a **Connection** column after the first. Row actions and the row's detail run on the row's own connection; toolbar actions on the connection chosen at the top. A connection that cannot be read is named above the table and its rows are missing. Such a table is not paged by its source.
- A live search type with `"perConnection": true` runs its handler on each instance connection (up to 10) for administrators' searches. A connection whose search keeps timing out rests for five minutes on its own; the others are still searched. Each connection's hits show as their own group, named `Plugin (Connection): Type (live)`, and open the plugin's page on that connection (`#plugin/<id>/<tab>?connection=<connection>`).

### Routes for Docs public sites

`contributes.siteRoute` lets the plugin make the reverse proxy route or DNS record that sends a Docs public site's own host name to WeManageIt ([Route Through](DOCS-WORKSPACE.md#route-through)). Core names no provider: each instance connection of a plugin that contributes it is offered under **Route Through**.

```json
"contributes": { "siteRoute": { "label": "Proxied DNS record", "apply": "siteRouteApply", "remove": "siteRouteRemove" } }
```

- **`label`** (1 to 40 characters) names what the plugin makes, beside the connection's name.
- **`apply`**, a write handler, gets `{ "key", "host", "target" }`: `key` is stable for the site and host name (`docs-site:<space>:<host>`), `host` the verified host name in lowercase, `target` the `http` or `https` address with no path to send readers to. It makes the route, or changes the one it made for the same `key`, and answers `{ "id", "note" }`: `id` (1 to 200 characters) is what `remove` gets back, `note` (up to 300 characters, optional) is shown to the administrator.
- **`remove`**, a write handler, gets `{ "key", "host", "id" }` and takes away what `apply` made. `id` is empty after an `apply` that failed, possibly part-way: the plugin then finds what it made by `key`, and answers without error when it made nothing. A route that is already gone is not an error.
- **`purge`** (API 24, optional), a write handler, gets `{ "key", "host", "id" }` and clears everything the provider's cache holds for `host`. With it an administrator may have the site cached at the provider: `apply` then also gets `cache`. When it is `true`, make the provider cache answers for `host` as their `CDN-Cache-Control` header says, and nothing without that header. When it is `false`, take that away again. Core runs `purge` whenever what readers see changes.
- **`protect`** (API 24, optional): `true` says `apply` understands `protect`. When it is `true`, put the provider's bot check and a rate limit in front of `host`; when it is `false`, take away what you put there. `remove` takes everything away.
- A plugin should refuse to take over or remove a route it did not make, and say so: Core shows the error and tries again after 15 minutes.

Only Core runs them: the plugin's page, nodes, Flows and the call route cannot (`only WeManageIt runs it`), so they may not need step-up or approval. Core calls them only on instance connections, never a workspace's own, only for a site whose space is Public and online and whose host name is verified, and only when an instance administrator who administers the space chose the connection. Core removes the old route before it makes a new one, records the host name and connection before each `apply`, gives each call 30 seconds, asks the Change Calendar first (kind `docs.site.route`) and audits each call. The plugin is listed for consent with `site-route`.

## Changes a plugin reports (API 18)

An event type with `change` is a change in the service: a release, a restart, an edited rule. Each event of the type then also shows in [Recent Changes](CHANGE-TIMELINE.md) and, near the Server it names, in What Changed.

```json
"events": [{ "id": "released", "label": "Release published", "change": { "area": "deployments" } }]
```

`area` is one of `deployments`, `restarts`, `upgrades`, `automation`, `firewall`, `secrets`, `backups`, `cloud`, `access`, `monitoring`, `settings`, `plugins` and `other`.

The [event](#events) itself may add `actor`, who made the change in the service (up to 120 characters):

```ts
{ type: "released", id: "release-42", title: "Shop 4.2 released", actor: "release-bot", environmentId: "…" }
```

- The list shows the event's `title`, time, `actor` and Server. It never shows its `message` or `data`. Do not put values, such as an old or new secret, in the title.
- `environmentId` or `resource` names the Server, as for alerts. A workspace's own connection cannot name a Core Server.
- People see it when they may read that Server. Without a Server, only administrators and people who may read the audit trail see it.
- Repeated events with the same `id` count once. Changes go when the events do, after 30 days.

## Folders on a server and tools (API 20)

`"api": 20` adds two things, both needed by plugins for software that reads its configuration from files, such as a reverse proxy.

### Folders a connection names

```json
"host": ["files"],
"rights": [{ "id": "apply", "label": "Apply Changes", "description": "…" }],
"connection": { "fields": [
    { "id": "server", "label": "Server", "type": "agent", "guards": ["applyPlan"] },
    { "id": "folder", "label": "Configuration Folder", "type": "text", "guards": ["applyPlan"] }],
  "folders": [{ "id": "dynamic", "label": "Configuration Folder", "server": "server", "path": "folder",
                "extensions": [".yml", ".yaml"], "write": "apply", "prefix": "wemanageit" }] }
```

An administrator types an absolute path and chooses its server; handlers use it by its `id`, through that server's agent, and never see or choose another path:

- `ctx.files.list(folder)` returns `[{ name, size, modified }]`: regular files with the folder's `extensions`. Links are left out.
- `ctx.files.read(folder, name)` returns `{ content, sha256 }`, or `null` when the file is not there. Text up to 1 MiB.
- `ctx.files.write(folder, name, content, { expect, mode, backup })` replaces the file whole, or creates it, and returns `{ sha256 }`. `expect` is the `sha256` last read: a file changed since is refused, and without `expect` the file must not exist. `mode` (`0600`, `0640` or `0644`; `0640` by default) is a new file's; a replaced file keeps its mode and owner. `backup: true` keeps the replaced content beside it as `<name>.wmi-backup`.
- There is no way to delete a file. Write one without content that matters instead.
- `"file": true` makes the path one file rather than a folder; its handlers give no name (`""`).

What Core checks:

- **The path**: absolute, with no `.` or `..` segments, and never the root, the kernel's, a container engine's or a system folder (such as `/etc/ssh`, `/usr` or `/run`), nor one that holds keys, credentials, a container runtime's socket or the agent's own files (such as `/etc/wireguard`, `/root/.docker`, `/etc/letsencrypt` or a `.ssh` folder). It is checked when the connection is saved and on every call, and the agent checks it again where the path really leads: a link to a folder is followed and what it leads to is checked, a link in place of a file is refused, and nothing swapped in between is followed. An agent from before API 20 refuses folder requests until it is updated.
- **The server**: Host Management must be on for it, and **Allow File Changes** too for a write.
- **Who reads**: an administrator calling the plugin, or background work of an instance connection. Never a [tool](#tools). A workspace's connection or view, a person who is not an administrator, and public requests are refused.
- **Who writes**: only a guarded action (a write or job handler with a `right`, `enabledBy` or `change`, or a guarded node operation), whose person is an administrator and also holds the folder's `write` right. The right alone is not enough, also after an approval, so say so in its description. The file's name must start with the folder's `prefix` (3 to 32 characters), so files people wrote are never touched.
- **The fields**: the `server` and `path` fields of a written folder must be [guarded settings](#more-rights-console-ports-and-guarded-settings-api-15), since they decide what is written and where.
- **The record**: Core writes `plugin.<id>.files.write` to the audit trail itself, with the server, the path and the SHA-256 before and after, and never the content.

Consent lists `host:files`, and for each folder everything that decides which files those are: `folder:<id>:<folder or file> at=<server field>/<path field> names=<extensions>` and `folder:<id>:write right=<right> prefix=<prefix>`. An update that changes any of it asks again. So does one that changes the default of a guarded field (`guarded-default:<field>=<value>`), since a new connection may keep a default without its guards.

### Tools

```json
"contributes": { "tools": [{ "id": "explain", "label": "Explain A Request",
  "description": "Says which route answers an address, and why.", "handler": "explain",
  "inputs": [{ "id": "url", "label": "Address", "type": "text", "required": true }] }] }
```

A tool is a read handler people reach by name outside the plugin's page:

- the assistant and MCP clients, with `wmi_plugins_list_tools` and `wmi_plugins_run_tool` ([MCP.md](MCP.md#read-tools)); secrets in the answer are masked;
- the command line, with `wmi plugin tools` and `wmi plugin tool <plugin> <tool> name=value --connection <name>` ([CLI.md](CLI.md#plugins));
- the API, with `GET /api/plugins/tools` and `POST /api/plugins/{id}/tools/{tool}`.

Core runs it as the page would run the handler: for administrators, on the connection named, with only the declared `inputs` (`text`, `url`, `number`, `boolean`, or `select` with fixed options), each checked for its type. Up to 20 tools. Consent lists `tool:<id>`.

Core holds a tool's run to reading, whatever its handler tries, since an AI client may start it:

- its requests to the connection's hosts all go through Core, which sends only `GET` and `HEAD`, with no body and no header or query parameter that asks for another method (such as `X-HTTP-Method-Override` or `_method`), and opens no WebSocket. An address on a private network is reached only while the connection's switch for it is on. They trust public certificate authorities and a pinned certificate, not a certificate authority kept in the connection;
- of `ctx.wmi` it gets only the declared operations that are `GET`;
- of the host functions it gets `log`, `store.get`, `store.list`, `secrets.get`, `session.baseUrl` and `backupState.read`. `ctx.files` is refused.
- secrets are masked in its answer, its error and its logs, whoever asks: an AI client, the API or the command line. It hands out no files and reveals no secrets.

A person runs up to 60 tools in any minute, counted over every Core of the installation, and an answer is at most 1 MiB. A service that changes something on a `GET` is beyond what Core can tell, so a tool must not ask for such an address.

## A tour of the plugin's page (API 21)

`"api": 21` adds `page.tour`, a short tour offered on the plugin's page and under **Help**, like [the tours of Core's own pages](ONBOARDING.md):

```json
"page": {
  "title": "Panel",
  "tabs": [],
  "tour": {
    "version": 1,
    "steps": [
      { "target": "page-title", "title": "Your Panel", "text": "Every game server, with its state." },
      { "target": "page-tabs", "title": "Settings", "text": "**Settings** holds the limits. Problems also show in [Alerts](#Alerts)." }
    ]
  }
}
```

- `steps`: 1 to 12, each with a `title` (80 characters) and a `text` (400).
- `target`: `page-title`, `page-tabs`, or nothing for a card in the middle of the window.
- `text` may use `**bold**`, code and links. Anything else shows as plain text.
- A link leads to a page of the app by its bare address, such as `#Alerts` or `#observe/logs`, or to the plugin's own page: `#plugin/<id>` or `#plugin/<id>/<tab>`. Any other link, or one with parameters, is refused.
- Control and text direction characters are refused in `title`, `text` and, for a plugin with a tour, its `name`.
- Raise `version` to offer the tour again.

Each card says **From Plugin** and the plugin's name. A tour runs no code and needs no consent.

## DHCP leases and DNS records (API 22)

`"api": 22` adds `contributes.network`, which connects a DHCP server or a DNS provider to the [Network Inventory](NETWORK-INVENTORY.md). Core names no provider: each instance connection of a plugin that contributes it is offered there.

```json
"contributes": { "network": { "label": "Example DNS", "leases": "leases", "records": "records", "apply": "applyRecords" } }
```

- **`label`** (1 to 40 characters) names it, beside the connection's name. Give `leases`, or `records` with `apply`, or all three.
- **`leases`**, a read handler, answers `{ "leases": [{ "address", "mac", "name" }] }`: the addresses in use now, at most 50,000. `mac` and `name` are optional.
- **`records`**, a read handler, answers `{ "zones": [{ "id", "name", "records": [{ "id", "type", "name", "content", "ttl" }] }] }`: at most 500 zones and 50,000 records. Names are whole names (`web.example.com`), reverse zones included (`2.0.192.in-addr.arpa`). Core reads `A`, `AAAA` and `PTR` records and ignores the others.
- **`apply`**, a write handler, gets `{ "key", "changes": [{ "zone", "id", "type", "name", "from", "to", "ttl" }] }` and answers `{ "results": [{ "ok", "error" }] }` in the same order. An empty `from` adds a record; otherwise the plugin changes the record `id` only while it still holds `from`, and says so when it does not. `key` is the same for every try of one request. Core never asks to delete a record.

Only Core runs them: the plugin's page, nodes, Flows and the call route cannot. Core reads leases only once an administrator turns the source on, and calls `apply` only for records an administrator chose, by default after another administrator approved them. The plugin is listed for consent with `network:leases` and `network:dns`.

## Rotating provider tokens (API 23)

`contributes.secretRotators` adds ways to rotate a secret that a provider issues, such as an API token, to
[Secrets](SECRETS.md#rotate-a-secret). An administrator picks one under **Rotation** on a secret, next to Core's own.
The plugin can be neither updated nor uninstalled while one of its rotations is under way, so a rotation ends with
the version it began with.

```json
{
  "api": 23,
  "egress": ["api.example.com"],
  "contributes": {
    "secretRotators": [{
      "id": "api-token", "label": "Example API Token", "hosts": ["api.example.com"],
      "settings": [{ "name": "days", "label": "Valid For (Days)" }],
      "check": "tokenCheck", "create": "tokenCreate", "revoke": "tokenRevoke"
    }]
  }
}
```

| Handler | Mode | Gets | Does |
| --- | --- | --- | --- |
| `check` | read | `{ settings, value }` | Fails unless the provider takes the token `value` |
| `create` | write | `{ settings, value }` | Signs in with `value`, makes a token with the same rights and answers `{ value }`. The old token must keep working |
| `revoke` | write | `{ settings, value, with }` | Signs in with the token `with` and ends `value`. One that is already gone is not an error |

- The handlers reach only `hosts`, which `egress` lists too, and the addresses in settings marked `"egress": true`. Such a
  setting is required and starts with `https://`. Settings are never secret, and at most 12.
- Only Core runs them: the page, nodes, Flows and the call route cannot. They act for nobody and get no connection.
- The plugin and the provider get the secret itself. Installing the plugin asks for consent to that, the approval of a
  rotation names where the value goes, and where a reveal needs a second administrator the rotation waits for one.
- A rotator is trusted with the value: Core cannot stop a plugin from sending it, in any form, to a host the rotator may
  reach. Install one only from a publisher you would give the token to. To keep the value from ending up elsewhere, these
  handlers read the plugin's own storage and nothing else: they write no storage, secrets, search entries, telemetry,
  alerts or audit entries, and use no server folder. What they log is dropped, and what they say when they fail is replaced
  by a fixed sentence.
- A rotation goes on only with the plugin version it began with.
- When `create` fails after the provider made a token, end that token at the provider: Core never saw it. A plugin should
  give tokens a recognisable name for this.

## Single sign-on for apps (API 24)

`contributes.signOn` lets an identity provider register the apps an administrator installs from the
[App catalog](APP-CATALOG.md#single-sign-on). Each instance connection of a plugin that contributes it is offered under
**Single Sign-On** in the install form.

```json
"contributes": { "signOn": { "label": "OpenID Connect", "apply": "signOnApply", "remove": "signOnRemove" } }
```

- **`label`** (1 to 40 characters) shows beside the connection's name.
- **`apply`**, a write handler, gets `{ key, name, slug, url, redirectUris }`. `key` is stable for one installed app, `slug`
  is a short name to start from, `url` is where people open the app. It makes an application with a confidential OpenID
  Connect client for exactly those redirect addresses, or updates the one it made for the same `key`, and answers
  `{ id, issuer, clientId, clientSecret, discovery, note }`. The same `key` must keep its client. `id` is what `remove` gets
  back. `discovery` is only needed when the configuration is not at the issuer's `/.well-known/openid-configuration`.
  `note` (up to 300 characters, optional) is shown to the administrator.
- **`remove`**, a write handler, gets `{ key, id }` and takes away what `apply` made. `id` is empty after an `apply` that
  failed: the plugin then finds what it made by `key`. Something already gone is not an error.
- A plugin should refuse to take over or remove an application it did not make, and take back what it made when `apply`
  fails halfway.

Only Core runs them, on instance connections, after an administrator chose one: the page, nodes, Flows and the call route
cannot. Core refuses an answer with an incomplete client, and one that would give the app more than was reviewed.
Installing the plugin asks for consent with `sign-on`.

## Customer context (API 24)

`contributes.workCustomer` lets a billing or support plugin tell [service desk](WORK.md#service-desk) agents about the
customer of a request: services, servers, billing status and past tickets.

```json
"contributes": { "workCustomer": { "label": "Billing", "source": "workCustomer" } }
```

`source`, a read handler, gets `{ customer: { email, name, organisation }, summary, issueKey, projectKey }`, never the
request's description, comments or fields. It answers `{ blocks, assets }`:

- **`blocks`**, as a panel's, are drawn beside the request for an agent who may edit it. The handler runs for that agent, at
  most 60 times a minute for each person. Actions are not offered.
- **`assets`**, up to 10 identifiers (`scheme:value`, as in `contributes.assets`), name the inventory assets the request is
  about. When a request arrives, Core runs the handler with nobody calling (no `ctx.wmi`) and links them; an identifier that
  names no asset, or several, is passed over. Name an asset only when it is clear which one is meant.

`email` is the whole address on the customer's account: find the customer by exactly that address. Core leaves out, and does
not run the handler for, an address the customer typed into their own account, until an administrator saves it; otherwise
anyone could ask for another customer's details by taking their address.

It runs on the plugin's own connection or its first configured instance connection, only after an administrator adds the
plugin to **Plugins with Customer Context** in Work Settings, and only in projects whose plugin panel switch is on.
Installing the plugin asks for consent with `work-customer`.

## An area of its own (API 25)

A plugin of a whole product, with several pages people keep open, can be a workspace area of its own instead of a page under Integrations:

```json
"api": 25,
"area": "own",
"ownArea": { "title": "Streaming", "line": "Events, live screens and installs" },
"icon": "lucide:clapperboard",
"page": { "title": "Streaming", "tabs": [ { "id": "overview", "label": "Overview", "icon": "lucide:layout-dashboard", "sections": [] } ] }
```

- `title` (up to 24 characters) and `line` (up to 60) are what the workspace switcher says. The title may not be the name of one of WeManageIt's own areas or places, such as Security & Access or Marketplace. The area is listed under **Products**, after WeManageIt's own, and cannot be pinned.
- The sidebar lists the page's tabs, each with its `icon`, and the page itself has no row of tabs. Tabs with `requires` are listed once the connection has said what it offers.
- Icons are `lucide:` and one of `activity`, `building`, `calendar`, `calendar-clock`, `clapperboard`, `film`, `gauge`, `key-round`, `layout-dashboard`, `list-tree`, `mic`, `moon`, `package`, `radio`, `server`, `settings`, `shield`, `terminal` or `users`. Another name shows a puzzle piece.
- A plugin with `sources` also has its events there, as **Event Log**.
- Integrations still lists the plugin, and an administrator may place it elsewhere with **Appears In**. It asks for no consent, since it reaches nothing new.
- Like every plugin's page, the area is for the people who may open plugins. Inside a tenant the plugin stays under **Plugins**.

## Pages of the service in a frame (API 25)

A `frame` section shows a page of the connected service itself, such as a live view that a table cannot replace:

```json
{ "type": "frame", "title": "Control Room", "source": "controlRoom", "address": "url" }
```

- `address` names a url field of the connection. `source`, a read handler, answers which page: `{ page: "/events/wr27/control-room?embed=1", open: "/events/wr27/control-room" }`. Both are paths: Core puts them on the connection's own address and shows nothing that would leave it. `open` is what **Open In** *plugin name* opens in a new tab; without it, that is `page`.
- With nothing to show, answer `{ note: "Live screens are turned off there.", open: "/settings" }`.
- It takes a tab's width: a frame may be in a tab, or in a detail with `page`, whose bound values the handler gets. It needs a `title`.
- A detail with `page` may have up to 20 sections (10 before API 25).
- **The person signs in there as themselves.** Core passes nothing to the page and reads nothing from it: no session, no secret of the connection and no address of the page around it (`referrerpolicy="no-referrer"`). The service must allow WeManageIt's address to frame it (`frame-ancestors`), and most need both under one domain, since browsers keep sign-in cookies from the frames of other sites.
- The frame is sandboxed: the page runs its own scripts and forms and opens links in new tabs, but cannot move the page around it, download or open dialogs. A page on WeManageIt's own host is never framed, on any port, since it could act as the person here; nor is an http:// page while WeManageIt is served over https://. Both keep the button to open them. The check is on the address asked for: where the service sends the frame next is not known to WeManageIt.
- An administrator enters the address: the field takes no `default`.
- Installing asks for consent with `frame:<field>`, listed in the review as **Pages of the Service**. The embed policy of Web Views does not apply: the address is the one an administrator typed into the connection.
- Inside a tenant a frame shows only on a connection whose address the person may read.

## Quiet times (API 26)

A service with moments when nothing may be disturbed, such as an event that is live, can say so with `contributes.quietTimes`. WeManageIt then holds changes to the Servers back, with [freeze windows](CHANGE-CALENDAR.md#quiet-times-from-plugins).

```json
"contributes": { "quietTimes": { "source": "quietTimes" } }
```

`source`, a read handler, answers a list. Core asks each connection every five minutes:

```ts
return [{ id: "wr27", title: "Winter Relay 2027", from: "2027-04-09T18:00:00Z", to: "2027-04-11T20:00:00Z", now: false }];
```

- `id` (up to 100 characters) stays the same while the times move. Leaving a time out ends it. Up to 50 times, each up to 31 days long and starting within a year. An answer that breaks a rule is refused as a whole and changes nothing.
- `now: true` says that it is on whatever the times say, such as an event that runs late. It then lasts until an answer says otherwise.
- **The plugin names no Server.** An administrator turns quiet times on for each connection and chooses the Servers, how long before it starts, and what it holds back, on a section of type `quiet`. The page needs one: `{ "type": "quiet" }`. Core draws it, with the times and the planned changes that wait.
- Only the instance's own connections have quiet times, not a workspace's. Tenants never see the section.
- Installing asks for consent with `quiet-times`.

### How these Servers are doing (API 27)

With host `servers.read`, `ctx.servers.state()` answers how the Servers are doing that an administrator chose there, so that a service can show it to its own people. It takes no names, and gives at most 50:

```ts
[{ id, name, at, cpu, memoryUsed, memoryTotal, diskUsed, diskTotal, alerts: [{ level, title, since }], backup: { status, lastCopy, lastVerified }, quiet: { title, until } }]
```

- `at` is null, and the figures are 0, when there are none of the last 10 minutes. `alerts` are the open warnings and critical ones about the Server itself: its load, its memory, its disk and that it cannot be reached. Alerts about what runs on it, about updates or about security are left out. `backup` is about the Server's own files and null when it is not known.
- Servers count as chosen while they are ticked, also when quiet times are turned off.
- Only an administrator's call, a schedule, a poll or a job may ask, on the instance's own connections.

## On a person's page (API 28)

`contributes.personPanel` shows what a connected service knows about a person on their page under **Identity & Access → Users → (the person)**, such as the roles they have there, so an administrator sees all of someone's access in one place.

```json
"contributes": { "personPanel": { "label": "WeStreamIt Roles", "source": "person" } }
```

`source`, a read handler, gets `{ userId }`, the person's WeManageIt ID, and answers [blocks](#blocks) like an identity tab:

```ts
export async function person({ userId }: { userId: string }, ctx: Ctx) {
  const roles = await rolesOf(userId, ctx);
  if (roles.length === 0) return { blocks: [] };
  return { blocks: [{ type: "badges", items: roles.map((r) => ({ text: r.name })) }] };
}
```

- **Without blocks nothing shows** for that person. A handler that fails shows its error, so missing access is never mistaken for none.
- `label` is up to 40 characters. A plugin with several connections is asked once for each, and the connection's name is added to the label.
- Only the instance's own connections are asked, not a workspace's.
- Only administrators see it, and only WeManageIt runs `source`: the call route refuses it, and it cannot have a `tenantRole`. No other contribution may name that handler, such as a container panel, which viewers can open. For another place, or a section of the plugin's own page, declare a second handler; both may name the same export.
- The handler gets the ID only. To find the person by a name or an identity provider's subject, use `ctx.identity.users()` with host `identity.read`.
- Actions in the blocks are ordinary handler calls, with the checks those have.
- Installing asks for consent with `person-panel`.

## Plugins Inside Tenants (API 24)

A plugin is the platform's only, unless its manifest says how [tenants](TENANTS.md#plugins) use it and an administrator
turns it on for one of them (**Tenants**, the tenant, **Limits and Access**, **Plugins**).

```json
"tenancy": { "mode": "instanced" },
"handlers": {
  "records": { "file": "records.ts", "export": "list", "mode": "read", "tenantRole": "viewer" },
  "addRecord": { "file": "records.ts", "export": "add", "mode": "write", "tenantRole": "operator" }
}
```

| `mode` | Whose connection | Needs |
| --- | --- | --- |
| `instanced` | Each tenant's own. Its Owners and Admins add connections with their own addresses and secrets | `connection.multiple`; no `agent` or `sharedValue` fields, folders or field guards |
| `scoped` | The platform's. An administrator gives each scope to at most one tenant (or one workspace), and every call names one | `connection.scopes` |

A tenant reaches only handlers with a **`tenantRole`**: the least role that may call it, `viewer`, `operator` or `admin`
(Owners count as `admin`). It is for `read` and `write` handlers; a `write` handler needs `operator` or `admin`. A handler
with an approval, a right, a switch, a bulk cap, the Change Calendar or `callerEmail` cannot have one, and neither can one
that only WeManageIt runs. The tenant's page is your page without the tabs, sections and actions its member cannot call.
Installing or updating asks for consent with `tenants:<mode>` and `tenants:<handler>:<role>`.

In a run for a tenant:

- **`ctx.tenant`** is `{ id, slug, name, role }`, and `null` on the platform. `ctx.caller.role` is never `admin`.
- **`ctx.store` and `ctx.secrets`** hold that tenant's values only, apart from the platform's and every other tenant's: up
  to 8 MiB and 200 secrets for each tenant.
- **`ctx.wmi`** acts as the person in their tenant: what is closed there stays closed. A read handler's calls only read, and a
  write handler's do no more than an Operator may.
- **`ctx.audit`** writes to the tenant's Activity, and `ctx.log` to nobody in the tenant. Every other host function (alerts,
  search, containers, backups and the rest) is refused, and `ctx.hookUrl` and `ctx.webhookUrl` are empty.
- **Network.** A tenant's own connection reaches public addresses only, and of those the ones an administrator allows the
  tenant. `bao://` and other references are refused in its fields.
- **Schedules** run for every tenant's own connection, with nobody calling, when their handler has a `tenantRole`. Hooks,
  event sources, jobs, consoles, tools and contributions stay the platform's.

> **In `scoped` mode your handler keeps tenants apart inside the service.** WeManageIt checks that the tenant has the scope;
> the credential still reaches all of them. Take the scope from `ctx.scope.id`, never from the input, and check that an
> object named in the input belongs to it before you show or change it.

**Consoles.** A `scoped` plugin's [console](#live-consoles-api-12) with a `tenantRole` can be watched inside a tenant by
members with at least that role. Nothing can be typed there, whatever the console's `input` says. The console's `enabledBy`
switch must be on; its `right` is for the platform's people only. The open handler gets `ctx.scope` and `ctx.tenant`, and
must check that the object asked for belongs to the scope. The console closes when the member's role, the tenant's scope,
the plugin or the switch changes. Installing asks for consent with `tenants:console:<console>:<role>`.

### Cards and pages (API 24)

Four additions suit a page for people who look after a few things, such as a customer's own game servers:

| Where | Field | Does |
| --- | --- | --- |
| Tab | `tenantsOnly: true` | Shows the tab inside tenants only. When it is the only one there, no tab bar is drawn |
| Table | `card: { title, text, status }` | Draws each row as a card. The three name columns; the others become the card's lines, and the row actions its buttons |
| Table, facts | `refresh: 60` | Reads again every so many seconds (30 to 3600) while the page is in view |
| Detail | `page: true` | Opens the row as a page in place of the table, with the row actions as buttons. A section's `tab` names the tab it is on; without one it is on **Overview** |

A column or fact with `format: "meter"` takes `{ value, max, text }` and draws a bar beside the words.

At most four handlers run at once for one tenant's people; the next waits up to 10 seconds and is then refused with 429.
While a tenant is suspended its read handlers still answer and its write handlers do not. Turning the plugin off for a
tenant keeps its connections and storage and runs nothing; removing the plugin deletes them.

## API

| Route | Does |
| --- | --- |
| `GET /api/marketplace` | Offers, installed plugins, catalogs, notes, and categories with their labels, definitions and headings |
| `GET/POST /api/marketplace/catalogs`, `DELETE /api/marketplace/catalogs/{id}`, `POST …/{id}/refresh`, `PUT …/{id}/token` | Catalogs and their access tokens |
| `POST /api/plugins/uploads` | Stage a `.wmip` for review |
| `POST /api/plugins/install` | Queue an install or update of a reviewed offer (source, id, version, digest) |
| `GET /api/plugins`, `GET/DELETE /api/plugins/{id}` | Installed plugins |
| `PUT /api/plugins/{id}/connection`, `POST …/connection/test` | Setup |
| `PUT /api/plugins/{id}/area` | Where the plugin appears besides Integrations (`{ area }`: an area id, or `integrations` for Integrations only; administrators; audited as `plugin.area`). Installed plugins carry `area`, `areaChosen` and `suggestedArea`. |
| `POST /api/plugins/{id}/call/{handler}` | Run a handler (also for options, capabilities and form values) |
| `POST /api/plugins/{id}/consoles/{console}/tickets`, `GET …/consoles/{console}/socket/{ticket}` | A live console's single-use ticket, and its WebSocket (API 12) |
| `POST /api/plugin-runtime/relay` | A running handler's request through an agent (its call's token only) |
| `GET/POST /api/plugins/{id}/connections`, `PUT/DELETE …/connections/{conn}`, `POST …/{conn}/test` | Named connections (API 3) |
| `GET /api/plugins/{id}/schedules` | Each schedule's last run per connection |
| `GET /api/plugins/legacy` | Settings from formerly built-in integrations (Pangolin, Proxmox Backup Server) waiting for their plugin |
| `GET /api/plugins/contributions` | What installed plugins add outside their pages |
| `GET /api/plugins/tools`, `POST /api/plugins/{id}/tools/{tool}` | Read-only tools plugins offer, and running one (API 20; `{ args, connection }`) |
| `POST /api/environments/{id}/plugin-panels/{plugin}`, `POST /api/plugins/{id}/identity-tab` | A container panel's or identity tab's blocks |
| `POST /api/plugins/{id}/person-panel` | A person panel's blocks (API 28; `{ connection, userId }`; administrators) |
| `POST /api/work/issues/{issue}/plugin-panels/{plugin}` | A Work issue panel's blocks (API 13; browse permission on the issue) |
| `POST /api/work/issues/{issue}/customer/{plugin}` | What a plugin knows about a request's customer (API 24; edit permission on the issue) |
| `POST /api/work/projects/{project}/card-badges`, `POST /api/work/dashboards/{id}/gadgets/{gadget}/plugin` | Work card badges and a plugin gadget's blocks (API 16) |
| `POST /hooks/plugins/{plugin}/{hook}/{conn}/{key}` | A plugin's public hook (no WeManageIt sign-in; WeManageIt checks the connection's hook key) |
| `GET /api/plugins/{id}/sources` | Event sources per connection, with webhook addresses and states (API 4) |
| `POST /api/plugins/{id}/sources/{source}/secret` | Make a webhook's secret, shown once (`{ connection }`; recent sign-in) |
| `GET /api/plugins/{id}/events?limit=` | The latest events and what WeManageIt did |
| `POST /hooks/plugin-events/{plugin}/{source}/{conn}` | A webhook source (no WeManageIt sign-in; WeManageIt checks the secret) |
| `GET /api/plugins/{id}/workspaces`, `PUT/DELETE …/workspaces/{ws}` | Workspaces a plugin is enabled for (API 6) |
| `GET …/connections/{conn}/scopes`, `POST …/scopes/refresh`, `PUT …/scopes` | A connection's scopes and their workspaces |
| `GET /api/tenants/{id}/plugins`, `PUT …/plugins/{plugin}` | Which plugins a tenant uses, and the scopes it has (API 24; administrators) |
| `GET /api/tenant/plugins`, `GET …/{id}`, `…/{id}/connections`, `POST …/{id}/call/{handler}` | A tenant's own plugins, their connections and handlers (API 24) |
| `GET /api/plugins/{id}/approvals` | Calls waiting for, or past, their approval |
| `GET /api/plugins/shared-connections?kind=` | Connections a data source may reuse |
| `GET /api/plugins/provisioners?consumer=`, `POST /api/plugins/{id}/provisioners/{prov}` | Provisioners for Core's editors |
| `POST /api/plugins/{id}/imports/{imp}`, `GET …/{importId}`, `POST …/{importId}/apply` | Import providers |
| `GET /hooks/plugin-runtime/socket` | A running handler's WebSocket to a pinned host (its call's token as the sub-protocol) |
| `GET /api/plugins/{id}/icons/{path}`, `GET /api/plugins/{id}/node-connections?workspaceId=` | A plugin's icons, and the connections a Flow may use as node credentials (API 7) |
| `POST /api/flows/node-options` | Load a node parameter's choices |
| `GET /api/flows/{id}/nodes/{node}/hook`, `POST …/hook/secret` | A webhook trigger node's address, and a new secret shown once (recent sign-in) |
| `POST /hooks/plugin-nodes/{flow}/{node}` | A webhook trigger node (no WeManageIt sign-in; WeManageIt checks the secret) |

See [openapi.json](openapi.json).

## Not yet supported

- **Alert channels.** Plugins raise alerts but cannot add destinations for Alerters.
- **Job handlers as Flow steps.** Flow steps run read and write handlers (up to 2 minutes); a job handler, with its Execution and log, is a Procedure step only.
- **A warm worker pool.** Each handler call starts a Deno process (see [Handler start-up](#handler-start-up)).
- **No review service.** Catalogs carry their publisher's trust; the WeManageIt project does not review community plugins.
