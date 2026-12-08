import { LoadingPlaceholder } from "../../../components/Skeleton";
// Alert rules (#observe/rules, #observe/rules?uid=<uid>): rules by folder
// and group with their states, health and last evaluation; the editor
// (queries, expressions, condition, timing, labels, annotations, mute
// windows) with a preview; pause and resume; state and history; import.
import { useEffect, useMemo, useState } from "react";
import { Pause, Play, Plus, Trash2, Upload } from "lucide-react";
import { allows, api, message, type User } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Tone,
} from "../../../components/workspace";
import {
  fromPairs,
  hashParams,
  loadFolders,
  loadSources,
  toPairs,
  type Datasource,
  type Folder,
  type Frame,
  type Target,
} from "./api";
import { LiveForm, Pairs, useLiveForm, useLoad, Viz } from "./common";
import { newTarget, nextRefId, QueryEditor } from "./QueryEditors";
import { currentEdition, serves } from "../../../lib/edition";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

export type RuleInput = {
  title: string;
  kind: "alert" | "record";
  group: {
    id?: string;
    name: string;
    folderId: string;
    intervalSeconds: number;
  };
  queries: Target[];
  condition: string;
  for: string;
  keepFiringFor: string;
  noDataState: string;
  execErrState: string;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  record?: { metric: string; from: string } | null;
  paused: boolean;
  muteWindows: string[];
  dashboardUid?: string;
  panelId?: string;
  version?: number;
};

export type Rule = RuleInput & {
  uid: string;
  sloId?: string;
  provisionedFrom?: string;
  state: Record<string, number> | null;
  health: string;
  lastEval: string | null;
  lastError: string;
  lastDurationMs: number;
  updatedBy: string;
  updatedAt: string;
};

type Instance = {
  fingerprint: string;
  labels: Record<string, string>;
  state: string;
  value: number | null;
  startedAt: string;
  silenced: boolean;
};

type HistoryItem = {
  fingerprint: string;
  labels: Record<string, string>;
  from: string;
  to: string;
  value: number | null;
  at: string;
};

export const stateTone: Record<string, [Tone, string]> = {
  normal: ["good", "Normal"],
  pending: ["warn", "Pending"],
  firing: ["bad", "Firing"],
  recovering: ["warn", "Recovering"],
  nodata: ["unknown", "No data"],
  error: ["bad", "Error"],
  recorded: ["neutral", "Recorded"],
};
const healthTone: Record<string, [Tone, string]> = {
  ok: ["good", "Healthy"],
  error: ["bad", "Evaluation error"],
  nodata: ["unknown", "No data"],
  paused: ["neutral", "Paused"],
  unknown: ["unknown", "Not evaluated yet"],
};

export const EXPR = "__expr__";
const labelsText = (l: Record<string, string>) =>
  Object.entries(l)
    .filter(([k]) => k !== "__name__")
    .map(([k, v]) => `${k}=${v}`)
    .join(", ");

export default function AlertRules({ user }: { user: User }) {
  const canWrite = allows(user.role, "operator");
  // States change as rules evaluate (published at most every few seconds).
  const rules = useLoad(() => api<Rule[]>("/observe/rules"), [], {
    keys: ["api:/observe/rules"],
  });
  const folders = useLoad(loadFolders, [], {
    keys: ["api:/dashboard-folders"],
  });
  const [editing, setEditing] = useState<Rule | "new" | null>(null);
  const [importing, setImporting] = useState(false);
  const [open, setOpen] = useState(() => hashParams().get("uid") ?? "");
  const [search, setSearch] = useState("");
  const [kind, setKind] = useState("");
  const [state, setState] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    const follow = () => {
      if (location.hash.startsWith("#observe/rules"))
        setOpen(hashParams().get("uid") ?? "");
    };
    window.addEventListener("hashchange", follow);
    window.addEventListener("popstate", follow);
    return () => {
      window.removeEventListener("hashchange", follow);
      window.removeEventListener("popstate", follow);
    };
  }, []);
  const show = (uid: string) => {
    history.pushState(
      null,
      "",
      uid ? "#observe/rules?uid=" + encodeURIComponent(uid) : "#observe/rules",
    );
    setOpen(uid);
  };
  const folderName = (id: string) =>
    id
      ? (folders.data?.find((f) => f.id === id)?.title ??
        "A folder you cannot see")
      : "General";
  const filtered = (rules.data ?? []).filter(
    (r) =>
      (!search ||
        (r.title + " " + labelsText(r.labels ?? {}))
          .toLowerCase()
          .includes(search.toLowerCase())) &&
      (!kind || r.kind === kind) &&
      (!state || (state === "paused" ? r.paused : (r.state?.[state] ?? 0) > 0)),
  );
  const grouped = useMemo(() => {
    const m = new Map<string, Map<string, Rule[]>>();
    for (const r of filtered) {
      const f = r.group.folderId ?? "";
      if (!m.has(f)) m.set(f, new Map());
      const g = m.get(f)!;
      if (!g.has(r.group.name)) g.set(r.group.name, []);
      g.get(r.group.name)!.push(r);
    }
    return m;
  }, [filtered]);
  const act = async (r: Rule, what: "pause" | "resume" | "delete") => {
    if (
      what === "delete" &&
      !(await confirmAction({
        title: `Delete Rule “${r.title}”?`,
        body: "Its state and history are removed.",
        confirmLabel: "Delete Rule",
        danger: true,
      }))
    )
      return;
    const p =
      what === "delete"
        ? api(`/observe/rules/${r.uid}`, "DELETE")
        : api(`/observe/rules/${r.uid}/${what}`, "POST");
    p.then(() => {
      if (what === "delete") show("");
      return rules.reload();
    }).catch((e) => setError(message(e)));
  };
  const totals = (rules.data ?? []).reduce<Record<string, number>>((t, r) => {
    for (const [k, v] of Object.entries(r.state ?? {})) t[k] = (t[k] ?? 0) + v;
    return t;
  }, {});
  if (editing)
    return (
      <RuleEditor
        rule={editing === "new" ? null : editing}
        latest={
          editing === "new"
            ? null
            : rules.data?.find((r) => r.uid === editing.uid)
        }
        folders={folders.data ?? []}
        onCancel={() => setEditing(null)}
        onSaved={(r) => {
          setEditing(null);
          void rules.reload();
          show(r.uid);
        }}
      />
    );
  const current = open ? rules.data?.find((r) => r.uid === open) : undefined;
  if (open && current)
    return (
      <RuleDetail
        rule={current}
        folder={folderName(current.group.folderId)}
        canWrite={canWrite}
        onBack={() => show("")}
        onEdit={() => setEditing(current)}
        onAct={(w) => act(current, w)}
        error={error}
      />
    );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Alert Rules" }]}
        title="Alert Rules"
        actions={
          canWrite && (
            <>
              <button type="button" onClick={() => setImporting(true)}>
                <Upload size={16} aria-hidden="true" /> Import
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setEditing("new")}
              >
                <Plus size={16} aria-hidden="true" /> New Rule
              </button>
            </>
          )
        }
      />
      <ErrorBox error={error || rules.error} />
      {open && rules.data && !current && (
        <ErrorBox error="That rule is not available: it may have been deleted, or you may not see its folder." />
      )}
      <p className="ox-verdict">
        {(totals.firing ?? 0) > 0 ? (
          <Status tone="bad">
            {totals.firing}{" "}
            {totals.firing === 1 ? "instance is" : "instances are"} firing
          </Status>
        ) : (totals.pending ?? 0) > 0 ? (
          <Status tone="warn">{totals.pending} pending, none firing</Status>
        ) : rules.data ? (
          <Status tone="good">Nothing is firing</Status>
        ) : null}
        {(totals.error ?? 0) > 0 && (
          <Status tone="bad">{totals.error} with evaluation errors</Status>
        )}
      </p>
      <div className="ox-filters" role="search">
        <label>
          Search
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Title or label"
          />
        </label>
        <label>
          Kind
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">Alerting and recording</option>
            <option value="alert">Alerting</option>
            <option value="record">Recording</option>
          </select>
        </label>
        <label>
          State
          <select value={state} onChange={(e) => setState(e.target.value)}>
            <option value="">Any state</option>
            <option value="firing">Firing</option>
            <option value="pending">Pending</option>
            <option value="normal">Normal</option>
            <option value="nodata">No data</option>
            <option value="error">Error</option>
            <option value="paused">Paused</option>
          </select>
        </label>
      </div>
      {rules.loading && !rules.data && (
        <LoadingPlaceholder label="Loading rules…" />
      )}
      {rules.data && rules.data.length === 0 && (
        <Empty
          title="No Alert Rules Yet"
          action={
            canWrite ? (
              <button type="button" onClick={() => setEditing("new")}>
                New Rule
              </button>
            ) : undefined
          }
        >
          Create a rule, or import Prometheus or Grafana rule files.
        </Empty>
      )}
      {[...grouped.entries()].map(([folder, groups]) => (
        <Panel
          key={folder}
          title={folderName(folder)}
          meta={`${[...groups.values()].flat().length} rules`}
          flush
        >
          {[...groups.entries()].map(([group, list]) => (
            <div
              key={group}
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label={`Group ${group}`}
            >
              <table className="ox-table">
                <caption className="ox-caption">
                  Group {group} · every {list[0].group.intervalSeconds} s
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Rule</th>
                    <th scope="col">State</th>
                    <th scope="col">Health</th>
                    <th scope="col">Last evaluation</th>
                    {canWrite && (
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {list.map((r) => {
                    const [ht, hw] = healthTone[
                      r.paused ? "paused" : r.health
                    ] ?? ["unknown", r.health || "Unknown"];
                    return (
                      <tr key={r.uid}>
                        <th scope="row">
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => show(r.uid)}
                          >
                            {r.title}
                          </button>
                          <span className="ox-detail">
                            {r.kind === "record"
                              ? `Records ${r.record?.metric ?? ""}`
                              : labelsText(r.labels ?? {}) || "No labels"}
                          </span>
                        </th>
                        <td>
                          <StateCounts state={r.state} />
                        </td>
                        <td>
                          <Status tone={ht}>{hw}</Status>
                          {r.lastError && (
                            <span className="ox-detail">{r.lastError}</span>
                          )}
                        </td>
                        <td>
                          {r.lastEval ? <Ago at={r.lastEval} /> : "Never"}
                        </td>
                        {canWrite && (
                          <td>
                            <div className="button-row">
                              <button
                                type="button"
                                onClick={() => setEditing(r)}
                              >
                                Edit
                              </button>
                              <button
                                type="button"
                                onClick={() =>
                                  act(r, r.paused ? "resume" : "pause")
                                }
                              >
                                {r.paused ? "Resume" : "Pause"}
                              </button>
                            </div>
                          </td>
                        )}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ))}
        </Panel>
      ))}
      {importing && (
        <ImportRules
          folders={folders.data ?? []}
          onClose={() => setImporting(false)}
          onDone={() => {
            setImporting(false);
            void rules.reload();
          }}
        />
      )}
    </div>
  );
}

export function StateCounts({
  state,
}: {
  state: Record<string, number> | null;
}) {
  const entries = Object.entries(state ?? {}).filter(([, n]) => n > 0);
  if (!entries.length) return <Status tone="unknown">No instances</Status>;
  return (
    <span className="ox-states">
      {entries.map(([k, n]) => {
        const [tone, word] = stateTone[k] ?? ["neutral", k];
        return (
          <Status key={k} tone={tone}>
            {n} {word.toLowerCase()}
          </Status>
        );
      })}
    </span>
  );
}

function RuleDetail({
  rule,
  folder,
  canWrite,
  onBack,
  onEdit,
  onAct,
  error,
}: {
  rule: Rule;
  folder: string;
  canWrite: boolean;
  onBack: () => void;
  onEdit: () => void;
  onAct: (w: "pause" | "resume" | "delete") => void;
  error: string;
}) {
  const [tab, setTab] = useState("state");
  const keys = [`api:/observe/rules/${rule.uid}`];
  const state = useLoad(
    () => api<Instance[]>(`/observe/rules/${rule.uid}/state`),
    [rule.uid],
    { keys },
  );
  const hist = useLoad(
    () => api<HistoryItem[]>(`/observe/rules/${rule.uid}/history`),
    [rule.uid],
    { keys },
  );
  const [ht, hw] = healthTone[rule.paused ? "paused" : rule.health] ?? [
    "unknown",
    "Unknown",
  ];
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[
          { label: "Observe" },
          { label: "Alert Rules", onClick: onBack },
          { label: rule.title },
        ]}
        title={rule.title}
        kind={rule.kind === "record" ? "Recording rule" : "Alert rule"}
        meta={
          <>
            {folder} · {rule.group.name} · every {rule.group.intervalSeconds} s
            · <Status tone={ht}>{hw}</Status>
          </>
        }
        actions={
          canWrite && (
            <>
              <button
                type="button"
                onClick={() => onAct(rule.paused ? "resume" : "pause")}
              >
                {rule.paused ? (
                  <Play size={16} aria-hidden="true" />
                ) : (
                  <Pause size={16} aria-hidden="true" />
                )}
                {rule.paused ? "Resume" : "Pause"}
              </button>
              <button type="button" onClick={() => onAct("delete")}>
                <Trash2 size={16} aria-hidden="true" /> Delete
              </button>
              <button type="button" className="primary" onClick={onEdit}>
                Edit
              </button>
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {rule.provisionedFrom && (
        <p className="ox-note">
          Provisioned from {rule.provisionedFrom}; edits here may be replaced.
        </p>
      )}
      {rule.sloId && (
        <p className="ox-note">Managed by an SLO; change the SLO instead.</p>
      )}
      <div className="ox-two-wide">
        <Tabs
          label="Rule"
          active={tab}
          onChange={setTab}
          tabs={[
            { id: "state", label: "Instances", badge: state.data?.length },
            { id: "history", label: "State History", badge: hist.data?.length },
            { id: "queries", label: "Queries" },
          ]}
        >
          {tab === "state" && (
            <>
              <ErrorBox error={state.error} />
              {state.data && state.data.length === 0 && (
                <p className="muted">No instances yet.</p>
              )}
              {state.data && state.data.length > 0 && (
                <div
                  className="table-scroll"
                  tabIndex={0}
                  role="region"
                  aria-label="Instances"
                >
                  <table className="ox-table">
                    <thead>
                      <tr>
                        <th scope="col">Labels</th>
                        <th scope="col">State</th>
                        <th scope="col" className="num">
                          Value
                        </th>
                        <th scope="col">Since</th>
                      </tr>
                    </thead>
                    <tbody>
                      {state.data.map((i) => {
                        const [tone, word] = stateTone[i.state] ?? [
                          "neutral",
                          i.state,
                        ];
                        return (
                          <tr key={i.fingerprint}>
                            <th scope="row">
                              {labelsText(i.labels) || "No labels"}
                            </th>
                            <td>
                              <Status tone={tone}>{word}</Status>
                              {i.silenced && (
                                <span className="ox-detail">Silenced</span>
                              )}
                            </td>
                            <td className="num">{i.value ?? "Unknown"}</td>
                            <td>
                              <Ago at={i.startedAt} />
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
          {tab === "history" && (
            <>
              <ErrorBox error={hist.error} />
              {hist.data && hist.data.length === 0 && (
                <p className="muted">No state changes yet.</p>
              )}
              {hist.data && hist.data.length > 0 && (
                <div
                  className="table-scroll"
                  tabIndex={0}
                  role="region"
                  aria-label="State history"
                >
                  <table className="ox-table">
                    <thead>
                      <tr>
                        <th scope="col">When</th>
                        <th scope="col">Labels</th>
                        <th scope="col">Change</th>
                        <th scope="col" className="num">
                          Value
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {hist.data.map((h, i) => (
                        <tr key={i}>
                          <th scope="row">{formatDateTime(h.at)}</th>
                          <td>{labelsText(h.labels)}</td>
                          <td>
                            {(stateTone[h.from]?.[1] ?? h.from) || "New"} →{" "}
                            <Status tone={stateTone[h.to]?.[0] ?? "neutral"}>
                              {stateTone[h.to]?.[1] ?? h.to}
                            </Status>
                          </td>
                          <td className="num">{h.value ?? "Unknown"}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
          {tab === "queries" && (
            <ul className="ox-plain">
              {rule.queries.map((q) => (
                <li key={q.refId}>
                  <strong>{q.refId}</strong>{" "}
                  {q.datasource?.uid === EXPR ? (
                    <span>
                      Expression {String(q.type)}:{" "}
                      <code>{String(q.expression ?? "")}</code>
                    </span>
                  ) : (
                    <code>
                      {String(
                        q.expr ?? q.query ?? q.rawSql ?? JSON.stringify(q),
                      )}
                    </code>
                  )}
                  {rule.condition === q.refId && (
                    <span className="kind-tag">Condition</span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Tabs>
        <Panel title="Details">
          <Facts
            items={[
              ["Pending period", rule.for],
              ["Keep firing for", rule.keepFiringFor],
              ["No data", rule.noDataState],
              ["Errors", rule.execErrState],
              ["Labels", labelsText(rule.labels ?? {})],
              ["Summary", rule.annotations?.summary ?? ""],
              [
                "Runbook",
                rule.annotations?.runbook_url ? (
                  <a
                    href={rule.annotations.runbook_url}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {rule.annotations.runbook_url}
                  </a>
                ) : (
                  ""
                ),
              ],
              [
                "Last evaluation",
                rule.lastEval ? <Ago at={rule.lastEval} /> : "Never",
              ],
              [
                "Took",
                rule.lastDurationMs ? `${rule.lastDurationMs} ms` : "Unknown",
              ],
              ["Changed by", rule.updatedBy],
            ]}
          />
          {rule.lastError && <p className="ox-field-error">{rule.lastError}</p>}
        </Panel>
      </div>
    </div>
  );
}

// ---- The editor ----

type Window = { id: string; title: string };

const blankRule = (): RuleInput => ({
  title: "",
  kind: "alert",
  group: { name: "", folderId: "", intervalSeconds: 60 },
  queries: [],
  condition: "",
  for: "5m",
  keepFiringFor: "0s",
  noDataState: "NoData",
  execErrState: "Error",
  labels: { severity: "warning" },
  annotations: {},
  record: null,
  paused: false,
  muteWindows: [],
});

export function RuleEditor({
  rule,
  latest = rule,
  folders,
  onCancel,
  onSaved,
  initial,
}: {
  rule: Rule | null;
  /** latest is the rule as it is now, undefined once deleted. */
  latest?: Rule | null;
  folders: Folder[];
  onCancel: () => void;
  onSaved: (r: Rule) => void;
  initial?: Partial<RuleInput>;
}) {
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources"],
  });
  // Maintenance windows belong to Status: only where the edition runs it.
  const withWindows = serves(currentEdition(), "uptime");
  const windows = useLoad(
    () =>
      withWindows
        ? api<Window[]>("/uptime/maintenance").catch(() => [] as Window[])
        : Promise.resolve([] as Window[]),
    [],
    { keys: ["api:/uptime/maintenance"] },
  );
  const [r, setR] = useState<RuleInput>(() =>
    rule ? { ...rule } : { ...blankRule(), ...initial },
  );
  const [labels, setLabels] = useState(() =>
    toPairs(r.labels).filter(([k]) => k !== "severity"),
  );
  const [extra, setExtra] = useState(() =>
    toPairs(r.annotations).filter(
      ([k]) => !["summary", "description", "runbook_url"].includes(k),
    ),
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const pairs = (x: RuleInput) => ({
    r: { ...x },
    labels: toPairs(x.labels).filter(([k]) => k !== "severity"),
    extra: toPairs(x.annotations).filter(
      ([k]) => !["summary", "description", "runbook_url"].includes(k),
    ),
  });
  const live = useLiveForm(latest, {
    values: { r, labels, extra },
    init: (x: Rule) => pairs(x),
    apply: (v) => {
      setR(v.r);
      setLabels(v.labels);
      setExtra(v.extra);
    },
    version: (x) => x.version,
  });
  const [preview, setPreview] = useState<{
    instances: {
      labels: Record<string, string>;
      state: string;
      value: number | null;
    }[];
    frames: Record<string, Frame[]>;
    error?: string;
  } | null>(null);
  const alerting = (sources.data ?? []).filter((s) => s.capabilities?.alerting);
  // A new rule starts with a query on the first alerting source, a reduce
  // and a threshold, as Grafana does.
  useEffect(() => {
    if (r.queries.length || !alerting.length) return;
    const ds = alerting.find((s) => s.isDefault) ?? alerting[0];
    const a = { ...newTarget(ds), relativeTimeRange: { from: 600, to: 0 } };
    setR((x) => ({
      ...x,
      queries: [
        a,
        {
          refId: "B",
          datasource: { uid: EXPR, type: EXPR },
          type: "reduce",
          expression: "A",
          reducer: "last",
        },
        {
          refId: "C",
          datasource: { uid: EXPR, type: EXPR },
          type: "threshold",
          expression: "B",
          conditions: [{ evaluator: { type: "gt", params: [0] } }],
        },
      ],
      condition: "C",
    }));
  }, [sources.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const input = (): RuleInput => ({
    ...r,
    labels: fromPairs([
      ...labels,
      ...(r.labels.severity
        ? ([["severity", r.labels.severity]] as [string, string][])
        : []),
    ]),
    annotations: fromPairs([
      ...(["summary", "description", "runbook_url"] as const)
        .filter((k) => r.annotations[k])
        .map((k) => [k, r.annotations[k]] as [string, string]),
      ...extra,
    ]),
    record:
      r.kind === "record"
        ? (r.record ?? { metric: "", from: r.condition })
        : null,
  });
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const body = input();
      const saved = rule
        ? await api<Rule>(`/observe/rules/${rule.uid}`, "PUT", {
            ...body,
            version: live.base?.version ?? rule.version,
          })
        : await api<Rule>("/observe/rules", "POST", body);
      onSaved(saved);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  const runPreview = () => {
    setPreview(null);
    api<typeof preview>("/observe/rules/preview", "POST", { rule: input() })
      .then(setPreview)
      .catch((e) => setError(message(e)));
  };
  const setQuery = (i: number, q: Target) =>
    setR({ ...r, queries: r.queries.map((x, j) => (j === i ? q : x)) });
  const refIds = r.queries.map((q) => q.refId);
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[
          { label: "Observe" },
          { label: "Alert Rules", onClick: onCancel },
          { label: rule ? rule.title : "New Rule" },
        ]}
        title={rule ? `Edit ${rule.title}` : "New Rule"}
      />
      <form
        className="ox-form"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Panel title="1. Name and Kind">
          <div className="ox-grid">
            <Field label="Title">
              <input
                value={r.title}
                onChange={(e) => setR({ ...r, title: e.target.value })}
                required
                maxLength={190}
              />
            </Field>
            <Field label="Kind">
              <select
                value={r.kind}
                onChange={(e) =>
                  setR({ ...r, kind: e.target.value as RuleInput["kind"] })
                }
              >
                <option value="alert">Alerting rule: raises alerts</option>
                <option value="record">
                  Recording rule: writes a new metric
                </option>
              </select>
            </Field>
            <Field label="Folder">
              <select
                value={r.group.folderId}
                onChange={(e) =>
                  setR({
                    ...r,
                    group: { ...r.group, folderId: e.target.value },
                  })
                }
              >
                <option value="">General</option>
                {folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.title}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              helpDoc="observe"
              label="Group"
              hint="Rules in a group are evaluated together, in order."
            >
              <input
                value={r.group.name}
                onChange={(e) =>
                  setR({ ...r, group: { ...r.group, name: e.target.value } })
                }
                required
              />
            </Field>
            <Field label="Evaluate every (seconds)">
              <input
                type="number"
                min={10}
                max={86400}
                value={r.group.intervalSeconds}
                onChange={(e) =>
                  setR({
                    ...r,
                    group: {
                      ...r.group,
                      intervalSeconds: Number(e.target.value),
                    },
                  })
                }
              />
            </Field>
          </div>
        </Panel>
        <Panel
          title="2. Queries and Expressions"
          meta={
            <HelpTip as="span" doc="observe">
              The condition decides when the rule fires
            </HelpTip>
          }
        >
          {r.queries.map((q, i) =>
            q.datasource?.uid === EXPR ? (
              <ExpressionEditor
                key={q.refId}
                q={q}
                refIds={refIds.filter((x) => x !== q.refId)}
                onChange={(n) => setQuery(i, n)}
                onRemove={() =>
                  setR({ ...r, queries: r.queries.filter((_, j) => j !== i) })
                }
              />
            ) : (
              <RuleQuery
                key={q.refId}
                q={q}
                sources={alerting}
                onChange={(n) => setQuery(i, n)}
                onRemove={
                  r.queries.length > 1
                    ? () =>
                        setR({
                          ...r,
                          queries: r.queries.filter((_, j) => j !== i),
                        })
                    : undefined
                }
                onRun={runPreview}
              />
            ),
          )}
          <div className="button-row">
            <button
              type="button"
              disabled={!alerting.length}
              onClick={() =>
                setR({
                  ...r,
                  queries: [
                    ...r.queries,
                    {
                      ...newTarget(alerting[0], r.queries),
                      relativeTimeRange: { from: 600, to: 0 },
                    },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" /> Add a Query
            </button>
            <button
              type="button"
              onClick={() =>
                setR({
                  ...r,
                  queries: [
                    ...r.queries,
                    {
                      refId: nextRefId(r.queries),
                      datasource: { uid: EXPR, type: EXPR },
                      type: "math",
                      expression: "",
                    },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" /> Add an Expression
            </button>
          </div>
          <div className="ox-grid">
            <Field
              label={r.kind === "record" ? "Record the result of" : "Condition"}
            >
              <select
                value={
                  r.kind === "record"
                    ? (r.record?.from ?? r.condition)
                    : r.condition
                }
                onChange={(e) =>
                  r.kind === "record"
                    ? setR({
                        ...r,
                        record: {
                          metric: r.record?.metric ?? "",
                          from: e.target.value,
                        },
                        condition: e.target.value,
                      })
                    : setR({ ...r, condition: e.target.value })
                }
              >
                {refIds.map((id) => (
                  <option key={id}>{id}</option>
                ))}
              </select>
            </Field>
            {r.kind === "record" && (
              <Field label="New metric name">
                <input
                  value={r.record?.metric ?? ""}
                  pattern="[a-zA-Z_:][a-zA-Z0-9_:]*"
                  onChange={(e) =>
                    setR({
                      ...r,
                      record: {
                        from: r.record?.from ?? r.condition,
                        metric: e.target.value,
                      },
                    })
                  }
                  required
                />
              </Field>
            )}
          </div>
          <div className="button-row">
            <button type="button" onClick={runPreview}>
              Preview
            </button>
          </div>
          {preview && <Preview preview={preview} />}
        </Panel>
        {r.kind === "alert" && (
          <Panel title="3. Timing and States">
            <div className="ox-grid">
              <Field
                label="Pending period"
                hint="How long the condition must hold before firing, such as 5m."
                keepHint
              >
                <input
                  value={r.for}
                  onChange={(e) => setR({ ...r, for: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="observe"
                label="Keep firing for"
                hint="Keeps firing this long after the condition clears."
              >
                <input
                  value={r.keepFiringFor}
                  onChange={(e) =>
                    setR({ ...r, keepFiringFor: e.target.value })
                  }
                />
              </Field>
              <Field label="When there is no data">
                <select
                  value={r.noDataState}
                  onChange={(e) => setR({ ...r, noDataState: e.target.value })}
                >
                  <option value="NoData">Show No data</option>
                  <option value="Alerting">Fire</option>
                  <option value="OK">Treat as normal</option>
                  <option value="KeepLast">Keep the last state</option>
                </select>
              </Field>
              <Field label="When evaluation fails">
                <select
                  value={r.execErrState}
                  onChange={(e) => setR({ ...r, execErrState: e.target.value })}
                >
                  <option value="Error">Show Error</option>
                  <option value="Alerting">Fire</option>
                  <option value="OK">Treat as normal</option>
                  <option value="KeepLast">Keep the last state</option>
                </select>
              </Field>
            </div>
          </Panel>
        )}
        <Panel
          title={
            r.kind === "alert" ? "4. Labels and Notification Text" : "3. Labels"
          }
        >
          <div className="ox-grid">
            {r.kind === "alert" && (
              <Field label="Severity">
                <select
                  value={r.labels.severity ?? ""}
                  onChange={(e) =>
                    setR({
                      ...r,
                      labels: { ...r.labels, severity: e.target.value },
                    })
                  }
                >
                  <option value="">None</option>
                  <option value="critical">Critical</option>
                  <option value="warning">Warning</option>
                  <option value="info">Information</option>
                </select>
              </Field>
            )}
          </div>
          <Pairs label="Labels" value={labels} onChange={setLabels} />
          {r.kind === "alert" && (
            <>
              <Field label="Summary">
                <input
                  value={r.annotations.summary ?? ""}
                  onChange={(e) =>
                    setR({
                      ...r,
                      annotations: {
                        ...r.annotations,
                        summary: e.target.value,
                      },
                    })
                  }
                  placeholder="CPU above 90% on {{ $labels.instance }}"
                />
              </Field>
              <Field label="Description">
                <textarea
                  rows={3}
                  value={r.annotations.description ?? ""}
                  onChange={(e) =>
                    setR({
                      ...r,
                      annotations: {
                        ...r.annotations,
                        description: e.target.value,
                      },
                    })
                  }
                />
              </Field>
              <Field label="Runbook address">
                <input
                  type="url"
                  value={r.annotations.runbook_url ?? ""}
                  onChange={(e) =>
                    setR({
                      ...r,
                      annotations: {
                        ...r.annotations,
                        runbook_url: e.target.value,
                      },
                    })
                  }
                />
              </Field>
              <Pairs
                label="Other annotations"
                value={extra}
                onChange={setExtra}
              />
              {withWindows && (
                <fieldset className="ox-checks">
                  <legend>Mute during maintenance windows</legend>
                  {(windows.data ?? []).length === 0 && (
                    <p className="muted">
                      No maintenance windows. Create them under Status →
                      Maintenance.
                    </p>
                  )}
                  {(windows.data ?? []).map((w) => (
                    <label className="check" key={w.id}>
                      <input
                        type="checkbox"
                        checked={r.muteWindows.includes(w.id)}
                        onChange={(e) =>
                          setR({
                            ...r,
                            muteWindows: e.target.checked
                              ? [...r.muteWindows, w.id]
                              : r.muteWindows.filter((x) => x !== w.id),
                          })
                        }
                      />
                      {w.title}
                    </label>
                  ))}
                </fieldset>
              )}
            </>
          )}
        </Panel>
        <ErrorBox error={error || sources.error} />
        <LiveForm form={live} />
        <div className="button-row ox-actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : rule ? "Save the Rule" : "Create the Rule"}
          </button>
          <button type="button" onClick={onCancel}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  );
}

function RuleQuery({
  q,
  sources,
  onChange,
  onRemove,
  onRun,
}: {
  q: Target;
  sources: Datasource[];
  onChange: (q: Target) => void;
  onRemove?: () => void;
  onRun: () => void;
}) {
  const ds = sources.find((s) => s.uid === q.datasource?.uid);
  const rel = (q.relativeTimeRange as
    { from: number; to: number } | undefined) ?? { from: 600, to: 0 };
  return (
    <section className="ox-query" aria-label={`Query ${q.refId}`}>
      <header>
        <strong>{q.refId}</strong>
        <label>
          <span className="sr-only">Data source of {q.refId}</span>
          <select
            value={q.datasource?.uid ?? ""}
            onChange={(e) => {
              const next = sources.find((s) => s.uid === e.target.value);
              if (next)
                onChange({
                  ...newTarget(next),
                  refId: q.refId,
                  relativeTimeRange: rel,
                });
            }}
          >
            {!ds && (
              <option value={q.datasource?.uid}>
                {q.datasource?.uid} (not available)
              </option>
            )}
            {sources.map((s) => (
              <option key={s.uid} value={s.uid}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          Reads the last
          <select
            value={rel.from}
            onChange={(e) =>
              onChange({
                ...q,
                relativeTimeRange: { from: Number(e.target.value), to: 0 },
              })
            }
          >
            {[300, 600, 900, 1800, 3600, 10800, 21600, 86400].map((s) => (
              <option key={s} value={s}>
                {s < 3600 ? `${s / 60} minutes` : `${s / 3600} hours`}
              </option>
            ))}
          </select>
        </label>
        {onRemove && (
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove query ${q.refId}`}
            onClick={onRemove}
          >
            <Trash2 size={16} />
          </button>
        )}
      </header>
      {ds ? (
        <QueryEditor ds={ds} target={q} onChange={onChange} onRun={onRun} />
      ) : (
        <p className="muted">
          This data source is not available to you or cannot be used in rules.
        </p>
      )}
    </section>
  );
}

const reducers = ["last", "mean", "min", "max", "sum", "count"];
const evaluators: [string, string][] = [
  ["gt", "is above"],
  ["lt", "is below"],
  ["within_range", "is within"],
  ["outside_range", "is outside"],
];

function ExpressionEditor({
  q,
  refIds,
  onChange,
  onRemove,
}: {
  q: Target;
  refIds: string[];
  onChange: (q: Target) => void;
  onRemove: () => void;
}) {
  const type = String(q.type ?? "math");
  type Cond = {
    evaluator: { type: string; params: number[] };
    operator?: { type: string };
    query?: { params: string[] };
    reducer?: { type: string };
  };
  const conds = (q.conditions as Cond[] | undefined) ?? [];
  const ev = conds[0]?.evaluator ?? { type: "gt", params: [0] };
  const setEv = (e: { type: string; params: number[] }) =>
    onChange({
      ...q,
      conditions: [{ ...(conds[0] ?? {}), evaluator: e }, ...conds.slice(1)],
    });
  const settings =
    (q.settings as { mode?: string; replaceWithValue?: number } | undefined) ??
    {};
  return (
    <section className="ox-query ox-expr" aria-label={`Expression ${q.refId}`}>
      <header>
        <strong>{q.refId}</strong>
        <label>
          Expression
          <select
            value={type}
            onChange={(e) =>
              onChange({
                refId: q.refId,
                datasource: q.datasource,
                type: e.target.value,
                expression: e.target.value === "math" ? "" : (refIds[0] ?? ""),
                ...(e.target.value === "reduce" ? { reducer: "last" } : {}),
                ...(e.target.value === "threshold"
                  ? { conditions: [{ evaluator: { type: "gt", params: [0] } }] }
                  : {}),
                ...(e.target.value === "resample"
                  ? { window: "1m", downsampler: "mean", upsampler: "fillna" }
                  : {}),
                ...(e.target.value === "classic_conditions"
                  ? {
                      conditions: [
                        {
                          evaluator: { type: "gt", params: [0] },
                          operator: { type: "and" },
                          query: { params: [refIds[0] ?? "A"] },
                          reducer: { type: "last" },
                        },
                      ],
                    }
                  : {}),
              })
            }
          >
            <option value="math">Math</option>
            <option value="reduce">Reduce</option>
            <option value="threshold">Threshold</option>
            <option value="resample">Resample</option>
            <option value="classic_conditions">Classic condition</option>
          </select>
        </label>
        <button
          type="button"
          className="icon-button"
          aria-label={`Remove expression ${q.refId}`}
          onClick={onRemove}
        >
          <Trash2 size={16} />
        </button>
      </header>
      <div className="ox-options">
        {type === "math" && (
          <label className="ox-wide">
            Formula
            <input
              value={String(q.expression ?? "")}
              placeholder="$A / $B * 100"
              onChange={(e) => onChange({ ...q, expression: e.target.value })}
            />
          </label>
        )}
        {type !== "math" && type !== "classic_conditions" && (
          <label>
            Input
            <select
              value={String(q.expression ?? "")}
              onChange={(e) => onChange({ ...q, expression: e.target.value })}
            >
              {refIds.map((id) => (
                <option key={id}>{id}</option>
              ))}
            </select>
          </label>
        )}
        {type === "reduce" && (
          <>
            <label>
              Function
              <select
                value={String(q.reducer ?? "last")}
                onChange={(e) => onChange({ ...q, reducer: e.target.value })}
              >
                {reducers.map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </label>
            <label>
              Non-numbers
              <select
                value={settings.mode ?? ""}
                onChange={(e) =>
                  onChange({
                    ...q,
                    settings: { ...settings, mode: e.target.value },
                  })
                }
              >
                <option value="">Keep (strict)</option>
                <option value="dropNN">Drop</option>
                <option value="replaceNN">Replace with a value</option>
              </select>
            </label>
            {settings.mode === "replaceNN" && (
              <label>
                Replace with
                <input
                  type="number"
                  value={settings.replaceWithValue ?? 0}
                  onChange={(e) =>
                    onChange({
                      ...q,
                      settings: {
                        ...settings,
                        replaceWithValue: Number(e.target.value),
                      },
                    })
                  }
                />
              </label>
            )}
          </>
        )}
        {(type === "threshold" || type === "classic_conditions") && (
          <>
            {type === "classic_conditions" && (
              <>
                <label>
                  When
                  <select
                    value={conds[0]?.reducer?.type ?? "last"}
                    onChange={(e) =>
                      onChange({
                        ...q,
                        conditions: [
                          {
                            ...(conds[0] ?? { evaluator: ev }),
                            reducer: { type: e.target.value },
                          },
                        ],
                      })
                    }
                  >
                    {reducers.map((x) => (
                      <option key={x}>{x}</option>
                    ))}
                  </select>
                </label>
                <label>
                  Of
                  <select
                    value={conds[0]?.query?.params?.[0] ?? refIds[0]}
                    onChange={(e) =>
                      onChange({
                        ...q,
                        conditions: [
                          {
                            ...(conds[0] ?? { evaluator: ev }),
                            query: { params: [e.target.value] },
                          },
                        ],
                      })
                    }
                  >
                    {refIds.map((id) => (
                      <option key={id}>{id}</option>
                    ))}
                  </select>
                </label>
              </>
            )}
            <label>
              Fires when the input
              <select
                value={ev.type}
                onChange={(e) =>
                  setEv({
                    type: e.target.value,
                    params: e.target.value.includes("range")
                      ? [ev.params[0] ?? 0, ev.params[1] ?? 100]
                      : [ev.params[0] ?? 0],
                  })
                }
              >
                {evaluators.map(([v, w]) => (
                  <option key={v} value={v}>
                    {w}
                  </option>
                ))}
              </select>
            </label>
            <label>
              {ev.type.includes("range") ? "From" : "Value"}
              <input
                type="number"
                step="any"
                value={ev.params[0] ?? 0}
                onChange={(e) =>
                  setEv({
                    ...ev,
                    params: [Number(e.target.value), ...ev.params.slice(1)],
                  })
                }
              />
            </label>
            {ev.type.includes("range") && (
              <label>
                To
                <input
                  type="number"
                  step="any"
                  value={ev.params[1] ?? 0}
                  onChange={(e) =>
                    setEv({
                      ...ev,
                      params: [ev.params[0] ?? 0, Number(e.target.value)],
                    })
                  }
                />
              </label>
            )}
          </>
        )}
        {type === "resample" && (
          <>
            <label>
              Window
              <input
                value={String(q.window ?? "1m")}
                onChange={(e) => onChange({ ...q, window: e.target.value })}
              />
            </label>
            <label>
              Downsample with
              <select
                value={String(q.downsampler ?? "mean")}
                onChange={(e) =>
                  onChange({ ...q, downsampler: e.target.value })
                }
              >
                {["mean", "min", "max", "sum", "last"].map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </label>
            <label>
              Upsample with
              <select
                value={String(q.upsampler ?? "fillna")}
                onChange={(e) => onChange({ ...q, upsampler: e.target.value })}
              >
                <option value="fillna">Leave gaps</option>
                <option value="pad">Repeat the last value</option>
                <option value="backfilling">Use the next value</option>
              </select>
            </label>
          </>
        )}
      </div>
    </section>
  );
}

function Preview({
  preview,
}: {
  preview: {
    instances: {
      labels: Record<string, string>;
      state: string;
      value: number | null;
    }[];
    frames: Record<string, Frame[]>;
    error?: string;
  };
}) {
  const firing = preview.instances.filter((i) => i.state === "firing").length;
  const series = Object.values(preview.frames ?? {})
    .flat()
    .filter((f) => f.fields.some((x) => x.type === "time"));
  return (
    <div className="ox-preview-box" aria-live="polite">
      <ErrorBox error={preview.error ?? ""} />
      <p>
        {preview.instances.length === 0 ? (
          <Status tone="unknown">
            No instances: the condition returned no data
          </Status>
        ) : firing ? (
          <Status tone="bad">
            {firing} of {preview.instances.length} would fire now
          </Status>
        ) : (
          <Status tone="good">
            None of {preview.instances.length} would fire now
          </Status>
        )}
      </p>
      {series.length > 0 && (
        <Viz
          type="timeseries"
          title="Preview"
          frames={series}
          range={{ from: "now-1h", to: "now" }}
          height={200}
        />
      )}
      {preview.instances.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Preview instances"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Labels</th>
                <th scope="col">State</th>
                <th scope="col" className="num">
                  Value
                </th>
              </tr>
            </thead>
            <tbody>
              {preview.instances.map((i, n) => {
                const [tone, word] = stateTone[i.state] ?? ["neutral", i.state];
                return (
                  <tr key={n}>
                    <th scope="row">{labelsText(i.labels) || "No labels"}</th>
                    <td>
                      <Status tone={tone}>{word}</Status>
                    </td>
                    <td className="num">{i.value ?? "Unknown"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

type ImportResult = {
  rules: { rule: RuleInput; uid?: string; error?: string }[];
  errors: string[];
  dryRun: boolean;
};

function ImportRules({
  folders,
  onClose,
  onDone,
}: {
  folders: Folder[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [format, setFormat] = useState("prometheus");
  const [content, setContent] = useState("");
  const [folderId, setFolder] = useState("");
  const [plan, setPlan] = useState<ImportResult | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const send = (dryRun: boolean) => {
    setBusy(true);
    setError("");
    api<ImportResult>("/observe/rules/import", "POST", {
      format,
      content,
      folderId,
      dryRun,
    })
      .then((r) => {
        if (dryRun) setPlan(r);
        else if (r.errors.length || r.rules.some((x) => x.error)) setPlan(r);
        else onDone();
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title="Import Rules" onClose={onClose} wide>
      <div className="ox-grid">
        <Field label="Format">
          <select
            value={format}
            onChange={(e) => {
              setFormat(e.target.value);
              setPlan(null);
            }}
          >
            <option value="prometheus">Prometheus rule file (YAML)</option>
            <option value="grafana">
              Grafana alerting provisioning (YAML or JSON)
            </option>
          </select>
        </Field>
        <Field label="Folder">
          <select value={folderId} onChange={(e) => setFolder(e.target.value)}>
            <option value="">General</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.title}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Field label="File contents">
        <textarea
          rows={12}
          spellCheck={false}
          className="ox-mono"
          value={content}
          onChange={(e) => {
            setContent(e.target.value);
            setPlan(null);
          }}
        />
      </Field>
      <label className="ox-file">
        Or read a file
        <input
          type="file"
          accept=".yml,.yaml,.json"
          onChange={(e) =>
            void e.target.files?.[0]?.text().then((t) => {
              setContent(t);
              setPlan(null);
            })
          }
        />
      </label>
      <ErrorBox error={error} />
      {plan && (
        <div className="ox-preview-box" aria-live="polite">
          <p>
            {plan.dryRun ? "Dry run: " : ""}
            {plan.rules.filter((x) => !x.error).length} rules{" "}
            {plan.dryRun ? "would be imported" : "imported"}
            {plan.rules.some((x) => x.error)
              ? `, ${plan.rules.filter((x) => x.error).length} with problems`
              : ""}
            .
          </p>
          <ul className="ox-plain">
            {plan.errors.map((e) => (
              <li key={e}>
                <Status tone="bad">{e}</Status>
              </li>
            ))}
            {plan.rules.map((x, i) => (
              <li key={i}>
                {x.error ? (
                  <Status tone="bad">
                    {x.rule.title || "A rule"}: {x.error}
                  </Status>
                ) : (
                  <Status tone="good">
                    {x.rule.title} in group {x.rule.group?.name}
                  </Status>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className="button-row">
        <button
          type="button"
          onClick={() => send(true)}
          disabled={busy || !content.trim()}
        >
          Check (Dry Run)
        </button>
        <button
          type="button"
          className="primary"
          onClick={() => send(false)}
          disabled={busy || !plan?.dryRun || plan.rules.every((x) => x.error)}
        >
          Import
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
      {!plan && (
        <p className="muted ox-small">
          Run a dry run first; Import is offered once it has been checked.
        </p>
      )}
    </Modal>
  );
}
