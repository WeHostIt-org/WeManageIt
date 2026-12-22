import { LoadingPlaceholder } from "../../../components/Skeleton";
// Logs browser (#observe/logs): services and labels found in the logs,
// volume by level over time, the labels with most values, and the latest
// lines of a chosen service, each one step from Explore.
import { useEffect, useMemo, useState } from "react";
import { Telescope } from "lucide-react";
import { message, type User } from "../../../lib/api";
import { ErrorBox } from "../../../components/ui";
import { Panel, ResourceHeader } from "../../../components/workspace";
import {
  absolute,
  framesOf,
  loadSources,
  metadata,
  openExplore,
  runQuery,
  type QueryResponse,
  type Range,
} from "./api";
import { TimePicker, useLoad, Viz } from "./common";
import { HelpTip } from "../../../components/HelpTip";
import { AIHelpButton } from "../../ai/assistant/AIHelp";

const quote = (s: string) =>
  '"' + s.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
const preferred = [
  "service",
  "service_name",
  "app",
  "container",
  "job",
  "unit",
  "host",
];

export default function LogsBrowser(_props: { user: User }) {
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources", "api:/observe/storage"],
  });
  const logSources = (sources.data ?? []).filter(
    (s) => s.queryLanguage === "logql",
  );
  const [uid, setUid] = useState("wmi-logs");
  const [range, setRange] = useState<Range>({ from: "now-6h", to: "now" });
  const [labels, setLabels] = useState<string[] | null>(null);
  const [counts, setCounts] = useState<Record<string, string[]>>({});
  const [group, setGroup] = useState("");
  const [pick, setPick] = useState("");
  const [volume, setVolume] = useState<QueryResponse | null>(null);
  const [lines, setLines] = useState<QueryResponse | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (logSources.length && !logSources.some((s) => s.uid === uid))
      setUid(logSources[0].uid);
  }, [sources.data]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    setLabels(null);
    metadata(uid, "labels")
      .then(async (ls) => {
        setLabels(ls);
        const vals = await Promise.all(
          ls.map((l) =>
            metadata(uid, "values", { label: l })
              .then((v) => [l, v] as const)
              .catch(() => [l, [] as string[]] as const),
          ),
        );
        const c = Object.fromEntries(vals);
        setCounts(c);
        setGroup(
          (g) =>
            g ||
            preferred.find((p) => ls.includes(p)) ||
            ls.find((l) => (c[l]?.length ?? 0) > 1) ||
            ls[0] ||
            "",
        );
      })
      .catch((e) => setError(message(e)));
  }, [uid]);
  const selector = group
    ? pick
      ? `{${group}=${quote(pick)}}`
      : `{${group}=~".+"}`
    : "";
  useEffect(() => {
    if (!selector) return;
    const { from, to } = absolute(range);
    const step = Math.max(10, Math.round((to - from) / 1000 / 80));
    setVolume(null);
    runQuery({
      from: range.from,
      to: range.to,
      queries: [
        {
          refId: "A",
          datasource: { uid },
          expr: `sum by (level) (count_over_time(${selector} [${step}s]))`,
          legendFormat: "{{level}}",
        },
      ],
    })
      .then(setVolume)
      .catch((e) => setError(message(e)));
    setLines(null);
    if (pick)
      runQuery({
        from: range.from,
        to: range.to,
        queries: [
          { refId: "A", datasource: { uid }, expr: selector, maxLines: 200 },
        ],
      })
        .then(setLines)
        .catch((e) => setError(message(e)));
  }, [selector, range.from, range.to, uid]); // eslint-disable-line react-hooks/exhaustive-deps
  const top = useMemo(
    () =>
      Object.entries(counts)
        .sort((a, b) => b[1].length - a[1].length)
        .slice(0, 12),
    [counts],
  );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Logs Browser" }]}
        title="Logs Browser"
        actions={
          <>
            <TimePicker value={range} onChange={setRange} />
            {pick && (
              <AIHelpButton
                kind="logs"
                node="observe/logs-browser"
                title={pick}
                label="Explain With AI"
                logs={{
                  kind: "observe",
                  server: "",
                  datasource: uid,
                  query: selector,
                }}
              />
            )}
            <button
              type="button"
              onClick={() =>
                openExplore({
                  ds: uid,
                  queries: [
                    {
                      refId: "A",
                      datasource: { uid },
                      expr: selector || '{level=~".+"}',
                    },
                  ],
                  range,
                })
              }
            >
              <Telescope size={16} aria-hidden="true" /> Open in Explore
            </button>
          </>
        }
      />
      <ErrorBox error={error || sources.error} />
      <div className="ox-two">
        <Panel
          title="Services"
          action={
            <div className="ox-inline">
              {logSources.length > 1 && (
                <select
                  aria-label="Data source"
                  value={uid}
                  onChange={(e) => setUid(e.target.value)}
                >
                  {logSources.map((s) => (
                    <option key={s.uid} value={s.uid}>
                      {s.name}
                    </option>
                  ))}
                </select>
              )}
              <select
                aria-label="Group by label"
                value={group}
                onChange={(e) => {
                  setGroup(e.target.value);
                  setPick("");
                }}
              >
                {(labels ?? []).map((l) => (
                  <option key={l} value={l}>
                    By {l}
                  </option>
                ))}
              </select>
            </div>
          }
        >
          {!labels && <LoadingPlaceholder label="Reading labels…" />}
          {labels && labels.length === 0 && (
            <p className="muted">
              No logs in the store yet.{" "}
              <HelpTip as="span" doc="observe">
                Agents send warnings and errors by default; see Ingestion.
              </HelpTip>
            </p>
          )}
          <ul className="ox-namelist">
            {(counts[group] ?? []).map((v) => (
              <li key={v}>
                <button
                  type="button"
                  aria-current={pick === v ? "true" : undefined}
                  onClick={() => setPick(pick === v ? "" : v)}
                >
                  {v}
                </button>
              </li>
            ))}
          </ul>
        </Panel>
        <div className="ox-stack">
          <Panel
            title={
              pick ? `Levels Over Time: ${group} ${pick}` : "Levels Over Time"
            }
            meta="Lines per interval, by level"
          >
            <Viz
              type="timeseries"
              title="Log Volume by Level"
              frames={framesOf(volume)}
              range={range}
              height={200}
              loading={!volume && !!selector}
              onRange={setRange}
              fieldConfig={{
                defaults: {
                  custom: {
                    drawStyle: "bars",
                    stacking: { mode: "normal" },
                    fillOpacity: 80,
                  },
                },
                overrides: [],
              }}
            />
          </Panel>
          {pick && (
            <Panel
              title={`Latest Lines: ${pick}`}
              action={
                <button
                  type="button"
                  onClick={() =>
                    openExplore({
                      ds: uid,
                      queries: [
                        { refId: "A", datasource: { uid }, expr: selector },
                      ],
                      range,
                    })
                  }
                >
                  <Telescope size={16} aria-hidden="true" /> Open in Explore
                </button>
              }
            >
              <Viz
                type="logs"
                title={`Lines of ${pick}`}
                frames={framesOf(lines)}
                range={range}
                height={360}
                fill
                loading={!lines}
                options={{ showTime: true, wrapLogMessage: true }}
              />
            </Panel>
          )}
          <Panel title="Top Labels" meta="By number of values" flush>
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Top labels"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Label</th>
                    <th scope="col" className="num">
                      Values
                    </th>
                    <th scope="col">Examples</th>
                  </tr>
                </thead>
                <tbody>
                  {top.map(([l, v]) => (
                    <tr key={l}>
                      <th scope="row">
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => {
                            setGroup(l);
                            setPick("");
                          }}
                        >
                          {l}
                        </button>
                      </th>
                      <td className="num">{v.length}</td>
                      <td>
                        {v.slice(0, 5).join(", ")}
                        {v.length > 5 ? ", …" : ""}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        </div>
      </div>
    </div>
  );
}
