import { useEffect, useMemo, useState, type FormEvent } from "react";
import {
  Download,
  Map as MapIcon,
  Plus,
  Search,
  Upload,
  CheckSquare,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Pager, SortHeader } from "../resources/Resources";
import { CellStack, StackedSortHeader } from "../../components/StackedCell";
import { joinShown } from "../../lib/stackedCells";
import {
  assetHash,
  criticalityLabels,
  mapHash,
  type InventoryPage,
  type Match,
  type Project,
  type Settings,
  type SourceStatus,
} from "./types";
import {
  CriticalityBadge,
  HealthBadge,
  download,
  kindLabel,
  lifecycles,
  stages,
  useGroups,
  useKinds,
  useProjects,
  when,
} from "./shared";
import AssetPage from "./Asset";
import { TabStrip, tabKeys } from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

type Sort = {
  field: "name" | "kind" | "criticality" | "health" | "location";
  desc: boolean;
};
const limit = 50;

// assetFromHash reads #inventory/asset/<id>.
export function assetFromHash() {
  const m = location.hash.match(/^#inventory\/asset\/([^?]+)/);
  if (!m) return "";
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return "";
  }
}

// Inventory replaces Resources (decision 6): every asset WeManageIt knows,
// with health, owner, project and criticality, and the asset page.
export default function Inventory({ admin }: { admin: boolean }) {
  const [asset, setAsset] = useState(assetFromHash());
  useEffect(() => {
    const follow = () => setAsset(assetFromHash());
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  if (asset)
    return (
      <AssetPage
        id={asset}
        admin={admin}
        onBack={() => (location.hash = "#Inventory")}
      />
    );
  return <InventoryHome admin={admin} />;
}

type Tab = "assets" | "projects" | "matches" | "settings";

function InventoryHome({ admin }: { admin: boolean }) {
  const initial = new URLSearchParams(location.hash.split("?")[1] ?? "");
  const [tab, setTab] = useState<Tab>((initial.get("tab") as Tab) || "assets");
  const tabs: [Tab, string][] = [
    ["assets", "Assets"],
    ["projects", "Projects"],
    ["matches", "Matches"],
    ...(admin
      ? ([["settings", "Sources and Settings"]] as [Tab, string][])
      : []),
  ];
  return (
    <>
      <SectionTitle
        helpDoc="inventory"
        eyebrow="INFRASTRUCTURE"
        title="Inventory"
        description="The inventory is one list of everything WeManageIt knows, from Servers to domains: how it relates, who owns it and how critical it is."
        action={
          <a className="button" href={mapHash()}>
            <MapIcon size={16} />
            Service Map
          </a>
        }
      />
      <TabStrip active={tab}>
        {" "}
        <div
          className="tab-list inv-tabs"
          role="tablist"
          aria-label="Inventory"
        >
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
      {tab === "assets" && <AssetList admin={admin} initial={initial} />}
      {tab === "projects" && <Projects />}
      {tab === "matches" && <Matches />}
      {tab === "settings" && admin && <SettingsTab />}
    </>
  );
}

function AssetList({
  admin,
  initial,
}: {
  admin: boolean;
  initial: URLSearchParams;
}) {
  const kinds = useKinds();
  const groups = useGroups();
  const projects = useProjects();
  const [page, setPage] = useState<InventoryPage | null>(null),
    [query, setQuery] = useState(initial.get("q") ?? ""),
    [kind, setKind] = useState<string[]>(initial.getAll("kind")),
    [health, setHealth] = useState(""),
    [owner, setOwner] = useState(""),
    [project, setProject] = useState(""),
    [stage, setStage] = useState(""),
    [critical, setCritical] = useState(""),
    [groupBy, setGroupBy] = useState(""),
    [state, setState] = useState("present"),
    [sort, setSort] = useState<Sort>({ field: "name", desc: false }),
    [offset, setOffset] = useState(0),
    [selected, setSelected] = useState<string[]>([]),
    [bulk, setBulk] = useState(false),
    [creating, setCreating] = useState(false),
    [importing, setImporting] = useState(false),
    [error, setError] = useState("");
  const params = useMemo(() => {
    const p = new URLSearchParams({
      q: query.trim(),
      health,
      owner,
      project,
      stage,
      effectiveCriticality: critical,
      groupBy,
      state,
      sort: sort.field,
      order: sort.desc ? "desc" : "asc",
    });
    kind.forEach((k) => p.append("kind", k));
    for (const [k, v] of [...p.entries()]) if (!v) p.delete(k);
    return p;
  }, [
    query,
    kind,
    health,
    owner,
    project,
    stage,
    critical,
    groupBy,
    state,
    sort,
  ]);
  async function load() {
    try {
      const p = new URLSearchParams(params);
      p.set("limit", String(limit));
      p.set("offset", String(offset));
      setPage(await api<InventoryPage>("/inventory/assets?" + p));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    const timer = setTimeout(load, query ? 250 : 0);
    return () => clearTimeout(timer);
  }, [params, offset]);
  const filter = (f: () => void) => {
    f();
    setOffset(0);
    setSelected([]);
  };
  const kindOptions = page
    ? Object.keys(page.kinds).sort((a, b) =>
        kindLabel(kinds, a).localeCompare(kindLabel(kinds, b)),
      )
    : [];
  const a = page?.attention;
  const filtered = !!(
    query ||
    kind.length ||
    health ||
    owner ||
    project ||
    stage ||
    critical ||
    state !== "present"
  );
  return (
    <>
      {a && (
        <ul className="inv-attention" aria-label="Needs attention">
          {[
            [
              a.noOwner,
              "critical assets without an owner",
              () =>
                filter(() => {
                  setOwner("none");
                  setCritical("1");
                }),
            ],
            [a.unprotected, "critical assets without working backups", null],
            [a.unwatched, "critical assets without monitors", null],
            [
              a.warrantyEnding,
              "warranties ending within 90 days",
              () => (location.hash = "#Hardware"),
            ],
            [a.suggestedEdges, "suggested relationships to review", null],
            [
              a.matches + a.conflicts,
              a.conflicts
                ? `identity matches (${a.conflicts} conflicts)`
                : "identity matches to review",
              null,
            ],
            [a.staleEdges, "manual relationships to removed assets", null],
          ]
            .filter(([n]) => (n as number) > 0)
            .map(([n, label, act]) => (
              <li key={label as string}>
                {act ? (
                  <button className="text-button" onClick={act as () => void}>
                    <strong>{n as number}</strong> {label as string}
                  </button>
                ) : (
                  <span>
                    <strong>{n as number}</strong> {label as string}
                  </span>
                )}
              </li>
            ))}
        </ul>
      )}
      <div className="toolbar inv-toolbar">
        <div className="search">
          <Search size={17} />
          <input
            aria-label="Filter assets"
            placeholder="Name, key, serial, MAC, address, tag…"
            value={query}
            onChange={(e) => filter(() => setQuery(e.target.value))}
          />
        </div>
        <select
          aria-label="Kind"
          value={kind[0] ?? ""}
          onChange={(e) =>
            filter(() => setKind(e.target.value ? [e.target.value] : []))
          }
        >
          <option value="">All kinds</option>
          {kindOptions.map((k) => (
            <option key={k} value={k}>
              {kindLabel(kinds, k)} ({page?.kinds[k] ?? 0})
            </option>
          ))}
        </select>
        <select
          aria-label="Health"
          value={health}
          onChange={(e) => filter(() => setHealth(e.target.value))}
        >
          <option value="">Any health</option>
          <option value="down">Down</option>
          <option value="degraded">Degraded</option>
          <option value="maintenance">Maintenance</option>
          <option value="ok">OK</option>
          <option value="unknown">Unknown</option>
        </select>
        <select
          aria-label="Owner"
          value={owner}
          onChange={(e) => filter(() => setOwner(e.target.value))}
        >
          <option value="">Any owner</option>
          <option value="none">No owner</option>
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
        <select
          aria-label="Project"
          value={project}
          onChange={(e) => filter(() => setProject(e.target.value))}
        >
          <option value="">Any project</option>
          <option value="none">No project</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <select
          aria-label="Stage"
          value={stage}
          onChange={(e) => filter(() => setStage(e.target.value))}
        >
          <option value="">Any stage</option>
          {stages.map((s) => (
            <option key={s} value={s}>
              {s}
            </option>
          ))}
        </select>
        <select
          aria-label="Criticality"
          value={critical}
          onChange={(e) => filter(() => setCritical(e.target.value))}
        >
          <option value="">Any criticality</option>
          {[1, 2, 3, 4].map((c) => (
            <option key={c} value={c}>
              {c} · {criticalityLabels[c]} or higher
            </option>
          ))}
        </select>
        <select
          aria-label="Group by"
          value={groupBy}
          onChange={(e) => filter(() => setGroupBy(e.target.value))}
        >
          <option value="">No grouping</option>
          <option value="kind">Group by kind</option>
          <option value="project">Group by project</option>
          <option value="owner">Group by owner</option>
          <option value="stage">Group by stage</option>
          <option value="server">Group by Server</option>
          <option value="workspace">Group by workspace</option>
          <option value="site">Group by site</option>
        </select>
        <select
          aria-label="State"
          value={state}
          onChange={(e) => filter(() => setState(e.target.value))}
        >
          <option value="present">Present</option>
          <option value="removed">Removed</option>
          <option value="any">Any state</option>
        </select>
      </div>
      <div className="inv-actions">
        {selected.length > 0 && (
          <button onClick={() => setBulk(true)}>
            <CheckSquare size={16} />
            Change {selected.length} Selected
          </button>
        )}
        <button
          onClick={() =>
            download(
              "/inventory/export?format=csv&" + params,
              "inventory.csv",
            ).catch((e) => setError(message(e)))
          }
        >
          <Download size={16} />
          Export CSV
        </button>
        <button
          onClick={() =>
            download(
              "/inventory/export?format=json&" + params,
              "inventory.json",
            ).catch((e) => setError(message(e)))
          }
        >
          <Download size={16} />
          Export JSON
        </button>
        <button onClick={() => setImporting(true)}>
          <Upload size={16} />
          Import CSV
        </button>
        <button className="primary" onClick={() => setCreating(true)}>
          <Plus size={16} />
          New Asset
        </button>
      </div>
      <ErrorBox error={error} />
      {page && groupBy && page.groups.length > 0 && (
        <ul className="inv-groups" aria-label="Groups">
          {page.groups.map((g) => (
            <li key={g.key + g.label}>
              <strong>{g.label}</strong> {g.count}
              {g.health.down ? (
                <span className="inv-health bad"> · {g.health.down} down</span>
              ) : null}
              {g.health.degraded ? (
                <span className="inv-health warn">
                  {" "}
                  · {g.health.degraded} degraded
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      {page && page.total === 0 ? (
        <Empty
          title="Nothing Matches"
          action={
            filtered ? (
              <button
                type="button"
                onClick={() =>
                  filter(() => {
                    setQuery("");
                    setKind([]);
                    setHealth("");
                    setOwner("");
                    setProject("");
                    setStage("");
                    setCritical("");
                    setState("present");
                  })
                }
              >
                Clear Filters
              </button>
            ) : (
              <button type="button" onClick={() => setCreating(true)}>
                New Asset
              </button>
            )
          }
        >
          {filtered ? "Try other filters." : "No assets collected yet."}
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Inventory">
            <thead>
              <tr>
                <th>
                  <input
                    type="checkbox"
                    aria-label="Select all on this page"
                    checked={
                      !!page?.items.length &&
                      page.items.every((i) => selected.includes(i.id))
                    }
                    onChange={(e) =>
                      setSelected(
                        e.target.checked
                          ? (page?.items ?? []).map((i) => i.id)
                          : [],
                      )
                    }
                  />
                </th>
                <StackedSortHeader
                  fields={[
                    { field: "name", label: "NAME" },
                    { field: "kind", label: "KIND" },
                  ]}
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <StackedSortHeader
                  fields={[
                    { field: "health", label: "HEALTH" },
                    { field: "criticality", label: "CRITICALITY" },
                  ]}
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <SortHeader
                  label="WHERE"
                  field="location"
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <th>OWNER</th>
                <th>TAGS</th>
              </tr>
            </thead>
            <tbody>
              {page?.items.map((s) => (
                <tr key={s.id} className={s.state !== "present" ? "muted" : ""}>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={"Select " + s.name}
                      checked={selected.includes(s.id)}
                      onChange={(e) =>
                        setSelected(
                          e.target.checked
                            ? [...selected, s.id]
                            : selected.filter((x) => x !== s.id),
                        )
                      }
                    />
                  </td>
                  <td>
                    <CellStack
                      primary={
                        <a className="link-cell" href={assetHash(s.id)}>
                          <strong>{s.name}</strong>
                        </a>
                      }
                      lines={[
                        {
                          label: "Kind",
                          value: joinShown([
                            kindLabel(kinds, s.kind),
                            s.facets > 1 && `${s.facets} sources`,
                            s.state === "removed" && "removed",
                          ]),
                        },
                      ]}
                    />
                  </td>
                  <td>
                    <span className="cell-stack">
                      <HealthBadge state={s.health} atRisk={s.atRisk} />
                      <span>
                        <span className="sr-only">Criticality: </span>
                        <CriticalityBadge
                          own={s.criticality}
                          effective={s.effectiveCriticality}
                        />
                      </span>
                    </span>
                  </td>
                  <td>{s.location || "—"}</td>
                  <td>
                    <CellStack
                      primary={s.owner?.name || "—"}
                      lines={[
                        { label: "Project", value: s.project?.name },
                        { label: "Stage", value: s.stage },
                      ]}
                    />
                  </td>
                  <td>
                    {s.tags.slice(0, 4).map((t) => (
                      <span className="tag" key={t}>
                        {t}
                      </span>
                    ))}
                    {s.tags.length > 4 && (
                      <span className="muted"> +{s.tags.length - 4}</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {page && (
        <Pager
          offset={offset}
          limit={limit}
          total={page.total}
          label="Inventory"
          onChange={setOffset}
        />
      )}
      {bulk && (
        <BulkEdit
          ids={selected}
          onClose={() => setBulk(false)}
          onDone={() => {
            setSelected([]);
            void load();
          }}
        />
      )}
      {creating && <NewAsset onClose={() => setCreating(false)} />}
      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onDone={() => void load()}
        />
      )}
      {!admin && null}
    </>
  );
}

function BulkEdit({
  ids,
  onClose,
  onDone,
}: {
  ids: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const groups = useGroups();
  const projects = useProjects();
  const [owner, setOwner] = useState("-"),
    [project, setProject] = useState("-"),
    [criticality, setCriticality] = useState("-"),
    [stage, setStage] = useState("-"),
    [addTags, setAddTags] = useState(""),
    [removeTags, setRemoveTags] = useState(""),
    [result, setResult] = useState<{
      changed: number;
      refused: Record<string, string>;
    } | null>(null),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    const split = (s: string) =>
      s
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean);
    try {
      const r = await api<{ changed: number; refused: Record<string, string> }>(
        "/inventory/bulk",
        "PUT",
        {
          ids,
          ...(owner !== "-" ? { ownerGroup: owner } : {}),
          ...(project !== "-" ? { projectId: project } : {}),
          ...(criticality !== "-" ? { criticality: Number(criticality) } : {}),
          ...(stage !== "-" ? { stage } : {}),
          addTags: split(addTags),
          removeTags: split(removeTags),
        },
      );
      setResult(r);
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Change ${ids.length} Assets`} onClose={onClose}>
      <form onSubmit={save} className="details-form">
        <ErrorBox error={error} />
        {result ? (
          <>
            <p>
              Changed {result.changed}.{" "}
              {Object.keys(result.refused).length > 0 &&
                `${Object.keys(result.refused).length} left unchanged: ${[...new Set(Object.values(result.refused))].join(", ")}.`}
            </p>
            <div className="form-actions">
              <button type="button" className="primary" onClick={onClose}>
                Done
              </button>
            </div>
          </>
        ) : (
          <>
            <Field label="Owner">
              <select value={owner} onChange={(e) => setOwner(e.target.value)}>
                <option value="-">Keep</option>
                <option value="">No owner</option>
                {groups.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Project">
              <select
                value={project}
                onChange={(e) => setProject(e.target.value)}
              >
                <option value="-">Keep</option>
                <option value="">No project</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Criticality">
              <select
                value={criticality}
                onChange={(e) => setCriticality(e.target.value)}
              >
                <option value="-">Keep</option>
                <option value="0">None</option>
                {[1, 2, 3, 4].map((c) => (
                  <option key={c} value={c}>
                    {c} · {criticalityLabels[c]}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Stage">
              <select value={stage} onChange={(e) => setStage(e.target.value)}>
                <option value="-">Keep</option>
                <option value="">None</option>
                {stages.map((s) => (
                  <option key={s}>{s}</option>
                ))}
              </select>
            </Field>
            <Field label="Add tags" hint="Comma separated.">
              <input
                value={addTags}
                onChange={(e) => setAddTags(e.target.value)}
              />
            </Field>
            <Field label="Remove tags" hint="Comma separated.">
              <input
                value={removeTags}
                onChange={(e) => setRemoveTags(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={onClose}>
                Cancel
              </button>
              <button className="primary">Apply</button>
            </div>
          </>
        )}
      </form>
    </Modal>
  );
}

function NewAsset({ onClose }: { onClose: () => void }) {
  const groups = useGroups();
  const [kind, setKind] = useState("service"),
    [name, setName] = useState(""),
    [owner, setOwner] = useState(""),
    [criticality, setCriticality] = useState("0"),
    [lifecycle, setLifecycle] = useState(""),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const a = await api<{ id: string }>("/inventory/assets", "POST", {
        kind,
        name,
        attributes: {
          ownerGroup: owner,
          criticality: Number(criticality),
          lifecycle,
          tags: [],
          links: [],
        },
      });
      location.hash = assetHash(a.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="New Asset" onClose={onClose}>
      <form onSubmit={save} className="details-form">
        <ErrorBox error={error} />
        <Field
          helpDoc="inventory"
          label="Kind"
          hint="Hardware is equipment WeManageIt does not discover; external means SaaS and third parties."
        >
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="service">Service</option>
            <option value="hardware">Hardware</option>
            <option value="external">External service</option>
          </select>
        </Field>
        <Field label="Name">
          <input
            required
            maxLength={120}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Owner">
          <select value={owner} onChange={(e) => setOwner(e.target.value)}>
            <option value="">No owner</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Criticality">
          <select
            value={criticality}
            onChange={(e) => setCriticality(e.target.value)}
          >
            <option value="0">None</option>
            {[1, 2, 3, 4].map((c) => (
              <option key={c} value={c}>
                {c} · {criticalityLabels[c]}
              </option>
            ))}
          </select>
        </Field>
        {kind === "hardware" && (
          <Field label="Lifecycle">
            <select
              value={lifecycle}
              onChange={(e) => setLifecycle(e.target.value)}
            >
              <option value="">Not set</option>
              {lifecycles.map((l) => (
                <option key={l}>{l}</option>
              ))}
            </select>
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Create</button>
        </div>
      </form>
    </Modal>
  );
}

export function ImportDialog({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: () => void;
}) {
  const [csv, setCsv] = useState(""),
    [result, setResult] = useState<{
      created: number;
      updated: number;
      errors: { row: number; message: string }[];
      dryRun: boolean;
    } | null>(null),
    [error, setError] = useState("");
  async function run(dryRun: boolean) {
    try {
      const r = await api<typeof result>("/inventory/import", "POST", {
        csv,
        dryRun,
      });
      setResult(r);
      setError("");
      if (!dryRun) onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Import Assets From CSV" onClose={onClose} wide>
      <div className="details-form">
        <ErrorBox error={error} />
        <p className="muted small">
          A header row names the columns: name (required), kind (hardware,
          service or external), manufacturer, model, serial, assetTag, supplier,
          orderRef, costCentre, purchaseDate, cost, currency, warrantyEnd,
          supportEnd, endOfLife, site, location, rack, rackUnit, lifecycle,
          stage, criticality, notes, tags (separated by ;) and description. Rows
          with an existing asset tag or serial update that asset.
        </p>
        <Field label="CSV">
          <textarea
            rows={10}
            value={csv}
            onChange={(e) => setCsv(e.target.value)}
            spellCheck={false}
          />
        </Field>
        <input
          type="file"
          accept=".csv,text/csv"
          aria-label="Choose a CSV file"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (f) setCsv(await f.text());
          }}
        />
        {result && (
          <div role="status">
            <p>
              {result.dryRun ? "Would create" : "Created"} {result.created},{" "}
              {result.dryRun ? "would update" : "updated"} {result.updated}.
            </p>
            {result.errors.length > 0 && (
              <ul>
                {result.errors.map((x) => (
                  <li key={x.row}>
                    Row {x.row}: {x.message}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button type="button" onClick={() => run(true)} disabled={!csv}>
            Check
          </button>
          <button
            type="button"
            className="primary"
            onClick={() => run(false)}
            disabled={!csv}
          >
            Import
          </button>
        </div>
      </div>
    </Modal>
  );
}

function Projects() {
  const [reload, setReload] = useState(0);
  const projects = useProjects(reload);
  const groups = useGroups();
  const [editing, setEditing] = useState<Partial<Project> | null>(null),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!editing) return;
    try {
      const body = {
        name: editing.name ?? "",
        description: editing.description ?? "",
        ownerGroup: editing.ownerGroup ?? "",
      };
      if (editing.id)
        await api("/inventory/projects/" + editing.id, "PUT", body);
      else await api("/inventory/projects", "POST", body);
      setEditing(null);
      setReload(reload + 1);
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(p: Project) {
    if (
      !(await confirmAction({
        title: `Delete Project “${p.name}”?`,
        body: `Its ${p.assets} assets keep everything else.`,
        confirmLabel: "Delete Project",
        danger: true,
      }))
    )
      return;
    try {
      await api("/inventory/projects/" + p.id, "DELETE");
      setReload(reload + 1);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <HelpTip doc="inventory" className="muted">
        Projects group and scope assets for lists, the map, exports and
        dashboards. They do not grant access.
      </HelpTip>
      <div className="inv-actions">
        <button className="primary" onClick={() => setEditing({})}>
          <Plus size={16} />
          New Project
        </button>
      </div>
      <ErrorBox error={error} />
      {projects.length === 0 ? (
        <Empty
          title="No Projects"
          action={
            <button type="button" onClick={() => setEditing({})}>
              New Project
            </button>
          }
        >
          Create one, then set it on assets or groups of assets.
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Projects">
            <thead>
              <tr>
                <th>NAME</th>
                <th>DESCRIPTION</th>
                <th>OWNER</th>
                <th>ASSETS</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {projects.map((p) => (
                <tr key={p.id}>
                  <td>
                    <a
                      href={"#Inventory?project=" + p.id}
                      onClick={(e) => {
                        e.preventDefault();
                        location.hash = "#Inventory?tab=assets";
                      }}
                    >
                      <strong>{p.name}</strong>
                    </a>
                  </td>
                  <td>{p.description || "—"}</td>
                  <td>
                    {groups.find((g) => g.id === p.ownerGroup)?.name || "—"}
                  </td>
                  <td>{p.assets}</td>
                  <td className="row-actions">
                    <button
                      className="text-button"
                      onClick={() => setEditing(p)}
                    >
                      Edit
                    </button>
                    <button className="text-button" onClick={() => remove(p)}>
                      Delete
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing && (
        <Modal
          title={editing.id ? "Edit Project" : "New Project"}
          onClose={() => setEditing(null)}
        >
          <form onSubmit={save} className="details-form">
            <Field label="Name">
              <input
                required
                maxLength={80}
                value={editing.name ?? ""}
                onChange={(e) =>
                  setEditing({ ...editing, name: e.target.value })
                }
              />
            </Field>
            <Field label="Description">
              <textarea
                rows={3}
                maxLength={500}
                value={editing.description ?? ""}
                onChange={(e) =>
                  setEditing({ ...editing, description: e.target.value })
                }
              />
            </Field>
            <Field label="Owner group">
              <select
                value={editing.ownerGroup ?? ""}
                onChange={(e) =>
                  setEditing({ ...editing, ownerGroup: e.target.value })
                }
              >
                <option value="">None</option>
                {groups.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </select>
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setEditing(null)}>
                Cancel
              </button>
              <button className="primary">Save</button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}

function Matches() {
  const [list, setList] = useState<Match[] | null>(null),
    [state, setState] = useState("suggested"),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Match[]>("/inventory/matches?state=" + state));
      setError("");
    } catch (e) {
      setError(message(e));
      setList([]);
    }
  }
  useEffect(() => {
    void load();
  }, [state]);
  async function decide(m: Match, decision: "accept" | "reject") {
    try {
      await api(`/inventory/matches/${m.id}/decision`, "POST", { decision });
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <HelpTip doc="inventory" className="muted">
        A machine seen by several sources merges when two trusted identifiers
        agree; weaker matches wait here. Conflicts, such as cloned virtual
        machines, never merge.
      </HelpTip>
      <div className="toolbar">
        <select
          aria-label="Match state"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          <option value="suggested">To review</option>
          <option value="accepted">Accepted</option>
          <option value="rejected">Rejected</option>
          <option value="all">All</option>
        </select>
      </div>
      <ErrorBox error={error} />
      {list && list.length === 0 && !error ? (
        <Empty title="Nothing to Review">
          Suggested matches and conflicts appear here.
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Identity matches">
            <thead>
              <tr>
                <th>ASSETS</th>
                <th>SHARED IDENTIFIERS</th>
                <th>STATE</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list?.map((m) => (
                <tr key={m.id}>
                  <td>
                    <a href={assetHash(m.a.id)}>{m.a.name}</a> ({m.aKind}) and{" "}
                    <a href={assetHash(m.b.id)}>{m.b.name}</a> ({m.bKind})
                  </td>
                  <td className="mono small">
                    {m.identifiers
                      .map((i) => i.scheme + "=" + i.value)
                      .join(", ") || "—"}
                  </td>
                  <td>
                    {m.conflict ? (
                      <span className="inv-health bad">Conflict</span>
                    ) : (
                      m.state
                    )}
                  </td>
                  <td className="row-actions">
                    {m.state === "suggested" && (
                      <>
                        {!m.conflict && (
                          <button
                            className="text-button"
                            onClick={() => decide(m, "accept")}
                          >
                            Merge
                          </button>
                        )}
                        <button
                          className="text-button"
                          onClick={() => decide(m, "reject")}
                        >
                          {m.conflict ? "Dismiss" : "Keep Apart"}
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}

function SettingsTab() {
  const [settings, setSettings] = useState<Settings | null>(null),
    [sources, setSources] = useState<SourceStatus[]>([]),
    [backstage, setBackstage] = useState<{
      repositories: {
        repositoryId: string;
        paths: string[];
        entities: number;
        errors: string[];
      }[];
    } | null>(null),
    [repos, setRepos] = useState<{ id: string; name: string }[]>([]),
    [error, setError] = useState(""),
    [saved, setSaved] = useState("");
  async function load() {
    try {
      setSettings(await api<Settings>("/inventory/settings"));
      setSources(await api<SourceStatus[]>("/inventory/sources"));
      setBackstage(await api("/inventory/backstage"));
      setRepos(
        await api<{ id: string; name: string }[]>("/git/repositories").catch(
          () => [],
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      setSettings(await api<Settings>("/inventory/settings", "PUT", settings));
      setSaved("Saved");
    } catch (e) {
      setError(message(e));
    }
  }
  async function collect(name: string) {
    try {
      await api(
        `/inventory/sources/${encodeURIComponent(name)}/collect`,
        "POST",
      );
      setSources(await api<SourceStatus[]>("/inventory/sources"));
    } catch (e) {
      setError(message(e));
    }
  }
  async function saveBackstage() {
    try {
      setBackstage(
        await api("/inventory/backstage", "PUT", {
          repositories: backstage?.repositories ?? [],
        }),
      );
      setSaved("Saved");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!settings) return <ErrorBox error={error} />;
  const s = settings;
  return (
    <>
      <ErrorBox error={error} />
      {saved && (
        <p role="status" className="muted">
          {saved}
        </p>
      )}
      <form onSubmit={save} className="panel details-form inv-settings">
        <SettingScope scope="instance" value={settings} />
        <h2>Collection</h2>
        <Field label="Collect every (seconds)" hint="60 to 3600.">
          <input
            type="number"
            min={60}
            max={3600}
            value={s.collectSeconds}
            onChange={(e) =>
              setSettings({ ...s, collectSeconds: Number(e.target.value) })
            }
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={s.inference}
            onChange={(e) => setSettings({ ...s, inference: e.target.checked })}
          />
          Suggest relationships from address-like environment variables (only
          their host is read; values of secret-looking names never are)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.networkInference}
            onChange={(e) =>
              setSettings({ ...s, networkInference: e.target.checked })
            }
          />
          Suggest relationships from shared container networks (noisy; off by
          default)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.dnsEnrichment}
            onChange={(e) =>
              setSettings({ ...s, dnsEnrichment: e.target.checked })
            }
          />
          Resolve domains to find the Servers they point to (lookups only,
          through the probe guard; nothing connects)
        </label>
        <h2>Warranty and Ownership</h2>
        <Field
          label="Warranty alerts (days before the end)"
          hint="Up to four values, comma separated."
        >
          <input
            value={s.warrantyAlertDays.join(", ")}
            onChange={(e) =>
              setSettings({
                ...s,
                warrantyAlertDays: e.target.value
                  .split(",")
                  .map((x) => Number(x.trim()))
                  .filter((x) => x > 0),
              })
            }
          />
        </Field>
        <Field label="List unowned assets as needing attention at criticality">
          <select
            value={s.requireOwnerFor}
            onChange={(e) =>
              setSettings({ ...s, requireOwnerFor: Number(e.target.value) })
            }
          >
            <option value={0}>1 only (default)</option>
            {[1, 2, 3, 4].map((c) => (
              <option key={c} value={c}>
                {c} or higher
              </option>
            ))}
          </select>
        </Field>
        <h2>Impact Policy</h2>
        <HelpTip doc="inventory" className="muted small">
          These rules add friction before disruptive operations; they never
          replace step-up or approvals.
        </HelpTip>
        <Field label="Typed confirmation when impact reaches criticality">
          <select
            value={s.impactPolicy.typedConfirmation}
            onChange={(e) =>
              setSettings({
                ...s,
                impactPolicy: {
                  ...s.impactPolicy,
                  typedConfirmation: Number(e.target.value),
                },
              })
            }
          >
            <option value={0}>Off</option>
            {[1, 2, 3, 4].map((c) => (
              <option key={c} value={c}>
                {c} or higher
              </option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={s.impactPolicy.requireReason}
            onChange={(e) =>
              setSettings({
                ...s,
                impactPolicy: {
                  ...s.impactPolicy,
                  requireReason: e.target.checked,
                },
              })
            }
          />
          Require a reason when anything of criticality 1 goes down
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.impactPolicy.blockUnattended}
            onChange={(e) =>
              setSettings({
                ...s,
                impactPolicy: {
                  ...s.impactPolicy,
                  blockUnattended: e.target.checked,
                },
              })
            }
          />
          Block unattended plan runs whose impact got worse than when they were
          approved
        </label>
        <div className="form-actions">
          <button className="primary">Save Settings</button>
        </div>
      </form>
      <section className="panel">
        <h2>Sources</h2>
        <TableWrap>
          <table aria-label="Inventory sources">
            <thead>
              <tr>
                <th>SOURCE</th>
                <th>LAST RUN</th>
                <th>ASSETS</th>
                <th>EDGES</th>
                <th>PROBLEMS</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {sources.map((x) => (
                <tr key={x.source}>
                  <td className="mono">{x.source}</td>
                  <td>
                    {when(x.lastFinished)}{" "}
                    {x.durationMs ? (
                      <span className="muted small">({x.durationMs} ms)</span>
                    ) : null}
                  </td>
                  <td>{x.assets}</td>
                  <td>{x.edges}</td>
                  <td>
                    {x.error && (
                      <span className="inv-health bad">{x.error}</span>
                    )}
                    {x.unreachable.length > 0 && (
                      <span className="muted">
                        {" "}
                        {x.unreachable.length} unreachable
                      </span>
                    )}
                    {!x.error && !x.unreachable.length && "—"}
                  </td>
                  <td>
                    <button
                      className="text-button"
                      onClick={() => collect(x.source)}
                    >
                      Collect Now
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </section>
      <section className="panel details-form">
        <h2>Backstage Catalog Import</h2>
        <HelpTip doc="inventory" className="muted small">
          Reads catalog-info.yaml files from known Git repositories into
          services, external assets, projects and relationships. Nothing is
          written to the repositories.
        </HelpTip>
        {backstage?.repositories.map((r, i) => (
          <div className="link-row" key={i}>
            <select
              aria-label="Repository"
              value={r.repositoryId}
              onChange={(e) => {
                const next = [...backstage.repositories];
                next[i] = { ...r, repositoryId: e.target.value };
                setBackstage({ repositories: next });
              }}
            >
              {repos.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
            <input
              aria-label="Paths"
              value={r.paths.join(", ")}
              onChange={(e) => {
                const next = [...backstage.repositories];
                next[i] = {
                  ...r,
                  paths: e.target.value
                    .split(",")
                    .map((x) => x.trim())
                    .filter(Boolean),
                };
                setBackstage({ repositories: next });
              }}
            />
            <span className="muted small">
              {r.entities} entities
              {r.errors.length ? ` · ${r.errors.join("; ")}` : ""}
            </span>
            <button
              type="button"
              onClick={() =>
                setBackstage({
                  repositories: backstage.repositories.filter(
                    (_, j) => j !== i,
                  ),
                })
              }
            >
              Remove
            </button>
          </div>
        ))}
        <div className="form-actions">
          <button
            type="button"
            disabled={!repos.length}
            onClick={() =>
              setBackstage({
                repositories: [
                  ...(backstage?.repositories ?? []),
                  {
                    repositoryId: repos[0]?.id ?? "",
                    paths: ["catalog-info.yaml"],
                    entities: 0,
                    errors: [],
                  },
                ],
              })
            }
          >
            Add Repository
          </button>
          <button type="button" className="primary" onClick={saveBackstage}>
            Save Import
          </button>
        </div>
      </section>
    </>
  );
}
