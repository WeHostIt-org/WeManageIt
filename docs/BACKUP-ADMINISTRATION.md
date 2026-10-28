# Backup administration

How to deploy WeManageIt for backups and run them day to day, with a native binary and systemd, with Docker Compose, or on Kubernetes with Helm. Every operation is available three ways: the web UI, the HTTP API ([OpenAPI contract](openapi.json)), and the `wmi` command-line client, which calls the same API. WeManageIt's agents talk to Core over their own signed protocol; there is no separate backup server protocol to deploy or keep compatible.

Background: [Backup policies](BACKUP-POLICIES.md) explains repositories, policies, restores and checks; [Disaster recovery](DISASTER-RECOVERY.md) rebuilds Core and servers after a loss.

## Deploying

### Binary and systemd

**Core**: run the server binary with `DATABASE_URL`, `DATA_DIR` (keeps `master.key`), `WEB_DIR` and `LISTEN_ADDR`, behind an HTTPS reverse proxy with `SECURE_COOKIES=true`. Point the service manager's health check at `/readyz` ([Health probes](API.md#health-probes)).

**Agents** on Linux servers: install `wemanageit-agent` (or unpack the [platform archive](AGENT-SETUP.md#platforms), which includes restic and rclone) and the systemd unit from `deploy/wemanageit-agent.service`, then turn backups on with the drop-in `deploy/wemanageit-agent-backups.conf`:

```sh
install -m 0644 deploy/wemanageit-agent.service /etc/systemd/system/
install -d /etc/systemd/system/wemanageit-agent.service.d
install -m 0644 deploy/wemanageit-agent-backups.conf /etc/systemd/system/wemanageit-agent.service.d/backups.conf
systemctl daemon-reload && systemctl enable --now wemanageit-agent
```

The drop-in runs the agent with `-backups` (add `-backup-commands` for hooks and database dumps), lets it read home directories, and shows where to allow writing to a local repository (`ReadWritePaths`). Windows and macOS run the archive's agent as a scheduled task or launchd daemon ([Platforms](AGENT-SETUP.md#platforms)).

### Docker Compose

**Core**: `compose.yaml` runs Core with PostgreSQL; `app-data` holds `master.key`. **Agents**: `compose.agent.yaml`; uncomment `-backups` and mount what policies read at the same paths, read-only, plus a writable directory for a local repository:

```yaml
    command: [-core=https://manage.example.org, -name=storage-01, -backups]
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /var/lib/docker/volumes:/var/lib/docker/volumes:ro
      - /srv:/srv:ro
      - /srv/backups:/srv/backups
      - ./secrets:/etc/wemanageit:ro
      - agent-identity:/var/lib/wemanageit-agent
```

The image includes restic and rclone.

### Kubernetes with Helm

`deploy/helm/wemanageit` installs Core (one replica, `Recreate`, probes on `/livez` and `/readyz`, a kept volume for its data directory) and optionally a **backup agent on every node** as a DaemonSet:

```sh
kubectl create secret generic wemanageit-db --from-literal=DATABASE_URL='postgres://wmi:…@postgres:5432/wemanageit?sslmode=require'
kubectl create secret generic wemanageit-enrollment --from-file=enrollment.key=./enrollment.key
helm install prod deploy/helm/wemanageit \
  --set core.databaseSecret=wemanageit-db \
  --set ingress.enabled=true --set ingress.host=manage.example.org --set ingress.tlsSecret=manage-tls \
  --set backupAgent.enabled=true --set backupAgent.core=https://manage.example.org
```

Each node's agent enrols as a server named after the node, with its identity kept on the node (`backupAgent.identityPath`), so make the onboarding key good for as many uses as nodes. The node directories in `backupAgent.paths` (`/var/lib` and `/srv` by default) are mounted read-only and passed as `-backup-mount`, so policies name the node's own paths. Repositories must be remote (S3, SFTP, REST, rclone) since the mounts are read-only. The data volume has `helm.sh/resource-policy: keep`: uninstalling keeps `master.key`. Copy `master.key` off the cluster after installing (the chart's notes show how). For persistent volumes inside the cluster, see [Kubernetes volume protection](KUBERNETES-PROTECTION.md).

## Day-to-day operations

| Task | UI | CLI (`wmi`) | API |
|---|---|---|---|
| List policies and their last run | Backups → Policies | `wmi backup-policies list` | `GET /api/backup-policies` |
| Back up now | ▶ on a policy | `wmi backup-policies run <policy>` | `POST /api/backup-policies/{id}/run` |
| Follow an execution | Executions | waits and streams by default; `--detach` to not | `GET /api/jobs/{id}` |
| List repositories | Backups → Repositories | `wmi repositories list` | `GET /api/backup-repositories` |
| List a repository's snapshots | Backups → Snapshots | `wmi repositories snapshots <repository>` | `GET /api/backup-snapshots?repository=<id>` |
| Check integrity | 🛡 on a repository | `wmi repositories verify <repository> --server <s> [--mode full]` | `POST /api/backup-repositories/{id}/verify` |
| Restore a directory | Restore from… | `wmi repositories restore <repository> --server <s> --target /restore [--snapshot ID] [--path /srv/app]` | `POST /api/backup-repositories/{id}/restore` |
| Restore a container or a whole machine | Recovery → Restore… | `wmi call` with the recovery operations | `POST /api/backup-recovery/container/plan`, `/machine/plan`, then `/api/backup-recovery/plans/{id}/run` |
| Test restoring a container or machine | Recovery → flask | `wmi call` | `POST /api/backup-snapshots/{id}/container-test`, `/machine-test` |
| Recovery media for bare metal | Recovery → Recovery Media | — | `POST /api/agents/install` with method `recovery` |
| Repository keys | 🔑 on a repository | `wmi repositories keys <repository> --server <s>` | `GET /api/backup-repositories/{id}/keys` |
| Back up Core's database | Backups → Core Database | `wmi backups create`, `wmi backups download latest` | `POST /api/backups` |
| Anything else | | `wmi call <operation>` (`wmi ops` lists them) | the [contract](openapi.json) |

The CLI signs in with an API key (`wmi login`, or `WMI_URL` and `WMI_API_KEY`; `WMI_CA_FILE` for a private CA). Policies and repositories are named by name or ID. Commands that queue work wait for it, print its output and exit non-zero when it fails, so they fit scripts and CI.

## Recovery

- A file or directory: restore it from a snapshot into an empty directory, then move it into place ([Restoring](BACKUP-POLICIES.md#restoring)); review in-place restores first ([Reviewed restores](BACKUP-POLICIES.md#reviewed-restores)).
- A server: enrol a replacement and restore onto it ([Disaster recovery](DISASTER-RECOVERY.md#a-managed-server-is-lost)), or rebuild it from its machine image ([bare metal](DISASTER-RECOVERY.md#a-machine-must-be-rebuilt-from-bare-metal)).
- A container: restore it whole, on its own server or another ([Recovery](BACKUP-POLICIES.md#recovery)).
- Core: restore its database snapshot with `master.key` ([Disaster recovery](DISASTER-RECOVERY.md#core-and-its-database-are-lost)).
- Without WeManageIt: restic opens every repository with its password ([Restoring with restic](BACKUP-POLICIES.md#restoring-with-restic)).

## Verification

`internal/server` `TestBackupCLI` runs every `wmi backup-policies` and `wmi repositories` command against Core with real restic through an agent: a backup, the snapshot list, an integrity check, a restore whose file is checked, and the keys. The Helm chart passes `helm lint` and renders with and without the backup agents and ingress; a missing database setting stops it with a message. Installing the chart on a real cluster is part of `HELM-LIVE`.
