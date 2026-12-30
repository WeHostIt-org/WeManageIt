import { createContext } from "react";

/** InTenant says a module's page is shown inside a tenant, where what works
 * with the platform's own modules does not exist (docs/TENANCY.md, "Open
 * and closed modules"). */
export const InTenant = createContext(false);
