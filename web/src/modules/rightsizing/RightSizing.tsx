// Right-sizing: recommended limits for containers and Stacks and sizes for
// Servers, with the evidence each one rests on (docs/RIGHT-SIZING.md).
// Nothing here changes anything by itself: a person asks, and an Approval
// follows when the settings say so.
import { useState } from "react";
import { Copy, RefreshCw, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import ActionGroup from "../../components/ActionGroup";
import { ListState } from "../../components/ListState";
import { ReviewStep, useReview } from "../../components/ReviewStep";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { formatMoney } from "../costs/model";
import "./rightsizing.css";
import {
  actionable,
  composeLimits,
  confidences,
  cores,
  filterContainers,
  limitText,
  serverVerdicts,
  size,
  states,
  target,
  verdicts,
  type Evidence,
  type Limit,
  type Show,
  type SizedContainer,
  type SizingOverview,
  type SizingReport,
  type SizingSettings,
} from "./model";
import { SettingScope } from "../../components/SettingsSection";

/** RightSizing is the page. */
export default function RightSizing({
  onOpenServer,
  onOpenStack,
}: {
  onOpenServer: (id: string) => void;
  onOpenStack: (id: string) => void;
}) {
  const read = useList<SizingOverview>("/right-sizing", {
    maxAge: 60_000,
    isEmpty: () => false,
  });
  const [tab, setTab] = useState("containers"),
    [review, setReview] = useState<SizedContainer | null>(null),
    [settings, setSettings] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const data = read.data;
  // While the recommendations are worked out, look for the end.
  usePoll(() => void read.reload(), data?.working ? 5000 : null);
  async function refresh() {
    setBusy(true);
    try {
      await api("/right-sizing/refresh", "POST");
      setError("");
      setNotice("Working the recommendations out again.");
      await read.reload();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const changes = data?.containers.filter(actionable).length ?? 0;
  return (
    <>
      <SectionTitle
        helpDoc="rightsizing"
        eyebrow="INFRASTRUCTURE"
        title="Right-Sizing"
        description="Recommended limits for containers and Stacks, and sizes for Servers, from what they really used. Nothing changes by itself."
        action={
          data?.manage && (
            <div className="button-row">
              <button type="button" onClick={() => setSettings(true)}>
                <Settings2 size={16} aria-hidden="true" /> Settings
              </button>
              <button
                type="button"
                className="primary"
                disabled={busy || data.working}
                onClick={() => void refresh()}
              >
                <RefreshCw size={16} aria-hidden="true" />
                {data.working ? "Working…" : "Refresh"}
              </button>
            </div>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ListState read={read} loading="Loading recommendations…" empty={null}>
        {data && !data.computedAt ? (
          <Empty title="No Recommendations Yet">
            {data.working
              ? "They are being worked out now. This can take a few minutes."
              : "They are worked out from the metrics that agents send. The first ones follow within an hour of the first readings."}
          </Empty>
        ) : (
          data?.computedAt && (
            <>
              <MetricStrip
                label="Recommendations"
                items={[
                  {
                    label: "Containers to Change",
                    value: changes.toLocaleString(),
                    detail: `Of ${data.containers.length.toLocaleString()}`,
                  },
                  {
                    label: "Oversized Servers",
                    value: data.servers
                      .filter((s) => s.verdict === "smaller")
                      .length.toLocaleString(),
                    detail: `Of ${data.servers.length.toLocaleString()}`,
                  },
                  ...(data.saving
                    ? [
                        {
                          label: "Expected Saving",
                          value: formatMoney(data.saving),
                          detail: "A month, an estimate",
                        },
                      ]
                    : []),
                  {
                    label: "Evidence Window",
                    value: `${data.windowDays} days`,
                    detail: <Ago at={data.computedAt} prefix="Worked out " />,
                  },
                ]}
              />
              <Tabs
                label="Right-Sizing"
                active={tab}
                onChange={setTab}
                tabs={[
                  { id: "containers", label: "Containers" },
                  { id: "stacks", label: "Stacks" },
                  { id: "servers", label: "Servers" },
                  { id: "changes", label: "Changes" },
                ]}
              >
                {tab === "containers" && (
                  <Containers data={data} onReview={setReview} />
                )}
                {tab === "stacks" && (
                  <Stacks data={data} onOpenStack={onOpenStack} />
                )}
                {tab === "servers" && (
                  <Servers data={data} onOpenServer={onOpenServer} />
                )}
                {tab === "changes" && <Changes />}
              </Tabs>
            </>
          )
        )}
      </ListState>
      {review && data && (
        <Review
          c={review}
          data={data}
          onOpenStack={onOpenStack}
          onClose={() => setReview(null)}
          onAsked={(text) => {
            setReview(null);
            setNotice(text);
            setTab("changes");
            void read.reload();
          }}
        />
      )}
      {settings && data && (
        <SettingsDialog
          applies={data.applies}
          onClose={() => setSettings(false)}
          onSaved={() => {
            setSettings(false);
            setNotice(
              "Settings saved. Choose Refresh to use them now instead of at the next run.",
            );
            void read.reload();
          }}
        />
      )}
    </>
  );
}

/** Change shows a limit now and the recommended one. */
function Change({ l, show }: { l: Limit; show: (n: number) => string }) {
  const now = limitText(l.limit, show);
  if (l.change === "keep") return <>{now}</>;
  return (
    <>
      {now} <span aria-hidden="true">→</span>
      <span className="sr-only"> to </span> <strong>{show(target(l))}</strong>
    </>
  );
}

function Containers({
  data,
  onReview,
}: {
  data: SizingOverview;
  onReview: (c: SizedContainer) => void;
}) {
  const [query, setQuery] = useState(""),
    [show, setShow] = useState<Show>("changes");
  const list = filterContainers(data.containers, query, show);
  return (
    <>
      <div className="toolbar">
        <Field label="Search">
          <input
            type="search"
            value={query}
            placeholder="Container, Stack or Server"
            onChange={(e) => setQuery(e.target.value)}
          />
        </Field>
        <Field label="Show">
          <select
            value={show}
            onChange={(e) => setShow(e.target.value as Show)}
          >
            <option value="changes">Containers to Change</option>
            <option value="all">All Containers</option>
          </select>
        </Field>
      </div>
      {list.length === 0 ? (
        <Empty title="No Containers">
          {data.containers.length === 0
            ? "No agent sent container metrics in the last hour. Turn on metrics for a Server's agent."
            : query
              ? "Nothing matches the search."
              : "Every container is about the right size, or needs more readings. Show All Containers to see them."}
        </Empty>
      ) : (
        <TableWrap label="Container recommendations">
          <table>
            <thead>
              <tr>
                <th scope="col">Container</th>
                <th scope="col">Recommendation</th>
                <th scope="col">CPU Limit</th>
                <th scope="col">Memory Limit</th>
                <th scope="col">Confidence</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.serverId + "/" + c.name}>
                  <th scope="row">
                    {c.name}
                    <br />
                    <small className="muted">
                      {c.stack ? `${c.stack} on ${c.server}` : c.server}
                    </small>
                  </th>
                  <td>
                    <Status tone={verdicts[c.verdict][0]}>
                      {verdicts[c.verdict][1]}
                    </Status>
                    {c.request && (
                      <>
                        <br />
                        <small>Change requested</small>
                      </>
                    )}
                  </td>
                  <td>
                    <Change l={c.cpu} show={cores} />
                  </td>
                  <td>
                    <Change l={c.memory} show={size} />
                  </td>
                  <td>{confidences[c.evidence.confidence]}</td>
                  <td>
                    <ActionGroup
                      target={c.name}
                      main={[{ label: "Review", onSelect: () => onReview(c) }]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}

function Stacks({
  data,
  onOpenStack,
}: {
  data: SizingOverview;
  onOpenStack: (id: string) => void;
}) {
  if (data.stacks.length === 0)
    return (
      <Empty title="No Stacks">
        No container with metrics belongs to a Stack.
      </Empty>
    );
  return (
    <>
      <p className="help-text">
        The limits of each Stack's containers on a Server, added up. A container
        without a limit adds nothing to the limits now.
      </p>
      <TableWrap label="Stack recommendations">
        <table>
          <thead>
            <tr>
              <th scope="col">Stack</th>
              <th scope="col">Containers to Change</th>
              <th scope="col">Without a Limit</th>
              <th scope="col">CPU Limits</th>
              <th scope="col">Memory Limits</th>
              <th scope="col">Confidence</th>
              <th scope="col">Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.stacks.map((s) => (
              <tr key={s.serverId + "/" + s.name}>
                <th scope="row">
                  {s.name}
                  <br />
                  <small className="muted">{s.server}</small>
                </th>
                <td>
                  {s.changes} of {s.containers}
                </td>
                <td>{s.unlimited}</td>
                <td>
                  {cores(s.cpu)} <span aria-hidden="true">→</span>
                  <span className="sr-only"> to </span>{" "}
                  <strong>{cores(s.recommendedCpu)}</strong>
                </td>
                <td>
                  {size(s.memory)} <span aria-hidden="true">→</span>
                  <span className="sr-only"> to </span>{" "}
                  <strong>{size(s.recommendedMemory)}</strong>
                </td>
                <td>{confidences[s.confidence]}</td>
                <td>
                  {s.stackId ? (
                    <ActionGroup
                      target={s.name}
                      main={[
                        {
                          label: "Open",
                          onSelect: () => onOpenStack(s.stackId),
                        },
                      ]}
                    />
                  ) : (
                    <span className="muted">Not managed here</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

function Servers({
  data,
  onOpenServer,
}: {
  data: SizingOverview;
  onOpenServer: (id: string) => void;
}) {
  if (data.servers.length === 0)
    return (
      <Empty title="No Servers">
        No agent sent host metrics in the last hour. Turn on metrics for a
        Server's agent.
      </Empty>
    );
  const priced = data.servers.some((s) => s.cost);
  return (
    <>
      <p className="help-text">
        Sizes that keep a Server under its targets at the 95th percentile.
        Resize or combine Servers at their provider: WeManageIt changes none of
        this.
        {priced && " Savings are estimates, as if the price followed the size."}
      </p>
      <TableWrap label="Server recommendations">
        <table>
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Recommendation</th>
              <th scope="col">Use, 95th</th>
              <th scope="col">Size</th>
              <th scope="col">Could Move To</th>
              {priced && <th scope="col">Saving a Month</th>}
              <th scope="col">Evidence</th>
              <th scope="col">Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.servers.map((s) => (
              <tr key={s.serverId}>
                <th scope="row">{s.server}</th>
                <td>
                  <Status tone={serverVerdicts[s.verdict][0]}>
                    {serverVerdicts[s.verdict][1]}
                  </Status>
                </td>
                <td className="sizing-nowrap">
                  {cores(s.cpuUsage.p95)}
                  <br />
                  {size(s.memoryUsage.p95)}
                </td>
                <td className="sizing-nowrap">
                  {cores(s.cores)}, {size(s.memory)}
                  {["smaller", "larger"].includes(s.verdict) && (
                    <>
                      <br />
                      <span aria-hidden="true">→</span>
                      <span className="sr-only">to</span>{" "}
                      <strong>
                        {cores(s.recommendedCores)}, {size(s.recommendedMemory)}
                      </strong>
                    </>
                  )}
                </td>
                <td>
                  {s.combine ? (
                    <>
                      {s.combine.server}
                      <br />
                      <small className="muted">
                        Then at {s.combine.cpuPercent}% CPU,{" "}
                        {s.combine.memoryPercent}% memory
                      </small>
                    </>
                  ) : (
                    "—"
                  )}
                </td>
                {priced && (
                  <td>
                    {s.saving && <>{formatMoney(s.saving)} resized</>}
                    {s.saving && s.combineSaving && <br />}
                    {s.combineSaving && (
                      <>{formatMoney(s.combineSaving)} combined</>
                    )}
                    {!s.saving &&
                      !s.combineSaving &&
                      (s.cost ? "None" : "Cost not known")}
                  </td>
                )}
                <td>
                  {confidences[s.evidence.confidence]}
                  <br />
                  <small className="muted">
                    {s.evidence.coverage}% covered
                  </small>
                </td>
                <td>
                  <ActionGroup
                    target={s.server}
                    main={[
                      {
                        label: "Open",
                        onSelect: () => onOpenServer(s.serverId),
                      },
                    ]}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

function Changes() {
  const read = useList<SizingReport>("/right-sizing/requests", {
    maxAge: 15_000,
    isEmpty: (r) => r.requests.length === 0,
  });
  const report = read.data;
  usePoll(
    () => void read.reload(),
    report?.requests.some((q) => q.state === "applying") ? 5000 : null,
  );
  return (
    <ListState
      read={read}
      loading="Loading changes…"
      empty={
        <Empty title="No Changes Yet">
          Recommendations that someone asks to apply show here, with what they
          saved.
        </Empty>
      }
    >
      {report && (
        <>
          <MetricStrip
            label="What applied recommendations changed"
            items={[
              { label: "Applied", value: report.applied.toLocaleString() },
              {
                label: "Taken Back",
                value: `${cores(report.cpuFreed)}, ${size(report.memoryFreed)}`,
                detail: "Limits lowered",
              },
              {
                label: "Added",
                value: `${cores(report.cpuAdded)}, ${size(report.memoryAdded)}`,
                detail: "Limits raised",
              },
              {
                label: "First Limits",
                value: report.firstLimits.toLocaleString(),
                detail: "Containers that had none",
              },
            ]}
          />
          <Panel title="Changes" flush>
            <TableWrap label="Requested changes">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Container</th>
                    <th scope="col">State</th>
                    <th scope="col">CPU Limit</th>
                    <th scope="col">Memory Limit</th>
                    <th scope="col">Evidence</th>
                    <th scope="col">Asked By</th>
                  </tr>
                </thead>
                <tbody>
                  {report.requests.map((q) => (
                    <tr key={q.id}>
                      <th scope="row">
                        {q.container}
                        <br />
                        <small className="muted">{q.server}</small>
                      </th>
                      <td>
                        <Status tone={states[q.state][0]}>
                          {states[q.state][1]}
                        </Status>
                        {q.message && (
                          <>
                            <br />
                            <small>{q.message}</small>
                          </>
                        )}
                      </td>
                      <td>
                        {limitText(q.cpuBefore, cores)}{" "}
                        <span aria-hidden="true">→</span>
                        <span className="sr-only"> to </span>{" "}
                        <strong>{cores(q.cpuAfter)}</strong>
                      </td>
                      <td>
                        {limitText(q.memoryBefore, size)}{" "}
                        <span aria-hidden="true">→</span>
                        <span className="sr-only"> to </span>{" "}
                        <strong>{size(q.memoryAfter)}</strong>
                      </td>
                      <td>
                        {confidences[q.evidence.confidence]}
                        <br />
                        <small className="muted">{dates(q.evidence)}</small>
                      </td>
                      <td>
                        {q.requestedBy}
                        <br />
                        <small className="muted">
                          <Ago at={q.createdAt} />
                        </small>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        </>
      )}
    </ListState>
  );
}

const dates = (e: Evidence) => `${formatDate(e.from)} to ${formatDate(e.to)}`;

/** Review shows what a recommendation rests on, and how to apply it. */
function Review({
  c,
  data,
  onOpenStack,
  onClose,
  onAsked,
}: {
  c: SizedContainer;
  data: SizingOverview;
  onOpenStack: (id: string) => void;
  onClose: () => void;
  onAsked: (notice: string) => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [copied, setCopied] = useState(false);
  const change = useReview<object>();
  const row = (name: string, l: Limit, show: (n: number) => string) => (
    <tr>
      <th scope="row">{name}</th>
      <td>{show(l.usage.p50)}</td>
      <td>{show(l.usage.p95)}</td>
      <td>{show(l.usage.p99)}</td>
      <td>{show(l.usage.peak)}</td>
      <td>{limitText(l.limit, show)}</td>
      <td>
        <strong>{show(target(l))}</strong>
      </td>
    </tr>
  );
  async function review() {
    setBusy(true);
    setError("");
    try {
      await change.open(
        {
          serverId: c.serverId,
          container: c.name,
          cpu: target(c.cpu),
          memory: target(c.memory),
        },
        (body) => api("/right-sizing/requests/review", "POST", body),
      );
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  async function ask() {
    if (!change.step) return;
    setBusy(true);
    setError("");
    try {
      await api("/right-sizing/requests", "POST", change.step.body);
      onAsked(
        data.approval
          ? `The change of ${c.name} waits for an Approval.`
          : `${c.name} is being replaced with the new limits.`,
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Review ${c.name}`} onClose={onClose} wide>
      <div className="sizing-review" hidden={!!change.step}>
        <Status tone={verdicts[c.verdict][0]}>{verdicts[c.verdict][1]}</Status>
        {c.reasons.length > 0 && (
          <ul>
            {c.reasons.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        )}
        <TableWrap label="Use and limits">
          <table>
            <thead>
              <tr>
                <th scope="col">Resource</th>
                <th scope="col">Half the Time</th>
                <th scope="col">95th</th>
                <th scope="col">99th</th>
                <th scope="col">Peak</th>
                <th scope="col">Limit Now</th>
                <th scope="col">Recommended</th>
              </tr>
            </thead>
            <tbody>
              {row("CPU", c.cpu, cores)}
              {row("Memory", c.memory, size)}
            </tbody>
          </table>
        </TableWrap>
        <Facts
          items={[
            ["Evidence Window", dates(c.evidence)],
            ["Readings", `${c.evidence.coverage}% of the window`],
            ["Confidence", confidences[c.evidence.confidence]],
            [
              "Held Back by the CPU Limit",
              c.throttledPercent === null
                ? "Not reported"
                : `${c.throttledPercent.toFixed(1)}% of the time`,
            ],
            ["Out of Memory", counts(c.outOfMemory)],
            ["Restarts by the Engine", counts(c.restarts)],
          ]}
        />
        <ErrorBox error={change.step ? "" : error} />
        {actionable(c) &&
          (c.stack ? (
            <>
              <p>
                This container belongs to the Stack {c.stack}. Put these limits
                in its Compose file and deploy it:
              </p>
              <pre tabIndex={0} aria-label="Compose limits">
                {composeLimits(c)}
              </pre>
            </>
          ) : c.request ? (
            <p>A change of its limits is already waiting.</p>
          ) : c.canApply ? (
            <p>
              Applying replaces the container, so it stops for a moment.{" "}
              {data.approval
                ? "It waits for an Approval first."
                : "It starts at once."}
            </p>
          ) : (
            <p>
              {data.applies
                ? "An administrator can ask to apply this."
                : "Set the limits where the container is managed."}
            </p>
          ))}
      </div>
      <div className="form-actions" hidden={!!change.step}>
        <button type="button" onClick={onClose}>
          Close
        </button>
        {actionable(c) && c.stack && (
          <>
            {c.stackId && (
              <button type="button" onClick={() => onOpenStack(c.stackId)}>
                Open Stack
              </button>
            )}
            <button
              type="button"
              className="primary"
              onClick={() =>
                void navigator.clipboard
                  .writeText(composeLimits(c))
                  .then(() => setCopied(true))
                  .catch((e) => setError(message(e)))
              }
            >
              <Copy size={16} aria-hidden="true" />
              {copied ? "Copied" : "Copy Limits"}
            </button>
          </>
        )}
        {c.canApply && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() => void review()}
          >
            {busy ? "Checking…" : "Review Change"}
          </button>
        )}
      </div>
      {change.step && (
        <ReviewStep
          review={change.step.review}
          title="Review Change"
          busyLabel="Asking…"
          busy={busy}
          error={error}
          onBack={() => {
            setError("");
            change.close();
          }}
          onConfirm={() => void ask()}
        />
      )}
    </Modal>
  );
}

const counts = (n: number | null) =>
  n === null ? "Not reported" : Math.round(n).toLocaleString();

/** SettingsDialog is the policy recommendations follow. */
function SettingsDialog({
  applies,
  onClose,
  onSaved,
}: {
  applies: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const read = useList<SizingSettings>("/right-sizing/settings", {
    maxAge: 0,
    isEmpty: () => false,
  });
  const [draft, setDraft] = useState<SizingSettings | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const s = draft ?? read.data;
  async function save() {
    if (!s) return;
    setBusy(true);
    try {
      await api("/right-sizing/settings", "PUT", s);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const number = (
    label: string,
    key: Exclude<keyof SizingSettings, "approval" | "version">,
    min: number,
    max: number,
    hint?: string,
    step = 1,
  ) =>
    s && (
      <Field label={label} hint={hint}>
        <input
          type="number"
          required
          min={min}
          max={max}
          step={step}
          value={s[key]}
          onChange={(e) => setDraft({ ...s, [key]: Number(e.target.value) })}
        />
      </Field>
    );
  const approval = (change: Partial<SizingSettings["approval"]>) =>
    s && setDraft({ ...s, approval: { ...s.approval, ...change } });
  return (
    <Modal title="Right-Sizing Settings" onClose={onClose} wide>
      <ListState read={read} loading="Loading settings…" empty={null}>
        {s && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <SettingScope scope="instance" changed={!!draft} />
            <div className="form-grid">
              <Field
                label="Evidence Window"
                hint="A longer window sees monthly peaks; a shorter one follows changes sooner."
              >
                <select
                  value={s.windowDays}
                  onChange={(e) =>
                    setDraft({ ...s, windowDays: Number(e.target.value) })
                  }
                >
                  <option value={7}>7 Days</option>
                  <option value={14}>14 Days</option>
                  <option value={30}>30 Days</option>
                </select>
              </Field>
              {number("Work Out Every (Hours)", "refreshHours", 1, 168)}
              {number(
                "Readings Needed (%)",
                "minCoverage",
                10,
                100,
                "Below this share of the window nothing is recommended.",
              )}
              {number(
                "CPU Headroom (%)",
                "cpuHeadroom",
                0,
                300,
                "Added to the 99th percentile.",
              )}
              {number(
                "Memory Headroom (%)",
                "memoryHeadroom",
                0,
                300,
                "Added to the 99th percentile. The peak always fits.",
              )}
              {number("Least CPU (Cores)", "minCpu", 0.01, 4, undefined, 0.01)}
              {number("Least Memory (MiB)", "minMemoryMiB", 6, 4096)}
              {number(
                "Server CPU Target (%)",
                "serverCpu",
                10,
                95,
                "How busy a Server may be at the 95th percentile.",
              )}
              {number("Server Memory Target (%)", "serverMemory", 10, 95)}
              {applies && (
                <Field label="Approvals Wait (Hours)">
                  <input
                    type="number"
                    min={1}
                    max={720}
                    value={s.approval.expiresHours}
                    disabled={!s.approval.required}
                    onChange={(e) =>
                      approval({ expiresHours: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
            </div>
            {applies && (
              <>
                <Field
                  label="Groups That May Approve"
                  hint="Group names, separated by commas. Leave empty for every administrator."
                >
                  <input
                    value={s.approval.groups.join(",")}
                    disabled={!s.approval.required}
                    onChange={(e) =>
                      approval({
                        groups: e.target.value ? e.target.value.split(",") : [],
                      })
                    }
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={s.approval.required}
                    onChange={(e) => approval({ required: e.target.checked })}
                  />
                  Applying a recommendation needs an Approval
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={s.approval.noSelfApproval}
                    disabled={!s.approval.required}
                    onChange={(e) =>
                      approval({ noSelfApproval: e.target.checked })
                    }
                  />
                  Whoever asks may not approve their own request
                </label>
              </>
            )}
            <ErrorBox error={error} />
            <div className="form-actions">
              <button type="button" onClick={onClose}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Saving…" : "Save Settings"}
              </button>
            </div>
          </form>
        )}
      </ListState>
    </Modal>
  );
}
