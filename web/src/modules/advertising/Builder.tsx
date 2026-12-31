// The campaign builder: one page with the ads beside it. It saves itself,
// says what is missing as people work, and publishes everything paused
// (docs/ADVERTISING.md).
import {
  useDeferredValue,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  Bookmark,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  Images,
  Pencil,
  Plus,
  Send,
  Sparkles,
  TriangleAlert,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Combobox } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import { Empty, Field, TableWrap } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { keywordOf, newSet } from "./Campaigns";
import { BriefForm, emptyBrief, useShelves } from "./Create";
import {
  newId,
  count,
  many,
  money,
  networkNames,
  pageHash,
  type Account,
  type NetworkId,
} from "./model";
import {
  Amount,
  AssetPicker,
  EditDialog,
  Pick,
  Said,
  Segments,
  Text,
  Thumb,
  Tick,
  Whole,
  blank,
  changed,
  maxAge,
  useMe,
  useWork,
} from "./parts";
import type {
  AdSet,
  Asset,
  Brief,
  Choice,
  CopyList,
  Draft,
  Job,
  Keyword,
  Named,
  NetworkForm,
  Option,
  Preflight,
  PlannedAd,
  SearchAd,
  Settings,
} from "./types";

type Part = "goal" | "budget" | "who" | "page" | "ads";
type Edit = (change: Partial<Draft> | ((d: Draft) => Partial<Draft>)) => void;

export default function Builder({
  id,
  onClose,
}: {
  id: string;
  onClose: () => void;
}) {
  const me = useMe();
  const read = useList<Draft>("/advertising/drafts/" + id, {
    maxAge: 0,
    isEmpty: () => false,
  });
  const forms = useList<NetworkForm[]>("/advertising/forms", {
    maxAge: 600_000,
  }).data;
  // The draft on the server is only where this page starts from.
  const [start, setStart] = useState<Draft | null>(null);
  useEffect(() => {
    if (read.data && !read.refreshing) setStart((now) => now ?? read.data!);
  }, [read.data, read.refreshing]);
  const a = me.accounts.find((x) => x.id === start?.accountId),
    form = forms?.find((f) => f.network === a?.network);
  return (
    <ListState read={read} loading="Loading the draft…" empty={null}>
      {start && a && form ? (
        <Desk start={start} account={a} form={form} onClose={onClose} />
      ) : (
        me.known &&
        start &&
        !a && (
          <Empty title="Its Ad Account Is Gone">
            The account is no longer used, or no longer shared with you.
          </Empty>
        )
      )}
    </ListState>
  );
}

const sections: [Part, string][] = [
  ["goal", "Account and Goal"],
  ["budget", "Budget and Schedule"],
  ["who", "Who Sees It"],
  ["page", "Page, Link and Tracking"],
  ["ads", "Ads"],
];

function Desk({
  start,
  account: a,
  form,
  onClose,
}: {
  start: Draft;
  account: Account;
  form: NetworkForm;
  onClose: () => void;
}) {
  const [d, setD] = useState(start),
    [saved, setSaved] = useState(start),
    [state, setState] = useState<"saved" | "saving" | string>("saved"),
    [checks, setChecks] = useState<Preflight | null>(null),
    [open, setOpen] = useState<Part>(
      start.objective && start.sets[0]?.places.length ? "ads" : "goal",
    ),
    [dialog, setDialog] = useState<"publish" | "preset" | null>(null),
    [job, setJob] = useState<Job | null>(null),
    [assets, setAssets] = useState<Record<string, Asset>>({});
  const edit: Edit = (change) =>
    setD((now) => ({
      ...now,
      ...(typeof change === "function" ? change(now) : change),
    }));
  const latest = useRef(d),
    server = useRef(start),
    busy = useRef<Promise<unknown>>(Promise.resolve());
  latest.current = d;
  // One save at a time, each from what the last one gave back.
  const save = () => {
    const next = busy.current.then(async () => {
      const mine = latest.current;
      if (mine === server.current) return;
      setState("saving");
      const s = await api<Draft>("/advertising/drafts/" + d.id, "PUT", {
        ...mine,
        revision: server.current.revision,
      });
      server.current = latest.current === mine ? { ...mine, ...s } : s;
      if (latest.current === mine) {
        latest.current = server.current;
        setD(server.current);
      }
      setSaved(server.current);
      setState("saved");
      changed();
    });
    busy.current = next.catch((e) => setState(message(e)));
    return next;
  };
  const dirty = d !== saved && d !== server.current;
  useEffect(() => {
    if (d === server.current) return;
    const t = window.setTimeout(() => void save().catch(() => {}), 1200);
    return () => window.clearTimeout(t);
    // save reads what is latest by itself.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [d]);
  useEffect(() => {
    const ask = (e: BeforeUnloadEvent) => {
      if (latest.current !== server.current) e.preventDefault();
    };
    addEventListener("beforeunload", ask);
    return () => {
      removeEventListener("beforeunload", ask);
      if (latest.current !== server.current) void save().catch(() => {});
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // What is missing is looked at again after each save.
  const check = async () => {
    const c = await api<Preflight>(`/advertising/drafts/${d.id}/check`);
    setChecks(c);
    return c;
  };
  useEffect(() => {
    let gone = false;
    api<Preflight>(`/advertising/drafts/${d.id}/check`).then(
      (c) => !gone && setChecks(c),
      () => {},
    );
    return () => {
      gone = true;
    };
  }, [saved, d.id]);
  const wanted = [
    ...new Set(d.pictures.flatMap((p) => [p.asset, p.cover]).filter(Boolean)),
  ]
    .filter((x) => !assets[x])
    .join(",");
  useEffect(() => {
    if (!wanted) return;
    void Promise.allSettled(
      wanted.split(",").map((x) => api<Asset>("/advertising/library/" + x)),
    ).then((list) =>
      setAssets((now) => ({
        ...now,
        ...Object.fromEntries(
          list.flatMap((r) =>
            r.status === "fulfilled" ? [[r.value.id, r.value]] : [],
          ),
        ),
      })),
    );
  }, [wanted]);

  const done = d.state === "published" || d.state === "publishing";
  const wrong = (part: Part) =>
    (checks?.checks ?? []).filter((c) => c.part === part && c.state !== "ok");
  const about: Record<Part, string> = {
    goal: goalText(d, a, form),
    budget: budgetText(d, a, form),
    who: whoText(d, form),
    page: pageText(d, a),
    ads: "",
  };
  const props = { d, edit, account: a, form, assets, setAssets };
  const bodies: Record<Part, () => ReactNode> = {
    goal: () => <Goal {...props} />,
    budget: () => <Money {...props} />,
    who: () =>
      a.network === "google" ? <SearchWho {...props} /> : <Who {...props} />,
    page: () => <PageAndLink {...props} />,
    ads: () =>
      a.network === "google" ? (
        <SearchAds {...props} />
      ) : (
        <Ads
          {...props}
          save={save}
          onServer={(s) => {
            server.current = s;
            latest.current = s;
            setD(s);
            setSaved(s);
          }}
        />
      ),
  };
  return (
    <>
      <h1 className="sr-only">{d.name || "New campaign"}</h1>
      <header className="ad-builder-head">
        <div>
          <button type="button" onClick={onClose}>
            <ChevronLeft size={16} aria-hidden="true" />
            Drafts
          </button>
          <label>
            <span className="sr-only">Campaign name</span>
            <input
              className="ad-title"
              maxLength={200}
              value={d.name}
              disabled={done}
              onChange={(e) => edit({ name: e.target.value })}
            />
          </label>
          <p className="muted small" role="status">
            {state === "saving"
              ? "Saving…"
              : state === "saved"
                ? dirty
                  ? "Not saved yet"
                  : "Saved"
                : "Not saved: " + state}
            . {networkNames[a.network]}, {a.name}.
          </p>
        </div>
        <button type="button" onClick={() => setDialog("preset")}>
          <Bookmark size={16} aria-hidden="true" />
          Save as Preset
        </button>
        {!done && (
          <button
            type="button"
            className="primary"
            onClick={async () => {
              try {
                await save();
                await check();
                setDialog("publish");
              } catch (e) {
                setState(message(e));
              }
            }}
          >
            <Send size={16} aria-hidden="true" />
            Review and Publish
          </button>
        )}
      </header>
      {(done || d.state === "failed") && (
        <p className="notice" role="status">
          {d.state === "failed"
            ? "Publishing stopped part way. Change what is wrong here, then try again in the queue."
            : d.state === "publishing"
              ? "It is being published now."
              : "This campaign is published. Change it under Campaigns."}{" "}
          <a href={pageHash("queue", { job: d.jobId })}>Open the Queue</a>
        </p>
      )}
      <div className="ad-work ad-work-wide">
        <div className="ad-stack">
          {sections.map(([part, title]) => {
            const bad = wrong(part),
              worst = bad.some((c) => c.state === "error")
                ? "error"
                : bad[0]?.state,
              on = open === part && !done;
            return (
              <section
                key={part}
                className="rpanel ad-section"
                aria-labelledby={"ad-part-" + part}
              >
                <header>
                  <span className={"ad-mark " + (worst ?? "ok")}>
                    {!checks ? (
                      <Pencil size={20} aria-hidden="true" />
                    ) : worst === "error" ? (
                      <CircleAlert
                        size={20}
                        aria-label="Something is missing"
                      />
                    ) : worst ? (
                      <TriangleAlert size={20} aria-label="Look at it" />
                    ) : (
                      <CircleCheck size={20} aria-label="Ready" />
                    )}
                  </span>
                  <div>
                    <h2 id={"ad-part-" + part}>{title}</h2>
                    <p className="muted small">
                      {part === "ads"
                        ? many(checks?.ads.length ?? 0, "ad")
                        : about[part]}
                    </p>
                  </div>
                  {!done && !on && (
                    <button
                      type="button"
                      aria-label={"Edit " + title}
                      onClick={() => setOpen(part)}
                    >
                      Edit
                    </button>
                  )}
                </header>
                {on && (
                  <div className="ad-section-body">
                    {bodies[part]()}
                    {bad.length > 0 && <Checks list={bad} />}
                  </div>
                )}
              </section>
            );
          })}
        </div>
        <div className="ad-stack ad-beside">
          <Preview
            d={d}
            account={a}
            ads={checks?.ads ?? []}
            assets={assets}
            form={form}
          />
          <Panel title="Before You Publish">
            {checks ? (
              <>
                <Checks
                  list={checks.checks}
                  onOpen={(p) => setOpen(p as Part)}
                />
                <Facts items={sums(checks, a)} />
              </>
            ) : (
              <p className="muted">Looking it over…</p>
            )}
          </Panel>
        </div>
      </div>
      {dialog === "preset" && (
        <EditDialog
          title="Save as Preset"
          start={{ name: d.name, topic: "" }}
          save={(v) =>
            api("/advertising/presets", "POST", {
              ...blank,
              ...v,
              network: a.network,
              draft: { ...d, ...blank },
            })
          }
          onClose={() => setDialog(null)}
        >
          {(v, set) => (
            <>
              <p>
                It keeps the goal, budget, audiences, page, tracking and texts,
                without pictures and dates.
              </p>
              <Text
                label="Name"
                required
                max={120}
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Text
                label="Topic"
                max={120}
                value={v.topic}
                onChange={(topic) => set({ topic })}
                hint="Groups presets, such as by the business they are for."
              />
            </>
          )}
        </EditDialog>
      )}
      {dialog === "publish" && checks && (
        <EditDialog
          title={"Publish " + d.name}
          medium
          saveLabel="Publish Paused"
          start={{}}
          save={async () => {
            if (!checks.ready)
              throw new Error("Put right what is marked with an error first");
            const j = await api<Job>(
              `/advertising/drafts/${d.id}/publish`,
              "POST",
              { revision: server.current.revision },
            );
            setJob(j);
            const s = await api<Draft>("/advertising/drafts/" + d.id);
            server.current = s;
            latest.current = s;
            setD(s);
            setSaved(s);
          }}
          onClose={() => setDialog(null)}
        >
          {() => (
            <>
              <p>
                This makes everything on {networkNames[a.network]} paused.
                Nothing is spent until someone starts it.
              </p>
              <TableWrap label="What is made" className="ad-table">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">What</th>
                      <th scope="col" className="num">
                        How Many
                      </th>
                      <th scope="col">Details</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr>
                      <th scope="row">Campaign</th>
                      <td className="num">{checks.campaigns}</td>
                      <td>
                        {about.goal} {about.budget}
                      </td>
                    </tr>
                    <tr>
                      <th scope="row">
                        {a.network === "google" ? "Ad Group" : "Ad Sets"}
                      </th>
                      <td className="num">{checks.sets}</td>
                      <td>{about.who}</td>
                    </tr>
                    <tr>
                      <th scope="row">Ads</th>
                      <td className="num">{checks.ads.length}</td>
                      <td>
                        {checks.ads
                          .slice(0, 3)
                          .map((x) => x.name)
                          .join(", ")}
                        {checks.ads.length > 3 && " and more"}
                      </td>
                    </tr>
                  </tbody>
                </table>
              </TableWrap>
              {d.launch && checks.startsAt && (
                <p>
                  It starts by itself on {d.start.replace("T", " at ")},{" "}
                  {a.zone.replaceAll("_", " ")} time
                  {checks.approval ? ", once approved" : ""}.
                </p>
              )}
              {checks.approval && d.launch && (
                <p className="notice">
                  {checks.approval}. The paused ads are made right away.
                </p>
              )}
              <Checks list={checks.checks.filter((c) => c.state !== "ok")} />
            </>
          )}
        </EditDialog>
      )}
      {job && (
        <div className="success" role="status">
          {job.title} is in the Publishing Queue.{" "}
          <a href={pageHash("queue", { job: job.id })}>Watch It There</a>
        </div>
      )}
    </>
  );
}

function sums(c: Preflight, a: Account): [string, ReactNode][] {
  const out: [string, ReactNode][] = [
    [
      "Makes",
      [
        c.campaigns && many(c.campaigns, "campaign"),
        c.sets && many(c.sets, a.network === "google" ? "ad group" : "ad set"),
        many(c.ads.length, "ad"),
      ]
        .filter(Boolean)
        .join(", "),
    ],
    ["Most It Can Spend", money(c.daily, a.currency) + " a day"],
  ];
  if (c.left !== null)
    out.push(["Left in the Limit", money(c.left, a.currency) + " this month"]);
  if (c.approval) out.push(["Approval", c.approval]);
  return out;
}

function Checks({
  list,
  onOpen,
}: {
  list: Preflight["checks"];
  onOpen?: (part: string) => void;
}) {
  return (
    <ul className="ad-checks">
      {list.map((c, i) => (
        <li key={i} className={c.state}>
          {c.state === "ok" ? (
            <CircleCheck size={18} aria-label="Fine" />
          ) : c.state === "warning" ? (
            <TriangleAlert size={18} aria-label="Look at it" />
          ) : (
            <CircleAlert size={18} aria-label="Missing" />
          )}
          {onOpen && c.state !== "ok" ? (
            <button
              type="button"
              className="ad-text"
              onClick={() => onOpen(c.part)}
            >
              {c.title}
            </button>
          ) : (
            <span>{c.title}</span>
          )}
        </li>
      ))}
    </ul>
  );
}

// ---- what each section says when it is closed

const nameOf = (list: Option[], id: string) =>
  list.find((o) => o.id === id)?.name ?? "";

function goalText(d: Draft, a: Account, form: NetworkForm) {
  const o = form.objectives.find((x) => x.id === d.objective);
  return `${a.name}, ${a.currency}. ${
    d.campaignId
      ? "Adds to an existing campaign"
      : `New campaign for ${o?.name.toLowerCase() ?? "nothing yet"}`
  }.${d.special.length ? ` Special category: ${d.special.map((s) => nameOf(form.special, s)).join(", ")}.` : ""}`;
}

function budgetText(d: Draft, a: Account, form: NetworkForm) {
  const amount =
    d.budgetAt === "campaign"
      ? d.budget
      : d.sets.reduce((n, s) => n + s.budget, 0);
  return `${amount ? `${money(amount, a.currency)} a day${d.budgetAt === "campaign" ? " shared by the ad sets" : ", set for each ad set"}` : "No budget yet"}, ${nameOf(form.bids, d.bid).toLowerCase()}.${d.start ? ` Starts ${d.start.replace("T", ", ")}.` : ""}`;
}

function whoText(d: Draft, form: NetworkForm) {
  const s = d.sets[0];
  if (!s) return "Nobody yet.";
  const places =
    s.places
      .map((p) => p.name)
      .slice(0, 3)
      .join(", ") || "No place yet";
  if (form.network === "google")
    return `${places}. ${many(d.search.keywords?.length ?? 0, "keyword")}.`;
  return `${many(d.sets.length, "ad set")}. ${places}, ages ${s.ageFrom} to ${s.ageTo}.`;
}

function pageText(d: Draft, a: Account) {
  const from = a.network === "tiktok" ? d.identity.name : d.page.name;
  return [from, d.link.replace(/^https?:\/\//, "") || "No link yet"]
    .filter(Boolean)
    .join(". ");
}

// ---- choosing what is at the network

/** NetworkPick finds a page, pixel, place or audience at the network. */
function NetworkPick({
  account,
  kind,
  page,
  label,
  value,
  onChange,
  many: several,
  hint,
}: {
  account: string;
  kind: string;
  /** page is the Facebook Page an Instagram account belongs to. */
  page?: string;
  label: string;
  value: Named[];
  onChange: (list: Named[]) => void;
  many?: boolean;
  hint?: string;
}) {
  const [text, setText] = useState<string | null>(null),
    [touched, setTouched] = useState(false);
  const term = useDeferredValue((text ?? "").trim());
  const [asked, setAsked] = useState("");
  useEffect(() => {
    const t = window.setTimeout(() => setAsked(term), 300);
    return () => window.clearTimeout(t);
  }, [term]);
  const q = new URLSearchParams({ q: asked });
  if (page) q.set("page", page);
  const read = useList<Choice[]>(
    touched ? `/advertising/accounts/${account}/choices/${kind}?` + q : null,
    {
      maxAge: 300_000,
      keep: `advertising-choice-${kind}`,
      isEmpty: () => false,
    },
  );
  const found = (read.data ?? []).filter(
    (c) => !value.some((v) => v.id === c.id),
  );
  const pick = (id: string) => {
    const c = found.find((x) => x.id === id);
    if (!c) return;
    const named: Named = {
      id: c.id,
      name: c.name,
      ...(c.kind ? { kind: c.kind } : {}),
    };
    onChange(several ? [...value, named] : [named]);
    setText(null);
  };
  return (
    <>
      <Field label={label} hint={hint}>
        <Combobox
          text={text ?? (several ? "" : (value[0]?.name ?? ""))}
          onText={setText}
          onFocus={() => setTouched(true)}
          onBlur={() => setText(null)}
          busy={read.loading || term !== asked}
          options={found.map((c) => ({
            value: c.id,
            label: c.name,
            detail: [c.kind, c.about].filter(Boolean).join(", "),
          }))}
          onPick={pick}
          pickFirst
        />
      </Field>
      {touched && read.error && (
        <p className="muted small">{message(read.error)}</p>
      )}
      {several && value.length > 0 && (
        <ul className="ad-chips" aria-label={label}>
          {value.map((v) => (
            <li key={v.id}>
              {v.name}
              {v.radius
                ? `, ${v.radius} ${v.unit === "mile" ? "miles" : "km"} around`
                : ""}
              <button
                type="button"
                aria-label={"Remove " + v.name}
                onClick={() => onChange(value.filter((x) => x.id !== v.id))}
              >
                <X size={14} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

type SectionProps = {
  d: Draft;
  edit: Edit;
  account: Account;
  form: NetworkForm;
  assets: Record<string, Asset>;
  setAssets: (
    change: (now: Record<string, Asset>) => Record<string, Asset>,
  ) => void;
};

function Goal({ d, edit, account: a, form }: SectionProps) {
  const campaigns = useList<Choice[]>(
    a.network === "google"
      ? null
      : `/advertising/accounts/${a.id}/things/campaign`,
    { maxAge },
  ).data;
  return (
    <>
      <div className="form-grid">
        <Pick
          label="What It Is For"
          value={d.objective}
          options={form.objectives.map((o) => [o.id, o.name] as const)}
          onChange={(objective) => {
            const o = form.objectives.find((x) => x.id === objective);
            edit((now) => ({
              objective,
              sets: now.sets.map((s) => ({
                ...s,
                goal: o?.goals[0]?.id ?? "",
                event: o?.events[0]?.id ?? "",
              })),
            }));
          }}
        />
        {a.network !== "google" && (
          <Pick
            label="Campaign"
            value={d.campaignId}
            onChange={(campaignId) => edit({ campaignId })}
            options={[
              ["", "Make a New One"],
              ...(campaigns ?? []).map(
                (c) => [c.id, "Add to " + c.name] as const,
              ),
            ]}
          />
        )}
      </div>
      {form.special.length > 0 && (
        <fieldset>
          <legend>Special Categories</legend>
          <p className="muted small">
            Ads about these follow rules of their own. The network turns ads
            down that do not say so.
          </p>
          <div className="ad-two">
            {form.special.map((s) => (
              <Tick
                key={s.id}
                label={s.name}
                checked={d.special.includes(s.id)}
                onChange={(on) =>
                  edit({
                    special: on
                      ? [...d.special, s.id]
                      : d.special.filter((x) => x !== s.id),
                  })
                }
              />
            ))}
          </div>
        </fieldset>
      )}
      {d.special.length > 0 && a.network === "meta" && (
        <Text
          label="Countries It Applies In"
          value={d.specialCountries.join(", ")}
          onChange={(t) =>
            edit({ specialCountries: t.toUpperCase().split(/,\s*/) })
          }
          hint="Two letters each, such as US, CA."
        />
      )}
      {a.network === "google" && (
        <Tick
          label="Carries political advertising in the European Union"
          checked={d.search.political}
          onChange={(political) => edit({ search: { ...d.search, political } })}
        />
      )}
    </>
  );
}

function Money({ d, edit, account: a, form }: SectionProps) {
  return (
    <>
      {a.network !== "google" && (
        <Field label="Who Holds the Budget">
          <Segments
            label="Who holds the budget"
            value={d.budgetAt}
            onChange={(budgetAt) => edit({ budgetAt })}
            options={[
              ["campaign", "The Campaign"],
              ["set", "Each Ad Set"],
            ]}
          />
        </Field>
      )}
      <div className="form-grid">
        {d.budgetAt === "campaign" ? (
          <Amount
            label="Daily Budget"
            currency={a.currency}
            required
            value={d.budget}
            onChange={(budget) => edit({ budget })}
          />
        ) : (
          d.sets.map((s, i) => (
            <Amount
              key={s.id}
              label={"Daily Budget of " + s.name}
              currency={a.currency}
              required
              value={s.budget}
              onChange={(budget) =>
                edit((now) => ({
                  sets: now.sets.map((x, j) =>
                    j === i ? { ...x, budget } : x,
                  ),
                }))
              }
            />
          ))
        )}
        <Pick
          label="How to Bid"
          value={d.bid}
          options={form.bids.map((b) => [b.id, b.name] as const)}
          onChange={(bid) => edit({ bid })}
        />
        {(d.bid === "cap" || d.bid === "bidcap") && (
          <Amount
            label={d.bid === "cap" ? "Cost per Result" : "Highest Bid"}
            currency={a.currency}
            required
            value={d.bidAmount}
            onChange={(bidAmount) => edit({ bidAmount })}
          />
        )}
        <Text
          label="Starts"
          type="datetime-local"
          value={d.start}
          onChange={(start) => edit({ start })}
          hint={`${a.zone.replaceAll("_", " ")} time, the account's own.`}
        />
        <Text
          label="Ends"
          type="datetime-local"
          value={d.end}
          onChange={(end) => edit({ end })}
          hint="Empty runs it until someone pauses it."
        />
      </div>
      <Tick
        label="Start it by itself at that time"
        detail="It spends money from then on, so your approval rules apply. Without this, someone starts it under Campaigns."
        checked={d.launch}
        disabled={!d.start}
        onChange={(launch) => edit({ launch })}
      />
    </>
  );
}

function Who({ d, edit, account: a, form }: SectionProps) {
  const [open, setOpen] = useState(d.sets[0]?.id ?? "");
  const o = form.objectives.find((x) => x.id === d.objective);
  const existing = useList<Choice[]>(
    d.campaignId ? `/advertising/accounts/${a.id}/things/set` : null,
    { maxAge },
  ).data;
  const s = d.sets.find((x) => x.id === open) ?? d.sets[0];
  const put = (change: Partial<AdSet>) =>
    edit((now) => ({
      sets: now.sets.map((x) => (x.id === s?.id ? { ...x, ...change } : x)),
    }));
  const pick = { account: a.id, many: true };
  const special = d.special.length > 0;
  return (
    <>
      <div className="ad-actions">
        {d.sets.length > 0 && (
          <Segments
            label="Ad sets"
            value={s?.id ?? ""}
            options={d.sets.map((x) => [x.id, x.name] as const)}
            onChange={setOpen}
          />
        )}
        <button
          type="button"
          disabled={d.sets.length >= 20}
          onClick={() => {
            const next = s
              ? {
                  ...s,
                  id: newId(),
                  externalId: "",
                  name: `Audience ${d.sets.length + 1}`,
                }
              : newSet(form, d.objective, d.sets.length + 1);
            edit({ sets: [...d.sets, next] });
            setOpen(next.id);
          }}
        >
          <Plus size={16} aria-hidden="true" />
          Add Ad Set
        </button>
      </div>
      {s && (
        <div key={s.id}>
          <div className="form-grid">
            <Text
              label="Name"
              required
              max={200}
              value={s.name}
              onChange={(name) => put({ name })}
            />
            {existing && existing.length > 0 && (
              <Pick
                label="Ad Set"
                value={s.externalId}
                onChange={(externalId) =>
                  put({
                    externalId,
                    name:
                      existing.find((x) => x.id === externalId)?.name ?? s.name,
                  })
                }
                options={[
                  ["", "Make a New One"],
                  ...existing.map((c) => [c.id, "Add to " + c.name] as const),
                ]}
              />
            )}
          </div>
          {!s.externalId && (
            <>
              <div className="form-grid">
                <Pick
                  label="Aim For"
                  value={s.goal}
                  options={(o?.goals ?? []).map((g) => [g.id, g.name] as const)}
                  onChange={(goal) => put({ goal })}
                />
                {(o?.events.length ?? 0) > 0 && (
                  <Pick
                    label="What Counts as a Result"
                    value={s.event}
                    options={o!.events.map((g) => [g.id, g.name] as const)}
                    onChange={(event) => put({ event })}
                  />
                )}
                {(o?.events.length ?? 0) > 0 && (
                  <NetworkPick
                    account={a.id}
                    kind="pixels"
                    label="Pixel"
                    value={s.pixel.id ? [s.pixel] : []}
                    onChange={([pixel]) =>
                      put({ pixel: { id: pixel.id, name: pixel.name } })
                    }
                    hint="What sees the result on your website."
                  />
                )}
                {form.credits.length > 0 && (
                  <Pick
                    label="Credit a Result Within"
                    value={s.credit}
                    options={form.credits.map((g) => [g.id, g.name] as const)}
                    onChange={(credit) => put({ credit })}
                  />
                )}
              </div>
              <NetworkPick
                {...pick}
                kind="places"
                label="Places"
                value={s.places}
                onChange={(places) => put({ places })}
              />
              {s.places
                .filter((p) => p.kind === "city")
                .map((p) => (
                  <Whole
                    key={p.id}
                    label={`Kilometers Around ${p.name}`}
                    min={0}
                    max={80}
                    value={p.radius ?? 0}
                    onChange={(radius) =>
                      put({
                        places: s.places.map((x) =>
                          x.id === p.id
                            ? { ...x, radius: radius || 0, unit: "kilometer" }
                            : x,
                        ),
                      })
                    }
                    hint="0 is the city itself."
                  />
                ))}
              {a.network === "meta" && (
                <NetworkPick
                  {...pick}
                  kind="places"
                  label="Leave Out Places"
                  value={s.leaveOut}
                  onChange={(leaveOut) => put({ leaveOut })}
                />
              )}
              <div className="form-grid">
                <Whole
                  label="From Age"
                  min={13}
                  max={65}
                  value={s.ageFrom}
                  onChange={(ageFrom) => put({ ageFrom })}
                />
                <Whole
                  label="To Age"
                  min={18}
                  max={65}
                  value={s.ageTo}
                  onChange={(ageTo) => put({ ageTo })}
                  hint="65 means 65 and older."
                />
                <Pick
                  label="Gender"
                  value={s.gender}
                  onChange={(gender) => put({ gender })}
                  options={[
                    ["all", "Everyone"],
                    ["women", "Women"],
                    ["men", "Men"],
                  ]}
                />
              </div>
              {special && (
                <p className="notice">
                  A special category must reach every age and gender.
                </p>
              )}
              <NetworkPick
                {...pick}
                kind="audiences"
                label="Include Audiences"
                value={s.include}
                onChange={(include) => put({ include })}
              />
              <NetworkPick
                {...pick}
                kind="audiences"
                label="Leave Out Audiences"
                value={s.exclude}
                onChange={(exclude) => put({ exclude })}
              />
              <div className="form-grid">
                <div>
                  <NetworkPick
                    {...pick}
                    kind="interests"
                    label="Interests"
                    value={s.interests}
                    onChange={(interests) => put({ interests })}
                  />
                </div>
                <div>
                  <NetworkPick
                    {...pick}
                    kind="languages"
                    label="Languages"
                    value={s.languages}
                    onChange={(languages) => put({ languages })}
                  />
                </div>
              </div>
              <Choose
                title="Placements"
                every={`Let ${networkNames[a.network]} Choose`}
                options={form.placements}
                value={s.placements}
                onChange={(placements) => put({ placements })}
              />
              <Choose
                title="Devices"
                every="Every Device"
                options={form.devices}
                value={s.devices}
                onChange={(devices) => put({ devices })}
              />
              <Tick
                label={`Let ${networkNames[a.network]} reach beyond this audience when it finds better results`}
                checked={s.broaden}
                onChange={(broaden) => put({ broaden })}
              />
            </>
          )}
          {d.sets.length > 1 && (
            <button
              type="button"
              onClick={() => {
                edit({ sets: d.sets.filter((x) => x.id !== s.id) });
                setOpen("");
              }}
            >
              Remove This Ad Set
            </button>
          )}
        </div>
      )}
    </>
  );
}

// Choose is a list of ticks where none ticked means all.
function Choose({
  title,
  every,
  options,
  value,
  onChange,
}: {
  title: string;
  every: string;
  options: Option[];
  value: string[];
  onChange: (list: string[]) => void;
}) {
  const [own, setOwn] = useState(value.length > 0);
  if (!options.length) return null;
  return (
    <fieldset>
      <legend>{title}</legend>
      <Segments
        label={title}
        value={own ? "own" : "all"}
        options={[
          ["all", every],
          ["own", "Choose by Hand"],
        ]}
        onChange={(v) => {
          setOwn(v === "own");
          if (v === "all") onChange([]);
        }}
      />
      {own && (
        <div className="ad-two">
          {options.map((p) => (
            <Tick
              key={p.id}
              label={p.name}
              checked={value.includes(p.id)}
              onChange={(on) =>
                onChange(
                  on ? [...value, p.id] : value.filter((x) => x !== p.id),
                )
              }
            />
          ))}
        </div>
      )}
    </fieldset>
  );
}

function PageAndLink({ d, edit, account: a }: SectionProps) {
  const settings = useList<Settings>("/advertising/settings", {
    maxAge: 60_000,
    isEmpty: () => false,
  }).data;
  const usual = settings?.accountTracking?.[a.id] || settings?.tracking;
  return (
    <>
      {a.network === "meta" && (
        <div className="form-grid">
          <NetworkPick
            account={a.id}
            kind="pages"
            label="Facebook Page"
            value={d.page.id ? [d.page] : []}
            onChange={([page]) =>
              edit({
                page: { id: page.id, name: page.name },
                instagram: { id: "", name: "" },
              })
            }
          />
          {d.page.id && (
            <NetworkPick
              account={a.id}
              kind="instagram"
              page={d.page.id}
              label="Instagram Account"
              value={d.instagram.id ? [d.instagram] : []}
              onChange={([x]) =>
                edit({ instagram: { id: x.id, name: x.name } })
              }
              hint="Without one, the Page's name shows there."
            />
          )}
        </div>
      )}
      {a.network === "tiktok" && <Identities d={d} edit={edit} account={a} />}
      <Text
        label="Link"
        type="url"
        required
        max={2000}
        value={d.link}
        placeholder="https://"
        onChange={(link) => edit({ link })}
        hint="The page the ads lead to. It is opened once to see that it answers."
      />
      <Text
        label="Tracking"
        max={1000}
        value={d.tracking}
        onChange={(tracking) => edit({ tracking })}
        hint="Added to every link, such as utm_source=facebook&utm_campaign={{campaign.name}}."
      />
      {usual && usual !== d.tracking && (
        <button type="button" onClick={() => edit({ tracking: usual })}>
          Use the Account's Default
        </button>
      )}
    </>
  );
}

function Identities({
  d,
  edit,
  account: a,
}: Pick3<SectionProps, "d" | "edit" | "account">) {
  const read = useList<Choice[]>(
    `/advertising/accounts/${a.id}/choices/identities`,
    { maxAge: 300_000 },
  );
  return (
    <ListState
      read={read}
      loading="Loading TikTok accounts…"
      empty={
        <p className="muted">This account has no identity at TikTok yet.</p>
      }
    >
      <Pick
        label="Shown As"
        required
        value={d.identity.id}
        options={[
          ...(d.identity.id ? [] : [["", "Choose an account"] as const]),
          ...(read.data ?? []).map((c) => [c.id, c.name] as const),
        ]}
        onChange={(id) => {
          const c = read.data?.find((x) => x.id === id);
          if (c)
            edit({
              identity: {
                id: c.id,
                name: c.name,
                kind: c.kind,
                center: c.about,
              },
            });
        }}
      />
    </ListState>
  );
}
type Pick3<T, K extends keyof T> = { [P in K]: T[P] };

// ---- the ads: pictures across, texts down, a tick for each ad

function Ads({
  d,
  edit,
  account: a,
  form,
  assets,
  setAssets,
  save,
  onServer,
}: SectionProps & {
  save: () => Promise<unknown>;
  onServer: (d: Draft) => void;
}) {
  const work = useWork();
  const [picking, setPicking] = useState(false),
    [cover, setCover] = useState(""),
    [writing, setWriting] = useState(false),
    [text, setText] = useState("");
  const on = (picture: string, t: string) =>
    d.pairs.some((p) => p.picture === picture && p.text === t);
  const flip = (picture: string, t: string) =>
    edit((now) => ({
      pairs: on(picture, t)
        ? now.pairs.filter((p) => !(p.picture === picture && p.text === t))
        : [...now.pairs, { picture, text: t, name: "" }],
    }));
  const match = (way: string) =>
    work.run(async () => {
      await save();
      onServer(
        await api<Draft>(`/advertising/drafts/${d.id}/match`, "POST", {
          way,
          sets: 0,
        }),
      );
    });
  const editing = d.texts.find((t) => t.id === text);
  const put = (change: Partial<Draft["texts"][number]>) =>
    edit((now) => ({
      texts: now.texts.map((t) =>
        t.id === text ? { ...t, ...change, source: t.source } : t,
      ),
    }));
  const addTexts = (
    list: { headline: string; text: string; source: string }[],
  ) =>
    edit((now) => {
      const texts = list.map((t) => ({
        id: newId(),
        description: "",
        ...t,
      }));
      return {
        texts: [...now.texts, ...texts],
        // A first text goes with every picture.
        pairs: now.texts.length
          ? now.pairs
          : now.pictures.flatMap((p) =>
              texts.map((t) => ({ picture: p.id, text: t.id, name: "" })),
            ),
      };
    });
  return (
    <>
      <Said {...work} />
      <p className="muted small">
        Tick which picture goes with which text. Each tick is one ad
        {d.sets.length > 1 ? " in every ad set its picture is used in" : ""}.
      </p>
      <div className="ad-actions">
        <select
          aria-label="Match pictures and texts"
          value=""
          disabled={work.busy || !d.pictures.length || !d.texts.length}
          onChange={(e) => void match(e.target.value)}
        >
          <option value="">Match by Hand</option>
          <option value="pairs">Every Text With Every Picture</option>
          <option value="even">Split Pictures Evenly Over Ad Sets</option>
          <option value="ai">Let AI Group the Pictures</option>
        </select>
        <button type="button" onClick={() => setWriting(true)}>
          <Sparkles size={16} aria-hidden="true" />
          Write Texts
        </button>
        <button type="button" onClick={() => setPicking(true)}>
          <Images size={16} aria-hidden="true" />
          From the Library
        </button>
      </div>
      <TableWrap
        label="Which picture goes with which text"
        className="ad-table"
      >
        <table className="ad-matrix">
          <thead>
            <tr>
              <th scope="col">Text</th>
              {d.pictures.map((p, i) => {
                const x = assets[p.asset];
                return (
                  <th scope="col" key={p.id}>
                    <Thumb
                      id={p.asset}
                      kind={x?.kind}
                      alt={x?.name ?? `Picture ${i + 1}`}
                    />
                    {p.why && <small>{p.why}</small>}
                    {d.sets.length > 1 && (
                      <select
                        aria-label={`Ad sets of ${x?.name ?? "this picture"}`}
                        value={
                          p.sets.length === 1
                            ? p.sets[0]
                            : p.sets.length
                              ? "some"
                              : ""
                        }
                        onChange={(e) => {
                          const v = e.target.value;
                          if (v === "some") return;
                          edit((now) => ({
                            pictures: now.pictures.map((y) =>
                              y.id === p.id ? { ...y, sets: v ? [v] : [] } : y,
                            ),
                          }));
                        }}
                      >
                        <option value="">Every Ad Set</option>
                        {p.sets.length > 1 && (
                          <option value="some">{p.sets.length} Ad Sets</option>
                        )}
                        {d.sets.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.name}
                          </option>
                        ))}
                      </select>
                    )}
                    {x?.kind === "video" && (
                      <button type="button" onClick={() => setCover(p.id)}>
                        {p.cover ? "Change Cover" : "Add Cover"}
                      </button>
                    )}
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Remove " + (x?.name ?? "this picture")}
                      onClick={() =>
                        edit((now) => ({
                          pictures: now.pictures.filter((y) => y.id !== p.id),
                          pairs: now.pairs.filter((y) => y.picture !== p.id),
                        }))
                      }
                    >
                      <X size={16} />
                    </button>
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {d.texts.map((t) => (
              <tr key={t.id}>
                <th scope="row">
                  <button
                    type="button"
                    className="ad-text"
                    aria-expanded={t.id === text}
                    onClick={() => setText(t.id === text ? "" : t.id)}
                  >
                    {t.headline || t.text || "Empty text"}
                  </button>
                  {t.source && <small>{t.source}</small>}
                </th>
                {d.pictures.map((p) => (
                  <td key={p.id} className={on(p.id, t.id) ? "y" : undefined}>
                    <input
                      type="checkbox"
                      checked={on(p.id, t.id)}
                      aria-label={`${t.headline || "Text"} with ${assets[p.asset]?.name ?? "picture"}`}
                      onChange={() => flip(p.id, t.id)}
                    />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {editing && (
        <div className="ad-inset">
          {a.network === "meta" && (
            <Text
              label="Headline"
              max={255}
              value={editing.headline}
              onChange={(headline) => put({ headline })}
            />
          )}
          <Text
            label="Text"
            rows={3}
            max={5000}
            value={editing.text}
            onChange={(v) => put({ text: v })}
          />
          {a.network === "meta" && (
            <Text
              label="Description"
              max={255}
              value={editing.description}
              onChange={(description) => put({ description })}
            />
          )}
          <button
            type="button"
            onClick={() => {
              edit((now) => ({
                texts: now.texts.filter((t) => t.id !== text),
                pairs: now.pairs.filter((p) => p.text !== text),
              }));
              setText("");
            }}
          >
            Remove This Text
          </button>
        </div>
      )}
      <div className="ad-actions">
        <button
          type="button"
          onClick={() => addTexts([{ headline: "", text: "", source: "" }])}
        >
          <Plus size={16} aria-hidden="true" />
          Add a Text
        </button>
      </div>
      <div className="form-grid">
        <Pick
          label="Button"
          value={d.button}
          options={form.buttons.map((b) => [b.id, b.name] as const)}
          onChange={(button) => edit({ button })}
        />
        <Text
          label="Ad Names"
          max={200}
          value={d.namePattern}
          onChange={(namePattern) => edit({ namePattern })}
          hint="Fills in {campaign}, {set}, {picture}, {text} and {n}."
        />
      </div>
      {picking && (
        <AssetPicker
          kinds={["image", "video"]}
          most={20}
          chosen={d.pictures.map((p) => p.asset)}
          onPick={(list) => {
            setAssets((now) => ({
              ...now,
              ...Object.fromEntries(list.map((x) => [x.id, x])),
            }));
            edit((now) => {
              const fresh = list.map((x) => ({
                id: newId(),
                asset: x.id,
                cover: "",
                sets: [],
              }));
              // Texts that came with the pictures come along.
              const texts = list
                .filter(
                  (x) =>
                    (x.headline || x.body) &&
                    !now.texts.some(
                      (t) => t.headline === x.headline && t.text === x.body,
                    ),
                )
                .map((x) => ({
                  id: newId(),
                  headline: x.headline,
                  text: x.body,
                  description: "",
                  source: "From " + x.name.slice(0, 80),
                }))
                .filter(
                  (t, i, all) =>
                    all.findIndex((o) => o.headline === t.headline) === i,
                );
              const all = [...now.texts, ...texts];
              return {
                pictures: [...now.pictures, ...fresh],
                texts: all,
                pairs: [
                  ...now.pairs,
                  ...fresh.flatMap((p, i) => {
                    const own = all.find(
                      (t) =>
                        t.headline === list[i].headline &&
                        t.text === list[i].body,
                    );
                    return (own ? [own] : all).map((t) => ({
                      picture: p.id,
                      text: t.id,
                      name: "",
                    }));
                  }),
                ],
              };
            });
          }}
          onClose={() => setPicking(false)}
        />
      )}
      {cover && (
        <AssetPicker
          title="Choose a Cover"
          onPick={([x]) =>
            edit((now) => ({
              pictures: now.pictures.map((p) =>
                p.id === cover ? { ...p, cover: x.id } : p,
              ),
            }))
          }
          onClose={() => setCover("")}
        />
      )}
      {writing && (
        <WriteTexts onTexts={addTexts} onClose={() => setWriting(false)} />
      )}
    </>
  );
}

function WriteTexts({
  onTexts,
  onClose,
}: {
  onTexts: (list: { headline: string; text: string; source: string }[]) => void;
  onClose: () => void;
}) {
  const shelves = useShelves();
  return (
    <EditDialog<Brief & { count: number }>
      title="Write Texts"
      saveLabel="Write"
      medium
      start={{ ...emptyBrief, count: 3 }}
      save={async (v) => {
        const r = await api<CopyList>("/advertising/create/copy", "POST", v);
        onTexts(
          r.copies.map((c) => ({
            headline: c.headline,
            text: c.body,
            source: "Drafted by AI",
          })),
        );
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <BriefForm brief={v} set={set} shelves={shelves} />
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
  );
}

// ---- Google Search

const written = (k: Keyword) =>
  k.match === "exact"
    ? `[${k.text}]`
    : k.match === "phrase"
      ? `"${k.text}"`
      : k.text;

function Words({
  label,
  value,
  onChange,
}: {
  label: string;
  value: Keyword[];
  onChange: (list: Keyword[]) => void;
}) {
  const [text, setText] = useState((value ?? []).map(written).join("\n"));
  return (
    <Text
      label={label}
      rows={6}
      max={20000}
      value={text}
      onChange={(t) => {
        setText(t);
        onChange(
          t
            .split("\n")
            .map((x) => x.trim())
            .filter(Boolean)
            .map(keywordOf),
        );
      }}
      hint={
        'One on each line. "Quotes" match a phrase, [brackets] the exact search.'
      }
    />
  );
}

function SearchWho({ d, edit, account: a }: SectionProps) {
  const s = d.sets[0];
  const put = (change: Partial<AdSet>) =>
    edit((now) => ({
      sets: now.sets.map((x, i) => (i === 0 ? { ...x, ...change } : x)),
    }));
  if (!s) return null;
  return (
    <>
      <NetworkPick
        account={a.id}
        many
        kind="places"
        label="Places"
        value={s.places}
        onChange={(places) => put({ places })}
      />
      <NetworkPick
        account={a.id}
        many
        kind="places"
        label="Leave Out Places"
        value={s.leaveOut}
        onChange={(leaveOut) => put({ leaveOut })}
      />
      <NetworkPick
        account={a.id}
        many
        kind="languages"
        label="Languages"
        value={s.languages}
        onChange={(languages) => put({ languages })}
      />
      <div className="form-grid">
        <Words
          label="Keywords"
          value={d.search.keywords}
          onChange={(keywords) => edit({ search: { ...d.search, keywords } })}
        />
        <Words
          label="Negative Keywords"
          value={d.search.negatives}
          onChange={(negatives) => edit({ search: { ...d.search, negatives } })}
        />
      </div>
      <Tick
        label="Also show the ads on Google's search partners"
        checked={d.search.partners}
        onChange={(partners) => edit({ search: { ...d.search, partners } })}
      />
    </>
  );
}

function SearchAds({ d, edit }: SectionProps) {
  const ads = d.search.ads ?? [];
  const put = (i: number, change: Partial<SearchAd>) =>
    edit((now) => ({
      search: {
        ...now.search,
        ads: now.search.ads.map((x, j) => (j === i ? { ...x, ...change } : x)),
      },
    }));
  const longest = (list: string[]) => Math.max(0, ...list.map((t) => t.length));
  return (
    <>
      {ads.map((x, i) => (
        <fieldset key={i} className="ad-inset">
          <legend>Search Ad {i + 1}</legend>
          <Text
            label="Headlines"
            rows={6}
            max={1000}
            value={x.headlines.join("\n")}
            onChange={(t) => put(i, { headlines: t.split("\n") })}
            hint={`3 to 15, one on each line, at most 30 characters each. The longest has ${longest(x.headlines)}.`}
          />
          <Text
            label="Descriptions"
            rows={4}
            max={1000}
            value={x.descriptions.join("\n")}
            onChange={(t) => put(i, { descriptions: t.split("\n") })}
            hint={`2 to 4, one on each line, at most 90 characters each. The longest has ${longest(x.descriptions)}.`}
          />
          <div className="form-grid">
            <Text
              label="Shown Address, Part 1"
              max={15}
              value={x.path1}
              onChange={(path1) => put(i, { path1 })}
            />
            <Text
              label="Part 2"
              max={15}
              value={x.path2}
              onChange={(path2) => put(i, { path2 })}
            />
          </div>
          <button
            type="button"
            onClick={() =>
              edit({
                search: { ...d.search, ads: ads.filter((_, j) => j !== i) },
              })
            }
          >
            Remove This Ad
          </button>
        </fieldset>
      ))}
      <button
        type="button"
        disabled={ads.length >= 3}
        onClick={() =>
          edit({
            search: {
              ...d.search,
              ads: [
                ...ads,
                { headlines: [], descriptions: [], path1: "", path2: "" },
              ],
            },
          })
        }
      >
        <Plus size={16} aria-hidden="true" />
        Add a Search Ad
      </button>
    </>
  );
}

// ---- the preview

type Place = "feed" | "story" | "reel" | "column";
const places: Record<NetworkId, (readonly [Place, string])[]> = {
  meta: [
    ["feed", "Feed"],
    ["story", "Story"],
    ["reel", "Reel"],
    ["column", "Right Column"],
  ],
  tiktok: [["reel", "For You"]],
  google: [],
};

function Preview({
  d,
  account: a,
  ads,
  assets,
  form,
}: {
  d: Draft;
  account: Account;
  ads: PlannedAd[];
  assets: Record<string, Asset>;
  form: NetworkForm;
}) {
  const [n, setN] = useState(0),
    [place, setPlace] = useState<Place>(places[a.network][0]?.[0] ?? "feed");
  const at = Math.min(n, Math.max(0, ads.length - 1)),
    ad = ads[at];
  const picture = d.pictures.find((p) => p.id === ad?.picture),
    text = d.texts.find((t) => t.id === ad?.text),
    asset = picture && assets[picture.asset];
  const host = d.link.replace(/^https?:\/\//, "").split(/[/?#]/)[0];
  const button = nameOf(form.buttons, d.button);
  const from =
    (a.network === "tiktok" ? d.identity.name : d.page.name) || "Your Page";
  const search = d.search.ads?.[at];
  const steps = (
    <span className="row-actions">
      <button
        type="button"
        className="icon-button"
        aria-label="Previous ad"
        disabled={at === 0}
        onClick={() => setN(at - 1)}
      >
        <ChevronLeft size={16} />
      </button>
      <button
        type="button"
        className="icon-button"
        aria-label="Next ad"
        disabled={at >= ads.length - 1}
        onClick={() => setN(at + 1)}
      >
        <ChevronRight size={16} />
      </button>
    </span>
  );
  return (
    <Panel
      title="Preview"
      meta={ads.length ? `Ad ${at + 1} of ${count(ads.length)}` : undefined}
      action={ads.length > 1 ? steps : undefined}
    >
      {a.network === "google" ? (
        <div className="ad-post ad-search">
          <small>Sponsored</small>
          <small>
            {host || "your-site.example"}
            {search?.path1 && " › " + search.path1}
            {search?.path2 && " › " + search.path2}
          </small>
          <b>
            {search?.headlines.filter(Boolean).slice(0, 3).join(" | ") ||
              "Your headlines"}
          </b>
          <p>
            {search?.descriptions.filter(Boolean).slice(0, 2).join(" ") ||
              "Your descriptions"}
          </p>
        </div>
      ) : (
        <>
          {places[a.network].length > 1 && (
            <Segments
              label="Where"
              value={place}
              options={places[a.network]}
              onChange={setPlace}
            />
          )}
          <div className={"ad-post ad-" + place}>
            {place !== "column" && (
              <div className="ad-post-who">
                <i aria-hidden="true">{from[0]}</i>
                <span>
                  {from}
                  <small>Sponsored</small>
                </span>
              </div>
            )}
            {place === "feed" && text?.text && <p>{text.text}</p>}
            {asset ? (
              <Thumb
                key={asset.id}
                id={picture!.cover || asset.id}
                kind={picture!.cover ? "image" : asset.kind}
                alt={asset.name}
              />
            ) : (
              <span className="ad-thumb ad-thumb-none">
                Choose a picture under Ads
              </span>
            )}
            {(place === "story" || place === "reel") && text?.text && (
              <p>{text.text}</p>
            )}
            <div className="ad-post-foot">
              <span>
                {text?.headline || (a.network === "meta" ? "Headline" : from)}
                <small>{text?.description || host}</small>
              </span>
              {button && button !== "No Button" && place !== "column" && (
                <span className="ad-tag">{button}</span>
              )}
            </div>
          </div>
          <p className="muted small">
            About how it looks. {networkNames[a.network]} decides the last
            details.
          </p>
        </>
      )}
      {!ads.length && a.network !== "google" && (
        <p className="muted small">
          <Status tone="neutral">No ads yet</Status>
        </p>
      )}
    </Panel>
  );
}
