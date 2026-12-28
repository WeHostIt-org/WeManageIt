import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// A Transfer Job's page (docs/FILE-SHARING.md), opened over the File
// Connections page as #File%20Connections?job=<id> (or ?job=new), after
// the approved mockup (docs/design/file-sharing/transfer-job.html). The
// job is saved as a Flow with one File Transfer node and its schedule;
// once that Flow is changed in the Flow Builder this form is read-only.
import { useCallback, useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, LiveNotice, TableWrap } from "../../components/ui";
import { Breadcrumbs, Facts, Panel, Status } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import {
  countText,
  durationText,
  filesText,
  flowLink,
  flowRunsLink,
  jobForm,
  jobInput,
  modeLabel,
  runText,
  runsLabel,
  transferActionLabel,
  transferBytes,
  transferModes,
  weekdays,
  whenText,
  type FileConnection,
  type JobForm,
  type Share,
  type TransferEndKind,
  type TransferJob,
  type TransferResult,
} from "./model";
import { inWeekOrder, shownZone } from "../../lib/datetime";
import "./fileshare.css";
import { HelpTip } from "../../components/HelpTip";

/** readJob reads the job open over the File Connections page: an id,
 * "new", or "" for none. */
export function readJob() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("job") ?? ""
  );
}
/** openJob opens a job's page ("new" for a new one), or the list with "". */
export function openJob(job: string, replace = false) {
  const hash =
    "#File%20Connections" + (job ? "?job=" + encodeURIComponent(job) : "");
  if (replace) history.replaceState(null, "", hash);
  else history.pushState(null, "", hash);
  dispatchEvent(new Event("wmi-transfer-job-location"));
  window.scrollTo(0, 0);
}
/** useJobLocation follows the open job through Back and in-page links. */
export function useJobLocation() {
  const [job, setJob] = useState(readJob);
  useEffect(() => {
    const update = () => setJob(readJob());
    addEventListener("popstate", update);
    addEventListener("hashchange", update);
    addEventListener("wmi-transfer-job-location", update);
    return () => {
      removeEventListener("popstate", update);
      removeEventListener("hashchange", update);
      removeEventListener("wmi-transfer-job-location", update);
    };
  }, []);
  return job;
}

type Named = { id: string; name: string };
type Alerter = Named & { enabled?: boolean };

const zone = () => {
  try {
    return shownZone() || "UTC";
  } catch {
    return "UTC";
  }
};

export default function TransferJobPage({
  id,
  user,
}: {
  id: string;
  user?: User;
}) {
  const isNew = id === "new";
  const [job, setJob] = useState<TransferJob | null>(null);
  const [form, setForm] = useState<JobForm>(() => jobForm(undefined, zone()));
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState("");
  const [dry, setDry] = useState<TransferResult | null>(null);
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [shares, setShares] = useState<Named[] | null>(null);
  const [connections, setConnections] = useState<Named[] | null>(null);
  const [alerters, setAlerters] = useState<Alerter[] | null>(null);
  const load = useCallback(async () => {
    if (isNew) return;
    try {
      const j = await api<TransferJob>(
        `/transfer-jobs/${encodeURIComponent(id)}`,
      );
      setJob(j);
      setForm(jobForm(j, zone()));
      setDirty(false);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id, isNew]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/transfer-jobs"], load, {
    dirty: () => dirty || !!busy,
  });
  useEffect(() => {
    api<Workspace[]>("/workspaces")
      .then((list) => {
        setWorkspaces(list);
        if (isNew)
          setForm((f) => ({
            ...f,
            workspaceId:
              f.workspaceId ||
              list.find((x) => x.default)?.id ||
              list[0]?.id ||
              "",
          }));
      })
      .catch((e) => setError(message(e)));
    api<Share[]>("/file-shares")
      .then((l) =>
        setShares(
          l
            .filter((s) => s.state === "active")
            .map((s) => ({ id: s.id, name: s.name })),
        ),
      )
      .catch(() => setShares([]));
    api<FileConnection[]>("/file-connections")
      .then((l) =>
        setConnections(
          l
            .filter((c) => c.source !== "ssh-server")
            .map((c) => ({ id: c.id, name: c.name })),
        ),
      )
      .catch(() => setConnections([]));
    // Only administrators list Alerters; others keep the chosen ones.
    api<Alerter[]>("/alerters")
      .then(setAlerters)
      .catch(() => setAlerters([]));
  }, [isNew]);

  const readOnly = !!job?.editedInFlowBuilder;
  const set = <K extends keyof JobForm>(k: K, v: JobForm[K]) => {
    setForm((f) => ({ ...f, [k]: v }));
    setDirty(true);
  };
  async function save() {
    const r = jobInput(form, job?.version);
    if (r.problem !== undefined) return setError(r.problem);
    setBusy("save");
    setError("");
    setNote("");
    try {
      const saved = job
        ? await api<TransferJob>(`/transfer-jobs/${job.id}`, "PUT", r.input)
        : await api<TransferJob>("/transfer-jobs", "POST", r.input);
      setJob(saved);
      setForm(jobForm(saved, zone()));
      setDirty(false);
      setNote("Saved.");
      if (isNew) openJob(saved.id, true);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function run(dryRun: boolean) {
    if (!job) return;
    setBusy(dryRun ? "dry" : "run");
    setError("");
    setNote("");
    try {
      if (dryRun) {
        setDry(null);
        setDry(
          await api<TransferResult>(`/transfer-jobs/${job.id}/run`, "POST", {
            dryRun: true,
          }),
        );
      } else {
        await api<{ runId: string }>(
          `/transfer-jobs/${job.id}/run`,
          "POST",
          {},
        );
        setNote("Run started.");
        void load();
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }

  const crumbs = [
    { label: "File Sharing" },
    { label: "Transfer Jobs", onClick: () => openJob("") },
    { label: isNew ? "New Transfer Job" : (job?.name ?? "Transfer Job") },
  ];
  if (!isNew && !job)
    return (
      <>
        <Breadcrumbs items={crumbs} />
        <ErrorBox error={error} />
        {!error && (
          <LoadingPlaceholder
            label="Loading Transfer Job…"
            kind="detail"
            inset
          />
        )}
      </>
    );
  const workspaceName =
    workspaces.find((w) => w.id === form.workspaceId)?.name ?? "";
  const runs = job?.runs ?? [];
  const last = runs[0];
  const lastText = runText(last);
  const canRun = !!job && !job.flowMissing && !dirty;
  const runHint = dirty ? "Save first: runs use the saved job" : undefined;
  return (
    <>
      <Breadcrumbs items={crumbs} />
      <div className="section-title">
        <div>
          <h1>
            {isNew ? "New Transfer Job" : job!.name}{" "}
            <span className="fs-kind">{modeLabel(form.mode)}</span>
          </h1>
          <p className="fs-meta">
            {workspaceName && <span>Workspace {workspaceName}</span>}
            {job && !job.flowMissing && (
              <span>
                Flow <a href={flowLink(job.flowId)}>Transfer: {job.name}</a>
              </span>
            )}
            {job?.owner && <span>Owner {job.owner}</span>}
            {job?.flowMissing ? (
              <Status tone="bad">Flow Missing</Status>
            ) : (
              readOnly && <Status tone="warn">Edited in Flow Builder</Status>
            )}
          </p>
        </div>
        <div className="fs-actions">
          {job && !job.flowMissing && (
            <a className="button" href={flowLink(job.flowId)}>
              Open in Flow Builder
            </a>
          )}
          <button
            type="button"
            disabled={!canRun || !!busy}
            title={runHint}
            onClick={() => void run(true)}
          >
            {busy === "dry" ? "Dry Run…" : "Dry Run"}
          </button>
          <Button
            busyLabel="Running…"
            type="button"
            disabled={!canRun || !!busy}
            title={runHint}
            onClick={() => run(false)}
          >
            Run Now
          </Button>
          {!readOnly && (
            <button
              type="button"
              className="primary"
              disabled={!!busy || (!isNew && !dirty)}
              onClick={() => void save()}
            >
              {busy === "save" ? "Saving…" : "Save"}
            </button>
          )}
        </div>
      </div>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {note && (
        <p className="fs-callout info" role="status">
          {note}
        </p>
      )}
      <div className="fs-two-col">
        <fieldset className="fs-job" disabled={readOnly}>
          <Panel title="From And To">
            <div className="form-grid">
              <Field label="Name">
                <input
                  value={form.name}
                  maxLength={70}
                  autoFocus={isNew}
                  onChange={(e) => set("name", e.target.value)}
                />
              </Field>
              <Field
                helpDoc="fileshare"
                label="Workspace"
                hint={isNew ? "The workspace the job’s Flow lives in." : ""}
              >
                <select
                  value={form.workspaceId}
                  disabled={!isNew}
                  onChange={(e) => set("workspaceId", e.target.value)}
                >
                  {!form.workspaceId && (
                    <option value="">Choose a workspace</option>
                  )}
                  {workspaces.map((w) => (
                    <option key={w.id} value={w.id}>
                      {w.name}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <div className="fs-ends">
              <End
                legend="Source"
                kind={form.sourceKind}
                id={form.sourceId}
                path={form.sourcePath}
                saved={job?.source}
                shares={shares}
                connections={connections}
                onKind={(k) => {
                  set("sourceKind", k);
                  set("sourceId", "");
                }}
                onId={(v) => set("sourceId", v)}
                onPath={(v) => set("sourcePath", v)}
                placeholder="/outbound"
              />
              <span className="fs-arrow" aria-hidden="true">
                →
              </span>
              <End
                legend="Target"
                kind={form.targetKind}
                id={form.targetId}
                path={form.targetPath}
                saved={job?.target}
                shares={shares}
                connections={connections}
                onKind={(k) => {
                  set("targetKind", k);
                  set("targetId", "");
                }}
                onId={(v) => set("targetId", v)}
                onPath={(v) => set("targetPath", v)}
                placeholder="/northwind/{{date}}"
              />
            </div>
          </Panel>

          <Panel title="What to Transfer">
            <div className="fs-form">
              <div className="fs-choices" role="radiogroup" aria-label="Mode">
                {transferModes.map((m) => (
                  <button
                    key={m.id}
                    type="button"
                    role="radio"
                    className="fs-choice"
                    aria-checked={form.mode === m.id}
                    onClick={() => set("mode", m.id)}
                  >
                    <strong>{m.label}</strong>
                    <small>{m.detail}</small>
                  </button>
                ))}
              </div>
              <div className="form-grid">
                <Field label="Include" hint="Comma-separated, such as *.pdf">
                  <input
                    className="mono"
                    value={form.include}
                    placeholder="*.pdf, *.xml"
                    onChange={(e) => set("include", e.target.value)}
                  />
                </Field>
                <Field label="Exclude">
                  <input
                    className="mono"
                    value={form.exclude}
                    placeholder="*.tmp, .~*"
                    onChange={(e) => set("exclude", e.target.value)}
                  />
                </Field>
                <Field label="Only Files Newer Than" hint="Days; empty for all">
                  <input
                    inputMode="numeric"
                    value={form.newerThan}
                    placeholder="2 days"
                    onChange={(e) => set("newerThan", e.target.value)}
                  />
                </Field>
                <Field label="When a File Exists">
                  <select
                    value={form.overwrite}
                    onChange={(e) =>
                      set("overwrite", e.target.value as JobForm["overwrite"])
                    }
                  >
                    <option value="ifNewer">Replace If Newer</option>
                    <option value="never">Never Replace</option>
                    <option value="always">Always Replace</option>
                  </select>
                </Field>
                <Field label="Verify">
                  <select
                    value={form.verify}
                    onChange={(e) =>
                      set("verify", e.target.value as JobForm["verify"])
                    }
                  >
                    <option value="sha256">
                      SHA-256 When Both Ends Support It
                    </option>
                    <option value="size">Size Only</option>
                  </select>
                </Field>
              </div>
              <label className="fs-check">
                <input
                  type="checkbox"
                  checked={form.mode === "sync" && form.mirrorDeletions}
                  disabled={form.mode !== "sync"}
                  onChange={(e) => set("mirrorDeletions", e.target.checked)}
                />
                <span>
                  Mirror Deletions (Sync Only)
                  <small>
                    Files gone from the source are moved to{" "}
                    <code>.wmi-trash/&lt;date&gt;/</code> on the target, never
                    removed
                  </small>
                </span>
              </label>
            </div>
          </Panel>

          <Panel title="Schedule and Alerts">
            <div className="form-grid">
              <Field label="Runs">
                <select
                  value={form.runs}
                  onChange={(e) =>
                    set("runs", e.target.value as JobForm["runs"])
                  }
                >
                  <option value="daily">Daily At</option>
                  <option value="minutes">Every N Minutes</option>
                  {form.runs === "hours" && (
                    <option value="hours">Every N Hours</option>
                  )}
                  <option value="weekly">Weekly On</option>
                  <option value="cron">Cron</option>
                  <option value="manual">Only When Run</option>
                </select>
              </Field>
              {(form.runs === "daily" || form.runs === "weekly") && (
                <Field label="Time" hint="HH:MM, then a time zone">
                  <input
                    value={form.at}
                    placeholder="06:00 Europe/London"
                    onChange={(e) => set("at", e.target.value)}
                  />
                </Field>
              )}
              {(form.runs === "minutes" || form.runs === "hours") && (
                <Field label={form.runs === "minutes" ? "Minutes" : "Hours"}>
                  <input
                    type="number"
                    min={1}
                    max={form.runs === "minutes" ? 59 : 23}
                    value={form.every}
                    onChange={(e) => set("every", e.target.value)}
                  />
                </Field>
              )}
              {form.runs === "cron" && (
                <>
                  <Field label="Cron Expression">
                    <input
                      className="mono"
                      value={form.expression}
                      placeholder="0 2 * * *"
                      onChange={(e) => set("expression", e.target.value)}
                    />
                  </Field>
                  <Field label="Time Zone">
                    <input
                      value={form.timezone}
                      onChange={(e) => set("timezone", e.target.value)}
                    />
                  </Field>
                </>
              )}
              <Field label="On Failure">
                <select
                  value={form.alert ? "alert" : "none"}
                  onChange={(e) => set("alert", e.target.value === "alert")}
                >
                  <option value="alert">Alert Chosen Alerters</option>
                  <option value="none">No Alert</option>
                </select>
              </Field>
              <Field label="Run As">
                <input
                  value={`${(isNew || dirty ? user?.username : job?.owner) || "You"} (needs access to both ends)`}
                  disabled
                />
              </Field>
            </div>
            {form.runs === "weekly" && (
              <div
                className="weekday-picker fs-days"
                role="group"
                aria-label="Days"
              >
                {inWeekOrder(weekdays, 1).map(([[d, short, long]]) => (
                  <button
                    key={d}
                    type="button"
                    aria-label={long}
                    aria-pressed={form.weekdays.includes(d)}
                    onClick={() =>
                      set(
                        "weekdays",
                        form.weekdays.includes(d)
                          ? form.weekdays.filter((x) => x !== d)
                          : [...form.weekdays, d],
                      )
                    }
                  >
                    {short}
                  </button>
                ))}
              </div>
            )}
            {form.alert && (
              <AlerterPicker
                list={alerters}
                chosen={form.alerters}
                onChange={(v) => set("alerters", v)}
              />
            )}
            {(isNew || dirty) && job?.owner !== user?.username && job && (
              <p className="panel-note">
                Saving makes you the job’s owner: it then runs as you.
              </p>
            )}
          </Panel>

          {dry && <DryRun result={dry} />}
        </fieldset>

        <aside className="fs-job">
          <Panel title="Recent Runs">
            <div className="fs-form">
              {runs.length > 0 && (
                <div
                  className="fs-runs"
                  role="img"
                  aria-label={runsLabel(runs)}
                >
                  {[...runs].reverse().map((r) => (
                    <i
                      key={r.runId}
                      className={r.state}
                      title={`${whenText(r.startedAt)} · ${runText(r).text}`}
                    />
                  ))}
                </div>
              )}
              <Facts
                items={[
                  [
                    "Last Run",
                    last ? (
                      <>
                        <span title={lastText.title || undefined}>
                          <Status tone={lastText.tone}>
                            {lastText.text.split(" · ")[0]}
                          </Status>
                        </span>{" "}
                        {whenText(last.startedAt)}
                        {last.finishedAt &&
                          ` · ${durationText(last.startedAt, last.finishedAt)}`}
                      </>
                    ) : (
                      "Never Run"
                    ),
                  ],
                  [
                    "Copied",
                    last
                      ? `${filesText(last.copied)} · ${transferBytes(last.bytes)}`
                      : undefined,
                  ],
                  [
                    "Skipped",
                    last ? `${countText(last.skipped)} (unchanged)` : undefined,
                  ],
                  [
                    "Moved",
                    last && last.moved ? countText(last.moved) : undefined,
                  ],
                  [
                    "Moved to Trash",
                    last && last.trashed ? countText(last.trashed) : undefined,
                  ],
                  [
                    "Failed",
                    last ? (
                      <span title={last.firstFailure || undefined}>
                        {countText(last.failed)}
                      </span>
                    ) : undefined,
                  ],
                  [
                    "Next Run",
                    job?.nextRun
                      ? whenText(job.nextRun)
                      : form.runs === "manual"
                        ? "Only When Run"
                        : "",
                  ],
                ]}
              />
              {job && !job.flowMissing && (
                <a href={flowRunsLink(job.flowId)}>All Runs in Executions</a>
              )}
            </div>
          </Panel>
          <HelpTip doc="fileshare" keep={readOnly} className="fs-callout info">
            {readOnly
              ? "This job’s Flow was changed in the Flow Builder, so this form is read-only. Change it in the Flow Builder."
              : "Saved as a Flow. Add steps in the Flow Builder; this form then becomes read-only."}
          </HelpTip>
        </aside>
      </div>
    </>
  );
}

/** End picks a job's source or target: a share or a File Connection, and
 * a folder in it. */
function End({
  legend,
  kind,
  id,
  path,
  saved,
  shares,
  connections,
  onKind,
  onId,
  onPath,
  placeholder,
}: {
  legend: string;
  kind: TransferEndKind;
  id: string;
  path: string;
  saved?: { kind: string; id: string; name: string };
  shares: Named[] | null;
  connections: Named[] | null;
  onKind: (k: TransferEndKind) => void;
  onId: (id: string) => void;
  onPath: (p: string) => void;
  placeholder: string;
}) {
  const list = kind === "share" ? shares : connections;
  // The saved end stays choosable, even when it is no longer listed.
  const options =
    list && id && !list.some((x) => x.id === id)
      ? [
          ...list,
          {
            id,
            name:
              saved?.id === id && saved.name
                ? saved.name
                : kind === "share"
                  ? "(Unavailable Share)"
                  : "(Unavailable Connection)",
          },
        ]
      : (list ?? []);
  return (
    <fieldset>
      <legend>{legend}</legend>
      <Field label="Kind">
        <select
          value={kind}
          onChange={(e) => onKind(e.target.value as TransferEndKind)}
        >
          <option value="connection">File Connection</option>
          <option value="share">Share</option>
        </select>
      </Field>
      <Field label="Location">
        <select value={id} onChange={(e) => onId(e.target.value)}>
          {list === null ? (
            <option value="">Loading…</option>
          ) : (
            <>
              {!id && (
                <option value="">
                  {options.length
                    ? kind === "share"
                      ? "Choose a share"
                      : "Choose a connection"
                    : kind === "share"
                      ? "No Shares"
                      : "No File Connections"}
                </option>
              )}
              {options.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </>
          )}
        </select>
      </Field>
      <Field label="Folder">
        <input
          className="mono"
          value={path}
          placeholder={placeholder}
          onChange={(e) => onPath(e.target.value)}
        />
      </Field>
    </fieldset>
  );
}

/** AlerterPicker chooses the Alerters a failed run alerts. */
function AlerterPicker({
  list,
  chosen,
  onChange,
}: {
  list: Alerter[] | null;
  chosen: string[];
  onChange: (ids: string[]) => void;
}) {
  if (list === null)
    return <LoadingPlaceholder label="Loading Alerters…" inset />;
  // Alerters the list does not show (or that only administrators can
  // list) stay chosen, by id.
  const unknown = chosen.filter((id) => !list.some((a) => a.id === id));
  if (!list.length && !unknown.length)
    return (
      <p className="panel-note">
        No Alerters to choose.{" "}
        <HelpTip as="span" doc="fileshare">
          An administrator adds them under Notifications → Channels.
        </HelpTip>
      </p>
    );
  const toggle = (id: string, on: boolean) =>
    onChange(on ? [...chosen, id] : chosen.filter((x) => x !== id));
  return (
    <div className="fs-alerters" role="group" aria-label="Alerters">
      {list.map((a) => (
        <label key={a.id} className="fs-check">
          <input
            type="checkbox"
            checked={chosen.includes(a.id)}
            onChange={(e) => toggle(a.id, e.target.checked)}
          />
          <span>
            {a.name}
            {a.enabled === false && <small>Disabled</small>}
          </span>
        </label>
      ))}
      {unknown.map((id) => (
        <label key={id} className="fs-check">
          <input
            type="checkbox"
            checked
            onChange={(e) => toggle(id, e.target.checked)}
          />
          <span>
            Alerter <span className="mono">{id.slice(0, 8)}</span>
            <small>Only administrators can see its name</small>
          </span>
        </label>
      ))}
    </div>
  );
}

/** DryRun shows what a run would do, without doing it. */
function DryRun({ result: r }: { result: TransferResult }) {
  const actions = r.actions ?? [];
  const failures = r.failures ?? [];
  return (
    <Panel title="Dry Run" meta="Nothing was changed" flush>
      <div className="panel-note">
        <Facts
          items={[
            [
              "Would Copy",
              `${filesText(r.copied)} · ${transferBytes(r.bytes)}`,
            ],
            ["Would Skip", `${countText(r.skipped)} (unchanged)`],
            ["Would Move", r.moved ? countText(r.moved) : undefined],
            [
              "Would Move to Trash",
              r.trashed ? countText(r.trashed) : undefined,
            ],
            ["Failed", countText(r.failed)],
          ]}
        />
      </div>
      {failures.length > 0 && (
        <TableWrap>
          <table aria-label="Dry run failures">
            <thead>
              <tr>
                <th>Path</th>
                <th>Error</th>
              </tr>
            </thead>
            <tbody>
              {failures.map((f, i) => (
                <tr key={i}>
                  <td className="mono">{f.path}</td>
                  <td>{f.error}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {actions.length === 0 ? (
        <p className="panel-note">No file would change.</p>
      ) : (
        <TableWrap>
          <table aria-label="Dry run actions">
            <thead>
              <tr>
                <th>Path</th>
                <th>Action</th>
                <th className="fs-numeric">Size</th>
              </tr>
            </thead>
            <tbody>
              {actions.map((a, i) => (
                <tr key={i}>
                  <td className="mono">{a.path}</td>
                  <td>{transferActionLabel(a.action)}</td>
                  <td className="fs-numeric">{transferBytes(a.bytes)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}
