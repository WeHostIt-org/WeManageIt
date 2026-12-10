// Data sources (#observe/datasources): the built-in WeManageIt sources and
// external ones with their health; administrators add them by kind, set
// credentials (sealed, never shown again), private-network and agent
// access, a plugin connection, and who may query them.
import { useState } from "react";
import { Plus, Telescope } from "lucide-react";
import { api, message, type Environment, type User } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Tone,
} from "../../../components/workspace";
import {
  loadSources,
  openExplore,
  type Datasource,
  type DatasourceKind,
  type Health,
} from "./api";
import { LiveForm, Note, useLiveForm, useLoad } from "./common";
import { newTarget } from "./QueryEditors";
import { currentEdition, serves } from "../../../lib/edition";
import { HelpTip } from "../../../components/HelpTip";

export function healthStatus(
  h: Health | undefined,
  builtin?: boolean,
): [Tone, string] {
  if (builtin) return ["good", "Built in"];
  if (!h || h.ok === null || h.ok === undefined)
    return ["unknown", "Not tested yet"];
  if (h.ok) return ["good", "Working"];
  return ["bad", h.failures > 1 ? `Failing (${h.failures} checks)` : "Failing"];
}

export default function DataSources({
  user,
  environments,
}: {
  user: User;
  environments: Environment[];
}) {
  const admin = user.role === "admin";
  // Health changes as the checks run; edits and tests come from anyone.
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources"],
  });
  const kinds = useLoad(
    () => api<DatasourceKind[]>("/observe/datasource-kinds"),
    [],
    { keys: ["api:/plugins"] },
  );
  const [editing, setEditing] = useState<Datasource | "new" | null>(null);
  const [error, setError] = useState("");
  const [tested, setTested] = useState<Record<string, string>>({});
  const test = (d: Datasource) => {
    setTested((t) => ({ ...t, [d.uid]: "Testing…" }));
    api<Health>(`/observe/datasources/${d.uid}/test`, "POST")
      .then((h) => {
        setTested((t) => ({
          ...t,
          [d.uid]: h.ok ? "Test passed" : `Test failed: ${h.error}`,
        }));
        void sources.reload();
      })
      .catch((e) =>
        setTested((t) => ({ ...t, [d.uid]: `Test failed: ${message(e)}` })),
      );
  };
  const remove = async (d: Datasource) => {
    if (
      !(await confirmAction({
        title: `Delete Data Source “${d.name}”?`,
        body: "Panels and rules that use it stop working.",
        confirmLabel: "Delete Data Source",
        danger: true,
      }))
    )
      return;
    api(`/observe/datasources/${d.uid}`, "DELETE")
      .then(() => sources.reload())
      .catch((e) => setError(message(e)));
  };
  const kindName = (id: string) =>
    kinds.data?.find((k) => k.id === id)?.name ?? id;
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Data Sources" }]}
        title="Data Sources"
        actions={
          admin && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing("new")}
            >
              <Plus size={16} aria-hidden="true" /> Add a Data Source
            </button>
          )
        }
      />
      <ErrorBox error={error || sources.error} />
      {sources.data && sources.data.length === 0 && (
        <Empty
          title="No Data Sources You May Query"
          action={
            admin ? (
              <button type="button" onClick={() => setEditing("new")}>
                Add a Data Source
              </button>
            ) : undefined
          }
        >
          An administrator can grant your groups access.
        </Empty>
      )}
      {sources.data && sources.data.length > 0 && (
        <Panel title="Sources" meta={String(sources.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Data sources"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Kind</th>
                  <th scope="col">Health</th>
                  <th scope="col">Default</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {sources.data.map((d) => {
                  const [tone, word] = healthStatus(d.health, d.builtin);
                  return (
                    <tr key={d.uid}>
                      <th scope="row">
                        {d.name}
                        <span className="ox-detail">
                          {d.uid}
                          {d.provisionedFrom
                            ? ` · provisioned from ${d.provisionedFrom}`
                            : ""}
                          {d.url ? ` · ${d.url}` : ""}
                        </span>
                      </th>
                      <td>
                        {d.builtin
                          ? currentEdition().product
                          : kindName(d.kind)}
                      </td>
                      <td>
                        <Status tone={tone}>{word}</Status>
                        {d.health?.error && (
                          <span className="ox-detail">{d.health.error}</span>
                        )}
                        {d.health?.at && (
                          <span className="ox-detail">
                            <Ago at={d.health.at} prefix="Checked " />
                          </span>
                        )}
                        {tested[d.uid] && (
                          <span className="ox-detail" role="status">
                            {tested[d.uid]}
                          </span>
                        )}
                      </td>
                      <td>
                        {d.isDefault ? (
                          <Status tone="neutral">Default</Status>
                        ) : (
                          ""
                        )}
                      </td>
                      <td>
                        <div className="button-row">
                          <button
                            type="button"
                            onClick={() =>
                              openExplore({
                                ds: d.uid,
                                queries: [newTarget(d)],
                              })
                            }
                          >
                            <Telescope size={16} aria-hidden="true" /> Explore
                          </button>
                          {!d.builtin && admin && (
                            <button type="button" onClick={() => test(d)}>
                              Test
                            </button>
                          )}
                          {!d.builtin && admin && d.canEdit && (
                            <>
                              <button
                                type="button"
                                onClick={() => setEditing(d)}
                              >
                                Edit
                              </button>
                              <button type="button" onClick={() => remove(d)}>
                                Delete
                              </button>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && kinds.data && (
        <SourceForm
          source={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : sources.data?.find((d) => d.uid === editing.uid)
          }
          kinds={kinds.data.filter((k) => !k.builtin)}
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void sources.reload();
          }}
        />
      )}
    </div>
  );
}

type Group = { id: string; name: string };
type ListedUser = { id: string; username: string; displayName?: string };

function SourceForm({
  source,
  latest,
  kinds,
  environments,
  onClose,
  onSaved,
}: {
  source: Datasource | null;
  latest: Datasource | null | undefined;
  kinds: DatasourceKind[];
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [kindId, setKindId] = useState(source?.kind ?? "");
  const kind = kinds.find((k) => k.id === kindId);
  const [tab, setTab] = useState("connection");
  const [name, setName] = useState(source?.name ?? "");
  const [url, setUrl] = useState(source?.url ?? "");
  const [settings, setSettings] = useState<Record<string, unknown>>(
    source?.settings ?? {},
  );
  // Secrets: undefined keeps, "" … a new value, null removes.
  const [secrets, setSecrets] = useState<
    Record<string, string | null | undefined>
  >({});
  const [allowPrivate, setAllowPrivate] = useState(
    source?.allowPrivate ?? false,
  );
  const [viaAgent, setViaAgent] = useState(source?.viaAgent ?? "");
  const [isDefault, setDefault] = useState(source?.isDefault ?? false);
  const [pluginId, setPluginId] = useState(source?.pluginId ?? "");
  const [pluginConnection, setPluginConnection] = useState(
    source?.pluginConnection ?? "",
  );
  const [groups, setGroups] = useState<string[]>(source?.groups ?? []);
  const [users, setUsers] = useState<string[]>(source?.users ?? []);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const live = useLiveForm(latest, {
    values: {
      name,
      url,
      settings,
      secrets,
      allowPrivate,
      viaAgent,
      isDefault,
      pluginId,
      pluginConnection,
      groups,
      users,
    },
    init: (d: Datasource) => ({
      name: d.name,
      url: d.url ?? "",
      settings: d.settings ?? {},
      secrets: {} as Record<string, string | null | undefined>,
      allowPrivate: d.allowPrivate ?? false,
      viaAgent: d.viaAgent ?? "",
      isDefault: d.isDefault ?? false,
      pluginId: d.pluginId ?? "",
      pluginConnection: d.pluginConnection ?? "",
      groups: d.groups ?? [],
      users: d.users ?? [],
    }),
    apply: (v) => {
      setName(v.name);
      setUrl(v.url);
      setSettings(v.settings);
      setSecrets(v.secrets);
      setAllowPrivate(v.allowPrivate);
      setViaAgent(v.viaAgent);
      setDefault(v.isDefault);
      setPluginId(v.pluginId);
      setPluginConnection(v.pluginConnection);
      setGroups(v.groups);
      setUsers(v.users);
    },
    version: (d) => d.version,
  });
  const allGroups = useLoad(() =>
    api<Group[]>("/iam/groups").catch(() => [] as Group[]),
  );
  const allUsers = useLoad(() =>
    api<ListedUser[]>("/users").catch(() => [] as ListedUser[]),
  );
  // Plugin connections only where the edition runs plugins.
  const withPlugins = serves(currentEdition(), "plugins");
  const plugins = useLoad(
    () =>
      withPlugins
        ? api<{ id: string; manifest: { name: string } }[]>("/plugins").catch(
            () => [],
          )
        : Promise.resolve([]),
    [],
  );
  const [connections, setConnections] = useState<
    { name: string }[] | string | null
  >(null);
  const loadConnections = (id: string) => {
    setConnections(null);
    if (!id) return;
    api<{ name: string }[]>(`/plugins/${encodeURIComponent(id)}/connections`)
      .then(setConnections)
      .catch((e) => setConnections(message(e)));
  };
  const save = () => {
    if (!kind) return;
    setBusy(true);
    setError("");
    const secretBody: Record<string, string | null> = {};
    for (const f of kind.secretFields ?? []) {
      const v = secrets[f];
      if (v === null) secretBody[f] = null;
      else if (v) secretBody[f] = v;
      else secretBody[f] = "";
    }
    const body = {
      name,
      kind: kind.id,
      url,
      settings,
      secrets: secretBody,
      allowPrivate,
      viaAgent,
      isDefault,
      workspaceId: source?.workspaceId ?? "",
      pluginId,
      pluginConnection,
      groups,
      users,
    };
    (source
      ? api(`/observe/datasources/${source.uid}`, "PUT", {
          ...body,
          version: live.base?.version ?? source.version,
        })
      : api("/observe/datasources", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  if (!kind)
    return (
      <Modal title="Add a Data Source" onClose={onClose} wide>
        <ul className="ox-kinds">
          {kinds.map((k) => (
            <li key={k.id}>
              <button type="button" onClick={() => setKindId(k.id)}>
                <strong>{k.name}</strong>
                <span>{k.description}</span>
                <small>
                  {Object.entries(k.capabilities ?? {})
                    .filter(([, v]) => v)
                    .map(([c]) => c)
                    .join(", ")}
                </small>
              </button>
            </li>
          ))}
        </ul>
      </Modal>
    );
  return (
    <Modal
      title={source ? `Edit ${source.name}` : `Add ${kind.name}`}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <Tabs
          label="Data source settings"
          active={tab}
          onChange={setTab}
          tabs={[
            { id: "connection", label: "Connection" },
            {
              id: "access",
              label: "Access",
              badge: groups.length + users.length || undefined,
            },
          ]}
        >
          {tab === "connection" && (
            <>
              <Note help>
                Changing credentials, private network access, the agent or a
                plugin connection asks you to confirm your sign-in.
              </Note>
              <div className="ox-grid">
                <Field label="Name">
                  <input
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    required
                    maxLength={120}
                  />
                </Field>
                {(kind.urlRequired ||
                  url ||
                  // File sources read an address unless a share is chosen.
                  ((kind.settingFields ?? []).some(
                    (f) => f.name === "location",
                  ) &&
                    settings.location !== "share")) && (
                  <Field label="Address (URL)">
                    <input
                      type="url"
                      value={url}
                      onChange={(e) => setUrl(e.target.value)}
                      required={kind.urlRequired}
                      placeholder="https://prometheus.example.com"
                    />
                  </Field>
                )}
                {(kind.settingFields ?? []).map((f) => (
                  <SettingInput
                    key={f.name}
                    field={f}
                    value={settings[f.name]}
                    onChange={(v) => setSettings({ ...settings, [f.name]: v })}
                  />
                ))}
              </div>
              {(kind.secretFields ?? []).length > 0 && (
                <fieldset className="ox-secrets">
                  <legend>Credentials</legend>
                  <p className="muted ox-small">
                    Credentials are sealed when saved and never shown again.
                  </p>
                  {(kind.secretFields ?? []).map((f) => {
                    const stored = !!source?.secrets?.[f];
                    const v = secrets[f];
                    return (
                      <div className="ox-secret" key={f}>
                        {stored && v === undefined ? (
                          <>
                            <span className="ox-secret-name">{f}</span>
                            <Status tone="good">Stored</Status>
                            <button
                              type="button"
                              onClick={() =>
                                setSecrets({ ...secrets, [f]: "" })
                              }
                            >
                              Replace
                            </button>
                            <button
                              type="button"
                              onClick={() =>
                                setSecrets({ ...secrets, [f]: null })
                              }
                            >
                              Remove
                            </button>
                          </>
                        ) : v === null ? (
                          <>
                            <span className="ox-secret-name">{f}</span>
                            <Status tone="warn">
                              Will be removed when saved
                            </Status>
                            <button
                              type="button"
                              onClick={() =>
                                setSecrets({ ...secrets, [f]: undefined })
                              }
                            >
                              Keep It
                            </button>
                          </>
                        ) : (
                          <Field label={f}>
                            <input
                              type="password"
                              autoComplete="new-password"
                              value={v ?? ""}
                              onChange={(e) =>
                                setSecrets({ ...secrets, [f]: e.target.value })
                              }
                            />
                          </Field>
                        )}
                      </div>
                    );
                  })}
                </fieldset>
              )}
              <label className="check">
                <input
                  type="checkbox"
                  checked={allowPrivate}
                  onChange={(e) => setAllowPrivate(e.target.checked)}
                />
                Allow private network addresses
              </label>
              <p className="muted ox-small">
                Loopback, link-local and private addresses are refused by
                default so a data source cannot reach internal services. Allow
                them only for a source on your own network.
              </p>
              <Field
                label="Connect through"
                hint="The agent on that Server makes the requests. It must run with -plugin-relay."
                keepHint
              >
                <select
                  value={viaAgent}
                  onChange={(e) => setViaAgent(e.target.value)}
                >
                  <option value="">{currentEdition().product} directly</option>
                  {environments
                    .filter((e) => e.kind !== "kubernetes")
                    .map((e) => (
                      <option key={e.id} value={e.id}>
                        The agent on {e.name}
                      </option>
                    ))}
                </select>
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={isDefault}
                  onChange={(e) => setDefault(e.target.checked)}
                />
                Default data source for Explore and new panels
              </label>
              {kind.pluginCredentials && withPlugins && (
                <fieldset className="ox-secrets">
                  <legend>Use a plugin connection</legend>
                  <HelpTip doc="observe" className="muted ox-small">
                    Instead of entering credentials, reuse a connection an
                    installed plugin already holds. Every use is audited.
                  </HelpTip>
                  <div className="ox-grid">
                    <Field label="Plugin">
                      <select
                        value={pluginId}
                        onChange={(e) => {
                          setPluginId(e.target.value);
                          setPluginConnection("");
                          loadConnections(e.target.value);
                        }}
                      >
                        <option value="">None</option>
                        {(plugins.data ?? []).map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.manifest?.name ?? p.id}
                          </option>
                        ))}
                      </select>
                    </Field>
                    {pluginId && (
                      <Field label="Connection">
                        {Array.isArray(connections) ? (
                          <select
                            value={pluginConnection}
                            onChange={(e) =>
                              setPluginConnection(e.target.value)
                            }
                          >
                            <option value="">The plugin's connection</option>
                            {connections.map((c) => (
                              <option key={c.name}>{c.name}</option>
                            ))}
                          </select>
                        ) : (
                          <input
                            value={pluginConnection}
                            onChange={(e) =>
                              setPluginConnection(e.target.value)
                            }
                            placeholder="Connection name"
                          />
                        )}
                      </Field>
                    )}
                  </div>
                  {typeof connections === "string" && (
                    <p className="ox-field-error" role="alert">
                      {connections}
                    </p>
                  )}
                </fieldset>
              )}
            </>
          )}
          {tab === "access" && (
            <>
              <p className="muted">
                Administrators can always query. With no groups or people
                chosen, only administrators can.
              </p>
              <fieldset className="ox-checks">
                <legend>Groups</legend>
                {allGroups.data?.length === 0 && (
                  <p className="muted">No groups are available to you.</p>
                )}
                {(allGroups.data ?? []).map((g) => (
                  <label className="check" key={g.id}>
                    <input
                      type="checkbox"
                      checked={groups.includes(g.id)}
                      onChange={(e) =>
                        setGroups(
                          e.target.checked
                            ? [...groups, g.id]
                            : groups.filter((x) => x !== g.id),
                        )
                      }
                    />
                    {g.name}
                  </label>
                ))}
              </fieldset>
              <fieldset className="ox-checks">
                <legend>People</legend>
                {(allUsers.data ?? []).map((u) => (
                  <label className="check" key={u.id}>
                    <input
                      type="checkbox"
                      checked={users.includes(u.id)}
                      onChange={(e) =>
                        setUsers(
                          e.target.checked
                            ? [...users, u.id]
                            : users.filter((x) => x !== u.id),
                        )
                      }
                    />
                    {u.displayName || u.username}
                  </label>
                ))}
              </fieldset>
            </>
          )}
        </Tabs>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : source ? "Save" : "Add the Data Source"}
          </button>
          {!source && (
            <button type="button" onClick={() => setKindId("")}>
              Choose Another Kind
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingInput({
  field,
  value,
  onChange,
}: {
  field: {
    name: string;
    label: string;
    type: string;
    options?: string[];
    help?: string;
  };
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  if (field.type === "boolean")
    return (
      <label className="check">
        <input
          type="checkbox"
          checked={!!value}
          onChange={(e) => onChange(e.target.checked)}
        />
        {field.label}
        {field.help && (
          <HelpTip as="small" doc="observe" className="muted">
            {" "}
            {field.help}
          </HelpTip>
        )}
      </label>
    );
  return (
    <Field helpDoc="observe" label={field.label} hint={field.help}>
      {field.type === "select" ? (
        <select
          value={String(value ?? "")}
          onChange={(e) => onChange(e.target.value)}
        >
          <option value="">Default</option>
          {(field.options ?? []).map((o) => (
            <option key={o}>{o}</option>
          ))}
        </select>
      ) : field.type === "number" ? (
        <input
          type="number"
          value={value === undefined || value === null ? "" : String(value)}
          onChange={(e) =>
            onChange(e.target.value === "" ? undefined : Number(e.target.value))
          }
        />
      ) : (
        <input
          value={String(value ?? "")}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  );
}
