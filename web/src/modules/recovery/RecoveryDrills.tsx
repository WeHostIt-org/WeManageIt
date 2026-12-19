// Recovery drills (docs/RECOVERY.md#drills): drill targets (Servers set
// apart for rehearsals), drill schedules, the drills that ran and what
// they measured against the objectives.
import { useCallback, useEffect, useState } from "react";
import { CalendarClock, Pencil, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  cleanupStatus,
  measuredText,
  resultTone,
  scheduleProblems,
  scheduleStatus,
  endpointLines,
  portList,
  targetKindLabels,
  targetProblems,
  targetWhere,
  type DrillResult,
  type DrillSchedule,
  type DrillTarget,
  type DrillTargetList,
  type ProductionCredentials,
  type TargetKind,
} from "./drillModel";
import { runStatus, runsLink, type RunSummary } from "./runModel";
import { plansLink } from "./planModel";
import "./recovery.css";

type PlanItem = {
  id: string;
  name: string;
  publishedVersion: number;
  archived: boolean;
};

export default function RecoveryDrillsPage() {
  const [targets, setTargets] = useState<DrillTargetList | null>(null),
    [schedules, setSchedules] = useState<DrillSchedule[] | null>(null),
    [canSchedule, setCanSchedule] = useState(false),
    [drills, setDrills] = useState<RunSummary[] | null>(null),
    [results, setResults] = useState<DrillResult[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [editTarget, setEditTarget] = useState<DrillTarget | "new" | null>(null),
    [editSchedule, setEditSchedule] = useState<DrillSchedule | "new" | null>(
      null,
    );
  const load = useCallback(async () => {
    try {
      const [t, s, d, r] = await Promise.all([
        api<DrillTargetList>("/recovery/drill-targets"),
        api<{ schedules: DrillSchedule[]; canSchedule: boolean }>(
          "/recovery/drill-schedules",
        ),
        api<{ runs: RunSummary[] }>("/recovery/runs?kind=drill&limit=20"),
        api<{ results: DrillResult[] }>("/recovery/drill-results?limit=100"),
      ]);
      setTargets(t);
      setSchedules(s.schedules);
      setCanSchedule(s.canSchedule);
      setDrills(d.runs);
      setResults(r.results);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, {
    dirty: () => editTarget !== null || editSchedule !== null,
  });
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="RECOVERY"
        title="Recovery Drills"
        description="Rehearse published plans on Servers set apart for drills, and see what they measured against the objectives. Start a drill from its plan."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!targets && !error && (
        <LoadingPlaceholder label="Loading…" kind="table" />
      )}
      {targets && (
        <Panel
          title="Drill Targets"
          meta={`Servers tagged ${targets.drillTag}`}
        >
          {targets.canManage && (
            <div className="toolbar">
              <button type="button" onClick={() => setEditTarget("new")}>
                <Plus size={16} aria-hidden="true" /> Add Target
              </button>
            </div>
          )}
          {targets.targets.length === 0 ? (
            <Empty title="No Drill Targets">
              Tag a Server that runs nothing in production with{" "}
              <code>{targets.drillTag}</code>, then add it here.
            </Empty>
          ) : (
            <div className="table-wrap">
              <table aria-label="Drill targets">
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col">Runs On</th>
                    <th scope="col">Isolation</th>
                    {targets.canManage && <th scope="col">Actions</th>}
                  </tr>
                </thead>
                <tbody>
                  {targets.targets.map((t) => (
                    <tr key={t.id}>
                      <td>
                        {t.name}
                        {!t.enabled && <span className="muted"> · Off</span>}
                      </td>
                      <td className="recovery-wrap">{targetWhere(t)}</td>
                      <td>
                        {t.isolated ? (
                          <Status tone="good">Set Apart</Status>
                        ) : (
                          <>
                            <Status tone="bad">Not Shown</Status>{" "}
                            <span className="muted recovery-wrap">
                              {t.problem}
                            </span>
                          </>
                        )}
                      </td>
                      {targets.canManage && (
                        <td>
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => setEditTarget(t)}
                            aria-label={`Edit ${t.name}`}
                          >
                            <Pencil size={16} aria-hidden="true" /> Edit
                          </button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
      {schedules && (
        <Panel title="Schedules" meta={`${schedules.length} schedules`}>
          {canSchedule && (
            <div className="toolbar">
              <button
                type="button"
                onClick={() => setEditSchedule("new")}
                disabled={!targets?.targets.length}
              >
                <CalendarClock size={16} aria-hidden="true" /> Add Schedule
              </button>
            </div>
          )}
          {schedules.length === 0 ? (
            <Empty title="No Schedules">
              A schedule runs a plan's drill every so many days, as the person
              who saved it.
            </Empty>
          ) : (
            <div className="table-wrap">
              <table aria-label="Drill schedules">
                <thead>
                  <tr>
                    <th scope="col">Plan</th>
                    <th scope="col">Target</th>
                    <th scope="col">Every</th>
                    <th scope="col">Next Drill</th>
                    <th scope="col">Runs As</th>
                    <th scope="col">Status</th>
                    {canSchedule && <th scope="col">Actions</th>}
                  </tr>
                </thead>
                <tbody>
                  {schedules.map((s) => {
                    const [text, tone] = scheduleStatus(s);
                    return (
                      <tr key={s.id}>
                        <td>{s.planName}</td>
                        <td>{s.targetName}</td>
                        <td>{s.everyDays} days</td>
                        <td>{s.enabled ? formatDateTime(s.nextAt) : "–"}</td>
                        <td>{s.runAs}</td>
                        <td>
                          <Status tone={tone}>{text}</Status>
                          {s.pausedReason && (
                            <span className="muted recovery-wrap">
                              {" "}
                              {s.pausedReason}
                            </span>
                          )}
                        </td>
                        {canSchedule && (
                          <td>
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setEditSchedule(s)}
                              aria-label={`Edit the schedule of ${s.planName}`}
                            >
                              <Pencil size={16} aria-hidden="true" /> Edit
                            </button>
                          </td>
                        )}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
      {drills && (
        <Panel title="Recent Drills" meta={`${drills.length} shown`}>
          {drills.length === 0 ? (
            <Empty title="No Drills">
              No drill has run yet. Open a published plan and choose Start
              Drill. <a href={plansLink()}>Recovery Plans</a>
            </Empty>
          ) : (
            <div className="table-wrap">
              <table aria-label="Recent drills">
                <thead>
                  <tr>
                    <th scope="col">Plan</th>
                    <th scope="col">State</th>
                    <th scope="col">Steps Succeeded</th>
                    <th scope="col">Started</th>
                    <th scope="col">By</th>
                  </tr>
                </thead>
                <tbody>
                  {drills.map((r) => {
                    const [text, tone] = runStatus(r.state, r.mode);
                    return (
                      <tr key={r.id}>
                        <td>
                          <a href={runsLink(r.id)}>{r.planName}</a>{" "}
                          <span className="muted">v{r.planVersion}</span>
                        </td>
                        <td>
                          <Status tone={tone}>{text}</Status>
                        </td>
                        <td>
                          {r.done} of {r.steps}
                        </td>
                        <td>
                          <Ago at={r.startedAt ?? r.createdAt} />
                        </td>
                        <td>{r.startedBy}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
      {targets?.canManage && <ProductionCredentialsPanel />}
      {results && (
        <Panel title="Measured Results" meta={`${results.length} services`}>
          {results.length === 0 ? (
            <Empty title="No Results">
              Measured times appear here once a drill ends.
            </Empty>
          ) : (
            <ResultTable results={results} showDrill />
          )}
        </Panel>
      )}
      {editTarget && targets && (
        <TargetDialog
          target={editTarget === "new" ? null : editTarget}
          drillTag={targets.drillTag}
          kinds={targets.kinds ?? ["server"]}
          connections={targets.connections ?? []}
          onClose={() => setEditTarget(null)}
          onSaved={() => {
            setEditTarget(null);
            setNotice("Drill target saved.");
            void load();
          }}
        />
      )}
      {editSchedule && targets && (
        <ScheduleDialog
          schedule={editSchedule === "new" ? null : editSchedule}
          targets={targets.targets.filter((t) => t.enabled)}
          onClose={() => setEditSchedule(null)}
          onSaved={() => {
            setEditSchedule(null);
            setNotice("Drill schedule saved. It runs as you.");
            void load();
          }}
        />
      )}
    </>
  );
}

// ResultTable lists measured times against the objectives, each with how
// it was measured.
export function ResultTable({
  results,
  showDrill = false,
}: {
  results: DrillResult[];
  showDrill?: boolean;
}) {
  return (
    <div className="table-wrap">
      <table aria-label="Measured results">
        <thead>
          <tr>
            {showDrill && <th scope="col">Drill</th>}
            <th scope="col">Service</th>
            <th scope="col">Measured</th>
            <th scope="col">How It Was Measured</th>
          </tr>
        </thead>
        <tbody>
          {results.map((r) => (
            <tr key={r.runId + r.service}>
              {showDrill && (
                <td>
                  <a href={runsLink(r.runId)}>{r.planName}</a>
                  <br />
                  <span className="muted">
                    {r.target} · {formatDateTime(r.at)}
                  </span>
                </td>
              )}
              <td>
                <Status tone={resultTone(r)}>{r.name || r.service}</Status>
              </td>
              <td>
                {r.counted ? (
                  <>
                    {measuredText(
                      "RTO",
                      r.rtoSeconds,
                      r.rtoMinutes,
                      r.rtoWithin,
                    )}
                    <br />
                    {measuredText(
                      "RPO",
                      r.rpoSeconds,
                      r.rpoMinutes,
                      r.rpoWithin,
                    )}
                  </>
                ) : (
                  <span className="recovery-wrap">Not counted: {r.why}</span>
                )}
              </td>
              <td className="recovery-wrap">{r.method}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// DrillFacts shows a drill's target, cleanup and leftovers in its run view.
export function DrillFacts({
  target,
  cleanup,
  leftovers,
  cost = "",
  currency = "",
}: {
  target: string;
  cleanup: Parameters<typeof cleanupStatus>[0];
  leftovers: string[];
  cost?: string;
  currency?: string;
}) {
  const status = cleanupStatus(cleanup);
  return (
    <section className="notice" aria-label="Drill">
      <p>
        <strong>Drill</strong> on drill target {target || "(gone)"}. It acts on
        that target only and sends no notifications.{" "}
        {status && <Status tone={status[1]}>{status[0]}</Status>}
      </p>
      {cost && (
        <p>
          Its ephemeral server cost {cost}
          {currency ? " " + currency : ""}, counting every started hour.
        </p>
      )}
      {leftovers.length > 0 && (
        <ul className="plain-list" aria-label="Leftovers">
          {leftovers.map((l) => (
            <li key={l} className="recovery-wrap">
              {l}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function TargetDialog({
  target,
  drillTag,
  kinds,
  connections,
  onClose,
  onSaved,
}: {
  target: DrillTarget | null;
  drillTag: string;
  kinds: TargetKind[];
  connections: { id: string; name: string }[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [servers, setServers] = useState<{ id: string; name: string }[]>([]),
    [name, setName] = useState(target?.name ?? ""),
    [kind, setKind] = useState<TargetKind>(target?.kind ?? "server"),
    [server, setServer] = useState(target?.serverId ?? ""),
    [connection, setConnection] = useState(target?.cloudConnection ?? ""),
    [cloudType, setCloudType] = useState(target?.cloudType ?? ""),
    [cloudLocation, setCloudLocation] = useState(target?.cloudLocation ?? ""),
    [cloudImage, setCloudImage] = useState(target?.cloudImage ?? ""),
    [sandboxImage, setSandboxImage] = useState(target?.sandboxImage ?? ""),
    [prepareMinutes, setPrepareMinutes] = useState(
      target?.prepareMinutes || 30,
    ),
    [drillCap, setDrillCap] = useState(target?.drillCostCap ?? ""),
    [monthCap, setMonthCap] = useState(target?.monthlyCostCap ?? ""),
    [reachCheck, setReachCheck] = useState(target?.reachCheck ?? true),
    [endpoints, setEndpoints] = useState(
      (target?.productionEndpoints ?? []).join("\n"),
    ),
    [ports, setPorts] = useState(
      (target?.productionPorts ?? [22, 80, 443, 3306, 5432, 6379, 27017]).join(
        ", ",
      ),
    ),
    [enabled, setEnabled] = useState(target?.enabled ?? true),
    [credentials, setCredentials] = useState(!!target?.credentialsBy),
    [policyEnv, setPolicyEnv] = useState(target?.policyEnv ?? false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<{ servers: { id: string; name: string }[] }>("/recovery/catalog")
      .then((c) => setServers(c.servers ?? []))
      .catch((e) => setError(message(e)));
  }, []);
  async function save() {
    setBusy(true);
    try {
      await api(
        "/recovery/drill-targets" +
          (target ? "/" + encodeURIComponent(target.id) : ""),
        target ? "PUT" : "POST",
        {
          name,
          kind,
          serverId: kind === "cloud" ? "" : server,
          cloudConnection: connection,
          cloudType,
          cloudLocation,
          cloudImage,
          sandboxImage,
          prepareMinutes,
          reachCheck,
          productionEndpoints: endpointLines(endpoints),
          productionPorts: portList(ports),
          drillCostCap: kind === "cloud" ? drillCap.trim() : "",
          monthlyCostCap: kind === "cloud" ? monthCap.trim() : "",
          enabled,
          receivesCredentials: credentials,
          policyEnv,
          version: target?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={target ? `Edit ${target.name}` : "Add Drill Target"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} stay />
        <Field label="Name" required>
          <input
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label="Drills Run On"
          hint="A Server set apart; an ephemeral cloud server made for each drill and destroyed after it; or an internal Docker network and sandbox on a host."
        >
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as TargetKind)}
          >
            {kinds.map((k) => (
              <option key={k} value={k}>
                {targetKindLabels[k]}
              </option>
            ))}
          </select>
        </Field>
        {kind !== "cloud" && (
          <Field
            label={kind === "docker" ? "Docker Host" : "Server"}
            required
            hint={`It must carry the tag ${drillTag}, back up through no backup policy, run no service Recovery protects, have no recovery objectives and be named by no plan.`}
          >
            <select value={server} onChange={(e) => setServer(e.target.value)}>
              <option value="">Choose a Server</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kind === "cloud" && (
          <>
            <Field
              label="Cloud Connection"
              required
              hint="It must allow creating and destroying servers. Its rails, the Change Calendar and its Approvals apply to each drill's server, and whoever runs the drill needs the Create and Destroy Cloud Servers rights."
            >
              <select
                value={connection}
                onChange={(e) => setConnection(e.target.value)}
              >
                <option value="">Choose a Connection</option>
                {connections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
            <div className="form-grid">
              <Field label="Server Type" required>
                <input
                  maxLength={200}
                  value={cloudType}
                  onChange={(e) => setCloudType(e.target.value)}
                />
              </Field>
              <Field label="Location" required>
                <input
                  maxLength={200}
                  value={cloudLocation}
                  onChange={(e) => setCloudLocation(e.target.value)}
                />
              </Field>
              <Field label="Image" required>
                <input
                  maxLength={200}
                  value={cloudImage}
                  onChange={(e) => setCloudImage(e.target.value)}
                />
              </Field>
            </div>
            <div className="form-grid">
              <Field
                label="Cost Cap per Drill"
                required
                hint={`In the connection's currency${target?.currency ? " (" + target.currency + ")" : ""}, for example 5 or 12.50. A drill expected to cost more is refused; one that reaches it stops.`}
              >
                <input
                  inputMode="decimal"
                  maxLength={20}
                  value={drillCap}
                  onChange={(e) => setDrillCap(e.target.value)}
                />
              </Field>
              <Field
                label="Cost Cap per Month"
                required
                hint={`All drills on this target in a calendar month (UTC).${target?.monthCost ? " Spent this month: " + target.monthCost + (target.currency ? " " + target.currency : "") + "." : ""}`}
              >
                <input
                  inputMode="decimal"
                  maxLength={20}
                  value={monthCap}
                  onChange={(e) => setMonthCap(e.target.value)}
                />
              </Field>
            </div>
          </>
        )}
        {kind === "docker" && (
          <Field
            label="Sandbox Image"
            required
            hint="An image already on the host, for example alpine:3.20. A drill never pulls images; the sandbox runs read-only, with no capabilities, on its own internal network."
          >
            <input
              maxLength={300}
              value={sandboxImage}
              onChange={(e) => setSandboxImage(e.target.value)}
            />
          </Field>
        )}
        {kind !== "server" && (
          <Field
            label="Minutes to Prepare"
            hint="How long a drill waits for its server or sandbox before it stops."
          >
            <input
              type="number"
              min={5}
              max={240}
              value={prepareMinutes}
              onChange={(e) => setPrepareMinutes(Number(e.target.value))}
            />
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={reachCheck}
            onChange={(e) => setReachCheck(e.target.checked)}
          />{" "}
          Check Network Isolation
        </label>
        <p className="help-text">
          Before a drill's first step, the agent of the Server it runs on tries
          to connect to production: the plan&apos;s Servers on the ports below,
          and the endpoints you list. A drill that can reach any of them is
          stopped. Turning this off is recorded and shown on every drill.
        </p>
        {reachCheck && (
          <>
            <Field
              label="Ports on the Plan's Servers"
              hint="Up to 16, separated by commas."
            >
              <input value={ports} onChange={(e) => setPorts(e.target.value)} />
            </Field>
            <Field
              label="Production Endpoints"
              hint="Other production dependencies, one IP address and port per line, for example 10.0.0.20:5432. Up to 32."
            >
              <textarea
                rows={3}
                value={endpoints}
                onChange={(e) => setEndpoints(e.target.value)}
              />
            </Field>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />{" "}
          Use for Drills
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={credentials}
            onChange={(e) => setCredentials(e.target.checked)}
          />{" "}
          May Receive Repository Credentials
        </label>
        <p className="help-text">
          Drill restores give this Server the credentials of the backup
          repositories they read. Drills with restore steps are refused until
          you confirm this.
          {target?.credentialsBy &&
            ` Confirmed by ${target.credentialsBy}${target.credentialsAt ? " on " + formatDateTime(target.credentialsAt) : ""}.`}
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={policyEnv}
            onChange={(e) => setPolicyEnv(e.target.checked)}
          />{" "}
          Run Policy Variables and Check Hooks
        </label>
        <p className="help-text">
          Off: drill restores here run without the backup policies&apos;
          variables and check hooks.
        </p>
        <p className="help-text">
          Only administrators make a Server a drill target; saving records you
          as its approver. Targets are never deleted: turn one off to stop using
          it.
          {target?.approvedBy &&
            ` Approved by ${target.approvedBy}${target.approvedAt ? " on " + formatDateTime(target.approvedAt) : ""}.`}
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button
            type="submit"
            className="primary"
            disabled={
              busy ||
              targetProblems({
                name,
                kind,
                serverId: server,
                cloudConnection: connection,
                cloudType,
                cloudLocation,
                cloudImage,
                sandboxImage,
                prepareMinutes,
                productionEndpoints: endpointLines(endpoints),
                productionPorts: portList(ports),
                drillCostCap: drillCap,
                monthlyCostCap: monthCap,
              }).length > 0
            }
          >
            Save Target
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ProductionCredentialsPanel lets administrators mark credentials and
// backup repositories as production-only: a drill that would use one, or
// hand its secret to a drill target, is refused.
function ProductionCredentialsPanel() {
  const [data, setData] = useState<ProductionCredentials | null>(null),
    [credentials, setCredentials] = useState<string[]>([]),
    [repositories, setRepositories] = useState<string[]>([]),
    [editing, setEditing] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      const d = await api<ProductionCredentials>(
        "/recovery/production-credentials",
      );
      setData(d);
      setCredentials(d.credentials);
      setRepositories(d.repositories);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  async function save() {
    setBusy(true);
    try {
      await api("/recovery/production-credentials", "PUT", {
        credentials,
        repositories,
        version: data?.version ?? 0,
      });
      setEditing(false);
      await load();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  const names = (ids: string[], list: { id: string; name: string }[]) =>
    ids.map((id) => list.find((x) => x.id === id)?.name ?? id).join(", ") ||
    "None";
  const toggle = (list: string[], id: string, on: boolean) =>
    on ? [...list, id] : list.filter((x) => x !== id);
  return (
    <Panel title="Production-Only Credentials" meta="Refused in drills">
      <ErrorBox error={error} />
      {data && !editing && (
        <>
          <p className="recovery-wrap">
            Credentials: {names(data.credentials, data.options.credentials)}
          </p>
          <p className="recovery-wrap">
            Backup repositories:{" "}
            {names(data.repositories, data.options.repositories)}
          </p>
          {data.canManage && (
            <div className="toolbar">
              <button type="button" onClick={() => setEditing(true)}>
                <Pencil size={16} aria-hidden="true" /> Edit
              </button>
            </div>
          )}
        </>
      )}
      {data && editing && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <fieldset className="recovery-fieldset">
            <legend>Credentials</legend>
            {data.options.credentials.length === 0 && (
              <p className="muted">No credentials.</p>
            )}
            {data.options.credentials.map((c) => (
              <label key={c.id} className="check">
                <input
                  type="checkbox"
                  checked={credentials.includes(c.id)}
                  onChange={(e) =>
                    setCredentials(toggle(credentials, c.id, e.target.checked))
                  }
                />{" "}
                {c.name}
              </label>
            ))}
          </fieldset>
          <fieldset className="recovery-fieldset">
            <legend>Backup Repositories</legend>
            {data.options.repositories.length === 0 && (
              <p className="muted">No backup repositories.</p>
            )}
            {data.options.repositories.map((c) => (
              <label key={c.id} className="check">
                <input
                  type="checkbox"
                  checked={repositories.includes(c.id)}
                  onChange={(e) =>
                    setRepositories(
                      toggle(repositories, c.id, e.target.checked),
                    )
                  }
                />{" "}
                {c.name}
              </label>
            ))}
          </fieldset>
          <p className="help-text">
            A drill whose steps name a production-only credential, or that
            restores from a backup policy using a production-only repository
            (its credentials would go to the drill target), is refused.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setEditing(false)}>
              Cancel
            </button>
            <button type="submit" className="primary" disabled={busy}>
              Save
            </button>
          </div>
        </form>
      )}
    </Panel>
  );
}

// localInput writes a time for a datetime-local field.
function localInput(iso: string) {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function ScheduleDialog({
  schedule,
  targets,
  onClose,
  onSaved,
}: {
  schedule: DrillSchedule | null;
  targets: DrillTarget[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [plans, setPlans] = useState<PlanItem[]>([]),
    [planId, setPlanId] = useState(schedule?.planId ?? ""),
    [targetId, setTargetId] = useState(
      schedule?.targetId ?? targets[0]?.id ?? "",
    ),
    [environment, setEnvironment] = useState(schedule?.environment ?? ""),
    [everyDays, setEveryDays] = useState(schedule?.everyDays ?? 90),
    [nextAt, setNextAt] = useState(
      localInput(
        schedule?.nextAt ?? new Date(Date.now() + 86400000).toISOString(),
      ),
    ),
    [enabled, setEnabled] = useState(schedule?.enabled ?? true),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<{ plans: PlanItem[] }>("/recovery/plans")
      .then((p) =>
        setPlans(p.plans.filter((x) => x.publishedVersion > 0 && !x.archived)),
      )
      .catch((e) => setError(message(e)));
  }, []);
  const problems = scheduleProblems({ planId, targetId, everyDays });
  async function save() {
    setBusy(true);
    try {
      await api(
        "/recovery/drill-schedules" +
          (schedule ? "/" + encodeURIComponent(schedule.id) : ""),
        schedule ? "PUT" : "POST",
        {
          planId,
          targetId,
          environment,
          everyDays,
          nextAt: new Date(nextAt).toISOString(),
          enabled,
          version: schedule?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={schedule ? "Edit Drill Schedule" : "Add Drill Schedule"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (problems.length === 0) void save();
        }}
      >
        <ErrorBox error={error} stay />
        {schedule?.pausedReason && (
          <p className="notice warning" role="status">
            {schedule.pausedReason}
          </p>
        )}
        <Field label="Plan" required>
          <select value={planId} onChange={(e) => setPlanId(e.target.value)}>
            <option value="">Choose a Published Plan</option>
            {plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Drill Target" required>
          <select
            value={targetId}
            onChange={(e) => setTargetId(e.target.value)}
          >
            {targets.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Environment" hint="Empty uses the plan's default values.">
          <input
            maxLength={100}
            value={environment}
            onChange={(e) => setEnvironment(e.target.value)}
          />
        </Field>
        <Field label="Every" hint="Days between drills, 1 to 366.">
          <input
            type="number"
            min={1}
            max={366}
            value={everyDays}
            onChange={(e) => setEveryDays(Number(e.target.value))}
          />
        </Field>
        <Field label="Next Drill">
          <input
            type="datetime-local"
            value={nextAt}
            onChange={(e) => setNextAt(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />{" "}
          Run on Schedule
        </label>
        <p className="help-text">
          Drills run as you. Your account and your Recovery drill right are
          checked again each time; if you lose either, the schedule pauses and a
          drill under way stops.
        </p>
        {problems.length > 0 && (
          <ul className="muted plain-list">
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || problems.length > 0}
          >
            Save Schedule
          </button>
        </div>
      </form>
    </Modal>
  );
}
