// Advertising's Creative Library (#Advertising%20library): every picture,
// video and sound, who made it, where it runs, how it does, and what
// people say about it before it runs (docs/ADVERTISING.md).
import { useEffect, useRef, useState, type MouseEvent } from "react";
import {
  Download,
  Megaphone,
  Shuffle,
  Trophy,
  Upload,
  WandSparkles,
  X,
} from "lucide-react";
import { api } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Modal, SectionTitle, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Status,
  Tabs,
  bytes,
  type Tone,
} from "../../components/workspace";
import {
  campaignStates,
  count,
  listOf,
  many,
  money,
  pageHash,
  sizeName,
} from "./model";
import {
  EditDialog,
  Media,
  Pick,
  Said,
  Segments,
  Text,
  Thumb,
  Tick,
  changed,
  fileOf,
  maxAge,
  mediaTypes,
  sendFile,
  useAddress,
  useMe,
  useSearch,
  useWork,
} from "./parts";
import type {
  AdRow,
  Asset,
  AssetEvent,
  Brand,
  Bundle,
  Details,
  Library,
  Product,
  Review,
  ReviewState,
  ZipResult,
} from "./types";
import "./advertising.css";

export type Rows<T> = {
  since: string;
  until: string;
  total: number;
  rows: T[];
};

const sources: Record<Asset["source"], string> = {
  made: "Made Here",
  uploaded: "Uploaded",
  imported: "From a Network",
  saved: "Saved by Hand",
};
const kindWord = { image: "Image", video: "Video", audio: "Sound" };

export const reviewWords: Record<ReviewState, [Tone, string]> = {
  none: ["neutral", "Not Reviewed"],
  asked: ["warn", "Waiting for a Review"],
  approved: ["good", "Approved"],
  changes: ["bad", "Changes Asked"],
};

/** ranText says what the ads with a picture did, in one currency. */
function ranText(ads: AdRow[]) {
  const spent = ads.filter((a) => a.spend > 0);
  if (!ads.length) return "Not used yet";
  if (!spent.length) return `In ${many(ads.length, "ad")}`;
  if (new Set(spent.map((a) => a.currency)).size > 1)
    return `In ${many(ads.length, "ad")}, several currencies`;
  const sum = (k: "spend" | "results" | "clicks") =>
      spent.reduce((n, a) => n + a[k], 0),
    spend = sum("spend");
  if (sum("results") > 0)
    return `${money(spend / sum("results"), spent[0].currency)} a result`;
  if (sum("clicks") > 0)
    return `${money(spend / sum("clicks"), spent[0].currency)} a click`;
  return `${money(spend, spent[0].currency)} spent`;
}

function stateOf(b: Bundle, ads: AdRow[]): [Tone, string] {
  if (b.assets[0].archivedAt) return ["neutral", "Archived"];
  const best = (["running", "attention", "review", "paused"] as const).find(
    (s) => ads.some((a) => a.state === s),
  );
  if (best) return campaignStates[best];
  return b.assets.some((a) => a.winner)
    ? ["good", "Winner"]
    : ["neutral", "Not in Use"];
}

const adsOf = (ads: AdRow[], b: Bundle) =>
  ads.filter((a) => b.assets.some((x) => x.id === a.assetId));

export default function AdvertisingLibrary() {
  const at = useAddress("library"),
    me = useMe(),
    work = useWork();
  const [term, search, setTerm] = useSearch(),
    [source, setSource] = useState(""),
    [kind, setKind] = useState(""),
    [maker, setMaker] = useState(""),
    [sort, setSort] = useState("newest"),
    [only, setOnly] = useState(""),
    [view, setView] = useState<"grid" | "list">("grid"),
    [limit, setLimit] = useState(24),
    [picked, setPicked] = useState<string[]>([]);
  const file = useRef<HTMLInputElement>(null);
  const q = new URLSearchParams({ limit: String(limit), sort });
  if (search) q.set("q", search);
  if (source) q.set("source", source);
  if (kind) q.set("kind", kind);
  if (maker) q.set("maker", maker);
  if (only) q.set(only, "true");
  // Insights opens the ads of a pattern.
  const chosen = at.get("ids");
  if (chosen) q.set("ids", chosen);
  const read = useList<Library>("/advertising/library?" + q, {
    maxAge,
    keep: "advertising-library",
    isEmpty: (d) => d.bundles.length === 0,
  });
  const lib = read.data,
    bundles = lib?.bundles ?? [];
  const ids = bundles.flatMap((b) => b.assets.map((a) => a.id));
  const used = useList<Rows<AdRow>>(
    ids.length
      ? "/advertising/ads?" +
          new URLSearchParams({
            days: "90",
            state: "all",
            limit: "200",
            assets: ids.join(","),
          })
      : null,
    { maxAge, keep: "advertising-library-ads", isEmpty: () => false },
  );
  const ads = used.data?.rows ?? [];
  const filtered = !!(search || source || kind || maker || only || chosen);
  const open = at.get("asset");

  const upload = async (list: FileList) => {
    let done = 0,
      skipped = 0;
    await work.run(async () => {
      for (const f of Array.from(list)) {
        if (/\.zip$/i.test(f.name)) {
          const r = await api<ZipResult>(
            "/advertising/library/uploads/zip",
            "POST",
            f,
          );
          done += r.assets.length;
          skipped += r.skipped.length;
        } else {
          await sendFile(f, { name: f.name });
          done++;
        }
      }
    }, `Uploaded.`);
    if (skipped)
      work.setError(
        `${many(done, "file")} uploaded. ${many(skipped, "file")} in the zip could not be used.`,
      );
  };
  const shelve = (archived: boolean, list: string[], name: string) =>
    work.run(
      () =>
        api("/advertising/library/archive", "POST", { ids: list, archived }),
      `${name} ${archived ? "archived" : "restored"}.`,
    );
  const idsOf = (key: string) =>
    bundles.find((b) => b.key === key)?.assets.map((a) => a.id) ?? [];

  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Creative Library"
        description="Every picture and video, who made it, where it runs and how it does."
        action={
          me.may("creator") && (
            <div className="ad-actions">
              <button
                type="button"
                disabled={work.busy}
                onClick={() => file.current?.click()}
              >
                <Upload size={16} aria-hidden="true" />
                {work.busy ? "Uploading…" : "Upload"}
              </button>
              <a className="button primary" href={pageHash("create")}>
                <WandSparkles size={16} aria-hidden="true" />
                Create Ads
              </a>
            </div>
          )
        }
      />
      <input
        ref={file}
        type="file"
        hidden
        multiple
        accept={Object.values(mediaTypes).join(",") + ",.zip"}
        onChange={(e) => {
          if (e.target.files?.length) void upload(e.target.files);
          e.target.value = "";
        }}
      />
      <Said {...work} />
      <div className={open ? "ad-with-sheet" : undefined}>
        <div>
          <div className="ad-bar" role="group" aria-label="Filter the library">
            <label className="ad-grow">
              <span>Search</span>
              <input
                type="search"
                maxLength={200}
                value={term}
                placeholder="Names, tags or what is in the picture"
                onChange={(e) => setTerm(e.target.value)}
              />
            </label>
            <label>
              <span>Source</span>
              <select
                value={source}
                onChange={(e) => setSource(e.target.value)}
              >
                <option value="">Any Source</option>
                {Object.entries(sources).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </label>
            <label>
              <span>Kind</span>
              <select value={kind} onChange={(e) => setKind(e.target.value)}>
                <option value="">Any Kind</option>
                <option value="image">Images</option>
                <option value="video">Videos</option>
                <option value="audio">Sounds</option>
              </select>
            </label>
            <label>
              <span>Maker</span>
              <select value={maker} onChange={(e) => setMaker(e.target.value)}>
                <option value="">Any Maker</option>
                {(lib?.makers ?? []).map((m) => (
                  <option key={m}>{m}</option>
                ))}
              </select>
            </label>
            <label>
              <span>Show</span>
              <select value={only} onChange={(e) => setOnly(e.target.value)}>
                <option value="">Everything in Use or Ready</option>
                <option value="winner">Winners</option>
                <option value="archived">Archived</option>
              </select>
            </label>
            <label>
              <span>Order</span>
              <select value={sort} onChange={(e) => setSort(e.target.value)}>
                <option value="newest">Newest</option>
                <option value="oldest">Oldest</option>
                <option value="name">Name</option>
              </select>
            </label>
            <Segments
              label="View"
              value={view}
              onChange={setView}
              options={[
                ["grid", "Grid"],
                ["list", "List"],
              ]}
            />
          </div>
          {picked.length > 0 && (
            <div className="ad-chosen" role="status">
              <span>{many(picked.length, "version")} chosen</span>
              <a
                className="button"
                download
                href={
                  "/api/advertising/library/export?ids=" +
                  picked.flatMap(idsOf).join(",")
                }
              >
                Download List
              </a>
              <button
                type="button"
                onClick={async () => {
                  await shelve(
                    only !== "archived",
                    picked.flatMap(idsOf),
                    many(picked.length, "version"),
                  );
                  setPicked([]);
                }}
              >
                {only === "archived" ? "Restore" : "Archive"}
              </button>
              {only === "archived" && (
                <button
                  type="button"
                  className="danger"
                  onClick={async () => {
                    const ids = picked.flatMap(idsOf);
                    if (
                      !(await confirmAction({
                        title: `Delete ${many(ids.length, "file")}?`,
                        body: "They are gone for good, with their details and comments. Ads that already run keep their picture at the network.",
                        confirmLabel: "Delete",
                        danger: true,
                      }))
                    )
                      return;
                    await work.run(
                      async () => {
                        for (const id of ids)
                          await api("/advertising/library/" + id, "DELETE");
                      },
                      `${many(ids.length, "file")} deleted.`,
                    );
                    setPicked([]);
                  }}
                >
                  Delete
                </button>
              )}
              <button type="button" onClick={() => setPicked([])}>
                Clear
              </button>
            </div>
          )}
          <ListState
            read={read}
            loading="Loading the library…"
            empty={
              <Empty
                title={filtered ? "Nothing Matches" : "Your Library Is Empty"}
                action={
                  !filtered && me.may("creator") ? (
                    <a className="button" href={pageHash("create")}>
                      Create Ads
                    </a>
                  ) : undefined
                }
              >
                {filtered
                  ? "Try other words or filters."
                  : "Upload pictures and videos, or make some. Those of your running ads come in by themselves."}
              </Empty>
            }
          >
            {view === "grid" ? (
              <ul className="ad-grid">
                {bundles.map((b) => {
                  const a = b.assets[0],
                    [tone, word] = stateOf(b, adsOf(ads, b));
                  return (
                    <li
                      key={b.key}
                      className={
                        b.assets.some((x) => x.id === open) ? "on" : undefined
                      }
                    >
                      <button
                        type="button"
                        className="ad-card"
                        aria-label={"Open " + a.name}
                        onClick={() => at.set({ asset: a.id })}
                      >
                        <Thumb id={a.id} kind={a.kind} alt="" />
                        <b>{a.name}</b>
                        <small>
                          {kindWord[a.kind]}
                          {b.assets.length > 1 && `, ${b.assets.length} sizes`}
                        </small>
                        <small>{ranText(adsOf(ads, b))}</small>
                      </button>
                      <div className="ad-card-foot">
                        <Status tone={tone}>{word}</Status>
                        <input
                          type="checkbox"
                          aria-label={"Choose " + a.name}
                          checked={picked.includes(b.key)}
                          onChange={(e) =>
                            setPicked(
                              e.target.checked
                                ? [...picked, b.key]
                                : picked.filter((k) => k !== b.key),
                            )
                          }
                        />
                      </div>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <TableWrap label="Creative library" className="ad-table">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Name</th>
                      <th scope="col">Kind</th>
                      <th scope="col">State</th>
                      <th scope="col">How It Does</th>
                      <th scope="col">Made</th>
                    </tr>
                  </thead>
                  <tbody>
                    {bundles.map((b) => {
                      const a = b.assets[0],
                        [tone, word] = stateOf(b, adsOf(ads, b));
                      return (
                        <tr key={b.key}>
                          <th scope="row">
                            <button
                              type="button"
                              className="ad-open"
                              onClick={() => at.set({ asset: a.id })}
                            >
                              <Thumb id={a.id} kind={a.kind} alt="" />
                              {a.name}
                            </button>
                          </th>
                          <td>
                            {kindWord[a.kind]}
                            {b.assets.length > 1 &&
                              `, ${b.assets.length} sizes`}
                          </td>
                          <td>
                            <Status tone={tone}>{word}</Status>
                          </td>
                          <td>{ranText(adsOf(ads, b))}</td>
                          <td>
                            {a.madeBy || "WeManageIt"}
                            <small>
                              <Ago at={a.madeAt} />
                            </small>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </TableWrap>
            )}
            {lib && (
              <div className="ad-under">
                <p className="muted small" role="status">
                  Showing {bundles.length} of {count(lib.total)}. The library
                  holds {bytes(lib.usedBytes)} of {bytes(lib.mostBytes)}.
                </p>
                {lib.total > bundles.length && limit < 200 && (
                  <button
                    type="button"
                    onClick={() => setLimit(Math.min(200, limit + 48))}
                  >
                    Show More
                  </button>
                )}
              </div>
            )}
          </ListState>
        </div>
        {open && (
          <Sheet
            key={open}
            id={open}
            siblings={
              bundles.find((b) => b.assets.some((a) => a.id === open))?.assets
            }
            onOpen={(asset) => at.set({ asset })}
            onClose={() => at.set({ asset: undefined })}
            onArchive={(a) =>
              shelve(!a.archivedAt, [a.id], a.name).then(() => undefined)
            }
            buyer={me.may("buyer")}
            creator={me.may("creator")}
          />
        )}
      </div>
    </>
  );
}

function Sheet({
  id,
  siblings = [],
  onOpen,
  onClose,
  onArchive,
  buyer,
  creator,
}: {
  id: string;
  siblings?: Asset[];
  onOpen: (id: string) => void;
  onClose: () => void;
  onArchive: (a: Asset) => Promise<void>;
  buyer: boolean;
  creator: boolean;
}) {
  const read = useList<Asset>("/advertising/library/" + id, {
    maxAge,
    isEmpty: () => false,
  });
  const a = read.data;
  const [tab, setTab] = useState("details"),
    [editing, setEditing] = useState(false);
  const work = useWork(),
    box = useRef<HTMLElement>(null);
  useEffect(() => {
    box.current?.focus({ preventScroll: true });
    box.current?.scrollIntoView({ block: "nearest" });
  }, []);
  // AI reads the picture in the background.
  const running = a?.analysis === "running";
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(changed, 4000);
    return () => window.clearInterval(t);
  }, [running]);
  return (
    <aside
      className="ad-sheet"
      aria-label="Details"
      tabIndex={-1}
      ref={box}
      onKeyDown={(e) => e.key === "Escape" && !editing && onClose()}
    >
      <header>
        <h2>{a?.name ?? "Details"}</h2>
        <button
          type="button"
          className="icon-button"
          aria-label="Close"
          onClick={onClose}
        >
          <X size={20} />
        </button>
      </header>
      <Said {...work} />
      <ListState read={read} loading="Loading…" empty={null}>
        {a && (
          <>
            {tab !== "review" && <Media asset={a} />}
            {siblings.length > 1 && (
              <div className="segmented" role="group" aria-label="Sizes">
                {siblings.map((s) => (
                  <button
                    key={s.id}
                    type="button"
                    aria-pressed={s.id === id}
                    onClick={() => onOpen(s.id)}
                  >
                    {sizeName(s.sizeName) || `${s.width} × ${s.height}`}
                  </button>
                ))}
              </div>
            )}
            <div className="ad-actions">
              {buyer && a.kind !== "audio" && (
                <a
                  className="button primary"
                  href={pageHash("campaigns", { with: a.id })}
                >
                  <Megaphone size={16} aria-hidden="true" />
                  Use in a Campaign
                </a>
              )}
              {creator && a.kind === "image" && (
                <a
                  className="button"
                  href={pageHash("create", { tab: "remix", winner: a.id })}
                >
                  <Shuffle size={16} aria-hidden="true" />
                  Remix
                </a>
              )}
              <a
                className="button"
                download
                href={fileOf(a.id) + "?download=1"}
              >
                <Download size={16} aria-hidden="true" />
                Download
              </a>
              {a.mayEdit && (
                <RowMenu
                  label={a.name}
                  actions={[
                    {
                      label: a.winner ? "No Longer a Winner" : "Mark as Winner",
                      onSelect: () =>
                        void work.run(() =>
                          api("/advertising/library/" + id, "PATCH", {
                            revision: a.revision,
                            winner: !a.winner,
                          }),
                        ),
                    },
                    {
                      label: "Describe With AI",
                      disabled: a.kind === "audio" || running,
                      reason: running
                        ? "AI is reading it now"
                        : "AI does not read sounds here",
                      onSelect: () =>
                        void work.run(() =>
                          api(`/advertising/library/${id}/analyze`, "POST"),
                        ),
                    },
                    {
                      label: a.archivedAt ? "Restore" : "Archive",
                      onSelect: () => void onArchive(a),
                    },
                    ...(a.archivedAt
                      ? [
                          {
                            label: "Delete",
                            danger: true,
                            onSelect: async () => {
                              if (
                                (await confirmAction({
                                  title: `Delete ${a.name}?`,
                                  body: "Its file, details and comments are gone for good. Ads that already run keep their picture at the network.",
                                  confirmLabel: "Delete",
                                  danger: true,
                                })) &&
                                (await work.run(() =>
                                  api("/advertising/library/" + id, "DELETE"),
                                ))
                              )
                                onClose();
                            },
                          },
                        ]
                      : []),
                  ]}
                />
              )}
            </div>
            <Tabs
              label="About it"
              active={tab}
              onChange={setTab}
              tabs={[
                { id: "details", label: "Details" },
                { id: "results", label: "Results" },
                { id: "review", label: "Review" },
                { id: "history", label: "History" },
              ]}
            >
              {tab === "details" && (
                <About a={a} onEdit={() => setEditing(true)} />
              )}
              {tab === "results" && <Results id={id} />}
              {tab === "review" && <ReviewOf asset={a} may={creator} />}
              {tab === "history" && <History id={id} />}
            </Tabs>
            {editing && <Edit a={a} onClose={() => setEditing(false)} />}
          </>
        )}
      </ListState>
    </aside>
  );
}

const detailWords: [keyof Details, string][] = [
  ["angle", "Angle"],
  ["style", "Style"],
  ["talent", "People"],
  ["gender", "Gender"],
  ["background", "Background"],
  ["composition", "Composition"],
  ["colors", "Colors"],
  ["lighting", "Lighting"],
  ["camera", "Camera"],
];
const read = (v: string) =>
  !v || v === "unknown" ? "Not known" : v.replaceAll("_", " ");

function About({ a, onEdit }: { a: Asset; onEdit: () => void }) {
  const tags = Object.entries(a.tags);
  return (
    <div className="ad-stack">
      <Facts
        items={[
          [
            "Made",
            <>
              {a.madeBy || "WeManageIt"}, {formatDate(a.madeAt)}
            </>,
          ],
          ["Source", sources[a.source]],
          ...(a.width
            ? [
                ["Size", `${a.width} × ${a.height}, ${bytes(a.size)}`] as [
                  string,
                  string,
                ],
              ]
            : [["Size", bytes(a.size)] as [string, string]]),
          ...(a.headline ? [["Headline", a.headline] as [string, string]] : []),
          ...(a.body ? [["Text", a.body] as [string, string]] : []),
          ...(a.kind === "audio"
            ? []
            : detailWords.map(
                ([k, l]) => [l, read(a.details[k])] as [string, string],
              )),
          ["Rights", a.rights || "Not noted"],
          ...(a.notes ? [["Notes", a.notes] as [string, string]] : []),
        ]}
      />
      {a.winner && (
        <p>
          <Trophy size={16} aria-hidden="true" /> A winner
          {a.category && `, ${a.category}`}
        </p>
      )}
      {tags.length > 0 && (
        <div className="tags" aria-label="Tags">
          {tags.map(([k, v]) => (
            <span key={k}>{v ? `${k}: ${v}` : k}</span>
          ))}
        </div>
      )}
      {a.kind !== "audio" && (
        <p className="muted small">
          {
            {
              none: "Nobody has described it yet. AI can, from the menu above.",
              running: "AI is reading it now.",
              ready: `AI suggested these details. Correct what is wrong.`,
              checked: "A person checked these details.",
              failed: "AI could not read it: " + a.analysisError,
            }[a.analysis]
          }
        </p>
      )}
      {a.mayEdit && (
        <div>
          <button type="button" onClick={onEdit}>
            Edit Details
          </button>
        </div>
      )}
    </div>
  );
}

const talents: [string, string][] = [
  ["unknown", "Not Known"],
  ["none", "None"],
  ["single_presenter", "One Person"],
  ["multiple_presenters", "Several People"],
  ["voiceover", "Only a Voice"],
  ["animated", "Animated"],
];

function Edit({ a, onClose }: { a: Asset; onClose: () => void }) {
  const brands = useList<Brand[]>("/advertising/brands", { maxAge }).data ?? [],
    products =
      useList<Product[]>("/advertising/products", { maxAge }).data ?? [];
  const [tags, setTags] = useState(
    Object.entries(a.tags)
      .map(([k, v]) => (v ? `${k}: ${v}` : k))
      .join(", "),
  );
  return (
    <EditDialog
      title={"Edit " + a.name}
      medium
      start={a}
      onClose={onClose}
      save={(v) =>
        api("/advertising/library/" + a.id, "PATCH", {
          revision: a.revision,
          name: v.name,
          brandId: v.brandId,
          productId: v.productId,
          headline: v.headline,
          body: v.body,
          button: v.button,
          category: v.category,
          notes: v.notes,
          rights: v.rights,
          winner: v.winner,
          ...(a.kind === "audio" ? {} : { details: v.details }),
          tags: Object.fromEntries(
            listOf(tags).map((t) => {
              const [k, ...rest] = t.split(":");
              return [k.trim(), rest.join(":").trim()];
            }),
          ),
        })
      }
    >
      {(v, set) => {
        const detail = (k: keyof Details) => (value: string) =>
          set({ details: { ...v.details, [k]: value } });
        return (
          <>
            <Text
              label="Name"
              required
              max={200}
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <div className="form-grid">
              <Pick
                label="Brand"
                value={v.brandId}
                onChange={(brandId) => set({ brandId })}
                options={[
                  ["", "None"],
                  ...brands.map((b) => [b.id, b.name] as const),
                ]}
              />
              <Pick
                label="Product"
                value={v.productId}
                onChange={(productId) => set({ productId })}
                options={[
                  ["", "None"],
                  ...products.map((p) => [p.id, p.name] as const),
                ]}
              />
              <Text
                label="Headline"
                max={500}
                value={v.headline}
                onChange={(headline) => set({ headline })}
              />
              <Text
                label="Button"
                max={80}
                value={v.button}
                onChange={(button) => set({ button })}
              />
            </div>
            <Text
              label="Text"
              rows={3}
              max={4000}
              value={v.body}
              onChange={(body) => set({ body })}
            />
            {a.kind !== "audio" && (
              <fieldset>
                <legend>What It Shows</legend>
                <div className="form-grid">
                  {detailWords.map(([k, label]) =>
                    k === "talent" ? (
                      <Pick
                        key={k}
                        label={label}
                        value={v.details.talent}
                        options={talents}
                        onChange={detail(k)}
                      />
                    ) : k === "gender" ? (
                      <Pick
                        key={k}
                        label={label}
                        value={v.details.gender}
                        onChange={detail(k)}
                        options={[
                          ["", "Not Known"],
                          ["female", "Women"],
                          ["male", "Men"],
                          ["mixed", "Mixed"],
                          ["nonbinary", "Nonbinary"],
                        ]}
                      />
                    ) : (
                      <Text
                        key={k}
                        label={label}
                        value={v.details[k] === "unknown" ? "" : v.details[k]}
                        onChange={detail(k)}
                      />
                    ),
                  )}
                </div>
              </fieldset>
            )}
            <Text
              label="Tags"
              max={2000}
              value={tags}
              onChange={setTags}
              hint="With commas between them. A tag may have a value, such as season: winter."
            />
            <Text
              label="Rights"
              value={v.rights}
              onChange={(rights) => set({ rights })}
              hint="Whose work it is, and until when you may use it."
            />
            <Tick
              label="A winner, whose structure is worth using again"
              checked={v.winner}
              onChange={(winner) => set({ winner })}
            />
            {v.winner && (
              <Text
                label="Winner Group"
                max={80}
                value={v.category}
                onChange={(category) => set({ category })}
              />
            )}
            <Text
              label="Notes"
              rows={2}
              max={4000}
              value={v.notes}
              onChange={(notes) => set({ notes })}
            />
          </>
        );
      }}
    </EditDialog>
  );
}

function Results({ id }: { id: string }) {
  const read = useList<Rows<AdRow>>(
    `/advertising/ads?days=90&state=all&limit=200&assets=${id}`,
    { maxAge, isEmpty: (d) => d.rows.length === 0 },
  );
  return (
    <ListState
      read={read}
      loading="Loading results…"
      empty={
        <Empty title="Not in an Ad Yet">
          Results show once an ad with it has run.
        </Empty>
      }
    >
      <TableWrap label="Ads with it" className="ad-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Ad</th>
              <th scope="col" className="num">
                Spend
              </th>
              <th scope="col" className="num">
                Cost per Result
              </th>
            </tr>
          </thead>
          <tbody>
            {(read.data?.rows ?? []).map((x) => (
              <tr key={x.accountId + x.id}>
                <th scope="row">
                  {x.name}
                  <small>
                    {x.campaign}, {campaignStates[x.state][1]}
                  </small>
                </th>
                <td className="num">{money(x.spend, x.currency)}</td>
                <td className="num">
                  {x.costPerResult === null
                    ? "No results"
                    : money(x.costPerResult, x.currency)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted small">The last 90 days.</p>
    </ListState>
  );
}

function History({ id }: { id: string }) {
  const read = useList<AssetEvent[]>(`/advertising/library/${id}/history`, {
    maxAge,
  });
  return (
    <ListState
      read={read}
      loading="Loading history…"
      empty={<p className="muted">Nothing yet.</p>}
    >
      <ul className="ad-lines">
        {(read.data ?? []).map((e, i) => (
          <li key={i}>
            <b>{e.action}</b>
            <small>
              {e.who || "WeManageIt"}, <Ago at={e.at} />
              {Object.keys(e.change ?? {}).length > 0 &&
                `. Changed ${Object.keys(e.change).join(", ")}`}
            </small>
          </li>
        ))}
      </ul>
    </ListState>
  );
}

type Project = {
  id: string;
  name: string;
  issueTypeIds: string[];
  can: string[];
};
type IssueType = { id: string; name: string; level: number; archived: boolean };

// ReviewOf is where people say what to change, on the spot of the picture
// it is about, and a comment can become a task in Work.
function ReviewOf({ asset: a, may }: { asset: Asset; may: boolean }) {
  const path = `/advertising/library/${a.id}`;
  const review = useList<Review>(path + "/review", {
    maxAge,
    isEmpty: () => false,
  });
  const v = review.data,
    work = useWork();
  const [spot, setSpot] = useState<{ x: number; y: number } | null>(null),
    [text, setText] = useState(""),
    [asking, setAsking] = useState<ReviewState | null>(null),
    [task, setTask] = useState<Review["comments"][number] | null>(null);
  const place = (e: MouseEvent<HTMLElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    if (e.detail === 0) return;
    setSpot({
      x: Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)),
      y: Math.min(1, Math.max(0, (e.clientY - r.top) / r.height)),
    });
  };
  const [tone, word] = reviewWords[v?.state ?? "none"];
  const pins = (v?.comments ?? []).filter((c) => c.x !== null);
  return (
    <ListState read={review} loading="Loading the review…" empty={null}>
      <Said {...work} />
      <div className="ad-stack">
        {a.kind === "image" ? (
          <div className="ad-pins">
            <button
              type="button"
              className="ad-pins-ground"
              aria-label="Choose a spot for your comment, with a pointer"
              onClick={place}
            >
              <img src={fileOf(a.id)} alt={a.name} />
            </button>
            {pins.map((c, i) => (
              <span
                key={c.id}
                className={"ad-pin" + (c.doneBy ? " done" : "")}
                style={{ left: c.x! * 100 + "%", top: c.y! * 100 + "%" }}
                aria-hidden="true"
              >
                {i + 1}
              </span>
            ))}
            {spot && (
              <span
                className="ad-pin new"
                style={{ left: spot.x * 100 + "%", top: spot.y * 100 + "%" }}
                aria-hidden="true"
              >
                +
              </span>
            )}
          </div>
        ) : (
          <Media asset={a} />
        )}
        <div className="ad-actions">
          <Status tone={tone}>{word}</Status>
          {may && v?.state !== "asked" && (
            <button type="button" onClick={() => setAsking("asked")}>
              Ask for a Review
            </button>
          )}
          {may && v?.state === "asked" && (
            <>
              <button type="button" onClick={() => setAsking("approved")}>
                Approve
              </button>
              <button type="button" onClick={() => setAsking("changes")}>
                Ask for Changes
              </button>
            </>
          )}
        </div>
        {v?.at && v.state !== "none" && (
          <p className="muted small">
            {v.by}, <Ago at={v.at} />
            {v.note && ": " + v.note}
          </p>
        )}
        <ul className="ad-lines">
          {(v?.comments ?? []).map((c) => (
            <li key={c.id}>
              <p className={c.doneBy ? "ad-done" : undefined}>
                {c.x !== null && <b>{pins.indexOf(c) + 1}. </b>}
                {c.text}
              </p>
              <small>
                {c.by}, <Ago at={c.at} />
                {c.doneBy && `. Settled by ${c.doneBy}`}
                {c.task && (
                  <>
                    . <a href={"#work/" + c.task}>{c.task}</a>
                  </>
                )}
              </small>
              <div className="row-actions">
                {may && (
                  <button
                    type="button"
                    onClick={() =>
                      void work.run(() =>
                        api(`${path}/comments/${c.id}`, "PATCH", {
                          done: !c.doneBy,
                        }),
                      )
                    }
                  >
                    {c.doneBy ? "Open Again" : "Settle"}
                  </button>
                )}
                {may && !c.task && (
                  <button type="button" onClick={() => setTask(c)}>
                    Make a Task
                  </button>
                )}
                {c.mine && (
                  <button
                    type="button"
                    onClick={() =>
                      void work.run(() =>
                        api(`${path}/comments/${c.id}`, "DELETE"),
                      )
                    }
                  >
                    Remove
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            if (
              await work.run(() =>
                api(`${path}/comments`, "POST", {
                  text,
                  x: spot?.x ?? null,
                  y: spot?.y ?? null,
                }),
              )
            ) {
              setText("");
              setSpot(null);
            }
          }}
        >
          <Text
            label="Comment"
            rows={2}
            max={5000}
            required
            value={text}
            onChange={setText}
            hint={
              a.kind === "image"
                ? spot
                  ? "It points at the spot you chose."
                  : "Click the picture first to point at a spot."
                : undefined
            }
          />
          <button type="submit" disabled={work.busy}>
            Add Comment
          </button>
        </form>
      </div>
      {asking && (
        <EditDialog
          title={
            {
              asked: "Ask for a Review",
              approved: "Approve It",
              changes: "Ask for Changes",
              none: "",
            }[asking]
          }
          saveLabel={
            { asked: "Ask", approved: "Approve", changes: "Ask", none: "" }[
              asking
            ]
          }
          start={{ note: "" }}
          save={(x) =>
            api(path + "/review", "PUT", { state: asking, note: x.note })
          }
          onClose={() => setAsking(null)}
        >
          {(x, set) => (
            <Text
              label="Note"
              rows={3}
              max={1000}
              value={x.note}
              onChange={(note) => set({ note })}
            />
          )}
        </EditDialog>
      )}
      {task && (
        <TaskDialog asset={a} comment={task} onClose={() => setTask(null)} />
      )}
    </ListState>
  );
}

function TaskDialog({
  asset: a,
  comment: c,
  onClose,
}: {
  asset: Asset;
  comment: Review["comments"][number];
  onClose: () => void;
}) {
  const read = useList<Project[]>("/work/projects", {
      isEmpty: (l) => !l.some((p) => p.can.includes("create")),
    }),
    types = useList<IssueType[]>("/work/issue-types");
  const projects = (read.data ?? []).filter((p) => p.can.includes("create"));
  if (read.phase === "empty" || read.phase === "error")
    return (
      <Modal title="Make a Task in Work" onClose={onClose}>
        <Empty title="No Project to Put It In">
          You need a project in Work where you may add issues.
        </Empty>
      </Modal>
    );
  return (
    <EditDialog
      title="Make a Task in Work"
      saveLabel="Make Task"
      start={{
        project: "",
        summary: `${a.name}: ${c.text.split("\n")[0]}`.slice(0, 200),
      }}
      onClose={onClose}
      save={async (v) => {
        const project = projects.find((p) => p.id === v.project);
        const usable = (types.data ?? []).filter(
          (t) =>
            t.level === 0 &&
            !t.archived &&
            project?.issueTypeIds.includes(t.id),
        );
        const type = usable.find((t) => /task/i.test(t.name)) ?? usable[0];
        if (!project || !type)
          throw new Error("Choose a project that has tasks");
        const made = await api<{ key: string }>("/work/issues", "POST", {
          projectId: project.id,
          typeId: type.id,
          summary: v.summary,
          description: `${c.text}\n\n${c.by} said this about [${a.name}](${pageHash("library", { asset: a.id })}).`,
        });
        await api(`/advertising/library/${a.id}/comments/${c.id}`, "PATCH", {
          task: made.key,
        });
      }}
    >
      {(v, set) => (
        <>
          <Pick
            label="Project"
            required
            value={v.project}
            onChange={(project) => set({ project })}
            options={[
              ["", "Choose a project"],
              ...projects.map((p) => [p.id, p.name] as const),
            ]}
          />
          <Text
            label="Title"
            required
            max={200}
            value={v.summary}
            onChange={(summary) => set({ summary })}
          />
        </>
      )}
    </EditDialog>
  );
}
