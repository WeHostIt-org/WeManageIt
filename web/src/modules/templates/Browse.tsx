import { useMemo, useState, type FormEvent } from "react";
import { Rocket, Search } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  kinds,
  sources,
  type AppDeployment,
  type Catalog,
  type Parameter,
  type Template,
} from "./types";
import { HelpTip } from "../../components/HelpTip";

// Offer is a template people can deploy, and the catalog it comes from
// (none for administrators deploying directly).
export type Offer = { template: Template; catalog?: Catalog };

export default function Browse({
  offers,
  targets,
  onDeployed,
}: {
  offers: Offer[];
  environments: Environment[];
  targets: (offer: Offer | null) => Environment[];
  onDeployed: (d: AppDeployment) => void;
}) {
  const [search, setSearch] = useState(""),
    [category, setCategory] = useState(""),
    [deploying, setDeploying] = useState<Offer | null>(null);
  const categories = useMemo(
    () => [...new Set(offers.flatMap((o) => o.template.categories))].sort(),
    [offers],
  );
  const shown = offers.filter(
    (o) =>
      (!category || o.template.categories.includes(category)) &&
      (o.template.title + " " + o.template.description)
        .toLowerCase()
        .includes(search.toLowerCase()),
  );
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="app-browse-title">
        <header>
          <h2 id="app-browse-title">Applications</h2>
          <div className="rpanel-aside app-filters">
            <label className="app-search">
              <Search size={16} aria-hidden />
              <input
                aria-label="Search applications"
                placeholder="Search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </label>
            <select
              aria-label="Category"
              value={category}
              onChange={(e) => setCategory(e.target.value)}
            >
              <option value="">All categories</option>
              {categories.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
          </div>
        </header>
        {offers.length === 0 ? (
          <div className="quiet-state">
            <strong>No applications to deploy</strong>
            <HelpTip doc="templates">
              Administrators publish catalogs you can deploy from.
            </HelpTip>
          </div>
        ) : (
          <ul className="app-list">
            {shown.map((o) => (
              <li key={(o.catalog?.id ?? "") + o.template.id}>
                <div className="app-logo" aria-hidden>
                  {o.template.logo ? (
                    <img src={o.template.logo} alt="" width={40} height={40} />
                  ) : (
                    o.template.title.slice(0, 1)
                  )}
                </div>
                <div className="app-text">
                  <strong>{o.template.title}</strong>
                  <span>{o.template.description}</span>
                  <small>
                    {kinds[o.template.kind]}
                    {" · "}
                    {o.catalog ? o.catalog.name : sources[o.template.source]}
                    {o.template.categories.length > 0 &&
                      " · " + o.template.categories.join(", ")}
                  </small>
                </div>
                <button onClick={() => setDeploying(o)}>
                  <Rocket size={16} aria-hidden />
                  Deploy
                </button>
              </li>
            ))}
            {shown.length === 0 && <li className="muted">Nothing matches.</li>}
          </ul>
        )}
      </section>
      {deploying && (
        <DeployDialog
          offer={deploying}
          environments={targets(deploying).filter(
            (e) =>
              (e.kind === "kubernetes") ===
              (deploying.template.kind === "kubernetes"),
          )}
          onClose={() => setDeploying(null)}
          onDeployed={(d) => {
            setDeploying(null);
            onDeployed(d);
          }}
        />
      )}
    </div>
  );
}

export function ParameterField({
  p,
  value,
  onChange,
}: {
  p: Parameter;
  value: string;
  onChange: (v: string) => void;
}) {
  if (p.preset)
    return (
      <Field label={p.label} hint="Set by your administrator.">
        <input value={p.default ? p.default : "••••••"} disabled readOnly />
      </Field>
    );
  const hint = p.description;
  switch (p.type) {
    case "select":
      return (
        <Field helpDoc="templates" label={p.label} hint={hint}>
          <select
            value={value}
            required={p.required}
            onChange={(e) => onChange(e.target.value)}
          >
            {!p.required && <option value="">—</option>}
            {(p.options ?? []).map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </Field>
      );
    case "boolean":
      return (
        <label className="check">
          <input
            type="checkbox"
            checked={value === "true"}
            onChange={(e) => onChange(e.target.checked ? "true" : "false")}
          />
          {p.label}
        </label>
      );
    default:
      return (
        <Field helpDoc="templates" label={p.label} hint={hint}>
          <input
            type={
              p.type === "password"
                ? "password"
                : p.type === "number"
                  ? "number"
                  : "text"
            }
            autoComplete={p.type === "password" ? "new-password" : "off"}
            value={value}
            required={p.required}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
  }
}

function DeployDialog({
  offer,
  environments,
  onClose,
  onDeployed,
}: {
  offer: Offer;
  environments: Environment[];
  onClose: () => void;
  onDeployed: (d: AppDeployment) => void;
}) {
  const t = offer.template;
  const [env, setEnv] = useState(environments[0]?.id ?? ""),
    [name, setName] = useState(
      t.name
        .replace(/^community-/, "")
        .replace(/[^a-z0-9-]/g, "-")
        .slice(0, 40),
    ),
    [namespace, setNamespace] = useState(""),
    [values, setValues] = useState<Record<string, string>>(() =>
      Object.fromEntries(
        t.parameters
          .filter((p) => !p.preset)
          .map((p) => [p.name, p.default ?? ""]),
      ),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const d = await api<AppDeployment>("/templates/deploy", "POST", {
        templateId: t.id,
        catalogId: offer.catalog?.id ?? "",
        environmentId: env,
        name,
        namespace: t.kind === "kubernetes" ? namespace : "",
        values,
      });
      onDeployed(d);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Deploy " + t.title} onClose={onClose} wide>
      <form onSubmit={submit} className="fleet-form">
        <ErrorBox error={error} />
        {t.note && <p className="muted">{t.note}</p>}
        {environments.length === 0 ? (
          <p className="muted">
            No{" "}
            {t.kind === "kubernetes"
              ? "Kubernetes cluster"
              : "Docker environment"}{" "}
            is available to you for this catalog.
          </p>
        ) : (
          <div className="form-grid">
            <Field label="Environment">
              <select value={env} onChange={(e) => setEnv(e.target.value)}>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label={
                t.kind === "kubernetes" ? "Application name" : "Stack name"
              }
              hint="Lowercase letters, digits and dashes."
            >
              <input
                value={name}
                required
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            {t.kind === "kubernetes" && (
              <Field
                helpDoc="templates"
                label="Namespace"
                hint="Created when missing. Defaults to the application name."
              >
                <input
                  value={namespace}
                  placeholder={name}
                  onChange={(e) => setNamespace(e.target.value)}
                />
              </Field>
            )}
          </div>
        )}
        {t.parameters.length > 0 && (
          <fieldset className="fleet-rules">
            <legend>Settings</legend>
            {t.parameters.map((p) => (
              <ParameterField
                key={p.name}
                p={p}
                value={values[p.name] ?? ""}
                onChange={(v) => setValues({ ...values, [p.name]: v })}
              />
            ))}
          </fieldset>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || environments.length === 0}
          >
            <Rocket size={16} aria-hidden />
            {busy ? "Deploying…" : "Deploy"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
