// Host health (docs/HOST-HEALTH.md): one server's disks, arrays, sensors,
// services and updates with the problems they show, and the fleet's list.
import { useState, type ReactNode } from "react";
import { BellPlus, SlidersHorizontal } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import ActionGroup from "../../components/ActionGroup";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { Empty, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  bytes,
  Facts,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { CollectorsDialog, StartersDialog } from "./Dialogs";
import "./hosthealth.css";
import {
  arrayKinds,
  counted,
  daysLeft,
  fixed,
  levelTones,
  levelWords,
  linkSpeed,
  sensorValue,
  usedPercent,
  type HostArray,
  type HostDisk,
  type HostHealth as Health,
  type HostProblem,
  type HostSummary,
} from "./model";

const size = (n: number | null) => (n === null ? "Unknown" : bytes(n));
const rate = (n: number | null) => (n === null ? "Unknown" : bytes(n) + "/s");

/** HostHealthPanel is one server's health. */
export function HostHealthPanel({
  server,
  admin,
}: {
  server: string;
  admin: boolean;
}) {
  const read = useList<Health>("/observe/host-health/" + server, {
    maxAge: 30_000,
    isEmpty: (h) => !h.at,
  });
  usePoll(() => read.reload(), 60_000);
  const [tab, setTab] = useState("problems"),
    [collectors, setCollectors] = useState(false),
    [rules, setRules] = useState(false);
  const h = read.data;
  return (
    <Panel
      title="Host Health"
      meta={h?.at ? <Ago at={h.at} prefix="Read " /> : undefined}
      action={
        <div className="button-row">
          {admin && (
            <button type="button" onClick={() => setRules(true)}>
              <BellPlus size={16} aria-hidden="true" /> Add Alert Rules
            </button>
          )}
          <button type="button" onClick={() => setCollectors(true)}>
            <SlidersHorizontal size={16} aria-hidden="true" /> Collectors
          </button>
        </div>
      }
    >
      <ListState
        read={read}
        loading="Loading host health…"
        empty={
          <Empty title="No Host Metrics Yet">
            The Server's agent sends them within a few minutes, when it is up to
            date and metrics collection is on.
          </Empty>
        }
      >
        {h && (
          <Tabs
            label="Host health"
            active={tab}
            onChange={setTab}
            tabs={[
              {
                id: "problems",
                label: "Problems",
                badge: h.problems.length || undefined,
              },
              { id: "storage", label: "Storage" },
              { id: "compute", label: "CPU and Memory" },
              { id: "hardware", label: "Network and Sensors" },
              { id: "system", label: "Services and Updates" },
              { id: "processes", label: "Processes" },
            ]}
          >
            <div className="hosthealth">
              {tab === "problems" && <Problems problems={h.problems} />}
              {tab === "storage" && <Storage h={h} />}
              {tab === "compute" && <Compute h={h} />}
              {tab === "hardware" && <Hardware h={h} />}
              {tab === "system" && <System h={h} />}
              {tab === "processes" && <Processes h={h} />}
            </div>
          </Tabs>
        )}
      </ListState>
      {collectors && (
        <CollectorsDialog
          server={server}
          health={h ?? undefined}
          onClose={() => setCollectors(false)}
        />
      )}
      {rules && <StartersDialog onClose={() => setRules(false)} />}
    </Panel>
  );
}

function Problems({ problems }: { problems: HostProblem[] }) {
  if (!problems.length)
    return <Status tone="good">No problems in the latest readings</Status>;
  return (
    <ul className="hosthealth-problems">
      {problems.map((p) => (
        <li key={p.title}>
          <Status tone={levelTones[p.level]}>{levelWords[p.level]}</Status>
          <div>
            <strong>{p.title}</strong>
            {p.detail && <p>{p.detail}</p>}
          </div>
        </li>
      ))}
    </ul>
  );
}

/** Table is a titled table that says so when it has no rows. */
function Table({
  title,
  head,
  rows,
  none = "",
}: {
  title: string;
  head: string[];
  rows: ReactNode[][];
  none?: string;
}) {
  return (
    <section>
      <h3>{title}</h3>
      {rows.length === 0 ? (
        <p className="muted">{none}</p>
      ) : (
        <TableWrap label={title}>
          <table>
            <thead>
              <tr>
                {head.map((x) => (
                  <th scope="col" key={x}>
                    {x}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map(([first, ...cells], i) => (
                <tr key={i}>
                  <th scope="row">{first}</th>
                  {cells.map((c, j) => (
                    <td key={j}>{c}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}

const diskErrors = (d: HostDisk) => {
  const known = [d.reallocatedSectors, d.pendingSectors, d.mediaErrors].filter(
    (n) => n !== null,
  );
  return known.length ? fixed(known.reduce((a, b) => a + b, 0)) : "Unknown";
};

const arrayDisks = (a: HostArray) =>
  (a.disks ?? [])
    .filter((d) => !d.healthy || d.errors > 0)
    .map((d) => (
      <small key={d.name}>
        {d.name}: {d.healthy ? "" : "not healthy, "}
        {counted(d.errors, "error")}
      </small>
    ));

function Storage({ h }: { h: Health }) {
  return (
    <>
      <Table
        title="Disks"
        none="No disk readings."
        head={[
          "Disk",
          "Health",
          "Wear",
          "Temperature",
          "Powered On",
          "Errors",
          "Latency",
          "Queue",
          "Busy",
          "Throughput",
        ]}
        rows={h.disks.map((d) => [
          <>
            {d.device}
            {d.model && <small>{d.model}</small>}
          </>,
          d.healthy === null ? (
            <Status tone="unknown">Unknown</Status>
          ) : (
            <Status tone={d.healthy ? "good" : "bad"}>
              {d.healthy ? "Healthy" : "Failing"}
            </Status>
          ),
          fixed(d.wearPercent, "%"),
          fixed(d.temperature, " °C"),
          fixed(d.powerOnHours, " h"),
          diskErrors(d),
          fixed(d.latencyMs, " ms", 1),
          fixed(d.queue, "", 1),
          fixed(d.busyPercent, "%"),
          <span className="hosthealth-rate">
            {rate(d.readBytesPerSecond)} read
            <small>{rate(d.writeBytesPerSecond)} written</small>
          </span>,
        ])}
      />
      <Table
        title="Arrays and Pools"
        none="No RAID array, pool or Unraid array was found."
        head={["Name", "Kind", "State", "Devices", "Errors", "Used", "Size"]}
        rows={h.arrays.map((a) => [
          <>
            {a.name}
            {arrayDisks(a)}
          </>,
          arrayKinds[a.kind] ?? a.kind,
          <Status tone={a.healthy ? "good" : "bad"}>
            {a.state || (a.healthy ? "Healthy" : "Not healthy")}
            {a.syncPercent !== null &&
              `, ${fixed(a.syncPercent, "%", 1)} synced`}
          </Status>,
          fixed(a.devices) + (a.missing ? `, ${a.missing} missing` : ""),
          fixed(a.errors),
          size(a.usedBytes),
          size(a.sizeBytes),
        ])}
      />
      {h.datasets.length > 0 && (
        <Table
          title="Datasets"
          head={["Dataset", "Used", "Available"]}
          rows={h.datasets.map((d) => [
            d.name,
            bytes(d.usedBytes),
            bytes(d.availableBytes),
          ])}
        />
      )}
      <Table
        title="Filesystems"
        none="No filesystem readings."
        head={[
          "Mounted At",
          "Type",
          "State",
          "Space Used",
          "Size",
          "Inodes Used",
        ]}
        rows={h.filesystems.map((f) => [
          <span className="mono">{f.mount}</span>,
          f.type,
          f.missing ? (
            <Status tone="warn">Not mounted</Status>
          ) : f.readOnly ? (
            <Status tone="bad">Read-only</Status>
          ) : (
            <Status tone="good">Mounted</Status>
          ),
          fixed(usedPercent(f.sizeBytes, f.availableBytes), "%"),
          size(f.sizeBytes),
          fixed(usedPercent(f.inodes, f.inodesFree), "%"),
        ])}
      />
    </>
  );
}

function Compute({ h }: { h: Health }) {
  const m = h.memory;
  return (
    <>
      <MetricStrip
        label="Load and memory"
        items={[
          {
            label: "Load",
            value: fixed(h.cpu.load1, "", 2),
            detail: `${fixed(h.cpu.load5, "", 2)} over 5 minutes, ${fixed(h.cpu.load15, "", 2)} over 15`,
          },
          {
            label: "Memory Used",
            value: fixed(usedPercent(m.totalBytes, m.availableBytes), "%"),
            detail: `${size(m.availableBytes)} available of ${size(m.totalBytes)}`,
          },
          {
            label: "Swap Used",
            value:
              m.swapTotalBytes === 0
                ? "No swap"
                : fixed(usedPercent(m.swapTotalBytes, m.swapFreeBytes), "%"),
            detail: `${rate(m.swapInBytesPerSecond)} in, ${rate(m.swapOutBytesPerSecond)} out`,
          },
          {
            label: "Slowed Down by Heat",
            value: fixed(h.cpu.thermalThrottles),
            detail: "times since the server started",
          },
        ]}
      />
      <Facts
        items={[
          ["Cache", size(m.cachedBytes)],
          ["Buffers", size(m.buffersBytes)],
          ["Processes Stopped for Lack of Memory", fixed(m.oomKills)],
        ]}
      />
      <Table
        title="CPUs"
        none="No CPU readings."
        head={["CPU", "In Use", "Steal", "Speed"]}
        rows={h.cpu.cores.map((c) => [
          c.cpu,
          fixed(c.percent, "%"),
          fixed(c.stealPercent, "%", 1),
          c.hertz === null ? "Unknown" : fixed(c.hertz / 1e9, " GHz", 2),
        ])}
      />
      {h.gpus.length > 0 && (
        <Table
          title="GPUs"
          head={["GPU", "In Use", "Memory", "Temperature", "Power"]}
          rows={h.gpus.map((g) => [
            <>
              {g.name}
              <small>GPU {g.id}</small>
            </>,
            fixed(g.percent, "%"),
            `${size(g.memoryUsedBytes)} of ${size(g.memoryTotalBytes)}`,
            fixed(g.temperature, " °C"),
            fixed(g.watts, " W"),
          ])}
        />
      )}
    </>
  );
}

function Hardware({ h }: { h: Health }) {
  return (
    <>
      <Table
        title="Network Interfaces"
        none="No interface readings."
        head={["Interface", "State", "Speed", "Errors", "Drops"]}
        rows={h.links.map((l) => [
          <span className="mono">{l.device}</span>,
          l.up === null ? (
            <Status tone="unknown">Unknown</Status>
          ) : (
            <Status tone={l.up ? "good" : "neutral"}>
              {l.up ? "Up" : "Down"}
            </Status>
          ),
          linkSpeed(l.bitsPerSecond),
          fixed(l.errorsPerSecond, "/s", 2),
          fixed(l.dropsPerSecond, "/s", 2),
        ])}
      />
      <Facts
        items={[
          [
            "Tracked Connections",
            h.conntrackEntries === null
              ? "Unknown"
              : `${fixed(h.conntrackEntries)} of ${fixed(h.conntrackLimit)}`,
          ],
        ]}
      />
      <Table
        title="Temperatures, Fans and Power"
        none="This Server reports no sensors. Virtual machines rarely do."
        head={["Sensor", "Reading", "Limit"]}
        rows={h.sensors.map((s) => [
          <>
            {s.sensor}
            <small>{s.chip}</small>
          </>,
          sensorValue(s),
          s.limit === null ? "Not reported" : fixed(s.limit, " °C"),
        ])}
      />
    </>
  );
}

function services(h: Health) {
  if (h.failedUnits.length)
    return <Status tone="warn">{h.failedUnits.join(", ")}</Status>;
  return h.units.length ? <Status tone="good">None</Status> : "Unknown";
}

function clock(h: Health) {
  if (h.timeSynchronized === null) return "Unknown";
  return (
    <Status tone={h.timeSynchronized ? "good" : "warn"}>
      {h.timeSynchronized ? "Synchronized" : "Not synchronized"}
      {h.timeOffsetSeconds !== null &&
        `, ${fixed(Math.abs(h.timeOffsetSeconds) * 1000, " ms", 1)} off`}
    </Status>
  );
}

function System({ h }: { h: Health }) {
  const k = h.kernel;
  return (
    <>
      <Facts
        items={[
          ["Failed Services", services(h)],
          ["Clock", clock(h)],
          [
            "Updates",
            h.updatesPending === null
              ? "Unknown"
              : `${fixed(h.updatesPending)} pending, ${fixed(h.securityUpdatesPending)} for security`,
          ],
          [
            "Package Lists",
            h.packageListsAgeSeconds === null
              ? "Unknown"
              : `Refreshed ${counted(Math.round(h.packageListsAgeSeconds / 3600), "hour")} ago`,
          ],
          [
            "Restart",
            h.restartNeeded === null
              ? "Unknown"
              : h.restartNeeded
                ? "Needed"
                : "Not needed",
          ],
          [
            "Kernel",
            k.behind ? (
              <Status tone="warn">
                {k.release}, behind {k.newest}
              </Status>
            ) : (
              k.release || "Unknown"
            ),
          ],
        ]}
      />
      <Table
        title="Restarted Services"
        none="No service restarted by itself."
        head={["Service", "Restarts"]}
        rows={h.restartedUnits.map((u) => [
          <span className="mono">{u.name}</span>,
          fixed(u.count),
        ])}
      />
      <Table
        title="Certificate Files"
        none="No certificate files. Turn on Certificate Files under Collectors and list the folders to look in."
        head={["Certificate", "Expires", "File"]}
        rows={h.certificates.map((c) => {
          const left = daysLeft(c.expires);
          return [
            c.name,
            <Status tone={left < 0 ? "bad" : left < 14 ? "warn" : "good"}>
              {formatDateTime(c.expires)}
              {left < 0 ? ", expired" : `, ${counted(left, "day")} left`}
            </Status>,
            <span className="mono">{c.path}</span>,
          ];
        })}
      />
    </>
  );
}

function Processes({ h }: { h: Health }) {
  return (
    <Table
      title="Top Processes"
      none="No process readings. Top Processes is off until you turn it on under Collectors."
      head={["Process", "Container", "Count", "CPU", "Memory", "Disk"]}
      rows={h.processes.map((p) => [
        <span className="mono">{p.name}</span>,
        p.container || "None",
        fixed(p.count),
        fixed(p.cpuPercent, "%", 1),
        bytes(p.memoryBytes),
        rate(p.diskBytesPerSecond),
      ])}
    />
  );
}

function summary(s: HostSummary) {
  if (!s.at) return <Status tone="unknown">No readings</Status>;
  const words = [
    s.critical ? `${s.critical} critical` : "",
    s.warnings ? counted(s.warnings, "warning") : "",
  ]
    .filter(Boolean)
    .join(", ");
  if (!words) return <Status tone="good">No problems</Status>;
  return <Status tone={s.critical ? "bad" : "warn"}>{words}</Status>;
}

/** HostFleet lists every server's health, on Ingestion. */
export function HostFleet() {
  const read = useList<HostSummary[]>("/observe/host-health", {
    maxAge: 30_000,
  });
  usePoll(() => read.reload(), 60_000);
  const [open, setOpen] = useState<HostSummary | null>(null),
    [collectors, setCollectors] = useState(""),
    [rules, setRules] = useState(false);
  return (
    <>
      <HelpTip doc="hosthealth" className="muted">
        Agents read the health of each Server's disks, arrays, sensors, services
        and updates. Choose per Server what they read.
      </HelpTip>
      <div className="button-row">
        <button type="button" onClick={() => setRules(true)}>
          <BellPlus size={16} aria-hidden="true" /> Add Alert Rules
        </button>
      </div>
      <ListState
        read={read}
        loading="Loading host health…"
        empty={
          <Empty title="No Servers with Agents">
            Add a Server under Infrastructure first.
          </Empty>
        }
      >
        <TableWrap label="Host health" className="hosthealth">
          <table>
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Health</th>
                <th scope="col">Kernel</th>
                <th scope="col">Last Reading</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((s) => (
                <tr key={s.environmentId}>
                  <th scope="row">{s.name}</th>
                  <td>
                    {summary(s)}
                    {s.problems[0] && <small>{s.problems[0].title}</small>}
                  </td>
                  <td>
                    {s.kernel.release || "Unknown"}
                    {s.kernel.behind && <small>Behind {s.kernel.newest}</small>}
                  </td>
                  <td>{s.at ? <Ago at={s.at} /> : "Never"}</td>
                  <td>
                    <ActionGroup
                      target={s.name}
                      main={[
                        { label: "View", onSelect: () => setOpen(s) },
                        {
                          label: "Collectors",
                          onSelect: () => setCollectors(s.environmentId),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {open && (
        <Modal title={open.name} onClose={() => setOpen(null)} wide>
          <HostHealthPanel server={open.environmentId} admin={false} />
        </Modal>
      )}
      {collectors && (
        <CollectorsDialog
          server={collectors}
          onClose={() => setCollectors("")}
        />
      )}
      {rules && <StartersDialog onClose={() => setRules(false)} />}
    </>
  );
}
