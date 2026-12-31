// Whether the panels show a tenant's own bot, which reaches only that
// tenant's servers: no alerts, incidents, groups, websites or Stacks
// (docs/CHATOPS.md, Inside a Tenant).
import { createContext, useContext } from "react";

export const InTenant = createContext(false);
export const useInTenant = () => useContext(InTenant);
