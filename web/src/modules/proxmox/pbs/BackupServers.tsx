import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import RowMenu, { type RowAction } from "../../../components/RowMenu";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../../components/workspace";
import { GuestBackups } from "../GuestBackups";
import type { Inventory } from "../model";
import {
  bytes,
  confirmFor,
  download,
  emptyInput,
  inputOf,
  inputProblem,
  migrationNote,
  pluginNote,
  rows,
  stateTone,
  text,
  type CallResult,
  type PBSEvent,
  type PBSHandler,
  type PBSInput,
  type PBSMigration,
  type PBSServer,
  type Row,
} from "./model";

type Cluster = { id: string; name: string };

// Column is one column of an operation's table; render shows a cell other
// than as plain text.
type Column = {
  key: string;
  label: string;
  render?: (r: Row) => ReactNode;
};

// Act is an operation offered on a row.
type Act = {
  label: string;
  handler: string;
  args: (r: Row) => Row;
  danger?: boolean;
  show?: (r: Row) => boolean;
};

type Run = (handler: string, args: Row, title: string) => Promise<void>;

const date = (v: unknown) =>
  v ? <Ago at={String(v)} /> : <span className="muted">—</span>;
const state = (key: string) => (r: Row) => (
  <Status tone={stateTone(r[key])}>{text(r[key])}</Status>
);
const size = (key: string) => (r: Row) => bytes(r[key]);

// BackupServers is Proxmox Backup Server, built into the Proxmox area:
// servers read with an API token and a pinned certificate, their
// datastores, snapshots, jobs, tasks, access, notifications and the server
// itself. A server only reads until its Allow changes is on.
export default function BackupServers() {
  const [servers, setServers] = useState<PBSServer[] | null>(null),
    [handlers, setHandlers] = useState<Record<string, PBSHandler>>({}),
    [clusters, setClusters] = useState<Cluster[]>([]),
    [migration, setMigration] = useState<PBSMigration | null>(null),
    [selected, setSelected] = useState(""),
    [editing, setEditing] = useState<PBSServer | null | undefined>(undefined),
    [tab, setTab] = useState("overview"),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [shown, setShown] = useState<{ title: string; body: string } | null>(null),
    [asking, setAsking] = useState<{
      handler: string;
      args: Row;
      want: string;
      title: string;
    } | null>(null),
    [version, setVersion] = useState(0);
  async function load() {
    try {
      const [list, hs, m] = await Promise.all([
        api<PBSServer[]>("/proxmox-pbs"),
        api<PBSHandler[]>("/proxmox-pbs-handlers"),
        api<PBSMigration>("/proxmox-pbs-migration").catch(() => null),
      ]);
      setServers(list);
      setHandlers(Object.fromEntries(hs.map((h) => [h.name, h])));
      setMigration(m);
      if (!list.find((s) => s.id === selected)) setSelected(list[0]?.id ?? "");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Cluster[]>("/proxmox")
      .then(setClusters)
      .catch(() => setClusters([]));
  }, []);
  useLive(["api:/proxmox-pbs"], load);
  const current = servers?.find((s) => s.id === selected);

  async function send(handler: string, args: Row, title: string, confirm = "") {
    if (!current) return;
    setError("");
    try {
      const { result } = await api<{ result: CallResult }>(
        `/proxmox-pbs/${current.id}/call/${handler}`,
        "POST",
        { args, confirm },
      );
      setVersion((v) => v + 1);
      if (Array.isArray(result)) return;
      if (result.file) download(result.file);
      if (result.secret)
        setShown({ title: result.secret.label, body: result.secret.value });
      else if (typeof result.text === "string")
        setShown({
          title,
          body: result.text,
        });
      if (typeof result.message === "string") setNotice(result.message);
    } catch (e) {
      setError(message(e));
    }
  }
  // run asks for the typed confirmation a destructive change needs, then
  // runs it.
  const run: Run = async (handler, args, title) => {
    const want = confirmFor(handlers[handler], args);
    if (want) {
      setAsking({ handler, args, want, title });
      return;
    }
    await send(handler, args, title);
  };

  const note = migrationNote(migration);
  const done = pluginNote(migration);
  return (
    <>
      <SectionTitle
        helpDoc="pbs"
        eyebrow="BACKUP"
        title="Proxmox Backup Server"
        description="Backup servers' datastores, snapshots, jobs and tasks, read with a scoped API token. A server only reads until Allow changes is on."
      />
      <div className="toolbar">
        {servers && servers.length > 0 && (
          <select
            aria-label="Backup server"
            value={selected}
            onChange={(e) => setSelected(e.target.value)}
          >
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        )}
        {current && (
          <>
            <button
              onClick={async () => {
                setError("");
                try {
                  const r = await api<{ message: string }>(
                    `/proxmox-pbs/${current.id}/test`,
                    "POST",
                  );
                  setNotice(r.message);
                } catch (e) {
                  setError(message(e));
                }
                void load();
              }}
            >
              <RefreshCw size={16} />
              Test Connection
            </button>
            <button
              className="icon-button"
              aria-label={"Edit " + current.name}
              onClick={() => setEditing(current)}
            >
              <Pencil size={16} />
            </button>
            <button
              className="icon-button"
              aria-label={"Remove " + current.name}
              onClick={async () => {
                if (
                  !(await confirmAction({
                    title: `Remove Backup Server “${current.name}” From WeManageIt?`,
                    body: "Nothing changes on the backup server.",
                    confirmLabel: "Remove Backup Server",
                    danger: true,
                  }))
                )
                  return;
                await api(`/proxmox-pbs/${current.id}`, "DELETE");
                setSelected("");
                void load();
              }}
            >
              <Trash2 size={16} />
            </button>
          </>
        )}
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add Backup Server
        </button>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {note && (
        <div className="notice" role="note">
          <p>{note}</p>
          <button
            onClick={async () => {
              try {
                const r = await api<{ carried: number; lines: string[] }>(
                  "/proxmox-pbs-migration",
                  "POST",
                );
                setShown({
                  title: "Carried Over",
                  body: r.lines.join("\n") || "Nothing to carry over.",
                });
              } catch (e) {
                setError(message(e));
              }
              void load();
            }}
          >
            Carry Over Now
          </button>
        </div>
      )}
      {done && (
        <p className="help-text" role="status">
          {done}
        </p>
      )}
      {servers?.length === 0 && !note && (
        <Empty
          title="No Backup Servers Yet"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              Add Backup Server
            </button>
          }
        >
          Add a Proxmox Backup Server with an API token.
        </Empty>
      )}
      {current && (
        <>
          {(current.checkError || current.pollError) && (
            <p className="notice" role="note">
              {current.pollError || current.checkError}
            </p>
          )}
          {!current.allowChanges && (
            <p className="help-text">
              This server only reads. Turn on Allow changes in its settings to
              run jobs, verify, prune or change its configuration.
            </p>
          )}
          <Tabs
            label={`${current.name} sections`}
            tabs={[
              { id: "overview", label: "Overview" },
              { id: "datastores", label: "Datastores" },
              { id: "snapshots", label: "Snapshots" },
              { id: "jobs", label: "Jobs" },
              { id: "tasks", label: "Tasks" },
              { id: "remotes", label: "Remotes" },
              { id: "tape", label: "Tape" },
              { id: "access", label: "Access" },
              { id: "notifications", label: "Notifications" },
              { id: "server", label: "Server" },
              { id: "events", label: "Events" },
              { id: "console", label: "API Console" },
            ]}
            active={tab}
            onChange={setTab}
          >
            <Sections
              key={current.id + tab + version}
              tab={tab}
              server={current}
              run={run}
              onShow={setShown}
              onError={setError}
            />
          </Tabs>
        </>
      )}
      {clusters.length > 0 && <ClusterBackups clusters={clusters} />}
      {editing !== undefined && (
        <Editor
          server={editing}
          clusters={clusters}
          onClose={() => setEditing(undefined)}
          onSaved={(id) => {
            setEditing(undefined);
            setSelected(id);
            void load();
          }}
        />
      )}
      {asking && (
        <TypedConfirm
          label={asking.title}
          want={asking.want}
          onClose={() => setAsking(null)}
          onConfirm={async (typed) => {
            const a = asking;
            setAsking(null);
            await send(a.handler, a.args, a.title, typed);
          }}
        />
      )}
      {shown && (
        <Modal title={shown.title} wide onClose={() => setShown(null)}>
          <pre className="pbs-output">{shown.body}</pre>
          <div className="form-actions">
            <button onClick={() => setShown(null)}>Close</button>
          </div>
        </Modal>
      )}
    </>
  );
}

// Sections draws one tab.
function Sections({
  tab,
  server,
  run,
  onShow,
  onError,
}: {
  tab: string;
  server: PBSServer;
  run: Run;
  onShow: (s: { title: string; body: string }) => void;
  onError: (e: string) => void;
}) {
  const id = server.id;
  switch (tab) {
    case "overview":
      return <OverviewTab server={server} />;
    case "datastores":
      return (
        <CallTable
          server={id}
          handler="datastores"
          label="Datastores"
          run={run}
          columns={[
            { key: "store", label: "Datastore" },
            { key: "state", label: "State", render: state("state") },
            { key: "used", label: "Used", render: size("used") },
            { key: "total", label: "Size", render: size("total") },
            { key: "usedPercent", label: "Used %" },
            { key: "fullBy", label: "Full By", render: (r) => date(r.fullBy) },
            { key: "gcSchedule", label: "Garbage Collection" },
            {
              key: "gcLast",
              label: "Last Collected",
              render: (r) => date(r.gcLast),
            },
          ]}
          actions={[
            {
              label: "Start Garbage Collection",
              handler: "startGc",
              args: (r) => ({ store: r.store }),
            },
            {
              label: "Verify",
              handler: "verifyDatastore",
              args: (r) => ({ store: r.store }),
            },
            {
              label: "Prune Dry Run (Keep Last 7)",
              handler: "pruneDatastore",
              args: (r) => ({ store: r.store, keepLast: 7, dryRun: true }),
            },
            {
              label: "Set Read-Only Maintenance",
              handler: "setMaintenance",
              args: (r) => ({ store: r.store, mode: "read-only" }),
              show: (r) => !r.maintenance,
            },
            {
              label: "End Maintenance",
              handler: "setMaintenance",
              args: (r) => ({ store: r.store, mode: "none" }),
              show: (r) => !!r.maintenance,
            },
          ]}
        />
      );
    case "snapshots":
      return (
        <CallTable
          server={id}
          handler="snapshots"
          label="Snapshots"
          run={run}
          columns={[
            { key: "snapshot", label: "Snapshot" },
            { key: "store", label: "Datastore" },
            { key: "ns", label: "Namespace" },
            { key: "time", label: "Taken", render: (r) => date(r.time) },
            { key: "size", label: "Size", render: size("size") },
            {
              key: "verification",
              label: "Verified",
              render: state("verification"),
            },
            { key: "protected", label: "Protected" },
            { key: "encrypted", label: "Encrypted" },
          ]}
          actions={[
            {
              label: "Verify",
              handler: "verifySnapshot",
              args: (r) => ({ store: r.store, ns: r.ns, snapshot: r.snapshot }),
            },
            {
              label: "Protect",
              handler: "protect",
              args: (r) => ({
                store: r.store,
                ns: r.ns,
                snapshot: r.snapshot,
                protected: true,
              }),
              show: (r) => !r.protected,
            },
            {
              label: "Remove Protection",
              handler: "protect",
              args: (r) => ({
                store: r.store,
                ns: r.ns,
                snapshot: r.snapshot,
                protected: false,
              }),
              show: (r) => !!r.protected,
            },
            {
              label: "Forget Snapshot",
              handler: "forgetSnapshot",
              danger: true,
              args: (r) => ({
                store: r.store,
                ns: r.ns,
                snapshot: r.snapshot,
                protected: r.protected,
              }),
              show: (r) => !r.protected,
            },
          ]}
        />
      );
    case "jobs":
      return (
        <>
          <CallTable
            server={id}
            handler="jobs"
            label="Verify, prune and sync jobs"
            run={run}
            columns={[
              { key: "kind", label: "Kind" },
              { key: "id", label: "Job" },
              { key: "store", label: "Datastore" },
              { key: "schedule", label: "Schedule" },
              { key: "state", label: "Last Run", render: state("state") },
              {
                key: "lastRun",
                label: "Finished",
                render: (r) => date(r.lastRun),
              },
              { key: "nextRun", label: "Next", render: (r) => date(r.nextRun) },
              { key: "disabled", label: "Paused" },
            ]}
            actions={[
              {
                label: "Run Now",
                handler: "runJob",
                args: (r) => ({ kind: r.kind, id: r.id }),
              },
              {
                label: "Pause",
                handler: "toggleJob",
                args: (r) => ({ kind: r.kind, id: r.id, disabled: false }),
                show: (r) => !r.disabled,
              },
              {
                label: "Resume",
                handler: "toggleJob",
                args: (r) => ({ kind: r.kind, id: r.id, disabled: true }),
                show: (r) => !!r.disabled,
              },
              {
                label: "Remove Job",
                handler: "deleteJob",
                danger: true,
                args: (r) => ({ kind: r.kind, id: r.id }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="gcJobs"
            label="Garbage collection"
            run={run}
            columns={[
              { key: "store", label: "Datastore" },
              { key: "schedule", label: "Schedule" },
              { key: "state", label: "Last Run", render: state("state") },
              {
                key: "lastRun",
                label: "Finished",
                render: (r) => date(r.lastRun),
              },
              {
                key: "removedBytes",
                label: "Removed",
                render: size("removedBytes"),
              },
              {
                key: "pendingBytes",
                label: "Pending",
                render: size("pendingBytes"),
              },
            ]}
          />
        </>
      );
    case "tasks":
      return (
        <CallTable
          server={id}
          handler="tasks"
          label="Tasks"
          run={run}
          columns={[
            { key: "type", label: "Task" },
            { key: "target", label: "On" },
            { key: "user", label: "By" },
            {
              key: "started",
              label: "Started",
              render: (r) => date(r.started),
            },
            { key: "state", label: "State", render: state("state") },
            { key: "status", label: "Status" },
          ]}
          actions={[
            {
              label: "Show Log",
              handler: "taskLogFile",
              args: (r) => ({ upid: r.upid }),
            },
            {
              label: "Stop Task",
              handler: "stopTask",
              danger: true,
              args: (r) => ({ upid: r.upid }),
              show: (r) => r.state === "running",
            },
          ]}
        />
      );
    case "remotes":
      return (
        <>
          <CallTable
            server={id}
            handler="remotes"
            label="Remotes"
            run={run}
            columns={[
              { key: "name", label: "Remote" },
              { key: "host", label: "Host" },
              { key: "authId", label: "Auth ID" },
              { key: "fingerprint", label: "Fingerprint" },
              { key: "comment", label: "Comment" },
            ]}
            actions={[
              {
                label: "Scan Datastores",
                handler: "scanRemote",
                args: (r) => ({ name: r.name }),
              },
              {
                label: "Remove Remote",
                handler: "deleteRemote",
                danger: true,
                args: (r) => ({ name: r.name }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="trafficRules"
            label="Traffic control"
            run={run}
            columns={[
              { key: "name", label: "Rule" },
              { key: "rateIn", label: "Rate In" },
              { key: "rateOut", label: "Rate Out" },
              { key: "networks", label: "Networks" },
              { key: "timeframes", label: "When" },
            ]}
            actions={[
              {
                label: "Remove Rule",
                handler: "deleteRule",
                danger: true,
                args: (r) => ({ name: r.name }),
              },
            ]}
          />
        </>
      );
    case "tape":
      return (
        <>
          <CallTable
            server={id}
            handler="drives"
            label="Tape drives"
            run={run}
            columns={[
              { key: "name", label: "Drive" },
              { key: "model", label: "Model" },
              { key: "changer", label: "Changer" },
              { key: "state", label: "State" },
            ]}
            actions={[
              {
                label: "Eject Tape",
                handler: "ejectMedia",
                args: (r) => ({ name: r.name }),
              },
              {
                label: "Inventory",
                handler: "inventory",
                args: (r) => ({ name: r.name }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="media"
            label="Tape media"
            run={run}
            columns={[
              { key: "label", label: "Label" },
              { key: "pool", label: "Pool" },
              { key: "status", label: "Status" },
              { key: "location", label: "Location" },
              { key: "used", label: "Used", render: size("used") },
            ]}
          />
          <CallTable
            server={id}
            handler="tapeJobs"
            label="Tape backup jobs"
            run={run}
            columns={[
              { key: "id", label: "Job" },
              { key: "store", label: "Datastore" },
              { key: "pool", label: "Pool" },
              { key: "schedule", label: "Schedule" },
              { key: "state", label: "Last Run", render: state("state") },
            ]}
            actions={[
              {
                label: "Run Now",
                handler: "runTapeJob",
                args: (r) => ({ id: r.id }),
              },
            ]}
          />
        </>
      );
    case "access":
      return (
        <>
          <CallTable
            server={id}
            handler="users"
            label="Users"
            run={run}
            columns={[
              { key: "userid", label: "User" },
              { key: "name", label: "Name" },
              { key: "enabled", label: "Enabled" },
              { key: "tokens", label: "Tokens" },
              {
                key: "expires",
                label: "Expires",
                render: (r) => date(r.expires),
              },
            ]}
            actions={[
              {
                label: "Disable",
                handler: "toggleUser",
                args: (r) => ({ userid: r.userid, enabled: true }),
                show: (r) => !!r.enabled,
              },
              {
                label: "Enable",
                handler: "toggleUser",
                args: (r) => ({ userid: r.userid, enabled: false }),
                show: (r) => !r.enabled,
              },
              {
                label: "Remove User",
                handler: "deleteUser",
                danger: true,
                args: (r) => ({ userid: r.userid }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="tokens"
            label="API tokens"
            run={run}
            columns={[
              { key: "tokenid", label: "Token" },
              { key: "enabled", label: "Enabled" },
              {
                key: "expires",
                label: "Expires",
                render: (r) => date(r.expires),
              },
              { key: "comment", label: "Comment" },
            ]}
            actions={[
              {
                label: "Remove Token",
                handler: "deleteToken",
                danger: true,
                args: (r) => ({ tokenid: r.tokenid }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="acl"
            label="Permissions"
            run={run}
            columns={[
              { key: "path", label: "Path" },
              { key: "who", label: "User or Token" },
              { key: "role", label: "Role" },
              { key: "propagate", label: "Propagates" },
            ]}
            actions={[
              {
                label: "Remove Role",
                handler: "removeAcl",
                danger: true,
                args: (r) => ({
                  path: r.path,
                  who: r.who,
                  role: r.role,
                  kind: r.kind,
                }),
              },
            ]}
          />
        </>
      );
    case "notifications":
      return (
        <>
          <CallTable
            server={id}
            handler="targets"
            label="Notification targets"
            run={run}
            columns={[
              { key: "name", label: "Target" },
              { key: "type", label: "Type" },
              { key: "enabled", label: "Enabled" },
              { key: "origin", label: "Origin" },
            ]}
            actions={[
              {
                label: "Send Test",
                handler: "testTarget",
                args: (r) => ({ name: r.name }),
              },
              {
                label: "Remove Target",
                handler: "deleteTarget",
                danger: true,
                args: (r) => ({ name: r.name, type: r.type, origin: r.origin }),
                show: (r) => r.origin !== "builtin",
              },
            ]}
          />
          <CallTable
            server={id}
            handler="matchers"
            label="Notification matchers"
            run={run}
            columns={[
              { key: "name", label: "Matcher" },
              { key: "targets", label: "Targets" },
              { key: "severities", label: "Severities" },
              { key: "enabled", label: "Enabled" },
            ]}
            actions={[
              {
                label: "Remove Matcher",
                handler: "deleteMatcher",
                danger: true,
                args: (r) => ({ name: r.name, origin: r.origin }),
                show: (r) => r.origin !== "builtin",
              },
            ]}
          />
        </>
      );
    case "server":
      return (
        <>
          <ObjectPanel server={id} handler="nodeStatus" title="Status" />
          <CallTable
            server={id}
            handler="certificates"
            label="Certificates"
            run={run}
            columns={[
              { key: "file", label: "File" },
              { key: "subject", label: "Subject" },
              {
                key: "expires",
                label: "Expires",
                render: (r) => date(r.expires),
              },
              { key: "state", label: "State", render: state("state") },
            ]}
          />
          <CallTable
            server={id}
            handler="services"
            label="Services"
            run={run}
            columns={[
              { key: "name", label: "Service" },
              { key: "description", label: "Description" },
              { key: "state", label: "State", render: state("state") },
            ]}
            actions={[
              {
                label: "Restart",
                handler: "serviceCommand",
                args: (r) => ({ service: r.service, command: "restart" }),
              },
            ]}
          />
          <CallTable
            server={id}
            handler="updates"
            label="Updates"
            run={run}
            columns={[
              { key: "package", label: "Package" },
              { key: "current", label: "Installed" },
              { key: "available", label: "Available" },
            ]}
          />
          <CallTable
            server={id}
            handler="disks"
            label="Disks"
            run={run}
            columns={[
              { key: "name", label: "Disk" },
              { key: "model", label: "Model" },
              { key: "size", label: "Size", render: size("size") },
              { key: "health", label: "Health", render: state("health") },
              { key: "wearout", label: "Wear" },
            ]}
            actions={[
              {
                label: "SMART Report",
                handler: "smart",
                args: (r) => ({ name: r.name }),
              },
            ]}
          />
          <ObjectPanel
            server={id}
            handler="subscription"
            title="Subscription"
          />
          <div className="toolbar">
            <button onClick={() => void run("report", {}, "System Report")}>
              Download System Report
            </button>
            <button
              onClick={() =>
                void run("refreshUpdates", {}, "Refresh Package Lists")
              }
            >
              Refresh Package Lists
            </button>
          </div>
        </>
      );
    case "events":
      return <EventsTab server={server} onShow={onShow} onError={onError} />;
    case "console":
      return <ConsoleTab run={run} />;
  }
  return null;
}

function OverviewTab({ server }: { server: PBSServer }) {
  const [o, setO] = useState<Row | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ result: Row }>(`/proxmox-pbs/${server.id}/call/overview`, "POST", {})
      .then((r) => setO(r.result))
      .catch((e) => setError(message(e)));
  }, [server.id]);
  if (error) return <ErrorBox error={error} />;
  if (!o) return <p className="muted">Reading…</p>;
  const stores = rows(o.datastores);
  const failed = rows(o.failedTasks);
  return (
    <>
      <MetricStrip
        label="Backup server"
        items={[
          {
            label: "Health",
            value: (
              <Status tone={stateTone(o.health)}>
                {o.health === "good"
                  ? "Healthy"
                  : o.health === "warn"
                    ? "Needs Attention"
                    : "Failing"}
              </Status>
            ),
          },
          { label: "Version", value: text(o.version) },
          { label: "Datastores", value: stores.length },
          { label: "Failing Jobs", value: text(o.failingJobs) },
          { label: "Failed Tasks (24 h)", value: failed.length },
          { label: "Subscription", value: text(o.subscription) },
        ]}
      />
      <Panel title="Datastores">
        <SimpleTable
          label="Datastore space"
          data={stores}
          columns={[
            { key: "store", label: "Datastore" },
            { key: "used", label: "Used", render: size("used") },
            { key: "total", label: "Size", render: size("total") },
            { key: "usedPercent", label: "Used %" },
            { key: "fullBy", label: "Full By", render: (r) => date(r.fullBy) },
          ]}
        />
      </Panel>
      {failed.length > 0 && (
        <Panel title="Failed Tasks">
          <SimpleTable
            label="Failed tasks"
            data={failed}
            columns={[
              { key: "type", label: "Task" },
              { key: "target", label: "On" },
              {
                key: "started",
                label: "Started",
                render: (r) => date(r.started),
              },
              { key: "status", label: "Status" },
            ]}
          />
        </Panel>
      )}
    </>
  );
}

function ObjectPanel({
  server,
  handler,
  title,
}: {
  server: string;
  handler: string;
  title: string;
}) {
  const [o, setO] = useState<Row | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ result: Row }>(`/proxmox-pbs/${server}/call/${handler}`, "POST", {})
      .then((r) => setO(r.result))
      .catch((e) => setError(message(e)));
  }, [server, handler]);
  return (
    <Panel title={title}>
      <ErrorBox error={error} />
      {o && (
        <dl className="pbs-facts">
          {Object.entries(o)
            .filter(([, v]) => v !== null && v !== "")
            .map(([k, v]) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>{text(v)}</dd>
              </div>
            ))}
        </dl>
      )}
    </Panel>
  );
}

function SimpleTable({
  label,
  data,
  columns,
  actions,
}: {
  label: string;
  data: Row[];
  columns: Column[];
  actions?: (r: Row) => RowAction[];
}) {
  if (data.length === 0) return <p className="muted">None.</p>;
  return (
    <TableWrap label={label}>
      <table aria-label={label}>
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c.key}>{c.label}</th>
            ))}
            {actions && <th aria-label="Actions" />}
          </tr>
        </thead>
        <tbody>
          {data.map((r, i) => (
            <tr key={String(r.key ?? r.upid ?? r.id ?? r.name ?? i)}>
              {columns.map((c) => (
                <td key={c.key}>{c.render ? c.render(r) : text(r[c.key])}</td>
              ))}
              {actions && (
                <td>
                  <RowMenu
                    label={text(r[columns[0].key])}
                    actions={actions(r)}
                  />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

// CallTable reads an operation's rows and offers operations on each.
function CallTable({
  server,
  handler,
  label,
  columns,
  actions,
  run,
}: {
  server: string;
  handler: string;
  label: string;
  columns: Column[];
  actions?: Act[];
  run: Run;
}) {
  const [data, setData] = useState<Row[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ result: unknown }>(
      `/proxmox-pbs/${server}/call/${handler}`,
      "POST",
      {},
    )
      .then((r) => setData(rows(r.result)))
      .catch((e) => setError(message(e)));
  }, [server, handler]);
  const title = label.charAt(0).toUpperCase() + label.slice(1);
  return (
    <Panel
      title={title.replace(/\b\w/g, (c) => c.toUpperCase())}
      meta={data ? `${data.length}` : undefined}
    >
      <ErrorBox error={error} />
      {!data && !error && <p className="muted">Reading…</p>}
      {data && (
        <SimpleTable
          label={label}
          data={data}
          columns={columns}
          actions={
            actions?.length
              ? (r) =>
                  actions
                    .filter((a) => !a.show || a.show(r))
                    .map((a) => ({
                      label: a.label,
                      danger: a.danger,
                      onSelect: () => void run(a.handler, a.args(r), a.label),
                    }))
              : undefined
          }
        />
      )}
    </Panel>
  );
}

function EventsTab({
  server,
  onShow,
  onError,
}: {
  server: PBSServer;
  onShow: (s: { title: string; body: string }) => void;
  onError: (e: string) => void;
}) {
  const [events, setEvents] = useState<PBSEvent[] | null>(null);
  useEffect(() => {
    api<PBSEvent[]>(`/proxmox-pbs/${server.id}/events`)
      .then(setEvents)
      .catch((e) => onError(message(e)));
  }, [server.id]);
  return (
    <>
      <Panel
        title="Notifications Webhook"
        action={
          <button
            onClick={async () => {
              try {
                const s = await api<{
                  secret: string;
                  path: string;
                  body: string;
                }>(`/proxmox-pbs/${server.id}/webhook-secret`, "POST");
                onShow({
                  title: "Webhook Secret",
                  body:
                    `Shown once. In Proxmox Backup Server add Configuration, Notifications, Add, Webhook with:\n\n` +
                    `Method/URL: POST ${location.origin}${s.path}\n` +
                    `Header: Authorization: Bearer {{ secrets.token }}\n` +
                    `Secret: token = ${s.secret}\n\nBody:\n${s.body}\n\n` +
                    "Then add a matcher sending the events you want to this target.",
                });
              } catch (e) {
                onError(message(e));
              }
            }}
          >
            {server.webhook ? "Replace Secret" : "Make Secret"}
          </button>
        }
      >
        <p className="help-text">
          Proxmox Backup Server 3.3 and later send notifications to a webhook.
          Errors raise an alert; every notification can start a Flow.
          {server.webhook &&
            ` Received ${server.webhookEvents}, refused ${server.webhookRejected}.`}
        </p>
      </Panel>
      <Panel title="Events">
        {events && (
          <SimpleTable
            label="Events"
            data={events as unknown as Row[]}
            columns={[
              { key: "at", label: "At", render: (r) => date(r.at) },
              { key: "label", label: "Event" },
              { key: "title", label: "Title" },
              { key: "outcome", label: "Outcome" },
            ]}
          />
        )}
      </Panel>
    </>
  );
}

function ConsoleTab({ run }: { run: Run }) {
  const [method, setMethod] = useState("GET"),
    [path, setPath] = useState("/nodes/localhost/status"),
    [params, setParams] = useState("");
  return (
    <Panel title="API Console">
      <p className="help-text">
        Calls the Proxmox Backup Server API with this server&apos;s token.
        Changes need Allow changes and a recent sign-in.
      </p>
      <form
        className="pbs-console"
        onSubmit={(e) => {
          e.preventDefault();
          void run("apiConsole", { method, path, params }, "API Console");
        }}
      >
        <Field label="Method">
          <select value={method} onChange={(e) => setMethod(e.target.value)}>
            {["GET", "POST", "PUT", "DELETE"].map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </Field>
        <Field label="Path">
          <input value={path} onChange={(e) => setPath(e.target.value)} />
        </Field>
        <Field label="Parameters" hint="A JSON object, or empty.">
          <textarea
            value={params}
            onChange={(e) => setParams(e.target.value)}
          />
        </Field>
        <button className="primary">Send</button>
      </form>
    </Panel>
  );
}

// ClusterBackups is a Proxmox VE cluster's vzdump backups and the guests
// its backup servers protect, also where the Proxmox page is not (the
// WeRecoverIt edition).
function ClusterBackups({ clusters }: { clusters: Cluster[] }) {
  const [cluster, setCluster] = useState(clusters[0]?.id ?? ""),
    [inventory, setInventory] = useState<Inventory | null>(null);
  useEffect(() => {
    setInventory(null);
    if (!cluster) return;
    void api<Inventory>(`/proxmox/${cluster}/inventory`)
      .then(setInventory)
      .catch(() => setInventory(null));
  }, [cluster]);
  return (
    <Panel
      title="Proxmox VE Backups"
      action={
        clusters.length > 1 ? (
          <select
            aria-label="Cluster"
            value={cluster}
            onChange={(e) => setCluster(e.target.value)}
          >
            {clusters.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        ) : undefined
      }
    >
      {inventory ? (
        <GuestBackups
          cluster={cluster}
          guests={inventory.guests}
          storage={inventory.storage}
        />
      ) : (
        <p className="help-text">The cluster has not been read yet.</p>
      )}
    </Panel>
  );
}

function TypedConfirm({
  label,
  want,
  onClose,
  onConfirm,
}: {
  label: string;
  want: string;
  onClose: () => void;
  onConfirm: (typed: string) => void;
}) {
  const [typed, setTyped] = useState("");
  return (
    <Modal title={label} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (typed === want) onConfirm(typed);
        }}
      >
        <p>This cannot be undone on the backup server.</p>
        <Field label={`Type ${want} to Confirm`}>
          <input
            autoFocus
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={typed !== want}>
            {label}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Editor({
  server,
  clusters,
  onClose,
  onSaved,
}: {
  server: PBSServer | null;
  clusters: Cluster[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [v, setV] = useState<PBSInput>(server ? inputOf(server) : emptyInput()),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [environments, setEnvironments] = useState<Cluster[]>([]);
  useEffect(() => {
    void api<Cluster[]>("/environments")
      .then(setEnvironments)
      .catch(() => setEnvironments([]));
  }, []);
  const set = (p: Partial<PBSInput>) => setV({ ...v, ...p });
  async function save(e: FormEvent) {
    e.preventDefault();
    const problem = inputProblem(v, !server, server ?? undefined);
    if (problem) return setError(problem);
    setBusy(true);
    try {
      const r = await api<{ id: string }>(
        server ? `/proxmox-pbs/${server.id}` : "/proxmox-pbs",
        server ? "PUT" : "POST",
        v,
      );
      onSaved(r.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={server ? `Edit ${server.name}` : "Add Backup Server"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            value={v.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field
          label="Address"
          required
          hint="The HTTPS address with its port, such as https://pbs.example.org:8007."
        >
          <input value={v.url} onChange={(e) => set({ url: e.target.value })} />
        </Field>
        <Field
          label="API Token ID"
          required
          hint="user@realm!name. Give it Audit on / to read, and DatastoreAdmin where WeManageIt may change things."
        >
          <input
            value={v.tokenId}
            onChange={(e) => set({ tokenId: e.target.value })}
          />
        </Field>
        <Field
          label="Token Secret"
          required={!server}
          hint={
            server
              ? "Leave empty to keep the saved secret. A new address, Server or fingerprint needs it again."
              : "Shown once when the token is made."
          }
        >
          <input
            type="password"
            autoComplete="new-password"
            value={v.tokenSecret}
            onChange={(e) => set({ tokenSecret: e.target.value })}
          />
        </Field>
        <Field
          label="Certificate Fingerprint"
          hint="For a self-signed certificate: its SHA-256 fingerprint, from the server's Dashboard."
        >
          <input
            value={v.fingerprint}
            onChange={(e) => set({ fingerprint: e.target.value })}
          />
        </Field>
        <Field
          label="Proxmox Cluster"
          hint="The cluster that backs up to this server, to show which guests it protects."
        >
          <select
            value={v.clusterId}
            onChange={(e) => set({ clusterId: e.target.value })}
          >
            <option value="">None</option>
            {clusters.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </Field>
        {v.clusterId && (
          <>
            <Field
              label="Cluster Datastore"
              hint="The datastore the cluster backs up to. Empty reads every datastore."
            >
              <input
                value={v.clusterStore}
                onChange={(e) => set({ clusterStore: e.target.value })}
              />
            </Field>
            <Field
              label="Cluster Namespace"
              hint="The namespace in that datastore, such as cluster1. Empty is the root."
            >
              <input
                value={v.clusterNs}
                onChange={(e) => set({ clusterNs: e.target.value })}
              />
            </Field>
          </>
        )}
        <Field
          label="Reach Through"
          hint="A Server whose agent reaches the backup server when WeManageIt cannot. Leave the fingerprint empty then."
        >
          <select
            value={v.viaServer}
            onChange={(e) => set({ viaServer: e.target.value })}
          >
            <option value="">WeManageIt Reaches It Directly</option>
            {environments.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={v.allowChanges}
            onChange={(e) => set({ allowChanges: e.target.checked })}
          />
          Allow Changes
        </label>
        <p className="help-text">
          Off, WeManageIt only reads. On, it may run jobs, verify, prune, forget
          and change the server&apos;s configuration, as far as the token&apos;s
          roles allow.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {server ? "Save Backup Server" : "Add Backup Server"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
