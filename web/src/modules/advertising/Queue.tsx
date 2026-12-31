// Advertising's Publishing Queue (#Advertising%20queue): every change to
// an ad network, one step at a time (docs/ADVERTISING.md).
import { useEffect, useState } from "react";
import { Pause, Play } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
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
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import { NetworkName } from "./SpendChart";
import { count, many, networkNames, pageHash } from "./model";
import { Said, Segments, maxAge, useAddress, useMe, useWork } from "./parts";
import type { Found, Job, JobState, Queue, Step } from "./types";
import "./advertising.css";

export const jobStates: Record<JobState, [Tone, string]> = {
  approval: ["warn", "Waiting for Approval"],
  queued: ["neutral", "Waiting"],
  working: ["neutral", "Working"],
  done: ["good", "Done"],
  failed: ["bad", "Failed"],
  unsure: ["warn", "Check Needed"],
  declined: ["bad", "Declined"],
  cancelled: ["neutral", "Cancelled"],
};
const stepStates: Record<Step["state"], [Tone, string]> = {
  waiting: ["neutral", "Waiting"],
  sending: ["neutral", "Sending"],
  done: ["good", "Done"],
  failed: ["bad", "Failed"],
  unsure: ["warn", "No Answer"],
};
const groups = [
  ["", "All"],
  ["working", "Working"],
  ["failed", "Failed"],
  ["unsure", "Check Needed"],
  ["done", "Done"],
] as const;

export default function AdvertisingQueue() {
  const at = useAddress("queue"),
    me = useMe(),
    work = useWork();
  const [limit, setLimit] = useState(50);
  const state = at.get("state") as (typeof groups)[number][0];
  const read = useList<Queue>(
    `/advertising/queue?limit=${limit}` + (state && "&state=" + state),
    {
      maxAge: 5_000,
      keep: "advertising-queue",
      isEmpty: (d) => d.jobs.length === 0,
    },
  );
  const q = read.data;
  const moving = !!q && (q.counts.working ?? 0) + (q.counts.queued ?? 0) > 0;
  const { reload } = read;
  useEffect(() => {
    if (!moving) return;
    const t = window.setInterval(() => {
      if (!document.hidden) void reload();
    }, 5_000);
    return () => window.clearInterval(t);
  }, [moving, reload]);
  const paused = !!q?.brakes.queuePaused;
  const held = (q?.use ?? []).filter((u) => u.heldUntil),
    low = (q?.use ?? []).filter((u) => !u.heldUntil && u.writes > 0);
  const opened = at.get("job");
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Publishing Queue"
        description="Each change to an ad network, one step at a time. A lost connection never makes the same ad twice."
        action={
          me.manage &&
          q && (
            <button
              type="button"
              disabled={work.busy}
              onClick={() =>
                void work.run(() =>
                  api("/advertising/queue", "PUT", { paused: !paused }),
                )
              }
            >
              {paused ? (
                <Play size={16} aria-hidden="true" />
              ) : (
                <Pause size={16} aria-hidden="true" />
              )}
              {paused ? "Go On" : "Pause Queue"}
            </button>
          )
        }
      />
      <Said {...work} />
      {q?.brakes.stopped && (
        <p className="error" role="status">
          All ads are paused by {q.brakes.stoppedBy}: {q.brakes.why}. Nothing is
          published until this ends under{" "}
          <a href={pageHash("rules")}>Rules and Budgets</a>.
        </p>
      )}
      {paused && (
        <p className="notice" role="status">
          {q!.brakes.queueBy} paused the queue. Changes wait here until it goes
          on. Pausing ads still works.
        </p>
      )}
      <div className="ad-bar">
        <Segments
          label="State"
          value={state}
          options={groups}
          onChange={(state) => at.set({ state })}
        />
        <p className="muted small">
          {held.length > 0
            ? held.map((u) => (
                <span key={u.network}>
                  {networkNames[u.network]} waits: {u.why}, until{" "}
                  <Ago at={u.heldUntil!} />.{" "}
                </span>
              ))
            : low
                .map(
                  (u) =>
                    `${networkNames[u.network]}: ${count(u.left)} more requests today`,
                )
                .join(". ")}
        </p>
      </div>
      <ListState
        read={read}
        loading="Loading the queue…"
        empty={
          <Empty title={state ? "Nothing Here" : "Nothing Published Yet"}>
            {state
              ? "No change is in this state."
              : "Campaigns you publish and changes you make show here, step by step."}
          </Empty>
        }
      >
        <Panel title="Changes" meta={q && count(q.total)} flush>
          <TableWrap label="Changes" className="ad-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Change</th>
                  <th scope="col">Account</th>
                  <th scope="col">By</th>
                  <th scope="col">State</th>
                  <th scope="col">Progress</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {(q?.jobs ?? []).map((j) => {
                  const [tone, word] = jobStates[j.state];
                  return (
                    <tr key={j.id}>
                      <th scope="row">
                        <button
                          type="button"
                          className="ad-open"
                          onClick={() => at.set({ job: j.id })}
                        >
                          {j.title}
                        </button>
                        {j.note && <small>{j.note}</small>}
                      </th>
                      <td>
                        {j.account}
                        <small>
                          <NetworkName network={j.network} />
                        </small>
                      </td>
                      <td>{j.rule ? "Rule: " + j.rule : j.madeBy}</td>
                      <td>
                        <Status tone={tone}>{word}</Status>
                        {j.message && <small>{j.message}</small>}
                      </td>
                      <td>
                        {j.endedAt ? (
                          <Ago at={j.endedAt} />
                        ) : (
                          <>
                            <span className="ad-meter-bar">
                              <i
                                style={{
                                  inlineSize:
                                    (j.done / Math.max(1, j.steps.length)) *
                                      100 +
                                    "%",
                                }}
                              />
                            </span>
                            {j.done} of {j.steps.length}
                          </>
                        )}
                      </td>
                      <td>
                        <JobActions
                          job={j}
                          run={work.run}
                          onSettle={() => at.set({ job: j.id })}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          {q && q.total > q.jobs.length && limit < 200 && (
            <div className="ad-more">
              <button type="button" onClick={() => setLimit(200)}>
                Show More
              </button>
            </div>
          )}
        </Panel>
      </ListState>
      {opened && (
        <JobDialog
          key={opened}
          id={opened}
          onClose={() => at.set({ job: undefined })}
        />
      )}
    </>
  );
}

function JobActions({
  job: j,
  run,
  onSettle,
}: {
  job: Job;
  run: ReturnType<typeof useWork>["run"];
  onSettle?: () => void;
}) {
  if (!j.mine) return null;
  return (
    <div className="row-actions">
      {j.state === "approval" && (
        <a className="button" href="#Approvals">
          Approvals
        </a>
      )}
      {j.state === "failed" && (
        <>
          {j.draftId && (
            <a
              className="button"
              href={pageHash("campaigns", { draft: j.draftId })}
              aria-label={"Fix " + j.title}
            >
              Fix
            </a>
          )}
          <button
            type="button"
            aria-label={"Try " + j.title + " again"}
            onClick={() =>
              void run(
                () => api(`/advertising/queue/${j.id}/retry`, "POST"),
                "It goes on where it stopped.",
              )
            }
          >
            Try Again
          </button>
        </>
      )}
      {j.state === "unsure" && onSettle && (
        <button
          type="button"
          aria-label={"Check " + j.title}
          onClick={onSettle}
        >
          Check
        </button>
      )}
      {["approval", "queued", "failed", "unsure"].includes(j.state) && (
        <button
          type="button"
          aria-label={"Cancel " + j.title}
          onClick={async () => {
            if (
              await confirmAction({
                title: `Cancel ${j.title}?`,
                body: j.done
                  ? `${many(j.done, "thing")} made so far stay paused at ${networkNames[j.network]}. Nothing more is made.`
                  : "Nothing was changed yet, and nothing will be.",
                confirmLabel: "Cancel This Change",
                danger: true,
              })
            )
              await run(() => api(`/advertising/queue/${j.id}/cancel`, "POST"));
          }}
        >
          Cancel
        </button>
      )}
    </div>
  );
}

function JobDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const work = useWork();
  const read = useList<Job>("/advertising/queue/" + id, {
    maxAge: 3_000,
    isEmpty: () => false,
  });
  const j = read.data;
  return (
    <Modal title={j?.title ?? "Change"} onClose={onClose} medium>
      <ListState read={read} loading="Loading…" empty={null}>
        {j && (
          <>
            <Said {...work} />
            <Facts
              items={[
                [
                  "State",
                  <Status key="s" tone={jobStates[j.state][0]}>
                    {jobStates[j.state][1]}
                  </Status>,
                ],
                ["Account", `${j.account}, ${networkNames[j.network]}`],
                [
                  "Asked By",
                  j.rule ? `${j.madeBy}, through ${j.rule}` : j.madeBy,
                ],
                ...(j.reason
                  ? ([["Reason", j.reason]] as [string, string][])
                  : []),
                ...(j.approvedBy
                  ? ([["Approved By", j.approvedBy]] as [string, string][])
                  : []),
              ]}
            />
            {j.message && <p>{j.message}</p>}
            {j.state === "unsure" && j.mine && (
              <Settle job={j} run={work.run} />
            )}
            <ol className="ad-steps">
              {j.steps.map((s) => (
                <li key={s.key}>
                  <Status tone={stepStates[s.state][0]}>
                    {stepStates[s.state][1]}
                  </Status>
                  <span>
                    {s.title}
                    {(s.message || s.result) && (
                      <small className={s.message ? "" : "mono"}>
                        {s.message || s.result}
                      </small>
                    )}
                  </span>
                </li>
              ))}
            </ol>
            <JobActions job={j} run={work.run} />
          </>
        )}
      </ListState>
    </Modal>
  );
}

// Settle asks what became of a step that was never answered.
function Settle({
  job: j,
  run,
}: {
  job: Job;
  run: ReturnType<typeof useWork>["run"];
}) {
  const read = useList<Found[]>(`/advertising/queue/${j.id}/found`, {
    maxAge: 0,
    isEmpty: () => false,
  });
  const name = networkNames[j.network];
  const settle = (found: string) =>
    run(
      () => api(`/advertising/queue/${j.id}/settle`, "POST", { found }),
      "The queue goes on.",
    );
  return (
    <div className="ad-inset">
      <p>
        {name} did not answer the last step, so it may exist already. Look
        before it is asked for again.
      </p>
      {read.loading && <p className="muted">Looking at {name}…</p>}
      <ErrorBox error={read.error ? message(read.error) : ""} />
      {read.data && (
        <>
          {read.data.length > 0 ? (
            <Field label={`What ${name} Has`}>
              <ul className="ad-lines">
                {read.data.map((f) => (
                  <li key={f.id}>
                    <span>
                      {f.name}
                      <small>
                        <span className="mono">{f.id}</span>
                        {f.at && (
                          <>
                            , made <Ago at={f.at} />
                          </>
                        )}
                      </small>
                    </span>
                    <button type="button" onClick={() => void settle(f.id)}>
                      This Is It
                    </button>
                  </li>
                ))}
              </ul>
            </Field>
          ) : (
            <p>{name} shows nothing that fits.</p>
          )}
          <button type="button" onClick={() => void settle("")}>
            It Was Not Made, Ask Again
          </button>
        </>
      )}
    </div>
  );
}
