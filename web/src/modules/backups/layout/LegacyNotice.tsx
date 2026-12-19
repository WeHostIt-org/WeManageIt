import { useEffect, useState } from "react";
import { DatabaseBackup } from "lucide-react";
import { api } from "../../../lib/api";
import type { PBSMigration } from "../../proxmox/pbs/model";

// LegacyNotice says where Proxmox Backup Server is: built into Core again,
// on its own page. Servers saved by the retired plugin or the earlier
// built-in page are carried over there; while some wait, it says so.
export function LegacyNotice() {
  const [m, setM] = useState<PBSMigration | null>(null);
  useEffect(() => {
    void api<PBSMigration>("/proxmox-pbs-migration")
      .then(setM)
      .catch(() => setM(null));
  }, []);
  if (!m || (m.waiting === 0 && !m.pluginInstalled)) return null;
  const n = m.waiting;
  return (
    <aside
      className={"bk-legacy" + (n ? " waiting" : "")}
      aria-label="Proxmox Backup Server"
    >
      <DatabaseBackup size={18} aria-hidden="true" />
      <p>
        <strong>Proxmox Backup Server is built in again.</strong>{" "}
        {n
          ? `${n} server${n === 1 ? " waits" : "s wait"} to be carried over; nothing was deleted.`
          : "Everything the plugin had is carried over; you can remove the plugin."}
      </p>
      <a className="button" href="#Proxmox Backup Server">
        Open Proxmox Backup Server
      </a>
    </aside>
  );
}
