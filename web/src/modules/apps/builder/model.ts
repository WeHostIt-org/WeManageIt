import {
  isExpr,
  specs,
  type Definition,
  type Step,
  type Value,
} from "../../../../../internal/appbuild/visual/engine";

export type Snapshot = Record<string, unknown>;
export type Errors = Record<string, Record<string, string>>;
// Own is a React component of the app's own, as the canvas reports it.
export type Own = {
  name: string;
  inputs: Record<string, string>;
  outputs: string[];
  events: string[];
};

export const blank: Definition = {
  version: 1,
  components: [],
  queries: [],
  state: {},
};

// parseDefinition reads page.json; what is not an app gives why.
export function parseDefinition(raw: string | undefined): {
  def: Definition;
  error: string;
} {
  try {
    const d = JSON.parse(raw ?? "");
    if (d?.version !== 1 || !Array.isArray(d.components))
      throw new Error("page.json does not hold a drag-and-drop app");
    return {
      def: {
        ...d,
        queries: Array.isArray(d.queries) ? d.queries : [],
        state: d.state && typeof d.state === "object" ? d.state : {},
      },
      error: "",
    };
  } catch (e) {
    return { def: blank, error: e instanceof Error ? e.message : String(e) };
  }
}

export const writeDefinition = (def: Definition) =>
  JSON.stringify(def, null, 2) + "\n";

// suggestions are the names a formula can start from: what queries
// answered, what people typed and chose, state, and the page's context.
export function suggestions(def: Definition, snapshot: Snapshot, except = "") {
  const out: string[] = [];
  for (const q of def.queries) {
    if (q.id === except) continue;
    out.push(q.id + ".result");
    const result = (snapshot[q.id] as { result?: unknown } | undefined)?.result;
    if (result && typeof result === "object" && !Array.isArray(result))
      for (const k of Object.keys(result).slice(0, 12))
        if (/^[A-Za-z_]\w*$/.test(k)) out.push(`${q.id}.result.${k}`);
    if (q.kind !== "code") out.push(q.id + ".loading");
  }
  for (const c of def.components) {
    if (c.id === except) continue;
    const spec = specs.get(c.type);
    const names =
      spec?.outputs ??
      (spec ? [] : Object.keys((snapshot[c.id] as object | undefined) ?? {}));
    for (const o of names) {
      out.push(`${c.id}.${o}`);
      const value = (snapshot[c.id] as Record<string, unknown> | undefined)?.[
        o
      ];
      if (o === "selected" && value && typeof value === "object")
        for (const k of Object.keys(value).slice(0, 12))
          if (/^[A-Za-z_]\w*$/.test(k)) out.push(`${c.id}.${o}.${k}`);
    }
  }
  for (const k of Object.keys(def.state))
    out.push(
      /^[A-Za-z_]\w*$/.test(k) ? "state." + k : `state[${JSON.stringify(k)}]`,
    );
  out.push(
    "user.username",
    "user.displayName",
    "user.groups",
    "user.role",
    "workspace.name",
    "url.query",
    "today()",
    "now()",
  );
  return out;
}

// typing is the name being typed at the end of a formula, to complete.
export const typing = (text: string) =>
  /[A-Za-z_][\w.]*$/.exec(text)?.[0] ?? "";

export const matching = (names: string[], text: string) => {
  const word = typing(text).toLowerCase();
  return names
    .filter((n) => n.toLowerCase().includes(word) && n.toLowerCase() !== word)
    .sort(
      (a, b) =>
        Number(b.toLowerCase().startsWith(word)) -
        Number(a.toLowerCase().startsWith(word)),
    )
    .slice(0, 8);
};

// follows says what a formula is bound to, in words.
export function follows(def: Definition, v: Value | undefined) {
  if (!isExpr(v)) return "";
  const first = /^[A-Za-z_]\w*/.exec(v.expr.trim())?.[0];
  if (def.queries.some((q) => q.id === first))
    return "Follows the query " + first;
  const c = def.components.find((c) => c.id === first);
  if (c) return "Follows " + first;
  return first === "state" ? "Follows the app's state" : "";
}

export const stepNames: [Step["do"], string][] = [
  ["run", "Run a Query"],
  ["state", "Set State"],
  ["message", "Show a Message"],
  ["open", "Open a Dialog"],
  ["close", "Close a Dialog"],
  ["url", "Set Address Values"],
  ["link", "Open a Link"],
  ["code", "Run Code"],
];

export function newStep(kind: Step["do"], def: Definition): Step {
  const dialog = def.components.find((c) => c.type === "dialog")?.id ?? "";
  switch (kind) {
    case "run":
      return { do: "run", query: def.queries[0]?.id ?? "" };
    case "state":
      return {
        do: "state",
        name: Object.keys(def.state)[0] ?? "",
        value: "",
      };
    case "message":
      return { do: "message", text: "", tone: "good" };
    case "url":
      return { do: "url", query: {} };
    case "link":
      return { do: "link", href: "" };
    case "code":
      return { do: "code", code: "" };
    default:
      return { do: kind, dialog };
  }
}

// template is where a new component of the app's own starts.
export const template = (
  name: string,
) => `// A React component of this app. Its props are its settings; what it sets
// is what other components and queries can read. An input is text,
// multiline, number, bool, data, options, columns or lines.
export const inputs = { title: "text" };
export const outputs = ["value"];
export const events = ["change"];

type Props = {
  title?: string;
  set: (output: string, value: unknown) => void;
  emit: (event: string, detail?: unknown) => void;
};

export default function ${name}({ title, set, emit }: Props) {
  return (
    <button
      onClick={() => {
        set("value", new Date().toISOString());
        emit("change");
      }}
    >
      {title || "${name}"}
    </button>
  );
}
`;

export const componentPath =
  /^components\/([A-Z][A-Za-z0-9]{0,63})\.(tsx|jsx)$/;
