import { LoadingPlaceholder } from "../../components/Skeleton";
// Marketplace: find, review and install plugins that add integrations.
// Official plugins ship with WeManageIt; signed catalogs and uploaded
// bundles add more. Installing runs as an execution after a review of what
// the plugin adds and what it can reach.
import { PageStar } from "../../components/QuickAccessStar";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import {
  ArrowRight,
  BadgeCheck,
  BookMarked,
  Boxes,
  Compass,
  Download,
  ExternalLink,
  FileUp,
  KeyRound,
  Lock,
  PackageCheck,
  RefreshCw,
  Search,
  Trash2,
  Upload as UploadIcon,
  Users,
} from "lucide-react";
import { api, apiRead, message } from "../../lib/api";
import { useList, useRead, type Read } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Spinner } from "../../components/Button";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import {
  adds,
  frames,
  categoryLabel,
  kindOf,
  railGroups,
  shelfOf,
  compareVersions,
  lands,
  monogram,
  pluginsChanged,
  reaches,
  tenantUse,
  relays,
  canInstall,
  retiredLabel,
  tierLabel,
  tiers,
  writes,
  type Catalog,
  type Category,
  type Installed,
  type Job,
  type Manifest,
  type Market,
  type Offer,
  type Operation,
  type Tier,
  type Upload,
  contributionLabels,
  alertLevel,
  eventLabels,
  sourceLabels,
  hostLabels,
} from "./types";
import { droppedNodeChecks } from "./nodegrants";
import { callerEmailHandlers, grants, unguarded } from "./grants";
import { LandsIn } from "./Preview";
import {
  AddonDetail,
  AddonsSection,
  matchesAddon,
  type AddonList,
} from "./Addons";
import AppearsIn from "./AppearsIn";
import { consoleReach } from "./consoleState";
import { categoryIcon } from "./categoryIcons";
import { lucideIcon } from "../flows/builder/icons";
import { areaById, areaIds, areaTitle, ownArea } from "../../lib/workspaces";
import "./marketplace.css";
import { HelpTip } from "../../components/HelpTip";

// Sort orders a list of plugins: by name, by category (in the rail's order,
// then name) or by trust. The catalog carries no publication dates, so
// there is no Recently Updated.
type Sort = "name" | "category" | "trust";

type View =
  | { kind: "discover" }
  // cat narrows them to a category.
  | { kind: "installed"; cat?: string }
  | { kind: "updates"; cat?: string }
  | { kind: "catalogs" }
  | { kind: "addons" }
  | { kind: "category"; id: string }
  | { kind: "tier"; id: Tier };

const tierIcons = {
  official: BadgeCheck,
  private: Lock,
  community: Users,
  local: FileUp,
};

// The top-level tabs. Discover holds everything that can be browsed: the
// categories, trust, Core add-ons and catalogs.
const tabOf = (v: View) =>
  v.kind === "installed" || v.kind === "updates" ? v.kind : "discover";
const inTab = (e: Entry, tab: string) =>
  tab === "installed" ? !!e.installed : tab === "updates" ? e.update : true;

// Entry joins what can be installed with what is.
type Entry = {
  offer?: Offer;
  installed?: Installed;
  manifest: Manifest;
  update: boolean;
};

function Trust({ tier }: { tier: Tier }) {
  const Icon = tierIcons[tier] ?? Users;
  return (
    <span className={"trust " + tier}>
      <Icon size={16} aria-hidden="true" />
      {tierLabel(tier)}
    </span>
  );
}

// PluginIcon is the plugin's own icon (plugin API 7): a Lucide icon it
// names, or, once installed, the .svg Core serves from its bundle as an
// image; otherwise its initials.
function PluginIcon({
  manifest: m,
  installed,
  large,
}: {
  manifest: Manifest;
  installed?: boolean;
  large?: boolean;
}) {
  const Lucide = lucideIcon(m.icon),
    svg =
      installed && m.icon?.endsWith(".svg")
        ? `/api/plugins/${encodeURIComponent(m.id)}/icons/${m.icon}`
        : "";
  const size = large ? 28 : 20;
  return (
    <span
      className={large ? "plugin-icon large" : "plugin-icon"}
      aria-hidden="true"
    >
      {Lucide ? (
        <Lucide size={size} />
      ) : svg ? (
        <img src={svg} alt="" width={size} height={size} loading="lazy" />
      ) : (
        monogram(m.name)
      )}
    </span>
  );
}

// appearsIn names the workspace area whose sidebar also lists an installed
// plugin, or the one its manifest suggests; "" for Integrations only.
function appearsIn(e: Entry) {
  const id = e.installed?.area ?? e.manifest.area;
  if (id === ownArea) return e.manifest.ownArea?.title ?? "";
  return id && id !== areaIds.Integrations ? areaTitle(areaById(id)) : "";
}

// matches says whether every word of q is in what a plugin is called,
// says or adds: names, publisher, summary and description, keywords
// (plugin API 9), category, handler, tab and Flow node names.
function matches(e: Entry, q: string, cats: Category[]) {
  const m = e.manifest;
  const text = [
    m.name,
    m.publisher,
    m.summary,
    m.description ?? "",
    ...(m.keywords ?? []),
    categoryLabel(m.category, cats),
    ...(m.nodes ?? []).map((n) => n.title ?? ""),
    ...Object.values(m.handlers).map((h) => h.label ?? ""),
    ...(m.page?.tabs.map((t) => t.label) ?? []),
  ]
    .join(" ")
    .toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => text.includes(w));
}

const tierOrder: Tier[] = ["official", "private", "community", "local"];
const tierOf = (e: Entry) => e.installed?.tier ?? e.offer?.tier ?? "community";

/** marketEntries joins what the catalogs offer with what is installed.
 * Either may still be missing. */
export function marketEntries(
  offers: Offer[] = [],
  installed: Installed[] = [],
): Entry[] {
  const out = new Map<string, Entry>();
  for (const o of offers)
    out.set(o.manifest.id, { offer: o, manifest: o.manifest, update: false });
  for (const i of installed) {
    const e = out.get(i.id);
    if (e) {
      e.installed = i;
      e.update = compareVersions(e.offer!.manifest.version, i.version) > 0;
    } else out.set(i.id, { installed: i, manifest: i.manifest, update: false });
  }
  return [...out.values()];
}

/** MarketGate shows a view once the reads it needs have answered: Installed
 * and Updates need the installed plugins, not the catalogue; the rest need
 * the catalogue. */
export function MarketGate({
  view,
  market,
  installed,
  children,
}: {
  view: View["kind"];
  market: Read<Market>;
  installed: Read<Installed[]>;
  children: ReactNode;
}) {
  const own = view === "installed" || view === "updates";
  // Nothing installed is Listing's to say, with its next step.
  const read: Read<unknown> = own ? installed : market;
  return (
    <ListState
      read={read}
      loading={
        <LoadingPlaceholder
          label={
            own ? "Loading installed plugins…" : "Loading the Marketplace…"
          }
          kind={own ? "cards" : "detail"}
        />
      }
      empty={children}
    >
      {children}
    </ListState>
  );
}

/** UpdatesPending is Updates before the catalogue has answered: what is
 * installed is listed, and nothing is called up to date. */
export function UpdatesPending({
  market,
  installed,
}: {
  market: Read<Market>;
  installed: Installed[];
}) {
  return (
    <section className="shelf" aria-labelledby="market-results">
      <header>
        <h2 id="market-results">Updates</h2>
      </header>
      <ListState
        read={market}
        loading={
          <p role="status">
            <Spinner /> Checking the catalogs for updates…
          </p>
        }
        empty={null}
      />
      {market.phase === "error" && (
        <p role="note">Updates could not be checked.</p>
      )}
      <Facts
        items={installed.map((i) => [i.manifest.name, `Version ${i.version}`])}
      />
    </section>
  );
}

export default function Marketplace({
  onOpenPlugin,
}: {
  onOpenPlugin: (id: string) => void;
}) {
  // Three reads, each on its own: the catalogue can take a while (Core may
  // fetch it first) and must not hold up what is installed.
  const marketRead = useRead<Market>(
      "/marketplace",
      async (signal) => (await apiRead<Market>("/marketplace", signal)).data,
    ),
    installedRead = useList<Installed[]>("/plugins"),
    addonsRead = useList<AddonList>("/addons");
  const market = marketRead.data,
    addons = addonsRead.data ?? null;
  const [chosen, setView] = useState<View>({ kind: "discover" }),
    [query, setQuery] = useState(""),
    [sort, setSort] = useState<Sort>("name"),
    [selected, setSelected] = useState<string | null>(
      () =>
        (history.state as { marketplacePlugin?: string } | null)
          ?.marketplacePlugin ?? null,
    ),
    [selectedAddon, setSelectedAddon] = useState<string | null>(
      () =>
        (history.state as { marketplaceAddon?: string } | null)
          ?.marketplaceAddon ?? null,
    ),
    [reviewing, setReviewing] = useState<{
      offer: Offer;
      installed?: Installed;
    } | null>(null);
  const scroll = useRef(0);
  async function load() {
    await Promise.all([marketRead.reload(), installedRead.reload()]);
  }

  // Plugin pages open over the list and add a history entry, so browser
  // Back returns to the list as it was.
  useEffect(() => {
    const onPop = () => {
      const state = history.state as {
        marketplacePlugin?: string;
        marketplaceAddon?: string;
      } | null;
      const id = state?.marketplacePlugin,
        addon = state?.marketplaceAddon;
      setSelected(id ?? null);
      setSelectedAddon(addon ?? null);
      if (!id && !addon)
        requestAnimationFrame(() => window.scrollTo(0, scroll.current));
    };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  function open(id: string) {
    if (!selected && !selectedAddon) scroll.current = window.scrollY;
    history.pushState({ marketplacePlugin: id }, "", location.hash);
    setSelected(id);
    setSelectedAddon(null);
    window.scrollTo(0, 0);
  }
  function openAddon(id: string) {
    if (!selected && !selectedAddon) scroll.current = window.scrollY;
    history.pushState({ marketplaceAddon: id }, "", location.hash);
    setSelectedAddon(id);
    setSelected(null);
    window.scrollTo(0, 0);
  }
  function close() {
    const state = history.state as {
      marketplacePlugin?: string;
      marketplaceAddon?: string;
    } | null;
    if (state?.marketplacePlugin || state?.marketplaceAddon) history.back();
    else {
      setSelected(null);
      setSelectedAddon(null);
    }
  }

  const installed = installedRead.data ?? market?.installed;
  const entries = useMemo(
    () => marketEntries(market?.offers, installed),
    [market, installed],
  );

  const cats = market?.categories ?? [];
  // A category whose last plugin left the tab (updated, or removed) no
  // longer narrows it.
  const view: View =
    "cat" in chosen &&
    !entries.some(
      (e) =>
        inTab(e, chosen.kind) &&
        shelfOf(e.manifest.category, cats) === chosen.cat,
    )
      ? { kind: chosen.kind }
      : chosen;
  const tab = tabOf(view);
  const count = (id: string) =>
    entries.filter((e) => inTab(e, id)).length || undefined;
  const entry = entries.find((e) => e.manifest.id === selected) ?? null;
  const addon = addons?.addons.find((a) => a.id === selectedAddon) ?? null;
  const detail = !!entry || !!addon;
  const review = (e: Entry) =>
    e.offer && setReviewing({ offer: e.offer, installed: e.installed });

  return (
    <div className="market">
      {entry && (
        <PluginDetail
          entry={entry}
          cats={cats}
          onBack={close}
          onReview={() => review(entry)}
          onOpen={() => onOpenPlugin(entry.manifest.id)}
          onRemoved={async () => {
            await load();
            pluginsChanged();
            close();
          }}
          onChanged={load}
        />
      )}
      {addon && (
        <AddonDetail
          addon={addon}
          onBack={close}
          onChanged={addonsRead.reload}
        />
      )}
      <div hidden={detail}>
        <MarketHead query={query} onQuery={setQuery} />
        {market?.notes.map((n) => (
          <p className="market-note" key={n}>
            <Status tone="warn">{n}</Status>
          </p>
        ))}
        <Tabs
          label="Marketplace"
          active={tab}
          onChange={(id) => setView({ kind: id as typeof tab })}
          tabs={[
            { id: "discover", label: "Discover" },
            { id: "installed", label: "Installed", badge: count("installed") },
            { id: "updates", label: "Updates", badge: count("updates") },
          ]}
        >
          <div className="market-body">
            <Rail
              view={view}
              onView={setView}
              entries={entries.filter((e) => inTab(e, tab))}
              cats={cats}
              catalogs={market?.catalogs.length ?? 0}
              addons={addons?.addons.length ?? 0}
            />
            <div className="market-main">
              {view.kind === "addons" ? (
                <AddonsSection
                  read={addonsRead}
                  query={query.trim()}
                  onOpen={openAddon}
                />
              ) : (
                <MarketGate
                  view={view.kind}
                  market={marketRead}
                  installed={installedRead}
                >
                  {view.kind === "updates" && !market && !!installed?.length ? (
                    <UpdatesPending market={marketRead} installed={installed} />
                  ) : view.kind === "catalogs" && !query && market ? (
                    <Catalogs
                      catalogs={market.catalogs}
                      onChanged={load}
                      onUploaded={(u) =>
                        setReviewing({
                          offer: {
                            manifest: u.manifest,
                            digest: u.digest,
                            tier: "local",
                            source: u.source,
                            sourceName: "Uploaded file",
                            size: u.size,
                            operations: u.operations,
                          },
                          installed: installed?.find(
                            (i) => i.id === u.manifest.id,
                          ),
                        })
                      }
                    />
                  ) : (
                    <>
                      <Listing
                        view={view}
                        entries={entries}
                        cats={cats}
                        query={query.trim()}
                        sort={sort}
                        onSort={setSort}
                        onView={setView}
                        onOpen={open}
                        onReview={review}
                        onLaunch={onOpenPlugin}
                        onClear={() => setQuery("")}
                      />
                      {/* Core add-ons stay apart from plugins: on Discover below
                    the plugin shelves, and in search results when they
                    match. */}
                      {(view.kind === "discover" ||
                        (query.trim() &&
                          addons?.addons.some((a) =>
                            matchesAddon(a, query.trim()),
                          ))) && (
                        <AddonsSection
                          read={addonsRead}
                          query={query.trim()}
                          onOpen={openAddon}
                        />
                      )}
                    </>
                  )}
                </MarketGate>
              )}
            </div>
          </div>
        </Tabs>
      </div>
      {reviewing && (
        <Review
          offer={reviewing.offer}
          installed={reviewing.installed}
          onClose={() => setReviewing(null)}
          onInstalled={async () => {
            await load();
            pluginsChanged();
          }}
          onOpen={(id) => {
            setReviewing(null);
            onOpenPlugin(id);
          }}
        />
      )}
    </div>
  );
}

function MarketHead({
  query,
  onQuery,
}: {
  query: string;
  onQuery: (q: string) => void;
}) {
  return (
    <header className="market-head">
      <div className="title-with-star">
        <h1>Marketplace</h1>
        <PageStar />
      </div>
      <label className="market-search">
        <Search size={18} aria-hidden="true" />
        <span className="sr-only">Search plugins</span>
        <input
          type="search"
          value={query}
          placeholder="Search names, descriptions and keywords"
          onChange={(e) => onQuery(e.target.value)}
        />
      </label>
    </header>
  );
}

function Rail({
  view,
  onView,
  entries,
  cats,
  catalogs,
  addons,
}: {
  view: View;
  onView: (v: View) => void;
  entries: Entry[];
  cats: Category[];
  catalogs: number;
  addons: number;
}) {
  const is = (v: View) =>
    v.kind === view.kind &&
    (!("id" in v) || ("id" in view && view.id === v.id)) &&
    ("cat" in v ? v.cat : undefined) === ("cat" in view ? view.cat : undefined);
  const item = (v: View, label: string, Icon?: typeof Compass, n?: number) => (
    <li key={v.kind + ("id" in v ? v.id : "") + ("cat" in v ? v.cat : "")}>
      <button
        type="button"
        aria-current={is(v) ? "true" : undefined}
        onClick={() => onView(v)}
      >
        {Icon && <Icon size={16} aria-hidden="true" />}
        <span>{label}</span>
        {n !== undefined && n > 0 && <span className="rail-count">{n}</span>}
      </button>
    </li>
  );
  // Categories with plugins under their headings; Other last, alone.
  const groups = railGroups(
    entries.map((e) => e.manifest.category),
    cats,
  );
  const tab = tabOf(view);
  // Installed and Updates are narrowed by category, once there are two.
  if (tab !== "discover") {
    const items = groups.flatMap((g) => g.items);
    if (items.length < 2) return null;
    return (
      <nav className="market-rail" aria-label="Marketplace sections">
        <ul>
          {item({ kind: tab }, "All Categories", undefined, entries.length)}
          {items.map(({ category: c, count }) =>
            item({ kind: tab, cat: c.id }, c.label, undefined, count),
          )}
        </ul>
      </nav>
    );
  }
  const present = tiers.filter((t) => entries.some((e) => tierOf(e) === t.id));
  return (
    <nav className="market-rail" aria-label="Marketplace sections">
      <ul>
        {item({ kind: "discover" }, "Everything", Compass)}
        {item({ kind: "addons" }, "Core Add-Ons", Boxes, addons)}
        {item({ kind: "catalogs" }, "Catalogs", BookMarked, catalogs)}
      </ul>
      {groups.map((g) => (
        <div key={g.heading || "other"}>
          {g.heading && <h2>{g.heading}</h2>}
          <ul>
            {g.items.map(({ category: c, count }) =>
              item({ kind: "category", id: c.id }, c.label, undefined, count),
            )}
          </ul>
        </div>
      ))}
      {present.length > 0 && (
        <>
          <h2>Trust</h2>
          <ul>
            {present.map((t) =>
              item(
                { kind: "tier", id: t.id },
                t.label,
                tierIcons[t.id],
                entries.filter((e) => tierOf(e) === t.id).length,
              ),
            )}
          </ul>
        </>
      )}
    </nav>
  );
}

function Listing({
  view,
  entries,
  cats,
  query,
  sort,
  onSort,
  onView,
  onOpen,
  onReview,
  onLaunch,
  onClear,
}: {
  view: View;
  entries: Entry[];
  cats: Category[];
  query: string;
  sort: Sort;
  onSort: (s: Sort) => void;
  onView: (v: View) => void;
  onOpen: (id: string) => void;
  onReview: (e: Entry) => void;
  onLaunch: (id: string) => void;
  onClear: () => void;
}) {
  // The category view's filters: plugins with a page, plugins that only
  // add Flow Builder nodes; none chosen shows both.
  const [kinds, setKinds] = useState<("page" | "nodes")[]>([]);
  const viewKey = view.kind + ("id" in view ? view.id : "");
  useEffect(() => setKinds([]), [viewKey]);
  const scoped = useMemo(() => {
    const base =
      view.kind === "category"
        ? entries.filter((e) => shelfOf(e.manifest.category, cats) === view.id)
        : view.kind === "tier"
          ? entries.filter((e) => tierOf(e) === view.id)
          : view.kind === "installed"
            ? entries.filter((e) => e.installed)
            : view.kind === "updates"
              ? entries.filter((e) => e.update)
              : entries;
    const cat = "cat" in view ? view.cat : undefined;
    const narrowed = cat
      ? base.filter((e) => shelfOf(e.manifest.category, cats) === cat)
      : base;
    const found = query
      ? narrowed.filter((e) => matches(e, query, cats))
      : narrowed;
    const shown =
      view.kind === "category" && kinds.length
        ? found.filter((e) => (kinds as string[]).includes(kindOf(e.manifest)))
        : found;
    const order = (e: Entry) => {
      const i = cats.findIndex(
        (c) => c.id === shelfOf(e.manifest.category, cats),
      );
      return i < 0 ? cats.length : i;
    };
    return [...shown].sort(
      (a, b) =>
        (sort === "trust"
          ? tierOrder.indexOf(tierOf(a)) - tierOrder.indexOf(tierOf(b))
          : sort === "category"
            ? order(a) - order(b)
            : 0) || a.manifest.name.localeCompare(b.manifest.name),
    );
  }, [view, entries, cats, query, sort, kinds]);

  if (view.kind === "installed" && !query && !scoped.length)
    return (
      <Empty
        title="No Plugins Installed"
        action={
          <button type="button" onClick={() => onView({ kind: "discover" })}>
            Discover
          </button>
        }
      >
        Install a plugin from Discover.
      </Empty>
    );
  if (view.kind === "updates" && !query && !scoped.length)
    return (
      <Empty title="Everything Is Up to Date">No updates are waiting.</Empty>
    );

  if (view.kind === "discover" && !query) {
    // A retired plugin is never the spotlight.
    const offered = entries.filter((e) => !e.offer?.retired);
    const lead =
      offered.find((e) => e.manifest.id === "wemanageit.mailcow") ??
      offered.find((e) => e.manifest.page && tierOf(e) === "official") ??
      offered[0];
    if (!lead)
      return (
        <Empty
          title="No Plugins Yet"
          action={
            <button type="button" onClick={() => onView({ kind: "catalogs" })}>
              Open Catalogs
            </button>
          }
        >
          The WeManageIt catalog has not been read yet.
        </Empty>
      );
    return (
      <>
        <Spotlight
          entry={lead}
          onOpen={onOpen}
          onReview={onReview}
          onLaunch={onLaunch}
        />
        <BrowseCategories entries={entries} cats={cats} onView={onView} />
        {shelves(entries, cats).map((c) => {
          const all = c.entries;
          return (
            <section
              className="shelf"
              key={c.label}
              aria-labelledby={"shelf-" + (c.id ?? "all")}
            >
              <header>
                <h2 id={"shelf-" + (c.id ?? "all")}>{c.label}</h2>
                {all.length > 3 && c.id && (
                  <button
                    type="button"
                    onClick={() => onView({ kind: "category", id: c.id! })}
                  >
                    See All {all.length}
                    <ArrowRight size={16} aria-hidden="true" />
                  </button>
                )}
              </header>
              <div className={c.id ? "plugin-grid shelf-row" : "plugin-grid"}>
                {(c.id ? all.slice(0, 3) : all).map((e) => (
                  <PluginCard
                    key={e.manifest.id}
                    entry={e}
                    onOpen={onOpen}
                    onReview={onReview}
                  />
                ))}
              </div>
            </section>
          );
        })}
      </>
    );
  }

  const title =
    view.kind === "category"
      ? categoryLabel(view.id, cats)
      : view.kind === "tier"
        ? tierLabel(view.id)
        : view.kind === "installed"
          ? "Installed"
          : view.kind === "updates"
            ? "Updates"
            : query
              ? "Search results"
              : "All plugins";
  const detail =
    "cat" in view && view.cat
      ? categoryLabel(view.cat, cats)
      : view.kind === "tier"
        ? tiers.find((t) => t.id === view.id)?.detail
        : view.kind === "category" && !query
          ? cats.find((c) => c.id === view.id)?.definition
          : null;
  const chip = (k: "page" | "nodes", label: string) => (
    <li key={k}>
      <button
        type="button"
        aria-pressed={kinds.includes(k)}
        className={kinds.includes(k) ? "primary" : ""}
        onClick={() =>
          setKinds((on) =>
            on.includes(k) ? on.filter((x) => x !== k) : [...on, k],
          )
        }
      >
        {label}
      </button>
    </li>
  );
  return (
    <section className="shelf" aria-labelledby="market-results">
      <header>
        <div>
          <h2 id="market-results">{title}</h2>
          <p role="status">
            {query
              ? `${scoped.length} ${scoped.length === 1 ? "plugin matches" : "plugins match"} “${query}”`
              : `${scoped.length} ${scoped.length === 1 ? "plugin" : "plugins"}`}
            {detail && ` · ${detail}`}
          </p>
        </div>
        <label className="market-sort">
          Sort by
          <select value={sort} onChange={(e) => onSort(e.target.value as Sort)}>
            <option value="category">Category</option>
            <option value="name">Name</option>
            <option value="trust">Trust</option>
          </select>
        </label>
      </header>
      {view.kind === "category" && (
        <ul className="chip-list" aria-label="Show">
          {chip("page", "Has a Page")}
          {chip("nodes", "Flow Nodes")}
        </ul>
      )}
      {scoped.length ? (
        <div className="plugin-grid">
          {scoped.map((e) => (
            <PluginCard
              key={e.manifest.id}
              entry={e}
              onOpen={onOpen}
              onReview={onReview}
            />
          ))}
        </div>
      ) : (
        <Empty
          title="No Plugins Match"
          action={
            <button type="button" onClick={onClear}>
              Clear Search
            </button>
          }
        >
          Try a product name or a category such as “DNS”.
        </Empty>
      )}
    </section>
  );
}

// BrowseCategories is Discover's grid of categories with plugins, in the
// rail's order (infrastructure first): each card opens its category.
function BrowseCategories({
  entries,
  cats,
  onView,
}: {
  entries: Entry[];
  cats: Category[];
  onView: (v: View) => void;
}) {
  const groups = railGroups(
    entries.map((e) => e.manifest.category),
    cats,
  ).flatMap((g) => g.items);
  if (groups.length < 2) return null;
  return (
    <section className="shelf" aria-labelledby="browse-categories">
      <header>
        <h2 id="browse-categories">Browse by Category</h2>
      </header>
      <div className="plugin-grid">
        {groups.map(({ category: c, count }) => {
          const Icon = categoryIcon(c.id);
          return (
            <article className="plugin-card" key={c.id}>
              <div className="plugin-card-top">
                <span className="plugin-icon" aria-hidden="true">
                  <Icon size={20} />
                </span>
                <div>
                  <h3>
                    <button
                      type="button"
                      className="plugin-card-open"
                      aria-label={`${c.label}: ${count} ${count === 1 ? "plugin" : "plugins"}`}
                      onClick={() => onView({ kind: "category", id: c.id })}
                    >
                      {c.label}
                    </button>
                  </h3>
                  <p className="plugin-by">
                    <span>
                      {count} {count === 1 ? "plugin" : "plugins"}
                    </span>
                  </p>
                </div>
              </div>
              <p className="plugin-summary">{c.definition}</p>
            </article>
          );
        })}
      </div>
    </section>
  );
}

// shelves groups plugins for Discover: a shelf per category with two or
// more, and one shelf for the rest. With no larger category, one shelf.
function shelves(entries: Entry[], cats: Category[]) {
  const groups = cats
    .map((c) => ({
      id: c.id as string | undefined,
      label: c.label,
      entries: entries.filter(
        (e) => shelfOf(e.manifest.category, cats) === c.id,
      ),
    }))
    .filter((g) => g.entries.length);
  const big = groups.filter((g) => g.entries.length > 1);
  const rest = groups
    .filter((g) => g.entries.length === 1)
    .flatMap((g) => g.entries);
  if (!big.length) return [{ id: undefined, label: "All plugins", entries }];
  return rest.length
    ? [...big, { id: undefined, label: "More Plugins", entries: rest }]
    : big;
}

function InstallState({ entry }: { entry: Entry }) {
  if (entry.update)
    return (
      <Status tone="warn">Update to {entry.offer!.manifest.version}</Status>
    );
  if (entry.installed) return <Status tone="good">Installed</Status>;
  return null;
}

// Retired marks a plugin its catalog no longer offers, with the reason.
function Retired({ entry }: { entry: Entry }) {
  const label = retiredLabel(entry.offer);
  return label ? <Status tone="warn">{label}</Status> : null;
}

// PluginCard opens a plugin's details from anywhere on the card: its name's
// button stretches over it. An update is its own button above that.
function PluginCard({
  entry,
  onOpen,
  onReview,
}: {
  entry: Entry;
  onOpen: (id: string) => void;
  onReview: (e: Entry) => void;
}) {
  const m = entry.manifest;
  return (
    <article className="plugin-card">
      <div className="plugin-card-top">
        <PluginIcon manifest={m} installed={!!entry.installed} />
        <div>
          <h3>
            <button
              type="button"
              className="plugin-card-open"
              aria-label={`${m.name}: details${entry.offer?.retired ? `, retired, ${entry.offer.retired}` : ""}${entry.update ? `, update to ${entry.offer!.manifest.version} available` : entry.installed ? ", installed" : ""}`}
              onClick={() => onOpen(m.id)}
            >
              {m.name}
            </button>
          </h3>
          <p className="plugin-by">
            <Trust tier={tierOf(entry)} />
            <span>{m.publisher}</span>
          </p>
        </div>
      </div>
      <p className="plugin-summary">{m.summary}</p>
      <p className="plugin-adds">
        <strong>
          {appearsIn(entry) ? `Appears in ${appearsIn(entry)}` : lands(m)}
        </strong>
        <span className="plugin-adds-line">
          <span>{adds(m).join(" · ")}</span>
          <Retired entry={entry} />
          {entry.update ? (
            <button
              type="button"
              className="plugin-card-update"
              aria-label={`Review the update of ${m.name} to ${entry.offer!.manifest.version}`}
              onClick={(e) => {
                e.stopPropagation();
                onReview(entry);
              }}
            >
              <Download size={14} aria-hidden="true" />
              Update to {entry.offer!.manifest.version}
            </button>
          ) : (
            <InstallState entry={entry} />
          )}
        </span>
      </p>
    </article>
  );
}

function Spotlight({
  entry,
  onOpen,
  onReview,
  onLaunch,
}: {
  entry: Entry;
  onOpen: (id: string) => void;
  onReview: (e: Entry) => void;
  onLaunch: (id: string) => void;
}) {
  const m = entry.manifest;
  return (
    <section className="spotlight" aria-labelledby="spotlight-name">
      <div className="spotlight-text">
        <div className="spotlight-id">
          <PluginIcon manifest={m} installed={!!entry.installed} large />
          <div>
            <h2 id="spotlight-name">{m.name}</h2>
            <p className="plugin-by">
              <Trust tier={tierOf(entry)} />
              <span>{m.publisher}</span>
              <span>v{m.version}</span>
              <InstallState entry={entry} />
            </p>
          </div>
        </div>
        <p className="spotlight-summary">{m.description || m.summary}</p>
        <ul className="adds-list" aria-label="What it adds">
          {adds(m).map((a) => (
            <li key={a}>{a}</li>
          ))}
        </ul>
        <div className="spotlight-actions">
          {entry.installed && !entry.update ? (
            <>
              {m.page && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => onLaunch(m.id)}
                >
                  <ExternalLink size={16} aria-hidden="true" />
                  Open {m.page.title}
                </button>
              )}
              <button type="button" onClick={() => onOpen(m.id)}>
                Details
              </button>
            </>
          ) : (
            <>
              <button
                type="button"
                className="primary"
                onClick={() => onReview(entry)}
              >
                <Download size={16} aria-hidden="true" />
                {entry.update ? "Review Update" : "Review & Install"}
              </button>
              <button type="button" onClick={() => onOpen(m.id)}>
                Details
              </button>
            </>
          )}
        </div>
      </div>
      <LandsIn manifest={m} />
    </section>
  );
}

function PluginDetail({
  entry,
  onBack,
  onReview,
  onOpen,
  onRemoved,
  onChanged,
  cats,
}: {
  entry: Entry;
  cats: Category[];
  onBack: () => void;
  onReview: () => void;
  onOpen: () => void;
  onRemoved: () => Promise<void>;
  // onChanged reads the Marketplace again after a setting is saved.
  onChanged: () => Promise<void>;
}) {
  const [tab, setTab] = useState("overview"),
    [removing, setRemoving] = useState(false);
  const m = entry.manifest,
    i = entry.installed;
  useEffect(() => setTab("overview"), [m.id]);
  return (
    <div className="plugin-page">
      <ResourceHeader
        crumbs={[
          { label: "Integrations" },
          { label: "Marketplace", onClick: onBack },
          { label: m.name },
        ]}
        title={m.name}
        kind="Plugin"
        meta={
          <>
            <Trust tier={tierOf(entry)} /> · {m.publisher} · v{m.version}
            {i && (
              <>
                {" · "}
                <InstallState entry={entry} />
              </>
            )}
            {entry.offer?.retired && (
              <>
                {" · "}
                <Retired entry={entry} />
              </>
            )}
          </>
        }
        actions={
          <>
            {i && m.page && (
              <button
                type="button"
                className={entry.update ? "" : "primary"}
                onClick={onOpen}
              >
                <ExternalLink size={16} aria-hidden="true" />
                Open {m.page.title}
              </button>
            )}
            {(!i || entry.update) && canInstall(entry.offer, !!i) && (
              <button type="button" className="primary" onClick={onReview}>
                <Download size={16} aria-hidden="true" />
                {entry.update ? "Review Update" : "Review & Install"}
              </button>
            )}
            {i && (
              <button type="button" onClick={() => setRemoving(true)}>
                <Trash2 size={16} aria-hidden="true" />
                Uninstall
              </button>
            )}
          </>
        }
      />
      <Tabs
        label={m.name + " sections"}
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "permissions", label: "Permissions" },
          { id: "adds", label: "What It Adds" },
        ]}
      >
        {tab === "overview" && (
          <div className="plugin-overview">
            <div className="plugin-overview-main">
              <p className="plugin-description">{m.description || m.summary}</p>
              {entry.offer?.retired && (
                <p className="addon-warning">
                  <Status tone="warn">
                    {retiredLabel(entry.offer)}. It can no longer be installed.
                    {i
                      ? " This installation keeps working until you uninstall it."
                      : ""}
                    {entry.offer.retiredNote
                      ? ` ${entry.offer.retiredNote}`
                      : ""}
                  </Status>
                </p>
              )}
              <LandsIn manifest={m} />
              {i && i.manifest.page && (
                <AppearsIn plugin={i} onSaved={() => void onChanged()} />
              )}
            </div>
            <Panel title="Facts">
              <Facts
                items={[
                  ["Publisher", m.publisher],
                  ["Trust", <Trust tier={tierOf(entry)} />],
                  ["From", entry.offer?.sourceName ?? i?.sourceName],
                  ["Category", categoryLabel(m.category, cats)],
                  [
                    "Version",
                    entry.update
                      ? `${i!.version} installed · ${m.version} available`
                      : (i?.version ?? m.version),
                  ],
                  [
                    "Installed",
                    i ? (
                      <>
                        by {i.installedBy}, <Ago at={i.installedAt} />
                      </>
                    ) : (
                      "No"
                    ),
                  ],
                  ["License", m.license],
                  [
                    "Homepage",
                    m.homepage ? (
                      <a
                        href={m.homepage}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        {m.homepage}
                      </a>
                    ) : (
                      ""
                    ),
                  ],
                  [
                    "Manifest digest",
                    <code>
                      {(entry.offer?.digest ?? i?.digest ?? "").slice(0, 16)}…
                    </code>,
                  ],
                ]}
              />
            </Panel>
          </div>
        )}
        {tab === "permissions" && (
          <Panel title="What It Can Reach">
            <AccessList
              manifest={m}
              operations={entry.offer?.operations ?? i?.operations}
            />
          </Panel>
        )}
        {tab === "adds" && <AddsPanel manifest={m} />}
      </Tabs>
      {removing && i && (
        <Uninstall
          plugin={i}
          onClose={() => setRemoving(false)}
          onDone={async () => {
            setRemoving(false);
            await onRemoved();
          }}
        />
      )}
    </div>
  );
}

function AccessList({
  manifest: m,
  operations,
}: {
  manifest: Manifest;
  operations?: Operation[] | null;
}) {
  const secrets = (m.connection.fields ?? []).filter(
    (f) => f.type === "secret",
  );
  const hosts = reaches(m);
  const w = writes(m);
  const ops = operations ?? [];
  const unavailable = ops.filter((o) => o.access === "unavailable");
  return (
    <ul className="access-list">
      <li>
        <div>
          <strong>Network</strong>
          <span>
            {hosts.length ? `Only ${hosts.join(", ")}` : "No network access"}
          </span>
        </div>
        <Status tone={relays(m) ? "warn" : "neutral"}>
          {relays(m)
            ? "Through a Server"
            : hosts.length
              ? "Declared hosts"
              : "None"}
        </Status>
      </li>
      {m.api >= 12 && (m.consoles ?? []).length > 0 && (
        <li>
          <div>
            <strong>Live Consoles</strong>
            <span>
              {(m.consoles ?? []).map(consoleReach).join("; ")}. WeManageIt
              connects for the people allowed to watch.
            </span>
          </div>
          <Status
            tone={
              (m.consoles ?? []).some((c) => (c.ports ?? []).length)
                ? "warn"
                : "neutral"
            }
          >
            {(m.consoles ?? []).some((c) => (c.ports ?? []).length)
              ? "Other hosts"
              : "Own address"}
          </Status>
        </li>
      )}
      {frames(m).length > 0 && (
        <li>
          <div>
            <strong>Pages of the Service</strong>
            <span>
              {`Shows pages of ${frameNames(m)} inside WeManageIt, in a closed frame. The plugin chooses which page. They run that service's own code, and people sign in there as themselves.`}
            </span>
          </div>
          <Status tone="warn">Wider access</Status>
        </li>
      )}
      {grants(m).includes("quiet-times") && (
        <li>
          <div>
            <strong>Quiet Times</strong>
            <span>
              Says when Servers are to be left alone, so changes to them wait.
              An administrator turns this on and chooses the Servers.
            </span>
          </div>
          <Status tone="warn">Wider access</Status>
        </li>
      )}
      <li>
        <div>
          <strong>Secrets</strong>
          <span>
            {secrets.length
              ? `${secrets.map((f) => f.label).join(", ")}: encrypted in the vault, passed only to its own handlers, never shown in the browser.`
              : "It stores no secrets."}
          </span>
        </div>
        <Status tone="neutral">{secrets.length ? "Its own" : "None"}</Status>
      </li>
      <li>
        <div>
          <strong>Changes</strong>
          <span>
            {w
              ? `${w} action${w === 1 ? "" : "s"} can change things in the systems it reaches. Each is recorded in Activity.`
              : "It only reads."}
          </span>
        </div>
        <Status tone={w ? "warn" : "good"}>
          {w ? "Can change things" : "Read only"}
        </Status>
      </li>
      {ops.length ? (
        <li className="access-ops">
          <div>
            <strong>WeManageIt</strong>
            <span>
              It can call {ops.length} WeManageIt operation
              {ops.length === 1 ? "" : "s"} as the administrator using it, with
              that administrator's role. Nothing else in WeManageIt.
            </span>
            <ul className="access-op-list">
              {ops.map((o) => (
                <li key={o.name}>
                  {o.access === "unavailable" ? (
                    <>
                      <code>{o.name}</code>
                      <Status tone="bad">Not offered by this WeManageIt</Status>
                    </>
                  ) : (
                    <>
                      <span>{o.title}</span>
                      <code>
                        {o.method} {o.path}
                      </code>
                    </>
                  )}
                </li>
              ))}
            </ul>
          </div>
          <Status tone={unavailable.length ? "bad" : "warn"}>
            {unavailable.length ? "Cannot install" : "Acts as you"}
          </Status>
        </li>
      ) : (
        <li>
          <div>
            <strong>WeManageIt</strong>
            <span>
              No access to WeManageIt's API, Servers, containers or other
              plugins.
            </span>
          </div>
          <Status tone="good">None</Status>
        </li>
      )}
      {(m.host ?? []).length > 0 && (
        <li className="access-ops">
          <div>
            <strong>Core</strong>
            <span>Beyond its own storage, it may:</span>
            <ul className="access-op-list">
              {(m.host ?? []).map((h) => (
                <li key={h}>
                  <span>{hostLabels[h] ?? h}</span>
                </li>
              ))}
            </ul>
          </div>
          <Status tone="warn">Wider access</Status>
        </li>
      )}
      {((m.schedules ?? []).length > 0 ||
        m.startup ||
        (m.hooks ?? []).length > 0) && (
        <li>
          <div>
            <strong>On its own</strong>
            <span>
              {[
                ...(m.schedules ?? []).map(
                  (s) =>
                    `runs ${m.handlers[s.handler]?.label ?? s.handler} every ${s.every}`,
                ),
                ...(m.startup ? ["runs a handler when WeManageIt starts"] : []),
                ...((m.hooks ?? []).length
                  ? [
                      `accepts requests from outside at ${(m.hooks ?? []).length} public address${(m.hooks ?? []).length === 1 ? "" : "es"}, which it checks itself`,
                    ]
                  : []),
              ].join("; ")}
              . Runs without a person act as the administrator who installed it.
            </span>
          </div>
          <Status tone="warn">Background</Status>
        </li>
      )}
      {((m.events ?? []).length > 0 ||
        (m.contributes?.flowSteps ?? []).length > 0) && (
        <li className="access-ops">
          <div>
            <strong>Events and automation</strong>
            <span>
              {[
                ...sourceLabels(m),
                ...((m.events ?? []).some((e) => e.alert)
                  ? [
                      `raises alerts: ${(m.events ?? [])
                        .filter((e) => e.alert)
                        .map((e) => `${e.label} (${alertLevel(e.alert!)})`)
                        .join(", ")}`,
                    ]
                  : []),
                ...((m.events ?? []).length
                  ? [
                      `its ${(m.events ?? []).length} events can start the Flows and Actions you connect to them`,
                    ]
                  : []),
              ].join("; ")}
              .
            </span>
            {(m.contributes?.flowSteps ?? []).length > 0 && (
              <>
                <span>
                  Flows may run these steps, as whoever runs the Flow:
                </span>
                <ul className="access-op-list">
                  {(m.contributes?.flowSteps ?? []).map((s) => (
                    <li key={s.id}>
                      <span>{s.label}</span>
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
          <Status tone="warn">Wider access</Status>
        </li>
      )}
      <li>
        <div>
          <strong>Sandbox</strong>
          <span>
            Handlers run in Deno with no environment variables and read access
            to the plugin's own files only.
          </span>
        </div>
        <Status tone="good">Always</Status>
      </li>
    </ul>
  );
}

function AddsPanel({ manifest: m }: { manifest: Manifest }) {
  const outside = [...contributionLabels(m), ...eventLabels(m)];
  const actions = Object.values(m.handlers)
    .filter((h) => h.mode !== "read")
    .map((h) => h.label ?? h.export)
    .sort();
  const fields = m.connection.fields ?? [];
  return (
    <div className="adds-groups">
      {m.page && (
        <Panel
          title={
            m.ownArea
              ? `${m.ownArea.title}, an Area of Its Own`
              : `Integrations › ${m.page.title}`
          }
          meta={`${m.page.tabs.length} tabs`}
        >
          <ul className="adds-items">
            {m.page.tabs.map((t) => (
              <li key={t.id}>{t.label}</li>
            ))}
          </ul>
        </Panel>
      )}
      {actions.length > 0 && (
        <Panel title="Actions" meta={`${actions.length}`}>
          <ul className="adds-items">
            {actions.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ul>
        </Panel>
      )}
      {outside.length > 0 && (
        <Panel title="Outside Its Page" meta={`${outside.length}`}>
          <ul className="adds-items">
            {outside.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ul>
        </Panel>
      )}
      {fields.length > 0 && (
        <Panel
          title={
            m.connection.multiple
              ? "Each Connection Asks For"
              : "Setup Asks For"
          }
        >
          <ul className="adds-items">
            {fields.map((f) => (
              <li key={f.id}>
                {f.label}
                {f.type === "secret" && " (secret)"}
              </li>
            ))}
          </ul>
        </Panel>
      )}
    </div>
  );
}

// frameNames says whose pages a plugin's frames show.
const frameNames = (m: Manifest) =>
  frames(m)
    .map(
      (id) =>
        "the " +
        ((m.connection.fields ?? []).find((f) => f.id === id)?.label ?? id) +
        " you enter in setup",
    )
    .join(" and ");

// changes lists what an update adds to what an administrator already
// allowed: WeManageIt operations, hosts, actions and setup fields.
function changes(
  next: Manifest,
  prev: Manifest,
  operations?: Operation[] | null,
) {
  const out: string[] = [];
  const had = new Set(prev.permissions?.operations ?? []);
  for (const o of operations ?? [])
    if (!had.has(o.name))
      out.push(
        `Calls WeManageIt: ${o.access === "unavailable" ? o.name : o.title}`,
      );
  const hosts = new Set(prev.egress ?? []);
  for (const h of next.egress ?? [])
    if (!hosts.has(h))
      out.push(`Reaches a new host: ${reaches({ ...next, egress: [h] })[0]}`);
  for (const [name, h] of Object.entries(next.handlers))
    if (h.mode !== "read" && (prev.handlers[name]?.mode ?? "read") === "read")
      out.push(`New action: ${h.label ?? name}`);
  if (prev.api >= 11) {
    const had = new Set(unguarded(prev));
    const checks: Record<string, string> = {
      right: "its right",
      switch: "its connection switch",
      change: "the Change Calendar",
    };
    for (const g of unguarded(next)) {
      const [, name, check] = g.split(":");
      if (!had.has(g) && (prev.handlers[name]?.mode ?? "read") !== "read")
        out.push(
          `Drops a check from ${next.handlers[name].label ?? name}: ${checks[check]}`,
        );
    }
  }
  out.push(...droppedNodeChecks(next, prev));
  if (tenantUse(next) && tenantUse(next) !== tenantUse(prev))
    out.push(tenantUse(next));
  const emailed = new Set(callerEmailHandlers(prev));
  for (const name of callerEmailHandlers(next))
    if (!emailed.has(name))
      out.push(
        `Gets the email address of whoever runs ${next.handlers[name].label ?? name}`,
      );
  const consoles = new Map((prev.consoles ?? []).map((c) => [c.id, c]));
  for (const c of next.consoles ?? []) {
    const was = consoles.get(c.id);
    if (!was) out.push(`Opens a live console: ${consoleReach(c)}`);
    else
      for (const p of c.ports ?? [])
        if (!(was.ports ?? []).includes(p))
          out.push(`Console ${c.label} may now reach port ${p} of other hosts`);
  }
  if (frames(next).some((f) => !frames(prev).includes(f)))
    out.push(`Shows pages of ${frameNames(next)} inside WeManageIt`);
  const host = new Set(prev.host ?? []);
  for (const h of next.host ?? [])
    if (!host.has(h)) out.push(`May now: ${hostLabels[h] ?? h}`);
  const places = new Set(contributionLabels(prev));
  for (const p of contributionLabels(next))
    if (!places.has(p)) out.push(`Adds to ${p}`);
  const events = new Set(eventLabels(prev));
  for (const e of eventLabels(next))
    if (!events.has(e)) out.push(`Adds to ${e}`);
  const sources = new Set(sourceLabels(prev));
  for (const s of sourceLabels(next)) if (!sources.has(s)) out.push(`Now ${s}`);
  const hooks = new Set((prev.hooks ?? []).map((h) => h.id));
  for (const h of next.hooks ?? [])
    if (!hooks.has(h.id)) out.push(`Accepts requests from outside (${h.id})`);
  const hookGrants = new Set(grants(prev).filter((g) => g.startsWith("hook:")));
  for (const g of grants(next))
    if (g.startsWith("hook:") && g.split(":").length > 2 && !hookGrants.has(g))
      out.push(
        `Hook ${g.split(":")[1]} may now ${g.split(":").slice(2).join(" ")}`,
      );
  const defaults = new Set(grants(prev));
  for (const f of next.connection.fields ?? []) {
    const own = `guarded-default:${f.id}=`;
    if (grants(next).some((g) => g.startsWith(own) && !defaults.has(g)))
      out.push(
        `New connections now start with ${f.label} as ${String(f.default)}, which they keep without the approval a change needs`,
      );
  }
  const schedules = new Set((prev.schedules ?? []).map((s) => s.handler));
  for (const s of next.schedules ?? [])
    if (!schedules.has(s.handler))
      out.push(`Runs ${s.handler} every ${s.every}`);
  const fields = new Set((prev.connection.fields ?? []).map((f) => f.id));
  for (const f of next.connection.fields ?? [])
    if (!fields.has(f.id)) out.push(`Setup asks for ${f.label}`);
  return out;
}

function Review({
  offer,
  installed,
  onClose,
  onInstalled,
  onOpen,
}: {
  offer: Offer;
  installed?: Installed;
  onClose: () => void;
  onInstalled: () => Promise<void>;
  onOpen: (id: string) => void;
}) {
  const m = offer.manifest;
  const [job, setJob] = useState<Job | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const delta = installed
    ? changes(m, installed.manifest, offer.operations)
    : [];
  // A plugin's source is part of its identity: one from another source
  // replaces it, wiping its connections and stored data.
  const crossSource =
      !!installed &&
      installed.source !== offer.source &&
      !(
        installed.source.startsWith("upload:") &&
        offer.source.startsWith("upload:")
      ),
    [replace, setReplace] = useState(false);
  const unavailable = (offer.operations ?? []).filter(
    (o) => o.access === "unavailable",
  );
  const finished =
    job?.state === "succeeded" ||
    job?.state === "failed" ||
    job?.state === "cancelled";
  // polls counts reads of the install's state; a failed read is shown and
  // tried again, so a passing network error never freezes the dialog.
  const [polls, setPolls] = useState(0),
    [since, setSince] = useState(0);
  useEffect(() => {
    if (!job || finished) return;
    const t = setTimeout(async () => {
      try {
        const next = await api<Job>("/jobs/" + job.id);
        setError("");
        setJob(next);
        if (next.state === "succeeded") await onInstalled();
      } catch (e) {
        setError(
          `Could not read the installation's progress: ${message(e)}. Trying again…`,
        );
      } finally {
        setPolls((n) => n + 1);
      }
    }, 800);
    return () => clearTimeout(t);
  }, [job, polls]);
  useEffect(() => {
    if (job?.state === "pending" && !since) setSince(Date.now());
  }, [job?.state]);
  // An install that has not started after a few seconds is waiting for an
  // execution slot, or executions are paused; it fails with the reason
  // after ten minutes.
  const waiting =
    job?.state === "pending" && since > 0 && Date.now() - since > 5000;
  async function install() {
    setBusy(true);
    setError("");
    try {
      setJob(
        await api<Job>("/plugins/install", "POST", {
          source: offer.source,
          id: m.id,
          version: m.version,
          digest: offer.digest,
          grants: grants(m),
          replaceSource: crossSource && replace,
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const done = job?.state === "succeeded",
    failed = job?.state === "failed" || job?.state === "cancelled";
  return (
    <Modal
      title={
        installed && installed.version !== m.version
          ? `Review the Update to ${m.name} ${m.version}`
          : `Review ${m.name} Before Installing`
      }
      onClose={onClose}
      wide
    >
      <div className="review">
        <div className="review-id">
          <PluginIcon manifest={m} installed={!!installed} />
          <div>
            <strong>
              {m.name} {m.version}
            </strong>
            <p className="plugin-by">
              <Trust tier={offer.tier} />
              <span>{m.publisher}</span>
              <span>from {offer.sourceName}</span>
            </p>
          </div>
        </div>
        {offer.tier !== "official" && (
          <p className="review-warning">
            <Status tone="warn">
              The WeManageIt project has not reviewed this plugin. Install it
              only if you trust {m.publisher}.
            </Status>
          </p>
        )}
        {installed && (
          <section aria-labelledby="review-delta">
            <h3 id="review-delta">Changes From {installed.version}</h3>
            {delta.length ? (
              <ul className="adds-items">
                {delta.map((d) => (
                  <li key={d}>{d}</li>
                ))}
              </ul>
            ) : (
              <p>
                It reaches the same hosts and WeManageIt operations and asks for
                nothing new. Its connection is kept.
              </p>
            )}
          </section>
        )}
        <section aria-labelledby="review-adds">
          <h3 id="review-adds">It Adds</h3>
          <p>
            {m.page
              ? `${m.ownArea ? `A workspace area of its own, ${m.ownArea.title},` : `A page at Integrations › ${m.page.title}`} with ${m.page.tabs.map((t) => t.label).join(", ")}.`
              : "No page of its own."}{" "}
            {writes(m)
              ? `${writes(m)} action${writes(m) === 1 ? "" : "s"} that can change things in the systems it reaches.`
              : "It only reads."}
          </p>
          {callerEmailHandlers(m).length > 0 && (
            <p>
              Gets your email address when you run{" "}
              {callerEmailHandlers(m)
                .map((n) => m.handlers[n].label ?? n)
                .join(", ")}
              , such as to send a test email only to you.
            </p>
          )}
          {tenantUse(m) && <p>{tenantUse(m)}</p>}
        </section>
        <section aria-labelledby="review-reach">
          <h3 id="review-reach">It Can Reach</h3>
          <AccessList manifest={m} operations={offer.operations} />
        </section>
        <div className="review-foot">
          {job ? (
            <div className="review-job" role="status">
              {done ? (
                <Status tone="good">
                  Installed {m.name} {m.version}.
                </Status>
              ) : failed ? (
                <Status tone="bad">Installation {job.state}.</Status>
              ) : waiting ? (
                <>
                  <Status tone="warn">Waiting to start…</Status>
                  <p className="muted">
                    The installation is queued but has not started. Executions
                    may be paused, or Core is busy: Settings › Executions shows
                    what is running. If it cannot start within ten minutes, it
                    fails and says why.
                  </p>
                </>
              ) : (
                <Status tone="unknown">Installing… ({job.state})</Status>
              )}
              {job.output && (
                <pre className="review-log">{job.output.trim()}</pre>
              )}
            </div>
          ) : unavailable.length ? (
            <p className="review-blocked" role="alert">
              This WeManageIt does not offer{" "}
              {unavailable.map((o) => o.name).join(", ")} to plugins. Update
              WeManageIt, or ask {m.publisher} for a version that does not need{" "}
              {unavailable.length === 1 ? "it" : "them"}.
            </p>
          ) : (
            <p className="review-blocked">
              Installing runs as an execution: the bundle is checked against the
              digest you reviewed, then added. It is recorded in Activity.
            </p>
          )}
          {crossSource && !job && (
            <label className="review-warning">
              <input
                type="checkbox"
                checked={replace}
                onChange={(e) => setReplace(e.target.checked)}
              />{" "}
              {m.name} is installed from {installed?.sourceName}. Replace it
              with this one from {offer.sourceName}, wiping its connections and
              stored data.
            </label>
          )}
          <ErrorBox error={error} />
          <div className="review-actions">
            <button type="button" onClick={onClose}>
              {done ? "Close" : "Cancel"}
            </button>
            {done && m.page ? (
              <button
                type="button"
                className="primary"
                onClick={() => onOpen(m.id)}
              >
                Open {m.page.title}
              </button>
            ) : (
              <button
                type="button"
                className="primary"
                disabled={
                  (busy && !failed) ||
                  unavailable.length > 0 ||
                  (crossSource && !replace)
                }
                onClick={install}
              >
                {installed ? `Update to ${m.version}` : `Install ${m.name}`}
              </button>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}

function Uninstall({
  plugin,
  onClose,
  onDone,
}: {
  plugin: Installed;
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={`Uninstall ${plugin.manifest.name}?`} onClose={onClose}>
      <p>
        This removes its page from Integrations and deletes its saved
        connection, including secrets. Nothing it changed in{" "}
        {reaches(plugin.manifest, plugin.values).join(", ") || "other systems"}{" "}
        is undone.
      </p>
      <ErrorBox error={error} />
      <div className="review-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await api(`/plugins/${encodeURIComponent(plugin.id)}`, "DELETE");
              await onDone();
            } catch (e) {
              setError(message(e));
              setBusy(false);
            }
          }}
        >
          Uninstall
        </button>
      </div>
    </Modal>
  );
}

const tokenTypes = [
  { value: "deploy", label: "GitLab deploy token" },
  {
    value: "private",
    label: "GitLab access token (personal, project or group)",
  },
  { value: "bearer", label: "Bearer token" },
];

function TokenFields({
  token,
  type,
  saved,
  onToken,
  onType,
}: {
  token: string;
  type: string;
  saved: boolean;
  onToken: (v: string) => void;
  onType: (v: string) => void;
}) {
  return (
    <>
      <Field
        helpDoc="marketplace"
        label="Access token"
        hint="For catalogs behind authentication. It is only sent to the catalog's own host."
      >
        <input
          type="password"
          autoComplete="new-password"
          value={token}
          placeholder={saved ? "Saved. Leave blank to clear it." : ""}
          onChange={(e) => onToken(e.target.value)}
        />
      </Field>
      <Field label="Token type">
        <select value={type} onChange={(e) => onType(e.target.value)}>
          {tokenTypes.map((t) => (
            <option key={t.value} value={t.value}>
              {t.label}
            </option>
          ))}
        </select>
      </Field>
    </>
  );
}

function TokenDialog({
  catalog,
  onClose,
  onSaved,
}: {
  catalog: Catalog;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const [token, setToken] = useState(""),
    [type, setType] = useState(catalog.tokenType || "deploy"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/marketplace/catalogs/${catalog.id}/token`, "PUT", {
        token,
        tokenType: type,
      });
      await onSaved();
      onClose();
    } catch (err) {
      setError(message(err));
      await onSaved();
      setBusy(false);
    }
  }
  return (
    <Modal title={`Access Token for ${catalog.name}`} onClose={onClose}>
      <form className="catalog-form" onSubmit={save}>
        {catalog.official && (
          <HelpTip doc="marketplace" className="muted">
            The official catalog is public and needs no token. Set one only when
            this installation reads the catalog from a private mirror.
          </HelpTip>
        )}
        <TokenFields
          token={token}
          type={type}
          saved={catalog.tokenSaved}
          onToken={setToken}
          onType={setType}
        />
        <ErrorBox error={error} />
        <div className="review-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy
              ? "Checking…"
              : token || !catalog.tokenSaved
                ? "Save and Check"
                : "Clear the Token"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Catalogs({
  catalogs,
  onChanged,
  onUploaded,
}: {
  catalogs: Catalog[];
  onChanged: () => Promise<void>;
  onUploaded: (u: Upload) => void;
}) {
  const [adding, setAdding] = useState(false),
    [name, setName] = useState(""),
    [url, setUrl] = useState(""),
    [key, setKey] = useState(""),
    [tier, setTier] = useState<"community" | "private">("community"),
    [token, setToken] = useState(""),
    [tokenType, setTokenType] = useState("deploy"),
    [tokenFor, setTokenFor] = useState<Catalog | null>(null),
    [busy, setBusy] = useState(""),
    [error, setError] = useState("");
  const file = useRef<HTMLInputElement>(null);
  async function add(e: FormEvent) {
    e.preventDefault();
    setBusy("add");
    setError("");
    try {
      await api("/marketplace/catalogs", "POST", {
        name,
        url,
        publicKey: key,
        tier,
        token,
        tokenType: token ? tokenType : "",
      });
      setAdding(false);
      setName("");
      setUrl("");
      setKey("");
      setToken("");
      await onChanged();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }
  async function act(id: string, kind: "refresh" | "remove") {
    setBusy(id);
    setError("");
    try {
      await api(
        `/marketplace/catalogs/${id}${kind === "refresh" ? "/refresh" : ""}`,
        kind === "refresh" ? "POST" : "DELETE",
      );
    } catch (err) {
      setError(message(err));
    }
    await onChanged();
    setBusy("");
  }
  async function upload(f: File) {
    setBusy("upload");
    setError("");
    try {
      const res = await fetch("/api/plugins/uploads", {
        method: "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/octet-stream",
          "X-WMI-Request": "1",
        },
        body: f,
      });
      const data = await res
        .json()
        .catch(() => ({ error: "The server returned an unreadable response" }));
      if (!res.ok) throw new Error(data.error || "Upload failed");
      onUploaded(data as Upload);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
      if (file.current) file.current.value = "";
    }
  }
  return (
    <section className="shelf" aria-labelledby="catalogs-title">
      <header>
        <div>
          <h2 id="catalogs-title">Catalogs</h2>
          <HelpTip doc="marketplace" section="Catalogs">
            Each catalog's index is checked against its publisher's key, and
            each bundle against the index. The WeManageIt catalog is the
            official one, published by the WeManageIt project.
          </HelpTip>
        </div>
        <div className="catalog-tools">
          <input
            ref={file}
            type="file"
            accept=".wmip"
            hidden
            aria-label="Plugin bundle"
            onChange={(e) =>
              e.target.files?.[0] && void upload(e.target.files[0])
            }
          />
          <button
            type="button"
            disabled={busy === "upload"}
            onClick={() => file.current?.click()}
          >
            <UploadIcon size={16} aria-hidden="true" />
            {busy === "upload" ? "Checking…" : "Install From File"}
          </button>
          <button
            type="button"
            onClick={() => setAdding(!adding)}
            aria-expanded={adding}
          >
            Add Catalog
          </button>
        </div>
      </header>
      <ErrorBox error={error} />
      {adding && (
        <Panel title="Add a Catalog">
          <form className="catalog-form" onSubmit={add}>
            <Field label="Name">
              <input
                value={name}
                required
                maxLength={60}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field
              helpDoc="marketplace"
              label="Index address"
              hint="The catalog's index.json over https. Its signature is read from the same address with .sig added."
            >
              <input
                type="url"
                value={url}
                required
                placeholder="https://plugins.example.com/index.json"
                onChange={(e) => setUrl(e.target.value)}
              />
            </Field>
            <Field
              helpDoc="marketplace"
              label="Publisher's public key"
              hint="Starts with ed25519:. Ask the publisher for it, or run wmi plugin keygen for your own catalog."
            >
              <input
                value={key}
                required
                placeholder="ed25519:…"
                onChange={(e) => setKey(e.target.value)}
              />
            </Field>
            <Field label="Trust">
              <select
                value={tier}
                onChange={(e) =>
                  setTier(e.target.value as "community" | "private")
                }
              >
                <option value="community">
                  Community: someone else's catalog
                </option>
                <option value="private">
                  Private: your organization's own catalog
                </option>
              </select>
            </Field>
            <TokenFields
              token={token}
              type={tokenType}
              saved={false}
              onToken={setToken}
              onType={setTokenType}
            />
            <div className="review-actions">
              <button type="button" onClick={() => setAdding(false)}>
                Cancel
              </button>
              <button type="submit" disabled={busy === "add"}>
                {busy === "add" ? "Checking the signature…" : "Add Catalog"}
              </button>
            </div>
          </form>
        </Panel>
      )}
      <Panel title="Sources" flush>
        <div className="table-scroll" tabIndex={0}>
          <table>
            <thead>
              <tr>
                <th scope="col">Catalog</th>
                <th scope="col">Trust</th>
                <th scope="col">Plugins</th>
                <th scope="col">Checked</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {catalogs.map((c) => (
                <tr key={c.id}>
                  <th scope="row">
                    {c.name}
                    <small className="catalog-url">
                      {c.official ? "Official WeManageIt plugins" : c.url}
                      {c.tokenSaved && " · access token saved"}
                    </small>
                  </th>
                  <td>
                    <Trust tier={c.tier} />
                  </td>
                  <td>{c.plugins}</td>
                  <td>
                    {c.official && !c.publicKey ? (
                      <Status tone="warn">No official key in this build</Status>
                    ) : c.error ? (
                      <Status tone="bad">{c.error}</Status>
                    ) : c.fetchedAt ? (
                      <Status tone="good">
                        <Ago at={c.fetchedAt} />
                      </Status>
                    ) : (
                      <Status tone="unknown">Never</Status>
                    )}
                  </td>
                  <td className="catalog-actions">
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Access token for ${c.name}`}
                      title="Access token"
                      onClick={() => setTokenFor(c)}
                    >
                      <KeyRound size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Refresh ${c.name}`}
                      disabled={busy === c.id}
                      onClick={() => act(c.id, "refresh")}
                    >
                      <RefreshCw size={16} aria-hidden="true" />
                    </button>
                    {!c.official && (
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove ${c.name}`}
                        disabled={busy === c.id}
                        onClick={() => act(c.id, "remove")}
                      >
                        <Trash2 size={16} aria-hidden="true" />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      {tokenFor && (
        <TokenDialog
          catalog={tokenFor}
          onClose={() => setTokenFor(null)}
          onSaved={onChanged}
        />
      )}
    </section>
  );
}
