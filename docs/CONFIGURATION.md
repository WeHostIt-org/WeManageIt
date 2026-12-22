# Configuration as code

Core's instance and worker configuration can live in one YAML document, kept in Git and reviewed like code. You can export it, see what a document would change, and apply it. Applying goes through the same API operations as the UI, so every change is validated, audited and versioned as if an administrator had made it there.

```yaml
apiVersion: wemanageit.io/v1
kind: Instance
spec:
  general:
    instanceName: WeManageIt
    refreshSeconds: 15
    logsRole: operator
  executions:
    concurrency: 4
    timeoutMinutes: 30
    coreTags: ["", "core"]
    retentionDays: 30
  serviceLogs:
    retentionDays: 14
  monitoring:
    intervalSeconds: 60
    retentionDays: 30
  workerGroups:
    - name: gpu
      description: GPU machines
      tags: [gpu]
      concurrency: 2
      initScript: |
        apt-get install -y ffmpeg
      autoscale:
        enabled: true
        min: 0
        max: 4
        actionId: 6c1f…   # the Action that starts and stops workers
```

| Section | Fields | Same as |
|---|---|---|
| `general` | `instanceName`, `refreshSeconds`, `allowContainerRemoval`, `logsRole`, `inspectRole`, `maskEnvironment`, `quickAccessLimit`, `healthTimeoutSeconds`, `healthRetrySeconds`, `healthRetryMaxSeconds` | Settings → General → Workspace (name, refresh, the [health check](LIVE-UPDATES.md#environment-health) limits and the [Quick Access](QUICK-ACCESS.md) limit) and Settings → People & Access → Container Access (the rest) |
| `executions` | `concurrency`, `timeoutMinutes`, `paused`, `coreTags`, `retentionDays`, `problemRetentionDays` | Automation → Executions → Queue Settings ([Jobs](JOBS.md)) |
| `serviceLogs` | `retentionDays` | Overview → Service Logs |
| `monitoring` | `intervalSeconds`, `retentionDays` | Infrastructure → Monitoring → Collection and Retention |
| `workerGroups` | `name`, `description`, `tags`, `concurrency`, `dedicated`, `initScript`, `periodicScript`, `periodicMinutes`, `autoscale` | Automation → Workers ([Workers](WORKERS.md)) |

Rules:

- **A section left out is not managed.** A field left out of a section keeps its current value. Documents carry no version numbers; applying reads the current ones.
- **Worker groups** listed are created or updated by name. Groups the document does not list are kept, unless you **prune**, which deletes them.
- **Secrets are never part of the document.** Worker group tokens are issued in the UI or the API, and shown once.
- Unknown sections or fields, a wrong `apiVersion` or `kind`, and unnamed or repeated worker groups are refused, with every problem listed. Nothing is changed.
- Applying runs settings first, then worker groups created, updated and deleted. A change the API refuses, such as a worker group with 99 runs at once, is reported with its error, and the others still apply.

## From the command line

```sh
wmi instance export --out instance.yaml
wmi instance plan -f instance.yaml [--prune] [--json]
wmi instance apply -f instance.yaml [--prune] --yes
```

`plan` lists each change field by field (`concurrency: 2 → 4`). `apply` shows the plan, and changes nothing without `--yes`. It exits with status 1 when anything was refused or not applied. Use `-f -` to read the document from standard input. The API key needs the administrator role. See [Command-line client](CLI.md).

In CI, run `wmi instance plan` on merge requests and `wmi instance apply --yes` on the main branch.

## In the UI and the API

**Settings → General → Configuration as Code** downloads the current document (**Download Configuration**). You can also paste one, **Plan** it, and **Apply** it.

The API is:

- `GET /api/instance/config` returns `{document}`; add `format=yaml` for the YAML itself.
- `POST /api/instance/config/plan` and `POST /api/instance/config/apply` take `{document, prune}` and return the plan. They answer 400 with `problems`, and 422 when apply has refused changes.

Applying is recorded in Activity as `instance.config.apply`, beside the record of each change.

## Workers

A worker's own settings can be a YAML file too: `wmi-worker --config worker.yaml`, or `WMI_WORKER_CONFIG`. See [Workers](WORKERS.md#configuration-file).

The bundled runner is configured by the environment, not by instance configuration: Core's `RUNNER_TOKEN_FILE` (the shared group token, which Core writes when the file is missing; Core creates the reserved `wmi-runner` group from it) and `RUNNER_TRUST_DIR` (where Core writes its authority for the runner), and the runner's `WMI_URL` (`RUNNER_CORE_URL` in `compose.yaml`), `WMI_WORKER_TOKEN_FILE`, `WMI_CA_FILE` and `WMI_WORKER_SANDBOX=process`. The **Default Docker Server for Container Runtimes** is an instance setting (`PUT /api/actions/placement`). See [The bundled runner](WORKERS.md#the-bundled-runner).

## Kubernetes

In Kubernetes, the same configuration can be a `WeManageIt` custom resource that the operator applies and keeps applied. See [Kubernetes operator](OPERATOR.md).
