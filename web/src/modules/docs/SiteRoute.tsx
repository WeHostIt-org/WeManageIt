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

export type SiteRouter = {
  id: string;
  name: string;
  label: string;
  /** What the plugin can do in front of the site. */
  caches?: boolean;
  protects?: boolean;
};

export type SiteRouting = {
  via: string;
  target: string;
  /** The provider keeps copies of pages and files; clears them on change. */
  cache?: boolean;
  /** The provider checks for bots and limits requests. */
  protect?: boolean;
  purgedAt?: string | null;
  purgeError?: string;
  defaultTarget: string;
  state: "none" | "applying" | "made" | "failed" | "waiting";
  host: string;
  note: string;
  error: string;
  at: string | null;
  routers: SiteRouter[];
  version: number;
  notice?: string;
};

const routeLabels =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/;
const ipv4 = /^\d{1,3}(\.\d{1,3}){3}$/;

/** routeTargetProblem says what is wrong with a target, or "", as Core
 * checks it: empty uses Core's public address (defaultTarget), when it
 * has one. */
export function routeTargetProblem(
  target: string,
  defaultTarget = "",
  siteHost = "",
): string {
  const t = target.trim().replace(/\/$/, "");
  if (!t)
    return defaultTarget
      ? ""
      : "Give the address the route sends readers to: WeManageIt has no public address set.";
  const raw = t.match(/^(https?):\/\/([^/?#]*)(.*)$/i);
  if (!raw)
    return "Give an http or https address, such as https://wmi.example.com.";
  if (raw[3] !== "")
    return "Give the address without a path, such as https://wmi.example.com.";
  const authority = raw[2];
  if (authority.includes("@"))
    return "Give an http or https address, such as https://wmi.example.com.";
  const m = authority.match(/^(\[[0-9a-fA-F:.]+\]|[^:]*)(?::(.*))?$/);
  const host = (m?.[1] ?? "").toLowerCase();
  const port = m?.[2];
  if (port !== undefined) {
    const n = Number(port);
    if (!/^[1-9]\d{0,4}$/.test(port) || n > 65535)
      return "The port is a number from 1 to 65535.";
  }
  const isIP = host.startsWith("[") || ipv4.test(host);
  if (!isIP && (host.length > 253 || !routeLabels.test(host)))
    return "The host is a name of letters, digits and hyphens, or an IP address.";
  if (siteHost && host === siteHost.toLowerCase())
    return "That is the site's own host name; give WeManageIt's address instead.";
  return "";
}

/** routeStatus is the one line the panel shows about the route. */
export function routeStatus(r: SiteRouting, hostVerified: boolean): string {
  if (!r.via) return "";
  if (r.state === "made" && r.host) return `Route made for ${r.host}.`;
  if (r.state === "failed" || r.state === "waiting") return r.error;
  if (r.state === "applying") return `Making the route for ${r.host}.`;
  if (!hostVerified)
    return "The route is made once the host name is verified and the site is online.";
  return "The route is made in the background within a minute.";
}

/** SiteRoutePanel chooses the plugin connection that routes the site's
 * own host name. It shows nothing to people who may not choose one. */
export function SiteRoutePanel({
  base,
  hostVerified,
  hostname = "",
}: {
  base: string;
  hostVerified: boolean;
  hostname?: string;
}) {
  const [route, setRoute] = useState<SiteRouting | null>(null);
  const [via, setVia] = useState("");
  const [target, setTarget] = useState("");
  const [cache, setCache] = useState(false);
  const [protect, setProtect] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  function take(r: SiteRouting) {
    setRoute(r);
    setVia(r.via);
    setTarget(r.target);
    setCache(!!r.cache);
    setProtect(!!r.protect);
  }
  useEffect(() => {
    api<SiteRouting>(`${base}/route`)
      .then(take)
      .catch(() => setRoute(null));
  }, [base]);
  if (!route) return null;
  const router = route.routers.find((r) => r.id === via);
  async function save() {
    if (!route) return;
    const problem = via
      ? routeTargetProblem(target, route.defaultTarget, hostname)
      : "";
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError("");
    setNotice("");
    try {
      take(
        await api<SiteRouting>(`${base}/route`, "PUT", {
          via,
          target: via ? target.trim() : "",
          cache: !!router?.caches && cache,
          protect: !!router?.protects && protect,
          version: route.version,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function forget() {
    if (!route) return;
    setBusy(true);
    setError("");
    try {
      const r = await api<SiteRouting>(`${base}/route/forget`, "POST", {
        version: route.version,
      });
      take(r);
      setNotice(r.notice ?? "");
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
              hint="This server's address as the proxy or DNS host reaches it, such as https://wmi.example.com. Leave it empty for the server's public address."
            >
              <input
                value={target}
                maxLength={300}
                placeholder={route.defaultTarget}
                onChange={(e) => setTarget(e.target.value)}
              />
            </Field>
          )}
          {router?.caches && (
            <label className="check">
              <input
                type="checkbox"
                checked={cache}
                onChange={(e) => setCache(e.target.checked)}
              />
              Cache the Site at the Provider
            </label>
          )}
          {router?.protects && (
            <label className="check">
              <input
                type="checkbox"
                checked={protect}
                onChange={(e) => setProtect(e.target.checked)}
              />
              Check for Bots and Limit Requests
            </label>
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
          {route.cache && (route.purgeError || route.purgedAt) && (
            <p className="docs-muted">
              {route.purgeError ? (
                `Clearing the provider's copies failed: ${route.purgeError}. They last ten minutes at most.`
              ) : (
                <>
                  Copies cleared <Ago at={route.purgedAt!} />
                </>
              )}
            </p>
          )}
          {notice && (
            <p className="help-text" role="status">
              {notice}
            </p>
          )}
          <div className="docs-site-route-actions">
            <Button onClick={() => void save()} disabled={busy}>
              Save Route
            </Button>
            {route.host && (
              <Button onClick={() => void forget()} disabled={busy}>
                Forget Route
              </Button>
            )}
          </div>
          {route.host && (
            <p className="help-text">
              Forget Route stops WeManageIt keeping the route for {route.host}{" "}
              and clears the choice, for when removing it keeps failing. What
              the plugin made may still exist; remove it there yourself.
            </p>
          )}
        </>
      )}
    </div>
  );
}
