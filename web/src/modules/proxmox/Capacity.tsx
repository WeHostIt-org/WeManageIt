// Proxmox monitoring, capacity and costs (docs/PROXMOX.md#monitoring):
// the cluster's Capacity, Costs and Monitoring tabs, the guest Metrics tab
// from Observe's metrics store, and the fit check the create, clone and
// migrate dialogs show.
import { useEffect, useState, type FormEvent } from "react";
import { ExternalLink } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { Badge, Empty, ErrorBox, Field } from "../../components/ui";
import { Panel, Status, bytes } from "../../components/workspace";
import {
  UID,
  exploreHash,
  runQuery,
  type Range,
  type Target,
} from "../observe/pages/api";
import { TimePicker, Viz } from "../observe/pages/common";
import type { Frame } from "../observe/lib/frames";
import { formatMoney } from "../costs/model";
import {
  costMonth,
  guestCharts,
  type Capacity,
  type Chart,
  type Costs,
  type Fit,
  type MonitorSettings,
  type NodeFacts,
} from "./model";
import SettingsSection, { differs } from "../../components/SettingsSection";

function useLoad<T>(path: string) {
  const [data, setData] = useState<T | null>(null),
    [error, setError] = useState(""),
    [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    api<T>(path)
      .then((d) => {
        if (live) {
          setData(d);
          setError("");
        }
      })
      .catch((e: unknown) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [path, tick]);
  return { data, error, setError, reload: () => setTick((t) => t + 1) };
}

const pct = (n: number) => `${Math.round(n * 100)}%`;
const days = (n: number | null) =>
  n === null
    ? "Not in sight"
    : n < 1
      ? "Within a day"
      : `${Math.round(n)} days`;

export function CapacityPanel({ cluster }: { cluster: string }) {
  const { data, error } = useLoad<Capacity>(`/proxmox/${cluster}/capacity`);
  if (!data) return <ErrorBox error={error} />;
  const s = data.settings;
  return (
    <>
      <p>
        Allocation counts running guests. Limits: {s.cpuOvercommit} vCPUs per
        core, memory {s.memoryOvercommit} times the node&apos;s, thin disk{" "}
        {s.diskOvercommit} times the storage&apos;s; a forecast to run out
        within {s.forecastDays} days raises an alert. Change them under
        Monitoring.
      </p>
      <Panel title="Nodes" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Node capacity">
            <thead>
              <tr>
                <th>NODE</th>
                <th>VCPUS</th>
                <th>MEMORY ALLOCATED</th>
                <th>MEMORY USED</th>
                <th>GUESTS</th>
                <th>MEMORY FULL IN</th>
                <th>STATE</th>
              </tr>
            </thead>
            <tbody>
              {data.nodes.map((n) => (
                <tr key={n.node}>
                  <td>{n.node}</td>
                  <td>
                    {n.vcpus} of {n.cpus} ({n.cpuRatio}x)
                  </td>
                  <td>
                    {bytes(n.memoryAllocated)} of {bytes(n.memoryTotal)} (
                    {pct(n.memoryRatio)})
                  </td>
                  <td>{bytes(n.memoryUsed)}</td>
                  <td>{n.guests}</td>
                  <td>{days(n.forecastDays)}</td>
                  <td>
                    {!n.online ? (
                      <Status tone="unknown">Offline</Status>
                    ) : n.over.length ? (
                      <Status tone="warn">Over {n.over.join(", ")}</Status>
                    ) : (
                      <Status tone="good">Within limits</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Storage" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Storage capacity">
            <thead>
              <tr>
                <th>STORAGE</th>
                <th>NODE</th>
                <th>USED</th>
                <th>ALLOCATED</th>
                <th>FULL IN</th>
                <th>STATE</th>
              </tr>
            </thead>
            <tbody>
              {data.storage.map((x) => (
                <tr key={x.key}>
                  <td>{x.name}</td>
                  <td>{x.shared ? "Shared" : x.node}</td>
                  <td>
                    {bytes(x.used)} of {bytes(x.total)}
                  </td>
                  <td>
                    {x.allocated > 0
                      ? `${bytes(x.allocated)} (${x.ratio}x)`
                      : "No guest disks"}
                  </td>
                  <td>{days(x.forecastDays)}</td>
                  <td>
                    {x.over ? (
                      <Status tone="warn">Over the thin limit</Status>
                    ) : (
                      <Status tone="good">Within limits</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Right-Sizing" flush>
        {data.rightSizing.length === 0 ? (
          <Empty title="No Suggestions">
            {s.rightSizing
              ? "No guest uses far less than it has over the kept samples."
              : "Right-sizing is off under Monitoring."}
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Right-sizing suggestions">
              <thead>
                <tr>
                  <th>GUEST</th>
                  <th>NODE</th>
                  <th>CPUS</th>
                  <th>MEMORY</th>
                  <th>AVERAGE USE</th>
                  <th>SUGGESTED</th>
                </tr>
              </thead>
              <tbody>
                {data.rightSizing.map((g) => (
                  <tr key={g.vmid}>
                    <td>
                      {g.name} ({g.vmid})
                    </td>
                    <td>{g.node}</td>
                    <td>{g.cpus}</td>
                    <td>{bytes(g.memory)}</td>
                    <td>
                      CPU {pct(g.cpuAverage)}, memory {pct(g.memoryAverage)}{" "}
                      over {g.samples} samples
                    </td>
                    <td>
                      {g.suggestCpus} CPUs, {bytes(g.suggestMemory)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}

const money = (micro: number, currency: string) =>
  formatMoney({ amount: String(micro / 1e6), currency });

export function CostsPanel({ cluster }: { cluster: string }) {
  const [month, setMonth] = useState("");
  const { data, error } = useLoad<Costs>(
    `/proxmox/${cluster}/costs${month ? `?month=${month}` : ""}`,
  );
  return (
    <>
      <div className="form-actions">
        <Field label="Month">
          <input
            type="month"
            value={costMonth(month, data)}
            onChange={(e) => setMonth(e.target.value)}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      {data && (
        <>
          <p>
            {data.month}: {money(data.total, data.currency)} for the nodes,
            shared to guests by{" "}
            {data.rule === "allocated"
              ? "their allocated cores and memory"
              : data.rule === "used"
                ? "their average use"
                : data.rule === "equal"
                  ? "equal shares"
                  : "fixed shares"}
            ; {money(data.unallocated, data.currency)} is not allocated to a
            guest. Node costs come from Cost Tracking.
          </p>
          {data.missing.length > 0 && (
            <p>No cost is entered for {data.missing.join(", ")}.</p>
          )}
          {data.note && <p className="panel-note">{data.note}</p>}
          <Panel title="Nodes" flush>
            <div className="table-scroll" tabIndex={0}>
              <table aria-label="Node costs">
                <thead>
                  <tr>
                    <th>NODE</th>
                    <th>COST</th>
                    <th>ALLOCATED</th>
                    <th>UNALLOCATED</th>
                  </tr>
                </thead>
                <tbody>
                  {data.nodes.map((n) => (
                    <tr key={n.node}>
                      <td>{n.node}</td>
                      <td>{money(n.cost, data.currency)}</td>
                      <td>{pct(n.allocated)}</td>
                      <td>{money(n.unallocated, data.currency)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel
            title={`By ${data.groupBy === "pool" ? "Pool" : data.groupBy === "node" ? "Node" : "Tag"}`}
            flush
          >
            <div className="table-scroll" tabIndex={0}>
              <table aria-label="Costs by group">
                <thead>
                  <tr>
                    <th>GROUP</th>
                    <th>GUESTS</th>
                    <th>COST</th>
                  </tr>
                </thead>
                <tbody>
                  {data.groups.map((g) => (
                    <tr key={g.group}>
                      <td>{g.group || "None"}</td>
                      <td>{g.guests}</td>
                      <td>{money(g.cost, data.currency)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel title="Guests" flush>
            <div className="table-scroll" tabIndex={0}>
              <table aria-label="Guest costs">
                <thead>
                  <tr>
                    <th>GUEST</th>
                    <th>NODE</th>
                    <th>SHARE</th>
                    <th>COST</th>
                    <th>NOTES</th>
                  </tr>
                </thead>
                <tbody>
                  {data.guests.map((g) => (
                    <tr key={g.vmid}>
                      <td>
                        {g.name} ({g.vmid})
                      </td>
                      <td>{g.node}</td>
                      <td>{pct(g.share)}</td>
                      <td>{money(g.cost, data.currency)}</td>
                      <td>
                        {g.idle && <Badge tone="warn">Idle</Badge>}{" "}
                        {g.oversized && <Badge tone="warn">Oversized</Badge>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        </>
      )}
    </>
  );
}

export function MonitoringPanel({ cluster }: { cluster: string }) {
  const path = `/proxmox/${cluster}/monitor-settings`;
  const { data, error, setError } = useLoad<MonitorSettings>(path);
  const facts = useLoad<NodeFacts[]>(`/proxmox/${cluster}/node-facts`);
  const [s, setS] = useState<MonitorSettings | null>(null),
    [base, setBase] = useState<MonitorSettings | null>(null),
    [saved, setSaved] = useState(false),
    [checking, setChecking] = useState(false);
  useEffect(() => {
    if (data) {
      setS(data);
      setBase(data);
    }
  }, [data]);
  if (!s) return <ErrorBox error={error} />;
  const set = (p: Partial<MonitorSettings>) => {
    setS({ ...s, ...p });
    setSaved(false);
  };
  const num = (k: keyof MonitorSettings, label: string, step = 1) => (
    <Field label={label}>
      <input
        type="number"
        min={0}
        step={step}
        value={s[k] as number}
        onChange={(e) => set({ [k]: Number(e.target.value) })}
      />
    </Field>
  );
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const next = await api<MonitorSettings>(path, "PUT", s);
      setS(next);
      setBase(next);
      setSaved(true);
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  async function checkNow() {
    setChecking(true);
    try {
      await api(`/proxmox/${cluster}/node-facts`, "POST");
      facts.reload();
    } catch (err) {
      facts.setError(message(err));
    } finally {
      setChecking(false);
    }
  }
  return (
    <>
      <Panel
        title="Node Checks"
        flush
        action={
          <button
            type="button"
            disabled={checking}
            onClick={() => void checkNow()}
          >
            Check Now
          </button>
        }
      >
        <ErrorBox error={facts.error} />
        {facts.data?.length === 0 ? (
          <Empty title="Not Checked Yet">
            The nodes are checked every {s.monitorMinutes} minutes.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Node checks">
              <thead>
                <tr>
                  <th>NODE</th>
                  <th>UPDATES</th>
                  <th>DISKS</th>
                  <th>ZFS</th>
                  <th>CERTIFICATES</th>
                  <th>CHECKED</th>
                </tr>
              </thead>
              <tbody>
                {facts.data?.map((n) => {
                  const bad = n.disks.filter(
                    (d) => d.health && !/^(passed|ok)$/i.test(d.health),
                  );
                  const sick = n.zfs.filter((z) => z.health !== "ONLINE");
                  const next = n.certificates
                    .map((c) => c.notAfter)
                    .sort((a, b) => a - b)[0];
                  return (
                    <tr key={n.node}>
                      <td>{n.node}</td>
                      <td>
                        {n.updates}
                        {n.updatesSince &&
                          `, waiting since ${formatDate(n.updatesSince)}`}
                      </td>
                      <td>
                        {bad.length ? (
                          <Status tone="bad">{bad.length} failing</Status>
                        ) : (
                          <Status tone="good">{n.disks.length} healthy</Status>
                        )}
                      </td>
                      <td>
                        {sick.length ? (
                          <Status tone="bad">
                            {sick
                              .map((z) => `${z.name} ${z.health}`)
                              .join(", ")}
                          </Status>
                        ) : n.zfs.length ? (
                          <Status tone="good">{n.zfs.length} online</Status>
                        ) : (
                          "None"
                        )}
                      </td>
                      <td>
                        {next
                          ? `Next expires ${formatDate(next * 1000)}`
                          : "None read"}
                      </td>
                      <td>
                        {formatDateTime(n.checkedAt)}
                        {n.errors.length > 0 && <p>{n.errors.join("; ")}</p>}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <form onSubmit={submit} className="settings-sections">
        <SettingsSection
          title="Checks and Alerts"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, [
            "metrics",
            "monitorMinutes",
            "backupDays",
            "backupSkipTag",
            "updateDays",
            "certDays",
            "templateDays",
            "stoppedAlert",
            "diskAlert",
          ])}
        >
          <label className="check">
            <input
              type="checkbox"
              checked={s.metrics}
              onChange={(e) => set({ metrics: e.target.checked })}
            />
            Record metrics in Observe
          </label>
          {num("monitorMinutes", "Check Nodes Every (Minutes)")}
          {num("backupDays", "Alert Without a Backup (Days)")}
          <Field label="Skip Guests Tagged">
            <input
              value={s.backupSkipTag}
              onChange={(e) => set({ backupSkipTag: e.target.value })}
            />
          </Field>
          {num("updateDays", "Alert on Waiting Updates (Days)")}
          {num("certDays", "Alert Before Certificates Expire (Days)")}
          {num("templateDays", "Alert on Old Templates (Days)")}
          <label className="check">
            <input
              type="checkbox"
              checked={s.stoppedAlert}
              onChange={(e) => set({ stoppedAlert: e.target.checked })}
            />
            Alert when a guest set to start at boot is stopped
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.diskAlert}
              onChange={(e) => set({ diskAlert: e.target.checked })}
            />
            Alert on failing disks and degraded ZFS pools
          </label>
        </SettingsSection>
        <SettingsSection
          title="Capacity"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, [
            "cpuOvercommit",
            "memoryOvercommit",
            "diskOvercommit",
            "forecastDays",
            "rightSizing",
            "rightSizePercent",
          ])}
        >
          {num("cpuOvercommit", "vCPUs Per Core", 0.1)}
          {num("memoryOvercommit", "Memory Overcommit", 0.1)}
          {num("diskOvercommit", "Thin Disk Overcommit", 0.1)}
          {num("forecastDays", "Alert When Full Within (Days)")}
          <label className="check">
            <input
              type="checkbox"
              checked={s.rightSizing}
              onChange={(e) => set({ rightSizing: e.target.checked })}
            />
            Suggest right-sizing
          </label>
          {num("rightSizePercent", "Right-Size Below (Percent Used)")}
        </SettingsSection>
        <SettingsSection
          title="Costs"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, ["costRule", "costGroupBy", "fixedShares"])}
        >
          <Field label="Share Node Costs By">
            <select
              value={s.costRule}
              onChange={(e) => set({ costRule: e.target.value })}
            >
              <option value="allocated">Allocated Cores and Memory</option>
              <option value="used">Average Use</option>
              <option value="equal">Equal Shares</option>
              <option value="fixed">Fixed Shares</option>
            </select>
          </Field>
          <Field label="Group Costs By">
            <select
              value={s.costGroupBy}
              onChange={(e) => set({ costGroupBy: e.target.value })}
            >
              <option value="tag">Tag</option>
              <option value="pool">Pool</option>
              <option value="node">Node</option>
            </select>
          </Field>
          {s.costRule === "fixed" && (
            <Field label="Fixed Shares (Guest ID=Percent)">
              <input
                value={Object.entries(s.fixedShares)
                  .map(([k, v]) => `${k}=${v}`)
                  .join(", ")}
                placeholder="100=50, 101=25"
                onChange={(e) =>
                  set({
                    fixedShares: Object.fromEntries(
                      e.target.value
                        .split(/[\s,]+/)
                        .map((p) => p.split("="))
                        .filter(([k, v]) => k && v && !Number.isNaN(Number(v)))
                        .map(([k, v]) => [k, Number(v)]),
                    ),
                  })
                }
              />
            </Field>
          )}
        </SettingsSection>
        {saved && <p role="status">Saved.</p>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" className="primary">
            Save Settings
          </button>
        </div>
      </form>
    </>
  );
}

/** FitCheck says whether a guest of this size fits the node chosen. */
export function FitCheck({
  cluster,
  node,
  cores,
  memoryMiB,
  diskGiB,
  storage,
  vmid,
}: {
  cluster: string;
  node: string;
  cores?: number;
  memoryMiB?: number;
  diskGiB?: number;
  storage?: string;
  vmid?: number;
}) {
  const [fit, setFit] = useState<Fit | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    if (!node) return;
    const q = new URLSearchParams({ node });
    if (vmid) q.set("vmid", String(vmid));
    if (cores) q.set("cores", String(cores));
    if (memoryMiB) q.set("memory", String(memoryMiB));
    if (diskGiB) q.set("disk", String(diskGiB));
    if (storage) q.set("storage", storage);
    let live = true;
    const t = setTimeout(() => {
      api<Fit>(`/proxmox/${cluster}/fit?${q.toString()}`)
        .then((f) => {
          if (live) {
            setFit(f);
            setError("");
          }
        })
        .catch((e: unknown) => live && setError(message(e)));
    }, 300);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [cluster, node, cores, memoryMiB, diskGiB, storage, vmid]);
  if (error) return <p>The fit check could not run: {error}</p>;
  if (!fit) return null;
  return (
    <div role="status">
      {fit.fits ? (
        <Status tone={fit.warnings.length ? "warn" : "good"}>
          {fit.warnings.length ? "Fits, past a limit" : "Fits"}
        </Status>
      ) : (
        <Status tone="bad">Does not fit</Status>
      )}
      <p>
        {node} afterwards: {fit.node.vcpus} vCPUs of {fit.node.cpus},{" "}
        {bytes(fit.node.memoryAllocated)} of {bytes(fit.node.memoryTotal)}{" "}
        memory allocated
        {fit.storage &&
          `; ${fit.storage.name} ${bytes(fit.storage.allocated)} allocated of ${bytes(fit.storage.total)}`}
        .
      </p>
      {fit.warnings.length > 0 && <p>{fit.warnings.join(" ")}</p>}
    </div>
  );
}

const targets = (c: Chart): Target[] =>
  c.exprs.map(([legend, expr], n) => ({
    refId: String.fromCharCode(65 + n),
    datasource: { uid: UID.metrics, type: "prometheus" },
    expr,
    legendFormat: legend,
  }));

export function GuestMetrics({
  cluster,
  vmid,
}: {
  cluster: string;
  vmid: number;
}) {
  const charts = guestCharts(cluster, vmid);
  const [range, setRange] = useState<Range>({ from: "now-24h", to: "now" }),
    [frames, setFrames] = useState<Record<string, Frame[]> | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [tick, setTick] = useState(0);
  useEffect(() => {
    const ctl = new AbortController();
    setBusy(true);
    setError("");
    runQuery(
      {
        from: range.from,
        to: range.to,
        panels: charts.map((c) => ({
          id: c.id,
          queries: targets(c),
          maxDataPoints: 400,
        })),
      },
      ctl.signal,
    )
      .then((res) => {
        const f: Record<string, Frame[]> = {};
        for (const c of charts) {
          const results = res.panels?.[c.id]?.results ?? {};
          f[c.id] = Object.values(results).flatMap((r) => r.frames ?? []);
        }
        setFrames(f);
      })
      .catch((err: unknown) => {
        if (!ctl.signal.aborted)
          setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!ctl.signal.aborted) setBusy(false);
      });
    return () => ctl.abort();
    // charts derive from cluster and vmid.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster, vmid, range.from, range.to, tick]);
  const empty =
    frames !== null &&
    charts.every((c) =>
      (frames[c.id] ?? []).every(
        (fr) => (fr.fields[0]?.values.length ?? 0) === 0,
      ),
    );
  return (
    <>
      <div className="db-history-bar">
        <TimePicker
          value={range}
          onChange={setRange}
          onRefresh={() => setTick(tick + 1)}
          busy={busy}
        />
        <p className="help-text">
          Recorded with each poll of the cluster while metrics are on under
          Monitoring, and kept as long as Observe keeps metrics.
        </p>
      </div>
      <ErrorBox error={error} />
      {empty ? (
        <Empty title="No Metrics Yet">
          Metrics are recorded with each poll while the guest runs and metrics
          are on under the cluster&apos;s Monitoring tab.
        </Empty>
      ) : (
        <div className="db-history">
          {charts.map((c) => (
            <Panel
              key={c.id}
              title={c.title}
              action={
                <a
                  className="button"
                  href={exploreHash({
                    ds: UID.metrics,
                    queries: targets(c),
                    range,
                  })}
                >
                  <ExternalLink size={16} aria-hidden="true" />
                  Open In Explore
                  <span className="sr-only">: {c.title}</span>
                </a>
              }
            >
              <Viz
                type="timeseries"
                title={c.title}
                frames={frames?.[c.id] ?? []}
                range={range}
                height={220}
                loading={busy && frames === null}
                onRange={setRange}
                fieldConfig={{ defaults: { unit: c.unit }, overrides: [] }}
                options={{
                  legend: { displayMode: "list", placement: "bottom" },
                  tooltip: { mode: "multi" },
                }}
              />
            </Panel>
          ))}
        </div>
      )}
    </>
  );
}
