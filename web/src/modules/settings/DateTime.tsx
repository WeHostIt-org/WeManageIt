// Date and time settings: the person's own (Your Account) and the instance
// default (General, administrators). Both use lib/datetime.ts, the one
// formatter every page uses.
import { SuggestInput } from "../../components/Combobox";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { CalendarClock } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  autoPrefs,
  browserZone,
  firstDayOfWeek,
  formatDate,
  formatDateTime,
  mergePrefs,
  savedDateTimePrefs,
  shownZone,
  timeZones,
  validZone,
  zoneLabel,
  type Clock,
  type DateFormat,
  type DateTimePrefs,
  type WeekStart,
} from "../../lib/datetime";
import {
  loadDateTimePrefs,
  saveInstanceDateTimePrefs,
  saveOwnDateTimePrefs,
  useDateTimePrefs,
} from "../../lib/datetime-sync";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { HelpTip } from "../../components/HelpTip";

const formatNames: Record<DateFormat, string> = {
  auto: "Automatic",
  ymd: "Year-Month-Day",
  dmy: "Day/Month/Year",
  mdy: "Month/Day/Year",
  dmony: "Day Month Year",
};
const clockNames: [Clock, string][] = [
  ["auto", "Automatic"],
  ["12", "12-Hour"],
  ["24", "24-Hour"],
];
const weekNames: [WeekStart, string][] = [
  ["auto", "Automatic"],
  ["monday", "Monday"],
  ["sunday", "Sunday"],
  ["saturday", "Saturday"],
];
const dayNames = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

// useNow is the current minute, for live examples.
function useNow() {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 30_000);
    return () => clearInterval(t);
  }, []);
  return now;
}

// DateTimeFields edits one level of preferences. fallback is what "auto"
// falls back to (the instance default for a person, the browser for the
// instance), for the examples.
function DateTimeFields({
  value,
  fallback,
  onChange,
  name,
}: {
  value: DateTimePrefs;
  fallback: DateTimePrefs;
  onChange: (v: DateTimePrefs) => void;
  name: string;
}) {
  const now = useNow();
  const zones = useMemo(() => timeZones(), []);
  const [zoneText, setZoneText] = useState(
    value.timeZone === "auto" ? "" : value.timeZone,
  );
  useEffect(
    () => setZoneText(value.timeZone === "auto" ? "" : value.timeZone),
    [value.timeZone],
  );
  const zoneBad = zoneText.trim() !== "" && !validZone(zoneText.trim());
  const shown = mergePrefs(value, fallback);
  const example = (f: DateFormat) =>
    formatDate(now, undefined, {
      ...shown,
      dateFormat: f === "auto" ? fallback.dateFormat : f,
    });
  const autoZone =
    fallback.timeZone === "auto" ? browserZone() : fallback.timeZone;
  return (
    <>
      <Field
        label="Time Zone"
        error={zoneBad ? "Choose a time zone from the list" : undefined}
      >
        <SuggestInput
          suggestions={zones.map((z) => ({
            value: z,
            // The label is the name with its offset, such as "(UTC+01:00)".
            detail: zoneLabel(z, now)
              .replace(z, "")
              .replace(/[()]/g, "")
              .trim(),
          }))}
          value={zoneText}
          placeholder={"Automatic: " + autoZone}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            const v = e.target.value;
            setZoneText(v);
            if (v.trim() === "") onChange({ ...value, timeZone: "auto" });
            else if (validZone(v.trim()))
              onChange({ ...value, timeZone: v.trim() });
          }}
        />
      </Field>
      <fieldset className="datetime-formats">
        <legend>Date Format</legend>
        {(Object.keys(formatNames) as DateFormat[]).map((f) => (
          <label key={f} className="check">
            <input
              type="radio"
              name={name + "-format"}
              checked={value.dateFormat === f}
              onChange={() => onChange({ ...value, dateFormat: f })}
            />
            {formatNames[f]}
            <span className="muted datetime-example">{example(f)}</span>
          </label>
        ))}
      </fieldset>
      <fieldset className="segmented">
        <legend>Clock</legend>
        {clockNames.map(([c, label]) => (
          <label key={c}>
            <input
              type="radio"
              name={name + "-clock"}
              checked={value.clock === c}
              onChange={() => onChange({ ...value, clock: c })}
            />
            {label}
          </label>
        ))}
      </fieldset>
      <fieldset className="segmented">
        <legend>First Day of the Week</legend>
        {weekNames.map(([w, label]) => (
          <label key={w}>
            <input
              type="radio"
              name={name + "-week"}
              checked={value.weekStart === w}
              onChange={() => onChange({ ...value, weekStart: w })}
            />
            {label}
          </label>
        ))}
      </fieldset>
      <p className="datetime-preview" aria-live="polite">
        <strong>Preview</strong>{" "}
        <output>
          {formatDateTime(
            now,
            {
              weekday: "short",
              year: "numeric",
              month: "short",
              day: "numeric",
              hour: "numeric",
              minute: "2-digit",
            },
            shown,
          )}
        </output>{" "}
        <span className="muted">
          {shownZone(shown)} · Weeks start on {dayNames[firstDayOfWeek(shown)]}
        </span>
      </p>
    </>
  );
}

/** DateTimePreferences is the person's own date and time settings, saved
 * to their account at once. */
export function DateTimePreferences() {
  const [saved, setSaved] = useState(savedDateTimePrefs);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  useDateTimePrefs();
  useEffect(() => {
    void loadDateTimePrefs().then((s) => s && setSaved(s));
  }, []);
  async function choose(own: DateTimePrefs) {
    setSaved({ ...saved, own });
    setError("");
    try {
      setSaved(await saveOwnDateTimePrefs(own));
      setStatus("Saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section
      className="panel datetime-settings"
      aria-labelledby="datetime-title"
    >
      <h3 id="datetime-title">
        <CalendarClock size={20} aria-hidden="true" />
        Date and Time
      </h3>
      <HelpTip doc="settings.date-time" className="muted">
        Saved to your account. Automatic uses the instance default, then this
        browser.
      </HelpTip>
      <ErrorBox error={error} />
      <DateTimeFields
        name="own"
        value={saved.own}
        fallback={saved.instance}
        onChange={(own) => void choose(own)}
      />
      <div className="datetime-actions">
        <button
          type="button"
          onClick={() => void choose({ ...autoPrefs })}
          disabled={JSON.stringify(saved.own) === JSON.stringify(autoPrefs)}
        >
          Reset Date and Time
        </button>
        <span className="muted" role="status">
          {status}
        </span>
      </div>
    </section>
  );
}

/** DateTimeDefaults is the instance default, for administrators: what
 * people without their own choice see, and what emails and reports use. */
export function DateTimeDefaults() {
  const [base, setBase] = useState<DateTimePrefs>(
    () => savedDateTimePrefs().instance,
  );
  const [form, setForm] = useState(base);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const dirty = JSON.stringify(form) !== JSON.stringify(base);
  const read = async () => {
    const p = await api<DateTimePrefs>("/settings/datetime");
    setBase(p);
    setForm(p);
  };
  const live = useSettingsCard(
    "datetime-defaults",
    ["api:/settings/datetime"],
    read,
    dirty,
  );
  useEffect(() => {
    void read().catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const p = await saveInstanceDateTimePrefs(form);
      setBase(p);
      setForm(p);
      setNotice("Saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel datetime-settings" aria-label="Date and time">
      <h3>
        <CalendarClock size={20} aria-hidden="true" />
        Date and Time Defaults
      </h3>
      <HelpTip doc="settings.date-time" className="muted">
        For people who keep Automatic, and for emails, digests and reports.
        Automatic uses each browser; emails use UTC.
      </HelpTip>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <form onSubmit={save}>
        <DateTimeFields
          name="instance"
          value={form}
          fallback={autoPrefs}
          onChange={setForm}
        />
        <button className="primary" disabled={busy || !dirty}>
          Save Defaults
        </button>
      </form>
    </section>
  );
}
