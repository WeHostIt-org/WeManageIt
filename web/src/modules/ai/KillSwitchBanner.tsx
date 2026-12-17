// The AI kill switch banner (docs/AI.md#kill-switch): on every page, for
// people who can use AI, while the kill switch is on. Same notice pattern
// as the change freeze banner; the state is written out in words.
import { useCallback, useEffect, useState } from "react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { StateIcon } from "../../components/ui";
import "./ai.css";

type Status = {
  killSwitch: boolean;
  killReason: string;
  killBy: string;
  canUse: boolean;
};

/** aiStatusChanged tells the banner the kill switch changed here, so the
 * person who changed it sees the banner at once; others hear of it through
 * live updates. */
export const aiStatusEvent = "wmi:ai-status";
export function aiStatusChanged() {
  window.dispatchEvent(new Event(aiStatusEvent));
}

/** killSwitchText is the banner's sentence. */
export function killSwitchText(s: Pick<Status, "killReason" | "killBy">) {
  return (
    "All AI calls, Flows' AI nodes included, and AI access over MCP are stopped" +
    (s.killBy ? ` by ${s.killBy}` : "") +
    (s.killReason ? `: ${s.killReason}` : ".")
  );
}

export function KillSwitchBanner({
  admin,
  policyHash,
}: {
  admin: boolean;
  policyHash: string;
}) {
  const [s, setS] = useState<Status | null>(null);
  const load = useCallback(
    () =>
      api<Status>("/ai/status")
        .then(setS)
        .catch(() => setS(null)),
    [],
  );
  useEffect(() => {
    void load();
    const again = () => void load();
    window.addEventListener(aiStatusEvent, again);
    return () => window.removeEventListener(aiStatusEvent, again);
  }, [load]);
  useLive(["api:/ai"], load);
  if (!s?.killSwitch || !(s.canUse || admin)) return null;
  return (
    <div className="notice ai-banner state-surface state-bad" role="status">
      <StateIcon state="bad" />
      <span>
        <strong>AI kill switch is on.</strong> {killSwitchText(s)}
      </span>
      {admin && <a href={policyHash}>Open AI Policy</a>}
    </div>
  );
}
