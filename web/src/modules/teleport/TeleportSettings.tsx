import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { DoorOpen, Plus, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  tabKeys,
  Ago,
  Facts,
  Status,
  type Tone,
} from "../../components/workspace";
import {
  matchLabels,
  useForLabels,
  type TeleportConnection,
  type TeleportConnectionInput,
  type TeleportNode,
  type TeleportRule,
  type TeleportSetup,
  type UseFor,
} from "./types";
import { HelpTip } from "../../components/HelpTip";

const states: Record<TeleportConnection["state"], [Tone, string]> = {
  connected: ["good", "Connected"],
  unreachable: ["bad", "Unreachable"],
  "identity-expiring": ["warn", "Identity expiring"],
  checking: ["unknown", "Checking"],
  disconnected: ["neutral", "Disconnected"],
};

const useKey: Record<
  UseFor,
  "useServers" | "useTerminals" | "useRequests" | "useEvents"
> = {
  servers: "useServers",
  terminals: "useTerminals",
  requests: "useRequests",
  events: "useEvents",
};

// TeleportSettings connects Teleport clusters: an optional access path for
// Server terminals, access requests in Approvals and Teleport's audit log in
// Audit and Observe. Nothing else depends on it.
export function TeleportSettings() {
  const [list, setList] = useState<TeleportConnection[] | null>(null),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<TeleportConnection | "new" | null>(null),
    [nodesOf, setNodesOf] = useState<TeleportConnection | null>(null),
    [rulesOf, setRulesOf] = useState<TeleportConnection | null>(null),
    [busy, setBusy] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await api<TeleportConnection[]>("/teleport/connections"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/teleport/connections"], load);
  async function act(
    c: TeleportConnection,
    action: "disconnect" | "reconnect",
  ) {
    setBusy(c.id);
    setError("");
    try {
      await api(`/teleport/connections/${c.id}/${action}`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <section className="panel teleport-panel" aria-labelledby="teleport-title">
      <div className="encryption-head">
        <h3 id="teleport-title">
          <DoorOpen size={20} />
          Teleport
        </h3>
        <button type="button" onClick={() => setEditing("new")}>
          <Plus size={16} aria-hidden="true" />
          Connect Cluster
        </button>
      </div>
      <HelpTip doc="teleport" className="muted">
        Optional. Use Teleport for terminals, access requests and its audit log.
      </HelpTip>
      <ErrorBox error={error} />
      {list === null ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : list.length === 0 ? (
        <p className="muted">No Teleport cluster is connected.</p>
      ) : (
        <ul className="teleport-connections">
          {list.map((c) => {
            const [tone, label] = states[c.state];
            const refused = useForLabels.filter(
              ([k]) => c[useKey[k]] && c.checks[k],
            );
            return (
              <li key={c.id}>
                <div className="encryption-check-head">
                  <strong>{c.name}</strong>
                  <Status tone={tone}>{label}</Status>
                </div>
                <Facts
                  items={[
                    ["Cluster", c.cluster || c.proxyAddress],
                    ["Version", c.version],
                    ["Identity", c.identityUser],
                    [
                      "Identity expires",
                      c.identityExpires ? <Ago at={c.identityExpires} /> : "",
                    ],
                    [
                      "Nodes",
                      c.useServers
                        ? `${c.mappedNodes} of ${c.nodes} matched to Servers`
                        : undefined,
                    ],
                    [
                      "Not yet applied",
                      c.pendingApply ? String(c.pendingApply) : undefined,
                    ],
                    [
                      "Newest audit event",
                      c.useEvents ? (
                        c.lastEventAt ? (
                          <Ago at={c.lastEventAt} />
                        ) : (
                          "None yet"
                        )
                      ) : undefined,
                    ],
                  ]}
                />
                {c.lastError && c.state !== "disconnected" && (
                  <p className="error-text">{c.lastError}</p>
                )}
                {refused.map(([k, name]) => (
                  <p key={k} className="muted small">
                    {name}: {c.checks[k]}
                  </p>
                ))}
                <div className="form-actions">
                  <button type="button" onClick={() => setEditing(c)}>
                    Edit
                  </button>
                  {c.useServers && (
                    <button type="button" onClick={() => setNodesOf(c)}>
                      Nodes
                      {c.unmatched > 0 && ` (${c.unmatched} unmatched)`}
                    </button>
                  )}
                  {c.useRequests && (
                    <button type="button" onClick={() => setRulesOf(c)}>
                      Approval Rules
                    </button>
                  )}
                  <button
                    type="button"
                    disabled={busy === c.id}
                    onClick={() =>
                      void act(
                        c,
                        c.state === "disconnected" ? "reconnect" : "disconnect",
                      )
                    }
                  >
                    {c.state === "disconnected" ? "Reconnect" : "Disconnect"}
                  </button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      {editing && (
        <ConnectionDialog
          connection={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {nodesOf && (
        <NodesDialog connection={nodesOf} onClose={() => setNodesOf(null)} />
      )}
      {rulesOf && (
        <RulesDialog connection={rulesOf} onClose={() => setRulesOf(null)} />
      )}
    </section>
  );
}

function blank(): TeleportConnectionInput {
  return {
    name: "",
    proxyAddress: "",
    identityMode: "tbot",
    identityPath: "/var/lib/wemanageit/tbot/identity",
    identity: "",
    approvalWorkspace: "",
    useServers: true,
    useTerminals: false,
    useRequests: false,
    useEvents: false,
    connectAs: "user",
    userMapping: "email",
    serviceLogins: [],
    defaultApprovers: [],
    auditLevel: "curated",
  };
}

function ConnectionDialog({
  connection,
  onClose,
  onSaved,
}: {
  connection: TeleportConnection | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<TeleportConnectionInput>(() =>
      connection ? { ...connection, identity: "" } : blank(),
    ),
    [current, setCurrent] = useState(connection),
    [setup, setSetup] = useState<TeleportSetup | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const touched = useRef(false);
  const edit = (patch: Partial<TeleportConnectionInput>) => {
    touched.current = true;
    setForm((f) => ({ ...f, ...patch }));
  };
  // The connection's state and checks stay current while the dialog is open.
  const reload = useCallback(async () => {
    if (!connection) return;
    const c = await api<TeleportConnection>(
      "/teleport/connections/" + connection.id,
    );
    setCurrent(c);
    if (!touched.current) setForm({ ...c, identity: "" });
  }, [connection]);
  const { stale } = useLive(
    connection ? ["api:/teleport/connections/" + connection.id] : [],
    reload,
    { dirty: () => touched.current },
  );
  useEffect(() => {
    const t = setTimeout(() => {
      void api<TeleportSetup>(
        "/teleport/setup?proxy=" + encodeURIComponent(form.proxyAddress),
      )
        .then(setSetup)
        .catch(() => undefined);
    }, 300);
    return () => clearTimeout(t);
  }, [form.proxyAddress]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        connection
          ? "/teleport/connections/" + connection.id
          : "/teleport/connections",
        connection ? "PUT" : "POST",
        form,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function upload(file: File | undefined) {
    if (!file) return;
    edit({ identity: await file.text() });
  }
  return (
    <Modal
      title={
        connection ? "Edit Teleport Connection" : "Connect Teleport Cluster"
      }
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        {stale && (
          <p className="muted" role="status">
            The connection changed.{" "}
            <button
              type="button"
              className="text-button"
              onClick={() => {
                touched.current = false;
                void reload();
              }}
            >
              Reload
            </button>
          </p>
        )}
        <Field label="Name">
          <input
            value={form.name}
            maxLength={80}
            required
            onChange={(e) => edit({ name: e.target.value })}
          />
        </Field>
        <Field
          label="Proxy address"
          hint="Teleport's web proxy, such as teleport.example.org:443."
        >
          <input
            value={form.proxyAddress}
            required
            onChange={(e) => edit({ proxyAddress: e.target.value })}
          />
        </Field>
        <fieldset className="terminal-choice">
          <legend>Identity</legend>
          <label>
            <input
              type="radio"
              checked={form.identityMode === "tbot"}
              onChange={() => edit({ identityMode: "tbot" })}
            />
            From tbot (recommended; renewed automatically)
          </label>
          <label>
            <input
              type="radio"
              checked={form.identityMode === "file"}
              onChange={() => edit({ identityMode: "file" })}
            />
            Uploaded identity file
          </label>
        </fieldset>
        {form.identityMode === "tbot" ? (
          <Field
            helpDoc="teleport"
            label="Identity path"
            hint="Where tbot writes the identity, on Core's machine or in its container."
          >
            <input
              value={form.identityPath}
              required
              onChange={(e) => edit({ identityPath: e.target.value })}
            />
          </Field>
        ) : (
          <Field
            helpDoc="teleport"
            label="Identity file"
            hint={
              connection?.hasIdentity
                ? "An identity is stored and never shown. Choose a file to replace it."
                : "Made with tctl auth sign. Stored encrypted and never shown again."
            }
          >
            <input
              type="file"
              required={!connection?.hasIdentity}
              onChange={(e) => void upload(e.target.files?.[0])}
            />
          </Field>
        )}
        <fieldset className="restriction-list">
          <legend>Use For</legend>
          {useForLabels.map(([k, label, hint]) => {
            const why = current?.checks[k];
            return (
              <label className="check" key={k}>
                <input
                  type="checkbox"
                  checked={!!form[useKey[k]]}
                  onChange={(e) => edit({ [useKey[k]]: e.target.checked })}
                />
                <span>
                  {label}
                  <HelpTip as="small" doc="teleport" keep={!!why}>
                    {why ? why : hint}
                  </HelpTip>
                </span>
              </label>
            );
          })}
        </fieldset>
        {form.useTerminals && (
          <>
            <Field
              helpDoc="teleport"
              label="Connect as"
              hint="As the signed-in user impersonates each person's own Teleport user, so Teleport's roles and recordings name them."
            >
              <select
                value={form.connectAs}
                onChange={(e) =>
                  edit({
                    connectAs: e.target
                      .value as TeleportConnection["connectAs"],
                  })
                }
              >
                <option value="user">As the Signed-In User</option>
                <option value="wemanageit">As WeManageIt</option>
                <option value="both">Either, Chosen per Terminal</option>
              </select>
            </Field>
            <Field
              helpDoc="teleport"
              label="Match users by"
              hint="How a WeManageIt account finds its Teleport user."
            >
              <select
                value={form.userMapping}
                onChange={(e) =>
                  edit({
                    userMapping: e.target
                      .value as TeleportConnection["userMapping"],
                  })
                }
              >
                <option value="email">Email</option>
                <option value="username">Username</option>
              </select>
            </Field>
            {form.connectAs !== "user" && (
              <Field
                label="Service logins"
                hint="Comma-separated logins, such as deploy."
              >
                <input
                  value={form.serviceLogins.join(", ")}
                  onChange={(e) =>
                    edit({
                      serviceLogins: e.target.value
                        .split(",")
                        .map((s) => s.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
            )}
          </>
        )}
        {form.useRequests && (
          <Field
            label="Default approvers"
            hint="Comma-separated group names. Empty: administrators."
          >
            <input
              value={form.defaultApprovers.join(", ")}
              onChange={(e) =>
                edit({
                  defaultApprovers: e.target.value
                    .split(",")
                    .map((s) => s.trim())
                    .filter(Boolean),
                })
              }
            />
          </Field>
        )}
        {form.useEvents && (
          <Field
            helpDoc="teleport"
            label="Audit"
            hint="Every event goes to Observe; this picks what also goes to Audit."
          >
            <select
              value={form.auditLevel}
              onChange={(e) =>
                edit({
                  auditLevel: e.target
                    .value as TeleportConnection["auditLevel"],
                })
              }
            >
              <option value="curated">
                Sign-ins, Sessions and Access Changes
              </option>
              <option value="all">All Events</option>
              <option value="none">None</option>
            </select>
          </Field>
        )}
        {setup && <SetupSteps setup={setup} />}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {connection ? "Save" : "Connect"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SetupSteps({ setup }: { setup: TeleportSetup }) {
  const [tab, setTab] = useState<"compose" | "systemd" | "helm">("compose");
  return (
    <details className="teleport-setup">
      <summary>Set Up Teleport for WeManageIt</summary>
      <ol>
        <li>
          Create the <code>wemanageit</code> role:
          <pre className="mono">{setup.role}</pre>
        </li>
        <li>
          Create a bot that holds it:
          <pre className="mono">{setup.botCommand}</pre>
        </li>
        <li>
          Run tbot next to Core with this configuration; it writes the identity
          to <code>{setup.identityPath}</code>:
          <pre className="mono">{setup.tbotConfig}</pre>
          <div className="tabs" role="tablist" aria-label="tbot configuration">
            {(
              [
                ["compose", "Compose"],
                ["systemd", "Systemd"],
                ["helm", "Helm"],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                type="button"
                role="tab"
                aria-selected={tab === k}
                tabIndex={tab === k ? 0 : -1}
                onKeyDown={tabKeys}
                className={tab === k ? "active" : ""}
                onClick={() => setTab(k)}
              >
                {label}
              </button>
            ))}
          </div>
          <pre className="mono">{setup[tab]}</pre>
        </li>
      </ol>
    </details>
  );
}

function NodesDialog({
  connection,
  onClose,
}: {
  connection: TeleportConnection;
  onClose: () => void;
}) {
  const [nodes, setNodes] = useState<TeleportNode[] | null>(null),
    [servers, setServers] = useState<Environment[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState("");
  const base = "/teleport/connections/" + connection.id + "/nodes";
  const load = useCallback(async () => {
    try {
      setNodes(await api<TeleportNode[]>(base));
    } catch (e) {
      setError(message(e));
    }
  }, [base]);
  useEffect(() => {
    void load();
    void api<Environment[]>("/environments")
      .then((l) => setServers(l.filter((e) => e.kind === "docker")))
      .catch(() => undefined);
  }, [load]);
  useLive(["api:/teleport/connections/" + connection.id, "api:/servers"], load);
  async function map(n: TeleportNode, serverId: string | null) {
    setBusy(n.id);
    setError("");
    try {
      const path = base + "/" + encodeURIComponent(n.id);
      if (serverId === null) await api(path, "DELETE");
      else await api(path, "PUT", { serverId });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <Modal title={"Nodes · " + connection.name} onClose={onClose} wide>
      <HelpTip doc="teleport" className="muted">
        Nodes match a Server by the <code>wemanageit/server</code> label, then
        by host name, then by address. Map one by hand to override that.
      </HelpTip>
      <ErrorBox error={error} />
      {nodes === null ? (
        <LoadingPlaceholder label="Loading…" />
      ) : nodes.length === 0 ? (
        <p className="muted">Teleport lists no nodes this identity can see.</p>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>Node</th>
              <th>Address</th>
              <th>Server</th>
              <th>Match</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {nodes.map((n) => (
              <tr key={n.id} className={n.goneAt ? "muted" : ""}>
                <td>
                  {n.hostname}
                  {n.goneAt && (
                    <small>
                      {" "}
                      · gone <Ago at={n.goneAt} />
                    </small>
                  )}
                </td>
                <td>{n.addr || "—"}</td>
                <td>
                  <select
                    aria-label={"Server for " + n.hostname}
                    value={n.serverId}
                    disabled={busy === n.id}
                    onChange={(e) => void map(n, e.target.value)}
                  >
                    <option value="">No Server</option>
                    {servers.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                </td>
                <td>
                  {matchLabels[n.match]}
                  {n.match === "ambiguous" && ` (${n.candidates})`}
                </td>
                <td>
                  {n.manual && (
                    <button
                      type="button"
                      className="text-button"
                      disabled={busy === n.id}
                      onClick={() => void map(n, null)}
                    >
                      Match Automatically
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

function RulesDialog({
  connection,
  onClose,
}: {
  connection: TeleportConnection;
  onClose: () => void;
}) {
  const [rules, setRules] = useState<TeleportRule[] | null>(null),
    [groups, setGroups] = useState<string[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const touched = useRef(false);
  const path = "/teleport/connections/" + connection.id + "/rules";
  const load = useCallback(async () => {
    setRules(await api<TeleportRule[]>(path));
  }, [path]);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
    if (connection.approvalWorkspace)
      void api<{ name: string }[]>(
        "/workspaces/" + connection.approvalWorkspace + "/groups",
      )
        .then((l) => setGroups(l.map((g) => g.name)))
        .catch(() => undefined);
  }, [load, connection.approvalWorkspace]);
  const { stale } = useLive(["api:" + path], load, {
    dirty: () => touched.current,
  });
  const edit = (next: TeleportRule[]) => {
    touched.current = true;
    setRules(next);
  };
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setRules(await api<TeleportRule[]>(path, "PUT", rules));
      touched.current = false;
      setNotice("Approval Rules saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Approval Rules · " + connection.name} onClose={onClose} wide>
      <form onSubmit={save}>
        <HelpTip doc="teleport" className="muted">
          The first rule that fits a requested role or resource (such as{" "}
          <code>prod-*</code>) names the groups that approve it.
        </HelpTip>
        {stale && (
          <p className="muted" role="status">
            The rules changed.{" "}
            <button
              type="button"
              className="text-button"
              onClick={() => {
                touched.current = false;
                void load();
              }}
            >
              Reload
            </button>
          </p>
        )}
        {rules === null ? (
          <LoadingPlaceholder label="Loading…" />
        ) : (
          <>
            {rules.length === 0 && (
              <p className="muted">No rules: the default approvers answer.</p>
            )}
            {rules.map((r, i) => (
              <div key={i} className="teleport-rule">
                <Field label="Match">
                  <input
                    value={r.match}
                    required
                    onChange={(e) =>
                      edit(
                        rules.map((x, j) =>
                          j === i ? { ...x, match: e.target.value } : x,
                        ),
                      )
                    }
                  />
                </Field>
                <Field
                  helpDoc="teleport"
                  label="Groups"
                  hint={
                    groups.length
                      ? "Comma-separated: " + groups.join(", ")
                      : "Comma-separated group names"
                  }
                >
                  <input
                    value={r.groups.join(", ")}
                    required
                    onChange={(e) =>
                      edit(
                        rules.map((x, j) =>
                          j === i
                            ? {
                                ...x,
                                groups: e.target.value
                                  .split(",")
                                  .map((s) => s.trim())
                                  .filter(Boolean),
                              }
                            : x,
                        ),
                      )
                    }
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={r.suggestedOnly}
                    onChange={(e) =>
                      edit(
                        rules.map((x, j) =>
                          j === i
                            ? { ...x, suggestedOnly: e.target.checked }
                            : x,
                        ),
                      )
                    }
                  />
                  <span>Only suggested reviewers</span>
                </label>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={"Remove rule " + (r.match || i + 1)}
                  onClick={() => edit(rules.filter((_, j) => j !== i))}
                >
                  <Trash2 size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                edit([
                  ...rules,
                  { match: "", groups: [], suggestedOnly: false },
                ])
              }
            >
              <Plus size={16} aria-hidden="true" />
              Add Rule
            </button>
          </>
        )}
        {notice && (
          <p className="muted" role="status">
            {notice}
          </p>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button className="primary" disabled={busy || rules === null}>
            Save Rules
          </button>
        </div>
      </form>
    </Modal>
  );
}
