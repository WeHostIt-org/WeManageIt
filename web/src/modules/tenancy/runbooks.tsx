// The tenant's own Runbooks: guides with instructions, checks and inputs
// (docs/RUNBOOKS.md, "Inside a Tenant").
import { InTenant } from "../../lib/in-tenant";
import Runbooks, { MayWrite } from "../runbooks/Runbooks";

export default function TenantRunbooks({ write }: { write: boolean }) {
  return (
    <InTenant.Provider value={true}>
      <MayWrite.Provider value={write}>
        <div className="tenancy-module tenancy-runbooks">
          <Runbooks />
        </div>
      </MayWrite.Provider>
    </InTenant.Provider>
  );
}
