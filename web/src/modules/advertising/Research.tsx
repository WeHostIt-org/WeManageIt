// Advertising's Research (#Advertising%20research): other companies' ads,
// from Meta's official Ad Library and saved by hand (docs/ADVERTISING.md).
import { useState } from "react";
import { ExternalLink, Plus, Search as Magnifier } from "lucide-react";
import { api } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { count, listOf, many, pageHash } from "./model";
import {
  AssetPicker,
  EditDialog,
  Pick,
  Said,
  Text,
  Media,
  Thumb,
  Tick,
  Whole,
  blank,
  maxAge,
  removeKept,
  saveKept,
  useAddress,
  useMe,
  useSearch,
  useWork,
} from "./parts";
import type {
  Block,
  Company,
  CompanyRow,
  FoundAd,
  FoundInput,
  FoundList,
  Research,
  ResearchRun,
  Search,
  SearchRow,
  Topic,
} from "./types";
import "./advertising.css";

const tabs = [
  { id: "ads", label: "Found Ads" },
  { id: "saved", label: "Saved Ads" },
  { id: "searches", label: "Saved Searches" },
  { id: "companies", label: "Companies" },
  { id: "blocked", label: "Blocked" },
  { id: "usage", label: "Usage" },
];
const repeats = [
  ["", "Not at All"],
  ["daily", "Every Day"],
  ["weekly", "Every Week"],
] as const;
const newSearch: Search = {
  ...blank,
  name: "",
  words: "",
  without: [],
  country: "",
  topic: "",
  page: "",
  repeat: "",
  most: 100,
  running: true,
};
const newCompany: Company = {
  ...blank,
  name: "",
  page: "",
  topic: "",
  notes: "",
};

const day = (d: string) =>
  formatDate(d + "T00:00:00Z", { dateStyle: "medium", timeZone: "UTC" });

let regions: Intl.DisplayNames | undefined;
const region = (code: string) => {
  try {
    regions ??= new Intl.DisplayNames(undefined, { type: "region" });
    return regions.of(code) ?? code;
  } catch {
    return code;
  }
};
/** library is where anyone may look, for the countries the API leaves out. */
const library = (words: string, page = "") =>
  "https://www.facebook.com/ads/library/?" +
  new URLSearchParams({
    active_status: "active",
    ad_type: "all",
    country: "ALL",
    ...(page
      ? { view_all_page_id: page, search_type: "page" }
      : { q: words, search_type: "keyword_unordered" }),
  });

type Dialog =
  | { kind: "search"; search: Search; now: boolean }
  | { kind: "byHand" }
  | { kind: "ad"; ad: FoundAd }
  | { kind: "company"; company: Company }
  | { kind: "block" }
  | { kind: "topic"; topic: Topic };

export default function AdvertisingResearch() {
  const at = useAddress("research"),
    me = useMe(),
    work = useWork(),
    may = me.may("creator");
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const topics =
    useList<Topic[]>("/advertising/research/topics", { maxAge }).data ?? [];
  const use = useList<Research>("/advertising/research", {
    maxAge,
    isEmpty: () => false,
  }).data;
  const tab = tabs.some((t) => t.id === at.get("tab")) ? at.get("tab") : "ads";
  const close = () => setDialog(null);
  const search = async (s: Search) => {
    const run = await api<ResearchRun>(
      "/advertising/research/search",
      "POST",
      s,
    );
    if (run.message) throw new Error(run.message);
    at.set({ tab: undefined, search: s.id || undefined });
  };
  const props = { open: setDialog, may, topics, work, search };
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Research"
        description="Other companies' ads, from Meta's official Ad Library. An ad that runs for months usually earns its money."
        action={
          may && (
            <div className="ad-actions">
              <button
                type="button"
                onClick={() => setDialog({ kind: "byHand" })}
              >
                <Plus size={16} aria-hidden="true" />
                Add by Hand
              </button>
              <button
                type="button"
                className="primary"
                onClick={() =>
                  setDialog({
                    kind: "search",
                    search: { ...newSearch, country: use?.countries[0] ?? "" },
                    now: true,
                  })
                }
              >
                <Magnifier size={16} aria-hidden="true" />
                Search
              </button>
            </div>
          )
        }
      />
      <Said {...work} />
      {use && !use.ready && (
        <p className="notice" role="status">
          Searching needs a Meta sign-in whose owner confirmed their identity at
          Meta. Until then, add ads by hand.{" "}
          <a href={pageHash("connections")}>Open Connections</a>
        </p>
      )}
      <Tabs
        label="Research"
        tabs={tabs}
        active={tab}
        onChange={(id) =>
          at.set({
            tab: id === "ads" ? undefined : id,
            search: undefined,
            company: undefined,
          })
        }
      >
        {(tab === "ads" || tab === "saved") && (
          <Ads
            key={tab}
            saved={tab === "saved"}
            searchId={at.get("search")}
            company={at.get("company")}
            onClear={() => at.set({ search: undefined, company: undefined })}
            {...props}
          />
        )}
        {tab === "searches" && (
          <Searches
            onShow={(id) => at.set({ search: id, tab: undefined })}
            {...props}
          />
        )}
        {tab === "companies" && (
          <Companies
            onShow={(company) => at.set({ company, tab: undefined })}
            {...props}
          />
        )}
        {tab === "blocked" && <Blocked {...props} />}
        {tab === "usage" && use && <Usage use={use} />}
      </Tabs>
      {dialog?.kind === "search" && (
        <SearchDialog
          search={dialog.search}
          now={dialog.now}
          countries={use?.countries ?? []}
          topics={topics}
          onSearch={search}
          onClose={close}
        />
      )}
      {dialog?.kind === "byHand" && <ByHand topics={topics} onClose={close} />}
      {dialog?.kind === "ad" && (
        <AdDialog ad={dialog.ad} may={may} topics={topics} onClose={close} />
      )}
      {dialog?.kind === "company" && (
        <EditDialog
          title={
            dialog.company.id
              ? "Edit " + dialog.company.name
              : "Follow a Company"
          }
          start={dialog.company}
          save={(v) => saveKept("research/followed", v)}
          remove={
            dialog.company.id
              ? {
                  label: "Stop Following",
                  body: "Ads found so far stay.",
                  run: () => removeKept("research/followed", dialog.company.id),
                }
              : undefined
          }
          onClose={close}
        >
          {(v, set) => (
            <>
              <Text
                label="Name"
                required
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Text
                label="Page"
                max={2000}
                value={v.page}
                onChange={(page) => set({ page })}
                hint="Its address in Meta's Ad Library, or its page ID."
              />
              <TopicPick
                topics={topics}
                value={v.topic}
                onChange={(topic) => set({ topic })}
              />
              <Text
                label="Notes"
                rows={3}
                max={4000}
                value={v.notes}
                onChange={(notes) => set({ notes })}
              />
            </>
          )}
        </EditDialog>
      )}
      {dialog?.kind === "block" && (
        <EditDialog
          title="Block a Company or Word"
          saveLabel="Block"
          start={{ ...blank, what: "company", value: "", why: "" } as Block}
          save={(v) => saveKept("research/blocks", v)}
          onClose={close}
        >
          {(v, set) => (
            <>
              <Pick
                label="What"
                value={v.what}
                options={[
                  ["company", "A Company"],
                  ["word", "A Word"],
                ]}
                onChange={(what) => set({ what })}
              />
              <Text
                label={v.what === "company" ? "Its Name" : "The Word"}
                required
                max={200}
                value={v.value}
                onChange={(value) => set({ value })}
              />
              <Text
                label="Why"
                value={v.why}
                onChange={(why) => set({ why })}
              />
            </>
          )}
        </EditDialog>
      )}
      {dialog?.kind === "topic" && (
        <EditDialog
          title={dialog.topic.id ? "Edit Topic" : "New Topic"}
          start={dialog.topic}
          save={(v) => saveKept("research/topics", v)}
          remove={
            dialog.topic.id
              ? {
                  label: "Delete Topic",
                  body: "Its searches, companies and ads stay, without a topic.",
                  run: () => removeKept("research/topics", dialog.topic.id),
                }
              : undefined
          }
          onClose={close}
        >
          {(v, set) => (
            <>
              <Text
                label="Name"
                required
                max={80}
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Text
                label="About"
                value={v.about}
                onChange={(about) => set({ about })}
              />
            </>
          )}
        </EditDialog>
      )}
    </>
  );
}

type Tools = {
  open: (d: Dialog) => void;
  may: boolean;
  topics: Topic[];
  work: ReturnType<typeof useWork>;
  search: (s: Search) => Promise<void>;
};

function TopicPick({
  topics,
  value,
  onChange,
}: {
  topics: Topic[];
  value: string;
  onChange: (id: string) => void;
}) {
  if (!topics.length) return null;
  return (
    <Pick
      label="Topic"
      value={value}
      options={[["", "None"], ...topics.map((t) => [t.id, t.name] as const)]}
      onChange={onChange}
    />
  );
}

const input = (a: FoundAd, change: Partial<FoundInput>): FoundInput => ({
  company: a.company,
  headline: a.headline,
  body: a.body,
  link: a.link,
  button: a.button,
  address: "",
  startedOn: a.startedOn,
  topic: a.topic,
  notes: a.notes,
  assetId: a.assetId,
  saved: !!a.savedAt,
  ...change,
});

function Ads({
  saved,
  searchId,
  company,
  onClear,
  open,
  may,
  topics,
  work,
}: Tools & {
  saved: boolean;
  searchId: string;
  company: string;
  onClear: () => void;
}) {
  const [term, search, setTerm] = useSearch(),
    [sort, setSort] = useState(saved ? "saved" : "longest"),
    [topic, setTopic] = useState(""),
    [limit, setLimit] = useState(50);
  const q = new URLSearchParams({ sort, limit: String(limit) });
  if (saved) q.set("saved", "true");
  if (search) q.set("q", search);
  if (topic) q.set("topic", topic);
  if (searchId) q.set("search", searchId);
  if (company) q.set("company", company);
  const read = useList<FoundList>("/advertising/research/ads?" + q, {
    maxAge,
    keep: "advertising-found" + saved,
    isEmpty: (d) => d.ads.length === 0,
  });
  const d = read.data,
    filtered = !!(search || topic || searchId || company);
  return (
    <>
      <div className="ad-bar" role="group" aria-label="Filter ads">
        <label className="ad-grow">
          <span>Search These</span>
          <input
            type="search"
            maxLength={200}
            value={term}
            onChange={(e) => setTerm(e.target.value)}
          />
        </label>
        {topics.length > 0 && (
          <label>
            <span>Topic</span>
            <select value={topic} onChange={(e) => setTopic(e.target.value)}>
              <option value="">All Topics</option>
              {topics.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          <span>Sort</span>
          <select value={sort} onChange={(e) => setSort(e.target.value)}>
            <option value="longest">Longest Running</option>
            <option value="newest">Newest</option>
            <option value="saved">Last Saved</option>
          </select>
        </label>
        {(searchId || company) && (
          <button type="button" onClick={onClear}>
            Show All
          </button>
        )}
        {d && (
          <p className="muted small">
            {many(d.total, "ad")} from{" "}
            {many(d.companies, "company", "companies")}
          </p>
        )}
      </div>
      <ListState
        read={read}
        loading="Loading ads…"
        empty={
          <Empty
            title={
              filtered
                ? "Nothing Matches"
                : saved
                  ? "No Saved Ads"
                  : "Nothing Found Yet"
            }
          >
            {filtered
              ? "Try other words, or show all."
              : saved
                ? "Save an ad you find to keep it with your notes."
                : "Search Meta's Ad Library, or add an ad by hand."}
          </Empty>
        }
      >
        <ul className="ad-found">
          {(d?.ads ?? []).map((a) => (
            <li key={a.id} className="rpanel">
              <button
                type="button"
                className="ad-text"
                onClick={() => open({ kind: "ad", ad: a })}
              >
                {a.headline || a.body.slice(0, 80) || "Ad without text"}
              </button>
              <p className="muted small">
                {a.company}
                {a.country && ", " + region(a.country)}
              </p>
              {a.assetId && <Thumb id={a.assetId} alt="" />}
              <p className="ad-clamp">{a.body}</p>
              <div className="ad-actions">
                <Status tone={a.endedOn ? "neutral" : "good"}>
                  {a.endedOn
                    ? `Ran ${many(a.days, "day")}`
                    : a.days
                      ? `Running ${many(a.days, "day")}`
                      : "Running"}
                </Status>
                {a.new && <Status tone="neutral">New</Status>}
                {may && (
                  <button
                    type="button"
                    aria-pressed={!!a.savedAt}
                    disabled={work.busy}
                    aria-label={"Save " + (a.headline || a.company)}
                    onClick={() =>
                      void work.run(() =>
                        api(
                          `/advertising/research/ads/${a.id}`,
                          "PUT",
                          input(a, { saved: !a.savedAt }),
                        ),
                      )
                    }
                  >
                    {a.savedAt ? "Saved" : "Save"}
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
        {d && d.total > d.ads.length && limit < 200 && (
          <button type="button" onClick={() => setLimit(200)}>
            Show More
          </button>
        )}
      </ListState>
    </>
  );
}

function AdDialog({
  ad: a,
  may,
  topics,
  onClose,
}: {
  ad: FoundAd;
  may: boolean;
  topics: Topic[];
  onClose: () => void;
}) {
  const [asset, setAsset] = useState(a.assetId),
    [picking, setPicking] = useState(false);
  return (
    <>
      <EditDialog
        title={a.headline || a.company}
        medium
        start={input(a, { saved: true })}
        save={async (v) => {
          if (may)
            await api(`/advertising/research/ads/${a.id}`, "PUT", {
              ...v,
              assetId: asset,
            });
        }}
        saveLabel={!may ? "Close" : a.savedAt ? "Save" : "Save Ad"}
        remove={
          may
            ? {
                label: "Delete Ad",
                body: "A later search may find it again. Block its company to keep it away.",
                run: () => api(`/advertising/research/ads/${a.id}`, "DELETE"),
              }
            : undefined
        }
        onClose={onClose}
      >
        {(v, set) => (
          <>
            <p className="muted small">
              {[
                a.company,
                a.startedOn && "since " + day(a.startedOn),
                a.places.join(", "),
              ]
                .filter(Boolean)
                .join(", ")}
            </p>
            {asset && (
              <Media asset={{ id: asset, kind: "image", name: "The ad" }} />
            )}
            <p className="ad-body">{a.body}</p>
            {a.library && (
              <p>
                <a
                  href={
                    "https://www.facebook.com/ads/library/?id=" +
                    encodeURIComponent(a.library)
                  }
                  target="_blank"
                  rel="noreferrer"
                >
                  See It in Meta's Ad Library{" "}
                  <ExternalLink size={14} aria-hidden="true" />
                </a>
              </p>
            )}
            {may && (
              <>
                <Field label="Its Picture">
                  <span className="ad-actions">
                    <button type="button" onClick={() => setPicking(true)}>
                      {asset ? "Replace" : "Add a Picture You Saved"}
                    </button>
                    {asset && (
                      <a
                        className="button"
                        href={pageHash("create", {
                          tab: "remix",
                          winner: asset,
                        })}
                      >
                        Learn From It in Ad Remix
                      </a>
                    )}
                  </span>
                </Field>
                <TopicPick
                  topics={topics}
                  value={v.topic}
                  onChange={(topic) => set({ topic })}
                />
                <Text
                  label="Notes"
                  rows={3}
                  max={5000}
                  value={v.notes}
                  onChange={(notes) => set({ notes })}
                />
              </>
            )}
          </>
        )}
      </EditDialog>
      {picking && (
        <AssetPicker
          title="The Ad's Picture"
          kinds={["image", "video"]}
          onPick={([x]) => setAsset(x.id)}
          onClose={() => setPicking(false)}
        />
      )}
    </>
  );
}

const nothing: FoundInput = {
  company: "",
  headline: "",
  body: "",
  link: "",
  button: "",
  address: "",
  startedOn: "",
  topic: "",
  notes: "",
  assetId: "",
  saved: true,
};

function ByHand({ topics, onClose }: { topics: Topic[]; onClose: () => void }) {
  const [asset, setAsset] = useState(""),
    [picking, setPicking] = useState(false);
  return (
    <>
      <EditDialog
        title="Add an Ad by Hand"
        medium
        start={nothing}
        save={(v) =>
          api("/advertising/research/ads", "POST", { ...v, assetId: asset })
        }
        onClose={onClose}
      >
        {(v, set) => (
          <>
            <p>
              Look at{" "}
              <a href={library(v.company)} target="_blank" rel="noreferrer">
                Meta's Ad Library
              </a>
              , and keep here what you want to learn from. It is for looking,
              not for copying.
            </p>
            <div className="form-grid">
              <Text
                label="Company"
                required
                max={200}
                value={v.company}
                onChange={(company) => set({ company })}
              />
              <Text
                label="Running Since"
                type="date"
                value={v.startedOn}
                onChange={(startedOn) => set({ startedOn })}
              />
            </div>
            <Text
              label="Headline"
              max={500}
              value={v.headline}
              onChange={(headline) => set({ headline })}
            />
            <Text
              label="Text"
              rows={4}
              max={5000}
              value={v.body}
              onChange={(body) => set({ body })}
            />
            <div className="form-grid">
              <Text
                label="Link"
                max={2000}
                value={v.link}
                onChange={(link) => set({ link })}
              />
              <Text
                label="Button"
                max={60}
                value={v.button}
                onChange={(button) => set({ button })}
              />
            </div>
            <Text
              label="The Ad's Address"
              type="url"
              max={2000}
              value={v.address}
              onChange={(address) => set({ address })}
            />
            <Field label="Picture">
              <span className="ad-actions">
                {asset && (
                  <Media asset={{ id: asset, kind: "image", name: "The ad" }} />
                )}
                <button type="button" onClick={() => setPicking(true)}>
                  {asset ? "Replace" : "Add"}
                </button>
              </span>
            </Field>
            <TopicPick
              topics={topics}
              value={v.topic}
              onChange={(topic) => set({ topic })}
            />
            <Text
              label="Notes"
              rows={2}
              max={5000}
              value={v.notes}
              onChange={(notes) => set({ notes })}
            />
          </>
        )}
      </EditDialog>
      {picking && (
        <AssetPicker
          title="The Ad's Picture"
          kinds={["image", "video"]}
          onPick={([x]) => setAsset(x.id)}
          onClose={() => setPicking(false)}
        />
      )}
    </>
  );
}

function SearchDialog({
  search,
  now,
  countries,
  topics,
  onSearch,
  onClose,
}: {
  search: Search;
  now: boolean;
  countries: string[];
  topics: Topic[];
  onSearch: (s: Search) => Promise<void>;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={
        search.id
          ? "Edit " + search.name
          : now
            ? "Search Meta's Ad Library"
            : "New Saved Search"
      }
      medium
      saveLabel={now ? "Search" : "Save"}
      start={{ ...search, less: search.without.join(", "), keep: !now }}
      save={async ({ less, keep, ...rest }) => {
        let v: Search = { ...rest, without: listOf(less) };
        if (keep) v = await saveKept("research/searches", v);
        if (now) await onSearch(v);
      }}
      remove={
        search.id
          ? {
              label: "Delete Search",
              body: "Ads it found stay.",
              run: () => removeKept("research/searches", search.id),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="Words"
            max={100}
            value={v.words}
            placeholder="coffee subscription"
            onChange={(words) => set({ words })}
          />
          <div className="form-grid">
            <Pick
              label="Country"
              required
              value={v.country}
              options={countries.map((c) => [c, region(c)] as const)}
              onChange={(country) => set({ country })}
              hint="Meta gives commercial ads for the European Union and the United Kingdom."
            />
            <Whole
              label="Most Ads"
              min={10}
              max={500}
              value={v.most}
              onChange={(most) => set({ most })}
            />
          </div>
          <Text
            label="One Company's Page"
            max={2000}
            value={v.page}
            onChange={(page) => set({ page })}
            hint="Its address in the Ad Library, or its page ID. Leave it empty to search all."
          />
          <Text
            label="Leave Out Ads With"
            max={2000}
            value={v.less}
            onChange={(less) => set({ less })}
            hint="Words with commas between them."
          />
          <TopicPick
            topics={topics}
            value={v.topic}
            onChange={(topic) => set({ topic })}
          />
          <Tick
            label="Only ads that run now"
            checked={v.running}
            onChange={(running) => set({ running })}
          />
          {now && !search.id && (
            <Tick
              label="Keep this search"
              checked={v.keep}
              onChange={(keep) => set({ keep })}
            />
          )}
          {v.keep && (
            <div className="form-grid">
              <Text
                label="Name"
                max={120}
                value={v.name}
                placeholder={v.words}
                onChange={(name) => set({ name })}
              />
              <Pick
                label="Repeat"
                value={v.repeat}
                options={repeats}
                onChange={(repeat) => set({ repeat })}
              />
            </div>
          )}
          <p className="muted small">
            For another country,{" "}
            <a href={library(v.words)} target="_blank" rel="noreferrer">
              open Meta's Ad Library
            </a>{" "}
            and add an ad by hand.
          </p>
        </>
      )}
    </EditDialog>
  );
}

/** searchOf is a search without what its row adds. */
const searchOf = (s: SearchRow): Search => {
  const { last: _last, nextAt: _next, ...rest } = s;
  return rest as Search;
};

function Searches({
  onShow,
  open,
  may,
  topics,
  work,
  search,
}: Tools & { onShow: (id: string) => void }) {
  const read = useList<SearchRow[]>("/advertising/research/schedule", {
    maxAge,
  });
  return (
    <div className="ad-stack">
      <ListState
        read={read}
        loading="Loading searches…"
        empty={
          <Empty title="No Saved Searches">
            Keep a search to run it again, or to have it run by itself each day
            or week.
          </Empty>
        }
      >
        <TableWrap label="Saved searches" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Search</th>
                <th scope="col">Country</th>
                <th scope="col">Repeats</th>
                <th scope="col">Last Run</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((s) => (
                <tr key={s.id}>
                  <th scope="row">
                    <button
                      type="button"
                      className="ad-text"
                      onClick={() => onShow(s.id)}
                    >
                      {s.name}
                    </button>
                    <small>{topics.find((t) => t.id === s.topic)?.name}</small>
                  </th>
                  <td>{region(s.country)}</td>
                  <td>
                    {repeats.find(([k]) => k === s.repeat)?.[1]}
                    {s.nextAt && (
                      <small>
                        Next <Ago at={s.nextAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {s.last ? (
                      <>
                        <Ago at={s.last.at} />
                        <small>
                          {s.last.message ||
                            `${many(s.last.found, "ad")}, ${s.last.new} new`}
                        </small>
                      </>
                    ) : (
                      "Never"
                    )}
                  </td>
                  <td>
                    {may && (
                      <div className="row-actions">
                        <button
                          type="button"
                          disabled={work.busy}
                          aria-label={"Run " + s.name + " now"}
                          onClick={() =>
                            void work.run(() => search(searchOf(s)))
                          }
                        >
                          Run Now
                        </button>
                        <button
                          type="button"
                          aria-label={"Edit " + s.name}
                          onClick={() =>
                            open({
                              kind: "search",
                              search: searchOf(s),
                              now: false,
                            })
                          }
                        >
                          Edit
                        </button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      <Panel
        title="Topics"
        detail="Group searches, companies and ads"
        action={
          may && (
            <button
              type="button"
              onClick={() =>
                open({
                  kind: "topic",
                  topic: { ...blank, name: "", about: "" },
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              New Topic
            </button>
          )
        }
      >
        {topics.length === 0 ? (
          <p className="muted">No topics yet.</p>
        ) : (
          <ul className="ad-chips">
            {topics.map((t) => (
              <li key={t.id}>
                {may ? (
                  <button
                    type="button"
                    className="ad-text"
                    onClick={() => open({ kind: "topic", topic: t })}
                  >
                    {t.name}
                  </button>
                ) : (
                  t.name
                )}
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </div>
  );
}

function Companies({
  onShow,
  open,
  may,
  work,
}: Tools & { onShow: (company: string) => void }) {
  const read = useList<CompanyRow[]>("/advertising/research/companies", {
    maxAge,
  });
  const edit = (c: CompanyRow) =>
    open({
      kind: "company",
      company: {
        ...blank,
        id: c.id,
        revision: c.revision,
        name: c.name,
        page: c.page,
        topic: c.topic,
        notes: c.notes,
      },
    });
  const block = async (c: CompanyRow) => {
    if (
      await confirmAction({
        title: `Block ${c.name}?`,
        body: "Later searches leave its ads out. You can undo this under Blocked.",
        confirmLabel: "Block Company",
      })
    )
      await work.run(() =>
        saveKept<Block>("research/blocks", {
          ...blank,
          what: "company",
          value: c.name,
          why: "",
        }),
      );
  };
  return (
    <>
      {may && (
        <div className="ad-bar">
          <button
            type="button"
            onClick={() => open({ kind: "company", company: newCompany })}
          >
            <Plus size={16} aria-hidden="true" />
            Follow a Company
          </button>
        </div>
      )}
      <ListState
        read={read}
        loading="Loading companies…"
        empty={
          <Empty title="No Companies Yet">
            Companies whose ads you find show here. Follow one to keep notes
            about it.
          </Empty>
        }
      >
        <TableWrap label="Companies" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Company</th>
                <th scope="col" className="num">
                  Ads
                </th>
                <th scope="col" className="num">
                  Running
                </th>
                <th scope="col" className="num">
                  Saved
                </th>
                <th scope="col" className="num">
                  Longest
                </th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((c) => (
                <tr key={c.id + c.page + c.name}>
                  <th scope="row">
                    <button
                      type="button"
                      className="ad-text"
                      onClick={() => onShow(c.page || c.name)}
                    >
                      {c.name}
                    </button>
                    {c.id && (
                      <small>
                        Followed{c.notes && ". " + c.notes.slice(0, 80)}
                      </small>
                    )}
                  </th>
                  <td className="num">{count(c.ads)}</td>
                  <td className="num">{count(c.running)}</td>
                  <td className="num">{count(c.saved)}</td>
                  <td className="num">
                    {c.longest ? many(c.longest, "day") : "–"}
                  </td>
                  <td>
                    <RowMenu
                      label={c.name}
                      actions={[
                        ...(may
                          ? [
                              {
                                label: c.id ? "Edit" : "Follow",
                                onSelect: () => edit(c),
                              },
                              { label: "Block", onSelect: () => void block(c) },
                            ]
                          : []),
                        {
                          label: "Open in Meta's Ad Library",
                          onSelect: () =>
                            void window.open(
                              library(c.name, c.page),
                              "_blank",
                              "noreferrer",
                            ),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </>
  );
}

function Blocked({ open, may, work }: Tools) {
  const read = useList<Block[]>("/advertising/research/blocks", { maxAge });
  return (
    <>
      {may && (
        <div className="ad-bar">
          <button type="button" onClick={() => open({ kind: "block" })}>
            <Plus size={16} aria-hidden="true" />
            Block a Company or Word
          </button>
        </div>
      )}
      <ListState
        read={read}
        loading="Loading…"
        empty={
          <Empty title="Nothing Blocked">
            Searches leave out the ads of blocked companies and with blocked
            words.
          </Empty>
        }
      >
        <TableWrap label="Blocked" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Blocked</th>
                <th scope="col">Kind</th>
                <th scope="col">Why</th>
                <th scope="col">By</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((b) => (
                <tr key={b.id}>
                  <th scope="row">{b.value}</th>
                  <td>{b.what === "word" ? "Word" : "Company"}</td>
                  <td>{b.why}</td>
                  <td>{b.createdBy}</td>
                  <td>
                    {may && (
                      <button
                        type="button"
                        aria-label={"Allow " + b.value + " again"}
                        onClick={() =>
                          void work.run(() =>
                            removeKept("research/blocks", b.id),
                          )
                        }
                      >
                        Allow Again
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </>
  );
}

function Usage({ use }: { use: Research }) {
  return (
    <div className="ad-stack">
      <Panel title="Requests to Meta">
        <MetricStrip
          label="Requests to Meta"
          items={[
            { label: "Used This Hour", value: count(use.used) },
            {
              label: "Left This Hour",
              value: count(use.left),
              detail: use.minutes
                ? `More in ${many(use.minutes, "minute")}`
                : undefined,
            },
            { label: "Allowed an Hour", value: count(use.limit) },
          ]}
        />
      </Panel>
      <Panel title="Each Day" flush>
        {use.days.length === 0 ? (
          <Empty title="No Searches Yet">What searches use shows here.</Empty>
        ) : (
          <TableWrap label="Searches each day" className="ad-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Day</th>
                  <th scope="col" className="num">
                    Searches
                  </th>
                  <th scope="col" className="num">
                    Requests
                  </th>
                  <th scope="col" className="num">
                    Ads Found
                  </th>
                  <th scope="col" className="num">
                    New
                  </th>
                </tr>
              </thead>
              <tbody>
                {use.days.map((d) => (
                  <tr key={d.day}>
                    <th scope="row">{day(d.day)}</th>
                    <td className="num">{count(d.searches)}</td>
                    <td className="num">{count(d.calls)}</td>
                    <td className="num">{count(d.found)}</td>
                    <td className="num">{count(d.kept)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {use.runs.length > 0 && (
        <Panel title="Last Searches" flush>
          <TableWrap label="Last searches" className="ad-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Search</th>
                  <th scope="col">By</th>
                  <th scope="col">When</th>
                  <th scope="col">Result</th>
                </tr>
              </thead>
              <tbody>
                {use.runs.map((r, i) => (
                  <tr key={i}>
                    <th scope="row">
                      {r.name}
                      <small>{region(r.country)}</small>
                    </th>
                    <td>{r.by}</td>
                    <td>
                      <Ago at={r.at} />
                    </td>
                    <td>
                      {r.message ||
                        `${many(r.found, "ad")}, ${r.new} new, ${r.repeats} seen before, ${r.blocked} blocked`}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      )}
    </div>
  );
}
