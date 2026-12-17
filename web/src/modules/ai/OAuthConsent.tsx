// The OAuth consent page (/oauth/consent, docs/MCP.md#oauth): a hosted AI
// client asks to act as you. It names the client, where the browser goes
// back to, and the tier, in plain words; you choose the tier and scopes.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  consentReturnKey,
  tierText,
  tierTitle,
  tiers,
  type ConsentRequest,
  type Domain,
  type Tier,
  type ToolPreview,
} from "./access";
import "./ai.css";

const errors: Record<string, string> = {
  redirect_mismatch:
    "The client sent a return address it did not register. Nothing was approved; tell the client's maker.",
  unknown_client:
    "WeManageIt does not know this client, or could not read its metadata. Nothing was approved.",
  oauth_off: "OAuth for AI clients is off on this instance.",
};

export default function OAuthConsent() {
  const q = new URLSearchParams(location.search);
  const id = q.get("request") ?? "";
  const failure = q.get("error") ?? "";
  const [req, setReq] = useState<ConsentRequest | null>(null);
  const [signIn, setSignIn] = useState(false);
  const [error, setError] = useState(
    failure ? (errors[failure] ?? "The request is not valid.") : "",
  );
  const [tier, setTier] = useState<Tier>("read");
  const [domains, setDomains] = useState<Domain[]>([]);
  const [chosen, setChosen] = useState<string[]>([]);
  useEffect(() => {
    if (!id) return;
    void (async () => {
      try {
        const r = await api<ConsentRequest>(
          `/me/ai/oauth/requests/${encodeURIComponent(id)}`,
        );
        setReq(r);
        if (r.maxTier) setTier(r.maxTier);
        const p = await api<ToolPreview>("/mcp/tools");
        setDomains(p.domains);
      } catch (e) {
        const m = message(e);
        if (/sign in|unauthori[sz]ed|401/i.test(m)) setSignIn(true);
        else setError(m);
      }
    })();
  }, [id]);
  async function answer(approve: boolean) {
    setError("");
    try {
      const out = await api<{ redirect: string }>(
        `/me/ai/oauth/requests/${encodeURIComponent(id)}/${approve ? "approve" : "deny"}`,
        "POST",
        approve ? { tier, domains: chosen } : undefined,
      );
      location.assign(out.redirect);
    } catch (e) {
      setError(message(e));
    }
  }
  const allowed = req?.maxTier
    ? tiers.slice(0, tiers.indexOf(req.maxTier) + 1)
    : [];
  return (
    <main className="approval-page ai-consent">
      <div className="brand">
        <span>
          We<span className="brand-manage">Manage</span>
          <span className="brand-it">It</span>
        </span>
      </div>
      <ErrorBox error={error} stay />
      {signIn ? (
        <section className="panel">
          <h1>Sign In to Continue</h1>
          <p>An AI client asks to connect to WeManageIt as you.</p>
          <a
            className="button primary"
            href="/"
            onClick={() =>
              sessionStorage.setItem(consentReturnKey, location.href)
            }
          >
            Sign In
          </a>
        </section>
      ) : !req ? (
        id && !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <section className="panel">
          <h1>Allow {req.client} to Use WeManageIt?</h1>
          <p>
            <strong>{req.client}</strong> asks to act as you ({req.username}),
            with your rights and never more.
            {req.clientKind === "registered"
              ? " This name is the client's own claim: check that you started this from the client you expect."
              : ` It is identified by ${req.clientId}.`}
          </p>
          <p>
            After you answer, your browser goes back to{" "}
            <strong>{req.redirectHost}</strong>.
          </p>
          {req.refusal ? (
            <p className="notice" role="note">
              {req.refusal}
            </p>
          ) : (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void answer(true);
              }}
            >
              <fieldset className="ai-checks">
                <legend>What It May Do</legend>
                {allowed.map((t) => (
                  <label key={t}>
                    <input
                      type="radio"
                      name="consent-tier"
                      checked={tier === t}
                      onChange={() => setTier(t)}
                    />{" "}
                    {tierText(t)}
                  </label>
                ))}
                {req.tier !== req.maxTier && (
                  <small className="help-text">
                    It asked for {tierTitle(req.tier)}; you may give at most{" "}
                    {req.maxTier ? tierTitle(req.maxTier) : "nothing"}.
                  </small>
                )}
              </fieldset>
              {domains.length > 0 && (
                <details>
                  <summary>Limit it to some domains</summary>
                  <fieldset className="ai-checks ai-domains">
                    <legend className="sr-only">Domains</legend>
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
                </details>
              )}
              <p className="help-text">
                The approval lasts {req.grantDays} days. Revoke it any time
                under Connected Clients on My AI. Propose and act requests
                always wait for your Approval.
              </p>
              <div className="form-actions">
                <Button type="submit" className="primary" busyLabel="Allowing…">
                  Allow
                </Button>
                <Button
                  type="button"
                  busyLabel="Declining…"
                  onClick={() => answer(false)}
                >
                  Decline
                </Button>
              </div>
            </form>
          )}
        </section>
      )}
    </main>
  );
}
