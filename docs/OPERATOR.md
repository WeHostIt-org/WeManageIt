# Kubernetes operator

In Kubernetes, the [instance configuration](CONFIGURATION.md) can be a custom resource. The operator (`wmi operator`) applies it to Core, applies it again whenever it changes, and periodically corrects drift. It reports the outcome in the resource's status. The resource is managed with `kubectl`, Argo CD or Flux like any other manifest.

```yaml
apiVersion: wemanageit.io/v1
kind: WeManageIt
metadata:
  name: production
spec:
  core:
    url: https://wemanageit.wemanageit.svc:8080
    apiKeySecretRef: {name: wemanageit-api-key, key: key}
    caSecretRef: {name: wemanageit-ca, key: ca.pem}   # optional
  prune: false
  config:
    executions: {concurrency: 4, timeoutMinutes: 60}
    serviceLogs: {retentionDays: 14}
    workerGroups:
      - name: gpu
        tags: [gpu]
        concurrency: 2
```

- `spec.config` is the `spec` of an instance configuration document: `general`, `executions`, `serviceLogs`, `monitoring` and `workerGroups`. Sections left out are not managed. `prune: true` deletes worker groups it does not list.
- `spec.core.apiKeySecretRef` names a Secret in the resource's namespace. It holds an **administrator API key** (create one under **Security & Access → Security → API Keys** with the administrator role). `caSecretRef` names Core's certificate authority when Core serves a certificate from its own authority (**Settings → Security → HTTPS Certificate**).
- `kubectl get wemanageits` shows each resource's Core, whether it applied, and the outcome ("applied 3 changes", "Core already matches the configuration", or why it failed). The full outcome is in `status.conditions` (type `Applied`), along with `status.observedGeneration` and `status.lastApplied`.

## Install

```sh
kubectl apply -f deploy/operator/crd.yaml -f deploy/operator/operator.yaml
kubectl create secret generic wemanageit-api-key --from-literal=key=wmk_…
kubectl apply -f deploy/operator/example.yaml   # after editing it
```

The operator runs `/usr/local/bin/wmi operator` from the server image as a non-root user with a read-only root filesystem. Its service account may:

- read WeManageIt resources and the Secrets in its namespace
- patch the resources' status

It watches its own namespace. To watch every namespace, give it `--namespace '*'` and turn the Role into a ClusterRole with a ClusterRoleBinding.

| Flag | Default | |
|---|---|---|
| `--interval` | 30s | How often to look for changed resources. |
| `--resync` | 10m | How often to apply unchanged resources again, undoing changes made in the UI. Set it high to allow manual changes. |
| `--namespace` | the pod's own | A namespace, or `*` for all. |
| `--once` | | Reconcile once and exit, for CI jobs. |
| `--kube-url`, `--kube-token-file` | | Reach a cluster from outside it. |

## How it works

The operator lists resources every interval. It applies a resource when its generation differs from its observed generation, or when its last apply is older than the resync interval. The status records that time, so a restarted operator does not apply everything again at once.

It reads the API key Secret and calls Core's `POST /api/instance/config/apply`, so each change is validated and audited in Core as made by the key's owner. Then it patches the status. A change Core refuses marks the resource `Applied=False` with Core's reason, and the resource is tried again at the next interval.

The operator talks to Kubernetes over plain REST with its service account token, so it carries no Kubernetes client library. It uses no leader election: run one replica.

## Verification

`internal/server` `TestKubernetesOperator` reconciles a resource from a fake Kubernetes API into a real Core. It covers:

- the service account token and the API key Secret
- the configuration applied
- the status merge-patched with the observed generation and condition
- an unchanged resource skipped, including after a restart
- a refused configuration reported as `ApplyFailed`

`TestOperatorManifests` checks that the CRD, Role, RoleBinding, Deployment and example fit together. Live acceptance in a real cluster is tracked as `OPERATOR-LIVE`.
