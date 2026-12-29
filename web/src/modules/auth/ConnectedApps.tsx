// Connected apps (docs/CONNECTED-APPS.md): the administrators' list of
// registered apps, and a person's own connections.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Combobox } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { formatDate, formatDateTime } from "../../lib/datetime";
import {
  authorizePath,
  scopeWords,
  tokenPath,
  type AppConnection,
  type AppSecret,
  type ConnectedApp,
} from "./appRequest";

const blank: ConnectedApp = {
  id: "",
  clientId: "",
  name: "",
  description: "",
  redirectUri: "",
  scopes: [],
  enabled: true,
  createdBy: "",
  createdAt: "",
  secretChangedAt: "",
  people: 0,
};
const people = (n: number) => `${n} ${n === 1 ? "person" : "people"}`;

export function ConnectedApps() {
  const [list, setList] = useState<ConnectedApp[]>([]),
    [editing, setEditing] = useState<ConnectedApp | null>(null),
    [secret, setSecret] = useState<AppSecret | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<ConnectedApp[]>("/iam/connected-apps"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(work: () => Promise<unknown>) {
    try {
      await work();
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function newSecret(a: ConnectedApp) {
    if (
      await confirmAction({
        title: `Replace the Secret of ${a.name}?`,
        body: "The current secret stops working at once. Give the app the new one; people stay connected.",
        confirmLabel: "Replace Secret",
      })
    )
      await act(async () =>
        setSecret(
          await api<AppSecret>(`/iam/connected-apps/${a.id}/secret`, "POST"),
        ),
      );
  }
  async function disconnect(a: ConnectedApp) {
    if (
      await confirmAction({
        title: `Disconnect Everyone From ${a.name}?`,
        body: `${people(a.people)} will have to connect again to use it.`,
        confirmLabel: "Disconnect Everyone",
      })
    )
      await act(() => api(`/iam/connected-apps/${a.id}/connections`, "DELETE"));
  }
  async function remove(a: ConnectedApp) {
    if (
      await confirmAction({
        title: `Delete ${a.name}?`,
        body: `It loses access for ${people(a.people)} at once.`,
        confirmLabel: "Delete App",
      })
    )
      await act(() => api(`/iam/connected-apps/${a.id}`, "DELETE"));
  }
  return (
    <>
      <Panel
        title="Connected Apps"
        meta={
          <HelpTip as="span" doc="auth.connected-apps">
            Outside programs, such as a chat bot, that people let act as them
            with one click.
          </HelpTip>
        }
        action={
          <button onClick={() => setEditing(blank)}>
            <Plus size={16} aria-hidden="true" /> New Connected App
          </button>
        }
      >
        <ErrorBox error={error} />
        {list.length === 0 ? (
          <p className="muted">No apps are registered.</p>
        ) : (
          <TableWrap>
            <table>
              <thead>
                <tr>
                  <th>App</th>
                  <th>Access</th>
                  <th>State</th>
                  <th>Connected</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => (
                  <tr key={a.id}>
                    <td>
                      <strong>{a.name}</strong>
                      <br />
                      <small className="muted">
                        App ID <code className="mono">{a.clientId}</code>
                      </small>
                    </td>
                    <td>{a.scopes.join(", ")}</td>
                    <td>
                      <Status tone={a.enabled ? "good" : "warn"}>
                        {a.enabled ? "On" : "Off"}
                      </Status>
                    </td>
                    <td>{people(a.people)}</td>
                    <td className="button-row">
                      <button onClick={() => setEditing(a)}>Edit</button>
                      <button onClick={() => void newSecret(a)}>
                        New Secret
                      </button>
                      {a.people > 0 && (
                        <button onClick={() => void disconnect(a)}>
                          Disconnect Everyone
                        </button>
                      )}
                      <button className="danger" onClick={() => void remove(a)}>
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {editing && (
        <AppForm
          app={editing}
          onClose={() => setEditing(null)}
          onSaved={(s) => {
            setEditing(null);
            setSecret(s);
            void load();
          }}
        />
      )}
      {secret && (
        <Modal
          closeOnBackdrop={false}
          title="Save the App's Secret"
          onClose={() => setSecret(null)}
        >
          <p>
            The secret is shown once. Enter these in the app&apos;s own
            settings.
          </p>
          <Field label="App ID">
            <input readOnly value={secret.clientId} spellCheck={false} />
          </Field>
          <Field label="App secret">
            <textarea
              readOnly
              rows={2}
              value={secret.secret}
              spellCheck={false}
            />
          </Field>
          <Field label="Approval address">
            <input readOnly value={location.origin + authorizePath} />
          </Field>
          <Field label="Token address">
            <input readOnly value={location.origin + tokenPath} />
          </Field>
          <button className="primary" onClick={() => setSecret(null)}>
            I Saved the Secret
          </button>
        </Modal>
      )}
    </>
  );
}

function AppForm({
  app,
  onClose,
  onSaved,
}: {
  app: ConnectedApp;
  onClose: () => void;
  onSaved: (secret: AppSecret | null) => void;
}) {
  const [a, setA] = useState(app),
    [known, setKnown] = useState<string[]>([]),
    [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ scope: string; explicit?: boolean }[]>("/auth/scopes")
      .then((l) => setKnown(l.filter((s) => !s.explicit).map((s) => s.scope)))
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    const body = {
      name: a.name,
      description: a.description,
      redirectUri: a.redirectUri,
      scopes: a.scopes,
      enabled: a.enabled,
    };
    try {
      if (a.id) {
        await api(`/iam/connected-apps/${a.id}`, "PUT", body);
        onSaved(null);
      } else onSaved(await api<AppSecret>("/iam/connected-apps", "POST", body));
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={a.id ? `Edit ${app.name}` : "New Connected App"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name" hint="People see it when the app asks to connect">
          <input
            value={a.name}
            required
            minLength={2}
            maxLength={60}
            onChange={(e) => setA({ ...a, name: e.target.value })}
          />
        </Field>
        <Field label="Description (optional)">
          <input
            value={a.description}
            maxLength={300}
            onChange={(e) => setA({ ...a, description: e.target.value })}
          />
        </Field>
        <Field
          label="Return address"
          hint="The exact https address the app gives for its sign-in"
        >
          <input
            type="url"
            value={a.redirectUri}
            required
            maxLength={500}
            placeholder="https://app.example.org/callback"
            onChange={(e) => setA({ ...a, redirectUri: e.target.value })}
          />
        </Field>
        <Field
          label="Add access"
          hint="Reading and changing are separate, such as work:read and work:write"
        >
          <Combobox
            text={typed}
            onText={setTyped}
            search={typed}
            options={known
              .filter((s) => !a.scopes.includes(s))
              .map((s) => ({ value: s, label: s, detail: scopeWords(s) }))}
            onPick={(s) => {
              setA({ ...a, scopes: [...a.scopes, s].sort() });
              setTyped("");
            }}
            empty="No matching access"
          />
        </Field>
        {a.scopes.map((s) => (
          <div className="security-row" key={s}>
            <span>
              <strong>{s}</strong>
              <small>{scopeWords(s)}</small>
            </span>
            <button
              type="button"
              className="icon-button"
              aria-label={`Remove ${s}`}
              onClick={() =>
                setA({ ...a, scopes: a.scopes.filter((x) => x !== s) })
              }
            >
              <X size={16} aria-hidden="true" />
            </button>
          </div>
        ))}
        <label className="check">
          <input
            type="checkbox"
            checked={a.enabled}
            onChange={(e) => setA({ ...a, enabled: e.target.checked })}
          />
          On: people can connect it, and connections work
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={a.scopes.length === 0}
          >
            {a.id ? "Save" : "Register App"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** MyConnectedApps is the person's own connections, a card of Sign-In and
 * Security. */
export function MyConnectedApps() {
  const [list, setList] = useState<AppConnection[] | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<AppConnection[]>("/me/connected-apps"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function disconnect(c: AppConnection) {
    if (
      !(await confirmAction({
        title: `Disconnect ${c.name}?`,
        body: "It stops acting as you at once. You can connect it again from the app.",
        confirmLabel: "Disconnect",
      }))
    )
      return;
    setError("");
    try {
      await api(`/me/connected-apps/${c.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel">
      <h3>Connected Apps</h3>
      <HelpTip doc="auth.connected-apps">
        Apps you allowed to act as you, such as a chat bot.
      </HelpTip>
      <ErrorBox error={error} stay />
      {list?.length === 0 && <p className="muted">No apps are connected.</p>}
      {list?.map((c) => (
        <div className="security-row" key={c.id}>
          <span>
            <strong>{c.name}</strong>
            <small>
              {c.scopes.map(scopeWords).join("; ") || "No access left"}
            </small>
            <small>
              Connected {formatDate(c.createdAt)} ·{" "}
              {c.lastUsed
                ? `last used ${formatDateTime(c.lastUsed)}`
                : "not used yet"}
              {!c.enabled && " · turned off by an administrator"}
            </small>
          </span>
          <button onClick={() => void disconnect(c)}>Disconnect</button>
        </div>
      ))}
    </section>
  );
}
