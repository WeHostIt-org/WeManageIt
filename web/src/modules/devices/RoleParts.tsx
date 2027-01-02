import { useEffect, useState } from "react";
import ActionGroup from "../../components/ActionGroup";
import { Badge, Empty, TableWrap } from "../../components/ui";
import { Ago, bytes, Facts } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";
import type { Read } from "../../lib/liststate";
import { AccountDialog, accountActions, type Account } from "./AccountParts";
import { LiveList, useChange, useLive } from "./LiveParts";
import type { Detail, Look } from "./model";

// What a Windows server is for (docs/WINDOWS.md): its roles, and what IIS,
// SQL Server, Hyper-V and Active Directory serve. And its programs with a
// newer version, which install the same way.

type Work = {
  action: string;
  name: string;
  state: "running" | "done" | "failed";
  text: string;
  started: string;
  ended?: string;
};
type Role = {
  name: string;
  title: string;
  description: string;
  kind: "role" | "service" | "feature";
  installed: boolean;
  pending: boolean;
};
type Roles = { roles?: Role[]; has?: string[]; work?: Work };
type Program = {
  id: string;
  name: string;
  version: string;
  newer: string;
  from: string;
  pinned: boolean;
};
type Programs = { programs?: Program[]; managers?: string[]; work?: Work };
type Site = {
  name: string;
  running: boolean;
  path: string;
  pool: string;
  bindings: { address: string; certificate?: string; until?: string }[] | null;
};
type Pool = {
  name: string;
  running: boolean;
  runtime: string;
  account: string;
};
type IIS = { sites?: Site[]; pools?: Pool[] };
type VM = {
  id: string;
  name: string;
  state: "running" | "off" | "saved" | "paused" | "changing";
  cpu: number;
  processors: number;
  memoryBytes: number;
  started: string;
  checkpoints: number;
  addresses: string[] | null;
  switches: string[] | null;
  replication: "" | "normal" | "warning" | "critical";
};
type ADUser = Account & {
  fullName: string;
  path: string;
  passwordExpired: boolean;
  protected: boolean;
  lastSignIn: string;
};
type Domain = {
  name: string;
  forest: string;
  level: string;
  controllers:
    | { name: string; system: string; site: string; jobs: string[] | null }[]
    | null;
  partners: { name: string; lastSuccess: string; failures: number }[] | null;
  locked: number;
  inactive: number;
  users: ADUser[] | null;
  more: boolean;
};
type Instance = {
  name: string;
  version: string;
  edition: string;
  running: boolean;
  problem: string;
  history: boolean;
  databases:
    | {
        name: string;
        state: string;
        recovery: string;
        sizeBytes: number;
        lastBackup: string;
        lastLog: string;
      }[]
    | null;
};

const verbs: Record<string, string> = {
  install: "Installing",
  remove: "Removing",
  upgrade: "Updating",
  backup: "Backing up",
};
const after: Record<string, string> = {
  install: "Installed",
  remove: "Removed",
  upgrade: "Updated",
  backup: "Backed up",
};

// WorkNote says how a long change gets on, and reads again while it runs.
function WorkNote({ work, read }: { work?: Work; read: Read<unknown> }) {
  const running = work?.state === "running";
  const retry = read.retry;
  useEffect(() => {
    if (!running) return;
    const timer = setInterval(() => void retry(), 5000);
    return () => clearInterval(timer);
  }, [running, retry]);
  if (!work) return null;
  const name = work.name.replace(/^(winget|chocolatey):/, "");
  return (
    <p className="notice" role="status">
      {running ? (
        <>
          {verbs[work.action] ?? "Working on"} {name}, since{" "}
          <Ago at={work.started} />. {work.text}
        </>
      ) : work.state === "done" ? (
        <>
          {after[work.action] ?? "Done"}: {name},{" "}
          <Ago at={work.ended || work.started} />. {work.text}
        </>
      ) : (
        <>
          {name} did not finish: {work.text}
        </>
      )}
    </p>
  );
}

export function ProgramsLive({ d }: { d: Detail }) {
  const read = useLive<Programs>(d, "programs");
  const say = useChange(d, "programs", () => void read.retry());
  const work = read.data?.work;
  const none = read.data && !read.data.managers?.length;
  return (
    <LiveList
      d={d}
      title="Program Updates"
      noun="programs"
      read={read}
      rows={read.data?.programs ?? []}
      text={(p) => `${p.name} ${p.id}`}
      say={say}
      head={["Program", "Installed", "Newer"]}
      row={(p) => (
        <tr key={p.from + p.id}>
          <td>
            {p.name}
            <small className="mono">{p.id}</small>
          </td>
          <td className="mono">{p.version}</td>
          <td className="mono">{p.newer}</td>
          {d.canManage && (
            <td>
              <ActionGroup
                target={p.name}
                main={[
                  {
                    label: "Update",
                    disabled:
                      !!say.busy || p.pinned || work?.state === "running",
                    reason: p.pinned
                      ? "Chocolatey keeps this program at its version"
                      : undefined,
                    onSelect: () =>
                      say.change(
                        { name: `${p.from}:${p.id}`, title: p.name },
                        "upgrade",
                        "the update started",
                        {
                          title: `Update “${p.name}”?`,
                          body: "Its installer may close the program while somebody uses it.",
                          confirmLabel: "Update Program",
                          danger: false,
                        },
                      ),
                  },
                ]}
              />
            </td>
          )}
        </tr>
      )}
    >
      <WorkNote work={work} read={read} />
      {none && (
        <p className="muted">
          This computer has neither winget nor Chocolatey, so nothing says which
          programs have a newer version.
        </p>
      )}
    </LiveList>
  );
}

const kinds = { role: 0, service: 1, feature: 2 };

export function RolesLive({ d, admin }: { d: Detail; admin: boolean }) {
  const read = useLive<Roles>(d, "roles");
  const say = useChange(d, "roles", () => void read.retry());
  const [all, setAll] = useState(false);
  const { roles = [], has = [], work } = read.data ?? {};
  const rows = roles
    .filter((r) => all || r.kind === "role" || r.installed || r.pending)
    .sort(
      (a, b) =>
        Number(b.installed) - Number(a.installed) ||
        kinds[a.kind] - kinds[b.kind],
    );
  return (
    <>
      {has.includes("iis") && <IISPanel d={d} />}
      {has.includes("sql") && <SQLPanel d={d} admin={admin} />}
      {has.includes("hyperv") && <HyperVPanel d={d} />}
      {has.includes("ad") && admin && <DomainPanel d={d} />}
      <LiveList
        d={d}
        title="Server Roles"
        noun="roles and features"
        read={read}
        rows={rows}
        text={(r) => `${r.title} ${r.name} ${r.description}`}
        say={say}
        head={["Role", "State"]}
        actions={admin}
        row={(r) => (
          <tr key={r.name}>
            <td>
              {r.title}
              <small className="mono">{r.name}</small>
            </td>
            <td>
              {r.pending ? (
                <Badge tone="warn">Waits for a Restart</Badge>
              ) : r.installed ? (
                <Badge tone="good">Installed</Badge>
              ) : (
                <Badge>Not Installed</Badge>
              )}
            </td>
            {admin && (
              <td>
                <ActionGroup
                  target={r.title}
                  main={
                    r.installed
                      ? []
                      : [
                          {
                            label: "Add",
                            disabled:
                              !!say.busy ||
                              r.pending ||
                              work?.state === "running",
                            onSelect: () =>
                              say.change(
                                { name: r.name, title: r.title },
                                "install",
                                "the installation started",
                                {
                                  title: `Add “${r.title}”?`,
                                  body: "Windows also adds what it needs and its management tools. Some roles finish only after a restart, which WeManageIt does not start.",
                                  confirmLabel: "Add Role",
                                  danger: false,
                                },
                              ),
                          },
                        ]
                  }
                  more={
                    r.installed
                      ? [
                          {
                            label: "Remove",
                            danger: true,
                            disabled: !!say.busy || work?.state === "running",
                            onSelect: () =>
                              say.change(
                                { name: r.name, title: r.title },
                                "remove",
                                "the removal started",
                                {
                                  title: `Remove “${r.title}”?`,
                                  body: "What it serves stops working, and the parts that need it are removed too.",
                                  confirmLabel: "Remove Role",
                                },
                              ),
                          },
                        ]
                      : []
                  }
                />
              </td>
            )}
          </tr>
        )}
      >
        <WorkNote work={work} read={read} />
        <label className="check">
          <input
            type="checkbox"
            checked={all}
            onChange={(e) => setAll(e.target.checked)}
          />
          Show every part and feature that Windows has
        </label>
      </LiveList>
    </>
  );
}

const on = (running: boolean) => (
  <Badge tone={running ? "good" : undefined}>
    {running ? "Started" : "Stopped"}
  </Badge>
);

// days is how long until a time, in whole days.
const days = (at: string) =>
  Math.floor((new Date(at).getTime() - Date.now()) / 86_400_000);

function Certificate({ until }: { until: string }) {
  const left = days(until);
  return left < 0 ? (
    <Badge tone="bad">Ended {formatDate(until)}</Badge>
  ) : left < 21 ? (
    <Badge tone="warn">Ends in {left} Days</Badge>
  ) : (
    <Badge tone="good">Valid Until {formatDate(until)}</Badge>
  );
}

function IISPanel({ d }: { d: Detail }) {
  const read = useLive<IIS>(d, "iis");
  const say = useChange(d, "iis", () => void read.retry());
  const pools = read.data?.pools ?? [];
  const toggle = (kind: "site" | "pool", name: string, running: boolean) => ({
    label: running ? "Stop" : "Start",
    danger: running,
    disabled: !!say.busy,
    onSelect: () =>
      say.change(
        { name: `${kind}:${name}`, title: name },
        running ? "stop" : "start",
        running ? "stopped" : "started",
        running
          ? {
              title: `Stop “${name}”?`,
              body:
                kind === "site"
                  ? "Nobody can open this site until it starts again."
                  : "Every site of this pool answers with an error until it starts again.",
              confirmLabel: kind === "site" ? "Stop Site" : "Stop Pool",
            }
          : undefined,
      ),
  });
  return (
    <LiveList
      d={d}
      title="IIS Sites"
      noun="sites"
      read={read}
      rows={read.data?.sites ?? []}
      text={(s) =>
        `${s.name} ${s.pool} ${s.path} ${(s.bindings ?? []).map((b) => b.address).join(" ")}`
      }
      say={say}
      head={["Site", "State", "Addresses", "Certificate"]}
      row={(s) => {
        const secure = (s.bindings ?? []).filter((b) => b.until);
        return (
          <tr key={s.name}>
            <td>
              {s.name}
              <small>Pool: {s.pool}</small>
              <small className="mono">{s.path}</small>
            </td>
            <td>{on(s.running)}</td>
            <td>
              {(s.bindings ?? []).map((b, i) => (
                <div key={i} className="mono">
                  {b.address}
                </div>
              ))}
            </td>
            <td>
              {secure.length
                ? secure.map((b, i) => (
                    <div key={i}>
                      <Certificate until={b.until!} />
                      <small>{b.certificate}</small>
                    </div>
                  ))
                : "None"}
            </td>
            {d.canManage && (
              <td>
                <ActionGroup
                  target={s.name}
                  main={s.running ? [] : [toggle("site", s.name, false)]}
                  more={s.running ? [toggle("site", s.name, true)] : []}
                />
              </td>
            )}
          </tr>
        );
      }}
    >
      {pools.length > 0 && (
        <details>
          <summary>Application Pools ({pools.length})</summary>
          <TableWrap>
            <table aria-label="Application pools">
              <thead>
                <tr>
                  <th>Pool</th>
                  <th>State</th>
                  <th>Runs As</th>
                  {d.canManage && <th aria-label="Actions" />}
                </tr>
              </thead>
              <tbody>
                {pools.map((p) => (
                  <tr key={p.name}>
                    <td>
                      {p.name}
                      <small>{p.runtime}</small>
                    </td>
                    <td>{on(p.running)}</td>
                    <td>{p.account}</td>
                    {d.canManage && (
                      <td>
                        <ActionGroup
                          target={"pool " + p.name}
                          main={[
                            p.running
                              ? {
                                  label: "Recycle",
                                  disabled: !!say.busy,
                                  onSelect: () =>
                                    say.change(
                                      {
                                        name: "pool:" + p.name,
                                        title: p.name,
                                      },
                                      "recycle",
                                      "recycled",
                                    ),
                                }
                              : toggle("pool", p.name, false),
                          ]}
                          more={p.running ? [toggle("pool", p.name, true)] : []}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </details>
      )}
    </LiveList>
  );
}

const vmStates: Record<VM["state"], Look> = {
  running: { label: "Running", tone: "good" },
  off: { label: "Off", tone: "neutral" },
  saved: { label: "Saved", tone: "neutral" },
  paused: { label: "Paused", tone: "warn" },
  changing: { label: "Changing", tone: "neutral" },
};

function HyperVPanel({ d }: { d: Detail }) {
  const read = useLive<{ vms?: VM[] }>(d, "hyperv");
  const say = useChange(d, "hyperv", () => void read.retry());
  return (
    <LiveList
      d={d}
      title="Hyper-V Virtual Machines"
      noun="virtual machines"
      read={read}
      rows={read.data?.vms ?? []}
      text={(v) => `${v.name} ${(v.addresses ?? []).join(" ")}`}
      say={say}
      head={["Virtual Machine", "State", "Processor and Memory", "Network"]}
      row={(v) => {
        const at = { name: v.id, title: v.name };
        const look = vmStates[v.state];
        const running = v.state === "running";
        const act = (
          label: string,
          action: string,
          said: string,
          body?: string,
        ) => ({
          label,
          danger: !!body,
          disabled: !!say.busy,
          onSelect: () =>
            say.change(
              at,
              action,
              said,
              body
                ? { title: `${label} “${v.name}”?`, body, confirmLabel: label }
                : undefined,
            ),
        });
        return (
          <tr key={v.id}>
            <td>
              {v.name}
              {v.checkpoints > 0 && (
                <small>
                  {v.checkpoints === 1
                    ? "1 checkpoint"
                    : `${v.checkpoints} checkpoints`}
                </small>
              )}
              {(v.replication === "warning" ||
                v.replication === "critical") && (
                <small>Its replication needs attention</small>
              )}
            </td>
            <td>
              <Badge tone={look.tone}>{look.label}</Badge>
              {v.started && (
                <small>
                  <Ago at={v.started} prefix="since " />
                </small>
              )}
            </td>
            <td>
              {running && `${v.cpu}% of `}
              {v.processors} processors, {bytes(v.memoryBytes)}
            </td>
            <td>
              {(v.switches ?? []).join(", ") || "Not connected"}
              {!!v.addresses?.length && (
                <small className="mono">{v.addresses.join(", ")}</small>
              )}
            </td>
            {d.canManage && (
              <td>
                <ActionGroup
                  target={v.name}
                  main={[
                    v.state === "paused"
                      ? act("Resume", "resume", "resumed")
                      : running
                        ? act(
                            "Shut Down",
                            "shutdown",
                            "shut down",
                            "Its system is asked to shut down, and programs without saved work lose it.",
                          )
                        : {
                            ...act("Start", "start", "started"),
                            disabled: !!say.busy || v.state === "changing",
                          },
                  ]}
                  more={[
                    act("Make a Checkpoint", "checkpoint", "has a checkpoint"),
                    ...(running
                      ? [
                          act(
                            "Restart",
                            "restart",
                            "restarted",
                            "Its system restarts, and programs without saved work lose it.",
                          ),
                          act("Pause", "pause", "paused"),
                          act("Save", "save", "saved"),
                        ]
                      : []),
                    ...(running || v.state === "paused"
                      ? [
                          act(
                            "Turn Off",
                            "off",
                            "turned off",
                            "This is like pulling its plug: its system does not shut down, and data may be lost.",
                          ),
                        ]
                      : []),
                  ]}
                />
              </td>
            )}
          </tr>
        );
      }}
    />
  );
}

function SQLPanel({ d, admin }: { d: Detail; admin: boolean }) {
  const read = useLive<{ instances?: Instance[]; work?: Work }>(d, "sql");
  const say = useChange(d, "sql", () => void read.retry());
  const instances = read.data?.instances ?? [];
  const work = read.data?.work;
  return (
    <LiveList
      d={d}
      title="SQL Server"
      noun="databases"
      read={read}
      rows={instances.flatMap((i) =>
        (i.databases ?? []).map((b) => ({ ...b, instance: i.name })),
      )}
      text={(b) => `${b.name} ${b.instance}`}
      say={say}
      head={["Database", "State", "Size", "Last Full Backup"]}
      actions={admin}
      row={(b) => (
        <tr key={b.instance + "/" + b.name}>
          <td>
            {b.name}
            <small>{b.instance}</small>
          </td>
          <td>
            <Badge tone={b.state === "ONLINE" ? "good" : "warn"}>
              {b.state === "ONLINE" ? "Online" : b.state.toLowerCase()}
            </Badge>
            <small>{b.recovery.toLowerCase()} recovery</small>
          </td>
          <td>{b.sizeBytes ? bytes(b.sizeBytes) : "Not known"}</td>
          <td>
            {b.lastBackup ? (
              <Ago at={b.lastBackup} />
            ) : instances.find((i) => i.name === b.instance)?.history ? (
              "Never"
            ) : (
              "Not known"
            )}
            {b.lastLog && (
              <small>
                <Ago at={b.lastLog} prefix="log " />
              </small>
            )}
          </td>
          {admin && (
            <td>
              <ActionGroup
                target={b.name}
                main={[
                  {
                    label: "Back Up Now",
                    disabled:
                      !!say.busy ||
                      b.name === "tempdb" ||
                      b.state !== "ONLINE" ||
                      work?.state === "running",
                    reason:
                      b.name === "tempdb"
                        ? "SQL Server makes tempdb again at each start"
                        : undefined,
                    onSelect: () =>
                      say.change(
                        { name: `${b.instance}/${b.name}`, title: b.name },
                        "backup",
                        "the backup started",
                      ),
                  },
                ]}
              />
            </td>
          )}
        </tr>
      )}
    >
      <WorkNote work={work} read={read} />
      <Facts
        items={instances.map((i) => [
          i.name === "MSSQLSERVER" ? "Default Instance" : i.name,
          i.running
            ? i.problem ||
              `${i.edition}, ${i.version}` +
                (i.history
                  ? ""
                  : ". The agent may not read the history of its backups")
            : "Stopped",
        ])}
      />
    </LiveList>
  );
}

function DomainPanel({ d }: { d: Detail }) {
  const [text, setText] = useState("");
  const words = text.trim();
  const read = useLive<{ domain?: Domain }>(
    d,
    "ad",
    words ? "?text=" + encodeURIComponent(words) : "",
    500,
  );
  const say = useChange(d, "ad", () => void read.retry());
  const [asking, ask] = useState<
    Parameters<typeof AccountDialog>[0]["asking"] | null
  >(null);
  const a = read.data?.domain;
  return (
    <>
      <LiveList
        d={d}
        title="Active Directory"
        noun="accounts shown"
        read={read}
        rows={a?.users ?? []}
        text={(u) => `${u.name} ${u.fullName} ${u.path}`}
        say={say}
        head={["Account", "State", "Groups", "Last Sign-In"]}
        find={{
          label: "Find people in the domain",
          value: text,
          onChange: setText,
        }}
        row={(u) => (
          <tr key={u.name}>
            <td>
              <strong>{u.fullName}</strong>
              <small>{u.name}</small>
              <small className="mono">{u.path}</small>
            </td>
            <td>
              {u.locked ? (
                <Badge tone="warn">Locked Out</Badge>
              ) : !u.enabled ? (
                <Badge>Disabled</Badge>
              ) : u.passwordExpired ? (
                <Badge tone="warn">Password Expired</Badge>
              ) : (
                <Badge tone="good">Enabled</Badge>
              )}
              {u.protected && <small>Has administrator rights</small>}
            </td>
            <td>{(u.groups ?? []).join(", ") || "Domain Users"}</td>
            <td>{u.lastSignIn ? <Ago at={u.lastSignIn} /> : "Never"}</td>
            {d.canManage && (
              <td>
                <ActionGroup
                  target={u.name}
                  main={[]}
                  more={accountActions(u, say, ask)}
                />
              </td>
            )}
          </tr>
        )}
      >
        {a ? (
          <>
            <Facts
              items={[
                ["Domain", a.name],
                ["Forest", a.forest !== a.name ? a.forest : undefined],
                ["Functional Level", a.level],
                ["Locked Out", String(a.locked)],
                ["Not Signed In for 90 Days", String(a.inactive)],
                ...(a.controllers ?? []).map((c): [string, string] => [
                  "Controller",
                  [c.name, c.system, c.site, (c.jobs ?? []).join(", ")]
                    .filter(Boolean)
                    .join(", "),
                ]),
              ]}
            />
            {(a.partners ?? []).map((p) => (
              <p key={p.name} className={p.failures ? "notice" : "muted"}>
                {p.failures
                  ? `Copying changes from ${p.name} failed ${p.failures} times in a row. It last worked `
                  : `Changes were last copied from ${p.name} `}
                {p.lastSuccess ? <Ago at={p.lastSuccess} /> : "never"}.
              </p>
            ))}
            {a.more && (
              <p className="muted">
                The domain has more accounts. Find people by name above.
              </p>
            )}
          </>
        ) : (
          <Empty title="No Domain">The server did not name its domain.</Empty>
        )}
      </LiveList>
      {asking && (
        <AccountDialog
          asking={asking}
          domain
          say={say}
          onClose={() => ask(null)}
        />
      )}
    </>
  );
}
