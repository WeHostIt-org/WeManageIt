import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Facts, Panel } from "../../components/workspace";
import {
  visibilityLabels,
  type DocsSettings,
  type Space,
  type Trash as TrashList,
} from "./model";
import { docsSettings, Notice, SpaceIcon } from "./ui";
import "./docs.css";

/** DocsTrash lists deleted spaces and pages the person may restore.
 * Nothing in it is ever removed. */
export function DocsTrash() {
  const [trash, setTrash] = useState<TrashList | null>(null);
  const [error, setError] = useState("");
  const [restored, setRestored] = useState("");
  const load = () =>
    api<TrashList>("/docs/trash")
      .then(setTrash)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  async function restoreSpace(s: Space) {
    setError("");
    try {
      const back = await api<Space>(
        `/docs/spaces/${encodeURIComponent(s.key)}/restore`,
        "POST",
        { version: s.version },
      );
      setRestored(`Restored the space “${back.name}”.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function restorePage(id: string, title: string) {
    setError("");
    try {
      await api(`/docs/pages/${id}/restore`, "POST");
      setRestored(`Restored “${title}”.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="docs-page">
      <SectionTitle
        helpDoc="docs-workspace"
        eyebrow="DOCS"
        title="Docs Trash"
        description="Spaces and pages moved to the trash. Nothing here is deleted: restore anything to put it back where it was."
      />
      <ErrorBox error={error} />
      {restored && <Notice state="good">{restored}</Notice>}
      {!trash ? (
        <LoadingPlaceholder label="Loading the trash" />
      ) : trash.spaces.length === 0 && trash.pages.length === 0 ? (
        <Empty title="The Trash Is Empty">
          Pages and spaces you move to the trash show here, ready to restore.
        </Empty>
      ) : (
        <>
          {trash.spaces.length > 0 && (
            <Panel title="Spaces" meta={String(trash.spaces.length)} flush>
              <TableWrap label="Spaces in the trash">
                <table className="docs-table">
                  <thead>
                    <tr>
                      <th scope="col">Space</th>
                      <th scope="col">Pages</th>
                      <th scope="col">Moved to Trash</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {trash.spaces.map((s) => (
                      <tr key={s.id}>
                        <td>
                          <span className="docs-cell-name">
                            <SpaceIcon icon={s.icon} size={16} />
                            {s.name}
                          </span>
                        </td>
                        <td>{s.pages}</td>
                        <td>
                          {s.deletedAt && <Ago at={s.deletedAt} />}
                          {s.deletedBy ? ` by ${s.deletedBy}` : ""}
                        </td>
                        <td className="docs-cell-actions">
                          <Button onClick={() => restoreSpace(s)}>
                            Restore
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </Panel>
          )}
          {trash.pages.length > 0 && (
            <Panel title="Pages" meta={String(trash.pages.length)} flush>
              <TableWrap label="Pages in the trash">
                <table className="docs-table">
                  <thead>
                    <tr>
                      <th scope="col">Page</th>
                      <th scope="col">Space</th>
                      <th scope="col">With It</th>
                      <th scope="col">Moved to Trash</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {trash.pages.map((p) => (
                      <tr key={p.pageId}>
                        <td>
                          <strong>{p.title}</strong>
                          <small className="docs-cell-sub">{p.path}</small>
                        </td>
                        <td>{p.spaceName}</td>
                        <td>
                          {p.pages > 1
                            ? `${p.pages - 1} ${p.pages === 2 ? "page" : "pages"} under it`
                            : "None"}
                        </td>
                        <td>
                          <Ago at={p.deletedAt} />
                          {p.deletedBy ? ` by ${p.deletedBy}` : ""}
                        </td>
                        <td className="docs-cell-actions">
                          <Button
                            onClick={() => restorePage(p.pageId, p.title)}
                          >
                            Restore
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </Panel>
          )}
        </>
      )}
      <p className="help-text">
        <a href="#docs/">Back to Spaces</a>
      </p>
    </div>
  );
}

const roleWords: Record<DocsSettings["createRole"], string> = {
  viewer: "Everyone (Viewers and Up)",
  operator: "Operators and Administrators",
  admin: "Administrators Only",
};

/** DocsSettingsPage holds the Docs workspace's settings. */
export function DocsSettingsPage() {
  const [s, setS] = useState<DocsSettings | null>(null);
  const [form, setForm] = useState<DocsSettings | null>(null);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    docsSettings(true)
      .then((x) => {
        setS(x);
        setForm(x);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function save() {
    if (!form) return;
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const next = await api<DocsSettings>("/docs/settings", "PUT", {
        createRole: form.createRole,
        defaultVisibility: form.defaultVisibility,
        maxPageKb: form.maxPageKb,
        maxImageMb: form.maxImageMb,
        autosaveSeconds: form.autosaveSeconds,
        version: form.version,
      });
      setS(next);
      setForm(next);
      setSaved(true);
      void docsSettings(true);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const num = (k: "maxPageKb" | "maxImageMb" | "autosaveSeconds", v: string) =>
    form && setForm({ ...form, [k]: Number(v) });
  return (
    <div className="docs-page">
      <SectionTitle
        helpDoc="docs-workspace"
        eyebrow="DOCS"
        title="Docs Settings"
        description="Who may create spaces, how new spaces start, and the limits for pages and images."
      />
      <ErrorBox error={error} />
      {saved && <Notice state="good">Settings saved.</Notice>}
      {!s || !form ? (
        <LoadingPlaceholder label="Loading settings" kind="card" />
      ) : !s.canManage ? (
        <Panel title="Settings">
          <Facts
            items={[
              ["Who Can Create Spaces", roleWords[s.createRole]],
              ["New Spaces Start As", visibilityLabels[s.defaultVisibility]],
              ["Largest Page", `${s.maxPageKb} KB of text`],
              ["Largest Image", `${s.maxImageMb} MB`],
              ["Draft Autosave", `Every ${s.autosaveSeconds} seconds`],
            ]}
          />
          <p className="docs-muted">Administrators change these settings.</p>
        </Panel>
      ) : (
        <Panel title="Settings">
          <div className="docs-form">
            <Field label="Who Can Create Spaces">
              <select
                value={form.createRole}
                onChange={(e) =>
                  setForm({
                    ...form,
                    createRole: e.target.value as DocsSettings["createRole"],
                  })
                }
              >
                <option value="viewer">{roleWords.viewer}</option>
                <option value="operator">{roleWords.operator}</option>
                <option value="admin">{roleWords.admin}</option>
              </select>
            </Field>
            <Field
              label="New Spaces Start As"
              hint="The creator can change it. Public is never the default: making a space public is always a choice."
            >
              <select
                value={form.defaultVisibility}
                onChange={(e) =>
                  setForm({
                    ...form,
                    defaultVisibility: e.target
                      .value as DocsSettings["defaultVisibility"],
                  })
                }
              >
                <option value="restricted">Restricted</option>
                <option value="internal">Internal</option>
              </select>
            </Field>
            <Field label="Largest Page (KB of Text)" hint="16 to 1536.">
              <input
                type="number"
                min={16}
                max={1536}
                value={form.maxPageKb}
                onChange={(e) => num("maxPageKb", e.target.value)}
              />
            </Field>
            <Field label="Largest Image (MB)" hint="1 to 20.">
              <input
                type="number"
                min={1}
                max={20}
                value={form.maxImageMb}
                onChange={(e) => num("maxImageMb", e.target.value)}
              />
            </Field>
            <Field label="Draft Autosave (Seconds)" hint="2 to 120.">
              <input
                type="number"
                min={2}
                max={120}
                value={form.autosaveSeconds}
                onChange={(e) => num("autosaveSeconds", e.target.value)}
              />
            </Field>
          </div>
          <div className="form-actions">
            <Button className="primary" busy={busy} onClick={() => void save()}>
              Save Settings
            </Button>
          </div>
        </Panel>
      )}
    </div>
  );
}
