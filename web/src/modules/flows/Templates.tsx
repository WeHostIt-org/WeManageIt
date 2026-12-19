import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState } from "react";
import {
  Archive,
  ArchiveRestore,
  ArrowRight,
  BookmarkPlus,
  Copy,
  FileUp,
  Pencil,
  Search,
  Upload,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import Builder, { noSelection } from "./builder/Builder";
import { NodeIcon } from "./builder/icons";
import { normalizeGraph, type Graph, type NodeSpec } from "./builder/graph";
import { tabKeys } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";

// Flow templates (Automation v2 MR 14): the gallery that starts a Builder
// Flow from a built-in or workspace template, the dialog that saves a Flow
// to the workspace's library, and import of OpenFlow documents and of
// workflows exported from n8n.

export type TemplateNeed = {
  kind: "infrastructure" | "plugin";
  label: string;
  installed: boolean;
};

export type FlowTemplate = {
  id: string;
  workspaceId?: string;
  name: string;
  description: string;
  category: string;
  builtIn: boolean;
  // plugin is the plugin that shipped it (plugin API 17).
  plugin?: string;
  fill?: string[];
  graph: Graph;
  needs: TemplateNeed[];
  version?: number;
  createdBy?: string;
  updatedBy?: string;
  createdAt?: string;
  updatedAt?: string;
  archivedAt?: string;
};

export type N8nImport = {
  name: string;
  graph: Graph;
  nodes: {
    name: string;
    from: string;
    becomes: string;
    result: "converted" | "note" | "unconverted";
    notes?: string[];
  }[];
  credentials: string[];
  warnings: string[];
  problems: string[];
};

type Specs = { specs: Record<string, NodeSpec>; specList: NodeSpec[] };

const workspaceQuery = (workspace?: string) =>
  workspace ? "?workspaceId=" + encodeURIComponent(workspace) : "";

const when = (iso?: string) =>
  iso ? formatDate(iso, { dateStyle: "medium" }) : "";

// needLabel names what a template's node needs, for its badges.
const needLabel = (n: TemplateNeed) =>
  n.kind === "plugin"
    ? n.installed
      ? "Uses " + n.label
      : "Needs plugin: " + n.label
    : "Needs " + n.label;

// NodeChain draws a template's first nodes as icons, in order.
function NodeChain({
  graph,
  specs,
}: {
  graph: Graph;
  specs: Record<string, NodeSpec>;
}) {
  const nodes = graph.nodes.slice(0, 5);
  return (
    <span className="tpl-chain" aria-hidden="true">
      {nodes.map((n, i) => (
        <span key={n.id} className="tpl-chain-step">
          {i > 0 && <ArrowRight size={11} className="muted" />}
          <NodeIcon
            type={n.type}
            group={specs[n.type]?.group}
            icon={specs[n.type]?.icon}
          />
        </span>
      ))}
      {graph.nodes.length > nodes.length && (
        <span className="muted small">
          +{graph.nodes.length - nodes.length}
        </span>
      )}
    </span>
  );
}

export function TemplateGallery({
  workspace,
  specs,
  specList,
  canSave,
  onUse,
  onClose,
}: Specs & {
  workspace?: string;
  // canSave lets the workspace's developers copy, edit and archive.
  canSave: boolean;
  onUse: (t: FlowTemplate) => void;
  onClose: () => void;
}) {
  const [list, setList] = useState<FlowTemplate[] | null>(null),
    [tab, setTab] = useState<"builtIn" | "library">("builtIn"),
    [query, setQuery] = useState(""),
    [category, setCategory] = useState(""),
    [chosen, setChosen] = useState(""),
    [archived, setArchived] = useState(false),
    [editing, setEditing] = useState<FlowTemplate | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<FlowTemplate[]>(
      "/flow-templates" +
        workspaceQuery(workspace) +
        (archived ? (workspace ? "&" : "?") + "archived=true" : ""),
    )
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), [workspace, archived]);
  // Someone else saving, renaming or archiving a template shows here.
  useLive(["api:/flow-templates"], load);

  const inTab = (list ?? []).filter((t) => t.builtIn === (tab === "builtIn"));
  const q = query.trim().toLowerCase();
  const matches = inTab.filter(
    (t) =>
      !q ||
      t.name.toLowerCase().includes(q) ||
      t.description.toLowerCase().includes(q) ||
      t.graph.nodes.some(
        (n) =>
          n.name.toLowerCase().includes(q) ||
          (specs[n.type]?.title ?? "").toLowerCase().includes(q),
      ),
  );
  const categories = useMemo(() => {
    const counts = new Map<string, number>();
    for (const t of matches) {
      const c = t.category || "Other";
      counts.set(c, (counts.get(c) ?? 0) + 1);
    }
    return [...counts].sort(([a], [b]) => a.localeCompare(b));
  }, [matches]);
  const shown = matches.filter(
    (t) => !category || (t.category || "Other") === category,
  );
  const current = shown.find((t) => t.id === chosen) ?? shown[0];
  const libraryCount = (list ?? []).filter(
    (t) => !t.builtIn && !t.archivedAt,
  ).length;

  async function act(work: () => Promise<unknown>) {
    try {
      await work();
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const copyToLibrary = (t: FlowTemplate) =>
    act(async () => {
      const saved = await api<FlowTemplate>("/flow-templates", "POST", {
        workspaceId: workspace,
        name: t.name + " (Copy)",
        description: t.description,
        category: t.category,
        graph: t.graph,
      });
      setTab("library");
      setChosen(saved.id);
    });

  return (
    <Modal title="Start From a Template" onClose={onClose} wide>
      <div className="host-tabs" role="tablist" aria-label="Templates">
        {(
          [
            ["builtIn", "Built-in"],
            ["library", `Workspace Library · ${libraryCount}`],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={tab === id}
            tabIndex={tab === id ? 0 : -1}
            onKeyDown={tabKeys}
            className={tab === id ? "active" : ""}
            onClick={() => {
              setTab(id);
              setCategory("");
              setChosen("");
            }}
          >
            {label}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      <div className="tpl-gallery">
        <div className="tpl-filters">
          <label className="tpl-search">
            <Search size={14} aria-hidden="true" />
            <input
              type="search"
              placeholder="Search templates"
              aria-label="Search templates"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <div
            className="tpl-categories"
            role="listbox"
            aria-label="Categories"
          >
            {[["", matches.length] as [string, number], ...categories].map(
              ([c, n]) => (
                <button
                  key={c || "all"}
                  type="button"
                  role="option"
                  aria-selected={category === c}
                  className={category === c ? "active" : ""}
                  onClick={() => setCategory(c)}
                >
                  <span>{c || "All"}</span>
                  <span className="muted">{n}</span>
                </button>
              ),
            )}
          </div>
          {tab === "library" && (
            <label className="tpl-archived">
              <input
                type="checkbox"
                checked={archived}
                onChange={(e) => setArchived(e.target.checked)}
              />
              Show archived
            </label>
          )}
        </div>
        <div className="tpl-cards" role="listbox" aria-label="Templates">
          {list === null ? (
            <LoadingPlaceholder label="Loading templates…" />
          ) : shown.length === 0 ? (
            <p className="muted">
              {tab === "library" && !inTab.length
                ? "No templates in this workspace yet."
                : "No templates match."}
            </p>
          ) : (
            shown.map((t) => (
              <button
                key={t.id}
                type="button"
                role="option"
                aria-selected={current?.id === t.id}
                className={
                  "tpl-card" +
                  (current?.id === t.id ? " active" : "") +
                  (t.archivedAt ? " archived" : "")
                }
                onClick={() => setChosen(t.id)}
                onDoubleClick={() => !t.archivedAt && onUse(t)}
              >
                <strong>{t.name}</strong>
                <NodeChain graph={t.graph} specs={specs} />
                <span className="muted small tpl-desc">
                  {t.description || "No description"}
                </span>
                <span className="tpl-badges">
                  {t.category && <Badge>{t.category}</Badge>}
                  {t.plugin && <Badge>From Plugin</Badge>}
                  {t.archivedAt && <Badge tone="warn">Archived</Badge>}
                  {t.needs.map((n) => (
                    <Badge
                      key={n.label}
                      tone={
                        n.kind === "plugin" && !n.installed ? "bad" : "neutral"
                      }
                    >
                      {needLabel(n)}
                    </Badge>
                  ))}
                </span>
              </button>
            ))
          )}
        </div>
        <aside className="tpl-preview" aria-label="Template preview">
          {current ? (
            <>
              <div className="tpl-canvas">
                <Builder
                  key={current.id}
                  graph={normalizeGraph(current.graph)}
                  specs={specs}
                  specList={specList}
                  onChange={() => {}}
                  selection={noSelection}
                  onSelection={() => {}}
                  readOnly
                />
              </div>
              <h3>{current.name}</h3>
              <p className="muted small">{current.description}</p>
              {current.plugin && current.archivedAt && (
                <p className="help-text">
                  A plugin shipped this template. It stays archived until a
                  developer of this workspace restores it.
                </p>
              )}
              <dl className="tpl-facts">
                <dt>Nodes</dt>
                <dd>
                  {current.graph.nodes.map((n) => n.name).join(", ") || "None"}
                </dd>
                {!!current.fill?.length && (
                  <>
                    <dt>You will set</dt>
                    <dd>{current.fill.join("; ")}</dd>
                  </>
                )}
                {current.needs.some((n) => n.kind === "infrastructure") && (
                  <>
                    <dt>Permissions</dt>
                    <dd>
                      {current.needs
                        .filter((n) => n.kind === "infrastructure")
                        .map((n) => n.label)
                        .join(", ")}{" "}
                      run with the permissions of whoever the run acts as, and
                      ask for an Approval when they make changes.
                    </dd>
                  </>
                )}
                {!current.builtIn && (
                  <>
                    <dt>Saved</dt>
                    <dd>
                      {current.updatedBy || current.createdBy},{" "}
                      {when(current.updatedAt)}
                    </dd>
                  </>
                )}
              </dl>
              {canSave && (
                <div className="tpl-manage">
                  {current.builtIn ? (
                    <button
                      type="button"
                      onClick={() => void copyToLibrary(current)}
                    >
                      <Copy size={15} /> Copy to Library
                    </button>
                  ) : current.archivedAt ? (
                    <button
                      type="button"
                      onClick={() =>
                        void act(() =>
                          api(`/flow-templates/${current.id}/restore`, "POST"),
                        )
                      }
                    >
                      <ArchiveRestore size={15} /> Restore
                    </button>
                  ) : (
                    <>
                      <button type="button" onClick={() => setEditing(current)}>
                        <Pencil size={15} /> Edit Details
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          void act(() =>
                            api(
                              `/flow-templates/${current.id}/archive`,
                              "POST",
                            ),
                          )
                        }
                      >
                        <Archive size={15} /> Archive
                      </button>
                    </>
                  )}
                </div>
              )}
            </>
          ) : (
            <p className="muted">Choose a template to see it.</p>
          )}
        </aside>
      </div>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={!current || !!current.archivedAt}
          onClick={() => current && onUse(current)}
        >
          Use Template
        </button>
      </div>
      {editing && (
        <SaveTemplateDialog
          workspace={workspace}
          existing={editing}
          categories={categoriesOf(list)}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Modal>
  );
}

const categoriesOf = (list: FlowTemplate[] | null) =>
  [...new Set((list ?? []).map((t) => t.category).filter(Boolean))].sort();

// SaveTemplateDialog saves a graph to the workspace's library, or, with
// existing, changes a library template's details (and with graph, its
// nodes too).
export function SaveTemplateDialog({
  workspace,
  graph,
  name = "",
  description = "",
  existing,
  categories,
  onClose,
  onSaved,
}: {
  workspace?: string;
  graph?: Graph;
  name?: string;
  description?: string;
  existing?: FlowTemplate;
  categories?: string[];
  onClose: () => void;
  onSaved: (t: FlowTemplate) => void;
}) {
  const [form, setForm] = useState({
      name: existing?.name ?? name,
      description: existing?.description ?? description,
      category: existing?.category ?? "",
    }),
    [known, setKnown] = useState<string[]>(categories ?? []),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    if (categories) return;
    api<FlowTemplate[]>("/flow-templates" + workspaceQuery(workspace))
      .then((l) => setKnown(categoriesOf(l)))
      .catch(() => undefined);
  }, [workspace]);
  async function save() {
    setBusy(true);
    try {
      const body = {
        ...form,
        workspaceId: workspace,
        graph,
        version: existing?.version ?? 0,
      };
      const t = existing
        ? await api<FlowTemplate>(`/flow-templates/${existing.id}`, "PUT", body)
        : await api<FlowTemplate>("/flow-templates", "POST", body);
      onSaved(t);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={existing ? "Edit Template Details" : "Save as Template"}
      onClose={onClose}
    >
      <form
        className="tpl-stack"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        {!existing && (
          <p className="muted small">
            Credentials, pinned test data and the Error Flow are left out.
          </p>
        )}
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <textarea
            rows={3}
            maxLength={1000}
            value={form.description}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
        <Field label="Category" hint="Choose one or type a new one.">
          <input
            list="tpl-categories"
            maxLength={40}
            value={form.category}
            onChange={(e) => setForm({ ...form, category: e.target.value })}
          />
        </Field>
        <datalist id="tpl-categories">
          {known.map((c) => (
            <option key={c} value={c} />
          ))}
        </datalist>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !form.name.trim()}>
            <BookmarkPlus size={16} />{" "}
            {existing ? "Save Details" : "Save Template"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const resultLabels = {
  converted: "Converted",
  note: "Converted with a note",
  unconverted: "Not converted",
} as const;
const resultTones = {
  converted: "good",
  note: "warn",
  unconverted: "bad",
} as const;

// ImportDialog imports an OpenFlow document (onOpenFlow, the text) or a
// workflow exported from n8n (onOpenGraph, once its report is read).
export function ImportDialog({
  workspace,
  onOpenFlow,
  onOpenGraph,
  onClose,
}: {
  workspace?: string;
  onOpenFlow: (text: string) => void;
  onOpenGraph: (imported: N8nImport) => void;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<"openflow" | "n8n">("openflow"),
    [text, setText] = useState(""),
    [report, setReport] = useState<N8nImport | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function check() {
    setBusy(true);
    try {
      setReport(
        await api<N8nImport>("/flows/import/n8n", "POST", {
          workspaceId: workspace,
          text,
        }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const counts = report && {
    converted: report.nodes.filter((n) => n.result !== "unconverted").length,
    unconverted: report.nodes.filter((n) => n.result === "unconverted").length,
  };
  return (
    <Modal title="Import a Flow" onClose={onClose} wide={!!report}>
      <div className="host-tabs" role="tablist" aria-label="Format">
        {(
          [
            ["openflow", "OpenFlow"],
            ["n8n", "n8n JSON"],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={tab === id}
            tabIndex={tab === id ? 0 : -1}
            onKeyDown={tabKeys}
            className={tab === id ? "active" : ""}
            onClick={() => {
              setTab(id);
              setReport(null);
              setError("");
            }}
          >
            {label}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      {report && counts ? (
        <div className="tpl-stack">
          <p className="tpl-summary" aria-label="Import summary">
            <span>
              <b>{report.nodes.length}</b> nodes
            </span>
            <span>
              <b>{counts.converted}</b> converted
            </span>
            <span>
              <b>{counts.unconverted}</b> not converted
            </span>
            <span>
              <b>{report.credentials.length}</b> credential slots to fill
            </span>
          </p>
          {counts.unconverted > 0 && (
            <p className="tpl-notice state-surface" role="status">
              {counts.unconverted === 1
                ? "1 node has"
                : `${counts.unconverted} nodes have`}{" "}
              no WeManageIt equivalent. They are kept as disabled placeholders
              so you can replace them.
            </p>
          )}
          <TableWrap>
            <table aria-label="Imported nodes">
              <thead>
                <tr>
                  <th>Node</th>
                  <th>From</th>
                  <th>Becomes</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {report.nodes.map((n) => (
                  <tr key={n.name}>
                    <td>{n.name}</td>
                    <td>
                      <code>{n.from.replace(/^n8n-nodes-base\./, "")}</code>
                    </td>
                    <td>{n.becomes}</td>
                    <td>
                      <Badge tone={resultTones[n.result]}>
                        {resultLabels[n.result]}
                      </Badge>
                      {n.notes?.map((note) => (
                        <div key={note} className="muted small">
                          {note}
                        </div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {report.credentials.length > 0 && (
            <p className="muted small">
              Choose Credentials for: {report.credentials.join("; ")}.
            </p>
          )}
          {report.warnings.map((w) => (
            <p key={w} className="muted small">
              {w}
            </p>
          ))}
          <div className="form-actions">
            <button type="button" onClick={() => setReport(null)}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => onOpenGraph(report)}
            >
              Open in Builder
            </button>
          </div>
        </div>
      ) : (
        <div className="tpl-stack">
          <p className="muted small">
            {tab === "n8n"
              ? "Credentials are never imported; nothing runs."
              : "Opens an OpenFlow document as a new Outline Flow; save to keep it."}
          </p>
          <Field
            label={
              tab === "n8n"
                ? "Exported workflow (JSON)"
                : "OpenFlow (JSON or YAML)"
            }
          >
            <textarea
              className="actions-arguments"
              rows={12}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <label className="button tpl-file">
              <FileUp size={16} /> Choose a File
              <input
                type="file"
                accept={
                  tab === "n8n" ? ".json,application/json" : ".json,.yaml,.yml"
                }
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void f.text().then(setText);
                  e.target.value = "";
                }}
              />
            </label>
            <span className="tpl-spacer" />
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={!text.trim() || busy}
              onClick={() => (tab === "n8n" ? void check() : onOpenFlow(text))}
            >
              <Upload size={16} /> {tab === "n8n" ? "Check" : "Import"}
            </button>
          </div>
        </div>
      )}
    </Modal>
  );
}
