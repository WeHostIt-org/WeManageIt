# Network Paths

**Network Paths**, a tab of the [Firewall](FIREWALL.md) page, shows how each service on your Servers is reached, next to what you meant, and raises a finding where the two differ. It reads what WeManageIt already collects; it changes nothing on a Server.

## What it shows

For each listening socket an agent reports, on Servers you may read:

| Path | Meaning |
| --- | --- |
| Proxy, public | Reached through a proxy route without a sign-in, or the proxy's own ports 80 and 443 |
| Proxy with sign-in | Reached through a proxy route that asks for authentication (the level the route reports) |
| Mesh | Bound to an address in a mesh range you set |
| Direct | Bound to all addresses, or to a public one, on a Server with a public address of its own |
| Local only | Bound to the loopback address |
| Internal | Anything else, such as a private address |

Each row lists its evidence: the expected ports, the ports Docker publishes, proxy routes and Traefik routers that point at it, and the latest external scan of the Server's public addresses. **Sources** says which evidence is available: agents, proxy routes (from plugins that report exposure evidence), the mesh ranges, external scans, Cloudflare DNS, and Proxmox guests. WeManageIt reads no mesh peers, routes or access rules: no connected source reports them, so the mesh is known only by its ranges.

**Outbound** lists how each agent connects to Core (direct, over the mesh, or from a private address), and how each Proxmox guest can reach out: **Through an uplink** when one of its bridges has a physical port, **No way out** when none has, and **Unknown** when the node's network could not be read.

## Intents and findings

Declare what a service is meant to be with **Declare Intent**, for the service, for every service on the Server, or (administrators) for every Server with a tag. A service's own intent comes first, then the Server's, then the first of its tags by name.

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
| Docker bypass | Docker publishes the port on all addresses of a Server with a public address, not behind the proxy (Docker's rules come before the host firewall's) |
| Differs from intent | Declared mesh or internal, and reached another way |
| No outbound path | A Proxmox guest with no bridge that has a physical port; declare the guest's Server internal if that is meant |

Each open finding raises a **Network path** alert (`network_path`) unless alerts are off under the settings; it resolves when the finding is no longer seen. **Accept** a finding with a reason (5 to 500 characters) to keep it listed without an alert; **Reopen** it later. Declaring intents and accepting findings need the Exposure Review right and write access to the Server, and are audited as `firewall.paths.intent`, `firewall.paths.intent.remove` and `firewall.paths.finding`.

## Settings

Administrators set the **Mesh Ranges** (such as `100.64.0.0/10`), **More Private Ranges** that never count as public, and whether open findings raise alerts. Changes are audited as `firewall.paths.settings`.

## Export

**Export CSV** and **Export JSON** download the paths you may see. Cells that start like a formula are quoted. Exports are audited as `firewall.paths.export`.

## Who sees what

Everyone who sees the Firewall sees the paths of Servers they may read. Proxmox guests and findings not linked to a Server are shown to administrators only.

## API

| Method | Path | What |
| --- | --- | --- |
| GET | `/api/firewall/paths` | The view; `format=csv` or `format=json` downloads it |
| GET, PUT | `/api/firewall/paths/settings` | Settings (administrators) |
| POST | `/api/firewall/paths/intents` | Declare an intent |
| DELETE | `/api/firewall/paths/intents/{id}` | Remove an intent |
| POST | `/api/firewall/paths/findings/{id}` | Accept or reopen a finding |
