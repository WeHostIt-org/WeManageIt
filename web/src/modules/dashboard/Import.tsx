import { Button } from "../../components/Button";
// Import a Grafana dashboard (#dashboard/import, design §10.3 and §12):
// upload or paste its JSON, or fetch it from grafana.com by ID or URL;
// map its ${DS_*} inputs to local data sources by kind and fill in its
// constants; check the conversion report from a dry run; choose a folder
// and import.
import { useEffect, useState } from "react";
import { CheckCircle2, CircleHelp, FileUp, PencilLine } from "lucide-react";
import { api, message } from "../../lib/api";
import { currentEdition } from "../../lib/edition";
import { Field } from "../../components/ui";
import { ResourceHeader } from "../../components/workspace";
import {
  dashboardHash,
  loadFolders,
  type Dashboard,
  type Folder,
} from "./model";
import { loadDatasources, type Datasource } from "./obsapi";
import { folderPath } from "./DashboardSettings";
import { HelpTip } from "../../components/HelpTip";

type Input = {
  name: string;
  label?: string;
  description?: string;
  type: "datasource" | "constant";
  pluginId?: string;
  pluginName?: string;
  kind?: string;
  value?: string;
  declared?: boolean;
};
type PanelReport = {
  panelId: number;
  widgetId: string;
  title: string;
  grafanaType: string;
  widgetType: string;
  outcome: "as-is" | "changed" | "placeholder";
  notes?: string[];
};
type Plan = {
  uid: string;
  title: string;
  schemaVersion: number;
  inputs: Input[] | null;
  missing?: string[] | null;
  warnings?: string[] | null;
  result?: {
    report: {
      panels: PanelReport[] | null;
      asIs: number;
      changed: number;
      placeholders: number;
      warnings?: string[] | null;
    };
    draftRules?: unknown[] | null;
  };
};
type Result = { plan: Plan; problems?: string[]; dashboard?: Dashboard };

const outcomes = {
  "as-is": { word: "As is", Icon: CheckCircle2, tone: "good" },
  changed: { word: "Changed", Icon: PencilLine, tone: "warn" },
  placeholder: { word: "Placeholder", Icon: CircleHelp, tone: "unknown" },
} as const;

// gnetId reads a grafana.com dashboard ID from a number or URL.
function gnetId(s: string): { id: number; revision: number } | null {
  const t = s.trim();
  if (/^\d+$/.test(t)) return { id: Number(t), revision: 0 };
  const m =
    /grafana\.com\/(?:grafana\/)?dashboards\/(\d+)(?:[^?#]*?revisions?\/(\d+))?/.exec(
      t,
    );
  return m ? { id: Number(m[1]), revision: m[2] ? Number(m[2]) : 0 } : null;
}

export default function Import() {
  const [step, setStep] = useState<"source" | "map" | "done">("source");
  const [text, setText] = useState("");
  const [gnet, setGnet] = useState("");
  const [json, setJson] = useState<unknown>(null);
  const [fromGnet, setFromGnet] = useState<{
    id: number;
    revision: number;
  } | null>(null);
  const [sources, setSources] = useState<Datasource[]>([]);
  const [folders, setFolders] = useState<Folder[]>([]);
  const [inputs, setInputs] = useState<Record<string, string>>({});
  const [constants, setConstants] = useState<Record<string, string>>({});
  const [folderId, setFolderId] = useState("");
  const [keepColours, setKeepColours] = useState(false);
  const [plan, setPlan] = useState<Result | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    loadDatasources()
      .then(setSources)
      .catch(() => setSources([]));
    loadFolders()
      .then((f) =>
        setFolders(
          f.filter((x) => x.access === "edit" || x.access === "admin"),
        ),
      )
      .catch(() => setFolders([]));
  }, []);

  const body = (dryRun: boolean) => ({
    ...(fromGnet
      ? { gnetId: fromGnet.id, revision: fromGnet.revision }
      : { dashboard: json }),
    inputs,
    constants,
    folderId: folderId || undefined,
    keepColours,
    dryRun,
  });

  // dryRun asks the server for the plan with the current choices.
  const dryRun = async (first = false) => {
    setBusy("Checking…");
    setError("");
    try {
      const r = await api<Result>(
        "/dashboard-import/grafana",
        "POST",
        body(true),
      );
      setPlan(r);
      if (first) {
        // Pick a local source of the same kind for every input.
        const mapped: Record<string, string> = {};
        const consts: Record<string, string> = {};
        for (const i of r.plan.inputs ?? []) {
          if (i.type === "datasource") {
            const match =
              sources.find((s) => i.kind && s.kind === i.kind && s.isDefault) ??
              sources.find((s) => i.kind && s.kind === i.kind) ??
              (i.pluginId === "prometheus"
                ? sources.find((s) => s.uid === "wmi-metrics")
                : i.pluginId === "loki"
                  ? sources.find((s) => s.uid === "wmi-logs")
                  : undefined);
            if (match) mapped[i.name] = match.uid;
          } else consts[i.name] = i.value ?? "";
        }
        setInputs(mapped);
        setConstants(consts);
        setStep("map");
        if (Object.keys(mapped).length) {
          const again = await api<Result>("/dashboard-import/grafana", "POST", {
            ...body(true),
            inputs: mapped,
            constants: consts,
          });
          setPlan(again);
        }
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  };

  const readSource = async () => {
    setError("");
    const id = gnetId(gnet);
    if (gnet.trim()) {
      if (!id) {
        setError(
          "Enter a grafana.com dashboard number, such as 1860, or its address.",
        );
        return;
      }
      setBusy("Fetching from grafana.com…");
      try {
        // The read checks that fetching is turned on and the dashboard exists.
        const r = await api<{ dashboard: unknown; title: string }>(
          `/observe/grafana-com/${id.id}${id.revision ? "?revision=" + id.revision : ""}`,
        );
        setJson(r.dashboard);
        setFromGnet(id);
      } catch (e) {
        const m = message(e);
        setError(
          /turned off|disabled|not allowed|allowlist/i.test(m)
            ? `Fetching from grafana.com is turned off on this ${currentEdition().product} (${m}). Download the JSON from grafana.com and paste it here instead.`
            : m,
        );
        setBusy("");
        return;
      }
      setBusy("");
      return;
    }
    let v: unknown;
    try {
      v = JSON.parse(text);
    } catch (e) {
      setError("This is not valid JSON: " + (e as Error).message);
      return;
    }
    setJson(v);
    setFromGnet(null);
  };
  // After the JSON is set, run the first dry run.
  useEffect(() => {
    if (json !== null) void dryRun(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [json]);

  const doImport = async () => {
    setBusy("Importing…");
    setError("");
    try {
      const r = await api<Result>(
        "/dashboard-import/grafana",
        "POST",
        body(false),
      );
      if (r.dashboard) {
        setStep("done");
        location.hash = dashboardHash(r.dashboard.slug || r.dashboard.id);
      } else setPlan(r);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  };

  const report = plan?.plan.result?.report;
  const missing = (plan?.plan.missing ?? []).filter((m) => !inputs[m]);
  return (
    <div className="workspace-page dg-import">
      <ResourceHeader
        title="Import a Grafana Dashboard"
        meta="Grafana JSON (schema 16 and later) or a grafana.com dashboard"
        actions={<a href="#Manage dashboards">Back to dashboards</a>}
      />
      <ol className="dg-steps" aria-label="Steps">
        <li aria-current={step === "source" ? "step" : undefined}>
          1. The dashboard
        </li>
        <li aria-current={step === "map" ? "step" : undefined}>
          2. Data sources and the conversion report
        </li>
        <li aria-current={step === "done" ? "step" : undefined}>3. Import</li>
      </ol>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p className="sr-only" aria-live="polite">
        {busy}
      </p>
      {step === "source" && (
        <form
          className="dg-form-grid"
          onSubmit={(e) => {
            e.preventDefault();
            void readSource();
          }}
        >
          <Field label="Upload a JSON file">
            <input
              type="file"
              accept="application/json,.json"
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (!f) return;
                if (f.size > 8 << 20) {
                  setError("The file is larger than 8 MiB.");
                  return;
                }
                void f.text().then(setText);
              }}
            />
          </Field>
          <Field label="Or paste the dashboard JSON">
            <textarea
              rows={12}
              spellCheck={false}
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder='{"title": "…", "panels": […]}'
            />
          </Field>
          <Field
            helpDoc="dashboard"
            label="Or a grafana.com dashboard ID or address"
            hint="Core fetches it when fetching from grafana.com is turned on"
          >
            <input
              value={gnet}
              placeholder="1860 or https://grafana.com/grafana/dashboards/1860"
              onChange={(e) => setGnet(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button
              type="submit"
              className="primary"
              disabled={!!busy || (!text.trim() && !gnet.trim())}
            >
              <FileUp size={16} aria-hidden="true" />{" "}
              {busy || "Read the Dashboard"}
            </button>
          </div>
        </form>
      )}
      {step === "map" && plan && (
        <div className="dg-import-map">
          <h2>{plan.plan.title || "Untitled Dashboard"}</h2>
          <p className="dg-note">
            Schema version {plan.plan.schemaVersion}
            {plan.plan.uid ? ` · uid ${plan.plan.uid}` : ""}
            {fromGnet ? ` · grafana.com dashboard ${fromGnet.id}` : ""}
          </p>
          {(plan.plan.inputs ?? []).length > 0 && (
            <fieldset className="dg-group">
              <legend>Inputs</legend>
              {(plan.plan.inputs ?? []).map((i) =>
                i.type === "datasource" ? (
                  <Field
                    helpDoc="dashboard"
                    key={i.name}
                    label={`${i.label || i.name} (${i.pluginName || i.pluginId || "data source"})`}
                    hint={
                      i.description ||
                      (i.kind ? `Data sources of kind ${i.kind}` : undefined)
                    }
                  >
                    <select
                      value={inputs[i.name] ?? ""}
                      onChange={(e) =>
                        setInputs({ ...inputs, [i.name]: e.target.value })
                      }
                      aria-invalid={!inputs[i.name] || undefined}
                    >
                      <option value="">Choose a data source…</option>
                      {sources
                        .filter((s) => !i.kind || s.kind === i.kind)
                        .map((s) => (
                          <option key={s.uid} value={s.uid}>
                            {s.name}
                          </option>
                        ))}
                      <optgroup label="Other kinds">
                        {sources
                          .filter((s) => i.kind && s.kind !== i.kind)
                          .map((s) => (
                            <option key={s.uid} value={s.uid}>
                              {s.name} ({s.kind})
                            </option>
                          ))}
                      </optgroup>
                    </select>
                  </Field>
                ) : (
                  <Field
                    helpDoc="dashboard"
                    key={i.name}
                    label={i.label || i.name}
                    hint={i.description}
                  >
                    <input
                      value={constants[i.name] ?? ""}
                      onChange={(e) =>
                        setConstants({ ...constants, [i.name]: e.target.value })
                      }
                    />
                  </Field>
                ),
              )}
            </fieldset>
          )}
          <div className="dg-form-grid">
            <Field label="Folder">
              <select
                value={folderId}
                onChange={(e) => setFolderId(e.target.value)}
              >
                <option value="">No folder (only you)</option>
                {folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {folderPath(folders, f.id)}
                  </option>
                ))}
              </select>
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={keepColours}
                onChange={(e) => setKeepColours(e.target.checked)}
              />{" "}
              Keep original colours
              <HelpTip as="small" doc="dashboard" className="row-detail">
                Otherwise colours are mapped to the nearest contrast-checked
                palette colour, with a note in the report.
              </HelpTip>
            </label>
          </div>
          <div className="form-actions">
            <Button
              busyLabel="Checking…"
              type="button"
              onClick={() => dryRun()}
              disabled={!!busy}
            >
              Check Again with These Choices
            </Button>
          </div>
          {report && (
            <section aria-label="Conversion report" className="dg-report">
              <h3>Conversion Report</h3>
              <p>
                {report.asIs} panels as they are, {report.changed} changed,{" "}
                {report.placeholders} shown as placeholders.
              </p>
              {[...(plan.plan.warnings ?? []), ...(report.warnings ?? [])]
                .length > 0 && (
                <ul className="dg-warnings">
                  {[
                    ...new Set([
                      ...(plan.plan.warnings ?? []),
                      ...(report.warnings ?? []),
                    ]),
                  ].map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              )}
              <div className="table-scroll" tabIndex={0} aria-label="Panels">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Panel</th>
                      <th scope="col">Grafana Type</th>
                      <th scope="col">Becomes</th>
                      <th scope="col">Outcome</th>
                      <th scope="col">Notes</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(report.panels ?? []).map((p) => {
                      const o = outcomes[p.outcome] ?? outcomes.changed;
                      return (
                        <tr key={p.widgetId || p.panelId}>
                          <th scope="row">{p.title || `Panel ${p.panelId}`}</th>
                          <td>{p.grafanaType}</td>
                          <td>{p.widgetType}</td>
                          <td>
                            <span className={"status-text " + o.tone}>
                              <o.Icon size={15} aria-hidden="true" /> {o.word}
                            </span>
                          </td>
                          <td>
                            {p.notes?.length ? (
                              <ul>
                                {p.notes.map((n) => (
                                  <li key={n}>{n}</li>
                                ))}
                              </ul>
                            ) : (
                              "—"
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {(plan.plan.result?.draftRules ?? []).length > 0 && (
                <p className="dg-note">
                  {plan.plan.result!.draftRules!.length} legacy panel alerts
                  become draft alert rules, paused until you review them.
                </p>
              )}
            </section>
          )}
          {(plan.problems ?? []).length > 0 && (
            <div className="inline-error" role="alert">
              It cannot be imported as it is:
              <ul>
                {plan.problems!.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </div>
          )}
          {missing.length > 0 && (
            <p className="dg-note">
              Choose a data source for {missing.join(", ")} to import.
            </p>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setStep("source")}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              disabled={!!busy || missing.length > 0}
              onClick={() => void doImport()}
            >
              {busy || "Import the Dashboard"}
            </button>
          </div>
        </div>
      )}
      {step === "done" && <p className="dg-note">Imported. Opening it…</p>}
    </div>
  );
}
