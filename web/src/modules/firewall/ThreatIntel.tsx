// Threat Intel tab (FW6, docs/FIREWALL.md#threat-intel): feeds of known bad
// addresses, matches against security events and traffic, and Look Up.
// Feeds only alert or feed active response rules; nothing here bans.
import { StandingPanels } from "./Standing";
import { useCallback, useEffect, useState } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import {
  feedStateText,
  parseEntries,
  type FeedHit,
  type FeedTemplate,
  type ListEntry,
  type ThreatFeed,
  type ThreatView,
} from "./fw6";

function FeedDialog({
  feed,
  catalog,
  onClose,
  onSaved,
}: {
  feed: ThreatFeed | null;
  catalog: FeedTemplate[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const first = catalog[0];
  const [kind, setKind] = useState(feed?.kind ?? first?.kind ?? "list"),
    [name, setName] = useState(feed?.name ?? first?.name ?? ""),
    [url, setUrl] = useState(feed?.url ?? ""),
    [token, setToken] = useState(""),
    [enabled, setEnabled] = useState(feed?.enabled ?? false),
    [action, setAction] = useState<"alert" | "block">(
      feed?.action ?? first?.action ?? "alert",
    ),
    [confidence, setConfidence] = useState(
      feed?.confidence ?? first?.confidence ?? 70,
    ),
    [entries, setEntries] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const template = catalog.find((c) => c.kind === kind);
  useEffect(() => {
    if (feed || kind !== "list") return;
    setEntries("");
  }, [feed, kind]);
  useEffect(() => {
    if (!feed || feed.kind !== "list") return;
    void api<{ entries: ListEntry[] }>(
      `/firewall/threat-intel/feeds/${feed.id}/entries`,
    ).then(
      (l) =>
        setEntries(
          l.entries
            .map((e) => e.network + (e.note ? " " + e.note : ""))
            .join("\n"),
        ),
      () => undefined,
    );
  }, [feed]);
  function choose(k: string) {
    setKind(k);
    const t = catalog.find((c) => c.kind === k);
    if (t && !feed) {
      setName(t.name);
      setAction(t.action);
      setConfidence(t.confidence);
    }
  }
  async function save() {
    setBusy(true);
    setError("");
    const body: Record<string, unknown> = {
      kind,
      name,
      url,
      token,
      enabled,
      action,
      confidence,
      version: feed?.version ?? 0,
    };
    if (kind === "list") body.entries = parseEntries(entries);
    try {
      await api(
        feed
          ? `/firewall/threat-intel/feeds/${feed.id}`
          : "/firewall/threat-intel/feeds",
        feed ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={feed ? `Change Feed “${feed.name}”` : "Add Feed"}
      onClose={onClose}
      medium
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Feed">
            <select
              value={kind}
              disabled={!!feed}
              onChange={(e) => choose(e.target.value)}
            >
              {catalog.map((c) => (
                <option key={c.kind} value={c.kind}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Name" required>
            <input
              value={name}
              maxLength={80}
              required
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          {(kind === "url" || template?.needsUrl) && (
            <Field
              label="Address"
              hint={
                template?.needsUrl
                  ? "The Raw IP List integration's own address, from your CrowdSec Console."
                  : "An HTTPS address serving one entry per line: an address, a range, a network such as AS64500, or a country such as country:NL."
              }
              keepHint
            >
              <input
                type="url"
                value={url}
                placeholder="https://"
                onChange={(e) => setUrl(e.target.value)}
              />
            </Field>
          )}
          {(template?.needsToken || kind === "url") && (
            <Field
              label={
                kind === "crowdsec_blocklist"
                  ? "User Name and Password"
                  : kind === "url"
                    ? "Token"
                    : "API Key"
              }
              hint={
                feed?.hasToken
                  ? "One is kept. Leave empty to keep it."
                  : (kind === "crowdsec_blocklist"
                      ? "Written as name:password. "
                      : kind === "url"
                        ? "Only if the address asks for one; sent as a bearer token. "
                        : "") + "Stored encrypted and never shown again."
              }
              keepHint
            >
              <input
                type="password"
                value={token}
                autoComplete="off"
                onChange={(e) => setToken(e.target.value)}
              />
            </Field>
          )}
          <Field
            label="Action"
            hint="Alert raises an alert on a match. Block lets active response rules use the feed; it bans nothing by itself."
            keepHint
          >
            <select
              value={action}
              onChange={(e) => setAction(e.target.value as "alert" | "block")}
            >
              <option value="alert">Alert</option>
              <option value="block">Block</option>
            </select>
          </Field>
          <Field label="Confidence" hint="1 to 100.">
            <input
              type="number"
              min={1}
              max={100}
              value={confidence}
              onChange={(e) =>
                setConfidence(Math.round(Number(e.target.value) || 0))
              }
            />
          </Field>
        </div>
        {kind === "list" && (
          <Field
            label="Entries"
            hint="One address, range, network (AS64500) or country (country:NL) per line, optionally followed by a note. At most 1,000. Private and special ranges are refused."
            keepHint
          >
            <textarea
              rows={6}
              value={entries}
              spellCheck={false}
              onChange={(e) => setEntries(e.target.value)}
            />
          </Field>
        )}
        {template?.terms && <p className="help-text">{template.terms}</p>}
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />{" "}
          Turn On
          <small className="help-text">
            The feed is downloaded and matched only while it is on.
          </small>
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : feed ? "Save Feed" : "Add Feed"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function LookUp() {
  const [address, setAddress] = useState(""),
    [hits, setHits] = useState<FeedHit[] | null>(null),
    [error, setError] = useState("");
  async function look() {
    setError("");
    try {
      setHits(
        await api<FeedHit[]>(
          `/firewall/threat-intel/lookup?address=${encodeURIComponent(address.trim())}`,
        ),
      );
    } catch (e) {
      setHits(null);
      setError(message(e));
    }
  }
  return (
    <Panel title="Look Up">
      <form
        className="toolbar"
        onSubmit={(e) => {
          e.preventDefault();
          void look();
        }}
      >
        <Field label="Address">
          <input
            value={address}
            placeholder="203.0.113.7"
            spellCheck={false}
            onChange={(e) => setAddress(e.target.value)}
          />
        </Field>
        <button type="submit" disabled={!address.trim()}>
          Look Up
        </button>
      </form>
      <ErrorBox error={error} />
      {hits &&
        (hits.length === 0 ? (
          <p className="panel-text" role="status">
            No feed that is on lists this address.
          </p>
        ) : (
          <ul className="plain-list" role="status">
            {hits.map((h) => (
              <li key={h.feedId + h.network}>
                <strong>{h.feed}</strong> lists <code>{h.network}</code>{" "}
                (confidence {h.confidence}, {h.action}){h.note && `: ${h.note}`}
              </li>
            ))}
          </ul>
        ))}
    </Panel>
  );
}

export function ThreatIntelTab({ admin }: { admin: boolean }) {
  const [view, setView] = useState<ThreatView | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(""),
    [editing, setEditing] = useState<ThreatFeed | "new" | null>(null);
  const load = useCallback(async () => {
    try {
      setView(await api<ThreatView>("/firewall/threat-intel"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/threat"], load);
  async function sync(f: ThreatFeed) {
    setBusy(f.id);
    try {
      await api(`/firewall/threat-intel/feeds/${f.id}/sync`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function remove(f: ThreatFeed) {
    const ok = await confirmAction({
      title: `Remove Feed “${f.name}”?`,
      body: "WeManageIt forgets the feed, its entries and its matches. Active response rules that use it no longer match through it.",
      confirmLabel: "Remove Feed",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/firewall/threat-intel/feeds/${f.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading threat intel…" kind="overview" />
    );
  const add = admin ? (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      <Plus size={16} aria-hidden="true" /> Add Feed
    </button>
  ) : undefined;
  return (
    <>
      <ErrorBox error={error} />
      <p className="help-text">
        Feeds list addresses known for attacks. WeManageIt compares them with
        security events and traffic and raises an alert on a match. A feed bans
        nothing by itself; active response rules may use feeds whose action is
        Block.
      </p>
      <MetricStrip
        label="Threat intel"
        items={[
          { label: "Feeds On", value: view.enabled },
          { label: "Entries", value: view.entries.toLocaleString() },
          { label: "Matched in 24 Hours", value: view.matched24h },
        ]}
      />
      {view.feeds.length === 0 ? (
        <Empty title="No Feeds Yet" action={add}>
          {admin
            ? "Add Spamhaus DROP or ASN-DROP, the Tor exit list, AbuseIPDB, a CrowdSec blocklist, an address of your own or a list of your own."
            : "An administrator adds threat intel feeds."}
        </Empty>
      ) : (
        <Panel title="Feeds" meta={`${view.feeds.length}`} action={add} flush>
          <div className="table-scroll">
            <table aria-label="Threat intel feeds">
              <thead>
                <tr>
                  <th>Feed</th>
                  <th>State</th>
                  <th>Action</th>
                  <th>Entries</th>
                  <th>Matched 24h</th>
                  {admin && (
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {view.feeds.map((f) => {
                  const st = feedStateText(f);
                  return (
                    <tr key={f.id}>
                      <td>
                        {f.name}
                        <div className="muted">
                          {f.kind.replace(/_/g, " ")}, confidence {f.confidence}
                        </div>
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {f.syncedAt && (
                          <div className="muted">
                            <Ago at={f.syncedAt} prefix="synced " />
                          </div>
                        )}
                        {f.message && <div className="muted">{f.message}</div>}
                      </td>
                      <td>{f.action === "block" ? "Block" : "Alert"}</td>
                      <td>
                        {f.entries.toLocaleString()}
                        {f.skipped > 0 && (
                          <div className="muted">{f.skipped} skipped</div>
                        )}
                      </td>
                      <td>{f.matched24h}</td>
                      {admin && (
                        <td className="nowrap">
                          <button
                            type="button"
                            onClick={() => void sync(f)}
                            disabled={busy === f.id || !f.enabled}
                          >
                            <RefreshCw size={16} aria-hidden="true" /> Sync Now
                          </button>{" "}
                          <button type="button" onClick={() => setEditing(f)}>
                            Change
                          </button>{" "}
                          <button type="button" onClick={() => void remove(f)}>
                            Remove
                          </button>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      <StandingPanels />
      <Panel title="Recent Matches" flush>
        {view.matches.length === 0 ? (
          <p className="panel-note">No matches yet.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Threat intel matches">
              <thead>
                <tr>
                  <th>Address</th>
                  <th>Feed</th>
                  <th>Seen On</th>
                  <th>Hits</th>
                  <th>Last Seen</th>
                </tr>
              </thead>
              <tbody>
                {view.matches.map((m) => (
                  <tr key={m.feedId + m.address}>
                    <td>
                      <code>{m.address}</code>
                      {m.geo && <div className="muted">{m.geo}</div>}
                    </td>
                    <td>
                      {m.feed}
                      <div className="muted">listed as {m.network}</div>
                    </td>
                    <td>
                      {m.servers.join(", ") || "-"}
                      <div className="muted">{m.sources.join(", ")}</div>
                    </td>
                    <td>{m.hits.toLocaleString()}</td>
                    <td className="nowrap">{formatDateTime(m.lastSeen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <LookUp />
      {editing && (
        <FeedDialog
          feed={editing === "new" ? null : editing}
          catalog={view.catalog}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}
