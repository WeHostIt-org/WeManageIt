// Advertising's Campaigns (#Advertising%20campaigns): campaigns, ad sets
// and ads of every account, changes to what runs, drafts and presets
// (docs/ADVERTISING.md). ?draft= opens the builder.
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Empty, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, Status, Tabs, type Tone } from "../../components/workspace";
import Builder from "./Builder";
import type { Rows } from "./Library";
import { NetworkName } from "./SpendChart";
import {
  newId,
  budget,
  campaignStates,
  count,
  many,
  money,
  networkNames,
  pageHash,
  periods,
  type CampaignList,
  type CampaignState,
  type NetworkId,
} from "./model";
import {
  AccountPick,
  Amount,
  AssetPicker,
  EditDialog,
  Pick,
  Said,
  Text,
  Thumb,
  Tick,
  blank,
  maxAge,
  networkChoices,
  removeKept,
  useAddress,
  useMe,
  useSearch,
  useWork,
} from "./parts";
import type {
  AdRow,
  AdSet,
  Draft,
  Job,
  Level3,
  NetworkForm,
  Preset,
  SetRow,
} from "./types";
import "./advertising.css";

const tabs = [
  { id: "campaigns", label: "Campaigns" },
  { id: "sets", label: "Ad Sets" },
  { id: "ads", label: "Ads" },
  { id: "drafts", label: "Drafts" },
  { id: "presets", label: "Presets" },
];

export default function AdvertisingCampaigns() {
  const at = useAddress("campaigns"),
    me = useMe();
  const draft = at.get("draft"),
    carried = at.get("with");
  const [making, setMaking] = useState<{ preset?: Preset } | null>(null);
  useEffect(() => {
    if (carried) setMaking({});
  }, [carried]);
  if (draft)
    return (
      <Builder
        key={draft}
        id={draft}
        onClose={() => at.set({ draft: undefined, tab: "drafts" })}
      />
    );
  const tab = tabs.some((t) => t.id === at.get("tab"))
    ? at.get("tab")
    : "campaigns";
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Campaigns"
        description="Campaigns, ad sets and ads from every connected account. Changes ask for a reason and go into Activity."
        action={
          me.may("buyer") && (
            <button
              type="button"
              className="primary"
              onClick={() => setMaking({})}
            >
              <Plus size={16} aria-hidden="true" />
              New Campaign
            </button>
          )
        }
      />
      <Tabs
        label="Campaigns"
        tabs={tabs}
        active={tab}
        onChange={(id) =>
          at.set({
            tab: id === "campaigns" ? undefined : id,
            campaign: undefined,
          })
        }
      >
        {(tab === "campaigns" || tab === "sets" || tab === "ads") && (
          <Running
            key={tab}
            level={
              tab === "campaigns" ? "campaign" : tab === "sets" ? "set" : "ad"
            }
            campaign={at.get("campaign")}
            onCampaign={(campaign, tab) => at.set({ campaign, tab })}
          />
        )}
        {tab === "drafts" && <Drafts onOpen={(id) => at.go({ draft: id })} />}
        {tab === "presets" && (
          <Presets onUse={(preset) => setMaking({ preset })} />
        )}
      </Tabs>
      {making && (
        <NewCampaign
          preset={making.preset}
          assets={carried ? carried.split(",") : []}
          onMade={(id) => {
            setMaking(null);
            at.go({ draft: id, with: undefined, tab: undefined });
          }}
          onClose={() => {
            setMaking(null);
            if (carried) at.set({ with: undefined });
          }}
        />
      )}
    </>
  );
}

// ---- what runs

type Row = {
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  id: string;
  name: string;
  under: string;
  state: CampaignState;
  networkState: string;
  budget: number | null;
  budgetKind: "" | "daily" | "total";
  spend: number;
  results: number;
  costPerResult: number | null;
  message?: string;
  assetId?: string;
};

const levelWords: Record<Level3, [string, string]> = {
  campaign: ["Campaign", "Campaigns"],
  set: ["Ad Set", "Ad Sets"],
  ad: ["Ad", "Ads"],
};

function Running({
  level,
  campaign,
  onCampaign,
}: {
  level: Level3;
  campaign: string;
  onCampaign: (id: string | undefined, tab?: string) => void;
}) {
  const me = useMe(),
    work = useWork();
  const [term, search, setTerm] = useSearch(),
    [network, setNetwork] = useState<NetworkId | "">(""),
    [account, setAccount] = useState(""),
    [state, setState] = useState(""),
    [days, setDays] = useState("7"),
    [limit, setLimit] = useState(50),
    [dialog, setDialog] = useState<{ row: Row; action: Action } | null>(null),
    [linking, setLinking] = useState<Row | null>(null);
  const q = new URLSearchParams({ days, limit: String(limit) });
  if (search) q.set("q", search);
  if (network) q.set("network", network);
  if (account) q.set("account", account);
  if (state) q.set("state", state);
  if (campaign && level !== "campaign") {
    q.set("campaign", campaign);
    if (!state) q.set("state", "all");
  }
  const path = { campaign: "campaigns", set: "ad-sets", ad: "ads" }[level];
  const read = useList<CampaignList | Rows<SetRow> | Rows<AdRow>>(
    `/advertising/${path}?` + q,
    {
      maxAge,
      keep: "advertising-" + path,
      isEmpty: (d) => ("rows" in d ? d.rows : d.campaigns).length === 0,
    },
  );
  const d = read.data;
  const rows: Row[] = !d
    ? []
    : "campaigns" in d
      ? d.campaigns.map((c) => ({ ...c, under: c.account }))
      : d.rows.map((r) =>
          "setId" in r
            ? {
                ...r,
                under: [r.campaign, r.set].filter(Boolean).join(", "),
                budget: null,
                budgetKind: "" as const,
              }
            : {
                ...r,
                under: r.campaign,
                networkState: "",
                budgetKind: r.budgetKind as Row["budgetKind"],
              },
        );
  const filtered = !!(search || network || account || state || campaign);
  const [one, more] = levelWords[level];
  const actions = (r: Row): RowAction[] => {
    const out: RowAction[] = [];
    const buyer = me.on(r.accountId, "buyer") || me.manage;
    if (
      buyer &&
      (r.state === "running" || r.state === "review" || r.state === "attention")
    )
      out.push({
        label: "Pause",
        onSelect: () => setDialog({ row: r, action: "pause" }),
      });
    if (buyer && r.state === "paused")
      out.push({
        label: "Start",
        disabled: !me.manage && !me.on(r.accountId, "publisher"),
        reason: "Starting needs Publisher access",
        onSelect: () => setDialog({ row: r, action: "start" }),
      });
    if (buyer && r.budget !== null)
      out.push({
        label: "Change Budget",
        onSelect: () => setDialog({ row: r, action: "budget" }),
      });
    if (buyer && level === "campaign" && r.network === "google")
      out.push({
        label: "Add Negative Keywords",
        onSelect: () => setDialog({ row: r, action: "negatives" }),
      });
    if (level === "campaign") {
      out.push({
        label: "Show Ad Sets",
        onSelect: () => onCampaign(r.id, "sets"),
      });
      out.push({ label: "Show Ads", onSelect: () => onCampaign(r.id, "ads") });
    }
    if (level === "ad" && me.may("creator")) {
      out.push({
        label: r.assetId ? "Change Its Picture Here" : "Link a Picture",
        onSelect: () => setLinking(r),
      });
      if (!r.assetId)
        out.push({
          label: "Bring Its Picture In",
          onSelect: () =>
            void work.run(
              () =>
                api(
                  `/advertising/accounts/${r.accountId}/ads/${r.id}/picture`,
                  "POST",
                ),
              "The picture is in the library.",
            ),
        });
    }
    return out;
  };
  return (
    <>
      <Said {...work} />
      <div
        className="ad-bar"
        role="group"
        aria-label={"Filter " + more.toLowerCase()}
      >
        <label className="ad-grow">
          <span>Search</span>
          <input
            type="search"
            maxLength={200}
            value={term}
            onChange={(e) => setTerm(e.target.value)}
          />
        </label>
        <label>
          <span>Network</span>
          <select
            value={network}
            onChange={(e) => setNetwork(e.target.value as NetworkId)}
          >
            {networkChoices.map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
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
        <label>
          <span>State</span>
          <select value={state} onChange={(e) => setState(e.target.value)}>
            <option value="">Running or With Spend</option>
            <option value="all">All States</option>
            {(Object.keys(campaignStates) as CampaignState[]).map((s) => (
              <option key={s} value={s}>
                {campaignStates[s][1]}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Period</span>
          <select value={days} onChange={(e) => setDays(e.target.value)}>
            {periods.map(([p, name]) => (
              <option key={p} value={p}>
                {name}
              </option>
            ))}
          </select>
        </label>
        {campaign && level !== "campaign" && (
          <button
            type="button"
            onClick={() =>
              onCampaign(undefined, level === "set" ? "sets" : "ads")
            }
          >
            Show Every Campaign's
          </button>
        )}
      </div>
      <ListState
        read={read}
        loading={`Loading ${more.toLowerCase()}…`}
        empty={
          <Empty
            title={filtered ? `No ${more} Match` : "Nothing Is Running"}
            action={
              !filtered ? (
                <button type="button" onClick={() => setState("all")}>
                  Show All States
                </button>
              ) : undefined
            }
          >
            {filtered
              ? "Nothing fits this search and these filters."
              : "Nothing runs, and nothing spent anything in this period."}
          </Empty>
        }
      >
        <TableWrap label={more} className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">{one}</th>
                <th scope="col">Network</th>
                <th scope="col">State</th>
                {level !== "ad" && (
                  <th scope="col" className="num">
                    Budget
                  </th>
                )}
                <th scope="col" className="num">
                  Spend
                </th>
                <th scope="col" className="num">
                  Results
                </th>
                <th scope="col" className="num">
                  Cost per Result
                </th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const [tone, word] = campaignStates[r.state],
                  list = actions(r);
                return (
                  <tr key={r.accountId + r.id}>
                    <th scope="row">
                      <span className="ad-open">
                        {level === "ad" && (
                          <Thumb id={r.assetId ?? ""} alt="" />
                        )}
                        <span>
                          {r.name}
                          <small>{r.under}</small>
                        </span>
                      </span>
                    </th>
                    <td>
                      <NetworkName network={r.network} />
                    </td>
                    <td>
                      <Status tone={tone}>{word}</Status>
                      {r.message && <small>{r.message}</small>}
                    </td>
                    {level !== "ad" && <td className="num">{budget(r)}</td>}
                    <td className="num">{money(r.spend, r.currency)}</td>
                    <td className="num">{count(r.results)}</td>
                    <td className="num">
                      {r.costPerResult === null
                        ? "No results"
                        : money(r.costPerResult, r.currency)}
                    </td>
                    <td>
                      {list.length > 0 && (
                        <RowMenu label={r.name} actions={list} />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
        {d && d.total > rows.length && (
          <div className="ad-under">
            <p className="muted small" role="status">
              Showing {rows.length} of {count(d.total)}
            </p>
            {limit < 200 && (
              <button type="button" onClick={() => setLimit(200)}>
                Show More
              </button>
            )}
          </div>
        )}
      </ListState>
      {dialog && (
        <ChangeDialog
          row={dialog.row}
          level={level}
          action={dialog.action}
          onClose={() => setDialog(null)}
        />
      )}
      {linking && (
        <AssetPicker
          kinds={["image", "video"]}
          title={"What " + linking.name + " Shows"}
          onPick={([a]) =>
            void work.run(
              () =>
                api(
                  `/advertising/accounts/${linking.accountId}/ads/${linking.id}/picture`,
                  "PUT",
                  { assetId: a.id },
                ),
              "Linked.",
            )
          }
          onClose={() => setLinking(null)}
        />
      )}
    </>
  );
}

type Action = "start" | "pause" | "budget" | "negatives";

/** ChangeDialog asks for a change to what runs, with its reason. */
function ChangeDialog({
  row: r,
  level,
  action,
  onClose,
}: {
  row: Row;
  level: Level3;
  action: Action;
  onClose: () => void;
}) {
  const title = {
    start: `Start ${r.name}`,
    pause: `Pause ${r.name}`,
    budget: `Change the Budget of ${r.name}`,
    negatives: `Add Negative Keywords to ${r.name}`,
  }[action];
  const was = r.budget ?? 0;
  return (
    <EditDialog
      title={title}
      saveLabel={
        {
          start: "Start",
          pause: "Pause",
          budget: "Change Budget",
          negatives: "Add",
        }[action]
      }
      start={{ budget: was, reason: "", confirm: false, words: "" }}
      onClose={onClose}
      save={async (v) => {
        const job = await api<Job>("/advertising/changes", "POST", {
          accountId: r.accountId,
          level,
          id: r.id,
          action,
          budget: action === "budget" ? v.budget : 0,
          was,
          reason: v.reason,
          confirm: v.confirm,
          keywords:
            action === "negatives"
              ? v.words
                  .split("\n")
                  .map((t) => t.trim())
                  .filter(Boolean)
                  .map(keywordOf)
              : [],
        });
        if (job.state === "approval")
          await confirmAction({
            title: "Waiting for Approval",
            body: "Someone else has to approve it first. You find it in the Publishing Queue.",
            confirmLabel: "OK",
          });
      }}
    >
      {(v, set) => {
        const by = was ? (v.budget - was) / was : 0;
        return (
          <>
            {action === "start" && (
              <p>
                It starts spending at {networkNames[r.network]} once this is
                approved, within your limits.
              </p>
            )}
            {action === "pause" && (
              <p>
                It stops spending at {networkNames[r.network]} within a minute
                or so.
              </p>
            )}
            {action === "budget" && (
              <Amount
                label={
                  r.budgetKind === "total" ? "Total Budget" : "Daily Budget"
                }
                currency={r.currency}
                required
                value={v.budget}
                onChange={(b) => set({ budget: b, confirm: false })}
                hint={`It is ${money(was, r.currency)} now.`}
              />
            )}
            {action === "negatives" && (
              <Text
                label="Words"
                rows={4}
                max={8000}
                required
                value={v.words}
                onChange={(words) => set({ words })}
                hint={
                  'One on each line. "Quotes" match a phrase, [brackets] the exact search.'
                }
              />
            )}
            <Text
              label="Reason"
              required
              max={500}
              value={v.reason}
              onChange={(reason) => set({ reason })}
              hint="Kept in Activity."
            />
            {action === "budget" && Math.abs(by) > 0.5 && (
              <>
                <p className="notice">
                  This is {Math.round(Math.abs(by) * 100)}%{" "}
                  {by > 0 ? "more" : "less"} than now. The network may start
                  learning again.
                </p>
                <Tick
                  label={`I checked the new amount, ${money(v.budget, r.currency)}${r.budgetKind === "daily" ? " a day" : ""}`}
                  checked={v.confirm}
                  onChange={(confirm) => set({ confirm })}
                />
              </>
            )}
          </>
        );
      }}
    </EditDialog>
  );
}

/** keywordOf reads "a phrase" and [an exact search] as Google writes them. */
export function keywordOf(t: string) {
  if (/^\[.+\]$/.test(t))
    return { text: t.slice(1, -1).trim(), match: "exact" as const };
  if (/^".+"$/.test(t))
    return { text: t.slice(1, -1).trim(), match: "phrase" as const };
  return { text: t, match: "broad" as const };
}

// ---- drafts and presets

const draftStates: Record<Draft["state"], [Tone, string]> = {
  draft: ["neutral", "Draft"],
  publishing: ["warn", "Being Published"],
  failed: ["bad", "Failed Part Way"],
  published: ["good", "Published"],
};

function Drafts({ onOpen }: { onOpen: (id: string) => void }) {
  const read = useList<Draft[]>("/advertising/drafts", { maxAge }),
    me = useMe(),
    work = useWork();
  return (
    <>
      <Said {...work} />
      <ListState
        read={read}
        loading="Loading drafts…"
        empty={
          <Empty title="No Drafts">
            New Campaign starts one. It saves itself while you work, and spends
            nothing.
          </Empty>
        }
      >
        <TableWrap label="Drafts" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Campaign</th>
                <th scope="col">Account</th>
                <th scope="col">State</th>
                <th scope="col">Saved</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((d) => {
                const a = me.accounts.find((x) => x.id === d.accountId),
                  [tone, word] = draftStates[d.state];
                return (
                  <tr key={d.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="ad-open"
                        onClick={() => onOpen(d.id)}
                      >
                        {d.name}
                      </button>
                      <small>
                        {many(
                          d.pairs.length + (d.search.ads?.length ?? 0),
                          "ad",
                        )}
                      </small>
                    </th>
                    <td>
                      {a?.name}
                      {a && (
                        <small>
                          <NetworkName network={a.network} />
                        </small>
                      )}
                    </td>
                    <td>
                      <Status tone={tone}>{word}</Status>
                      {d.jobId && (
                        <small>
                          <a href={pageHash("queue", { job: d.jobId })}>
                            See It in the Queue
                          </a>
                        </small>
                      )}
                    </td>
                    <td>
                      {d.updatedBy}, <Ago at={d.updatedAt} />
                    </td>
                    <td>
                      {me.may("buyer") && (
                        <RowMenu
                          label={d.name}
                          actions={[
                            {
                              label: "Copy",
                              onSelect: () =>
                                void work.run(
                                  () =>
                                    api("/advertising/drafts", "POST", {
                                      ...d,
                                      ...blank,
                                      name: d.name + ", copy",
                                      start: "",
                                      end: "",
                                      launch: false,
                                    }),
                                  "Copied.",
                                ),
                            },
                            {
                              label: "Delete",
                              danger: true,
                              disabled: d.state === "publishing",
                              reason: "It is being published",
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: `Delete ${d.name}?`,
                                    body: "The draft is deleted here. What is already at the network stays there.",
                                    confirmLabel: "Delete Draft",
                                    danger: true,
                                  })
                                )
                                  await work.run(() =>
                                    api(
                                      `/advertising/drafts/${d.id}`,
                                      "DELETE",
                                    ),
                                  );
                              },
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
    </>
  );
}

function Presets({ onUse }: { onUse: (p: Preset) => void }) {
  const read = useList<Preset[]>("/advertising/presets", { maxAge }),
    me = useMe(),
    work = useWork();
  return (
    <>
      <Said {...work} />
      <ListState
        read={read}
        loading="Loading presets…"
        empty={
          <Empty title="No Presets Yet">
            Open a draft and choose Save as Preset to use its audience, budget
            and tracking again.
          </Empty>
        }
      >
        <TableWrap label="Presets" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Preset</th>
                <th scope="col">Network</th>
                <th scope="col">Topic</th>
                <th scope="col">Saved</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((p) => (
                <tr key={p.id}>
                  <th scope="row">{p.name}</th>
                  <td>
                    <NetworkName network={p.network} />
                  </td>
                  <td>{p.topic}</td>
                  <td>
                    {p.updatedBy}, <Ago at={p.updatedAt} />
                  </td>
                  <td>
                    {me.may("buyer") && (
                      <div className="row-actions">
                        <button
                          type="button"
                          aria-label={"New campaign from " + p.name}
                          onClick={() => onUse(p)}
                        >
                          Use
                        </button>
                        <button
                          type="button"
                          aria-label={"Delete " + p.name}
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: `Delete ${p.name}?`,
                                body: "Campaigns made from it stay as they are.",
                                confirmLabel: "Delete Preset",
                                danger: true,
                              })
                            )
                              await work.run(() => removeKept("presets", p.id));
                          }}
                        >
                          Delete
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
    </>
  );
}

// ---- a new draft

const nobody = { id: "", name: "" };

/** newSet is an ad set as wide as the network allows. */
export const newSet = (
  form: NetworkForm,
  objective: string,
  n: number,
): AdSet => {
  const o = form.objectives.find((x) => x.id === objective);
  return {
    id: newId(),
    externalId: "",
    name: n > 1 ? `Audience ${n}` : "Everyone",
    goal: o?.goals[0]?.id ?? "",
    pixel: nobody,
    event: o?.events[0]?.id ?? "",
    credit: form.credits.find((c) => c.id === "7d_click_1d_view")?.id ?? "",
    budget: 0,
    places: [],
    leaveOut: [],
    ageFrom: 18,
    ageTo: 65,
    gender: "all",
    include: [],
    exclude: [],
    interests: [],
    languages: [],
    devices: [],
    placements: [],
    broaden: true,
  };
};

export const newDraft = (form: NetworkForm, accountId: string): Draft => {
  const objective = form.objectives[0].id;
  return {
    ...blank,
    accountId,
    name: "",
    state: "draft",
    jobId: "",
    campaignId: "",
    objective,
    special: [],
    specialCountries: [],
    budgetAt: "campaign",
    budget: 0,
    bid: "lowest",
    bidAmount: 0,
    start: "",
    end: "",
    launch: false,
    sets: [newSet(form, objective, 1)],
    page: nobody,
    instagram: nobody,
    link: "",
    tracking: "",
    button: form.buttons[0]?.id ?? "",
    namePattern: "",
    pictures: [],
    texts: [],
    pairs: [],
    search: {
      ads: [],
      keywords: [],
      negatives: [],
      partners: false,
      political: false,
    },
    identity: { id: "", kind: "", center: "", name: "" },
  };
};

// loose leaves out what belongs to the account a preset was made in.
const loose = (d: Draft): Partial<Draft> => ({
  page: nobody,
  instagram: nobody,
  identity: { id: "", kind: "", center: "", name: "" },
  tracking: "",
  sets: d.sets.map((s) => ({
    ...s,
    pixel: nobody,
    include: [],
    exclude: [],
  })),
});

function NewCampaign({
  preset,
  assets,
  onMade,
  onClose,
}: {
  preset?: Preset;
  assets: string[];
  onMade: (id: string) => void;
  onClose: () => void;
}) {
  const me = useMe();
  const forms = useList<NetworkForm[]>("/advertising/forms", {
      maxAge: 600_000,
    }).data,
    presets = useList<Preset[]>("/advertising/presets", { maxAge }).data ?? [];
  const accounts = me.accounts.filter(
    (a) =>
      (me.manage || me.on(a.id, "buyer")) &&
      (!preset || a.network === preset.network) &&
      (!assets.length || a.network !== "google"),
  );
  return (
    <EditDialog
      title="New Campaign"
      saveLabel="Start Draft"
      start={{
        name: "",
        accountId: accounts.length === 1 ? accounts[0].id : "",
        preset: preset?.id ?? "",
      }}
      save={async (v) => {
        const a = accounts.find((x) => x.id === v.accountId),
          form = forms?.find((f) => f.network === a?.network);
        if (!a || !form) throw new Error("Choose an ad account");
        const from = presets.find(
          (p) => p.id === v.preset && p.network === a.network,
        );
        const pictures = assets.map((asset) => ({
          id: newId(),
          asset,
          cover: "",
          sets: [],
        }));
        const d = await api<Draft>("/advertising/drafts", "POST", {
          ...(from
            ? {
                ...from.draft,
                ...blank,
                accountId: a.id,
                ...(from.draft.accountId === a.id ? {} : loose(from.draft)),
              }
            : newDraft(form, a.id)),
          name: v.name,
          ...(pictures.length ? { pictures } : {}),
        });
        onMade(d.id);
      }}
      onClose={onClose}
    >
      {(v, set) => {
        const network = accounts.find((a) => a.id === v.accountId)?.network,
          fits = presets.filter((p) => p.network === network);
        return (
          <>
            <p>
              A draft spends nothing. You look at everything once more before it
              goes to the network, and it arrives there paused.
            </p>
            <Text
              label="Name"
              required
              max={200}
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <AccountPick
              accounts={accounts}
              value={v.accountId}
              onChange={(accountId) => set({ accountId })}
            />
            {fits.length > 0 && (
              <Pick
                label="Start From"
                value={v.preset}
                onChange={(p) => set({ preset: p })}
                options={[
                  ["", "Nothing"],
                  ...fits.map(
                    (p) =>
                      [
                        p.id,
                        p.topic ? `${p.topic}: ${p.name}` : p.name,
                      ] as const,
                  ),
                ]}
              />
            )}
            {assets.length > 0 && (
              <p className="muted small">
                {many(assets.length, "picture or video", "pictures and videos")}{" "}
                go into it.
              </p>
            )}
          </>
        );
      }}
    </EditDialog>
  );
}
