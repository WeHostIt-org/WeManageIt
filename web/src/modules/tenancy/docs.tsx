// The tenant's own Docs: the workspace's pages, without what reads the
// platform's modules (docs/DOCS-WORKSPACE.md, "Docs Inside a Tenant").
import { useState } from "react";
import type { User } from "../../lib/api";
import { DocsSettingsPage, DocsTrash } from "../docs/Admin";
import Spaces from "../docs/Spaces";
import { InTenant } from "../../lib/in-tenant";

type View = "spaces" | "trash" | "settings";

export default function TenantDocs({
  user,
  manage,
}: {
  user: User;
  manage: boolean;
}) {
  const [view, setView] = useState<View>("spaces");
  const views: [View, string][] = [
    ["spaces", "Spaces"],
    ["trash", "Trash"],
    ...(manage ? [["settings", "Settings"] as [View, string]] : []),
  ];
  return (
    <InTenant.Provider value={true}>
      <div className="tenancy-docs tenancy-module">
        <div
          className="segmented tenancy-docs-views"
          role="group"
          aria-label="Docs"
        >
          {views.map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-pressed={view === id}
              onClick={() => setView(id)}
            >
              {label}
            </button>
          ))}
        </div>
        {view === "spaces" && <Spaces user={user} />}
        {view === "trash" && <DocsTrash />}
        {view === "settings" && <DocsSettingsPage />}
      </div>
    </InTenant.Provider>
  );
}
