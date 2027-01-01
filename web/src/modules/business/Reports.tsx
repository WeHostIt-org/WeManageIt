// Business's Reports (#Business%20reports): how sales, customers, support
// and the team are doing, on one page (docs/BUSINESS.md).
import { useState } from "react";
import { Download, Send } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  browserZone,
  formatDateTime,
  timeZones,
  zoneLabel,
} from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, SectionTitle } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { useLists } from "./Lists";
import ReportChart from "./ReportChart";
import {
  EditDialog,
  NoRight,
  Text,
  maxAge,
  saveFile,
  useAddress,
  useMe,
} from "./parts";
import {
  daysOf,
  measured,
  metricText,
  reportTitles,
  spans,
  type Report,
  type ReportMail,
  type Reports,
  type Span,
} from "./reporting";
import "./business.css";

export default function BusinessReports() {
  const at = useAddress("reports"),
    me = useMe(),
    customers = !!me.data?.customers,
    lists = useLists(customers),
    [sending, setSending] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const span = at.get("time") as Span,
    owner = at.get("owner"),
    list = at.get("list"),
    days =
      span === "days"
        ? { since: at.get("since"), until: at.get("until") }
        : daysOf(span, new Date()),
    waiting = span === "days" && !(days.since && days.until);
  const query = new URLSearchParams(
      Object.entries({ ...days, owner, list }).filter(([, v]) => v) as [
        string,
        string,
      ][],
    ).toString(),
    no = !!me.data && !me.data.customers && !me.data.people;
  const read = useList<Reports>(
    !me.data || no || waiting
      ? null
      : "/business/reports" + (query && "?" + query),
    { maxAge, keep: "business-reports", isEmpty: (d) => !d.reports.length },
  );
  const download = async () => {
    setError("");
    try {
      await saveFile("/business/reports.csv" + (query && "?" + query));
    } catch (e) {
      setError(message(e));
    }
  };
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Reports"
        description="How sales, customers, support and the team are doing."
        action={
          !no && (
            <div className="bz-actions">
              <button type="button" onClick={() => setSending(true)}>
                <Send size={16} aria-hidden="true" />
                Send on a Schedule
              </button>
              <button
                type="button"
                disabled={waiting}
                onClick={() => void download()}
              >
                <Download size={16} aria-hidden="true" />
                Export CSV
              </button>
            </div>
          )
        }
      />
      {no ? (
        <NoRight what="Reports" right="Read customers" />
      ) : (
        <>
          {notice && (
            <div className="success" role="status">
              {notice}
            </div>
          )}
          <ErrorBox error={error} />
          <div className="bz-bar">
            <select
              aria-label="Period"
              value={span}
              onChange={(e) =>
                at.set({ time: e.target.value, since: "", until: "" })
              }
            >
              {spans.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </select>
            {span === "days" &&
              (["since", "until"] as const).map((k) => (
                <input
                  key={k}
                  type="date"
                  aria-label={k === "since" ? "First day" : "Last day"}
                  value={at.get(k)}
                  onChange={(e) => at.set({ [k]: e.target.value })}
                />
              ))}
            {customers && (
              <>
                <div className="bz-owner">
                  <Choice
                    aria-label="Looked after by"
                    value={owner}
                    options={[
                      { value: "", label: "Looked After by Anyone" },
                      ...(me.data?.owners ?? []).map((o) => ({
                        value: o.id,
                        label: o.name,
                      })),
                    ]}
                    onChange={(v) => at.set({ owner: v })}
                  />
                </div>
                {!!lists.data?.lists.length && (
                  <select
                    aria-label="Companies"
                    value={list}
                    onChange={(e) => at.set({ list: e.target.value })}
                  >
                    <option value="">All Companies</option>
                    {lists.data.lists.map((l) => (
                      <option key={l.id} value={l.id}>
                        {l.name}
                      </option>
                    ))}
                  </select>
                )}
              </>
            )}
          </div>
          {waiting ? (
            <p className="muted">Choose the first and the last day.</p>
          ) : (
            <ListState
              read={read}
              loading="Adding up the reports…"
              empty={
                <Empty title="No Reports">There is nothing to show.</Empty>
              }
            >
              <div className="bz-two even">
                {read.data?.reports.map((r) => (
                  <One key={r.report} report={r} all={read.data!} />
                ))}
              </div>
              <p className="muted small">
                People shows only to those who may read the directory. A person
                or a saved list narrows the other reports.
              </p>
            </ListState>
          )}
        </>
      )}
      {sending && (
        <Schedule
          manage={me.data?.customers === "manage"}
          onDone={setNotice}
          onClose={() => setSending(false)}
        />
      )}
    </>
  );
}

function One({ report: r, all }: { report: Report; all: Reports }) {
  const [table, setTable] = useState(false),
    name = reportTitles[r.report];
  return (
    <Panel
      title={name}
      detail={measured(r.report, all.step)}
      action={
        <button
          type="button"
          aria-label={`${name}: ${table ? "show the chart" : "show the table"}`}
          onClick={() => setTable(!table)}
        >
          {table ? "Show Chart" : "Show Table"}
        </button>
      }
    >
      <ReportChart report={r} all={all} table={table} />
      <dl className="bz-sums bz-metrics">
        {r.metrics.map((m) => {
          const [what, says] = metricText(m, all.currency);
          return (
            <div key={m.metric}>
              <dt>{what}</dt>
              <dd>{says}</dd>
            </div>
          );
        })}
      </dl>
    </Panel>
  );
}

function Schedule({
  manage,
  onDone,
  onClose,
}: {
  manage: boolean;
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const read = useList<ReportMail>("/business/reports/mail", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    now = read.data;
  if (!now)
    return read.error ? (
      <EditDialog
        title="Send on a Schedule"
        start={{}}
        saveLabel="Close"
        save={async () => {}}
        onClose={onClose}
      >
        {() => <ErrorBox error={message(read.error)} />}
      </EditDialog>
    ) : null;
  const zone = now.active ? now.zone : browserZone();
  return (
    <EditDialog
      title="Send on a Schedule"
      start={{ ...now, zone, active: true }}
      save={async (v) => {
        const next = await api<ReportMail>("/business/reports/mail", "PUT", {
          active: true,
          every: v.every,
          at: v.at,
          zone: v.zone,
          everyone: v.everyone,
        });
        onDone(
          `The reports come by email next on ${formatDateTime(next.nextAt)}.`,
        );
      }}
      remove={
        now.active
          ? {
              label: "Stop Sending",
              body: "You stop getting these emails. The reports stay here.",
              run: async () => {
                await api("/business/reports/mail", "PUT", {
                  ...now,
                  active: false,
                });
                onDone("The reports no longer come by email.");
              },
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {!now.canMail && (
            <p className="notice" role="status">
              WeManageIt cannot send email yet. An administrator sets that up in
              Settings.
            </p>
          )}
          <div className="form-grid">
            <Field label="When">
              <select
                value={v.every}
                onChange={(e) =>
                  set({ every: e.target.value as ReportMail["every"] })
                }
              >
                <option value="month">First Day of the Month</option>
                <option value="week">Every Monday</option>
              </select>
            </Field>
            <Text
              label="At"
              type="time"
              required
              value={v.at}
              onChange={(at) => set({ at })}
            />
          </div>
          <Field label="Time Zone">
            <Choice
              value={v.zone}
              options={[...new Set([v.zone, ...timeZones()])].map((z) => ({
                value: z,
                label: zoneLabel(z),
              }))}
              onChange={(z) => set({ zone: z })}
            />
          </Field>
          {manage && (
            <Field label="To">
              <select
                value={String(v.everyone)}
                onChange={(e) => set({ everyone: e.target.value === "true" })}
              >
                <option value="false">You</option>
                <option value="true">Everyone Who Manages Customers</option>
              </select>
            </Field>
          )}
          <p className="muted small">
            The email has the main numbers, and a CSV file with every one.
            Someone who loses the right to a report stops getting it.
          </p>
        </>
      )}
    </EditDialog>
  );
}
