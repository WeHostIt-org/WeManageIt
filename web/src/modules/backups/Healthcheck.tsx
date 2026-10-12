import { useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";

export type HealthcheckStatus = {
  configured: boolean;
  host: string;
  lastEvent: string;
  lastPingAt: string | null;
  lastError: string;
};

// HealthcheckDialog sets a policy's Healthchecks.io-compatible ping URL:
// runs ping start, then success or fail with a summary; interruptions
// that are tried again are only logged.
export function HealthcheckDialog({
  policy,
  onClose,
}: {
  policy: { id: string; name: string; healthcheck?: HealthcheckStatus | null };
  onClose: () => void;
}) {
  const [status, setStatus] = useState<HealthcheckStatus | null>(
      policy.healthcheck ?? null,
    ),
    [url, setUrl] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function act(fn: () => Promise<HealthcheckStatus>, done: string) {
    setBusy(true);
    try {
      setStatus(await fn());
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const base = `/backup-policies/${policy.id}/healthcheck`;
  return (
    <Modal title={"Health check of " + policy.name} onClose={onClose}>
      <p className="muted">
        Each run pings a Healthchecks.io check (or a self-hosted Healthchecks):{" "}
        <em>start</em> when it begins, then <em>success</em> or <em>fail</em>{" "}
        with a summary, under the execution's run ID. A backup interrupted and
        tried again is only logged, so the check never reports success early; a
        cancelled run fails it.
      </p>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {status?.configured && (
        <p aria-label="Health check status">
          Pinging {status.host}
          {status.lastPingAt &&
            ` · last ${status.lastEvent} ${new Date(status.lastPingAt).toLocaleString()}`}
          {status.lastError && ` · ${status.lastError}`}
        </p>
      )}
      <Field
        label="Ping URL"
        hint={
          status?.configured
            ? "A ping URL is set and never shown. Enter a new one to replace it."
            : "The check's ping URL, such as https://hc-ping.com/<uuid>."
        }
      >
        <input
          type="url"
          placeholder="https://hc-ping.com/…"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
        />
      </Field>
      <div className="button-row">
        <button
          className="primary"
          disabled={busy || !url}
          onClick={() =>
            void act(async () => {
              const s = await api<HealthcheckStatus>(base, "PUT", { url });
              setUrl("");
              return s;
            }, "Saved.")
          }
        >
          Save
        </button>
        {status?.configured && (
          <>
            <button
              disabled={busy}
              onClick={() =>
                void act(
                  () => api<HealthcheckStatus>(base + "/test", "POST"),
                  "Sent a test ping (logged, the check's state is unchanged).",
                )
              }
            >
              Send test ping
            </button>
            <button
              className="destructive"
              disabled={busy}
              onClick={() =>
                void act(
                  () => api<HealthcheckStatus>(base, "PUT", { url: "" }),
                  "Removed.",
                )
              }
            >
              Remove
            </button>
          </>
        )}
      </div>
    </Modal>
  );
}
