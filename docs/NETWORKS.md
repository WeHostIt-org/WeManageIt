# Docker networks

**Infrastructure → Networks** (and the **Networking** tab of a Server's page) shows every Docker network on an environment and manages them. It works on the local socket, Docker over TLS and agent-managed servers.

## What you can do

| Action | Who | Notes |
|---|---|---|
| View networks | Everyone | Driver, with its scope, flags (internal, attachable, IPv6) and subnets under it, and the attached containers with their addresses. Docker's `bridge`, `host` and `none` are marked predefined. |
| Inspect | Everyone | **Details** shows subnets with gateways and IP ranges, driver options, labels and attached containers. `GET …/networks/{network}` returns Docker's raw inspection. |
| Create | Administrators | **Create Network**: name and driver: `bridge` by default; `macvlan`, `ipvlan` and plugin drivers where the engine supports them; `overlay` needs Swarm. Optional subnet, gateway and IP range (checked to fit together), internal, attachable and IPv6 flags, driver options (such as `parent=eth0` for macvlan or `com.docker.network.bridge.name`) and labels. |
| Connect a container | Administrators | Choose a container, optional aliases (other names it answers to on the network) and a fixed IPv4 address inside the subnet. |
| Disconnect | Administrators | From **Details**. Disconnecting is forced, so it also works for containers that are not running cleanly. |
| Remove | Administrators | Refused while containers are attached; disconnect them first. Predefined networks cannot be removed. |
| Remove unused | Administrators | **Remove Unused** asks first, naming the Server, then runs Docker's network prune: removes every network no container uses. |

Every change is recorded in **Activity**. The container editor keeps attaching a container to one network when it is created or replaced; use **Connect** to add more.

## API

Routes are under `/api/environments/{id}/networks`. Listing and inspecting are open to everyone; the rest need an administrator.

- `GET /api/environments/{id}/networks` and `GET /api/environments/{id}/networks/{network}` (by ID or name).
- `POST /api/environments/{id}/networks` with `name`, `driver`, `internal`, `attachable`, `ipv6`, `subnets` (`subnet`, `gateway`, `ipRange`), `options` and `labels`. Returns 201 with the new ID and Docker's warning, if any.
- `DELETE /api/environments/{id}/networks/{network}` returns 409 while containers are attached.
- `POST /api/environments/{id}/networks/prune`.
- `POST /api/environments/{id}/networks/{network}/connect` with `container`, `aliases`, `ipv4` and `ipv6`, or `…/disconnect` with `container` and `force`.

Docker's own errors (an unknown container, a duplicate name, an address outside the subnet) are returned with their status. See the [OpenAPI contract](openapi.json).

## Not included

- Overlay networks, which belong to a Swarm: see [Docker Swarm](SWARM.md#networks).
- Kubernetes networking.
- Changing a network after creation. Docker cannot change one in place, so remove it and create it again.

## Verification

- `internal/server` `TestNetworkManagement` uses a TLS engine that keeps networks in memory. It covers:
  - the predefined networks;
  - validation (names, CIDRs, gateways and ranges outside the subnet, drivers, options);
  - creation exactly as Docker received it, and duplicates;
  - inspection, and connecting with an alias and address, then disconnecting;
  - unknown containers and actions, removal refused while attached, and predefined networks;
  - pruning, access for viewers, and audits.
- `web/tests/networks.mjs` (`npm run test:networks`) covers:
  - creating with validation, options and labels, and connecting with an alias and address;
  - a refused removal, details, disconnecting, removal and pruning;
  - viewer limits and the 390px layout.

Live acceptance (`NET-LIVE`) still requires real engines and agents, macvlan and ipvlan with real interfaces, and IPv6 networks.
