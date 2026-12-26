// Secret Scanning (docs/SECRET-SCANNING.md), Security analytics phase SA5:
// passwords, keys and tokens seen in Observe's logs, never the secret
// itself, with masking at ingest as an option. Off by default. The page
// reads again every 15 seconds while it is visible and not paused.
import { useCallback, useEffect, useState } from "react";
import { Pause, Play } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { useLiveRead } from "../firewall/live";
import {
  kindTone,
  scannerState,
  settingsChanges,
  settingsProblems,
  statusFilters,
  statusText,
  type SecretFinding,
  type SecretOverview,
  type SecretSettings,
  type SecretStatus,
} from "./model";
import "./secretscan.css";
import { SettingScope } from "../../components/SettingsSection";

type TabId = "findings" | "settings";

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return t === "settings" ? t : "findings";
}

function setHash(tab: TabId) {
  history.replaceState(
    null,
    "",
    "#Secret Scanning" + (tab === "findings" ? "" : "?tab=" + tab),
  );
}

function MarkDialog({
  finding,
  to,
  onClose,
  onSaved,
}: {
  finding: SecretFinding;
  to: SecretStatus;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const title =
    to === "resolved"
      ? "Mark Resolved"
      : to === "false_positive"
        ? "Mark a False Positive"
        : "Open Again";
  async function save() {
    setBusy(true);
    try {
      await api(`/secret-scanning/findings/${finding.id}/status`, "POST", {
        status: to,
        note,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p>
          {finding.kindLabel}
          {finding.server ? ` on ${finding.server}` : ""}
          {finding.origin ? ` (${finding.origin})` : ""}.
        </p>
        {to === "resolved" && (
          <p className="help-text">
            Resolve it once the secret is rotated where it is used. If the same
            secret shows in the logs again, the finding opens again.
          </p>
        )}
        {to === "false_positive" && (
          <p className="help-text">
            The finding keeps counting sightings but raises no more alerts.
          </p>
        )}
        <Field
          label="Note"
          hint="Optional, up to 500 characters. Never paste the secret."
        >
          <textarea
            rows={3}
            maxLength={500}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : title}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FindingsTab({
  data,
  version,
  onChanged,
}: {
  data: SecretOverview;
  version: number;
  onChanged: () => void;
}) {
  const [status, setStatus] = useState<SecretStatus | "all">("open"),
    [kind, setKind] = useState(""),
    [list, setList] = useState<SecretFinding[] | null>(null),
    [error, setError] = useState(""),
    [mark, setMark] = useState<{ f: SecretFinding; to: SecretStatus } | null>(
      null,
    );
  useEffect(() => {
    const q = new URLSearchParams({ status });
    if (kind) q.set("kind", kind);
    api<SecretFinding[]>("/secret-scanning/findings?" + q.toString())
      .then((got) => {
        setList(got);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [status, kind, version]);
  return (
    <>
      <div className="toolbar" role="group" aria-label="Filter findings">
        <Field label="Status">
          <select
            value={status}
            onChange={(e) => setStatus(e.target.value as SecretStatus | "all")}
          >
            {statusFilters.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Kind">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">Every Kind</option>
            {data.kinds.map((k) => (
              <option key={k.kind} value={k.kind}>
                {k.label}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading findings…" kind="card" />
      ) : list.length === 0 ? (
        <Empty title={status === "open" ? "No Open Findings" : "No Findings"}>
          {data.enabled
            ? "No secret has been seen in the logs of the Servers you can read with these filters."
            : "The scanner is off. An administrator turns it on under Settings."}
        </Empty>
      ) : (
        <Panel title="Findings" flush>
          <div className="table-scroll">
            <table aria-label="Secrets seen in logs">
              <thead>
                <tr>
                  <th>KIND</th>
                  <th>WHERE</th>
                  <th>LINE</th>
                  <th>SEEN</th>
                  <th>STATUS</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((f) => {
                  const st = statusText(f.status);
                  return (
                    <tr key={f.id}>
                      <td>
                        <Status tone={kindTone(f.kind)}>{f.kindLabel}</Status>
                      </td>
                      <td>
                        {f.server || <span className="muted">No Server</span>}
                        {f.origin && <div className="muted">{f.origin}</div>}
                      </td>
                      <td>
                        <code className="secret-excerpt">{f.excerpt}</code>
                        {f.truncated && (
                          <div className="muted">Addresses truncated</div>
                        )}
                      </td>
                      <td>
                        <Ago at={f.lastAt} />
                        <div className="muted">
                          {f.count === 1
                            ? "Once"
                            : `${f.count.toLocaleString()} times since ${formatDateTime(f.firstAt)}`}
                        </div>
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {f.statusBy && (
                          <div className="muted">by {f.statusBy}</div>
                        )}
                        {f.note && <div className="muted">{f.note}</div>}
                      </td>
                      <td>
                        {data.canTriage && (
                          <div className="row-actions">
                            {f.status === "open" ? (
                              <>
                                <button
                                  type="button"
                                  onClick={() => setMark({ f, to: "resolved" })}
                                  aria-label={`Mark the ${f.kindLabel} on ${f.server || "no Server"} resolved`}
                                >
                                  Resolved
                                </button>
                                <button
                                  type="button"
                                  onClick={() =>
                                    setMark({ f, to: "false_positive" })
                                  }
                                  aria-label={`Mark the ${f.kindLabel} on ${f.server || "no Server"} a false positive`}
                                >
                                  False Positive
                                </button>
                              </>
                            ) : (
                              <button
                                type="button"
                                onClick={() => setMark({ f, to: "open" })}
                                aria-label={`Open the ${f.kindLabel} on ${f.server || "no Server"} again`}
                              >
                                Open Again
                              </button>
                            )}
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {mark && (
        <MarkDialog
          finding={mark.f}
          to={mark.to}
          onClose={() => setMark(null)}
          onSaved={() => {
            setMark(null);
            onChanged();
          }}
        />
      )}
    </>
  );
}

function SettingsTab({ onSaved }: { onSaved: () => void }) {
  const [before, setBefore] = useState<SecretSettings | null>(null),
    [s, setS] = useState<SecretSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<SecretSettings>("/secret-scanning/settings")
      .then((got) => {
        setBefore(got);
        setS(got);
      })
      .catch((e) => setError(message(e)));
  }, []);
  if (!s || !before)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading…" kind="card" />
    );
  const problems = settingsProblems(s);
  const changes = settingsChanges(before, s);
  async function save() {
    if (!s) return;
    const ok = await confirmAction({
      title: "Save Secret Scanning Settings?",
      body: changes.join(". ") + ".",
      confirmLabel: "Save",
    });
    if (!ok) return;
    setBusy(true);
    setNotice("");
    try {
      const got = await api<SecretSettings>(
        "/secret-scanning/settings",
        "PUT",
        s,
      );
      setBefore(got);
      setS(got);
      setNotice("Settings saved.");
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}

      <SettingScope scope="instance" changed={changes.length > 0} />
      <Panel title="Secret Scanning">
        <label className="check">
          <input
            type="checkbox"
            checked={s.enabled}
            onChange={(e) => setS({ ...s, enabled: e.target.checked })}
          />{" "}
          Scan Observe&apos;s Logs
          <small className="help-text">
            Every minute, the log lines that arrived since the last scan are
            checked for passwords, keys and tokens. Only the kind, where it was
            seen and the line with the secret masked are kept.
          </small>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.inventory}
            onChange={(e) => setS({ ...s, inventory: e.target.checked })}
          />{" "}
          Look for Secrets From the Inventory
          <small className="help-text">
            Finds the values kept in Secrets, whatever they look like, also
            without the option above. A finding does not name the secret here;
            administrators see its name under Secrets, Exposure.
          </small>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.maskAtIngest}
            onChange={(e) => setS({ ...s, maskAtIngest: e.target.checked })}
          />{" "}
          Mask Secrets as Logs Arrive
          <small className="help-text">
            Core masks what looks like a secret in every log line before it is
            stored, whatever sent it. The agent&apos;s own log collection masks
            secrets on the Server already, per Server, in Observe.
          </small>
        </label>
        <Field
          label="Alerts a Day"
          hint="0 to 200. Findings past it are still recorded."
        >
          <input
            type="number"
            min={0}
            max={200}
            value={s.alertsPerDay}
            onChange={(e) =>
              setS({ ...s, alertsPerDay: Math.round(Number(e.target.value)) })
            }
          />
        </Field>
      </Panel>
      {problems.length > 0 && (
        <ul className="notice warning plain-list" role="status">
          {problems.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        <button
          type="submit"
          className="primary"
          disabled={busy || problems.length > 0 || changes.length === 0}
        >
          Review and Save
        </button>
      </div>
    </form>
  );
}

export default function SecretScanningPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [tab, setTab] = useState<TabId>(() => {
    const t = tabFromHash();
    return t === "settings" && !admin ? "findings" : t;
  });
  const [data, setData] = useState<SecretOverview | null>(null),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [version, setVersion] = useState(0);
  const load = useCallback(async () => {
    try {
      setData(await api<SecretOverview>("/secret-scanning"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLiveRead(
    () => {
      void load();
      setVersion((v) => v + 1);
    },
    15,
    paused || tab !== "findings",
  );
  const changed = () => {
    setVersion((v) => v + 1);
    void load();
  };
  const choose = (t: string) => {
    setTab(t as TabId);
    setHash(t as TabId);
  };
  const tabs = [
    { id: "findings", label: "Findings" },
    ...(data?.canSettings ? [{ id: "settings", label: "Settings" }] : []),
  ];
  const sc = data ? scannerState(data) : null;
  return (
    <>
      <SectionTitle
        helpDoc="secret-scanning"
        eyebrow="SECURITY"
        title="Secret Scanning"
        description="Passwords, keys and tokens seen in Observe's logs, on the Servers you can read. The secret itself is never kept or shown; rotate it where it is used, then mark the finding resolved."
      />
      <ErrorBox error={error} />
      {!data ? (
        !error && (
          <LoadingPlaceholder
            label="Loading secret scanning…"
            kind="overview"
          />
        )
      ) : (
        <>
          <MetricStrip
            label="Secret scanning"
            items={[
              { label: "Open", value: data.open },
              { label: "New in 24 Hours", value: data.new24h },
              { label: "Resolved", value: data.resolved },
              { label: "False Positives", value: data.falsePositives },
            ]}
          />
          <div className="toolbar" role="group" aria-label="Live updates">
            {sc && (
              <span>
                Scanner: <Status tone={sc.tone}>{sc.text}</Status>
              </span>
            )}
            {data.maskAtIngest && (
              <Status tone="good">Masking at ingest</Status>
            )}
            <span aria-live="polite">
              <Status tone={paused ? "neutral" : "good"}>
                {paused ? "Paused" : "Updates every 15 seconds"}
              </Status>
            </span>
            <button
              type="button"
              onClick={() => setPaused((p) => !p)}
              aria-pressed={paused}
            >
              {paused ? (
                <>
                  <Play size={16} aria-hidden="true" /> Resume
                </>
              ) : (
                <>
                  <Pause size={16} aria-hidden="true" /> Pause
                </>
              )}
            </button>
            <HelpTip as="span" doc="secret-scanning">
              Findings are of the Servers you can read. Repositories are scanned
              by the Secret Scan step in Flows.
            </HelpTip>
          </div>
          {data.scan.lastRunAt && (
            <p className="help-text">
              Last scan <Ago at={data.scan.lastRunAt} />:{" "}
              {data.scan.lines.toLocaleString()} new lines,{" "}
              {data.scan.found.toLocaleString()} secrets.
              {data.scan.note && ` ${data.scan.note}`}
            </p>
          )}
          {data.byKind.length > 0 && (
            <p className="help-text">
              Open by kind:{" "}
              {data.byKind.map((k) => `${k.label} ${k.open}`).join(", ")}.
            </p>
          )}
        </>
      )}
      <Tabs label="Secret Scanning" tabs={tabs} active={tab} onChange={choose}>
        {tab === "findings" && data && (
          <FindingsTab data={data} version={version} onChanged={changed} />
        )}
        {tab === "settings" && data?.canSettings && (
          <SettingsTab onSaved={changed} />
        )}
      </Tabs>
    </>
  );
}
