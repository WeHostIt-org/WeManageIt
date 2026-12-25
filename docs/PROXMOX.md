# Proxmox VE

WeManageIt runs Proxmox VE clusters day to day: it polls their health, nodes, virtual machines, LXC containers (Guests) and storage in the background, starts, stops, migrates and snapshots Guests, backs them up and updates them, and raises alerts when a node, quorum or storage needs attention. It uses an API token: with a read-only role it only reads, and each operation needs the privilege named below. Proxmox VE 9 is the target version.

## Create a scoped token

On the cluster (Datacenter → Permissions):

1. Create a user for WeManageIt, such as `wemanageit@pve`.
2. Give it the **PVEAuditor** role on `/`. PVEAuditor reads every node, guest and storage, and changes nothing.
3. Create an API token for it, such as `discovery`. Either turn **Privilege Separation** off, so the token has the user's role, or give the token the same PVEAuditor role on `/`.
4. Copy the token's secret; Proxmox shows it once.

## Add the cluster

In **Infrastructure → Proxmox**, **Add Cluster**:

| Field | Value |
|---|---|
| Address | The cluster's HTTPS address, such as `https://pve.example.org:8006`; any node of the cluster |
| Token ID | `user@realm!name`, such as `wemanageit@pve!discovery` |
| Token secret | Write-only: it is sealed like other credentials and never returned. Leave it empty when editing to keep it |
| Certificate fingerprint | For the default self-signed certificate: its SHA-256 fingerprint (node → System → Certificates), with or without colons. WeManageIt then trusts that certificate alone. Empty: the certificate must be publicly trusted |

The desktop app has the same **Add Cluster** form, on the Proxmox page.

### Custom headers

A cluster behind a reverse proxy may need a header of the proxy's own on every request, such as an access token. **Custom Headers** in the cluster's form adds up to 10. WeManageIt sends them with everything it asks of that cluster: polling, changes, uploads and consoles. They go to the cluster's own address only. WeManageIt follows no redirect from a cluster: enter the address it answers at itself.

Values are treated as secrets. They are sealed like the token's secret, never shown again, and never written to a log or Activity, which records only the names. When you edit the cluster, leave a value empty to keep it. When its address or fingerprint changes, enter each value again or remove the header.

Headers that WeManageIt, HTTP or Proxmox uses itself are refused: `Authorization`, `Host`, `Cookie`, `Origin`, `CSRFPreventionToken`, `Connection` and the like, and everything that begins with `Content-`, `Proxy-` or `Sec-WebSocket-`. Backup servers have no custom headers.

### Connection safety

Every connection to the cluster passes WeManageIt's outbound address guard: the address you typed may be on a private network, a cloud metadata address never. Each cluster keeps one set of connections, closed when its address or fingerprint changes or it is removed.

Changing a cluster's address or fingerprint drops its saved token secret, so enter the secret again; the change needs a recent sign-in and an administrator (permissions and rights never raise someone to it), and Activity records the old and new values.

## Polling and health

Core polls every cluster **every 30 seconds** (only the active Core, with [high availability](HIGH-AVAILABILITY.md)). Each poll reads the cluster's resources and health; each Guest's configuration is read again every 10 minutes, when a Guest appears or moves, and on **Refresh**, which polls now. The page follows each poll as it lands.

The **Overview** tab shows:

- **Cluster**: quorate or not (a single node is always quorate), the Proxmox VE version, nodes online, Guests running and how many are linked to Servers, and storage near full.
- **What the token may do**: read from `/access/permissions` on every full poll. Buttons the token cannot use are disabled with the privilege it lacks.
- **Nodes**: status, CPU, memory, root disk, load, uptime, Proxmox VE version and kernel, from each online node's `/nodes/{node}/status`.
- **Notifications** (administrators): how many errors and warnings Proxmox sent in the last 24 hours and the five latest, from the [notification webhook](#notifications). **All Notifications** opens Administration, Notifications; without the webhook the panel says so and **Install Webhook** opens the same place.
- **High Availability**: the HA manager and each resource's state, when HA manages Guests.

When polling fails, the page says why and how many polls in a row failed; the last inventory is kept.

### Alerts

The **Proxmox cluster, node or storage problem** alert type (`proxmox_health`) opens:

| Alert | Level | Raised when | Resolved when |
|---|---|---|---|
| Unreachable | Critical | Three polls in a row fail (refused token, address, certificate pin) | A poll succeeds |
| Lost quorum | Critical | The cluster is not quorate | It is quorate again |
| Node down | Critical | A node is offline in two polls in a row | It is online again |
| Storage nearly full | Warning at 85%, critical at 95% | A storage (per node; shared storage once) is that full | It is below 85% |
| HA resource in error | Warning | An HA resource is in error, fence or recovery | It leaves that state |

Alerters, silences and incident rules select it like any other type; see [Alerts](ALERTS.md).

## Discover

**Refresh** (or the background poll) reads the cluster and keeps what it found, with the time:

- **Nodes**: status, CPU use of their cores, memory.
- **Virtual machines and containers**: ID, name, type, node, status (running, stopped, template), tags, CPU and memory use, and their **storage volumes**, from each guest's disks and mount points (`scsi0`, `rootfs`, `mp0`…). CD-ROMs and host bind mounts are not storage volumes. A guest whose configuration the token may not read says so.
- **Storage**: type, content, use, whether it is shared, and the guests with volumes on it (local storage for its own node's guests, shared storage for any node's).

When discovery fails, the cluster shows why: a refused token, a role missing on a path, an unreachable address, or a certificate that does not match the pinned fingerprint. The last inventory is kept.

## Guests

The **Guests** tab lists every virtual machine and container with its status, node, use and the **Server** it is: when the WeManageIt agent runs in a Guest, the [inventory](INVENTORY.md) links them by the Guest's SMBIOS UUID and network addresses, and the Server's name opens it. Search by ID, name, tag or Server, and filter by node, type, status and whether it is linked.

Each Guest's menu, and the **Guest page** that opens from its name, offer what fits its state. The page shows **Start** or **Resume**, **Take Snapshot…** and **Migrate…**; the rest is under **More**. What takes the Guest down or deletes it is in red at the end of the menu and asks first, naming the Guest and its node. While you scroll the page, a bar at the top keeps the cluster, the node and the Guest's name in view.

| Action | What it does | Token privilege |
|---|---|---|
| **Start**, **Shut Down**, **Reboot** | Shut Down and Reboot ask you first, then ask the Guest to stop cleanly (180 seconds) | `VM.PowerMgmt` |
| **Suspend**, **Resume** | Virtual machines only | `VM.PowerMgmt` |
| **Stop**, **Reset** | Cut the power, or restart at once (Reset: virtual machines only). Type the Guest's name to confirm | `VM.PowerMgmt` |
| **Migrate…** | Lists the other nodes and why Proxmox would refuse any. A running virtual machine moves live with its local disks; a running container restarts on the new node. With storage local to each node, disks always move with the Guest | `VM.Migrate` |
| **Take Snapshot…** | Name, description and, for a running virtual machine, its memory | `VM.Snapshot` |
| **Roll Back**, **Delete** (on the Snapshots tab) | Type the Guest's name to confirm. Rolling back a running Guest to a snapshot without memory starts it again | `VM.Snapshot.Rollback`, `VM.Snapshot` |

Each action is an execution that follows the Proxmox task and keeps its log, so Execution Progress shows it, and the audit trail records it (`proxmox.guest.<action>`) with the Guest. One execution at a time works on a Guest; the list shows what it is doing (Migrating, Rolling back…). After the task, Core polls the cluster so every page shows the result. Templates are not operated on.

The Guest page also shows the Guest's live status, lock and HA state, its IP addresses (from the QEMU guest agent, or the container's interfaces), disks, snapshots (and which one it runs from), and its operations. The **Operations** tab lists every Guest's.

### Configuration, consoles and deleting

The Guest page's **Configuration** tab lists the Guest's settings with any that wait for a restart. Edit a value, empty it to remove the setting, or add one by name (for example `net1`). WeManageIt sends only what changed, against the configuration Proxmox gave (its digest): if the Guest changed in Proxmox meanwhile, the save is refused and the page asks you to reload. The settings that can be changed are CPU and cores, memory and ballooning, disks, network cards, boot order, CD/ISO, cloud-init, tags, description, start on boot, the QEMU guest agent and protection; for containers, cores, memory and swap, mount points, features, DNS and network. Settings that let a Guest run commands on the node (hook scripts, raw arguments) are refused, and a new disk imports only from ISO or import content (`import-from=local:import/disk.qcow2`), never from a path on the node. A network card connects only to a bridge or SDN VNet the node has. Secret values (the cloud-init password) are never shown; leave them empty to keep them. Detaching or deleting a disk or mount point needs the Guest's name as Proxmox has it now, a recent sign-in and the [Change Calendar](CHANGE-CALENDAR.md); turning Protection off needs a recent sign-in. Removing disks or mount points, VLAN trunks and turning a network card's firewall off are for administrators in their own role, never through rights or delegation. **Grow Disk** and **Move Disk** change one disk; disks only grow.

The **Console** tab opens the Guest's console through Core: Proxmox's own terminal (a container's shell, or a virtual machine's serial console, which needs `serial0: socket`), with the token kept in Core. When Proxmox refuses and **Open consoles through the host agent** is on (Guest Settings), or with **Open Through Host Agent**, the node's WeManageIt agent runs `pct enter` or `qm terminal` instead; the node's Server is the one set under Provisioning settings. Consoles through the host agent follow that Server's terminal rules, as a Server terminal does: Server terminals turned on under Terminals, the Server's own restrictions (host shells, SSH Login only) and at most 8 terminals per Server, checked when the console opens and while it runs; turning Server terminals off closes them. [Remote Access](REMOTE-ACCESS.md) applies to them as to a Server terminal too: the access policies of the Server's own connection (hours, Change Calendar windows and change freezes, approval), their command policy for typed lines, and session recording, so a Server whose sessions must be recorded refuses the console when it cannot be recorded. Consoles through Proxmox's own terminal do not run on a Server and are not covered by these rules. AI clients cannot open a console. **Open consoles through Proxmox** (Guest Settings, on by default) allows Proxmox's own terminal; turning either path off closes its open consoles. A console needs a recent sign-in, is a session under [Terminals](TERMINALS.md) that only its owner and administrators see, cannot run commands sent from outside, and is audited (`proxmox.console.open`).

The Guest's menu also has:

- **Clone…** (or **New Guest From Template…**): a full or linked copy, to a node and storage, with the next free ID when none is given.
- **Convert to Template…**: a stopped Guest, with its name typed.
- **Start Order…**: start on boot, order, delays and the Guests it waits for (see below).
- **Delete…**: the Guest must be stopped and not protected. The dialog lists what refers to the Guest (see Decommission), its name typed as Proxmox has it now, a recent sign-in and the Change Calendar. **Also delete disks the configuration no longer lists** is off unless chosen. With **A second administrator approves** on (Guest Settings), the deletion waits under **Operations** until another administrator approves it; the requester (known by account, not by name) cannot. The request records the Guest's name and creation time (or its configuration digest); approving and running both check it is still the same Guest, approving asks the Change Calendar again, and a request nobody decides within 72 hours expires. Turning **A second administrator approves** off is itself a request another administrator approves under Guest Settings; deletions already waiting keep waiting.

**New Guest** on the Guests tab creates a virtual machine (with an optional ISO) or a container from a template; [provisioning](PROXMOX-PROVISIONING.md) creates them from profiles instead.

### Tasks

The **Tasks** tab lists what Proxmox ran on every node, from WeManageIt or elsewhere, with its status and user; each task is named by what it did (**Start VM**), with Proxmox's own code (`qmstart`) beside it, and its name opens its log. Choose a node to see only its failed tasks.

### Snapshots and retention

The **Snapshots** tab lists every Guest's snapshots with their age, kind (taken before an update by WeManageIt, taken by people, or by other tools), who took it, how long the chain is, and what retention does with it. **Guest Settings** sets how many days to keep each kind (0 keeps them), names never removed (`*` matches any text), and a daily clean-up at an hour. **Preview Clean-Up** shows what would go; removing it needs the cluster's name, a recent sign-in and the Change Calendar, and removes only the snapshots the preview showed that are still due. Each removal is queued as the Guest's own operation, so it waits for anything else on the Guest. Snapshots of protected Guests, the named ones, the snapshot a Guest runs from after a rollback, and any snapshot a Guest was rolled back to (until **Mark Reviewed**) are never removed automatically. Only snapshots WeManageIt recorded taking before an update count as update snapshots, whatever others are named. The scheduled clean-up asks the Change Calendar each time and is skipped, with a note in its result, when refused. Turning the clean-up on, keeping snapshots for fewer days or naming fewer to keep needs a recent sign-in, and the change is audited with the old and new values. Each clean-up is audited (`proxmox.snapshot.cleanup.run`) with what it queued, kept or could not queue, and the last result is shown.

Alerts, off until set: a snapshot older than a limit, a chain longer than a number, and a Guest whose snapshots use a share of a storage (**Alert When a Guest's Snapshots Use (% of a Storage)**, 1 to 100). Proxmox's API does not say how much space a snapshot holds, so about hourly each node Server's agent reads it, changing nothing: each ZFS snapshot's used bytes and each LVM-thin snapshot volume's written share. Storage of other types (qcow2 files, network and backup storage) and nodes without a node Server are not measured. The alert names each Guest, node and storage with its share, and resolves once none is over.

### Start order and planned reboots

The **Start Order** tab shows Guests as a graph: each step starts once the Guests it waits for run. Start on boot, order and delays are Proxmox's own (`onboot`, `startup`); the Guests one waits for stay in WeManageIt and are used by planned reboots. A cycle is refused.

**Plan Reboot…** on a node shows the checks (backups in the last day, node and Guest health), the Guests that shut down in reverse order and start again in order. Requesting it needs the node's name, a recent sign-in and the Change Calendar: outside a maintenance window a written reason lets it through, but a change freeze never does. A problem a check found also needs a reason. Some checks block the reboot outright: another node of the cluster offline, in maintenance or with a reboot queued or running; the cluster below quorum; and, for updates or High Availability, a node Server agent that does not answer. Another administrator approves it under **Operations**; approving and running check the Change Calendar and the plan again, and any problem the request did not accept stops it. The run then:

1. holds the node's alerts (maintenance) and records why, for as long as the run lives;
2. puts the node in HA maintenance when High Availability manages some of its Guests, and waits for HA to move them;
3. shuts its other running Guests down in reverse start order;
4. applies package updates through the node's agent, when chosen;
5. reboots the node and waits for it to answer with a lower uptime;
6. waits for Proxmox's own start on boot, then starts the Guests in order, each after the Guests it waits for are running; a Guest already running counts as started;
7. takes the node out of HA maintenance, checks health and reports.

A failed step stops the run and says which. After a failure past the first shutdown, the Guests it stopped are started again where possible and HA maintenance is left. Maintenance always ends with the run.

### Decommission and orphans

Deleting a Guest lists what refers to it, from each source that is connected: the address registry, provisioning (profile and break-glass password, always removed with the Guest), start-order dependencies, the Server it is linked to (removed under Servers), and what other Core modules register (plugins cannot register a source yet). Each item is kept or removed; removal happens after Proxmox deleted the Guest, and each result is in the execution's log. Sources that are not connected are listed as not checked.

The **Orphans** tab lists records that refer to Guests no longer in the cluster. Records younger than a day, and those of a provision still running, are not listed. Choose the ones to remove and type the cluster's name; break-glass passwords need their own confirmation, as they may be the only way into a Guest. The clean-up discovers the cluster again and removes only what that scan still finds; it is refused when the token sees only some Guests (no `VM.Audit` on `/vms`) or sees none while records exist. The clean-up is audited (`proxmox.orphans.cleanup`). **Alert when the orphan scan finds records** (Guest Settings, off by default) raises an informational alert.
### Expose through the proxy

A Guest's **Exposure** tab, and the **Expose** step of the create wizard, publish an app through a connected reverse proxy, or record that the Guest stays internal. The proxy is a plugin that contributes publishing (plugin API 14, see [Plugins](PLUGINS.md#contributions)); WeManageIt names no proxy of its own. With none connected, only **Internal Only** is offered.

- **Internal Only** (the default): nothing is published, and the Guest is recorded as internal in [Network Paths](NETWORK-PATHS.md). It never replaces an intent someone already declared for the Guest's Server.
- **Private, Sign-In Required**: choose the proxy, the hostname (such as `app.example.com`), the Guest's port, the sign-in the proxy puts in front and the roles or groups it allows, all from the proxy's own settings; WeManageIt checks your choices against what the proxy offers. With no roles or groups, everyone who can use that sign-in gets in: you confirm that explicitly. **Target** offers the ways the proxy can reach the Guest (such as its address and port, or through a tunnel) when the proxy has more than one.
- **Public, No Sign-In**: as private, without a sign-in. Nothing is public by default: it needs a reason of 5 to 200 characters.

Private and public need a browser session with a recent sign-in; API keys and AI clients cannot publish. The hostname is one name (no wildcards), not one already exposed, not WeManageIt's own address or a status page domain it serves, and not under another tenant's domain. The proxy target uses the Guest's addresses from its guest agent or its cards' configuration first, and the address registry last; with none known, nothing is published.

Publishing needs three rights, each held by you: changing Guests (administrator, or the Infrastructure administration right), the **Exposure Review** right with write access to the Guest's Server (it declares the intent), and the proxy plugin's own right for publishing. The Change Calendar is asked, one operation at a time runs per Guest, and the request is audited as `proxmox.expose.create` with what the Guest had exposed before.

**Change** on an exposure changes its mode, sign-in, groups or target with the same checks. Through the same proxy connection the proxy updates its resource in place; switching to **Internal Only** or to another proxy removes the old resource first, and changes nothing if that fails. **Remove** takes the app down: the proxy removes its resource. Both are audited (`proxmox.expose.change`, `proxmox.expose.remove`) with before and after, and a removal that fails is reported and raises an alert.

An exposure belongs to the Guest, not to its number: the Guest's identity (name, creation time, configuration digest and its cards' MAC addresses) is recorded and checked before publishing and before the intent is declared. When the Guest is deleted through WeManageIt, its exposures go first, before Proxmox deletes it and frees its address: published ones **Orphaned** and their resources removed, requests not applied yet **Failed**, internal ones removed. When the Guest is deleted elsewhere, or another Guest takes its number, the orphan scan (every ten minutes) does the same. A removal that fails raises an alert and is tried again every ten minutes. Removing, orphaning or changing an exposure to another port or to **Internal Only** withdraws the Network Paths intent it recorded (audited as `firewall.paths.intent.remove`), unless another live exposure of the Guest declares the same, or someone changed that intent since, which then stays theirs.

The proxy plugin creates the resource and its target, and says whether its tunnel agent picked the change up (**Tunnel picked it up**, **Tunnel not updated yet**, **Tunnel needs recreating** or unknown), with its own advice on what to do. **Check the Tunnel** asks it again; WeManageIt assumes no restart procedure of its own. The intent (public, private or internal, with your reason) is recorded in Network Paths as soon as the Guest is a WeManageIt Server, and audited as `firewall.paths.intent` in your name; until then the Exposure tab says it waits. Recorded later, it takes the Guest's operation lock, so it never lands while the exposure is being changed or removed, and it never replaces an intent someone declared for that service or Server in the meantime: theirs stays, and the Exposure tab says so. In the create wizard the exposure is part of the plan, recorded together with the request, and applied once the Guest exists: then your rights (you must still be active and hold all three), the proxy's options and the Change Calendar are checked again, under the Guest's operation lock, and the outcome is audited as `proxmox.expose.apply`. A request expires when its Guest is not ready within **Expose Requests Expire After** hours (Guest settings, 24 by default); a Guest that is never created marks it failed.

If the proxy refuses, WeManageIt asks it by hostname whether a resource exists before calling the exposure failed: when one may be live, the state is **Unknown**, never internal. Check it in the proxy, then remove the exposure or try again.

### An operator token

Create a role for WeManageIt on the cluster (Datacenter → Permissions → Roles) with `VM.Audit`, `VM.PowerMgmt`, `VM.Migrate`, `VM.Snapshot`, `VM.Snapshot.Rollback`, `VM.Backup`, `VM.Console`, `Datastore.Audit`, `Datastore.AllocateSpace` and `Sys.Audit`, and give it to the token on `/` (or on `/vms` and `/storage`), alongside PVEAuditor. Privileges given only on some Guests (`/vms/<id>` or a pool) count as "some Guests".

## Storage

The **Storage** tab lists each node's storage with its type, content kinds and free space, and what it holds: ISO images, container templates, backups, snippets and import files. Guest disks are listed too, but belong to their guest and are removed with it.

- **Download From URL**: Proxmox fetches an `https` address onto the storage and checks the file against the checksum its publisher lists (required). Metadata, loopback and link-local addresses and the cluster's own addresses are refused, and private addresses too unless **Allow Private Download Sources** is on under Provisioning settings (for a local mirror). The node resolves the name itself when it downloads, so the check is of what Core resolves at the time. A query string in the address is masked in the audit log and the execution's output. The download is an execution with Proxmox's task log.
- **Upload**: the file streams through Core to Proxmox without being kept (64 GiB at most); an optional checksum is checked by Proxmox. An upload that stalls for two minutes ends, and every upload ends after 12 hours.
- **Delete**: type the file's name. Guest disks and protected backups are refused; what a volume is comes from Proxmox, not from the request.
- **Storage Definitions**: add a directory, NFS, CIFS, LVM-thin, ZFS or Proxmox Backup Server storage for the cluster, or remove one (type its name). A password goes to Proxmox and is not kept in WeManageIt. Removing a definition leaves its data as it is, and is refused while a Guest's disk lives on it, judged from a fresh read of the storage's content on every node. A directory storage refuses `/` and the system's directories (such as `/etc`, `/usr`, `/var` and `/boot`).

Changes check the [Change Calendar](CHANGE-CALENDAR.md), deletions and definitions need a recent sign-in, and everything is audited as `proxmox.storage.*`. The token needs `Datastore.Allocate` and `Datastore.AllocateTemplate` for these, and `Sys.Modify` on `/` for definitions.

## Network

Each node's **Network** shows its bridges, bonds, VLANs and ports, and marks the **management path**: the interfaces with the address the cluster knows the node by or the address WeManageIt connects to (IPv4 or IPv6), in the running configuration and in the pending one, and everything carrying them (ports, bond slaves, VLAN raw devices, and the device a dotted name such as `eno1.20` sits on). When nothing can be marked, every change asks for the node's name as a risk confirmation.

- Add, change or remove a bridge, bond or VLAN. A change waits in Proxmox's pending configuration; options the form does not show are kept as they are, so adopting a bridge you made by hand does not change it. The form sets the **MTU** (1280 to 65520; empty keeps the interface's, Proxmox's default is 1500) and, for a bridge, **VLAN Aware**, which lets guests' network cards on it use a VLAN tag. The list shows both.
- **Apply** (type the node's name) brings pending changes up; **Revert** drops them. Pending changes show as Proxmox's diff of the running configuration against the new one. When that diff touches the management path, WeManageIt warns that it could cut the node off and asks for the node's name again. The management interface itself cannot be removed here.
- **Outbound NAT** reads, through the agent of the Server set for the node under Provisioning settings, whether the node forwards IPv4 and has a masquerade rule (nftables or iptables). It only reads.
- **SDN** lists zones, VNets and subnets. **Internal Network** makes a Simple zone with one VNet and a subnet with SNAT and a DHCP range: the managed way to give internal-only guests outbound access. **Apply SDN** (typed confirmation) brings it up on every node.

Creating, changing, removing, applying and reverting network changes are never given to others through rights or delegation. Changes are audited as `proxmox.network.*`. The token needs `Sys.Modify` on `/nodes/<node>` and `SDN.Allocate` for SDN.

## Firewall

The **Firewall** tab manages Proxmox VE's own firewall at three levels: the **datacenter** (with its security groups, IP sets and aliases), each **node**, and each **Guest** (its own IP sets and aliases). Options (enable, default policies, log levels and the protection switches), rules, security groups, IP sets and aliases can be changed. Every change names the version it was made against and is refused when someone else changed the level meanwhile.

On the tab:

- **Rules**: each rule's menu has **Edit** and **Delete**. **Edit Rule** shows every field of the rule (direction or security group, action, macro, protocol, ports, interface, source, destination, log level, comment, enabled); saving writes them all, so a field you empty is removed from the rule. Editing needs the level's name typed, as an edit can turn an allow into a block.
- **Security Groups** (at the datacenter): **Add Security Group** names a new group (2 to 18 letters, digits, `-` or `_`); a group's name opens its rules as a level of its own, where rules are added and edited as anywhere else. A group with no rules left has **Delete Security Group**. Rules at the datacenter, a node or a Guest use a group with the **Security Group** direction.
- **IP Sets** (at the datacenter and each Guest): **Add IP Set**, and on each set **Add Entry** (an address or network; start it with `!` to exclude it, which takes the address out of every rule that names the set, so it is confirmed like a removal), **Remove** an entry, or **Delete** the set. Rules name a set as `+name`.
- **Aliases** (at the datacenter and each Guest): **Add Alias** names an address; **Change Address** gives it a new one, which every rule naming the alias follows at once, so it needs the level's name typed; **Delete** removes it. Proxmox refuses to delete a set or alias a rule still uses.

Two guards keep a change from locking everyone out:

- **Lockout guard**: every change at the datacenter, a node or a security group is first tried on a copy of the firewall as it applies to each node's own traffic, in Proxmox's order: the node's rules, then the datacenter's (security groups expanded), then the management IP set's built-in accepts (8006, 22, 3128 and 5900 to 5999), then the inbound policy. Turning a firewall on asks which allow rules must exist (for example SSH on 22, the web interface on 8006, a mesh VPN's port and the proxy's path); other changes judge SSH and the web interface unless you choose. A rule counts only when it is an enabled inbound ACCEPT for that protocol and port (directly or through a macro such as SSH), on any interface or the one given, from a source covering yours, for IPv4 and IPv6, and comes before any DROP or REJECT that might match. A change that would block a required rule that passes now is refused with the reason, including changes to the policy, updating, disabling or deleting rules, and removing management IP set entries; **Add Missing Rules** puts allow rules first in the same change.
- **Dead-man switch**: changes at the datacenter, a node or a security group run only with a node Server's agent (Provisioning settings). Before the change the agent saves the one file it writes (`cluster.fw`, or the node's `host.fw`), and arming fails unless the copy is verified; it then starts a timer on the node. After the change Core confirms only once **new** connections succeed: a fresh TLS connection to Proxmox's API without kept connections, and new connections to each node's management address on every required TCP port Core reached before the change (with a TLS handshake on 8006). What Core could not reach before, and UDP ports, are reported as not proved rather than counted. The agent confirms only while its saved copy is there and its timer still waits, under a lock it shares with the restore; otherwise it reports the file already restored. If Core cannot confirm within the window (120 seconds by default, 30 to 600), the agent puts the file back by itself; the restore keeps its copy until the file is verified back and retries every minute if it fails. A failed step rolls back at once. Each change's outcome is kept, and changes left pending or rolling back are settled from the agent's record after their window (rolled back, confirmed, or a critical alert when the rollback may have failed). No other guarded change starts on the cluster until the last one has settled. Each step passes Proxmox's own digest, so a step is refused when the file changed meanwhile.

Turning a firewall on or off, changing a default policy, adding or changing an inbound DROP or REJECT rule, adding an excluding (`!`) IP set entry, and changing or deleting a rule, group, IP set or alias need the level's name typed and a recent sign-in, so API keys and AI principals cannot make them. A Guest's level needs no agent, but a Guest's firewall can still cut the management path when Core, a proxy or a gateway runs in that Guest: the same changes there need the Guest's ID typed. Changes check the Change Calendar, are audited as `proxmox.firewall.*`, and are never given to others through rights or delegation. Comments on rules, security groups, IP sets and aliases are one line.

[Firewall Management](FIREWALL.md) reads the same firewall as the `proxmox-firewall` engine, with its rules, logs and conflicts; changes are made here. These alerts are raised from each full poll and resolve on their own:

- the datacenter or a node firewall turned off where it was on (a node's only while the datacenter's is on);
- the datacenter's inbound default policy is ACCEPT;
- the datacenter's options, rules, security groups, IP sets or aliases changed outside WeManageIt (a change made here to another level does not explain it);
- logging is off while the firewall is on;
- Guests with their firewall off while the datacenter's is on;
- a network card with the firewall flag off while its Guest's firewall is on;
- the firewall running on a node differs from its configuration (read through the node's agent).

Guests are read 25 per poll, in turn, so a large cluster's Guest alerts settle over several polls.

The token needs `Sys.Modify` on `/` for the datacenter and nodes, and `VM.Config.Network` on Guests.
## Backups and restores

The **Backups** tab of the Proxmox page uses Proxmox's own **vzdump**, to any storage that holds backups (directory, NFS, CIFS or Proxmox Backup Server):

- **Back Up Now** a guest in one of vzdump's modes, and the run says how consistent the copy is, from the mode and vzdump's log:
  - *snapshot* keeps the guest running. A virtual machine is **application-consistent** when the QEMU guest agent froze its file systems (the agent installed and enabled in the VM's options); otherwise it is crash-consistent, like a sudden power loss. A container's snapshot is crash-consistent.
  - *suspend* pauses the guest briefly (crash-consistent);
  - *stop* shuts it down for the backup and starts it again (**consistent**).
  For databases, prefer stop mode, the guest agent with the database's own freeze hooks, or a [backup policy](BACKUP-POLICIES.md) that streams a database dump.
- The list shows every backup on the cluster's backup storages, newest first, with its size, notes, Proxmox Backup Server's own verification when there is one, and WeManageIt's.
- **Verify** restores a backup to a **temporary guest** (a free ID in the **drill range**, 990000 to 990999 by default under Administration, Settings; unique MAC addresses for VMs and containers, not started, kept from starting on boot, with its network links down for a VM or its network devices removed for a container, in the same change that marks it; a failure there is reported) on the storage you choose, checks it has its configuration and disks, and removes it with its disks. The backup then shows when it was verified and by whom. The temporary guest is marked `wmi-drill-<record>` in its description, and WeManageIt removes a guest only when its own restore started and the live configuration still carries that mark; anything else is left in place and named in the output. Verifications, restores, clones and creates take turns per cluster while they pick an ID and Proxmox accepts the restore, so two never pick the same ID; a verification lets the next one go before its long restore task.
- **Restore** creates a **new guest** (the next free ID) from a backup, or, with *Restore over the original guest*, replaces the original, which must be **stopped**; a running guest is never overwritten.

Each backup, restore and verification is an execution with Proxmox's task log, and is listed below the backups. Scheduled backups are Proxmox's own backup jobs, managed under **Administration**, **Backup Jobs** (below); WeManageIt lists what they write.

For backups, restores and verification, the token also needs **VM.Backup** and **Datastore.AllocateSpace** on the backup storage, **VM.Allocate** and **VM.Config.*** (for restores), **Datastore.AllocateSpace** on the storage restored to, and **VM.PowerMgmt** for stop mode and starting restored guests.

### Backup servers

**Backup Servers** on the Proxmox page opens [Proxmox Backup Server](PBS.md), built into WeManageIt. A backup server linked to the cluster (its **Proxmox Cluster** setting) adds a **Proxmox Backup Server** list to the cluster's **Backups** tab: each guest's backup group on the server's datastores, with its snapshot count and latest backup.

The Backups tab, and Proxmox Backup Server, are also in the WeRecoverIt edition, which has no other part of the Proxmox page.

## Guest updates

**Guest Updates**, on the **Updates** tab of the Proxmox page, update a virtual machine's or container's packages with a recovery point and checks around it.

1. **Plan an update** of a discovered guest (not a template) with **Plan Update**:
   - **QEMU guest agent** (virtual machines): WeManageIt reads the guest's system through the agent (`qemu-guest-agent` installed and enabled in the VM options) and runs its package manager there: `apt-get update` and `apt-get -y upgrade`, `apk update` and `apk upgrade`, `dnf -y upgrade` or `zypper --non-interactive update`. A restart is needed when `/run/reboot-required` exists.
   - **WeManageIt agent in the guest** (virtual machines and LXC containers): choose the server of the agent running in the guest; it upgrades every pending package as [package updates](HOSTS.md#reviewed-package-updates) do, and says whether a restart is needed. Proxmox has no API to run commands in LXC containers, so containers need this.
   - **Restart** when the guest asks for one (default), always or never; an optional **Health address** that must answer 2xx or 3xx; and whether to **roll back** to the snapshot on failure (on by default).
   The plan lists every step it will take.
2. **Approve**: by default another administrator approves each plan (whoever made it cannot); **Reject** ends it. Turn the second approver off under **Approval, Windows and Health Rules**.
3. **Update \<guest\>** updates it: in a maintenance window, or with a recorded reason when windows are required.

A run, as an execution:

- passes the [backup gate](BACKUP-POLICIES.md#backup-gate-before-updates) for the guest's server, when the plan names one;
- takes a **Proxmox snapshot** (`wmi-update-<time>`) as the recovery point; if it fails (for example storage without snapshots), nothing is changed;
- upgrades, then restarts the guest through Proxmox when the plan says;
- checks **health** within the health window (120 seconds by default): the guest is running, its guest agent (or WeManageIt agent) answers, and the health address answers;
- when the upgrade, restart or health checks fail and rollback is on, **rolls back** to the snapshot, starts the guest if it was running, and checks it runs again.

Each run keeps a **recovery report**: who approved it, the gate, the snapshot, whether it upgraded and restarted, the health checks that passed or failed, whether it rolled back and recovered, and how long it took. The run is *succeeded*, *rolled-back* (failed, and recovered) or *failed*. Snapshots are kept; remove them in Proxmox when you no longer need them.

The token needs more than PVEAuditor for updates: **VM.Snapshot** and **VM.Snapshot.Rollback**, **VM.PowerMgmt**, and for the guest agent **VM.Monitor** (Proxmox VE 8) or **VM.GuestAgent.Unrestricted** (Proxmox VE 9), on the guests (for example `/vms`). Without them, the step that needs one fails with the path it may not change.

## Provisioning

The cluster's **Provisioning** tab creates virtual machines and containers from profiles, builds templates from cloud images, keeps an address registry, and brings existing guests in line with a profile; each guest's **Onboarding** tab shows its checklist. See [Proxmox provisioning](PROXMOX-PROVISIONING.md).

## Monitoring

The **Monitoring** tab sets what WeManageIt watches on the cluster, and shows the **Node Checks**: per node, the pending updates and since when they wait, disk health (SMART and wear), ZFS pools, and certificate dates. The checks read each node through the Proxmox API (not its Server agent) every 15 minutes by default; **Check Now** reads them at once, at most once a minute per cluster. A part that cannot be read (updates, disks, ZFS pools or certificates) is named under the node and keeps its previous facts and alerts: it never resets how long updates have waited and never resolves a disk, ZFS or certificate alert. A node that is offline keeps its facts and alerts the same way. Nothing here changes the cluster.

Each kind of finding is its own alert type, with the normal silences and incident rules:

- **Guest stopped** (`proxmox_guest_stopped`): a guest set to start at boot, or under HA, stopped without an operation from WeManageIt or a planned reboot.
- **Backup missing** (`proxmox_backup_missing`): a guest without a backup in the days you set (3 by default). Guests with the skip tag (`no-backup` by default) are left out.
- **Node updates** (`proxmox_node_updates`): packages pending on a node for longer than the days you set (14 by default).
- **Disk health** (`proxmox_disk_health`): a disk whose SMART check did not pass, or a ZFS pool that is not online.
- **Certificate** (`proxmox_certificate`): a node certificate expiring within the days you set (21 by default).
- **Template age** (`proxmox_template_age`): a template older than the days you set (180 by default), so it is rebuilt with current packages.
- **Capacity** (`proxmox_capacity`): a node or storage over its overcommit limit, or forecast to fill within the days you set (below).
- **Snapshots** (`proxmox_snapshots`) and **Drift** (`proxmox_drift`): old snapshots and onboarding drift, which were health alerts before.

Set a value to 0 to turn its alert off. Turning an alert off (a switch, a value set to 0 or a new skip tag) needs a recent sign-in. Settings changes are audited as `proxmox.monitor.settings` with the settings before and after. Monitoring settings, the node checks and costs need an administrator and are never given to others through rights or delegation; these alerts are about the cluster, not a Server, so only administrators see them in Alerts, the inbox, **Needs Attention** and the infrastructure overview.

### Metrics

With **Record metrics in Observe** on (the default), each poll writes the cluster's numbers to [Observe](OBSERVABILITY.md)'s metrics store: per node `wmi_proxmox_node_*` (up, CPU, memory, root file system, load), per guest `wmi_proxmox_guest_*` (up, CPU, memory, disk, and network and disk throughput per second), per storage `wmi_proxmox_storage_*`, and ZFS pools `wmi_proxmox_zfs_*`. Each series carries `cluster_id`, `cluster` and `node`; guests also `vmid`, `guest` and `guest_type`. A guest's **Metrics** tab charts its CPU, memory, network and disk throughput, each opening in Explore; build your own dashboards from the same series.

## Capacity

The **Capacity** tab compares what the running guests are given against what the nodes and storages have:

- **Nodes**: vCPUs per physical core, memory allocated and used, and when memory runs out at the current trend.
- **Storage**: space used and the thin-provisioned space allocated, and when it fills at the current trend.
- **Right-Sizing**: guests that used under the percentage you set (20 by default) of their CPU and memory over the kept samples, with a suggested size. Suggestions are for review only; WeManageIt changes nothing. Containers and Servers have [their own recommendations](RIGHT-SIZING.md).

WeManageIt keeps an hourly sample of each node, storage and running guest for 35 days (each kind at most once an hour), and forecasts from a straight line through them. The limits are set under Monitoring: **vCPUs Per Core** (4), **Memory Overcommit** (1.2 times the node's memory), **Thin Disk Overcommit** (1.5 times the storage) and **Alert When Full Within** (30 days).

**Will it fit**: the dialogs to create, clone and migrate a guest check the node chosen and say whether the guest fits, what the node would have allocated afterwards, and which limits it would pass. A guest that would need more memory than the node has (with no overcommit allowed) or more disk than the storage has free does not fit. Sizes are whole numbers, up to 4096 cores, 64 TiB of memory and 1 PiB of disk. For a migration WeManageIt reads the cluster afresh (when the last read is older than 30 seconds) and counts the guest's disks on storage that is not shared, which the move copies.

## Costs

The **Costs** tab splits each node's monthly cost over its guests. No price is built in: enter each node's cost in [Cost Tracking](COST.md) as a manual cost whose target is the **Proxmox Node**. Under Monitoring, choose how to share it:

- **Allocated Cores and Memory** (the default): half by the guest's share of the node's cores, half by its share of memory;
- **Average Use**: the same, from what the guest used over the month;
- **Equal Shares**, or **Fixed Shares** you give per guest ID.

A node's cost that no guest takes (free capacity) is shown as unallocated. Guests are grouped by tag, pool or node, and marked **Idle** when stopped or nearly unused, or **Oversized** when right-sizing suggests a smaller size. **Month** starts at the month shown; choose an earlier one to see it (from 2000-01 to this month); average use counts only the samples inside the month. Samples are kept for 35 days, so for an older month the tab says that use and idle guests cannot be worked out in full. **Download CSV** (`GET /api/proxmox/{id}/costs?format=csv`) downloads the guests and is audited as `proxmox.costs.export`. Nodes without a cost are named.

## Administration

The **Administration** tab manages the cluster itself. Everything here needs an administrator, is audited as `proxmox.<area>.<action>`, checks the [Change Calendar](CHANGE-CALENDAR.md), and is never given to others through rights or delegation, reads included. Destructive actions need the name typed and a recent sign-in.

### Backup jobs

**Backup Jobs** lists Proxmox's scheduled vzdump jobs and creates, changes, runs and removes them: the schedule (Proxmox's calendar form, such as `02:00` or `sat 03:30`), the guests (chosen guests, a pool, or all guests but some), the node, the mode (snapshot, suspend or stop), the storage (one that holds backups), the compression, retention (`keep-last=3,keep-daily=7`), the notes template and a comment. Options the form does not have (such as a bandwidth limit or fleecing) are listed under **Other Options** and kept when you save, unless you mark them for removal. A job's hook script is shown read-only with a warning: it runs as root on the node, so change it in Proxmox. **Run Now** runs vzdump on each node with the job's guests there, with every option the scheduled run uses, as an execution with Proxmox's task logs. Removing a job needs its ID typed.

### Nodes

For each node:

- **Updates**: the packages with updates and whether a reboot is needed after them. **Refresh** runs `apt update`; **Upgrade** (type the node's name) runs the upgrade through the node's Server agent, one node at a time per cluster:
  1. it captures the host's configuration first, and stops if that fails, unless you tick **Upgrade Without a Capture**;
  2. a dry run must remove no Proxmox package and change no Debian release, in the sources or in `base-files`;
  3. the upgrade runs in its own systemd unit (`wmi-upgrade-<run>`), so it carries on if the agent restarts, and WeManageIt picks it up again after a Core restart. When the agent stays away for 15 minutes the outcome is reported as unknown; check the node.
- **Services**: Proxmox's services and their state; start, stop or restart them. Stopping or restarting one the cluster needs (`pve-cluster`, `corosync`, `pveproxy`, `pvedaemon`, the firewall, HA, SSH or networking) needs its name typed.
- **Identity**: before any command runs as root on a node, WeManageIt checks the Server's agent really runs there: the host name, and the fingerprint of the node's `pve-ssl.pem` against what Proxmox reports. The first check pins the node's machine ID; a different one later is refused. After reinstalling a node, **Forget Identity** (type the node's name) lets the next check pin it again. The Server for each node is set per cluster under Provisioning settings.
- **System Log**, **Disks** (health, wear, ZFS pools and LVM volume groups, and SMART data), **Certificates** (subject, issuer, expiry; upload a certificate and key, which go to Proxmox and are not kept, or order one with ACME), and **DNS and Time** (search domain, DNS servers, time zone).
- **Reboot** and **Shut Down** need the node's name typed and a recent sign-in, follow the reboot rules of the [Change Calendar](CHANGE-CALENDAR.md), and are refused while guests run there (read live from Proxmox): plan the reboot under Start Order, which stops and starts them in order, or force it with a written reason. Even forced, they are refused while another node is offline or in maintenance, another reboot or power change waits or runs, a node was powered within 15 minutes, or the cluster is below quorum. Each is recorded as an operation, with the guests that were running and those under HA.

### Cluster

**Cluster** shows HA groups and resources, replication jobs, pools, PCI and USB resource mappings, the datacenter options and the join information. HA groups, HA resources, replication jobs and pools can be added and removed (type the name). Datacenter options are limited to a safe list (the keyboard layout, language, console viewer, email sender, HTTP proxy, MAC prefix, maximum workers, migration and HA settings, tag style, next free ID range and description), and each value is checked for its option before it goes to Proxmox; an empty value removes it. Migration type `insecure` (unencrypted) needs the cluster's name typed. A proxy's user name and password are never shown.

### Access

**Access** lists Proxmox's users (with their two-factor methods), groups, roles, permissions and realms, and every API token with its expiry and privilege separation. Tokens are flagged when they never expire, have expired, belong to `root`, carry their user's full rights (no privilege separation), or hold a wide role (Administrator, PVEAdmin or PVESysAdmin) on `/`. Proxmox does not report when a token was last used.

- Add or change users (no password: users sign in through their realm), add and remove groups, and grant or remove a role on a path. Removing a user or group, and permissions, need a recent sign-in.
- WeManageIt protects its own access: its own user cannot be disabled, given an expiry or moved between groups here, and the groups and permission rows its token depends on cannot be removed. A **wide grant**, a role with `Permissions.Modify`, `User.Modify` or `Sys.Modify` on `/` or `/access`, or adding a user to a group that holds one, needs the user's or path's name typed and a recent sign-in. Paths are compared in their canonical form, so `/access/` is `/access`.
- **Create Token** shows the secret once; it is never kept or written to the audit log. **Revoke** needs the token's ID typed.
- WeManageIt's own token is marked and cannot be revoked here. **Rotate Token** (type its ID) makes a new token for the same user, copies the old token's permissions, checks the new one can read the cluster, swaps the sealed secret and removes the old token. The new token keeps the old one's expiry. Only one rotation runs per cluster, the swap happens only if the token is still the one that was rotated, and nothing changes unless every permission was copied and the check passes; a failure removes the new token again, and a token left behind by an interrupted rotation is cleaned up on the next one. Under **Settings**, **Remind To Rotate** raises an alert when the token is older than the days you set.

### Host configuration backups

A node has no backup of its own configuration in vzdump. **Host Backups** captures each node's configuration through the agent of the Server set for the node under Provisioning settings: `/etc/pve` (the cluster's configuration, storage, firewall, SDN, users and token definitions), the network, `/etc/hosts`, the host name, DNS, corosync, `vzdump.conf`, APT sources, the boot and kernel settings, `fstab`, `sysctl`, cron files, the SSH server's settings, and the systemd units and cron files you list. Captures run on a schedule (every 24 hours by default), before upgrades and other changes made here, and on **Capture Now**.

- Captures are **encrypted** with Core's vault, bound to their own record, and kept in WeManageIt's database, 30 per node. They leave out `/etc/pve`'s virtual dot files, and the cluster's auth key (`priv/authkey.key`), the token secrets (`priv/token.cfg`) and the root CA's private key unless you turn on **Keep the cluster auth key, token secrets and root CA key in captures** (a recent sign-in). Each node is captured on its own schedule, with a time limit, and a node whose capture failed is tried again after an hour. The list shows each capture's files, what changed since the one before (**drift**), and nodes that are not covered because no agent is set for them.
- **Git Copy** is off until an administrator picks a [Git repository](GIT.md) under **Settings**; each changed capture is then committed under the folder you choose (`proxmox/<cluster>/<node>`), so changes show as diffs. Only a list of known configuration files goes to Git (never `priv/`, keys, shadow, two-factor or corosync's key), and values of passwords, tokens, keys, `cipassword`, `wpa-*`, `Environment=` lines and credentials in URLs are replaced with `<redacted>`. Choosing a repository needs a recent sign-in.
- **Show Files** reads a capture's files, secrets included. It needs an administrator, a recent sign-in and a written reason (10 characters or more), and every read is audited with the reason.
- **Rebuild Runbook** drafts a [runbook](RUNBOOKS.md) from a capture: install Proxmox VE with the same host name and address, restore the network, rejoin or recreate the cluster, put back the storage, firewall and users, and restore the guests from their backups. The runbook names each file and its checksum in the capture rather than copying it, so it holds no configuration.
- **Restore drills** run every few days you choose: one checks the newest capture of a node (every file present with its recorded checksum, and the files a rebuild needs; nodes take turns), and one restores a guest backup to a temporary guest on the drill storage, checks it and removes it, as **Verify** does, with guests taking turns. An alert is raised when a drill fails, or when no drill passed in the days you set (30 by default). A recovery plan's **Verify** step can run the same verification of one guest's newest backup on demand, in a run or a drill (see [Verify steps](RECOVERY.md#verify-steps)); it needs this drill storage.

### Notifications

**Notifications** connects Proxmox's own notifications to WeManageIt. **Install** (a recent sign-in) creates a webhook target and a matcher named `wemanageit` on the cluster for the types you pick: backups (`vzdump`), replication, fencing, package updates and system mail. Proxmox posts each notification to `https://<core>/hooks/proxmox/<cluster>/notifications`, Core's address set under Provisioning settings, with a secret WeManageIt makes, keeps sealed and never shows or logs; the secret is kept in Proxmox's own secret store for the target.

Core records each notification (the 500 newest per cluster), raises an alert for warnings and errors through the normal alerts, silences and incident rules, and resolves it when the same job reports success. A notification dated more than 24 hours ago (or more than 10 minutes ahead) is kept but changes no alert, and a success older than the newest warning or error for the same job does not resolve it. The webhook takes a few notifications at once per cluster and asks Proxmox to send again when busy. If installing fails, the tab shows why. The tab shows whether the webhook is installed, when it last delivered, how many requests were refused (a wrong secret or a body that is not a notification), and notifications of types WeManageIt does not know, which are kept and marked rather than dropped. **Remove** (type the cluster's name) deletes the target and the matcher, and Core then answers the webhook as if it did not exist.

### Sign-in events

With **Sign-In Events** on (the default), WeManageIt reads Proxmox's authentication log (`pvedaemon` and `pveproxy` in the journal) through each node's agent every five minutes: failed sign-ins with their source address and user, and successful ones. WeManageIt reads the journal as structured entries, takes only those the two services themselves wrote, and reads only the first line of each, so a user name with a forged line in it makes no event. Sign-ins from Core's own addresses (its interfaces, the address set for Core under Provisioning and what Core's URL resolves to), the cluster's node addresses, and the **Front Proxies** you list under Settings make no event. Front proxies are single addresses: ranges are refused, and Core's trusted proxy ranges are not used, so failures from inside your network still raise events. They become security events of the **Proxmox sign-ins** source in [Firewall Management](FIREWALL.md), so detection rules, Active Response and a connected CrowdSec can act on repeated failures. An alert is raised for failed sign-ins from an address not seen before (one per address and day), and for sign-ins outside the **Expected Hours** you set (such as `08-18`, in the server's time zone).

Captures, drills, sign-in reading and reminders run apart from the health poll, so a slow node never delays it. Every change to these settings is audited with what it was before, and **History** lists the last 100 versions.

To have a CrowdSec agent on a node read the same log directly, add an acquisition such as this (placeholder path; use the journal or a log file your node writes):

```yaml
source: journalctl
journalctl_filter:
  - "_SYSTEMD_UNIT=pvedaemon.service"
labels:
  type: syslog
```

### Permissions per tier

The token's tier decides what works. **Read** (PVEAuditor on `/`) covers the lists. Backup jobs need **Datastore.Allocate** and **Sys.Modify** on `/`; node updates, services, certificates, DNS, time and power need **Sys.Modify** and **Sys.PowerMgmt** on `/nodes/<node>`; the cluster's HA, replication and pools need **Sys.Console**, **Sys.Modify** and **Pool.Allocate**; access needs **User.Modify** and **Permissions.Modify** on `/access`; notifications need **Mapping.Modify** on `/mapping/notifications`. Host configuration backups and sign-in events need no token rights: they run through the node's agent.
## API

- `GET /api/proxmox`: clusters, without secrets, with the time and error of the last poll.
- `POST /api/proxmox`, `PUT /api/proxmox/{id}` (current version), `DELETE /api/proxmox/{id}`.
- `POST /api/proxmox/{id}/discover`: poll now, configurations included; `GET /api/proxmox/{id}/inventory`: the last inventory.
- `GET /api/proxmox/{id}/status`: health from the last poll, polling failures, the Servers Guests are linked to (`servers`) and the Guests being operated on (`busy`).
- `GET /api/proxmox/{id}/guests/{vmid}`: a Guest now. `POST …/guests/{vmid}/power` (`action`, and `confirm` for stop and reset); `GET|POST …/guests/{vmid}/migrate` (check, or `target`); `POST …/guests/{vmid}/snapshots` (`name`, `description`, `ram`); `POST …/snapshots/{name}/rollback` (`confirm`, `start`); `DELETE …/snapshots/{name}` (`confirm`). Each answers 202 with the execution.
- `GET /api/proxmox/{id}/operations`: the 50 latest Guest operations (`vmid` filters).
- `GET|POST /api/proxmox/{id}/update-plans`: plans with their runs, or plan one (`vmid`, `method` guest-agent or agent with `environmentId`, `reboot`, `healthUrl`, `rollback`).
- `POST /api/proxmox-update-plans/{id}/decision` (`approve`, `note`); `POST /api/proxmox-update-plans/{id}/run` (`digest`, `override`).
- `GET /api/proxmox/{id}/backups`: backups on the cluster's backup storages and WeManageIt's backup, restore and verification records; `POST /api/proxmox/{id}/backups` (`vmid`, `storage`, `mode`), `POST /api/proxmox/{id}/backups/verify` (`volid`, `node`, `storage`) and `POST /api/proxmox/{id}/backups/restore` (`volid`, `node`, `storage`, `targetVmid`, `overwrite`, `start`).
- `GET|PUT /api/proxmox-updates/settings`: `secondApprover`, windows, `requireWindow`, `healthSeconds`, `rebootMinutes`.
- `GET|PUT /api/proxmox-guests/settings`: deletion approval, snapshot retention and alerts, console paths, orphan alert. `POST /api/proxmox-guests/settings/approver-off` (`approve`): another administrator decides a request to turn deletion approval off.
- `GET|PUT /api/proxmox/{id}/guests/{vmid}/config` (`digest`, `set`, `delete`, `confirm`); `POST …/disks/resize` and `…/disks/move`; `POST …/clone`, `…/convert`; `DELETE /api/proxmox/{id}/guests/{vmid}` (`confirm`, `purge`); `POST /api/proxmox/{id}/guests` creates one; `POST /api/proxmox/{id}/operations/{operation}/decision`.
- `POST /api/proxmox/{id}/guests/{vmid}/console` (`path`, `cols`, `rows`): a terminal session to attach to.
- `GET /api/proxmox/{id}/tasks` (`node`, `vmid`, `errors`) and `GET …/tasks/log` (`node`, `upid`).
- `GET /api/proxmox/{id}/snapshots`, `POST …/snapshots/cleanup` (`dryRun`, `confirm`), `POST …/snapshots/review`.
- `GET /api/proxmox/{id}/start-order`, `PUT …/guests/{vmid}/start-order`, `POST /api/proxmox/{id}/nodes/{node}/reboot` (`dryRun`, `updates`, `reason`, `confirm`).
- `GET|POST /api/proxmox/{id}/guests/{vmid}/decommission`, `GET /api/proxmox/{id}/orphans`, `POST …/orphans/cleanup` (`remove`, `confirm`, `breakGlass`).
- `GET /api/proxmox-expose/publishers`, `GET /api/proxmox-expose/options` (`plugin`, `connection`); `GET|POST /api/proxmox/{id}/guests/{vmid}/expose` (`mode`, `plugin`, `connection`, `hostname`, `port`, `targetMode`, `authProvider`, `groups`, `note`, `confirmNoGroups`), `PUT|DELETE /api/proxmox/{id}/guests/{vmid}/expose/{exposure}`, `POST …/expose/{exposure}/check`.

- `GET /api/proxmox/{id}/nodes/{node}/storage`, `GET …/storage/{storage}/content` (`content`), `POST …/storage/{storage}/download` (`url`, `content`, `filename`, `checksum`, `checksumAlgorithm`), `POST …/storage/{storage}/upload` (the file as the body; `content`, `filename`, `checksum` in the query), `DELETE …/storage/{storage}/content` (`volid`, `confirm`).
- `GET|POST /api/proxmox/{id}/storage-definitions`, `DELETE …/storage-definitions/{storage}` (`confirm`).
- `GET|POST /api/proxmox/{id}/nodes/{node}/network`, `PUT|DELETE …/network/{iface}`, `POST …/network/apply` (`confirm`, `riskConfirm`), `POST …/network/revert`, `GET …/nodes/{node}/nat`.
- `GET /api/proxmox/{id}/sdn`, `POST …/sdn/simple` (`zone`, `vnet`, `cidr`, `gateway`, `dhcpStart`, `dhcpEnd`, `snat`), `POST …/sdn/apply` (`confirm`).
- `GET /api/proxmox/{id}/firewall?scope=` (`datacenter`, `node:<node>`, `guest:<vmid>`, `group:<name>`), `POST …/firewall/change` (`scope`, `op`, `digest`, `options`, `pos`, `rule`, `name`, `value`, `required`, `addMissing`, `windowSeconds`, `confirm`).
- `GET|POST /api/proxmox/{id}/backup-jobs`, `PUT|DELETE …/backup-jobs/{job}`, `POST …/backup-jobs/{job}/run`.
- `GET /api/proxmox/{id}/nodes/{node}/apt`, `POST …/apt/refresh`, `POST …/apt/upgrade` (`confirm`); `GET …/services`, `POST …/services/{service}/{action}` (`confirm`); `GET …/syslog`; `GET …/disks`, `GET …/disks/smart?disk=`; `GET …/certificates`, `POST …/certificates/custom` (`certificates`, `key`), `POST …/certificates/acme`; `GET|PUT …/system` (`search`, `dns`, `timezone`); `POST …/power` (`action`, `confirm`, `force`, `reason`).
- `GET /api/proxmox/{id}/cluster-admin`, `POST …/cluster-admin/{kind}` (ha-group, ha-resource, replication, pool), `DELETE …/cluster-admin/{kind}/{name}` (`confirm`), `PUT …/cluster-admin/options`.
- `GET /api/proxmox/{id}/access`, `POST …/access/users`, `PUT|DELETE …/access/users/{user}`, `POST …/access/groups`, `DELETE …/access/groups/{group}`, `POST …/access/acl`, `POST …/access/users/{user}/tokens`, `DELETE …/access/users/{user}/tokens/{token}` (`confirm`), `POST /api/proxmox/{id}/rotate-token` (`confirm`, `expireDays`).
- `GET|PUT /api/proxmox/{id}/admin-settings`.
- `GET /api/proxmox/{id}/host-backups`, `POST …/host-backups/{node}`, `POST …/host-backups/{backup}/reveal` (`reason`, `file`), `POST …/host-backups/{backup}/drill`, `GET …/host-backups/{backup}/runbook`.
- `GET|POST|DELETE /api/proxmox/{id}/notifications` (`kinds`; `confirm` to remove); Proxmox posts to `POST /hooks/proxmox/{id}/notifications` with the bearer secret.

All need an administrator. Consoles, creating, cloning, converting and deleting Guests, moving disks, snapshot clean-up and reviews, task logs, approving, planned reboots, orphan clean-up, storage uploads, downloads, content deletion and definitions, node network changes (create, change, remove, apply and revert), SDN apply, the firewall, the guest settings and everything under Administration are never given to others through rights or delegation.

## Verification

Polling and Guest operations are tested against a stateful fake of the Proxmox VE 9 API (`TestProxmoxPolling`, `TestProxmoxGuestOperations`): health, HA and the token's capabilities; alerts for lost quorum, a node down for two polls, storage at 90% and 96%, three failed polls, and their resolution; power changes with confirmation and state checks, a live migration with local disks, snapshots taken with memory, rolled back and deleted, a failed task, the operations list and the audit trail. Guest management (`TestProxmoxGuestManagement`) covers configuration against the digest, refused settings, tasks with hostile task IDs, the snapshot list and clean-up preview, start order with a refused cycle, a reboot plan, the decommission checklist, orphan clean-up, deletion with a second administrator, and a console through the host agent. Storage, network and the firewall (`TestProxmoxInfrastructure`) cover hostile storage names, refused guest-disk and protected-backup deletions, download checks, a storage definition, the management path and its confirmation, apply and revert, outbound NAT through the agent, the lockout guard adding a missing allow rule before the firewall goes on, a confirmed dead-man switch, one left to its timer when the agent does not answer, a stale digest, and Guest rules. Administration (`TestProxmoxAdministration`) covers backup jobs with refused storages, guests and comments, a job run on two nodes, node power refused while guests run, token flags, refusing to revoke WeManageIt's own token, a token secret shown once and never audited, a full token rotation with its permissions copied, host configuration captures with drift, sealing, a reveal with its reason and a passing drill, the notification webhook (install, a wrong secret, an error raising an alert, an unknown type kept, removal), and settings versions.

Discovery is tested against a fake of the Proxmox VE API over TLS that checks the token header, with a pinned self-signed certificate, a guest the token may not read, local and shared storage, a wrong pin and a refused token. Backups are tested against the same fake: a vzdump backup whose log shows the guest agent froze the file systems, the listing of two storages' backups, a verification that restores to a temporary guest, checks its disks and removes it, a restore as a new guest, and refusing to overwrite a running guest. Guest updates are tested against the same fake extended with snapshots, tasks, guest-agent commands, restarts and rollbacks: validation of what each method can update, the second approver, digests and required windows, a run that restarts and passes its health checks, a run rolled back after its health address fails, and a failed upgrade rolled back. Runs through a WeManageIt agent in a guest are covered by planning checks and the package update tests, not end to end.

Live acceptance against a real cluster is tracked as PROXMOX-LIVE: discovery, polling and health on Proxmox VE 9, every power change, live migration with local ZFS disks between nodes, snapshots with memory, and guest updates through the guest agent (form-encoded command arrays, VM.GuestAgent permissions on Proxmox VE 9) and through an agent in an LXC container, snapshots on LVM-thin, ZFS and Ceph, rollbacks of running guests, and restarts; vzdump to directory and Proxmox Backup Server storage in each mode, guest-agent freezing, verification and restores of virtual machines and containers; storage downloads and uploads, network apply on a node with a management bridge, SDN Simple zones, and the firewall dead-man switch restoring files on a real node.
