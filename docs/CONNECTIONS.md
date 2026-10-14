# Connection methods

WeManageIt reaches environments in several ways. Source product names identify requirements; this is not Portainer or Komodo protocol compatibility.

| Method | Use it for | Set up |
|---|---|---|
| Local socket | Docker on the Core host | `unix:///var/run/docker.sock` |
| Docker over TLS | A remote Docker API secured with client certificates | **Environments → Connect environment → Docker engine** |
| Standard agent | Linux servers; the agent connects out to Core and stays connected | [AGENT-SETUP.md](AGENT-SETUP.md) |
| **Async agent** (Edge Async) | Servers on intermittent, metered or outbound-only links | Agent with `-async -checkin 5m` |
| **Kubernetes API** | A cluster reachable from Core | **Connect environment → Kubernetes API** (address, CA, token or client certificate) |
| **Kubeconfig import** | The same, from an existing kubeconfig | **Connect environment → Import kubeconfig** |
| **Kubernetes agent** | A cluster Core cannot reach directly | `deploy/kubernetes-agent.yaml` |

Docker pages (Containers, Images, Compose stacks, Hosts, Terminals and Registries pulls) only list Docker environments. Clusters appear under **Environments** and the **Kubernetes** page.

## Standard and asynchronous agents

A **standard** agent (the default, Portainer's "Edge Standard") holds a long poll to Core, so operations reach it at once.

An **asynchronous** agent (`-async -checkin 30s…24h`, Portainer's "Edge Async") connects only to check in. Each check-in uploads a snapshot:

- Docker `version`, `info`, containers and images, plus a host usage sample;
- in Kubernetes mode, the cluster version, nodes, namespaces and pods.

Between check-ins the agent is **asleep**:

- **Reads** answer from the snapshot. Container and image lists, environment health and the cluster overview show it with its time. Monitoring records the usage sample from each check-in.
- **Live requests** from the UI or API, such as starting a container, logs, inspection, terminals or host browsing, fail at once. The message gives the check-in interval and when the next check-in is due. Core also asks the agent to stay connected after that check-in, so retrying then works live.
- **Executions** (deploys, pulls, Procedures, schedules, GitOps automation) **wait** for the next check-in and then run live. Their usual timeouts apply.
- **Wake** on the Servers page (operators and administrators) or `POST /api/agents/{id}/wake` asks the agent to stay connected after its next check-in.

When the agent wakes, it serves live like a standard agent. It goes back to sleep after two minutes without work.

Async agents count as online until a check-in is overdue (twice the interval plus a minute). Restarting an agent without `-async` returns it to standard mode.

## Kubernetes

Kubernetes environments show health (nodes, CPU and memory capacity, running pods) and an overview: version, nodes with readiness, roles, kubelet version and capacity, namespaces, and pod phases for up to 2000 pods. What you can see and manage in a connected cluster is described in [Kubernetes](KUBERNETES.md).

**Direct connections** need the API server's HTTPS address and either a bearer token (for example a service account token) or a client certificate and key. The cluster CA is optional when the server uses a publicly trusted certificate. Certificate verification cannot be turned off. Credentials are encrypted and never returned.

**Kubeconfig import** reads a kubeconfig, lists its contexts and imports one after the cluster answers with its credentials. Only that context's credentials are stored, and the file itself is not kept. Some contexts can't be imported, and the reason is shown:

- **Exec or auth-provider plugins** (`aws eks get-token`, `gke-gcloud-auth-plugin`): Core cannot run them. Use a service account token instead.
- **Credentials or CA given as file paths:** embed them with `kubectl config view --minify --flatten --raw`.
- **`insecure-skip-tls-verify`, proxies and basic authentication.**

For the dashboard the account needs read access to nodes, namespaces, pods, workloads, Services, EndpointSlices, Ingresses, ConfigMaps, Secrets, claims and volumes. A matching ClusterRole (without Secrets) is in the agent manifest.

**Kubernetes agent:** for clusters Core cannot reach, run the agent inside the cluster:

1. Use the agent image published by the GitLab release pipeline (`<registry>/<project>/agent:<version>`, matching Core's version), or build it from `Dockerfile.agent`. See [Releases](RELEASES.md).
2. In `deploy/kubernetes-agent.yaml`, set the image, your Core address, a cluster name, and an onboarding key from **Servers**.
3. Apply it with `kubectl apply -f deploy/kubernetes-agent.yaml`.

What the agent does and is allowed to do:

- **Enrollment:** it enrolls like any server, and its environment is a Kubernetes cluster.
- **Requests:** it serves only read-only (`GET`) requests to `/version`, `/api` and `/apis`. It uses its service account token, which it re-reads on every request because tokens rotate, and the ClusterRole only grants `get`, `list` and `watch`, and leaves out Secrets.
- **Pod setup:** it runs as a non-root user with a read-only root filesystem and no capabilities, and keeps its identity on a small persistent volume.
- **Intermittent links:** add `-async` and `-checkin=5m` to the arguments.

To protect a cluster's persistent volumes with CSI snapshots, restore drills and restores, see [Kubernetes volume protection](KUBERNETES-PROTECTION.md).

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
- Kubernetes management beyond the overview: workloads, Helm, namespaces, RBAC and the other Kubernetes items.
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
- kubeconfig files from managed providers.
