import { useEffect, useState } from "react";
import { PackageCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";

type Overview = {
  core: string;
  update: "available" | "current" | "unknown";
  latest: {
    version: string;
    url: string;
    releasedAt: string | null;
    checkedAt: string | null;
    error: string;
  };
  feed: string;
  autoCheck: boolean;
  version: number;
  agents: {
    id: string;
    name: string;
    version: string;
    platform: string;
    lastSeen: string;
    status: "current" | "behind" | "ahead" | "unknown";
  }[];
};

const tones: Record<string, string> = {
  current: "good",
  behind: "warn",
  ahead: "neutral",
  unknown: "neutral",
  available: "warn",
};

// Versions shows the version Core and each agent run, and whether a newer
// release is published.
export function Versions() {
  const [o, setO] = useState<Overview | null>(null),
    [feed, setFeed] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<Overview>("/versions")
      .then((v) => {
        setO(v);
        setFeed(v.feed);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function act(fn: () => Promise<Overview>, done: string) {
    setBusy(true);
    try {
      const v = await fn();
      setO(v);
      setFeed(v.feed);
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!o) return <ErrorBox error={error} />;
  const save = (autoCheck: boolean) =>
    act(
      () =>
        api<Overview>("/versions/settings", "PUT", {
          feed,
          autoCheck,
          version: o.version,
        }),
      "Saved.",
    );
  return (
    <section className="panel" aria-label="Versions">
      <h3>
        <PackageCheck size={20} />
        Versions
      </h3>
      <ErrorBox error={error || o.latest.error} />
      {notice && <p role="status">{notice}</p>}
      <p aria-label="Core version">
        Core runs <strong>{o.core}</strong>{" "}
        {o.update === "available" ? (
          <>
            <Badge tone="warn">{o.latest.version} available</Badge>{" "}
            {o.latest.url && (
              <a href={o.latest.url} target="_blank" rel="noreferrer">
                Release notes
              </a>
            )}
          </>
        ) : o.update === "current" ? (
          <Badge tone="good">up to date</Badge>
        ) : (
          <small className="muted">
            {o.latest.checkedAt ? "a development build" : "not checked yet"}
          </small>
        )}
        {o.latest.checkedAt && (
          <small className="muted">
            {" "}
            · checked {new Date(o.latest.checkedAt).toLocaleString()}
          </small>
        )}
      </p>
      <p className="muted small">
        Upgrade Core first, then agents; see the upgrade guide
        (docs/UPGRADES.md) for the backup and readiness checks around each step.
      </p>
      <div className="form-grid">
        <Field
          label="Release feed"
          hint="An https latest-release API (GitLab or GitHub). Checking sends nothing about this installation."
        >
          <input value={feed} onChange={(e) => setFeed(e.target.value)} />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={o.autoCheck}
          disabled={busy}
          onChange={(e) => void save(e.target.checked)}
        />
        Check for a new release daily
      </label>
      <div className="button-row">
        <button disabled={busy} onClick={() => void save(o.autoCheck)}>
          Save feed
        </button>
        <button
          disabled={busy || !o.feed}
          onClick={() =>
            void act(() => api<Overview>("/versions/check", "POST"), "Checked.")
          }
        >
          Check now
        </button>
      </div>
      {o.agents.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Agent versions">
            <thead>
              <tr>
                <th>SERVER</th>
                <th>VERSION</th>
                <th>PLATFORM</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {o.agents.map((a) => (
                <tr key={a.id}>
                  <td>{a.name}</td>
                  <td className="mono">{a.version || "not reported"}</td>
                  <td className="mono">{a.platform}</td>
                  <td>
                    <Badge tone={tones[a.status]}>
                      {a.status === "behind"
                        ? "older than Core"
                        : a.status === "ahead"
                          ? "newer than Core"
                          : a.status}
                    </Badge>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
