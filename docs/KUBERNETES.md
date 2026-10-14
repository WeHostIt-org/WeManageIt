# Kubernetes

Kubernetes clusters are environments of their own kind. They are connected directly with a token or client certificate, imported from a kubeconfig, or reached through the WeManageIt agent running in the cluster; see [Connection methods](CONNECTIONS.md#kubernetes). This page describes what you can see and do once a cluster is connected. Volume snapshots, restore drills and restores are in [Kubernetes volume protection](KUBERNETES-PROTECTION.md).

WeManageIt keeps Kubernetes' own hierarchy (cluster, namespace, workload, pod, container) and its own words. Nothing here borrows Compose terms.

Open a cluster from **Infrastructure → Kubernetes**. Its page has a header with the API state and how fresh the reading is, a summary (version, nodes ready, workloads with failing and progressing counts, pods), and tabs. Every tab except **Cluster** and **Volume protection** has a **Namespace** filter: all namespaces, or one.

## Dashboard

| Tab | Shows |
| --- | --- |
| **Cluster** | Nodes with readiness, roles, kubelet version and capacity; applications (below) with their state; and the namespaces |
| **Workloads** | Deployments, StatefulSets, DaemonSets, Jobs and CronJobs with their state, images, application and managing controller. With one namespace chosen, its pods too |
| **Networking** | Services (type, ports, cluster and external addresses, ready endpoints) and Ingresses (class, routes, TLS hosts, load balancer address) |
| **Configuration** | ConfigMaps and Secrets: key names, sizes, immutability and managing controller, never values |
| **Storage** | Volume claims (status, bound and requested size, class, access modes, the pods mounting them) and PersistentVolumes |

### Workload states

Every workload has one state, written in words next to an icon:

| State | Deployments, StatefulSets, DaemonSets | Jobs | CronJobs |
| --- | --- | --- | --- |
| **Healthy** | All desired replicas ready and running the current template | Complete | Scheduled, and the last run succeeded |
| **Progressing** | Rolling out, or fewer replicas ready than desired | Running | — |
| **Failing** | A failing rollout condition (unavailable, progress deadline exceeded, replica failure) | Failed (backoff limit reached) | The last scheduled run did not succeed |
| **Idle** | Scaled to zero | — | Suspended |

Jobs started by a CronJob are shown under the CronJob: its page lists its recent runs, newest first, with their pods.

**Applications** group workloads by their `app.kubernetes.io/part-of` label (a stack of several workloads), or else `app.kubernetes.io/instance` or `app.kubernetes.io/name`. An application takes the most serious state of its workloads. Selecting one opens its namespace's workloads filtered to that state.

### What a connection may list

Lists read with the connection's own credentials. When it may not list a workload kind, the other kinds still show and the page names the ones left out. A Service's ready endpoints come from EndpointSlices and show as **Unknown** when those cannot be read. PersistentVolumes belong to the whole cluster; when the connection cannot list them, the Storage tab says so. With a namespace chosen, only volumes bound to that namespace's claims are shown.

The agent's ClusterRole (`deploy/kubernetes-agent.yaml`) grants read access to everything on these tabs except Secrets, whose lists would carry their values; clusters connected through an agent show the Secret list as unavailable.

## Namespaces

The **Namespaces** tab lists the namespaces you may read with their quota and its use, container defaults and who may use them. Cluster administrators also:

- **Create a namespace** with labels, a quota, container defaults, and people or groups who may use it (helpdesk, operator or user in that namespace only).
- **Change the quota and defaults** of any namespace. WeManageIt keeps one ResourceQuota (`wemanageit-quota`) and one LimitRange (`wemanageit-limits`) per namespace; clearing every field removes them. Quotas set outside WeManageIt are listed and counted too, and Kubernetes applies the strictest.
- **Change who may use a namespace.** This replaces the namespace-limited access entries naming it; cluster-wide roles are not affected.
- **Delete a namespace** after typing its name. Kubernetes deletes everything in it. The system namespaces (default, kube-system, kube-public, kube-node-lease) cannot be deleted here, and access entries lose the namespace (entries left with none are removed).

| Quota field | ResourceQuota key |
| --- | --- |
| CPU and memory requested | `requests.cpu`, `requests.memory` |
| CPU and memory limits | `limits.cpu`, `limits.memory` |
| Storage claimed | `requests.storage` |
| Pods, Services, volume claims | `pods`, `services`, `persistentvolumeclaims` |

Container defaults are the request and limit a container gets when its manifest names none, and the most one container may ask for.

### Capacity and overcommit

The **Capacity and quotas** panel (people with a cluster-wide role) adds up the CPU and memory the nodes offer (allocatable) and what every namespace's quota promises, and counts the namespaces without a CPU and memory quota, which may use any amount. Cluster administrators set an **overcommit limit**: how much all quotas together may promise, as a share of capacity (100% is no overcommit; 10% to 1000%). A quota that would pass it is refused with the numbers, on creation and on change. Without a limit, quotas may promise any amount.

## Access and tenancy

Who may do what in a cluster is decided per cluster, and per namespace. Every person has at most one role in each namespace:

| Role | Can |
| --- | --- |
| **Helpdesk** | Read everything in its namespaces, including logs. Changes nothing. |
| **Operator** | Helpdesk, plus commands in containers and day-2 operations: restart and scale. |
| **User** | Operator, plus deploying and changing applications, ConfigMaps, Secrets, Services, claims and Ingresses. |
| **Cluster administrator** | Everything in the cluster: namespaces, quotas, access, settings and Secret values. |

A person gets a role from:

- **Instance administrators** administer every cluster.
- **Access entries** on the cluster's **Access** tab give a person or a group a role, either across the whole cluster or in chosen namespaces, optionally until an expiry. Entries for a group reach all its members. Cluster administrators are always cluster-wide.
- **Server permissions** on the cluster ([Permissions](PERMISSIONS.md)): read gives helpdesk, execute operator, and write cluster administrator, across the whole cluster.
- **Instance roles**, unless the cluster is restricted: operators are operators and viewers are helpdesk across the cluster.

Several sources add up: in each namespace the highest role counts. So each person or team can hold a different role in each cluster, and a team can hold one cluster outright (cluster-level tenancy) or only its own namespaces (namespace-level tenancy).

People with only namespace roles see only those namespaces: the namespace list, pod counts, dashboard lists, workloads and applications leave the others out, and nodes stay visible. PersistentVolumes belong to the whole cluster and need a cluster-wide role. In resource mode, an access entry is enough to reach the cluster.

Logs also follow the logs role in **Settings**, and Volume protection stays with instance administrators.

### Settings

Cluster administrators change these on the **Access** tab:

| Setting | Effect |
| --- | --- |
| **Restricted cluster** | Instance roles no longer carry over: only administrators, access entries and server permissions reach the cluster |
| **Keep the default namespace to administrators** | Nobody below cluster administrator can see or use the default namespace |
| **Let users and operators read Secret values** | Off by default: only cluster administrators read values; everyone else sees key names |
| **Keep role bindings in the cluster in step** | Applies the role bindings below whenever access changes |

Changes to entries and settings are audited with before and after values.

### Roles in the cluster

Each role is also a Kubernetes ClusterRole: `wemanageit:helpdesk`, `wemanageit:operator`, `wemanageit:user` and `wemanageit:admin`. Requests WeManageIt makes for a person (the API proxy and the kubectl shell) impersonate the user `wemanageit:<username>` with groups that name their roles:

| Group | Bound by |
| --- | --- |
| `wemanageit:cluster:<role>` | A ClusterRoleBinding of the same name, cluster-wide |
| `wemanageit:ns:<namespace>:<role>` | A RoleBinding `wemanageit:<role>` in that namespace |

so the cluster enforces the same roles and namespaces. When the default namespace is kept to administrators, cluster-wide roles below administrator are bound namespace by namespace, leaving default out.

**Preview** on the Access tab lists the bindings and the stale ones a sync would remove; **Apply to the cluster** applies them with server-side apply (field manager `wemanageit`), labelled `app.kubernetes.io/managed-by: wemanageit`. The connection needs permission to manage ClusterRoles and bindings, and clusters connected through an agent are read-only.

## API

| Operation | Purpose |
| --- | --- |
| `GET /api/environments/{id}/kubernetes` | Version, nodes, namespaces and pod phases |
| `GET …/kubernetes/workloads` | Workloads with states, health counts, applications and kinds that could not be listed |
| `GET …/kubernetes/services`, `…/ingresses`, `…/configmaps`, `…/secrets`, `…/storage` | The dashboard lists |
| `GET …/kubernetes/namespaces/{ns}` | One namespace's workloads, pods, Services, Ingresses and claims |
| `GET …/kubernetes/namespaces/{ns}/workloads/{kind}/{name}` | A workload with its pods, events and, for a CronJob, its recent Jobs |
| `GET …/kubernetes/namespaces/{ns}/pods/{pod}` and `…/logs` | A pod and a container's logs |
| `GET`/`POST …/kubernetes/namespaces`, `DELETE …/namespaces/{ns}?confirm={ns}` | Namespaces with quotas, defaults, access and capacity; create; delete |
| `PUT …/namespaces/{ns}/limits`, `PUT …/namespaces/{ns}/access` | A namespace's quota and defaults; who may use it |
| `GET`/`POST …/kubernetes/access`, `DELETE …/access/{entry}` | Your access; entries (cluster administrators) |
| `PUT …/kubernetes/settings` | Cluster settings, with the current version |
| `GET …/kubernetes/access/bindings`, `POST …/access/sync` | Preview and apply the role bindings |

The dashboard lists take `?namespace=`.
