import { useCallback, useEffect, useState } from "react";
import { FlaskConical } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { poll } from "../../lib/poll";

export type SampleState = {
  state: "off" | "starting" | "ready" | "failed";
  error: string;
  unavailable: string;
};

/** sampleText says in one sentence where the sample data stands. */
export function sampleText(s: SampleState) {
  if (s.unavailable) return s.unavailable + ".";
  switch (s.state) {
    case "starting":
      return "The sample data is being made. This takes a minute or two.";
    case "ready":
      return "The sample data is ready. It is removed after two hours without use.";
    case "failed":
      return "The sample data could not be made.";
    default:
      return "There is no sample data now.";
  }
}

// SampleData opens a second, read-only WeManageIt over invented data
// (docs/SAMPLE-DATA.md). It never mixes with this installation's own.
export function SampleData() {
  const [s, setS] = useState<SampleState | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(
    () =>
      api<SampleState>("/sample-data")
        .then((v) => {
          setS(v);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);
  const starting = s?.state === "starting";
  useEffect(() => (starting ? poll(load, 3000) : undefined), [starting, load]);
  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const make = () =>
    act(async () => setS(await api<SampleState>("/sample-data", "POST")));
  const open = () =>
    act(async () => {
      await api("/sample-data/enter", "POST");
      location.assign("/");
    });
  const remove = () =>
    act(async () => setS(await api<SampleState>("/sample-data", "DELETE")));
  if (!s) return <ErrorBox error={error} />;
  return (
    <section className="panel" aria-label="Sample data">
      <h3>
        <FlaskConical size={20} />
        Sample Data
      </h3>
      <p className="muted help-text">
        Look around a complete WeManageIt with invented servers, monitors,
        incidents and docs. It is read-only and kept apart from your own data.{" "}
        <HelpTip as="span" doc="settings.sample-data">
          It runs as a second process beside Core, so it uses memory of its own
          while it is on.
        </HelpTip>
      </p>
      <ErrorBox error={error || s.error} />
      <p role="status">{sampleText(s)}</p>
      <div className="button-row">
        {(s.state === "off" || s.state === "failed") && (
          <button
            className="primary"
            disabled={busy || !!s.unavailable}
            onClick={() => void make()}
          >
            Make Sample Data
          </button>
        )}
        {s.state === "ready" && (
          <button
            className="primary"
            disabled={busy}
            onClick={() => void open()}
          >
            Explore With Sample Data
          </button>
        )}
        {(s.state === "ready" || starting) && (
          <button disabled={busy} onClick={() => void remove()}>
            Remove Sample Data
          </button>
        )}
      </div>
    </section>
  );
}
