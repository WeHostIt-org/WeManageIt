import { useEffect, useState } from "react";
import { DatabaseBackup } from "lucide-react";
import { api } from "../../../lib/api";
import { pluginHash } from "../../../lib/workspaces";

type Legacy = {
  plugin: string;
  rows: number;
  installed: boolean;
  connections: number;
};

const PBS = "wemanageit.pbs";

// LegacyNotice says where Proxmox Backup Server went: it moved out of Core
// into its plugin, and servers saved before wait for it. Once the plugin
// is installed it links to the plugin's page instead.
export function LegacyNotice() {
  const [pbs, setPbs] = useState<Legacy | null>(null);
  useEffect(() => {
    void api<Legacy[]>("/plugins/legacy")
      .then((all) => setPbs(all.find((l) => l.plugin === PBS) ?? null))
      .catch(() => setPbs(null));
  }, []);
  if (!pbs) return null;
  const n = pbs.rows;
  if (pbs.installed)
    return (
      <aside className="bk-legacy" aria-label="Proxmox Backup Server">
        <DatabaseBackup size={18} aria-hidden="true" />
        <p>
          <strong>Proxmox Backup Server has its own page now.</strong> The
          plugin has {pbs.connections} connection
          {pbs.connections === 1 ? "" : "s"}, including the server
          {n === 1 ? "" : "s"} saved here before.
        </p>
        <a className="text-button" href={pluginHash(PBS)}>
          Open Proxmox Backup Server
        </a>
      </aside>
    );
  return (
    <aside className="bk-legacy waiting" aria-label="Proxmox Backup Server">
      <DatabaseBackup size={18} aria-hidden="true" />
      <p>
        <strong>
          {n} Proxmox Backup Server{n === 1 ? " waits" : "s wait"} for the
          plugin.
        </strong>{" "}
        Proxmox Backup Server moved out of WeManageIt into the official Proxmox
        Backup Server plugin. Nothing was deleted:{" "}
        {n === 1
          ? "the server's address, token and pinned fingerprint are kept, and installing the plugin carries it over as a read-only connection."
          : "each server's address, token and pinned fingerprint are kept, and installing the plugin carries them over as read-only connections."}
      </p>
      <a className="text-button" href="#Marketplace">
        Install from Marketplace
      </a>
    </aside>
  );
}
