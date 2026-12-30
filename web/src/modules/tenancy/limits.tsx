// What the platform lets one tenant reach (docs/TENANTS.md, "Limits and
// Access"), under its quotas on the platform's page for the tenant.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";

type Limits = {
  privateSignIn: boolean;
  ownServers: boolean;
  pullRegistries: string[];
  egressHosts: string[];
  version: number;
};

export function ReachPanel({
  base,
  readOnly,
}: {
  base: string;
  readOnly: boolean;
}) {
  const [limits, setLimits] = useState<Limits | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Limits>(base + "/limits")
      .then(setLimits)
      .catch((e) => setError(message(e)));
  }, [base]);
  async function save(next: Partial<Limits>) {
    setBusy(true);
    try {
      setLimits(
        await api<Limits>(base + "/limits", "PUT", { ...limits, ...next }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="reach-title">
      <h2 id="reach-title">Access</h2>
      <ErrorBox error={error} />
      {!limits ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : (
        <fieldset disabled={readOnly || busy} aria-labelledby="reach-title">
          <label className="check">
            <input
              type="checkbox"
              checked={limits.privateSignIn}
              onChange={(e) => void save({ privateSignIn: e.target.checked })}
            />{" "}
            Identity Provider on a Private Network
          </label>
          <p className="muted">
            Lets this tenant&apos;s own identity provider be at a private
            address that Core can reach. Leave it off for tenants you do not run
            yourself: they could learn what answers on your network.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={limits.ownServers}
              onChange={(e) => void save({ ownServers: e.target.checked })}
            />{" "}
            Servers of Its Own
          </label>
          <p className="muted">
            Lets its Owners and Admins connect servers. Such a server belongs to
            this tenant only and counts against its limit of servers.
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              void save({
                pullRegistries: String(f.get("registries")).split("\n"),
                egressHosts: String(f.get("hosts")).split("\n"),
              });
            }}
          >
            <Field label="Images It May Pull, One per Line">
              <textarea
                key={limits.version}
                name="registries"
                rows={3}
                spellCheck={false}
                className="mono"
                placeholder={"docker.io/library/*\nghcr.io/acme/*"}
                defaultValue={limits.pullRegistries.join("\n")}
              />
            </Field>
            <p className="muted">
              Core pulls these for the tenant&apos;s containers and Stacks,
              without any of your saved registry sign-ins. Empty means only
              images already on the server.
            </p>
            <Field label="Outgoing Addresses It May Reach, One per Line">
              <textarea
                key={limits.version}
                name="hosts"
                rows={3}
                spellCheck={false}
                className="mono"
                placeholder={"login.example.com\n*.slack.com"}
                defaultValue={limits.egressHosts.join("\n")}
              />
            </Field>
            <p className="muted">
              The only hosts Core connects to for its identity provider and chat
              connections. Empty means every public address; private ones are
              always refused unless allowed above.
            </p>
            <button>Save Addresses</button>
          </form>
        </fieldset>
      )}
    </section>
  );
}
