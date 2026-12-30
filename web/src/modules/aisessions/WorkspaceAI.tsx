// AI in This Workspace: whether AI Sessions are shown, and which models,
// tools, integrations and skills they use here.
import { useEffect, useState } from "react";
import { ArrowLeft, Plus, Save, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { CredentialPicker, useCredentials } from "../connections/Credentials";
import { modelTypes } from "../flows/builder/AIBuild";
import type { NodeSpec } from "../flows/builder/graph";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import { useAISettings, type AISettings, type Server, type Skill } from "./api";
import "../connections/connections.css";
import "./aisessions.css";

const applies: Record<Skill["applies"], string> = {
  always: "Always",
  script: "Scripts",
  flow: "Flows",
  app: "Apps",
  asked: "When it fits the work",
};

const allowed = (s: Server) =>
  s.tools.length
    ? `${s.tools.length} ${s.count ? `of ${s.count} ` : ""}allowed`
    : s.exclude.length
      ? `All, except ${s.exclude.length}`
      : "All";

type Tool = { name: string; description: string; readOnly: boolean };

// ServerForm adds an MCP server or changes which of its tools are offered.
function ServerForm({
  workspaceId,
  server,
  onClose,
  onSave,
  onRemove,
}: {
  workspaceId: string;
  server: Server | null;
  onClose: () => void;
  onSave: (s: Server) => void;
  onRemove?: () => void;
}) {
  const [s, setS] = useState<Server>(
      server ?? { name: "", url: "", tools: [], exclude: [], count: 0 },
    ),
    [mode, setMode] = useState<"all" | "only" | "except">(
      server?.tools.length ? "only" : server?.exclude.length ? "except" : "all",
    ),
    [tools, setTools] = useState<Tool[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const picked = mode === "only" ? s.tools : s.exclude;
  const pick = (list: string[]) =>
    setS({
      ...s,
      tools: mode === "only" ? list : [],
      exclude: mode === "except" ? list : [],
    });
  async function load() {
    setBusy(true);
    setError("");
    try {
      const list = await api<Tool[]>("/ai-sessions/settings/tools", "POST", {
        workspaceId,
        url: s.url,
        ...(s.credential ? { credential: s.credential } : {}),
      });
      setTools(list);
      setS((now) => ({ ...now, count: list.length }));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (server) void load();
  }, []);
  // Tools chosen earlier stay listed when the server no longer has them.
  const names = [
    ...(tools ?? []),
    ...picked
      .filter((n) => !tools?.some((t) => t.name === n))
      .map((name) => ({ name, description: "", readOnly: false })),
  ];
  return (
    <Modal
      title={server ? "Tools of " + server.name : "Add Server"}
      onClose={onClose}
      medium
    >
      <form
        className="ais-new"
        onSubmit={(e) => {
          e.preventDefault();
          if (mode !== "all" && !picked.length)
            return setError("Choose at least one tool, or offer all of them");
          onSave({
            ...s,
            name: s.name.trim(),
            url: s.url.trim(),
            tools: mode === "only" ? s.tools : [],
            exclude: mode === "except" ? s.exclude : [],
          });
        }}
      >
        <div className="form-grid">
          <Field label="Name">
            <input
              value={s.name}
              maxLength={80}
              required
              onChange={(e) => setS({ ...s, name: e.target.value })}
            />
          </Field>
          <Field label="Address">
            <input
              type="url"
              value={s.url}
              required
              placeholder="https://mcp.example.com/mcp"
              onChange={(e) => {
                setS({ ...s, url: e.target.value });
                setTools(null);
              }}
            />
          </Field>
        </div>
        <CredentialPicker
          workspaceId={workspaceId}
          value={s.credential ?? ""}
          onChange={(credential) => {
            setS({ ...s, credential: credential || undefined });
            setTools(null);
          }}
          id="ais-server-credential"
          label="Credential (optional)"
        />
        <Field label="Tools">
          <select
            value={mode}
            onChange={(e) => {
              const next = e.target.value as typeof mode;
              setMode(next);
              setS({ ...s, tools: [], exclude: [] });
            }}
          >
            <option value="all">All</option>
            <option value="only">Only the ones chosen</option>
            <option value="except">All except the ones chosen</option>
          </select>
        </Field>
        {mode !== "all" && (
          <>
            {!tools && (
              <button
                type="button"
                disabled={busy || !s.url}
                onClick={() => void load()}
              >
                {busy ? "Reading Tools…" : "Read Tools From the Server"}
              </button>
            )}
            {names.length > 0 && (
              <fieldset className="ais-skills ais-tools">
                <legend>
                  {mode === "only" ? "Tools to Offer" : "Tools to Leave Out"}
                </legend>
                {names.map((t) => (
                  <label className="check" key={t.name}>
                    <input
                      type="checkbox"
                      checked={picked.includes(t.name)}
                      onChange={(e) =>
                        pick(
                          e.target.checked
                            ? [...picked, t.name]
                            : picked.filter((n) => n !== t.name),
                        )
                      }
                    />
                    <span>
                      <code>{t.name}</code>
                      {t.readOnly && <span className="tag">Reads only</span>}
                      {t.description && (
                        <span className="muted"> {t.description}</span>
                      )}
                    </span>
                  </label>
                ))}
              </fieldset>
            )}
          </>
        )}
        <ErrorBox error={error} stay />
        <div className="form-actions">
          {onRemove && (
            <button type="button" className="danger" onClick={onRemove}>
              <Trash2 size={16} aria-hidden="true" /> Remove Server
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Use These</button>
        </div>
      </form>
    </Modal>
  );
}

function SkillForm({
  workspaceId,
  skill,
  onClose,
  onSaved,
}: {
  workspaceId: string;
  skill: Skill | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(skill?.name ?? ""),
    [description, setDescription] = useState(skill?.description ?? ""),
    [when, setWhen] = useState<Skill["applies"]>(skill?.applies ?? "always"),
    [content, setContent] = useState(skill?.content ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function send(work: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await work();
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={skill ? "Edit Skill" : "New Skill"} onClose={onClose} medium>
      <form
        className="ais-new"
        onSubmit={(e) => {
          e.preventDefault();
          const body = {
            workspaceId,
            name: name.trim(),
            description: description.trim(),
            applies: when,
            content,
            version: skill?.version ?? 0,
          };
          void send(() =>
            skill
              ? api("/ai-sessions/skills/" + skill.id, "PUT", body)
              : api("/ai-sessions/skills", "POST", body),
          );
        }}
      >
        <div className="form-grid">
          <Field label="Name">
            <input
              value={name}
              maxLength={80}
              required
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="When">
            <select
              value={when}
              onChange={(e) => setWhen(e.target.value as Skill["applies"])}
            >
              {Object.entries(applies).map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field
          label="Description"
          required={when === "asked"}
          hint="Says what it is for; the model reads the skill when this fits the work."
          keepHint
        >
          <input
            value={description}
            maxLength={500}
            required={when === "asked"}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label="Instructions">
          <textarea
            rows={12}
            required
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} stay />
        <div className="form-actions">
          {skill && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={async () => {
                if (
                  await confirmAction({
                    title: `Delete the Skill “${skill.name}”?`,
                    body: "Sessions no longer read it.",
                    confirmLabel: "Delete Skill",
                    danger: true,
                  })
                )
                  void send(() =>
                    api(`/ai-sessions/skills/${skill.id}/archive`, "POST"),
                  );
              }}
            >
              <Trash2 size={16} aria-hidden="true" /> Delete
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Skill
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ModelCredentials picks which of the workspace's model Credentials
// sessions offer; none picked offers them all.
function ModelCredentials({
  workspaceId,
  value,
  disabled,
  onChange,
}: {
  workspaceId: string;
  value: string[];
  disabled: boolean;
  onChange: (ids: string[]) => void;
}) {
  const [types, setTypes] = useState<string[]>(["ai_anthropic"]);
  useEffect(() => {
    api<NodeSpec[]>("/flows/node-types")
      .then((l) => {
        const t = modelTypes(Object.fromEntries(l.map((s) => [s.type, s])));
        if (t.length) setTypes(t);
      })
      .catch(() => undefined);
  }, []);
  const { list, error } = useCredentials(workspaceId, types);
  const all = (list?.credentials ?? []).filter(
    (c) => c.access !== "read" || value.includes(c.id),
  );
  return (
    <fieldset className="ais-skills">
      <legend>Model Credentials</legend>
      <ErrorBox error={error} stay />
      {list && !all.length && (
        <p className="muted">
          This workspace has no model Credential yet. Add one under Connections.
        </p>
      )}
      {all.length > 0 && !value.length && (
        <p className="muted">None chosen: sessions offer all of them.</p>
      )}
      {all.map((c) => (
        <label className="check" key={c.id}>
          <input
            type="checkbox"
            disabled={disabled}
            checked={value.includes(c.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...value, c.id]
                  : value.filter((x) => x !== c.id),
              )
            }
          />
          <span>{c.name}</span>
        </label>
      ))}
    </fieldset>
  );
}

function Check({
  label,
  help,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  help: string;
  checked: boolean;
  disabled: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="check ais-check">
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        <b>{label}</b>
        <span className="muted">{help}</span>
      </span>
    </label>
  );
}

export default function WorkspaceAI({
  workspace,
  onBack,
}: {
  workspace: Workspace;
  onBack: () => void;
}) {
  const { settings, error, reload } = useAISettings(workspace.id);
  const [form, setForm] = useState<AISettings | null>(null),
    [problem, setProblem] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    // The index of the server being changed; -1 adds one.
    [server, setServer] = useState<number | null>(null),
    [skill, setSkill] = useState<Skill | "new" | null>(null);
  // Another person's save does not throw away what is being typed here:
  // saving then says that the settings changed.
  useEffect(() => {
    if (settings) setForm((f) => (f && notice === "" ? f : settings));
  }, [settings]);
  const set = (p: Partial<AISettings>) => {
    setNotice("");
    setForm((f) => f && { ...f, ...p });
  };
  const locked = !form?.mayChange;
  async function save() {
    if (!form) return;
    setBusy(true);
    setProblem("");
    try {
      const out = await api<AISettings>("/ai-sessions/settings", "PUT", {
        workspaceId: workspace.id,
        shown: form.shown,
        credentials: form.credentials,
        tokens: form.tokens,
        preview: form.preview,
        readWorkspace: form.readWorkspace,
        webSearch: form.webSearch,
        servers: form.servers,
        version: form.version,
      });
      setForm(out);
      setNotice("Settings saved.");
    } catch (e) {
      setProblem(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <button type="button" className="text-button" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Workspace Settings
      </button>
      <WorkspaceTitle
        workspace={workspace}
        title="AI in This Workspace"
        helpDoc="ai-sessions"
        description="What AI Sessions may use here. Agents in Flows keep their own settings."
        action={
          form?.mayChange ? (
            <Button
              className="primary"
              busyLabel="Saving…"
              disabled={busy}
              onClick={() => save()}
            >
              <Save size={16} aria-hidden="true" /> Save
            </Button>
          ) : undefined
        }
      />
      <ErrorBox error={problem || error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {!form ? (
        !error && <LoadingPlaceholder label="Loading settings…" />
      ) : (
        <div className="workspace-settings">
          {form.follows && (
            <p className="notice">
              This workspace is a fork and follows the settings of{" "}
              {form.follows}.
            </p>
          )}
          <section className="panel ais-settings" aria-label="AI Sessions">
            <h3>AI Sessions</h3>
            <Check
              label="Show AI Sessions"
              help="Developers and Admins of this workspace may start them. Turned off, the page and the AI panel disappear; sessions are kept."
              checked={form.shown}
              disabled={locked}
              onChange={(shown) => set({ shown })}
            />
            <ModelCredentials
              workspaceId={workspace.id}
              value={form.credentials}
              disabled={locked}
              onChange={(credentials) => set({ credentials })}
            />
            <Field
              label="Tokens per Session"
              hint="A session stops when it has used this many."
              keepHint
            >
              <input
                type="number"
                min={1000}
                max={1000000000}
                value={form.tokens}
                disabled={locked}
                onChange={(e) => set({ tokens: Number(e.target.value) })}
              />
            </Field>
          </section>
          <section className="panel ais-settings" aria-label="Tools">
            <h3>Tools</h3>
            <HelpTip doc="ai-sessions" className="muted small">
              A session always reads and changes its own draft. These are extra.
            </HelpTip>
            <Check
              label="Run Preview Jobs"
              help="Tests scripts, flows and backends as the person, with a five minute limit."
              checked={form.preview}
              disabled={locked}
              onChange={(preview) => set({ preview })}
            />
            <Check
              label="Read This Workspace"
              help="Scripts, flows, resources by name and type; never a secret."
              checked={form.readWorkspace}
              disabled={locked}
              onChange={(readWorkspace) => set({ readWorkspace })}
            />
            <Check
              label="Web Search"
              help="Where the provider offers it."
              checked={form.webSearch}
              disabled={locked}
              onChange={(webSearch) => set({ webSearch })}
            />
          </section>
          <section className="panel" aria-label="Integrations">
            <div className="ais-row">
              <div>
                <h3>Integrations</h3>
                <p className="muted">
                  MCP servers whose tools sessions here may call.
                </p>
              </div>
              {!locked && (
                <button type="button" onClick={() => setServer(-1)}>
                  <Plus size={16} aria-hidden="true" /> Add Server
                </button>
              )}
            </div>
            {form.servers.length > 0 && (
              <TableWrap>
                <table aria-label="MCP servers">
                  <thead>
                    <tr>
                      <th>Server</th>
                      <th>Tools</th>
                      <th aria-label="Actions" />
                    </tr>
                  </thead>
                  <tbody>
                    {form.servers.map((s, i) => (
                      <tr key={s.name}>
                        <td>{s.name}</td>
                        <td>{allowed(s)}</td>
                        <td>
                          {!locked && (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setServer(i)}
                            >
                              Choose Tools
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </section>
          <section className="panel" aria-label="Skills">
            <div className="ais-row">
              <div>
                <h3>Skills</h3>
                <p className="muted">
                  Instructions a session reads when they fit the work.
                </p>
              </div>
              {!locked && (
                <button type="button" onClick={() => setSkill("new")}>
                  <Plus size={16} aria-hidden="true" /> New Skill
                </button>
              )}
            </div>
            {!!settings?.skills.length && (
              <TableWrap>
                <table aria-label="Skills">
                  <thead>
                    <tr>
                      <th>Skill</th>
                      <th>When</th>
                      <th>Changed</th>
                      <th aria-label="Actions" />
                    </tr>
                  </thead>
                  <tbody>
                    {settings.skills.map((k) => (
                      <tr key={k.id}>
                        <td>{k.name}</td>
                        <td>{applies[k.applies]}</td>
                        <td>
                          <Ago at={k.updatedAt} /> by {k.updatedBy}
                        </td>
                        <td>
                          {!locked && (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setSkill(k)}
                            >
                              Edit
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </section>
        </div>
      )}
      {server !== null && form && (
        <ServerForm
          workspaceId={workspace.id}
          server={form.servers[server] ?? null}
          onClose={() => setServer(null)}
          onSave={(s) => {
            set({
              servers:
                server < 0
                  ? [...form.servers, s]
                  : form.servers.map((x, i) => (i === server ? s : x)),
            });
            setServer(null);
          }}
          onRemove={
            server < 0
              ? undefined
              : () => {
                  set({
                    servers: form.servers.filter((_, i) => i !== server),
                  });
                  setServer(null);
                }
          }
        />
      )}
      {skill && (
        <SkillForm
          workspaceId={workspace.id}
          skill={skill === "new" ? null : skill}
          onClose={() => setSkill(null)}
          onSaved={() => {
            setSkill(null);
            void reload();
          }}
        />
      )}
    </>
  );
}
