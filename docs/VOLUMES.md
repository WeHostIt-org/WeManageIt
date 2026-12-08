# Docker volumes

**Infrastructure → Volumes** (and the **Storage** tab of a Server's page) shows every Docker volume on an environment and manages them. It works on the local socket, Docker over TLS and agent-managed servers.

## What you can do

| Action | Who | Notes |
|---|---|---|
| View volumes | Everyone | Name, with its driver, scope and mountpoint under it, and the containers that mount each volume (running or stopped): their count, with their names under it. Anonymous volumes, which Docker names itself, are marked and listed last. **Measure Sizes** asks Docker for disk usage, which can be slow on large hosts. |
| Inspect | Everyone | **Details** shows the full name, driver, mountpoint, creation time, driver options, labels, and each container with its mount path, read-only flag and state. `GET …/volumes/{volume}` returns Docker's raw inspection. |
| Create | Administrators | Name, driver (`local` by default; plugin drivers must be installed on the engine host), driver options and labels. With the `local` driver, options mount NFS or CIFS shares, for example `type=nfs`, `o=addr=10.0.0.5,rw` and `device=:/exports/data`. An existing name is refused rather than reused. |
| Attach to a container | Administrators | **Attach and Replace**: choose a container, a path inside it and read-only if needed. Docker cannot add a mount to an existing container, so this queues the same replacement the container editor uses: the container is recreated with all its settings plus the new mount, and restarted if it was running. Follow it in **Executions**. Containers managed by a Git deployment are refused, as in the editor. |
| Browse files | Administrators, with host management | When [host management](HOSTS.md#host-management-filesystem-pci-devices-disks) is enabled for the environment, **Details → Browse Files on the Host** lists a `local` volume's data, read-only, without leaving its mountpoint. |
| Remove | Administrators | Refused while any container uses the volume, even a stopped one; remove those containers first. The data is deleted. |
| Remove unused | Administrators | **Remove Unused** offers **Remove Anonymous**, which removes anonymous volumes no container uses, and **Remove All Unused**, which also removes named ones (Docker API 1.42 and later). |

Every change is recorded in **Activity** (`volume.create`, `volume.remove`, `volume.prune`, `volume.attach`). Viewers and operators can only look; they cannot create, attach, remove or prune volumes, or browse their files.

To detach a volume or change a mount, edit the container. The editor already lists its bind and volume mounts.

## API

Routes are under `/api/environments/{id}/volumes`. Listing and inspecting are open to everyone; the rest need an administrator.

- `GET /api/environments/{id}/volumes`, with `?sizes=true` to measure disk usage (`size` is -1 when not measured), and `GET /api/environments/{id}/volumes/{volume}`.
- `POST /api/environments/{id}/volumes` with `name`, `driver`, `options` and `labels`. It returns 201 with the volume, or 409 when the name exists.
- `DELETE /api/environments/{id}/volumes/{volume}`. It returns 409 while a container uses the volume.
- `POST /api/environments/{id}/volumes/prune` with an optional `{"all": true}`. It returns the removed names and `spaceReclaimed` in bytes.
- `POST /api/environments/{id}/volumes/{volume}/attach` with `container`, `target` and `readOnly`. It returns 202 with the replacement job. It returns 409 when the target is taken, the container already mounts the volume or a Git deployment manages it.

Host files are read through the existing `GET /api/environments/{id}/host/files?path=…`. See the [OpenAPI contract](openapi.json).

## Not included

- Changing a volume after creation. Docker cannot change one in place.
- Copying or uploading volume data. To back up volumes, use a container source in a [backup policy](BACKUP-POLICIES.md#containers-and-whole-machines); to take them to another server, [move](MOVES.md) their container or Stack.
- Restricting bind mounts for non-administrators (WMI-0413). Only administrators can create or edit containers today.
- Kubernetes persistent volumes. Swarm cluster volumes are on the Swarm's page: see [Docker Swarm](SWARM.md#volumes).

## Verification

- `internal/server` `TestVolumeManagement` uses a TLS engine that keeps volumes in memory. It covers:
  - listing with users, anonymous volumes and measured sizes;
  - validation, and creation with NFS options and labels exactly as Docker received them;
  - refusing a duplicate, and inspection;
  - attaching: validation, a missing volume or container, a taken target and an already-mounted volume, then a queued replacement that keeps the existing mounts and environment and adds the new one;
  - removal refused while in use;
  - pruning anonymous, then all unused volumes;
  - access for viewers and audits.
- `web/tests/volumes.mjs` (`npm run test:volumes`) covers:
  - listing and sizes;
  - creating with option validation;
  - details, and browsing host files within the mountpoint (host management is answered in the browser, because it needs an agent);
  - attaching with a refused target, then a queued replacement;
  - a refused removal, removal and both prunes;
  - viewer limits and the 390px layout.

Live acceptance (`VOL-LIVE`) still requires real engines and agents, NFS and plugin drivers, replacements of running containers, and host browsing through a real agent.
