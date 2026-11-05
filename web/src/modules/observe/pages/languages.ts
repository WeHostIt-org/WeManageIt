// Monarch tokenizers and completion for the query languages Explore edits:
// promql, logql and traceql. Loaded with Monaco (inside CodeField's chunk).
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";

export const promqlFunctions = [
  "abs",
  "absent",
  "absent_over_time",
  "avg_over_time",
  "ceil",
  "changes",
  "clamp",
  "clamp_max",
  "clamp_min",
  "count_over_time",
  "day_of_month",
  "day_of_week",
  "delta",
  "deriv",
  "exp",
  "floor",
  "histogram_quantile",
  "holt_winters",
  "hour",
  "idelta",
  "increase",
  "irate",
  "label_join",
  "label_replace",
  "last_over_time",
  "ln",
  "log10",
  "log2",
  "max_over_time",
  "min_over_time",
  "minute",
  "month",
  "predict_linear",
  "present_over_time",
  "quantile_over_time",
  "rate",
  "resets",
  "round",
  "scalar",
  "sgn",
  "sort",
  "sort_desc",
  "sqrt",
  "stddev_over_time",
  "stdvar_over_time",
  "sum_over_time",
  "time",
  "timestamp",
  "vector",
  "year",
];
export const promqlAggregations = [
  "sum",
  "avg",
  "min",
  "max",
  "count",
  "stddev",
  "stdvar",
  "topk",
  "bottomk",
  "quantile",
  "count_values",
  "group",
];
const promqlKeywords = [
  "by",
  "without",
  "on",
  "ignoring",
  "group_left",
  "group_right",
  "offset",
  "bool",
  "and",
  "or",
  "unless",
];
export const logqlFunctions = [
  "rate",
  "count_over_time",
  "bytes_rate",
  "bytes_over_time",
  "sum_over_time",
  "avg_over_time",
  "max_over_time",
  "min_over_time",
  "quantile_over_time",
  "absent_over_time",
  "first_over_time",
  "last_over_time",
  "json",
  "logfmt",
  "regexp",
  "pattern",
  "line_format",
  "label_format",
  "unwrap",
  "decolorize",
];
const traceqlIntrinsics = [
  "duration",
  "name",
  "status",
  "kind",
  "rootName",
  "rootServiceName",
  "traceDuration",
  "resource.service.name",
  "span.http.method",
  "span.http.status_code",
  "span.http.route",
];

// Completion sources: the editor in focus sets what metric names, labels
// and services it knows; providers read them when asked.
export const sources: Record<
  string,
  { metrics: string[]; labels: string[]; values: Record<string, string[]> }
> = {
  promql: { metrics: [], labels: [], values: {} },
  logql: { metrics: [], labels: [], values: {} },
  traceql: { metrics: [], labels: [], values: {} },
};

let registered = false;

export function registerLanguages() {
  if (registered) return;
  registered = true;
  const L = monaco.languages;
  for (const id of ["promql", "logql", "traceql"])
    L.register({ id, aliases: [id.replace("ql", "QL").toUpperCase()] });
  const brackets = {
    brackets: [
      ["{", "}"],
      ["[", "]"],
      ["(", ")"],
    ] as monaco.languages.CharacterPair[],
    autoClosingPairs: [
      { open: "{", close: "}" },
      { open: "[", close: "]" },
      { open: "(", close: ")" },
      { open: '"', close: '"' },
      { open: "`", close: "`" },
    ],
    comments: { lineComment: "#" },
  };
  L.setLanguageConfiguration("promql", brackets);
  L.setLanguageConfiguration("logql", brackets);
  L.setLanguageConfiguration("traceql", brackets);
  L.setMonarchTokensProvider("promql", {
    functions: [...promqlFunctions, ...promqlAggregations],
    keywords: promqlKeywords,
    tokenizer: {
      root: [
        [/#.*$/, "comment"],
        [/\{/, { token: "delimiter.curly", next: "@matchers" }],
        [/\[[0-9smhdwy:]+\]/, "number.duration"],
        [/\d+(\.\d+)?([eE][-+]?\d+)?[smhdwy]?/, "number"],
        [
          /[a-zA-Z_:][\w:]*/,
          {
            cases: {
              "@functions": "predefined",
              "@keywords": "keyword",
              "@default": "identifier",
            },
          },
        ],
        [/"([^"\\]|\\.)*"/, "string"],
        [/[-+*/%^=!<>]+/, "operator"],
        [/[()[\],]/, "delimiter"],
      ],
      matchers: [
        [/\}/, { token: "delimiter.curly", next: "@pop" }],
        [/[a-zA-Z_]\w*/, "type"],
        [/=~|!~|!=|=/, "operator"],
        [/"([^"\\]|\\.)*"/, "string"],
        [/`[^`]*`/, "string"],
        [/,/, "delimiter"],
      ],
    },
  } as monaco.languages.IMonarchLanguage);
  L.setMonarchTokensProvider("logql", {
    functions: [...logqlFunctions, ...promqlAggregations],
    keywords: promqlKeywords,
    tokenizer: {
      root: [
        [/#.*$/, "comment"],
        [/\{/, { token: "delimiter.curly", next: "@matchers" }],
        [/\|=|!=|\|~|!~|\||=~/, "operator"],
        [/\[[0-9smhdwy]+\]/, "number.duration"],
        [/\d+(\.\d+)?[smhdwy]?/, "number"],
        [
          /[a-zA-Z_][\w.]*/,
          {
            cases: {
              "@functions": "predefined",
              "@keywords": "keyword",
              "@default": "identifier",
            },
          },
        ],
        [/"([^"\\]|\\.)*"/, "string"],
        [/`[^`]*`/, "string"],
        [/[-+*/%<>=]+/, "operator"],
      ],
      matchers: [
        [/\}/, { token: "delimiter.curly", next: "@pop" }],
        [/[a-zA-Z_]\w*/, "type"],
        [/=~|!~|!=|=/, "operator"],
        [/"([^"\\]|\\.)*"/, "string"],
        [/,/, "delimiter"],
      ],
    },
  } as monaco.languages.IMonarchLanguage);
  L.setMonarchTokensProvider("traceql", {
    keywords: [
      "true",
      "false",
      "nil",
      "ok",
      "error",
      "unset",
      "server",
      "client",
      "producer",
      "consumer",
      "internal",
    ],
    tokenizer: {
      root: [
        [/[{}]/, "delimiter.curly"],
        [/&&|\|\||=~|!~|!=|>=|<=|=|>|</, "operator"],
        [/\d+(\.\d+)?(ns|us|µs|ms|s|m|h)?/, "number"],
        [/"([^"\\]|\\.)*"/, "string"],
        [/(resource|span|event|link)\.[\w.]+/, "type"],
        [
          /[a-zA-Z_][\w.]*/,
          { cases: { "@keywords": "keyword", "@default": "identifier" } },
        ],
      ],
    },
  } as monaco.languages.IMonarchLanguage);

  const word = (model: monaco.editor.ITextModel, position: monaco.Position) => {
    const w = model.getWordUntilPosition(position);
    return new monaco.Range(
      position.lineNumber,
      w.startColumn,
      position.lineNumber,
      w.endColumn,
    );
  };
  // inBraces reports whether the cursor sits inside { … }, and the label
  // being given a value when after `label=` or `label=~"`.
  const context = (
    model: monaco.editor.ITextModel,
    position: monaco.Position,
  ) => {
    const before = model.getValueInRange(
      new monaco.Range(1, 1, position.lineNumber, position.column),
    );
    const open = before.lastIndexOf("{"),
      close = before.lastIndexOf("}");
    const inside = open > close;
    const value = inside
      ? /([a-zA-Z_]\w*)\s*(=~|!~|!=|=)\s*"?[^",]*$/.exec(before.slice(open))
      : null;
    return { inside, label: value?.[1] };
  };
  const K = monaco.languages.CompletionItemKind;
  for (const lang of ["promql", "logql"] as const)
    L.registerCompletionItemProvider(lang, {
      triggerCharacters: ["{", ",", "=", '"', "(", " "],
      provideCompletionItems(model, position) {
        const range = word(model, position);
        const src = sources[lang];
        const ctx = context(model, position);
        if (ctx.inside && ctx.label)
          return {
            suggestions: (src.values[ctx.label] ?? []).map((v) => ({
              label: v,
              kind: K.Value,
              insertText: v,
              range,
            })),
          };
        if (ctx.inside)
          return {
            suggestions: src.labels.map((l) => ({
              label: l,
              kind: K.Field,
              insertText: l,
              range,
            })),
          };
        const fns = lang === "promql" ? promqlFunctions : logqlFunctions;
        return {
          suggestions: [
            ...src.metrics.map((m) => ({
              label: m,
              kind: K.Variable,
              insertText: m,
              range,
            })),
            ...[...fns, ...promqlAggregations].map((f) => ({
              label: f,
              kind: K.Function,
              insertText: f + "($0)",
              insertTextRules:
                monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
              range,
            })),
            ...promqlKeywords.map((k) => ({
              label: k,
              kind: K.Keyword,
              insertText: k,
              range,
            })),
          ],
        };
      },
    });
  L.registerCompletionItemProvider("traceql", {
    triggerCharacters: ["{", " ", '"'],
    provideCompletionItems(model, position) {
      const range = word(model, position);
      const before = model.getValueInRange(
        new monaco.Range(1, 1, position.lineNumber, position.column),
      );
      if (/service\.name\s*=\s*"?[^"]*$/.test(before))
        return {
          suggestions: sources.traceql.metrics.map((s) => ({
            label: s,
            kind: K.Value,
            insertText: s,
            range,
          })),
        };
      return {
        suggestions: traceqlIntrinsics.map((s) => ({
          label: s,
          kind: K.Field,
          insertText: s,
          range,
        })),
      };
    },
  });
}
