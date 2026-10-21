# 7. Uptime agent trust and consensus

Audit finding **MH2** and the uptime Mediums (audit of 2026-10-20). Before this change any
enrolled agent became an uptime vantage point by posting one results request. It then
received monitor specifications with their credentials, could vote real outages down (one
agent overruled Core under the default `all` agreement), could write backdated beats for
any monitor, and, by reporting monitors up while Core saw them down, could push Core into
degraded mode, which held back every Core-only down.

## What changed

### Vantage points are approved, never implicit

- `uptime_agents` gains `enabled`, `trusted`, `enabled_at` and `enabled_by`. Only enabled
  agents get a plan or have their results counted.
- `POST /agent/v1/uptime/results` from an agent that is not enabled answers **403** and
  creates no vantage row. An agent never seen before is recorded in
  `uptime_agent_requests`, which the **Vantage points** page lists under *Waiting for
  approval* (approve or dismiss).
- Administrators approve, trust, untrust and withdraw agents with
  `PUT /api/uptime/vantage/agents/{id}` (`{"enabled":true,"trusted":false}`), audited as
  `uptime.vantage.agent`. Withdrawing drops trust and the watcher role.
- `uptime.Module.EnableVantage(ctx, tx, environmentID)` approves a server inside an
  enrolment transaction (`enabled_by = 'install key'`), for install keys created with
  *Run uptime checks*. Workstream 12 adds the `uptime` capability to install keys and
  calls it from enrolment; until then, approval is the administrator's toggle.
- **Upgrade:** existing rows written by agents that ran uptime checks (they reported their
  types or posted results) stay enabled, `enabled_by = 'upgrade'`; the rest wait for an
  administrator. Existing watchers were chosen by an administrator, so their agents are
  marked trusted; watchers on any other agent are removed.

### Results are bound to the plan

- Results are accepted only for monitors in the plan Core built for that agent. The plan's
  monitors are stored (`uptime_agents.plan_monitors`), so a Core that does not run the
  scheduler checks them too.
- A current result's time counts as its arrival unless it lies within the monitor's
  freshness (2 × interval + 30 s); a late (buffered) result must lie between the agent's
  approval (at most 24 hours back) and now, or it is dropped.
- Each agent may post at most 10 times per 10 seconds to a Core (429 beyond; the agent
  keeps the results and posts them later).

### Consensus

- Whatever the agreement, agents overrule Core's failed check only when **at least two**
  agents say up **and** they are a **majority** of the answers (Core counted). Otherwise
  the monitor is down, marked *disputed* naming the agents that saw it up.
- The default agreement is now **majority** with Core counted. The upgrade moves stored
  defaults of `all` (the old default) to `majority`; per-monitor choices are kept.
- Path alerts (`uptime_path`) are raised at the monitor's own level (critical).
- Degraded mode counts a Core check as failing only when at least two agents saw the
  monitor up (the overrule rule). When the canaries alone cause it, the `uptime_core` alert
  is **critical**, says until when Core's own downs are held, and the hold ends after
  **15 minutes**; a second critical alert says the downs count again.

### Credentials stay with trusted agents

- A monitor with credentials (sealed settings or a proxy with a password) goes only to
  **trusted** agents, unless its vantage settings set `secrets: true` (*Share this
  monitor's credentials with every agent that checks it*, with a warning in the editor).
  Without a trusted agent it is checked by Core alone; an agents-only monitor reports
  why it has no agent.
- Watchers must be trusted agents; their plans carry Alerter destinations only then. The
  page asks to give watchers Alerters made only for outage notices. A watcher cannot
  relay through Core (it acts exactly when Core is unreachable), so a dedicated,
  narrowly scoped Alerter is the narrow credential.

### Push tokens and Kuma import

- Failed push-token lookups are limited per client (IPv4 address or IPv6 /64): 30 per 10
  minutes, then 429.
- A Kuma push token shorter than 20 characters is not kept on import; the monitor keeps a
  new 32-character token and the import plan and result say so. (Tokens imported earlier
  are stored only as digests, so their length cannot be checked; rotate short ones by
  hand.)
- The Kuma import request honours its 64 MiB limit (it was capped at 2 MiB by
  `platform.Decode`), answering 413 beyond it.
- Imported status pages leave self-hosted analytics (Umami, Plausible or Matomo at an
  address) off with a note, "Analytics skipped: add an integrity hash", since workstream 13
  requires an integrity (SRI) hash Kuma never has; Google Analytics IDs still import.
- Kuma history is capped at 100,000 beats per monitor and 500,000 in all, newest kept, with
  a note; MariaDB reads only that many rows.

## API changes

- New: `PUT /api/uptime/vantage/agents/{id}` (admin, `UptimeVantageAgentSettings`),
  `DELETE /api/uptime/vantage/requests/{id}` (admin).
- `GET /api/uptime/vantage`: agents gain `enabled`, `trusted`, `enabledAt`, `enabledBy`;
  new `requests`; `core` gains `canariesOnly`, `holdUntil`, `capped`.
- Monitor `vantage` gains `secrets` (boolean).
- `Verified.note` may be `disputed`.
- Agent results endpoint: 403 for unapproved agents, 429 when rate-limited.

## Tests

`internal/modules/uptime`: `TestConsensus`, `TestOneAgentCannotHideAnOutage`,
`TestClampAt`, `TestPostLimiter`, `TestEffectiveVantage`,
`TestCredentialsStayWithTrustedAgents`, `TestCanaryOnlyDegradedModeIsCapped`,
`TestPushMissLimiter`, `TestDecodeLarge`; `internal/kuma`: `TestNewestBeats`;
`internal/server`: `TestStatusVantage` (approval, two agents, disputed down, plan-bound
and backdated results, trusted watchers; needs `TEST_DATABASE_URL`).
