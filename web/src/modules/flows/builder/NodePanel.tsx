import { useEffect, useState } from "react";
import { Trash2, X } from "lucide-react";
import { Field } from "../../../components/ui";
import {
  renameProblem,
  type Graph,
  type GraphNode,
  type NodeSettings,
  type NodeSpec,
  type ParamSpec,
} from "./graph";
import { NodeIcon } from "./icons";

type Named = { id: string; name: string };

// NodePanel edits one node: its name, its type's parameters and the
// settings every node has.
export default function NodePanel({
  graph,
  node,
  spec,
  actions,
  flows,
  readOnly,
  onChange,
  onDelete,
  onClose,
}: {
  graph: Graph;
  node: GraphNode;
  spec?: NodeSpec;
  actions: Named[];
  flows: Named[];
  readOnly?: boolean;
  onChange: (n: GraphNode, key?: string) => void;
  onDelete: () => void;
  onClose: () => void;
}) {
  const [name, setName] = useState(node.name);
  useEffect(() => setName(node.name), [node.id, node.name]);
  const problem = renameProblem(graph, node.id, name);
  const params = node.parameters ?? {};
  const setParam = (p: string, v: unknown) => {
    const next = { ...params };
    if (v === undefined || v === "") delete next[p];
    else next[p] = v;
    onChange({ ...node, parameters: next }, "param:" + node.id + ":" + p);
  };
  const setSetting = <K extends keyof NodeSettings>(
    k: K,
    v: NodeSettings[K] | undefined,
  ) => {
    const settings = { ...node.settings };
    if (v === undefined || v === "" || v === false) delete settings[k];
    else settings[k] = v;
    onChange({ ...node, settings }, "setting:" + node.id + ":" + k);
  };
  return (
    <aside className="bn-panel" aria-label={"Node " + node.name}>
      <header className="bn-panel-head">
        <NodeIcon type={node.type} group={spec?.group} />
        <span>
          <strong>{node.name}</strong>
          <small>
            {spec?.title ?? "Unknown node type"} · <code>{node.id}</code>
          </small>
        </span>
        <button
          type="button"
          className="icon-button"
          aria-label="Close node panel"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </header>
      <fieldset disabled={readOnly} className="bn-panel-body">
        {spec?.description && <p className="muted small">{spec.description}</p>}
        {!spec && (
          <p className="error small">
            This Flow uses the node type <code>{node.type}</code>, which this
            server does not have.
          </p>
        )}
        <Field
          label="Name"
          hint={problem || "Expressions refer to the node by this name."}
        >
          <input
            value={name}
            maxLength={80}
            aria-invalid={!!problem}
            onChange={(e) => {
              setName(e.target.value);
              if (!renameProblem(graph, node.id, e.target.value))
                onChange(
                  { ...node, name: e.target.value.trim() },
                  "name:" + node.id,
                );
            }}
          />
        </Field>
        {(spec?.parameters ?? []).map((p) => (
          <Param
            key={node.id + p.name}
            spec={p}
            value={params[p.name]}
            actions={actions}
            flows={flows}
            onChange={(v) => setParam(p.name, v)}
          />
        ))}
        <h4>Settings</h4>
        {spec?.perItem && (
          <Field
            label="Run"
            hint="Once for all its input items, or once for each item."
          >
            <select
              value={node.settings.mode || spec.mode || "once"}
              onChange={(e) =>
                setSetting(
                  "mode",
                  e.target.value === spec.mode ? undefined : e.target.value,
                )
              }
            >
              <option value="once">Once for all items</option>
              <option value="perItem">Once for each item</option>
            </select>
          </Field>
        )}
        <Field label="On error">
          <select
            value={node.settings.onError || "stop"}
            onChange={(e) =>
              setSetting(
                "onError",
                e.target.value === "stop"
                  ? undefined
                  : (e.target.value as NodeSettings["onError"]),
              )
            }
          >
            <option value="stop">Stop the Flow</option>
            <option value="continue">Continue with the input items</option>
            <option value="errorOutput">
              Send the items to an Error output
            </option>
          </select>
        </Field>
        <Field
          label="Retries"
          hint="How many more times a failed run of this node is tried."
        >
          <input
            type="number"
            min={0}
            max={10}
            value={node.settings.retry?.attempts ?? 0}
            onChange={(e) => {
              const n = Math.max(0, Math.min(10, Number(e.target.value) || 0));
              setSetting(
                "retry",
                n ? { ...(node.settings.retry ?? {}), attempts: n } : undefined,
              );
            }}
          />
        </Field>
        <label className="bn-check">
          <input
            type="checkbox"
            checked={!!node.settings.disabled}
            onChange={(e) => setSetting("disabled", e.target.checked)}
          />
          Disabled: pass the input items through without running the node
        </label>
        <Field label="Notes">
          <textarea
            rows={3}
            value={node.settings.notes ?? ""}
            maxLength={2000}
            onChange={(e) => setSetting("notes", e.target.value)}
          />
        </Field>
        {!readOnly && (
          <button type="button" className="danger" onClick={onDelete}>
            <Trash2 size={15} /> Delete Node
          </button>
        )}
      </fieldset>
    </aside>
  );
}

const asText = (v: unknown) =>
  v === undefined || v === null
    ? ""
    : typeof v === "string"
      ? v
      : JSON.stringify(v);

function Param({
  spec,
  value,
  actions,
  flows,
  onChange,
}: {
  spec: ParamSpec;
  value: unknown;
  actions: Named[];
  flows: Named[];
  onChange: (v: unknown) => void;
}) {
  const label = spec.label + (spec.required ? "" : " (optional)");
  switch (spec.type) {
    case "boolean":
      return (
        <label className="bn-check">
          <input
            type="checkbox"
            checked={value === true}
            onChange={(e) => onChange(e.target.checked)}
          />
          {spec.label}
          {spec.description && (
            <small className="muted"> · {spec.description}</small>
          )}
        </label>
      );
    case "number":
      return (
        <Field label={label} hint={spec.description}>
          <input
            type="number"
            value={typeof value === "number" ? value : ""}
            onChange={(e) =>
              onChange(
                e.target.value === "" ? undefined : Number(e.target.value),
              )
            }
          />
        </Field>
      );
    case "options":
      return (
        <Field label={label} hint={spec.description}>
          <select
            value={asText(value)}
            onChange={(e) => onChange(e.target.value || undefined)}
          >
            {!spec.required && <option value="">Default</option>}
            {(spec.options ?? []).map((o) => (
              <option key={o} value={o}>
                {o}
              </option>
            ))}
          </select>
        </Field>
      );
    case "action":
    case "flow": {
      const list = spec.type === "action" ? actions : flows;
      const v = asText(value);
      return (
        <Field label={label} hint={spec.description}>
          <select
            value={v}
            onChange={(e) => onChange(e.target.value || undefined)}
          >
            <option value="">
              Choose {spec.type === "action" ? "an Action" : "a Flow"}
            </option>
            {v && !list.some((x) => x.id === v || x.name === v) && (
              <option value={v}>{v}</option>
            )}
            {list.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </Field>
      );
    }
    case "string":
      return (
        <Field label={label} hint={spec.description}>
          <input
            value={asText(value)}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    case "expression":
      return (
        <Field label={label} hint={spec.description}>
          <input
            className="mono"
            value={asText(value)}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    case "code":
    case "markdown":
      return (
        <Field label={label} hint={spec.description}>
          <textarea
            className={spec.type === "code" ? "mono" : ""}
            rows={spec.type === "code" ? 10 : 4}
            spellCheck={spec.type !== "code"}
            value={asText(value)}
            onChange={(e) => onChange(e.target.value)}
          />
        </Field>
      );
    default:
      return (
        <JsonParam
          spec={spec}
          label={label}
          value={value}
          onChange={onChange}
        />
      );
  }
}

// JsonParam edits a structured parameter (a list, an object, inputs or a
// schema) as JSON, keeping the text while it does not parse.
function JsonParam({
  spec,
  label,
  value,
  onChange,
}: {
  spec: ParamSpec;
  label: string;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const [text, setText] = useState(
    value === undefined ? "" : JSON.stringify(value, null, 2),
  );
  const [error, setError] = useState("");
  useEffect(() => {
    try {
      if (
        JSON.stringify(JSON.parse(text || "null")) ===
        JSON.stringify(value ?? null)
      )
        return;
    } catch {
      // The text is mid-edit; the value changed elsewhere.
    }
    setText(value === undefined ? "" : JSON.stringify(value, null, 2));
    setError("");
  }, [value]);
  return (
    <Field label={label + " (JSON)"} hint={error || spec.description}>
      <textarea
        className="mono"
        rows={5}
        value={text}
        aria-invalid={!!error}
        onChange={(e) => {
          setText(e.target.value);
          if (!e.target.value.trim()) {
            setError("");
            return onChange(undefined);
          }
          try {
            onChange(JSON.parse(e.target.value));
            setError("");
          } catch {
            setError("This is not valid JSON yet.");
          }
        }}
      />
    </Field>
  );
}
