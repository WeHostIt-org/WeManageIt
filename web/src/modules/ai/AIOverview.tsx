// AI Overview (docs/AI.md): whether AI is on, what this person may use,
// what they and everyone used this month, and the one-time notice about
// Flows for administrators.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, SectionTitle, TableWrap } from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import type { Page } from "../../lib/workspaces";
import SetupChecklist from "../../components/SetupChecklist";
import { aiSteps } from "../../lib/setupsteps";
import { compact, providerState, usd, type Overview } from "./model";
import { FlowsNotice } from "./shared";
import "./ai.css";

export default function AIOverview({ onOpen }: { onOpen: (p: Page) => void }) {
  const [o, setO] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setO(await api<Overview>("/ai/overview"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);

  return (
    <section className="page ai-overview">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="AI Overview"
        description="Whether AI is on, which providers you may use, and what AI used this month."
      />
      <ErrorBox error={error} />
      {o && (
        <>
          {o.admin && o.noticeDue && <FlowsNotice onDone={load} />}
          {!o.canUse && (
            <p className="notice" role="note">
              You do not hold the Use AI right, so AI features are off for you.
              An administrator can grant it in Identity & Access.
            </p>
          )}
          {(o.admin || o.manager) && (
            <SetupChecklist
              id="ai"
              title="AI Setup"
              hideWhenDone
              steps={aiSteps(o, onOpen)}
            />
          )}
          <MetricStrip
            label="This month"
            items={[
              {
                label: "Your Calls",
                value: compact(o.me.calls),
                detail: compact(o.me.tokens) + " tokens",
              },
              { label: "Your Cost", value: usd(o.me.costUsd) },
              ...(o.instance
                ? [
                    {
                      label: "Everyone's Cost",
                      value: usd(o.instance.costUsd),
                      detail: compact(o.instance.calls) + " calls",
                    },
                  ]
                : []),
              {
                label: "Providers",
                value: `${o.localReady} local, ${o.cloudEnabled} cloud`,
                detail: "enabled by the policy",
              },
            ]}
          />
          <Panel
            title="Providers"
            meta={
              o.flowsMode === "credentials"
                ? "Flows keep their own Credentials"
                : "Flows follow this policy"
            }
            action={
              <button type="button" onClick={() => onOpen("My AI")}>
                Open My AI
              </button>
            }
          >
            <HelpTip doc="ai" section="Providers">
              Local providers run on your own network. Cloud providers stay off
              until an administrator enables them in the AI policy, for everyone
              or for chosen groups.
            </HelpTip>
            <TableWrap label="Providers">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Provider</th>
                    <th scope="col">Where</th>
                    <th scope="col">For You</th>
                  </tr>
                </thead>
                <tbody>
                  {o.providers.map((p) => {
                    const s = providerState(p);
                    return (
                      <tr key={p.name}>
                        <td data-label="Provider">{p.title}</td>
                        <td data-label="Where">
                          {p.locality === "local" ? "Local" : "Cloud"}
                        </td>
                        <td data-label="For You">
                          <Status tone={s.tone}>{s.text}</Status>
                          {p.why && (
                            <small className="muted ai-why">{p.why}</small>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
          {(o.admin || o.manager) && (
            <Panel title="Policy">
              <dl className="facts">
                <div>
                  <dt>Permission Rules</dt>
                  <dd>
                    {o.rules === 0
                      ? "None yet: AI may do nothing on any page"
                      : `${o.rules} rules`}
                  </dd>
                </div>
                <div>
                  <dt>Act Tier</dt>
                  <dd>{o.actEnabled ? "On, with Approvals" : "Off"}</dd>
                </div>
              </dl>
              <div className="toolbar">
                <button type="button" onClick={() => onOpen("AI policy")}>
                  Open Policy
                </button>
                <button type="button" onClick={() => onOpen("AI permissions")}>
                  Open Permissions
                </button>
              </div>
            </Panel>
          )}
        </>
      )}
    </section>
  );
}
