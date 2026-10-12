import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import type { Connection } from "./Pangolin";
import type { Inventory } from "./Inventory";

type Plan = {
  workload: string;
  address: string;
  target: string;
  steps: string[];
  conflicts: string[];
  warnings: string[];
  checks: { name: string; state: string; detail: string }[];
  changes: boolean;
  ok: boolean;
  hash: string;
};
type Job = { id: string; state: string; output?: string };

const checkTone = (s: string) =>
  s === "ok" ? "good" : s === "unverified" ? "warn" : "bad";

// Publish exposes a container or its Compose service through Pangolin from
// a reviewed plan, applied as an execution only if nothing changed since.
export function Publish({
  environmentId,
  container,
  service,
  onClose,
  onDone,
}: {
  environmentId: string;
  container: string;
  service: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [conns, setConns] = useState<Connection[]>([]),
    [conn, setConn] = useState(""),
    [inv, setInv] = useState<Inventory | null>(null),
    [target, setTarget] = useState(service ? "service" : "container"),
    [protocol, setProtocol] = useState("http"),
    [method, setMethod] = useState("http"),
    [port, setPort] = useState(""),
    [siteId, setSiteId] = useState(""),
    [domainId, setDomainId] = useState(""),
    [subdomain, setSubdomain] = useState(""),
    [proxyPort, setProxyPort] = useState(""),
    [sso, setSso] = useState(true),
    [roleIds, setRoleIds] = useState<number[]>([]),
    [address, setAddress] = useState(""),
    [plan, setPlan] = useState<Plan | null>(null),
    [job, setJob] = useState<Job | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Connection[]>("/pangolin/connections")
      .then((list) => {
        setConns(list);
        if (list[0]) setConn(list[0].id);
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    setInv(null);
    setPlan(null);
    if (!conn) return;
    void api<Inventory>(`/pangolin/connections/${conn}/inventory`)
      .then((i) => {
        setInv(i);
        const site = i.sites.find((s) => s.environmentId === environmentId);
        setSiteId(site ? String(site.siteId) : "");
        const domain = i.domains.find((d) => d.verified);
        setDomainId(domain?.domainId ?? "");
      })
      .catch((e) => setError(message(e)));
  }, [conn]);
  const body = () => ({
    environmentId,
    ...(target === "service" ? { service } : { container }),
    port: Number(port),
    protocol,
    method: protocol === "http" ? method : "",
    address,
    siteId: Number(siteId),
    domainId: protocol === "http" ? domainId : "",
    subdomain: protocol === "http" ? subdomain : "",
    proxyPort: protocol === "http" ? 0 : Number(proxyPort),
    sso: protocol === "http" && sso,
    roleIds: protocol === "http" && sso ? roleIds : [],
  });
  async function review(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      setPlan(
        await api<Plan>(
          `/pangolin/connections/${conn}/publish/plan`,
          "POST",
          body(),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply() {
    if (!plan) return;
    setBusy(true);
    try {
      const started = await api<Job>(
        `/pangolin/connections/${conn}/publish`,
        "POST",
        { ...body(), hash: plan.hash },
      );
      setJob(started);
      for (;;) {
        await new Promise((r) => setTimeout(r, 500));
        const j = await api<Job>(`/jobs/${started.id}`);
        setJob(j);
        if (["succeeded", "failed", "cancelled"].includes(j.state)) {
          if (j.state === "succeeded") onDone();
          break;
        }
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const linked = inv?.sites.filter((s) => s.environmentId === environmentId);
  return (
    <Modal
      title={"Publish " + container + " through Pangolin"}
      onClose={onClose}
      wide
    >
      <ErrorBox error={error} />
      {conns.length === 0 ? (
        <p className="muted">
          Add a Pangolin connection under Integrations first.
        </p>
      ) : (
        <form onSubmit={review} aria-label="Publish">
          <Field label="Connection">
            <select value={conn} onChange={(e) => setConn(e.target.value)}>
              {conns.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          {service && (
            <Field label="Publish">
              <select
                value={target}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="service">Compose service {service}</option>
                <option value="container">This container only</option>
              </select>
            </Field>
          )}
          <Field
            label="Site"
            hint="Sites linked to this server under Integrations → Pangolin."
          >
            <select
              value={siteId}
              onChange={(e) => setSiteId(e.target.value)}
              required
            >
              <option value="">Choose a site</option>
              {linked?.map((s) => (
                <option key={s.siteId} value={s.siteId}>
                  {s.name}
                  {s.online ? "" : " (offline)"}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Protocol">
            <select
              value={protocol}
              onChange={(e) => setProtocol(e.target.value)}
            >
              <option value="http">HTTP on a domain</option>
              <option value="tcp">Raw TCP port</option>
              <option value="udp">Raw UDP port</option>
            </select>
          </Field>
          <Field label="Container port">
            <input
              inputMode="numeric"
              value={port}
              onChange={(e) => setPort(e.target.value)}
              required
            />
          </Field>
          {protocol === "http" ? (
            <>
              <Field label="Site reaches it over">
                <select
                  value={method}
                  onChange={(e) => setMethod(e.target.value)}
                >
                  <option value="http">http</option>
                  <option value="https">https</option>
                </select>
              </Field>
              <Field label="Domain">
                <select
                  value={domainId}
                  onChange={(e) => setDomainId(e.target.value)}
                >
                  {inv?.domains.map((d) => (
                    <option key={d.domainId} value={d.domainId}>
                      {d.baseDomain}
                      {d.verified ? "" : " (unverified)"}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                label="Subdomain"
                hint="Empty publishes on the domain itself."
              >
                <input
                  className="mono"
                  value={subdomain}
                  onChange={(e) => setSubdomain(e.target.value)}
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={sso}
                  onChange={(e) => setSso(e.target.checked)}
                />
                Require Pangolin sign-in
              </label>
              {sso && inv && inv.roles.some((r) => !r.isAdmin) && (
                <fieldset>
                  <legend>Roles allowed (none: any signed-in member)</legend>
                  {inv.roles
                    .filter((r) => !r.isAdmin)
                    .map((r) => (
                      <label className="check" key={r.roleId}>
                        <input
                          type="checkbox"
                          checked={roleIds.includes(r.roleId)}
                          onChange={(e) =>
                            setRoleIds(
                              e.target.checked
                                ? [...roleIds, r.roleId]
                                : roleIds.filter((x) => x !== r.roleId),
                            )
                          }
                        />
                        {r.name}
                      </label>
                    ))}
                </fieldset>
              )}
            </>
          ) : (
            <Field
              label="Proxy port"
              hint="The port Pangolin opens publicly. Raw ports have no Pangolin authentication."
            >
              <input
                inputMode="numeric"
                value={proxyPort}
                onChange={(e) => setProxyPort(e.target.value)}
                required
              />
            </Field>
          )}
          <Field
            label="Target address"
            hint="Empty: the container or service name, which the site's connector resolves on a shared Docker network."
          >
            <input
              className="mono"
              value={address}
              onChange={(e) => setAddress(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" disabled={busy || !conn}>
              Review plan
            </button>
          </div>
        </form>
      )}
      {plan && (
        <section aria-label="Plan">
          <h3>Plan for {plan.target}</h3>
          <ol>
            {plan.steps.map((s, i) => (
              <li key={i}>{s}</li>
            ))}
          </ol>
          <ul className="update-events" aria-label="Plan checks">
            {plan.checks.map((c) => (
              <li key={c.name}>
                <Badge tone={checkTone(c.state)}>{c.state}</Badge> {c.name}:{" "}
                {c.detail}
              </li>
            ))}
          </ul>
          {plan.warnings.map((w, i) => (
            <p className="notice" role="note" key={i}>
              {w}
            </p>
          ))}
          {plan.conflicts.length > 0 && (
            <div className="error" role="alert">
              <strong>Conflicts</strong>
              <ul>
                {plan.conflicts.map((c, i) => (
                  <li key={i}>{c}</li>
                ))}
              </ul>
            </div>
          )}
          {plan.ok && plan.changes && !job && (
            <button
              className="primary"
              disabled={busy}
              onClick={() => void apply()}
            >
              Apply plan
            </button>
          )}
          {job && (
            <div aria-label="Publish execution">
              <Badge
                tone={
                  job.state === "succeeded"
                    ? "good"
                    : job.state === "failed"
                      ? "bad"
                      : "neutral"
                }
              >
                {job.state}
              </Badge>
              {job.output && <pre className="log-output">{job.output}</pre>}
            </div>
          )}
        </section>
      )}
    </Modal>
  );
}
