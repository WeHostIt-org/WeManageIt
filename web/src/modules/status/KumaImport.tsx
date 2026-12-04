import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ArrowLeft, Download, FileUp, Trash2 } from "lucide-react";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { api, message } from "../../lib/api";
import { JobDialog } from "../jobs/Executions";
import type {
  ImportAction,
  ImportItem,
  UptimeImport,
  UptimeImportSummary,
} from "./model";
import { currentEdition } from "../../lib/edition";

type Source = UptimeImport["source"];

const sourceNames: Record<Source, string> = {
  backup: "Backup file",
  live: "Live connection",
  mariadb: "MariaDB",
};

const sourceHints: Record<Source, string> = {
  backup: "Kuma 1.x: Settings → Backup → Export. Monitors and notifications.",
  live: "Kuma 1.x or 2.x, including 2.x on its default SQLite database. Everything, with history.",
  mariadb: "Kuma 2.x on MariaDB, read-only. Everything, with history.",
};

// Kinds in the order the import creates them.
const kinds: [ImportItem["kind"], string][] = [
  ["tag", "Tags"],
  ["proxy", "Proxies"],
  ["notification", "Notifications → Alerters"],
  ["monitor", "Monitors"],
  ["maintenance", "Maintenance"],
  ["page", "Status pages"],
  ["incident", "Incidents"],
  ["domain", "Domains"],
];

const actionWords: Record<ImportAction, string> = {
  create: "Create",
  update: "Update",
  skip: "Skip",
};

const statusOf = (it: ImportItem): [Tone, string] =>
  it.status === "attention"
    ? ["warn", "Needs attention"]
    : it.status === "exists"
      ? ["neutral", "Already here"]
      : ["good", "New"];

const resultOf = (r: NonNullable<ImportItem["result"]>): [Tone, string] =>
  ({
    created: ["good", "Created"],
    updated: ["good", "Updated"],
    skipped: ["neutral", "Skipped"],
    attention: ["warn", "Needs attention"],
    failed: ["bad", "Failed"],
  })[r.status] as [Tone, string];

export default function KumaImport() {
  const [list, setList] = useState<UptimeImportSummary[] | null>(null);
  const [plan, setPlan] = useState<UptimeImport | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [job, setJob] = useState("");
  const [exporting, setExporting] = useState(false);
  const [remove, setRemove] = useState<UptimeImportSummary | null>(null);

  const loadList = () =>
    api<UptimeImportSummary[]>("/uptime/imports")
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void loadList();
  }, []);

  async function open(id: string) {
    setError("");
    try {
      setPlan(await api<UptimeImport>("/uptime/imports/" + id));
      window.scrollTo(0, 0);
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <div className="workspace-page st-page">
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            if (plan) void open(plan.id);
            void loadList();
          }}
        />
      )}
      {exporting && <ExportDialog onClose={() => setExporting(false)} />}
      {remove && (
        <Modal title="Delete This Import?" onClose={() => setRemove(null)}>
          <p>
            What was read from {remove.address}, with its secrets, is deleted.
            Monitors and everything else it created stay.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setRemove(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary destructive"
              onClick={async () => {
                try {
                  await api("/uptime/imports/" + remove.id, "DELETE");
                  setRemove(null);
                  void loadList();
                } catch (e) {
                  setError(message(e));
                  setRemove(null);
                }
              }}
            >
              Delete Import
            </button>
          </div>
        </Modal>
      )}
      <ResourceHeader
        title="Import From Uptime Kuma"
        meta="Monitors, notifications, tags, proxies, maintenance and status pages. Nothing changes until you apply the plan."
        actions={
          <button type="button" onClick={() => setExporting(true)}>
            <Download size={16} aria-hidden="true" /> Export for Kuma
          </button>
        }
      />
      <ErrorBox error={error} />
      {plan ? (
        <Plan
          plan={plan}
          busy={busy}
          onBack={() => {
            setPlan(null);
            void loadList();
          }}
          onPlan={setPlan}
          onError={setError}
          onBusy={setBusy}
          onJob={setJob}
        />
      ) : (
        <>
          <ReadForm
            busy={busy}
            onBusy={setBusy}
            onError={setError}
            onRead={(p) => {
              setPlan(p);
              void loadList();
            }}
          />
          <Panel title="Earlier Imports" flush>
            {list && list.length === 0 ? (
              <p className="st-quiet st-pad">
                Nothing was read from Uptime Kuma yet.
              </p>
            ) : (
              <div className="table-scroll">
                <table className="st-table">
                  <thead>
                    <tr>
                      <th scope="col">Source</th>
                      <th scope="col">Read</th>
                      <th scope="col">Applied</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {!list && (
                      <tr>
                        <td colSpan={4} className="st-quiet">
                          <LoadingPlaceholder
                            label="Loading imports…"
                            rows={3}
                            columns={4}
                            inset
                          />
                        </td>
                      </tr>
                    )}
                    {list?.map((s) => (
                      <tr key={s.id}>
                        <th scope="row">
                          {sourceNames[s.source]}
                          <small className="st-target">{s.address}</small>
                        </th>
                        <td>
                          <Ago at={s.createdAt} />
                          <small className="st-target">by {s.createdBy}</small>
                        </td>
                        <td>
                          {s.appliedAt ? (
                            <>
                              <Ago at={s.appliedAt} />
                              <small className="st-target">
                                {s.applied} created or updated
                              </small>
                            </>
                          ) : (
                            <span className="st-quiet">Not yet</span>
                          )}
                        </td>
                        <td className="num">
                          <span className="st-kuma-row-actions">
                            <button
                              type="button"
                              onClick={() => void open(s.id)}
                            >
                              Review
                            </button>
                            <button
                              type="button"
                              className="icon-button"
                              aria-label={"Delete import of " + s.address}
                              title="Delete"
                              onClick={() => setRemove(s)}
                            >
                              <Trash2 size={16} aria-hidden="true" />
                            </button>
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </>
      )}
    </div>
  );
}

function ReadForm({
  busy,
  onBusy,
  onError,
  onRead,
}: {
  busy: string;
  onBusy: (s: string) => void;
  onError: (s: string) => void;
  onRead: (p: UptimeImport) => void;
}) {
  const [source, setSource] = useState<Source>("live");
  const [file, setFile] = useState<{ name: string; content: string } | null>(
    null,
  );
  const [form, setForm] = useState({
    address: "",
    username: "",
    password: "",
    token: "",
    host: "",
    port: "3306",
    database: "kuma",
    tls: false,
  });
  const [history, setHistory] = useState(false);
  const [days, setDays] = useState("30");
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });

  async function read(e: FormEvent) {
    e.preventDefault();
    onError("");
    onBusy("read");
    try {
      const body: Record<string, unknown> = { source };
      if (source === "backup") body.file = file?.content ?? "";
      if (source === "live")
        Object.assign(body, {
          address: form.address.trim(),
          username: form.username,
          password: form.password,
          token: form.token.trim(),
        });
      if (source === "mariadb")
        Object.assign(body, {
          host: form.host.trim(),
          port: Number(form.port) || 3306,
          database: form.database.trim(),
          username: form.username,
          password: form.password,
          tls: form.tls,
        });
      if (source !== "backup" && history) body.historyDays = Number(days);
      const p = await api<UptimeImport>("/uptime/imports", "POST", body);
      setForm({ ...form, password: "", token: "" });
      onRead(p);
    } catch (err) {
      onError(message(err));
    } finally {
      onBusy("");
    }
  }

  return (
    <Panel title="Read Uptime Kuma">
      <form className="st-settings" onSubmit={read}>
        <fieldset className="st-fieldset" disabled={!!busy}>
          <fieldset className="st-kuma-sources">
            <legend>Source</legend>
            {(Object.keys(sourceNames) as Source[]).map((s) => (
              <label key={s} className="st-kuma-source">
                <input
                  type="radio"
                  name="kuma-source"
                  checked={source === s}
                  onChange={() => setSource(s)}
                />
                <span>
                  <strong>{sourceNames[s]}</strong>
                  <small>{sourceHints[s]}</small>
                </span>
              </label>
            ))}
          </fieldset>
          {source === "backup" && (
            <Field
              label="Backup file"
              hint={`The JSON file Kuma 1.x exports. A ${currentEdition().product} export reads the same way.`}
            >
              <input
                type="file"
                required
                accept=".json,application/json"
                onChange={async (e) => {
                  const f = e.target.files?.[0];
                  setFile(f ? { name: f.name, content: await f.text() } : null);
                }}
              />
            </Field>
          )}
          {source === "live" && (
            <div className="form-grid">
              <Field
                label="Kuma's address"
                hint={`Read by ${currentEdition().product} Core, so it must be reachable from Core.`}
              >
                <input
                  type="url"
                  required
                  placeholder="https://kuma.example.org"
                  value={form.address}
                  onChange={(e) => set({ address: e.target.value })}
                />
              </Field>
              <Field label="User name">
                <input
                  required
                  autoComplete="off"
                  value={form.username}
                  onChange={(e) => set({ username: e.target.value })}
                />
              </Field>
              <Field label="Password">
                <input
                  required
                  type="password"
                  autoComplete="off"
                  value={form.password}
                  onChange={(e) => set({ password: e.target.value })}
                />
              </Field>
              <Field
                label="2FA code"
                hint="Only when Kuma has two-factor sign-in on."
              >
                <input
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={10}
                  value={form.token}
                  onChange={(e) => set({ token: e.target.value })}
                />
              </Field>
            </div>
          )}
          {source === "mariadb" && (
            <div className="form-grid">
              <Field label="Host">
                <input
                  required
                  placeholder="mariadb.internal"
                  value={form.host}
                  onChange={(e) => set({ host: e.target.value })}
                />
              </Field>
              <Field label="Port">
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={form.port}
                  onChange={(e) => set({ port: e.target.value })}
                />
              </Field>
              <Field label="Database">
                <input
                  required
                  value={form.database}
                  onChange={(e) => set({ database: e.target.value })}
                />
              </Field>
              <Field
                label="User name"
                hint="A user with read access is enough; the import only reads."
              >
                <input
                  required
                  autoComplete="off"
                  value={form.username}
                  onChange={(e) => set({ username: e.target.value })}
                />
              </Field>
              <Field label="Password">
                <input
                  type="password"
                  autoComplete="off"
                  value={form.password}
                  onChange={(e) => set({ password: e.target.value })}
                />
              </Field>
              <label className="check st-switch">
                <input
                  type="checkbox"
                  checked={form.tls}
                  onChange={(e) => set({ tls: e.target.checked })}
                />
                <span>
                  Require TLS
                  <small>
                    Otherwise TLS is used when the server offers it.
                  </small>
                </span>
              </label>
            </div>
          )}
          {source !== "backup" && (
            <div className="st-field-row">
              <label className="check">
                <input
                  type="checkbox"
                  checked={history}
                  onChange={(e) => setHistory(e.target.checked)}
                />
                Also read heartbeat history
              </label>
              {history && (
                <Field label="Days of history" hint="1–365.">
                  <input
                    type="number"
                    min={1}
                    max={365}
                    required
                    value={days}
                    onChange={(e) => setDays(e.target.value)}
                  />
                </Field>
              )}
            </div>
          )}
          <p className="st-quiet">
            The user name, password and 2FA code are used for this read only and
            are not saved. What Kuma returns, including its secrets, is stored
            encrypted with the import until you delete it. Kuma 2.x on its
            default SQLite database is read through the live connection;
            {currentEdition().product} does not open the database file.
          </p>
          <div className="form-actions">
            <button type="submit" className="primary" disabled={!!busy}>
              <FileUp size={16} aria-hidden="true" />
              {busy === "read" ? "Reading…" : "Read Uptime Kuma"}
            </button>
          </div>
        </fieldset>
      </form>
    </Panel>
  );
}

function Plan({
  plan,
  busy,
  onBack,
  onPlan,
  onError,
  onBusy,
  onJob,
}: {
  plan: UptimeImport;
  busy: string;
  onBack: () => void;
  onPlan: (p: UptimeImport) => void;
  onError: (s: string) => void;
  onBusy: (s: string) => void;
  onJob: (id: string) => void;
}) {
  const [actions, setActions] = useState<Record<string, ImportAction>>({});
  const [history, setHistory] = useState(plan.historyBeats > 0);
  const [paused, setPaused] = useState(false);
  const [onlyAttention, setOnlyAttention] = useState(false);
  const [apprise, setApprise] = useState(plan.appriseUrl);
  useEffect(() => {
    setActions({});
    setApprise(plan.appriseUrl);
  }, [plan.id, plan.version, plan.appriseUrl]);

  const chosen = (it: ImportItem) => actions[it.key] ?? it.action;
  const counts = useMemo(() => {
    const c = { new: 0, exists: 0, attention: 0, changes: 0 };
    for (const it of plan.items) {
      c[it.status]++;
      if (chosen(it) !== "skip") c.changes++;
    }
    return c;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [plan, actions]);
  const needsApprise = plan.items.some(
    (it) => it.kind === "notification" && it.detail.startsWith("apprise"),
  );

  async function map(dockerHosts: Record<string, string>, appriseUrl: string) {
    onError("");
    onBusy("map");
    try {
      onPlan(
        await api<UptimeImport>(`/uptime/imports/${plan.id}/mapping`, "PUT", {
          dockerHosts,
          appriseUrl,
          version: plan.version,
        }),
      );
    } catch (e) {
      onError(message(e));
    } finally {
      onBusy("");
    }
  }
  const hostMap = () =>
    Object.fromEntries(plan.dockerHosts.map((h) => [h.id, h.environmentId]));

  async function apply() {
    onError("");
    onBusy("apply");
    try {
      const j = await api<{ id: string }>(
        `/uptime/imports/${plan.id}/apply`,
        "POST",
        { actions, history, paused, version: plan.version },
      );
      onJob(j.id);
    } catch (e) {
      onError(message(e));
    } finally {
      onBusy("");
    }
  }

  return (
    <>
      <p>
        <button type="button" onClick={onBack}>
          <ArrowLeft size={16} aria-hidden="true" /> All Imports
        </button>
      </p>
      <MetricStrip
        label="Import summary"
        items={[
          {
            label: sourceNames[plan.source],
            value: plan.kumaVersion ? "Kuma " + plan.kumaVersion : "Kuma",
            detail: plan.address,
          },
          { label: "New", value: counts.new },
          { label: "Already here", value: counts.exists },
          { label: "Needs attention", value: counts.attention },
          {
            label: "History",
            value: plan.historyBeats
              ? plan.historyBeats.toLocaleString()
              : "None",
            detail: plan.historyBeats
              ? `beats over ${plan.historyDays} days`
              : "not read",
          },
        ]}
      />
      {plan.notes.length > 0 && (
        <ul className="st-kuma-notes">
          {plan.notes.map((n) => (
            <li key={n} className="st-quiet">
              {n}
            </li>
          ))}
        </ul>
      )}
      {(plan.dockerHosts.length > 0 || needsApprise) && (
        <Panel title="Map Before Applying">
          <div className="st-fieldset">
            {plan.dockerHosts.length > 0 && (
              <>
                <p className="st-quiet">
                  Kuma's Docker hosts: their container monitors check the
                  {currentEdition().product} environment you choose. Names that
                  match are chosen for you.
                </p>
                <div className="table-scroll">
                  <table className="st-table st-kuma-hosts">
                    <thead>
                      <tr>
                        <th scope="col">Kuma Docker host</th>
                        <th scope="col" className="num">
                          Monitors
                        </th>
                        <th scope="col">Environment</th>
                      </tr>
                    </thead>
                    <tbody>
                      {plan.dockerHosts.map((h) => (
                        <tr key={h.id}>
                          <th scope="row">
                            {h.name}
                            {h.daemon && (
                              <small className="st-target">{h.daemon}</small>
                            )}
                          </th>
                          <td className="num">{h.monitors}</td>
                          <td>
                            <select
                              aria-label={"Environment for " + h.name}
                              value={h.environmentId}
                              disabled={!!busy}
                              onChange={(e) =>
                                void map(
                                  { ...hostMap(), [h.id]: e.target.value },
                                  plan.appriseUrl,
                                )
                              }
                            >
                              <option value="">Not mapped</option>
                              {plan.targets.map((t) => (
                                <option key={t.id} value={t.id}>
                                  {t.name}
                                </option>
                              ))}
                            </select>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )}
            {needsApprise && (
              <form
                className="st-field-row"
                onSubmit={(e) => {
                  e.preventDefault();
                  void map(hostMap(), apprise.trim());
                }}
              >
                <Field
                  label="Apprise API address"
                  hint={`Kuma ran Apprise itself; ${currentEdition().product} sends to an Apprise API server. Kuma's Apprise URLs become its targets.`}
                >
                  <input
                    type="url"
                    placeholder="http://apprise:8000/notify"
                    value={apprise}
                    onChange={(e) => setApprise(e.target.value)}
                  />
                </Field>
                <button type="submit" disabled={!!busy}>
                  Use This Address
                </button>
              </form>
            )}
          </div>
        </Panel>
      )}
      <Panel
        title="Review"
        meta={`${plan.items.length} items`}
        action={
          <label className="check">
            <input
              type="checkbox"
              checked={onlyAttention}
              onChange={(e) => setOnlyAttention(e.target.checked)}
            />
            Only what needs attention
          </label>
        }
        flush
      >
        {plan.items.length === 0 ? (
          <Empty title="Nothing to Import">
            Kuma returned no monitors, notifications or pages.
          </Empty>
        ) : (
          <div className="table-scroll">
            <table className="st-table st-kuma-review">
              <thead>
                <tr>
                  <th scope="col">Item</th>
                  <th scope="col">Status</th>
                  <th scope="col">Action</th>
                  <th scope="col">What to know</th>
                  <th scope="col">Last result</th>
                </tr>
              </thead>
              {kinds.map(([kind, label]) => {
                const items = plan.items.filter(
                  (it) =>
                    it.kind === kind &&
                    (!onlyAttention || it.status === "attention"),
                );
                if (items.length === 0) return null;
                return (
                  <tbody key={kind}>
                    <tr className="st-kuma-group">
                      <th scope="colgroup" colSpan={5}>
                        {label} <span className="st-quiet">{items.length}</span>
                      </th>
                    </tr>
                    {items.map((it) => {
                      const [tone, words] = statusOf(it);
                      return (
                        <tr key={it.key}>
                          <th scope="row">
                            {it.name}
                            {it.detail && (
                              <small className="st-target">{it.detail}</small>
                            )}
                          </th>
                          <td>
                            <Status tone={tone}>{words}</Status>
                          </td>
                          <td>
                            {it.actions.length > 1 ? (
                              <select
                                aria-label={"Action for " + it.name}
                                value={chosen(it)}
                                onChange={(e) =>
                                  setActions({
                                    ...actions,
                                    [it.key]: e.target.value as ImportAction,
                                  })
                                }
                              >
                                {it.actions.map((a) => (
                                  <option key={a} value={a}>
                                    {actionWords[a]}
                                  </option>
                                ))}
                              </select>
                            ) : (
                              actionWords[it.actions[0] ?? "skip"]
                            )}
                          </td>
                          <td className="st-kuma-notes-cell">
                            {it.reasons.map((r) => (
                              <p key={r} className="st-kuma-reason">
                                {r}
                              </p>
                            ))}
                            {it.notes.map((n) => (
                              <p key={n} className="st-quiet">
                                {n}
                              </p>
                            ))}
                          </td>
                          <td>
                            {it.result ? (
                              <>
                                <Status tone={resultOf(it.result)[0]}>
                                  {resultOf(it.result)[1]}
                                </Status>
                                {it.result.message && (
                                  <small className="st-target">
                                    {it.result.message}
                                  </small>
                                )}
                              </>
                            ) : (
                              <span className="st-quiet">—</span>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                );
              })}
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Apply">
        <div className="st-fieldset">
          <label className="check st-switch">
            <input
              type="checkbox"
              checked={history && plan.historyBeats > 0}
              disabled={plan.historyBeats === 0}
              onChange={(e) => setHistory(e.target.checked)}
            />
            <span>
              Import history
              <small>
                {plan.historyBeats > 0
                  ? `${plan.historyBeats.toLocaleString()} beats go into the checks and statistics of monitors this import creates. Checks older than the retention period count in the statistics only.`
                  : "No history was read. Read Kuma again over a live or MariaDB connection with history to import it."}
              </small>
            </span>
          </label>
          <label className="check st-switch">
            <input
              type="checkbox"
              checked={paused}
              onChange={(e) => setPaused(e.target.checked)}
            />
            <span>
              Create monitors paused
              <small>
                While Kuma still runs, this avoids two sets of notifications.
                Resume them from Monitors.
              </small>
            </span>
          </label>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              disabled={!!busy || counts.changes === 0}
              onClick={() => void apply()}
            >
              {busy === "apply"
                ? "Starting…"
                : counts.changes === 0
                  ? "Nothing to apply"
                  : `Apply ${counts.changes} Change${counts.changes === 1 ? "" : "s"}`}
            </button>
          </div>
          <p className="st-quiet">
            Applying runs as an execution with a line per item. It can be run
            again: what now exists is skipped.
          </p>
        </div>
      </Panel>
    </>
  );
}

function ExportDialog({ onClose }: { onClose: () => void }) {
  const [secrets, setSecrets] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function download(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const data = await api<unknown>(
        "/uptime/export" + (secrets ? "?secrets=true" : ""),
      );
      const url = URL.createObjectURL(
        new Blob([JSON.stringify(data, null, 2)], {
          type: "application/json",
        }),
      );
      const a = document.createElement("a");
      a.href = url;
      a.download = `wemanageit-uptime-${new Date().toISOString().slice(0, 10)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Export for Uptime Kuma" onClose={onClose}>
      <form onSubmit={download}>
        <ErrorBox error={error} />
        <p>
          A Kuma 1.x backup file of your monitors, Alerters (as notifications),
          tags and proxies. Kuma imports it under Settings → Backup, and this
          page reads it back.
        </p>
        <label className="check st-switch">
          <input
            type="checkbox"
            checked={secrets}
            onChange={(e) => setSecrets(e.target.checked)}
          />
          <span>
            Include secrets
            <small>
              Passwords, headers, request bodies, tokens and webhook addresses.
              Without them Kuma needs them entered again. Push tokens are never
              included: {currentEdition().product} keeps only their fingerprint.
            </small>
          </span>
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            <Download size={16} aria-hidden="true" />
            {busy ? "Exporting…" : "Download"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
