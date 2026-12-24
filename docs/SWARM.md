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

The desktop app has the same **Connect a Swarm** form, on the Docker Swarm page.

## Health

The Swarm's page opens on **Overview** and checks the Swarm then. Core also checks every Swarm once a minute.

| State | When |
|---|---|
| Healthy | Every configured manager answers, every node is ready (drained nodes may be down), managers are reachable and every replicated service runs its desired tasks. |
| Degraded | Any problem above: a manager server unreachable, a node down, a manager node unreachable, a service with fewer running tasks than desired, or a paused update. |
| Down | No manager server answers, the Swarm has no leader, or no more than half the managers are reachable (quorum lost). |

The metric strip shows nodes ready, managers reachable with quorum, services (and how many are below their desired task count) and running against desired tasks. **Manager Servers** lists each configured manager's connection and Raft role (leader or follower).

### Alerts

The **Swarm degraded or down** alert type (`swarm_health`) opens a warning when a Swarm is degraded and a critical alert when it is down, listing every problem. It is resolved when the Swarm is healthy again. Alerters select it like any other type; see [Alerts](ALERTS.md).

## Nodes

**Nodes** lists managers first, then workers: state with Docker's message, role (and the leader), manager reachability, availability, engine version, platform, CPUs, memory and node labels. The node WeManageIt connects through is marked.

Administrators **Manage** a node:

- **Availability:** active, pause (keeps its tasks, takes no new ones) or drain (moves its tasks elsewhere, before maintenance).
- **Role:** promote a worker or demote a manager. The manager WeManageIt is connected through cannot demote itself; demote it through another manager.
- **Labels:** the node labels placement constraints such as `node.labels.zone==a` use.
- **Remove:** for a node that has left the Swarm. A node that is still up needs removal by force; managers must be demoted first.

**Join Commands** (administrators) shows the `docker swarm join` commands for a new worker and a new manager. The join tokens are secrets: anyone holding one can add a node. Every read is audited.

## Services

**Services** lists every service with its task state (running against desired, or "Update paused", "Updating", "Scaled to zero"), mode, image, published ports, the stack it belongs to and when it last changed. A filter searches names, images and stacks.

A service's page shows a metric strip (tasks running, image and whether it is pinned by digest, placement, the update in progress), and tabs:

- **Overview:** what it runs (image, command, working directory, user, environment, ports, networks, mounts, configs and secrets), placement and resources, and its restart, update and rollback policies. Environment values are masked for people who are not administrators.
- **Tasks:** current tasks with their node, state, Docker's message or error and exit code, then the task history.
- **Logs:** `docker service logs` across all tasks, each line prefixed with its task (`web.2@worker-1`), with the same tail, time range, stream, search (text or regular expression, case, inverted) and download as container logs. Reading logs follows the logs role in Settings. Services whose log driver Docker cannot read back say so.
- **Definition:** Docker's raw service object.

### Creating and changing services

Administrators create services with **Create Service** and change them with **Edit**. The editor's sections:

| Section | Settings |
|---|---|
| General | Name, image, mode (replicated, global, replicated job, global job) and replicas or completions. The mode cannot change after creation. |
| Command and Environment | Entrypoint, arguments (quoted words stay together), working directory, user, environment values. |
| Ports and Networks | Published ports with protocol and mode (the routing mesh on every node, or only the task's node), and overlay networks with aliases. |
| Storage | Volumes, cluster volumes, host paths and tmpfs, read-only or not. |
| Placement | Constraints (`node.role==worker`, `node.labels.zone!=b`, all must match), spread preferences over a node attribute, and tasks per node. |
| Resources | CPU and memory limits and reservations, and a process limit. Reservations cannot exceed limits. |
| Restart and Rollout | Restart condition, delay and attempts; update and rollback parallelism, order (stop-first or start-first), delay and failure action (pause, continue, or roll back for updates). |
| Labels | Service labels and labels on every task's container. |

Changing a service keeps everything the editor does not show (health checks, DNS, extra hosts, log drivers and others), and environment values left masked keep their current value. The change is made at the version that was read, so a service changed in the meantime is refused (409) instead of overwritten. Docker rolls the change out with the update policy. Registry credentials that apply to the manager server are sent with the image, so private images pull on every node.

The security restrictions of every manager server apply to services, the strictest winning, since tasks can run on any node: bind mounts, the host network, added capabilities and sysctls, and unconfined seccomp or AppArmor profiles can be refused.

[Deploy Policies](DEPLOY-POLICIES.md#on-clusters) and blocking [readiness rules](READINESS.md) are checked before a service is created, changed or rolled back; a refusal names the rule. Warnings are shown with the result. Services that already run and break a policy are under [Violations](DEPLOY-POLICIES.md#violations).

### Operating services

Operators and administrators:

- **Scale** a replicated service to 0–1000 replicas. Global services and jobs cannot be scaled.
- **Restart** replaces every task with the same definition (`docker service update --force`), following the update policy, to pick up a moved image tag or changed configs.
- **Roll Back** returns to the definition before the last update, following the rollback policy.

Administrators **Remove** a service; its volumes, configs, secrets and networks stay.

### Deploying a container as a service

**Services → From a Container** (administrators) turns a container on a Docker server into a Swarm service. Choose the server, the container, a name, replicas and the overlay networks to join (a container's local bridge network cannot be joined by a service). **Check What Carries Over** previews the conversion:

- Carried over: image, command, environment, container labels (not Compose's), published ports (through the routing mesh), volumes and host paths, the restart policy, and from additional docker run options the memory and memory reservation, CPUs, process limit, working directory, user and entrypoint.
- Listed instead of dropped silently: ports bound to one address only, host paths (which must exist on every node), docker run options with no service equivalent (such as `--privileged` or `--cap-add`), images from saved builds, and shared values (written in as their current values).

The container itself is left as it is. The API also takes a container definition as the container editor saves it.

## Stacks

**Stacks** lists the Swarm's stacks, found by Docker's `com.docker.stack.namespace` label on services, networks, configs and secrets, so stacks deployed with `docker stack deploy` elsewhere appear too. Each shows its tasks, services, networks, configs and secrets, and, for stacks deployed from WeManageIt, who deployed them last and when.

A stack's page has tabs for its **Services** (each opens its service page), **Tasks**, **Networks, Configs and Secrets** and, for administrators, the **Definition**: the Compose file and deployment settings last deployed from here. **Last Deployment** opens that execution's output.

### Deploying a stack

**Deploy a Stack** (administrators) runs `docker stack deploy` as an execution:

- **Compose file:** Compose format 3 with `deploy` keys, up to 256 KiB. `build` is ignored by Swarm.
- **Variables:** `NAME=value` lines interpolated as `${NAME}`. They are stored encrypted with the definition; when redeploying, masked values keep the saved ones.
- **Resolve images:** always (the default), only when the tag changed, or never.
- **Remove services left out** adds `--prune`.

The deployment goes through the first reachable manager server: directly over its local socket or Docker over TLS, and for agent-managed servers through a loopback proxy that only answers under a random path, so other local processes cannot use it. Registry credentials that apply to the manager server are passed with `--with-registry-auth`, so every node can pull private images. The security restrictions of every manager server are checked against the Compose file before the deployment is queued and again when it runs. **Edit and Redeploy** reopens the saved definition.

[Deploy Policies](DEPLOY-POLICIES.md#on-clusters) and blocking [readiness rules](READINESS.md) are checked when the deployment runs, before Docker is asked. When a rule needs an approval, the execution stops; redeploy the same definition once it is approved.

**Remove** deletes the stack's services, then its networks, configs and secrets, as `docker stack rm` does, and forgets the saved definition. Volumes stay. Docker can refuse to remove a network while tasks are still stopping; the page lists what was refused, and removing again finishes the job.

## Configs and secrets

**Configs** and **Secrets** list the Swarm's configs and secrets with the services that use them, their labels, template driver, stack and age. Versions of one config or secret (`name`, `name.v2`, `name.v3`…) are listed together, newest first, with older versions marked. Secret content is never shown, here or by Docker.

Administrators:

- **Create** a config or secret with its content (up to 500 KiB) and labels. **Render as a Go template** sets the `golang` template driver, so each task gets the file rendered with values such as `{{ .Service.Name }}`, `{{ .Node.Hostname }}` or `{{ env "PORT" }}`. A secret can instead be kept in an external secret store, by naming its driver plugin and options.
- **Change labels**, the only thing a Swarm lets change. The stack and rotation labels are kept.
- **Rotate** with new content. Configs and secrets cannot change, so rotation creates the next version (`name.v2`, then `name.v3`, labelled with the name they share and kept in their stack) and moves every service that uses the old version onto it, keeping each file's path, owner and mode. Each service rolls out with its update policy. The old version is kept for rolling back unless **Remove once every service has moved** is chosen; it is kept anyway if Docker refused to update a service, and the result names each one. Secrets kept by an external driver are rotated in their store.
- **Remove** one no service uses; Docker refuses while one does.

Services attach them in the editor's **Configs and Secrets** section: by name, with the file's path in the container (configs default to `/name`, secrets to `/run/secrets/name`), mode (octal, `0444` by default) and owner.

## Networks

**Networks** lists the Swarm-scoped networks: the ingress network that carries the routing mesh first, then overlay networks, with their subnets, settings (attachable, internal, encrypted), stack and the services attached. Services that publish ports through the routing mesh count as using ingress.

Administrators **Create Overlay Network** with a name, an optional subnet and gateway, and:

- **Attachable:** standalone containers can join, not only services.
- **Internal:** no traffic to or from outside the network.
- **Encrypted:** traffic between nodes is encrypted with IPsec.

They **Remove** networks no service uses. The ingress network is not removed from here, and the manager's local networks (bridge and others) are managed on their server's **Networks** page.

## Volumes

**Volumes** has two parts:

- **Cluster Volumes:** CSI volumes the Swarm schedules with its tasks (Docker 23 or later on the manager). Each shows its plugin and group, availability, access (one node or many; one task, read-only by many, one writer with many readers, or read-write by many), size, the nodes it is published to and the services that mount it. Administrators create them (plugin, group, access, size range, driver options and labels), set their availability (active, pause: no new tasks, drain: tasks moved off) and remove them; a volume that is not drained is only removed by force.
- **Local Volumes in Services:** named volumes services mount. Each node running a task has its own copy, managed on that server's **Volumes** page.

Services mount cluster volumes with the **Cluster volume** mount type in the editor's **Storage** section.

## Tasks

**Tasks** shows every task in the Swarm, by default those not being shut down, with counts of running, failed or rejected, completed and shut-down tasks, and a filter by state. The metric strip on **Overview** sums running against desired tasks across services.

## Access

Viewers and operators read Swarms, health, nodes, services and tasks; operators also read service logs and scale, restart and roll back services. Connecting, changing and disconnecting Swarms, managing nodes, reading join tokens, creating, changing and removing services, deploying and removing stacks, and managing configs, secrets, overlay networks and cluster volumes need an administrator. Docker Swarms are their own resource kind for permissions, with the `logs` and `inspect` specific permissions, and the **Infrastructure administration** right covers them. Every change is recorded in **Activity**.

## API

Routes are under `/api/swarms`. See the [OpenAPI contract](openapi.json).

- `GET /api/swarms`, `GET /api/swarms/{id}`; `POST /api/swarms` and `PUT /api/swarms/{id}` with `name`, `description`, `managers` (server IDs, in order) and, on change, `version`; `DELETE /api/swarms/{id}`.
- `GET /api/swarms/{id}/health` checks the Swarm now and records the result.
- `GET /api/swarms/{id}/join` (administrators).
- `GET /api/swarms/{id}/nodes`, `GET /api/swarms/{id}/nodes/{node}` (Docker's inspection), `PUT /api/swarms/{id}/nodes/{node}` with `availability`, `role` and `labels`, `DELETE /api/swarms/{id}/nodes/{node}` (`?force=1` for a node that is still up).
- `GET /api/swarms/{id}/services` (`?stack=` for one stack), `POST /api/swarms/{id}/services`, `GET`, `PUT` and `DELETE /api/swarms/{id}/services/{service}`, `GET …/inspect` and `GET …/logs` (container log options), `POST …/scale` with `replicas`, `POST …/restart` and `POST …/rollback`.
- `GET /api/swarms/{id}/tasks` (`?service=`, `?state=`, `state=current`).
- `POST /api/swarms/{id}/services/from-container` with `environmentId` and `container` (or `deployment`), `name`, `replicas`, `networks` and `preview`.
- `GET` and `POST /api/swarms/{id}/configs` (or `secrets`) with `name`, `data`, `labels`, `templating` and, for secrets, `driver` and `driverOptions`; `GET`, `PUT` (labels) and `DELETE …/{object}`; `POST …/{object}/rotate` with `data`, `labels` and `removeOld`.
- `GET` and `POST /api/swarms/{id}/networks` with `name`, `driver`, `attachable`, `internal`, `encrypted`, `subnets` (`subnet`, `gateway`), `labels` and `options`; `GET` and `DELETE …/networks/{network}`.
- `GET` and `POST /api/swarms/{id}/volumes` with `name`, `driver`, `group`, `scope`, `sharing`, `availability`, `requiredBytes`, `limitBytes`, `options` and `labels`; `PUT …/volumes/{volume}` with `availability`; `DELETE …/volumes/{volume}` (`?force=1`).
- `GET /api/swarms/{id}/stacks`, `POST /api/swarms/{id}/stacks` with `name`, `compose`, `variables`, `prune` and `resolveImage` (202 with the execution), `GET` and `DELETE /api/swarms/{id}/stacks/{stack}`.

## Testing

`TestSwarmConnectionsHealthAndNodes` runs Core against fake manager engines sharing one Swarm: connection checks (workers, a manager of another Swarm, duplicates), failover to the second manager, degraded, quorum-loss and no-manager health with the alert levels and their resolution, node changes and removal, and audited join tokens. `TestSwarmServicesAndTasks` checks validation, the service spec Docker receives (placement, resources, policies, ports, networks), masking, edits that keep unknown settings and masked values, stale versions, scaling, restarts, rollbacks, task counts, searched logs named after their tasks, and manager restrictions. `TestSwarmStacksAndDeployments` runs stack deployments with a stand-in docker CLI (arguments, TLS environment, variables, masked redeploys, failures), reads stacks by their labels, removes them in order with refusals reported, and converts a server's container and a saved definition into services. `TestEngineProxy` and `TestConvertContainer` cover the agent proxy and the conversion. `TestSwarmConfigsAndSecrets` checks template drivers, external secret drivers, files attached to services, secret data never returned, label changes that keep the stack label, removal while in use, and rotations that move services onto `name.v2` and `name.v3`, removing or keeping the old version. `TestSwarmNetworksAndVolumes` checks overlay network creation (encryption, subnets), the services attached (ingress through published ports), refusals for ingress, local networks and networks in use, and cluster volumes with access modes, capacity, publish status, availability and removal, beside local volumes services mount.
