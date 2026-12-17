// AI Policy (docs/AI.md): the kill switch, how Flows' AI calls are
// decided, redaction defaults, the act tier, how long conversations are
// kept, and Error Help and logs for AI (docs/AI-ASSISTANT.md). Administrators change it; Manage AI holders read it.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, SectionTitle } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  badPattern,
  parsePatterns,
  type Policy,
  type Redaction,
} from "./model";
import { FlowsNotice } from "./shared";
import { aiStatusChanged } from "./KillSwitchBanner";

const redactionLabels: [keyof Omit<Redaction, "patterns">, string][] = [
  ["secrets", "Secrets and passwords"],
  ["tokens", "Tokens and API keys"],
  ["ips", "IP addresses"],
  ["hostnames", "Host names"],
  ["emails", "Email addresses"],
];

export default function AIPolicy() {
  const [p, setP] = useState<Policy | null>(null);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  const [red, setRed] = useState<Redaction | null>(null);
  const [patterns, setPatterns] = useState("");
  const [act, setAct] = useState(false);
  const [days, setDays] = useState(90);
  const [help, setHelp] = useState({
    errorHelp: false,
    containerLogs: false,
    logLines: 200,
    logMinutes: 60,
    logReadsPerHour: 30,
  });
  const [reason, setReason] = useState("");
  const load = useCallback(async () => {
    try {
      const v = await api<Policy>("/ai/policy");
      setP(v);
      setRed(v.redaction);
      setPatterns(v.redaction.patterns.join("\n"));
      setAct(v.actEnabled);
      setDays(v.retentionDays);
      setHelp({
        errorHelp: v.errorHelp,
        containerLogs: v.containerLogs,
        logLines: v.logLines,
        logMinutes: v.logMinutes,
        logReadsPerHour: v.logReadsPerHour,
      });
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);

  async function kill(on: boolean) {
    if (
      !on &&
      !(await confirmAction({
        title: "Turn The AI Kill Switch Off?",
        body: "AI calls and AI access over MCP resume at once, as the policy and permission rules allow.",
        confirmLabel: "Turn Off",
      }))
    )
      return;
    try {
      setP(
        await api<Policy>("/ai/kill-switch", "POST", {
          on,
          reason: on ? reason.trim() : "",
        }),
      );
      aiStatusChanged();
      setReason("");
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function flows(mode: "credentials" | "policy") {
    try {
      setP(await api<Policy>("/ai/policy/flows", "POST", { mode }));
    } catch (e) {
      setError(message(e));
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!p || !red) return;
    const list = parsePatterns(patterns);
    const bad = badPattern(list);
    if (bad) {
      setError(`This pattern is not a regular expression: ${bad}`);
      return;
    }
    try {
      const v = await api<Policy>("/ai/policy", "PUT", {
        redaction: { ...red, patterns: list },
        actEnabled: act,
        retentionDays: days,
        ...help,
        version: p.version,
      });
      setP(v);
      setSaved("Policy saved.");
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }

  const edit = !!p?.canEdit;
  return (
    <section className="page ai-policy">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="AI Policy"
        description="The rules every AI call follows: the kill switch, Flows, redaction and what AI may do."
      />
      <ErrorBox error={error} />
      {p && (
        <>
          {edit && p.noticeDue && (
            <FlowsNotice onDone={load} notice={p.notice} />
          )}
          <Panel title="Kill Switch">
            <p>
              <Status tone={p.killSwitch ? "bad" : "good"}>
                {p.killSwitch ? "On: All AI Stopped" : "Off: AI Runs"}
              </Status>
            </p>
            <HelpTip doc="ai" section="Kill switch">
              Turning it on stops every AI call, Flows included, and all AI
              access over MCP at once. Turning it off asks you to sign in again
              if you have not recently.
            </HelpTip>
            {edit &&
              (p.killSwitch ? (
                <button type="button" onClick={() => void kill(false)}>
                  Turn Kill Switch Off
                </button>
              ) : (
                <form
                  className="ai-kill"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void kill(true);
                  }}
                >
                  <Field label="Reason">
                    <input
                      value={reason}
                      maxLength={300}
                      placeholder="What happened"
                      onChange={(e) => setReason(e.target.value)}
                    />
                  </Field>
                  <button type="submit" className="danger">
                    Turn Kill Switch On
                  </button>
                </form>
              ))}
          </Panel>
          <Panel title="Flows">
            <p>
              <Status tone={p.flowsMode === "policy" ? "good" : "warn"}>
                {p.flowsMode === "policy"
                  ? "Flows Follow This Policy"
                  : "Flows Keep Their Own Credentials"}
              </Status>
            </p>
            <HelpTip doc="ai" section="Flows">
              Following the policy, an AI node that calls a cloud provider
              through a workspace Credential is refused until that provider is
              enabled here, and the refusal names the policy. Keeping their own
              Credentials lets Flows call as they did before; the kill switch
              still stops them.
            </HelpTip>
            {p.flowCredentials > 0 && (
              <p className="muted small">
                Workspaces hold {p.flowCredentials} AI{" "}
                {p.flowCredentials === 1 ? "Credential" : "Credentials"}.
              </p>
            )}
            {edit && (
              <div className="toolbar">
                {p.flowsMode === "policy" ? (
                  <button
                    type="button"
                    onClick={() => void flows("credentials")}
                  >
                    Keep Flow Credentials Working
                  </button>
                ) : (
                  <button type="button" onClick={() => void flows("policy")}>
                    Make Flows Follow The Policy
                  </button>
                )}
              </div>
            )}
          </Panel>
          {red && (
            <form onSubmit={(e) => void save(e)}>
              <Panel title="Redaction">
                <HelpTip doc="ai" section="Redaction">
                  What is masked before text leaves for a cloud provider. A
                  provider may set its own; this is everyone's default.
                </HelpTip>
                <fieldset className="ai-checks" disabled={!edit}>
                  <legend className="sr-only">Mask</legend>
                  {redactionLabels.map(([k, label]) => (
                    <label key={k} className="check">
                      <input
                        type="checkbox"
                        checked={red[k]}
                        onChange={(e) =>
                          setRed({ ...red, [k]: e.target.checked })
                        }
                      />
                      {label}
                    </label>
                  ))}
                </fieldset>
                <Field
                  label="Custom Patterns"
                  hint="Regular expressions, one per line, at most 50."
                >
                  <textarea
                    rows={3}
                    className="mono"
                    value={patterns}
                    disabled={!edit}
                    onChange={(e) => setPatterns(e.target.value)}
                  />
                </Field>
              </Panel>
              <Panel title="Acting And Retention">
                <label className="check">
                  <input
                    type="checkbox"
                    checked={act}
                    disabled={!edit}
                    onChange={(e) => setAct(e.target.checked)}
                  />
                  Allow AI to act, always through an Approval
                </label>
                <p className="help-text small">
                  Off by default. Acting also needs the Act With AI right and a
                  permission rule that allows it on the page.
                </p>
                <Field label="Keep Conversations (Days)">
                  <input
                    type="number"
                    min={1}
                    max={3650}
                    value={days}
                    disabled={!edit}
                    onChange={(e) => setDays(Number(e.target.value))}
                  />
                </Field>
              </Panel>
              <Panel title="Error Help And Logs">
                <HelpTip doc="ai.assistant" section="Error Help And Logs">
                  Both are off until you turn them on here. Permission rules
                  then decide where, down to one container, and people can turn
                  Error Help off for themselves. Nothing is sent until a person
                  has seen what will be shared and sends it.
                </HelpTip>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={help.errorHelp}
                    disabled={!edit}
                    onChange={(e) =>
                      setHelp({ ...help, errorHelp: e.target.checked })
                    }
                  />
                  Offer Help With AI on errors and failed runs
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={help.containerLogs}
                    disabled={!edit}
                    onChange={(e) =>
                      setHelp({ ...help, containerLogs: e.target.checked })
                    }
                  />
                  Let AI read logs people can read
                </label>
                <p className="help-text small">
                  Logs are read as the person, only where they could read them
                  on the page, and every read is audited without its content.
                  This also covers AI clients over MCP.
                </p>
                <div className="ai-help-limits">
                  <Field label="Log Lines Per Read">
                    <input
                      type="number"
                      min={10}
                      max={1000}
                      value={help.logLines}
                      disabled={!edit}
                      onChange={(e) =>
                        setHelp({ ...help, logLines: Number(e.target.value) })
                      }
                    />
                  </Field>
                  <Field label="Log Window (Minutes)">
                    <input
                      type="number"
                      min={1}
                      max={1440}
                      value={help.logMinutes}
                      disabled={!edit}
                      onChange={(e) =>
                        setHelp({ ...help, logMinutes: Number(e.target.value) })
                      }
                    />
                  </Field>
                  <Field label="Log Reads Per Person Per Hour">
                    <input
                      type="number"
                      min={1}
                      max={500}
                      value={help.logReadsPerHour}
                      disabled={!edit}
                      onChange={(e) =>
                        setHelp({
                          ...help,
                          logReadsPerHour: Number(e.target.value),
                        })
                      }
                    />
                  </Field>
                </div>
                {edit && (
                  <div className="form-actions">
                    <button type="submit" className="primary">
                      Save Policy
                    </button>
                  </div>
                )}
                {saved && (
                  <p className="muted small" role="status">
                    {saved}
                  </p>
                )}
              </Panel>
            </form>
          )}
        </>
      )}
    </section>
  );
}
