// My Ops Digests (docs/AI-ASSISTANT.md, Ops Digests): a daily or weekly
// summary a person schedules, written by a model they may use from what
// they may read, and sent through the Alerters they choose. Shown only
// when an administrator turned digests on in the AI policy.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { confirmAction } from "../../../components/ConfirmDialog";
import { ErrorBox, Field } from "../../../components/ui";
import { Panel } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import type { AssistantState } from "./store";

type Digest = {
  id: string;
  name: string;
  cadence: "daily" | "weekly";
  hour: number;
  weekday: number;
  sections: string[];
  route: string[];
  provider: string;
  model: string;
  enabled: boolean;
  nextAt: string;
  lastAt?: string;
  lastState: string;
  lastError: string;
};

const sections: [string, string][] = [
  ["alerts", "Open Alerts"],
  ["incidents", "Incidents"],
  ["backups", "Backups"],
  ["changes", "Recent Changes"],
  ["costs", "Costs"],
  ["vulnerabilities", "Vulnerabilities"],
];
const weekdays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

export function Digests({
  state,
  on,
}: {
  state: AssistantState;
  /** on is the AI policy's digests switch. */
  on: boolean;
}) {
  const [list, setList] = useState<Digest[]>([]);
  const [alerters, setAlerters] = useState<{ id: string; name: string }[]>([]);
  const [error, setError] = useState("");
  const usable = state.providers.filter((p) => p.usable);
  const blank = {
    name: "",
    cadence: "daily" as "daily" | "weekly",
    hour: 7,
    weekday: 1,
    sections: ["alerts", "incidents"],
    route: [] as string[],
    provider: state.provider || usable[0]?.name || "",
    model: state.model || usable[0]?.defaultModel || "",
    enabled: true,
  };
  const [form, setForm] = useState(blank);
  const [routeText, setRouteText] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await api<Digest[]>("/ai/digests"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    if (!on) return;
    void load();
    // Only administrators may list Alerters; others name them by id.
    api<{ id: string; name: string }[]>("/alerters")
      .then(setAlerters)
      .catch(() => setAlerters([]));
  }, [on, load]);
  useLive(["api:/ai/digests"], load);
  if (!on) return null;

  async function create(e: FormEvent) {
    e.preventDefault();
    const route = alerters.length
      ? form.route
      : routeText
          .split(/[\s,]+/)
          .map((s) => s.trim())
          .filter(Boolean);
    try {
      await api<Digest>("/ai/digests", "POST", { ...form, route });
      setForm(blank);
      setRouteText("");
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function run(d: Digest) {
    try {
      await api<Digest>(`/ai/digests/${d.id}/run`, "POST");
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove(d: Digest) {
    if (
      !(await confirmAction({
        title: "Remove This Digest?",
        body: `${d.name} stops being sent.`,
        confirmLabel: "Remove",
      }))
    )
      return;
    try {
      await api(`/ai/digests/${d.id}`, "DELETE");
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  const chosen = state.providers.find((p) => p.name === form.provider);

  return (
    <Panel title="My Ops Digests">
      <HelpTip doc="ai.assistant" section="Ops Digests">
        A daily or weekly summary of what you choose, written by AI from what
        you may read and sent through the Alerters you pick. It has no tools, so
        it cannot change anything, and it counts against your usage limits.
      </HelpTip>
      <ErrorBox error={error} />
      {list.length > 0 && (
        <ul className="ai-digests">
          {list.map((d) => (
            <li key={d.id}>
              <strong>{d.name}</strong>{" "}
              <span className="muted small">
                {d.cadence === "weekly"
                  ? `${weekdays[d.weekday]}s`
                  : "Every day"}{" "}
                at {String(d.hour).padStart(2, "0")}:00 UTC ·{" "}
                {d.lastState === "failed"
                  ? `Last run failed: ${d.lastError}`
                  : d.lastState === "sent"
                    ? "Last run sent"
                    : "Not sent yet"}
              </span>
              <div className="form-actions">
                <button type="button" onClick={() => void run(d)}>
                  Send Now
                </button>
                <button type="button" onClick={() => void remove(d)}>
                  Remove
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}
      {list.length < 3 && (
        <form onSubmit={(e) => void create(e)}>
          <Field label="Name">
            <input
              value={form.name}
              maxLength={80}
              required
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </Field>
          <div className="ai-help-limits">
            <Field label="How Often">
              <select
                value={form.cadence}
                onChange={(e) =>
                  setForm({
                    ...form,
                    cadence: e.target.value as "daily" | "weekly",
                  })
                }
              >
                <option value="daily">Daily</option>
                <option value="weekly">Weekly</option>
              </select>
            </Field>
            {form.cadence === "weekly" && (
              <Field label="Day">
                <select
                  value={form.weekday}
                  onChange={(e) =>
                    setForm({ ...form, weekday: Number(e.target.value) })
                  }
                >
                  {weekdays.map((d, i) => (
                    <option key={d} value={i}>
                      {d}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <Field label="Hour (UTC)">
              <input
                type="number"
                min={0}
                max={23}
                value={form.hour}
                onChange={(e) =>
                  setForm({ ...form, hour: Number(e.target.value) })
                }
              />
            </Field>
          </div>
          <fieldset className="ai-help-parts">
            <legend>Sections</legend>
            {sections.map(([key, label]) => (
              <label key={key} className="check">
                <input
                  type="checkbox"
                  checked={form.sections.includes(key)}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      sections: e.target.checked
                        ? [...form.sections, key]
                        : form.sections.filter((s) => s !== key),
                    })
                  }
                />
                {label}
              </label>
            ))}
          </fieldset>
          {alerters.length > 0 ? (
            <fieldset className="ai-help-parts">
              <legend>Send Through</legend>
              {alerters.map((a) => (
                <label key={a.id} className="check">
                  <input
                    type="checkbox"
                    checked={form.route.includes(a.id)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        route: e.target.checked
                          ? [...form.route, a.id]
                          : form.route.filter((r) => r !== a.id),
                      })
                    }
                  />
                  {a.name}
                </label>
              ))}
            </fieldset>
          ) : (
            <Field
              label="Alerter IDs"
              hint="Ask an administrator for the Alerter (a channel or email) to send it through."
            >
              <input
                value={routeText}
                onChange={(e) => setRouteText(e.target.value)}
              />
            </Field>
          )}
          <div className="ai-help-limits">
            <Field label="Provider">
              <select
                value={form.provider}
                onChange={(e) => {
                  const p = usable.find((x) => x.name === e.target.value);
                  setForm({
                    ...form,
                    provider: e.target.value,
                    model: p?.defaultModel ?? "",
                  });
                }}
              >
                {usable.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.title}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Model">
              <select
                value={form.model}
                onChange={(e) => setForm({ ...form, model: e.target.value })}
              >
                {(chosen?.models ?? []).map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <div className="form-actions">
            <button
              type="submit"
              className="primary"
              disabled={!form.name.trim() || !form.sections.length}
            >
              Schedule Digest
            </button>
          </div>
        </form>
      )}
    </Panel>
  );
}
