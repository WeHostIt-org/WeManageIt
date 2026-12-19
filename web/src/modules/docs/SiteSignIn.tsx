// Core's sign-in page for a public Docs site with the sign-in gate
// (/site-sign-in, docs/DOCS-WORKSPACE.md#public-sites). The site sends
// readers here; this page is on Core's own origin, so its call carries the
// session cookie even when the reader came from the site's own host name.
// Without a session it asks the person to sign in and comes back after.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  siteSignInReturnKey,
  siteSignInQuery,
  ticketTarget,
} from "./siteTicket";

export default function SiteSignIn() {
  const query = siteSignInQuery(location.search);
  const [signIn, setSignIn] = useState(false);
  const [error, setError] = useState(
    query ? "" : "This sign-in link is not valid.",
  );
  useEffect(() => {
    if (!query) return;
    void (async () => {
      try {
        const out = await api<{ url: string }>(
          `/docs/sites/${encodeURIComponent(query.site)}/sign-in?${query.params}`,
        );
        const to = ticketTarget(out.url, location.origin);
        if (to) location.replace(to);
        else setError("WeManageIt answered with an address it does not use.");
      } catch (e) {
        const m = message(e);
        if (/sign in|unauthori[sz]ed|401/i.test(m)) setSignIn(true);
        else setError(m);
      }
    })();
  }, []);
  return (
    <main className="approval-page">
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
          <p>
            This documentation site is for people signed in to WeManageIt. After
            signing in you go back to the site.
          </p>
          <a
            className="button primary"
            href="/"
            onClick={() =>
              sessionStorage.setItem(siteSignInReturnKey, location.href)
            }
          >
            Sign In
          </a>
        </section>
      ) : (
        !error && <LoadingPlaceholder label="Opening the site…" />
      )}
    </main>
  );
}
