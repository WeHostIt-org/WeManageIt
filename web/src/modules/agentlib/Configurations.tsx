import { useEffect, useMemo, useState } from "react";
import { FlaskConical, History, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { CredentialPicker } from "../connections/Credentials";
import { runState } from "../ai/AIEvaluations";
import { Param, SettingsPane } from "../flows/builder/NodeDetails";
import {
  AGENT,
  TOOLS_HANDLE,
  TOOL_HANDLE,
  addNode,
  canBeTool,
  shownParams,
  type Graph,
  type GraphNode,
  type NodeSpec,
} from "../flows/builder/graph";
import type { Workspace } from "../workspaces/shared";
import {
  toolsText,
  useLibrary,
  withoutTool,
  type AgentConfig,
  type SavedAgent,
} from "./library";
import type { LibraryTabProps } from "./SandboxTemplates";
import "../flows/builder/builder.css";

type Named = { id: string; name: string };

const blank: SavedAgent = {
  id: "",
  workspaceId: "",
  name: "",
  description: "",
  version: 0,
  config: { credential: "", parameters: {}, tools: [], edges: [] },
  usedBy: [],
  updatedAt: "",
  updatedBy: "",
};

export function Configurations({
  workspace,
  edit,
  adding,
  onAdded,
}: LibraryTabProps) {
  const { list, error, reload } = useLibrary("configurations", workspace.id);
  const [open, setOpen] = useState("");
  const shown = adding ? blank : (list?.find((a) => a.id === open) ?? null);
  return (
    <>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading configurations…" />
      ) : list.length === 0 && !adding ? (
        <Empty title="No Configurations Yet">
          <span className="help-text">
            A configuration is an agent's model, system prompt, limits and
            tools, kept in one place for every Flow that uses it. Add one here,
            or save it from an AI Agent in a Flow.
          </span>
        </Empty>
      ) : (
        list.length > 0 && (
          <TableWrap label="Configurations">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Model</th>
                  <th scope="col">Tools</th>
                  <th scope="col">Used By</th>
                  <th scope="col">Changed</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => (
                  <tr key={a.id} data-selected={a.id === open || undefined}>
                    <th scope="row" data-label="Name">
                      {a.name}
                      {a.description && (
                        <small className="muted al-sub">{a.description}</small>
                      )}
                    </th>
                    <td data-label="Model">
                      {String(a.config.parameters.model || "—")}
                    </td>
                    <td data-label="Tools">{toolsText(a.config)}</td>
                    <td data-label="Used By">
                      {a.usedBy.length === 0 ? (
                        <span className="muted">Not used</span>
                      ) : a.usedBy.length === 1 ? (
                        <a href={flowLink(a.usedBy[0].flowId)}>
                          {a.usedBy[0].name}
                        </a>
                      ) : (
                        `${a.usedBy.length} Flows`
                      )}
                    </td>
                    <td data-label="Changed">
                      <Ago at={a.updatedAt} />
                    </td>
                    <td data-label="Actions" className="row-actions">
                      <button
                        className="text-button"
                        aria-label={(edit ? "Edit " : "Open ") + a.name}
                        onClick={() => {
                          onAdded();
                          setOpen(a.id);
                        }}
                      >
                        {edit ? "Edit" : "Open"}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )
      )}
      {shown && (
        <ConfigurationForm
          key={shown.id || "new"}
          workspace={workspace}
          agent={shown}
          edit={edit}
          onClose={() => {
            onAdded();
            setOpen("");
          }}
          onSaved={(id) => {
            onAdded();
            setOpen(id);
            void reload();
          }}
        />
      )}
    </>
  );
}

const flowLink = (id: string) => "#Flows?flow=" + encodeURIComponent(id);

function ConfigurationForm({
  workspace,
  agent,
  edit,
  onClose,
  onSaved,
}: {
  workspace: Workspace;
  agent: SavedAgent;
  edit: boolean;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  // base is what the form was filled from, so a save elsewhere is noticed.
  const [base, setBase] = useState(agent),
    [name, setName] = useState(agent.name),
    [description, setDescription] = useState(agent.description),
    [config, setConfig] = useState<AgentConfig>(agent.config),
    [specs, setSpecs] = useState<Record<string, NodeSpec>>({}),
    [actions, setActions] = useState<Named[]>([]),
    [flows, setFlows] = useState<Named[]>([]),
    [options, setOptions] = useState(false),
    [tool, setTool] = useState(""),
    [dialog, setDialog] = useState<"" | "evaluate" | "versions">(""),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    const at = "?workspaceId=" + encodeURIComponent(workspace.id);
    api<NodeSpec[]>("/flows/node-types")
      .then((l) => setSpecs(Object.fromEntries(l.map((s) => [s.type, s]))))
      .catch((e) => setError(message(e)));
    api<Named[]>("/actions" + at)
      .then(setActions)
      .catch(() => {});
    api<Named[]>("/flows" + at)
      .then(setFlows)
      .catch(() => {});
  }, [workspace.id]);
  const dirty =
    name !== base.name ||
    description !== base.description ||
    JSON.stringify(config) !== JSON.stringify(base.config);
  const fill = (a: SavedAgent) => {
    setBase(a);
    setName(a.name);
    setDescription(a.description);
    setConfig(a.config);
  };
  useEffect(() => {
    if (agent.version > base.version && !dirty) fill(agent);
  }, [agent, base.version, dirty]);

  const spec = specs[AGENT];
  const params = config.parameters;
  // What a configuration gives is hidden on nodes that use one.
  const own = useMemo(
    () =>
      (spec?.parameters ?? []).filter((p) => p.showWhen?.configuration) ?? [],
    [spec],
  );
  const shown = shownParams(
    AGENT,
    { ...params, configuration: "" },
    spec?.parameters ?? [],
  ).filter((p) => own.includes(p));
  const setParam = (key: string, v: unknown) => {
    const next = { ...params };
    if (v === undefined || v === "") delete next[key];
    else next[key] = v;
    setConfig({ ...config, parameters: next });
  };
  // The configuration as a small Flow, for the tools' settings.
  const graph: Graph = useMemo(
    () => ({
      nodes: [
        {
          id: "agent",
          name: name || "Agent",
          type: AGENT,
          position: [0, 0],
          parameters: params,
          settings: {},
        },
        ...config.tools.map((t) => ({ ...t, settings: t.settings ?? {} })),
      ],
      edges: config.edges,
      settings: {},
    }),
    [config, name, params],
  );
  const param = (p: (typeof shown)[number]) => (
    <Param
      key={p.name}
      id={"al-p-" + p.name}
      spec={p}
      value={params[p.name]}
      actions={actions}
      flows={flows}
      onChange={(v) => setParam(p.name, v)}
    />
  );
  function addTool(type: string) {
    const r = addNode(graph, specs[type], [0, 0]);
    const node = r.graph.nodes.find((n) => n.id === r.id)!;
    setConfig({
      ...config,
      tools: [...config.tools, node],
      edges: [
        ...config.edges,
        {
          id: "tool_" + r.id,
          source: "agent",
          sourceHandle: TOOLS_HANDLE,
          target: r.id,
          targetHandle: TOOL_HANDLE,
        },
      ],
    });
    setTool(r.id);
  }
  async function send<T>(request: Promise<T>, done: (r: T) => void) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      done(await request);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = () => {
    const body = { name: name.trim(), description, config };
    void send(
      base.id
        ? api<SavedAgent>("/agent-library/configurations/" + base.id, "PUT", {
            ...body,
            version: base.version,
          })
        : api<SavedAgent>("/agent-library/configurations", "POST", {
            ...body,
            workspaceId: workspace.id,
          }),
      (a) => {
        fill(a);
        setNotice(`Saved as version ${a.version}.`);
        onSaved(a.id);
      },
    );
  };
  const groups = useMemo(() => {
    const out = new Map<string, NodeSpec[]>();
    for (const s of Object.values(specs))
      if (canBeTool({ type: s.type }, s) && s.plugin?.installed !== false) {
        const g = s.plugin?.name ?? titles[s.group] ?? s.group;
        out.set(g, [...(out.get(g) ?? []), s]);
      }
    return [...out].sort(([a], [b]) => a.localeCompare(b));
  }, [specs]);
  const editing = config.tools.find((t) => t.id === tool);

  return (
    <Panel
      title={base.id ? base.name : "New Configuration"}
      detail={
        base.id
          ? `Version ${base.version}. A Flow uses the newest version, or stays on the one you choose there.`
          : "Flows choose it by name on an AI Agent."
      }
      className="al-config"
      action={
        <span className="al-actions">
          {base.id && (
            <button type="button" onClick={() => setDialog("versions")}>
              <History size={16} aria-hidden="true" /> Versions
            </button>
          )}
          {base.id && edit && (
            <button type="button" onClick={() => setDialog("evaluate")}>
              <FlaskConical size={16} aria-hidden="true" /> Evaluate
            </button>
          )}
        </span>
      }
    >
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <ErrorBox error={error} />
        {agent.version > base.version && dirty && (
          <p className="notice" role="status">
            {agent.updatedBy} saved version {agent.version} meanwhile.{" "}
            <button
              type="button"
              className="link-button"
              onClick={() => fill(agent)}
            >
              Load It
            </button>
          </p>
        )}
        <fieldset className="al-fields" disabled={!edit}>
          <div className="al-grid">
            <Field label="Name">
              <input
                value={name}
                maxLength={80}
                required
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="Description">
              <input
                value={description}
                maxLength={300}
                onChange={(e) => setDescription(e.target.value)}
              />
            </Field>
            <CredentialPicker
              id="al-credential"
              label="Model Credential"
              workspaceId={workspace.id}
              types={spec?.credentials?.[0]?.types}
              value={config.credential}
              onChange={(credential) => setConfig({ ...config, credential })}
            />
            {shown.filter((p) => p.name === "model").map(param)}
          </div>
          <div className="nd-settings">
            {shown.filter((p) => p.name === "system").map(param)}
          </div>
          <div className="al-grid">
            {shown
              .filter(
                (p) => !p.advanced && p.name !== "model" && p.name !== "system",
              )
              .map(param)}
          </div>
          {shown.some((p) => p.advanced) && (
            <details
              open={options}
              onToggle={(e) => setOptions(e.currentTarget.open)}
            >
              <summary>Options</summary>
              <div className="al-grid">
                {shown.filter((p) => p.advanced).map(param)}
              </div>
            </details>
          )}
          <section aria-label="Tools" className="al-tools">
            <h3>Tools</h3>
            {config.tools.length === 0 ? (
              <p className="muted small">
                None yet. A tool is a Flow node the agent may call, such as an
                Action, a search or an MCP server.
              </p>
            ) : (
              <ul className="al-files">
                {config.tools.map((t) => {
                  const of = config.edges.find((e) => e.target === t.id);
                  const parent = config.tools.find((x) => x.id === of?.source);
                  return (
                    <li key={t.id}>
                      <span className="al-file">
                        <strong>{t.name}</strong>{" "}
                        <span className="muted">
                          {specs[t.type]?.title ?? t.type}
                          {parent && `, tool of ${parent.name}`}
                        </span>
                      </span>
                      <button
                        type="button"
                        className="text-button"
                        aria-label={(edit ? "Edit " : "Open ") + t.name}
                        onClick={() => setTool(t.id)}
                      >
                        {edit ? "Edit" : "Open"}
                      </button>
                      {edit && (
                        <button
                          type="button"
                          className="icon-button"
                          aria-label={"Remove " + t.name}
                          title="Remove"
                          onClick={() => setConfig(withoutTool(config, t.id))}
                        >
                          <Trash2 size={16} aria-hidden="true" />
                        </button>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
            {edit && (
              <select
                aria-label="Add a tool"
                value=""
                onChange={(e) => e.target.value && addTool(e.target.value)}
              >
                <option value="">Add a Tool…</option>
                {groups.map(([g, list]) => (
                  <optgroup key={g} label={g}>
                    {list.map((s) => (
                      <option key={s.type} value={s.type}>
                        {s.title}
                      </option>
                    ))}
                  </optgroup>
                ))}
              </select>
            )}
          </section>
        </fieldset>
        {notice && !dirty && (
          <p className="success" role="status">
            {notice}
          </p>
        )}
        <div className="form-actions">
          {base.id && edit && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                void send(
                  api(
                    `/agent-library/configurations/${base.id}/archive`,
                    "POST",
                  ),
                  () => onSaved(""),
                )
              }
            >
              Remove Configuration
            </button>
          )}
          <button type="button" onClick={onClose}>
            {edit ? "Cancel" : "Close"}
          </button>
          {edit && (
            <button
              className="primary"
              disabled={busy || !name.trim() || (!!base.id && !dirty)}
            >
              {busy ? "Saving…" : "Save Configuration"}
            </button>
          )}
        </div>
      </form>
      {editing && (
        <Modal title={editing.name} onClose={() => setTool("")} wide>
          <fieldset className="nd-readonly" disabled={!edit}>
            <SettingsPane
              key={editing.id}
              graph={graph}
              node={editing}
              spec={specs[editing.type]}
              specs={specs}
              actions={actions}
              flows={flows}
              workspaceId={workspace.id}
              job=""
              readOnly={!edit}
              onChange={(n: GraphNode) =>
                setConfig((c) => ({
                  ...c,
                  tools: c.tools.map((t) => (t.id === n.id ? n : t)),
                }))
              }
              onDelete={() => {
                setTool("");
                setConfig(withoutTool(config, editing.id));
              }}
            />
          </fieldset>
          <div className="form-actions">
            <button className="primary" onClick={() => setTool("")}>
              Done
            </button>
          </div>
        </Modal>
      )}
      {dialog === "versions" && (
        <Versions
          agent={base}
          edit={edit}
          onClose={() => setDialog("")}
          onLoad={(c) => {
            setConfig(c);
            setDialog("");
          }}
        />
      )}
      {dialog === "evaluate" && (
        <Evaluate
          workspace={workspace}
          agent={base}
          config={config}
          dirty={dirty}
          onClose={() => setDialog("")}
        />
      )}
    </Panel>
  );
}

const titles: Record<string, string> = {
  ai: "AI",
  core: "Core",
  wmi: "WeManageIt",
};

type Version = {
  version: number;
  config: AgentConfig;
  savedBy: string;
  savedAt: string;
};

function Versions({
  agent,
  edit,
  onClose,
  onLoad,
}: {
  agent: SavedAgent;
  edit: boolean;
  onClose: () => void;
  onLoad: (c: AgentConfig) => void;
}) {
  const [list, setList] = useState<Version[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Version[]>(`/agent-library/configurations/${agent.id}/versions`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [agent.id]);
  return (
    <Modal title={"Versions of " + agent.name} onClose={onClose}>
      <ErrorBox error={error} />
      {!list && !error && <LoadingPlaceholder label="Loading versions…" />}
      <ul className="al-files">
        {list?.map((v) => (
          <li key={v.version}>
            <span className="al-file">
              <strong>Version {v.version}</strong>{" "}
              <span className="muted">
                {v.savedBy}, <Ago at={v.savedAt} />.{" "}
                {String(v.config.parameters.model || "No model")}. Tools:{" "}
                {toolsText(v.config)}
              </span>
            </span>
            {v.version === agent.version ? (
              <span className="muted">Current</span>
            ) : (
              edit && (
                <button
                  className="text-button"
                  aria-label={"Load version " + v.version + " into the form"}
                  onClick={() => onLoad(v.config)}
                >
                  Load Into Form
                </button>
              )
            )}
          </li>
        ))}
      </ul>
    </Modal>
  );
}

type Evaluation = {
  id: string;
  flowId: string;
  flowName: string;
  name: string;
  cases: number;
};
type EvalRun = {
  id: string;
  state: string;
  startedAt: string;
  total: number;
  done: number;
  passed: number;
  score: number | null;
  error?: string;
};

// Evaluate runs an Evaluation of a Flow that uses the configuration, with
// the settings as they are in the form.
function Evaluate({
  workspace,
  agent,
  config,
  dirty,
  onClose,
}: {
  workspace: Workspace;
  agent: SavedAgent;
  config: AgentConfig;
  dirty: boolean;
  onClose: () => void;
}) {
  const [list, setList] = useState<Evaluation[] | null>(null),
    [choice, setChoice] = useState(""),
    [run, setRun] = useState<EvalRun | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Evaluation[]>(
      "/flows/ai/evaluations?workspaceId=" + encodeURIComponent(workspace.id),
    )
      .then((l) => {
        const mine = l.filter((e) =>
          agent.usedBy.some((u) => u.flowId === e.flowId),
        );
        setList(mine);
        setChoice(mine[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
  }, [workspace.id, agent]);
  const chosen = list?.find((e) => e.id === choice);
  const running = run?.state === "running";
  useEffect(() => {
    if (!running || !chosen || !run) return;
    const t = setInterval(
      () =>
        void api<EvalRun>(`/flows/${chosen.flowId}/evaluation-runs/${run.id}`)
          .then(setRun)
          .catch((e) => setError(message(e))),
      1500,
    );
    return () => clearInterval(t);
  }, [running, run?.id, chosen]);
  const state = run && runState(run);
  return (
    <Modal title={"Evaluate " + agent.name} onClose={onClose}>
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (!chosen) return;
          setError("");
          setRun(null);
          api<EvalRun>(
            `/flows/${chosen.flowId}/evaluations/${chosen.id}/runs`,
            "POST",
            { version: 0, configuration: { id: agent.id, config } },
          )
            .then(setRun)
            .catch((e) => setError(message(e)));
        }}
      >
        <ErrorBox error={error} />
        {list?.length === 0 ? (
          <p>
            No Flow that uses this configuration has an Evaluation yet. Choose
            it on an AI Agent in a Flow, then add cases under that Flow's
            Evaluations.
          </p>
        ) : (
          <>
            <Field label="Evaluation">
              <select
                value={choice}
                disabled={running}
                onChange={(e) => {
                  setRun(null);
                  setChoice(e.target.value);
                }}
              >
                {list?.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name} ({e.flowName}, {e.cases}{" "}
                    {e.cases === 1 ? "case" : "cases"})
                  </option>
                ))}
              </select>
            </Field>
            <p className="muted small">
              {dirty
                ? "Uses the settings as they are in the form; nothing is saved."
                : `Uses version ${agent.version}.`}
            </p>
          </>
        )}
        {run && state && (
          <p role="status" className="al-result">
            <Status tone={state.tone}>
              {running ? `${run.done} of ${run.total} Done` : state.text}
            </Status>
            {!running && run.score !== null && (
              <span>Score {Math.round(run.score * 100)}%</span>
            )}
            {run.error && <span className="error">{run.error}</span>}
            {!running && chosen && (
              <a href={flowLink(chosen.flowId)}>Open Flow</a>
            )}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button className="primary" disabled={!chosen || running}>
            {running ? "Running…" : "Run Evaluation"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
