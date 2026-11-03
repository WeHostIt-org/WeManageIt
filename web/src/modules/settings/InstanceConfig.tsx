import { useState } from "react";
import { FileCode2, Download } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { Status } from "../../components/workspace";

type Plan = {
  changes: {
    section: string;
    name?: string;
    action: "create" | "update" | "delete" | "unchanged" | "keep";
    fields: { field: string; from: unknown; to: unknown }[];
    error?: string;
  }[];
  problems: string[];
  applied: boolean;
};

const show = (v: unknown) =>
  v === null || v === undefined ? "(none)" : JSON.stringify(v);

// InstanceConfig exports the instance and worker configuration as YAML,
// and plans and applies a document, as wmi instance does.
export function InstanceConfig() {
  const [doc, setDoc] = useState(""),
    [prune, setPrune] = useState(false),
    [plan, setPlan] = useState<Plan | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // A pasted document counts as unsaved until it is applied or cleared.
  useSettingsCard("config", [], () => {}, doc.trim() !== "" && !plan?.applied);
  async function run(path: string) {
    setBusy(true);
    setError("");
    try {
      const r = await fetch("/api/instance/config/" + path, {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify({ document: doc, prune }),
      });
      const body = await r.json();
      if (body.changes) setPlan(body as Plan);
      else throw new Error(body.error || r.statusText);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function download() {
    try {
      const e = await api<{ document: string }>("/instance/config");
      const a = document.createElement("a");
      a.href = URL.createObjectURL(
        new Blob([e.document], { type: "application/yaml" }),
      );
      a.download = "wemanageit-instance.yaml";
      a.click();
      URL.revokeObjectURL(a.href);
    } catch (e) {
      setError(message(e));
    }
  }
  const changes = plan?.changes.filter((c) => c.action !== "unchanged") ?? [];
  const pending = changes.filter((c) => c.action !== "keep").length;
  return (
    <section
      className="panel instance-config"
      aria-label="Configuration as code"
    >
      <h3>
        <FileCode2 size={20} />
        Configuration as Code
      </h3>
      <p className="muted">
        The instance and worker configuration (general settings, executions,
        service logs, monitoring and worker groups) as one YAML document, for
        Git and review. Sections a document leaves out are not changed, and
        secrets are never part of it. From a terminal:{" "}
        <code>wmi instance apply -f instance.yaml</code>.
      </p>
      <div className="button-row">
        <button type="button" onClick={() => void download()}>
          <Download size={16} />
          Download Configuration
        </button>
      </div>
      <Field
        label="Apply a configuration"
        hint="Paste a document; Plan shows what would change, field by field."
      >
        <textarea
          className="code"
          rows={8}
          spellCheck={false}
          value={doc}
          placeholder={
            "apiVersion: wemanageit.io/v1\nkind: Instance\nspec:\n  executions:\n    concurrency: 4"
          }
          onChange={(e) => {
            setDoc(e.target.value);
            setPlan(null);
          }}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={prune}
          onChange={(e) => {
            setPrune(e.target.checked);
            setPlan(null);
          }}
        />
        Delete worker groups the document does not list
      </label>
      <ErrorBox error={error} />
      <div className="button-row">
        <button
          type="button"
          disabled={busy || !doc.trim()}
          onClick={() => void run("plan")}
        >
          Plan
        </button>
        <button
          type="button"
          disabled={
            busy ||
            !plan ||
            plan.problems.length > 0 ||
            pending === 0 ||
            plan.applied
          }
          onClick={() => void run("apply")}
        >
          Apply{" "}
          {pending > 0 ? `${pending} Change${pending === 1 ? "" : "s"}` : ""}
        </button>
      </div>
      {plan && (
        <div className="config-plan" aria-label="Plan">
          {plan.problems.length > 0 ? (
            <>
              <Status tone="bad">
                The document has problems; nothing changes
              </Status>
              <ul>
                {plan.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </>
          ) : changes.length === 0 ? (
            <Status tone="good">No changes: Core already matches it</Status>
          ) : (
            <>
              {plan.applied && <Status tone="good">Applied</Status>}
              <ul>
                {changes.map((c) => (
                  <li key={c.section + (c.name ?? "")}>
                    <strong>
                      {c.action === "keep" ? "keep" : c.action}{" "}
                      {c.name ? "worker group " + c.name : c.section}
                    </strong>
                    {c.action === "keep" && <small> not in the document</small>}
                    {c.fields.map((f) => (
                      <code key={f.field}>
                        {f.field}: {show(f.from)} → {show(f.to)}
                      </code>
                    ))}
                    {c.error && <Status tone="bad">{c.error}</Status>}
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </section>
  );
}
