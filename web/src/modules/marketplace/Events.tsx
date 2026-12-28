import { LoadingPlaceholder } from "../../components/Skeleton";
// The Events tab of an API 4 plugin's page: where Core gets the plugin's
// events (polling or webhooks), each webhook's address and secret, and the
// latest events with what Core did about them: alerts raised or resolved
// and triggers started. Triggers that start Flows from these events are
// set up under Automation › Triggers.
import { useEffect, useState } from "react";
import { Copy, KeyRound, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { Failure } from "./parts";
import type { Installed, RecordedEvent, SourceState } from "./types";
import { HelpTip } from "../../components/HelpTip";

export function EventsPanel({
  plugin,
  connection,
}: {
  plugin: Installed;
  connection: string;
}) {
  const base = `/plugins/${encodeURIComponent(plugin.id)}`;
  const [sources, setSources] = useState<SourceState[] | null>(null),
    [events, setEvents] = useState<RecordedEvent[] | null>(null),
    [error, setError] = useState<unknown>(null),
    [rotating, setRotating] = useState<SourceState | null>(null);
  async function load() {
    setError(null);
    try {
      const [s, e] = await Promise.all([
        api<SourceState[]>(`${base}/sources`),
        api<RecordedEvent[]>(`${base}/events?limit=50`),
      ]);
      setSources(s);
      setEvents(e);
    } catch (err) {
      setError(err);
    }
  }
  useEffect(() => {
    void load();
  }, [plugin.id]);
  const multiple = !!plugin.manifest.connection.multiple;
  const mine = (sources ?? []).filter(
    (s) => !multiple || s.connection === connection,
  );
  const shown = (events ?? []).filter(
    (e) => !multiple || e.connection === connection,
  );
  const declared = plugin.manifest.events ?? [];
  return (
    <>
      <Panel
        title="Event Sources"
        flush
        action={
          <button
            type="button"
            className="icon-button"
            aria-label="Refresh event sources"
            onClick={() => void load()}
          >
            <RefreshCw size={16} aria-hidden="true" />
          </button>
        }
      >
        <p className="plugin-events-intro">
          {plugin.manifest.name} reports {declared.length}{" "}
          {declared.length === 1 ? "kind" : "kinds"} of event.
          <HelpTip as="span" doc="marketplace">
            {declared.some((e) => e.alert) &&
              " Some raise alerts, which reach your Alerters."}{" "}
            To start a Flow or an Action from an event, add a trigger of kind
            Plugin event under <a href="#Triggers">Automation › Triggers</a>.
          </HelpTip>
        </p>
        {error !== null ? (
          <div className="plugin-empty">
            <Failure error={error} onRetry={() => void load()} />
          </div>
        ) : sources === null ? (
          <LoadingPlaceholder label="Loading…" />
        ) : mine.length === 0 ? (
          <p className="plugin-empty">
            Add a connection to receive {plugin.manifest.name}'s events.
          </p>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table>
              <thead>
                <tr>
                  <th scope="col">Source</th>
                  <th scope="col">How</th>
                  <th scope="col">Last</th>
                  <th scope="col">Events</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {mine.map((s) => (
                  <tr key={s.source + s.connection}>
                    <th scope="row">
                      {s.label}
                      {multiple && (
                        <span className="muted"> · {s.connectionName}</span>
                      )}
                    </th>
                    <td>
                      {s.kind === "poll" ? (
                        `Checks every ${s.every}`
                      ) : (
                        <div className="plugin-webhook">
                          <span>
                            Webhook, verified by{" "}
                            {s.verify === "hmac-sha256"
                              ? `an HMAC-SHA256 signature in ${s.header}`
                              : s.verify === "query"
                                ? "?token= in the address"
                                : `the secret in ${s.header}`}
                          </span>
                          <code>{s.url}</code>
                          {!s.secretSet && (
                            <Status tone="warn">
                              No secret yet: the address answers 404
                            </Status>
                          )}
                        </div>
                      )}
                    </td>
                    <td>
                      {s.ok === false ? (
                        <Status tone="bad">{s.error || "Failed"}</Status>
                      ) : s.lastAt ? (
                        <Ago at={s.lastAt} />
                      ) : (
                        "—"
                      )}
                      {s.rejected > 0 && (
                        <div>
                          {/* One span, so the words wrap as a line beside
                              the icon instead of one flex item per word. */}
                          <Status tone="warn">
                            <span>
                              {s.rejected} rejected
                              {s.lastRejectedAt && (
                                <>
                                  , last <Ago at={s.lastRejectedAt} />
                                </>
                              )}
                            </span>
                          </Status>
                        </div>
                      )}
                    </td>
                    <td>
                      {s.events.toLocaleString()}
                      {s.lastEventAt && (
                        <div className="muted">
                          last <Ago at={s.lastEventAt} />
                        </div>
                      )}
                    </td>
                    <td className="plugin-row-actions">
                      {s.kind === "webhook" && (
                        <button type="button" onClick={() => setRotating(s)}>
                          <KeyRound size={16} aria-hidden="true" />
                          {s.secretSet ? "New Secret" : "Make Secret"}
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel
        title="Latest Events"
        flush
        meta={events ? `${shown.length} shown` : undefined}
      >
        {events === null ? (
          <LoadingPlaceholder label="Loading…" />
        ) : shown.length === 0 ? (
          <p className="plugin-empty">No events yet.</p>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table>
              <thead>
                <tr>
                  <th scope="col">Event</th>
                  <th scope="col">What</th>
                  <th scope="col">Outcome</th>
                  <th scope="col">When</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((e) => (
                  <tr key={e.id}>
                    <th scope="row">
                      {e.label}
                      {e.resolve && (
                        <>
                          {" "}
                          <Status tone="good">Cleared</Status>
                        </>
                      )}
                    </th>
                    <td>{e.title}</td>
                    <td>{e.outcome}</td>
                    <td>
                      <Ago at={e.at} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {rotating && (
        <SecretDialog
          base={base}
          source={rotating}
          multiple={multiple}
          onClose={() => {
            setRotating(null);
            void load();
          }}
        />
      )}
    </>
  );
}

// SecretDialog makes a webhook's secret and shows it once.
function SecretDialog({
  base,
  source,
  multiple,
  onClose,
}: {
  base: string;
  source: SourceState;
  multiple: boolean;
  onClose: () => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [made, setMade] = useState<{ secret: string; url: string } | null>(null),
    [copied, setCopied] = useState("");
  async function make() {
    setBusy(true);
    setError("");
    try {
      setMade(
        await api<{ secret: string; url: string }>(
          `${base}/sources/${encodeURIComponent(source.source)}/secret`,
          "POST",
          { connection: multiple ? source.connection : "" },
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const copy = (what: string, value: string) =>
    void navigator.clipboard?.writeText(value).then(() => setCopied(what));
  return (
    <Modal
      closeOnBackdrop={false}
      title={`${source.label}: Webhook Secret`}
      onClose={onClose}
    >
      {made ? (
        <div className="plugin-secret">
          <Status tone="warn">
            Copy the secret now: WeManageIt shows it only once.
          </Status>
          <label>
            Address
            <span className="plugin-secret-value">
              <code>{made.url}</code>
              <button type="button" onClick={() => copy("url", made.url)}>
                <Copy size={16} aria-hidden="true" />
                {copied === "url" ? "Copied" : "Copy"}
              </button>
            </span>
          </label>
          <label>
            Secret
            <span className="plugin-secret-value">
              <code>{made.secret}</code>
              <button type="button" onClick={() => copy("secret", made.secret)}>
                <Copy size={16} aria-hidden="true" />
                {copied === "secret" ? "Copied" : "Copy"}
              </button>
            </span>
          </label>
          <div className="plugin-dialog-actions">
            <button type="button" className="primary" onClick={onClose}>
              Done
            </button>
          </div>
        </div>
      ) : (
        <>
          <p>
            {source.secretSet
              ? "A new secret replaces the current one at once: requests signed with the old one are refused until the service has the new one."
              : "The service proves each request with this secret. Until there is one, the webhook's address answers 404."}{" "}
            You may be asked to sign in again.
          </p>
          {error && (
            <div className="error" role="alert">
              {error}
            </div>
          )}
          <div className="plugin-dialog-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className={source.secretSet ? "danger" : "primary"}
              disabled={busy}
              onClick={() => void make()}
            >
              <KeyRound size={16} aria-hidden="true" />
              {busy
                ? "Making…"
                : source.secretSet
                  ? "Replace the Secret"
                  : "Make the Secret"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}
