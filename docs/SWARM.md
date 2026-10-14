# Docker Swarm

**Infrastructure → Docker Swarm** manages Docker Swarms. A Swarm is reached through its manager nodes, each added first as an ordinary Docker server (local socket, Docker over TLS or an agent). WeManageIt reads and changes the Swarm through Docker's Swarm API on one of those managers.

## Connecting a Swarm

Administrators choose **Connect a Swarm**, name it and pick one or more manager servers (up to seven), in the order WeManageIt should try them.

- Every manager that answers must be an active manager of the same Swarm. Workers, servers outside a Swarm, locked managers, Podman engines and Kubernetes clusters are refused with the reason.
- At least one manager must answer, so the Swarm's ID can be recorded. Managers that do not answer are accepted and listed as warnings; they are tried whenever the others are down.
- A Swarm is connected once. Several Swarms can be connected side by side.
- Changing the managers later keeps the recorded Swarm ID: managers that now belong to another Swarm are refused (connect that one as a new Swarm instead).
- **Disconnect** forgets the Swarm in WeManageIt and resolves its alert. Nothing changes on the Swarm or its servers.

Every request uses the first manager in the list that answers, is still a manager and still belongs to the recorded Swarm. When none does, the request fails with each manager's reason. The page header says which manager answered.

## Health

The Swarm's page opens on **Overview** and checks the Swarm then. Core also checks every Swarm once a minute.

| State | When |
|---|---|
| Healthy | Every configured manager answers, every node is ready (drained nodes may be down), managers are reachable and every replicated service runs its desired tasks. |
| Degraded | Any problem above: a manager server unreachable, a node down, a manager node unreachable, a service with fewer running tasks than desired, or a paused update. |
| Down | No manager server answers, the Swarm has no leader, or no more than half the managers are reachable (quorum lost). |

The metric strip shows nodes ready, managers reachable with quorum, services (and how many are below their desired task count) and running against desired tasks. **Manager servers** lists each configured manager's connection and Raft role (leader or follower).

### Alerts

The **Swarm degraded or down** alert type (`swarm_health`) opens a warning when a Swarm is degraded and a critical alert when it is down, listing every problem. It is resolved when the Swarm is healthy again. Alerters select it like any other type; see [Alerts](ALERTS.md).

## Nodes

**Nodes** lists managers first, then workers: state with Docker's message, role (and the leader), manager reachability, availability, engine version, platform, CPUs, memory and node labels. The node WeManageIt connects through is marked.

Administrators **Manage** a node:

- **Availability:** active, pause (keeps its tasks, takes no new ones) or drain (moves its tasks elsewhere, before maintenance).
- **Role:** promote a worker or demote a manager. The manager WeManageIt is connected through cannot demote itself; demote it through another manager.
- **Labels:** the node labels placement constraints such as `node.labels.zone==a` use.
- **Remove:** for a node that has left the Swarm. A node that is still up needs removal by force; managers must be demoted first.

**Join commands** (administrators) shows the `docker swarm join` commands for a new worker and a new manager. The join tokens are secrets: anyone holding one can add a node. Every read is audited.

## Access

Viewers and operators read Swarms, health and nodes. Connecting, changing and disconnecting Swarms, managing nodes and reading join tokens need an administrator. Docker Swarms are their own resource kind for permissions, with the `logs` and `inspect` specific permissions, and the **Infrastructure administration** right covers them. Every change is recorded in **Activity**.

## API

Routes are under `/api/swarms`. See the [OpenAPI contract](openapi.json).

- `GET /api/swarms`, `GET /api/swarms/{id}`; `POST /api/swarms` and `PUT /api/swarms/{id}` with `name`, `description`, `managers` (server IDs, in order) and, on change, `version`; `DELETE /api/swarms/{id}`.
- `GET /api/swarms/{id}/health` checks the Swarm now and records the result.
- `GET /api/swarms/{id}/join` (administrators).
- `GET /api/swarms/{id}/nodes`, `GET /api/swarms/{id}/nodes/{node}` (Docker's inspection), `PUT /api/swarms/{id}/nodes/{node}` with `availability`, `role` and `labels`, `DELETE /api/swarms/{id}/nodes/{node}` (`?force=1` for a node that is still up).

## Testing

`TestSwarmConnectionsHealthAndNodes` runs Core against fake manager engines sharing one Swarm: connection checks (workers, a manager of another Swarm, duplicates), failover to the second manager, degraded, quorum-loss and no-manager health with the alert levels and their resolution, node changes and removal, and audited join tokens. Live acceptance against real Swarms is tracked by `SWARM-LIVE` in the [feature checklist](FEATURE-CHECKLIST.md#live-acceptance).
