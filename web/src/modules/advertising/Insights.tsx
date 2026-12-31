// Advertising's Insights (#Advertising%20insights): what the best ads have
// in common, ads that wear out, experiments, and ads made elsewhere
// (docs/ADVERTISING.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { Panel, Status, Tabs, type Tone } from "../../components/workspace";
import { useShelves } from "./Create";
import type { Rows } from "./Library";
import { NetworkName } from "./SpendChart";
import { cell, count, many, money, pageHash } from "./model";
import {
  AccountPick,
  AssetPicker,
  EditDialog,
  Meter,
  Pick,
  Said,
  Segments,
  Text,
  Thumb,
  Tick,
  Whole,
  maxAge,
  useAddress,
  useMe,
  useWork,
} from "./parts";
import type {
  AdRow,
  Choice as Thing,
  Experiment,
  ExperimentRow,
  Level3,
  Pattern,
  PatternLimits,
  Patterns,
  Settings,
  Side,
  Worn,
} from "./types";
import "./advertising.css";

const tabs = [
  { id: "patterns", label: "Patterns" },
  { id: "wearing", label: "Wearing Out" },
  { id: "experiments", label: "Experiments" },
  { id: "imported", label: "Imported Ads" },
];
const metrics: [string, string, string][] = [
  ["costPerResult", "Cost per Result", "money"],
  ["costPerLead", "Cost per Lead", "money"],
  ["costPerPurchase", "Cost per Purchase", "money"],
  ["return", "Return on Spend", "times"],
  ["clickRate", "Click Rate", "percent"],
  ["outboundRate", "Outbound Click Rate", "percent"],
  ["hookRate", "Hook Rate", "percent"],
  ["holdRate", "Hold Rate", "percent"],
  ["resultRate", "Results per Click", "percent"],
  ["engagementRate", "Engagement Rate", "percent"],
  ["spend", "Spend", "money"],
  ["cpm", "Cost per 1,000", "money"],
];
const traitNames: Record<string, string> = {
  talent: "People",
  gender: "Gender",
  background: "Background",
  camera: "Camera",
  lighting: "Light",
  composition: "Layout",
  colors: "Colors",
  style: "Style",
  angle: "Message",
  madeBy: "Made by",
  source: "From",
  kind: "Kind",
  "ready style": "Ready style",
  brand: "Brand",
  product: "Product",
  button: "Button",
};
/** traitsOf says what a pattern is, with names instead of IDs. */
const traitsOf = (p: Pattern, names: Map<string, string>) =>
  p.traits
    .map(
      (t) =>
        `${traitNames[t.field] ?? t.field.replace(/^tag: /, "")}: ${names.get(t.value) ?? t.value}`,
    )
    .join(", ");

export default function AdvertisingInsights() {
  const at = useAddress("insights"),
    me = useMe();
  const tab = tabs.some((t) => t.id === at.get("tab"))
    ? at.get("tab")
    : "patterns";
  const [start, setStart] = useState<Partial<Experiment> | null>(null);
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Insights"
        description="What your best ads have in common, and which ones are wearing out."
        action={
          me.may("buyer") && (
            <button type="button" onClick={() => setStart({})}>
              <Plus size={16} aria-hidden="true" />
              New Experiment
            </button>
          )
        }
      />
      <Tabs
        label="Insights"
        tabs={tabs}
        active={tab}
        onChange={(id) => at.set({ tab: id === "patterns" ? undefined : id })}
      >
        {tab === "patterns" && <PatternsTab onTest={setStart} />}
        {tab === "wearing" && <Wearing />}
        {tab === "experiments" && <Experiments />}
        {tab === "imported" && <Imported />}
      </Tabs>
      {start && (
        <NewExperiment
          start={start}
          onMade={() => at.set({ tab: "experiments" })}
          onClose={() => setStart(null)}
        />
      )}
    </>
  );
}

function PatternsTab({ onTest }: { onTest: (e: Partial<Experiment>) => void }) {
  const me = useMe();
  const [metric, setMetric] = useState("costPerResult"),
    [days, setDays] = useState("90"),
    [account, setAccount] = useState(""),
    [maker, setMaker] = useState(""),
    [editing, setEditing] = useState(false);
  const q = new URLSearchParams({ metric, days });
  if (account) q.set("account", account);
  if (maker) q.set("maker", maker);
  const read = useList<Patterns>("/advertising/patterns?" + q, {
    maxAge: 60_000,
    keep: "advertising-patterns",
    isEmpty: () => false,
  });
  const shelves = useShelves(),
    names = new Map(
      [
        ...(shelves.brands.data ?? []),
        ...shelves.products,
        ...(shelves.catalog?.styles ?? []),
      ].map((x) => [x.id.toLowerCase(), x.name]),
    );
  const d = read.data,
    [, name, kind] = metrics.find(([k]) => k === metric)!;
  const settings = useList<Settings>("/advertising/settings", {
    maxAge: 60_000,
    isEmpty: () => false,
  }).data;
  return (
    <>
      <div className="ad-bar" role="group" aria-label="What to compare">
        <label>
          <span>Compare By</span>
          <select value={metric} onChange={(e) => setMetric(e.target.value)}>
            {metrics.map(([k, n]) => (
              <option key={k} value={k}>
                {n}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Period</span>
          <select value={days} onChange={(e) => setDays(e.target.value)}>
            <option value="90">Last 90 Days</option>
            <option value="30">Last 30 Days</option>
          </select>
        </label>
        {me.accounts.length > 1 && (
          <label>
            <span>Account</span>
            <select
              value={account}
              onChange={(e) => setAccount(e.target.value)}
            >
              <option value="">All Accounts</option>
              {me.accounts.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {(d?.makers.length ?? 0) > 1 && (
          <label>
            <span>Made By</span>
            <select value={maker} onChange={(e) => setMaker(e.target.value)}>
              <option value="">Everyone</option>
              {d!.makers.map((m) => (
                <option key={m}>{m}</option>
              ))}
            </select>
          </label>
        )}
        {d && (
          <p className="muted small">
            From {many(d.eligible, "ad")} with at least{" "}
            {many(d.limits.clicks, "click")} each.
          </p>
        )}
      </div>
      <ListState read={read} loading="Looking for patterns…" empty={null}>
        {d && (
          <div className="ad-stack">
            <Panel
              title="Patterns"
              meta={many(d.tested, "pattern") + " tried"}
              flush
            >
              {d.patterns.length === 0 ? (
                <Empty title="No Pattern Yet">
                  {d.eligible < d.limits.ads * 2
                    ? "It takes more ads with results, whose pictures are in the library and described."
                    : "Nothing sets the best ads apart so far."}
                </Empty>
              ) : (
                <TableWrap label="Patterns" className="ad-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Pattern</th>
                        <th scope="col" className="num">
                          Ads
                        </th>
                        <th scope="col" className="num">
                          {name}
                        </th>
                        <th scope="col" className="num">
                          Others
                        </th>
                        <th scope="col">Among the Best</th>
                        <th scope="col">How Sure</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {d.patterns.map((p) => {
                        const [tone, word]: [Tone, string] = p.strong
                          ? [
                              p.better ? "good" : "bad",
                              p.better
                                ? "Strong Evidence"
                                : "Strong, but Worse",
                            ]
                          : ["neutral", "Early Sign"];
                        const said = traitsOf(p, names);
                        return (
                          <tr key={said}>
                            <th scope="row">
                              <span className="ad-open">
                                <Thumb id={p.assets[0] ?? ""} alt="" />
                                {said}
                              </span>
                            </th>
                            <td className="num">{count(p.ads)}</td>
                            <td className="num">
                              {cell(p.value, kind, p.currency)}
                            </td>
                            <td className="num">
                              {cell(p.others, kind, p.currency)}
                            </td>
                            <td>
                              {p.wins} of {p.ads}
                              <small>{count(p.expected)} by chance</small>
                            </td>
                            <td>
                              <Status tone={tone}>{word}</Status>
                            </td>
                            <td>
                              <div className="row-actions">
                                <a
                                  className="button"
                                  href={pageHash("library", {
                                    ids: p.assets.join(","),
                                  })}
                                  aria-label={"See the ads of " + said}
                                >
                                  See Ads
                                </a>
                                {me.may("buyer") && (
                                  <button
                                    type="button"
                                    aria-label={"Test " + said}
                                    onClick={() =>
                                      onTest({
                                        name: said.slice(0, 120),
                                        question: `Does it help: ${said}?`,
                                      })
                                    }
                                  >
                                    Test It
                                  </button>
                                )}
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </Panel>
            <Panel
              title="How to Read This"
              action={
                me.manage &&
                settings && (
                  <button type="button" onClick={() => setEditing(true)}>
                    Change the Limits
                  </button>
                )
              }
            >
              <p>
                Ads are compared only with others of the same ad set, so a
                better audience does not count as a better picture. A pattern is
                strong only when it still holds after shuffling the ads many
                times and correcting for how many patterns were tried. An early
                sign is worth a test, not a budget.
              </p>
              {d.unlinked > 0 && (
                <p className="muted small">
                  {many(d.unlinked, "ad")} with spend{" "}
                  {d.unlinked === 1 ? "has" : "have"} no picture here and{" "}
                  {d.unlinked === 1 ? "is" : "are"} left out.{" "}
                  <a href={pageHash("insights", { tab: "imported" })}>
                    Link Them
                  </a>
                </p>
              )}
            </Panel>
          </div>
        )}
      </ListState>
      {editing && settings && (
        <LimitsDialog settings={settings} onClose={() => setEditing(false)} />
      )}
    </>
  );
}

const limitFields: [keyof PatternLimits, string, number, number][] = [
  ["clicks", "Clicks Each Ad Needs", 1, 100000],
  ["ads", "Ads a Pattern Needs", 2, 1000],
  ["group", "Ads in an Ad Set", 2, 1000],
  ["groupResults", "Results in an Ad Set", 0, 100000],
  ["winners", "Percent That Count as the Best", 5, 50],
  ["chance", "Percent That May Be Luck", 1, 50],
  ["settled", "Days to Wait for Late Results", 0, 28],
];

function LimitsDialog({
  settings,
  onClose,
}: {
  settings: Settings;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Limits for Insights"
      medium
      start={{ ...settings.patterns, ...settings.wear }}
      save={({ frequency, drop, ...patterns }) =>
        api("/advertising/settings", "PUT", {
          ...settings,
          patterns,
          wear: { frequency, drop },
        })
      }
      onClose={onClose}
    >
      {(v, set) => (
        <div className="form-grid">
          {limitFields.map(([k, label, min, max]) => (
            <Whole
              key={k}
              label={label}
              min={min}
              max={max}
              value={v[k]}
              onChange={(n) => set({ [k]: n })}
            />
          ))}
          <Field label="Worn Out After Being Seen, Times in 7 Days" required>
            <input
              type="number"
              step="0.1"
              min={1}
              max={50}
              required
              value={v.frequency}
              onChange={(e) => set({ frequency: e.target.valueAsNumber })}
            />
          </Field>
          <Whole
            label="Worn Out When Click Rate Falls, Percent"
            min={5}
            max={95}
            value={v.drop}
            onChange={(drop) => set({ drop })}
          />
        </div>
      )}
    </EditDialog>
  );
}

function Wearing() {
  const me = useMe();
  const read = useList<Worn[]>("/advertising/wearing", { maxAge });
  return (
    <ListState
      read={read}
      loading="Looking at your ads…"
      empty={
        <Empty title="Nothing Is Wearing Out">
          An ad shows here when the same people see it too often, or when its
          click rate falls.
        </Empty>
      }
    >
      <TableWrap label="Ads that wear out" className="ad-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Ad</th>
              <th scope="col">Network</th>
              <th scope="col" className="num">
                Seen per Person
              </th>
              <th scope="col" className="num">
                Click Rate
              </th>
              <th scope="col" className="num">
                Before
              </th>
              <th scope="col" className="num">
                Spend, 7 Days
              </th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {(read.data ?? []).map((x) => (
              <tr key={x.accountId + x.id}>
                <th scope="row">
                  <span className="ad-open">
                    <Thumb id={x.assetId} alt="" />
                    <span>
                      {x.name}
                      <small>{x.why}</small>
                    </span>
                  </span>
                </th>
                <td>
                  <NetworkName network={x.network} />
                </td>
                <td className="num">{cell(x.frequency, "times", "")}</td>
                <td className="num">{cell(x.rate, "percent", "")}</td>
                <td className="num">{cell(x.before, "percent", "")}</td>
                <td className="num">{money(x.spend, x.currency)}</td>
                <td>
                  {me.may("creator") && x.assetId && (
                    <a
                      className="button"
                      href={pageHash("create", {
                        tab: "remix",
                        winner: x.assetId,
                      })}
                      aria-label={"Make new versions of " + x.name}
                    >
                      Make New Versions
                    </a>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </ListState>
  );
}

// ---- experiments

const experimentStates: Record<string, [Tone, string]> = {
  running: ["neutral", "Running"],
  decided: ["good", "Decided"],
  open: ["neutral", "No Clear Winner"],
  stopped: ["neutral", "Stopped"],
};
const decides: Record<string, [string, string]> = {
  costPerResult: ["Cost per Result", "money"],
  resultRate: ["Results per Click", "percent"],
  clickRate: ["Click Rate", "percent"],
};

function Experiments() {
  const work = useWork();
  const read = useList<ExperimentRow[]>("/advertising/experiments", { maxAge });
  return (
    <>
      <Said {...work} />
      <ListState
        read={read}
        loading="Loading experiments…"
        empty={
          <Empty title="No Experiments Yet">
            Compare ads that run now. An experiment stops by itself, when one
            side is clearly better or on its last day.
          </Empty>
        }
      >
        <div className="ad-stack">
          {(read.data ?? []).map((e) => {
            const [tone, word] = experimentStates[e.state],
              [name, kind] = decides[e.metric];
            return (
              <Panel
                key={e.id}
                title={e.name}
                detail={e.question}
                meta={<Status tone={tone}>{word}</Status>}
                action={
                  e.mayEdit && (
                    <button
                      type="button"
                      aria-label={
                        (e.state === "running" ? "Stop " : "Delete ") + e.name
                      }
                      onClick={async () => {
                        const on = e.state === "running";
                        if (
                          await confirmAction({
                            title: `${on ? "Stop" : "Delete"} ${e.name}?`,
                            body: on
                              ? "Its ads go on as they are. Nobody wins."
                              : "Its result is deleted. The ads stay.",
                            confirmLabel: on
                              ? "Stop Experiment"
                              : "Delete Experiment",
                            danger: true,
                          })
                        )
                          await work.run(() =>
                            on
                              ? api(
                                  `/advertising/experiments/${e.id}/stop`,
                                  "POST",
                                )
                              : api(
                                  `/advertising/experiments/${e.id}`,
                                  "DELETE",
                                ),
                          );
                      }}
                    >
                      {e.state === "running" ? "Stop" : "Delete"}
                    </button>
                  )
                }
              >
                {e.state === "running" ? (
                  <Meter
                    name="Enough Data to Decide"
                    value={e.percent + "%"}
                    share={e.percent / 100}
                    calm
                    note={
                      (e.daysLeft
                        ? `About ${many(e.daysLeft, "more day")}. `
                        : "") +
                      `Stops by itself on ${formatDate(e.endsOn + "T00:00:00Z", { month: "long", day: "numeric", timeZone: "UTC" })}, or when one side is clearly better.`
                    }
                  />
                ) : (
                  <p>{e.result}</p>
                )}
                <TableWrap label={"Sides of " + e.name} className="ad-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Side</th>
                        <th scope="col" className="num">
                          {name}
                        </th>
                        <th scope="col" className="num">
                          Likely Between
                        </th>
                        <th scope="col" className="num">
                          Results
                        </th>
                        <th scope="col" className="num">
                          Clicks
                        </th>
                        <th scope="col" className="num">
                          Spend
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {e.now.map((s, i) => (
                        <tr key={i}>
                          <th scope="row">
                            {s.name}
                            {e.state === "decided" && e.winner === i && (
                              <Status tone="good">Winner</Status>
                            )}
                          </th>
                          <td className="num">
                            {cell(s.value, kind, e.currency)}
                          </td>
                          <td className="num">
                            {s.low === null && s.high === null
                              ? "Too early"
                              : `${cell(s.low, kind, e.currency)} to ${cell(s.high, kind, e.currency)}`}
                          </td>
                          <td className="num">{count(s.results)}</td>
                          <td className="num">{count(s.clicks)}</td>
                          <td className="num">{money(s.spend, e.currency)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              </Panel>
            );
          })}
        </div>
      </ListState>
    </>
  );
}

function NewExperiment({
  start,
  onMade,
  onClose,
}: {
  start: Partial<Experiment>;
  onMade: () => void;
  onClose: () => void;
}) {
  const me = useMe(),
    accounts = me.accounts.filter((a) => me.manage || me.on(a.id, "buyer"));
  return (
    <EditDialog
      title="New Experiment"
      saveLabel="Start"
      medium
      start={{
        name: "",
        question: "",
        accountId: accounts.length === 1 ? accounts[0].id : "",
        level: "ad" as Level3,
        sides: [
          { name: "Side A", ids: [] },
          { name: "Side B", ids: [] },
        ] as Side[],
        metric: "costPerResult",
        needed: 30,
        days: 14,
        pause: false,
        ...start,
      }}
      save={async (v) => {
        await api("/advertising/experiments", "POST", v);
        onMade();
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            It compares ads that run already. Give each side the same audience
            and budget, so that only the ads differ.
          </p>
          <Text
            label="Name"
            required
            max={120}
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <Text
            label="What It Tests"
            value={v.question}
            onChange={(question) => set({ question })}
          />
          <AccountPick
            accounts={accounts}
            value={v.accountId}
            onChange={(accountId) =>
              set({ accountId, sides: v.sides.map((s) => ({ ...s, ids: [] })) })
            }
          />
          <Field label="Compare">
            <Segments
              label="Compare"
              value={v.level}
              options={[
                ["ad", "Ads"],
                ["set", "Ad Sets"],
                ["campaign", "Campaigns"],
              ]}
              onChange={(level) =>
                set({ level, sides: v.sides.map((s) => ({ ...s, ids: [] })) })
              }
            />
          </Field>
          {v.accountId && (
            <Sides
              key={v.accountId + v.level}
              account={v.accountId}
              level={v.level}
              sides={v.sides}
              onChange={(sides) => set({ sides })}
            />
          )}
          <div className="form-grid">
            <Pick
              label="Decide By"
              value={v.metric}
              options={Object.entries(decides).map(
                ([k, [n]]) => [k, n] as const,
              )}
              onChange={(metric) => set({ metric })}
            />
            <Whole
              label={
                v.metric === "clickRate"
                  ? "Clicks Each Side Needs"
                  : "Results Each Side Needs"
              }
              min={10}
              max={100000}
              value={v.needed}
              onChange={(needed) => set({ needed })}
            />
            <Whole
              label="Most Days"
              min={3}
              max={60}
              value={v.days}
              onChange={(days) => set({ days })}
            />
          </div>
          <Tick
            label="Pause the sides that lose"
            checked={v.pause}
            onChange={(pause) => set({ pause })}
          />
        </>
      )}
    </EditDialog>
  );
}

function Sides({
  account,
  level,
  sides,
  onChange,
}: {
  account: string;
  level: Level3;
  sides: Side[];
  onChange: (sides: Side[]) => void;
}) {
  const things =
    useList<Thing[]>(`/advertising/accounts/${account}/things/${level}`, {
      maxAge,
    }).data ?? [];
  const taken = sides.flatMap((s) => s.ids);
  const put = (i: number, change: Partial<Side>) =>
    onChange(sides.map((s, j) => (j === i ? { ...s, ...change } : s)));
  return (
    <>
      {sides.map((s, i) => (
        <fieldset key={i} className="ad-inset">
          <legend>Side {String.fromCharCode(65 + i)}</legend>
          <Text
            label="Name"
            max={120}
            value={s.name}
            onChange={(name) => put(i, { name })}
          />
          <Field label="Add">
            <Choice
              value=""
              placeholder="Choose one"
              options={things
                .filter((t) => !taken.includes(t.id))
                .map((t) => ({ value: t.id, label: t.name, detail: t.kind }))}
              onChange={(id) => id && put(i, { ids: [...s.ids, id] })}
            />
          </Field>
          <ul className="ad-chips">
            {s.ids.map((id) => {
              const name = things.find((t) => t.id === id)?.name ?? id;
              return (
                <li key={id}>
                  {name}
                  <button
                    type="button"
                    aria-label={"Remove " + name}
                    onClick={() =>
                      put(i, { ids: s.ids.filter((x) => x !== id) })
                    }
                  >
                    ×
                  </button>
                </li>
              );
            })}
          </ul>
          {sides.length > 2 && (
            <button
              type="button"
              onClick={() => onChange(sides.filter((_, j) => j !== i))}
            >
              Remove This Side
            </button>
          )}
        </fieldset>
      ))}
      {sides.length < 4 && (
        <button
          type="button"
          onClick={() =>
            onChange([
              ...sides,
              {
                name: "Side " + String.fromCharCode(65 + sides.length),
                ids: [],
              },
            ])
          }
        >
          <Plus size={16} aria-hidden="true" />
          Add a Side
        </button>
      )}
    </>
  );
}

// ---- ads made elsewhere

function Imported() {
  const me = useMe(),
    work = useWork();
  const [linking, setLinking] = useState<AdRow | null>(null);
  const read = useList<Rows<AdRow>>(
    "/advertising/ads?unlinked=true&state=all&days=90&limit=100",
    {
      maxAge,
      keep: "advertising-unlinked",
      isEmpty: (d) => d.rows.length === 0,
    },
  );
  const path = (a: AdRow) =>
    `/advertising/accounts/${a.accountId}/ads/${a.id}/picture`;
  return (
    <>
      <Said {...work} />
      <p className="muted">
        Ads made at the network itself. Link each to its picture here, and
        Insights and Ad Remix can use it.
      </p>
      <ListState
        read={read}
        loading="Loading ads…"
        empty={
          <Empty title="Every Ad Has Its Picture">
            Ads made outside WeManageIt show here until they are linked.
          </Empty>
        }
      >
        <TableWrap label="Ads without a picture here" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Ad</th>
                <th scope="col">Network</th>
                <th scope="col" className="num">
                  Spend, 90 Days
                </th>
                <th scope="col" className="num">
                  Results
                </th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data?.rows ?? []).map((a) => (
                <tr key={a.accountId + a.id}>
                  <th scope="row">
                    {a.name}
                    <small>{a.headline || a.campaign}</small>
                  </th>
                  <td>
                    <NetworkName network={a.network} />
                  </td>
                  <td className="num">{money(a.spend, a.currency)}</td>
                  <td className="num">{count(a.results)}</td>
                  <td>
                    {me.may("creator") && (
                      <div className="row-actions">
                        <button
                          type="button"
                          disabled={work.busy}
                          aria-label={"Bring in the picture of " + a.name}
                          onClick={() =>
                            void work.run(
                              () => api(path(a), "POST"),
                              `The picture of ${a.name} is in the library.`,
                            )
                          }
                        >
                          Bring It In
                        </button>
                        <button
                          type="button"
                          aria-label={"Link " + a.name}
                          onClick={() => setLinking(a)}
                        >
                          Link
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
      {linking && (
        <AssetPicker
          title={"What " + linking.name + " Shows"}
          kinds={["image", "video"]}
          onPick={([x]) =>
            void work.run(
              () => api(path(linking), "PUT", { assetId: x.id }),
              "Linked.",
            )
          }
          onClose={() => setLinking(null)}
        />
      )}
    </>
  );
}
