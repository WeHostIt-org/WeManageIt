// WMI-2308: Route Through. A plugin that contributes siteRoute (plugin API
// 17) makes the reverse proxy route or DNS record for a site's own host
// name once it is verified, and takes it away when the site stops serving
// it. Only administrators see it: the route is made at a connection of
// the whole instance.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field } from "../../components/ui";
import { Ago } from "../../components/workspace";

export type SiteRouter = { id: string; name: string; label: string };

export type SiteRouting = {
  via: string;
  target: string;
  defaultTarget: string;
  state: "none" | "made" | "failed";
  host: string;
  note: string;
  error: string;
  at: string | null;
  routers: SiteRouter[];
  version: number;
};

/** routeTargetProblem says what is wrong with a target, or "". */
export function routeTargetProblem(target: string): string {
  const t = target.trim().replace(/\/$/, "");
  if (!t) return "Give the address the route sends readers to.";
  let u: URL;
  try {
    u = new URL(t);
  } catch {
    return "Give an http or https address, such as https://wmi.example.com.";
  }
  if ((u.protocol !== "https:" && u.protocol !== "http:") || !u.hostname)
    return "Give an http or https address, such as https://wmi.example.com.";
  if (u.username || u.password || u.search || u.hash || u.pathname !== "/")
    return "Give the address without a path, such as https://wmi.example.com.";
  return "";
}

/** routeStatus is the one line the panel shows about the route. */
export function routeStatus(r: SiteRouting, hostVerified: boolean): string {
  if (!r.via) return "";
  if (r.state === "made" && r.host) return `Route made for ${r.host}.`;
  if (r.state === "failed") return r.error;
  if (!hostVerified)
    return "The route is made once the host name is verified and the site is online.";
  return "The route is made in the background within a minute.";
}

/** SiteRoutePanel chooses the plugin connection that routes the site's
 * own host name. It shows nothing to people who may not choose one. */
export function SiteRoutePanel({
  base,
  hostVerified,
}: {
  base: string;
  hostVerified: boolean;
}) {
  const [route, setRoute] = useState<SiteRouting | null>(null);
  const [via, setVia] = useState("");
  const [target, setTarget] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  function take(r: SiteRouting) {
    setRoute(r);
    setVia(r.via);
    setTarget(r.target || r.defaultTarget || window.location.origin);
  }
  useEffect(() => {
    api<SiteRouting>(`${base}/route`)
      .then(take)
      .catch(() => setRoute(null));
  }, [base]);
  if (!route) return null;
  async function save() {
    if (!route) return;
    const problem = via ? routeTargetProblem(target) : "";
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError("");
    try {
      take(
        await api<SiteRouting>(`${base}/route`, "PUT", {
          via,
          target: via ? target.trim() : "",
          version: route.version,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const status = routeStatus(route, hostVerified);
  return (
    <div className="docs-site-route">
      <ErrorBox error={error} />
      {route.routers.length === 0 && !route.via ? (
        <p className="help-text">
          Install and set up a plugin that can route a site&apos;s host name,
          such as one for your reverse proxy or DNS host, to have WeManageIt
          make the route for you.
        </p>
      ) : (
        <>
          <Field
            label="Route Through"
            hint="WeManageIt makes the route once the name is verified and takes it away when the site stops serving it."
          >
            <select value={via} onChange={(e) => setVia(e.target.value)}>
              <option value="">Nothing, I Make the Route Myself</option>
              {route.routers.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}: {r.label}
                </option>
              ))}
            </select>
          </Field>
          {via && (
            <Field
              label="Send Readers To"
              hint="This server's address as the proxy or DNS host reaches it, such as https://wmi.example.com."
            >
              <input
                value={target}
                maxLength={300}
                onChange={(e) => setTarget(e.target.value)}
              />
            </Field>
          )}
          {status && (
            <p className="docs-muted">
              {status}
              {route.at && (
                <>
                  {" "}
                  <Ago at={route.at} />
                </>
              )}
            </p>
          )}
          {route.state === "made" && route.note && (
            <p className="docs-muted">{route.note}</p>
          )}
          <Button onClick={() => void save()} disabled={busy}>
            Save Route
          </Button>
        </>
      )}
    </div>
  );
}
