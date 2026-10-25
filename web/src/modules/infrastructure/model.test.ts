import type { MonitoringAlert } from "../../lib/api";
import { assert, test } from "../observe/lib/testing";
import { navTitle, pageTitle } from "../../lib/workspaces";
import {
  filterServers,
  freshness,
  itemHref,
  serverHealth,
  type InfrastructureItem,
  type InfrastructureServer,
} from "./model";

const item = (over: Partial<InfrastructureItem>): InfrastructureItem => ({
  id: "x",
  source: "alert",
  category: "Server",
  level: "warning",
  title: "",
  detail: "",
  environmentId: "env-1",
  environment: "alpha",
  resourceKind: "environment",
  resourceId: "env-1",
  resourceName: "alpha",
  page: "Servers",
  incident: null,
  at: "2026-10-25T10:00:00Z",
  ...over,
});

const server = (over: Partial<InfrastructureServer>): InfrastructureServer => ({
  environmentId: "env-1",
  name: "alpha",
  tags: [],
  supported: true,
  latest: {
    at: "2026-10-25T10:00:00Z",
    cpu: 20,
    memoryUsed: 1,
    memoryTotal: 2,
    diskUsed: 1,
    diskTotal: 2,
    disks: [],
  },
  lastAttempt: null,
  lastError: "",
  thresholds: {
    cpuWarning: 80,
    cpuCritical: 95,
    memoryWarning: 85,
    memoryCritical: 95,
    diskWarning: 80,
    diskCritical: 90,
  },
  alerts: [],
  kind: "docker",
  agent: {
    online: true,
    lastSeen: "2026-10-25T10:00:00Z",
    mode: "standard",
    approved: true,
    revoked: false,
  },
  ...over,
});

test("each warning links to the page that handles it", () => {
  assert.equal(itemHref(item({ source: "threshold" }), false), "#Monitoring");
  assert.equal(itemHref(item({ source: "agent" }), false), "#server/env-1");
  assert.equal(
    itemHref(
      item({ resourceKind: "container", resourceId: "env-1/web app" }),
      false,
    ),
    "#container/env-1/web%20app",
  );
  assert.equal(
    itemHref(
      item({
        resourceKind: "container",
        resourceId: "env-1/web",
        category: "Kubernetes",
      }),
      false,
    ),
    "#Kubernetes",
  );
  assert.equal(
    itemHref(item({ resourceKind: "stack", resourceId: "s-1" }), false),
    "#stack/s-1",
  );
  assert.equal(
    itemHref(item({ resourceKind: "swarm", resourceId: "w" }), false),
    "#Docker%20Swarm",
  );
  assert.equal(
    itemHref(item({ source: "image-updates" }), false),
    "#Image%20updates",
  );
});

test("failed deployments open the execution for administrators only", () => {
  const failed = item({
    source: "deployment",
    resourceKind: "stack",
    resourceId: "s-1",
    jobId: "j-1",
  });
  assert.equal(itemHref(failed, true), "#Executions?run=j-1");
  assert.equal(itemHref(failed, false), "#stack/s-1");
  assert.equal(
    itemHref({ ...failed, resourceKind: "", resourceId: "" }, false),
    "#server/env-1",
  );
});

test("server health puts an offline agent before its usage", () => {
  const critical: MonitoringAlert[] = [
    {
      id: 1,
      environmentId: "env-1",
      environment: "alpha",
      resource: "cpu",
      level: "critical",
      value: 99,
      threshold: 95,
      startedAt: "",
      resolvedAt: null,
    },
  ];
  assert.equal(serverHealth(server({})).label, "Healthy");
  assert.equal(serverHealth(server({ alerts: critical })).label, "Critical");
  const offline = server({
    alerts: critical,
    agent: { ...server({}).agent!, online: false },
  });
  assert.equal(serverHealth(offline).label, "Offline");
  assert.equal(
    serverHealth(server({ agent: null, supported: false })).label,
    "Direct connection",
  );
  assert.equal(
    serverHealth(server({ agent: null, kind: "kubernetes", supported: false }))
      .label,
    "Cluster",
  );
  const list = [server({}), offline, server({ alerts: critical, name: "c" })];
  assert.equal(filterServers(list, "all").length, 3);
  assert.equal(filterServers(list, "offline").length, 1);
  assert.equal(filterServers(list, "attention").length, 2);
});

test("freshness counts seconds, then minutes", () => {
  const at = "2026-10-25T10:00:00Z",
    t = new Date(at).getTime();
  assert.equal(freshness(at, t + 4000), "4s ago");
  assert.equal(freshness(at, t - 4000), "0s ago");
  assert.equal(freshness(at, t + 125000), "2 min ago");
});

test("the sidebar names the page Overview; its title is Title Case", () => {
  assert.equal(navTitle("Infrastructure overview"), "Overview");
  assert.equal(pageTitle("Infrastructure overview"), "Infrastructure Overview");
  assert.equal(navTitle("Actions"), "Scripts");
  assert.equal(navTitle("Image updates"), "Image Updates");
});
