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
import { formatDateTime } from "../../lib/datetime";
import { killSwitchesChanged } from "../killswitches/KillSwitchBanner";
import { pageHash } from "../../lib/workspaces";
import { YoloPolicyCard } from "./assistant/YoloPolicyCard";
import { helpersList, type Helper } from "./assistant/AIHelp";
import { differs, SettingScope } from "../../components/SettingsSection";

const redactionLabels: [keyof Omit<Redaction, "patterns">, string][] = [
  ["secrets", "Secrets and passwords"],
  ["tokens", "Tokens and API keys"],
  ["ips", "IP addresses"],
  ["hostnames", "Host names"],
  ["emails", "Email addresses"],
];

const helpOf = (v: Policy) => ({
  errorHelp: v.errorHelp,
  containerLogs: v.containerLogs,
  logLines: v.logLines,
  logMinutes: v.logMinutes,
  logReadsPerHour: v.logReadsPerHour,
  helpers: v.helpers ?? {},
  digests: v.digests,
  knowledge: v.knowledge,
  knowledgeEmbedder: v.knowledgeEmbedder || "local",
  knowledgeModel: v.knowledgeModel ?? "",
});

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
    helpers: {} as Record<string, boolean>,
    digests: false,
    knowledge: false,
    knowledgeEmbedder: "local",
    knowledgeModel: "",
  });
  const [helperList, setHelperList] = useState<Helper[]>([]);
  // The reason follows the switch: it is asked for once all AI has stopped.
  const [reason, setReason] = useState("");
  const load = useCallback(async () => {
    try {
      const v = await api<Policy>("/ai/policy");
      setP(v);
      setRed(v.redaction);
      setPatterns(v.redaction.patterns.join("\n"));
      setAct(v.actEnabled);
      setDays(v.retentionDays);
      setHelp(helpOf(v));
      setHelperList(await helpersList());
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
        title: "Turn the AI Kill Switch Off?",
        body: "AI calls and AI access over MCP resume at once, as the policy and permission rules allow.",
        confirmLabel: "Turn Off",
      }))
    )
      return;
    try {
      setP(
        await api<Policy>("/ai/kill-switch", "POST", {
          on,
        }),
      );
      killSwitchesChanged();
      setReason("");
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function explain() {
    try {
      setP(
        await api<Policy>("/ai/kill-switch/reason", "PUT", {
          reason: reason.trim(),
        }),
      );
      killSwitchesChanged();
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
          <Panel
            title="Kill Switch"
            action={
              edit && <a href={pageHash("Kill Switches")}>All Kill Switches</a>
            }
          >
            <p>
              <Status tone={p.killSwitch ? "bad" : "good"}>
                {p.killSwitch ? "On: All AI Stopped" : "Off: AI Runs"}
              </Status>
            </p>
            <HelpTip doc="ai" section="Kill switch">
              Turning it on stops every AI call, Flows included, and all AI
              access over MCP at once; you can say why afterwards. Turning it
              off asks you to sign in again if you have not recently.
            </HelpTip>
            {p.killSwitch && (
              <p>
                Turned on{p.killBy && ` by ${p.killBy}`}
                {p.killAt && ` at ${formatDateTime(p.killAt)}`}.{" "}
                {p.killReason
                  ? `Reason: ${p.killReason}`
                  : "No reason given yet."}
              </p>
            )}
            {edit &&
              (p.killSwitch ? (
                <>
                  <form
                    className="ai-kill"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void explain();
                    }}
                  >
                    <Field label={p.killReason ? "New Reason" : "Reason"}>
                      <input
                        value={reason}
                        maxLength={300}
                        placeholder="What happened"
                        onChange={(e) => setReason(e.target.value)}
                      />
                    </Field>
                    <button type="submit" disabled={!reason.trim()}>
                      Save Reason
                    </button>
                  </form>
                  <button type="button" onClick={() => void kill(false)}>
                    Turn AI Back On
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  className="danger"
                  onClick={() => void kill(true)}
                >
                  Stop AI Now
                </button>
              ))}
          </Panel>
          {edit && <YoloPolicyCard />}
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
                    Make Flows Follow the Policy
                  </button>
                )}
              </div>
            )}
          </Panel>
          {red && (
            <form onSubmit={(e) => void save(e)}>
              <SettingScope
                scope="workspace"
                changed={
                  !!p &&
                  (act !== p.actEnabled ||
                    days !== p.retentionDays ||
                    patterns !== p.redaction.patterns.join("\n") ||
                    differs(
                      { ...red, patterns: [] },
                      { ...p.redaction, patterns: [] },
                    ) ||
                    differs(help, helpOf(p)))
                }
              />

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
              <Panel title="Acting and Retention">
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
              <Panel title="AI Helpers">
                <HelpTip doc="ai.assistant" section="AI Helpers">
                  Each helper is off until you turn it on. Permission rules
                  (Explain) then decide where it is offered. A helper reads as
                  the person, shows what would be shared and sends nothing until
                  they send it; its reply is labelled AI generated with its
                  sources.
                </HelpTip>
                {[...new Set(helperList.map((h) => h.category))].map((cat) => (
                  <fieldset key={cat} className="ai-helper-group">
                    <legend>{cat}</legend>
                    {helperList
                      .filter((h) => h.category === cat)
                      .map((h) => (
                        <label key={h.key} className="check">
                          <input
                            type="checkbox"
                            checked={!!help.helpers[h.key]}
                            disabled={!edit}
                            onChange={(e) =>
                              setHelp({
                                ...help,
                                helpers: {
                                  ...help.helpers,
                                  [h.key]: e.target.checked,
                                },
                              })
                            }
                          />
                          <span>
                            {h.title}
                            <span className="help-text small">
                              {" "}
                              {h.description}
                            </span>
                          </span>
                        </label>
                      ))}
                  </fieldset>
                ))}
              </Panel>
              <Panel title="Ops Digests and Knowledge Store">
                <HelpTip doc="ai.assistant" section="Ops Digests">
                  Digests let people schedule a daily or weekly summary, sent
                  through the Alerters they choose. Each run reads as its owner,
                  has no tools and counts against their usage limits.
                </HelpTip>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={help.digests}
                    disabled={!edit}
                    onChange={(e) =>
                      setHelp({ ...help, digests: e.target.checked })
                    }
                  />
                  Let people schedule ops digests
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={help.knowledge}
                    disabled={!edit}
                    onChange={(e) =>
                      setHelp({ ...help, knowledge: e.target.checked })
                    }
                  />
                  Index Docs, Runbooks and incidents in the Knowledge store
                </label>
                <div className="ai-help-limits">
                  <Field label="Embedder">
                    <select
                      value={help.knowledgeEmbedder}
                      disabled={!edit}
                      onChange={(e) =>
                        setHelp({ ...help, knowledgeEmbedder: e.target.value })
                      }
                    >
                      <option value="local">
                        Built In (Nothing Leaves Core)
                      </option>
                      <option value="ai_ollama">Ollama on Your Network</option>
                      <option value="ai_openai_compatible">
                        OpenAI-Compatible on Your Network
                      </option>
                    </select>
                  </Field>
                  {help.knowledgeEmbedder !== "local" && (
                    <Field label="Embedding Model">
                      <input
                        value={help.knowledgeModel}
                        maxLength={200}
                        disabled={!edit}
                        onChange={(e) =>
                          setHelp({ ...help, knowledgeModel: e.target.value })
                        }
                      />
                    </Field>
                  )}
                </div>
                <p className="help-text small">
                  Passages are found only in items the person may open, and
                  passages from restricted Docs spaces never go to a cloud
                  model.
                </p>
              </Panel>
              <Panel title="Error Help and Logs">
                <HelpTip doc="ai.assistant" section="Error Help and Logs">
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
                  Offer Help with AI on errors and failed runs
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
                  <Field label="Log Lines per Read">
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
                  <Field label="Log Reads per Person per Hour">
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
