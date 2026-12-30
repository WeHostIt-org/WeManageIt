// The plugins a tenant's provider turned on for it (docs/PLUGINS.md,
// "Plugins inside tenants"): a list, and each plugin's own page with the
// tenant's connections or the parts of a shared one it was given.
import { useCallback, useEffect, useState } from "react";
import { ChevronRight, Plug } from "lucide-react";
import { api, message } from "../../lib/api";
import { InTenant } from "../../lib/in-tenant";
import { ErrorBox } from "../../components/ui";
import PluginWorkspace from "../marketplace/PluginWorkspace";
import { lucideIcon } from "../flows/builder/icons";
import { pluginPath, pluginsOfTenant } from "../marketplace/parts";

pluginsOfTenant();

type TenantPlugin = {
  id: string;
  name: string;
  summary: string;
  icon: string;
  mode: "instanced" | "scoped";
  connections: number;
  scopes?: string;
};

/** The open plugin and its tab: #tenant/plugins?plugin=<id>&tab=<tab>. */
function opened() {
  const at = location.hash.indexOf("?");
  const q = new URLSearchParams(at < 0 ? "" : location.hash.slice(at + 1));
  return { id: q.get("plugin") ?? "", tab: q.get("tab") ?? "" };
}

/** What a tenant has of a plugin, in words. */
export function has(p: Pick<TenantPlugin, "mode" | "connections" | "scopes">) {
  if (p.mode === "scoped")
    return p.connections === 0
      ? "Nothing given to you yet"
      : `${p.scopes || "Shared by your provider"}: ${p.connections}`;
  if (p.connections === 0) return "Not connected";
  return `${p.connections} connection${p.connections === 1 ? "" : "s"}`;
}

export default function TenantPlugins() {
  const [open, setOpen] = useState(opened),
    [list, setList] = useState<TenantPlugin[] | null>(null),
    [error, setError] = useState("");
  const go = (id: string, tab = "") => {
    const q = new URLSearchParams();
    if (id) q.set("plugin", id);
    if (tab) q.set("tab", tab);
    history.pushState(null, "", "#tenant/plugins" + (id ? "?" + q : ""));
    setOpen({ id, tab });
  };
  useEffect(() => {
    const on = () => setOpen(opened());
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const load = useCallback(() => {
    api<TenantPlugin[]>("/tenant/plugins")
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!open.id) load();
  }, [open.id, load]);
  if (open.id)
    return (
      <InTenant.Provider value={true}>
        <div className="tenancy-module">
          <PluginWorkspace
            key={open.id}
            id={open.id}
            tab={open.tab}
            onTab={(tab) => go(open.id, tab)}
            onMarketplace={() => go("")}
          />
        </div>
      </InTenant.Provider>
    );
  return (
    <section className="panel tenancy-panel" aria-label="Plugins">
      <ErrorBox error={error} />
      {!list ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : list.length === 0 ? (
        <p>
          Your provider has not turned on any plugin for your tenant. Plugins
          add pages for the services you use, such as your DNS or your status
          checks.
        </p>
      ) : (
        <ul className="tenancy-plugins">
          {list.map((p) => {
            const Named = lucideIcon(p.icon) ?? Plug;
            return (
              <li key={p.id}>
                <button type="button" onClick={() => go(p.id)}>
                  <span className="tenancy-plugin-mark" aria-hidden="true">
                    {p.icon?.endsWith(".svg") ? (
                      <img
                        src={`/api${pluginPath(p.id)}/icons/${p.icon}`}
                        alt=""
                      />
                    ) : (
                      <Named size={20} />
                    )}
                  </span>
                  <span className="tenancy-plugin-words">
                    <strong>{p.name}</strong>
                    <span>{p.summary}</span>
                  </span>
                  <span className="muted">{has(p)}</span>
                  <ChevronRight size={16} aria-hidden="true" />
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
