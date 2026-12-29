// AI Assistant (docs/AI-ASSISTANT.md): the full page of the assistant the
// floating button opens. Your conversations beside the chat, your own
// settings for the button, and for administrators the assistant's settings,
// limits and a redaction test.
import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { api, message } from "../../../lib/api";
import { useLive as useLiveUpdates } from "../../../lib/live";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, SectionTitle } from "../../../components/ui";
import { Ago, Panel, Tabs } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { Chat } from "./Chat";
import { Digests } from "./Digests";
import {
  closeConversation,
  openConversation,
  snapshot,
  subscribe,
  type AssistantPrefs,
  type AssistantSettings,
  type AssistantState,
  type ConversationSummary,
  type GroupLimit,
} from "./store";
import "../ai.css";
import "./assistant.css";
import { SettingScope } from "../../../components/SettingsSection";

export default function AssistantPage() {
  const [state, setState] = useState<AssistantState | null>(null);
  const [list, setList] = useState<ConversationSummary[]>([]);
  const [tab, setTab] = useState("chat");
  const [error, setError] = useState("");
  const live = useSyncExternalStore(subscribe, snapshot);
  const load = useCallback(async () => {
    try {
      const s = await api<AssistantState>("/ai/assistant");
      setState(s);
      if (s.canUse)
        setList(
          await api<ConversationSummary[]>("/ai/assistant/conversations"),
        );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLiveUpdates(["api:/ai"], load);
  // The list follows the end of each reply.
  useEffect(() => {
    if (!live.running) void load();
  }, [live.running, load]);

  async function clearOne(c: ConversationSummary) {
    if (
      !(await confirmAction({
        title: "Clear This Conversation?",
        body: "Its messages are deleted for good, and requests it opened that still wait for approval are cancelled.",
        confirmLabel: "Clear Conversation",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/ai/assistant/conversations/${c.id}/clear`, "POST");
      if (live.conversation?.id === c.id) closeConversation();
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function clearAll() {
    if (
      !(await confirmAction({
        title: "Clear All Conversations?",
        body: "Every conversation you had with the assistant is deleted for good, and requests they opened that still wait are cancelled.",
        confirmLabel: "Clear All",
        danger: true,
      }))
    )
      return;
    try {
      await api("/ai/assistant/clear", "POST");
      closeConversation();
      void load();
    } catch (e) {
      setError(message(e));
    }
  }

  const tabs = [
    { id: "chat", label: "Chat" },
    { id: "mine", label: "My Settings" },
    ...(state?.admin ? [{ id: "admin", label: "Assistant Settings" }] : []),
  ];
  return (
    <section className="page ai-assistant">
      <SectionTitle
        helpDoc="ai.assistant"
        eyebrow="Artificial Intelligence"
        title="AI Assistant"
        description="Ask about what WeManageIt shows you. The assistant reads with your rights, and anything it proposes waits for your approval."
      />
      <ErrorBox error={error} />
      {state && (
        <Tabs label="Assistant" tabs={tabs} active={tab} onChange={setTab}>
          {tab === "chat" && (
            <div className="ai-assistant-layout">
              <Panel title="Conversations">
                {list.length === 0 ? (
                  <p className="help-text">
                    No conversations yet. They are kept {state.retentionDays}{" "}
                    days after their last message, sealed so only you can read
                    them.
                  </p>
                ) : (
                  <ul className="ai-conv-list">
                    {list.map((c) => (
                      <li key={c.id}>
                        <button
                          type="button"
                          aria-current={live.conversation?.id === c.id}
                          disabled={live.running}
                          onClick={() => void openConversation(c.id)}
                        >
                          {c.title || "Untitled Conversation"}
                          <small>
                            <Ago at={c.updatedAt} />
                            {c.running && " · Writing"}
                          </small>
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
                {live.conversation && !live.conversation.temporary && (
                  <div className="toolbar">
                    <a
                      className="button"
                      href={`/api/ai/assistant/conversations/${live.conversation.id}/export`}
                      download
                    >
                      Export
                    </a>
                    <button
                      type="button"
                      className="danger"
                      disabled={live.running}
                      onClick={() => {
                        const c = list.find(
                          (x) => x.id === live.conversation?.id,
                        );
                        if (c) void clearOne(c);
                      }}
                    >
                      Clear
                    </button>
                  </div>
                )}
                {list.length > 0 && (
                  <button
                    type="button"
                    className="danger"
                    disabled={live.running}
                    onClick={() => void clearAll()}
                  >
                    Clear All
                  </button>
                )}
              </Panel>
              <Panel
                title={
                  live.conversation?.temporary
                    ? "Temporary Conversation"
                    : live.conversation?.title || "New Conversation"
                }
              >
                <Chat state={state} />
              </Panel>
            </div>
          )}
          {tab === "mine" && (
            <>
              <MySettings state={state} onSaved={() => void load()} />
              <Digests state={state} on={!!state.digests} />
            </>
          )}
          {tab === "admin" && state.admin && (
            <AdminSettings state={state} onSaved={() => void load()} />
          )}
        </Tabs>
      )}
    </section>
  );
}

function MySettings({
  state,
  onSaved,
}: {
  state: AssistantState;
  onSaved: () => void;
}) {
  const [p, setP] = useState<AssistantPrefs>(state.prefs);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  async function save() {
    try {
      await api("/ai/assistant/prefs", "PUT", p);
      setError("");
      setSaved(true);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="My Settings">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        {!state.buttonEnabled && (
          <p className="notice" role="note">
            The floating button is off for you: an administrator turns it on in
            Assistant Settings. This page works either way.
          </p>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={p.showButton}
            onChange={(e) => setP({ ...p, showButton: e.target.checked })}
          />
          Show the Floating Button
        </label>
        <Field label="Button Corner">
          <select
            value={p.position}
            onChange={(e) =>
              setP({
                ...p,
                position: e.target.value as AssistantPrefs["position"],
              })
            }
          >
            <option value="bottom-right">Bottom Right</option>
            <option value="bottom-left">Bottom Left</option>
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={p.shareContext}
            onChange={(e) => setP({ ...p, shareContext: e.target.checked })}
          />
          Share the Page I Am On by Default
        </label>
        <p className="help-text">
          When shared, the assistant gets the page's name, the item it shows and
          its filters, as data. You can change this for each message.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={p.finishInBackground}
            onChange={(e) =>
              setP({ ...p, finishInBackground: e.target.checked })
            }
          />
          Finish Replies When I Leave
        </label>
        <p className="help-text">
          Off: a reply stops when you close the page or lose the connection. On:
          it is written to the end and kept for when you come back. Signing out
          always stops it.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={!p.errorHelpOff}
            onChange={(e) => setP({ ...p, errorHelpOff: !e.target.checked })}
          />
          Offer Help with AI on Errors
        </label>
        <p className="help-text">
          Where an administrator turned Error Help on, errors and failed runs
          show a Help with AI button. Nothing is sent until you have seen what
          would be shared and send it.
        </p>
        <Field label="Provider">
          <select
            value={p.provider}
            onChange={(e) => setP({ ...p, provider: e.target.value })}
          >
            <option value="">Automatic (Local First)</option>
            {state.providers
              .filter((x) => x.usable)
              .map((x) => (
                <option key={x.name} value={x.name}>
                  {x.title}
                </option>
              ))}
          </select>
        </Field>
        <Field label="Model">
          <input
            value={p.model}
            onChange={(e) => setP({ ...p, model: e.target.value })}
            placeholder="The provider's default"
          />
        </Field>
        <Field label="Pages Without the Button">
          {p.hiddenPages.length === 0 ? (
            <p className="help-text">None. Hide it on a page from its panel.</p>
          ) : (
            <ul className="ai-conv-list">
              {p.hiddenPages.map((h) => (
                <li key={h}>
                  {h}{" "}
                  <button
                    type="button"
                    className="link-button"
                    onClick={() =>
                      setP({
                        ...p,
                        hiddenPages: p.hiddenPages.filter((x) => x !== h),
                      })
                    }
                  >
                    Show Again
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          {saved && (
            <span role="status" className="help-text">
              Saved.
            </span>
          )}
          <button type="submit" className="primary">
            Save My Settings
          </button>
        </div>
      </form>
    </Panel>
  );
}

function AdminSettings({
  state,
  onSaved,
}: {
  state: AssistantState;
  onSaved: () => void;
}) {
  const [s, setS] = useState<AssistantSettings>(state.settings);
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const [limit, setLimit] = useState<{
    group: string;
    cap: string;
    tokens: string;
  }>({ group: "", cap: "", tokens: "" });
  const [probe, setProbe] = useState({
    provider: state.providers[0]?.name ?? "",
    text: "",
  });
  const [probeOut, setProbeOut] = useState<{
    text: string;
    counts: Record<string, number>;
    applies: boolean;
  } | null>(null);
  const groups = state.groups ?? [];
  const groupName = (id: string) =>
    id === "" ? "This Instance" : (groups.find((g) => g.id === id)?.name ?? id);

  async function save() {
    try {
      await api("/ai/assistant/settings", "PUT", { ...s, reason });
      setError("");
      setReason("");
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  async function saveLimit(l: GroupLimit) {
    try {
      await api("/ai/limits/groups", "PUT", l);
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  async function test() {
    try {
      setProbeOut(await api("/ai/redaction/test", "POST", probe));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Floating Button and Budgets">
        <form
          className="ai-settings-form"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <SettingScope scope="workspace" value={s} saved={state.settings} />

          <HelpTip doc="ai.assistant" section="Settings">
            The button is off until you turn it on. People without Use AI never
            see it, and each person can hide it.
          </HelpTip>
          <Field label="Floating Button">
            <select
              value={s.buttonMode}
              onChange={(e) =>
                setS({
                  ...s,
                  buttonMode: e.target.value as AssistantSettings["buttonMode"],
                })
              }
            >
              <option value="off">Off</option>
              <option value="all">Everyone Who Can Use AI</option>
              <option value="groups">Chosen Groups</option>
            </select>
          </Field>
          {s.buttonMode === "groups" && (
            <fieldset className="ai-groups">
              <legend>Groups That See the Button</legend>
              {groups.map((g) => (
                <label key={g.id} className="check">
                  <input
                    type="checkbox"
                    checked={s.buttonGroups.includes(g.id)}
                    onChange={(e) =>
                      setS({
                        ...s,
                        buttonGroups: e.target.checked
                          ? [...s.buttonGroups, g.id]
                          : s.buttonGroups.filter((x) => x !== g.id),
                      })
                    }
                  />
                  {g.name}
                </label>
              ))}
            </fieldset>
          )}
          <Field label="Token Budget per Turn">
            <input
              type="number"
              min={1000}
              max={2000000}
              value={s.turnTokens}
              onChange={(e) =>
                setS({ ...s, turnTokens: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Tool Calls per Turn">
            <input
              type="number"
              min={0}
              max={50}
              value={s.turnTools}
              onChange={(e) =>
                setS({ ...s, turnTools: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Reply Tokens">
            <input
              type="number"
              min={256}
              max={64000}
              value={s.replyTokens}
              onChange={(e) =>
                setS({ ...s, replyTokens: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Replies at Once per Person">
            <input
              type="number"
              min={1}
              max={10}
              value={s.maxRunningPerson}
              onChange={(e) =>
                setS({ ...s, maxRunningPerson: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Replies at Once in the Instance">
            <input
              type="number"
              min={1}
              max={1000}
              value={s.maxRunningTotal}
              onChange={(e) =>
                setS({ ...s, maxRunningTotal: Number(e.target.value) })
              }
            />
          </Field>
          <p className="help-text">
            A reply over these waits to be asked again. Limits below count
            replies still being written.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={s.redactLocal}
              onChange={(e) => setS({ ...s, redactLocal: e.target.checked })}
            />
            Redact for Local Providers Too
          </label>
          <p className="help-text">
            Cloud providers always get redacted text, by the rules in AI Policy.
          </p>
          <Field label="Reason">
            <input
              value={reason}
              maxLength={300}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button type="submit" className="primary">
              Save Assistant Settings
            </button>
          </div>
        </form>
      </Panel>
      <Panel title="Group and Instance Limits">
        <p className="help-text">
          Monthly limits on the assistant's use, for a group's members together
          or for the whole instance. Flows have their own limits.
        </p>
        {(state.limits ?? []).length === 0 ? (
          <Empty title="No Limits">
            <span className="help-text">People's own limits still apply.</span>
          </Empty>
        ) : (
          <ul className="ai-conv-list">
            {(state.limits ?? []).map((l) => (
              <li key={l.groupId}>
                {groupName(l.groupId)}:{" "}
                {[
                  l.capUsd !== null ? `$${l.capUsd} a month` : "",
                  l.tokens !== null ? `${l.tokens} tokens a month` : "",
                ]
                  .filter(Boolean)
                  .join(", ")}{" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() =>
                    void saveLimit({
                      groupId: l.groupId,
                      capUsd: null,
                      tokens: null,
                    })
                  }
                >
                  Remove
                </button>
              </li>
            ))}
          </ul>
        )}
        <form
          className="ai-settings-form"
          onSubmit={(e) => {
            e.preventDefault();
            void saveLimit({
              groupId: limit.group,
              capUsd: limit.cap === "" ? null : Number(limit.cap),
              tokens: limit.tokens === "" ? null : Number(limit.tokens),
            });
          }}
        >
          <Field label="For">
            <select
              value={limit.group}
              onChange={(e) => setLimit({ ...limit, group: e.target.value })}
            >
              <option value="">This Instance</option>
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Monthly Cap (US Dollars)">
            <input
              type="number"
              min={0}
              step="0.01"
              value={limit.cap}
              onChange={(e) => setLimit({ ...limit, cap: e.target.value })}
            />
          </Field>
          <Field label="Monthly Tokens">
            <input
              type="number"
              min={0}
              value={limit.tokens}
              onChange={(e) => setLimit({ ...limit, tokens: e.target.value })}
            />
          </Field>
          <div className="form-actions">
            <button type="submit">Save Limit</button>
          </div>
        </form>
      </Panel>
      <Panel title="Test Redaction">
        <p className="help-text">
          See what a provider would receive. Nothing is sent: the text is masked
          here and shown back. Edit the rules in AI Policy.
        </p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void test();
          }}
        >
          <Field label="Provider">
            <select
              value={probe.provider}
              onChange={(e) => setProbe({ ...probe, provider: e.target.value })}
            >
              {state.providers.map((p) => (
                <option key={p.name} value={p.name}>
                  {p.title}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Sample Text">
            <textarea
              rows={4}
              maxLength={20000}
              value={probe.text}
              onChange={(e) => setProbe({ ...probe, text: e.target.value })}
            />
          </Field>
          <div className="form-actions">
            <button type="submit" disabled={!probe.text.trim()}>
              Test Redaction
            </button>
          </div>
        </form>
        {probeOut && (
          <div role="status">
            <p className="help-text">
              {probeOut.applies
                ? "Redaction applies to this provider."
                : "Redaction does not apply to this local provider; this is what it would mask if it did."}
            </p>
            <pre className="ai-redaction-out">{probeOut.text}</pre>
          </div>
        )}
      </Panel>
    </>
  );
}
