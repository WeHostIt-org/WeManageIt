import { useEffect, useState } from "react";
import { api } from "../../../lib/api";

/** Warns, where bans without an Approval are turned on, that the Never Ban
 * list is empty: a run has no address of its own to protect. */
export function NeverBanNotice() {
  const [empty, setEmpty] = useState(false);
  useEffect(() => {
    let live = true;
    api<{ neverBan: string[] | null }>("/intrusion")
      .then((o) => live && setEmpty(!o.neverBan?.length))
      .catch(() => {
        // The list cannot be read here; the node's reference says the same.
      });
    return () => {
      live = false;
    };
  }, []);
  if (!empty) return null;
  return (
    <div className="notice" role="status">
      The Never Ban list is empty, so this node could ban your own networks. A
      Flow has no address of its own to protect: add yours to the list under
      Intrusion Protection first.
    </div>
  );
}
