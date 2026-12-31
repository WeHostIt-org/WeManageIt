import { useEffect, useState } from "react";
import type { Role } from "../../lib/api";
import { routeEvent } from "../../lib/workroute";
import { copyHash, type WorkspaceArea } from "../../lib/workspaces";
import IncidentPage from "./IncidentPage";
import { IncidentList } from "./Incidents";
import { incidentFromLocation } from "./model";
import "./incidents.css";

export { IncidentsOverview, IncidentList } from "./Incidents";
export { OnCall, EscalationPolicies } from "./OnCall";
export {
  IncidentIntegrations,
  IncidentReports,
  IncidentRules,
  IncidentSettings,
  MyOnCall,
} from "./Manage";

// IncidentsRoute shows one incident (#incident/<number>/<tab>) over the
// list, following the address as it changes. area is the workspace whose own
// tab this is.
export function IncidentsRoute({
  role,
  area,
}: {
  role: Role;
  area?: WorkspaceArea;
}) {
  const [at, setAt] = useState(incidentFromLocation());
  useEffect(() => {
    const update = () => setAt(incidentFromLocation());
    addEventListener("hashchange", update);
    addEventListener("popstate", update);
    addEventListener(routeEvent, update);
    return () => {
      removeEventListener("hashchange", update);
      removeEventListener("popstate", update);
      removeEventListener(routeEvent, update);
    };
  }, []);
  return at ? (
    <IncidentPage
      number={at.number}
      tab={at.tab}
      list={area ? copyHash(area, "Incidents") : "#Incidents"}
    />
  ) : (
    <IncidentList role={role} area={area} />
  );
}
