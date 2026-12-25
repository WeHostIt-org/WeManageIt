import { useEffect, useState, type FormEvent } from "react";
import { ArrowLeft, Map as MapIcon, Plus, Scissors } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import GraphView from "../../components/graph/GraphView";
import ImpactSummary from "../../components/ImpactSummary";
import {
  assetHash,
  assetPath,
  criticalityLabels,
  edgeLabels,
  mapHash,
  type AssetDetail,
  type Attributes,
  type Relationships,
  type TimelineEntry,
} from "./types";
import {
  CriticalityBadge,
  HealthBadge,
  kindLabel,
  lifecycles,
  stages,
  useGroups,
  useKinds,
  useProjects,
  when,
} from "./shared";
import { TabStrip, tabKeys } from "../../components/workspace";
import { serves, useEdition } from "../../lib/edition";
import WhatChanged from "../changes/WhatChanged";
import { AssetDocs } from "../docs/Live";

type Tab =
  | "overview"
  | "relationships"
  | "attributes"
  | "timeline"
  | "identifiers"
  | "impact";

// AssetPage shows one asset: what it is, how it relates, its attributes,
// what happened to it and what disrupting it would affect (§10.4).
export default function AssetPage({
  id,
  onBack,
}: {
  id: string;
  admin: boolean;
  onBack: () => void;
}) {
  const kinds = useKinds();
  const [asset, setAsset] = useState<AssetDetail | null>(null),
    [tab, setTab] = useState<Tab>("overview"),
    [error, setError] = useState("");
  async function load() {
    try {
      setAsset(await api<AssetDetail>(assetPath(id)));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  if (!asset)
    return (
      <>
        <button onClick={onBack}>
          <ArrowLeft size={15} /> Inventory
        </button>
        <ErrorBox error={error} />
      </>
    );
  const tabs: [Tab, string][] = [
    ["overview", "Overview"],
    ["relationships", "Relationships"],
    [
      "attributes",
      kinds?.kinds.find((k) => k.kind === asset.kind)?.hardware ||
      asset.kind === "hardware"
        ? "Hardware and attributes"
        : "Attributes",
    ],
    ["timeline", "Timeline"],
    ["identifiers", "Identifiers"],
    ["impact", "Impact"],
  ];
  return (
    <>
      <button onClick={onBack}>
        <ArrowLeft size={15} /> Inventory
      </button>
      <div className="section-title">
        <div>
          <h1>{asset.name}</h1>
          <p>
            {kindLabel(kinds, asset.kind)}
            {asset.location && <> · {asset.location}</>} ·{" "}
            <HealthBadge state={asset.health} atRisk={asset.atRisk} /> ·{" "}
            <CriticalityBadge
              own={asset.criticality}
              effective={asset.effectiveCriticality}
            />
            {asset.owner && <> · owned by {asset.owner.name}</>}
            {asset.project && <> · project {asset.project.name}</>}
            {asset.stage && <> · {asset.stage}</>}
          </p>
        </div>
        <a className="button" href={mapHash(asset.id)}>
          <MapIcon size={16} />
          Show on the map
        </a>
      </div>
      <ErrorBox error={error} />
      <TabStrip active={tab}>
        {" "}
        <div className="tab-list inv-tabs" role="tablist" aria-label="Asset">
          {tabs.map(([t, label]) => (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={tab === t}
              tabIndex={tab === t ? 0 : -1}
              onKeyDown={tabKeys}
              onClick={() => setTab(t)}
            >
              {label}
            </button>
          ))}
        </div>{" "}
      </TabStrip>
      {tab === "overview" && <Overview asset={asset} onChanged={load} />}
      {tab === "relationships" && <RelationshipsTab asset={asset} />}
      {tab === "attributes" && <AttributesTab asset={asset} onSaved={load} />}
      {tab === "timeline" && <Timeline asset={asset} />}
      {tab === "identifiers" && <Identifiers asset={asset} />}
      {tab === "impact" && <ImpactTab asset={asset} />}
    </>
  );
}

function Facts({ facts }: { facts: Record<string, unknown> }) {
  const entries = Object.entries(facts).filter(
    ([, v]) => v !== null && v !== "" && !(Array.isArray(v) && v.length === 0),
  );
  if (!entries.length) return <p className="muted">No facts collected.</p>;
  return (
    <dl className="inv-facts">
      {entries
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>
              {Array.isArray(v)
                ? v.join(", ")
                : typeof v === "object"
                  ? JSON.stringify(v)
                  : String(v)}
            </dd>
          </div>
        ))}
    </dl>
  );
}

function Overview({
  asset,
  onChanged,
}: {
  asset: AssetDetail;
  onChanged: () => void;
}) {
  const [splitting, setSplitting] = useState(false),
    [error, setError] = useState("");
  const edition = useEdition();
  async function split(facet: string) {
    if (
      !(await confirmAction({
        title: "Separate This Source From the Asset?",
        body: "They will not be merged again automatically.",
        confirmLabel: "Separate Source",
      }))
    )
      return;
    try {
      await api(assetPath(asset.id) + "/split", "POST", { facets: [facet] });
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <section className="panel">
        <h2>Health</h2>
        <HealthBadge state={asset.healthDetail.state} />
        {asset.healthDetail.reasons.length > 0 && (
          <ul>
            {asset.healthDetail.reasons.map((r, i) => (
              <li key={i}>
                {r.text} <span className="muted small">({r.signal})</span>
              </li>
            ))}
          </ul>
        )}
        {(asset.healthDetail.unprotected || asset.healthDetail.unwatched) && (
          <p className="inv-health warn">
            {asset.healthDetail.unprotected && "No working backup covers it. "}
            {asset.healthDetail.unwatched && "No monitor watches it."}
          </p>
        )}
        {asset.criticalityFrom && (
          <p className="small">
            Effective criticality comes from{" "}
            <a href={assetHash(asset.criticalityFrom.id)}>
              {asset.criticalityFrom.name}
            </a>
            .
          </p>
        )}
        {asset.incidents.length > 0 && (
          <p>
            Open incidents:{" "}
            {asset.incidents.map((i) => `${i.number} ${i.title}`).join("; ")}
          </p>
        )}
        {asset.findings && (
          <p className="small">
            Compliance: {asset.findings.critical} critical,{" "}
            {asset.findings.high} high, {asset.findings.medium} medium findings
          </p>
        )}
      </section>
      <WhatChanged objects={["asset:" + asset.id]} />
      {asset.description && <p>{asset.description}</p>}
      {serves(edition, "docs") && <AssetDocs assetId={asset.id} />}
      {asset.links.length > 0 && (
        <p>
          {asset.links.map((l) => (
            <a
              key={l.url}
              className="quick-link"
              href={l.url}
              target="_blank"
              rel="noopener noreferrer"
            >
              {l.title}
            </a>
          ))}
        </p>
      )}
      {asset.facets.map((f) => (
        <section className="panel" key={f.id}>
          <h2>
            {asset.facets.length > 1 ? f.name : "Facts"}{" "}
            <span className="muted small">{f.source}</span>
            {asset.facets.length > 1 && f.id !== asset.id && (
              <button onClick={() => split(f.id)} disabled={splitting}>
                <Scissors size={14} /> Split Off
              </button>
            )}
          </h2>
          <Facts facts={f.facts} />
        </section>
      ))}
      <p className="muted small">
        Key {asset.key} · first seen {when(asset.firstSeen)} · last seen{" "}
        {when(asset.lastSeen)}
        {asset.workspace && <> · workspace {asset.workspace.name}</>}
      </p>
      {splitting && <span onClick={() => setSplitting(false)} />}
    </>
  );
}

function RelationshipsTab({ asset }: { asset: AssetDetail }) {
  const kinds = useKinds();
  const [rels, setRels] = useState<Relationships | null>(null),
    [suggested, setSuggested] = useState<Relationships | null>(null),
    [depth, setDepth] = useState(1),
    [table, setTable] = useState(false),
    [adding, setAdding] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setRels(
        await api<Relationships>(
          assetPath(asset.id) + "/relationships?depth=" + depth,
        ),
      );
      setSuggested(
        await api<Relationships>(
          assetPath(asset.id) + "/relationships?state=suggested",
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [asset.id, depth]);
  const name = (id: string) =>
    rels?.nodes.find((n) => n.id === id)?.name ??
    suggested?.nodes.find((n) => n.id === id)?.name ??
    id;
  async function decide(edge: string, decision: "confirm" | "reject") {
    try {
      await api(`/inventory/edges/${edge}/decision`, "POST", { decision });
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(edge: string) {
    if (
      !(await confirmAction({
        title: "Remove This Relationship?",
        confirmLabel: "Remove Relationship",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/inventory/edges/${edge}`, "DELETE");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar">
        <select
          aria-label="Depth"
          value={depth}
          onChange={(e) => setDepth(Number(e.target.value))}
        >
          {[1, 2, 3, 4].map((d) => (
            <option key={d} value={d}>
              Depth {d}
            </option>
          ))}
        </select>
        <label className="check">
          <input
            type="checkbox"
            checked={table}
            onChange={(e) => setTable(e.target.checked)}
          />{" "}
          Table
        </label>
        {asset.canEdit && (
          <button onClick={() => setAdding(true)}>
            <Plus size={15} /> Add Relationship
          </button>
        )}
      </div>
      {rels && !table && rels.nodes.length > 1 && (
        <GraphView
          label={"Relationships of " + asset.name}
          height={420}
          selected={asset.id}
          onSelect={(id) => id !== asset.id && (location.hash = assetHash(id))}
          nodes={rels.nodes.map((n) => ({
            id: n.id,
            label: n.name,
            kind: kindLabel(kinds, n.kind),
            health: n.health,
          }))}
          edges={rels.edges.map((e) => ({
            id: e.id,
            from: e.from,
            to: e.to,
            label: e.label || edgeLabels[e.type],
            dashed: e.type === "depends-on",
          }))}
        />
      )}
      {rels && rels.edges.length === 0 && (
        <Empty
          title="No Relationships"
          action={
            asset.canEdit ? (
              <button type="button" onClick={() => setAdding(true)}>
                Add Relationship
              </button>
            ) : undefined
          }
        >
          Discovered and manual relationships appear here.
        </Empty>
      )}
      {rels && (table || rels.edges.length > 0) && (
        <TableWrap>
          <table aria-label="Relationships">
            <thead>
              <tr>
                <th>FROM</th>
                <th>RELATIONSHIP</th>
                <th>TO</th>
                <th>ORIGIN</th>
                <th>EVIDENCE</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {rels.edges.map((e) => (
                <tr key={e.id}>
                  <td>
                    <a href={assetHash(e.from)}>{name(e.from)}</a>
                  </td>
                  <td>
                    {e.label || edgeLabels[e.type]}
                    {e.via && <span className="muted small"> via {e.via}</span>}
                  </td>
                  <td>
                    <a href={assetHash(e.to)}>{name(e.to)}</a>
                  </td>
                  <td>
                    {e.origin}
                    {e.createdBy && (
                      <span className="muted small"> by {e.createdBy}</span>
                    )}
                  </td>
                  <td className="small mono">
                    {e.reason ||
                      Object.entries(e.evidence)
                        .map(([k, v]) => k + "=" + String(v))
                        .join(" ")}
                  </td>
                  <td>
                    {asset.canEdit &&
                      (e.origin === "manual" || e.origin === "import") && (
                        <button
                          className="text-button"
                          onClick={() => remove(e.id)}
                        >
                          Remove
                        </button>
                      )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {suggested && suggested.edges.length > 0 && (
        <section className="panel">
          <h2>Suggested</h2>
          <ul>
            {suggested.edges.map((e) => (
              <li key={e.id}>
                {name(e.from)} {edgeLabels[e.type]} {name(e.to)}{" "}
                <span className="muted small">
                  (
                  {Object.entries(e.evidence)
                    .map(([k, v]) => k + "=" + String(v))
                    .join(" ")}
                  )
                </span>{" "}
                {asset.canEdit && (
                  <>
                    <button onClick={() => decide(e.id, "confirm")}>
                      Confirm
                    </button>
                    <button onClick={() => decide(e.id, "reject")}>
                      Reject
                    </button>
                  </>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
      {adding && (
        <AddRelationship
          asset={asset}
          onClose={() => setAdding(false)}
          onDone={load}
        />
      )}
    </>
  );
}

function AddRelationship({
  asset,
  onClose,
  onDone,
}: {
  asset: AssetDetail;
  onClose: () => void;
  onDone: () => void;
}) {
  const [type, setType] = useState("depends-on"),
    [target, setTarget] = useState(""),
    [query, setQuery] = useState(""),
    [options, setOptions] = useState<
      { id: string; name: string; kind: string }[]
    >([]),
    [reason, setReason] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    const t = setTimeout(() => {
      if (query.length < 2) return;
      api<{ items: { id: string; name: string; kind: string }[] }>(
        "/inventory/assets?limit=20&q=" + encodeURIComponent(query),
      )
        .then((p) => setOptions(p.items.filter((i) => i.id !== asset.id)))
        .catch(() => setOptions([]));
    }, 250);
    return () => clearTimeout(t);
  }, [query]);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/inventory/edges", "POST", {
        from: asset.id,
        to: target,
        type,
        reason,
      });
      onDone();
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={"Add a relationship from " + asset.name} onClose={onClose}>
      <form onSubmit={save} className="details-form">
        <ErrorBox error={error} />
        <Field label="Relationship">
          <select value={type} onChange={(e) => setType(e.target.value)}>
            {Object.entries(edgeLabels).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Find the related asset">
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Name, key, address…"
          />
        </Field>
        <Field label="Related asset">
          <select
            required
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          >
            <option value="">Choose…</option>
            {options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name} ({o.kind})
              </option>
            ))}
          </select>
        </Field>
        <Field
          helpDoc="inventory"
          label="Reason"
          hint="Recorded with the relationship and in the audit trail."
        >
          <input
            required
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Add</button>
        </div>
      </form>
    </Modal>
  );
}

function AttributesTab({
  asset,
  onSaved,
}: {
  asset: AssetDetail;
  onSaved: () => void;
}) {
  const groups = useGroups();
  const projects = useProjects();
  const [a, setA] = useState<Attributes>(asset.attributes),
    [tags, setTags] = useState(asset.attributes.tags.join(", ")),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  useEffect(() => {
    setA(asset.attributes);
    setTags(asset.attributes.tags.join(", "));
  }, [asset.attributes.version]);
  const set = (k: keyof Attributes, v: unknown) => setA({ ...a, [k]: v });
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(assetPath(asset.id) + "/attributes", "PUT", {
        ...a,
        tags: tags
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean),
      });
      setSaved(true);
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  const text = (
    k: keyof Attributes,
    label: string,
    type = "text",
    hint?: string,
  ) => (
    <Field helpDoc="inventory" label={label} hint={hint}>
      <input
        type={type}
        disabled={!asset.canEdit}
        value={(a[k] as string | number | null) ?? ""}
        onChange={(e) =>
          set(k, type === "number" ? Number(e.target.value) : e.target.value)
        }
      />
    </Field>
  );
  const discovered = (k: "manufacturer" | "model" | "serial") =>
    a.discovered[k] && a.overrides.includes(k)
      ? `Discovered: ${a.discovered[k]}`
      : a.discovered[k]
        ? "From discovery"
        : undefined;
  return (
    <form onSubmit={save} className="details-form inv-attrs">
      <ErrorBox error={error} />
      {saved && (
        <p role="status" className="muted">
          Saved.
        </p>
      )}
      <fieldset>
        <legend>Ownership</legend>
        <Field label="Owner group">
          <select
            disabled={!asset.canEdit}
            value={a.ownerGroup}
            onChange={(e) => set("ownerGroup", e.target.value)}
          >
            <option value="">
              None
              {asset.owner && !a.ownerGroup
                ? ` (inherits ${asset.owner.name})`
                : ""}
            </option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Project">
          <select
            disabled={!asset.canEdit}
            value={a.projectId}
            onChange={(e) => set("projectId", e.target.value)}
          >
            <option value="">
              None
              {asset.project && !a.projectId
                ? ` (inherits ${asset.project.name})`
                : ""}
            </option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Criticality">
          <select
            disabled={!asset.canEdit}
            value={a.criticality}
            onChange={(e) => set("criticality", Number(e.target.value))}
          >
            <option value={0}>None</option>
            {[1, 2, 3, 4].map((c) => (
              <option key={c} value={c}>
                {c} · {criticalityLabels[c]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Stage">
          <select
            disabled={!asset.canEdit}
            value={a.stage}
            onChange={(e) => set("stage", e.target.value)}
          >
            <option value="">None</option>
            {stages.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </Field>
      </fieldset>
      <fieldset>
        <legend>Hardware and lifecycle</legend>
        <Field label="Lifecycle">
          <select
            disabled={!asset.canEdit}
            value={a.lifecycle}
            onChange={(e) => set("lifecycle", e.target.value)}
          >
            <option value="">Not set</option>
            {lifecycles.map((l) => (
              <option key={l}>{l}</option>
            ))}
          </select>
        </Field>
        {text(
          "manufacturer",
          "Manufacturer",
          "text",
          discovered("manufacturer"),
        )}
        {text("model", "Model", "text", discovered("model"))}
        {text("serial", "Serial", "text", discovered("serial"))}
        {text("assetTag", "Asset tag")}
        {text("supplier", "Supplier")}
        {text("orderRef", "Order reference")}
        {text("costCentre", "Cost centre")}
        {text("purchaseDate", "Purchase date", "date")}
        {text("warrantyEnd", "Warranty end", "date")}
        {text("supportEnd", "Support end", "date")}
        {text("endOfLife", "End of life", "date")}
        {text("currency", "Currency", "text", "Three letters, such as EUR")}
        <Field label="Cost">
          <input
            type="number"
            min={0}
            step="0.01"
            disabled={!asset.canEdit}
            value={a.cost ?? ""}
            onChange={(e) =>
              set("cost", e.target.value === "" ? null : Number(e.target.value))
            }
          />
        </Field>
        {text("site", "Site")}
        {text("location", "Location")}
        {text("rack", "Rack")}
        {text("rackUnit", "Rack unit", "number")}
      </fieldset>
      <fieldset>
        <legend>Organization</legend>
        <Field label="Tags" hint="Comma separated, up to 20.">
          <input
            disabled={!asset.canEdit}
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <textarea
            rows={3}
            maxLength={500}
            disabled={!asset.canEdit}
            value={a.description}
            onChange={(e) => set("description", e.target.value)}
          />
        </Field>
        <Field label="Notes">
          <textarea
            rows={4}
            maxLength={4000}
            disabled={!asset.canEdit}
            value={a.notes}
            onChange={(e) => set("notes", e.target.value)}
          />
        </Field>
      </fieldset>
      {asset.canEdit ? (
        <div className="form-actions">
          <button className="primary">Save</button>
        </div>
      ) : (
        <p className="muted small">
          You may read these attributes but not change them.
        </p>
      )}
      {a.updatedBy && (
        <p className="muted small">
          Last changed by {a.updatedBy} {when(a.updatedAt)}
        </p>
      )}
    </form>
  );
}

function Timeline({ asset }: { asset: AssetDetail }) {
  const [entries, setEntries] = useState<TimelineEntry[] | null>(null),
    [note, setNote] = useState(""),
    [kind, setKind] = useState("note"),
    [error, setError] = useState("");
  async function load() {
    try {
      setEntries(await api<TimelineEntry[]>(assetPath(asset.id) + "/timeline"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [asset.id]);
  async function add(e: FormEvent) {
    e.preventDefault();
    try {
      await api(assetPath(asset.id) + "/notes", "POST", { kind, text: note });
      setNote("");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {asset.canEdit && (
        <form onSubmit={add} className="toolbar">
          <select
            aria-label="Entry kind"
            value={kind}
            onChange={(e) => setKind(e.target.value)}
          >
            <option value="note">Note</option>
            <option value="maintenance">Maintenance</option>
          </select>
          <input
            aria-label="Note"
            placeholder="Add a note or maintenance record…"
            value={note}
            onChange={(e) => setNote(e.target.value)}
            maxLength={4000}
          />
          <button disabled={!note.trim()}>Add</button>
        </form>
      )}
      {entries && entries.length === 0 && (
        <Empty title="Nothing Yet">
          No changes, alerts or notes in the last 30 days.
        </Empty>
      )}
      <ol className="inv-timeline">
        {entries?.map((t, i) => {
          const diff = (t.detail as { diff?: Record<string, unknown> }).diff;
          return (
            <li key={i} className={"lvl-" + t.level}>
              <time>{when(t.at)}</time>{" "}
              <strong>
                {t.kind === "change" ? t.title.replace(/-/g, " ") : t.title}
              </strong>{" "}
              {t.kind === "change" && diff && (
                <span className="small muted">
                  {Object.entries(diff)
                    .map(([k, v]) =>
                      Array.isArray(v)
                        ? `${k}: ${String(v[0] ?? "—")} → ${String(v[1] ?? "—")}`
                        : `${k}: ${String(v)}`,
                    )
                    .join("; ")}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </>
  );
}

function Identifiers({ asset }: { asset: AssetDetail }) {
  if (!asset.identifiers.length)
    return <Empty title="No Identifiers">No identifiers recorded yet.</Empty>;
  return (
    <TableWrap>
      <table aria-label="Identifiers">
        <thead>
          <tr>
            <th>SCHEME</th>
            <th>VALUE</th>
            <th>STRENGTH</th>
            <th>TRUSTED</th>
          </tr>
        </thead>
        <tbody>
          {asset.identifiers.map((i) => (
            <tr key={i.scheme + i.value}>
              <td>{i.scheme}</td>
              <td className="mono">{i.value}</td>
              <td>{["", "weak", "medium", "strong"][i.strength]}</td>
              <td>
                {i.trusted
                  ? "yes"
                  : "no (not approved or revoked: never merges)"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function ImpactTab({ asset }: { asset: AssetDetail }) {
  const [op, setOp] = useState("reboot");
  return (
    <>
      <div className="toolbar">
        <label>
          If this asset were to{" "}
          <select value={op} onChange={(e) => setOp(e.target.value)}>
            <option value="stop">stop</option>
            <option value="reboot">reboot</option>
            <option value="restart">restart</option>
            <option value="upgrade">be upgraded</option>
            <option value="delete">be deleted</option>
            <option value="down">go down</option>
          </select>
        </label>
      </div>
      <ImpactSummary targets={[asset.id]} operation={op} />
    </>
  );
}
