# Container Create, Edit & Redeploy

Containers can be opened, created, edited and redeployed from their page and from the container list.

## A container's page

Opening a container opens its page (`#container/<environment>/<name>/<tab>`). Its tabs are **Overview** (**CPU & Memory**, **Runtime Identity**, **Risk & Recovery** and **Attached Resources**), **Logs** (for those who may read logs), **Terminal** (administrators), **Configuration** (for those who may inspect it), **Statistics**, **Networking** (**Ports and Networks**), **Storage** (**Mounts**) and **Observe** (the container's metrics, stored logs and traces with its and its Stack's deploys marked, each with **Open in Explore**; see [Inventory and Observe](OBSERVABILITY.md#inventory-and-observe)). The header shows the Server's connection now apart from the container's state and when that was read; while the Server cannot be reached the state is the last known one and the actions are off, each with the reason ([more](HOSTS.md#when-a-server-cannot-be-reached)). The actions below are on its page and in the container list: **Restart** (or **Start**) and **Logs** as buttons, the rest under the menu beside them (**More** on the page). What stops or removes the container (**Stop**, **Kill or Send a Signal**, **Remove**) is in red in a group of its own at the end of the menu, and its question names the container and the Server. While you scroll a container's page, a bar at the top keeps its name and Server in view.

## Using the module

The Containers list keeps its filter, sort, page and scroll position while you visit other pages, shows at once when you come back, and updates in place when the Server's containers change; see [Page cache](LIVE-UPDATES.md#page-cache). When the list is older than a minute, or Core could not read the Server, it says **As Of** with the time.

Administrators can create standalone containers from **Infrastructure → Containers → Create Container**. The editor supports image selection, optional image pull, optional startup, restart policy, TCP/UDP port bindings with IPv4/IPv6 host addresses, named volumes and Linux host bind paths with read-only access, one existing Docker network, environment variables, labels, and command arguments. Arguments use one argument per line without shell interpolation. Pulls from private registries use the credentials saved under [Registries](REGISTRIES.md).

**Review Container** ends the form with a review before anything is queued: the Server, image and registry (the credentials by name only), what is created or used (ports, volumes, host paths, network, the names of environment variables), and whether each prerequisite is met: the name and host ports are free, the image and network are there, and the Server's restrictions allow it. **Create Container** stays off while something is not met. Combinations no engine runs, such as published ports on the `none` network or the same host port twice, are refused on the form. **Back** keeps everything you entered. The review only reads from the Server.

Use **Edit / Redeploy** in a container's menu to load its current configuration. Change fields or submit the unchanged form to redeploy. The name is immutable during replacement. **Review Replacement** shows whether the container stops meanwhile and what is kept, and asks you to confirm the replacement. Both create and replacement return a persistent execution; leaving the browser does not cancel it.

The editor retains unmodified settings it does not expose, including entrypoint, user, healthcheck, resource limits, capabilities, and restart retry limits. Runtime hostname/IP/endpoint IDs are not copied. Existing network aliases and explicit IPAM configuration are retained. Existing anonymous volume names are pinned so an unchanged deployment reuses its data. Editing storage rows rewrites bind/volume options; review those changes. Removing a mount never deletes its Docker volume, but image-declared volumes may cause Docker to allocate a new anonymous volume on the replacement.

## Replacement and recovery

1. Capture an encrypted snapshot of the reviewed configuration and connection credentials. Compare its revision again when the worker starts (and after an optional image pull).
2. Create a stopped replacement under a unique `wmi-new-*` name before changing the original. A create failure leaves the original untouched; an ambiguous response requires inspecting the staging name.
3. Disable the original's restart policy, stop it when running, and rename it to `wmi-backup-*`.
4. Give the replacement the original name and start it if selected. Keep the original stopped with restart policy `no` so it cannot restart alongside the replacement after an engine restart.
5. On a handled failure/cancellation, attempt bounded recovery: stop/remove only the known replacement without deleting volumes, restore the original name and restart policy, and restart the original if it was running. Recovery errors and container IDs are written to execution output for manual follow-up.

A successful start response is not an application-health guarantee. Verify the application before manually removing the backup through the normal removal controls. Do not start both containers against shared writable data. The old writable container layer is retained only in the backup; it is not copied to the new container. Recovery cannot undo application writes to shared storage. A server crash does not run recovery automatically: the interrupted job fails without replay, and its output plus `wmi-new-*` / `wmi-backup-*` containers must be reviewed on the engine.

This replacement keeps a container's previous configuration, not its data. To back up a container whole (its volumes, bind mounts, configuration, Compose files and optionally its image) and restore it on the same or another server, use a container source in a backup policy and **Backups → Recovery** ([Containers and whole machines](BACKUP-POLICIES.md#containers-and-whole-machines)).

New creation that succeeds but fails to start leaves the created container available for inspection rather than deleting it. Inspect history and the engine before retrying ambiguous submissions.

## Concurrency, permissions and scope

- Administrator-only definition access, creation and replacement. Definition access is audited; job submissions and state transitions use the transactional job audit.
- One queued/running container deployment per normalized endpoint, conservatively across all containers on that endpoint. Existing direct lifecycle/removal actions return a conflict while one is queued/running. In-process locks also prevent immediate actions overlapping submission/execution. This follows the application's single-server-replica requirement.
- Locks do not coordinate external Docker clients, endpoint aliases for the same engine, or Compose jobs. Revision checks reduce stale edits; they are not engine-level transactions. Avoid concurrent external changes during deployment.
- Compose/Swarm-owned containers, auto-remove containers, paused/restarting/dead states, multiple networks, host/container networking, and configurations the guided form cannot represent are rejected for editing. Multiline field values, empty command arguments and label keys containing `=` require the original deployment definition. The form is made for Linux containers; mount paths of Windows containers are not supported, so use a Compose file for them.
- No automatic retries, backup pruning, rollback after process crashes or application-health monitoring is claimed.

## API

- `POST /api/environments/{id}/containers` → `202 Job` and `Location`.
- `GET /api/environments/{id}/containers/{container}/definition` → `{input, revision}`.
- `POST /api/environments/{id}/containers/{container}/replace` → `202 Job` and `Location`. Body is the complete edited input plus `revision` and `confirm: true`. Missing confirmation is 400; stale revision or overlapping deployment is 409.

Input fields: `name`, `image`, `restart`, `network`, `env` (array of `KEY=value`), `command` (argument array), `labels` (string map), `ports` (`host`, `container`, `protocol`, `bind`), `mounts` (`type: volume|bind`, `source`, `target`, `readOnly`), `start` and `pull` (booleans, default false). Existing clients that expected synchronous 201 creation must now poll the returned job.

Docker behavior is implemented against the [Engine API v1.47 reference](https://docs.docker.com/reference/api/engine/version/v1.47/), with the existing 1.41–1.47 version negotiation.

## Deployment acceptance (pending)

On a disposable Linux Docker engine:

- Create/pull/start a small public image with each supported configuration field. Check TCP/UDP binding, read-only mounts, command arguments and labels.
- Write a marker to a named volume, edit/redeploy the container, and verify the marker survives. Repeat with an existing anonymous volume.
- Verify the original remains stopped under its backup name and does not restart after restarting Docker. Verify new application health before deleting the backup.
- Trigger a replacement startup error and a cancellation, checking recovery of the original name, restart policy and running state. Review recovery messages when the engine is unavailable.
- Stop the WeManageIt server during a replacement, then inspect the failed/interrupted job and reconcile staging/backup containers manually.
- Repeat on a mutual-TLS remote engine. Record actual results before checking the original WMI acceptance items.

## Shared configuration

The editor and create/replace APIs accept `bindings` mapping environment keys to centrally managed value names. Bindings override literal environment entries. Only reference names appear in editor responses and labels; removing a binding removes its injected value. New jobs capture resolved values in encrypted snapshots. See [Shared configuration](SHARED-CONFIGURATION.md) for rotation, GitOps, build usage and runtime exposure boundaries. An existing container is acted on by what Core recorded when it created it, never by its label: `definition` lists under `unconfirmed` the variables only the label names, and a replacement with them confirms them. See [What uses a secret](SECRETS.md#what-uses-a-secret).

## Additional docker run options

**Additional docker run options** in the editor (`args` in the API) takes `docker run` options such as `--memory 512m --cpus 1.5 --cap-drop ALL --health-cmd 'curl -f http://localhost/'`. The editor splits them like a shell; the API takes an argument array. Core translates them into the Engine API's create configuration:

- Resources: `--cpus`, `--memory`/`-m`, `--memory-reservation`, `--memory-swap`, `--memory-swappiness`, `--kernel-memory`, `--shm-size`, `--cpu-shares`/`-c`, `--cpu-period`, `--cpu-quota`, `--cpuset-cpus`, `--cpuset-mems`, `--pids-limit`, `--blkio-weight`, `--oom-score-adj`, `--oom-kill-disable`, `--ulimit`.
- Process: `--user`/`-u`, `--workdir`/`-w`, `--entrypoint`, `--hostname`/`-h`, `--domainname`, `--init`, `--tty`/`-t`, `--interactive`/`-i`, `--stop-signal`, `--stop-timeout`.
- Health: `--health-cmd`, `--health-interval`, `--health-timeout`, `--health-start-period`, `--health-start-interval`, `--health-retries`, `--no-healthcheck`.
- Security and devices: `--read-only`, `--privileged`, `--cap-add`, `--cap-drop`, `--security-opt`, `--group-add`, `--device`, `--device-cgroup-rule`, `--gpus`, `--userns`, `--pid`, `--ipc`, `--uts`, `--cgroupns`, `--runtime`, `--sysctl`, `--tmpfs`.
- Networking and logging: `--dns`, `--dns-search`, `--dns-option`, `--add-host`, `--log-driver`, `--log-opt`.

Options with their own field (`-e`, `-p`, `-v`, `--mount`, `-l`, `--name`, `--network`, `--restart`) point to that field. Options that do not apply to managed containers (`--rm`, `-d`, `-a`, `--platform`) and unknown options are refused, so nothing is silently dropped. Values are validated: sizes, durations, IP addresses and absolute paths.

The options are kept on the container in the `io.wemanageit.run-args` label, so **Edit / Redeploy** shows them. A replacement re-applies changed options and resets the settings of removed ones to Docker's defaults. Settings the container got another way are kept.

## Deploying from a build

When saved [image builds](BUILDS.md) exist, the editor's **Image source** can be a build instead of an image reference (`build` in the API: the build's ID). Each create or redeploy uses the first image the build's last successful run produced, so redeploying picks up the newest build. A build that does not push keeps its image on its own server: deploying it elsewhere is refused until Push is turned on. The container keeps the link in the `io.wemanageit.build` label.

## Kill and signals

**Kill or Send a Signal** (operators and administrators, running containers) sends SIGKILL, which stops the container at once without a clean shutdown, or another signal to its main process, such as SIGHUP to reload configuration. The API is `POST …/containers/{id}/kill` with an optional `?signal=` name (SIGTERM, HUP) or number (1–64). Kills are recorded in Activity.

## Removing a container

**Remove** (administrators, in the menu) deletes a standalone container. It is off until **Allow administrators to remove containers** is turned on in Settings → People & Access → Container Access; until then administrators see Remove disabled, with a link to the switch, and the API answers 403. Operators and viewers do not see it.

- **Standalone only.** Containers of a Stack ("Managed by Stack blog; remove it from the Stack"), of a Compose project that is not a Stack yet, Swarm tasks and Kubernetes pods are refused, in the list and by the API (409 with the reason). Remove them where they are managed, or take the Compose project over as a Stack first (see [Containers from Komodo, Portainer or a hand-run Compose project](#containers-from-komodo-portainer-or-a-hand-run-compose-project)). Containers deployed only from Git keep the Git-only lock.
- **From another tool.** A container still labelled by Komodo, Portainer or Coolify is managed here like any other: it can be removed, and its confirmation shows one warning line that the other tool may still manage it and, while it runs, recreate it or undo changes made here.
- **The confirmation** shows the name, image, Server and state. A running container is removed with **Stop and Remove**, after its name is typed: it gets its stop signal, up to its stop timeout (at most 180 seconds) to exit, and is then stopped by force. **Also remove anonymous volumes** (off by default) removes the anonymous volumes with it; named volumes are always kept, and listed as kept. Bind-mounted data is never touched.
- **Several at once:** select standalone containers in the Containers list and choose **Remove Selected**. Running ones are skipped unless **Stop the running containers first** is chosen, which asks for their count to be typed. Each container gets its own result.
- Every removal and refusal is recorded in Activity as `container.remove`, with `force`, `volumes` and whether the container stopped by itself. The list and the container's page update when a container is removed; the page then shows **Removed** and a way back to the Server's containers.

The API is `GET …/containers/{id}/removal` (what removal would do) and `POST …/containers/{id}/remove` with `?force=true` for a running container and `?volumes=true` for anonymous volumes. Container lists carry `ManagedBy` (kind, name and reason) for containers that are not standalone, and `Origin` (tool, project and warning) for containers another tool's labels mark.

## Containers from Komodo, Portainer or a hand-run Compose project

The Containers list shows every container the Server's Docker engine reports, running or stopped, whatever started it: Stacks, Compose projects started by hand or by another tool, Swarm tasks, standalone containers and WeManageIt's own agent. Nothing is hidden. Each row shows the name with the image under it, the state with its status and creation date under it (sort by either from the column's header), and the published ports, one per line.

WeManageIt takes full control of what came from Komodo, Portainer or Coolify:

- **A container whose Stack was imported** belongs to that Stack, whatever labels the other tool left on it. Every Stack and container action works as for a native one.
- **A lone container** labelled by another tool is a standalone container here: start, stop, restart, edit and redeploy, duplicate, move and remove all work. Its removal confirmation warns that the other tool may still manage it.
- **A container of a Compose project that is not a Stack yet**, whether the project came from another tool or was started by hand with `docker compose` (mailcow in `/opt/mailcow-dockerized`, for example), offers **Take Over Project** under **More**. It opens the same dialog as **Take Over** on Compose Stacks › **Not Managed Yet**, which adopts the project as a Stack in place; see [Taking over a running project](STACKS.md#taking-over-a-running-project). After that every Stack action works on it.

Swarm tasks, Kubernetes pods and containers of a WeManageIt Stack stay managed through their owner.

## Duplicating a container

**Duplicate** (administrators) creates a new container from a copy of the original's full configuration, including settings the editor does not show, under a new name, as a `container.create` execution. Named volumes and bind mounts are shared with the original; anonymous volumes start empty. The copy is not part of the original's Compose project, gets its own hostname and network addresses, and publishes no host ports unless **Publish the same host ports** is chosen (they must then be free). Environment security restrictions apply to the copy.

## Statistics

A container's **Statistics** tab samples it while open, every refresh interval (at least 5 seconds): CPU (percent of one core), memory without reclaimable cache and its limit, network and disk I/O rates from successive samples, processes, and per-interface counters with errors and drops. A server's **Statistics** tab samples every running container at once, like `docker stats`, sortable by CPU, memory or name; a container whose sample fails says why. The API is `GET …/containers/{id}/stats` and `GET /api/environments/{id}/stats`; counters are cumulative, so compare two samples for rates.

## Running commands

**Run a command** on a running container (administrators) runs one command without a terminal, like `docker exec`. It runs as a `container.exec` execution, so the output streams into Executions and the CLI can follow it. With **Run with /bin/sh -c**, pipes, variables and quotes work; otherwise the command is split on spaces, or the API's `args` array runs as it is. A user and working directory are optional. A non-zero exit status fails the execution. Cancelling stops following the output; Docker cannot stop an exec, so the command may keep running. Commands follow the **Allow container terminals** switch in **Terminal Settings**. For interactive shells, use [Terminals](TERMINALS.md).

`POST /api/environments/{id}/containers/{container}/exec` with `{command, shell, args, user, workdir}` returns `202 Job`.

To move a standalone container to another server with its data, see [Moves](MOVES.md).

Logs and inspection are described in [Logs and inspection](LOGS.md).
