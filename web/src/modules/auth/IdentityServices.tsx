import { useEffect, useState, type FormEvent } from "react";
import {
  Bot,
  KeyRound,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { Panel, Status } from "../../components/workspace";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// Service accounts, their keys, and the token issuers whose JWTs and CI
// tokens act as them (see docs/PERMISSIONS.md#service-accounts).

type ServiceAccount = {
  id: string;
  name: string;
  purpose: string;
  role: string;
  status: string;
  ownerId: string;
  owner: string;
  expiresAt: string | null;
  lastUsed: string | null;
  keys: number;
  manageAccess: boolean;
};
type ServiceKey = {
  id: string;
  name: string;
  role: string;
  expiresAt: string;
  lastUsed: string | null;
  createdBy: string;
  source: string;
};
type Rule = {
  serviceAccountId: string;
  serviceAccount?: string;
  subject: string;
  conditions: { claim: string; op: string; values: string[] }[];
  role: string;
  repository: string;
  refs: string[];
  environments: string[];
  allowPullRequests: boolean;
  requireProtectedRef: boolean;
};
type Issuer = {
  id: string;
  name: string;
  kind: "generic" | "github" | "gitlab";
  issuer: string;
  audience: string;
  jwksUrl: string;
  keys: string;
  algorithms: string[];
  maxMinutes: number;
  exchangeMinutes: number;
  rules: Rule[];
  enabled: boolean;
  lastUsed: string | null;
  lastError: string;
  version: number;
};
type Person = { id: string; username: string; kind?: string };

const when = (s: string | null) => (s ? formatDateTime(s) : "never");

export function ServiceAccounts({ people }: { people: Person[] }) {
  const [list, setList] = useState<ServiceAccount[]>([]),
    [editing, setEditing] = useState<ServiceAccount | null>(null),
    [keysOf, setKeysOf] = useState<ServiceAccount | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<ServiceAccount[]>("/iam/service-accounts"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  const owners = people.filter((p) => (p.kind ?? "person") === "person");
  return (
    <>
      <Panel
        title="Service Accounts"
        meta={
          <HelpTip as="span" doc="auth">
            Automation identities: they never sign in, and act only through keys
            and trusted tokens.
          </HelpTip>
        }
        action={
          <button
            onClick={() =>
              setEditing({
                id: "",
                name: "",
                purpose: "",
                role: "viewer",
                status: "active",
                ownerId: owners[0]?.id ?? "",
                owner: "",
                expiresAt: null,
                lastUsed: null,
                keys: 0,
                manageAccess: false,
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> New Service Account
          </button>
        }
      >
        <ErrorBox error={error} />
        <TableWrap>
          <table>
            <thead>
              <tr>
                <th>Account</th>
                <th>Role</th>
                <th>Owner</th>
                <th>State</th>
                <th>Last Used</th>
                <th>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <td>
                    <strong>
                      <Bot size={14} aria-hidden="true" /> {s.name}
                    </strong>
                    <br />
                    <small className="muted">{s.purpose}</small>
                    {s.manageAccess && (
                      <small className="muted">
                        <ShieldCheck size={12} aria-hidden="true" /> Its keys
                        manage groups and roles
                      </small>
                    )}
                  </td>
                  <td>{s.role}</td>
                  <td>{s.owner}</td>
                  <td>
                    <Status tone={s.status === "active" ? "good" : "warn"}>
                      {s.status}
                    </Status>
                    {s.expiresAt && (
                      <small className="muted">
                        {" "}
                        until {formatDate(s.expiresAt)}
                      </small>
                    )}
                  </td>
                  <td>{when(s.lastUsed)}</td>
                  <td className="button-row">
                    <button onClick={() => setKeysOf(s)}>
                      <KeyRound size={14} aria-hidden="true" /> Keys ({s.keys})
                    </button>
                    <button onClick={() => setEditing(s)}>Edit</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        {editing && (
          <ServiceForm
            account={editing}
            owners={owners}
            onClose={() => setEditing(null)}
            onSaved={() => {
              setEditing(null);
              void load();
            }}
          />
        )}
        {keysOf && (
          <ServiceKeys
            account={keysOf}
            onClose={() => {
              setKeysOf(null);
              void load();
            }}
          />
        )}
      </Panel>
      <Issuers accounts={list} />
    </>
  );
}

function ServiceForm({
  account,
  owners,
  onClose,
  onSaved,
}: {
  account: ServiceAccount;
  owners: Person[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [a, setA] = useState(account),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const body = {
        name: a.name,
        purpose: a.purpose,
        role: a.role,
        ownerId: a.ownerId,
        status: a.status,
        manageAccess: a.manageAccess,
        expiresAt: a.expiresAt ? new Date(a.expiresAt).toISOString() : null,
      };
      await api(
        a.id ? `/iam/service-accounts/${a.id}` : "/iam/service-accounts",
        a.id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={a.id ? `Edit ${a.name}` : "New Service Account"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        {!a.id && (
          <Field label="Name" hint="3–64 characters without spaces">
            <input
              value={a.name}
              required
              onChange={(e) => setA({ ...a, name: e.target.value })}
            />
          </Field>
        )}
        <Field
          helpDoc="auth"
          label="Purpose"
          hint="What it is for, for its owner and reviewers"
        >
          <input
            value={a.purpose}
            required
            minLength={5}
            maxLength={500}
            onChange={(e) => setA({ ...a, purpose: e.target.value })}
          />
        </Field>
        <Field label="Role">
          <select
            value={a.role}
            onChange={(e) => setA({ ...a, role: e.target.value })}
          >
            <option>viewer</option>
            <option>operator</option>
            <option>admin</option>
          </select>
        </Field>
        <Field label="Accountable owner">
          <select
            value={a.ownerId}
            onChange={(e) => setA({ ...a, ownerId: e.target.value })}
          >
            {owners.map((p) => (
              <option key={p.id} value={p.id}>
                {p.username}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Expires (optional)">
          <input
            type="date"
            value={a.expiresAt ? a.expiresAt.slice(0, 10) : ""}
            onChange={(e) => setA({ ...a, expiresAt: e.target.value || null })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={a.manageAccess}
            onChange={(e) => setA({ ...a, manageAccess: e.target.checked })}
          />
          Its keys may manage groups and roles, giving only what this account
          holds itself (super administrators only)
        </label>
        {a.id && (
          <label className="check">
            <input
              type="checkbox"
              checked={a.status === "suspended"}
              onChange={(e) =>
                setA({
                  ...a,
                  status: e.target.checked ? "suspended" : "active",
                })
              }
            />
            Suspended: its keys and tokens stop working until it is reactivated
          </label>
        )}
        <div className="button-row">
          <button className="primary" type="submit">
            Save
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ServiceKeys({
  account,
  onClose,
}: {
  account: ServiceAccount;
  onClose: () => void;
}) {
  const [keys, setKeys] = useState<ServiceKey[]>([]),
    [name, setName] = useState("deploy"),
    [days, setDays] = useState(90),
    [overlap, setOverlap] = useState(24),
    [shown, setShown] = useState(""),
    [error, setError] = useState("");
  const base = `/iam/service-accounts/${account.id}/keys`;
  async function load() {
    try {
      setKeys(await api<ServiceKey[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [account.id]);
  async function act(work: () => Promise<{ key?: string } | unknown>) {
    try {
      const out = (await work()) as { key?: string };
      setShown(out?.key ?? "");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      closeOnBackdrop={false}
      title={`Keys of ${account.name}`}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      {shown && (
        <div className="success" role="status">
          Copy this key now; it is not shown again:{" "}
          <code className="mono">{shown}</code>
        </div>
      )}
      <form
        className="inline-form"
        onSubmit={(e) => {
          e.preventDefault();
          void act(() => api(base, "POST", { name, days }));
        }}
      >
        <Field label="Key name">
          <input
            value={name}
            required
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Days">
          <input
            type="number"
            min={1}
            max={365}
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          />
        </Field>
        <button className="primary">
          <Plus size={16} aria-hidden="true" /> New Key
        </button>
      </form>
      <Field
        label="Overlap when rotating (hours)"
        keepHint
        hint="The old key keeps working this long, at most a week"
      >
        <input
          type="number"
          min={0}
          max={168}
          value={overlap}
          onChange={(e) => setOverlap(Number(e.target.value))}
        />
      </Field>
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Key</th>
              <th>Expires</th>
              <th>Last Used</th>
              <th>From</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {keys.map((k) => (
              <tr key={k.id}>
                <td>
                  {k.name} <small className="muted">({k.role})</small>
                </td>
                <td>{formatDateTime(k.expiresAt)}</td>
                <td>{when(k.lastUsed)}</td>
                <td>{k.source ? "Token exchange" : k.createdBy}</td>
                <td className="button-row">
                  {!k.source && new Date(k.expiresAt) > new Date() && (
                    <button
                      onClick={() =>
                        void act(() =>
                          api(`${base}/${k.id}/rotate`, "POST", {
                            overlapHours: overlap,
                          }),
                        )
                      }
                    >
                      <RefreshCw size={14} aria-hidden="true" /> Rotate
                    </button>
                  )}
                  <button
                    className="icon-button"
                    aria-label={`Revoke ${k.name}`}
                    onClick={() =>
                      void act(() => api(`${base}/${k.id}`, "DELETE"))
                    }
                  >
                    <Trash2 size={16} />
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Modal>
  );
}

const blankRule = (account: string): Rule => ({
  serviceAccountId: account,
  subject: "",
  conditions: [],
  role: "",
  repository: "",
  refs: [],
  environments: [],
  allowPullRequests: false,
  requireProtectedRef: false,
});

function Issuers({ accounts }: { accounts: ServiceAccount[] }) {
  const [list, setList] = useState<Issuer[]>([]),
    [editing, setEditing] = useState<Issuer | null>(null),
    [testing, setTesting] = useState<Issuer | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Issuer[]>("/iam/jwt-issuers"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <Panel
      title="Trusted Token Issuers"
      meta={
        <HelpTip as="span" doc="auth">
          Signed JWTs from these issuers act as service accounts; CI pipelines
          exchange their tokens for short-lived keys.
        </HelpTip>
      }
      action={
        <button
          disabled={accounts.length === 0}
          onClick={() =>
            setEditing({
              id: "",
              name: "",
              kind: "github",
              issuer: "",
              audience: "",
              jwksUrl: "",
              keys: "",
              algorithms: ["RS256", "ES256"],
              maxMinutes: 60,
              exchangeMinutes: 15,
              rules: [blankRule(accounts[0]?.id ?? "")],
              enabled: true,
              lastUsed: null,
              lastError: "",
              version: 0,
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Trust an Issuer
        </button>
      }
    >
      <ErrorBox error={error} />
      {accounts.length === 0 && (
        <p className="muted">Create a service account first.</p>
      )}
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Issuer</th>
              <th>Rules</th>
              <th>State</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((i) => (
              <tr key={i.id}>
                <td>
                  <strong>{i.name}</strong>{" "}
                  <span className="kind-tag">{i.kind}</span>
                  <br />
                  <small className="mono">{i.issuer}</small>
                  <br />
                  <small className="muted">audience {i.audience}</small>
                </td>
                <td>
                  {i.rules.map((r, n) => (
                    <div key={n}>
                      {r.repository || r.subject || "claims"} →{" "}
                      {r.serviceAccount}
                      {r.role && ` (at most ${r.role})`}
                    </div>
                  ))}
                </td>
                <td>
                  {!i.enabled ? (
                    <Status tone="neutral">off</Status>
                  ) : i.lastError ? (
                    <Status tone="warn">{i.lastError}</Status>
                  ) : (
                    <Status tone="good">used {when(i.lastUsed)}</Status>
                  )}
                </td>
                <td className="button-row">
                  <button onClick={() => setTesting(i)}>
                    <ShieldCheck size={14} aria-hidden="true" /> Test a Token
                  </button>
                  <button onClick={() => setEditing(i)}>Edit</button>
                  <button
                    className="danger"
                    onClick={async () => {
                      if (
                        await confirmAction({
                          title: `Stop Trusting “${i.name}”?`,
                          body: "Keys exchanged from its tokens end too.",
                          confirmLabel: "Stop Trusting",
                          danger: true,
                        })
                      )
                        void api(`/iam/jwt-issuers/${i.id}`, "DELETE")
                          .then(load)
                          .catch((e) => setError(message(e)));
                    }}
                  >
                    Remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {editing && (
        <IssuerForm
          issuer={editing}
          accounts={accounts}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {testing && (
        <TokenTester issuer={testing} onClose={() => setTesting(null)} />
      )}
    </Panel>
  );
}

const lines = (s: string) =>
  s
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean);

function IssuerForm({
  issuer,
  accounts,
  onClose,
  onSaved,
}: {
  issuer: Issuer;
  accounts: ServiceAccount[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [i, setI] = useState(issuer),
    [error, setError] = useState("");
  const setRule = (n: number, change: Partial<Rule>) =>
    setI({
      ...i,
      rules: i.rules.map((r, j) => (j === n ? { ...r, ...change } : r)),
    });
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const { id, lastUsed: _u, lastError: _e, ...body } = i;
      await api(
        id ? `/iam/jwt-issuers/${id}` : "/iam/jwt-issuers",
        id ? "PUT" : "POST",
        {
          ...body,
          rules: i.rules.map(({ serviceAccount: _s, ...r }) => r),
        },
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  const ci = i.kind !== "generic";
  return (
    <Modal
      title={i.id ? `Edit ${i.name}` : "Trust a Token Issuer"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={i.name}
              required
              maxLength={80}
              onChange={(e) => setI({ ...i, name: e.target.value })}
            />
          </Field>
          <Field label="Kind">
            <select
              value={i.kind}
              onChange={(e) =>
                setI({ ...i, kind: e.target.value as Issuer["kind"] })
              }
            >
              <option value="github">GitHub Actions</option>
              <option value="gitlab">GitLab CI</option>
              <option value="generic">Other signed JWTs</option>
            </select>
          </Field>
          <Field
            helpDoc="auth"
            label="Issuer"
            hint={
              i.kind === "github"
                ? "Empty for https://token.actions.githubusercontent.com"
                : i.kind === "gitlab"
                  ? "Empty for https://gitlab.com"
                  : "The exact iss value"
            }
          >
            <input
              value={i.issuer}
              onChange={(e) => setI({ ...i, issuer: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="auth"
            label="Audience"
            hint="A value only these tokens carry, never a sign-in client ID"
          >
            <input
              value={i.audience}
              required
              onChange={(e) => setI({ ...i, audience: e.target.value })}
            />
          </Field>
          <Field
            label="Key set URL (optional)"
            hint="Empty uses the issuer's OpenID discovery"
          >
            <input
              value={i.jwksUrl}
              onChange={(e) => setI({ ...i, jwksUrl: e.target.value })}
            />
          </Field>
          <Field label="Longest token life (minutes)">
            <input
              type="number"
              min={1}
              max={1440}
              value={i.maxMinutes}
              onChange={(e) =>
                setI({ ...i, maxMinutes: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Exchanged keys last (minutes)">
            <input
              type="number"
              min={1}
              max={60}
              value={i.exchangeMinutes}
              onChange={(e) =>
                setI({ ...i, exchangeMinutes: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        {i.rules.map((r, n) => (
          <fieldset key={n}>
            <legend>Rule {n + 1}</legend>
            <div className="form-grid">
              <Field label="Acts as">
                <select
                  value={r.serviceAccountId}
                  onChange={(e) =>
                    setRule(n, { serviceAccountId: e.target.value })
                  }
                >
                  {accounts.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} ({a.role})
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="At most (optional)">
                <select
                  value={r.role}
                  onChange={(e) => setRule(n, { role: e.target.value })}
                >
                  <option value="">The account's role</option>
                  <option>viewer</option>
                  <option>operator</option>
                </select>
              </Field>
              {ci ? (
                <>
                  <Field
                    label={
                      i.kind === "github"
                        ? "Repository (owner/name)"
                        : "Project path"
                    }
                  >
                    <input
                      value={r.repository}
                      required
                      onChange={(e) =>
                        setRule(n, { repository: e.target.value })
                      }
                    />
                  </Field>
                  <Field
                    label="Refs (optional)"
                    hint="Such as refs/heads/main, refs/tags/v*"
                  >
                    <input
                      value={r.refs.join(", ")}
                      onChange={(e) =>
                        setRule(n, { refs: lines(e.target.value) })
                      }
                    />
                  </Field>
                  <Field label="Environments (optional)">
                    <input
                      value={r.environments.join(", ")}
                      onChange={(e) =>
                        setRule(n, { environments: lines(e.target.value) })
                      }
                    />
                  </Field>
                </>
              ) : (
                <Field label="Subject" hint="Exact, or a prefix ending in *">
                  <input
                    value={r.subject}
                    onChange={(e) => setRule(n, { subject: e.target.value })}
                  />
                </Field>
              )}
            </div>
            {ci && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={r.allowPullRequests}
                  onChange={(e) =>
                    setRule(n, { allowPullRequests: e.target.checked })
                  }
                />
                Admit pull-request and merge-request pipelines (they may run
                code from forks)
              </label>
            )}
            {i.kind === "gitlab" && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={r.requireProtectedRef}
                  onChange={(e) =>
                    setRule(n, { requireProtectedRef: e.target.checked })
                  }
                />
                Only protected branches and tags
              </label>
            )}
            {i.rules.length > 1 && (
              <button
                type="button"
                onClick={() =>
                  setI({ ...i, rules: i.rules.filter((_, j) => j !== n) })
                }
              >
                Remove Rule
              </button>
            )}
          </fieldset>
        ))}
        <button
          type="button"
          onClick={() =>
            setI({
              ...i,
              rules: [...i.rules, blankRule(accounts[0]?.id ?? "")],
            })
          }
        >
          <Plus size={14} aria-hidden="true" /> Add a Rule
        </button>
        <label className="check">
          <input
            type="checkbox"
            checked={i.enabled}
            onChange={(e) => setI({ ...i, enabled: e.target.checked })}
          />
          Trusted
        </label>
        <div className="button-row">
          <button className="primary" type="submit">
            Save Issuer
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function TokenTester({
  issuer,
  onClose,
}: {
  issuer: Issuer;
  onClose: () => void;
}) {
  const [token, setToken] = useState(""),
    [result, setResult] = useState<{
      ok: boolean;
      error: string;
      serviceAccount: string;
      role: string;
      rule: number;
      claims: unknown;
    } | null>(null),
    [error, setError] = useState("");
  async function test(e: FormEvent) {
    e.preventDefault();
    try {
      setResult(
        await api(`/iam/jwt-issuers/${issuer.id}/test`, "POST", { token }),
      );
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Test a Token From ${issuer.name}`} onClose={onClose} wide>
      <form onSubmit={test}>
        <ErrorBox error={error} />
        <Field
          helpDoc="auth"
          label="Token"
          hint="Checked, not used: it can still be exchanged afterwards"
        >
          <textarea
            rows={4}
            value={token}
            onChange={(e) => setToken(e.target.value)}
          />
        </Field>
        <button className="primary" disabled={!token}>
          Test
        </button>
      </form>
      {result &&
        (result.ok ? (
          <p className="success" role="status">
            Admitted by rule {result.rule} as {result.serviceAccount} (
            {result.role}).
          </p>
        ) : (
          <p className="error" role="alert">
            Refused: {result.error}
          </p>
        ))}
      {result?.ok && (
        <pre className="audit-json">
          {JSON.stringify(result.claims, null, 2)}
        </pre>
      )}
    </Modal>
  );
}
