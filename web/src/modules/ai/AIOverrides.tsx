// Overrides on AI Permissions (docs/AI.md#overrides): rules finer than a
// page, for one of its tabs or for one item found by search. They are
// staged with the matrix's other changes and saved after review.
import { useEffect, useState, type FormEvent } from "react";
import { searchGet } from "../search/client";
import type { Hit } from "../../lib/search";
import { Field, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  effectLabels,
  effectsFor,
  isOverride,
  itemKindOf,
  nodeTitle,
  ruleKey,
  type Effect,
  type Layer,
  type Rule,
  type Tree,
} from "./model";

export type Change = {
  node: string;
  capability: string;
  itemKind?: string;
  itemId?: string;
  effect: Effect;
};

type Row = Change & { key: string; saved: Effect | null; label: string };

export function Overrides({
  tree,
  layer,
  rules,
  pending,
  names,
  onStage,
  onUnstage,
}: {
  tree: Tree;
  layer: Layer;
  rules: Rule[];
  pending: Record<string, Change>;
  names: Record<string, string>;
  onStage: (c: Change, name?: string) => void;
  onUnstage: (key: string) => void;
}) {
  const caps = tree.capabilities;
  const capTitle = (id: string) => caps.find((c) => c.id === id)?.title ?? id;
  const label = (c: Change) =>
    nodeTitle(tree, c.node) +
    (c.itemKind
      ? ": " +
        (names[c.itemKind + ":" + c.itemId] ?? `${c.itemKind} ${c.itemId}`)
      : "");
  // Saved overrides with any staged change over them, then new staged ones.
  const rows: Row[] = [];
  const seen = new Set<string>();
  for (const r of rules.filter(isOverride)) {
    const key = ruleKey(r);
    seen.add(key);
    const c = pending[key];
    rows.push({
      ...r,
      key,
      saved: r.effect,
      effect: c?.effect ?? r.effect,
      label: label(r),
    });
  }
  for (const [key, c] of Object.entries(pending))
    if (!seen.has(key) && isOverride(c))
      rows.push({ ...c, key, saved: null, label: label(c) });

  return (
    <Panel title="Overrides">
      <HelpTip doc="ai" section="Overrides">
        An override sets one capability for one tab of a page, or for one item
        such as a server or a Flow. It wins over the page's rule for that tab or
        item, and a deny still wins over every allow.
      </HelpTip>
      {rows.length === 0 ? (
        <p className="muted">No overrides for these rules.</p>
      ) : (
        <TableWrap label="Overrides">
          <table>
            <thead>
              <tr>
                <th scope="col">Tab Or Item</th>
                <th scope="col">Capability</th>
                <th scope="col">Effect</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const changed = r.saved !== r.effect;
                return (
                  <tr key={r.key}>
                    <th scope="row" data-label="Tab Or Item">
                      {r.label}
                    </th>
                    <td data-label="Capability">{capTitle(r.capability)}</td>
                    <td data-label="Effect">
                      {r.effect === "inherit"
                        ? "Removed"
                        : effectLabels[r.effect]}
                      {changed && (
                        <small className="muted ai-sub">
                          {r.saved
                            ? `Was ${effectLabels[r.saved]}, not saved`
                            : "New, not saved"}
                        </small>
                      )}
                    </td>
                    <td data-label="Actions" className="row-actions">
                      {changed ? (
                        <button type="button" onClick={() => onUnstage(r.key)}>
                          Undo
                        </button>
                      ) : (
                        <button
                          type="button"
                          className="danger"
                          onClick={() =>
                            onStage({
                              node: r.node,
                              capability: r.capability,
                              itemKind: r.itemKind,
                              itemId: r.itemId,
                              effect: "inherit",
                            })
                          }
                        >
                          Remove
                        </button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <AddOverride tree={tree} layer={layer} onStage={onStage} />
    </Panel>
  );
}

function AddOverride({
  tree,
  layer,
  onStage,
}: {
  tree: Tree;
  layer: Layer;
  onStage: (c: Change, name?: string) => void;
}) {
  const pages = tree.categories.flatMap((c) =>
    c.pages.map((p) => ({ ...p, category: c.title })),
  );
  const [page, setPage] = useState(pages[0]?.key ?? "");
  const [target, setTarget] = useState<"tab" | "item">("item");
  const [tab, setTab] = useState("");
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<Hit[]>([]);
  const [item, setItem] = useState<Hit | null>(null);
  const [capability, setCapability] = useState(tree.capabilities[0]?.id ?? "");
  const effects = effectsFor(layer).filter((e) => e !== "inherit");
  const [effect, setEffect] = useState<Effect>(effects[effects.length - 1]);
  const tabs = pages.find((p) => p.key === page)?.tabs ?? [];

  useEffect(() => setEffect(effects[effects.length - 1]), [layer]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    setTab(tabs[0]?.key ?? "");
    if (tabs.length === 0) setTarget("item");
  }, [page]); // eslint-disable-line react-hooks/exhaustive-deps
  // Items are found with the product's search, in the caller's own reach.
  useEffect(() => {
    if (target !== "item" || q.trim().length < 2) {
      setHits([]);
      return;
    }
    const ctl = new AbortController();
    const t = setTimeout(() => {
      searchGet<{ hits: Hit[] }>(
        "/search/results?limit=8&q=" + encodeURIComponent(q.trim()),
        ctl.signal,
      )
        .then((r) => setHits(r.hits ?? []))
        .catch(() => setHits([]));
    }, 250);
    return () => {
      clearTimeout(t);
      ctl.abort();
    };
  }, [q, target]);

  const ready =
    !!capability &&
    (target === "tab" ? !!tab : !!item && !!itemKindOf(item.type));
  function submit(e: FormEvent) {
    e.preventDefault();
    if (!ready) return;
    if (target === "tab") onStage({ node: tab, capability, effect });
    else if (item) {
      const kind = itemKindOf(item.type);
      onStage(
        { node: page, capability, itemKind: kind, itemId: item.id, effect },
        item.name,
      );
      setItem(null);
      setQ("");
    }
  }

  return (
    <form className="ai-override" onSubmit={submit}>
      <h3>Add Override</h3>
      <div className="ai-override-fields">
        <Field label="Page">
          <select value={page} onChange={(e) => setPage(e.target.value)}>
            {tree.categories.map((c) => (
              <optgroup key={c.key} label={c.title}>
                {c.pages.map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.title}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
        </Field>
        <Field label="Applies To">
          <select
            value={target}
            onChange={(e) => setTarget(e.target.value as "tab" | "item")}
          >
            <option value="item">One Item</option>
            <option value="tab" disabled={tabs.length === 0}>
              One Tab{tabs.length === 0 ? " (none on this page)" : ""}
            </option>
          </select>
        </Field>
        {target === "tab" ? (
          <Field label="Tab">
            <select value={tab} onChange={(e) => setTab(e.target.value)}>
              {tabs.map((t) => (
                <option key={t.key} value={t.key}>
                  {t.title}
                </option>
              ))}
            </select>
          </Field>
        ) : (
          <Field label="Item" hint="Type at least two letters to search.">
            <input
              type="search"
              value={item ? item.name : q}
              placeholder="Server, container, Flow..."
              onChange={(e) => {
                setItem(null);
                setQ(e.target.value);
              }}
            />
          </Field>
        )}
        <Field label="Capability">
          <select
            value={capability}
            onChange={(e) => setCapability(e.target.value)}
          >
            {tree.capabilities.map((c) => (
              <option key={c.id} value={c.id}>
                {c.title}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Effect">
          <select
            value={effect}
            onChange={(e) => setEffect(e.target.value as Effect)}
          >
            {effects.map((e) => (
              <option key={e} value={e}>
                {effectLabels[e]}
              </option>
            ))}
          </select>
        </Field>
      </div>
      {target === "item" && !item && hits.length > 0 && (
        <ul className="ai-hits" aria-label="Matching items">
          {hits.map((h) => (
            <li key={h.type + h.id}>
              <button
                type="button"
                className="link-button"
                onClick={() => setItem(h)}
              >
                {h.name}
              </button>{" "}
              <small className="muted">{h.type.replace(/_/g, " ")}</small>
            </li>
          ))}
        </ul>
      )}
      {target === "item" &&
        !item &&
        q.trim().length >= 2 &&
        hits.length === 0 && (
          <p className="muted small" role="status">
            No item matches.
          </p>
        )}
      <div className="form-actions">
        <button type="submit" disabled={!ready}>
          Add To Changes
        </button>
      </div>
    </form>
  );
}
