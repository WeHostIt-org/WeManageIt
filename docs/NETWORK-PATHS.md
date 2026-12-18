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

Select a service to open its page: what was **Declared** for it, what is **Configured** (expected ports, Docker, proxy routes, Traefik routers) and what was **Observed** (sockets, scans, firewall result) side by side, with its findings and whether each is open or accepted.

Each row lists its evidence: the expected ports, the ports Docker publishes, proxy routes and Traefik routers that point at it, and the latest external scan of the Server's public addresses. **Sources** says which evidence is available: agents, proxy routes (from plugins that report exposure evidence), the mesh ranges, external scans, Cloudflare DNS, and Proxmox guests. WeManageIt reads no mesh peers, routes or access rules: no connected source reports them, so the mesh is known only by its ranges.

**Outbound** lists how each agent connects to Core (direct, over the mesh, or from a private address), and how each Proxmox guest can reach out: **Through an uplink** when one of its bridges has a physical port (an Ethernet port, or a Linux or Open vSwitch bond or VLAN on one) or masquerades (its settings name `MASQUERADE` or `SNAT`), **No way out** when none has, and **Unknown** when the node's network could not be read, a bridge has an address but no ports (the node may route it), or the guest is on a bridge the node does not show. SDN VNets count too: one in a simple zone reaches out when a subnet has SNAT on, a VLAN or QinQ VNet takes its zone bridge's way out, and VXLAN and EVPN VNets are Unknown.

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

When alerts are on, each open finding raises an alert of its own type, so each has its own silences, alert routes and incident rules: `network_path_private_exposed`, `network_path_public_not_proxied`, `network_path_public_no_route`, `network_path_docker_bypass`, `network_path_class_mismatch` and `network_path_no_outbound` (alerts raised before keep the older `network_path` type). A finding resolves only when it is no longer seen on a Server whose sockets were read in full this round (for **No outbound path**, when the Proxmox guests were read); otherwise it stays as it was, marked **Stale**, and an acceptance stays too.

**Accept** a finding with a reason (5 to 500 characters) to keep it listed without an alert. An acceptance lasts the days set under the settings (90 by default; the list shows until when), and the finding opens again when that time is up or when what it shows changes: its path, address, intent or configuration. **Reopen** it at any time. A resolved finding can be neither accepted nor reopened. Declaring intents and accepting findings need the Exposure Review right and write access to the Server, and are audited as `firewall.paths.intent`, `firewall.paths.intent.remove` and `firewall.paths.finding`; a finding reopened by a change is audited as `firewall.paths.finding.reopen`. Paths are worked out again in the background after each change, one evaluation at a time.

## Settings

Administrators set the **Mesh Ranges** (such as `100.64.0.0/10`), **More Private Ranges** that never count as public, whether open findings raise alerts, and how many days an acceptance lasts (1 to 730). Alerts are off until an administrator turns them on, so turning Network Paths on or upgrading does not raise one alert per guest at once. Changes are audited as `firewall.paths.settings`.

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
