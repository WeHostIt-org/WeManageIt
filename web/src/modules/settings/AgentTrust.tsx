import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { ShieldCheck } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { useSettingsCard } from "./shell";

type Mode = "" | "pinned" | "both" | "public";
type TrustOverview = {
  mode: Mode;
  updatedBy: string;
  updatedAt: string | null;
  servers: {
    id: string;
    name: string;
    online: boolean;
    lastSeen: string;
    // What the agent reports; "" for agents from before Agent Trust.
    trust: Mode;
    problem?: { issuer: string; at: string };
  }[];
  public?: {
    url: string;
    trusted: boolean;
    issuer?: string;
    error?: string;
    checkedAt: string;
  };
  warning?: string;
};

// trusts says what an agent trusts for Core's certificate.
const trusts: Record<Mode, string> = {
  "": "Not reported (update the agent)",
  pinned: "Core's authority only",
  both: "Pinned and system",
  public: "System authorities",
};

const modes: Record<Mode, string> = {
  "": "Each agent keeps what it trusts: the authority it pinned at enrolment, or the system's authorities when it has none.",
  pinned: "Agents trust only Core's own authority.",
  both: "Agents trust Core's own authority and the system's, so Core can move to a publicly trusted certificate.",
  public:
    "Agents trust the system's authorities only, as for a publicly trusted certificate.",
};

// AgentTrust tells agents which authorities to trust for Core's HTTPS
// certificate, so Core can move between its own authority and a publicly
// trusted certificate without cutting agents off (docs/TLS.md#agent-trust).
export function AgentTrust() {
  const [o, setO] = useState<TrustOverview | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const load = () => api<TrustOverview>("/agents/trust").then(setO);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  // Choices apply at once, so there is never unsaved input to keep.
  useSettingsCard("agent-trust", ["api:/agents/trust"], load, false);
  async function set(mode: Mode, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setO(await api<TrustOverview>("/agents/trust", "PUT", { mode }));
      setNotice(done);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!o)
    return (
      <section className="panel" aria-label="Agent Trust" id="agent-trust">
        <h3>
          <ShieldCheck size={20} />
          Agent Trust
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  // Agents still pinned to Core's authority only; offline ones take the
  // choice when they reconnect, unless they can no longer verify Core.
  const pinned = o.servers.filter((s) => s.trust === "pinned"),
    offline = pinned.filter((s) => !s.online && !s.problem),
    problems = o.servers.filter((s) => s.problem);
  return (
    <section className="panel" aria-label="Agent Trust" id="agent-trust">
      <h3>
        <ShieldCheck size={20} />
        Agent Trust
      </h3>
      <p className="muted small">
        Agents that enrolled with Core&rsquo;s own authority trust only it for
        Core&rsquo;s certificate, so another certificate for Core&rsquo;s name
        cannot impersonate Core. Before moving Core to a publicly trusted
        certificate (Let&rsquo;s Encrypt, or a proxy in front of Core), tell
        them here. Agents ask at start and every hour, and take a choice only
        when Core&rsquo;s current certificate verifies under it.
      </p>
      <p>
        <Status tone={o.mode === "" ? "neutral" : "good"}>
          {modes[o.mode]}
        </Status>
      </p>
      {o.warning && (
        <p>
          <Status tone="warn">{o.warning}</Status>
        </p>
      )}
      {problems.length > 0 && (
        <p>
          <Status tone="bad">
            {problems.length === 1
              ? `${problems[0].name} can't verify Core's certificate`
              : `${problems.length} Servers can't verify Core's certificate`}
            , so Core can no longer reach{" "}
            {problems.length === 1 ? "it" : "them"} to change what{" "}
            {problems.length === 1 ? "it trusts" : "they trust"}. On each, run
            the installer with --update-options --system-roots (and its other
            options), or set WMI_SYSTEM_ROOTS=true in /etc/wemanageit/agent.env
            and restart the agent.
          </Status>
        </p>
      )}
      {o.mode === "both" && o.servers.length > 0 && (
        <p>
          {pinned.length === 0 ? (
            <Status tone="good">
              Every agent trusts both. Change Core&rsquo;s certificate now;
              afterwards, stop trusting the private authority.
            </Status>
          ) : (
            <Status tone="warn">
              {o.servers.length - pinned.length} of {o.servers.length} agents
              trust both. Connected agents take it within an hour
              {offline.length > 0 &&
                `; ${offline.map((s) => s.name).join(", ")} ${offline.length === 1 ? "is" : "are"} offline and will refuse a new certificate until ${offline.length === 1 ? "it reconnects" : "they reconnect"}`}
              .
            </Status>
          )}
        </p>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {o.public && (
        <p className="muted small">
          {o.public.trusted
            ? `${o.public.url} presents a publicly trusted certificate${o.public.issuer ? ` from ${o.public.issuer}` : ""}.`
            : `${o.public.url} does not present a publicly trusted certificate${o.public.error ? ` (${o.public.error})` : ""}.`}{" "}
          Checked <Ago at={o.public.checkedAt} />.
        </p>
      )}
      <div className="button-row">
        {(o.mode === "" || o.mode === "pinned" || o.mode === "public") && (
          <button
            className={o.mode === "public" ? "" : "primary"}
            disabled={busy}
            onClick={() =>
              void set(
                "both",
                "Agents now trust Core's authority and the system's. They take it within an hour.",
              )
            }
          >
            {o.mode === "public"
              ? "Trust Both Again"
              : "Core Now Uses a Publicly Trusted Certificate"}
          </button>
        )}
        {o.mode === "both" && (
          <button
            className="primary"
            disabled={busy}
            onClick={() =>
              void set(
                "public",
                "Agents now trust the system's authorities only, once Core's certificate is publicly trusted.",
              )
            }
          >
            Stop Trusting the Private Authority
          </button>
        )}
        {(o.mode === "both" || o.mode === "public") && (
          <button
            disabled={busy}
            onClick={() =>
              void set(
                "pinned",
                "Agents trust only Core's own authority again, once Core's certificate is from it.",
              )
            }
          >
            Trust Only Core&rsquo;s Authority
          </button>
        )}
      </div>
      {o.servers.length > 0 && (
        <div className="table-scroll">
          <table aria-label="Agent trust by Server">
            <thead>
              <tr>
                <th>Server</th>
                <th>Trusts</th>
                <th>State</th>
              </tr>
            </thead>
            <tbody>
              {o.servers.map((s) => (
                <tr key={s.id}>
                  <td>{s.name}</td>
                  <td>{trusts[s.trust]}</td>
                  <td>
                    {s.problem ? (
                      <span
                        title={`Reported ${new Date(s.problem.at).toLocaleString()}`}
                      >
                        <Badge tone="bad">
                          Can&rsquo;t verify Core&rsquo;s certificate (issued by{" "}
                          {s.problem.issuer})
                        </Badge>
                      </span>
                    ) : s.online ? (
                      <Badge tone="good">Connected</Badge>
                    ) : (
                      <Badge tone="neutral">Offline</Badge>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {o.updatedAt && (
        <p className="muted small">
          Changed <Ago at={o.updatedAt} /> by {o.updatedBy}.
        </p>
      )}
    </section>
  );
}
