// YOLO Mode on AI Policy (docs/YOLO-MODE.md): whether people may turn it
// on, how far it goes, and everyone's that is on right now.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Lock } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { ErrorBox, Field } from "../../../components/ui";
import { HelpTip } from "../../../components/HelpTip";
import { Panel, Status } from "../../../components/workspace";
import { TimeLeft, yoloChanged } from "./Yolo";
import { lengthLabel, usd, type Yolo, type YoloPolicy } from "./yolo-model";
import type { AssistantState } from "./store";

const always = [
  "Deleting or destroying anything",
  "Restoring over live data",
  "Access, permissions and secrets",
  "AI settings, YOLO Mode and kill switches",
  "Saving new Scripts and Flows",
];

export function YoloPolicyCard() {
  const [saved, setSaved] = useState<YoloPolicy | null>(null);
  const [p, setP] = useState<YoloPolicy | null>(null);
  const [active, setActive] = useState<Yolo[]>([]);
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const load = useCallback(async () => {
    try {
      setActive(await api<Yolo[]>("/ai/yolo/active"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    void (async () => {
      try {
        const v = await api<YoloPolicy>("/ai/yolo/policy");
        setSaved(v);
        setP(v);
        setGroups((await api<AssistantState>("/ai/assistant")).groups ?? []);
      } catch (e) {
        setError(message(e));
      }
    })();
  }, [load]);
  useLive(["api:/ai"], load);

  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const v = await api<YoloPolicy>("/ai/yolo/policy", "PUT", p);
      setSaved(v);
      setP(v);
      setNote("YOLO Mode saved.");
      setError("");
      yoloChanged();
      void load();
    } catch (err) {
      setNote("");
      setError(message(err));
    }
  }
  async function end(y: Yolo) {
    try {
      await api(`/ai/yolo/${y.id}/end`, "POST");
      setError("");
    } catch (err) {
      setError(message(err));
    }
    yoloChanged();
    void load();
  }
  const change = (x: Partial<YoloPolicy>) => {
    setNote("");
    setP((v) => v && { ...v, ...x });
  };

  if (!p) return <ErrorBox error={error} />;
  return (
    <>
      <Panel
        title="YOLO Mode"
        action={
          <Status tone={saved?.allowed ? "warn" : "neutral"}>
            {saved?.allowed ? "Allowed" : "Not Allowed"}
          </Status>
        }
      >
        <HelpTip doc="ai.yolo">
          It changes who is asked, never what is allowed. People confirm in
          several steps, ending with their password if they have one here.
        </HelpTip>
        <form className="yolo-policy" onSubmit={(e) => void save(e)}>
          <label className="check">
            <input
              type="checkbox"
              checked={p.allowed}
              onChange={(e) => change({ allowed: e.target.checked })}
            />
            <span>
              Let chosen people turn on YOLO Mode
              <small>
                For a set time, in one conversation, AI acts for them without
                asking each time. Off by default. Permission rules, spending
                limits, the audit log and the kill switches still apply.
              </small>
            </span>
          </label>
          {p.allowed && (
            <>
              <div className="yolo-policy-grid">
                <Field label="Who May Turn It On">
                  <select
                    value={p.who}
                    onChange={(e) =>
                      change({ who: e.target.value as YoloPolicy["who"] })
                    }
                  >
                    <option value="admins">Administrators</option>
                    <option value="groups">
                      Administrators and Chosen Groups
                    </option>
                  </select>
                </Field>
                <Field label="Longest Time">
                  <select
                    value={p.maxMinutes}
                    onChange={(e) =>
                      change({ maxMinutes: Number(e.target.value) })
                    }
                  >
                    {[240, 60, 15].map((m) => (
                      <option key={m} value={m}>
                        {lengthLabel(m)}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Most It May Spend Each Time (US Dollars)">
                  <input
                    type="number"
                    min={0.01}
                    max={1000}
                    step="any"
                    value={p.maxUsd || ""}
                    onChange={(e) => change({ maxUsd: Number(e.target.value) })}
                  />
                </Field>
              </div>
              {p.who === "groups" && (
                <fieldset className="ai-groups">
                  <legend>Groups That May Turn It On</legend>
                  {groups.length === 0 && (
                    <p className="muted small">There are no groups yet.</p>
                  )}
                  {groups.map((g) => (
                    <label key={g.id} className="check">
                      <input
                        type="checkbox"
                        checked={p.groups.includes(g.id)}
                        onChange={(e) =>
                          change({
                            groups: e.target.checked
                              ? [...p.groups, g.id]
                              : p.groups.filter((x) => x !== g.id),
                          })
                        }
                      />
                      {g.name}
                    </label>
                  ))}
                </fieldset>
              )}
              <div className="yolo-lists">
                <div>
                  <h3>Always Asks, and Cannot Be Changed</h3>
                  <ul className="yolo-always">
                    {always.map((x) => (
                      <li key={x}>
                        <Lock size={16} aria-hidden="true" />
                        {x}
                      </li>
                    ))}
                  </ul>
                </div>
                <div>
                  <h3>Also Ask Before</h3>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={!p.runScripts}
                      onChange={(e) =>
                        change({ runScripts: !e.target.checked })
                      }
                    />
                    <span>
                      Running saved Scripts and Flows
                      <small>They can stop, deploy or change anything.</small>
                    </span>
                  </label>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={!p.runProduction}
                      onChange={(e) =>
                        change({ runProduction: !e.target.checked })
                      }
                    />
                    <span>
                      Restarting containers on production Servers
                      <small>Servers tagged prod or production.</small>
                    </span>
                  </label>
                </div>
              </div>
            </>
          )}
          <ErrorBox error={error} />
          <div className="form-actions">
            {note && (
              <span role="status" className="help-text">
                {note}
              </span>
            )}
            <button type="submit" className="primary">
              Save YOLO Mode
            </button>
          </div>
        </form>
      </Panel>
      {(saved?.allowed || active.length > 0) && (
        <Panel title="On Right Now">
          {active.length === 0 ? (
            <p className="muted small">Nobody has YOLO Mode on.</p>
          ) : (
            <div className="table-wrap">
              <table className="data-table yolo-active">
                <caption className="sr-only">
                  Everyone who has YOLO Mode on
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Person</th>
                    <th scope="col">Time Left</th>
                    <th scope="col">Without Asking</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {active.map((y) => (
                    <tr key={y.id}>
                      <th scope="row" data-label="Person">
                        {y.username}
                        <small>
                          {y.method === "password"
                            ? "Confirmed with a password"
                            : "SSO, confirmed step by step"}
                        </small>
                      </th>
                      <td data-label="Time Left">
                        <TimeLeft y={y} />
                      </td>
                      <td data-label="Without Asking">
                        {y.acted} {y.acted === 1 ? "action" : "actions"},{" "}
                        {usd(y.spentUsd)}
                      </td>
                      <td>
                        <button type="button" onClick={() => void end(y)}>
                          End
                          <span className="sr-only">
                            {" "}
                            YOLO Mode of {y.username}
                          </span>
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p className="muted small">
            Administrators can end anyone's. What a conversation is about stays
            private to its person.
          </p>
        </Panel>
      )}
    </>
  );
}
