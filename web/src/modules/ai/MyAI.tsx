// My AI (docs/AI.md): a person's own provider keys (saved, rotated, tested
// and removed, never shown), their default models, and what they used this
// month against their limits.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  compact,
  keyState,
  providerState,
  usd,
  type Me,
  type Provider,
  type TestResult,
} from "./model";
import { KeyDialog } from "./shared";
import { AIClients } from "./AIClients";
import type { AccessView } from "./access";
import { pageHash } from "../../lib/workspaces";
import "./ai.css";
import { differs, SettingScope } from "../../components/SettingsSection";

export default function MyAI() {
  const [me, setMe] = useState<Me | null>(null);
  const [error, setError] = useState("");
  const [keyFor, setKeyFor] = useState<Provider | null>(null);
  const [tested, setTested] = useState<Record<string, TestResult>>({});
  const [busy, setBusy] = useState("");
  const [models, setModels] = useState<Record<string, string>>({});
  const [clients, setClients] = useState<AccessView | null>(null);
  const [myID, setMyID] = useState("");
  const load = useCallback(async () => {
    try {
      const [m, c, u] = await Promise.all([
        api<Me>("/ai/me"),
        api<AccessView>("/ai/access"),
        api<{ id: string }>("/me"),
      ]);
      setClients(c);
      setMyID(u.id);
      setMe(m);
      setModels(m.defaultModels);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);

  async function test(p: Provider) {
    setBusy(p.name);
    try {
      const r = await api<TestResult>(`/ai/me/keys/${p.name}/test`, "POST");
      setTested((t) => ({ ...t, [p.name]: r }));
      void load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function remove(p: Provider) {
    if (
      !(await confirmAction({
        title: `Remove Your ${p.title} Key?`,
        body: "AI calls you make to this provider stop using it at once. A group or global key is used instead, when there is one.",
        confirmLabel: "Remove Key",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/ai/me/keys/${p.name}/remove`, "POST");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function saveModels() {
    try {
      await api("/ai/me/settings", "PUT", { defaultModels: models });
      void load();
    } catch (e) {
      setError(message(e));
    }
  }

  const own = me?.providers.filter((p) => p.policy?.keyMode !== "disabled");
  return (
    <section className="page my-ai">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="My AI"
        description="Your own provider keys, the AI clients you connected, your default models and what you used this month."
      />
      <ErrorBox error={error} />
      {me && !me.canUse && (
        <p className="notice" role="note">
          You do not hold the Use AI right, so you cannot save keys or use AI
          features yet. An administrator can grant it in Identity & Access.
        </p>
      )}
      {me && (
        <>
          <MetricStrip
            label="Your use this month"
            items={[
              { label: "Calls", value: compact(me.totals.calls) },
              { label: "Tokens", value: compact(me.totals.tokens) },
              { label: "Cost", value: usd(me.totals.costUsd) },
              {
                label: "Limits",
                value: me.limits.length === 0 ? "None" : me.limits.length,
              },
            ]}
          />
          <Panel title="Keys">
            <HelpTip doc="ai" section="Keys">
              A key you save is yours alone: it is never shown again, never used
              for anyone else, and administrators cannot read or use it. It
              works only with the provider address it was saved for.
            </HelpTip>
            <TableWrap label="Your provider keys">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Provider</th>
                    <th scope="col">For You</th>
                    <th scope="col">Your Key</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {me.providers.map((p) => {
                    const s = providerState(p);
                    const k = p.myKey;
                    const t = tested[p.name];
                    return (
                      <tr key={p.name}>
                        <th scope="row" data-label="Provider">
                          {p.title}
                          <small className="muted ai-sub">
                            {p.locality === "local" ? "Local" : "Cloud"}
                          </small>
                        </th>
                        <td data-label="For You">
                          <Status tone={s.tone}>{s.text}</Status>
                        </td>
                        <td data-label="Your Key">
                          {k ? (
                            <>
                              <Status tone={keyState(k).tone}>
                                {keyState(k).text}
                              </Status>
                              <small className="muted ai-sub">
                                Saved <Ago at={k.rotatedAt ?? k.createdAt} />
                              </small>
                            </>
                          ) : (
                            "None"
                          )}
                          {t && (
                            <small className="muted ai-sub" role="status">
                              {t.message}
                            </small>
                          )}
                        </td>
                        <td data-label="Actions" className="row-actions">
                          {me.canUse && (
                            <button type="button" onClick={() => setKeyFor(p)}>
                              {k ? "Replace Key" : "Add Key"}
                            </button>
                          )}
                          {k && me.canUse && (
                            <button
                              type="button"
                              disabled={busy === p.name}
                              onClick={() => void test(p)}
                            >
                              Test
                            </button>
                          )}
                          {k && (
                            <button
                              type="button"
                              className="danger"
                              onClick={() => void remove(p)}
                            >
                              Remove
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
          {clients && (
            <>
              <AIClients view={clients} onChange={load} me={myID} />
              <p className="help-text">
                Connect another client on{" "}
                <a href={pageHash("Connect a client")}>Connect a Client</a>.
              </p>
            </>
          )}
          <Panel title="Default Models">
            {own && own.length > 0 ? (
              <form
                className="ai-models"
                onSubmit={(e) => {
                  e.preventDefault();
                  void saveModels();
                }}
              >
                <SettingScope
                  scope="account"
                  changed={!!me && differs(models, me.defaultModels)}
                />

                {own
                  .filter((p) => p.chat)
                  .map((p) => (
                    <Field key={p.name} label={p.title}>
                      <input
                        list={`ai-models-${p.name}`}
                        value={models[p.name] ?? ""}
                        placeholder="Model name"
                        disabled={!me.canUse}
                        onChange={(e) =>
                          setModels({ ...models, [p.name]: e.target.value })
                        }
                      />
                      <datalist id={`ai-models-${p.name}`}>
                        {(p.policy?.models.length
                          ? p.policy.models
                          : p.suggestedModels
                        ).map((m) => (
                          <option key={m} value={m} />
                        ))}
                      </datalist>
                    </Field>
                  ))}
                {me.canUse && (
                  <div className="form-actions">
                    <button type="submit" className="primary">
                      Save Default Models
                    </button>
                  </div>
                )}
              </form>
            ) : (
              <p className="muted">No provider is enabled.</p>
            )}
          </Panel>
          <Panel title={`This Month (${me.month})`}>
            {me.usage.length === 0 ? (
              <Empty title="No AI Use Yet">
                <span className="help-text">
                  Calls you make through AI features and the Flows you run
                  appear here.
                </span>
              </Empty>
            ) : (
              <TableWrap label="Your AI use this month">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Model</th>
                      <th scope="col">Feature</th>
                      <th scope="col" className="num">
                        Calls
                      </th>
                      <th scope="col" className="num">
                        Tokens
                      </th>
                      <th scope="col" className="num">
                        Cost
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {me.usage.map((u) => (
                      <tr key={u.provider + u.model + u.feature}>
                        <td data-label="Model">{u.model}</td>
                        <td data-label="Feature">
                          {u.feature === "flows" ? "Flows" : u.feature}
                        </td>
                        <td data-label="Calls" className="num">
                          {u.calls}
                        </td>
                        <td data-label="Tokens" className="num">
                          {compact(u.inputTokens + u.outputTokens)}
                        </td>
                        <td data-label="Cost" className="num">
                          {u.unpricedCalls === u.calls
                            ? "Unpriced"
                            : usd(u.costUsd)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </Panel>
        </>
      )}
      {keyFor && (
        <KeyDialog
          title={`${keyFor.myKey ? "Replace" : "Add"} Your ${keyFor.title} Key`}
          provider={keyFor.title}
          onClose={() => setKeyFor(null)}
          onSave={async (key) => {
            await api(`/ai/me/keys/${keyFor.name}`, "PUT", { key });
            void load();
          }}
        />
      )}
    </section>
  );
}
