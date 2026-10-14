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

## API

| Operation | Purpose |
| --- | --- |
| `GET /api/environments/{id}/kubernetes` | Version, nodes, namespaces and pod phases |
| `GET …/kubernetes/workloads` | Workloads with states, health counts, applications and kinds that could not be listed |
| `GET …/kubernetes/services`, `…/ingresses`, `…/configmaps`, `…/secrets`, `…/storage` | The dashboard lists |
| `GET …/kubernetes/namespaces/{ns}` | One namespace's workloads, pods, Services, Ingresses and claims |
| `GET …/kubernetes/namespaces/{ns}/workloads/{kind}/{name}` | A workload with its pods, events and, for a CronJob, its recent Jobs |
| `GET …/kubernetes/namespaces/{ns}/pods/{pod}` and `…/logs` | A pod and a container's logs |

The dashboard lists take `?namespace=`.
