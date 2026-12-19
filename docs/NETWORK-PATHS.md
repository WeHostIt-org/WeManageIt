# Network Paths

**Network Paths**, a tab of the [Firewall](FIREWALL.md) page, shows how each service on your Servers is reached, next to what you meant, and raises a finding where the two differ. It reads what WeManageIt already collects; it changes nothing on a Server.

## What it shows

For each listening socket an agent reports, on Servers you may read:

| Path | Meaning |
| --- | --- |
| Proxy, public | Reached through a proxy route without a sign-in, or the proxy's own ports 80 and 443 |
| Proxy with sign-in | Reached through a proxy route that asks for authentication (the level the route reports) |
| Mesh | Bound to an address in a mesh range you set |
| Direct | Bound to all addresses on a Server with a public address of its own, or to a public address |
| Local only | Bound to the loopback address |
| Internal | Anything else, such as a private address |

A proxy route belongs to a container, not to one of its ports, so it counts only for the container's sockets the outside cannot reach directly (on a private, mesh or container address). A port the same container also publishes on the host, or binds on all or a public address, is **Direct**, and keeps its own findings whatever routes the container has. Ports Docker publishes make rows of their own when no listening socket was reported for them.

Select a service to open its page: what was **Declared** for it, what is **Configured** (expected ports, Docker, proxy routes with their targets, Traefik routers, DNS records) and what was **Observed** (sockets, scans, the firewall column, the last inbound traffic) side by side, with its findings and whether each is open or accepted.

The **Firewall** column gives the latest external scan, the host firewall engines the agent reports, with when it reported them (such as `nftables active (12 rules), reported 2026-12-18 09:00 UTC`, marked **stale** after a day) and, for a Server that is a Proxmox guest, the Proxmox firewall flag on its network cards. That flag is only part of the Proxmox firewall: the datacenter, node and guest switches are not read, and the cell says so. **Last Traffic** is the latest inbound connection the traffic sampler saw on the port in the last 30 days; it reads **None seen** when there was none or traffic is not collected on that Server (turn it on under the Server's collection choices). A public row also names the DNS records, from the connected DNS integration, that point at the Server, and whether the CDN proxies them.

Each row lists its evidence: the expected ports, the ports Docker publishes, proxy routes and Traefik routers that point at it, and the latest external scan of the Server's public addresses. **Sources** says which evidence is available: agents, proxy routes (from plugins that report exposure evidence), the mesh, external scans, Cloudflare DNS, traffic, and Proxmox guests. A missing source is named with what it cannot show.

**Mesh** lists the peers, routes and groups that mesh plugins report (plugin API 14, see [Plugins](PLUGINS.md#contributions)), with how many access rules each has and when a route was last used. Ranges a mesh plugin reports count as mesh only once an administrator approves them under the settings, and only the exact set approved: when the plugin reports a changed set, it needs approval again. A plugin may report private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), shared (`100.64.0.0/10`) or unique local (`fc00::/7`) ranges no wider than `/8` (IPv4) or `/32` (IPv6), at most 32 per report; any other range, such as `0.0.0.0/0` or public space, is refused, never counts and raises a **Mesh range refused** finding. Without a mesh plugin the mesh is known only by the ranges you set.

**Outbound** lists how each agent connects to Core (direct, over the mesh, or from a private address); the names the CDN proxies to a Server (**CDN name**); direct links between Servers, from the traffic sampler's outbound connections of the last day to another Server's own address (**Server to Server**); Servers that are mesh peers (**Mesh peer**); and how each Proxmox guest can reach out: **Through an uplink** when one of its bridges has a physical port (an Ethernet port, or a Linux or Open vSwitch bond or VLAN on one) or masquerades (its settings name `MASQUERADE` or `SNAT`), **No way out** when none has, and **Unknown** when the node's network could not be read, a bridge has an address but no ports (the node may route it), or the guest is on a bridge the node does not show. SDN VNets count too: one in a simple zone reaches out when a subnet has SNAT on, a VLAN or QinQ VNet takes its zone bridge's way out, and VXLAN and EVPN VNets are Unknown.

## Intents and findings

Declare what a service is meant to be with **Declare Intent**, for the service, for every service on the Server, or (administrators) for every Server with a tag. A service's own intent comes first, then the Server's, then the first of its tags by name. Targets and tags are compared in lower case. Declaring a service or Server **Public** against an administrator's tag intent needs a note of at least 5 characters, as accepting a finding does. There can be at most 2000 intents.

- **Public**: meant to be reached by anyone, through the proxy.
- **Private**: needs a sign-in.
- **Mesh**: reached only over the mesh VPN.
- **Internal**: stays on the host or its local network.

Findings:

| Finding | When |
| --- | --- |
| Private but exposed | Declared private, reachable directly or through a proxy without a sign-in |
| Public, not proxied | Declared public, reachable directly instead of through the proxy |
| Open, no route | Not declared public, found open by the external scan on a public address, with no proxy route |
| Docker bypass | Docker publishes the port on all addresses of a Server with a public address, or on one public address, not behind the proxy (Docker's rules come before the host firewall's); it shows even without a listening socket |
| Differs from intent | Declared mesh or internal, and reached another way |
| No outbound path | A Proxmox guest with no bridge that has a physical port; declare the guest's Server internal if that is meant |
| Proxy target public | A proxy route reaches the Server through a tunnel, yet its target is a public address (from the proxy plugin's evidence) |
| No access rules | A mesh peer, route or group that no access rule names |
| Unused route | A mesh route not used for 30 days, by the mesh plugin's account and the traffic sampler's |
| Mesh range refused | A mesh plugin reported a range that may not count as mesh (public space, too wide, or past the 32-range limit) |
| Differs from profile | A Proxmox guest whose way out differs from the outbound path its profile asks for ([provisioning profiles](PROXMOX-PROVISIONING.md)) |

When alerts are on, each open finding raises an alert of its own type, so each has its own silences, alert routes and incident rules: `network_path_private_exposed`, `network_path_public_not_proxied`, `network_path_public_no_route`, `network_path_docker_bypass`, `network_path_class_mismatch`, `network_path_no_outbound`, `network_path_proxy_target_public`, `network_path_mesh_no_rules`, `network_path_mesh_route_unused`, `network_path_mesh_range_refused` and `network_path_egress_mismatch` (alerts raised before keep the older `network_path` type). A finding resolves only when it is no longer seen on a Server whose sockets were read in full this round (for **No outbound path** and **Differs from profile**, when the Proxmox guests were read; for mesh findings, when every mesh plugin answered); otherwise it stays as it was, marked **Stale**, and an acceptance stays too.

**Accept** a finding with a reason (5 to 500 characters) to keep it listed without an alert. An acceptance lasts the days set under the settings (90 by default; the list shows until when), and the finding opens again when that time is up or when what it shows changes: its path, address, intent or configuration. **Reopen** it at any time. A resolved finding can be neither accepted nor reopened. Declaring intents and accepting findings need the Exposure Review right and write access to the Server, and are audited as `firewall.paths.intent`, `firewall.paths.intent.remove` and `firewall.paths.finding`; a finding reopened by a change is audited as `firewall.paths.finding.reopen`. Paths are worked out again in the background after each change, one evaluation at a time.

## On the Service Map

Turn on the **Network Paths** layer of the [Service Map](INVENTORY.md) to see how each Server on the map is reached: a node per path (Proxy, public; Proxy with sign-in; Mesh; Direct; Local only; Internal) joined to each Server by an edge that names the path and its ports. Edges with findings, and direct paths, are drawn in the status colours and say so in their labels. Filter by path, by Server, by address or network (such as `10.0.0.`) and to paths with findings only; select a path node to show only that path. With **Table** on, the paths are listed in a table too.

## Expose through the proxy

Publishing a Proxmox guest's app through the proxy records its intent here; see [Proxmox](PROXMOX.md#expose-through-the-proxy). Removing the exposure, or deleting the guest, withdraws that intent again, unless someone changed it since.

## Settings

Administrators set the **Mesh Ranges** (such as `100.64.0.0/10`), **More Private Ranges** that never count as public, whether open findings raise alerts, and how many days an acceptance lasts (1 to 730). **Ranges From Mesh Plugins** lists what each mesh plugin reported, what was refused and why, and whether the set is approved; **Approve** approves exactly that set. Alerts are off until an administrator turns them on, so turning Network Paths on or upgrading does not raise one alert per guest at once. Changes are audited as `firewall.paths.settings` with before and after.

The mesh plugins, the last traffic and the links between Servers are read in the background (every ten minutes, and after changes) and stored; opening the tab reads what was stored, shown as **Layers Read** with its time. Traffic is read in one bounded query per evaluation.

## Export

**Export CSV** and **Export JSON** download the paths you may see. Cells that start like a formula are quoted. Exports are audited as `firewall.paths.export`.

## Who sees what

Everyone who sees the Firewall sees the paths of Servers they may read. Proxmox guests and findings not linked to a Server are shown to administrators only, and so are their alerts, in Alerts and in the inbox.

## API

| Method | Path | What |
| --- | --- | --- |
| GET | `/api/firewall/paths` | The view; `format=csv` or `format=json` downloads it |
| GET, PUT | `/api/firewall/paths/settings` | Settings (administrators) |
| POST | `/api/firewall/paths/intents` | Declare an intent |
| DELETE | `/api/firewall/paths/intents/{id}` | Remove an intent |
| POST | `/api/firewall/paths/findings/{id}` | Accept or reopen a finding |
