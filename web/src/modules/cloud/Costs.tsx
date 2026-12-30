// Cloud costs (docs/CLOUD.md, "Costs"): what each part of the accounts
// costs, day by day and by the month's end, against its limit and what it
// earns, and the providers' invoices beside the estimate.
import { useEffect, useState, type FormEvent } from "react";
import { Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDate } from "../../lib/datetime";
import {
  BreakableName,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import BarChart from "../../components/BarChart";
import { confirmAction } from "../../components/ConfirmDialog";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import {
  difference,
  limitTone,
  monthDays,
  monthName,
  months,
  spendGroupLabels,
  spendGroups,
  spendLabel,
  type Invoice,
  type InvoicePreview,
  type Spend,
  type SpendGroup,
  type SpendRow,
} from "./account";
import { firstPage, type Connection, type ProviderKind } from "./model";
import { usePhone } from "./phone";

/** Share shows how much of a limit is taken, in words and as a bar. */
export function Share({ percent, of }: { percent: number; of: string }) {
  return (
    <span className="cl-share">
      <span className="meter-track" aria-hidden="true">
        <i
          className={limitTone(percent)}
          style={{ width: Math.min(100, percent) + "%" }}
        />
      </span>
      {percent}% of {of}
    </span>
  );
}

export function CostsTab({
  conns,
  kinds,
  admin,
  paused,
  onOpen,
}: {
  conns: Connection[];
  kinds: ProviderKind[];
  admin: boolean;
  paused: boolean;
  /** onOpen opens what a row of a pool or a server is about. */
  onOpen: (by: SpendGroup, id: string) => void;
}) {
  const [month, setMonth] = useState(() =>
      new Date().toISOString().slice(0, 7),
    ),
    [by, setBy] = useState<SpendGroup>("provider"),
    [tag, setTag] = useState(""),
    [spend, setSpend] = useState<Spend | null>(null),
    [all, setAll] = useState(false),
    [error, setError] = useState("");
  const phone = usePhone();
  async function load() {
    // A tag is chosen first; until then its rows stay as they were.
    if (by === "tag" && !tag) return;
    try {
      const q = new URLSearchParams({ month, by });
      if (by === "tag") q.set("tag", tag);
      setSpend(await api<Spend>("/cloud/spend?" + q));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [month, by, tag]);
  useLive(["api:/cloud"], load, { enabled: !paused });
  function group(next: SpendGroup) {
    if (next === "tag" && !tag) setTag(spend?.tags[0] ?? "");
    setAll(false);
    setBy(next);
  }
  if (!spend) return <ErrorBox error={error} />;
  const now = new Date();
  const running = spend.month === now.toISOString().slice(0, 7);
  const today = now.toISOString().slice(0, 10);
  const rows = firstPage(spend.rows, phone, all);
  const earns = spend.rows.some((r) => r.revenue);
  // What a limit is of depends on the group; only these two have one.
  const limited = spend.by === "provider" || spend.by === "pool";
  return (
    <>
      <ErrorBox error={error} />
      {spend.totals.length === 0 ? (
        <Empty title="Nothing Counted Yet">
          {spend.since && spend.month < spend.since.slice(0, 7)
            ? `WeManageIt counts what the accounts cost since ${formatDate(spend.since + "T12:00:00Z")}.`
            : "WeManageIt adds up what each server, volume, snapshot and address costs, a few minutes after a connection is first read."}
        </Empty>
      ) : (
        spend.totals.map((t) => (
          <Totals
            key={t.currency}
            total={t}
            running={running}
            limit={conns
              .filter((c) => c.currency === t.currency)
              .reduce((n, c) => n + Number(c.maxMonthly), 0)}
          />
        ))
      )}
      <Panel
        title="Spend by Day"
        detail={
          "Estimated from the providers' prices, before tax. Days are UTC." +
          (running ? " Striped days are a forecast." : "")
        }
        action={
          <select
            aria-label="Month"
            value={month}
            onChange={(e) => setMonth(e.target.value)}
          >
            {months(spend.since, now).map((m) => (
              <option key={m} value={m}>
                {monthName(m)}
              </option>
            ))}
          </select>
        }
      >
        {spend.totals.length === 0 && (
          <p className="chart-empty">Nothing to chart yet.</p>
        )}
        {spend.totals.map((t) => {
          const days = monthDays(spend, t.currency, today);
          return (
            <BarChart
              key={t.currency}
              over
              label={`Spend for each day of ${monthName(spend.month)} in ${t.currency}`}
              unit={t.currency}
              categories={days.map((d) =>
                formatDate(d.day + "T12:00:00Z", {
                  month: "short",
                  day: "numeric",
                }),
              )}
              series={[
                {
                  label: "Spent",
                  values: days.map((d) =>
                    d.day > today ? null : Number(d.spent.toFixed(2)),
                  ),
                },
                ...(running
                  ? [
                      {
                        label: "Forecast",
                        values: days.map((d) =>
                          d.day > today ? Number(d.forecast.toFixed(2)) : null,
                        ),
                      },
                    ]
                  : []),
              ]}
            />
          );
        })}
      </Panel>
      <Panel
        title="Spend By"
        detail="What each part costs in the month."
        flush
        action={
          <>
            <select
              aria-label="Group By"
              value={by}
              onChange={(e) => group(e.target.value as SpendGroup)}
            >
              {spendGroups.map((g) => (
                <option
                  key={g}
                  value={g}
                  disabled={g === "tag" && !spend.tags.length}
                >
                  {spendGroupLabels[g]}
                </option>
              ))}
            </select>
            {by === "tag" && (
              <select
                aria-label="Tag"
                value={tag}
                onChange={(e) => setTag(e.target.value)}
              >
                {spend.tags.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </select>
            )}
            <AIHelperButton helper="cloud_spend" node="infrastructure/cloud" />
          </>
        }
      >
        <TableWrap label="Spend by group">
          <table>
            <thead>
              <tr>
                <th>{spendGroupLabels[spend.by]}</th>
                <th>Servers</th>
                <th>Spent</th>
                <th>Month End</th>
                {limited && <th>Limit</th>}
                {earns && <th>Earned</th>}
                {earns && <th>Margin</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key + r.currency}>
                  <td>
                    {r.key && (spend.by === "pool" || spend.by === "server") ? (
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpen(spend.by, r.key)}
                      >
                        <BreakableName name={spendLabel(spend.by, r)} />
                      </button>
                    ) : (
                      <BreakableName name={spendLabel(spend.by, r)} />
                    )}
                  </td>
                  <td>{r.servers}</td>
                  <td>
                    {r.spent} {r.currency}
                  </td>
                  <td>
                    {r.forecast} {r.currency}
                  </td>
                  {limited && (
                    <td>
                      {r.budget ? (
                        <Share percent={r.percent ?? 0} of={r.budget} />
                      ) : (
                        <span className="muted">No limit</span>
                      )}
                    </td>
                  )}
                  {earns && (
                    <td>{r.revenue ? `${r.revenue} ${r.currency}` : "—"}</td>
                  )}
                  {earns && (
                    <td>{r.margin ? `${r.margin} ${r.currency}` : "—"}</td>
                  )}
                </tr>
              ))}
              {rows.length === 0 && (
                <tr>
                  <td colSpan={7} className="muted">
                    Nothing was counted in this month.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
        {rows.length < spend.rows.length && (
          <p className="panel-note">
            <button type="button" onClick={() => setAll(true)}>
              Show All {spend.rows.length}
            </button>
          </p>
        )}
      </Panel>
      {admin && <Invoices conns={conns} kinds={kinds} paused={paused} />}
      <p className="muted">
        {spend.restricted
          ? "You see the costs of the Servers you can read."
          : "Budgets for the whole installation, alerts on them and other providers' costs are under "}
        {!spend.restricted && <a href="#Cost">Cost</a>}
        {!spend.restricted && "."}
      </p>
    </>
  );
}

function Totals({
  total: t,
  running,
  limit,
}: {
  total: SpendRow;
  running: boolean;
  limit: number;
}) {
  const percent =
    limit > 0 ? Math.round((Number(t.forecast) / limit) * 100) : 0;
  const tone = limitTone(percent);
  return (
    <MetricStrip
      label={`Spend in ${t.currency}`}
      items={[
        {
          label: running ? "Spent This Month" : "Spent",
          value: `${t.spent} ${t.currency}`,
          detail: `${t.servers} ${t.servers === 1 ? "server" : "servers"}`,
        },
        ...(running
          ? [
              {
                label: "Month End",
                value: `${t.forecast} ${t.currency}`,
                detail: "If what runs now stays",
              },
            ]
          : []),
        ...(limit > 0
          ? [
              {
                label: "Limit",
                value: `${limit.toFixed(2)} ${t.currency}`,
                detail: `${percent}% by the month end`,
                ...(running && tone
                  ? {
                      level: tone,
                      note:
                        tone === "critical"
                          ? "Over the Limit"
                          : "Near the Limit",
                    }
                  : {}),
              },
            ]
          : []),
        ...(t.revenue
          ? [
              {
                label: "Earned",
                value: `${t.revenue} ${t.currency}`,
                detail: "Reported by a Flow",
              },
              {
                label: "Margin",
                value: `${t.margin} ${t.currency}`,
                detail: "For the servers with earnings",
              },
            ]
          : []),
      ]}
    />
  );
}

function Invoices({
  conns,
  kinds,
  paused,
}: {
  conns: Connection[];
  kinds: ProviderKind[];
  paused: boolean;
}) {
  const [list, setList] = useState<Invoice[] | null>(null),
    [error, setError] = useState(""),
    [importing, setImporting] = useState(false),
    [open, setOpen] = useState<Invoice | null>(null);
  async function load() {
    try {
      setList(await api<Invoice[]>("/cloud/invoices"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useLive(["api:/cloud"], load, { enabled: !paused });
  async function compare(i: Invoice) {
    try {
      setOpen(await api<Invoice>("/cloud/invoices/" + i.id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(i: Invoice) {
    if (
      !(await confirmAction({
        title: `Delete the ${monthName(i.month)} Invoice of “${i.connection}”?`,
        body: "Only WeManageIt's copy is deleted. It can be imported again.",
        confirmLabel: "Delete Invoice",
        danger: true,
      }))
    )
      return;
    try {
      await api("/cloud/invoices/" + i.id, "DELETE");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void load();
  }
  return (
    <Panel
      title="Invoices"
      detail="Import a provider's invoice to see where the estimate was wrong."
      flush
      action={
        conns.length > 0 && (
          <button type="button" onClick={() => setImporting(true)}>
            <Upload size={16} aria-hidden="true" /> Import Invoice
          </button>
        )
      }
    >
      <ErrorBox error={error} />
      {list && !list.length && (
        <p className="panel-note muted">No invoice has been imported yet.</p>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Cloud invoices">
          <table>
            <thead>
              <tr>
                <th>Invoice</th>
                <th>Month</th>
                <th>Billed</th>
                <th>Estimated</th>
                <th>Difference</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((i) => {
                const d = difference(i.total, i.estimate);
                return (
                  <tr key={i.id}>
                    <td>
                      <strong>{i.connection}</strong>
                      <small>
                        {i.lines} lines, {i.matched} matched to servers
                      </small>
                    </td>
                    <td>{monthName(i.month)}</td>
                    <td>
                      {i.total} {i.currency}
                    </td>
                    <td>
                      {i.estimate} {i.currency}
                      {i.partial && <small>Not the whole month</small>}
                    </td>
                    <td>
                      {i.partial ? (
                        <span className="muted">
                          {d.text} {i.currency}
                        </span>
                      ) : (
                        <Status tone={d.tone}>
                          {d.text} {i.currency}
                        </Status>
                      )}
                    </td>
                    <td>
                      <ActionGroup
                        target={`${i.connection}, ${monthName(i.month)}`}
                        main={[
                          {
                            label: "Compare",
                            onSelect: () => void compare(i),
                          },
                        ]}
                        more={[
                          {
                            label: "Delete",
                            danger: true,
                            onSelect: () => void remove(i),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {importing && (
        <ImportDialog
          conns={conns}
          kinds={kinds}
          onClose={() => setImporting(false)}
          onDone={(i) => {
            setImporting(false);
            setOpen(i);
            void load();
          }}
        />
      )}
      {open && <CompareDialog invoice={open} onClose={() => setOpen(null)} />}
    </Panel>
  );
}

function CompareDialog({
  invoice: i,
  onClose,
}: {
  invoice: Invoice;
  onClose: () => void;
}) {
  const d = difference(i.total, i.estimate);
  const missing = i.missing ?? [];
  return (
    <Modal
      title={`${i.connection}, ${monthName(i.month)}`}
      onClose={onClose}
      wide
    >
      <MetricStrip
        label="Invoice"
        items={[
          {
            label: "Billed",
            value: `${i.total} ${i.currency}`,
            detail: i.name,
          },
          { label: "Estimated", value: `${i.estimate} ${i.currency}` },
          { label: "Difference", value: `${d.text} ${i.currency}` },
        ]}
      />
      {i.partial && (
        <p className="notice" role="note">
          WeManageIt began counting this account during the month, so the
          estimate is too low.
        </p>
      )}
      <TableWrap label="Invoice lines">
        <table>
          <thead>
            <tr>
              <th>Line</th>
              <th>Server</th>
              <th>Billed</th>
              <th>Estimated</th>
            </tr>
          </thead>
          <tbody>
            {(i.items ?? []).map((l, n) => (
              <tr key={n}>
                <td>
                  <BreakableName name={l.description || l.product || "—"} />
                  {l.description && l.product && <small>{l.product}</small>}
                </td>
                <td>
                  {l.serverName || <span className="muted">Not matched</span>}
                </td>
                <td>
                  {l.amount} {i.currency}
                </td>
                <td>
                  {l.serverId && Number(l.estimate) > 0
                    ? `${l.estimate} ${i.currency}`
                    : "—"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted">
        A server&apos;s estimate is on its first line, and covers all of them.
      </p>
      {missing.length > 0 && (
        <>
          <h3>Counted, but Not on the Invoice</h3>
          <ul className="plain-list">
            {missing.map((x) => (
              <li key={x.serverId}>
                <BreakableName name={x.serverName} />, estimated {x.estimate}{" "}
                {i.currency}
              </li>
            ))}
          </ul>
        </>
      )}
      <p className="muted">
        {i.source === "api" ? "Read from the provider" : "Imported"} by{" "}
        {i.importedBy} <Ago at={i.importedAt} />
      </p>
      <div className="form-actions">
        <button type="button" className="primary" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

const columnLabels: [string, string][] = [
  ["description", "Description"],
  ["amount", "Amount"],
  ["externalId", "Server ID"],
  ["product", "Product"],
];

function ImportDialog({
  conns,
  kinds,
  onClose,
  onDone,
}: {
  conns: Connection[];
  kinds: ProviderKind[];
  onClose: () => void;
  onDone: (i: Invoice) => void;
}) {
  const last = months("2000-01", new Date())[1];
  const [connection, setConnection] = useState(conns[0].id),
    [month, setMonth] = useState(last),
    [from, setFrom] = useState<"csv" | "api">("csv"),
    [file, setFile] = useState(""),
    [csv, setCsv] = useState(""),
    [preview, setPreview] = useState<InvoicePreview | null>(null),
    [columns, setColumns] = useState<Record<string, string>>({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const provider = conns.find((c) => c.id === connection)?.provider;
  const invoices = !!kinds.find((k) => k.id === provider)?.invoices;
  const source = invoices ? from : "csv";
  async function choose(f: File | undefined) {
    setPreview(null);
    setCsv("");
    setFile(f?.name ?? "");
    if (!f) return;
    if (f.size > 7 << 20) return setError("The file is larger than 7 MB.");
    try {
      const text = await f.text();
      const p = await api<InvoicePreview>("/cloud/invoices", "POST", {
        connection,
        month,
        csv: text,
        preview: true,
      });
      setCsv(text);
      setPreview(p);
      setColumns(p.columns);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      onDone(
        await api<Invoice>("/cloud/invoices", "POST", {
          connection,
          month,
          name: source === "csv" ? file : "",
          csv: source === "csv" ? csv : "",
          columns: source === "csv" ? columns : {},
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Import Invoice" onClose={onClose} wide>
      <form onSubmit={send}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Connection">
            <select
              value={connection}
              onChange={(e) => setConnection(e.target.value)}
            >
              {conns.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Month">
            <select value={month} onChange={(e) => setMonth(e.target.value)}>
              {months("2000-01", new Date()).map((m) => (
                <option key={m} value={m}>
                  {monthName(m)}
                </option>
              ))}
            </select>
          </Field>
          {invoices && (
            <Field label="Read It From">
              <select
                value={from}
                onChange={(e) => setFrom(e.target.value as "csv" | "api")}
              >
                <option value="csv">A CSV File</option>
                <option value="api">The Provider</option>
              </select>
            </Field>
          )}
          {source === "csv" && (
            <Field label="CSV File">
              <input
                type="file"
                accept=".csv,.txt,text/csv"
                onChange={(e) => void choose(e.target.files?.[0])}
              />
            </Field>
          )}
        </div>
        {source === "csv" && preview && (
          <>
            <h3>Which Column Is Which</h3>
            <p>
              {preview.lines} lines. The columns are guessed from the first one;
              change what is wrong.
            </p>
            <div className="form-grid">
              {columnLabels.map(([key, label]) => (
                <Field key={key} label={label}>
                  <select
                    value={columns[key] ?? ""}
                    onChange={(e) =>
                      setColumns({ ...columns, [key]: e.target.value })
                    }
                  >
                    <option value="">None</option>
                    {preview.header.map((h, n) => (
                      <option key={h + n} value={h}>
                        {h}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
            </div>
            <TableWrap label="First lines of the file">
              <table>
                <thead>
                  <tr>
                    {preview.header.map((h, n) => (
                      <th key={h + n}>{h}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {preview.sample.map((r, n) => (
                    <tr key={n}>
                      {preview.header.map((_, k) => (
                        <td key={k}>{r[k] ?? ""}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </>
        )}
        <p>It replaces an invoice imported before for the same month.</p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || (source === "csv" && (!csv || !columns.amount))}
          >
            Import Invoice
          </button>
        </div>
      </form>
    </Modal>
  );
}
