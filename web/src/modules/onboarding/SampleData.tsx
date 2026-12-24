// SEAM: sample data (docs/ONBOARDING.md, "Sample Data"). The sandbox itself
// is another change's: its routes are GET, POST and DELETE /api/sample-data
// and POST /api/sample-data/enter. Until a Core has them, the read below
// fails and the welcome page shows nothing here. When that change arrives
// this switch works as it is; only its API types should move there.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { poll } from "../../lib/poll";
import { ErrorBox } from "../../components/ui";

type Sample = {
  state: "off" | "starting" | "ready" | "failed";
  error?: string;
  unavailable?: string;
};
const states = ["off", "starting", "ready", "failed"];

export default function SampleDataSwitch() {
  const [sample, setSample] = useState<Sample | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const read = () =>
    api<Sample>("/sample-data").then((s) => {
      if (states.includes(s?.state)) setSample(s);
    });
  useEffect(() => {
    void read().catch(() => setSample(null));
  }, []);
  const starting = sample?.state === "starting";
  useEffect(
    () =>
      starting ? poll(() => read().catch(() => undefined), 2000) : undefined,
    [starting],
  );
  if (!sample || sample.unavailable) return null;
  const on = sample.state === "ready" || starting;
  async function run(work: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await work();
      await read();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="ob-sample">
      <button
        type="button"
        role="switch"
        className="ob-switch"
        aria-checked={on}
        aria-labelledby="ob-sample-label"
        disabled={busy || starting}
        onClick={() =>
          void run(() => api("/sample-data", on ? "DELETE" : "POST"))
        }
      />
      <span id="ob-sample-label">
        Explore with sample data (read-only, removable with one click)
      </span>
      {starting && <span role="status">Getting it ready…</span>}
      {sample.state === "ready" && (
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            void run(async () => {
              await api("/sample-data/enter", "POST");
              location.assign("/");
            })
          }
        >
          Open The Sample
        </button>
      )}
      <ErrorBox
        error={
          error ||
          (sample.state === "failed"
            ? sample.error || "The sample data could not be made."
            : "")
        }
      />
    </div>
  );
}
