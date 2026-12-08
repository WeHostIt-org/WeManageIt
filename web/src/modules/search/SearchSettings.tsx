// SearchSettings is the administrators' Search section of Settings: the
// index's health (documents per type, outbox lag, rebuild progress, the
// readiness of indexes on other modules' tables, and what is missing such
// as pg_trgm), a rebuild, and whether search text is kept in the audit.
import { useEffect, useState } from "react";
import { Search } from "lucide-react";
import { api, message } from "../../lib/api";
import type { SearchStatus } from "../../lib/search";
import { Badge, ErrorBox } from "../../components/ui";
import { useSettingsCard } from "../settings/shell";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

const when = (t: string | null) => (t ? formatDateTime(t) : "Never");

export function SearchSettings() {
  const [s, setS] = useState<SearchStatus | null>(null),
    [audit, setAudit] = useState<boolean | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setS(await api<SearchStatus>("/search/status"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const loadAudit = () =>
    api<{ auditQueryText: boolean }>("/search/settings")
      .then((v) => setAudit(v.auditQueryText))
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    void loadAudit();
  }, []);
  // Another administrator's rebuild or audit choice shows here too.
  useSettingsCard(
    "search",
    ["api:/search/rebuild", "api:/search/settings"],
    () => Promise.all([load(), loadAudit()]),
    false,
  );
  // While a rebuild runs, its progress is read again every few seconds.
  useEffect(() => {
    if (!s?.rebuilding) return;
    return poll(load, 5000);
  }, [s?.rebuilding]);
  async function rebuild() {
    setBusy(true);
    try {
      // A 429 (at most once an hour) arrives as the error's message.
      setS(await api<SearchStatus>("/search/rebuild", "POST"));
      setNotice("Rebuilding. Search keeps answering from the current index.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function saveAudit(on: boolean) {
    setBusy(true);
    try {
      const v = await api<{ auditQueryText: boolean }>(
        "/search/settings",
        "PUT",
        {
          auditQueryText: on,
        },
      );
      setAudit(v.auditQueryText);
      setNotice(
        v.auditQueryText
          ? "Search text is recorded in the audit trail."
          : "Searches are audited without their text.",
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const types = Object.entries(s?.types ?? {}).sort((a, b) => b[1] - a[1]);
  const failing = Object.entries(s?.typeErrors ?? {}).sort((a, b) =>
    a[0].localeCompare(b[0]),
  );
  return (
    <section className="panel search-settings" aria-label="Search">
      <h3>
        <Search size={20} />
        Search
      </h3>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {s?.warning && <p className="notice">{s.warning}</p>}
      {s && (
        <>
          <dl className="search-facts">
            <div>
              <dt>State</dt>
              <dd>
                {s.rebuilding ? (
                  <Badge tone="warn">Rebuilding</Badge>
                ) : failing.length > 0 &&
                  failing.length < Object.keys(s.labels).length ? (
                  <Badge tone="warn">Degraded</Badge>
                ) : s.lastError ? (
                  <Badge tone="bad">Error</Badge>
                ) : (
                  <Badge tone="good">Ready</Badge>
                )}
              </dd>
            </div>
            <div>
              <dt>Documents</dt>
              <dd>{s.documents.toLocaleString()}</dd>
            </div>
            <div>
              <dt>Sealed text tokens</dt>
              <dd>{s.blind.toLocaleString()}</dd>
            </div>
            <div>
              <dt>Waiting changes</dt>
              <dd>
                {s.outbox.toLocaleString()}
                {s.lag > 0 && ` (${Math.round(s.lag)} s behind)`}
              </dd>
            </div>
            <div>
              <dt>Generation</dt>
              <dd>{s.generation}</dd>
            </div>
            <div>
              <dt>Last rebuild</dt>
              <dd>
                {s.rebuilding
                  ? "Started " + when(s.rebuildStarted)
                  : when(s.rebuildDone)}
              </dd>
            </div>
            <div>
              <dt>Last check</dt>
              <dd>
                {when(s.lastReconcile)}
                {s.mismatches > 0 && ` · ${s.mismatches} corrected`}
              </dd>
            </div>
            <div>
              <dt>Fuzzy matching (pg_trgm)</dt>
              <dd>{s.trigram ? "Available" : "Not installed"}</dd>
            </div>
          </dl>
          {failing.length > 0 ? (
            <div>
              <p className="muted small">
                These types could not be indexed; search still finds everything
                else.
              </p>
              <ul className="search-indexes">
                {failing.map(([t, e]) => (
                  <li key={t}>
                    <strong>{s.labels[t] || t}</strong> <code>{t}</code>: {e}
                  </li>
                ))}
              </ul>
            </div>
          ) : (
            s.lastError && (
              <p className="muted small">Last error: {s.lastError}</p>
            )
          )}
          {types.length > 0 && (
            <details>
              <summary>Documents per Type</summary>
              <table className="search-counts">
                <thead>
                  <tr>
                    <th scope="col">Type</th>
                    <th scope="col">Documents</th>
                  </tr>
                </thead>
                <tbody>
                  {types.map(([t, n]) => (
                    <tr key={t}>
                      <th scope="row">{t}</th>
                      <td>{n.toLocaleString()}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </details>
          )}
          {s.indexes.length > 0 && (
            <details>
              <summary>Indexes on Other Tables</summary>
              <ul className="search-indexes">
                {s.indexes.map((i) => (
                  <li key={i.name}>
                    <code>{i.name}</code> on <code>{i.table}</code>:{" "}
                    {i.ready ? "ready" : "still building"}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </>
      )}
      <div className="button-row">
        <button
          type="button"
          disabled={busy || !!s?.rebuilding}
          onClick={rebuild}
        >
          Rebuild the Index
        </button>
        <button type="button" onClick={load} disabled={busy}>
          Refresh
        </button>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={!!audit}
          disabled={busy || audit === null}
          onChange={(e) => void saveAudit(e.target.checked)}
        />
        Record search text in the audit trail
      </label>
      <HelpTip doc="search" className="muted small">
        When off, searches are audited without their text, as queries can name
        people or contain pasted secrets.
      </HelpTip>
    </section>
  );
}
