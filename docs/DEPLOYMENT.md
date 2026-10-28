# Deploying Core

WeManageIt Core is one server process plus PostgreSQL 18. The same image runs everywhere. It runs as the unprivileged `wmi` user (uid and gid 10001), and its root filesystem can be read-only. It writes to `/data` (the vault's `master.key`, Core database snapshots and caches), `/tmp` and `/home/wmi`.

| Where | Files | Notes |
|---|---|---|
| Docker Compose | [`compose.yaml`](../compose.yaml) | The default: one host, PostgreSQL on a Unix socket. |
| Docker Swarm | [`deploy/swarm/stack.yaml`](../deploy/swarm/stack.yaml) | Manager nodes, encrypted overlay network. |
| Kubernetes with Helm | [`deploy/helm/wemanageit`](../deploy/helm/wemanageit) | Options for ingress, TLS and backup agents ([Backup administration](BACKUP-ADMINISTRATION.md)). |
| Kubernetes, plain manifests | [`deploy/kubernetes`](../deploy/kubernetes) | `kubectl apply -k`, no Helm. |
| AWS Fargate (ECS) | [`deploy/aws/fargate.yaml`](../deploy/aws/fargate.yaml) | CloudFormation: EFS, HTTPS load balancer, RDS elsewhere. |

## Rules for every platform

- **Run one Core.** Its execution dispatcher holds a database lock, so a second Core against the same database waits instead of running work twice. Update by stopping the old Core before starting the new one: Swarm `order: stop-first`, Kubernetes `strategy: Recreate`, ECS `MinimumHealthyPercent: 0`. Workers ([Workers](WORKERS.md)) scale independently. To run several Cores for availability (one active, the others standbys), see [High availability](HIGH-AVAILABILITY.md).
- **The database role creates schemas.** Besides its own schema, Core keeps Observe's telemetry in `<schema>_telemetry` (`public_telemetry` by default) and creates PostgreSQL's `pg_trgm` extension in `wmi_ext` when it may, for Search and log search. The role needs `CREATE` on the database (owning it, as in every example here, is enough); without it Core does not start. Without `pg_trgm`, Search matches names without typo tolerance and says so.
- **Keep `/data`.** It holds the vault's master key. Without it, every stored secret is unreadable. Back it up with the database ([Database backup and restore](BACKUPS.md)).
- **HTTPS end to end.** Core serves HTTPS itself (`TLS=on`, the default), including behind a load balancer or ingress, so the last hop is encrypted too. Use `TLS=off` only when the proxy cannot reach Core over HTTPS, and then set `SECURE_COOKIES=true`. See [TLS](TLS.md).
- **Probes:** `/readyz` for readiness and startup (database, dispatcher and schedules), `/livez` for liveness. See [Health probes](API.md#health-probes).
- **Secrets** (the database password or `DATABASE_URL`, registry credentials) come from the platform's secret store, never inline.

## Docker Swarm

```sh
docker node update --label-add wemanageit.data=true <manager>
printf '%s' "$(openssl rand -hex 24)" | docker secret create wemanageit_db_password -
TLS_HOSTNAMES=manage.example.org docker stack deploy -c deploy/swarm/stack.yaml wemanageit
docker service logs wemanageit_app 2>&1 | grep 'setup token'
```

Core and PostgreSQL run on the labelled manager, where their volumes live. They talk over an encrypted overlay network. Core publishes 9387 in host mode, so clients' addresses are kept. Through the manager's Docker socket, Core manages the Swarm it runs on ([Docker Swarm](SWARM.md)). Remove the socket mount to manage only remote engines. Updates stop the old Core first and roll back when the new one is not healthy within a minute.

## Kubernetes manifests

```sh
kubectl create namespace wemanageit
kubectl -n wemanageit create secret generic wemanageit-postgres --from-literal=password="$(openssl rand -hex 24)"
kubectl -n wemanageit create secret generic wemanageit-database \
  --from-literal=DATABASE_URL="postgres://wmi:<password>@postgres:5432/wemanageit"
kubectl -n wemanageit apply -k deploy/kubernetes
```

`wemanageit.yaml` defines the data PVC, the Core Deployment, a Service and an ingress-nginx Ingress. The Deployment is a single recreated replica with the wmi user, a read-only root, no capabilities and HTTPS probes. The Ingress reaches Core over HTTPS; edit its host and TLS secret. `postgres.yaml` is a single PostgreSQL 18 StatefulSet, with a NetworkPolicy that lets only Core in. Leave it out of `kustomization.yaml` when `DATABASE_URL` points at a managed database or an operator-managed cluster.

To manage the cluster Core runs in, add it under **Kubernetes** with the [in-cluster agent](KUBERNETES.md).

## AWS Fargate

```sh
aws cloudformation deploy --template-file deploy/aws/fargate.yaml --stack-name wemanageit --capabilities CAPABILITY_IAM \
  --parameter-overrides VpcId=vpc-… PublicSubnetA=subnet-… PublicSubnetB=subnet-… PrivateSubnetA=subnet-… PrivateSubnetB=subnet-… \
  CertificateArn=arn:aws:acm:… DatabaseUrlSecretArn=arn:aws:secretsmanager:…
```

The stack creates:

- an ECS cluster and Fargate service (one task, ARM64 by default)
- an encrypted EFS file system for `/data`, mounted with TLS through an access point owned by uid 10001, and kept when the stack is deleted
- an internet-facing Application Load Balancer that serves your ACM certificate and reaches Core over HTTPS, with `/readyz` as its health check and HTTP redirected
- security groups that let only the load balancer reach Core and only Core reach EFS
- a CloudWatch log group, where the first-run setup token appears

PostgreSQL is yours: RDS or Aurora PostgreSQL 18, with `DATABASE_URL` in Secrets Manager. Use `sslmode=verify-full&sslrootcert=system` for a verified TLS connection.

Fargate has no Docker socket. This Core manages servers through agents, remote Docker engines, Kubernetes clusters and cloud environments, not the machine it runs on. To pull the image from a private registry, give `RepositoryCredentialsArn`.

## Verification

`internal/server` `TestDeploymentManifests` reads the Swarm stack, the Kubernetes manifests and the Fargate template. It checks that:

- every variable they set is one Core reads, found in Core's own source
- a single Core is stopped before the next starts
- the wmi user, a read-only root with its scratch mounts, and no capabilities are used
- the probes and health checks point at `/readyz` and `/livez` with the right scheme
- secrets are never inline
- the Service and Ingress reach the container's port
- the kustomization's files exist
- every CloudFormation `Ref`, `GetAtt`, `Sub`, condition and dependency resolves

Running them on real platforms is the live check `DEPLOY-LIVE`.
