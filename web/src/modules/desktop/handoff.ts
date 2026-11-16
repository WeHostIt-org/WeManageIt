// WeManageIt Desktop opens /desktop/authorize in the system browser to sign
// in (or to confirm it's the person). The sign-in page drops the query
// string, and single sign-on comes back to "/", so the request is kept in
// this tab's session storage until it is answered, for ten minutes at most.

const key = "wmi-desktop-authorize";
const life = 10 * 60 * 1000;

/** rememberDesktopRequest keeps the request this tab was opened with. */
export function rememberDesktopRequest() {
  if (location.pathname !== "/desktop/authorize" || !location.search) return;
  try {
    sessionStorage.setItem(
      key,
      JSON.stringify({ search: location.search, at: Date.now() }),
    );
  } catch {
    // Without storage the request survives only a sign-in on this page.
  }
}

/** pendingDesktopRequest is the request still waiting in this tab, if any. */
export function pendingDesktopRequest(): URLSearchParams | null {
  if (location.pathname === "/desktop/authorize" && location.search)
    return new URLSearchParams(location.search);
  try {
    const saved = JSON.parse(sessionStorage.getItem(key) ?? "null") as {
      search: string;
      at: number;
    } | null;
    if (saved && Date.now() - saved.at < life)
      return new URLSearchParams(saved.search);
  } catch {
    // Unreadable storage holds no request.
  }
  return null;
}

/** forgetDesktopRequest drops the request once it is answered. */
export function forgetDesktopRequest() {
  try {
    sessionStorage.removeItem(key);
  } catch {
    // Nothing to forget.
  }
}

/** loopback accepts only the app's own address on this computer, so the
 * page never sends anyone elsewhere. */
export function loopback(uri: string): URL | null {
  try {
    const u = new URL(uri);
    const port = Number(u.port);
    if (
      u.protocol === "http:" &&
      (u.hostname === "127.0.0.1" || u.hostname === "[::1]") &&
      u.pathname === "/callback" &&
      !u.search &&
      !u.hash &&
      !u.username &&
      port >= 1024 &&
      port <= 65535
    )
      return u;
  } catch {
    // Not a URL.
  }
  return null;
}
