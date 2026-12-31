// Advertising's Overview (#Advertising%20overview): what needs someone,
// spend per day and network, and the campaigns (docs/ADVERTISING.md).
import { useDeferredValue, useEffect, useState } from "react";
import { type User } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { NotSetUp, after, stateOf } from "../../components/SetupChecklist";
import { Empty, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import SpendChart, { NetworkName } from "./SpendChart";
import {
  budget,
  campaignStates,
  change,
  connectionsHash,
  count,
  daysIn,
  many,
  money,
  networkNames,
  networks,
  overviewHash,
  pageHash,
  periods,
  type CampaignList,
  type CampaignState,
  type CurrencySpend,
  type Need,
  type Overview,
  type Setup,
} from "./model";
import { Limits } from "./Rules";
import type { LimitList, Queue, Worn } from "./types";
import "./advertising.css";

const maxAge = 60_000;
const firstPage = 50,
  mostRows = 200;

const day = (d: string) =>
  formatDate(d + "T00:00:00Z", {
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  });

export default function AdvertisingOverview({ user }: { user: User }) {
  const [days, setDays] = useState(() => daysIn(location.hash));
  const read = useList<Overview>("/advertising?days=" + days, {
    maxAge,
    keep: "advertising",
    isEmpty: () => false,
  });
  const o = read.data;
  const choose = (next: string) => {
    history.replaceState(
      null,
      "",
      overviewHash + (next === "7" ? "" : "?days=" + next),
    );
    setDays(next);
  };
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Advertising"
        description="What your campaigns spend and bring in at every ad network, in each account's own currency."
      />
      <ListState read={read} loading="Loading Advertising…" empty={null}>
        {o &&
          (o.accounts.length === 0 ? (
            <Start
              setup={o.setup}
              manage={o.manage}
              admin={user.role === "admin"}
            />
          ) : (
            <Numbers o={o} days={days} onDays={choose} />
          ))}
      </ListState>
    </>
  );
}

// Start is what shows until an ad account is used, or one is shared with
// the person.
function Start({
  setup,
  manage,
  admin,
}: {
  setup: Setup;
  manage: boolean;
  admin: boolean;
}) {
  if (!manage)
    return (
      <Empty title="No Ad Accounts for You Yet">
        Ask someone who manages Advertising to give you access to an ad account.
      </Empty>
    );
  const app = after(setup.publicUrl, stateOf(setup.app)),
    connected = after(app, stateOf(setup.connected));
  return (
    <>
      <NotSetUp
        title="Connect One Ad Account to Begin"
        steps={[
          {
            id: "address",
            label: "Set the public address",
            state: stateOf(setup.publicUrl),
            detail: "Ad networks send people back to it after they sign in.",
            go: "#Identity%20%26%20access?tab=providers",
          },
          {
            id: "app",
            label: "Add your app at Meta, Google or TikTok",
            state: app,
            detail:
              "You need an app of your own at the network. The guide takes you through it.",
            go: connectionsHash,
          },
          {
            id: "sign-in",
            label: "Sign in to the network",
            state: connected,
            detail:
              "It lets WeManageIt read campaigns, and change what you ask it to.",
            go: connectionsHash,
          },
          {
            id: "accounts",
            label: "Choose the ad accounts to use",
            state: after(connected, stateOf(setup.chosen)),
            detail: "Only the accounts you choose are read.",
            go: connectionsHash,
          },
        ]}
      >
        See what every campaign spends and brings in, next to the sites and
        services it points to. Then make ads, publish campaigns and keep them
        within your limits. Nothing is spent until someone starts it.
      </NotSetUp>
      {admin && (
        <p className="muted small">
          Don't advertise from here?{" "}
          <a href="#Identity%20%26%20access?tab=sections">
            Turn this workspace off
          </a>{" "}
          for everyone, under Sections.
        </p>
      )}
    </>
  );
}

function Numbers({
  o,
  days,
  onDays,
}: {
  o: Overview;
  days: string;
  onDays: (days: string) => void;
}) {
  const last = o.accounts
    .flatMap((a) => (a.readAt ? [a.readAt] : []))
    .sort()
    .at(0);
  return (
    <>
      <div className="ad-bar" role="group" aria-label="What to show">
        <label>
          <span>Period</span>
          <select value={days} onChange={(e) => onDays(e.target.value)}>
            {periods.map(([d, name]) => (
              <option key={d} value={d}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <p className="muted small">
          {day(o.since)} to {day(o.until)}, each account in its own time zone.{" "}
          {last ? (
            <>
              Read <Ago at={last} />.
            </>
          ) : (
            "Being read for the first time."
          )}
        </p>
      </div>
      <div className="ad-stack">
        <Needs needs={o.needs} manage={o.manage} />
        <div className="ad-spend">
          {o.spend.map((s) => (
            <Spend
              key={s.currency}
              spend={s}
              days={o.days}
              mixed={o.spend.length > 1}
            />
          ))}
        </div>
        <Budgets />
        <Campaigns days={days} />
      </div>
    </>
  );
}

/** waits are what the queue needs from someone. */
function waits(counts: Record<string, number>): [string, string, string][] {
  const n = (k: string) => counts[k] ?? 0,
    out: [string, string, string][] = [];
  if (n("approval"))
    out.push([
      many(n("approval"), "change") + " to approve",
      "Someone else than the person who asked has to agree.",
      "working",
    ]);
  if (n("unsure"))
    out.push([
      many(n("unsure"), "change") + " to check",
      "A network did not answer, so it may have been made or not.",
      "unsure",
    ]);
  if (n("failed"))
    out.push([
      many(n("failed"), "change") + " failed",
      "Fix what is wrong and try again, or cancel it.",
      "failed",
    ]);
  return out;
}

function Needs({ needs, manage }: { needs: Need[]; manage: boolean }) {
  const queue = useList<Queue>("/advertising/queue?limit=1", {
    maxAge,
    isEmpty: () => false,
  }).data;
  const worn =
    useList<Worn[]>("/advertising/wearing", { maxAge }).data?.length ?? 0;
  const jobs = waits(queue?.counts ?? {}),
    all = needs.length + jobs.length + (worn ? 1 : 0);
  if (!all) return null;
  return (
    <Panel title="Needs You" meta={many(all, "thing")} flush>
      <ul className="ad-needs">
        {needs.map((n) => (
          <li key={n.kind + n.connectionId + n.accountId}>
            <div>
              <Status tone={n.level === "error" ? "bad" : "warn"}>
                {n.title}
              </Status>
              <small>{n.message}</small>
            </div>
            {manage && (
              <a
                className="button"
                href={connectionsHash}
                aria-label={"Open Connections: " + n.title}
              >
                Open Connections
              </a>
            )}
          </li>
        ))}
        {jobs.map(([title, about, state]) => (
          <li key={state}>
            <div>
              <Status tone={state === "failed" ? "bad" : "warn"}>
                {title}
              </Status>
              <small>{about}</small>
            </div>
            <a
              className="button"
              href={pageHash("queue", { state })}
              aria-label={"Open the Queue: " + title}
            >
              Open the Queue
            </a>
          </li>
        ))}
        {worn > 0 && (
          <li>
            <div>
              <Status tone="warn">
                {worn === 1
                  ? "1 ad is wearing out"
                  : `${worn} ads are wearing out`}
              </Status>
              <small>The same people see them too often, or click less.</small>
            </div>
            <a
              className="button"
              href={pageHash("insights", { tab: "wearing" })}
            >
              See Them
            </a>
          </li>
        )}
      </ul>
    </Panel>
  );
}

function Budgets() {
  const d = useList<LimitList>("/advertising/limits", {
    maxAge,
    isEmpty: () => false,
  }).data;
  if (!d || (!d.limits.length && !d.manage)) return null;
  return (
    <Panel
      title="Budget Limits"
      detail="This month"
      action={
        <a className="button" href={pageHash("rules")}>
          Rules and Budgets
        </a>
      }
    >
      <Limits limits={d.limits} />
    </Panel>
  );
}

function Spend({
  spend,
  days,
  mixed,
}: {
  spend: CurrencySpend;
  days: number;
  mixed: boolean;
}) {
  const total = spend.totals.reduce((sum, t) => sum + t.spend, 0);
  return (
    <Panel
      title={
        `Spend, Last ${days} Days` + (mixed ? `, in ${spend.currency}` : "")
      }
      meta={money(total, spend.currency)}
    >
      <MetricStrip
        label={`Spend by ad network, in ${spend.currency}`}
        items={spend.totals.map((t) => ({
          label: networkNames[t.network],
          value: money(t.spend, spend.currency),
          detail: change(t.spend, t.before, days),
        }))}
      />
      <SpendChart spend={spend} />
    </Panel>
  );
}

function Campaigns({ days }: { days: string }) {
  const [term, setTerm] = useState(""),
    [network, setNetwork] = useState(""),
    [state, setState] = useState(""),
    [limit, setLimit] = useState(firstPage);
  const search = useDeferredValue(term.trim());
  useEffect(() => setLimit(firstPage), [search, network, state, days]);
  const q = new URLSearchParams({ days, limit: String(limit) });
  if (search) q.set("q", search);
  if (network) q.set("network", network);
  if (state) q.set("state", state);
  const read = useList<CampaignList>("/advertising/campaigns?" + q, {
    maxAge,
    keep: "advertising-campaigns",
    isEmpty: (d) => d.campaigns.length === 0,
  });
  const list = read.data;
  const filtered = !!(search || network || state);
  const clear = () => {
    setTerm("");
    setNetwork("");
    setState("");
  };
  return (
    <Panel
      title="Campaigns"
      meta={list && `${count(list.total)} shown`}
      flush
      action={
        <a className="button" href={pageHash("campaigns")}>
          See All
        </a>
      }
    >
      <div
        className="ad-more ad-bar"
        role="group"
        aria-label="Filter campaigns"
      >
        <label>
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
          <select value={network} onChange={(e) => setNetwork(e.target.value)}>
            <option value="">All Networks</option>
            {networks.map((n) => (
              <option key={n} value={n}>
                {networkNames[n]}
              </option>
            ))}
          </select>
        </label>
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
      </div>
      <ListState
        read={read}
        loading="Loading campaigns…"
        empty={
          <Empty
            title={filtered ? "No Campaigns Match" : "Nothing Is Running"}
            action={
              filtered ? (
                <button type="button" onClick={clear}>
                  Clear Filters
                </button>
              ) : (
                <button type="button" onClick={() => setState("all")}>
                  Show All States
                </button>
              )
            }
          >
            {filtered
              ? "No campaign fits this search and these filters."
              : "No campaign runs, and none spent anything in this period."}
          </Empty>
        }
      >
        {list && (
          <>
            <TableWrap label="Campaigns" className="ad-table">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Campaign</th>
                    <th scope="col">Network</th>
                    <th scope="col">State</th>
                    <th scope="col" className="num">
                      Budget
                    </th>
                    <th scope="col" className="num">
                      Spend
                    </th>
                    <th scope="col" className="num">
                      Results
                    </th>
                    <th scope="col" className="num">
                      Cost per Result
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {list.campaigns.map((c) => {
                    const [tone, word] = campaignStates[c.state];
                    return (
                      <tr key={c.accountId + c.id}>
                        <th scope="row">
                          {c.name}
                          <small>{c.account}</small>
                        </th>
                        <td>
                          <NetworkName network={c.network} />
                        </td>
                        <td>
                          <Status tone={tone}>{word}</Status>
                        </td>
                        <td className="num">{budget(c)}</td>
                        <td className="num">{money(c.spend, c.currency)}</td>
                        <td className="num">{count(c.results)}</td>
                        <td className="num">
                          {c.costPerResult === null
                            ? "No results"
                            : money(c.costPerResult, c.currency)}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
            {list.total > list.campaigns.length && (
              <div className="ad-more">
                <p className="muted small" role="status">
                  Showing {list.campaigns.length} of {count(list.total)}
                  {limit >= mostRows && ". Search or filter to find the rest."}
                </p>
                {limit < mostRows && (
                  <button type="button" onClick={() => setLimit(mostRows)}>
                    Show More
                  </button>
                )}
              </div>
            )}
          </>
        )}
      </ListState>
    </Panel>
  );
}
