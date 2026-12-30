import { useCallback, useEffect, useState } from "react";
import { Copy, ExternalLink, Plus, RotateCcw, Trash2 } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import {
  AGENT,
  MCP,
  TOOL_INPUT_TYPES,
  toolName,
  toolsOf,
  type Graph,
  type GraphNode,
  type NodeSpec,
  type ToolInput,
  type ToolSettings,
} from "./graph";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

// The Node Details sections of AI nodes (docs/FLOWS-AI.md): a tool node's
// tool settings, an AI Agent's tools and remembered conversations, and a
// Chat node's address, public token and embed snippet.

const CHAT = "trigger.chat";

export function AISections({
  graph,
  node,
  spec,
  specs,
  flowId,
  onChange,
  readOnly,
}: {
  graph: Graph;
  node: GraphNode;
  spec?: NodeSpec;
  specs: Record<string, NodeSpec>;
  flowId?: string;
  onChange: (n: GraphNode, key?: string) => void;
  readOnly?: boolean;
}) {
  const agent = toolsOf(graph).get(node.id);
  return (
    <>
      {agent && (
        <ToolSection
          node={node}
          spec={spec}
          agent={graph.nodes.find((n) => n.id === agent)?.name ?? ""}
          onChange={onChange}
        />
      )}
      {node.type === AGENT && (
        <AgentTools graph={graph} node={node} specs={specs} />
      )}
      {node.type === AGENT &&
        node.parameters?.memory === "conversation" &&
        flowId && (
          <Conversations flowId={flowId} node={node} readOnly={readOnly} />
        )}
      {node.type === CHAT && <ChatSection flowId={flowId} node={node} />}
    </>
  );
}

// ToolSection edits how an agent sees one of its tools.
function ToolSection({
  node,
  spec,
  agent,
  onChange,
}: {
  node: GraphNode;
  spec?: NodeSpec;
  agent: string;
  onChange: (n: GraphNode, key?: string) => void;
}) {
  const tool = node.settings.tool ?? {};
  const set = (next: ToolSettings, key: string) => {
    const clean: ToolSettings = { ...next };
    if (!clean.name) delete clean.name;
    if (!clean.description) delete clean.description;
    if (!clean.inputs?.length) delete clean.inputs;
    if (!clean.requireApproval) delete clean.requireApproval;
    const settings = { ...node.settings };
    if (Object.keys(clean).length) settings.tool = clean;
    else delete settings.tool;
    onChange({ ...node, settings }, "tool:" + node.id + ":" + key);
  };
  const inputs = tool.inputs ?? [];
  const setInput = (i: number, change: Partial<ToolInput>) =>
    set(
      {
        ...tool,
        inputs: inputs.map((x, j) => (j === i ? { ...x, ...change } : x)),
      },
      "inputs",
    );
  const id = (s: string) => `nd-tool-${node.id}-${s}`;
  const mcp = node.type === MCP;
  return (
    <section className="nd-ai" aria-label="Tool">
      <h4>Tool of {agent}</h4>
      <HelpTip doc="flows.builder" className="muted small">
        {mcp
          ? `${agent} may call this server's tools; this node runs once for each call.`
          : `${agent} calls this node when it decides to, with one item; it does not run in the Flow's order.`}
      </HelpTip>
      {!mcp && (
        <>
          <div className="field">
            <label htmlFor={id("name")}>Tool name</label>
            <input
              id={id("name")}
              className="mono"
              value={tool.name ?? ""}
              maxLength={64}
              placeholder={toolName({ ...node, settings: {} })}
              onChange={(e) =>
                set(
                  { ...tool, name: e.target.value.replace(/[^\w-]/g, "") },
                  "name",
                )
              }
            />
            <small>Letters, digits, _ and -. Empty uses the node's name.</small>
          </div>
          <div className="field">
            <label htmlFor={id("description")}>Tool description</label>
            <textarea
              id={id("description")}
              rows={3}
              maxLength={2000}
              value={tool.description ?? ""}
              placeholder={spec?.description}
              onChange={(e) =>
                set({ ...tool, description: e.target.value }, "description")
              }
            />
            <HelpTip as="small" doc="flows.builder">
              What the tool does and when to use it, for the model.
            </HelpTip>
          </div>
          <div className="field">
            <span className="nd-label-text">Tool inputs</span>
            {inputs.length > 0 && (
              <ul className="nd-tool-inputs">
                {inputs.map((x, i) => (
                  <li key={i}>
                    <input
                      className="mono"
                      aria-label={`Input ${i + 1} name`}
                      placeholder="name"
                      value={x.name}
                      maxLength={64}
                      onChange={(e) =>
                        setInput(i, {
                          name: e.target.value.replace(/[^\w-]/g, ""),
                        })
                      }
                    />
                    <select
                      aria-label={`Input ${i + 1} type`}
                      value={x.type}
                      onChange={(e) => setInput(i, { type: e.target.value })}
                    >
                      {TOOL_INPUT_TYPES.map((t) => (
                        <option key={t}>{t}</option>
                      ))}
                    </select>
                    <input
                      aria-label={`Input ${i + 1} description`}
                      placeholder="Description"
                      value={x.description ?? ""}
                      onChange={(e) =>
                        setInput(i, { description: e.target.value })
                      }
                    />
                    <label className="bn-check">
                      <input
                        type="checkbox"
                        checked={!!x.required}
                        onChange={(e) =>
                          setInput(i, { required: e.target.checked })
                        }
                      />
                      Required
                    </label>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove input ${x.name || i + 1}`}
                      onClick={() =>
                        set(
                          { ...tool, inputs: inputs.filter((_, j) => j !== i) },
                          "inputs",
                        )
                      }
                    >
                      <Trash2 size={14} />
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <div>
              <button
                type="button"
                disabled={inputs.length >= 50}
                onClick={() =>
                  set(
                    {
                      ...tool,
                      inputs: [...inputs, { name: "", type: "string" }],
                    },
                    "inputs",
                  )
                }
              >
                <Plus size={15} /> Add Input
              </button>
            </div>
            <HelpTip as="small" doc="flows.builder">
              What the model gives the tool; read each as{" "}
              <code>{"{{ $tool.input.name }}"}</code> in this node's parameters.
            </HelpTip>
          </div>
        </>
      )}
      <label className="bn-check">
        <input
          type="checkbox"
          checked={!!tool.requireApproval}
          onChange={(e) =>
            set({ ...tool, requireApproval: e.target.checked }, "approval")
          }
        />
        Require approval: ask a person before each call
      </label>
      <HelpTip doc="flows.builder" className="muted small">
        {mcp
          ? "This WeManageIt's tools that make changes always ask for an approval."
          : "WeManageIt nodes that make changes always ask for an approval, as they do in any Flow."}
      </HelpTip>
    </section>
  );
}

// AgentTools lists an agent's tools by the names the model calls them.
function AgentTools({
  graph,
  node,
  specs,
}: {
  graph: Graph;
  node: GraphNode;
  specs: Record<string, NodeSpec>;
}) {
  const tools = graph.edges
    .filter((e) => e.source === node.id && e.sourceHandle === "tools")
    .map((e) => graph.nodes.find((n) => n.id === e.target))
    .filter(Boolean) as GraphNode[];
  const gated = tools.filter((t) => t.settings.tool?.requireApproval);
  return (
    <section className="nd-ai" aria-label="Tools">
      <h4>
        {node.parameters?.configuration ? "Added Tools" : "Tools"} ·{" "}
        {tools.length}
      </h4>
      {tools.length === 0 ? (
        <p className="muted small">
          {node.parameters?.configuration
            ? "It has its configuration's tools. Nodes connected to this agent's Tools handle, at its bottom edge, are added to them."
            : "No tools connected. Connect nodes to this agent's Tools handle, at its bottom edge."}
        </p>
      ) : (
        <ul className="nd-tool-list">
          {tools.map((t) => (
            <li key={t.id}>
              <span className="mono">
                {t.type === MCP ? t.name + ".*" : toolName(t)}
              </span>
              <small className="muted">
                {specs[t.type]?.title ?? t.type}
                {t.settings.tool?.requireApproval ? " · approval" : ""}
              </small>
            </li>
          ))}
        </ul>
      )}
      {gated.length > 0 && (
        <p className="muted small">
          {gated.map((t) => t.name).join(", ")}{" "}
          {gated.length === 1 ? "needs" : "need"} an approval for every call.
        </p>
      )}
    </section>
  );
}

type Session = {
  nodeId: string;
  sessionId: string;
  turns: number;
  lastAt: string;
};

// Conversations lists what an agent remembers, to clear. Clearing
// archives the turns; nothing is deleted.
function Conversations({
  flowId,
  node,
  readOnly,
}: {
  flowId: string;
  node: GraphNode;
  readOnly?: boolean;
}) {
  const [sessions, setSessions] = useState<Session[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const all = await api<Session[]>(`/flows/${flowId}/ai-sessions`);
      setSessions(all.filter((s) => s.nodeId === node.id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [flowId, node.id]);
  useEffect(() => void load(), [load]);
  useLive([`api:/flows/${flowId}/ai-sessions`], load);
  async function clear(sessionId: string) {
    try {
      await api(`/flows/${flowId}/ai-sessions/clear`, "POST", {
        nodeId: node.id,
        sessionId,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="nd-ai" aria-label="Conversations">
      <h4>Conversations</h4>
      {error && <p className="error small">{error}</p>}
      {sessions === null ? (
        <p className="muted small">Loading…</p>
      ) : sessions.length === 0 ? (
        <p className="muted small">No conversations yet.</p>
      ) : (
        <ul className="nd-tool-list">
          {sessions.slice(0, 20).map((s) => (
            <li key={s.sessionId}>
              <span className="mono" title={s.sessionId}>
                {s.sessionId.length > 28
                  ? s.sessionId.slice(0, 27) + "…"
                  : s.sessionId}
              </span>
              <small className="muted">
                {s.turns} {s.turns === 1 ? "turn" : "turns"} ·{" "}
                {formatDateTime(s.lastAt)}
              </small>
              {!readOnly && (
                <button
                  type="button"
                  className="nd-link"
                  onClick={() => void clear(s.sessionId)}
                >
                  Clear Conversation
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {!readOnly && sessions && sessions.length > 1 && (
        <button type="button" onClick={() => void clear("")}>
          <RotateCcw size={15} /> Clear All Conversations
        </button>
      )}
      <p className="muted small">
        Clearing starts the conversation afresh; its turns are archived, not
        deleted.
      </p>
    </section>
  );
}

type ChatInfo = {
  path: string;
  public: boolean;
  hasToken: boolean;
  enabled: boolean;
};

// ChatSection shows a Chat node's address and, for a public chat, its
// token and the snippet a site embeds.
function ChatSection({ flowId, node }: { flowId?: string; node: GraphNode }) {
  const [info, setInfo] = useState<ChatInfo | null>(null);
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [copied, setCopied] = useState("");
  const path = `/flows/${flowId}/nodes/${node.id}/chat`;
  const load = useCallback(async () => {
    if (!flowId) return;
    try {
      setInfo(await api<ChatInfo>(path));
      setError("");
    } catch (e) {
      setInfo(null);
      setError(message(e));
    }
  }, [flowId, path]);
  useEffect(() => void load(), [load]);
  useLive(flowId ? [`api:/flows/${flowId}`] : [], load);
  if (!flowId || (!info && error))
    return (
      <section className="nd-ai" aria-label="Chat">
        <h4>Chat</h4>
        <p className="muted small">Save the Flow to get the chat's address.</p>
      </section>
    );
  if (!info) return null;
  const url = location.origin + "/chat" + info.path;
  const withToken = token ? url + "?token=" + encodeURIComponent(token) : url;
  const snippet = `<script src="${location.origin}/chat/widget.js" data-chat="${info.path}" data-token="${token || "pub_…"}" defer></script>`;
  const copy = (text: string, what: string) =>
    void navigator.clipboard
      ?.writeText(text)
      .then(() => setCopied(what))
      .catch(() => setError("The browser did not allow copying."));
  async function rotate() {
    try {
      const r = await api<{ token: string }>(
        `/flows/${flowId}/nodes/${node.id}/chat-token`,
        "POST",
      );
      setToken(r.token);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const open = !info.public || !!token;
  return (
    <section className="nd-ai" aria-label="Chat">
      <h4>Chat</h4>
      {error && <p className="error small">{error}</p>}
      <div className="field">
        <span className="nd-label-text">Address</span>
        <code className="nd-chat-url">{url}</code>
      </div>
      <div className="form-actions start">
        {open && (
          <a className="button" href={withToken} target="_blank" rel="noopener">
            <ExternalLink size={15} /> Open Chat
          </a>
        )}
        <button type="button" onClick={() => copy(withToken, "address")}>
          <Copy size={15} /> {copied === "address" ? "Copied" : "Copy Address"}
        </button>
      </div>
      {info.public && (
        <>
          <div className="field">
            <span className="nd-label-text">Public token</span>
            {token ? (
              <>
                <code className="nd-chat-url">{token}</code>
                <small>
                  Shown once. Anyone with it can chat, as the Flow's owner.
                </small>
              </>
            ) : (
              <small>
                {info.hasToken
                  ? "The chat has a token. Rotate it to see a new one; the old one stops working."
                  : "A public chat needs a token before anyone can use it."}
              </small>
            )}
          </div>
          <div className="form-actions start">
            <button type="button" onClick={() => void rotate()}>
              <RotateCcw size={15} />{" "}
              {info.hasToken ? "Rotate Token" : "Make Token"}
            </button>
          </div>
          <div className="field">
            <span className="nd-label-text">Embed on a site</span>
            <code className="nd-chat-url">{snippet}</code>
            <small>
              Add the site to Allowed origins above.
              {token ? "" : " The snippet takes the token once you make one."}
            </small>
          </div>
          <div className="form-actions start">
            <button
              type="button"
              disabled={!token}
              onClick={() => copy(snippet, "snippet")}
            >
              <Copy size={15} />{" "}
              {copied === "snippet" ? "Copied" : "Copy Snippet"}
            </button>
          </div>
        </>
      )}
      {!info.enabled && (
        <p className="muted small">The node is disabled, so the chat is off.</p>
      )}
    </section>
  );
}
