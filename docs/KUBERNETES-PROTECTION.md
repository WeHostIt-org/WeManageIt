# Kubernetes volume protection

The **Volume Protection** tab of a cluster's page (**Infrastructure → Kubernetes**, instance administrators) protects a namespace's persistent volume claims with CSI **volume snapshots**, runs **restore drills** in isolated namespaces, and restores into a namespace of the same cluster. It needs a cluster connected directly with credentials (a token or client certificate); clusters reached through an agent are read-only.

## Consistency

A file copy or snapshot of a live database is not a verified application backup: the database may be halfway through writing. Each plan says what it guarantees:

| Mode | How | Guarantee |
|---|---|---|
| **Quiesce** | Scales the deployments and stateful sets that write to the claims (*Writers to stop*) to zero, waits until none run, snapshots every claim, then scales them back to their previous replicas, whatever happened | **Consistent**: nothing writes while the snapshots are taken, and they belong to the same moment. The application is down meanwhile |
| **Crash** | Snapshots every claim while the application runs | **Crash-consistent**, like a sudden power loss, and claims are snapshotted one after another. Marked *not a verified application backup* until a restore drill passes |

Writers are always scaled back, even when a snapshot fails; if scaling back fails, the execution says so. For databases that can't stop, use a [backup policy](BACKUP-POLICIES.md) that streams a dump through the database's own tool, or crash mode with a drill that proves the database recovers.

## Plans

A plan names the cluster's **namespace**, the **claims** (1–50), the mode, an optional **snapshot class** (otherwise the cluster's default), how many snapshot sets to **keep** (older sets' snapshots are deleted), and an optional **drill check**.

**Snapshot Now** checks every claim is bound, takes the snapshots (`VolumeSnapshot`s labelled `wemanageit.io/plan` and `wemanageit.io/run`), and waits until each is ready to use, recording its size and the claim's storage class.

## Restore drills

**Run Restore Drill** proves a snapshot set restores and the application can use it, without touching the original:

1. Creates an isolated namespace `wmi-drill-<run>`.
2. Makes each snapshot available there: snapshots are namespaced, so WeManageIt creates a `VolumeSnapshotContent` for the same storage snapshot (deletion policy *Retain*, so removing it never deletes the snapshot) and a `VolumeSnapshot` bound to it.
3. Creates the claims from them, with the original storage classes and sizes.
4. Runs the **check**: a Job with your image and command, every restored claim mounted at `/restore/<claim>`, no service account token, within its time limit (600 seconds by default). Its output is kept. For PostgreSQL, for example: image `postgres:16`, command `pg_ctl -D /restore/data/pgdata -o "-c listen_addresses=''" start && psql -h /tmp -c 'select count(*) from orders'`.
5. Removes the namespace and the content objects it made, whether the drill passed or not; anything it could not remove is named.

Without a check, a drill proves only that the claims restore and mount, and says so. A plan shows **verified by a drill** when its latest snapshot set passed one.

## Restores

**Restore** creates the set's claims, with the same names, in a namespace of the **same cluster** (created when missing). A namespace that already has a claim of that name is refused; restore into another namespace, or remove the claim first. Then point the workloads at the claims, or apply the application's manifests in that namespace, and check the application.

CSI snapshots live in the cluster's storage, so they protect against mistakes and failed upgrades, not against losing the cluster or its storage. To survive those, also copy the data off the cluster: a [backup policy](BACKUP-POLICIES.md) through an agent that sees the volumes, or the storage system's own replication.

## Permissions

The connection's account needs, in the protected and target namespaces (or cluster-wide for drills, which create namespaces):

```yaml
- apiGroups: [""]
  resources: [persistentvolumeclaims]
  verbs: [get, create]
- apiGroups: [""]
  resources: [namespaces]
  verbs: [get, create, delete]
- apiGroups: [""]
  resources: [pods, pods/log]
  verbs: [get, list]
- apiGroups: [apps]
  resources: [deployments, statefulsets, deployments/scale, statefulsets/scale]
  verbs: [get, patch]
- apiGroups: [batch]
  resources: [jobs]
  verbs: [get, create]
- apiGroups: [snapshot.storage.k8s.io]
  resources: [volumesnapshots, volumesnapshotcontents]
  verbs: [get, create, delete]
```

The cluster needs the CSI snapshot CRDs and controller, and a CSI driver that supports snapshots.

## API

- `GET|POST /api/environments/{id}/kubernetes/protection`: plans with their 20 latest runs; create a plan (`name`, `namespace`, `pvcs`, `mode`, `workloads`, `snapshotClass`, `keep`, `verify` with `image`, `command`, `timeoutSeconds`).
- `PUT|DELETE /api/kubernetes-protection/{plan}`: change (current `version`) or remove a plan; its snapshots stay in the cluster.
- `POST /api/kubernetes-protection/{plan}/snapshot`, `/drill` (`sourceRun`, or the latest set) and `/restore` (`sourceRun`, `targetNamespace`): executions.

## Verification

`internal/server` `TestKubernetesVolumeProtection` runs against a fake Kubernetes API with CSI snapshots: validation, a quiesced snapshot that scales the writer to zero and back, a drill that creates the isolated namespace, retained snapshot contents and claims from the snapshots, runs the check with the claims mounted and keeps its output, then removes everything; a failing check; a restore into another namespace and refusing existing claims; and pruning beyond *keep*. `web/tests/backup-policies.mjs` drives the page. Live acceptance on real clusters and CSI drivers (Ceph RBD, AWS EBS, Longhorn) is tracked as K8S-PROTECT-LIVE.
