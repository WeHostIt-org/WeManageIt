import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { KeyRound } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type TrustAnchor = {
  id: string;
  source: "built-in" | "step-ca";
  role: "root" | "intermediate";
  subject: string;
  fingerprint: string;
  notAfter: string;
  state: "active" | "retired";
  addedAt: string;
  addedBy: string;
  retiredAt?: string;
  retiredBy?: string;
  servers: number;
};

export type Migration = {
  servers: number;
  stepCa: number;
  builtIn: number;
  requested: number;
};

export type TrustAnchors = {
  anchors: TrustAnchor[];
  migration: Migration;
  issuer: "built-in" | "step-ca" | "step-ca-pending";
  renewGraceDays: number;
};

const issuers: Record<TrustAnchors["issuer"], string> = {
  "built-in": "Core's built-in authority issues agent certificates.",
  "step-ca": "step-ca issues agent certificates.",
  "step-ca-pending":
    "step-ca will issue agent certificates once every Core has loaded its authorities (within a minute).",
};

// AgentCertificates lists the authorities whose agent certificates Core
// accepts, so Servers can move from the built-in authority to step-ca with
// both trusted, and the built-in one retired once nothing uses it
// (docs/design/step-ca.md).
export function AgentCertificates() {
  const [o, setO] = useState<TrustAnchors | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [grace, setGrace] = useState<string | null>(null);
  const load = useCallback(
    () =>
      api<TrustAnchors>("/agents/trust-anchors")
        .then((x) => {
          setO(x);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => void load(), [load]);
  const { stale, reload } = useLive(
    ["api:/agents", "api:/addons/step-ca"],
    load,
    { dirty: () => grace !== null },
  );
  async function act(
    path: string,
    method: string,
    body: unknown,
    done: string,
  ) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await api(path, method, body);
      setNotice(done);
      setGrace(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!o)
    return (
      <section
        className="panel"
        aria-label="Agent Certificates"
        id="agent-certificates"
      >
        <h3>
          <KeyRound size={20} />
          Agent Certificates
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  const m = o.migration;
  return (
    <section
      className="panel"
      aria-label="Agent Certificates"
      id="agent-certificates"
    >
      <h3>
        <KeyRound size={20} />
        Agent Certificates
      </h3>
      <HelpTip doc="settings.agent-certificates" className="muted small">
        Each Server&rsquo;s agent proves who it is with a certificate from the
        authorities below. Retire the built-in authority once no Server needs
        it.
      </HelpTip>
      <p>
        <Status tone={o.issuer === "step-ca-pending" ? "warn" : "good"}>
          {issuers[o.issuer]}
        </Status>
      </p>
      {m.stepCa > 0 && m.builtIn > 0 && (
        <p>
          <Status tone="neutral">
            {m.stepCa} of {m.servers} Servers have a step-ca certificate
            {m.requested > 0 && `; ${m.requested} asked to renew`}.
          </Status>
        </p>
      )}
      <ErrorBox error={error} />
      <LiveNoticeInline stale={stale} onReload={reload} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="table-scroll">
        <table aria-label="Agent certificate authorities">
          <thead>
            <tr>
              <th>Authority</th>
              <th>Source</th>
              <th>Expires</th>
              <th>Servers</th>
              <th>State</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {o.anchors.map((a) => (
              <tr key={a.id}>
                <td>
                  {a.subject || "—"}
                  <br />
                  <small className="muted mono" title={a.fingerprint}>
                    {a.role === "root" ? "Root" : "Intermediate"} · SHA-256{" "}
                    {a.fingerprint.slice(0, 16)}…
                  </small>
                </td>
                <td>{a.source === "built-in" ? "Built-in" : "step-ca"}</td>
                <td>{formatDate(a.notAfter)}</td>
                <td>{a.servers}</td>
                <td>
                  {a.state === "active" ? (
                    <Badge tone="good">Trusted</Badge>
                  ) : (
                    <span
                      title={
                        a.retiredAt
                          ? `Retired ${formatDateTime(a.retiredAt)} by ${a.retiredBy}`
                          : undefined
                      }
                    >
                      <Badge tone="neutral">Retired</Badge>
                    </span>
                  )}
                </td>
                <td>
                  {a.state === "active" ? (
                    <button
                      type="button"
                      disabled={busy || a.servers > 0}
                      title={
                        a.servers > 0
                          ? "Servers still hold certificates from this authority"
                          : undefined
                      }
                      onClick={() =>
                        void act(
                          `/agents/trust-anchors/${a.id}/retire`,
                          "POST",
                          {},
                          `Core no longer accepts certificates from ${a.subject || "this authority"}.`,
                        )
                      }
                    >
                      Retire
                    </button>
                  ) : (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() =>
                        void act(
                          `/agents/trust-anchors/${a.id}/reactivate`,
                          "POST",
                          {},
                          `Core accepts certificates from ${a.subject || "this authority"} again.`,
                        )
                      }
                    >
                      Trust Again
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <form
        className="inline-form"
        onSubmit={(e) => {
          e.preventDefault();
          void act(
            "/agents/renew-grace",
            "PUT",
            { days: Number(grace ?? o.renewGraceDays) },
            "Saved the renewal grace period.",
          );
        }}
      >
        <Field
          helpDoc="settings.agent-certificates"
          label="Renewal Grace (Days)"
          hint="Days a switched-off Server may still renew with an expired certificate. 0 turns it off."
        >
          <input
            type="number"
            min={0}
            max={365}
            value={grace ?? String(o.renewGraceDays)}
            onChange={(e) => setGrace(e.target.value)}
          />
        </Field>
        <button type="submit" disabled={busy || grace === null}>
          Save
        </button>
      </form>
      {o.anchors.some((a) => a.state === "active" && a.source === "step-ca") &&
        o.anchors.some(
          (a) => a.state === "active" && a.source === "built-in",
        ) &&
        m.builtIn === 0 &&
        m.servers > 0 && (
          <p className="muted small">
            Every Server has a step-ca certificate. Retire the built-in
            authority so a lost Core key can no longer be used to impersonate a
            Server. Added <Ago at={o.anchors[0].addedAt} />.
          </p>
        )}
    </section>
  );
}

function LiveNoticeInline({
  stale,
  onReload,
}: {
  stale: boolean;
  onReload: () => unknown;
}) {
  return stale ? (
    <p className="notice live-notice" role="status">
      Updated elsewhere.{" "}
      <button
        type="button"
        className="link-button"
        onClick={() => void onReload()}
      >
        Reload
      </button>
    </p>
  ) : null;
}
