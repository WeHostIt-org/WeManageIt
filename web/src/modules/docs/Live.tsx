import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { Activity, ExternalLink, Play, Search, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { assetHash, type InventoryPage } from "../inventory/types";
import {
  docsHash,
  liveKey,
  liveKinds,
  liveSource,
  sparkSummary,
  type LinkedPage,
  type LiveCard,
  type LiveRef,
  type LiveRunResult,
  type Page,
  type PageService,
  type RunbookMade,
} from "./model";
import { Notice } from "./ui";

// Live blocks (docs/DOCS-WORKSPACE.md, Live Blocks): a page holds only a
// kind and an ID; Core reads each item as the person reading the page and
// answers a few fields, or "not available". One request a page.

type Cards = { cards: Map<string, LiveCard>; loading: boolean };

type Live = Cards & { keys: Set<string>; page?: string };

const LiveContext = createContext<Live>({
  cards: new Map(),
  loading: false,
  keys: new Set(),
});

/** LiveProvider asks Core once for the live blocks of what it wraps. page
 * is the saved page shown, from which items may run. */
export function LiveProvider({
  refs,
  page,
  children,
}: {
  refs: LiveRef[];
  page?: string;
  children: ReactNode;
}) {
  const key = refs.map(liveKey).join("|");
  const keys = useMemo(() => new Set(key ? key.split("|") : []), [key]);
  const [state, setState] = useState<Cards>({
    cards: new Map(),
    loading: refs.length > 0,
  });
  useEffect(() => {
    if (!refs.length) return;
    let live = true;
    setState((s) => ({ ...s, loading: true }));
    // A short wait, so typing in the preview does not ask on every key.
    const t = setTimeout(() => {
      api<LiveCard[]>("/docs/live", "POST", { blocks: refs })
        .then((cards) => {
          if (!live) return;
          const m = new Map<string, LiveCard>();
          cards.forEach((c) => m.set(liveKey(c), c));
          setState({ cards: m, loading: false });
        })
        .catch(() => live && setState({ cards: new Map(), loading: false }));
    }, 400);
    return () => {
      live = false;
      clearTimeout(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return (
    <LiveContext.Provider value={{ ...state, keys, page }}>
      {children}
    </LiveContext.Provider>
  );
}

/** LiveBlock draws one live block; one the page does not ask for (past
 * the first maxLiveBlocks, or outside the page's top level) shows as
 * fallback, its code. */
export function LiveBlock({
  liveRef: ref,
  fallback,
}: {
  liveRef: LiveRef;
  fallback: ReactNode;
}) {
  const { cards, loading, keys, page } = useContext(LiveContext);
  if (!keys.has(liveKey(ref))) return <>{fallback}</>;
  const card = cards.get(liveKey(ref));
  const kind = liveKinds[ref.kind] ?? "Live Block";
  if (!card && loading)
    return (
      <aside className="docs-live" aria-busy="true" aria-label={kind}>
        <p className="docs-live-kind">{kind}</p>
        <p className="docs-muted">Loading…</p>
      </aside>
    );
  if (!card?.available) return <Unavailable kind={kind} />;
  return <Card card={card} kind={kind} page={page} />;
}

// One answer for an item that is hidden, missing or failed to load.
function Unavailable({ kind }: { kind: string }) {
  return (
    <aside className="docs-live unavailable" aria-label={kind}>
      <p className="docs-live-kind">{kind}</p>
      <p className="docs-live-title">Not Available</p>
      <p className="docs-muted">
        It may not exist, or it is not shared with you.
      </p>
    </aside>
  );
}

function Card({
  card,
  kind,
  page,
}: {
  card: LiveCard;
  kind: string;
  page?: string;
}) {
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(
    null,
  );
  const [busy, setBusy] = useState(false);
  async function run() {
    const r = card.run!;
    const ok = await confirmAction({
      title: `${r.label}: “${card.title}”?`,
      body: `This runs version ${r.version} as you, with your own rights; its Approvals and change windows still apply. Nothing on this page changes what runs.`,
      confirmLabel: r.label,
    });
    if (!ok) return;
    setBusy(true);
    try {
      const res = await api<LiveRunResult>("/docs/live/run", "POST", {
        page,
        kind: card.kind,
        ref: card.ref,
        version: r.version,
        confirm: true,
      });
      const err =
        res.result && typeof res.result === "object" && "error" in res.result
          ? String((res.result as { error: unknown }).error)
          : "";
      setResult(
        res.status < 300
          ? {
              ok: true,
              text: "Started. Follow it where you normally would; any approval it needs is asked there.",
            }
          : { ok: false, text: err || `It did not start (${res.status}).` },
      );
    } catch (e) {
      setResult({ ok: false, text: message(e) });
    } finally {
      setBusy(false);
    }
  }
  return (
    <aside className="docs-live" aria-label={`${kind}: ${card.title}`}>
      <div className="docs-live-head">
        <div>
          <p className="docs-live-kind">{kind}</p>
          <p className="docs-live-title">{card.title}</p>
        </div>
        {card.status && <span className="docs-live-status">{card.status}</span>}
      </div>
      {!!card.facts?.length && (
        <dl className="docs-live-facts">
          {card.facts.map((f) => (
            <div key={f.label}>
              <dt>{f.label}</dt>
              <dd>{f.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {!!card.points?.length && <Spark points={card.points} />}
      {card.text && (
        <details className="docs-live-text">
          <summary>README</summary>
          <pre>{card.text}</pre>
        </details>
      )}
      <div className="docs-live-actions">
        {card.link && (
          <a href={card.link}>
            Open <ExternalLink size={13} aria-hidden="true" />
          </a>
        )}
        {card.run && page && (
          <Button busy={busy} onClick={() => void run()}>
            <Play size={14} aria-hidden="true" /> {card.run.label}
          </Button>
        )}
      </div>
      {result && (
        <Notice state={result.ok ? "good" : "bad"}>
          <p>{result.text}</p>
        </Notice>
      )}
    </aside>
  );
}

/** Spark draws response times as a line, with the same in words. */
function Spark({ points }: { points: number[] }) {
  const w = 240,
    h = 40,
    hi = Math.max(1, ...points);
  const step = points.length > 1 ? w / (points.length - 1) : w;
  const line = points
    .map(
      (p, i) =>
        `${(i * step).toFixed(1)},${(h - 2 - (p / hi) * (h - 4)).toFixed(1)}`,
    )
    .join(" ");
  return (
    <figure className="docs-live-spark">
      <svg
        viewBox={`0 0 ${w} ${h}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={sparkSummary(points)}
      >
        <polyline points={line} fill="none" />
      </svg>
      <figcaption className="docs-muted">{sparkSummary(points)}</figcaption>
    </figure>
  );
}

/** LiveDialog adds a live block in the editor. */
export function LiveDialog({
  onClose,
  onAdd,
}: {
  onClose: () => void;
  onAdd: (markdown: string) => void;
}) {
  const [kind, setKind] = useState("asset");
  const [ref, setRef] = useState("");
  const [error, setError] = useState("");
  function add() {
    const r = ref.trim();
    if (!/^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$/.test(r))
      return setError(
        "Enter the item's ID: letters, digits, dots, colons, dashes and underscores.",
      );
    onAdd(liveSource(kind, r));
  }
  return (
    <Modal title="Add Live Block" onClose={onClose}>
      <ErrorBox error={error} />
      <p className="help-text">
        A live block shows current data from WeManageIt. Each reader sees it
        with their own rights; people who may not see the item see “Not
        Available”. Live blocks never appear on public sites.
      </p>
      <Field label="Kind">
        <select value={kind} onChange={(e) => setKind(e.target.value)}>
          {Object.entries(liveKinds).map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="ID"
        hint="The item's ID or key, as in its address, such as the part after #runbook/ or #monitor/."
      >
        <input
          value={ref}
          maxLength={128}
          onChange={(e) => setRef(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && add()}
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button type="button" className="primary" onClick={add}>
          Add Live Block
        </button>
      </div>
    </Modal>
  );
}

export const liveTool = { id: "live", label: "Live Block", Icon: Activity };

// --- Assets a page is about --------------------------------------------------

/** PageAssets lists the assets a page is linked to, under its facts. */
export function PageAssets({ page, version }: { page: Page; version: number }) {
  const [list, setList] = useState<PageService[]>([]);
  useEffect(() => {
    api<PageService[]>(`/docs/pages/${page.id}/services`)
      .then(setList)
      .catch(() => setList([]));
  }, [page.id, version]);
  if (!list.length) return null;
  return (
    <p className="docs-meta docs-assets">
      About:{" "}
      {list.map((s, i) => (
        <span key={s.assetId}>
          {i > 0 && ", "}
          {s.available ? (
            <a href={assetHash(s.assetId)}>{s.name}</a>
          ) : (
            <span className="docs-muted">Not available</span>
          )}
        </span>
      ))}
    </p>
  );
}

/** AssetsDialog links a page to Inventory assets and unlinks it. */
export function AssetsDialog({
  page,
  canEdit,
  onClose,
}: {
  page: Page;
  canEdit: boolean;
  onClose: () => void;
}) {
  const [list, setList] = useState<PageService[] | null>(null);
  const [q, setQ] = useState("");
  const [found, setFound] = useState<InventoryPage["items"]>([]);
  const [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<PageService[]>(`/docs/pages/${page.id}/services`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page.id]);
  async function find() {
    if (!q.trim()) return;
    try {
      const r = await api<InventoryPage>(
        `/inventory/assets?limit=10&q=${encodeURIComponent(q.trim())}`,
      );
      setFound(r.items);
      setError(r.items.length ? "" : "No assets match.");
    } catch (e) {
      setError(message(e));
    }
  }
  async function link(assetId: string) {
    try {
      await api(`/docs/pages/${page.id}/services`, "POST", { assetId });
      setFound([]);
      setQ("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function unlink(assetId: string) {
    try {
      await api(
        `/docs/pages/${page.id}/services/${encodeURIComponent(assetId)}`,
        "DELETE",
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Linked Assets" onClose={onClose}>
      <ErrorBox error={error} />
      <p className="help-text">
        The page shows on each linked asset's detail page in Inventory, to
        people who may read both.
      </p>
      {list && list.length === 0 && (
        <p className="docs-muted">This page is not linked to any asset.</p>
      )}
      <ul className="docs-asset-list">
        {list?.map((s) => (
          <li key={s.assetId}>
            {s.available ? (
              <a href={assetHash(s.assetId)}>{s.name}</a>
            ) : (
              <span className="docs-muted">Not available</span>
            )}
            {canEdit && (
              <button
                type="button"
                className="icon-button"
                aria-label={`Unlink ${s.name || "this asset"}`}
                title="Unlink"
                onClick={() => void unlink(s.assetId)}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </li>
        ))}
      </ul>
      {canEdit && (
        <>
          <div className="docs-inline">
            <Field label="Find an Asset">
              <input
                value={q}
                onChange={(e) => setQ(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && void find()}
              />
            </Field>
            <button type="button" onClick={() => void find()}>
              <Search size={14} aria-hidden="true" /> Find
            </button>
          </div>
          {found.length > 0 && (
            <ul className="docs-asset-list">
              {found.map((a) => (
                <li key={a.id}>
                  <span>
                    {a.name} <span className="docs-muted">{a.kind}</span>
                  </span>
                  <button type="button" onClick={() => void link(a.id)}>
                    Link
                  </button>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

/** AssetDocs lists, on an asset's page, the Docs pages linked to it. */
export function AssetDocs({ assetId }: { assetId: string }) {
  const [pages, setPages] = useState<LinkedPage[] | null>(null);
  useEffect(() => {
    api<LinkedPage[]>(`/docs/services/${encodeURIComponent(assetId)}/pages`)
      .then(setPages)
      .catch(() => setPages([]));
  }, [assetId]);
  if (pages === null) return null;
  return (
    <section className="panel" aria-label="Docs Pages">
      <h2>Docs Pages</h2>
      {pages.length === 0 ? (
        <p className="muted">
          No Docs pages are linked to this asset. Link one from a page's menu,
          with Linked Assets.
        </p>
      ) : (
        <ul>
          {pages.map((p) => (
            <li key={p.pageId}>
              <a href={docsHash(p.spaceKey, p.path)}>{p.title}</a>{" "}
              <span className="muted small">{p.spaceName}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

// --- A Runbook from a page ---------------------------------------------------

type Workspace = { id: string; name: string };

/** RunbookDialog makes a Runbook draft from a page. */
export function RunbookDialog({
  page,
  onClose,
}: {
  page: Page;
  onClose: () => void;
}) {
  const [name, setName] = useState(page.title);
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspace, setWorkspace] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState<RunbookMade | null>(null);
  useEffect(() => {
    api<Workspace[]>("/workspaces")
      .then(setWorkspaces)
      .catch(() => setWorkspaces([]));
  }, []);
  const steps = useMemo(
    () =>
      page.body
        .split("\n")
        .filter((l) => /^\s*([-*+]|\d{1,9}[.)])\s+\S/.test(l)).length,
    [page.body],
  );
  async function create() {
    setBusy(true);
    setError("");
    try {
      setMade(
        await api<RunbookMade>(`/docs/pages/${page.id}/runbook`, "POST", {
          name: name.trim(),
          workspaceId: workspace,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Runbook From This Page" onClose={onClose}>
      <ErrorBox error={error} />
      {made ? (
        <>
          <Notice state="good">
            <p>
              The Runbook draft is ready. Check its steps, then publish it to
              run it.
            </p>
          </Notice>
          {made.cut.length > 0 && (
            <Notice state="bad">
              <p>A Runbook could not hold everything on this page. Left out:</p>
              <ul>
                {made.cut.map((c) => (
                  <li key={c}>{c}</li>
                ))}
              </ul>
            </Notice>
          )}
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Close
            </button>
            <a
              className="button primary"
              href={`#runbook/${made.runbook.id}/steps`}
            >
              Open Runbook
            </a>
          </div>
        </>
      ) : (
        <>
          <p className="help-text">
            Headings start sections, list items become steps and task items
            become checks. All other text goes into the step it follows; text
            under a heading before any list becomes a step of its own. Nothing
            is left out unless a Runbook cannot hold it, and then you are told
            what. This page has {steps} list {steps === 1 ? "item" : "items"}.
          </p>
          <Field label="Name" required>
            <input
              value={name}
              maxLength={200}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Workspace">
            <select
              value={workspace}
              onChange={(e) => setWorkspace(e.target.value)}
            >
              <option value="">Default Workspace</option>
              {workspaces.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <Button
              className="primary"
              busy={busy}
              onClick={() => void create()}
            >
              Create Runbook
            </Button>
          </div>
        </>
      )}
    </Modal>
  );
}
