# Moving workloads between servers

**Move** takes a Compose stack, a Git deployment or a standalone container from one Docker environment to another, with its configuration and data, and starts it there. Choose the destination; WeManageIt does the rest.

Where to find it:

- **Compose Stacks** → open a stack → **Configuration** → **Move**
- **Git Repositories** → a repository that deploys to an environment → **Move**
- **Containers** → **Move to another Server** in a standalone container's actions (containers of a Compose project move with their stack)

The API is `POST /api/moves/plan` (check) and `POST /api/moves` (move); both are for administrators.

## Before the move: the plan

Choosing a destination shows what will happen, checked against both servers:

- the containers that move and their state
- the data that is copied: each named volume, anonymous volume and directory bind mount, and anything that is not copied, with the reason
- the networks: created by the stack's Compose file, created on the destination as on the source (external networks and those of standalone containers), or already there
- the published ports
- warnings, and blockers that stop the move until they are resolved

Blockers include:

- the destination already has the Compose project, a container with the same name, or a volume with the same name as one being moved
- a port the workload publishes is used by a running container on the destination
- the workload is locked to Git automation
- a container that shares another container's network, or removes itself when it stops
- a host-file stack moving to a server that cannot read host files

## What a move does

Expect downtime from the moment the source stops until the destination starts. It lasts as long as copying the data takes.

1. **Stop** the containers on the source.
2. **Networks and volumes:** create the external networks it uses on the destination, with the same driver, subnets and options. Named volumes are created there with the same driver, options and labels; Compose-managed volumes are left to Compose.
3. **Create without starting:** stacks and Git deployments run `docker compose up --no-start` on the destination, pulling images as a deploy would. A standalone container is recreated from its full configuration: environment, command, entrypoint, labels, ports, mounts, restart policy, limits, capabilities, devices, health check, logging and network aliases, with its image pulled using matching registry credentials.
4. **Copy the data** of every volume (named and anonymous) and every directory bind mount from each source container into its counterpart, through Docker's archive API, keeping file owners and permissions. Data streams through Core. For agent-managed destinations it is staged in Core's temporary directory and downloaded by the agent, so Core needs free space for the largest volume.
5. **Start** it on the destination and wait until every container that ran on the source runs there, and is healthy where it has a health check (three minutes).
6. **Switch:**
   - the saved stack or Git deployment now targets the destination and keeps its ID, so Procedures, schedules, Alerter rules and resource details still apply
   - image update policies move with it
   - Alerter rules naming a moved container are updated
7. **Retire the source:**
   - with *Remove the containers* (the default), the source's containers and the stack's Compose networks are removed
   - otherwise the containers are kept stopped, with restarts turned off
   - **Volumes on the source are always kept** as a copy; delete them under Volumes once the destination works as expected

If anything fails before the move completes (creation, copying, starting or the health check), it rolls back:

- what was created on the destination is removed
- the saved stack points at the source again
- the source's containers that were running are started again

The execution's output lists every step.

## What is not copied

- **Volumes on shared storage** (NFS or CIFS through the local driver) and volumes of plugin drivers: the destination mounts the same storage, so the driver must be available there.
- **System bind mounts**, such as the Docker socket, `/etc`, `/run`, `/dev`, `/proc` and `/var/log`. The destination's own are used.
- **Single-file bind mounts**: copy the file to the same path on the destination before moving.
- **Host-file stacks' Compose files**: copy them to the same paths on the destination first.
- **Images built on the source** that are in no registry: they must already be on the destination, or the stack builds them there.

## Requirements and limits

- Moves into an agent-managed server need its agent at this version (it receives data as a downloaded archive).
- Registries limited to the source environment are flagged; add the destination so pulls work.
- Large volumes take as long as they take to copy. Raise **Execution timeout (minutes)** under **Executions → Queue Settings** for very large moves, and plan the downtime.
- Fixed IP addresses and host devices must be available on the destination.
- Only one move or deployment of a workload runs at a time; moves share the stack's or engine's execution lock.

## Verification

Go tests move workloads between two in-memory Docker engines over TLS that read and write real tar archives:

- **A Compose stack** with a Compose volume, an anonymous volume, an NFS volume, a directory bind mount, the Docker socket, a Compose network and an external network:
  - blocked by a port conflict on the destination, then moved
  - data copied with owners kept, nothing copied for the NFS volume and the socket, the external network created
  - source containers removed and its volumes kept, the stack and its update policy switched
- **A standalone container** with a labelled volume, a custom network and memory limits: recreated with its configuration and pulled image, data copied, the source kept stopped without restarts, its policy switched.
- **A failed start**: the destination container and volume are removed and the source restarted.

An agent test uploads an archive larger than the usual 2 MiB task body through the artifact channel. Browser checks cover the Move dialog's plan, blockers and options. Live moves on real hosts and agents are tracked by MOVE-LIVE.
