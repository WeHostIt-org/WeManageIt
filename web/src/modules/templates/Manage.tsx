import { Button } from "../../components/Button";
import { useState, type FormEvent } from "react";
import { Copy, Download, Eye, Plus, Save, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { VariablesField, splitList, when, type Group } from "../fleets/shared";
import {
  kinds,
  sources,
  type Catalog,
  type Parameter,
  type Template,
} from "./types";

// TemplateAdmin lists every template for administrators, with the editor
// and community import.
export function TemplateAdmin({
  list,
  onChanged,
}: {
  list: Template[];
  onChanged: () => void;
}) {
  const [draft, setDraft] = useState<Partial<Template> | null>(null),
    [importing, setImporting] = useState(false),
    [filter, setFilter] = useState<"" | Template["source"]>("");
  const shown = list.filter((t) => !filter || t.source === filter);
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="app-templates-title">
        <header>
          <h2 id="app-templates-title">Templates</h2>
          <div className="rpanel-aside">
            <select
              aria-label="Source"
              value={filter}
              onChange={(e) => setFilter(e.target.value as typeof filter)}
            >
              <option value="">All sources</option>
              <option value="builtin">Built-in</option>
              <option value="community">Community</option>
              <option value="custom">Custom</option>
            </select>
            <button onClick={() => setImporting(true)}>
              <Download size={16} aria-hidden />
              Import Community List
            </button>
            <button
              className="primary"
              onClick={() =>
                setDraft({
                  name: "",
                  title: "",
                  description: "",
                  logo: "",
                  categories: [],
                  kind: "compose",
                  definition: "services:\n  app:\n    image: nginx:${TAG}\n",
                  parameters: [
                    { name: "TAG", label: "Version", default: "1.29" },
                  ],
                  note: "",
                  version: 0,
                })
              }
            >
              <Plus size={16} aria-hidden />
              New Template
            </button>
          </div>
        </header>
        <div className="table-scroll" tabIndex={0} aria-label="Templates">
          <table>
            <thead>
              <tr>
                <th scope="col">Template</th>
                <th scope="col">Kind</th>
                <th scope="col">Source</th>
                <th scope="col">Parameters</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((t) => (
                <tr key={t.id}>
                  <th scope="row">
                    <button
                      className="row-link"
                      onClick={() =>
                        setDraft(
                          t.source === "builtin"
                            ? {
                                ...t,
                                id: undefined,
                                name: t.name + "-custom",
                                version: 0,
                              }
                            : t,
                        )
                      }
                    >
                      {t.title}
                    </button>
                    <span className="row-detail">{t.description}</span>
                  </th>
                  <td>{kinds[t.kind]}</td>
                  <td>
                    {sources[t.source]}
                    {t.updatedBy && (
                      <span className="row-detail">
                        {t.updatedBy} · {when(t.updatedAt)}
                      </span>
                    )}
                  </td>
                  <td>{t.parameters.length}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="panel-note">
          Built-in templates are read-only: opening one starts a custom copy.
        </p>
      </section>
      {draft && (
        <TemplateEditor
          draft={draft}
          onClose={() => setDraft(null)}
          onSaved={() => {
            setDraft(null);
            onChanged();
          }}
        />
      )}
      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onImported={() => {
            onChanged();
          }}
        />
      )}
    </div>
  );
}

const blankParameter = (): Parameter => ({
  name: "",
  label: "",
  type: "text",
  default: "",
});

function TemplateEditor({
  draft: initial,
  onClose,
  onSaved,
}: {
  draft: Partial<Template>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState(initial),
    [categories, setCategories] = useState(
      (initial.categories ?? []).join(", "),
    ),
    [error, setError] = useState(""),
    [preview, setPreview] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  const parameters = draft.parameters ?? [];
  const setParameter = (i: number, p: Partial<Parameter>) =>
    setDraft({
      ...draft,
      parameters: parameters.map((x, j) => (j === i ? { ...x, ...p } : x)),
    });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const {
        id,
        source: _s,
        sourceUrl: _u,
        updatedAt: _a,
        updatedBy: _b,
        ...body
      } = draft as Template;
      await api(id ? "/templates/" + id : "/templates", id ? "PUT" : "POST", {
        ...body,
        categories: splitList(categories),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function show() {
    if (!draft.id) return setError("Save the template to preview it.");
    try {
      const r = await api<{ definition: string }>(
        `/templates/${draft.id}/preview`,
        "POST",
        { values: {} },
      );
      setPreview(r.definition);
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove() {
    try {
      await api("/templates/" + draft.id, "DELETE");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={draft.id ? "Edit Template" : "New Template"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Title">
            <input
              value={draft.title}
              required
              maxLength={80}
              onChange={(e) => setDraft({ ...draft, title: e.target.value })}
            />
          </Field>
          <Field label="Name" hint="Lowercase letters, digits and dashes.">
            <input
              value={draft.name}
              required
              pattern="[a-z0-9][a-z0-9-]*"
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="Kind">
            <select
              value={draft.kind}
              onChange={(e) =>
                setDraft({ ...draft, kind: e.target.value as Template["kind"] })
              }
            >
              <option value="compose">Compose Stack</option>
              <option value="kubernetes">Kubernetes manifest</option>
            </select>
          </Field>
          <Field label="Categories">
            <input
              value={categories}
              placeholder="web, database"
              onChange={(e) => setCategories(e.target.value)}
            />
          </Field>
        </div>
        <Field label="Description">
          <input
            value={draft.description}
            maxLength={1000}
            onChange={(e) =>
              setDraft({ ...draft, description: e.target.value })
            }
          />
        </Field>
        <Field label="Logo" hint="Optional https URL of an image.">
          <input
            value={draft.logo}
            onChange={(e) => setDraft({ ...draft, logo: e.target.value })}
          />
        </Field>
        <Field
          label="Definition"
          hint="Reference parameters as ${NAME}. Values are filled in inside YAML values, so they never change the file's structure; quote references inside { } and [ ]. Other ${NAMES} are left for Compose."
        >
          <textarea
            rows={12}
            className="mono"
            spellCheck={false}
            value={draft.definition}
            required
            onChange={(e) => setDraft({ ...draft, definition: e.target.value })}
          />
        </Field>
        <fieldset className="fleet-rules">
          <legend>Parameters</legend>
          {parameters.map((p, i) => (
            <div key={i} className="app-parameter">
              <input
                aria-label="Name"
                placeholder="NAME"
                value={p.name}
                onChange={(e) => setParameter(i, { name: e.target.value })}
              />
              <input
                aria-label="Label"
                placeholder="Label"
                value={p.label}
                onChange={(e) => setParameter(i, { label: e.target.value })}
              />
              <select
                aria-label="Type"
                value={p.type ?? "text"}
                onChange={(e) =>
                  setParameter(i, { type: e.target.value as Parameter["type"] })
                }
              >
                <option value="text">Text</option>
                <option value="number">Number</option>
                <option value="boolean">Yes/no</option>
                <option value="password">Password</option>
                <option value="select">Choice</option>
              </select>
              <input
                aria-label="Default"
                placeholder="Default"
                type={p.type === "password" ? "password" : "text"}
                value={p.default ?? ""}
                onChange={(e) => setParameter(i, { default: e.target.value })}
              />
              {p.type === "select" && (
                <input
                  aria-label="Choices"
                  placeholder="choice-a, choice-b"
                  defaultValue={(p.options ?? [])
                    .map((o) => o.value)
                    .join(", ")}
                  onBlur={(e) =>
                    setParameter(i, {
                      options: splitList(e.target.value).map((v) => ({
                        label: v,
                        value: v,
                      })),
                    })
                  }
                />
              )}
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!p.required}
                  onChange={(e) =>
                    setParameter(i, { required: e.target.checked })
                  }
                />
                Required
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!p.preset}
                  onChange={(e) =>
                    setParameter(i, { preset: e.target.checked })
                  }
                />
                Predefined
              </label>
              <button
                type="button"
                className="icon-button"
                aria-label={"Remove " + (p.name || "parameter")}
                onClick={() =>
                  setDraft({
                    ...draft,
                    parameters: parameters.filter((_, j) => j !== i),
                  })
                }
              >
                <Trash2 size={16} aria-hidden />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setDraft({
                ...draft,
                parameters: [...parameters, blankParameter()],
              })
            }
          >
            <Plus size={16} aria-hidden />
            Add Parameter
          </button>
          <p className="muted">
            Predefined parameters keep their default: people deploying cannot
            see or change them.
          </p>
        </fieldset>
        <Field label="Note for people deploying">
          <textarea
            rows={2}
            value={draft.note}
            onChange={(e) => setDraft({ ...draft, note: e.target.value })}
          />
        </Field>
        {preview && <pre className="fleet-diff">{preview}</pre>}
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Delete {draft.title}
              </button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                <Trash2 size={16} aria-hidden />
                Delete
              </button>
            ))}
          {draft.id && (
            <Button
              busyLabel="Previewing…"
              type="button"
              onClick={() => show()}
            >
              <Eye size={16} aria-hidden />
              Preview with Defaults
            </Button>
          )}
          {draft.id && (
            <button
              type="button"
              onClick={() =>
                setDraft({
                  ...draft,
                  id: undefined,
                  name: draft.name + "-copy",
                  version: 0,
                })
              }
            >
              <Copy size={16} aria-hidden />
              Duplicate
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Save size={16} aria-hidden />
            {busy ? "Saving…" : "Save Template"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ImportDialog({
  onClose,
  onImported,
}: {
  onClose: () => void;
  onImported: () => void;
}) {
  const [source, setSource] = useState("url"),
    [value, setValue] = useState(""),
    [error, setError] = useState(""),
    [result, setResult] = useState<{
      imported: number;
      skipped: { title: string; reason: string }[];
    } | null>(null),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setResult(
        await api(
          "/templates/import",
          "POST",
          source === "url" ? { url: value } : { json: value },
        ),
      );
      onImported();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Import Community Templates" onClose={onClose}>
      <form onSubmit={submit} className="fleet-form">
        <ErrorBox error={error} />
        <p className="muted">
          Reads a template list in the Portainer App Templates format (versions
          2 and 3). Container templates become Compose templates; importing
          again updates them. Stack templates that keep their Compose file in
          Git are skipped: add the repository and create a custom template.
        </p>
        <fieldset className="terminal-choice">
          <legend>Source</legend>
          <label>
            <input
              type="radio"
              checked={source === "url"}
              onChange={() => setSource("url")}
            />
            https URL
          </label>
          <label>
            <input
              type="radio"
              checked={source === "json"}
              onChange={() => setSource("json")}
            />
            Paste JSON
          </label>
        </fieldset>
        {source === "url" ? (
          <Field label="Template list URL">
            <input
              type="url"
              required
              value={value}
              placeholder="https://…/templates.json"
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        ) : (
          <Field label="Template list">
            <textarea
              rows={8}
              className="mono"
              required
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        )}
        {result && (
          <div role="status">
            <p className="status-text good">
              Imported {result.imported} templates.
            </p>
            {result.skipped.length > 0 && (
              <details>
                <summary>{result.skipped.length} Skipped</summary>
                <ul>
                  {result.skipped.map((s, i) => (
                    <li key={i}>
                      <strong>{s.title}</strong>: {s.reason}
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </div>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button className="primary" disabled={busy}>
            <Download size={16} aria-hidden />
            {busy ? "Importing…" : "Import"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// CatalogAdmin publishes templates with predefined values to groups.
export function CatalogAdmin({
  catalogs,
  templates,
  groups,
  onChanged,
}: {
  catalogs: Catalog[];
  templates: Template[];
  groups: Group[];
  onChanged: () => void;
}) {
  const [draft, setDraft] = useState<Partial<Catalog> | null>(null);
  const title = (id: string) =>
    templates.find((t) => t.id === id)?.title ?? "missing template";
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="app-catalogs-title">
        <header>
          <h2 id="app-catalogs-title">Catalogs</h2>
          <button
            className="primary"
            onClick={() =>
              setDraft({
                name: "",
                description: "",
                entries: [],
                groupIds: [],
                published: false,
                version: 0,
              })
            }
          >
            <Plus size={16} aria-hidden />
            New Catalog
          </button>
        </header>
        {catalogs.length === 0 ? (
          <div className="quiet-state">
            <strong>No catalogs</strong>
            <p>
              Publish a catalog of templates, with predefined values, so
              operators can deploy them to the environments of their groups
              themselves, within the groups' guardrails.
            </p>
          </div>
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Catalogs">
            <table>
              <thead>
                <tr>
                  <th scope="col">Catalog</th>
                  <th scope="col">Templates</th>
                  <th scope="col">Deploys to</th>
                  <th scope="col">Status</th>
                </tr>
              </thead>
              <tbody>
                {catalogs.map((c) => (
                  <tr key={c.id}>
                    <th scope="row">
                      <button className="row-link" onClick={() => setDraft(c)}>
                        {c.name}
                      </button>
                      {c.description && (
                        <span className="row-detail">{c.description}</span>
                      )}
                    </th>
                    <td>
                      {c.entries.map((e) => title(e.templateId)).join(", ") ||
                        "—"}
                    </td>
                    <td>
                      {c.groupIds
                        .map(
                          (id) =>
                            groups.find((g) => g.id === id)?.name ??
                            "unknown group",
                        )
                        .join(", ") || "Any group the person operates"}
                    </td>
                    <td>
                      <span
                        className={
                          "status-text " + (c.published ? "good" : "neutral")
                        }
                      >
                        {c.published ? "Published" : "Draft"}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {draft && (
        <CatalogEditor
          draft={draft}
          templates={templates}
          groups={groups}
          onClose={() => setDraft(null)}
          onSaved={() => {
            setDraft(null);
            onChanged();
          }}
        />
      )}
    </div>
  );
}

function CatalogEditor({
  draft: initial,
  templates,
  groups,
  onClose,
  onSaved,
}: {
  draft: Partial<Catalog>;
  templates: Template[];
  groups: Group[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState(initial),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  const entries = draft.entries ?? [];
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const {
        id,
        templates: _t,
        updatedAt: _a,
        updatedBy: _b,
        ...body
      } = draft as Catalog;
      await api(
        id ? "/templates/catalogs/" + id : "/templates/catalogs",
        id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    try {
      await api("/templates/catalogs/" + draft.id, "DELETE");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={draft.id ? "Edit Catalog" : "New Catalog"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={draft.name}
              required
              maxLength={80}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="Description">
            <input
              value={draft.description}
              maxLength={1000}
              onChange={(e) =>
                setDraft({ ...draft, description: e.target.value })
              }
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={!!draft.published}
            onChange={(e) =>
              setDraft({ ...draft, published: e.target.checked })
            }
          />
          Published: visible to everyone, deployable by operators of the groups
          below. Deployments run with your authority as the administrator who
          saves the catalog.
        </label>
        <fieldset className="fleet-checks">
          <legend>Deploys to groups</legend>
          <p className="muted">
            None chosen: any environment the person operates through a group.
          </p>
          {groups.map((g) => (
            <label key={g.id} className="check">
              <input
                type="checkbox"
                checked={draft.groupIds?.includes(g.id) ?? false}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    groupIds: e.target.checked
                      ? [...(draft.groupIds ?? []), g.id]
                      : (draft.groupIds ?? []).filter((x) => x !== g.id),
                  })
                }
              />
              {g.name}
            </label>
          ))}
        </fieldset>
        <fieldset className="fleet-rules">
          <legend>Templates</legend>
          {templates.map((t) => {
            const entry = entries.find((e) => e.templateId === t.id);
            return (
              <div key={t.id} className="app-entry">
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!entry}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        entries: e.target.checked
                          ? [...entries, { templateId: t.id, presets: {} }]
                          : entries.filter((x) => x.templateId !== t.id),
                      })
                    }
                  />
                  {t.title}
                  <span className="muted">
                    {kinds[t.kind]} · {sources[t.source]}
                  </span>
                </label>
                {entry && t.parameters.length > 0 && (
                  <VariablesField
                    label={"Predefined values for " + t.title}
                    value={entry.presets}
                    hint={
                      "Parameters: " +
                      t.parameters.map((p) => p.name).join(", ") +
                      ". People deploying cannot see or change these."
                    }
                    onChange={(presets) =>
                      setDraft({
                        ...draft,
                        entries: entries.map((x) =>
                          x.templateId === t.id ? { ...x, presets } : x,
                        ),
                      })
                    }
                  />
                )}
              </div>
            );
          })}
        </fieldset>
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Delete {draft.name}
              </button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                <Trash2 size={16} aria-hidden />
                Delete
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Save size={16} aria-hidden />
            {busy ? "Saving…" : "Save Catalog"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
