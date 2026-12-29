import { ListState } from "../../components/ListState";
import { Facts, Panel } from "../../components/workspace";
import { serves, useEdition } from "../../lib/edition";
import { useList } from "../../lib/liststate";
import {
  items,
  matchingSite,
  newRoute,
  routeHash,
  type Report,
  type SiteList,
} from "../webanalytics/model";
import type { Site } from "./Sites";

/** Visits shows what Web Analytics counted for a website, found by its
 * domains, to those who may read it. */
export default function Visits({ site }: { site: Site }) {
  const edition = useEdition();
  if (!serves(edition, "webanalytics") || !site.domains.length) return null;
  return <Counted site={site} />;
}

function Counted({ site }: { site: Site }) {
  const read = useList<SiteList>("/web-analytics/sites");
  const found = read.data && matchingSite(read.data.sites, site.domains);
  // Members of a website need not have the right to see its visits.
  if (!read.data || (!found && !read.data.manage)) return null;
  return (
    <Panel
      title="Visits"
      meta={found ? "Last 30 days" : undefined}
      action={
        <a
          className="button"
          href={routeHash({ ...newRoute, site: found?.id ?? "" })}
        >
          Open Web Analytics
        </a>
      }
    >
      {found ? (
        <Numbers id={found.id} />
      ) : (
        <p className="muted">
          Visits are not counted yet. Add {site.domains[0]} to a site in Web
          Analytics to see them here.
        </p>
      )}
    </Panel>
  );
}

function Numbers({ id }: { id: string }) {
  const read = useList<Report>(`/web-analytics/sites/${id}/report?days=30`, {
    isEmpty: () => false,
  });
  return (
    <ListState read={read} loading="Loading the visits…" empty={null}>
      {read.data && (
        <Facts
          items={items(read.data).map((i) => [
            i.label,
            i.detail ? `${i.value} (${i.detail.toLowerCase()})` : i.value,
          ])}
        />
      )}
    </ListState>
  );
}
