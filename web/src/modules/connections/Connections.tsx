// Connections: the typed connection resources of an automation workspace
// (databases, buckets, APIs) that Actions, Flows and apps use by name, and
// the resource types that describe them. Secret fields are sealed on Core:
// the page never receives them, so it shows "Stored" and leaves them blank
// to keep.
import {
  useEffect,
  useMemo,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { Cable, KeyRound, Plus, Search, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Facts, Panel, Status, Tabs } from "../../components/workspace";
import SchemaEditor from "../actions/SchemaEditor";
import { Input, names, type InputSchema } from "../actions/SchemaForm";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import { CredentialsTab } from "./Credentials";
import { canDevelop, type Folder, type Workspace } from "../workspaces/shared";
import "./connections.css";
import { HelpTip } from "../../components/HelpTip";

export type ResourceType = {
  id: string;
  workspaceId: string;
  name: string;
  title: string;
  description: string;
  schema: InputSchema;
  builtin: boolean;
  testable: boolean;
  /** Credential types are picked by Flow nodes (Credentials.tsx). */
  credential: boolean;
  /** plugin and kind: a plugin's credential type (plugin API 7), and the
   * built-in kind it behaves as (oauth2 or plugin). */
  plugin?: string;
  kind?: string;
  version: number;
};
export type ConnectionResource = {
  id: string;
  workspaceId: string;
  folderId: string | null;
  folder: string;
  name: string;
  description: string;
  type: string;
  value: Record<string, unknown>;
  secrets: string[];
  version: number;
  updatedAt: string;
  updatedBy: string;
  access: "read" | "use" | "edit";
};
type TestResult = { ok: boolean; message: string; milliseconds: number };

const secretFields = (s?: InputSchema) =>
  names(s).filter((n) => s?.properties?.[n].format === "password");
const isReference = (v: unknown) =>
  typeof v === "string" &&
  (v.startsWith("$res:") || v.startsWith("$var:") || v.startsWith("$secret:"));
const accessLabel = { read: "Read", use: "Use", edit: "Edit" };

// Fields renders a resource's fields from its type: ordinary fields as the
// generated form, secret fields as hidden inputs that keep the stored
// value when left empty.
function Fields({
  type,
  value,
  stored,
  clear,
  onChange,
  onClear,
}: {
  type: ResourceType;
  value: Record<string, unknown>;
  stored: string[];
  clear: string[];
  onChange: (v: Record<string, unknown>) => void;
  onClear: (c: string[]) => void;
}) {
  const s = type.schema;
  return (
    <div className="cn-fields">
      {names(s).map((n) => {
        const p = s.properties![n];
        const required = s.required?.includes(n) ?? false;
        const set = (v: unknown) => {
          const next = { ...value };
          if (v === undefined) delete next[n];
          else next[n] = v;
          onChange(next);
        };
        if (p.format !== "password")
          return (
            <Input
              key={n}
              name={n}
              schema={p}
              value={value[n]}
              required={required}
              onChange={set}
            />
          );
        const has = stored.includes(n) && !clear.includes(n);
        return (
          <div className="field cn-secret" key={n}>
            <label>
              <span className="field-label">
                <KeyRound size={14} aria-hidden="true" />
                {(p.title || n) + (required ? " *" : "")}
              </span>
              <input
                type="password"
                autoComplete="new-password"
                value={typeof value[n] === "string" ? (value[n] as string) : ""}
                placeholder={has ? "Stored · leave empty to keep" : "Not set"}
                onChange={(e) => set(e.target.value || undefined)}
              />
            </label>
            {p.description && <small>{p.description}</small>}
            {stored.includes(n) && (
              <label className="check small">
                <input
                  type="checkbox"
                  checked={clear.includes(n)}
                  onChange={(e) =>
                    onClear(
                      e.target.checked
                        ? [...clear, n]
                        : clear.filter((c) => c !== n),
                    )
                  }
                />
                Remove the stored value
              </label>
            )}
          </div>
        );
      })}
    </div>
  );
}

// Inspector shows one resource, or a new one, beside the list: its facts,
// and for people who may edit it, the form.
export function Inspector({
  workspace,
  resource,
  types,
  folders,
  onSaved,
  onClose,
  noun = "Resource",
  extra,
}: {
  workspace: Workspace;
  resource: ConnectionResource | null;
  types: ResourceType[];
  folders: Folder[];
  onSaved: (r: ConnectionResource | null) => void;
  onClose: () => void;
  /** noun names the item in titles and buttons: Resource or Credential. */
  noun?: string;
  /** extra is shown under the facts, such as a Credential's connection. */
  extra?: ReactNode;
}) {
  const editable = resource ? resource.access === "edit" : true;
  const [name, setName] = useState(resource?.name ?? ""),
    [description, setDescription] = useState(resource?.description ?? ""),
    [kind, setKind] = useState(resource?.type ?? types[0]?.name ?? ""),
    [folder, setFolder] = useState(resource?.folderId ?? ""),
    [value, setValue] = useState<Record<string, unknown>>(
      resource?.value ?? {},
    ),
    [clear, setClear] = useState<string[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [test, setTest] = useState<TestResult | "testing" | null>(null),
    [removing, setRemoving] = useState(false);
  const type = types.find((t) => t.name === kind);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<ConnectionResource>(
        "/connection-resources" + (resource ? "/" + resource.id : ""),
        resource ? "PUT" : "POST",
        {
          workspaceId: workspace.id,
          name,
          description,
          type: kind,
          folderId: folder || null,
          value,
          clear,
          version: resource?.version ?? 0,
        },
      );
      setError("");
      setClear([]);
      onSaved(saved);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function runTest() {
    if (!resource) return;
    setTest("testing");
    try {
      setTest(
        await api<TestResult>(
          `/connection-resources/${resource.id}/test`,
          "POST",
        ),
      );
    } catch (e) {
      setTest({ ok: false, message: message(e), milliseconds: 0 });
    }
  }
  const references = Object.entries(value).filter(([, v]) => isReference(v));
  return (
    <Panel
      className="cn-inspector"
      title={resource ? resource.name : "New " + noun}
      meta={
        resource && (
          <span className="kind-tag">{type?.title ?? resource.type}</span>
        )
      }
    >
      {resource && (
        <Facts
          items={[
            ["Folder", resource.folder],
            ["Your access", accessLabel[resource.access]],
            ["Changed by", resource.updatedBy],
            ["Changed", <Ago key="at" at={resource.updatedAt} />],
            [
              "Secrets",
              resource.secrets.length
                ? resource.secrets.join(", ") + " stored"
                : "None stored",
            ],
          ]}
        />
      )}
      {resource && resource.access !== "read" && type?.testable && (
        <div className="cn-test" aria-live="polite">
          <button
            type="button"
            onClick={() => void runTest()}
            disabled={test === "testing"}
          >
            <Cable size={16} />
            {test === "testing" ? "Testing…" : "Test Connection"}
          </button>
          {test && test !== "testing" && (
            <Status tone={test.ok ? "good" : "bad"}>
              {test.ok
                ? `Connected in ${test.milliseconds} ms`
                : "Failed: " + test.message}
            </Status>
          )}
        </div>
      )}
      {extra}
      {!editable && resource && (
        <dl className="facts cn-values">
          {names(type?.schema).map((n) => (
            <div key={n}>
              <dt>{type?.schema.properties?.[n].title || n}</dt>
              <dd>
                {resource.secrets.includes(n) ? (
                  <span className="cn-stored">
                    <KeyRound size={14} aria-hidden="true" /> Stored
                  </span>
                ) : resource.value[n] === undefined ? (
                  "—"
                ) : (
                  <code>{String(resource.value[n])}</code>
                )}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {editable && (
        <form onSubmit={save} className="cn-form">
          <ErrorBox error={error} />
          <div className="cn-row">
            <Field label="Name">
              <input
                value={name}
                required
                maxLength={80}
                pattern="[A-Za-z0-9][A-Za-z0-9_.\-]*"
                title="Letters, digits, dots, dashes and underscores"
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="Type">
              <select
                value={kind}
                disabled={!!resource}
                onChange={(e) => {
                  setKind(e.target.value);
                  setValue({});
                }}
              >
                {types.map((t) => (
                  <option key={t.name} value={t.name}>
                    {t.title}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Field label="Description">
            <input
              value={description}
              maxLength={500}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
          <Field label="Folder">
            <select value={folder} onChange={(e) => setFolder(e.target.value)}>
              <option value="">No folder</option>
              {folders.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
            </select>
          </Field>
          {type && (
            <fieldset className="cn-typed">
              <legend>{type.title} fields</legend>
              {type.description && (
                <HelpTip doc="connections" className="muted small">
                  {type.description}
                </HelpTip>
              )}
              <Fields
                type={type}
                value={value}
                stored={resource?.secrets ?? []}
                clear={clear}
                onChange={setValue}
                onClear={setClear}
              />
            </fieldset>
          )}
          <p className="muted small">
            <HelpTip as="span" doc="connections">
              A text field can hold <code>$res:name</code> (another resource)
              or, for administrators, <code>$var:NAME</code> (Shared
              configuration).
            </HelpTip>
            {references.length > 0 &&
              ` References: ${references.map(([k]) => k).join(", ")}.`}
          </p>
          <div className="form-actions">
            {resource && (
              <button
                type="button"
                className="danger"
                onClick={() => setRemoving(true)}
              >
                <Trash2 size={16} />
                Delete
              </button>
            )}
            <button type="button" onClick={onClose}>
              {resource ? "Close" : "Cancel"}
            </button>
            <button className="primary" disabled={busy || !type}>
              {resource ? "Save " + noun : "Create " + noun}
            </button>
          </div>
        </form>
      )}
      {!editable && (
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
        </div>
      )}
      {removing && resource && (
        <Modal
          title={`Delete ${resource.name}?`}
          onClose={() => setRemoving(false)}
        >
          <p>
            Runs that name it will fail. It moves to the workspace's trash, with
            its secrets still encrypted, until the trash is emptied.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(false)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/connection-resources/${resource.id}`, "DELETE")
                  .then(() => {
                    setRemoving(false);
                    onSaved(null);
                  })
                  .catch((e) => {
                    setRemoving(false);
                    setError(message(e));
                  })
              }
            >
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

// TypeEditor creates or changes a workspace's own resource type, with the
// generated form previewed beside the fields.
function TypeEditor({
  workspace,
  type,
  onSaved,
  onClose,
}: {
  workspace: Workspace;
  type: ResourceType | null;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [name, setName] = useState(type?.name ?? ""),
    [title, setTitle] = useState(type?.title ?? ""),
    [description, setDescription] = useState(type?.description ?? ""),
    [schema, setSchema] = useState<InputSchema>(
      type?.schema ?? { type: "object", properties: {} },
    ),
    [error, setError] = useState("");
  const readOnly = type?.builtin || !canDevelop(workspace);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        "/resource-types" + (type ? "/" + type.id : ""),
        type ? "PUT" : "POST",
        {
          workspaceId: workspace.id,
          name,
          title,
          description,
          schema,
          version: type?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      className="cn-inspector cn-type-editor"
      title={type ? type.title : "New Resource Type"}
      meta={type?.builtin && <span className="kind-tag">Built in</span>}
    >
      <form onSubmit={save} className="cn-form">
        <ErrorBox error={error} />
        <div className="cn-row">
          <Field label="Name" hint="Lower case; resources refer to it.">
            <input
              value={name}
              required
              disabled={readOnly}
              pattern="[a-z][a-z0-9_]*"
              maxLength={64}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Title">
            <input
              value={title}
              disabled={readOnly}
              maxLength={80}
              onChange={(e) => setTitle(e.target.value)}
            />
          </Field>
        </div>
        <Field label="Description">
          <input
            value={description}
            disabled={readOnly}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {readOnly ? (
          <pre className="cn-schema">{JSON.stringify(schema, null, 2)}</pre>
        ) : (
          <SchemaEditor
            schema={schema}
            inferred={{ supported: false, main: false }}
            onChange={setSchema}
            context="resource"
          />
        )}
        <div className="form-actions">
          {type && !readOnly && (
            <button
              type="button"
              className="danger"
              onClick={() =>
                void api(`/resource-types/${type.id}`, "DELETE")
                  .then(onSaved)
                  .catch((e) => setError(message(e)))
              }
            >
              <Trash2 size={16} />
              Delete Type
            </button>
          )}
          <button type="button" onClick={onClose}>
            {readOnly ? "Close" : "Cancel"}
          </button>
          {!readOnly && (
            <button className="primary">
              {type ? "Save Type" : "Create Type"}
            </button>
          )}
        </div>
      </form>
    </Panel>
  );
}

export default function Connections({ workspace }: { workspace: Workspace }) {
  const [tab, setTab] = useState("resources"),
    [resources, setResources] = useState<ConnectionResource[] | null>(null),
    [types, setTypes] = useState<ResourceType[]>([]),
    [folders, setFolders] = useState<Folder[]>([]),
    [selected, setSelected] = useState<string | null | undefined>(undefined),
    [selectedType, setSelectedType] = useState<string | null | undefined>(
      undefined,
    ),
    [filter, setFilter] = useState(""),
    [typeFilter, setTypeFilter] = useState(""),
    [error, setError] = useState("");
  const develop = canDevelop(workspace);
  const [credential, setCredential] = useState<string | null | undefined>(
    undefined,
  );
  // Credentials have their own tab.
  const isCredential = (n: string) =>
    types.find((t) => t.name === n)?.credential ?? false;
  const resourceTypes = types.filter((t) => !t.credential);
  const plain = (resources ?? []).filter((r) => !isCredential(r.type));
  async function load() {
    try {
      const q = "?workspaceId=" + workspace.id;
      const [r, t, f] = await Promise.all([
        api<ConnectionResource[]>("/connection-resources" + q),
        api<ResourceType[]>("/resource-types" + q),
        api<Folder[]>(`/workspaces/${workspace.id}/folders`).catch(() => []),
      ]);
      setResources(r);
      setTypes(t);
      setFolders(f);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setSelected(undefined);
    setSelectedType(undefined);
    setCredential(undefined);
    void load();
  }, [workspace.id]);
  const typeTitle = (n: string) => types.find((t) => t.name === n)?.title ?? n;
  const shown = useMemo(
    () =>
      plain.filter(
        (r) =>
          (!typeFilter || r.type === typeFilter) &&
          (!filter ||
            (r.name + " " + r.description)
              .toLowerCase()
              .includes(filter.toLowerCase())),
      ),
    [plain, filter, typeFilter],
  );
  const current =
    selected === null
      ? null
      : ((resources ?? []).find((r) => r.id === selected) ?? undefined);
  const currentType =
    selectedType === null
      ? null
      : types.find((t) => t.id === selectedType || t.name === selectedType);
  const used = (n: string) =>
    (resources ?? []).filter((r) => r.type === n).length;
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Connections"
        description="Databases, buckets, APIs and credentials that Actions, Flows and apps use by name, with their secrets kept on Core."
        action={
          develop && (
            <button
              onClick={() =>
                tab === "resources"
                  ? setSelected(null)
                  : tab === "credentials"
                    ? setCredential(null)
                    : setSelectedType(null)
              }
            >
              <Plus size={18} />
              {tab === "resources"
                ? "New Resource"
                : tab === "credentials"
                  ? "New Credential"
                  : "New Type"}
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      <Tabs
        label="Connections"
        tabs={[
          {
            id: "resources",
            label: "Resources",
            badge: resources ? plain.length : undefined,
          },
          { id: "credentials", label: "Credentials" },
          { id: "types", label: "Types", badge: types.length || undefined },
        ]}
        active={tab}
        onChange={(next) => {
          setTab(next);
          // Others may have changed resources or types meanwhile.
          void load();
        }}
      >
        {tab === "credentials" && (
          <CredentialsTab
            workspace={workspace}
            types={types}
            folders={folders}
            develop={develop}
            selected={credential}
            onSelect={setCredential}
          />
        )}
        {tab === "resources" && (
          <div
            className={
              "cn-layout" + (selected !== undefined ? " with-inspector" : "")
            }
          >
            <Panel title="Resources" flush>
              <div className="cn-filters">
                <label className="cn-search">
                  <Search size={16} aria-hidden="true" />
                  <input
                    type="search"
                    aria-label="Search resources"
                    placeholder="Search names and descriptions"
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                  />
                </label>
                <select
                  aria-label="Type"
                  value={typeFilter}
                  onChange={(e) => setTypeFilter(e.target.value)}
                >
                  <option value="">Every type</option>
                  {resourceTypes
                    .filter((t) => used(t.name) > 0)
                    .map((t) => (
                      <option key={t.name} value={t.name}>
                        {t.title}
                      </option>
                    ))}
                </select>
              </div>
              {resources && plain.length === 0 ? (
                <Empty
                  title="No Resources Yet"
                  action={
                    develop ? (
                      <button type="button" onClick={() => setSelected(null)}>
                        New Resource
                      </button>
                    ) : undefined
                  }
                >
                  {develop ? (
                    <HelpTip as="span" doc="connections">
                      Add a database, bucket or API once, then use it by name in
                      Actions, Flows and apps.
                    </HelpTip>
                  ) : (
                    "Developers and workspace admins add resources here."
                  )}
                </Empty>
              ) : resources && shown.length === 0 ? (
                <p className="muted cn-none">No resources match.</p>
              ) : (
                <TableWrap className="flush">
                  <table aria-label="Resources">
                    <thead>
                      <tr>
                        <th>Name</th>
                        <th>Type</th>
                        <th>Folder</th>
                        <th>Secrets</th>
                        <th>Changed</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((r) => (
                        <tr
                          key={r.id}
                          aria-selected={r.id === selected}
                          className={r.id === selected ? "selected" : ""}
                        >
                          <th scope="row">
                            <button
                              className="text-button row-link"
                              onClick={() => setSelected(r.id)}
                            >
                              {r.name}
                            </button>
                            {r.description && (
                              <small className="muted">{r.description}</small>
                            )}
                          </th>
                          <td>
                            <span className="kind-tag">
                              {typeTitle(r.type)}
                            </span>
                          </td>
                          <td>{r.folder || "—"}</td>
                          <td>
                            {r.secrets.length ? (
                              <span className="cn-stored">
                                <KeyRound size={14} aria-hidden="true" />
                                {r.secrets.length} stored
                              </span>
                            ) : (
                              "None"
                            )}
                          </td>
                          <td>
                            <Ago at={r.updatedAt} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </Panel>
            {selected !== undefined && current !== undefined && (
              <Inspector
                key={selected ?? "new"}
                workspace={workspace}
                resource={current}
                types={resourceTypes}
                folders={folders}
                onClose={() => setSelected(undefined)}
                onSaved={(r) => {
                  setSelected(r ? r.id : undefined);
                  void load();
                }}
              />
            )}
          </div>
        )}
        {tab === "types" && (
          <div
            className={
              "cn-layout" +
              (selectedType !== undefined ? " with-inspector wide" : "")
            }
          >
            <Panel title="Resource Types" flush>
              <TableWrap className="flush">
                <table aria-label="Resource types">
                  <thead>
                    <tr>
                      <th>Type</th>
                      <th>Fields</th>
                      <th>Resources</th>
                      <th>Source</th>
                    </tr>
                  </thead>
                  <tbody>
                    {types.map((t) => (
                      <tr
                        key={t.name}
                        className={
                          (t.id || t.name) === selectedType ? "selected" : ""
                        }
                      >
                        <th scope="row">
                          <button
                            className="text-button row-link"
                            onClick={() => setSelectedType(t.id || t.name)}
                          >
                            {t.title}
                          </button>
                          <small className="muted">
                            <code>{t.name}</code>
                          </small>
                        </th>
                        <td>
                          {names(t.schema).length} ·{" "}
                          {secretFields(t.schema).length} secret
                        </td>
                        <td>{used(t.name)}</td>
                        <td>{t.builtin ? "Built in" : "This workspace"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </Panel>
            {selectedType !== undefined && currentType !== undefined && (
              <TypeEditor
                key={selectedType ?? "new"}
                workspace={workspace}
                type={currentType}
                onClose={() => setSelectedType(undefined)}
                onSaved={() => {
                  setSelectedType(undefined);
                  void load();
                }}
              />
            )}
          </div>
        )}
      </Tabs>
    </>
  );
}
