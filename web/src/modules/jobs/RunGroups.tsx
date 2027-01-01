// Executions grouped by job and target (docs/JOBS.md#grouped-by-job): jobs
// whose last run failed, then jobs whose failures are past, then the rest.
import { useState } from "react";
import { apiRead, message } from "../../lib/api";
import { useRead } from "../../lib/liststate";
import { GroupToggle, many, toggled } from "../../components/Grouped";
import { ListState, ReadStatus } from "../../components/ListState";
import { Ago, Status } from "../../components/workspace";
import { Empty, ErrorBox } from "../../components/ui";
import {
  NoneInWorkspace,
  type WorkspaceView,
} from "../../components/WorkspaceScope";
import { areaById, areaTitle } from "../../lib/workspaces";
import { Pager } from "../resources/Resources";
import { format, groupQuery, groupsQuery, type Filters } from "./filters";
import { seconds, spell, stateWords, toneOf, type Job } from "./model";

export type JobGroup = {
  key: string;
  /** The job's last finished run failed and is not resolved. */
  current: boolean;
  runs: number;
  failed: number;
  unresolved: number;
  firstAt: string;
  lastAt: string;
  failedAt: string | null;
  latest: Job;
};
export type JobGroupPage = {
  groups: JobGroup[];
  total: number;
  failing: number;
  recovered: number;
  limit: number;
  offset: number;
  from: string;
};
type Runs = { items: Job[]; nextCursor: number };

const get = async <T,>(path: string, signal?: AbortSignal) =>
  (await apiRead<T>(path, signal)).data;

/** sectionOf is the part of the list a group is in; Core sorts them so. */
export function sectionOf(g: Pick<JobGroup, "current" | "failed">) {
  return g.current
    ? "Current Failures"
    : g.failed > 0
      ? "Past Failures"
      : "Other Jobs";
}

/** RunGroups lists the groups. version reads them again when it changes. */
export function RunGroups({
  filters,
  version,
  scope,
  run,
  onOpen,
  onClear,
}: {
  filters: Filters;
  version: unknown;
  /** The workspace whose jobs show. */
  scope: WorkspaceView;
  /** The run that is open beside the list. */
  run: string;
  onOpen: (id: string) => void;
  onClear: () => void;
}) {
  const line = format(filters);
  const asked = `${line}@${filters.workspace}`;
  const [at, setAt] = useState({ asked, offset: 0 });
  // Other filters start at the first page.
  const offset = at.asked === asked ? at.offset : 0;
  // The line, not the path, names the question: an age such as after:24h is
  // another moment at every read.
  const read = useRead<JobGroupPage>(
    `${asked}@${offset}`,
    (signal) => get(groupsQuery(filters, offset), signal),
    { version, isEmpty: (p) => p.total === 0 },
  );
  return (
    <>
      {/* It reads again every few seconds, so only failures are told. */}
      {!!read.error && <ReadStatus read={read} />}
      <ListState
        read={read}
        status={false}
        loading="Loading executions…"
        empty={
          scope.id && !line ? (
            <NoneInWorkspace of="Recent Executions" view={scope}>
              Nothing ran for this workspace's pages in the last 7 days.
            </NoneInWorkspace>
          ) : (
            <Empty
              title={line ? "No Executions Match" : "No Recent Executions"}
              action={
                line ? (
                  <button type="button" onClick={onClear}>
                    Clear Filters
                  </button>
                ) : undefined
              }
            >
              {line
                ? "No job matches these filters."
                : "Nothing ran in the last 7 days."}
            </Empty>
          )
        }
      >
        {read.data && (
          <GroupTable
            page={read.data}
            filters={filters}
            version={version}
            run={run}
            onOpen={onOpen}
            all={scope.all}
            onOffset={(next) => setAt({ asked, offset: next })}
          />
        )}
      </ListState>
    </>
  );
}

export function GroupTable({
  page,
  filters,
  version,
  run,
  all,
  onOpen,
  onOffset,
}: {
  page: JobGroupPage;
  filters: Filters;
  version: unknown;
  run: string;
  /** Rows of every workspace show, so each names its own. */
  all?: boolean;
  onOpen: (id: string) => void;
  onOffset: (offset: number) => void;
}) {
  const [open, setOpen] = useState<Set<string>>(new Set());
  const counts: Record<string, number> = {
    "Current Failures": page.failing,
    "Past Failures": page.recovered,
    "Other Jobs": page.total - page.failing - page.recovered,
  };
  return (
    <>
      <div className="table-scroll ex-table" data-own-cards>
        <table aria-label="Executions by job">
          <thead>
            <tr>
              <th scope="col">Job</th>
              <th scope="col">Last Run</th>
              <th scope="col" className="ex-when">
                Last Queued
              </th>
              <th scope="col" className="ex-when">
                First Queued
              </th>
              <th scope="col" className="num">
                Failed
              </th>
            </tr>
          </thead>
          {page.groups.map((g, i) => {
            const section = sectionOf(g);
            const starts = i === 0 || sectionOf(page.groups[i - 1]) !== section;
            const isOpen = open.has(g.key);
            return (
              <tbody key={g.key}>
                {starts && (
                  <tr className="ex-day">
                    <th colSpan={5} scope="colgroup">
                      {section}
                      <span>{many(counts[section], "job")}</span>
                    </th>
                  </tr>
                )}
                <tr>
                  <th scope="row">
                    <GroupToggle
                      open={isOpen}
                      onToggle={() => setOpen(toggled(open, g.key))}
                      count={many(g.runs, "run")}
                    >
                      {g.latest.label}
                    </GroupToggle>
                    <span className="row-detail">
                      <span className="ex-mono">{g.latest.kind}</span>
                      {all && g.latest.workspace
                        ? " · " + areaTitle(areaById(g.latest.workspace))
                        : ""}
                    </span>
                  </th>
                  <td className="ex-state">
                    <Status tone={toneOf(g.latest)}>
                      {stateWords(g.latest)}
                    </Status>
                    {g.current && g.latest.state !== "failed" && (
                      <span className="ex-why">
                        The last finished run failed
                      </span>
                    )}
                  </td>
                  <td className="ex-when">
                    <Ago at={g.lastAt} />
                  </td>
                  <td className="ex-when">
                    <Ago at={g.firstAt} />
                  </td>
                  <td className="num">
                    {g.failed.toLocaleString()} of {g.runs.toLocaleString()}
                    {g.failed > 0 && (
                      <span className="ex-why">
                        {g.unresolved
                          ? `${g.unresolved.toLocaleString()} unresolved`
                          : "All resolved"}
                      </span>
                    )}
                  </td>
                </tr>
                {isOpen && (
                  <GroupRuns
                    group={g}
                    from={page.from}
                    filters={filters}
                    version={version}
                    run={run}
                    onOpen={onOpen}
                  />
                )}
              </tbody>
            );
          })}
        </table>
      </div>
      <Pager
        offset={page.offset}
        limit={page.limit}
        total={page.total}
        label="Jobs"
        onChange={onOffset}
      />
    </>
  );
}

// GroupRuns are a job's runs, newest first; each opens as in the plain list.
function GroupRuns({
  group,
  from,
  filters,
  version,
  run,
  onOpen,
}: {
  group: JobGroup;
  from: string;
  filters: Filters;
  version: unknown;
  run: string;
  onOpen: (id: string) => void;
}) {
  const [older, setOlder] = useState<Runs | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const read = useRead<Runs>(
    `${format(filters)}@${filters.workspace}@${group.key}`,
    (signal) => get(groupQuery(filters, group.key, from), signal),
    { version },
  );
  const first = read.data?.items ?? [];
  const seen = new Set(first.map((j) => j.id));
  const runs = [
    ...first,
    ...(older?.items.filter((j) => !seen.has(j.id)) ?? []),
  ];
  const next = older ? older.nextCursor : (read.data?.nextCursor ?? 0);
  async function loadOlder() {
    setBusy(true);
    try {
      const page = await get<Runs>(groupQuery(filters, group.key, from, next));
      setOlder({
        items: [...(older?.items ?? []), ...page.items],
        nextCursor: page.nextCursor,
      });
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      {(!read.data || !!read.error) && (
        <tr className="group-row">
          <td colSpan={5}>
            {read.error ? <ReadStatus read={read} /> : "Loading…"}
          </td>
        </tr>
      )}
      {runs.map((j) => (
        <tr
          key={j.id}
          data-run={j.id}
          className={"group-row" + (j.id === run ? " open" : "")}
          aria-current={j.id === run ? "true" : undefined}
        >
          <th scope="row">
            <button
              type="button"
              className="row-link"
              onClick={() => onOpen(j.id)}
            >
              Run #{j.sequence}
            </button>
            <span className="row-detail">by {j.actor}</span>
          </th>
          <td className="ex-state">
            <Status tone={toneOf(j)}>{stateWords(j)}</Status>
          </td>
          <td className="ex-when">
            <Ago at={j.createdAt} />
          </td>
          <td className="ex-when" />
          <td className="num">{spell(seconds(j, Date.now()))}</td>
        </tr>
      ))}
      {next > 0 && (
        <tr className="group-row">
          <td colSpan={5}>
            <ErrorBox error={error} />
            <button
              type="button"
              disabled={busy}
              onClick={() => void loadOlder()}
            >
              Load Older Runs
            </button>
          </td>
        </tr>
      )}
    </>
  );
}
