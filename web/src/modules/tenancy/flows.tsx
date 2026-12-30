// The tenant's own Flows, made in the Builder of the nodes that work there
// (docs/FLOWS.md, "Inside a Tenant").
import { InTenant } from "../../lib/in-tenant";
import Flows from "../flows/Flows";

export default function TenantFlows({ write }: { write: boolean }) {
  return (
    <InTenant.Provider value={true}>
      <div className="tenancy-module tenancy-flows">
        <Flows canCreate={write} />
      </div>
    </InTenant.Provider>
  );
}
