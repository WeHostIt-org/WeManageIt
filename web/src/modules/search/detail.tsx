// Levels of detail for search results (lib/search-detail.ts): the level
// control, the Custom checklist, a result row's extras, and the Search card
// in Your Account. The palette and the search page share them.
import { useEffect, useId, useState, type CSSProperties } from "react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  choose,
  commonItems,
  keyFieldGroups,
  keyItem,
  levelLabels,
  rowLines,
  shown,
  shows,
  statusLabel,
  tiers,
  toggle,
  type DetailLevel,
  type KeyFieldGroup,
  type SearchDetailPrefs,
} from "../../lib/search-detail";
import {
  saveSearchDetail,
  useSearchDetail,
} from "../../lib/search-detail-sync";
import type { Hit, SearchTypes } from "../../lib/search";
import { titleCase } from "../../lib/workspaces";
import { ErrorBox } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { Marked, TypeIcon } from "./parts";
import { searchGet } from "./client";
import "./search.css";

const levels: DetailLevel[] = [...tiers, "custom"];

/** DetailLevel is the level radio group: five tiers and Custom. */
export function DetailLevelControl({
  value,
  onChange,
  compact = false,
}: {
  value: SearchDetailPrefs;
  onChange: (p: SearchDetailPrefs) => void;
  compact?: boolean;
}) {
  const name = useId();
  return (
    <fieldset
      className={"segmented search-detail-levels" + (compact ? " compact" : "")}
    >
      <legend>Detail</legend>
      {levels.map((l) => (
        <label key={l}>
          <input
            type="radio"
            name={name}
            checked={value.level === l}
            onChange={() => onChange(choose(value, l))}
          />
          {levelLabels[l]}
        </label>
      ))}
    </fieldset>
  );
}

/** DetailItems is the Custom checklist: the common items, then each
 * type's key fields. A tick changes the level to Custom. */
export function DetailItems({
  value,
  groups,
  onChange,
}: {
  value: SearchDetailPrefs;
  groups: KeyFieldGroup[];
  onChange: (p: SearchDetailPrefs) => void;
}) {
  const set = shown(value);
  const box = (item: string, label: string, type?: string, field?: string) => (
    <label key={item} className="check">
      <input
        type="checkbox"
        checked={type && field ? shows(set, field, type) : shows(set, item)}
        disabled={item === "name"}
        onChange={() => onChange(toggle(value, item, groups))}
      />
      {label}
    </label>
  );
  return (
    <div className="search-detail-items">
      <fieldset>
        <legend>Every Result</legend>
        {commonItems.map((c) => box(c.id, c.label))}
      </fieldset>
      {groups.map((g) => (
        <fieldset key={g.type}>
          <legend>{titleCase(g.label)}</legend>
          {g.fields.map((f) =>
            box(keyItem(g.type, f.name), f.label, g.type, f.name),
          )}
        </fieldset>
      ))}
    </div>
  );
}

// singular names one result of a type: Compose stacks to Compose stack.
export function singular(label: string) {
  if (label === "People") return "Person";
  if (/ies$/.test(label)) return label.replace(/ies$/, "y");
  if (/(ss|us)$/.test(label)) return label;
  return label.replace(/s$/, "");
}

/** typeLabelOf names a hit's type for its row. */
export function typeLabelOf(types: SearchTypes | null, type: string) {
  const t = types?.types.find((x) => x.name === type);
  return titleCase(singular(t?.label ?? type));
}

function fieldLabel(types: SearchTypes | null, type: string, field: string) {
  const f = types?.types
    .find((t) => t.name === type)
    ?.fields?.find((x) => x.name === field);
  return titleCase(f?.label || field);
}

/** HitBody is a result row's text: the name in bold with its matches, the
 * type as a quiet label, then the extras the level shows. ids lets the
 * palette's option name itself with the name and type and describe
 * itself with the rest. */
export function HitBody({
  hit,
  set,
  types,
  idBase,
}: {
  hit: Hit;
  set: Set<string>;
  types: SearchTypes | null;
  idBase: string;
}) {
  const where = shows(set, "location")
    ? hit.context.map((c) => c.name).join(" › ")
    : "";
  const status =
    shows(set, "status") && hit.status ? statusLabel(hit.status) : "";
  const snippet = shows(set, "snippet") ? hit.snippet : undefined;
  const keys = (hit.fields ?? []).filter((f) => shows(set, f.name, hit.type));
  const facts: string[] = [];
  // The matched text already shows a matching description.
  if (
    shows(set, "description") &&
    hit.detail &&
    !(snippet?.field === "description")
  )
    facts.push(hit.detail);
  for (const k of keys)
    facts.push(fieldLabel(types, hit.type, k.name) + ": " + k.value);
  if (shows(set, "id")) facts.push("ID: " + hit.id);
  if (shows(set, "changed") && hit.changed)
    facts.push(
      "Changed " +
        formatDateTime(hit.changed, {
          year: "numeric",
          month: "short",
          day: "numeric",
          hour: "numeric",
          minute: "2-digit",
        }),
    );
  const tags = shows(set, "tags") ? (hit.tags ?? []) : [];
  const snippetLabel =
    snippet &&
    (snippet.field === "keyword"
      ? "Matched"
      : snippet.field === "description"
        ? "Description"
        : fieldLabel(types, hit.type, snippet.field));
  return (
    <span className="hit-body">
      <span className="hit-head">
        <strong className="hit-name" id={idBase + "-label"} title={hit.name}>
          <Marked text={hit.name} spans={hit.highlight} />
        </strong>
        {shows(set, "type") && (
          <span className="hit-type" id={idBase + "-type"}>
            {typeLabelOf(types, hit.type)}
          </span>
        )}
      </span>
      {(where || status) && (
        <span className="hit-line" id={idBase + "-where"}>
          {where && (
            <span className="hit-where" title={where}>
              {where}
            </span>
          )}
          {status && (
            <span className="hit-status">
              <span className="sr-only">Status </span>
              {status}
            </span>
          )}
        </span>
      )}
      {snippet && (
        <span
          className="hit-line hit-snippet"
          id={idBase + "-snippet"}
          title={snippet.text}
        >
          <span className="hit-key">{snippetLabel}: </span>
          <Marked text={snippet.text} spans={snippet.matches} />
        </span>
      )}
      {tags.length > 0 && (
        <span className="hit-line hit-tags" id={idBase + "-tags"}>
          <span className="sr-only">Tags </span>
          {tags.map((t) => (
            <span key={t} className="hit-tag">
              {t}
            </span>
          ))}
        </span>
      )}
      {facts.length > 0 && (
        <span
          className="hit-line hit-facts"
          id={idBase + "-facts"}
          title={facts.join(" · ")}
        >
          {facts.join(" · ")}
        </span>
      )}
    </span>
  );
}

/** describedBy lists the ids of the extras HitBody drew for a hit, for an
 * option's accessible description (name and type are its label). */
export function describedBy(hit: Hit, set: Set<string>, idBase: string) {
  const ids: string[] = [];
  const has = (i: string) => shows(set, i);
  if ((has("location") && hit.context.length) || (has("status") && hit.status))
    ids.push(idBase + "-where");
  if (has("snippet") && hit.snippet) ids.push(idBase + "-snippet");
  if (has("tags") && hit.tags?.length) ids.push(idBase + "-tags");
  if (
    (has("description") &&
      hit.detail &&
      !(has("snippet") && hit.snippet?.field === "description")) ||
    (hit.fields ?? []).some((f) => shows(set, f.name, hit.type)) ||
    has("id") ||
    (has("changed") && hit.changed)
  )
    ids.push(idBase + "-facts");
  return ids.join(" ") || undefined;
}

/** rowStyle gives every row of a level the same height. */
export const rowStyle = (set: Set<string>) =>
  ({ "--hit-lines": rowLines(set) }) as CSSProperties;

let typesCache: Promise<SearchTypes | null> | null = null;
/** useSearchTypes loads the searchable types once, for labels and the
 * Custom checklist. */
export function useSearchTypes(enabled = true) {
  const [types, setTypes] = useState<SearchTypes | null>(null);
  useEffect(() => {
    if (!enabled) return;
    typesCache ??= searchGet<SearchTypes>("/search/types").catch(() => {
      typesCache = null;
      return null;
    });
    void typesCache.then(setTypes);
  }, [enabled]);
  return types;
}

/** DetailPicker is the level control with a Choose Items toggle that
 * opens the checklist, for the palette and the search page. It is folded
 * under Advanced, whose line names the level in effect. */
export function DetailPicker({
  types,
  compact = false,
}: {
  types: SearchTypes | null;
  compact?: boolean;
}) {
  const prefs = useSearchDetail();
  const [open, setOpen] = useState(false),
    [error, setError] = useState("");
  const panel = useId();
  const change = (p: SearchDetailPrefs) => {
    setError("");
    saveSearchDetail(p).catch((e) => setError(message(e)));
  };
  return (
    <details className="search-detail">
      <summary>
        Advanced
        <span className="muted"> Detail: {levelLabels[prefs.level]}</span>
      </summary>
      <div className="search-detail-bar">
        <DetailLevelControl value={prefs} onChange={change} compact={compact} />
        <button
          type="button"
          className="search-detail-toggle"
          aria-expanded={open}
          aria-controls={panel}
          onClick={() => setOpen(!open)}
        >
          Choose Items
        </button>
      </div>
      {error && (
        <p className="search-detail-error" role="alert">
          {error}
        </p>
      )}
      {open && (
        <div id={panel} className="search-detail-panel">
          <DetailItems
            value={prefs}
            groups={keyFieldGroups(types)}
            onChange={change}
          />
        </div>
      )}
    </details>
  );
}

const sample: Hit = {
  type: "container",
  id: "4f2c9a1e7b30",
  name: "shop-web",
  context: [
    { type: "server", id: "", name: "web-01" },
    { type: "stack", id: "", name: "shop" },
  ],
  detail: "Serves the shop front end",
  highlight: [[0, 4]],
  nav: {},
  source: "core",
  status: "running",
  tags: ["prod", "eu-west"],
  snippet: { field: "image", text: "nginx:1.27-alpine", matches: [[0, 5]] },
  fields: [{ name: "image", value: "nginx:1.27-alpine" }],
  changed: "2026-12-08T09:30:00Z",
};

/** SearchDetailSettings is the Search card in Your Account. */
export function SearchDetailSettings() {
  const prefs = useSearchDetail();
  const types = useSearchTypes();
  const [error, setError] = useState(""),
    [status, setStatus] = useState("");
  const change = async (p: SearchDetailPrefs) => {
    setError("");
    setStatus("");
    try {
      await saveSearchDetail(p);
      setStatus("Saved.");
    } catch (e) {
      setError(message(e));
    }
  };
  const set = shown(prefs);
  const withSample: SearchTypes | null = types && {
    ...types,
    types: types.types.some((t) => t.name === "container")
      ? types.types
      : [
          ...types.types,
          {
            name: "container",
            label: "Containers",
            icon: "container",
            source: "core",
            fields: [
              { name: "image", kind: "keyword", label: "Image", key: true },
            ],
          },
        ],
  };
  return (
    <section
      className="panel search-detail-settings"
      aria-labelledby="search-detail-title"
    >
      <h3 id="search-detail-title">Search</h3>
      <HelpTip doc="search" section="Levels of detail" className="muted">
        How much each search result shows. Saved to your account. The search box
        and the Search page have the same control.
      </HelpTip>
      <ErrorBox error={error} />
      <DetailLevelControl value={prefs} onChange={(p) => void change(p)} />
      <DetailItems
        value={prefs}
        groups={keyFieldGroups(types)}
        onChange={(p) => void change(p)}
      />
      <div className="search-detail-preview">
        <h4>Preview</h4>
        <div className="hit-row preview" style={rowStyle(set)}>
          <span className="hit-icon">
            <TypeIcon icon="container" size={18} />
          </span>
          <HitBody
            hit={sample}
            set={set}
            types={withSample}
            idBase="search-detail-sample"
          />
        </div>
      </div>
      <span className="muted" role="status">
        {status}
      </span>
    </section>
  );
}
