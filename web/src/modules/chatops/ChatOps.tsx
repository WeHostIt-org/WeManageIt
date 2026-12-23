// ChatOps: chat platform connections for administrators, everyone's own
// linked chat accounts, and commands from chat that wait for a confirmation
// (docs/CHATOPS.md). Inside a tenant the same panels show on its ChatOps tab.
import { useEffect, useState, type FormEvent } from "react";
import { Copy, Link2, MessageSquarePlus, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import "./chatops.css";
import {
  body,
  draftOf,
  groupName,
  outcomeNames,
  fieldNames,
  registerLabel,
  requestIn,
  setupSteps,
  type ChatActivity,
  type ChatConnection,
  type ChatOverview,
  type ChatRequest,
  type ConnectionDraft,
} from "./model";

export default function ChatOps() {
  return <ChatOpsPanels title />;
}

/** ChatOpsPanels is the page, and with tenant the tab of a tenant's view. */
export function ChatOpsPanels({
  title = false,
  tenant = false,
  readOnly = false,
}: {
  title?: boolean;
  tenant?: boolean;
  readOnly?: boolean;
}) {
  const read = useList<ChatOverview>("/chatops", {
    maxAge: 15_000,
    isEmpty: () => false,
  });
  const [editing, setEditing] = useState<ChatConnection | "new" | null>(null),
    [setup, setSetup] = useState<ChatConnection | null>(null),
    [linking, setLinking] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const data = read.data;
  async function act(fn: () => Promise<string>) {
    setBusy(true);
    setNotice("");
    try {
      const done = await fn();
      setError("");
      setNotice(done);
      await read.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const actions = data && !readOnly && (
    <div className="button-row">
      {data.connections.length > 0 && (
        <button
          type="button"
          className={data.manage ? undefined : "primary"}
          onClick={() => setLinking(true)}
        >
          <Link2 size={16} aria-hidden="true" /> Link Chat Account
        </button>
      )}
      {data.manage && (
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <MessageSquarePlus size={16} aria-hidden="true" /> Add Connection
        </button>
      )}
    </div>
  );
  return (
    <>
      {title ? (
        <SectionTitle
          helpDoc="chatops"
          eyebrow="NOTIFICATIONS"
          title="ChatOps"
          description="Work from Discord, Slack, Telegram, Matrix or Mattermost: read status, answer alerts and run what a channel allows, always with your own permissions."
          action={actions}
        />
      ) : (
        <>
          <p className="help-text">
            Work from your team's chat. Every command runs with the permissions
            of the person who sent it.
          </p>
          {actions}
        </>
      )}
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ListState read={read} loading="Loading ChatOps…" empty={null}>
        {data && (
          <>
            <Waiting
              requests={data.requests}
              busy={busy || readOnly}
              act={act}
            />
            <Links data={data} busy={busy} readOnly={readOnly} act={act} />
            {data.manage && (
              <>
                <Connections
                  data={data}
                  busy={busy}
                  readOnly={readOnly}
                  act={act}
                  onEdit={setEditing}
                  onSetup={setSetup}
                />
                <Activity />
              </>
            )}
          </>
        )}
      </ListState>
      {editing && data && (
        <ConnectionEditor
          connection={editing === "new" ? undefined : editing}
          data={data}
          tenant={tenant}
          onClose={() => setEditing(null)}
          onSaved={(c, made) => {
            setEditing(null);
            setNotice(c.name + " saved.");
            if (made) setSetup(c);
            void read.reload();
          }}
        />
      )}
      {setup && data && (
        <SetupDialog
          connection={setup}
          base={data.base}
          onClose={() => setSetup(null)}
        />
      )}
      {linking && data && (
        <LinkDialog
          connections={data.connections}
          onClose={() => {
            setLinking(false);
            void read.reload();
          }}
        />
      )}
    </>
  );
}

type Act = (fn: () => Promise<string>) => Promise<void>;

/** Waiting are the person's own commands that need a confirmation here. */
function Waiting({
  requests,
  busy,
  act,
}: {
  requests: ChatRequest[];
  busy: boolean;
  act: Act;
}) {
  const [asked, setAsked] = useState(() =>
    typeof location === "undefined" ? "" : requestIn(location.hash),
  );
  useEffect(() => {
    const on = () => setAsked(requestIn(location.hash));
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  if (requests.length === 0)
    return asked ? (
      <p role="status">
        Nothing is waiting for a confirmation. The command expired or was
        already answered.
      </p>
    ) : null;
  return (
    <Panel title="Waiting for Your Confirmation">
      <p>
        Confirm only what you asked for in chat. Each one expires after 10
        minutes.
      </p>
      <ul className="plain-list chatops-waiting">
        {requests.map((r) => (
          <li key={r.id} aria-current={r.id === asked || undefined}>
            <div>
              <strong>{r.summary}</strong>
              <small>
                From {r.channel} in {r.connection}, <Ago at={r.createdAt} />
              </small>
            </div>
            <div className="button-row">
              <button
                type="button"
                disabled={busy}
                aria-label={"Cancel: " + r.summary}
                onClick={() =>
                  void act(async () => {
                    await api(`/chatops/requests/${r.id}/cancel`, "POST");
                    return "Cancelled.";
                  })
                }
              >
                Cancel
              </button>
              <button
                type="button"
                className="danger"
                disabled={busy}
                aria-label={"Confirm: " + r.summary}
                onClick={() =>
                  void act(async () => {
                    const out = await api<{ result: string }>(
                      `/chatops/requests/${r.id}/confirm`,
                      "POST",
                    );
                    return out.result;
                  })
                }
              >
                Confirm
              </button>
            </div>
          </li>
        ))}
      </ul>
    </Panel>
  );
}

function Links({
  data,
  busy,
  readOnly,
  act,
}: {
  data: ChatOverview;
  busy: boolean;
  readOnly: boolean;
  act: Act;
}) {
  async function unlink(l: ChatOverview["links"][number]) {
    const name = l.chatName || l.chatUser;
    const ok = await confirmAction({
      title: targetTitle("Unlink", { kind: "Chat Account", names: [name] }),
      body: `It stops acting as ${l.username} at once.`,
      confirmLabel: "Unlink Account",
      danger: true,
    });
    if (ok)
      await act(async () => {
        await api("/chatops/links/" + l.id, "DELETE");
        return name + " is unlinked.";
      });
  }
  return (
    <Panel
      title={data.manage ? "Linked Chat Accounts" : "My Chat Accounts"}
      flush={data.links.length > 0}
    >
      {data.links.length === 0 ? (
        <Empty title="No Linked Chat Accounts">
          {data.connections.length === 0
            ? "There is no chat connection to link to yet."
            : "Link your chat account to send commands as yourself."}
        </Empty>
      ) : (
        <TableWrap label="Linked chat accounts">
          <table>
            <thead>
              <tr>
                <th scope="col">Chat Account</th>
                <th scope="col">Acts As</th>
                <th scope="col">Connection</th>
                <th scope="col">Last Used</th>
                {!readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {data.links.map((l) => (
                <tr key={l.id}>
                  <td>
                    {l.chatName || l.chatUser}
                    {l.chatName && <small className="mono">{l.chatUser}</small>}
                  </td>
                  <td>
                    {l.username}
                    {l.mine && data.manage ? " (you)" : ""}
                  </td>
                  <td>{l.connection}</td>
                  <td>{l.lastUsedAt ? <Ago at={l.lastUsedAt} /> : "Never"}</td>
                  {!readOnly && (
                    <td>
                      <button
                        type="button"
                        disabled={busy}
                        aria-label={"Unlink " + (l.chatName || l.chatUser)}
                        onClick={() => void unlink(l)}
                      >
                        Unlink
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function Connections({
  data,
  busy,
  readOnly,
  act,
  onEdit,
  onSetup,
}: {
  data: ChatOverview;
  busy: boolean;
  readOnly: boolean;
  act: Act;
  onEdit: (c: ChatConnection | "new") => void;
  onSetup: (c: ChatConnection) => void;
}) {
  const label = (name: string) =>
    data.providers.find((p) => p.name === name)?.label ?? name;
  async function remove(c: ChatConnection) {
    const ok = await confirmAction({
      title: targetTitle("Remove", { kind: "Connection", names: [c.name] }),
      body: "Its channels and linked chat accounts go with it, and alerts are no longer posted there.",
      confirmLabel: "Remove Connection",
      danger: true,
    });
    if (ok)
      await act(async () => {
        await api("/chatops/connections/" + c.id, "DELETE");
        return c.name + " is removed.";
      });
  }
  return (
    <Panel title="Connections" flush={data.connections.length > 0}>
      {data.connections.length === 0 ? (
        <Empty
          title="No Connections Yet"
          action={
            !readOnly && (
              <button type="button" onClick={() => onEdit("new")}>
                Add Connection
              </button>
            )
          }
        >
          Add one to take commands from a chat platform and post alerts with
          buttons.
        </Empty>
      ) : (
        <TableWrap label="Chat connections">
          <table>
            <thead>
              <tr>
                <th scope="col">Connection</th>
                <th scope="col">State</th>
                <th scope="col">Channels</th>
                <th scope="col">Last Command</th>
                {!readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {data.connections.map((c) => (
                <tr key={c.id}>
                  <td>
                    <strong>{c.name}</strong>
                    <small>{label(c.provider)}</small>
                  </td>
                  <td>
                    {c.enabled ? (
                      <Status tone="good">On</Status>
                    ) : (
                      <Status tone="neutral">Off</Status>
                    )}
                    {c.lastRefusedAt && (
                      <small>
                        Refused an unverified request{" "}
                        <Ago at={c.lastRefusedAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {c.channels.length === 0
                      ? "None allowed"
                      : c.channels.map((x) => x.name).join(", ")}
                  </td>
                  <td>
                    {c.lastEventAt ? <Ago at={c.lastEventAt} /> : "Never"}
                  </td>
                  {!readOnly && (
                    <td>
                      <ActionGroup
                        target={c.name}
                        main={[
                          {
                            label: "Edit",
                            disabled: busy,
                            onSelect: () => onEdit(c),
                          },
                          { label: "Set Up", onSelect: () => onSetup(c) },
                        ]}
                        more={[
                          ...c.channels.slice(0, 10).map((x) => ({
                            label: "Send Test to " + x.name,
                            disabled: busy || !c.enabled,
                            reason: c.enabled
                              ? undefined
                              : "The connection is off",
                            onSelect: () =>
                              act(async () => {
                                await api(
                                  `/chatops/connections/${c.id}/test`,
                                  "POST",
                                  { channel: x.channel },
                                );
                                return "Test message sent to " + x.name + ".";
                              }),
                          })),
                          {
                            label: "Remove Connection",
                            danger: true,
                            disabled: busy,
                            onSelect: () => remove(c),
                          },
                        ]}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function Activity() {
  const read = useList<ChatActivity[]>("/chatops/activity", {
    maxAge: 15_000,
  });
  return (
    <Panel title="Recent Commands" flush={read.phase === "loaded"}>
      <ListState
        read={read}
        loading="Loading recent commands…"
        empty={
          <Empty title="No Commands Yet">
            Commands from chat show here, with who sent them and what came of
            them.
          </Empty>
        }
      >
        <TableWrap label="Recent commands from chat">
          <table>
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Person</th>
                <th scope="col">Command</th>
                <th scope="col">Channel</th>
                <th scope="col">Result</th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((a) => {
                const [label, tone] = outcomeNames[a.outcome] ?? [
                  a.outcome,
                  "neutral",
                ];
                return (
                  <tr key={a.id}>
                    <td>{formatDateTime(a.at)}</td>
                    <td>
                      {a.username || "Not linked"}
                      <small>{a.chatName || a.chatUser}</small>
                    </td>
                    <td className="mono">{a.command}</td>
                    <td>
                      {a.channel}
                      <small>{a.connection}</small>
                    </td>
                    <td>
                      <Status tone={tone}>{label}</Status>
                      {a.detail && <small>{a.detail}</small>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </Panel>
  );
}

function CopyRow({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="chatops-copy">
      <span className="mono">{value}</span>
      <button
        type="button"
        aria-label={"Copy " + label}
        onClick={() =>
          void navigator.clipboard?.writeText(value).then(() => setCopied(true))
        }
      >
        <Copy size={15} aria-hidden="true" /> {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

function LinkDialog({
  connections,
  onClose,
}: {
  connections: ChatConnection[];
  onClose: () => void;
}) {
  const on = connections.filter((c) => c.enabled);
  const [id, setId] = useState(on[0]?.id ?? ""),
    [code, setCode] = useState<{ command: string; expiresAt: string } | null>(
      null,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function make(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      setCode(await api("/chatops/links/code", "POST", { connectionId: id }));
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Link Chat Account" onClose={onClose}>
      <ErrorBox error={error} />
      {on.length === 0 ? (
        <p>No chat connection is on.</p>
      ) : code ? (
        <>
          <p>
            Send this to the bot from your own chat account before{" "}
            {formatDateTime(code.expiresAt)}. It works once.
          </p>
          <CopyRow label="the link command" value={code.command} />
          <p className="warning" role="note">
            Whoever sends this code acts as you. Send it in a private chat with
            the bot, and do not share it.
          </p>
          <div className="form-actions">
            <button type="button" className="primary" onClick={onClose}>
              Done
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={make}>
          <Field label="Connection">
            <select value={id} onChange={(e) => setId(e.target.value)}>
              {on.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <p>
            Commands from the linked chat account run with your permissions.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              Make Code
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function SetupDialog({
  connection: c,
  base,
  onClose,
}: {
  connection: ChatConnection;
  base: string;
  onClose: () => void;
}) {
  const [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const endpoint = base + c.endpoint;
  return (
    <Modal title={"Set Up " + c.name} onClose={onClose} medium>
      {!base.startsWith("https://") && (
        <p className="warning" role="note">
          Set WeManageIt's public https address in Settings first. The chat
          platform posts to it.
        </p>
      )}
      <Field label="Address the Platform Posts To">
        <input readOnly value={endpoint} className="mono" />
      </Field>
      <ol className="chatops-steps">
        {setupSteps(c.provider, endpoint).map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ol>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setNotice("");
            try {
              const out = await api<{ message: string }>(
                `/chatops/connections/${c.id}/register`,
                "POST",
              );
              setNotice(out.message);
              setError("");
            } catch (e) {
              setError(message(e));
            } finally {
              setBusy(false);
            }
          }}
        >
          {registerLabel(c.provider)}
        </button>
      </div>
    </Modal>
  );
}

type Runnable = { id: string; name: string };

function ConnectionEditor({
  connection,
  data,
  tenant,
  onClose,
  onSaved,
}: {
  connection?: ChatConnection;
  data: ChatOverview;
  tenant: boolean;
  onClose: () => void;
  onSaved: (c: ChatConnection, made: boolean) => void;
}) {
  const [d, setD] = useState<ConnectionDraft>(() => draftOf(connection)),
    [items, setItems] = useState<Runnable[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const provider =
    data.providers.find((p) => p.name === d.provider) ?? data.providers[0];
  const runs = data.groups.includes("run");
  useEffect(() => {
    if (!runs) return;
    for (const kind of ["action", "procedure"])
      api<{ id: string; name: string }[]>(`/${kind}s`)
        .then((l) =>
          setItems((had) => [
            ...had.filter((x) => !x.id.startsWith(kind + ":")),
            ...l.map((x) => ({ id: `${kind}:${x.id}`, name: x.name })),
          ]),
        )
        .catch(() => {
          /* Not served here, or not readable: none to choose. */
        });
  }, [runs]);
  const channel = (
    i: number,
    change: Partial<ConnectionDraft["channels"][number]>,
  ) =>
    setD({
      ...d,
      channels: d.channels.map((c, n) => (n === i ? { ...c, ...change } : c)),
    });
  const toggle = (list: string[], v: string, on: boolean) =>
    on ? [...list, v] : list.filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<ChatConnection>(
        "/chatops/connections" + (connection ? "/" + connection.id : ""),
        connection ? "PUT" : "POST",
        body(d, provider),
      );
      onSaved(saved, !connection);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={connection ? "Edit " + connection.name : "Add Chat Connection"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <fieldset disabled={busy} className="chatops-form">
          <div className="form-grid">
            <Field label="Platform">
              <select
                value={d.provider}
                disabled={!!connection}
                onChange={(e) => setD({ ...d, provider: e.target.value })}
              >
                {data.providers.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Name">
              <input
                required
                maxLength={80}
                value={d.name}
                onChange={(e) => setD({ ...d, name: e.target.value })}
              />
            </Field>
            {provider.settings.map((k) => (
              <Field
                key={k}
                label={fieldNames[k]?.[0] ?? k}
                hint={fieldNames[k]?.[1] || undefined}
              >
                <input
                  required
                  value={d.settings[k] ?? ""}
                  onChange={(e) =>
                    setD({
                      ...d,
                      settings: { ...d.settings, [k]: e.target.value },
                    })
                  }
                />
              </Field>
            ))}
            {provider.secrets.map((k) => {
              const stored = !!connection?.configured.includes(k);
              return (
                <Field
                  key={k}
                  label={fieldNames[k]?.[0] ?? k}
                  hint={
                    stored
                      ? "Stored; leave empty to keep it"
                      : fieldNames[k]?.[1] || undefined
                  }
                >
                  <input
                    type="password"
                    autoComplete="off"
                    required={!stored}
                    placeholder={stored ? "Stored" : undefined}
                    value={d.secrets[k] ?? ""}
                    onChange={(e) =>
                      setD({
                        ...d,
                        secrets: { ...d.secrets, [k]: e.target.value },
                      })
                    }
                  />
                </Field>
              );
            })}
            {!provider.appOnly && (
              <Field
                label="Confirm Restarts and Runs"
                hint="In the app needs a recent sign-in, so a stolen chat account alone cannot change anything important."
              >
                <select
                  value={d.confirmIn}
                  onChange={(e) =>
                    setD({
                      ...d,
                      confirmIn: e.target.value as ConnectionDraft["confirmIn"],
                    })
                  }
                >
                  <option value="app">In WeManageIt</option>
                  <option value="chat">With a Button in Chat</option>
                </select>
              </Field>
            )}
            <Field
              label="Allowed Source Addresses (Optional)"
              hint={`Addresses or ranges ${provider.label} posts from, one on each line. Empty allows any.`}
            >
              <textarea
                rows={2}
                className="mono"
                value={d.addresses}
                onChange={(e) => setD({ ...d, addresses: e.target.value })}
              />
            </Field>
          </div>
          {provider.appOnly && (
            <p className="warning" role="note">
              {provider.label} does not prove who sent a command: whoever has
              the command token can use any name. Every change is therefore
              confirmed in WeManageIt. Allow only your server's address, so that
              others cannot send commands.
            </p>
          )}
          {!provider.appOnly && d.confirmIn === "chat" && (
            <p className="warning" role="note">
              Whoever holds a linked chat account can then restart containers
              and run what the channels allow, without signing in to WeManageIt.
            </p>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={d.enabled}
              onChange={(e) => setD({ ...d, enabled: e.target.checked })}
            />
            Take Commands and Post Messages
          </label>
          {!tenant && provider.settings.includes("server") && (
            <label className="check">
              <input
                type="checkbox"
                checked={d.allowPrivate}
                onChange={(e) => setD({ ...d, allowPrivate: e.target.checked })}
              />
              The server has a private address
            </label>
          )}
          <h3>Allowed Channels</h3>
          <HelpTip as="p" doc="chatops">
            Commands are taken from these channels only. Send whoami in a
            channel to learn its ID.
          </HelpTip>
          {d.channels.map((c, i) => (
            <fieldset key={i} className="chatops-channel">
              <legend>{c.name || c.channel || "New Channel"}</legend>
              <div className="form-grid">
                <Field label="Channel ID">
                  <input
                    required
                    value={c.channel}
                    onChange={(e) => channel(i, { channel: e.target.value })}
                  />
                </Field>
                <Field label="Name">
                  <input
                    maxLength={80}
                    value={c.name}
                    onChange={(e) => channel(i, { name: e.target.value })}
                  />
                </Field>
              </div>
              <div
                className="chatops-commands"
                role="group"
                aria-label={"Commands allowed in " + (c.name || "this channel")}
              >
                {data.groups.map((g) => (
                  <label className="check" key={g}>
                    <input
                      type="checkbox"
                      checked={c.commands.includes(g)}
                      onChange={(e) =>
                        channel(i, {
                          commands: toggle(c.commands, g, e.target.checked),
                        })
                      }
                    />
                    {groupName(g)}
                  </label>
                ))}
              </div>
              {c.commands.includes("run") && (
                <Field
                  label="Actions and Procedures It May Run"
                  hint="Hold Ctrl or Command to choose several."
                  keepHint
                >
                  <select
                    multiple
                    size={Math.min(6, Math.max(2, items.length))}
                    value={c.runnable}
                    onChange={(e) =>
                      channel(i, {
                        runnable: [...e.target.selectedOptions].map(
                          (o) => o.value,
                        ),
                      })
                    }
                  >
                    {items.map((x) => (
                      <option key={x.id} value={x.id}>
                        {x.name} (
                        {x.id.startsWith("action:") ? "Action" : "Procedure"})
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              <button
                type="button"
                className="destructive"
                aria-label={
                  "Remove channel " + (c.name || c.channel || String(i + 1))
                }
                onClick={() =>
                  setD({
                    ...d,
                    channels: d.channels.filter((_, n) => n !== i),
                  })
                }
              >
                <Trash2 size={15} aria-hidden="true" /> Remove Channel
              </button>
            </fieldset>
          ))}
          <button
            type="button"
            onClick={() =>
              setD({
                ...d,
                channels: [
                  ...d.channels,
                  {
                    channel: "",
                    name: "",
                    commands: data.groups.filter((g) =>
                      ["status", "alerts", "oncall"].includes(g),
                    ),
                    runnable: [],
                  },
                ],
              })
            }
          >
            <Plus size={15} aria-hidden="true" /> Add Channel
          </button>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary">Save Connection</button>
          </div>
        </fieldset>
      </form>
    </Modal>
  );
}
