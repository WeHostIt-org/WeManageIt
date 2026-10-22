import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { Field, Modal } from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import {
  createDashboard,
  dashboardHash,
  loadDashboard,
  loadDashboards,
  loadPreferences,
  loadTemplates,
  saveDashboard,
  savePreferences,
  type DashboardSummary,
  type Preferences,
  type Template,
} from "./model";

// Manage lists a person's dashboards: create (blank, from a template or
// as a copy), rename, reorder, delete, the default dashboard and the page
// WeManageIt opens after sign-in.
export default function Manage() {
  const [list, setList] = useState<DashboardSummary[] | null>(null),
    [prefs, setPrefs] = useState<Preferences | null>(null),
    [templates, setTemplates] = useState<Template[]>([]),
    [error, setError] = useState(""),
    [note, setNote] = useState(""),
    [creating, setCreating] = useState(false),
    [renaming, setRenaming] = useState<DashboardSummary | null>(null),
    [deleting, setDeleting] = useState<DashboardSummary | null>(null);
  const load = () =>
    Promise.all([
      loadDashboards().then(setList),
      loadPreferences().then(setPrefs),
    ]).catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    loadTemplates()
      .then(setTemplates)
      .catch(() => setTemplates([]));
  }, []);
  const run = (p: Promise<unknown>, done: string) =>
    p
      .then(() => {
        setNote(done);
        setError("");
        return load();
      })
      .catch((e) => setError(message(e)));
  const reorder = (from: number, to: number) => {
    if (!list || to < 0 || to >= list.length) return;
    const next = [...list];
    const [d] = next.splice(from, 1);
    next.splice(to, 0, d);
    setList(next);
    void run(
      api("/dashboards/order", "PUT", { ids: next.map((x) => x.id) }),
      `${d.name} moved`,
    );
  };

  return (
    <div className="workspace-page">
      <ResourceHeader
        title="Manage dashboards"
        meta={list ? `${list.length} of 100 dashboards` : "Loading"}
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            New dashboard
          </button>
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p className="sr-only" aria-live="polite">
        {note}
      </p>
      <Panel title="Your dashboards" meta="Only you can see them" flush>
        {!list ? (
          <p className="panel-note">Loading…</p>
        ) : list.length === 0 ? (
          <p className="panel-note">
            You have no dashboards yet. Create one from a template.
          </p>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Your dashboards"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Dashboard</th>
                  <th scope="col">Widgets</th>
                  <th scope="col">Changed</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((d, i) => (
                  <tr key={d.id}>
                    <th scope="row">
                      <a className="row-link" href={dashboardHash(d.slug)}>
                        {d.name}
                      </a>
                      {prefs?.defaultDashboardId === d.id && (
                        <small className="row-detail">
                          <Status tone="neutral">Default</Status>
                        </small>
                      )}
                      {d.description && (
                        <small className="row-detail">{d.description}</small>
                      )}
                    </th>
                    <td>{d.widgets}</td>
                    <td>
                      <Ago at={d.updatedAt} />
                    </td>
                    <td>
                      <RowMenu
                        label={d.name}
                        actions={[
                          {
                            label: "Open",
                            onSelect: () =>
                              (location.hash = dashboardHash(d.slug)),
                          },
                          {
                            label: "Make default",
                            disabled: prefs?.defaultDashboardId === d.id,
                            onSelect: () =>
                              void run(
                                savePreferences({
                                  startPage: prefs?.startPage ?? "overview",
                                  defaultDashboardId: d.id,
                                }),
                                `${d.name} is your default dashboard`,
                              ),
                          },
                          { label: "Rename", onSelect: () => setRenaming(d) },
                          {
                            label: "Duplicate",
                            onSelect: () =>
                              void run(
                                createDashboard({ from: d.id }),
                                `${d.name} copied`,
                              ),
                          },
                          {
                            label: "Move up",
                            disabled: i === 0,
                            onSelect: () => reorder(i, i - 1),
                          },
                          {
                            label: "Move down",
                            disabled: i === list.length - 1,
                            onSelect: () => reorder(i, i + 1),
                          },
                          {
                            label: "Delete",
                            danger: true,
                            onSelect: () => setDeleting(d),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {prefs && (
        <Panel title="After you sign in">
          <fieldset className="dg-choices">
            <legend>Open this page first</legend>
            {(["overview", "dashboard"] as const).map((p) => (
              <label key={p}>
                <input
                  type="radio"
                  name="start-page"
                  checked={prefs.startPage === p}
                  onChange={() => {
                    setPrefs({ ...prefs, startPage: p });
                    void run(
                      savePreferences({ ...prefs, startPage: p }),
                      p === "dashboard"
                        ? "WeManageIt now opens your default dashboard"
                        : "WeManageIt now opens the Overview",
                    );
                  }}
                />
                {p === "overview"
                  ? "Overview"
                  : "My default dashboard (or the first one)"}
              </label>
            ))}
          </fieldset>
        </Panel>
      )}
      {creating && (
        <CreateDialog
          templates={templates}
          onClose={() => setCreating(false)}
          onCreated={(slug) => {
            setCreating(false);
            location.hash = dashboardHash(slug);
          }}
        />
      )}
      {renaming && (
        <RenameDialog
          dashboard={renaming}
          onClose={() => setRenaming(null)}
          onSaved={() => {
            setRenaming(null);
            void load();
          }}
        />
      )}
      {deleting && (
        <Modal
          title={`Delete ${deleting.name}?`}
          onClose={() => setDeleting(null)}
        >
          <p>
            The dashboard and its widget settings, notes and bookmarks are
            deleted. The data the widgets showed is not affected.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDeleting(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => {
                const d = deleting;
                setDeleting(null);
                void run(
                  api("/dashboards/" + d.id, "DELETE"),
                  `${d.name} deleted`,
                );
              }}
            >
              Delete dashboard
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function CreateDialog({
  templates,
  onClose,
  onCreated,
}: {
  templates: Template[];
  onClose: () => void;
  onCreated: (slug: string) => void;
}) {
  const [name, setName] = useState(""),
    [template, setTemplate] = useState("blank"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title="New dashboard" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          createDashboard({ name: name.trim() || undefined, template })
            .then((d) => onCreated(d.slug))
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name" hint="Empty uses the template's name">
          <input
            value={name}
            maxLength={60}
            autoFocus
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <fieldset className="dg-choices">
          <legend>Start from</legend>
          {templates.map((t) => (
            <label key={t.key}>
              <input
                type="radio"
                name="template"
                checked={template === t.key}
                onChange={() => setTemplate(t.key)}
              />
              <span>
                <strong>{t.name}</strong> · {t.description}
              </span>
            </label>
          ))}
        </fieldset>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Creating…" : "Create dashboard"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RenameDialog({
  dashboard,
  onClose,
  onSaved,
}: {
  dashboard: DashboardSummary;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(dashboard.name),
    [description, setDescription] = useState(dashboard.description),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={`Rename ${dashboard.name}`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          loadDashboard(dashboard.id)
            .then((d) => saveDashboard({ ...d, name, description }))
            .then(onSaved)
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name">
          <input
            value={name}
            maxLength={60}
            required
            autoFocus
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            value={description}
            maxLength={240}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
