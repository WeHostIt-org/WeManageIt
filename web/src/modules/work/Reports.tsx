import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { useLive } from "../../lib/live";
import BarChart from "../../components/BarChart";
import LineChart from "../../components/LineChart";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import ScoreBasis from "../../components/ScoreBasis";
import { reportBasis } from "./basis";
import {
  boardApi,
  reportLabels,
  type Board,
  type Epic,
  type Forecast,
  type Project,
  type Sprint,
  type Version,
  type WorkReport,
} from "./model";
import { api } from "../../lib/api";
import { workHash } from "../../lib/workroute";
import { Delivery, projectReports, TimeLogged } from "./ProjectReports";
import { TabHead } from "./ui";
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
  epic: "Work done against all the work in an epic, and when it finishes at the pace of the last six weeks.",
  version:
    "Work done against all the work in a version, and when it finishes at the pace of the last six weeks.",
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
export default function WorkReports({ project }: { project: Project }) {
  const start = fromHash();
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [id, setId] = useState(start.board);
  const [kind, setKind] = useState(start.kind || "cumulative-flow");
  const [sprint, setSprint] = useState(start.sprint);
  const [version, setVersion] = useState("");
  const [epic, setEpic] = useState("");
  const [epics, setEpics] = useState<Epic[]>([]);
  useEffect(() => {
    if (kind !== "epic" || !id) return;
    boardApi
      .backlog(id, { limit: 1 })
      .then((b) => {
        setEpics(b.epics);
        setEpic((e) =>
          b.epics.some((x) => x.id === e) ? e : (b.epics[0]?.id ?? ""),
        );
      })
      .catch(() => setEpics([]));
  }, [kind, id]);
  const [days, setDays] = useState(30);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [versions, setVersions] = useState<Version[]>([]);
  const [report, setReport] = useState<WorkReport | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    boardApi
      .list()
      .then((all) => {
        const list = all.filter((b) => b.projectKey === project.key);
        setBoards(list);
        if (!list.some((b) => b.id === id)) setId(list[0]?.id ?? "");
        if (list.length === 0 && !projectReports[kind]) setKind("time");
      })
      .catch((e) => setError(message(e)));
  }, []);
  const board = boards?.find((b) => b.id === id);
  const own = !!projectReports[kind];
  const usable = board
    ? kinds.filter((k) => board.kind === "scrum" || !sprintKinds.includes(k))
    : [];
  useEffect(() => {
    if (!board) return;
    if (!own && !usable.includes(kind)) setKind("cumulative-flow");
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
          .report(board.id, kind, { sprint, version, epic, days })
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
    if (board || (boards && own))
      history.replaceState(
        null,
        "",
        workHash(project.key, "reports", {
          board: board?.id ?? "",
          kind,
          sprint,
        }),
      );
  }, [board?.id, kind, sprint, version, epic, days]);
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
      <TabHead title="Reports" />
      <ErrorBox error={error} />
      {!boards ? (
        !error && <LoadingPlaceholder label="Loading boards" />
      ) : (
        <>
          <div className="work-toolbar">
            {!own && (
              <Field label="Board">
                <select value={id} onChange={(e) => setId(e.target.value)}>
                  {boards.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <Field
              label="Report"
              hint={
                boards.length === 0
                  ? "Sprint and flow reports need a board; create one in the Board tab."
                  : undefined
              }
            >
              <select value={kind} onChange={(e) => setKind(e.target.value)}>
                {usable.map((k) => (
                  <option key={k} value={k}>
                    {reportLabels[k]}
                  </option>
                ))}
                {Object.entries(projectReports).map(([k, l]) => (
                  <option key={k} value={k}>
                    {l}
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
            {kind === "epic" && (
              <Field label="Epic">
                <select value={epic} onChange={(e) => setEpic(e.target.value)}>
                  {epics.length === 0 && (
                    <option value="">No Open Epics</option>
                  )}
                  {epics.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.key} {e.summary}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {(kind === "release-burndown" || kind === "version") && (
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
          {kind === "time" ? (
            <TimeLogged project={project} />
          ) : kind === "delivery" ? (
            <Delivery project={project} />
          ) : (
            <Panel title={reportLabels[kind] ?? kind}>
              <p className="help-text">{reportHelp[kind]}</p>
              {!report ? (
                !error && <LoadingPlaceholder label="Loading the report" />
              ) : (
                <ReportBody report={report} />
              )}
            </Panel>
          )}
          {!own && board && report && (
            <ScoreBasis
              title="What This Report Counts"
              basis={reportBasis(report, board.name, days, {
                sprint: sprints.find((s) => s.id === sprint)?.name,
                version: versions.find((v) => v.id === version)?.name,
              })}
            />
          )}
        </>
      )}
    </div>
  );
}

/** ForecastFacts says how far an epic or version is and when it may
 * finish. */
function ForecastFacts({ f }: { f: Forecast }) {
  const n = (x: number) => String(Math.round(x * 10) / 10);
  const late = f.target && f.date && f.date > f.target;
  return (
    <>
      <dl className="work-totals">
        {(
          [
            ["Done", `${n(f.done)} of ${n(f.total)}`],
            ["Remaining", n(f.remaining)],
            ["Done a Week", n(f.perWeek)],
            [
              "Forecast",
              f.remaining <= 0 ? "Finished" : f.date || "No pace yet",
            ],
            ["Target", f.target || "None"],
          ] as const
        ).map(([l, v]) => (
          <div key={l}>
            <dt>{l}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {f.date && f.early !== f.late && (
        <p className="work-note">
          Between {f.early || "an unknown day"} at the best pace and{" "}
          {f.late || "an unknown day"} at the slowest.
        </p>
      )}
      {late && (
        <p className="work-warning">
          At this pace it finishes after its target date.
        </p>
      )}
      {f.unestimated > 0 && (
        <p className="work-note">
          {f.unestimated} open{" "}
          {f.unestimated === 1 ? "issue has" : "issues have"} no estimate and
          count for nothing here.
        </p>
      )}
    </>
  );
}

function ReportBody({ report }: { report: WorkReport }) {
  const unit = report.unit === "count" ? "" : report.unit;
  return (
    <>
      {report.note && <p className="work-note">{report.note}</p>}
      {report.forecast && <ForecastFacts f={report.forecast} />}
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
          <p className="muted">Nothing to chart for this choice yet.</p>
        )}
    </>
  );
}
