// A tenant's logs and metrics (docs/TENANTS.md "Logs and Metrics You
// Keep"): how long they are kept, what they take today, deleting them, and
// the download buttons on the Logs and Metrics pages.
import { useEffect, useState, type FormEvent } from "react";
import { Download, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import {
  ErrorBox,
  Field,
  Modal,
  StateIcon,
  TableWrap,
} from "../../components/ui";
import { Facts } from "../../components/workspace";
import { amount } from "./quotas";
import { PanelTitle } from "./title";
import type { TelemetryDays, TenantTelemetry } from "./types";
import type { TenantServer } from "./workloads";

/** ExportLink downloads what the page shows, as JSON lines. */
export function ExportLink({
  signal,
  from,
  server,
  container = "",
}: {
  signal: "logs" | "metrics";
  from: string;
  server: string;
  container?: string;
}) {
  const q = new URLSearchParams({ signal, from });
  if (server) q.set("server", server);
  if (container) q.set("container", container);
  return (
    <a className="button" href={"/api/tenant/telemetry/export?" + q} download>
      <Download size={16} aria-hidden="true" /> Download
    </a>
  );
}

const keptText = (d: TelemetryDays) =>
  amount("days", d.kept) +
  (d.own === null
    ? ", the longest allowed"
    : d.own > d.most
      ? `. You chose ${d.own}, which is more than allowed`
      : ` of ${d.most} allowed`);

/** TelemetryPanel is on the tenant's Usage page. */
export function TelemetryPanel({
  manage,
  slug,
}: {
  manage: boolean;
  slug: string;
}) {
  const [data, setData] = useState<TenantTelemetry | null>(null),
    [error, setError] = useState(""),
    [note, setNote] = useState(""),
    [open, setOpen] = useState<"" | "keep" | "delete">("");
  const load = () =>
    api<TenantTelemetry>("/tenant/telemetry")
      .then(setData)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  return (
    <section className="panel tenancy-panel" aria-labelledby="telemetry-title">
      <PanelTitle id="telemetry-title">Logs and Metrics</PanelTitle>
      <ErrorBox error={error} />
      {note && (
        <div className="notice" role="status">
          {note}
        </div>
      )}
      {!data ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : !data.available ? (
        <p className="muted">
          Your provider keeps no logs or metrics here that can be limited or
          deleted for one tenant.
        </p>
      ) : (
        <>
          <Facts
            items={[
              ["Logs kept for", keptText(data.logs)],
              ["Metrics kept for", keptText(data.metrics)],
              [
                "Logs today",
                amount("bytes", data.logBytes) +
                  (data.logLimit !== null
                    ? " of " + amount("bytes", data.logLimit)
                    : "") +
                  (data.logDropped > 0
                    ? `. ${amount("bytes", data.logDropped)} over the limit was not kept`
                    : ""),
              ],
              [
                "Metric series",
                data.series.toLocaleString() +
                  (data.seriesLimit !== null
                    ? " of " + data.seriesLimit.toLocaleString()
                    : "") +
                  (data.seriesRefused > 0
                    ? `. ${data.seriesRefused.toLocaleString()} new series over the limit were not kept today`
                    : ""),
              ],
            ]}
          />
          {data.top.length > 0 && (
            <TableWrap label="Metrics with the most series">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Metric</th>
                    <th scope="col">Series</th>
                  </tr>
                </thead>
                <tbody>
                  {data.top.map((t) => (
                    <tr key={t.metric}>
                      <th scope="row" className="mono">
                        {t.metric}
                      </th>
                      <td>{t.series.toLocaleString()}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {manage && (
            <div className="form-actions">
              <button type="button" onClick={() => setOpen("keep")}>
                Change How Long
              </button>
              <button
                type="button"
                className="danger"
                onClick={() => setOpen("delete")}
              >
                <Trash2 size={16} aria-hidden="true" /> Delete Logs or Metrics
              </button>
            </div>
          )}
        </>
      )}
      {open === "keep" && data && (
        <KeepDialog
          data={data}
          onClose={() => setOpen("")}
          onDone={(d) => {
            setData(d);
            setOpen("");
            setNote("Saved. Older data is deleted within an hour.");
          }}
        />
      )}
      {open === "delete" && (
        <DeleteDialog
          slug={slug}
          onClose={() => setOpen("")}
          onDone={(text) => {
            setOpen("");
            setNote(text);
            void load();
          }}
        />
      )}
    </section>
  );
}

function KeepDialog({
  data,
  onClose,
  onDone,
}: {
  data: TenantTelemetry;
  onClose: () => void;
  onDone: (d: TenantTelemetry) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const days = (k: string) => {
      const v = String(f.get(k) ?? "").trim();
      return v === "" ? null : Number(v);
    };
    setBusy(true);
    try {
      onDone(
        await api<TenantTelemetry>("/tenant/telemetry", "PUT", {
          logDays: days("logs"),
          metricDays: days("metrics"),
          version: data.version,
        }),
      );
    } catch (err) {
      errs.fail(err);
      setBusy(false);
    }
  }
  return (
    <Modal title="Change How Long" onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          Empty keeps them for as long as allowed. Fewer days delete what is
          older for good, within an hour.
        </p>
        <ErrorBox error={errs.error} stay />
        <Field label={`Days to keep logs (at most ${data.logs.most})`}>
          <input
            name="logs"
            type="number"
            min={1}
            max={data.logs.most}
            defaultValue={data.logs.own ?? ""}
          />
        </Field>
        <Field label={`Days to keep metrics (at most ${data.metrics.most})`}>
          <input
            name="metrics"
            type="number"
            min={1}
            max={data.metrics.most}
            defaultValue={data.metrics.own ?? ""}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

function DeleteDialog({
  slug,
  onClose,
  onDone,
}: {
  slug: string;
  onClose: () => void;
  onDone: (text: string) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [typed, setTyped] = useState(""),
    [what, setWhat] = useState("logs"),
    [servers, setServers] = useState<TenantServer[]>([]);
  useEffect(() => {
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch(() => undefined);
  }, []);
  const logs = what !== "metrics",
    metrics = what !== "logs";
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const r = await api<{ lines: number }>(
        "/tenant/telemetry/delete",
        "POST",
        {
          logs,
          metrics,
          server: f.get("server"),
          container: String(f.get("container") ?? "").trim(),
          olderThanDays: Number(f.get("older") || 0),
          confirm: typed,
        },
      );
      onDone(
        (logs
          ? `${r.lines.toLocaleString()} ${r.lines === 1 ? "line" : "lines"} of logs deleted. `
          : "") + (metrics ? "Metrics deleted." : ""),
      );
    } catch (err) {
      errs.fail(err, { confirm: ["to confirm"] });
      setBusy(false);
    }
  }
  return (
    <Modal title="Delete Logs or Metrics" onClose={onClose}>
      <form onSubmit={submit}>
        <div className="tenancy-banner state-surface state-bad">
          <StateIcon state="bad" />
          <span>
            Deleted for good, for everyone in your tenant. Your containers go
            on, and what they write from now on is kept.
          </span>
        </div>
        <ErrorBox error={errs.error} stay />
        <Field label="What to delete">
          <select value={what} onChange={(e) => setWhat(e.target.value)}>
            <option value="logs">Logs</option>
            <option value="metrics">Metrics</option>
            <option value="both">Logs and Metrics</option>
          </select>
        </Field>
        <Field label="Server">
          <select name="server" defaultValue="">
            <option value="">All Servers</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Container (empty for all)">
          <input name="container" maxLength={255} placeholder="web" />
        </Field>
        <Field label="Older than, in days (empty for everything)">
          <input name="older" type="number" min={1} max={3650} />
        </Field>
        <Field label={`Type ${slug} to confirm`} {...errs.field("confirm")}>
          <input
            name="confirm"
            required
            autoComplete="off"
            className="mono"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={busy || typed !== slug}>
            Delete
          </button>
        </div>
      </form>
    </Modal>
  );
}
