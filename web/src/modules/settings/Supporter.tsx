import { useEffect, useState } from "react";
import { HeartHandshake } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { useSettingsCard } from "./shell";

export type SupporterState = {
  supporter: boolean;
  name: string;
  since: string;
  addedAt: string | null;
  available: boolean;
};

// Supporter shows the badge of a supporter key (docs/SUPPORTER-KEY.md). The
// key unlocks nothing and is checked without the network.
export function Supporter() {
  const [s, setS] = useState<SupporterState | null>(null),
    [key, setKey] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = () => api<SupporterState>("/supporter").then(setS);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  useSettingsCard("supporter", ["api:/supporter"], load, key !== "");
  async function act(fn: () => Promise<SupporterState>) {
    setBusy(true);
    try {
      setS(await fn());
      setKey("");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s) return <ErrorBox error={error} />;
  return (
    <section className="panel" aria-label="Supporter key">
      <h3>
        <HeartHandshake size={20} />
        Supporter Key
      </h3>
      <p className="muted help-text">
        A thank-you for supporting the project. It shows a badge here and
        unlocks nothing: every feature is already included.{" "}
        <HelpTip as="span" doc="settings.supporter">
          The key is checked on this Core without contacting anyone.
        </HelpTip>
      </p>
      <ErrorBox error={error} />
      <SupporterBadge s={s} />
      {s.available && !s.supporter && (
        <Field label="Key" hint="Starts with WMI-SUPPORTER.">
          <input
            value={key}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => setKey(e.target.value)}
          />
        </Field>
      )}
      <div className="button-row">
        {s.supporter ? (
          <button
            disabled={busy}
            onClick={() =>
              void act(() => api<SupporterState>("/supporter", "DELETE"))
            }
          >
            Remove Key
          </button>
        ) : (
          s.available && (
            <button
              className="primary"
              disabled={busy || !key.trim()}
              onClick={() =>
                void act(() =>
                  api<SupporterState>("/supporter", "PUT", { key }),
                )
              }
            >
              Add Key
            </button>
          )
        )}
      </div>
    </section>
  );
}

/** SupporterBadge is the badge, or one sentence saying why there is none. */
export function SupporterBadge({ s }: { s: SupporterState }) {
  return (
    <p role="status">
      {s.supporter ? (
        <>
          <Badge tone="good">Supporter</Badge> {s.name}, since {s.since}
        </>
      ) : s.available ? (
        "This installation has no supporter key."
      ) : (
        "This build has no key to check supporter keys with, so none can be added."
      )}
    </p>
  );
}
