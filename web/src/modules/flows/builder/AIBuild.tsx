import { useEffect, useRef, useState } from "react";
import { Sparkles, Square, X } from "lucide-react";
import { api, message } from "../../../lib/api";
import { CredentialPicker } from "../../connections/Credentials";
import { StateIcon } from "../../../components/ui";
import {
  AGENT,
  parseGraph,
  type Graph,
  type GraphNode,
  type NodeSpec,
} from "./graph";
import type { Item } from "./items";
import {
  diffGraphs,
  usageText,
  type BuildChange,
  type Proposal,
} from "./proposal";
import { HelpTip } from "../../../components/HelpTip";
export { previewOf, type Proposal } from "./proposal";

// Build with AI (docs/FLOWS-AI.md): a model the workspace's own
// Credential reaches proposes a graph from a description, or changes the
// one in the Builder, and the proposal shows on the canvas to accept or
// discard. Fix with AI proposes new settings for one failed node.

type Turn = { role: "user" | "assistant"; text: string };
export type BuildRequest = {
  workspaceId: string;
  flowId?: string;
  name?: string;
  credential: string;
  model?: string;
  mode: "create" | "change" | "fix";
  prompt: string;
  graph: Graph;
  node?: string;
  error?: string;
  items?: Record<string, unknown>[];
  history?: Turn[];
};

export const DEFAULT_BUILD_MODEL = "claude-opus-5-5";

// The Credential and model last used, per workspace, in this browser.
type Remembered = { credential: string; model: string };
const memoryKey = (ws: string) => "wmi.flows.aiBuild." + ws;
export function remembered(ws: string): Remembered {
  try {
    const v = JSON.parse(localStorage.getItem(memoryKey(ws)) ?? "");
    return {
      credential: String(v.credential ?? ""),
      model: String(v.model ?? ""),
    };
  } catch {
    return { credential: "", model: "" };
  }
}
function remember(ws: string, r: Remembered) {
  try {
    localStorage.setItem(memoryKey(ws), JSON.stringify(r));
  } catch {
    // Private windows may refuse storage; the panel still works.
  }
}

// modelTypes are the Credential types a model can be reached through: the
// AI Agent's credential slot.
export const modelTypes = (specs: Record<string, NodeSpec>) =>
  specs[AGENT]?.credentials?.[0]?.types ?? [];

// streamBuild posts a build request and reads its events until the
// proposal or an error.
export async function streamBuild(
  body: BuildRequest,
  on: { text?: (t: string) => void; check?: (n: number) => void },
  signal?: AbortSignal,
): Promise<Proposal> {
  const res = await fetch("/api/flows/ai/build", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok || !res.body) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error ?? `Build with AI failed (HTTP ${res.status})`);
  }
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    const blocks = buf.split("\n\n");
    buf = blocks.pop() ?? "";
    for (const block of blocks) {
      let event = "message",
        data = "";
      for (const l of block.split("\n")) {
        if (l.startsWith("event:")) event = l.slice(6).trim();
        else if (l.startsWith("data:")) data += l.slice(5).trim();
      }
      if (!data) continue;
      const d = JSON.parse(data);
      if (event === "text") on.text?.(d.text);
      else if (event === "check") on.check?.(d.check);
      else if (event === "error") throw new Error(d.error);
      else if (event === "proposal") {
        const parsed = parseGraph(JSON.stringify(d.graph));
        if ("error" in parsed)
          throw new Error("The proposal is not a graph: " + parsed.error);
        return { ...d, graph: parsed.graph } as Proposal;
      }
    }
  }
  throw new Error("Build with AI stopped before it proposed a graph");
}

function Changes({ changes }: { changes: BuildChange[] }) {
  if (!changes.length)
    return <p className="muted small">The proposal changes nothing.</p>;
  return (
    <ul className="ab-changes">
      {changes.map((c) => (
        <li key={c.kind + c.node} className={"ab-" + c.kind}>
          <span className={"badge " + badgeOf(c.kind)}>
            {c.kind === "added"
              ? "Added"
              : c.kind === "changed"
                ? "Changed"
                : "Removed"}
          </span>
          <span>
            <strong>{c.name}</strong>
            {c.fields?.length ? (
              <small className="muted"> · {c.fields.join(", ")}</small>
            ) : null}
          </span>
        </li>
      ))}
    </ul>
  );
}
const badgeOf = (k: BuildChange["kind"]) =>
  k === "added" ? "good" : k === "changed" ? "warn" : "bad";

function Problems({ problems }: { problems: string[] }) {
  if (!problems.length) return null;
  return (
    <div className="ab-problems state-surface state-warn" role="alert">
      <strong>
        <StateIcon state="warn" />
        Save will refuse this until these are fixed:
      </strong>
      <ul>
        {problems.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </ul>
    </div>
  );
}

// ModelChoice picks the model Credential and model.
function ModelChoice({
  workspaceId,
  specs,
  value,
  onChange,
  idPrefix,
}: {
  workspaceId: string;
  specs: Record<string, NodeSpec>;
  value: Remembered;
  onChange: (r: Remembered) => void;
  idPrefix: string;
}) {
  return (
    <>
      <CredentialPicker
        workspaceId={workspaceId}
        types={modelTypes(specs)}
        value={value.credential}
        onChange={(credential) => onChange({ ...value, credential })}
        id={idPrefix + "-credential"}
        label="Model Credential"
      />
      <div className="field">
        <label htmlFor={idPrefix + "-model"}>Model</label>
        <input
          id={idPrefix + "-model"}
          value={value.model}
          placeholder={DEFAULT_BUILD_MODEL}
          onChange={(e) => onChange({ ...value, model: e.target.value })}
        />
        <small className="muted">
          Empty uses {DEFAULT_BUILD_MODEL}; name the model for other providers.
        </small>
      </div>
    </>
  );
}

// BuildPanel is the Builder's Build with AI side panel.
export function BuildPanel({
  graph,
  specs,
  workspaceId,
  flowId,
  flowName,
  proposal,
  onProposal,
  onAccept,
  onClose,
}: {
  graph: Graph;
  specs: Record<string, NodeSpec>;
  workspaceId: string;
  flowId?: string;
  flowName?: string;
  proposal: Proposal | null;
  onProposal: (p: Proposal | null) => void;
  onAccept: (p: Proposal, created: boolean) => void;
  onClose: () => void;
}) {
  const [choice, setChoice] = useState(() => remembered(workspaceId));
  const [mode, setMode] = useState<"create" | "change">(
    graph.nodes.length ? "change" : "create",
  );
  const [prompt, setPrompt] = useState("");
  const [history, setHistory] = useState<Turn[]>([]);
  const [plan, setPlan] = useState("");
  const [checks, setChecks] = useState(0);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const abort = useRef<AbortController | null>(null);
  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    if (!graph.nodes.length) setMode("create");
  }, [graph.nodes.length]);

  async function build() {
    const ask = prompt.trim();
    if (!ask || !choice.credential) return;
    remember(workspaceId, choice);
    abort.current = new AbortController();
    setBusy(true);
    setError("");
    setPlan("");
    setChecks(0);
    // Refining asks for changes to the proposal, with what came before.
    const refining = proposal !== null;
    const base = refining ? proposal.graph : graph;
    try {
      const p = await streamBuild(
        {
          workspaceId,
          flowId,
          name: flowName,
          credential: choice.credential,
          model: choice.model.trim() || undefined,
          mode: refining ? "change" : mode,
          prompt: ask,
          graph: base,
          history,
        },
        { text: (t) => setPlan((s) => s + t), check: setChecks },
        abort.current.signal,
      );
      setHistory((h) => [
        ...h,
        { role: "user", text: ask },
        { role: "assistant", text: p.summary },
      ]);
      // A refined proposal is compared with the Builder's graph, not the
      // earlier proposal.
      if (refining) p.changes = diffGraphs(graph, p.graph);
      setPrompt("");
      onProposal(p);
    } catch (e) {
      if ((e as Error).name !== "AbortError") setError(message(e));
    } finally {
      setBusy(false);
      abort.current = null;
    }
  }
  function discard() {
    onProposal(null);
    setHistory([]);
    setPlan("");
  }

  return (
    <aside className="bn-panel ab-panel" aria-label="Build with AI">
      <header className="bn-panel-head">
        <Sparkles size={18} aria-hidden />
        <span>
          <strong>Build with AI</strong>
          <HelpTip as="small" doc="flows.builder">
            Describe a Flow; review the proposal before it changes anything.
          </HelpTip>
        </span>
        <button
          type="button"
          className="icon-button"
          aria-label="Close Build with AI"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </header>
      <div className="ab-body">
        <ModelChoice
          workspaceId={workspaceId}
          specs={specs}
          value={choice}
          onChange={setChoice}
          idPrefix="ab"
        />
        {!proposal && (
          <div className="seg" role="group" aria-label="What to build">
            {(
              [
                ["create", "Create"],
                ["change", "Change"],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                aria-pressed={mode === id}
                className={mode === id ? "active" : ""}
                disabled={id === "change" && !graph.nodes.length}
                onClick={() => setMode(id)}
              >
                {label}
              </button>
            ))}
          </div>
        )}
        <div className="field">
          <label htmlFor="ab-prompt">
            {proposal
              ? "Refine the proposal"
              : mode === "create"
                ? "Describe the Flow"
                : "Describe the change"}
          </label>
          <textarea
            id="ab-prompt"
            rows={4}
            value={prompt}
            maxLength={8000}
            placeholder={
              proposal
                ? "Also post to the #ops channel"
                : mode === "create"
                  ? "When an Alert fires for a web Server, restart its Stack and post to Slack"
                  : "Add a retry before the HTTP request"
            }
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) void build();
            }}
          />
          {mode === "create" && !proposal && graph.nodes.length > 0 && (
            <small className="muted">
              Create replaces the whole graph when you accept it.
            </small>
          )}
        </div>
        <div className="form-actions start">
          {busy ? (
            <button type="button" onClick={() => abort.current?.abort()}>
              <Square size={14} /> Stop
            </button>
          ) : (
            <button
              type="button"
              className="primary"
              disabled={!prompt.trim() || !choice.credential}
              onClick={() => void build()}
            >
              <Sparkles size={15} /> {proposal ? "Refine" : "Build"}
            </button>
          )}
        </div>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
        {(busy || plan) && (
          <div className="ab-plan" aria-live="polite">
            <p>{plan || "Thinking…"}</p>
            {busy && checks > 0 && (
              <small className="muted">
                Checked {checks} {checks === 1 ? "time" : "times"}
              </small>
            )}
          </div>
        )}
        {proposal && !busy && (
          <section className="ab-proposal" aria-label="Proposal">
            <h3>Proposal</h3>
            <p>{proposal.summary}</p>
            <Changes changes={proposal.changes} />
            <Problems problems={proposal.problems} />
            <p className="muted small">
              {usageText(proposal.usage)}
              {proposal.checks > 1 ? ` · ${proposal.checks} checks` : ""}
            </p>
            <div className="form-actions start">
              <button
                type="button"
                className="primary"
                onClick={() => {
                  onAccept(proposal, history.length <= 2 && mode === "create");
                  setHistory([]);
                  setPlan("");
                }}
              >
                Accept
              </button>
              <button type="button" onClick={discard}>
                Discard
              </button>
            </div>
            <HelpTip doc="flows.builder" className="muted small">
              Accepting changes the Builder as one step you can undo; Save keeps
              it.
            </HelpTip>
          </section>
        )}
      </div>
    </aside>
  );
}

// FixWithAI proposes new settings for a node whose run failed: its spec,
// its error and, if you allow it, up to three of its input items.
export function FixWithAI({
  graph,
  node,
  specs,
  workspaceId,
  flowId,
  flowName,
  error,
  job,
  onApply,
}: {
  graph: Graph;
  node: GraphNode;
  specs: Record<string, NodeSpec>;
  workspaceId: string;
  flowId?: string;
  flowName?: string;
  error: string;
  job: string;
  onApply: (n: GraphNode) => void;
}) {
  const [open, setOpen] = useState(false);
  const [choice, setChoice] = useState(() => remembered(workspaceId));
  const [sendItems, setSendItems] = useState(true);
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [plan, setPlan] = useState("");
  const [fix, setFix] = useState<{ node: GraphNode; p: Proposal } | null>(null);
  const abort = useRef<AbortController | null>(null);
  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    setFix(null);
    setProblem("");
    setPlan("");
  }, [node.id, error]);

  async function ask() {
    if (!choice.credential) return;
    remember(workspaceId, choice);
    abort.current = new AbortController();
    setBusy(true);
    setProblem("");
    setPlan("");
    setFix(null);
    try {
      let items: Record<string, unknown>[] = [];
      if (sendItems && job) {
        const r = await api<{ items: Item[] }>(
          `/flow-runs/${job}/nodes/${encodeURIComponent(node.id)}?side=input&handle=main&limit=3`,
        ).catch(() => ({ items: [] as Item[] }));
        items = (r.items ?? []).slice(0, 3).map((i) => i.json ?? {});
        // Keep within the 8 KB the server takes.
        while (items.length && JSON.stringify(items).length > 8000) items.pop();
      }
      const p = await streamBuild(
        {
          workspaceId,
          flowId,
          name: flowName,
          credential: choice.credential,
          model: choice.model.trim() || undefined,
          mode: "fix",
          prompt: prompt.trim(),
          graph,
          node: node.id,
          error,
          items,
        },
        { text: (t) => setPlan((s) => s + t) },
        abort.current.signal,
      );
      const fixed = p.graph.nodes.find((n) => n.id === node.id);
      if (!fixed) throw new Error("The proposal lost the node");
      setFix({ node: fixed, p });
    } catch (e) {
      if ((e as Error).name !== "AbortError") setProblem(message(e));
    } finally {
      setBusy(false);
      abort.current = null;
    }
  }

  if (!open)
    return (
      <div className="ab-fix-start">
        <button type="button" onClick={() => setOpen(true)}>
          <Sparkles size={15} /> Fix with AI
        </button>
      </div>
    );
  const fields = fix?.p.changes.find((c) => c.node === node.id)?.fields ?? [];
  return (
    <section className="ab-fix" aria-label="Fix with AI">
      <header>
        <strong>
          <Sparkles size={15} aria-hidden /> Fix with AI
        </strong>
        <button
          type="button"
          className="icon-button"
          aria-label="Close Fix with AI"
          onClick={() => (abort.current?.abort(), setOpen(false))}
        >
          <X size={16} />
        </button>
      </header>
      <ModelChoice
        workspaceId={workspaceId}
        specs={specs}
        value={choice}
        onChange={setChoice}
        idPrefix="ab-fix"
      />
      <label className="bn-check">
        <input
          type="checkbox"
          checked={sendItems}
          onChange={(e) => setSendItems(e.target.checked)}
        />
        <span>Send up to 3 of the node's input items with the error</span>
      </label>
      <div className="field">
        <label htmlFor="ab-fix-prompt">Anything to add (optional)</label>
        <input
          id="ab-fix-prompt"
          value={prompt}
          maxLength={8000}
          onChange={(e) => setPrompt(e.target.value)}
        />
      </div>
      <div className="form-actions start">
        {busy ? (
          <button type="button" onClick={() => abort.current?.abort()}>
            <Square size={14} /> Stop
          </button>
        ) : (
          <button
            type="button"
            className="primary"
            disabled={!choice.credential}
            onClick={() => void ask()}
          >
            Suggest a Fix
          </button>
        )}
      </div>
      {problem && (
        <p className="error" role="alert">
          {problem}
        </p>
      )}
      {busy && <p className="muted small">{plan || "Thinking…"}</p>}
      {fix && (
        <div className="ab-diff">
          <p>{fix.p.summary}</p>
          {fields.length === 0 ? (
            <p className="muted small">The model proposes no change.</p>
          ) : (
            <dl>
              {fields.map((f) => (
                <div key={f}>
                  <dt>{f}</dt>
                  <dd>
                    <del className="mono">{show(fieldOf(node, f))}</del>
                    <ins className="mono">{show(fieldOf(fix.node, f))}</ins>
                  </dd>
                </div>
              ))}
            </dl>
          )}
          <Problems problems={fix.p.problems} />
          <p className="muted small">{usageText(fix.p.usage)}</p>
          <div className="form-actions start">
            <button
              type="button"
              className="primary"
              disabled={fields.length === 0}
              onClick={() => {
                onApply(fix.node);
                setFix(null);
                setOpen(false);
              }}
            >
              Apply
            </button>
            <button type="button" onClick={() => setFix(null)}>
              Discard
            </button>
          </div>
        </div>
      )}
    </section>
  );
}

const fieldOf = (n: GraphNode, f: string) =>
  f === "credentials"
    ? n.credentials
    : f === "settings"
      ? n.settings
      : f === "name"
        ? n.name
        : n.parameters?.[f];
const show = (v: unknown) =>
  v === undefined ? "(none)" : typeof v === "string" ? v : JSON.stringify(v);
