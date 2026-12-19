// The sign-in gate's page on Core (SiteSignIn.tsx): what it reads from
// its address and where it may send the reader.

/** Where the page keeps its address while the person signs in. */
export const siteSignInReturnKey = "wmi-site-sign-in";

const slugPattern = /^[a-z0-9][a-z0-9-]{1,48}[a-z0-9]$/;

/** The site and the query passed on to Core's API, or null. */
export function siteSignInQuery(
  search: string,
): { site: string; params: string } | null {
  const q = new URLSearchParams(search);
  const site = q.get("site") ?? "";
  if (!slugPattern.test(site)) return null;
  const out = new URLSearchParams();
  const next = q.get("next") ?? "";
  if (next.length <= 500) out.set("next", next);
  if (q.get("host") === "1") out.set("host", "1");
  return { site, params: out.toString() };
}

/** The ticket address Core answered, when it is a site's /_ticket on this
 * origin or on a site's own host name over HTTPS; otherwise "". */
export function ticketTarget(url: string, origin: string): string {
  let u: URL;
  try {
    u = new URL(url, origin);
  } catch {
    return "";
  }
  if (
    u.origin === origin &&
    /^\/pub\/docs\/[a-z0-9-]+\/_ticket$/.test(u.pathname)
  )
    return u.href;
  if (
    u.protocol === "https:" &&
    u.pathname === "/_ticket" &&
    !u.username &&
    !u.password
  )
    return u.href;
  return "";
}

/** The sign-in page to go back to after signing in, once: only this
 * instance's own page. */
export function takeSiteSignInReturn(): string {
  const back = sessionStorage.getItem(siteSignInReturnKey) ?? "";
  sessionStorage.removeItem(siteSignInReturnKey);
  return back.startsWith(location.origin + "/site-sign-in?") ? back : "";
}
