import { useEffect, useMemo, useState, type FormEvent } from "react";
import { FileImage, FileText, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  fromCron,
  toCron,
  weekdays,
  type Builder,
  type Frequency,
} from "../../lib/cron";
import { formatDateTime, shownZone } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Status } from "../../components/workspace";
import type { App } from "./types";

export type Report = {
  id: string;
  name: string;
  format: "png" | "pdf";
  width: number;
  query: string;
  schedule: string;
  timezone: string;
  recipients: string[];
  enabled: boolean;
  runAs: string;
  nextRun: string | null;
  lastRun: string | null;
  lastError: string;
  version: number;
};
type Recipient = { id: string; name: string; kind: string };

// inWords says when a report goes out.
export function inWords(expression: string) {
  const b = fromCron(expression);
  switch (b.frequency) {
    case "minutes":
      return `Every ${b.every} minutes`;
    case "hourly":
      return `Every hour at :${String(b.minute).padStart(2, "0")}`;
    case "daily":
      return `Every day at ${b.time}`;
    case "weekly":
      return `${b.days.map((d) => weekdays[d % 7]).join(", ")} at ${b.time}`;
    case "monthly":
      return `Day ${b.day} of each month at ${b.time}`;
  }
  return expression;
}

function ReportDialog({
  app,
  report,
  recipients,
  close,
  saved,
}: {
  app: App;
  report?: Report;
  recipients: Recipient[];
  close: () => void;
  saved: () => void;
}) {
  const [draft, setDraft] = useState({
    name: report?.name ?? "",
    format: report?.format ?? "pdf",
    width: report?.width ?? 1280,
    query: report?.query ?? "",
    schedule: report?.schedule ?? "0 7 * * *",
    timezone: report?.timezone ?? (shownZone() || "UTC"),
    recipients: report?.recipients ?? [],
    enabled: report?.enabled ?? true,
  });
  const [builder, setBuilder] = useState<Builder>(fromCron(draft.schedule)),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<typeof draft>) => setDraft((d) => ({ ...d, ...p }));
  const when = (b: Builder) => {
    setBuilder(b);
    if (b.frequency !== "custom") set({ schedule: toCron(b) });
  };
  const zones = useMemo(() => {
    try {
      const all = (
        Intl as unknown as { supportedValuesOf(k: string): string[] }
      ).supportedValuesOf("timeZone");
      return all.includes(draft.timezone) ? all : [draft.timezone, ...all];
    } catch {
      return [draft.timezone];
    }
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        `/apps/${app.id}/reports` + (report ? "/" + report.id : ""),
        report ? "PUT" : "POST",
        { ...draft, version: report?.version ?? 0 },
      );
      saved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={report ? "Edit Report" : "New Report"} onClose={close}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              maxLength={120}
              value={draft.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Format">
            <select
              value={draft.format}
              onChange={(e) =>
                set({ format: e.target.value as Report["format"] })
              }
            >
              <option value="pdf">PDF</option>
              <option value="png">Picture (PNG)</option>
            </select>
          </Field>
          <Field label="Schedule">
            <select
              value={builder.frequency}
              onChange={(e) =>
                when({ ...builder, frequency: e.target.value as Frequency })
              }
            >
              <option value="hourly">Every Hour</option>
              <option value="daily">Every Day</option>
              <option value="weekly">Every Week</option>
              <option value="monthly">Every Month</option>
              <option value="custom">Cron Expression</option>
              {builder.frequency === "minutes" && (
                <option value="minutes">Every {builder.every} Minutes</option>
              )}
            </select>
          </Field>
          {["daily", "weekly", "monthly"].includes(builder.frequency) && (
            <Field label="At">
              <input
                type="time"
                required
                value={builder.time}
                onChange={(e) => when({ ...builder, time: e.target.value })}
              />
            </Field>
          )}
          {builder.frequency === "monthly" && (
            <Field label="Day of the Month">
              <input
                type="number"
                min={1}
                max={31}
                required
                value={builder.day}
                onChange={(e) =>
                  when({ ...builder, day: Number(e.target.value) })
                }
              />
            </Field>
          )}
          {builder.frequency === "custom" && (
            <Field label="Cron Expression">
              <input
                required
                className="mono"
                spellCheck={false}
                value={draft.schedule}
                onChange={(e) => set({ schedule: e.target.value })}
              />
            </Field>
          )}
          <Field label="Time Zone">
            <select
              value={draft.timezone}
              onChange={(e) => set({ timezone: e.target.value })}
            >
              {zones.map((z) => (
                <option key={z}>{z}</option>
              ))}
            </select>
          </Field>
        </div>
        {builder.frequency === "weekly" && (
          <div className="apps-operations" role="group" aria-label="Days">
            {weekdays.map((d, i) => (
              <label key={d} className="check">
                <input
                  type="checkbox"
                  checked={builder.days.includes(i)}
                  onChange={(e) =>
                    when({
                      ...builder,
                      days: e.target.checked
                        ? [...builder.days, i]
                        : builder.days.filter((x) => x !== i),
                    })
                  }
                />{" "}
                {d}
              </label>
            ))}
          </div>
        )}
        <Field label="Send to">
          {recipients.length === 0 ? (
            <p className="muted">
              There is no Alerter yet. An administrator adds one under Alerting.
            </p>
          ) : (
            recipients.map((r) => (
              <label key={r.id} className="check">
                <input
                  type="checkbox"
                  checked={draft.recipients.includes(r.id)}
                  onChange={(e) =>
                    set({
                      recipients: e.target.checked
                        ? [...draft.recipients, r.id]
                        : draft.recipients.filter((x) => x !== r.id),
                    })
                  }
                />{" "}
                {r.name}{" "}
                <span className="muted">
                  {r.kind === "email"
                    ? "by email, with the file"
                    : `by ${r.kind}, a message without the file`}
                </span>
              </label>
            ))
          )}
        </Field>
        <div className="form-grid">
          <Field
            label="Address Values (optional)"
            keepHint
            hint="Such as status=open. The app reads them as url.query."
          >
            <input
              className="mono"
              spellCheck={false}
              value={draft.query}
              onChange={(e) => set({ query: e.target.value })}
            />
          </Field>
          <Field label="Page Width (Pixels)">
            <input
              type="number"
              min={360}
              max={3840}
              value={draft.width}
              onChange={(e) => set({ width: Number(e.target.value) })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />{" "}
          Send it on this schedule
        </label>
        <p className="muted small">
          The app opens as you, so the report shows what you may see.
        </p>
        <div className="form-actions">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Report"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Reports lists the pictures and PDFs of an app that go out on a schedule.
export function Reports({ app }: { app: App }) {
  const [list, setList] = useState<Report[] | null>(null),
    [recipients, setRecipients] = useState<Recipient[]>([]),
    [editing, setEditing] = useState<Report | "new" | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = () =>
    api<Report[]>(`/apps/${app.id}/reports`)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    void api<Recipient[]>("/apps/recipients")
      .then(setRecipients)
      .catch(() => undefined);
  }, [app.id]);
  const nameOf = (id: string) =>
    recipients.find((r) => r.id === id)?.name ?? "Removed Alerter";
  return (
    <section className="apps-reports" aria-label="Reports">
      <header className="apps-reports-head">
        <HelpTip doc="apps" className="muted small">
          A report draws the deployed app with the Renderer add-on and sends the
          picture or PDF to Alerters on a schedule.
        </HelpTip>
        <button type="button" onClick={() => setEditing("new")}>
          <Plus size={16} aria-hidden="true" /> New Report
        </button>
      </header>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!app.deployed && list && list.length > 0 && (
        <p className="muted">Reports start once the app is deployed.</p>
      )}
      {list?.length === 0 ? (
        <p className="muted">This app has no reports yet.</p>
      ) : (
        list && (
          <TableWrap>
            <table aria-label="Reports">
              <thead>
                <tr>
                  <th>Report</th>
                  <th>Schedule</th>
                  <th>Sent To</th>
                  <th>Last Sent</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {list.map((r) => (
                  <tr key={r.id}>
                    <td>
                      <span className="apps-report-name">
                        {r.format === "pdf" ? (
                          <FileText size={16} aria-hidden="true" />
                        ) : (
                          <FileImage size={16} aria-hidden="true" />
                        )}
                        <strong>{r.name}</strong>
                      </span>
                      <span className="muted small">
                        {r.format.toUpperCase()}, opens as {r.runAs}
                      </span>
                    </td>
                    <td>
                      {inWords(r.schedule)}
                      <br />
                      <span className="muted small">
                        {r.enabled ? r.timezone : "Off"}
                      </span>
                    </td>
                    <td>{r.recipients.map(nameOf).join(", ")}</td>
                    <td>
                      {!r.lastRun ? (
                        <span className="muted">Not yet</span>
                      ) : (
                        <>
                          <Status tone={r.lastError ? "bad" : "good"}>
                            {formatDateTime(r.lastRun)}
                          </Status>
                          {r.lastError && (
                            <p className="muted small">{r.lastError}</p>
                          )}
                        </>
                      )}
                    </td>
                    <td className="row-actions">
                      <Button
                        type="button"
                        busyLabel="Sending…"
                        onClick={async () => {
                          setError("");
                          setNotice("");
                          try {
                            await api(
                              `/apps/${app.id}/reports/${r.id}/send`,
                              "POST",
                            );
                            setNotice(`${r.name} was sent.`);
                          } catch (e) {
                            setError(message(e));
                          }
                          await load();
                        }}
                      >
                        Send Now
                      </Button>
                      <button type="button" onClick={() => setEditing(r)}>
                        Edit
                      </button>
                      <button
                        type="button"
                        className="danger"
                        onClick={async () => {
                          if (
                            !(await confirmAction({
                              title: `Delete “${r.name}”?`,
                              body: "It is not sent any more.",
                              confirmLabel: "Delete Report",
                              danger: true,
                            }))
                          )
                            return;
                          await api(
                            `/apps/${app.id}/reports/${r.id}`,
                            "DELETE",
                          ).catch((e) => setError(message(e)));
                          await load();
                        }}
                      >
                        Delete
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )
      )}
      {editing && (
        <ReportDialog
          app={app}
          report={editing === "new" ? undefined : editing}
          recipients={recipients}
          close={() => setEditing(null)}
          saved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

// WorkspaceStart makes an app what its workspace opens with.
export function WorkspaceStart({
  app,
  onChanged,
}: {
  app: App;
  onChanged: (a: App) => void;
}) {
  const [error, setError] = useState("");
  return (
    <section className="apps-start" aria-label="Workspace Start">
      <h3>Workspace Start</h3>
      <ErrorBox error={error} />
      <label className="check">
        <input
          type="checkbox"
          checked={!!app.default}
          onChange={async (e) => {
            setError("");
            const on = e.target.checked;
            try {
              await api(`/apps/${app.id}/default`, "PUT", { default: on });
              onChanged({ ...app, default: on });
            } catch (err) {
              setError(message(err));
            }
          }}
        />{" "}
        Open this app when people open the workspace
      </label>
      <p className="muted small">
        People who only use the workspace start in the app. Those who build in
        it see their usual start page, with a link to the app.
        {app.default && !app.deployed
          ? " It opens once the app is deployed."
          : ""}
      </p>
    </section>
  );
}
