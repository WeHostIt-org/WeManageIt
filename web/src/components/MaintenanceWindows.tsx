import { Field } from "./ui";
import { inWeekOrder } from "../lib/datetime";

// Window is a weekly maintenance window: days (0 is Sunday) from start to
// end (HH:MM) in an IANA timezone.
export type Window = {
  name: string;
  days: number[];
  start: string;
  end: string;
  timezone: string;
};

const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

// WindowsEditor edits a list of maintenance windows.
export function WindowsEditor({
  windows,
  onChange,
}: {
  windows: Window[];
  onChange: (windows: Window[]) => void;
}) {
  const setWindow = (i: number, change: Partial<Window>) =>
    onChange(windows.map((w, j) => (j === i ? { ...w, ...change } : w)));
  return (
    <>
      {windows.map((w, i) => (
        <fieldset
          key={i}
          className="backup-source"
          aria-label={"Window " + (i + 1)}
        >
          <div className="form-grid">
            <Field label="Window name">
              <input
                value={w.name}
                onChange={(e) => setWindow(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Window timezone">
              <input
                value={w.timezone}
                onChange={(e) => setWindow(i, { timezone: e.target.value })}
              />
            </Field>
            <Field label="Starts">
              <input
                type="time"
                value={w.start}
                onChange={(e) => setWindow(i, { start: e.target.value })}
              />
            </Field>
            <Field label="Ends">
              <input
                type="time"
                value={w.end}
                onChange={(e) => setWindow(i, { end: e.target.value })}
              />
            </Field>
          </div>
          <div className="automation-days">
            {inWeekOrder(dayNames).map(([d, n]) => (
              <label className="check" key={d}>
                <input
                  type="checkbox"
                  checked={w.days.includes(n)}
                  onChange={(e) =>
                    setWindow(i, {
                      days: e.target.checked
                        ? [...w.days, n].sort()
                        : w.days.filter((x) => x !== n),
                    })
                  }
                />
                {d}
              </label>
            ))}
            <button
              type="button"
              onClick={() => onChange(windows.filter((_, j) => j !== i))}
            >
              Remove
            </button>
          </div>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() =>
          onChange([
            ...windows,
            {
              name: "Nightly",
              days: [1, 2, 3, 4, 5],
              start: "02:00",
              end: "04:00",
              timezone: "UTC",
            },
          ])
        }
      >
        Add Window
      </button>
    </>
  );
}
