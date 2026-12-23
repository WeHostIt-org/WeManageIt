import { useEffect, useState, type FormEvent } from "react";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import type { Settings } from "./model";

type Read = ReturnType<typeof useList<Settings>>;

export default function SettingsPanel({ read }: { read: Read }) {
  return (
    <ListState read={read} loading="Loading settings" empty={null}>
      {read.data && (
        <Form settings={read.data} onSaved={() => void read.retry()} />
      )}
    </ListState>
  );
}

function Form({
  settings,
  onSaved,
}: {
  settings: Settings;
  onSaved: () => void;
}) {
  const [s, setSettings] = useState(settings),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  useEffect(() => setSettings(settings), [settings.version]);
  const set = (p: Partial<Settings>) => {
    setSaved(false);
    setSettings((old) => ({ ...old, ...p }));
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const { gatewayProblem: _, approvals: __, ...input } = s;
      await api("/devices/settings", "PUT", input);
      setSaved(true);
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const check = (
    key: "selfService" | "assist" | "assistControl" | "approvePatches",
    label: string,
    text: string,
  ) => (
    <div>
      <label className="check">
        <input
          type="checkbox"
          checked={s[key]}
          onChange={(e) => set({ [key]: e.target.checked })}
        />
        {label}
      </label>
      <p className="muted">{text}</p>
    </div>
  );
  const number = (
    key:
      | "codeHours"
      | "inventoryHours"
      | "assistMinutes"
      | "consentSeconds"
      | "warrantyDays",
    label: string,
    min: number,
    max: number,
  ) => (
    <Field label={label}>
      <input
        type="number"
        min={min}
        max={max}
        value={s[key]}
        onChange={(e) => set({ [key]: Number(e.target.value) })}
      />
    </Field>
  );
  return (
    <form className="panel update-settings" onSubmit={submit}>
      <ErrorBox error={error} />
      {saved && (
        <div className="success" role="status">
          Settings saved.
        </div>
      )}
      <h2>Enrolment and Reports</h2>
      {check(
        "selfService",
        "People Add Their Own Workstation",
        "Anybody who signs in may make an install code for themselves. Every device still waits for approval.",
      )}
      {number("codeHours", "Install Codes Last (Hours)", 1, 168)}
      {number("inventoryHours", "Read Each Device Every (Hours)", 1, 168)}
      <h2>Remote Assistance</h2>
      {check(
        "assist",
        "Allow Remote Assistance",
        "The person at the device is asked every time. Nothing is shared without a yes.",
      )}
      {s.assist && s.gatewayProblem && (
        <p className="notice" role="status">
          Screens cannot open yet: {s.gatewayProblem}.
        </p>
      )}
      {s.assist && (
        <>
          {check(
            "assistControl",
            "Allow Mouse and Keyboard",
            "Otherwise sessions only look. The question says which it is.",
          )}
          <Field label="Recording">
            <select
              value={s.assistRecording}
              onChange={(e) =>
                set({
                  assistRecording: e.target
                    .value as Settings["assistRecording"],
                })
              }
            >
              <option value="never">Never</option>
              <option value="optional">When Asked For</option>
              <option value="always">Always</option>
            </select>
          </Field>
          {number("assistMinutes", "Longest Session (Minutes)", 5, 240)}
          {number("consentSeconds", "Wait for an Answer (Seconds)", 15, 300)}
        </>
      )}
      <h2>Patching and Lifecycle</h2>
      {check(
        "approvePatches",
        "Approve Patch Runs",
        s.approvals
          ? "Another administrator approves each run before it starts."
          : "Approvals are not part of this edition, so turn this off to patch.",
      )}
      {number("warrantyDays", "Warranty Ends Soon Within (Days)", 1, 730)}
      <div className="button-row">
        <button className="primary" type="submit" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}
