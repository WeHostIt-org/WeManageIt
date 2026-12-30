# Inventory and service map

The inventory is one list of everything WeManageIt knows: servers, clusters and Proxmox guests, Compose stacks and their services, containers and volumes, [databases](DATABASES.md), Kubernetes objects, Swarms, websites, domains, endpoints and certificates, backup policies and repositories, registries, uptime monitors and status pages, Automation items, Git repositories, builds and checkouts, plugin assets, and assets you add by hand. It shows how they relate, who owns them, how critical they are and what breaking one would affect. The design record, kept as history, is [docs/design/service-map-inventory.md](design/service-map-inventory.md).

It replaces the **Resources** page: **Infrastructure → Inventory**. The Assets table shows each asset's name with its kind under it, its health with its criticality under it (sort by any of the four from the headers), where it is, and its owner with project and stage under it. The old `#Resources` link opens it, and `GET /api/resources` still works. Its tabs are **Assets**, **Projects**, **Matches** and, for administrators, **Sources and Settings**; the **Service Map** button opens the map.

## Where the data comes from

Each module stays the owner of its data. The inventory collects it every 5 minutes (**Collect every (seconds)**, 60–3600, under **Inventory → Sources and Settings**), and within seconds when a module asks. Live data (containers, Kubernetes objects) is read from the engines with a 4-second budget per engine. When an engine cannot be reached, its assets keep their last facts instead of disappearing. An asset that stops being reported is removed after two collections, and its history stays.

Facts are an allowlist per kind: never environment values, connection secrets, credentials or labels other than Compose and Swarm ones. Stack definitions are sealed; the stacks module opens them for the collection only, and the inventory keeps only their services, `depends_on` and the host part of address-like variables.

## Relationships

| Type | Means | Example |
| --- | --- | --- |
| runs on | executes on | a container runs on a server |
| part of | is a component of | a container is part of a stack; a stack of a service |
| depends on | needs | a service depends on its database |
| routes to | traffic goes to | a domain routes to a website |
| backed up by | is protected by | a server is backed up by a policy |
| monitored by | is watched by | a container is monitored by an uptime monitor |
| stores on | keeps data on | a guest stores on a Proxmox storage |
| provisions | created and bills | a WHMCS service provisions an OVH server |

Relationships are **discovered** (each shows its evidence), contributed by **plugins**, **suggested** (from address-like environment variables such as `DATABASE_HOST: db`; confirm or reject them on the asset page), **imported** from Backstage, or added by hand with a reason. Suggestions from shared container networks can be turned on too; they are off by default because they are noisy. Domains are resolved in DNS to find the servers they point to; nothing connects to the answers, and **Sources and Settings** turns it off.

### The Relationships panel

Server, Stack and container pages have a **Relationships** panel with what the inventory relates them to, in two groups with counts: **Relies on** (what this one runs on, is part of, depends on, stores on…) and **Used by** (the reverse). Each row shows the relationship, the asset's kind and name (a link to its inventory page) and its health, with when that was last read. The panel's header shows the connection to the Server now and when it was checked; while the Server cannot be reached, each row's health is marked **last known**. Each group shows up to 8; the rest are counted, with **Open in Inventory** to see them all. **Show on Service Map** opens the map focused on the asset. The panel updates live after each collection. It is hidden while the asset has not been collected yet or you may not read it, and says **No relationships yet** when nothing is linked.

## The same machine seen several times

An agent's server, its Proxmox guest and its cloud instance merge into one asset when trusted identifiers agree (SMBIOS UUID, machine-id, MACs, serials, cloud instance IDs). Servers that are not approved, or whose agent is revoked, never take part. Two assets of the same kind that claim one identity (a cloned VM) are a **conflict**: nothing merges and an alert is raised. **Inventory → Matches** lists weaker matches and conflicts; **Split Off** on an asset separates a source for good. Servers in the provider accounts connected on the [Cloud](CLOUD.md) page join as cloud servers with their instance ID and addresses; one WeManageIt created itself carries a trusted instance ID. Resources an [Infrastructure as Code](IAC.md#resources) environment's built-in state manages join as **IaC Resource** assets, provisioned by their **IaC Environment**, read with Read infrastructure as code and the project's Access list. A cloud server's ID and IP addresses from state only suggest a match with the server Cloud found; they never merge it by themselves.

Agents report their machine identity while **host management** is on for the server.

## Ownership, projects, criticality and stage

- **Owner**: an IAM group (and optionally a person). Parts of a service take its owner unless they have their own.
- **Project**: an optional label for grouping and scoping, infrastructure included. A container takes its stack's. Projects narrow lists, the map, exports, compliance scopes and dashboards; they never grant access.
- **Criticality**: 1 (critical) to 4 (low). **Effective criticality** includes what depends on the asset: a server running a critical service is critical.
- **Stage**: production, staging, development or test, set by hand or from a `stage:` or `env:` tag.

[Readiness](READINESS.md) uses a service's owner as its team and its criticality as its tier, and scores how ready the service is for production.

## Hardware

**Infrastructure → Hardware** lists servers and equipment with manufacturer, model, serial, asset tag, site and rack, lifecycle, warranty, end of life and cost centre: the model with its manufacturer under it, the serial with its asset tag, and the lifecycle with its warranty and end-of-life dates. Discovered values fill the fields; a value you change is kept as an override, shown beside what discovery reports. Warranty alerts fire 90 and 30 days before the end (configurable under **Sources and Settings → Warranty and Ownership**). **Import CSV** checks the file before importing; **Export CSV** exports the list.

## Service map

**Infrastructure → Service map** draws the estate left to right: entry points, then workloads, compute and storage. Focus on an asset with a depth and direction, or group the whole estate by kind, project, owner, stage, server, workspace or site and expand groups. Filters narrow it by owner, project and stage. Layers add incidents, compliance findings and recent changes, and the **Network Paths** layer how each Server is reached, with filters by path, Server, network and finding ([Network Paths](NETWORK-PATHS.md#on-the-service-map)). The **Database Use** layer draws each Stack that uses a database, whatever the filters ([Databases](DATABASES.md#which-stacks-use-a-database)). Health is shown by icon and word: down, degraded, maintenance, OK or unknown, and an outline marks assets at risk because something they rely on is down. Arrow keys move along relationships; **Table** shows the same map as a table. Views can be saved and shared with a group or the organization.

An asset's page also shows [What Changed](CHANGE-TIMELINE.md#what-changed): the latest changes to it or near it on the map.

## Impact before disruptive actions

Stopping, restarting or removing a container, and stopping, deploying or taking down a stack, show what else goes down, is interrupted, at risk, unprotected or will alert, who owns it and who is on call. Each running thing is listed and counted once: a Stack's service, or a database found in a container, stands behind its container. Assets you may not see are counted, never named. Missing impact never blocks the action. **Sources and Settings → Impact Policy** can require typing the name or giving a reason; it is off by default and never replaces step-up or approvals. `POST /api/inventory/impact` answers the same for any asset and operation.

## Backstage import

**Sources and Settings → Backstage Catalog Import** reads `catalog-info.yaml` files from Git repositories WeManageIt already knows. Components and Systems become services, Resources external assets (or the asset named by a `wemanageit.io/asset` annotation), Domains projects; `dependsOn`, `partOf` and `system` become relationships. Nothing is written back, and no location URL is followed. Attributes you set win over imported ones.

## Who can do what

| | Reads | Changes |
| --- | --- | --- |
| Everyone | Assets they may read: the same permissions and resource mode as each module's own pages; Automation items to workspace members; websites to their members; hardware to holders of the rights below | — |
| Write permission on a resource | — | Its attributes, notes and relationships |
| Infrastructure administration, Backup operations | Their areas, plugin and Proxmox assets | Attributes in their areas; matches and splits |
| **Inventory management** (right) | Hardware | Manual assets, attributes and relationships of any readable asset, projects, imports, matches; nothing about the resources themselves |
| Managers of the owner group | — | Criticality and stage of what the group owns |
| Administrators | Everything | Everything, sources and settings |

An Automation item in a [restricted folder](WORKSPACES.md) is read only by those who can open it in its workspace (the folder's owners, workspace administrators and members with a permission on the item or folder), everywhere in the Inventory: lists, its page, relationships and the service map of what it is linked to, history, impact and exports.

Attribute changes, relationships, merges, imports, exports and settings are audited. History is kept as long as the audit trail.

## In the desktop app

The desktop app's Inventory page has the same tabs, filters and table as the browser's. **New Asset**, **Import CSV**, **Change N Selected**, **New Project**, **Edit**, **Merge**, **Keep Apart**, **Dismiss**, the settings, **Collect Now** and Backstage Catalog Import all work in the app. **Export CSV** and **Export JSON** save the file to your Downloads folder. Deleting a project, and an asset's own page, open in your browser. The Service Map is native too, with the same grouping, filters, layers, saved views, table and Focus Here as the browser's.

The Hardware page is the browser's too: its lifecycle filter and table, **Import CSV** as a dialog, and **Export CSV** saved as `hardware.csv` to your Downloads folder.

## API

Every route is in the API catalog (`GET /api/openapi.json`): `/api/inventory/assets`, `…/assets/{id}` (an ID or a key; escape `/` in keys), `…/attributes`, `…/relationships`, `…/history`, `…/timeline`, `…/notes`, `…/split`, `/api/inventory/bulk`, `/lookup`, `/edges`, `/matches`, `/graph`, `/health`, `/impact`, `/export` (CSV or JSON), `/import`, `/kinds`, `/projects`, `/views`, `/sources`, `/backstage` and `/settings`.

Asset keys are `<kind>:<id>`, such as `server:<environment id>`, `container:<environment id>/<name>`, `stack:<stack id>`, `k8s-object:<cluster>/<namespace>/<Kind>/<name>`, `domain:<name>` and `endpoint:<host>:<port>`.

## Plugins

Plugin API 6 lets a plugin contribute asset types and relations (`contributes.assets`); Core keeps the inventory, matches identifiers to its own assets and never lets a plugin read it. See [Plugins inside Core (API 6)](PLUGINS.md#plugins-inside-core-api-6).
