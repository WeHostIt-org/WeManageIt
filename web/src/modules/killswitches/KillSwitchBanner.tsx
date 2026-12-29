// The kill switch banner (docs/KILL-SWITCHES.md): on every page while AI,
// automations or agent jobs are stopped, so nobody wonders why their work
// is refused. Same notice pattern as the change freeze banner.
import { useCallback, useEffect, useState } from "react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { bannerText, type Status } from "./model";
import "./killswitches.css";

const changed = "wmi:kill-switches";

/** killSwitchesChanged tells the banner a switch changed here, so the
 * person who changed it sees it at once; others hear through live updates. */
export function killSwitchesChanged() {
  window.dispatchEvent(new Event(changed));
}

export function KillSwitchBanner({
  admin,
  pageHref,
}: {
  admin: boolean;
  pageHref: string;
}) {
  const [s, setS] = useState<Status | null>(null);
  const load = useCallback(
    () =>
      api<Status>("/kill-switches/status")
        .then(setS)
        .catch(() => setS(null)),
    [],
  );
  useEffect(() => {
    void load();
    const again = () => void load();
    window.addEventListener(changed, again);
    return () => window.removeEventListener(changed, again);
  }, [load]);
  useLive(["api:/kill-switches", "api:/ai"], load);
  if (!s?.stopped.length) return null;
  const text = bannerText(s);
  return (
    <div className="error kill-banner state-surface state-bad" role="status">
      <span>
        <strong>{text.title}</strong> {text.body}
      </span>
      {admin && <a href={pageHref}>Open Kill Switches</a>}
    </div>
  );
}
