# Connection methods

WeManageIt reaches environments in several ways. Source product names identify requirements; this is not Portainer or Komodo protocol compatibility.

| Method | Use it for | Set up |
|---|---|---|
| Local socket | Docker on the Core host, when Core was given its socket (`compose.docker.yaml`) | `unix:///var/run/docker.sock` |
| Docker over TLS | A remote Docker API secured with client certificates | **Infrastructure → Environments → Connect Environment → Docker engine** |
| Standard agent | Linux servers; the agent connects out to Core and stays connected | **Connect Environment → Linux server (install script)**, or [AGENT-SETUP.md](AGENT-SETUP.md) |
| **Windows agent** | Windows 10, 11 and Windows Server 2019 and newer; it connects out in the same way | **Connect Environment → Windows Server or PC**; see [WINDOWS.md](WINDOWS.md) |
| **Async agent** (Edge Async) | Servers on intermittent, metered or outbound-only links | Agent with `-async -checkin 5m` |
| **Kubernetes API** | A cluster reachable from Core | **Connect Environment → Kubernetes API** (address, CA, token or client certificate) |
| **Kubeconfig import** | The same, from an existing kubeconfig | **Connect Environment → Import Kubeconfig** |
| **Managed cluster** | EKS, AKS or GKE, signed in to with the provider's credentials | **Connect Environment → Managed Cluster (EKS, AKS, GKE)** |
| **Talos from Sidero Omni** | Talos clusters WeManageIt provisions through Omni | **Environments → Talos Clusters From Sidero Omni** |
| **Kubernetes agent** | A cluster Core cannot reach directly | `deploy/kubernetes-agent.yaml` |
| **Read-only socket proxy** (not an environment) | Watching containers on a Docker host you cannot install an agent on, such as a NAS or a customer's server | **Connect Environment → Read-Only Docker Socket Proxy** opens **Status → Docker Sockets**; see [STATUS.md](STATUS.md#docker-socket-proxy) |

**Connect Environment** goes in steps: what to connect, the connection and what it needs, and a review. An agent has a step for its [capabilities](AGENT-SETUP.md#install-command). The review names the address, whether it answers, and which credentials are stored and where they are sent, never their values. Nothing is saved until **Connect Environment**.

Hosts behind a read-only socket proxy can be watched but not managed, so they are not environments and appear in no Infrastructure page: only Status container monitors read them.

**Environments** shows a card for each environment, or a table of the same ones: choose **Cards** or **Table** above the list. The table has each environment's connection, when it last answered, its engine, how many workloads run and its tags, and sorts by any column. Your choice and the sort are kept for you in this browser.

Docker pages (Containers, Images, Compose Stacks, Hosts, Terminals and Registries pulls) only list Docker environments. Clusters appear under **Environments** and the **Kubernetes** page. Until one is connected, Containers, Images, Networks, Volumes, Hosts and Compose Stacks say so and offer administrators **Add Environment**, the same form as the top bar's; the Kubernetes page offers **Connect Cluster**.

## The words WeManageIt uses

| Word | What it is |
| --- | --- |
| **Environment** | One engine you manage, such as Docker on a Server or a Kubernetes cluster. Containers and Stacks run on it. |
| **Server** | A machine with the WeManageIt agent on it, which connects out to WeManageIt. |
| **Host** | The machine under an engine: its system, hardware, disks and network, rather than its containers. |
| **Fleet** | A group of environments that you deploy to, run jobs on and check as one. |
| **Inventory** | One list of everything WeManageIt knows, from Servers to domains: how it relates, who owns it and how critical it is. |

Each of these pages says the same at its top.

## Setup for This Page

Pages that need something first show a checklist called **Setup for This Page**. On Compose Stacks it is called **Deploy a
Stack From Git**, and on a website **Publish Setup For** and the site's name. It is about that page alone; the
[Setup Checklist](ONBOARDING.md) in Help is the one for the whole of WeManageIt.

Each step is **Done**, **To Do**, **Recommended**, **Waiting** for an earlier step, or **Not Known** when it could not be
read. **Take Me There** opens the screen where the step is done and keeps the resource you came from: Back Up This Server
opens **Backups > Policies**, and a new policy starts with that Server. Close a checklist to keep it closed in this
browser. It folds up when every step that the page needs is done.

| Where | What it covers |
| --- | --- |
| Environments, **Setup for This Environment** on a Docker environment's card | Engine, agent, metrics, backup policy |
| Backups > Overview | Repository, policy, first backup, restore test, recovery objectives, recovery drill |
| Compose Stacks | Docker environment, Git repository, a Stack from it |
| Notifications | Channel, route, who it sends to, a delivered message |
| A database's page | Reaching it, monitoring login, first sample, permissions |
| Sites | Repository, Server, container and image, address to check, previews |
| Infrastructure as Code, and each project | Runner image, project, environment, Credential, first plan, webhook |
| AI Overview | Kill switch, the Use AI right, provider, permission rules, first question |

An empty page also says which kind of empty it is. **Not Set Up** lists the steps. **Set Up, Nothing Found** means
WeManageIt looked and there is nothing to show.

## Standard and asynchronous agents

A **standard** agent (the default, Portainer's "Edge Standard") holds a long poll to Core, so operations reach it at once.

A busy or briefly unreachable Core does not lose an operation. If a current agent never received an operation, Core offers it again within seconds; the agent starts an operation only once Core has confirmed it, so an operation is not run twice. An agent older than this cannot safely be offered an operation again: if it does not confirm one within 150 seconds, the operation fails and says its outcome is unknown, and upgrading the agent avoids this. If the agent stops reporting on an operation for 150 seconds (it was restarted, or lost its connection to Core), the operation fails with a message that says its outcome is unknown: it may have run partly or fully, so check the server before running it again. Until the agent reports on it, or for 150 seconds, the same operation on that server waits instead of starting alongside it. Terminals open again on their own; they have no lease.

An **asynchronous** agent (`-async -checkin 30s…24h`, Portainer's "Edge Async") connects only to check in. Each check-in uploads a snapshot:

- Docker `version`, `info`, containers and images, plus a host usage sample;
- in Kubernetes mode, the cluster version, nodes, namespaces and pods.

Between check-ins the agent is **asleep**:

- **Reads** answer from the snapshot. Container and image lists, environment health and the cluster overview show it with its time. Monitoring records the usage sample from each check-in.
- **Live requests** from the UI or API, such as starting a container, logs, inspection, terminals or host browsing, fail at once. The message gives the check-in interval and when the next check-in is due. Core also asks the agent to stay connected after that check-in, so retrying then works live.
- **Executions** (deploys, pulls, Procedures, schedules, GitOps automation) **wait** for the next check-in and then run live. Their usual timeouts apply.
- **Wake** on the Servers page (operators and administrators) or `POST /api/agents/{id}/wake` asks the agent to stay connected after its next check-in.

When the agent wakes, it serves live like a standard agent. It goes back to sleep after two minutes without work, counted from when it wakes or from the end of the last operation, whichever is later: an operation that runs longer, such as a large image pull, keeps it awake.

Async agents count as online until a check-in is overdue (twice the interval plus a minute). Restarting an agent without `-async` returns it to standard mode.

## Kubernetes

Kubernetes environments show health (nodes, CPU and memory capacity, running pods) and an overview: version, nodes with readiness, roles, kubelet version and capacity, namespaces, and pod phases for up to 2000 pods. What you can see and manage in a connected cluster is described in [Kubernetes](KUBERNETES.md).

**Direct connections** need the API server's HTTPS address and either a bearer token (for example a service account token) or a client certificate and key. The cluster CA is optional when the server uses a publicly trusted certificate. Certificate verification cannot be turned off. Credentials are encrypted and never returned.

**Kubeconfig import** reads a kubeconfig, lists its contexts and imports one after the cluster answers with its credentials. Only that context's credentials are stored, and the file itself is not kept. Some contexts can't be imported, and the reason is shown:

- **Exec or auth-provider plugins** (`aws eks get-token`, `gke-gcloud-auth-plugin`, `kubelogin`): Core cannot run them. Connect the cluster as a managed cluster instead, or use a service account token.
- **Credentials or CA given as file paths:** embed them with `kubectl config view --minify --flatten --raw`.
- **`insecure-skip-tls-verify`, proxies and basic authentication.**

**Managed clusters** (EKS, AKS, GKE) are connected with the provider's own credentials, stored encrypted. Core reads the cluster's API address and CA from the provider and signs in with short-lived tokens, the way each provider's own tools do:

- **Amazon EKS:** an AWS access key and the region. The cluster token is a presigned STS `GetCallerIdentity` request for the cluster (as `aws eks get-token` makes), renewed every 14 minutes; map the key's IAM identity to a Kubernetes group with an EKS access entry.
- **Azure AKS:** a service principal (tenant, client ID and secret) and the subscription and resource group, for clusters with Entra ID integration. Core gets Entra ID tokens for the AKS server application and for Azure Resource Manager.
- **Google GKE:** a service account JSON key, the project and the region or zone. Core signs a JWT for a Google OAuth access token.

The cluster's **Platform** panel then shows the provider's state, the control plane version, offered upgrades and node pools, and cluster administrators can start control plane and node pool upgrades. See [Kubernetes](KUBERNETES.md#platform-and-lifecycle).

**Talos clusters from Sidero Omni:** connect Omni with its address and a service account key, then create clusters from Omni machine classes. WeManageIt connects each cluster as a Kubernetes environment when Omni reports it ready. See [Kubernetes](KUBERNETES.md#talos-clusters-from-sidero-omni).

For the dashboard the account needs read access to nodes, namespaces, pods, workloads, Services, EndpointSlices, Ingresses, ConfigMaps, Secrets, claims and volumes. A matching ClusterRole (without Secrets) is in the agent manifest.

**Kubernetes agent:** for clusters Core cannot reach, run the agent inside the cluster:

1. Use the agent image published by the GitLab release pipeline (`<registry>/<project>/agent:<version>`, matching Core's version), or build it from `Dockerfile.agent`. See [Releases](RELEASES.md).
2. In `deploy/kubernetes-agent.yaml`, set the image, your Core address, a cluster name, and an onboarding key from **Servers**.
3. Apply it with `kubectl apply -f deploy/kubernetes-agent.yaml`, then approve the cluster in **Servers** unless the key approves new servers at once ([Approval](AGENT-SETUP.md#approval)).

What the agent does and is allowed to do:

- **Enrollment:** it enrolls like any server, and its environment is a Kubernetes cluster.
- **Requests:** it serves only read-only (`GET`) requests to `/version`, `/api` and `/apis`. It uses its service account token, which it re-reads on every request because tokens rotate, and the ClusterRole only grants `get`, `list` and `watch`, and leaves out Secrets.
- **Pod setup:** it runs as a non-root user with a read-only root filesystem and no capabilities, and keeps its identity on a small persistent volume.
- **Intermittent links:** add `-async` and `-checkin=5m` to the arguments.

To protect a cluster's persistent volumes with CSI snapshots, restore drills and restores, see [Kubernetes volume protection](KUBERNETES-PROTECTION.md).

## In the desktop app

The desktop app's **Environments** page connects environments the same ways: the agent install command (shown once), a Docker engine, a Kubernetes API, an imported kubeconfig, or a managed EKS, AKS or GKE cluster. Editing, security restrictions, details and Sidero Omni's connection and new Talos clusters are in the app as well. Forgetting an environment opens the browser. See [the desktop app](DESKTOP.md).

## API

- `GET /api/environments` includes each environment's `kind` (`docker` or `kubernetes`) and, for agents, `connection` (mode, check-in interval, snapshot time, asleep).
- `POST /api/environments` with `kind: "kubernetes"` creates a direct cluster connection (`tls.token`, or `tls.certificate` and `tls.key`, plus optional `tls.ca`).
- `POST /api/kubeconfig/contexts` and `POST /api/kubeconfig/import`.
- `GET /api/environments/{id}/kubernetes` returns the overview.
- `GET /api/agents` includes `mode`, `checkinSeconds`, `snapshotAt` and `asleep`.
- `POST /api/agents/{id}/wake`.

See the [OpenAPI contract](openapi.json).

## Not included

- Portainer Agent protocol compatibility (WMI-0319).
- Writing to clusters through the agent.
- Edge stacks and Edge jobs.

## Verification

- `internal/agent` `TestAsyncAgent` runs a real enrolled agent over TLS in async mode against a fake engine. It covers:
  - check-in snapshots, and reads answered while asleep without touching the engine;
  - live requests failing fast with the schedule and waking the agent, then running live;
  - sleeping again when idle;
  - an execution waiting for the check-in, explicit wake, and check-in hooks.
- `TestKubernetesAgent` runs the agent in Kubernetes and async mode against a fake API server with a service account token and CA. It covers:
  - enrollment as a Kubernetes environment;
  - the overview served from the snapshot while asleep;
  - live reads inside executions, token rotation, and unsafe paths rejected.
- `TestKubernetesManifest` keeps the manifest read-only and consistent with the agent's flags.
- `internal/modules/kubernetes` tests kubeconfig parsing, for usable and unusable contexts, and resource quantities.
- `internal/server` `TestConnectionMethods` covers:
  - kubeconfig context listing and import, with credential and plugin failures;
  - token connections and validation, credentials never listed, and the kind kept on update;
  - cluster health and overview, and Docker features refusing clusters;
  - async servers listed online and asleep, fail-fast messages that request a wake, the wake endpoint, and audits.
- `web/tests/connections.mjs` (`npm run test:connections`) covers:
  - token connection and kubeconfig import, with unusable contexts explained;
  - the cluster page, Docker pages excluding clusters, viewer access, and the 390px layout.

Live acceptance (`CONN-LIVE`) still requires:

- async agents over real intermittent links;
- the Kubernetes agent image in real clusters (k3s, EKS, GKE, AKS) with rotating service account tokens;
- kubeconfig files from managed providers;
- managed clusters connected with EKS access keys, AKS service principals and GKE service account keys, and their upgrades;
- Talos clusters provisioned through a real Sidero Omni instance.

## Desktop app

The desktop app shows Connections as the web does: resources, credentials and types with their searches, New Resource, New Credential, Test Connection and editing a resource's typed fields are native, and secret fields are never sent to it. Deleting a credential, OAuth2 Connect, Reconnect and Disconnect, and editing a workspace's own types (the schema editor) open the browser.
