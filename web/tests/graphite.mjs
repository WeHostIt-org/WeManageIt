// Visual evidence for the Graphite evolution: starts a disposable server
// with a stand-in Docker engine (two Compose stacks and a standalone
// container), then captures the same routes, viewports, themes and reading
// settings on every run, so before/after images match.
//
//   WMI_BASE_URL=http://127.0.0.1:18081 WMI_SERVER_EXECUTABLE=... \
//   WMI_FIXTURE_CERT=... WMI_FIXTURE_KEY=... GRAPHITE_OUT=dir \
//   node tests/graphite.mjs
//
// GRAPHITE_SHOTS limits the run to a comma-separated list of shot names.
// No real infrastructure is touched: the engine answers reads only.
import { chromium } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import crypto from "node:crypto";
import path from "node:path";

const base = process.env.WMI_BASE_URL;
const out = process.env.GRAPHITE_OUT;
if (!base || !out) throw new Error("Set WMI_BASE_URL and GRAPHITE_OUT");
fs.mkdirSync(out, { recursive: true });
const only = (process.env.GRAPHITE_SHOTS || "").split(",").filter(Boolean);

let server,
  token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) =>
      reject(new Error(`Server exited ${code}: ${output}`)),
    );
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}

// The stand-in engine: commerce (api, worker, database), observability
// (prometheus, grafana) and a standalone container.
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");
const now = Math.floor(Date.now() / 1000);
const container = (
  id,
  name,
  image,
  state,
  status,
  project,
  service,
  ports = [],
) => ({
  Id: id.repeat(64).slice(0, 64),
  Names: ["/" + name],
  Image: image,
  ImageID: "sha256:" + id.repeat(64).slice(0, 64),
  State: state,
  Status: status,
  Created: now - 46 * 60,
  Ports: ports,
  Labels: project
    ? {
        "com.docker.compose.project": project,
        "com.docker.compose.service": service,
        "com.docker.compose.project.working_dir": "/srv/" + project,
        "com.docker.compose.project.config_files":
          "/srv/" + project + "/compose.yaml",
      }
    : {},
  NetworkSettings: {
    Networks: {
      [project ? project + "_default" : "bridge"]: {
        IPAddress: "172.20.0." + (id.charCodeAt(0) % 200),
      },
    },
  },
  Mounts:
    project === "commerce" && service === "database"
      ? [
          {
            Type: "volume",
            Name: "commerce_data",
            Destination: "/var/lib/postgresql/data",
            RW: true,
          },
        ]
      : [],
});
const containers = [
  container(
    "a1",
    "commerce-api-1",
    "ghcr.io/example/api:2.8.1",
    "running",
    "Up 46 minutes (healthy)",
    "commerce",
    "api",
    [{ PrivatePort: 8080, PublicPort: 8080, IP: "127.0.0.1", Type: "tcp" }],
  ),
  container(
    "b2",
    "commerce-worker-1",
    "ghcr.io/example/worker:2.8.1",
    "running",
    "Up 46 minutes (healthy)",
    "commerce",
    "worker",
  ),
  container(
    "c3",
    "commerce-database-1",
    "postgres:17",
    "running",
    "Up 46 minutes (healthy)",
    "commerce",
    "database",
    [{ PrivatePort: 5432, Type: "tcp" }],
  ),
  container(
    "d4",
    "observability-prometheus-1",
    "prom/prometheus:v3.1.0",
    "running",
    "Up 3 days",
    "observability",
    "prometheus",
    [{ PrivatePort: 9090, PublicPort: 9090, IP: "127.0.0.1", Type: "tcp" }],
  ),
  container(
    "e5",
    "observability-grafana-1",
    "grafana/grafana:11.4.0",
    "exited",
    "Exited (1) 2 hours ago",
    "observability",
    "grafana",
  ),
  container(
    "f6",
    "backup-sidecar",
    "restic/restic:0.18.1",
    "running",
    "Up 18 days",
    "",
    "",
  ),
];
const inspect = (c) => ({
  Id: c.Id,
  Name: c.Names[0],
  Created: new Date((now - 46 * 60) * 1000).toISOString(),
  State: {
    Status: c.State,
    Running: c.State === "running",
    StartedAt: new Date((now - 46 * 60) * 1000).toISOString(),
    ExitCode: c.State === "running" ? 0 : 1,
    Health: c.Status.includes("healthy") ? { Status: "healthy" } : undefined,
  },
  RestartCount: 0,
  Image: c.ImageID,
  Config: {
    Image: c.Image,
    Labels: c.Labels,
    Env: ["APP_ENV=production", "DATABASE_PASSWORD=redacted"],
    Cmd: ["serve"],
  },
  HostConfig: {
    RestartPolicy: { Name: "unless-stopped" },
    Memory: 1073741824,
    NanoCpus: 2000000000,
    PortBindings: {},
  },
  NetworkSettings: c.NetworkSettings,
  Mounts: c.Mounts,
});
const unknown = new Set();
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = req.url.split("?")[0].replace(/^\/v[0-9.]+/, "");
  const send = (body, status = 200) => {
    res.writeHead(status);
    res.end(JSON.stringify(body));
  };
  if (req.method !== "GET" && req.method !== "HEAD")
    return send({ message: "read-only fixture" }, 405);
  if (route === "/_ping") return res.end("OK");
  if (route === "/version")
    return send({
      ApiVersion: "1.47",
      Version: "27.4.1",
      Os: "linux",
      Arch: "amd64",
    });
  if (route === "/info")
    return send({
      Name: "edge-01",
      ServerVersion: "27.4.1",
      OperatingSystem: "Debian GNU/Linux 12 (bookworm)",
      OSType: "linux",
      KernelVersion: "6.1.0-28-amd64",
      Architecture: "x86_64",
      NCPU: 8,
      MemTotal: 34359738368,
      Containers: containers.length,
      ContainersRunning: containers.filter((c) => c.State === "running").length,
      Driver: "overlay2",
      LoggingDriver: "json-file",
      CgroupDriver: "systemd",
      CgroupVersion: "2",
      DockerRootDir: "/var/lib/docker",
    });
  if (route === "/containers/json") return send(containers);
  const m = /^\/containers\/([^/]+)\/(json|stats|logs|top)$/.exec(route);
  if (m) {
    const c = containers.find(
      (c) => c.Id.startsWith(m[1]) || c.Names[0] === "/" + m[1],
    );
    if (!c) return send({ message: "No such container" }, 404);
    if (m[2] === "json") return send(inspect(c));
    if (m[2] === "stats")
      return send({
        read: new Date().toISOString(),
        cpu_stats: {
          cpu_usage: { total_usage: 2e9 },
          system_cpu_usage: 4e10,
          online_cpus: 8,
        },
        precpu_stats: {
          cpu_usage: { total_usage: 1.9e9 },
          system_cpu_usage: 3.9e10,
        },
        memory_stats: { usage: 432013312, limit: 1073741824, stats: {} },
      });
    if (m[2] === "logs") {
      res.setHeader("Content-Type", "text/plain");
      return res.end("");
    }
    return send({ Titles: ["PID", "CMD"], Processes: [["1", "serve"]] });
  }
  if (route === "/images/json")
    return send(
      [...new Set(containers.map((c) => c.Image))].map((tag, i) => ({
        Id: "sha256:" + String(i).repeat(64),
        RepoTags: [tag],
        Created: now - 86400 * (i + 1),
        Size: 120e6 + i * 1e7,
        Containers: 1,
      })),
    );
  if (route === "/networks")
    return send([
      {
        Id: "n".repeat(64),
        Name: "commerce_default",
        Driver: "bridge",
        Scope: "local",
        Created: new Date().toISOString(),
        Labels: {},
        IPAM: { Config: [{ Subnet: "172.20.0.0/16" }] },
      },
    ]);
  if (route === "/volumes")
    return send({
      Volumes: [
        {
          Name: "commerce_data",
          Driver: "local",
          Mountpoint: "/var/lib/docker/volumes/commerce_data/_data",
          Labels: { "com.docker.compose.project": "commerce" },
          Scope: "local",
          CreatedAt: new Date().toISOString(),
        },
      ],
    });
  if (route === "/system/df")
    return send({ LayersSize: 2.1e9, Images: [], Containers: [], Volumes: [] });
  unknown.add(route);
  send({ message: "not in fixture" }, 404);
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

// A read-only Kubernetes API stand-in: two nodes, and a shop namespace with
// a crash-looping Deployment and a Helm-managed StatefulSet.
const kube = {
  "/version": { gitVersion: "v1.31.2", platform: "linux/amd64" },
  "/api/v1/nodes": {
    items: [
      {
        metadata: {
          name: "cp-1",
          labels: { "node-role.kubernetes.io/control-plane": "" },
        },
        status: {
          capacity: { cpu: "4", memory: "8Gi" },
          conditions: [{ type: "Ready", status: "True" }],
          nodeInfo: {
            kubeletVersion: "v1.31.2",
            osImage: "Ubuntu 24.04.1 LTS",
            architecture: "amd64",
            containerRuntimeVersion: "containerd://1.7.22",
          },
        },
      },
      {
        metadata: {
          name: "worker-1",
          labels: { "node-role.kubernetes.io/worker": "" },
        },
        status: {
          capacity: { cpu: "8", memory: "32Gi" },
          conditions: [{ type: "Ready", status: "True" }],
          nodeInfo: {
            kubeletVersion: "v1.31.2",
            osImage: "Ubuntu 24.04.1 LTS",
            architecture: "amd64",
            containerRuntimeVersion: "containerd://1.7.22",
          },
        },
      },
    ],
  },
  "/api/v1/namespaces": {
    items: [
      { metadata: { name: "default" } },
      { metadata: { name: "kube-system" } },
      { metadata: { name: "shop" } },
    ],
  },
  "/api/v1/pods": {
    items: [
      { status: { phase: "Running" } },
      { status: { phase: "Running" } },
      { status: { phase: "Running" } },
    ],
  },
  "/apis/apps/v1/namespaces/shop/deployments": {
    items: [
      {
        metadata: {
          name: "web",
          namespace: "shop",
          annotations: { "deployment.kubernetes.io/revision": "7" },
          creationTimestamp: "2026-10-01T09:00:00Z",
        },
        spec: {
          replicas: 2,
          selector: { matchLabels: { app: "web" } },
          template: {
            spec: { containers: [{ image: "ghcr.io/example/web:2.8.1" }] },
          },
        },
        status: {
          replicas: 2,
          readyReplicas: 1,
          updatedReplicas: 2,
          availableReplicas: 1,
          conditions: [
            {
              type: "Available",
              status: "False",
              reason: "MinimumReplicasUnavailable",
              message: "Deployment does not have minimum availability.",
            },
          ],
        },
      },
    ],
  },
  "/apis/apps/v1/namespaces/shop/deployments/web": {
    metadata: {
      name: "web",
      namespace: "shop",
      annotations: { "deployment.kubernetes.io/revision": "7" },
      creationTimestamp: "2026-10-01T09:00:00Z",
    },
    spec: {
      replicas: 2,
      selector: { matchLabels: { app: "web" } },
      template: {
        spec: { containers: [{ image: "ghcr.io/example/web:2.8.1" }] },
      },
    },
    status: {
      readyReplicas: 1,
      updatedReplicas: 2,
      availableReplicas: 1,
      conditions: [
        {
          type: "Available",
          status: "False",
          reason: "MinimumReplicasUnavailable",
          message: "Deployment does not have minimum availability.",
        },
      ],
    },
  },
  "/apis/apps/v1/namespaces/shop/statefulsets": {
    items: [
      {
        metadata: {
          name: "db",
          namespace: "shop",
          labels: { "app.kubernetes.io/managed-by": "Helm" },
          annotations: { "meta.helm.sh/release-name": "shop-db" },
          creationTimestamp: "2026-09-20T09:00:00Z",
        },
        spec: {
          replicas: 1,
          selector: { matchLabels: { app: "db" } },
          template: { spec: { containers: [{ image: "postgres:17" }] } },
        },
        status: {
          readyReplicas: 1,
          updatedReplicas: 1,
          availableReplicas: 1,
          currentRevision: "db-5d8",
        },
      },
    ],
  },
  "/apis/apps/v1/namespaces/shop/daemonsets": { items: [] },
  "/api/v1/namespaces/shop/pods": {
    items: [
      {
        metadata: {
          name: "web-7c9-abcde",
          labels: { app: "web" },
          ownerReferences: [
            { kind: "ReplicaSet", name: "web-7c9", controller: true },
          ],
          creationTimestamp: "2026-10-12T06:00:00Z",
        },
        spec: {
          nodeName: "worker-1",
          containers: [{ name: "web", image: "ghcr.io/example/web:2.8.1" }],
        },
        status: {
          phase: "Running",
          containerStatuses: [
            {
              name: "web",
              ready: true,
              restartCount: 0,
              state: { running: {} },
            },
          ],
        },
      },
      {
        metadata: {
          name: "web-7c9-fghij",
          labels: { app: "web" },
          ownerReferences: [
            { kind: "ReplicaSet", name: "web-7c9", controller: true },
          ],
          creationTimestamp: "2026-10-12T06:00:00Z",
        },
        spec: {
          nodeName: "worker-1",
          containers: [{ name: "web", image: "ghcr.io/example/web:2.8.1" }],
        },
        status: {
          phase: "Running",
          containerStatuses: [
            {
              name: "web",
              ready: false,
              restartCount: 4,
              state: { waiting: { reason: "CrashLoopBackOff" } },
              lastTerminationState: {
                terminated: { reason: "Error", exitCode: 1 },
              },
            },
          ],
        },
      },
      {
        metadata: {
          name: "db-0",
          labels: { app: "db" },
          ownerReferences: [
            { kind: "StatefulSet", name: "db", controller: true },
          ],
          creationTimestamp: "2026-09-20T09:00:00Z",
        },
        spec: {
          nodeName: "worker-1",
          containers: [{ name: "db", image: "postgres:17" }],
        },
        status: {
          phase: "Running",
          containerStatuses: [
            {
              name: "db",
              ready: true,
              restartCount: 0,
              state: { running: {} },
            },
          ],
        },
      },
    ],
  },
  "/api/v1/namespaces/shop/pods/web-7c9-fghij": {
    metadata: {
      name: "web-7c9-fghij",
      labels: { app: "web" },
      ownerReferences: [
        { kind: "ReplicaSet", name: "web-7c9", controller: true },
      ],
      creationTimestamp: "2026-10-12T06:00:00Z",
    },
    spec: {
      nodeName: "worker-1",
      containers: [
        {
          name: "web",
          image: "ghcr.io/example/web:2.8.1",
          resources: {
            requests: { cpu: "100m", memory: "128Mi" },
            limits: { memory: "256Mi" },
          },
        },
      ],
    },
    status: {
      phase: "Running",
      podIP: "10.42.1.17",
      qosClass: "Burstable",
      conditions: [
        { type: "Ready", status: "False", reason: "ContainersNotReady" },
        { type: "PodScheduled", status: "True" },
      ],
      containerStatuses: [
        {
          name: "web",
          imageID: "ghcr.io/example/web@sha256:7f92aa41bd",
          ready: false,
          restartCount: 4,
          state: { waiting: { reason: "CrashLoopBackOff" } },
          lastTerminationState: {
            terminated: { reason: "Error", exitCode: 1 },
          },
        },
      ],
    },
  },
  "/api/v1/namespaces/shop/services": {
    items: [
      {
        metadata: { name: "web" },
        spec: {
          type: "ClusterIP",
          selector: { app: "web" },
          ports: [{ port: 80, protocol: "TCP" }],
        },
      },
    ],
  },
  "/apis/networking.k8s.io/v1/namespaces/shop/ingresses": {
    items: [
      {
        metadata: { name: "web" },
        spec: {
          ingressClassName: "nginx",
          rules: [{ host: "shop.example.com" }],
        },
      },
    ],
  },
  "/api/v1/namespaces/shop/persistentvolumeclaims": {
    items: [
      {
        metadata: { name: "data-db-0" },
        spec: { storageClassName: "longhorn" },
        status: { phase: "Bound", capacity: { storage: "10Gi" } },
      },
    ],
  },
  "/api/v1/namespaces/shop/events": {
    items: [
      {
        type: "Warning",
        reason: "BackOff",
        message:
          "Back-off restarting failed container web in pod web-7c9-fghij",
        count: 12,
        lastTimestamp: new Date(Date.now() - 120000).toISOString(),
      },
    ],
  },
};
const cluster = https.createServer({ key, cert: certificate }, (req, res) => {
  const route = req.url.split("?")[0];
  if (req.headers.authorization !== "Bearer graphite-token") {
    res.writeHead(401);
    return res.end('{"message":"Unauthorized"}');
  }
  if (route.endsWith("/log")) {
    res.setHeader("Content-Type", "text/plain");
    return res.end(
      new URL(req.url, "https://x").searchParams.get("previous") === "true"
        ? "2026-10-12T09:58:01.000000000Z panic: DATABASE_URL is not set\n"
        : "2026-10-12T10:00:01.000000000Z starting web 2.8.1\n2026-10-12T10:00:02.000000000Z panic: DATABASE_URL is not set\n",
    );
  }
  res.setHeader("Content-Type", "application/json");
  const body =
    kube[route] ??
    (route.match(
      /\/namespaces\/[a-z-]+\/(deployments|statefulsets|daemonsets|services|pods|persistentvolumeclaims|ingresses|events)$/,
    )
      ? { items: [] }
      : null);
  if (!body) {
    res.writeHead(404);
    return res.end('{"message":"not found"}');
  }
  res.end(JSON.stringify(body));
});
await new Promise((resolve) => cluster.listen(0, "127.0.0.1", resolve));

// A read-only Proxmox Backup Server stand-in.
// (now is the engine fixture's epoch seconds.)
const pbsData = {
  "/api2/json/version": { version: "3.4", release: "1" },
  "/api2/json/admin/datastore": [
    { store: "main", comment: "Primary SSD pool" },
    { store: "offsite" },
  ],
  "/api2/json/status/datastore-usage": [
    {
      store: "main",
      total: 4 * 2 ** 40,
      used: 1.6 * 2 ** 40,
      avail: 2.4 * 2 ** 40,
    },
    {
      store: "offsite",
      total: 8 * 2 ** 40,
      used: 3.1 * 2 ** 40,
      avail: 4.9 * 2 ** 40,
    },
  ],
  "/api2/json/admin/datastore/main/gc": {
    "pending-bytes": 48 * 2 ** 30,
    "removed-bytes": 12 * 2 ** 30,
  },
  "/api2/json/admin/datastore/offsite/gc": {
    "pending-bytes": 0,
    "removed-bytes": 0,
  },
  "/api2/json/admin/datastore/main/namespace": [{ ns: "" }, { ns: "prod" }],
  "/api2/json/admin/datastore/offsite/namespace": [{ ns: "" }],
  "/api2/json/admin/datastore/main/snapshots": [
    {
      "backup-type": "vm",
      "backup-id": "100",
      "backup-time": now - 86400,
      owner: "root@pam",
      size: 34 * 2 ** 30,
      verification: { state: "ok" },
    },
    {
      "backup-type": "vm",
      "backup-id": "100",
      "backup-time": now - 3600,
      owner: "root@pam",
      size: 35 * 2 ** 30,
      protected: true,
    },
    {
      "backup-type": "ct",
      "backup-id": "105",
      "backup-time": now - 7200,
      owner: "root@pam",
      size: 4 * 2 ** 30,
      verification: { state: "ok" },
    },
  ],
  "/api2/json/admin/datastore/main/snapshots?ns=prod": [
    {
      "backup-type": "vm",
      "backup-id": "200",
      "backup-time": now - 5400,
      owner: "backup@pbs",
      size: 120 * 2 ** 30,
      verification: { state: "failed" },
    },
  ],
  "/api2/json/admin/datastore/offsite/snapshots": [
    {
      "backup-type": "vm",
      "backup-id": "100",
      "backup-time": now - 86400,
      owner: "root@pam",
      size: 34 * 2 ** 30,
      verification: { state: "ok" },
    },
  ],
  "/api2/json/admin/verify": [
    {
      id: "verify-main",
      store: "main",
      schedule: "daily",
      "last-run-state": "OK",
      "last-run-endtime": now - 20000,
      "next-run": now + 60000,
    },
  ],
  "/api2/json/admin/prune": [
    {
      id: "prune-main",
      store: "main",
      schedule: "hourly",
      "last-run-state": "OK",
      "last-run-endtime": now - 1200,
      "next-run": now + 2400,
    },
  ],
  "/api2/json/admin/sync": [
    {
      id: "sync-offsite",
      store: "offsite",
      remote: "pbs-main",
      schedule: "daily",
      "last-run-state": "connection reset",
      "last-run-endtime": now - 30000,
      "next-run": now + 56000,
    },
  ],
};
const pbsServer = https.createServer({ key, cert: certificate }, (req, res) => {
  if (req.method !== "GET") {
    res.writeHead(405);
    return res.end("{}");
  }
  if (
    req.headers.authorization !==
    "PBSAPIToken=graphite@pbs!audit:graphite-secret"
  ) {
    res.writeHead(401);
    return res.end('{"data":null}');
  }
  const body =
    pbsData[req.url] ??
    pbsData[
      req.url.split("?")[0] +
        (req.url.includes("?") ? "?" + req.url.split("?")[1] : "")
    ];
  res.setHeader("Content-Type", "application/json");
  if (body === undefined) {
    res.writeHead(404);
    return res.end('{"data":null}');
  }
  res.end(JSON.stringify({ data: body }));
});
await new Promise((resolve) => pbsServer.listen(0, "127.0.0.1", resolve));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 900 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("graphite-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("graphite-evidence-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.waitForLoadState("networkidle");
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  const edge = await api("/environments", "POST", {
    name: "edge-01",
    endpoint: `https://127.0.0.1:${engine.address().port}`,
    tags: ["production", "east"],
    tls: { ca: certificate, certificate, key },
  });
  // An engine nobody answers, for the unreachable state.
  await api("/environments", "POST", {
    name: "edge-02",
    endpoint: "https://127.0.0.1:9",
    tags: ["staging"],
    tls: { ca: certificate, certificate, key },
  });
  const edgeId = edge.id;
  const pbs = await api("/pbs", "POST", {
    name: "pbs-01",
    url: `https://127.0.0.1:${pbsServer.address().port}`,
    tokenId: "graphite@pbs!audit",
    tokenSecret: "graphite-secret",
    fingerprint: crypto
      .createHash("sha256")
      .update(new crypto.X509Certificate(certificate).raw)
      .digest("hex"),
  });
  await api(`/pbs/${pbs.id}/discover`, "POST");
  const k8s = await api("/environments", "POST", {
    name: "cluster-east",
    kind: "kubernetes",
    endpoint: `https://127.0.0.1:${cluster.address().port}`,
    tags: ["production"],
    tls: { ca: certificate, token: "graphite-token" },
  });
  const stackIds = {};
  for (const [name, definition] of [
    [
      "commerce",
      'services:\n  api:\n    image: ghcr.io/example/api:2.8.1\n    ports: ["127.0.0.1:8080:8080"]\n  worker:\n    image: ghcr.io/example/worker:2.8.1\n  database:\n    image: postgres:17\n    volumes: [commerce_data:/var/lib/postgresql/data]\nvolumes:\n  commerce_data: {}\n',
    ],
    [
      "observability",
      "services:\n  prometheus:\n    image: prom/prometheus:v3.1.0\n  grafana:\n    image: grafana/grafana:11.4.0\n",
    ],
  ]) {
    const saved = await api("/stacks", "POST", {
      environmentId: edgeId,
      name,
      definition,
    });
    stackIds[name] = saved.id;
  }
  // Identity: an OIDC provider that reports groups, and role mappings.
  await api("/authentication/settings", "PUT", {
    publicURL: "https://manage.example.org",
    registration: false,
    approval: true,
  });
  const corp = await api("/authentication/providers", "POST", {
    name: "Corp SSO",
    kind: "oidc",
    issuer: "https://login.example.org/realms/corp",
    clientId: "wemanageit",
    enabled: false,
    directory: { groups: "groups" },
  });
  for (const rule of [
    {
      group: "7f3c2a10-platform-ops",
      role: "operator",
      note: "Platform operations",
    },
    { group: "1b9e4d22-support", role: "viewer", note: "Support desk" },
    {
      group: "c04aa7e1-platform-admins",
      role: "admin",
      allowAdmin: true,
      note: "Break-glass group, reviewed quarterly",
    },
  ])
    await api("/authentication/mappings", "POST", {
      providerId: corp.id,
      ...rule,
    });

  // Automation: an Action with inputs and a Flow with an approval branch.
  const action = await api("/actions", "POST", {
    name: "safe-update",
    description: "Update a workload after verifying its latest backup",
    runtime: "deno",
    script: `export async function main(target: string, imageDigest: string, dryRun = true) {
  const backup = await wmi.backupRecoveryPoints();
  if (!backup.policies.length) throw new Error("A verified backup is required");
  console.log("Updating", target, "to", imageDigest, dryRun ? "(dry run)" : "");
  return { target, imageDigest, dryRun };
}
`,
    arguments: {},
    version: 0,
  });
  await api(`/actions/${action.id}/draft`, "PUT", {
    name: "safe-update",
    description: "Update a workload after verifying its latest backup",
    runtime: "deno",
    script: `export async function main(target: string, imageDigest: string, dryRun = true) {
  const backup = await wmi.backupRecoveryPoints();
  if (!backup.policies.length) throw new Error("A verified backup is required");
  console.log("Updating", target, "to", imageDigest, dryRun ? "(dry run)" : "");
  return { target, imageDigest, dryRun, changes: dryRun ? [] : ["image"] };
}
`,
    arguments: {},
    version: action.version,
  });
  await api("/flows", "POST", {
    name: "release-commerce",
    description: "Build, approve and roll out the commerce stack",
    definition: {
      value: {
        modules: [
          {
            id: "build",
            summary: "Build image",
            value: {
              type: "rawscript",
              language: "deno",
              content:
                "export function main() { return { digest: 'sha256:4f2a' }; }",
            },
          },
          {
            id: "checks",
            summary: "Checks",
            value: {
              type: "branchall",
              parallel: true,
              branches: [
                {
                  summary: "Scan image",
                  modules: [
                    {
                      id: "scan",
                      summary: "Scan image",
                      value: {
                        type: "rawscript",
                        language: "deno",
                        content:
                          "export function main() { return { critical: 0 }; }",
                      },
                    },
                  ],
                },
                {
                  summary: "Verify backup",
                  modules: [
                    {
                      id: "backup",
                      summary: "Verify backup",
                      value: {
                        type: "rawscript",
                        language: "deno",
                        content:
                          "export function main() { return { verified: true }; }",
                      },
                    },
                  ],
                },
              ],
            },
          },
          {
            id: "approve",
            summary: "Release approval",
            value: { type: "identity" },
            suspend: {
              timeout: 3600,
              description: "Approve the production rollout",
              user_auth_required: true,
            },
          },
          {
            id: "rollout",
            summary: "Roll out",
            value: {
              type: "rawscript",
              language: "deno",
              content:
                "export function main(digest: string) { return { rolledOut: digest }; }",
              input_transforms: {
                digest: { type: "javascript", expr: "results.build.digest" },
              },
            },
            retry: { constant: { attempts: 2, seconds: 30 } },
          },
        ],
      },
    },
  });
  fs.writeFileSync(
    path.join(out, "fixture.json"),
    JSON.stringify({ edgeId, stackIds }, null, 2),
  );

  const appearance = (a = {}) => ({
    theme: "dark",
    contrast: "standard",
    textSize: 16,
    readingSpacing: false,
    underlineLinks: true,
    reduceMotion: true,
    ...a,
  });
  const shots = [
    { name: "overview", hash: "Overview" },
    { name: "environments", hash: "Environments" },
    { name: "servers", hash: "Servers" },
    { name: "hosts", hash: "Hosts" },
    { name: "containers", hash: "Containers" },
    { name: "stacks", hash: "Compose stacks" },
    { name: "monitoring", hash: "Monitoring" },
    { name: "backups", hash: "Backups" },
    { name: "vulnerabilities", hash: "Vulnerabilities" },
    { name: "security", hash: "Security" },
    { name: "pangolin", hash: "Pangolin" },
    { name: "actions", hash: "Actions" },
    { name: "flows", hash: "Flows" },
    { name: "settings", hash: "Settings" },
    {
      name: "containers-light",
      hash: "Containers",
      appearance: { theme: "light" },
    },
    {
      name: "containers-contrast",
      hash: "Containers",
      appearance: { contrast: "more" },
    },
    {
      name: "containers-large",
      hash: "Containers",
      appearance: { textSize: 28, readingSpacing: true },
    },
    {
      name: "overview-mobile",
      hash: "Overview",
      viewport: { width: 390, height: 844 },
    },
    {
      name: "containers-mobile",
      hash: "Containers",
      viewport: { width: 390, height: 844 },
    },
    {
      name: "stacks-mobile",
      hash: "Compose stacks",
      viewport: { width: 390, height: 844 },
    },
    ...JSON.parse(process.env.GRAPHITE_EXTRA || "[]").map((s) => ({
      ...s,
      hash: s.hash
        .replaceAll("{edge}", edgeId)
        .replaceAll("{k8s}", k8s.id)
        .replace(/\{stack:(\w+)\}/g, (_, n) => stackIds[n]),
    })),
  ].filter((s) => !only.length || only.includes(s.name));

  const report = [];
  for (const shot of shots) {
    const view = await browser.newContext({
      viewport: shot.viewport || { width: 1440, height: 900 },
      storageState: await context.storageState(),
    });
    await view.addInitScript(
      (a) => localStorage.setItem("wmi.appearance", JSON.stringify(a)),
      appearance(shot.appearance),
    );
    const p = await view.newPage();
    const pageErrors = [];
    p.on("pageerror", (e) => pageErrors.push(e.message));
    await p.goto(
      base + "/#" + encodeURIComponent(shot.hash).replaceAll("%2F", "/"),
    );
    await p.waitForLoadState("networkidle");
    for (const [pattern, body] of Object.entries(shot.mocks ?? {}))
      await p.route(new RegExp(pattern), (route) =>
        route.fulfill({
          contentType: "application/json",
          body: JSON.stringify(body),
        }),
      );
    if (shot.mocks) await p.reload();
    if (shot.tab) {
      await p.getByRole("tab", { name: shot.tab }).click();
      await p.waitForLoadState("networkidle");
    }
    for (const name of [shot.click ?? []].flat()) {
      await p
        .getByRole("button", { name })
        .nth(shot.clickIndex ?? 0)
        .click();
      await p.waitForLoadState("networkidle");
    }
    await p.waitForTimeout(600);
    const overflow = await p.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    await p.screenshot({
      path: path.join(out, shot.name + ".png"),
      fullPage: true,
    });
    report.push({
      shot: shot.name,
      hash: shot.hash,
      viewport: shot.viewport || { width: 1440, height: 900 },
      appearance: appearance(shot.appearance),
      horizontalOverflow: overflow,
      // Data mocked in the browser for this shot, by API path.
      mocked: Object.keys(shot.mocks ?? {}),
      errors: pageErrors,
    });
    await view.close();
  }
  fs.writeFileSync(
    path.join(out, "report.json"),
    JSON.stringify(
      { shots: report, unknownEngineRoutes: [...unknown] },
      null,
      2,
    ),
  );
  console.log(`captured ${report.length} shots into ${out}`);
  for (const r of report)
    if (r.horizontalOverflow > 0 || r.errors.length)
      console.log(
        `${r.shot}: overflow ${r.horizontalOverflow}px, errors ${r.errors.join("; ")}`,
      );
  if (unknown.size)
    console.log("engine routes not in fixture:", [...unknown].join(", "));
  if (errors.length) console.log("setup page errors:", errors.join("; "));
} finally {
  await browser.close();
  engine.close();
  cluster.close();
  pbsServer.close();
  server?.kill();
}
