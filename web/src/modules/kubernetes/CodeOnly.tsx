// Code-only deployment: a cluster, or some namespaces, deploys from Git.
import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Panel } from "../../components/workspace";
import type { ClusterSettings, CodeOnly } from "./Access";
import { HelpTip } from "../../components/HelpTip";

const empty: CodeOnly = {
  enabled: false,
  namespaces: [],
  admins: false,
  editor: false,
  templates: false,
  urls: false,
};

const options: [keyof CodeOnly, string, string][] = [
  [
    "editor",
    "Keep the YAML editor",
    "Manifests can still be pasted and applied, with a preview.",
  ],
  [
    "urls",
    "Allow manifests from URLs",
    "Pinned release manifests, such as an operator's install.yaml, can be applied by address.",
  ],
  [
    "templates",
    "Allow the organisation's own templates",
    "Custom templates from the catalog can deploy; built-in and community ones cannot.",
  ],
  [
    "admins",
    "Hold cluster administrators to it too",
    "Otherwise administrators can still deploy every way, for emergencies.",
  ],
];

export function CodeOnlyPanel({
  base,
  namespaces,
  settings,
  onSaved,
}: {
  base: string;
  namespaces: string[];
  settings: ClusterSettings;
  onSaved: () => void;
}) {
  const initial = () => ({
    ...empty,
    ...((settings.codeOnly as CodeOnly | undefined) ?? {}),
  });
  const [form, setForm] = useState<CodeOnly>(initial),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => setForm(initial()), [settings.version]);
  const dirty = JSON.stringify(form) !== JSON.stringify(initial());
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/settings`, "PUT", { ...settings, codeOnly: form });
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Code-Only Deployment"
      meta={
        form.enabled
          ? form.namespaces.length
            ? `Git only in ${form.namespaces.length} namespace${form.namespaces.length === 1 ? "" : "s"}`
            : "Git only in the whole cluster"
          : "Every way of deploying is open"
      }
    >
      <form onSubmit={save}>
        <fieldset className="kube-switches">
          <legend className="sr-only">Code-only deployment</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={form.enabled}
              onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
            />
            <span>
              Deploy from Git only
              <HelpTip
                as="small"
                doc="kubernetes"
                section="Code-only deployment"
              >
                GitOps and Helm releases from Git keep working. The forms, Helm
                charts from repositories and kubectl writes are refused.
              </HelpTip>
            </span>
          </label>
        </fieldset>
        {form.enabled && (
          <>
            <fieldset className="kube-scope-choice">
              <legend>Namespaces</legend>
              <small className="muted">
                None chosen covers the whole cluster, including namespaces
                created later.
              </small>
              <ul className="kube-namespace-picks">
                {namespaces.map((ns) => (
                  <li key={ns}>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={form.namespaces.includes(ns)}
                        onChange={(e) =>
                          setForm({
                            ...form,
                            namespaces: e.target.checked
                              ? [...form.namespaces, ns]
                              : form.namespaces.filter((x) => x !== ns),
                          })
                        }
                      />
                      {ns}
                    </label>
                  </li>
                ))}
              </ul>
            </fieldset>
            <fieldset className="kube-switches">
              <legend className="sr-only">Exceptions</legend>
              {options.map(([key, label, hint]) => (
                <label className="check" key={key}>
                  <input
                    type="checkbox"
                    checked={!!form[key]}
                    onChange={(e) =>
                      setForm({ ...form, [key]: e.target.checked })
                    }
                  />
                  <span>
                    {label}
                    <HelpTip as="small" doc="kubernetes">
                      {hint}
                    </HelpTip>
                  </span>
                </label>
              ))}
            </fieldset>
          </>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" disabled={busy || !dirty}>
            Save
          </button>
        </div>
      </form>
    </Panel>
  );
}
