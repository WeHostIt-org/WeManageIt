# Kill Switches

**Security & Access → Kill Switches** stops things fast when something is wrong. Only administrators of the main
instance open it. Monitoring, alerts, sign-in and Core's own backups always keep working.

## Kill All

Press **Kill All** twice. The first press arms the button for five seconds, so one click by accident stops nothing. The
second press never asks for a password or a reason. It stops:

| Switch | What it stops |
| --- | --- |
| AI | The assistant, AI clients over [MCP](MCP.md), and AI steps in Flows ([more](AI.md#kill-switch)) |
| Automations | Flows, Scripts, Procedures, Runbook steps, Schedules and Triggers |
| Agent Jobs | Deploys, updates, backups and commands on Servers |

Each works on its own too, with its own button in the table. In the same second new work is refused, and what waits in
the queue is cancelled. Work that already runs is asked to stop, tenants' work included.

### What keeps running

- **Restores and package updates finish.** Stopping one halfway can leave a database broken or packages half installed.
  They are listed under **Needs Your Eyes**, and **Stop Anyway** stops one after you confirm.
- **Infrastructure changes under way** (an [Infrastructure as Code](IAC.md) apply) cannot be cut off and finish.
- **Could Not Stop** means the work did not end within 15 seconds, or WeManageIt lost track of it. It may still be
  running on its Server, for example when the Server went offline: check the Server.
- **Terminals** people opened themselves stay open.

## Other switches

Cloud Changes ([Cloud](CLOUD.md)), File Integrity Scans ([File Integrity](FILE-INTEGRITY.md)) and
[Assessments](ASSESSMENTS.md) have a kill switch as well. Kill All leaves them alone; the page shows them, stops them
and turns them back on. The switches on those features' own pages are the same ones.

**Advertising** is there too, as [Pause All Ads](ADVERTISING.md#limits-approvals-and-pause-all-ads), and Kill All leaves it alone: it pauses
every running campaign at Meta, Google Ads and TikTok, and turning it back on starts none of them again.

## Say what happened

The reason comes afterwards, on the page or in the log, where a stop shows **Reason Needed** until someone gives one.
People see that a switch is on, and who used it, in a banner on every page. Tenants see only that work is stopped.

## Turn things back on

**Turn Back On** asks which switches, what happened, and then that it is you, as for other sensitive changes
([sign-in](AUTHENTICATION.md)). An API token cannot do it.

Work that was stopped stays stopped. Schedules go on from their next planned time, and missed runs are recorded as
skipped, not made up. A Flow that was waiting (for an approval or a time) goes on when Automations are back on.

## Log

The log keeps every use of a switch: when, who, which, and why, also from the features' own pages. **Export CSV**
downloads all of it. The audit log has the same events as `killswitch.on`, `killswitch.off` and `killswitch.reason`.

## API

| Method | Route | Access |
| --- | --- | --- |
| GET | `/api/kill-switches` | The page (administrators) |
| GET | `/api/kill-switches/status` | Everyone: which switches are on, for the banner |
| GET | `/api/kill-switches/log`, `/api/kill-switches/log.csv` | Every use (administrators) |
| POST | `/api/kill-switches/stop` | `{"all": true}` or `{"switches": ["ai", "jobs"]}`, with an optional `reason` (administrators) |
| POST | `/api/kill-switches/resume` | The same, with a `reason` and a recent sign-in (administrators) |
| PUT | `/api/kill-switches/events/{id}/reason` | Say why (administrators) |
