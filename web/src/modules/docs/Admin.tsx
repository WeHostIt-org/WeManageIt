import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Facts, Panel } from "../../components/workspace";
import {
  accessLabels,
  visibilityLabels,
  type DocsSettings,
  type Rule,
  type Rules,
  type Space,
  type Trash as TrashList,
  type TrashItem,
  type TreeNode,
  fileTypeChoices,
  searchLanguages,
} from "./model";
import { flatten } from "./Panels";
import { canEdit, docsSettings, errorOf, Notice, SpaceIcon } from "./ui";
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
  const [placing, setPlacing] = useState<TrashItem | null>(null);
  async function restorePage(
    id: string,
    title: string,
    how?: { withParents?: boolean; parentId?: string },
  ) {
    setError("");
    try {
      await api(`/docs/pages/${id}/restore`, "POST", how);
      setRestored(`Restored “${title}”.`);
      setPlacing(null);
      await load();
    } catch (e) {
      setError(message(e));
      // The page above it went to the trash meanwhile: show the choices.
      if ((errorOf(e).body as { code?: string })?.code === "parent_in_trash")
        await load();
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
                          {p.parentInTrash ? (
                            <div>
                              <small className="docs-cell-sub">
                                The page above it is in the trash too.
                              </small>
                              <div className="docs-actions">
                                <Button
                                  onClick={() =>
                                    restorePage(p.pageId, p.title, {
                                      withParents: true,
                                    })
                                  }
                                >
                                  Restore With Its Parents
                                </Button>
                                <button
                                  type="button"
                                  onClick={() => setPlacing(p)}
                                >
                                  Choose a Place
                                </button>
                              </div>
                            </div>
                          ) : (
                            <Button
                              onClick={() => restorePage(p.pageId, p.title)}
                            >
                              Restore
                            </Button>
                          )}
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
      {placing && (
        <RestorePlace
          item={placing}
          onClose={() => setPlacing(null)}
          onRestore={(parentId) =>
            restorePage(placing.pageId, placing.title, { parentId })
          }
        />
      )}
    </div>
  );
}

const ruleWords = (r: Rule) =>
  (r.principalKind === "everyone"
    ? "Everyone"
    : `${r.principalKind === "group" ? "Group" : "Person"} ${r.principalName || r.principalId}`) +
  ": " +
  accessLabels[r.access];

/** RestorePlace restores a page whose parent is in the trash at a place
 * chosen for it, showing the rights it inherits now and would inherit
 * there, since that is what such a restore changes. */
function RestorePlace({
  item,
  onClose,
  onRestore,
}: {
  item: TrashItem;
  onClose: () => void;
  onRestore: (parentId: string) => Promise<void>;
}) {
  const [tree, setTree] = useState<TreeNode[] | null>(null);
  const [parent, setParent] = useState("");
  const [now, setNow] = useState<Rule[] | null | "hidden">(null);
  const [there, setThere] = useState<Rule[] | null | "hidden">(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    api<TreeNode[]>(`/docs/spaces/${item.spaceId}/tree`)
      .then(setTree)
      .catch((e) => setError(message(e)));
    api<Rules>(`/docs/pages/${item.pageId}/permissions`)
      .then((r) => setNow(r.inherited))
      .catch(() => setNow("hidden"));
  }, [item.spaceId, item.pageId]);
  useEffect(() => {
    setThere(null);
    const url = parent
      ? `/docs/pages/${parent}/permissions`
      : `/docs/spaces/${item.spaceId}/permissions`;
    api<Rules>(url)
      .then((r) => setThere(parent ? [...r.inherited, ...r.rules] : r.rules))
      .catch(() => setThere("hidden"));
  }, [parent, item.spaceId]);
  const list = (rules: Rule[] | null | "hidden", label: string) =>
    rules === null ? (
      <LoadingPlaceholder label={`Loading ${label}`} kind="list" />
    ) : rules === "hidden" ? (
      <p className="docs-muted">
        Only administrators of the page and of that place see these rights.
      </p>
    ) : rules.length === 0 ? (
      <p className="docs-muted">None: the space's visibility decides.</p>
    ) : (
      <ul className="docs-rule-list">
        {rules.map((r, i) => (
          <li key={i}>{ruleWords(r)}</li>
        ))}
      </ul>
    );
  async function restore() {
    setBusy(true);
    setError("");
    try {
      await onRestore(parent);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Restore “${item.title}” Elsewhere`} onClose={onClose}>
      <ErrorBox error={error} />
      <p className="docs-muted">
        The page above it is in the trash. Restoring it elsewhere means it no
        longer inherits that page's rights, so it needs Admin on the page and on
        the new place.
      </p>
      <Field label="Under">
        <select value={parent} onChange={(e) => setParent(e.target.value)}>
          <option value="">Top of {item.spaceName}</option>
          {(tree ? flatten(tree) : [])
            .filter(({ node }) => canEdit(node.access))
            .map(({ node, depth }) => (
              <option key={node.id} value={node.id}>
                {"\u2003".repeat(depth + 1) + node.title}
              </option>
            ))}
        </select>
      </Field>
      <h3 className="docs-subhead">Rights It Inherits Now</h3>
      {list(now, "the rights it inherits now")}
      <h3 className="docs-subhead">Rights It Would Inherit There</h3>
      {list(there, "the rights of that place")}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" busy={busy} onClick={() => void restore()}>
          Restore Here
        </Button>
      </div>
    </Modal>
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
        maxPageImagesMb: form.maxPageImagesMb,
        maxSpaceImagesMb: form.maxSpaceImagesMb,
        autosaveSeconds: form.autosaveSeconds,
        searchLanguage: form.searchLanguage,
        tocMinHeadings: form.tocMinHeadings,
        fileTypes: form.fileTypes,
        maxFileMb: form.maxFileMb,
        svgImages: form.svgImages,
        optimiseImages: form.optimiseImages,
        maxImageWidth: form.maxImageWidth,
        scannerAddress: form.scannerAddress.trim(),
        scannerRequired: form.scannerRequired,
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
  const num = (
    k:
      | "maxPageKb"
      | "maxImageMb"
      | "maxPageImagesMb"
      | "maxSpaceImagesMb"
      | "autosaveSeconds"
      | "tocMinHeadings"
      | "maxFileMb"
      | "maxImageWidth",
    v: string,
  ) => form && setForm({ ...form, [k]: Number(v) });
  return (
    <div className="docs-page">
      <SectionTitle
        helpDoc="docs-workspace"
        eyebrow="DOCS"
        title="Docs Settings"
        description="Who may create spaces, how new spaces start, search, the limits for pages, images and files, and the malware scanner."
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
              ["Attachments per Page", `${s.maxPageImagesMb} MB in all`],
              ["Attachments per Space", `${s.maxSpaceImagesMb} MB in all`],
              ["Draft Autosave", `Every ${s.autosaveSeconds} seconds`],
              [
                "Search Language",
                searchLanguages[s.searchLanguage] ?? s.searchLanguage,
              ],
              [
                "On This Page",
                s.tocMinHeadings
                  ? `From ${s.tocMinHeadings} headings`
                  : "Never shown",
              ],
              [
                "File Types",
                s.fileTypes.length ? s.fileTypes.join(", ") : "None",
              ],
              ["Largest File", `${s.maxFileMb} MB`],
              [
                "SVG Pictures",
                s.svgImages ? "Allowed, cleaned" : "Not allowed",
              ],
              [
                "Image Optimisation",
                s.optimiseImages
                  ? `Copies up to ${s.maxImageWidth} px wide`
                  : "Off",
              ],
              [
                "Malware Scanner",
                s.scannerAddress
                  ? s.scannerRequired
                    ? "On, uploads wait for it"
                    : "On, uploads go ahead when it is down"
                  : "Off",
              ],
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
            <Field
              label="Attachments per Page (MB in All)"
              hint="Images and files, 1 to 1024. Uploads that would pass it are refused."
            >
              <input
                type="number"
                min={1}
                max={1024}
                value={form.maxPageImagesMb}
                onChange={(e) => num("maxPageImagesMb", e.target.value)}
              />
            </Field>
            <Field
              label="Attachments per Space (MB in All)"
              hint="10 to 102400, and at least the attachments per page."
            >
              <input
                type="number"
                min={10}
                max={102400}
                value={form.maxSpaceImagesMb}
                onChange={(e) => num("maxSpaceImagesMb", e.target.value)}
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
          <h3 className="docs-subhead">Search and Pages</h3>
          <div className="docs-form">
            <Field
              label="Search Language"
              hint="Search finds other forms of a word (owner, owners) in this language. Changing it reads every page again."
            >
              <select
                value={form.searchLanguage}
                onChange={(e) =>
                  setForm({ ...form, searchLanguage: e.target.value })
                }
              >
                {Object.entries(searchLanguages).map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Show On This Page From (Headings)"
              hint="0 to 20. A page with this many headings lists them at the top; 0 never does."
            >
              <input
                type="number"
                min={0}
                max={20}
                value={form.tocMinHeadings}
                onChange={(e) => num("tocMinHeadings", e.target.value)}
              />
            </Field>
          </div>
          <h3 className="docs-subhead">Images and Files</h3>
          <div className="docs-form">
            <Field label="Largest File (MB)" hint="1 to 100.">
              <input
                type="number"
                min={1}
                max={100}
                value={form.maxFileMb}
                onChange={(e) => num("maxFileMb", e.target.value)}
              />
            </Field>
            <Field
              label="Optimised Image Width (Pixels)"
              hint="640 to 8000. Wider PNG and JPEG images are shown as a smaller copy without their metadata; the original stays."
            >
              <input
                type="number"
                min={640}
                max={8000}
                value={form.maxImageWidth}
                onChange={(e) => num("maxImageWidth", e.target.value)}
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={form.optimiseImages}
              onChange={(e) =>
                setForm({ ...form, optimiseImages: e.target.checked })
              }
            />
            Optimise Large Images
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={form.svgImages}
              onChange={(e) =>
                setForm({ ...form, svgImages: e.target.checked })
              }
            />
            Allow SVG Pictures (Cleaned of Scripts and Outside Links)
          </label>
          <fieldset className="docs-file-types">
            <legend>File Types Pages May Hold</legend>
            <p className="help-text">
              Files are checked against their type and always download, never
              open in the browser.
            </p>
            <div className="docs-check-grid">
              {fileTypeChoices.map((t) => (
                <label key={t} className="check">
                  <input
                    type="checkbox"
                    checked={form.fileTypes.includes(t)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        fileTypes: e.target.checked
                          ? [...form.fileTypes, t]
                          : form.fileTypes.filter((x) => x !== t),
                      })
                    }
                  />
                  .{t}
                </label>
              ))}
            </div>
          </fieldset>
          <h3 className="docs-subhead">Malware Scanner</h3>
          <div className="docs-form">
            <Field
              label="Scanner Address"
              hint="A ClamAV daemon as host:port, for example clamav:3310. Empty turns scanning off."
            >
              <input
                value={form.scannerAddress}
                maxLength={255}
                spellCheck={false}
                onChange={(e) =>
                  setForm({ ...form, scannerAddress: e.target.value })
                }
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={form.scannerRequired}
              onChange={(e) =>
                setForm({ ...form, scannerRequired: e.target.checked })
              }
            />
            Refuse Uploads While the Scanner Cannot Be Reached
          </label>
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
