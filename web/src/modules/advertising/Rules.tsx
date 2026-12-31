// Advertising's Rules and Budgets (#Advertising%20rules): what may be
// spent, who must agree, and what happens without anyone watching
// (docs/ADVERTISING.md).
import { useState } from "react";
import { OctagonX, Play, Plus, X } from "lucide-react";
import { api } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import {
  cell,
  many,
  money,
  networkNames,
  networks,
  pageHash,
  type Account,
  type NetworkId,
} from "./model";
import {
  Amount,
  EditDialog,
  Meter,
  Pick,
  Said,
  Text,
  Tick,
  Whole,
  blank,
  maxAge,
  removeKept,
  saveKept,
  useMe,
  useWork,
} from "./parts";
import type {
  Condition,
  Level3,
  Limit,
  LimitList,
  LimitUse,
  Metric,
  Rule,
  RuleHit,
  RuleList,
  RuleRow,
  Settings,
} from "./types";
import "./advertising.css";

const startNeeds = [
  ["always", "Someone Else, Always"],
  ["above", "Above an Amount a Day"],
  ["never", "Nobody"],
] as const;
const raiseNeeds = [
  ["always", "Someone Else, Always"],
  ["above", "Above a Percentage a Day"],
  ["never", "Nobody"],
] as const;

const newRule = (currency: string): Rule => ({
  ...blank,
  name: "",
  state: "dry",
  accounts: [],
  level: "ad",
  words: "",
  when: "numbers",
  conditions: [{ metric: "spend", is: "above", value: 0, days: 3 }],
  currency,
  then: "pause",
  percent: 15,
  most: 0,
  again: false,
  ownerId: "",
});

const dayOf = (d: string) =>
  formatDate(d + "T00:00:00Z", {
    month: "long",
    day: "numeric",
    timeZone: "UTC",
  });

export default function AdvertisingRules() {
  const me = useMe();
  const [dialog, setDialog] = useState<
    "limits" | "approval" | "pace" | "stop" | Rule | null
  >(null);
  const limits = useList<LimitList>("/advertising/limits", {
    maxAge,
    isEmpty: () => false,
  });
  const settings = useList<Settings>("/advertising/settings", {
    maxAge: 10_000,
    isEmpty: () => false,
  }).data;
  const rules = useList<RuleList>("/advertising/rules", {
    maxAge,
    isEmpty: (d) => d.rules.length === 0,
  });
  const l = limits.data,
    stopped = !!l?.brakes.stopped,
    close = () => setDialog(null);
  const month =
    l &&
    formatDate(l.month + "-01T00:00:00Z", { month: "long", timeZone: "UTC" });
  const metrics = rules.data?.metrics ?? [];
  const button = (label: string, open: "limits" | "approval" | "pace") =>
    me.manage &&
    settings && (
      <button type="button" onClick={() => setDialog(open)}>
        {label}
      </button>
    );
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Rules and Budgets"
        description="What may be spent, by whom, and what happens without anyone watching."
        action={
          me.manage &&
          l && (
            <button
              type="button"
              className={stopped ? "primary" : "danger"}
              onClick={() => setDialog("stop")}
            >
              {stopped ? (
                <Play size={16} aria-hidden="true" />
              ) : (
                <OctagonX size={16} aria-hidden="true" />
              )}
              {stopped ? "Allow Ads Again" : "Pause All Ads"}
            </button>
          )
        }
      />
      {stopped && (
        <p className="error" role="status">
          {l!.brakes.stoppedBy} paused all ads
          {l!.brakes.stoppedAt && (
            <>
              {" "}
              <Ago at={l!.brakes.stoppedAt} />
            </>
          )}
          : {l!.brakes.why}. Nothing is published or started, and no rule acts.
        </p>
      )}
      <div className="ad-stack">
        <div className="ad-half">
          <Panel
            title="Spending Limits"
            detail={month && `${month}. Nothing is published past a limit.`}
            action={button("Change Limits", "limits")}
          >
            <ListState read={limits} loading="Loading limits…" empty={null}>
              {l && <Limits limits={l.limits} />}
            </ListState>
          </Panel>
          <Panel
            title="Who Must Approve"
            action={button("Change Approvals", "approval")}
          >
            {settings && <Approvals s={settings} />}
          </Panel>
        </div>
        <Panel
          title="Rules"
          detail="Checked every hour"
          flush
          action={
            me.may("buyer") && (
              <button
                type="button"
                onClick={() =>
                  setDialog(newRule(me.accounts[0]?.currency ?? ""))
                }
              >
                <Plus size={16} aria-hidden="true" />
                New Rule
              </button>
            )
          }
        >
          <ListState
            read={rules}
            loading="Loading rules…"
            empty={
              <Empty title="No Rules Yet">
                A rule pauses what does not work, raises what does, or stops ads
                whose page is down. It starts as a dry run.
              </Empty>
            }
          >
            <TableWrap label="Rules" className="ad-table">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Rule</th>
                    <th scope="col">When</th>
                    <th scope="col">Then</th>
                    <th scope="col">State</th>
                    <th scope="col">Last</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {(rules.data?.rules ?? []).map((r) => {
                    const [tone, word] = ruleStates[r.state as Rule["state"]];
                    return (
                      <tr key={r.id}>
                        <th scope="row">
                          {r.name}
                          <small>Acts as {r.owner}</small>
                        </th>
                        <td>{whenText(r, metrics)}</td>
                        <td>{thenText(r)}</td>
                        <td>
                          <Status tone={r.problem ? "warn" : tone}>
                            {word}
                          </Status>
                          {r.problem && <small>{r.problem}</small>}
                        </td>
                        <td>
                          {r.last ? <Ago at={r.last.at} /> : "Never"}
                          {r.hits > 0 && (
                            <small>{many(r.hits, "time")} in 28 days</small>
                          )}
                        </td>
                        <td>
                          {r.mayEdit && (
                            <button
                              type="button"
                              aria-label={"Edit " + r.name}
                              onClick={() => setDialog(ruleOf(r))}
                            >
                              Edit
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          </ListState>
        </Panel>
        <Log accounts={me.accounts} />
        {settings && me.manage && (
          <Panel
            title="Publishing and Reading"
            action={button("Change These", "pace")}
          >
            <Facts
              items={[
                [
                  "Publishing",
                  `${many(settings.pace.gapSeconds, "second")} between changes, at most ${many(settings.pace.perMinute, "request")} a minute and ${settings.pace.perDay.toLocaleString()} a day`,
                ],
                ["Tries Again", many(settings.pace.retries, "time")],
                [
                  "Reads Accounts",
                  `Every ${many(settings.import.minutes, "minute")} for the last ${many(settings.import.days, "day")}, and once a day for the last ${settings.import.fullDays}`,
                ],
                [
                  "Library",
                  `${settings.storageMb.toLocaleString()} MB at most`,
                ],
                [
                  "Tracking",
                  <span key="t" className="mono ad-address">
                    {settings.tracking || "None"}
                  </span>,
                ],
              ]}
            />
          </Panel>
        )}
      </div>
      {dialog === "limits" && settings && (
        <LimitsDialog
          settings={settings}
          accounts={me.accounts}
          onClose={close}
        />
      )}
      {dialog === "approval" && settings && (
        <ApprovalDialog settings={settings} onClose={close} />
      )}
      {dialog === "pace" && settings && (
        <PaceDialog
          settings={settings}
          accounts={me.accounts}
          onClose={close}
        />
      )}
      {dialog === "stop" && (
        <EditDialog
          title={stopped ? "Allow Ads Again" : "Pause All Ads"}
          saveLabel={stopped ? "Allow Ads" : "Pause All Ads"}
          start={{ reason: "" }}
          save={(v) =>
            api("/advertising/stop", "PUT", {
              stop: !stopped,
              reason: v.reason,
            })
          }
          onClose={close}
        >
          {(v, set) => (
            <>
              <p>
                {stopped
                  ? "The publishing queue and the rules go on. Campaigns stay paused until someone starts each one."
                  : "This pauses every running campaign on Meta, Google and TikTok, and stops the publishing queue and all rules. It is also in Kill Switches."}
              </p>
              <Text
                label="Reason"
                required
                max={500}
                value={v.reason}
                onChange={(reason) => set({ reason })}
                placeholder={stopped ? "" : "Why are you pausing everything?"}
              />
            </>
          )}
        </EditDialog>
      )}
      {dialog && typeof dialog === "object" && (
        <RuleDialog
          rule={dialog}
          metrics={metrics}
          accounts={me.accounts.filter(
            (a) => me.manage || me.on(a.id, "buyer"),
          )}
          onClose={close}
        />
      )}
    </>
  );
}

/** Limits are how much of each limit is spent, here and on Overview. */
export function Limits({ limits }: { limits: LimitUse[] }) {
  if (!limits.length)
    return (
      <p className="muted">No limit is set. Set one before anyone publishes.</p>
    );
  return (
    <div className="ad-meters">
      {limits.map((x) => (
        <Meter
          key={x.network + x.accountId + x.currency}
          name={x.name}
          share={x.spent / x.amount}
          value={`${money(x.spent, x.currency, true)} of ${money(x.amount, x.currency, true)}`}
          note={
            (x.passesOn
              ? `Reached around ${dayOf(x.passesOn)} at this pace.`
              : `On course for ${money(x.course, x.currency, true)}.`) +
            (x.promised > x.spent
              ? ` ${money(x.promised, x.currency, true)} with every budget that runs.`
              : "")
          }
        />
      ))}
    </div>
  );
}

function Approvals({ s }: { s: Settings }) {
  const a = s.approval;
  return (
    <Facts
      items={[
        [
          "Start a Campaign",
          a.start === "above"
            ? `Someone else, above ${(a.startAbove / 1e6).toLocaleString()} a day in the account's currency`
            : a.start === "always"
              ? "Someone else, always"
              : "Nobody",
        ],
        [
          "Raise a Budget",
          a.raise === "above"
            ? `Someone else, above ${a.raisePercent}% a day`
            : a.raise === "always"
              ? "Someone else, always"
              : "Nobody",
        ],
        [
          "AI and Rules",
          "Follow the same approvals. YOLO mode never covers ad spending.",
        ],
        [
          "Landing Page Down",
          s.checkPages ? "Publishing waits until it answers" : "Not checked",
        ],
        [
          "At a Limit",
          s.stopAtLimit
            ? "Running campaigns are paused"
            : "Nothing new is published, and you are told",
        ],
      ]}
    />
  );
}

const put = (settings: Settings, change: Partial<Settings>) =>
  api("/advertising/settings", "PUT", { ...settings, ...change });

function LimitsDialog({
  settings,
  accounts,
  onClose,
}: {
  settings: Settings;
  accounts: Account[];
  onClose: () => void;
}) {
  const currencies = [...new Set(accounts.map((a) => a.currency))].sort();
  return (
    <EditDialog
      title="Spending Limits"
      medium
      start={{ limits: settings.limits, stopAtLimit: settings.stopAtLimit }}
      save={(v) => put(settings, v)}
      onClose={onClose}
    >
      {(v, set) => {
        const change = (i: number, c: Partial<Limit>) =>
          set({
            limits: v.limits.map((l, j) => (i === j ? { ...l, ...c } : l)),
          });
        return (
          <>
            <p>
              The most that may be spent in a month. You are told at 80% and
              95%.
            </p>
            {v.limits.map((l, i) => (
              <div key={i} className="ad-line">
                <Pick<string>
                  label="Covers"
                  value={l.accountId || l.network}
                  options={[
                    ["", "Every Network"],
                    ...networks.map((n) => [n, networkNames[n]] as const),
                    ...accounts.map((a) => [a.id, a.name] as const),
                  ]}
                  onChange={(x) => {
                    const a = accounts.find((y) => y.id === x);
                    change(
                      i,
                      a
                        ? {
                            accountId: a.id,
                            network: "",
                            currency: a.currency,
                          }
                        : { accountId: "", network: x as NetworkId | "" },
                    );
                  }}
                />
                <Pick
                  label="Currency"
                  value={l.currency}
                  options={[...new Set([...currencies, l.currency])].map(
                    (c) => [c, c] as const,
                  )}
                  onChange={(currency) => change(i, { currency })}
                />
                <Amount
                  label="A Month"
                  currency=""
                  required
                  value={l.amount}
                  onChange={(amount) => change(i, { amount })}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove limit ${i + 1}`}
                  onClick={() =>
                    set({ limits: v.limits.filter((_, j) => j !== i) })
                  }
                >
                  <X size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                set({
                  limits: [
                    ...v.limits,
                    {
                      network: "",
                      accountId: "",
                      currency: currencies[0] ?? "USD",
                      amount: 0,
                    },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              Add a Limit
            </button>
            <Tick
              label="Pause what runs once a limit is reached"
              detail="Without this, only new spending is refused."
              checked={v.stopAtLimit}
              onChange={(stopAtLimit) => set({ stopAtLimit })}
            />
          </>
        );
      }}
    </EditDialog>
  );
}

function ApprovalDialog({
  settings,
  onClose,
}: {
  settings: Settings;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Who Must Approve"
      start={{ ...settings.approval, checkPages: settings.checkPages }}
      save={({ checkPages, ...approval }) =>
        put(settings, { approval, checkPages })
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Pick
            label="Start a Campaign"
            value={v.start}
            options={startNeeds}
            onChange={(start) => set({ start })}
          />
          {v.start === "above" && (
            <Amount
              label="Above, a Day in the Account's Currency"
              currency=""
              required
              value={v.startAbove}
              onChange={(startAbove) => set({ startAbove })}
            />
          )}
          <Pick
            label="Raise a Budget"
            value={v.raise}
            options={raiseNeeds}
            onChange={(raise) => set({ raise })}
          />
          {v.raise === "above" && (
            <Whole
              label="Above, Percent a Day"
              min={0}
              max={1000}
              value={v.raisePercent}
              onChange={(raisePercent) => set({ raisePercent })}
            />
          )}
          <Tick
            label="Block publishing when the landing page is down"
            detail="Uses the monitors in Status, and opens the page itself."
            checked={v.checkPages}
            onChange={(checkPages) => set({ checkPages })}
          />
          <p className="muted small">
            Pausing and lowering a budget never wait for anyone.
          </p>
        </>
      )}
    </EditDialog>
  );
}

function PaceDialog({
  settings,
  accounts,
  onClose,
}: {
  settings: Settings;
  accounts: Account[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Publishing and Reading"
      medium
      start={{
        ...settings.pace,
        ...settings.import,
        storageMb: settings.storageMb,
        tracking: settings.tracking,
        accountTracking: settings.accountTracking,
      }}
      save={({
        minutes,
        days,
        fullDays,
        storageMb,
        tracking,
        accountTracking,
        ...pace
      }) =>
        put(settings, {
          pace,
          import: { minutes, days, fullDays },
          storageMb,
          tracking,
          accountTracking,
        })
      }
      onClose={onClose}
    >
      {(v, set) => {
        const whole = (
          label: string,
          key:
            | "gapSeconds"
            | "perMinute"
            | "perDay"
            | "retries"
            | "pausePercent"
            | "minutes"
            | "days"
            | "fullDays"
            | "storageMb",
          min: number,
          max: number,
        ) => (
          <Whole
            label={label}
            min={min}
            max={max}
            value={v[key]}
            onChange={(n) => set({ [key]: n })}
          />
        );
        return (
          <>
            <div className="form-grid">
              {whole("Seconds Between Changes", "gapSeconds", 0, 3600)}
              {whole("Requests a Minute", "perMinute", 1, 10_000)}
              {whole("Requests a Day", "perDay", 1, 1_000_000)}
              {whole("Try Again, Times", "retries", 0, 10)}
              {whole("Wait at This Use, Percent", "pausePercent", 10, 95)}
              {whole("Read Accounts Every, Minutes", "minutes", 15, 1440)}
              {whole("Days Read Each Time", "days", 1, 30)}
              {whole("Days Read Once a Day", "fullDays", 1, 90)}
              {whole("Library Size, MB", "storageMb", 10, 1_000_000)}
            </div>
            <Text
              label="Tracking Added to Every Link"
              rows={3}
              max={1000}
              value={v.tracking}
              onChange={(tracking) => set({ tracking })}
            />
            {accounts.map((a) => (
              <Text
                key={a.id}
                label={"Tracking for " + a.name}
                max={1000}
                value={v.accountTracking[a.id] ?? ""}
                placeholder="As above"
                onChange={(t) =>
                  set({ accountTracking: { ...v.accountTracking, [a.id]: t } })
                }
              />
            ))}
          </>
        );
      }}
    </EditDialog>
  );
}

// ---- rules

const ruleStates: Record<Rule["state"], [Tone, string]> = {
  on: ["good", "On"],
  dry: ["neutral", "Dry Run"],
  off: ["neutral", "Off"],
};
const levelWords: Record<string, string> = {
  campaign: "campaign",
  set: "ad set",
  ad: "ad",
};

/** ruleOf is a rule without what its row adds. */
const ruleOf = (r: RuleRow): Rule => {
  const {
    owner: _owner,
    last: _last,
    hits: _hits,
    problem: _problem,
    mayEdit: _mayEdit,
    ...rest
  } = r;
  return rest as Rule;
};

function whenText(r: RuleRow, metrics: Metric[]) {
  if (r.when === "page") return "The landing page is down";
  return r.conditions
    .map((c) => {
      const m = metrics.find((x) => x.id === c.metric);
      return `${m?.name ?? c.metric} ${c.is} ${cell(c.value, m?.kind ?? "count", r.currency)} in ${many(c.days, "day")}`;
    })
    .join(", and ");
}

const thenText = (r: RuleRow) =>
  r.then === "pause"
    ? `Pause the ${levelWords[r.level]}` +
      (r.again ? ", and start it again after" : "")
    : r.then === "suggest"
      ? "Draft new versions and ask you"
      : `${r.percent > 0 ? "Raise" : "Lower"} the budget by ${Math.abs(r.percent)}%` +
        (r.percent > 0 ? `, at most ${money(r.most, r.currency)} a day` : "");

function RuleDialog({
  rule,
  metrics,
  accounts,
  onClose,
}: {
  rule: Rule;
  metrics: Metric[];
  accounts: Account[];
  onClose: () => void;
}) {
  const [hits, setHits] = useState<RuleHit[] | null>(null);
  const work = useWork();
  const currencies = [
    ...new Set([...accounts.map((a) => a.currency), rule.currency]),
  ].filter(Boolean);
  const kindOf = (id: string) =>
    metrics.find((m) => m.id === id)?.kind ?? "count";
  return (
    <EditDialog
      title={rule.id ? "Edit " + rule.name : "New Rule"}
      medium
      start={rule}
      save={(v) => saveKept("rules", v)}
      remove={
        rule.id
          ? {
              label: "Delete Rule",
              body: "What it did so far stays as it is.",
              run: () => removeKept("rules", rule.id),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => {
        const change = (i: number, c: Partial<Condition>) =>
          set({
            conditions: v.conditions.map((x, j) =>
              i === j ? { ...x, ...c } : x,
            ),
          });
        const amounts =
          v.then === "budget" ||
          v.conditions.some((c) => kindOf(c.metric) === "money");
        return (
          <>
            <div className="form-grid">
              <Text
                label="Name"
                required
                max={120}
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Pick
                label="State"
                value={v.state}
                options={[
                  ["dry", "Dry Run, Only Says What It Would Do"],
                  ["on", "On"],
                  ["off", "Off"],
                ]}
                onChange={(state) => set({ state })}
              />
              <Pick
                label="Looks At"
                value={v.when}
                options={[
                  ["numbers", "Numbers"],
                  ["page", "The Landing Page Being Down"],
                ]}
                onChange={(when) => set({ when })}
              />
              {v.when === "numbers" && (
                <Pick<Level3>
                  label="Of Each"
                  value={v.level}
                  options={[
                    ["ad", "Ad"],
                    ["set", "Ad Set"],
                    ["campaign", "Campaign"],
                  ]}
                  onChange={(level) => {
                    // An ad has no budget, and only ads get new versions.
                    const lost = level === "ad" ? "budget" : "suggest";
                    set({
                      level,
                      then: v.then === lost ? "pause" : v.then,
                      conditions:
                        level === "ad"
                          ? v.conditions
                          : v.conditions.map((c) =>
                              c.metric === "frequency"
                                ? { ...c, metric: "spend", value: 0 }
                                : c,
                            ),
                    });
                  }}
                />
              )}
              <Text
                label="Names With These Words"
                max={120}
                value={v.words}
                placeholder="All of them"
                onChange={(words) => set({ words })}
              />
              {amounts && v.when === "numbers" && (
                <Pick
                  label="Amounts In"
                  value={v.currency}
                  options={currencies.map((c) => [c, c] as const)}
                  onChange={(currency) => set({ currency })}
                  hint="Accounts in another currency are left out."
                />
              )}
            </div>
            {accounts.length > 1 && (
              <fieldset>
                <legend>Ad Accounts</legend>
                <p className="muted small">
                  None chosen means every one you may buy for.
                </p>
                <div className="ad-two">
                  {accounts.map((a) => (
                    <Tick
                      key={a.id}
                      label={a.name}
                      checked={v.accounts.includes(a.id)}
                      onChange={(on) =>
                        set({
                          accounts: on
                            ? [...v.accounts, a.id]
                            : v.accounts.filter((x) => x !== a.id),
                        })
                      }
                    />
                  ))}
                </div>
              </fieldset>
            )}
            {v.when === "page" ? (
              <Tick
                label="Start the ads again once the page answers"
                checked={v.again}
                onChange={(again) => set({ again })}
              />
            ) : (
              <>
                <fieldset>
                  <legend>When All of This Is True</legend>
                  {v.conditions.map((c, i) => (
                    <div key={i} className="ad-line">
                      <Pick
                        label="Number"
                        value={c.metric}
                        options={metrics
                          .filter(
                            (m) => m.id !== "frequency" || v.level === "ad",
                          )
                          .map((m) => [m.id, m.name] as const)}
                        onChange={(metric) => change(i, { metric, value: 0 })}
                      />
                      <Pick
                        label="Is"
                        value={c.is}
                        options={[
                          ["above", "Above"],
                          ["below", "Below"],
                        ]}
                        onChange={(is) => change(i, { is })}
                      />
                      <Value
                        key={c.metric}
                        kind={kindOf(c.metric)}
                        value={c.value}
                        onChange={(value) => change(i, { value })}
                      />
                      <Whole
                        label="Last Days"
                        min={1}
                        max={30}
                        value={c.days}
                        onChange={(days) => change(i, { days })}
                      />
                      <button
                        type="button"
                        className="icon-button"
                        disabled={v.conditions.length === 1}
                        aria-label={`Remove condition ${i + 1}`}
                        onClick={() =>
                          set({
                            conditions: v.conditions.filter((_, j) => j !== i),
                          })
                        }
                      >
                        <X size={16} />
                      </button>
                    </div>
                  ))}
                  {v.conditions.length < 6 && (
                    <button
                      type="button"
                      onClick={() =>
                        set({
                          conditions: [
                            ...v.conditions,
                            {
                              metric: "results",
                              is: "below",
                              value: 1,
                              days: 3,
                            },
                          ],
                        })
                      }
                    >
                      <Plus size={16} aria-hidden="true" />
                      And
                    </button>
                  )}
                </fieldset>
                <div className="form-grid">
                  <Pick<Rule["then"]>
                    label="Then"
                    value={v.then}
                    options={[
                      ["pause", "Pause It"],
                      v.level === "ad"
                        ? ["suggest", "Draft New Versions and Ask Me"]
                        : ["budget", "Change Its Budget"],
                    ]}
                    onChange={(then) => set({ then })}
                  />
                  {v.then === "budget" && (
                    <Whole
                      label="By, Percent"
                      min={-50}
                      max={50}
                      value={v.percent}
                      onChange={(percent) => set({ percent })}
                      hint="Less than 0 lowers it."
                    />
                  )}
                  {v.then === "budget" && v.percent > 0 && (
                    <Amount
                      label="At Most a Day"
                      currency={v.currency}
                      required
                      value={v.most}
                      onChange={(most) => set({ most })}
                    />
                  )}
                </div>
              </>
            )}
            <p className="muted small">
              It acts as you, with what you may do. Limits and approvals apply
              to it as they do to you.
            </p>
            <Said {...work} />
            <button
              type="button"
              disabled={work.busy}
              onClick={() =>
                void work.run(async () =>
                  setHits(
                    await api<RuleHit[]>("/advertising/rules/try", "POST", v),
                  ),
                )
              }
            >
              See What It Would Do Now
            </button>
            {hits && (
              <ul className="ad-lines">
                {hits.length === 0 && <li>Nothing fits it now.</li>}
                {hits.slice(0, 20).map((h, i) => (
                  <li key={i}>
                    <span>
                      {h.name}
                      <small>{h.message}</small>
                    </span>
                    <Status tone={hitStates[h.state][0]}>
                      {hitStates[h.state][1]}
                    </Status>
                  </li>
                ))}
                {hits.length > 20 && <li>And {hits.length - 20} more.</li>}
              </ul>
            )}
          </>
        );
      }}
    </EditDialog>
  );
}

function Value({
  kind,
  value,
  onChange,
}: {
  kind: string;
  value: number;
  onChange: (v: number) => void;
}) {
  if (kind === "money")
    return (
      <Amount label="Amount" currency="" value={value} onChange={onChange} />
    );
  const by = kind === "percent" ? 100 : 1;
  return (
    <Field label={kind === "percent" ? "Percent" : "Value"} required>
      <input
        type="number"
        min={0}
        step="any"
        required
        defaultValue={Math.round(value * by * 1e6) / 1e6}
        onChange={(e) => onChange((e.target.valueAsNumber || 0) / by)}
      />
    </Field>
  );
}

const hitStates: Record<RuleHit["state"], [Tone, string]> = {
  would: ["neutral", "Would Act"],
  done: ["good", "Done"],
  refused: ["warn", "Not Allowed"],
  suggested: ["neutral", "Suggested"],
  undone: ["neutral", "Started Again"],
};

function Log({ accounts }: { accounts: Account[] }) {
  const read = useList<RuleHit[]>("/advertising/rules/log", { maxAge });
  if (!read.data?.length) return null;
  return (
    <Panel title="What Rules Did" flush>
      <TableWrap label="What rules did" className="ad-table">
        <table>
          <thead>
            <tr>
              <th scope="col">What</th>
              <th scope="col">Rule</th>
              <th scope="col">State</th>
              <th scope="col">When</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {read.data.slice(0, 50).map((h) => (
              <tr key={h.id}>
                <th scope="row">
                  {h.name}
                  <small>
                    {accounts.find((a) => a.id === h.accountId)?.name}.{" "}
                    {h.message}
                  </small>
                  {(h.copies ?? []).length > 0 && (
                    <details>
                      <summary>{many(h.copies.length, "new version")}</summary>
                      <ul>
                        {h.copies.map((c, i) => (
                          <li key={i}>
                            <b>{c.headline}</b> {c.body}
                          </li>
                        ))}
                      </ul>
                    </details>
                  )}
                </th>
                <td>{h.rule}</td>
                <td>
                  <Status tone={hitStates[h.state][0]}>
                    {hitStates[h.state][1]}
                  </Status>
                </td>
                <td>
                  <Ago at={h.at} />
                </td>
                <td>
                  {h.jobId && (
                    <a
                      className="button"
                      href={pageHash("queue", { job: h.jobId })}
                      aria-label={"Details of " + h.name}
                    >
                      Details
                    </a>
                  )}
                  {h.state === "suggested" && h.assetId && (
                    <a
                      className="button"
                      href={pageHash("create", {
                        tab: "remix",
                        winner: h.assetId,
                      })}
                      aria-label={"Make new versions of " + h.name}
                    >
                      Make Them
                    </a>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}
