// The Runs tab of a journey monitor: the latest run from each vantage
// point, earlier runs, and one run step by step.
import { Enlargeable } from "../../components/DiagramViewer";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useList } from "../../lib/liststate";
import { formatDateTime } from "../../lib/datetime";
import { Empty, Field, Modal } from "../../components/ui";
import { ListState, ReadStatus } from "../../components/ListState";
import { Ago, Panel, Status } from "../../components/workspace";
import { ms } from "./model";
import {
  bars,
  failedAt,
  timing,
  type JourneyRun,
  type JourneyRuns as Runs,
} from "./journey";

const stepWord = {
  passed: ["Passed", "good"],
  failed: ["Failed", "bad"],
  skipped: ["Not Run", "neutral"],
} as const;

const RunState = ({ run }: { run: JourneyRun }) => (
  <Status tone={run.up ? "good" : "bad"}>{run.up ? "Passed" : "Failed"}</Status>
);

function Table({
  label,
  heads,
  children,
}: {
  label: string;
  heads: string[];
  children: ReactNode;
}) {
  return (
    <div className="table-scroll" tabIndex={0} role="region" aria-label={label}>
      <table className="st-table">
        <thead>
          <tr>
            {heads.map((h, i) => (
              <th
                key={i}
                scope="col"
                className={h === "Took" ? "num" : undefined}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

function Bar({
  at,
  bad,
}: {
  at: { left: number; width: number };
  bad: boolean;
}) {
  return (
    <span className="jy-track" aria-hidden="true">
      <span
        className={bad ? "jy-bar jy-bar-bad" : "jy-bar"}
        style={{ left: at.left + "%", width: at.width + "%" }}
      />
    </span>
  );
}

/** Waterfall shows when each step ran and how long it took. */
export function Waterfall({ run }: { run: JourneyRun }) {
  const places = bars(run.steps);
  return (
    <Table label="Steps" heads={["Step", "Result", "Time Line", "Took"]}>
      {run.steps.map((s, i) => {
        const more = [
          s.status ? `HTTP ${s.status}` : "",
          (s.tries ?? 1) > 1 ? `${s.tries} tries` : "",
        ].filter(Boolean);
        return (
          <tr key={i}>
            <th scope="row">
              {s.name}
              {s.message && <span className="st-target">{s.message}</span>}
            </th>
            <td>
              <Status tone={stepWord[s.state][1]}>
                {stepWord[s.state][0]}
              </Status>
              {more.length > 0 && (
                <span className="st-target">{more.join(", ")}</span>
              )}
            </td>
            <td className="jy-line">
              {s.state !== "skipped" && (
                <Bar at={places[i]} bad={s.state === "failed"} />
              )}
              {timing(s) && <span className="st-target">{timing(s)}</span>}
            </td>
            <td className="num">
              {s.state === "skipped" ? "—" : ms(s.durationMs)}
            </td>
          </tr>
        );
      })}
    </Table>
  );
}

export function RunDetail({
  run,
  picture,
}: {
  run: JourneyRun;
  picture?: string;
}) {
  const requests = run.requests ?? [];
  const places = bars(requests);
  return (
    <div className="jy-run">
      <p>
        <RunState run={run} /> {run.message}
      </p>
      {run.steps.length > 0 && <Waterfall run={run} />}
      {picture && (
        <figure>
          <Enlargeable
            className="st-shot"
            src={picture}
            alt={`The page when ${failedAt(run) || "the journey"} failed`}
          />
        </figure>
      )}
      {requests.length > 0 && (
        <details>
          <summary>Page Requests ({requests.length})</summary>
          <Table
            label="Page requests"
            heads={["Request", "Status", "Time Line", "Took"]}
          >
            {requests.map((q, i) => (
              <tr key={i}>
                <th scope="row" className="st-message">
                  {q.method} {q.url}
                  <span className="st-target">{q.type}</span>
                </th>
                <td>{q.error || q.status || "No Answer"}</td>
                <td className="jy-line">
                  <Bar
                    at={places[i]}
                    bad={!!q.error || (q.status ?? 0) >= 400}
                  />
                </td>
                <td className="num">{ms(q.durationMs)}</td>
              </tr>
            ))}
          </Table>
        </details>
      )}
      <Lines title="Console Errors" list={run.console} />
      <Lines title="Hosts Not Allowed" list={run.blocked} />
    </div>
  );
}

function Lines({ title, list }: { title: string; list?: string[] }) {
  if (!list?.length) return null;
  return (
    <details>
      <summary>
        {title} ({list.length})
      </summary>
      <ul className="jy-lines">
        {list.map((x, i) => (
          <li key={i}>{x}</li>
        ))}
      </ul>
    </details>
  );
}

/** Compared shows each vantage point's latest run side by side. */
export function Compared({ latest }: { latest: JourneyRun[] }) {
  const names = [...new Set(latest.flatMap((r) => r.steps.map((s) => s.name)))];
  return (
    <Table
      label="Latest run from each vantage point"
      heads={["Step", ...latest.map((r) => r.vantageName)]}
    >
      <tr>
        <th scope="row">Whole Journey</th>
        {latest.map((r) => (
          <td key={r.id}>
            <RunState run={r} /> {ms(r.latencyMs)}
            <span className="st-target">
              <Ago at={r.at} />
            </span>
          </td>
        ))}
      </tr>
      {names.map((n) => (
        <tr key={n}>
          <th scope="row">{n}</th>
          {latest.map((r) => {
            const s = r.steps.find((x) => x.name === n);
            return (
              <td key={r.id}>
                {!s || s.state === "skipped" ? (
                  "Not Run"
                ) : (
                  <>
                    <Status tone={stepWord[s.state][1]}>
                      {stepWord[s.state][0]}
                    </Status>{" "}
                    {ms(s.durationMs)}
                  </>
                )}
              </td>
            );
          })}
        </tr>
      ))}
    </Table>
  );
}

export default function JourneyRuns({
  id,
  admin,
  lastCheck,
}: {
  id: string;
  admin: boolean;
  lastCheck: string | null;
}) {
  const [state, setState] = useState("");
  const [vantage, setVantage] = useState("");
  const [open, setOpen] = useState("");
  const query = new URLSearchParams();
  if (state) query.set("state", state);
  if (vantage) query.set("vantage", vantage);
  const filter = query.toString();
  const read = useList<Runs>(
    `/uptime/monitors/${id}/journey-runs` + (filter && "?" + filter),
    { isEmpty: (d) => d.runs.length === 0 && !filter, keep: "runs-" + id },
  );
  // A new check has a new run.
  const seen = useRef(lastCheck);
  useEffect(() => {
    if (seen.current === lastCheck) return;
    seen.current = lastCheck;
    void read.retry();
  }, [lastCheck, read]);
  const latest = read.data?.latest ?? [];
  const runs = read.data?.runs ?? [];
  return (
    <div className="workspace-stack">
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading runs…"
        empty={
          <Empty title="No Runs Yet">
            Each check of this journey shows here with its steps.
          </Empty>
        }
      >
        {latest.length > 1 && (
          <Panel title="Vantage Points Compared" flush>
            <Compared latest={latest} />
          </Panel>
        )}
        <Panel title="Runs" meta="Newest first" flush>
          <div className="form-grid jy-filter">
            <Field label="Result">
              <select value={state} onChange={(e) => setState(e.target.value)}>
                <option value="">All Results</option>
                <option value="passed">Passed</option>
                <option value="failed">Failed</option>
              </select>
            </Field>
            {(latest.length > 1 || vantage) && (
              <Field label="Vantage Point">
                <select
                  value={vantage}
                  onChange={(e) => setVantage(e.target.value)}
                >
                  <option value="">All Vantage Points</option>
                  {latest
                    .filter((r) => !r.vantage.startsWith("hidden-"))
                    .map((r) => (
                      <option key={r.vantage} value={r.vantage}>
                        {r.vantageName}
                      </option>
                    ))}
                </select>
              </Field>
            )}
          </div>
          <Table label="Runs" heads={["When", "Result", "Message", "Took"]}>
            {runs.length === 0 && (
              <tr>
                <td colSpan={4} className="st-quiet">
                  No runs match.
                </td>
              </tr>
            )}
            {runs.map((r) => (
              <tr key={r.id}>
                <th scope="row">
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setOpen(r.id)}
                  >
                    {formatDateTime(r.at)}
                  </button>
                  <span className="st-target">
                    {r.vantageName}
                    {r.late && ", arrived late"}
                  </span>
                </th>
                <td>
                  <RunState run={r} />
                </td>
                <td className="st-message">{r.message || "—"}</td>
                <td className="num">{ms(r.latencyMs)}</td>
              </tr>
            ))}
          </Table>
        </Panel>
      </ListState>
      {open && (
        <OneRun id={id} run={open} admin={admin} onClose={() => setOpen("")} />
      )}
    </div>
  );
}

function OneRun({
  id,
  run,
  admin,
  onClose,
}: {
  id: string;
  run: string;
  admin: boolean;
  onClose: () => void;
}) {
  const path = `/uptime/monitors/${id}/journey-runs/${run}`;
  const read = useList<JourneyRun>(path, { isEmpty: () => false });
  const d = read.data;
  return (
    <Modal
      title={d ? `Run of ${formatDateTime(d.at)}` : "Run"}
      wide
      onClose={onClose}
    >
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        empty={null}
        loading="Loading the run…"
      >
        {d && (
          <RunDetail
            run={d}
            picture={
              d.screenshot && admin ? `/api${path}/screenshot` : undefined
            }
          />
        )}
      </ListState>
    </Modal>
  );
}
