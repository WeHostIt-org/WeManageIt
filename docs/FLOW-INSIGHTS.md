# Flow Insights

Flow insights count a workspace's production Flow runs: how many ran, how many failed, how long they took and how much time they saved. They show on the Flows list, are exported as `wmi_flow_*` [metrics](METRICS.md#what-is-exposed), and fill the **Flow Insights** dashboard template.

## What Is Counted

- **Production runs** that ended: succeeded, failed or cancelled. Test runs, including [evaluation](FLOW-EVALUATIONS.md) runs, are never counted. Each retry attempt counts as a run of its own.
- **Run time** is the time a run's executions took: the first and each one that resumed it, so time spent waiting for an Approval or a Wait is left out.
- **Time saved** is the Flow's **Time saved per run** for each successful run, as it was set when the run was counted. Changing it later doesn't change runs already counted.

Core counts finished runs every 10 seconds, and again before the numbers are read, into hourly totals per Flow. Counting is safe across Core replicas and never counts a run twice. The first count after an upgrade includes every run still in execution history.

## On the Flows List

Above the Flows list, a strip sums up the workspace's runs for the period you choose: **Last 24 Hours**, **Last 7 Days** (the default) or **Last 30 Days**. Your choice is remembered in this browser.

| Tile | Shows |
|---|---|
| Runs | Production runs that ended in the period, and the change against the period before. |
| Failed | Failed runs and their share of all runs, and the change in points. |
| Average Run Time | The mean run time, and the change. |
| Time Saved | The time saved by successful runs, and the change. Until a Flow of the workspace has a time saved per run, it says **Set per Flow in Settings**. |

Each Flow's card has a line with its runs, failures, average run time and time saved for the same period, or "No runs in the last 7 days". The strip and the cards update live as runs end.

## Time Saved per Run

Open a Flow, then **Settings → Insights → Time saved per run**: how many minutes the Flow's work would take someone by hand, from 0 to 10,080 (a week), in tenths of a minute. It saves when you leave the field or press Enter, outside the Flow's versions, and is audited as `flow.insights.update`. Empty leaves the Flow out of time saved. Only people who may edit the Flow can change it, and a new Flow must be saved first.

## The Flow Insights Dashboard

**Dashboard → Manage → New Dashboard**, or the first-time template choice, offers **Flow Insights**: runs, failure rate, p95 run time and time saved as stats, runs by state and p50/p95 run time over time, the ten Flows with the most failures and the most time saved, and an **All Flows** table. Its **Workspace** and **Flow** variables narrow it, and it opens on the last 7 days. It reads the `wmi_flow_*` series that [Observe](OBSERVABILITY.md) keeps of Core's own metrics (`job="wemanageit"`, on by default), so it doesn't need the Prometheus endpoint turned on. Totals over the range are exact; the p95 run time is estimated from the histogram's buckets.

These are instance-level series, so workspace members without access to Core's own metrics see empty panels; the Flows list still shows them their workspace's numbers.

Anyone in a workspace can read Insights (`GET /api/flows/insights`): the strip and the per-Flow numbers count only the Flows they may read.

## API

| Method | Path | Does |
|---|---|---|
| `GET` | `/api/flows/insights?period=24h\|7d\|30d&workspace=` | The period's totals, the period before, and a row per Flow that ran. `7d` by default. |
| `PUT` | `/api/flows/{id}/insights` | Sets `savedMinutes` (0 to 10,080, in tenths; `null` clears it). |

[Flows](FLOWS.md)
