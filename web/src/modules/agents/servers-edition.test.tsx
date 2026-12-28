// WeRecoverIt's reduced Servers page (lib/edition backupServers): each
// card shows the Server's connection and backups, the Server's page is
// about its protection, and the key dialogs leave out uptime and Docker.
// Every other edition, the full one included, keeps the usual page.
import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  backupServers,
  editionFromStatus,
  fullEdition,
} from "../../lib/edition";
import {
  KeyOptions,
  SavedKeyHelp,
  ServerCard,
  type CardActions,
  type Host,
} from "./ServerCard";
import { RecoverServerView } from "./RecoverServer";
import type { ServerBackupDetail } from "./serverBackup";

const edition = (id: string) =>
  editionFromStatus({
    edition: id,
    product: "We" + id + "It",
    family: "WeManageIt",
    modules: ["agents", "environments"],
  });

const none = () => {};
const actions: CardActions = {
  onApprove: none,
  onOpen: none,
  onEdit: none,
  onAgentOptions: none,
  onSSH: none,
  onWake: none,
  onRevoke: none,
  onBackUp: none,
  onFailure: none,
};

const host = (over: Partial<Host> = {}): Host => ({
  id: "s1",
  name: "files-02",
  tags: ["production"],
  online: true,
  revoked: false,
  lastSeen: "2026-12-04T10:00:00Z",
  certificateExpires: "2027-02-02T00:00:00Z",
  kind: "docker",
  mode: "standard",
  checkinSeconds: 300,
  snapshotAt: null,
  asleep: false,
  transport: "mtls",
  approved: true,
  pendingTags: [],
  fingerprint: "abcdef0123456789",
  recovery: false,
  requireMtls: true,
  mtlsSeen: "2026-12-01T00:00:00Z",
  trustMode: "pinned",
  trustProblem: null,
  options: ["backups", "machine-backups"],
  ...over,
});

const run = {
  policyId: "p1",
  policy: "Nightly Files",
  status: "failed",
  error: "repository is full",
  jobId: "job-1",
  startedAt: "2026-12-04T01:30:00Z",
  finishedAt: "2026-12-04T01:34:00Z",
};

const backup = (
  over: Partial<ServerBackupDetail> = {},
): ServerBackupDetail => ({
  environmentId: "s1",
  server: "files-02",
  status: "failed",
  lastRun: run,
  lastSuccess: "2026-12-02T01:34:00Z",
  nextRun: "2026-12-05T01:30:00Z",
  policies: [
    {
      id: "p1",
      name: "Nightly Files",
      enabled: true,
      sources: [{ name: "share", kind: "path", paths: ["/srv/share"] }],
      schedule: "30 1 * * *",
      timezone: "UTC",
      nextRun: "2026-12-05T01:30:00Z",
      retention: { daily: 14 },
      destinations: [{ repositoryId: "r1", name: "offsite-a" }],
      lastRun: run,
      lastSuccess: "2026-12-02T01:34:00Z",
    },
    {
      id: "p2",
      name: "Weekly Image",
      enabled: true,
      sources: [{ name: "machine", kind: "machine", mode: "filesystem" }],
      schedule: "0 3 * * 0",
      timezone: "UTC",
      nextRun: "2026-12-06T03:00:00Z",
      retention: { weekly: 4 },
      destinations: [{ repositoryId: "r2", name: "local-nas" }],
      lastRun: {
        ...run,
        policyId: "p2",
        policy: "Weekly Image",
        status: "succeeded",
        error: "",
      },
      lastSuccess: "2026-11-29T03:12:00Z",
    },
  ],
  recoveryPoints: 14,
  newestPoint: "2026-12-02T01:34:00Z",
  staleHours: 48,
  points: [
    {
      id: "sn1",
      snapshot: "0123abcd",
      time: "2026-12-02T01:34:00Z",
      policyId: "p1",
      policy: "Nightly Files",
      repositoryId: "r1",
      repository: "offsite-a",
      host: "files-02",
      paths: ["/srv/share"],
      bytes: 18_200_000_000,
    },
  ],
  ...over,
});

const card = (reduced: boolean, h: Host, b?: ServerBackupDetail) =>
  renderToStaticMarkup(
    <ServerCard
      h={h}
      admin
      reduced={reduced}
      backup={b}
      sshCertificates={false}
      actions={actions}
    />,
  );

test("only WeRecoverIt takes the reduced Servers page", () => {
  assert.ok(backupServers(edition("backup")));
  for (const e of [
    fullEdition,
    edition("status"),
    edition("observe"),
    edition("vulnerabilities"),
  ])
    assert.ok(!backupServers(e), e.id);
});

test("other editions keep the usual Server card", () => {
  const html = card(false, host({ mode: "async", asleep: true }), backup());
  for (const text of [
    "View Containers",
    "Runs",
    "Docker host",
    "Last snapshot",
    "Wake",
  ])
    assert.ok(html.includes(text), text);
  for (const text of [
    "Back Up Now",
    "Backup Failed",
    "View Failure",
    "Backups</h4>",
    "Policies",
  ])
    assert.ok(!html.includes(text), text);
});

test("WeRecoverIt's card shows connection and backups", () => {
  const html = card(true, host(), backup());
  for (const text of [
    "Online",
    "Backup Failed",
    "Back Up Now",
    "View Failure",
    "Change Agent Options",
    "Revoke",
    "Last backup",
    "failed: repository is full",
    "Last success",
    "Next backup",
    "2 policies",
    "Recovery points",
    "Certificate expires",
    "Reaches Core over",
  ])
    assert.ok(html.includes(text), text);
  for (const text of [
    "View Containers",
    "View Cluster",
    "Runs",
    "Docker host",
    "Last snapshot",
    "Wake",
  ])
    assert.ok(!html.includes(text), text);
  // Back Up Now comes first, before Edit.
  assert.ok(html.indexOf("Back Up Now") < html.indexOf("Edit Server"));
});

test("an offline async Server can be woken, not backed up now", () => {
  const html = card(
    true,
    host({ online: false, mode: "async" }),
    backup({
      status: "overdue",
      lastRun: { ...run, status: "succeeded", error: "" },
    }),
  );
  assert.ok(html.includes("Offline"));
  assert.ok(html.includes("Backup Overdue"));
  assert.ok(html.includes("Wake"));
  assert.ok(html.includes("Waiting for the Server to connect"));
  assert.ok(!html.includes("Back Up Now"));
});

test("a Server waiting for approval says no policy covers it", () => {
  const html = card(
    true,
    host({ approved: false, pendingTags: ["web"] }),
    backup({
      status: "unprotected",
      policies: [],
      lastRun: null,
      lastSuccess: null,
    }),
  );
  assert.ok(html.includes("Approve"));
  assert.ok(html.includes("No policy covers this Server"));
  assert.ok(html.includes("After approval, add it to a policy"));
  assert.ok(!html.includes("Back Up Now"));
  assert.ok(!html.includes("Not Backed Up"));
});

test("WeRecoverIt's key dialogs leave out uptime and Docker", () => {
  const usual = renderToStaticMarkup(<KeyOptions reduced={false} />),
    reduced = renderToStaticMarkup(<KeyOptions reduced />);
  assert.ok(usual.includes("uptime vantage points"));
  assert.ok(!reduced.includes("uptime"));
  assert.ok(reduced.includes("without approval"));
  const help = (r: boolean) =>
    renderToStaticMarkup(
      <SavedKeyHelp reduced={r} core="https://core.example.com" />,
    );
  assert.ok(help(false).includes("Docker Engine"));
  assert.ok(help(false).includes("kubernetes-agent.yaml"));
  const backupHelp = help(true);
  for (const text of [
    "wemanageit-agent -core https://core.example.com -backups",
    "-machine-backups",
    "-async -checkin 5m",
  ])
    assert.ok(backupHelp.includes(text), text);
  for (const text of ["Docker", "Kubernetes", "kubernetes"])
    assert.ok(!backupHelp.includes(text), text);
});

const page = (h: Host, b: ServerBackupDetail | null, admin = true) =>
  renderToStaticMarkup(
    <RecoverServerView
      name="files-02"
      crumbs={[{ label: "Servers" }, { label: "files-02" }]}
      host={h}
      backup={b}
      admin={admin}
      actions={{
        onBackUp: none,
        onEdit: none,
        onRevoke: none,
        onAgentOptions: none,
        onJob: none,
        onRestore: none,
        onBackups: none,
      }}
    />,
  );

test("WeRecoverIt's Server page is about its protection", () => {
  const html = page(host(), backup());
  for (const text of [
    "Online",
    "Backup Failed",
    "Back Up Now",
    "Backup Summary",
    "Last Backup",
    "Last Success",
    "Next Backup",
    "Recovery points",
    "The Last Backup Failed",
    "View Failure",
    "Open Repository",
    "offsite-a",
    "Restore",
    "Policies Covering This Server",
    "Nightly Files",
    "Weekly Image",
    "Paths /srv/share",
    "Machine image",
    "keep 14 daily",
    "Add to a Policy",
    "Agent Options",
    "Machine Images",
    "Backup Commands",
    "Connection and Trust",
    "Mutual TLS",
    "No trust problems",
  ])
    assert.ok(html.includes(text), text);
  for (const text of [
    "Resource Use",
    "Server Facts",
    "CPU",
    "Memory",
    "Workloads",
    "Unknown",
  ])
    assert.ok(!html.includes(text), text);
});

test("an offline Server's page has no Back Up Now and shows trust problems", () => {
  const html = page(
    host({
      online: false,
      trustProblem: { issuer: "Example CA", at: "2026-12-01T00:00:00Z" },
    }),
    backup(),
  );
  assert.ok(!html.includes("Back Up Now</button>"));
  assert.ok(
    html.includes("Agent Can&#x27;t Verify Core&#x27;s Certificate") ||
      html.includes("Agent Can’t Verify Core’s Certificate"),
  );
  assert.ok(html.includes("Example CA"));
});
