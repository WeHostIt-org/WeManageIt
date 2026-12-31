// Advertising's Create Ads (#Advertising%20create): pictures and texts from
// a brand, a winner's structure used again, video ads, and the styles and
// prompts behind them (docs/ADVERTISING.md).
import { useEffect, useState, type FormEvent } from "react";
import {
  Images,
  Megaphone,
  Pencil,
  Plus,
  RefreshCw,
  Sparkles,
  WandSparkles,
} from "lucide-react";
import { api } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import {
  Empty,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Facts, Panel, Status, Tabs } from "../../components/workspace";
import { many, money, pageHash, sizeName } from "./model";
import {
  AssetPicker,
  EditDialog,
  Media,
  Pick,
  Said,
  Text,
  Thumb,
  Tick,
  Whole,
  blank,
  maxAge,
  removeKept,
  saveKept,
  useAddress,
  useMe,
  useWork,
} from "./parts";
import type {
  Asset,
  Blueprint,
  Brand,
  Brief,
  Catalog,
  Concept,
  Copy,
  CopyList,
  Drawing,
  FieldText,
  Product,
  Profile,
  Prompt,
  Style,
} from "./types";
import type { Rows } from "./Library";
import type { AdRow } from "./types";
import VideoAds from "./VideoAds";
import "./advertising.css";

const tabs = [
  { id: "image", label: "Image Ads" },
  { id: "remix", label: "Ad Remix" },
  { id: "video", label: "Video Ads" },
  { id: "styles", label: "Styles" },
  { id: "prompts", label: "Prompts" },
];

export const emptyBrief: Brief = {
  brandId: "",
  productId: "",
  profileId: "",
  styleId: "",
  winnerId: "",
  offer: "",
  urgency: "",
  message: "",
  mood: "",
  camera: "",
  promptId: "",
};

/** useShelves is what a brief chooses from. */
export function useShelves() {
  return {
    brands: useList<Brand[]>("/advertising/brands", { maxAge }),
    products:
      useList<Product[]>("/advertising/products", { maxAge }).data ?? [],
    profiles:
      useList<Profile[]>("/advertising/profiles", { maxAge }).data ?? [],
    catalog: useList<Catalog>("/advertising/create/catalog", {
      maxAge,
      isEmpty: () => false,
    }).data,
  };
}

export default function AdvertisingCreate() {
  const at = useAddress("create"),
    me = useMe();
  const tab = tabs.some((t) => t.id === at.get("tab"))
    ? at.get("tab")
    : "image";
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Create Ads"
        description="Pictures and texts from your brand. Everything lands in the Creative Library."
      />
      {me.known && !me.may("creator") ? (
        <Empty title="Making Ads Needs Creator Access">
          Ask someone who manages Advertising for the Creator level on an ad
          account.
        </Empty>
      ) : (
        <Tabs
          label="Ways to make ads"
          tabs={tabs}
          active={tab}
          onChange={(id) =>
            at.set({ tab: id === "image" ? undefined : id, winner: undefined })
          }
        >
          {tab === "image" && <ImageAds style={at.get("style")} />}
          {tab === "remix" && (
            <Remix
              key={at.get("winner")}
              winner={at.get("winner")}
              onWinner={(winner) => at.set({ winner })}
            />
          )}
          {tab === "video" && (
            <VideoAds
              open={at.get("video")}
              onOpen={(video) => at.set({ video })}
            />
          )}
          {tab === "styles" && (
            <Styles onUse={(style) => at.set({ tab: undefined, style })} />
          )}
          {tab === "prompts" && <Prompts />}
        </Tabs>
      )}
    </>
  );
}

/** NeedsBrand shows until there is a brand to make ads for. */
export function NeedsBrand() {
  return (
    <Empty
      title="Add Your First Brand"
      action={
        <a className="button primary" href={pageHash("brands")}>
          Add a Brand
        </a>
      }
    >
      Its colors, voice and products shape every ad made here.
    </Empty>
  );
}

/** BriefForm is what an ad is about and who it speaks to. */
export function BriefForm({
  brief: b,
  set,
  shelves: s,
}: {
  brief: Brief;
  set: (change: Partial<Brief>) => void;
  shelves: ReturnType<typeof useShelves>;
}) {
  return (
    <>
      <div className="form-grid">
        <Pick
          label="Brand"
          required
          value={b.brandId}
          onChange={(brandId) => set({ brandId, productId: "" })}
          options={[
            ...(b.brandId ? [] : [["", "Choose a brand"] as const]),
            ...(s.brands.data ?? []).map((x) => [x.id, x.name] as const),
          ]}
        />
        <Pick
          label="Product"
          value={b.productId}
          onChange={(productId) => set({ productId })}
          options={[
            ["", "The Brand Itself"],
            ...s.products
              .filter((p) => p.brandId === b.brandId)
              .map((p) => [p.id, p.name] as const),
          ]}
        />
      </div>
      <Pick
        label="Who It Is For"
        value={b.profileId}
        onChange={(profileId) => set({ profileId })}
        options={[
          ["", "Everyone"],
          ...s.profiles
            .filter((p) => !p.brands.length || p.brands.includes(b.brandId))
            .map((p) => [p.id, p.name] as const),
        ]}
      />
      <Text
        label="Offer"
        value={b.offer}
        max={2000}
        onChange={(offer) => set({ offer })}
      />
      <Text
        label="What to Say"
        rows={2}
        max={2000}
        value={b.message}
        onChange={(message) => set({ message })}
      />
    </>
  );
}

const firstBrand = (brands?: Brand[]) =>
  brands?.length === 1 ? brands[0].id : "";

/** ModelPick chooses what makes the pictures, with what each costs. */
function ModelPick({
  catalog: c,
  value,
  onChange,
}: {
  catalog: Catalog;
  value: string;
  onChange: (value: string) => void;
}) {
  const usable = c.makers.filter((m) => m.usable);
  if (!usable.length)
    return (
      <p className="notice">
        No AI provider of yours makes pictures.{" "}
        {c.makers.find((m) => m.why)?.why}{" "}
        <a href="#AI%20providers">Open Providers</a>
      </p>
    );
  return (
    <Pick
      label="Made With"
      required
      value={value}
      onChange={onChange}
      options={[
        ...(value ? [] : [["", "Choose a model"] as const]),
        ...usable.flatMap((m) =>
          m.models.map(
            (x) =>
              [m.provider + "/" + x.model, `${m.title}: ${x.model}`] as const,
          ),
        ),
      ]}
    />
  );
}

const firstModel = (c?: Catalog) => {
  const m = c?.makers.find((m) => m.usable && m.models.length);
  return m ? m.provider + "/" + m.models[0].model : "";
};

function costOf(c: Catalog | undefined, model: string, pictures: number) {
  const each = c?.makers
    .flatMap((m) =>
      m.models.map((x) => [m.provider + "/" + x.model, x] as const),
    )
    .find(([id]) => id === model)?.[1].micros;
  return each ? `, about ${money(each * pictures, "USD")}` : "";
}

const splitModel = (model: string) => {
  const i = model.indexOf("/");
  return { provider: model.slice(0, i), model: model.slice(i + 1) };
};

function Shapes({
  catalog,
  value,
  onChange,
}: {
  catalog: Catalog;
  value: string[];
  onChange: (shapes: string[]) => void;
}) {
  return (
    <fieldset className="ad-shapes">
      <legend>Sizes</legend>
      {catalog.shapes.map((s) => {
        const on = value.includes(s.id);
        return (
          <button
            key={s.id}
            type="button"
            aria-pressed={on}
            onClick={() =>
              onChange(on ? value.filter((x) => x !== s.id) : [...value, s.id])
            }
          >
            {s.name} {s.ratio}
          </button>
        );
      })}
    </fieldset>
  );
}

function ImageAds({ style }: { style: string }) {
  const shelves = useShelves(),
    c = shelves.catalog,
    work = useWork();
  const [brief, setBrief] = useState<Brief>({ ...emptyBrief, styleId: style }),
    [amount, setAmount] = useState(4),
    [shapes, setShapes] = useState(["square", "feed", "story"]),
    [model, setModel] = useState(""),
    [usePictures, setUsePictures] = useState(false),
    [copies, setCopies] = useState<Copy[]>([]),
    [current, setCurrent] = useState(""),
    [choosing, setChoosing] = useState(false);
  const b = {
    ...brief,
    brandId: brief.brandId || firstBrand(shelves.brands.data),
  };
  const set = (change: Partial<Brief>) =>
    setBrief((now) => ({ ...now, ...change }));
  const made = model || firstModel(c);
  const runs = useList<Drawing[]>("/advertising/create/runs", { maxAge });
  const run = current || runs.data?.[0]?.id || "";
  const product = shelves.products.find((p) => p.id === b.productId);
  const winners = c?.styles ?? [];
  const chosen = winners.find((s) => s.id === b.styleId);
  const pictures = amount * shapes.length;
  const prompts = (c?.prompts ?? []).filter((p) => p.use === "copy");

  const draw = async (texts: Copy[], versions = amount) => {
    const start = await api<Drawing>("/advertising/create/runs", "POST", {
      ...b,
      copies: texts,
      count: versions,
      shapes,
      ...splitModel(made),
      prompt: "",
      usePictures: usePictures && !!product?.pictures.length,
    });
    setCurrent(start.id);
  };

  return (
    <ListState
      read={shelves.brands}
      loading="Loading brands…"
      empty={<NeedsBrand />}
    >
      <div className="ad-work">
        <Panel title="Brief">
          <form
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void work.run(() => draw(copies));
            }}
          >
            <BriefForm brief={b} set={set} shelves={shelves} />
            <Field label="Style" hint={chosen?.why}>
              <button
                type="button"
                className="ad-style-now"
                onClick={() => setChoosing(true)}
              >
                {chosen ? chosen.name : "Let AI Choose"}
              </button>
            </Field>
            {chosen?.caution && (
              <p>
                <Status tone="warn">{chosen.caution}</Status>
              </p>
            )}
            {c && (
              <>
                <div className="form-grid">
                  <Pick
                    label="Mood"
                    value={b.mood}
                    onChange={(mood) => set({ mood })}
                    options={[
                      ["", "As the Style Says"],
                      ...c.moods.map((m) => [m, m] as const),
                    ]}
                  />
                  <Pick
                    label="Camera"
                    value={b.camera}
                    onChange={(camera) => set({ camera })}
                    options={[
                      ["", "As the Style Says"],
                      ...c.cameras.map((m) => [m, m] as const),
                    ]}
                  />
                  <Whole
                    label="Versions"
                    min={Math.max(1, copies.length)}
                    max={10}
                    value={amount}
                    onChange={setAmount}
                  />
                  {prompts.length > 1 && (
                    <Pick
                      label="Prompt"
                      value={b.promptId}
                      onChange={(promptId) => set({ promptId })}
                      options={prompts.map(
                        (p) => [p.createdBy ? p.id : "", p.name] as const,
                      )}
                    />
                  )}
                </div>
                <ModelPick catalog={c} value={made} onChange={setModel} />
                <Shapes catalog={c} value={shapes} onChange={setShapes} />
                {!!product?.pictures.length && (
                  <Tick
                    label="Start from the product's own pictures"
                    checked={usePictures}
                    onChange={setUsePictures}
                    detail="The model draws around them, so the product looks as it is."
                  />
                )}
              </>
            )}
            <Said {...work} />
            <div className="form-actions">
              <p className="muted small ad-grow">
                {many(pictures || 0, "picture")}
                {costOf(c, made, pictures)}.
              </p>
              <button
                type="button"
                disabled={work.busy || !b.brandId}
                onClick={() =>
                  void work.run(async () => {
                    const r = await api<CopyList>(
                      "/advertising/create/copy",
                      "POST",
                      { ...b, count: amount },
                    );
                    setCopies(r.copies);
                  })
                }
              >
                <Sparkles size={16} aria-hidden="true" />
                Write Texts First
              </button>
              <button
                type="submit"
                className="primary"
                disabled={work.busy || !b.brandId || !made || !shapes.length}
              >
                <WandSparkles size={16} aria-hidden="true" />
                {work.busy ? "Working…" : "Create"}
              </button>
            </div>
          </form>
        </Panel>
        <div className="ad-stack">
          {copies.length > 0 && (
            <Panel
              title={many(copies.length, "Text")}
              detail="Change anything, then Create draws a picture for each."
              action={
                <button type="button" onClick={() => setCopies([])}>
                  Clear
                </button>
              }
            >
              <CopyEditor brief={b} copies={copies} onChange={setCopies} />
            </Panel>
          )}
          {run ? (
            <Run
              id={run}
              all={runs.data ?? []}
              onChoose={setCurrent}
              onAgain={(copy) => work.run(() => draw([copy], 1))}
            />
          ) : (
            copies.length === 0 && (
              <Panel title="Your Ads">
                <Empty title="Nothing Made Yet">
                  Fill in the brief and choose Create. AI writes a text for each
                  version and draws every size on its own.
                </Empty>
              </Panel>
            )
          )}
        </div>
      </div>
      {choosing && c && (
        <StylePicker
          styles={c.styles}
          value={b.styleId}
          onPick={(styleId) => set({ styleId, winnerId: "" })}
          onClose={() => setChoosing(false)}
        />
      )}
    </ListState>
  );
}

function StylePicker({
  styles,
  value,
  onPick,
  onClose,
}: {
  styles: Style[];
  value: string;
  onPick: (id: string) => void;
  onClose: () => void;
}) {
  const choose = (id: string) => {
    onPick(id);
    onClose();
  };
  return (
    <Modal title="Choose a Style" onClose={onClose} wide>
      <div className="ad-styles">
        <button type="button" aria-pressed={!value} onClick={() => choose("")}>
          <b>Let AI Choose</b>
          <span>From the brand, the product and who it is for.</span>
        </button>
        {styles.map((s) => (
          <button
            key={s.id}
            type="button"
            aria-pressed={s.id === value}
            onClick={() => choose(s.id)}
          >
            <b>{s.name}</b>
            <span>{s.description}</span>
            {s.bestFor?.length > 0 && (
              <small>Good for {s.bestFor.join(", ")}</small>
            )}
          </button>
        ))}
      </div>
    </Modal>
  );
}

function CopyEditor({
  brief,
  copies,
  onChange,
}: {
  brief: Brief;
  copies: Copy[];
  onChange: (copies: Copy[]) => void;
}) {
  const work = useWork();
  const put = (i: number, change: Partial<Copy>) =>
    onChange(copies.map((c, j) => (j === i ? { ...c, ...change } : c)));
  const again = (i: number, field: "headline" | "body" | "button") =>
    work.run(async () => {
      const r = await api<FieldText>("/advertising/create/field", "POST", {
        ...brief,
        field,
        value: copies[i][field],
      });
      put(i, { [field]: r.value, banned: r.banned });
    });
  return (
    <>
      <Said {...work} />
      <ul className="ad-copies">
        {copies.map((c, i) => (
          <li key={i}>
            {(
              [
                ["headline", "Headline", 0],
                ["body", "Text", 2],
                ["button", "Button", 0],
              ] as const
            ).map(([field, label, rows]) => (
              <div key={field} className="ad-again">
                <Text
                  label={label}
                  rows={rows || undefined}
                  max={field === "body" ? 4000 : 500}
                  value={c[field]}
                  onChange={(v) => put(i, { [field]: v })}
                />
                <button
                  type="button"
                  className="icon-button"
                  disabled={work.busy}
                  title="Write It Again"
                  aria-label={`Write the ${label.toLowerCase()} of version ${i + 1} again`}
                  onClick={() => void again(i, field)}
                >
                  <RefreshCw size={16} />
                </button>
              </div>
            ))}
            {c.banned?.length > 0 && (
              <Status tone="warn">
                Your brand never says {c.banned.join(", ")}
              </Status>
            )}
            <button
              type="button"
              onClick={() => onChange(copies.filter((_, j) => j !== i))}
            >
              Remove
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

// Run shows a set of ads, each as it is ready.
function Run({
  id,
  all,
  onChoose,
  onAgain,
}: {
  id: string;
  all: Drawing[];
  onChoose: (id: string) => void;
  onAgain?: (copy: Copy) => Promise<unknown>;
}) {
  const read = useList<Drawing>("/advertising/create/runs/" + id, {
    maxAge: 2000,
    keep: "advertising-run",
    isEmpty: () => false,
  });
  const d = read.data?.id === id ? read.data : undefined;
  const running = d?.state === "running",
    { retry } = read;
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(retry, 3000);
    return () => window.clearInterval(t);
  }, [running, retry]);
  const work = useWork();
  const bundles = d?.bundles ?? [];
  const ready = bundles.flatMap((b) => b.assets.map((a) => a.id));
  return (
    <Panel
      title={d ? many(bundles.length, "Version") : "Your Ads"}
      detail={
        d &&
        (running
          ? `${d.made} of ${d.total} pictures are ready. You can leave: they land in the library.`
          : `${d.made} of ${d.total} pictures${d.failed ? `, ${d.failed} could not be made` : ""}.`)
      }
      action={
        <span className="ad-actions">
          {all.length > 1 && (
            <select
              aria-label="Earlier sets"
              value={id}
              onChange={(e) => onChoose(e.target.value)}
            >
              {all.map((r) => (
                <option key={r.id} value={r.id}>
                  {formatDateTime(r.at)}, {many(r.total, "picture")}
                </option>
              ))}
            </select>
          )}
          {running && (
            <button
              type="button"
              onClick={() =>
                void work.run(() =>
                  api(`/advertising/create/runs/${id}/stop`, "POST"),
                )
              }
            >
              Stop
            </button>
          )}
          {ready.length > 0 && !running && (
            <a
              className="button"
              href={pageHash("campaigns", { with: ready.join(",") })}
            >
              <Megaphone size={16} aria-hidden="true" />
              Use in a Campaign
            </a>
          )}
        </span>
      }
    >
      <Said {...work} />
      <ListState read={read} loading="Loading your ads…" empty={null}>
        {d?.message && (
          <p>
            <Status tone={d.state === "failed" ? "bad" : "warn"}>
              {d.message}
            </Status>
          </p>
        )}
        <ul className="ad-grid">
          {bundles.map((b, i) => {
            const copy = d?.copies[i],
              first = b.assets[0];
            return (
              <li key={b.key}>
                {first ? (
                  <Media asset={first} />
                ) : (
                  <span className="ad-thumb ad-thumb-none ad-waiting">
                    {running ? `Drawing version ${i + 1}…` : "Not made"}
                  </span>
                )}
                {copy && (
                  <>
                    <b>{copy.headline}</b>
                    <small>{copy.body}</small>
                    {copy.button && (
                      <span className="ad-tag">{copy.button}</span>
                    )}
                  </>
                )}
                {b.assets.length > 1 && (
                  <div className="ad-sizes">
                    {b.assets.slice(1).map((a) => (
                      <figure key={a.id}>
                        <Media asset={a} />
                        <figcaption>{sizeName(a.sizeName)}</figcaption>
                      </figure>
                    ))}
                  </div>
                )}
                <div className="row-actions">
                  {first && (
                    <a
                      className="button"
                      href={pageHash("library", { asset: first.id })}
                      aria-label={`Open version ${i + 1} in the library`}
                    >
                      Open
                    </a>
                  )}
                  {copy && onAgain && !running && (
                    <button
                      type="button"
                      aria-label={`Draw version ${i + 1} again`}
                      onClick={() => void onAgain(copy)}
                    >
                      Draw Again
                    </button>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      </ListState>
    </Panel>
  );
}

// ---- Ad Remix

const noBlueprint: Blueprint = {
  layout: "",
  story: "",
  text: "",
  triggers: [],
  style: "",
};

function Remix({
  winner,
  onWinner,
}: {
  winner: string;
  onWinner: (id: string) => void;
}) {
  const shelves = useShelves(),
    c = shelves.catalog,
    work = useWork();
  const asset = useList<Asset>(
    winner ? "/advertising/library/" + winner : null,
    {
      maxAge,
      isEmpty: () => false,
    },
  );
  const ads = useList<Rows<AdRow>>(
    winner
      ? `/advertising/ads?days=90&state=all&limit=200&assets=${winner}`
      : null,
    { maxAge, isEmpty: () => false },
  );
  const [picking, setPicking] = useState(false),
    [edited, setEdited] = useState<Blueprint | null>(null),
    [brief, setBrief] = useState<Brief>({ ...emptyBrief, winnerId: winner }),
    [concept, setConcept] = useState<Concept | null>(null),
    [versions, setVersions] = useState(4),
    [shapes, setShapes] = useState(["square"]),
    [model, setModel] = useState(""),
    [run, setRun] = useState("");
  const a = asset.data,
    b = { ...brief, brandId: brief.brandId || firstBrand(shelves.brands.data) },
    plan = edited ?? a?.blueprint ?? noBlueprint,
    made = model || firstModel(c);
  const set = (change: Partial<Blueprint>) => setEdited({ ...plan, ...change });
  const rows = ads.data?.rows ?? [],
    spent = rows.filter((r) => r.spend > 0),
    one = new Set(spent.map((r) => r.currency)).size === 1;
  const spend = spent.reduce((n, r) => n + r.spend, 0),
    results = spent.reduce((n, r) => n + r.results, 0);
  return (
    <ListState
      read={shelves.brands}
      loading="Loading brands…"
      empty={<NeedsBrand />}
    >
      <Said {...work} />
      <div className="ad-three">
        <Panel
          title="The Winner"
          detail="An ad that worked, yours or saved by hand"
          action={
            <button type="button" onClick={() => setPicking(true)}>
              <Images size={16} aria-hidden="true" />
              {winner ? "Change" : "Choose"}
            </button>
          }
        >
          {!winner ? (
            <Empty title="Choose a Winner">
              Take one from your library, or upload one. Its structure is used
              again, never its picture or words.
            </Empty>
          ) : (
            <ListState read={asset} loading="Loading…" empty={null}>
              {a && (
                <>
                  <Media asset={a} />
                  {one && (
                    <Facts
                      items={[
                        [
                          "Cost per Result",
                          results
                            ? money(spend / results, spent[0].currency)
                            : "No results",
                        ],
                        ["Spend, 90 Days", money(spend, spent[0].currency)],
                        ["Ran In", many(rows.length, "ad")],
                      ]}
                    />
                  )}
                </>
              )}
            </ListState>
          )}
        </Panel>
        <Panel
          title="Why It Works"
          detail="Read by AI. Correct what is wrong."
          action={
            a && (
              <button
                type="button"
                disabled={work.busy}
                onClick={() =>
                  void work.run(async () => {
                    setEdited(
                      await api<Blueprint>(
                        `/advertising/library/${winner}/structure`,
                        "POST",
                      ),
                    );
                  })
                }
              >
                <Sparkles size={16} aria-hidden="true" />
                {a.blueprint || edited ? "Read Again" : "Read It"}
              </button>
            )
          }
        >
          <Text
            label="Layout"
            rows={2}
            max={2000}
            value={plan.layout}
            onChange={(layout) => set({ layout })}
          />
          <Text
            label="Story"
            rows={3}
            max={2000}
            value={plan.story}
            onChange={(story) => set({ story })}
          />
          <Text
            label="How the Text Is Built"
            rows={2}
            max={2000}
            value={plan.text}
            onChange={(text) => set({ text })}
          />
          <Text
            label="Reasons to Act"
            max={2000}
            value={(plan.triggers ?? []).join(", ")}
            onChange={(t) => set({ triggers: t.split(/,\s*/) })}
            hint="With commas between them."
          />
          <Text
            label="Look"
            rows={2}
            max={2000}
            value={plan.style}
            onChange={(style) => set({ style })}
          />
        </Panel>
        <Panel title="Your New Ad" detail="Edit anything before it is drawn.">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (!concept) return;
              void work.run(async () => {
                const d = await api<Drawing>(
                  "/advertising/create/runs",
                  "POST",
                  {
                    ...b,
                    winnerId: winner,
                    copies: Array.from({ length: versions }, () => ({
                      headline: concept.headline,
                      body: concept.body,
                      button: concept.button,
                      banned: [],
                    })),
                    count: versions,
                    shapes,
                    ...splitModel(made),
                    prompt: concept.prompt || concept.picture,
                    usePictures: false,
                  },
                );
                setRun(d.id);
              });
            }}
          >
            <BriefForm
              brief={b}
              shelves={shelves}
              set={(change) => setBrief((now) => ({ ...now, ...change }))}
            />
            <button
              type="button"
              disabled={
                work.busy ||
                !winner ||
                !b.brandId ||
                !(plan.layout || plan.story)
              }
              onClick={() =>
                void work.run(async () => {
                  setConcept(
                    await api<Concept>("/advertising/create/remix", "POST", {
                      ...b,
                      winnerId: winner,
                      blueprint: {
                        ...plan,
                        triggers: (plan.triggers ?? []).filter(Boolean),
                      },
                    }),
                  );
                })
              }
            >
              <Sparkles size={16} aria-hidden="true" />
              {concept ? "Rebuild Again" : "Rebuild for This Brand"}
            </button>
            {concept && c && (
              <>
                <Text
                  label="Headline"
                  max={500}
                  value={concept.headline}
                  onChange={(headline) => setConcept({ ...concept, headline })}
                />
                <Text
                  label="Text"
                  rows={2}
                  max={4000}
                  value={concept.body}
                  onChange={(body) => setConcept({ ...concept, body })}
                />
                <Text
                  label="Button"
                  max={80}
                  value={concept.button}
                  onChange={(button) => setConcept({ ...concept, button })}
                />
                {concept.banned?.length > 0 && (
                  <Status tone="warn">
                    Your brand never says {concept.banned.join(", ")}
                  </Status>
                )}
                <Text
                  label="Picture Description"
                  rows={5}
                  max={6000}
                  value={concept.prompt}
                  onChange={(prompt) => setConcept({ ...concept, prompt })}
                />
                <ModelPick catalog={c} value={made} onChange={setModel} />
                <Whole
                  label="Versions"
                  min={1}
                  max={10}
                  value={versions}
                  onChange={setVersions}
                />
                <Shapes catalog={c} value={shapes} onChange={setShapes} />
                <div className="form-actions">
                  <p className="muted small ad-grow">
                    {many((versions || 0) * shapes.length, "picture")}
                    {costOf(c, made, versions * shapes.length)}.
                  </p>
                  <button
                    type="submit"
                    className="primary"
                    disabled={work.busy || !made || !shapes.length}
                  >
                    <WandSparkles size={16} aria-hidden="true" />
                    Draw {many(versions || 0, "Version")}
                  </button>
                </div>
              </>
            )}
          </form>
        </Panel>
      </div>
      {run && <Run id={run} all={[]} onChoose={setRun} />}
      {picking && (
        <AssetPicker
          title="Choose a Winner"
          onPick={([x]) => onWinner(x.id)}
          onClose={() => setPicking(false)}
        />
      )}
    </ListState>
  );
}

// ---- styles and prompts

const newStyle: Style = {
  ...blank,
  name: "",
  category: "",
  description: "",
  bestFor: [],
  layout: "",
  why: "",
  mood: "",
  lighting: "",
  composition: "",
  look: "",
  prompt: "",
  caution: "",
};

function Styles({ onUse }: { onUse: (id: string) => void }) {
  const catalog = useList<Catalog>("/advertising/create/catalog", {
    maxAge,
    isEmpty: () => false,
  });
  const [editing, setEditing] = useState<Style | null>(null),
    [asking, setAsking] = useState(false),
    [ideas, setIdeas] = useState<Style[]>([]);
  const card = (s: Style, idea = false) => (
    <li key={s.id || s.name}>
      <b>{s.name}</b>
      <span>{s.description}</span>
      {s.why && <small>{s.why}</small>}
      {s.caution && <Status tone="warn">{s.caution}</Status>}
      <div className="row-actions">
        {!idea && (
          <button type="button" onClick={() => onUse(s.id)}>
            Use
          </button>
        )}
        <button
          type="button"
          aria-label={`${idea ? "Keep" : s.createdBy ? "Edit" : "Copy and edit"} ${s.name}`}
          onClick={() =>
            setEditing(
              s.createdBy
                ? s
                : { ...s, ...blank, name: idea ? s.name : s.name + ", Ours" },
            )
          }
        >
          <Pencil size={16} aria-hidden="true" />
          {idea ? "Keep It" : s.createdBy ? "Edit" : "Copy and Edit"}
        </button>
      </div>
    </li>
  );
  return (
    <ListState read={catalog} loading="Loading styles…" empty={null}>
      <div className="ad-bar">
        <button type="button" onClick={() => setEditing(newStyle)}>
          <Plus size={16} aria-hidden="true" />
          New Style
        </button>
        <button type="button" onClick={() => setAsking(true)}>
          <Sparkles size={16} aria-hidden="true" />
          Ideas From AI
        </button>
      </div>
      {ideas.length > 0 && (
        <Panel
          title="Ideas"
          detail="Nothing is saved until you keep one."
          action={
            <button type="button" onClick={() => setIdeas([])}>
              Clear
            </button>
          }
        >
          <ul className="ad-styles">{ideas.map((s) => card(s, true))}</ul>
        </Panel>
      )}
      <ul className="ad-styles">
        {(catalog.data?.styles ?? []).map((s) => card(s))}
      </ul>
      {asking && (
        <IdeaDialog onIdeas={setIdeas} onClose={() => setAsking(false)} />
      )}
      {editing && (
        <EditDialog
          title={editing.id ? "Edit Style" : "New Style"}
          medium
          start={editing}
          save={async (v) => {
            await saveKept("styles", v);
            setIdeas((now) => now.filter((x) => x.name !== editing.name));
          }}
          remove={
            editing.id
              ? {
                  label: "Delete Style",
                  body: "Ads made with it stay.",
                  run: () => removeKept("styles", editing.id),
                }
              : undefined
          }
          onClose={() => setEditing(null)}
        >
          {(v, set) => (
            <>
              <div className="form-grid">
                <Text
                  label="Name"
                  required
                  value={v.name}
                  onChange={(name) => set({ name })}
                />
                <Text
                  label="Group"
                  value={v.category}
                  onChange={(category) => set({ category })}
                />
              </div>
              <Text
                label="Description"
                rows={2}
                max={1000}
                value={v.description}
                onChange={(description) => set({ description })}
              />
              <Text
                label="Why It Works"
                rows={2}
                max={1000}
                value={v.why}
                onChange={(why) => set({ why })}
              />
              <Text
                label="Good For"
                value={v.bestFor.join(", ")}
                onChange={(t) => set({ bestFor: t.split(/,\s*/) })}
                hint="With commas between them."
              />
              <div className="form-grid">
                {(
                  [
                    ["layout", "Layout"],
                    ["composition", "Composition"],
                    ["mood", "Mood"],
                    ["lighting", "Lighting"],
                    ["look", "Look"],
                    ["caution", "Take Care With"],
                  ] as const
                ).map(([k, label]) => (
                  <Text
                    key={k}
                    label={label}
                    max={1000}
                    value={v[k]}
                    onChange={(t) => set({ [k]: t })}
                  />
                ))}
              </div>
              <Text
                label="What the Picture Model Is Told"
                rows={5}
                max={6000}
                required
                value={v.prompt}
                onChange={(prompt) => set({ prompt })}
              />
            </>
          )}
        </EditDialog>
      )}
    </ListState>
  );
}

function IdeaDialog({
  onIdeas,
  onClose,
}: {
  onIdeas: (styles: Style[]) => void;
  onClose: () => void;
}) {
  const [asset, setAsset] = useState<Asset | null>(null),
    [picking, setPicking] = useState(false);
  return (
    <>
      <EditDialog
        title="Ideas From AI"
        saveLabel="Get Ideas"
        start={{ idea: "", count: 4 }}
        save={async (v) =>
          onIdeas(
            await api<Style[]>("/advertising/create/styles", "POST", {
              ...v,
              assetId: asset?.id ?? "",
            }),
          )
        }
        onClose={onClose}
      >
        {(v, set) => (
          <>
            <Text
              label="What You Look For"
              rows={3}
              max={2000}
              required={!asset}
              value={v.idea}
              onChange={(idea) => set({ idea })}
            />
            <Field label="Or Take the Style of a Picture">
              <button type="button" onClick={() => setPicking(true)}>
                {asset ? (
                  <>
                    <Thumb id={asset.id} alt="" /> {asset.name}
                  </>
                ) : (
                  "Choose a Picture"
                )}
              </button>
            </Field>
            <Whole
              label="How Many"
              min={1}
              max={10}
              value={v.count}
              onChange={(count) => set({ count })}
            />
          </>
        )}
      </EditDialog>
      {picking && (
        <AssetPicker
          onPick={([a]) => setAsset(a)}
          onClose={() => setPicking(false)}
        />
      )}
    </>
  );
}

const uses: [Prompt["use"], string][] = [
  ["copy", "Ad Texts"],
  ["field", "One Field Again"],
  ["read", "Reading a Winner"],
  ["build", "Rebuilding for a Brand"],
  ["image", "Pictures"],
  ["script", "Video Scripts"],
  ["other", "Something Else"],
];
const useName = (u: string) => uses.find(([k]) => k === u)?.[1] ?? u;

function Prompts() {
  const read = useList<Catalog>("/advertising/create/catalog", {
    maxAge,
    isEmpty: () => false,
  });
  const [editing, setEditing] = useState<Prompt | null>(null);
  return (
    <ListState read={read} loading="Loading prompts…" empty={null}>
      <Panel
        title="Prompts"
        detail="What AI is told for each job. Copy one to say it your way, then choose it when you make ads."
        flush
        action={
          <button
            type="button"
            onClick={() =>
              setEditing({
                ...blank,
                name: "",
                use: "copy",
                description: "",
                variables: [],
                text: "",
                notes: "",
              })
            }
          >
            <Plus size={16} aria-hidden="true" />
            New Prompt
          </button>
        }
      >
        <TableWrap label="Prompts" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Used For</th>
                <th scope="col">Fills In</th>
                <th scope="col">Changed</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data?.prompts ?? []).map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    {p.name}
                    <small>{p.description}</small>
                  </th>
                  <td>{useName(p.use)}</td>
                  <td>{many(p.variables.length, "value")}</td>
                  <td>
                    {p.createdBy ? (
                      <>
                        {p.updatedBy}, <Ago at={p.updatedAt} />
                      </>
                    ) : (
                      "Comes with WeManageIt"
                    )}
                  </td>
                  <td>
                    <button
                      type="button"
                      aria-label={`${p.createdBy ? "Edit" : "Copy and edit"} ${p.name}`}
                      onClick={() =>
                        setEditing(
                          p.createdBy
                            ? p
                            : { ...p, ...blank, name: p.name + ", Ours" },
                        )
                      }
                    >
                      {p.createdBy ? "Edit" : "Copy and Edit"}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      {editing && (
        <EditDialog
          title={editing.id ? "Edit Prompt" : "New Prompt"}
          wide
          start={editing}
          save={(v) => saveKept("prompts", v)}
          remove={
            editing.id
              ? {
                  label: "Delete Prompt",
                  body: "The prompt that comes with WeManageIt is used again.",
                  run: () => removeKept("prompts", editing.id),
                }
              : undefined
          }
          onClose={() => setEditing(null)}
        >
          {(v, set) => (
            <>
              <div className="form-grid">
                <Text
                  label="Name"
                  required
                  value={v.name}
                  onChange={(name) => set({ name })}
                />
                <Pick
                  label="Used For"
                  value={v.use}
                  options={uses}
                  onChange={(use) => set({ use })}
                />
              </div>
              <Text
                label="Text"
                rows={14}
                max={16000}
                required
                value={v.text}
                onChange={(text) => set({ text })}
                hint="Words in {braces}, such as {brand_name}, are filled in from the brief."
              />
              <Text
                label="Description"
                max={1000}
                value={v.description}
                onChange={(description) => set({ description })}
              />
              <Text
                label="Notes"
                rows={2}
                max={2000}
                value={v.notes}
                onChange={(notes) => set({ notes })}
              />
            </>
          )}
        </EditDialog>
      )}
    </ListState>
  );
}
