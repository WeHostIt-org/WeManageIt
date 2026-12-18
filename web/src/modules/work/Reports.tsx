import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { useLive } from "../../lib/live";
import BarChart from "../../components/BarChart";
import LineChart from "../../components/LineChart";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  boardApi,
  reportLabels,
  type Board,
  type Sprint,
  type Version,
  type WorkReport,
} from "./model";
import { api } from "../../lib/api";
import "./work.css";

// Reports a kanban board has: sprint charts need sprints.
const sprintKinds = ["burndown", "burnup", "velocity", "sprint"];
const kinds = Object.keys(reportLabels);

const reportHelp: Record<string, string> = {
  burndown: "Work left in the sprint, day by day, against the ideal line.",
  burnup: "Work done in the sprint, day by day, against its total scope.",
  velocity: "Work committed and completed in the last seven closed sprints.",
  sprint: "What a sprint committed, added, removed and completed.",
  "cumulative-flow": "Issues in each board column, day by day.",
  control:
    "Days each issue resolved in the period took from starting work to resolved, with the average of the last 10.",
  "created-resolved": "Issues created and resolved, day by day.",
  age: "The average age in days of issues still open, day by day.",
  "time-in-status": "Average days issues spent in each status.",
  workload: "Open work by assignee, in the board's estimation.",
  "release-burndown": "Work left in a release, day by day.",
};

function fromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return {
    board: q.get("board") ?? "",
    kind: q.get("kind") ?? "",
    sprint: q.get("sprint") ?? "",
  };
}

/** WorkReports charts a board's work: sprint burndown and burnup,
 * velocity, sprint reports, flow, cycle time, age and workload. */
export default function WorkReports() {
  const start = fromHash();
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [id, setId] = useState(start.board);
  const [kind, setKind] = useState(start.kind || "cumulative-flow");
  const [sprint, setSprint] = useState(start.sprint);
  const [version, setVersion] = useState("");
  const [days, setDays] = useState(30);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [versions, setVersions] = useState<Version[]>([]);
  const [report, setReport] = useState<WorkReport | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    boardApi
      .list()
      .then((list) => {
        setBoards(list);
        if (!list.some((b) => b.id === id) && list.length) setId(list[0].id);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const board = boards?.find((b) => b.id === id);
  const usable = kinds.filter(
    (k) => board?.kind === "scrum" || !sprintKinds.includes(k),
  );
  useEffect(() => {
    if (!board) return;
    if (!usable.includes(kind)) setKind("cumulative-flow");
    if (board.kind === "scrum")
      boardApi
        .sprints(board.id)
        .then(setSprints)
        .catch(() => setSprints([]));
    else setSprints([]);
    api<Version[]>(
      `/work/projects/${encodeURIComponent(board.projectKey)}/versions`,
    )
      .then(setVersions)
      .catch(() => setVersions([]));
  }, [board?.id]);
  const load = () =>
    board && usable.includes(kind)
      ? boardApi
          .report(board.id, kind, { sprint, version, days })
          .then((r) => {
            setReport(r);
            setError("");
          })
          .catch((e) => {
            setReport(null);
            setError(message(e));
          })
      : Promise.resolve();
  useEffect(() => {
    setReport(null);
    void load();
    if (board)
      history.replaceState(
        null,
        "",
        `#Work reports?board=${board.id}&kind=${kind}` +
          (sprint ? "&sprint=" + sprint : ""),
      );
  }, [board?.id, kind, sprint, version, days]);
  useLive(["api:/work/boards", "api:/work/sprints", "api:/work/issues"], load, {
    enabled: !!board,
  });

  const needsSprint = ["burndown", "burnup", "sprint"].includes(kind);
  const ranged = [
    "cumulative-flow",
    "control",
    "created-resolved",
    "age",
    "time-in-status",
  ].includes(kind);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Reports"
        description="Charts of a board's work. They count only issues you may browse."
      />
      <ErrorBox error={error} />
      {!boards ? (
        !error && <LoadingPlaceholder label="Loading boards" />
      ) : boards.length === 0 ? (
        <Empty
          title="No Boards Yet"
          action={
            <a className="button" href="#Work boards">
              Open Work Boards
            </a>
          }
        >
          Reports belong to a board. Create one in Work Boards.
        </Empty>
      ) : (
        <>
          <div className="work-toolbar">
            <Field label="Board">
              <select value={id} onChange={(e) => setId(e.target.value)}>
                {boards.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.projectKey}: {b.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Report">
              <select value={kind} onChange={(e) => setKind(e.target.value)}>
                {usable.map((k) => (
                  <option key={k} value={k}>
                    {reportLabels[k]}
                  </option>
                ))}
              </select>
            </Field>
            {needsSprint && (
              <Field label="Sprint">
                <select
                  value={sprint}
                  onChange={(e) => setSprint(e.target.value)}
                >
                  <option value="">Active or Last Sprint</option>
                  {sprints
                    .filter((s) => s.state !== "future")
                    .map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                </select>
              </Field>
            )}
            {kind === "release-burndown" && (
              <Field label="Release">
                <select
                  value={version}
                  onChange={(e) => setVersion(e.target.value)}
                >
                  <option value="">Next Unreleased</option>
                  {versions
                    .filter((v) => !v.archived)
                    .map((v) => (
                      <option key={v.id} value={v.id}>
                        {v.name}
                      </option>
                    ))}
                </select>
              </Field>
            )}
            {ranged && (
              <Field label="Period">
                <select
                  value={days}
                  onChange={(e) => setDays(Number(e.target.value))}
                >
                  {[7, 14, 30, 90, 180].map((d) => (
                    <option key={d} value={d}>
                      Last {d} Days
                    </option>
                  ))}
                </select>
              </Field>
            )}
          </div>
          <Panel title={reportLabels[kind] ?? kind}>
            <p className="help-text">{reportHelp[kind]}</p>
            {!report ? (
              !error && <LoadingPlaceholder label="Loading the report" />
            ) : (
              <ReportBody report={report} />
            )}
          </Panel>
        </>
      )}
    </div>
  );
}

function ReportBody({ report }: { report: WorkReport }) {
  const unit = report.unit === "count" ? "" : report.unit;
  return (
    <>
      {report.note && <p className="help-text">{report.note}</p>}
      {report.series.length > 0 && (
        <LineChart
          label={reportLabels[report.kind] ?? report.kind}
          series={report.series}
          unit={unit === "points" ? "" : unit}
          max={0}
          utc
        />
      )}
      {report.categories.length > 0 && (
        <BarChart
          label={reportLabels[report.kind] ?? report.kind}
          categories={report.categories}
          series={report.bars}
          unit={unit === "points" ? "" : unit}
        />
      )}
      {report.sprint && (
        <>
          <dl className="work-totals">
            {(
              [
                ["Committed", report.sprint.committed],
                ["Added", report.sprint.added],
                ["Removed", report.sprint.removed],
                ["Completed", report.sprint.completed],
                ["Not Completed", report.sprint.notCompleted],
              ] as const
            ).map(([l, v]) => (
              <div key={l}>
                <dt>{l}</dt>
                <dd>{Math.round(v * 10) / 10}</dd>
              </div>
            ))}
          </dl>
          <TableWrap>
            <table>
              <thead>
                <tr>
                  <th>Issue</th>
                  <th>Estimate</th>
                  <th>Outcome</th>
                </tr>
              </thead>
              <tbody>
                {report.sprint.issues.map((i) => (
                  <tr key={i.key}>
                    <td>
                      {i.key} {i.summary}
                    </td>
                    <td>{i.estimate}</td>
                    <td>
                      {i.removed
                        ? "Removed"
                        : i.done
                          ? "Completed"
                          : "Not completed"}
                      {i.added && ", added after the start"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {report.series.length === 0 &&
        report.categories.length === 0 &&
        !report.sprint && (
          <p className="help-text">Nothing to chart for this choice yet.</p>
        )}
    </>
  );
}
