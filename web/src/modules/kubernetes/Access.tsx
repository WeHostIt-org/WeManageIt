import { LoadingPlaceholder } from "../../components/Skeleton";
// Cluster access: who holds which role in which namespaces, the cluster's
// access settings, and the RBAC bindings that mirror them in the cluster.
import { useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

export type Verb =
  "read" | "logs" | "exec" | "operate" | "deploy" | "secrets" | "manage";
export type ClusterRole = "helpdesk" | "operator" | "user" | "admin";
export type ClusterSettings = {
  restricted: boolean;
  defaultNamespaceAdminOnly: boolean;
  showSecrets: boolean;
  bindings: boolean;
  version: number;
  updatedAt?: string;
  [key: string]: unknown;
};
export type Me = {
  role: ClusterRole | "";
  admin: boolean;
  grants: { role: ClusterRole; namespaces: string[]; source: string }[];
  namespaces: Record<string, Verb[]>;
  cluster: Verb[];
};
type Entry = {
  id: string;
  principal: string;
  name: string;
  role: ClusterRole;
  namespaces: string[];
  createdBy: string;
  createdAt: string;
  expiresAt: string | null;
};
export type AccessView = {
  me: Me;
  settings: ClusterSettings;
  entries: Entry[];
  roles: { name: ClusterRole; verbs: Verb[] }[];
};

export type CodeOnly = {
  enabled: boolean;
  namespaces: string[];
  admins: boolean;
  editor: boolean;
  templates: boolean;
  urls: boolean;
};

// gitOnly mirrors the server: whether a namespace deploys from Git only
// for this way of deploying (form, editor, url or helm from a repository).
export const gitOnly = (
  settings: ClusterSettings | undefined,
  me: Me | null | undefined,
  via: "form" | "editor" | "url" | "helm",
  ns: string,
) => {
  const c = settings?.codeOnly as CodeOnly | undefined;
  if (!c?.enabled) return false;
  if (me?.cluster.includes("manage") && !c.admins) return false;
  if (c.namespaces?.length && !c.namespaces.includes(ns)) return false;
  if (via === "editor" && c.editor) return false;
  if (via === "url" && c.urls) return false;
  return true;
};
export const gitOnlyReason =
  "This namespace deploys from Git only: use a GitOps deployment, or a Helm release from a Git repository";

// can answers whether the person may do verb in a namespace ("" for the
// whole cluster), from their access summary.
export const can = (me: Me | null | undefined, verb: Verb, ns = "") =>
  !!me &&
  (ns ? (me.namespaces[ns] ?? []).includes(verb) : me.cluster.includes(verb));

export const roleWords: Record<ClusterRole, { label: string; does: string }> = {
  helpdesk: {
    label: "Helpdesk",
    does: "Reads everything in its namespaces, with logs. Changes nothing.",
  },
  operator: {
    label: "Operator",
    does: "Helpdesk, plus commands in containers and day-2 operations: restart and scale.",
  },
  user: {
    label: "User",
    does: "Operator, plus deploying and changing applications, configuration, Services, claims and Ingresses.",
  },
  admin: {
    label: "Cluster administrator",
    does: "Everything in the cluster: namespaces, quotas, access, settings and Secret values.",
  },
};

const settingRows: [keyof ClusterSettings, string, string][] = [
  [
    "restricted",
    "Restricted cluster",
    "Only cluster administrators, access entries and Server permissions reach the cluster.",
  ],
  [
    "defaultNamespaceAdminOnly",
    "Keep the default namespace to administrators",
    "Nobody below cluster administrator can see or use the default namespace.",
  ],
  [
    "showSecrets",
    "Let users and operators read Secret values",
    "Off: only cluster administrators see values; everyone else sees key names.",
  ],
  [
    "bindings",
    "Keep role bindings in the cluster in step",
    "Applies the wemanageit ClusterRoles and bindings whenever access changes, so the cluster limits requests made for people too.",
  ],
];

export function AccessTab({
  cluster,
  namespaces,
  direct,
  onChanged,
}: {
  cluster: string;
  namespaces: string[];
  direct: boolean;
  onChanged: () => void;
}) {
  const [view, setView] = useState<AccessView | null>(null),
    [error, setError] = useState(""),
    [adding, setAdding] = useState(false),
    [notice, setNotice] = useState("");
  const base = `/environments/${cluster}/kubernetes`;
  const load = () =>
    api<AccessView>(`${base}/access`)
      .then((v) => {
        setView(v);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [cluster]);
  if (error)
    return (
      <p className="inline-error" role="alert">
        {error}
      </p>
    );
  if (!view) return <LoadingPlaceholder label="Reading access…" inset />;
  const admin = can(view.me, "manage");
  const changed = (problem?: string) => {
    setNotice(problem ?? "");
    void load();
    onChanged();
  };
  return (
    <>
      <Panel title="Your Access">
        <Facts
          items={[
            [
              "Role",
              view.me.admin
                ? "Cluster administrator (instance administrator)"
                : view.me.role
                  ? roleWords[view.me.role].label + " across the cluster"
                  : "By namespace",
            ],
            [
              "From",
              view.me.admin
                ? "Your instance role"
                : view.me.grants
                    .map(
                      (g) =>
                        `${roleWords[g.role].label} ${
                          g.namespaces.length
                            ? "in " + g.namespaces.join(", ")
                            : "everywhere"
                        } (${g.source})`,
                    )
                    .join("; "),
            ],
            [
              "What you can do",
              view.me.cluster.length &&
              Object.values(view.me.namespaces).every(
                (v) => v.join() === view.me.cluster.join(),
              )
                ? `${view.me.cluster.join(", ")} in every namespace`
                : Object.entries(view.me.namespaces)
                    .filter(([, v]) => v.length)
                    .map(([ns, v]) => `${ns}: ${v.join(", ")}`)
                    .join(" · ") || "Nothing",
            ],
          ]}
        />
      </Panel>
      {notice && (
        <p className="inline-error" role="alert">
          {notice}
        </p>
      )}
      {admin && (
        <>
          <SettingsPanel
            base={base}
            settings={view.settings}
            direct={direct}
            onSaved={changed}
          />
          <Panel
            title="Access Entries"
            flush
            meta={`${view.entries.length}`}
            action={
              <button type="button" onClick={() => setAdding(true)}>
                <Plus size={17} aria-hidden="true" />
                Give Access
              </button>
            }
          >
            {view.entries.length === 0 ? (
              <p className="panel-note">
                No entries.{" "}
                {view.settings.restricted
                  ? "Only administrators and people with Server permissions reach this cluster."
                  : "People reach this cluster through their instance role."}
              </p>
            ) : (
              <div
                className="table-scroll"
                tabIndex={0}
                aria-label="Access entries"
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Person or Group</th>
                      <th scope="col">Role</th>
                      <th scope="col">Namespaces</th>
                      <th scope="col">Expires</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.entries.map((e) => (
                      <tr key={e.id}>
                        <th scope="row">
                          {e.name}
                          <small className="row-detail">
                            {e.principal.startsWith("group:")
                              ? "Group"
                              : "Person"}{" "}
                            · added by {e.createdBy || "unknown"}
                          </small>
                        </th>
                        <td>{roleWords[e.role].label}</td>
                        <td>
                          {e.namespaces.length
                            ? e.namespaces.join(", ")
                            : "Whole cluster"}
                        </td>
                        <td>
                          {e.expiresAt ? <Ago at={e.expiresAt} /> : "Never"}
                        </td>
                        <td>
                          <RowMenu
                            label={e.name}
                            actions={[
                              {
                                label: "Remove Access",
                                danger: true,
                                onSelect: () =>
                                  api<{ problem?: string }>(
                                    `${base}/access/${e.id}`,
                                    "DELETE",
                                  )
                                    .then((r) => changed(r.problem))
                                    .catch((err) => setNotice(message(err))),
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
          <Bindings base={base} direct={direct} />
        </>
      )}
      <Panel title="Roles" flush>
        <ul className="kube-roles">
          {view.roles.map((r) => (
            <li key={r.name}>
              <strong>{roleWords[r.name].label}</strong>
              <span>{roleWords[r.name].does}</span>
            </li>
          ))}
        </ul>
      </Panel>
      {adding && (
        <AddEntry
          base={base}
          namespaces={namespaces}
          onClose={() => setAdding(false)}
          onAdded={(problem) => {
            setAdding(false);
            changed(problem);
          }}
        />
      )}
    </>
  );
}

function SettingsPanel({
  base,
  settings,
  direct,
  onSaved,
}: {
  base: string;
  settings: ClusterSettings;
  direct: boolean;
  onSaved: (problem?: string) => void;
}) {
  const [form, setForm] = useState(settings),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => setForm(settings), [settings.version]);
  const dirty = settingRows.some(([k]) => form[k] !== settings[k]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(
        `${base}/settings`,
        "PUT",
        form,
      );
      setError("");
      onSaved(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Access Settings"
      meta={
        settings.updatedAt ? (
          <Ago at={settings.updatedAt} prefix="changed " />
        ) : undefined
      }
    >
      <SettingScope
        scope="instance"
        detail="for this cluster"
        changed={dirty}
      />
      <form onSubmit={save}>
        <fieldset className="kube-switches">
          <legend className="sr-only">Access settings</legend>
          {settingRows.map(([key, label, hint]) => (
            <label className="check" key={key}>
              <input
                type="checkbox"
                checked={!!form[key]}
                disabled={key === "bindings" && !direct}
                onChange={(e) => setForm({ ...form, [key]: e.target.checked })}
              />
              <span>
                {label}
                <HelpTip
                  as="small"
                  doc="kubernetes"
                  keep={key === "bindings" && !direct}
                >
                  {key === "bindings" && !direct
                    ? "Clusters connected through an agent are read-only."
                    : hint}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" disabled={busy || !dirty}>
            Save Settings
          </button>
        </div>
      </form>
    </Panel>
  );
}

function Bindings({ base, direct }: { base: string; direct: boolean }) {
  type Plan = {
    clusterRoles: { metadata: { name: string } }[];
    bindings: {
      kind: string;
      metadata: { name: string; namespace?: string };
      subjects: { name: string }[];
    }[];
    stale: string[];
  };
  const [plan, setPlan] = useState<Plan | null>(null),
    [error, setError] = useState(""),
    [result, setResult] = useState(""),
    [busy, setBusy] = useState(false);
  const preview = () =>
    api<Plan>(`${base}/access/bindings`)
      .then((p) => {
        setPlan(p);
        setError("");
      })
      .catch((e) => setError(message(e)));
  return (
    <Panel
      title="Cluster Role Bindings"
      action={
        <button type="button" onClick={() => void preview()}>
          {plan ? "Preview Again" : "Preview"}
        </button>
      }
    >
      <HelpTip doc="kubernetes" className="panel-text">
        Requests made for a person impersonate{" "}
        <code>wemanageit:&lt;username&gt;</code>, so the cluster enforces the
        same roles and namespaces.
      </HelpTip>
      <ErrorBox error={error} />
      {plan && (
        <>
          <div className="table-scroll" tabIndex={0} aria-label="Bindings">
            <table>
              <thead>
                <tr>
                  <th scope="col">Binding</th>
                  <th scope="col">Where</th>
                  <th scope="col">Group</th>
                </tr>
              </thead>
              <tbody>
                {plan.bindings.map((b) => (
                  <tr key={b.kind + b.metadata.namespace + b.metadata.name}>
                    <th scope="row" className="mono-cell">
                      {b.metadata.name}
                      <small className="row-detail">{b.kind}</small>
                    </th>
                    <td>{b.metadata.namespace || "Whole cluster"}</td>
                    <td className="mono-cell">{b.subjects[0]?.name}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="panel-note">
            {plan.clusterRoles.length} ClusterRoles, {plan.bindings.length}{" "}
            bindings.{" "}
            {plan.stale.length
              ? `Applying removes ${plan.stale.length} stale: ${plan.stale.join(", ")}.`
              : "Nothing stale to remove."}
          </p>
          <div className="form-actions">
            <button
              type="button"
              disabled={busy || !direct}
              title={
                direct
                  ? undefined
                  : "Clusters connected through an agent are read-only."
              }
              onClick={async () => {
                setBusy(true);
                try {
                  const r = await api<{ applied: number; removed: number }>(
                    `${base}/access/sync`,
                    "POST",
                  );
                  setResult(
                    `Applied ${r.applied} objects, removed ${r.removed}.`,
                  );
                  setError("");
                  void preview();
                } catch (e) {
                  setError(message(e));
                } finally {
                  setBusy(false);
                }
              }}
            >
              Apply to the Cluster
            </button>
          </div>
          {result && (
            <p className="panel-note" role="status">
              <Status tone="good">{result}</Status>
            </p>
          )}
        </>
      )}
    </Panel>
  );
}

function AddEntry({
  base,
  namespaces,
  onClose,
  onAdded,
}: {
  base: string;
  namespaces: string[];
  onClose: () => void;
  onAdded: (problem?: string) => void;
}) {
  const [people, setPeople] = useState<{ id: string; username: string }[]>([]),
    [groups, setGroups] = useState<{ id: string; name: string }[]>([]),
    [principal, setPrincipal] = useState(""),
    [role, setRole] = useState<ClusterRole>("user"),
    [scope, setScope] = useState<"cluster" | "namespaces">("namespaces"),
    [chosen, setChosen] = useState<string[]>([]),
    [expires, setExpires] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<{ id: string; username: string }[]>("/users")
      .then(setPeople)
      .catch(() => setPeople([]));
    api<{ id: string; name: string }[]>("/iam/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
  }, []);
  const wide = role === "admin" || scope === "cluster";
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!wide && chosen.length === 0) {
      setError("Choose at least one namespace, or the whole cluster.");
      return;
    }
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(`${base}/access`, "POST", {
        principal,
        role,
        namespaces: wide ? [] : chosen,
        expiresAt: expires ? new Date(expires).toISOString() : null,
      });
      onAdded(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Give Access to This Cluster" onClose={onClose}>
      <form onSubmit={submit}>
        <Field label="Person or group">
          <select
            required
            value={principal}
            onChange={(e) => setPrincipal(e.target.value)}
          >
            <option value="">Choose…</option>
            <optgroup label="Groups">
              {groups.map((g) => (
                <option key={g.id} value={"group:" + g.id}>
                  {g.name}
                </option>
              ))}
            </optgroup>
            <optgroup label="People">
              {people.map((p) => (
                <option key={p.id} value={"user:" + p.id}>
                  {p.username}
                </option>
              ))}
            </optgroup>
          </select>
        </Field>
        <Field helpDoc="kubernetes" label="Role" hint={roleWords[role].does}>
          <select
            value={role}
            onChange={(e) => setRole(e.target.value as ClusterRole)}
          >
            {(Object.keys(roleWords) as ClusterRole[]).map((r) => (
              <option key={r} value={r}>
                {roleWords[r].label}
              </option>
            ))}
          </select>
        </Field>
        {role !== "admin" && (
          <fieldset className="kube-scope-choice">
            <legend>Where</legend>
            <label className="check">
              <input
                type="radio"
                name="scope"
                checked={scope === "cluster"}
                onChange={() => setScope("cluster")}
              />
              <span>Whole cluster</span>
            </label>
            <label className="check">
              <input
                type="radio"
                name="scope"
                checked={scope === "namespaces"}
                onChange={() => setScope("namespaces")}
              />
              <span>Chosen namespaces</span>
            </label>
            {scope === "namespaces" && (
              <ul className="kube-namespace-picks">
                {namespaces.map((n) => (
                  <li key={n}>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={chosen.includes(n)}
                        onChange={(e) =>
                          setChosen(
                            e.target.checked
                              ? [...chosen, n]
                              : chosen.filter((x) => x !== n),
                          )
                        }
                      />
                      <span>{n}</span>
                    </label>
                  </li>
                ))}
              </ul>
            )}
          </fieldset>
        )}
        <Field label="Expires" hint="Optional. Access ends at this time.">
          <input
            type="datetime-local"
            value={expires}
            onChange={(e) => setExpires(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Give Access
          </button>
        </div>
      </form>
    </Modal>
  );
}
