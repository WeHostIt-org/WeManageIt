// Advertising in the tenant view: the ad accounts someone on the platform
// shows this tenant, with what ran and what it cost (docs/ADVERTISING.md).
// Nothing can be changed here.
import { useState } from "react";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Enlargeable } from "../../components/DiagramViewer";
import { ListState } from "../../components/ListState";
import { Empty, TableWrap } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import SpendChart, { NetworkName } from "./SpendChart";
import { change, count, money, type SpendDay } from "./model";
import type { ClientLine, ClientPeriod, ClientReport } from "./types";
import "./advertising.css";

const day = (d: string) =>
  formatDate(d + "T00:00:00Z", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  });

export default function ClientAds() {
  const [days, setDays] = useState(28);
  const read = useList<{ accounts: ClientReport[] }>("/advertising/client", {
    maxAge: 5 * 60_000,
    isEmpty: (d) => !d.accounts.length,
  });
  return (
    <>
      <div className="ad-bar">
        <label>
          <span>Period</span>
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            <option value={7}>Last 7 Days</option>
            <option value={28}>Last 28 Days</option>
            <option value={90}>Last 90 Days</option>
          </select>
        </label>
        <p className="muted small">
          What your ads cost and what they brought in. Only ads that ran show
          here, not drafts.
        </p>
      </div>
      <ListState
        read={read}
        loading="Loading your ads…"
        empty={
          <Empty title="No Ads to Show Yet">
            Your ads appear here once the people who run them share an ad
            account with you.
          </Empty>
        }
      >
        <div className="ad-stack">
          {read.data?.accounts.map((a) => {
            const p = a.periods.find((x) => x.days === days) ?? a.periods[0];
            return p ? <Account key={a.id} report={a} period={p} /> : null;
          })}
        </div>
      </ListState>
    </>
  );
}

function Account({
  report,
  period,
}: {
  report: ClientReport;
  period: ClientPeriod;
}) {
  const { currency, network } = report,
    { total, before } = period;
  const spend = {
    currency,
    totals: [{ ...total, network, before: before.spend }],
    days: period.series.map((d): SpendDay => ({
      day: d.day,
      meta: 0,
      google: 0,
      tiktok: 0,
      [network]: d.spend,
    })),
  };
  return (
    <Panel
      title={report.account}
      meta={
        <>
          <NetworkName network={network} />, {day(period.since)} to{" "}
          {day(period.until)}. Read <Ago at={report.readAt} />.
        </>
      }
    >
      <div className="ad-stack">
        <div className="ad-stack">
          <MetricStrip
            label={`${report.account}, last ${period.days} days`}
            items={[
              {
                label: "Spent",
                value: money(total.spend, currency),
                note: change(total.spend, before.spend, period.days),
              },
              {
                label: "Results",
                value: count(total.results),
                note: change(total.results, before.results, period.days),
              },
              {
                label: "Cost per Result",
                value: cost(total.costPerResult, currency),
                note:
                  before.costPerResult === null
                    ? undefined
                    : `${money(before.costPerResult, currency)} before`,
              },
              {
                label: "Clicks",
                value: count(total.clicks),
                note: `${count(total.impressions)} times shown`,
              },
            ]}
          />
          <SpendChart spend={spend} />
        </div>
        <Lines
          title="Campaigns"
          lines={period.campaigns}
          currency={currency}
          none="No campaign ran in this period."
        />
        <Lines
          title="Ads"
          lines={period.ads}
          currency={currency}
          none="No ad ran in this period."
        />
      </div>
    </Panel>
  );
}

const cost = (n: number | null, currency: string) =>
  n === null ? "–" : money(n, currency);

function Lines({
  title,
  lines,
  currency,
  none,
}: {
  title: string;
  lines: ClientLine[];
  currency: string;
  none: string;
}) {
  if (!lines.length)
    return (
      <section>
        <h3>{title}</h3>
        <p className="muted">{none}</p>
      </section>
    );
  return (
    <section>
      <h3>{title}</h3>
      <TableWrap>
        <table className="ad-table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">State</th>
              <th scope="col" className="num">
                Spent
              </th>
              <th scope="col" className="num">
                Clicks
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
            {lines.map((l, i) => (
              <tr key={i}>
                <th scope="row">
                  <span className="ad-with">
                    {l.picture && (
                      <span className="ad-thumb">
                        <Enlargeable
                          src={"/api/advertising/client/pictures/" + l.picture}
                          alt={"The ad " + (l.headline || l.name)}
                        />
                      </span>
                    )}
                    <span>
                      {l.headline || l.name}
                      {l.body && <small className="ad-clamp">{l.body}</small>}
                    </span>
                  </span>
                </th>
                <td>
                  <Status tone={l.state === "running" ? "good" : "neutral"}>
                    {l.state === "running" ? "Running" : "Not running"}
                  </Status>
                </td>
                <td className="num">{money(l.spend, currency)}</td>
                <td className="num">{count(l.clicks)}</td>
                <td className="num">{count(l.results)}</td>
                <td className="num">{cost(l.costPerResult, currency)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}
