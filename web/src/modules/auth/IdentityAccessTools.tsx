import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Copy, Search, Send } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";
import type { IdentityProvider, WorkspaceRef } from "./identityTypes";
import { AccessTrace } from "./AccessTrace";

type Invitation = {
  id: string;
  email: string;
  note: string;
  providerId: string;
  provider: string;
  role: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  acceptedAt: string | null;
  acceptedBy: string;
  state: "open" | "accepted" | "expired" | "revoked";
  workspaces: { id: string; role: string }[] | null;
  accountDays: number;
};
const stateTone: Record<Invitation["state"], Tone> = {
  open: "good",
  accepted: "neutral",
  expired: "warn",
  revoked: "neutral",
};

/** Invitations admit one person with access chosen in advance. */
export function Invitations({
  providers,
  workspaces,
}: {
  providers: IdentityProvider[];
  workspaces: WorkspaceRef[];
}) {
  const [list, setList] = useState<Invitation[] | null>(null),
    [form, setForm] = useState({
      email: "",
      note: "",
      providerId: "",
      role: "viewer",
      days: 7,
      accountDays: 0,
    }),
    [grants, setGrants] = useState<Record<string, string>>({}),
    [created, setCreated] = useState<{ token: string; link: string } | null>(
      null,
    ),
    [revoking, setRevoking] = useState<Invitation | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Invitation[]>("/authentication/invitations"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ token: string; link: string }>(
        "/authentication/invitations",
        "POST",
        {
          ...form,
          workspaces: Object.entries(grants)
            .filter(([, role]) => role)
            .map(([id, role]) => ({ id, role })),
        },
      );
      setCreated(r);
      setForm({ ...form, email: "", note: "" });
      setGrants({});
      await load();
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const enabled = providers.filter(
    (p) => p.enabled && p.policy.provisioning !== "off",
  );
  const wsName = (id: string) =>
    workspaces.find((w) => w.id === id)?.name ?? "a removed workspace";
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      <Panel title="Invite Someone">
        <form className="identity-form-grid" onSubmit={create}>
          <Field
            helpDoc="auth"
            label="Email (optional)"
            hint="Recorded on the account; not used to match a sign-in."
          >
            <input
              type="email"
              value={form.email}
              onChange={(e) => setForm({ ...form, email: e.target.value })}
            />
          </Field>
          <Field label="Sign in with">
            <select
              value={form.providerId}
              onChange={(e) => setForm({ ...form, providerId: e.target.value })}
            >
              <option value="">Any provider, or a local password</option>
              {enabled.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} only
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Role"
            hint="Administrator is granted separately, never by invitation."
          >
            <select
              value={form.role}
              onChange={(e) => setForm({ ...form, role: e.target.value })}
            >
              <option value="viewer">viewer</option>
              <option value="operator">operator</option>
            </select>
          </Field>
          <Field label="Invitation valid for (days)">
            <input
              type="number"
              min={1}
              max={30}
              value={form.days}
              onChange={(e) =>
                setForm({ ...form, days: Number(e.target.value) })
              }
            />
          </Field>
          <Field
            helpDoc="auth"
            label="Account expires after (days)"
            hint="For contractors. 0 keeps the account until someone disables it."
          >
            <input
              type="number"
              min={0}
              max={365}
              value={form.accountDays}
              onChange={(e) =>
                setForm({ ...form, accountDays: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Note (optional)">
            <input
              maxLength={300}
              value={form.note}
              onChange={(e) => setForm({ ...form, note: e.target.value })}
            />
          </Field>
          {workspaces.length > 0 && (
            <fieldset className="identity-checks identity-wide">
              <legend>Automation workspaces</legend>
              {workspaces.map((w) => (
                <label key={w.id} className="identity-inline-select">
                  <span>{w.name}</span>
                  <select
                    value={grants[w.id] ?? ""}
                    onChange={(e) =>
                      setGrants({ ...grants, [w.id]: e.target.value })
                    }
                  >
                    <option value="">No access</option>
                    <option value="viewer">viewer</option>
                    <option value="admin">admin</option>
                  </select>
                </label>
              ))}
            </fieldset>
          )}
          <div className="form-actions identity-wide">
            <button className="primary" disabled={busy}>
              <Send size={16} aria-hidden="true" />
              Create Invitation
            </button>
          </div>
        </form>
      </Panel>
      <Panel
        title="Invitations"
        meta={
          list ? `${list.filter((i) => i.state === "open").length} open` : ""
        }
        flush
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : list.length === 0 ? (
          <p className="panel-note">No invitations yet.</p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Invitations</caption>
              <thead>
                <tr>
                  <th scope="col">Invitation</th>
                  <th scope="col">Access</th>
                  <th scope="col">State</th>
                  <th scope="col">
                    <span className="sr-only">Revoke</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((i) => (
                  <tr key={i.id}>
                    <th scope="row">
                      {i.email || i.note || "Unnamed invitation"}
                      <small className="muted session-method">
                        {i.createdBy}, <Ago at={i.createdAt} />
                      </small>
                    </th>
                    <td>
                      {i.role}
                      {i.provider ? ` · ${i.provider} only` : ""}
                      {(i.workspaces ?? []).map((w) => (
                        <small key={w.id} className="muted session-method">
                          {wsName(w.id)} {w.role}
                        </small>
                      ))}
                      {i.accountDays > 0 && (
                        <small className="muted session-method">
                          Account expires {i.accountDays} days after accepting
                        </small>
                      )}
                    </td>
                    <td>
                      <Status tone={stateTone[i.state]}>
                        {i.state === "accepted"
                          ? `Accepted by ${i.acceptedBy}`
                          : i.state}
                      </Status>
                      {i.state === "open" && (
                        <small className="muted session-method">
                          <Ago at={i.expiresAt} prefix="Expires " />
                        </small>
                      )}
                    </td>
                    <td>
                      {i.state === "open" && (
                        <button type="button" onClick={() => setRevoking(i)}>
                          Revoke
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {created && (
        <Modal
          closeOnBackdrop={false}
          title="Invitation Created"
          onClose={() => setCreated(null)}
        >
          <p>
            Send this link to the person you invited. It is shown once; anyone
            with it can accept the invitation until it expires.
          </p>
          <code className="identity-secret">
            {created.link || created.token}
          </code>
          {!created.link && (
            <p className="muted">
              Set the public address in Security to get a full link; they can
              open the sign-in page with <code>?invite=</code> and this token.
            </p>
          )}
          <div className="form-actions">
            <button
              type="button"
              onClick={() =>
                void navigator.clipboard?.writeText(
                  created.link || created.token,
                )
              }
            >
              <Copy size={16} aria-hidden="true" />
              Copy
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => setCreated(null)}
            >
              Done
            </button>
          </div>
        </Modal>
      )}
      {revoking && (
        <Modal
          title="Revoke This Invitation?"
          onClose={() => setRevoking(null)}
        >
          <p>The link stops working at once. Accounts already created stay.</p>
          <div className="form-actions">
            <button type="button" onClick={() => setRevoking(null)}>
              Cancel
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void (async () => {
                  setBusy(true);
                  try {
                    await api(
                      `/authentication/invitations/${revoking.id}`,
                      "DELETE",
                    );
                    await load();
                  } catch (e) {
                    setError(message(e));
                  } finally {
                    setBusy(false);
                    setRevoking(null);
                  }
                })()
              }
            >
              Revoke
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

type Operation = {
  method: string;
  path: string;
  title: string;
  access: string;
};
type Holder = {
  userId: string;
  username: string;
  role: string;
  source: string;
  via: string;
  expires: string | null;
  status: string;
  keys: number;
};
type ResourceAccess = {
  resource: string;
  access: string;
  holders: Holder[];
  blocked: Holder[];
  notes: string[];
};

/** Who can do this, and why: the reverse of a user's access explanation. */
export function AccessInspector({
  workspaces,
  people,
  onOpenUser,
}: {
  workspaces: WorkspaceRef[];
  people: { id: string; username: string }[];
  onOpenUser: (id: string) => void;
}) {
  const [ops, setOps] = useState<Operation[]>([]),
    [mode, setMode] = useState<"operation" | "workspace">("operation"),
    [query, setQuery] = useState(""),
    [chosen, setChosen] = useState(""),
    [result, setResult] = useState<ResourceAccess | null>(null),
    [picked, setPicked] = useState<Operation | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Operation[]>("/authentication/access")
      .then(setOps)
      .catch((e) => setError(message(e)));
  }, []);
  const matches = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return [];
    return ops
      .filter((o) =>
        (o.title + " " + o.method + " " + o.path).toLowerCase().includes(q),
      )
      .slice(0, 12);
  }, [ops, query]);
  async function inspect(path: string) {
    try {
      setResult(await api<ResourceAccess>("/authentication/access?" + path));
      setError("");
    } catch (e) {
      setError(message(e));
      setResult(null);
    }
  }
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      <Panel title="Who Can…">
        <div className="identity-form-grid">
          <Field label="Look up">
            <select
              value={mode}
              onChange={(e) => {
                setMode(e.target.value as typeof mode);
                setResult(null);
                setPicked(null);
              }}
            >
              <option value="operation">An operation</option>
              <option value="workspace">An automation workspace</option>
            </select>
          </Field>
          {mode === "operation" ? (
            <Field
              helpDoc="auth"
              label="Operation"
              hint="Search by what it does or its API path."
            >
              <input
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="restart a container"
              />
            </Field>
          ) : (
            <Field label="Workspace">
              <select
                value={chosen}
                onChange={(e) => {
                  setChosen(e.target.value);
                  if (e.target.value)
                    void inspect("workspace=" + e.target.value);
                }}
              >
                <option value="">Choose…</option>
                {workspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>
        {mode === "operation" && matches.length > 0 && (
          <ul
            className="identity-list identity-matches"
            aria-label="Matching operations"
          >
            {matches.map((o) => (
              <li key={o.method + o.path}>
                <button
                  type="button"
                  className="text-button"
                  onClick={() => {
                    setQuery("");
                    setPicked(o);
                    void inspect(
                      "method=" +
                        o.method +
                        "&path=" +
                        encodeURIComponent(o.path),
                    );
                  }}
                >
                  <Search size={14} aria-hidden="true" />
                  {o.title}
                </button>
                <small className="muted">
                  {" "}
                  {o.method} {o.path} · needs {o.access}
                </small>
              </li>
            ))}
          </ul>
        )}
      </Panel>
      {picked && <AccessTrace op={picked} ops={ops} people={people} />}
      {result && (
        <Panel
          title={result.resource}
          meta={`${result.holders.length} can · ${result.blocked.length} blocked`}
          flush
        >
          {result.notes.length > 0 && (
            <ul className="identity-why panel-note">
              {result.notes.map((n) => (
                <li key={n}>{n}</li>
              ))}
            </ul>
          )}
          <div className="table-scroll">
            <table>
              <caption className="sr-only">People with access</caption>
              <thead>
                <tr>
                  <th scope="col">Person</th>
                  <th scope="col">Why</th>
                  <th scope="col">API Keys</th>
                </tr>
              </thead>
              <tbody>
                {[...result.holders, ...result.blocked].map((h) => (
                  <tr key={h.userId + h.via}>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpenUser(h.userId)}
                      >
                        {h.username}
                      </button>
                      {result.blocked.includes(h) && (
                        <small className="session-method">
                          <Status tone="neutral">Blocked: {h.status}</Status>
                        </small>
                      )}
                    </th>
                    <td>
                      {h.via}
                      {h.expires && (
                        <small className="muted session-method">
                          <Ago at={h.expires} prefix="Account expires " />
                        </small>
                      )}
                    </td>
                    <td>{result.access === "workspace" ? "—" : h.keys}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </div>
  );
}
