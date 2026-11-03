import { useCallback, useEffect, useState } from "react";
import { ShieldCheck, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { Status, Ago, type Tone } from "../../components/workspace";

type State = "encrypted" | "local" | "warning" | "plain";
type Check = {
  id: string;
  area: "clients" | "agents" | "services" | "outbound";
  name: string;
  state: State;
  detail: string;
  fix?: string;
  items?: string[];
  page?: string;
};
type Report = {
  checks: Check[];
  counts: Record<State, number>;
  generatedAt: string;
};

const areas: [Check["area"], string][] = [
  ["clients", "Browsers and Clients"],
  ["agents", "Agents and Workers"],
  ["services", "Core's Own Connections"],
  ["outbound", "Outbound Integrations"],
];

const states: Record<State, [Tone, string]> = {
  encrypted: ["good", "Encrypted"],
  local: ["good", "On this machine"],
  warning: ["warn", "Needs attention"],
  plain: ["bad", "Not encrypted"],
};

// Encryption lists every network path of this installation and how it is
// protected, naming the fix for each one that is not encrypted.
export function Encryption() {
  const [report, setReport] = useState<Report | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    setBusy(true);
    setError("");
    try {
      setReport(await api<Report>("/security/encryption"));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  // A new certificate or agent trust changes what the report finds.
  useSettingsCard("encryption", ["api:/tls", "api:/agents/trust"], load, false);
  const plain = report?.counts.plain ?? 0,
    warning = report?.counts.warning ?? 0;
  return (
    <section
      className="panel encryption-panel"
      aria-labelledby="encryption-title"
    >
      <div className="encryption-head">
        <h3 id="encryption-title">
          <ShieldCheck size={20} />
          Encryption
        </h3>
        <button
          type="button"
          className="text-button"
          onClick={() => void load()}
          disabled={busy}
        >
          <RefreshCw size={16} aria-hidden="true" />
          {busy ? "Checking…" : "Check Again"}
        </button>
      </div>
      <ErrorBox error={error} />
      {!report ? (
        !error && <p className="muted">Checking each connection…</p>
      ) : (
        <>
          <p className="encryption-summary" role="status">
            {plain > 0 ? (
              <Status tone="bad">
                {plain === 1
                  ? "1 connection sends data in plain text"
                  : `${plain} connections send data in plain text`}
              </Status>
            ) : warning > 0 ? (
              <Status tone="warn">
                Everything is encrypted or local;{" "}
                {warning === 1 ? "1 connection needs" : `${warning} need`}{" "}
                attention
              </Status>
            ) : (
              <Status tone="good">
                Every connection is encrypted or stays on this machine
              </Status>
            )}
            <span className="muted small">
              Checked <Ago at={report.generatedAt} />
            </span>
          </p>
          {areas.map(([area, title]) => {
            const checks = report.checks.filter((c) => c.area === area);
            if (!checks.length) return null;
            return (
              <div key={area} className="encryption-area">
                <h4>{title}</h4>
                <ul>
                  {checks.map((c) => {
                    const [tone, label] = states[c.state];
                    return (
                      <li key={c.id} className={"encryption-check " + c.state}>
                        <div className="encryption-check-head">
                          <strong>{c.name}</strong>
                          <Status tone={tone}>{label}</Status>
                        </div>
                        <p>{c.detail}</p>
                        {c.items && c.items.length > 0 && (
                          <p className="encryption-items">
                            {c.items.join(", ")}
                          </p>
                        )}
                        {c.fix && (
                          <p className="encryption-fix">
                            <span>
                              {c.state === "warning" || c.state === "plain"
                                ? "Fix"
                                : "Tip"}
                            </span>{" "}
                            {c.fix}
                          </p>
                        )}
                      </li>
                    );
                  })}
                </ul>
              </div>
            );
          })}
        </>
      )}
    </section>
  );
}
