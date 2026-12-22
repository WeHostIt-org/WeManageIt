import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useRef, useState } from "react";
import { ExternalLink, Plus } from "lucide-react";
import { Empty, ErrorBox } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import DesignEditor from "./DesignEditor";
import PageEditor from "./PageEditor";
import {
  pageHash,
  pageRouteFromLocation,
  pageViewFromLocation,
  publicPath,
  type Monitor,
  type PageView,
  type StatusPage,
} from "./model";
import { OpenView } from "../../lib/pagewidth";

const listHash = "#" + encodeURIComponent("Status pages");

// usePageRoute follows #page/<id> and #page/<id>/design links; the list
// stays mounted underneath, and the page editor under its design editor,
// so Back returns to each as it was.
export function usePageRoute() {
  const [route, setRoute] = useState(pageRouteFromLocation);
  const [view, setView] = useState(pageViewFromLocation);
  const scroll = useRef(0);
  useEffect(() => {
    const follow = () => {
      setRoute(pageRouteFromLocation());
      setView(pageViewFromLocation());
    };
    addEventListener("popstate", follow);
    addEventListener("hashchange", follow);
    return () => {
      removeEventListener("popstate", follow);
      removeEventListener("hashchange", follow);
    };
  }, []);
  const open = useCallback(
    (id: string | null, replace = false, next: PageView = "edit") => {
      const hash = id ? pageHash(id, next) : listHash;
      if (location.hash !== hash)
        history[replace ? "replaceState" : "pushState"](null, "", hash);
      setRoute(pageRouteFromLocation());
      setView(pageViewFromLocation());
      if (id) window.scrollTo(0, 0);
    },
    [],
  );
  // Coming back from the design editor restores the page editor's scroll.
  useEffect(() => {
    if (view === "design") return;
    const y = scroll.current;
    scroll.current = 0;
    if (y) requestAnimationFrame(() => window.scrollTo(0, y));
  }, [view]);
  const openDesign = useCallback(
    (id: string) => {
      scroll.current = window.scrollY;
      open(id, false, "design");
    },
    [open],
  );
  return [route, open, view, openDesign] as const;
}

// fetchPages reads every status page with its groups; the list endpoint
// leaves groups out, so each page is read on its own.
export async function fetchPages(): Promise<StatusPage[]> {
  const list = await api<StatusPage[]>("/uptime/pages");
  const full = await Promise.allSettled(
    list.map((p) => api<StatusPage>("/uptime/pages/" + p.id)),
  );
  return list.map((p, i) => {
    const r = full[i];
    return r.status === "fulfilled" ? r.value : { ...p, groups: [] };
  });
}

// The list carries a count; a page read in full counts its groups.
const monitorCount = (p: StatusPage) =>
  p.groups.length > 0
    ? new Set(p.groups.flatMap((g) => g.monitors.map((m) => m.monitorId))).size
    : (p.monitorCount ?? 0);

export default function StatusPages({ role }: { role: Role }) {
  const [pages, setPages] = useState<StatusPage[] | null>(null);
  // Pages whose groups could not be read, so their count is unknown.
  const [unread, setUnread] = useState<Set<string>>(new Set());
  const [monitors, setMonitors] = useState<Monitor[]>([]);
  const [error, setError] = useState("");
  const [route, open, view, openDesign] = usePageRoute();
  const designing = !!route && route !== "new" && view === "design";
  const admin = allows(role, "admin");

  const load = useCallback(() => {
    api<StatusPage[]>("/uptime/pages")
      .then((list) => {
        setUnread(new Set());
        setPages(list);
        setError("");
      })
      .catch((e) => setError(message(e)));
    api<Monitor[]>("/uptime/monitors")
      .then(setMonitors)
      .catch(() => {});
  }, []);
  useEffect(load, [load]);

  const newButton = admin && (
    <button type="button" className="primary" onClick={() => open("new")}>
      <Plus size={16} aria-hidden="true" /> New Status Page
    </button>
  );
  return (
    <>
      {route && (
        <PageEditor
          key={route}
          id={route}
          role={role}
          monitors={monitors}
          onOpen={(id) => open(id, true)}
          onClose={() => open(null)}
          onChanged={load}
          onDesign={() => openDesign(route)}
          hidden={designing}
        />
      )}
      {designing && <OpenView name="Status pages/Design" />}
      {designing && (
        <DesignEditor
          key={route + "/design"}
          id={route}
          role={role}
          onList={() => open(null)}
          onBack={() => open(route)}
        />
      )}
      <div className="workspace-page st-page" hidden={!!route}>
        <ResourceHeader
          title="Status Pages"
          meta={
            // While loading, the table's placeholder says so (role status).
            pages
              ? `${pages.length} pages · ${pages.filter((p) => p.published).length} published`
              : undefined
          }
          actions={newButton}
        />
        <ErrorBox error={error} />
        {pages && pages.length === 0 ? (
          <Empty title="No Status Pages Yet" action={newButton}>
            A public page of monitors in groups, with incidents.
          </Empty>
        ) : (
          <Panel title="All Status Pages" flush>
            <div className="table-scroll">
              <table className="st-table">
                <thead>
                  <tr>
                    <th scope="col">Page</th>
                    <th scope="col">Address</th>
                    <th scope="col">State</th>
                    <th scope="col" className="num">
                      Monitors
                    </th>
                    <th scope="col">Updated</th>
                  </tr>
                </thead>
                <tbody>
                  {!pages && (
                    <tr>
                      <td colSpan={5} className="st-quiet">
                        <LoadingPlaceholder
                          label="Loading status pages…"
                          rows={3}
                          columns={5}
                          inset
                        />
                      </td>
                    </tr>
                  )}
                  {pages?.map((p) => (
                    <tr key={p.id}>
                      <th scope="row">
                        <a
                          className="row-link"
                          href={pageHash(p.id)}
                          onClick={(e) => {
                            e.preventDefault();
                            open(p.id);
                          }}
                        >
                          {p.title}
                        </a>
                        {p.name !== p.title && (
                          <small className="st-target">{p.name}</small>
                        )}
                      </th>
                      <td>
                        <span className="st-address">
                          <code>{publicPath(p.slug)}</code>
                          {p.published && (
                            <a
                              className="button"
                              href={publicPath(p.slug)}
                              target="_blank"
                              rel="noopener"
                            >
                              Open
                              <ExternalLink size={14} aria-hidden="true" />
                              <span className="sr-only">
                                {" "}
                                {p.title} in a new tab
                              </span>
                            </a>
                          )}
                        </span>
                      </td>
                      <td>
                        {p.published ? (
                          <Status tone="good">Published</Status>
                        ) : (
                          <Status tone="neutral">Draft</Status>
                        )}
                      </td>
                      <td className="num">
                        {unread.has(p.id) ? "Unknown" : monitorCount(p)}
                      </td>
                      <td>
                        <Ago at={p.updatedAt} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
      </div>
    </>
  );
}
