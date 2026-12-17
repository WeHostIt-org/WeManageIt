// Connect a Client (docs/MCP.md): pick an AI client, choose what it may do,
// and get its configuration with a new AI key, or the address a hosted
// client signs in to with OAuth. A test lists the tools the client gets.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, SectionTitle } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { Button } from "../../components/Button";
import { HelpTip } from "../../components/HelpTip";
import { pageHash } from "../../lib/workspaces";
import {
  clientConfig,
  clientGuides,
  parseList,
  testMessage,
  tierText,
  tierTitle,
  tiersFor,
  type AccessView,
  type Domain,
  type KeyCreated,
  type Tier,
  type ToolPreview,
} from "./access";
import "./ai.css";

export default function ConnectClient() {
  const [view, setView] = useState<AccessView | null>(null);
  const [domains, setDomains] = useState<Domain[]>([]);
  const [error, setError] = useState("");
  const [client, setClient] = useState("");
  const [name, setName] = useState("");
  const [tier, setTier] = useState<Tier>("read");
  const [chosen, setChosen] = useState<string[]>([]);
  const [days, setDays] = useState(30);
  const [ips, setIps] = useState("");
  const [created, setCreated] = useState<KeyCreated | null>(null);
  const [copied, setCopied] = useState(false);
  const [test, setTest] = useState("");
  const load = useCallback(async () => {
    try {
      const [v, p] = await Promise.all([
        api<AccessView>("/ai/access"),
        api<ToolPreview>("/mcp/tools"),
      ]);
      setView(v);
      setDomains(p.domains);
      setDays(Math.min(30, v.settings.keyMaxDays));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);

  const guide = clientGuides.find((g) => g.id === client);
  const allowed = view ? tiersFor(view.canAct, view.actEnabled) : [];
  async function create() {
    setError("");
    try {
      const k = await api<KeyCreated>("/me/ai/keys", "POST", {
        name: name.trim() || guide?.title || "AI client",
        client: guide?.title ?? "",
        tier,
        domains: chosen,
        ipAllow: parseList(ips),
        days,
      });
      setCreated(k);
    } catch (e) {
      setError(message(e));
    }
  }
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setError("Copy failed; select the text and copy it yourself.");
    }
  }
  async function runTest() {
    if (!created) return;
    setTest("");
    try {
      // The key alone, as the client will send it: no session cookie.
      const res = await fetch("/api/mcp", {
        method: "POST",
        credentials: "omit",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${created.key}`,
        },
        body: JSON.stringify(testMessage),
      });
      const body = await res.json();
      if (!res.ok || body.error)
        throw new Error(body.error?.message ?? body.error ?? res.statusText);
      const n = body.result?.tools?.length ?? 0;
      setTest(
        n === 0
          ? "The key works, but it gets no tools yet: the AI permission rules allow nothing for you here. See AI Permissions."
          : `The key works: the client gets ${n} tool${n === 1 ? "" : "s"}.`,
      );
    } catch (e) {
      setTest("The test failed: " + message(e));
    }
  }

  const endpoint = created?.endpoint ?? view?.endpoint ?? "";
  return (
    <section className="page ai-connect">
      <SectionTitle
        helpDoc="ai.mcp"
        eyebrow="Artificial Intelligence"
        title="Connect a Client"
        description="Let an AI client (an editor, a chat app or an agent) use WeManageIt's tools as you, within what you may do."
      />
      <ErrorBox error={error} />
      {view?.killSwitch && (
        <p className="notice" role="note">
          The AI kill switch is on: connected clients are refused until an
          administrator turns it off.
        </p>
      )}
      {view && !view.canConnect && (
        <p className="notice" role="note">
          Connecting AI clients needs the Use AI and Connect AI Clients rights.
          An administrator can grant them in Identity & Access.
        </p>
      )}
      {view && (
        <>
          <Panel title="1. Choose Your Client">
            <fieldset className="ai-clients">
              <legend className="sr-only">AI client</legend>
              {clientGuides.map((g) => (
                <label key={g.id} className="ai-client">
                  <input
                    type="radio"
                    name="ai-client"
                    value={g.id}
                    checked={client === g.id}
                    onChange={() => {
                      setClient(g.id);
                      setCreated(null);
                      setTest("");
                    }}
                  />
                  <span>
                    <strong>{g.title}</strong>
                    <small className="muted ai-sub">
                      {g.oauth ? "Signs in with OAuth" : "Uses an AI key"}
                    </small>
                  </span>
                </label>
              ))}
            </fieldset>
            <HelpTip doc="ai.mcp" section="Clients">
              The steps follow each client's own documented setup. WeManageIt
              speaks the MCP standard; it does not test every client version.
            </HelpTip>
          </Panel>
          {guide?.oauth && (
            <Panel title="2. Add the Connector">
              {!view.settings.oauthEnabled ? (
                <p className="notice" role="note">
                  OAuth for AI clients is off. An administrator can turn it on
                  in AI Tools and Access.
                </p>
              ) : !view.issuer ? (
                <p className="notice" role="note">
                  OAuth needs the instance's public address. An administrator
                  can set it in Settings.
                </p>
              ) : (
                <>
                  <ol className="ai-steps">
                    {guide.steps.map((s) => (
                      <li key={s}>{s}</li>
                    ))}
                  </ol>
                  <Field label="Connector Address">
                    <input readOnly value={endpoint} className="mono" />
                  </Field>
                  <div className="form-actions">
                    <button type="button" onClick={() => void copy(endpoint)}>
                      {copied ? "Copied" : "Copy Address"}
                    </button>
                  </div>
                  <p className="help-text">
                    When you approve, you choose the tier and scopes, and the
                    client appears under Connected Clients on{" "}
                    <a href={pageHash("My AI")}>My AI</a>, where you can revoke
                    it.
                  </p>
                </>
              )}
            </Panel>
          )}
          {guide && !guide.oauth && !created && view.canConnect && (
            <Panel title="2. Choose What It May Do">
              <form
                className="ai-key-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  void create();
                }}
              >
                <Field label="Name" hint="So you can tell your keys apart.">
                  <input
                    value={name}
                    maxLength={80}
                    placeholder={guide.title}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
                <fieldset className="ai-checks">
                  <legend>Tier</legend>
                  {allowed.map((t) => (
                    <label key={t}>
                      <input
                        type="radio"
                        name="ai-tier"
                        checked={tier === t}
                        onChange={() => setTier(t)}
                      />{" "}
                      {tierText(t)}
                    </label>
                  ))}
                  {!allowed.includes("act") && (
                    <small className="help-text">
                      The act tier needs the Act With AI right and the AI
                      policy's act tier.
                    </small>
                  )}
                </fieldset>
                <fieldset className="ai-checks ai-domains">
                  <legend>Domains (none chosen: all you may use)</legend>
                  {domains.map((d) => (
                    <label key={d.Name}>
                      <input
                        type="checkbox"
                        checked={chosen.includes(d.Name)}
                        onChange={(e) =>
                          setChosen(
                            e.target.checked
                              ? [...chosen, d.Name]
                              : chosen.filter((x) => x !== d.Name),
                          )
                        }
                      />{" "}
                      {d.Title}
                    </label>
                  ))}
                </fieldset>
                <Field
                  label="Expires After (Days)"
                  hint={`1 to ${view.settings.keyMaxDays} days.`}
                >
                  <input
                    type="number"
                    min={1}
                    max={view.settings.keyMaxDays}
                    value={days}
                    onChange={(e) => setDays(Number(e.target.value))}
                  />
                </Field>
                <Field
                  label="Allowed Addresses"
                  hint="Optional: addresses or CIDR ranges, one per line. Empty allows any."
                >
                  <textarea
                    rows={2}
                    value={ips}
                    onChange={(e) => setIps(e.target.value)}
                  />
                </Field>
                <div className="form-actions">
                  <Button
                    type="submit"
                    className="primary"
                    busyLabel="Creating…"
                  >
                    Create Key
                  </Button>
                </div>
              </form>
            </Panel>
          )}
          {guide && !guide.oauth && created && (
            <Panel title="3. Configure Your Client">
              <p className="notice" role="note">
                This key is shown once. It acts as you, at the {tierTitle(tier)}{" "}
                tier. Keep it like a password.
              </p>
              <p>
                <strong>{guide.where}</strong>
              </p>
              <pre className="ai-config" tabIndex={0}>
                {clientConfig(guide.id, created.endpoint, created.key)}
              </pre>
              <div className="form-actions">
                <button
                  type="button"
                  onClick={() =>
                    void copy(
                      clientConfig(guide.id, created.endpoint, created.key),
                    )
                  }
                >
                  {copied ? "Copied" : "Copy"}
                </button>
                <Button type="button" onClick={runTest} busyLabel="Testing…">
                  Test Key
                </Button>
              </div>
              {test && (
                <p role="status" className="ai-test">
                  {test}
                </p>
              )}
              <ol className="ai-steps">
                {guide.steps.map((s) => (
                  <li key={s}>{s}</li>
                ))}
              </ol>
            </Panel>
          )}
        </>
      )}
    </section>
  );
}
