import { useState } from "react";
import { api, message, type User } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { forgetDesktopRequest, loopback } from "./handoff";

const systems: Record<string, string> = {
  windows: "Windows",
  macos: "macOS",
  linux: "Linux",
};
const roles: Record<string, string> = {
  admin: "Administrator",
  operator: "Operator",
  viewer: "Viewer",
};

/** DesktopAuthorize is the browser's half of signing in to WeManageIt
 * Desktop (and of confirming it's you for it): the person checks the code
 * matches the app's and allows it. The page only ever sends the browser
 * back to the app's own address on this computer. */
export default function DesktopAuthorize({
  user,
  request,
}: {
  user: User;
  request: URLSearchParams;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [done, setDone] = useState("");
  const stepUp = request.get("purpose") === "step-up";
  const userCode = request.get("user_code") ?? "";
  const device = (request.get("device") ?? "").slice(0, 80);
  const system = systems[request.get("os") ?? ""] ?? "";
  const redirect = loopback(request.get("redirect_uri") ?? "");
  const valid = stepUp
    ? !!request.get("handoff")
    : !!redirect &&
      request.get("code_challenge_method") === "S256" &&
      !!request.get("code_challenge") &&
      !!request.get("state");

  function finish(text: string, to?: string) {
    forgetDesktopRequest();
    setDone(text);
    if (to) location.assign(to);
  }

  async function allow() {
    setBusy(true);
    setError("");
    try {
      const r = stepUp
        ? await api<{ redirect: string }>(
            "/auth/desktop/step-up/approve",
            "POST",
            { handoff: request.get("handoff") },
          )
        : await api<{ redirect: string }>("/auth/desktop/approve", "POST", {
            redirectUri: request.get("redirect_uri"),
            codeChallenge: request.get("code_challenge"),
            codeChallengeMethod: request.get("code_challenge_method"),
            state: request.get("state"),
            device,
            os: request.get("os") ?? "",
          });
      // Core answers with the app's loopback address; check it anyway.
      const to = loopback(r.redirect.split("?")[0]) ? r.redirect : undefined;
      finish(
        stepUp
          ? "Confirmed. Return to WeManageIt Desktop; you can close this tab."
          : "WeManageIt Desktop is signed in. Return to the app; you can close this tab.",
        to,
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }

  function deny() {
    // The app stops waiting when it hears the answer.
    let to: string | undefined;
    if (redirect && !stepUp) {
      const u = new URL(redirect);
      u.searchParams.set("error", "access_denied");
      u.searchParams.set("state", request.get("state") ?? "");
      to = u.toString();
    }
    finish("Nothing was shared with the app. You can close this tab.", to);
  }

  return (
    <main className="approval-page desktop-authorize">
      <div className="brand">
        <span>
          We<span className="brand-manage">Manage</span>
          <span className="brand-it">It</span>
        </span>
      </div>
      <section className="panel">
        <h1>
          {stepUp
            ? "Confirm It's You for WeManageIt Desktop"
            : "Allow WeManageIt Desktop?"}
        </h1>
        {done ? (
          <p role="status">{done}</p>
        ) : !valid ? (
          <p>
            This link is incomplete or has expired. Start again from WeManageIt
            Desktop.
          </p>
        ) : (
          <>
            <p>
              Signed in as <strong>{user.username}</strong>.{" "}
              {stepUp ? (
                "WeManageIt Desktop asks you to confirm it's you before it continues."
              ) : (
                <>
                  The desktop app
                  {device && (
                    <>
                      {" "}
                      on{" "}
                      <strong>
                        {device}
                        {system && ` (${system})`}
                      </strong>
                    </>
                  )}{" "}
                  asks to use your account.
                </>
              )}
            </p>
            {/^[A-Z0-9]{3}-[A-Z0-9]{3}$/.test(userCode) && (
              <div
                className="desktop-code"
                aria-label={"Code shown in the app: " + userCode}
              >
                <span>Code shown in the app</span>
                <code>{userCode}</code>
              </div>
            )}
            {!stepUp && (
              <ul>
                <li>
                  It gets a session like this browser's, with your role (
                  {roles[user.role] ?? user.role}).
                </li>
                <li>
                  It appears under Account &amp; Security → Sessions, where you
                  can sign it out.
                </li>
                <li>It lasts as long as your sessions' policy allows.</li>
              </ul>
            )}
            <p className="description">
              Only continue if you started this from WeManageIt Desktop on your
              own computer{userCode ? " and the code matches" : ""}.
            </p>
            <ErrorBox error={error} />
            <div className="form-actions">
              <button
                className="primary"
                disabled={busy}
                onClick={() => void allow()}
              >
                {stepUp ? "Confirm" : "Allow"}
              </button>
              <button disabled={busy} onClick={deny}>
                {stepUp ? "Cancel" : "Deny"}
              </button>
            </div>
          </>
        )}
      </section>
    </main>
  );
}
