import { LoadingPlaceholder } from "../../../components/Skeleton";
import { useEffect, useMemo, useState } from "react";
import { ChevronLeft, ChevronRight, RotateCcw, Save, X } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Modal } from "../../../components/ui";
import Builder, { noSelection, type Selection } from "./Builder";
import {
  diffGraphs,
  lineDiff,
  type FieldChange,
  type GraphDiff,
  type Status,
} from "./diff";
import { normalizeGraph, type Graph, type NodeSpec } from "./graph";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";
import { workPane } from "../../../lib/workpane";

type Version = {
  version: number;
  kind: string;
  savedBy: string;
  savedAt: string;
  note: string;
  graph?: Graph;
  definition?: unknown;
};

// Side is a saved version, or the editor's unsaved draft.
export type Side = number | "draft";

const statusWords: Record<Status, string> = {
  added: "added",
  removed: "removed",
  changed: "changed",
  moved: "moved",
};

// FlowCompare reviews the changes between two versions of a Flow, or
// between the saved version and the unsaved draft, drawn on one read-only
// canvas with a list of the changes.
export function FlowCompare({
  flowId,
  version,
  draft,
  dirty,
  from: initialFrom,
  to: initialTo,
  specList,
  onClose,
  onSave,
  onRestored,
  onError,
}: {
  flowId: string;
  // version is the Flow's current saved version.
  version: number;
  draft: Graph;
  dirty: boolean;
  from: number;
  to: Side;
  specList: NodeSpec[];
  onClose: () => void;
  onSave?: () => void;
  onRestored: (f: { version: number }) => void;
  onError: (e: string) => void;
}) {
  const [list, setList] = useState<Version[] | null>(null);
  const [from, setFrom] = useState(initialFrom);
  const [to, setTo] = useState<Side>(initialTo);
  const [full, setFull] = useState<Record<number, Version>>({});
  // pick is the change being looked at, once one is chosen.
  const [pick, setPick] = useState(-1);
  const [focus, setFocus] = useState<{ id: string; at: number }>();
  const [selection, setSelection] = useState<Selection>(noSelection);
  const [confirm, setConfirm] = useState(false);
  const specs = useMemo(
    () => Object.fromEntries(specList.map((s) => [s.type, s])),
    [specList],
  );
  const loadList = () =>
    api<Version[]>(`/flows/${flowId}/versions`)
      .then(setList)
      .catch((e) => onError(message(e)));
  useEffect(() => {
    void loadList();
  }, [flowId, version]);
  useLive(["api:/flows"], loadList);
  useEffect(() => {
    setFrom(initialFrom);
    setTo(initialTo);
  }, [initialFrom, initialTo]);
  // Saved versions do not change; each is read once.
  useEffect(() => {
    for (const v of [from, to])
      if (typeof v === "number" && !full[v])
        api<Version>(`/flows/${flowId}/versions/${v}`)
          .then((x) => setFull((f) => ({ ...f, [v]: x })))
          .catch((e) => onError(message(e)));
  }, [from, to]);

  const older = full[from];
  const newer = to === "draft" ? undefined : full[to];
  const ready = !!older && (to === "draft" || !!newer);
  const graphs =
    older?.kind === "graph" && (to === "draft" || newer?.kind === "graph");
  const diff: GraphDiff | null = useMemo(
    () =>
      ready && graphs
        ? diffGraphs(
            normalizeGraph(older!.graph),
            to === "draft" ? draft : normalizeGraph(newer!.graph),
          )
        : null,
    [ready, graphs, older, newer, to, draft],
  );
  const rows = diff
    ? [
        ...diff.nodes.map((n) => ({ key: "n:" + n.id, node: n.id })),
        ...diff.edges.map((e) => ({ key: "e:" + e.id, node: "" })),
        ...diff.flow.map((f, i) => ({ key: "f:" + i, node: "" })),
      ]
    : [];
  const at = Math.min(pick, rows.length - 1);
  const go = (i: number) => {
    const r = rows[(i + rows.length) % rows.length];
    if (!r) return;
    setPick((i + rows.length) % rows.length);
    if (r.node) {
      setFocus({ id: r.node, at: Date.now() });
      setSelection({ ...noSelection, nodes: [r.node] });
    }
  };
  // [ and ] step through the changes.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (t && /INPUT|TEXTAREA|SELECT/.test(t.tagName)) return;
      if (e.key === "[") go(at < 0 ? rows.length - 1 : at - 1);
      if (e.key === "]") go(at + 1);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  const chosen =
    selection.nodes.length === 1
      ? diff?.nodes.find((n) => n.id === selection.nodes[0])
      : undefined;

  const label = (v: Side) =>
    v === "draft"
      ? "Unsaved Draft"
      : `Version ${v}${v === version ? " (current)" : ""}`;
  const title =
    to === "draft"
      ? "Review Changes"
      : `Compare Version ${from} With Version ${to}`;
  const saved = list?.find((v) => v.version === (to === "draft" ? from : to));

  return (
    <section className="bn-compare" aria-label={title}>
      <div className="bn-bar" role="toolbar" aria-label="Compare">
        <strong className="bn-compare-title">{title}</strong>
        {to === "draft" ? (
          <span className="muted small">
            Unsaved draft against version {from}
            {diff
              ? ` · ${diff.count} ${diff.count === 1 ? "change" : "changes"}`
              : ""}
          </span>
        ) : (
          <span className="bn-compare-pick">
            <select
              aria-label="Older version"
              value={from}
              onChange={(e) => setFrom(Number(e.target.value))}
            >
              {(list ?? []).map((v) => (
                <option key={v.version} value={v.version}>
                  {label(v.version)}
                </option>
              ))}
            </select>
            <span aria-hidden="true">→</span>
            <select
              aria-label="Newer version"
              value={to}
              onChange={(e) => setTo(Number(e.target.value))}
            >
              {(list ?? []).map((v) => (
                <option key={v.version} value={v.version}>
                  {label(v.version)}
                </option>
              ))}
            </select>
          </span>
        )}
        <span className="bn-spacer" />
        <button
          type="button"
          disabled={!rows.length}
          onClick={() => go(at < 0 ? rows.length - 1 : at - 1)}
          title="Previous change ([)"
        >
          <ChevronLeft size={16} /> Previous Change
        </button>
        <button
          type="button"
          disabled={!rows.length}
          onClick={() => go(at + 1)}
          title="Next change (])"
        >
          Next Change <ChevronRight size={16} />
        </button>
        {to !== "draft" && from !== version && (
          <button type="button" onClick={() => setConfirm(true)}>
            <RotateCcw size={16} /> Restore Version {from}
          </button>
        )}
        <button type="button" onClick={onClose}>
          <X size={16} /> {to === "draft" ? "Back to Builder" : "Close"}
        </button>
        {to === "draft" && onSave && (
          <button type="button" className="primary" onClick={onSave}>
            <Save size={16} /> Save
          </button>
        )}
      </div>
      {!ready ? (
        <LoadingPlaceholder label="Loading versions…" />
      ) : !graphs ? (
        <JsonCompare
          before={older!.graph ?? older!.definition}
          after={to === "draft" ? draft : (newer!.graph ?? newer!.definition)}
        />
      ) : (
        <div className="bn-compare-body" ref={workPane}>
          <div className="bn-compare-canvas">
            <Builder
              graph={diff!.merged}
              specs={specs}
              specList={specList}
              onChange={() => {}}
              selection={selection}
              onSelection={(s) => {
                setSelection(s);
                const i = rows.findIndex(
                  (r) => r.node && r.node === s.nodes[0],
                );
                if (i >= 0) setPick(i);
              }}
              readOnly
              diff={diff!.status}
              focus={focus}
            />
            <div className="bn-legend" aria-label="Legend">
              <span>
                <i className="dot added" /> Added
              </span>
              <span>
                <i className="dot removed" /> Removed
              </span>
              <span>
                <i className="dot changed" /> Changed
              </span>
              <span>
                <i className="dot moved" /> Moved only (dashed outline)
              </span>
            </div>
          </div>
          <aside className="bn-compare-side" aria-label="Changes">
            {diff!.count === 0 ? (
              <p className="muted">
                {to === "draft"
                  ? `No changes since version ${from}.`
                  : `No changes between version ${from} and version ${to}.`}
              </p>
            ) : (
              <>
                <h4>
                  {diff!.count} {diff!.count === 1 ? "Change" : "Changes"}
                </h4>
                <ul className="bn-changes">
                  {diff!.nodes.map((n, i) => (
                    <li key={n.id}>
                      <button
                        type="button"
                        className={at === i ? "on" : ""}
                        onClick={() => go(i)}
                      >
                        <i className={"dot " + n.status} />
                        <strong>{n.name}</strong>{" "}
                        <span className="muted">{statusWords[n.status]}</span>
                      </button>
                    </li>
                  ))}
                  {diff!.edges.map((e, i) => (
                    <li key={e.id}>
                      <button
                        type="button"
                        className={at === diff!.nodes.length + i ? "on" : ""}
                        onClick={() => go(diff!.nodes.length + i)}
                      >
                        <i className={"dot " + e.status} />
                        <span className="muted">Connection</span> {e.from} →{" "}
                        {e.to}{" "}
                        <span className="muted">{statusWords[e.status]}</span>
                      </button>
                    </li>
                  ))}
                </ul>
                {chosen && chosen.fields.length > 0 && (
                  <>
                    <h4>{chosen.name}</h4>
                    <Fields fields={chosen.fields} />
                  </>
                )}
                {diff!.flow.length > 0 && (
                  <>
                    <h4>Flow Changes</h4>
                    <Fields fields={diff!.flow} />
                  </>
                )}
              </>
            )}
            {saved && (
              <p className="muted small">
                Version {saved.version} was saved by {saved.savedBy} on{" "}
                {formatDateTime(saved.savedAt)}
                {saved.note ? `. Note: "${saved.note}"` : ""}.
              </p>
            )}
          </aside>
        </div>
      )}
      {confirm && (
        <Modal
          title={`Restore Version ${from}`}
          onClose={() => setConfirm(false)}
        >
          <p>
            Saves version {from} as version {version + 1}. Version {version}{" "}
            stays in the list.
            {dirty && " Unsaved changes in the editor are discarded."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() =>
                void api<{ version: number }>(
                  `/flows/${flowId}/versions/${from}/restore`,
                  "POST",
                  { version },
                )
                  .then((f) => {
                    setConfirm(false);
                    onRestored(f);
                  })
                  .catch((e) => {
                    setConfirm(false);
                    onError(message(e));
                  })
              }
            >
              <RotateCcw size={16} /> Restore
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

// Fields shows field-by-field changes; long values as a line diff.
function Fields({ fields }: { fields: FieldChange[] }) {
  return (
    <div className="bn-fields">
      {fields.map((f, i) => (
        <div key={i} className="bn-field">
          <div className="bn-field-label">{f.label}</div>
          {lineDiff(f.before, f.after).map((l, j) => (
            <div key={j} className={"bn-line " + l.kind}>
              <span aria-hidden="true">
                {l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}
              </span>
              <span className="sr-only">
                {l.kind === "add"
                  ? "Added: "
                  : l.kind === "del"
                    ? "Removed: "
                    : ""}
              </span>
              {l.text || " "}
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}

// JsonCompare shows Outline versions, which have no graph, as JSON.
function JsonCompare({ before, after }: { before: unknown; after: unknown }) {
  const lines = lineDiff(
    JSON.stringify(before ?? null, null, 2),
    JSON.stringify(after ?? null, null, 2),
  );
  return (
    <div className="bn-fields bn-json-compare" aria-label="JSON changes">
      <HelpTip doc="flows.builder" className="muted small">
        One side is an Outline version, so the versions are compared as JSON.
      </HelpTip>
      <div className="bn-field">
        {lines.map((l, j) => (
          <div key={j} className={"bn-line " + l.kind}>
            <span aria-hidden="true">
              {l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}
            </span>
            {l.text || " "}
          </div>
        ))}
      </div>
    </div>
  );
}
