# Kubernetes

Kubernetes clusters are environments of their own kind. They are connected directly with a token or client certificate, imported from a kubeconfig, connected as managed EKS, AKS or GKE clusters with the provider's credentials, provisioned as Talos clusters through Sidero Omni, or reached through the WeManageIt agent running in the cluster; see [Connection methods](CONNECTIONS.md#kubernetes). This page describes what you can see and do once a cluster is connected. Volume snapshots, restore drills and restores are in [Kubernetes volume protection](KUBERNETES-PROTECTION.md).

WeManageIt keeps Kubernetes' own hierarchy (cluster, namespace, workload, pod, container) and its own words. Nothing here borrows Compose terms.

Open a cluster from **Infrastructure → Kubernetes**. With no cluster connected yet, that page says so, and administrators get **Connect Cluster**, which opens **Add Environment** on the Kubernetes API choice. A cluster's page has a header with the API state and how fresh the reading is, a summary (version, nodes ready, workloads with failing and progressing counts, pods), and tabs. The Applications, Helm, GitOps, Workloads, Networking, Configuration and Storage tabs have a **Namespace** filter: all namespaces, or one.

The desktop app shows the same cluster page with the same tabs. Most forms and actions there are native; editing YAML, creating applications, installing charts, deploying from Git, webhooks, workload and pod pages and permanent removals open this page in the app's web view (see [DESKTOP.md](DESKTOP.md)).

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

## Platform and lifecycle

The Cluster tab's **Platform** panel names the platform the nodes run (Amazon EKS, Azure AKS, Google GKE, Talos, k3s, RKE2, OpenShift or Kubernetes), with their OS image and kubelet version.

For managed clusters connected with the provider's credentials ([Connection methods](CONNECTIONS.md#kubernetes)) it adds the provider's view: the cluster's state, its control plane version, the upgrades the provider offers, and its node pools with their state, version, size, machine type and autoscaling. Cluster administrators can **upgrade** the control plane, one minor version at a time, and then each node pool. WeManageIt starts the upgrade at the provider; the provider replaces nodes and the panel follows its state. Clusters connected with a token show their platform and suggest connecting them with the provider's credentials.

### Nodes

Cluster administrators can act on any node from the Cluster tab, on any platform:

- **Cordon** stops new pods being scheduled there; **Uncordon** allows them again.
- **Drain** cordons the node and evicts its pods through the Eviction API, so PodDisruptionBudgets are respected. Pods a budget protects are reported as blocked, to drain again later; DaemonSet and static pods stay, as with `kubectl drain`.

Each action is audited.

### Talos clusters from Sidero Omni

[Sidero Omni](https://omni.siderolabs.com) runs Talos Linux clusters on registered machines. Administrators connect Omni on the Environments page with its address and a service account key (`omnictl serviceaccount create wemanageit --role Operator`), stored encrypted. **New Cluster** builds an Omni cluster template: the Kubernetes and Talos versions, 1, 3 or 5 control plane machines and up to 200 workers, each from a machine class. Core validates and syncs it with `omnictl` (bundled with Core).

The background loop asks Omni about clusters being provisioned at the check interval, or at once with **Check Now**. When Omni reports a cluster ready, WeManageIt asks Omni for a service account kubeconfig and connects the cluster as a Kubernetes environment, tagged `talos` and `omni`. **Delete Cluster** deletes the template in Omni, which tears the cluster down and frees its machines, and removes the environment.

## Metrics

The **Metrics** tab shows CPU and memory for the cluster, a node or a namespace, and the resources of every node.

- **Usage now** comes from the Kubernetes Metrics API (metrics-server). Without it, usage shows as unknown, never zero, and the tab says how to fix it.
- **Charts** come from WeManageIt's own samples of the Metrics API, taken every minute (one Core at a time) and kept for 7 days, for the cluster, each node and each namespace, over the last hour, 6 hours, 24 hours or 7 days. The cluster and nodes are charted as a share of their allocatable CPU and memory, a namespace as a share of its quota when it has one (otherwise in cores and MiB).
- **Prometheus:** cluster administrators can connect the cluster's Prometheus (an address, an optional bearer token, sealed, and CA certificate; checked before saving). Charts then come from its cAdvisor metrics (`container_cpu_usage_seconds_total`, `container_memory_working_set_bytes`), which also covers pods and history beyond a week. If Prometheus fails, charts fall back to the samples and say why.

**Nodes** list readiness, cordoning and conditions under pressure (memory, disk, PID), roles and taints, CPU and memory used, requested and limited by running pods against allocatable, and pods against the node's pod limit. **Namespaces** list their pods, requests and usage. The cluster summary adds up CPU and memory used and requested across nodes.

People with only namespace roles see their namespaces' usage and charts; cluster and node charts need a cluster-wide role.

## Pod logs and consoles

A pod page has **Logs** and, for people allowed to use it, **Console**.

- **Logs** read one container at a time with the same options as Docker logs: tail, since, timestamps and search. After a restart, **Previous instance** reads the log of the container that ended. Logs need the logs role from Settings and a role in the pod's namespace.
- **Console** opens a shell in a running container: bash when the image has it, otherwise sh, or a shell you name. It needs the exec permission in the namespace (the operator role and above), container terminals switched on in the terminal settings, and an environment whose security settings allow terminals. Clusters connected through an agent are read-only and have no consoles.

The console connects only when you press **Open Console**. Core hands out a single-use ticket, valid for a minute and only for you, then the terminal connects with it and Core checks your access again. When the cluster keeps role bindings, the session runs as you in the cluster (impersonating your user and groups), so the cluster enforces the same rules. Each session is audited when it starts (`kubernetes.exec`, with the container and shell) and when it ends (`kubernetes.exec.end`, with its duration and exit code). Leaving the page ends the session.

## Applications

The **Applications** tab lists Deployments, StatefulSets and DaemonSets as applications, grouped by stack (`app.kubernetes.io/part-of`), with their state, image and where they are reachable: the Services that select them and the addresses of their Ingresses. Helm releases are listed below them.

### The application form

**Create Application** turns an image into a running application without writing YAML. People with the user role in a namespace fill in:

| Section | Fields |
| --- | --- |
| Application | Namespace, name, image, stack, Deployment / StatefulSet / DaemonSet, replicas |
| Command | An optional command and arguments, overriding the image's |
| Environment variables | Values, keys of a ConfigMap or Secret, or every key of a ConfigMap or Secret with an optional prefix |
| Network | Container ports; whether the application is reachable inside the cluster, on every node or through a load balancer (a Service named after it); and optionally a web address (an Ingress with host, path, class and HTTPS with the controller's certificate or a TLS Secret) |
| Folders kept in volumes | A new volume of a size, class and access mode (one per replica for StatefulSets), an existing claim, a ConfigMap's or Secret's keys as files, or scratch space lost with the pod |
| Resources and health | Requests and limits, an HTTP path that says the application is ready, and an image pull Secret |

**Preview** runs everything as a dry run and lists each object it creates or changes, with a diff; **Create Application** then applies exactly what was previewed (editing the form after previewing asks for a new preview). Every object goes through the same checks as YAML: roles, networking and storage rules, governance policies.

The objects are labelled `wemanageit.io/application: <name>` and `app.kubernetes.io/name`, and `app.kubernetes.io/part-of: <stack>` when it has a stack. The form itself is kept on the workload (`wemanageit.io/application-spec`), so **Change** opens the application in the same form again. Changing removes objects the form no longer has (a Service, an Ingress), but never volume claims: those are kept with their data and named, to delete on the Storage tab when no longer needed. An application cannot change between Deployment, StatefulSet and DaemonSet. Workloads not made with the form are changed through **Edit YAML**.

### Inspecting, operating and removing

Opening an application shows its state, kind, stack, image, addresses, how it was made (the form, a manifest, or the controller managing it), its objects, pods and recent events, and its webhooks; **Open Workload** goes to the workload page.

- **Restart** rolls new pods out one by one; **Scale** sets the replicas (0 stops it without removing it). Both need the operator role.
- **Remove** deletes the application's workload, Service, Ingress and webhooks. Its volume claims are deleted only when chosen, after typing the name, since their data goes with them.
- **Remove Stack** does the same for every application of a stack made with the form.
- **Deploy YAML** opens the manifest editor for anything else.

### Webhooks

An application's webhooks let CI or a registry act on it:

- **Restart the application** (operator role).
- **Roll to the image named in the request** (user role): `{"image": "registry.example.com/shop/web:2.6"}` sets the first container's image. Only new tags of the same repository are accepted, unless the webhook allows any repository; the new image goes through the governance policies.

A webhook is called with `POST /hooks/kubernetes/<id>` and its token in `X-WMI-Token` (or `?token=`). The token is shown once and stored hashed. Each call acts with the role of the person who made the webhook, checked again every time, so it stops when they lose access. Calls are audited, at most one every 5 seconds is accepted, and the application shows the last call and its result. Removing the application removes its webhooks.

### Helm releases

Helm releases are read from the Secrets Helm keeps them in, so the connection needs to read Secrets. The list shows each release's status, chart, chart and app version and revision; opening one shows its revision history, notes, the objects in its manifest, the manifest and the values it was installed with. Values often hold passwords, so values (and Secret values in the manifest) are shown only to people who may read Secret values, and those reads are audited. Workloads that belong to a release say so, and edits to them need a confirmed override.

## Helm

The **Helm** tab lists every Helm release with its status, chart, versions and revision, and the chart repositories.

### Chart repositories

Administrators add repositories once for every cluster:

- **Chart repositories** at an `https://` address with an `index.yaml`; their index is read (and cached for ten minutes) to search charts and list versions.
- **OCI registries** at `oci://registry/path`. Registries cannot be searched, so you type the chart's name; versions are its tags, and registries that answer with a bearer-token challenge get the repository's credentials there.

A username and password or token are optional; the password is sealed and never shown again (leaving it empty when changing a repository keeps it). Plain `http://` is accepted only for loopback addresses.

### Installing and upgrading

**Install a Chart** (the user role in a namespace):

1. **Chart:** a repository and chart (search by name and description, or type it for OCI) and a version (the newest stable one when not chosen), or a **Git folder**: a saved Git repository you may read, the folder holding `Chart.yaml`, and optionally a pinned commit.
2. **Release:** the namespace and release name.
3. **Values:** only what differs from the chart's defaults, in a YAML editor; the chart's default `values.yaml` is shown alongside and can be copied in.
4. **Preview** renders the chart (`helm template`) and checks every object it makes like any manifest: your role in the namespace, the cluster's networking and storage rules, and governance policies. It lists the objects and shows the rendered manifest (with Secret values hidden unless your role may read them).
5. **Install** runs `helm upgrade --install` with exactly that chart and values.

WeManageIt downloads the chart itself (from the repository or registry, with its credentials, or from Git) and hands helm a local archive, so credentials never appear on helm's command line. Each run has its own temporary folder with a kubeconfig for the cluster, removed afterwards, and keeps at most ten revisions. Clusters connected through an agent are read-only and cannot install charts. The Core image includes helm; set `HELM_BIN` to use another one.

**Upgrade** opens the same form with the release's source. People whose role does not show the values (they often hold passwords) can keep the values the release was last deployed with from WeManageIt. **Uninstall** runs `helm uninstall`. Installs, upgrades and uninstalls are audited with their source and version.

### Following and keeping releases in step

WeManageIt records the source and values (sealed) of releases it installs. For those:

- **Check Against Its Source** renders the source at the deployed version or commit and compares it with the deployed release (*differs from the source*: changed values or a changed chart), compares the deployed objects with the cluster (*changed in the cluster*: edited or deleted objects), and names a newer chart version or commit.
- **Follow new chart versions** (or commits, for Git charts without a pinned commit) upgrades the release when something newer appears.
- **Keep it in step with its source** re-applies the deployed version when the cluster or the rendering drifts. This enforces the release's compliance with its source.

Followed and kept releases are checked every 5 minutes, and at once when the release's **webhook** is called: `POST /hooks/kubernetes-helm/<id>` with the secret in `X-WMI-Token` or `X-Gitlab-Token`, or a GitHub, Gitea or Forgejo `X-Hub-Signature-256` over the body, so a push to the chart's repository or a CI job can trigger it. The webhook runs at most once every 5 seconds per release (a quicker repeat gets 429); scheduled checks do not count against it. Checks act with the role of the person who last set these switches, checked every time; if they lose the role, checks stop with that reason. Each check records its result, and upgrades it makes are audited as the system with that person named. One Core does this work at a time.

## GitOps

The **GitOps** tab keeps a cluster in step with Git in two ways:

- **Deployments from Git:** the manifests in a folder of a saved Git repository.
- **Helm releases with a source:** charts from a repository or a Git folder, installed from the Helm tab, following new versions or commits and kept in step (see Helm).

### Deployments from Git

**Deploy From Git** (the user role in the namespace, and permission to read the Git repository) takes a name, the repository, a folder, an optional pinned commit, and the namespace for objects that name none. Every `.yaml`, `.yml` and `.json` file in the folder is read (Kustomize overlays are refused: commit the rendered manifests or use a Helm chart), each object is labelled `wemanageit.io/gitops: <id>`, checked like any manifest and applied with server-side apply. **Preview** shows the dry run first; saving syncs at once and reports a failed first sync.

| Setting | Effect |
| --- | --- |
| **Sync when the branch moves** | Checked every 5 minutes (one Core at a time) and when the webhook is called; a pinned commit never moves |
| **Re-apply at every check** | Applies even when Git did not change, undoing changes made in the cluster |
| **Delete objects removed from Git** | Prunes objects this deployment applied that are gone from the folder, only while they still carry its label |

Syncs act with the role of the person who last saved the deployment, checked every time; each records its commit, result (changed, unchanged and pruned counts) and the changes, and is audited. **Sync Now** (operator role) forces a sync; the **webhook** (`POST /hooks/kubernetes-git/<id>` with `X-WMI-Token`, `X-Gitlab-Token` or a GitHub-style signature) syncs at once from a push. The webhook runs at most once every 5 seconds per deployment (a quicker repeat gets 429); scheduled checks do not count, so a push just after one still syncs. **Remove** stops syncing, and optionally deletes the objects it applied.

## Manifests

**From YAML** (on lists that create things, and **Edit YAML** on objects) opens the manifest editor: YAML with highlighting, **Preview Changes**, then **Apply**. Several documents can be separated by `---`, and List kinds are read as their items (at most 200 objects, 1 MiB). Objects without a namespace go to the namespace shown.

- **Preview** sends the objects to the cluster as a dry run (`dryRun=All`), so admission checks and defaults apply, and lists each one as created, changed or unchanged, with a side-by-side diff of the object before and after. Secret values in the diff are hidden unless your role may read them.
- **Apply** sends exactly the previewed manifest, with server-side apply as field manager `wemanageit`; it is disabled again when you edit after previewing.

Before anything is sent, every object is checked:

- **Your role in its namespace:** creating and changing namespaced objects needs the user role there. Cluster-scoped objects (Namespaces, ClusterRoles and bindings, CRDs, StorageClasses, admission policies…) and Roles, RoleBindings, ResourceQuotas and LimitRanges need a cluster administrator.
- **The cluster's rules** (below) and the enforced Kubernetes **governance policies** of the environment's groups ([Fleets](FLEETS.md)); a refusal names the object and the rule.
- **Deploy Policies** and blocking readiness rules, when you apply (not in a preview): see [Deploy Policies](DEPLOY-POLICIES.md#on-clusters) and [Readiness](READINESS.md). The application form, templates, Helm, GitOps deployments, webhooks and kubectl are held to them too. Workloads that already run and break a policy are under [Violations](DEPLOY-POLICIES.md#violations).

Objects can also be read as YAML (`GET …/namespaces/{ns}/objects/{kind}/{name}`) and deleted. Deleting or changing an object a controller manages (Helm, Argo CD, Flux) asks you to confirm the override, since the controller may undo it and its source drifts.

## ConfigMaps

The **Configuration** tab lists ConfigMaps. Opening one shows its values, binary keys, who manages it and which workloads in its namespace use it, and how (every key as variables, chosen keys as variables, or as files). People with the user role in its namespace can:

- **Create a ConfigMap** from a form (keys and values, labels, immutable) or from YAML.
- **Change values:** add, replace and remove keys and change labels. The change is refused if someone changed the ConfigMap meanwhile, and immutable ConfigMaps cannot change. Variables pick up new values when their pods restart; mounted files update on their own after a short delay.
- **Use it in a workload:** in one container or all of a Deployment, StatefulSet, DaemonSet or CronJob, as every key as environment variables (with an optional prefix), chosen keys as named variables, or as read-only files in a folder (optionally only some keys). The workload rolls out new pods. Variable names and folders already in use are refused.
- **Edit YAML** and **delete** it; deleting warns when workloads use it.

## Secrets

Secrets sit beside ConfigMaps on the **Configuration** tab, with the same namespace filter, and work the same way, with these differences:

- **Types:** the form creates key-and-value Secrets (`Opaque`), registry credentials (`kubernetes.io/dockerconfigjson`, built from the registry, username, password or token, and optional email), TLS certificates (`kubernetes.io/tls`, PEM certificate and key), basic authentication (`kubernetes.io/basic-auth`) and SSH keys (`kubernetes.io/ssh-auth`). They can also come from YAML.
- **Values are hidden** from everyone except cluster administrators, unless the cluster lets users and operators read them (**Access** settings). Others see key names, sizes and where the Secret is used. Hidden values are also masked in YAML views and manifest previews.
- **Changing a Secret does not need reading it:** people with the user role add, replace and remove keys; values left empty keep what is stored.
- **Audit:** reading values (opening a Secret, or its YAML) is recorded. Request bodies of Secret forms, Secret changes and manifest applies are never recorded, not even redacted; the record names the keys and objects instead.
- **Use in a workload:** as variables (every key, or chosen keys) or as read-only files, like ConfigMaps. Registry Secrets used to pull images show as such under **Used by**.

Lists never carry values. Clusters connected through an agent cannot list Secrets, because the agent's role leaves them out.

## Networking

The **Networking** tab lists Services and Ingresses. People with the user role in a namespace manage them there:

- **Services** from a form: ClusterIP, NodePort, LoadBalancer or ExternalName; the pods to send traffic to (pick a workload to use its selector, or write labels); and ports with names, target ports (a number or a container port name), protocols and node ports. Several ports must be named.
- **Ingresses** from a form: the ingress class (the cluster default, or one the rules allow), routes from a host and path (prefix, exact, or as the controller decides) to a Service port chosen from the Service's ports, and HTTPS for hosts with a TLS Secret from the namespace or the controller's own certificate.
- Both can be changed, edited as YAML and deleted; controller-managed ones need a confirmed override.

### Networking rules

Cluster administrators set rules for everyone below cluster administrator, under **Networking Rules**. They hold for forms, YAML and every other way objects are applied:

| Rule | Effect |
| --- | --- |
| **Refuse external load balancers** | LoadBalancer Services are refused |
| **Refuse node ports** | NodePort Services are refused |
| **Keep Ingress to cluster administrators** | Nobody else creates or changes Ingresses |
| **Allowed ingress classes** | Only these classes may be used; none chosen allows every class |
| **Ingress by namespace** | Per namespace: as the cluster allows, not available, or only chosen classes |

An Ingress without a class is checked as the cluster's default class. Class rules apply to cluster administrators too, so a namespace without Ingress has none.

## Storage

The **Storage** tab shows the cluster's storage classes, volume claims and PersistentVolumes.

**Storage classes** list their provisioner, whether they are the default, whether they can grow claims (volume expansion), whether volumes are kept or deleted with their claim, the access modes they support and how much every claim of the class asks for. Kubernetes does not say which access modes a class supports, so WeManageIt uses, in order: the modes a cluster administrator chose for the class, a `wemanageit.io/access-modes` annotation on it (`ReadWriteOnce,ReadWriteMany`), or what it knows of common provisioners (local-path, EBS, GCE PD, Azure Disk and Files, EFS, Filestore, Longhorn, NFS, Ceph, vSphere, OpenEBS, TopoLVM). Other provisioners are assumed to support ReadWriteOnce only, and are marked so.

Cluster administrators set **rules** per class:

| Rule | Effect |
| --- | --- |
| **Offer this class** | Off: only cluster administrators can use it, and others do not see it |
| **Access modes it supports** | Claims asking for other modes are refused |
| **Largest claim** | One claim may ask for at most this, below cluster administrator |
| **Capacity behind it** | With the cluster's overcommit limit (see Namespaces), claims of the class may add up to at most this capacity times the limit |

Claims are checked against these rules and the class's capabilities wherever they come from (the forms, YAML, and StatefulSet volume claim templates): unsupported access modes, a class that cannot grow, and shrinking are refused for everyone.

People with the user role in a namespace:

- **Create Claim** with a class (or the default), a size, access modes (limited to what the class supports) and optionally as a raw block device. The form says whether the class can grow claims later and whether it creates the volume only when a pod first uses it.
- **Resize** a claim, when its class allows expansion. Volumes only grow; some drivers grow the filesystem only when a pod restarts.
- **Attach to a Workload**: mount a claim in a Deployment, StatefulSet, DaemonSet or CronJob at a mount path, optionally a sub-path and read only, in one container or all; and **Detach From a Workload**, which removes the volume and its mounts but keeps the claim and its data.
- **Delete** a claim, with a warning naming the pods that mount it and whether its volume's data is deleted with it.

## Namespaces

The **Namespaces** tab lists the namespaces you may read with their quota and its use, container defaults and who may use them. Cluster administrators also:

- **Create Namespace** with labels, a quota, container defaults, and people or groups who may use it (helpdesk, operator or user in that namespace only).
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

The **Capacity and Quotas** panel (people with a cluster-wide role) adds up the CPU and memory the nodes offer (allocatable) and what every namespace's quota promises, and counts the namespaces without a CPU and memory quota, which may use any amount. Cluster administrators set an **overcommit limit**: how much all quotas together may promise, as a share of capacity (100% is no overcommit; 10% to 1000%). A quota that would pass it is refused with the numbers, on creation and on change. Without a limit, quotas may promise any amount.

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

Logs also follow the logs role in **Settings**, and the **Volume Protection** tab stays with instance administrators.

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

**Preview** on the Access tab lists the bindings and the stale ones a sync would remove; **Apply to the Cluster** applies them with server-side apply (field manager `wemanageit`), labelled `app.kubernetes.io/managed-by: wemanageit`. The connection needs permission to manage ClusterRoles and bindings, and clusters connected through an agent are read-only.

## Policies

The **Policies** tab covers what the cluster lets run: Pod Security levels, the admission rules WeManageIt applies to its own writes, admission policies the cluster enforces for every client, and Gatekeeper.

### Pod Security

Kubernetes' [Pod Security Standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/) come in three levels: **privileged** (anything), **baseline** (no privileged containers, host namespaces, host paths or ports, or extra capabilities) and **restricted** (baseline, plus non-root users, no privilege escalation, all capabilities dropped and the RuntimeDefault seccomp profile). A namespace's `pod-security.kubernetes.io` labels set the level the cluster **enforces**, **warns** about and **records**.

The table lists each namespace's levels and how many of its running pods the baseline and restricted levels would refuse; **Set Levels** (cluster administrators) shows which pods break a level, and why, before it is enforced. Running pods keep running; their replacements must meet the level. WeManageIt refuses workloads that break their namespace's enforced level when they are applied, with the reason, where the cluster itself would only warn and refuse their pods later.

### Admission rules

Cluster administrators can make WeManageIt refuse, in everything it applies (forms, manifests, Helm, GitOps and the kubectl proxy and shell):

- containers without CPU and memory **limits**;
- images that are not **pinned**: no tag, or the latest tag (digests are always accepted);
- images from registries other than the **allowed registries** (`registry.example.com`, `ghcr.io/team`; images without a registry are Docker Hub, `docker.io`).

The rules also set the **Pod Security level for new namespaces** made from WeManageIt. They only cover what goes through WeManageIt; to hold every client of the cluster to them, add an admission policy.

### Admission policies

Admission policies are kept in the cluster by WeManageIt and enforced by the cluster itself. Each policy is a rule from the catalog (containers set limits, images from allowed registries, images pinned, no privileged containers, workloads carry labels) or custom YAML, with:

- an **engine**: **Kubernetes admission** (ValidatingAdmissionPolicy and binding, Kubernetes 1.30 and later, named `wemanageit-<policy>`) or **Gatekeeper** (a ConstraintTemplate per rule, `wmi<rule>`, and a constraint per policy);
- what happens **on breach**: refuse the request, allow it with a warning, or allow it and record the breach;
- the **namespaces** it covers (otherwise all but kube-system).

**Preview YAML** shows the objects before they are applied. Policies are applied when saved and **reconciled** by the background loop at the check interval, or with **Reconcile Now**: objects changed in the cluster are restored (the policy says so and the audit trail records `kubernetes.policy.restore`), policies switched off or deleted are removed, and Gatekeeper's count of running objects that break each constraint is read. A Gatekeeper policy waits until Gatekeeper has created its constraint kind, then is applied on the next check.

### Code-only deployment

Cluster administrators can make a cluster, or chosen namespaces, **deploy from Git only** (Policies tab). GitOps deployments and Helm releases whose chart comes from a Git folder keep working. Refused, with a reason pointing to them (409):

- the application form, and the Service, Ingress and claim forms, including mounting claims and attaching ConfigMaps or Secrets to workloads; the forms are hidden too;
- Helm installs and upgrades from chart repositories (the install dialog starts on a Git folder);
- the YAML editor and manifests from URLs;
- kubectl creating or changing objects through the proxy and the shell;
- deploying templates.

ConfigMaps and Secrets stay editable, since settings and credentials rarely belong in Git, and restarting, scaling and removing stay possible. Cluster administrators are not held to it, for emergencies, unless **Hold cluster administrators to it too** is ticked. Three exceptions can be allowed:

- **Keep the YAML editor**, with its preview;
- **Allow manifests from URLs**, for pinned release manifests;
- **Allow the organisation's own templates**: custom templates from the catalog can deploy; built-in and community templates cannot.

### Manifests from URLs

**Deploy YAML** can read a manifest from an https address on the public internet instead (up to 1 MiB; Core refuses addresses on its own network). The same checks apply as for pasted YAML, and the audit trail records the URL. Pin a version in the URL so it does not change between the preview and the apply.

### Gatekeeper

Cluster administrators can install [OPA Gatekeeper](https://open-policy-agent.github.io/gatekeeper/) `v3.22.2`: Core downloads its release manifest, refuses it unless its SHA-256 matches the published release, and applies it labelled as WeManageIt's. The panel shows its controller and audit deployments and version, and offers an upgrade when WeManageIt pins a newer release. **Remove** deletes what WeManageIt installed, which removes every constraint; it is refused while policies use Gatekeeper.

## kubectl

The **kubectl** tab runs kubectl commands in the browser, and gives a kubeconfig for kubectl on your own computer. Both go through Core's Kubernetes API proxy, which sends each request to the cluster **as you**: it impersonates the user `wemanageit:<username>` with groups for your roles (see [Roles in the cluster](#roles-in-the-cluster)), so the cluster's own authorization enforces your role and namespaces. Any `Authorization` and `Impersonate-*` headers a client sends are dropped. Because of that, kubectl needs **role bindings** switched on in Access; clusters connected through an agent have no kubectl.

- **Writes** that send whole objects (create, replace, server-side apply) also pass the cluster's networking and storage rules and the governance policies of its environment groups, exactly like the forms. While a [deploy policy](DEPLOY-POLICIES.md#on-clusters) or a blocking readiness rule is on, those writes are held to it, and so are patches that change what a workload runs: the patch is first tried as a dry run, as you. Other patches (scale, label, restart) are left to the cluster's authorization. Every write through the proxy is audited as `kubernetes.proxy`, with the method, path and result.
- **exec, attach and port forwarding** follow the terminal settings, like pod consoles.

### In the browser

Type a command without the leading `kubectl`. Each one runs on Core with a private kubeconfig that only points back at the proxy, for at most 2 minutes, keeping the first MiB of output, and is audited as `kubernetes.kubectl`. Tick **Input for -f -** to paste a manifest for `apply -f -`, `create -f -` or `diff -f -`. The arrow keys recall earlier commands.

Commands are limited to the ones that make sense without a terminal or files: get, describe, logs, top, explain, api-resources, api-versions, version, cluster-info, auth, events, create, apply, delete, replace, patch, label, annotate, scale, rollout, set, expose, run, autoscale, cordon, uncordon, drain, taint, exec, wait, diff and certificate. Refused flags are other credentials or servers (`--kubeconfig`, `--context`, `--server`, `--token`, `--as` and the like), local files (`-f` other than `-`, `-k`, `--from-file`, `-o jsonpath-file`), interactive sessions (`-i`, `-t`, `--attach`; open a console from the pod page instead) and following output (`-w`, `logs -f`).

### On your computer

1. Create an API key under **Security**. Requests through it have your role in the cluster, never more.
2. Copy or download the kubeconfig from the kubectl tab and put the key where it says `PASTE_YOUR_WEMANAGEIT_API_KEY`. The server is `https://<WeManageIt>/api/environments/<id>/kubernetes/proxy`.
3. Use kubectl as usual: `kubectl --kubeconfig cluster.kubeconfig get pods -n shop`. Watches, logs, exec and port forwarding work through the proxy.

## API

| Operation | Purpose |
| --- | --- |
| `GET /api/environments/{id}/kubernetes` | Version, nodes, namespaces and pod phases |
| `GET …/kubernetes/workloads` | Workloads with states, health counts, applications and kinds that could not be listed |
| `GET …/kubernetes/services`, `…/ingresses`, `…/configmaps`, `…/secrets`, `…/storage` | The dashboard lists |
| `GET …/kubernetes/namespaces/{ns}` | One namespace's workloads, pods, Services, Ingresses and claims |
| `GET …/kubernetes/namespaces/{ns}/workloads/{kind}/{name}` | A workload with its pods, events and, for a CronJob, its recent Jobs |
| `GET …/kubernetes/namespaces/{ns}/pods/{pod}` and `…/logs` | A pod and a container's logs |
| `POST …/pods/{pod}/exec`, `GET …/kubernetes/exec/{ticket}` | Ask for a console ticket; connect the console (WebSocket) |
| `GET …/kubernetes/podsecurity`, `PUT …/namespaces/{ns}/podsecurity` | Pod Security levels and what they would refuse; set them |
| `GET`/`POST …/kubernetes/policies`, `PUT`/`DELETE …/policies/{policy}`, `POST …/policies/reconcile` | Admission policies |
| `GET`/`POST`/`DELETE …/kubernetes/gatekeeper` | Gatekeeper's state; install or upgrade; remove |
| `GET …/kubernetes/lifecycle`, `POST …/lifecycle/upgrade` | Platform, provider state and node pools; upgrades |
| `POST …/kubernetes/nodes/{node}/{action}` | Cordon, uncordon or drain a node |
| `POST /api/kubernetes/cloud` | Connect an EKS, AKS or GKE cluster with provider credentials |
| `GET`/`PUT`/`DELETE /api/kubernetes/omni`, `POST …/omni/clusters`, `POST …/clusters/{cluster}/check`, `DELETE …/clusters/{cluster}` | Sidero Omni and Talos clusters |
| `* …/kubernetes/proxy/{path}` | The Kubernetes API as you, for kubectl with an API key |
| `POST …/kubernetes/kubectl` | Run a kubectl command in the browser |
| `GET …/kubernetes/applications`, `POST …/namespaces/{ns}/applications` | Applications; create one from the form (`dryRun` previews) |
| `GET`/`PUT`/`DELETE …/namespaces/{ns}/applications/{name}` | Inspect, change and remove an application (`claims=true` deletes its claims) |
| `POST …/applications/{name}/webhooks`, `DELETE …/webhooks/{hook}`, `POST /hooks/kubernetes/{id}` | Application webhooks and their calls |
| `DELETE …/namespaces/{ns}/stacks/{stack}` | Remove a stack |
| `POST …/namespaces/{ns}/workloads/{kind}/{name}/restart`, `…/scale` | Restart or scale a workload |
| `GET …/kubernetes/helm/releases`, `GET …/namespaces/{ns}/helm/releases/{name}` | Helm releases |
| `GET`/`POST /api/kubernetes/helm/repositories`, `PUT`/`DELETE …/{repo}` | Chart repositories |
| `GET /api/kubernetes/helm/charts?q=`, `…/repositories/{repo}/charts/{chart}`, `…/values?version=` | Search charts, versions, default values |
| `POST …/namespaces/{ns}/helm/preview`, `POST …/helm/releases`, `PUT`/`DELETE …/helm/releases/{name}` | Preview, install, upgrade, uninstall |
| `GET …/helm/releases/{name}/drift`, `PUT …/source`, `GET …/hook`, `POST /hooks/kubernetes-helm/{id}` | Drift, following and keeping in step, webhook |
| `GET`/`POST …/kubernetes/gitops`, `POST …/gitops/preview`, `PUT`/`DELETE …/gitops/{sync}` | GitOps deployments |
| `POST …/gitops/{sync}/sync`, `GET …/gitops/{sync}/hook`, `POST /hooks/kubernetes-git/{id}` | Sync now; webhook |
| `GET …/kubernetes/resources`, `GET …/kubernetes/metrics?scope=&name=&range=` | Node resources and usage; CPU and memory history |
| `PUT …/kubernetes/prometheus` | Connect or disconnect Prometheus |
| `POST …/kubernetes/apply` | Apply YAML, or preview it with `dryRun` |
| `GET`/`DELETE …/namespaces/{ns}/objects/{kind}/{name}` | Any namespaced object as YAML; delete it |
| `POST …/namespaces/{ns}/configmaps`, `GET`/`PATCH …/configmaps/{name}` | ConfigMaps from a form; values and users; change keys |
| `POST …/namespaces/{ns}/secrets`, `GET`/`PATCH …/secrets/{name}` | Typed Secrets from a form; keys (values when allowed) and users; change keys without reading |
| `POST …/namespaces/{ns}/services`, `GET`/`PUT …/services/{name}` | Services from a form |
| `POST …/namespaces/{ns}/ingresses`, `GET`/`PUT …/ingresses/{name}`, `GET …/kubernetes/ingressclasses` | Ingresses from a form; the cluster's ingress classes |
| `GET …/kubernetes/storageclasses` | Storage classes with capabilities, rules and claimed size |
| `POST …/namespaces/{ns}/claims`, `PUT …/claims/{name}/size` | Create and resize volume claims |
| `POST …/workloads/{kind}/{name}/claims`, `DELETE …/claims/{claim}` | Attach and detach a claim |
| `POST …/namespaces/{ns}/workloads/{kind}/{name}/attach` | Use a ConfigMap or Secret in a workload |
| `GET`/`POST …/kubernetes/namespaces`, `DELETE …/namespaces/{ns}?confirm={ns}` | Namespaces with quotas, defaults, access and capacity; create; delete |
| `PUT …/namespaces/{ns}/limits`, `PUT …/namespaces/{ns}/access` | A namespace's quota and defaults; who may use it |
| `GET`/`POST …/kubernetes/access`, `DELETE …/access/{entry}` | Your access; entries (cluster administrators) |
| `PUT …/kubernetes/settings` | Cluster settings, with the current version |
| `GET …/kubernetes/access/bindings`, `POST …/access/sync` | Preview and apply the role bindings |

The dashboard lists take `?namespace=`.
