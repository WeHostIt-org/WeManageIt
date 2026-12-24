// The SLO wizard: what counts as good, the target and window with what is
// never held against it, then its name, service and alerts.
import { useState } from "react";
import { api, message } from "../../../lib/api";
import { shownZone, timeZones } from "../../../lib/datetime";
import { currentEdition, serves } from "../../../lib/edition";
import { useList } from "../../../lib/liststate";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { loadFolders } from "./api";
import { Code, LiveForm, useLiveForm, useLoad } from "./common";
import {
  blankSLO,
  burnWindows,
  defaultBurn,
  duration,
  sources,
  withSource,
  type Burn,
  type SLI,
  type SLO,
  type SLOInput,
  type Source,
} from "./slo";

type Named = { id: string; name: string };
type Set = (change: Partial<SLOInput>) => void;

const steps = ["Good Events", "Target and Window", "Name and Alerts"];

/** offered are the sources this installation can measure; the one in use
 * stays, so that an SLO can still be edited. */
export const offered = (inUse?: Source) =>
  sources.filter(
    (s) => !s.edition || s.id === inUse || serves(currentEdition(), s.edition),
  );

export function SLOWizard({
  slo,
  latest,
  onClose,
  onSaved,
}: {
  slo: SLO | null;
  latest: SLO | null | undefined;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [step, setStep] = useState(1);
  const [s, setS] = useState<SLOInput>(() =>
    slo ? inputOf(slo) : firstInput(),
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const live = useLiveForm(latest, {
    values: s,
    init: inputOf,
    apply: setS,
    version: (x) => x.version,
  });
  const set: Set = (change) => setS((old) => ({ ...old, ...change }));
  const save = () => {
    setBusy(true);
    setError("");
    (slo
      ? api(`/observe/slos/${slo.id}`, "PUT", {
          ...s,
          version: live.base?.version ?? slo.version,
        })
      : api("/observe/slos", "POST", s)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title={slo ? `Edit ${slo.name}` : "New SLO"} onClose={onClose} wide>
      <ol className="ox-steps" aria-label="Steps">
        {steps.map((t, i) => (
          <li key={t} aria-current={step === i + 1 ? "step" : undefined}>
            {i + 1}. {t}
          </li>
        ))}
      </ol>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (step < 3) setStep(step + 1);
          else save();
        }}
      >
        {step === 1 && <Indicator s={s} set={set} inUse={slo?.sli.type} />}
        {step === 2 && <Objective s={s} set={set} />}
        {step === 3 && <Details s={s} set={set} />}
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          {step > 1 && (
            <button type="button" onClick={() => setStep(step - 1)}>
              Back
            </button>
          )}
          <button type="submit" className="primary" disabled={busy}>
            {step < 3
              ? "Next"
              : busy
                ? "Saving…"
                : slo
                  ? "Save SLO"
                  : "Create SLO"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

const firstInput = (): SLOInput => {
  const s = blankSLO();
  const type = offered()[0].id;
  return { ...s, sli: withSource(s.sli, type) };
};

/** inputOf keeps what the form edits; the rest of an SLO is Core's. */
export const inputOf = (x: SLO): SLOInput => ({
  name: x.name,
  description: x.description,
  folderId: x.folderId,
  sli: x.sli,
  target: x.target,
  windowDays: x.windowDays,
  window: x.window || "rolling",
  timeZone: x.timeZone,
  serviceId: x.serviceId,
  owner: x.owner,
  tier: x.tier,
  runbookUrl: x.runbookUrl,
  exclusions: { maintenance: x.exclusions?.maintenance ?? [] },
  public: x.public,
  alerting: x.alerting,
  labels: x.labels,
  version: x.version,
});

export function Indicator({
  s,
  set,
  inUse,
}: {
  s: SLOInput;
  set: Set;
  inUse?: Source;
}) {
  const src = sources.find((x) => x.id === s.sli.type) ?? sources[0];
  const sli = (change: Partial<SLI>) => set({ sli: { ...s.sli, ...change } });
  return (
    <>
      <Field label="What to Measure" hint={src.good} keepHint>
        <select
          value={s.sli.type}
          onChange={(e) =>
            set({ sli: withSource(s.sli, e.target.value as Source) })
          }
        >
          {offered(inUse).map((x) => (
            <option key={x.id} value={x.id}>
              {x.label}
            </option>
          ))}
        </select>
      </Field>
      {src.path && (
        <ObjectPicker
          path={src.path}
          what={src.what ?? ""}
          value={s.sli.ref ?? ""}
          name={s.sli.name}
          onChange={(ref) => sli({ ref, name: undefined })}
        />
      )}
      {s.sli.type === "latency" && (
        <Field label="Answers Within (Milliseconds)" required>
          <input
            type="number"
            min={1}
            max={600000}
            required
            value={s.sli.threshold ?? 500}
            onChange={(e) => sli({ threshold: Number(e.target.value) })}
          />
        </Field>
      )}
      {s.sli.type === "ratio" && (
        <>
          <Field label="Good Events">
            <div>
              <Code
                value={s.sli.good ?? ""}
                onChange={(good) => sli({ good })}
                language="promql"
                label="Good events query"
              />
            </div>
          </Field>
          <Field label="All Events">
            <div>
              <Code
                value={s.sli.total ?? ""}
                onChange={(total) => sli({ total })}
                language="promql"
                label="All events query"
              />
            </div>
          </Field>
        </>
      )}
      {s.sli.type === "threshold" && (
        <>
          <Field label="Measurement (a Gauge)">
            <div>
              <Code
                value={s.sli.query ?? ""}
                onChange={(query) => sli({ query })}
                language="promql"
                label="Measurement query"
              />
            </div>
          </Field>
          <div className="ox-grid">
            <Field label="Good When It Is">
              <select
                value={s.sli.op}
                onChange={(e) => sli({ op: e.target.value })}
              >
                <option value="lt">Below</option>
                <option value="le">At Most</option>
                <option value="gt">Above</option>
                <option value="ge">At Least</option>
              </select>
            </Field>
            <Field label="Threshold">
              <input
                type="number"
                step="any"
                value={s.sli.threshold ?? 0}
                onChange={(e) => sli({ threshold: Number(e.target.value) })}
              />
            </Field>
          </div>
        </>
      )}
    </>
  );
}

function ObjectPicker({
  path,
  what,
  value,
  name,
  onChange,
}: {
  path: string;
  what: string;
  value: string;
  name?: string;
  onChange: (id: string) => void;
}) {
  const read = useList<Named[]>(path);
  const list = [...(read.data ?? [])].sort((a, b) =>
    a.name.localeCompare(b.name),
  );
  return (
    <Field
      label={what}
      required
      error={read.error ? message(read.error) : undefined}
      hint={read.phase === "empty" ? "There is none you may read." : undefined}
      keepHint
    >
      <select
        value={value}
        required
        onChange={(e) => onChange(e.target.value)}
        aria-busy={read.phase === "loading" || undefined}
      >
        <option value="">
          {read.phase === "loading" ? "Loading…" : "Choose One"}
        </option>
        {value && !list.some((x) => x.id === value) && (
          <option value={value}>{name || value}</option>
        )}
        {list.map((x) => (
          <option key={x.id} value={x.id}>
            {x.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** budgetHint says what a target allows, in time. */
export const budgetHint = (s: Pick<SLOInput, "target" | "windowDays">) =>
  s.target > 0 && s.target < 1
    ? `Allows ${duration((1 - s.target) * s.windowDays * 1440)} of failure.`
    : "Between 0 and 100, such as 99.9.";

export function Objective({ s, set }: { s: SLOInput; set: Set }) {
  const month = s.window === "calendar-month";
  const withWindows = serves(currentEdition(), "uptime");
  const windows = useList<{ id: string; title: string }[]>(
    withWindows ? "/uptime/maintenance" : null,
  );
  const chosen = s.exclusions.maintenance;
  const known = windows.data ?? [];
  const list = [
    ...known,
    ...chosen
      .filter((id) => !known.some((w) => w.id === id))
      .map((id) => ({ id, title: "A window you may not see" })),
  ];
  return (
    <>
      <div className="ox-grid ox-fields">
        <Field label="Target (Percent Good)" hint={budgetHint(s)} keepHint>
          <input
            type="number"
            min={1}
            max={99.9999}
            step="any"
            required
            value={+(s.target * 100).toFixed(4)}
            onChange={(e) =>
              set({ target: +(Number(e.target.value) / 100).toFixed(8) })
            }
          />
        </Field>
        <Field label="Window">
          <select
            value={month ? "month" : String(s.windowDays)}
            onChange={(e) =>
              e.target.value === "month"
                ? set({
                    window: "calendar-month",
                    windowDays: 30,
                    timeZone: s.timeZone || shownZone(),
                  })
                : set({
                    window: "rolling",
                    windowDays: Number(e.target.value),
                    timeZone: undefined,
                  })
            }
          >
            {[7, 28, 30, 90].map((d) => (
              <option key={d} value={d}>
                Last {d} Days
              </option>
            ))}
            <option value="month">Calendar Month</option>
          </select>
        </Field>
        {month && (
          <Field label="Time Zone">
            <select
              value={s.timeZone ?? "UTC"}
              onChange={(e) => set({ timeZone: e.target.value })}
            >
              {[...new Set([s.timeZone ?? "UTC", ...timeZones()])].map((z) => (
                <option key={z}>{z}</option>
              ))}
            </select>
          </Field>
        )}
      </div>
      {list.length > 0 && (
        <fieldset className="ox-checks slo-windows">
          <legend>Maintenance Never Held Against It</legend>
          {list.map((w) => (
            <label key={w.id} className="check">
              <input
                type="checkbox"
                checked={chosen.includes(w.id)}
                onChange={(e) =>
                  set({
                    exclusions: {
                      maintenance: e.target.checked
                        ? [...chosen, w.id]
                        : chosen.filter((x) => x !== w.id),
                    },
                  })
                }
              />
              {w.title}
            </label>
          ))}
        </fieldset>
      )}
      {windows.error && <ErrorBox error={message(windows.error)} />}
    </>
  );
}

export function Details({ s, set }: { s: SLOInput; set: Set }) {
  const folders = useLoad(loadFolders, [], {
    keys: ["api:/dashboard-folders"],
  });
  const withServices = serves(currentEdition(), "inventory");
  const services = useList<{ items: Named[] }>(
    withServices ? "/inventory/assets?kind=service&limit=500" : null,
  );
  const named = services.data?.items ?? [];
  const alerting = (change: Partial<SLOInput["alerting"]>) =>
    set({ alerting: { ...s.alerting, ...change } });
  return (
    <>
      <div className="ox-grid ox-fields">
        <Field label="Name" required>
          <input
            value={s.name}
            onChange={(e) => set({ name: e.target.value })}
            required
            maxLength={150}
          />
        </Field>
        {withServices && (
          <Field
            label="Service"
            helpDoc="observe.slos"
            hint="Its alerts go to the service's on-call, and it is listed under it."
            error={services.error ? message(services.error) : undefined}
          >
            <select
              value={s.serviceId ?? ""}
              onChange={(e) =>
                set({ serviceId: e.target.value, serviceName: undefined })
              }
            >
              <option value="">None</option>
              {s.serviceId && !named.some((x) => x.id === s.serviceId) && (
                <option value={s.serviceId}>
                  {s.serviceName || "Service you may not see"}
                </option>
              )}
              {named.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Owner">
          <input
            value={s.owner ?? ""}
            maxLength={150}
            onChange={(e) => set({ owner: e.target.value })}
          />
        </Field>
        <Field label="Tier">
          <select
            value={s.tier ?? 0}
            onChange={(e) => set({ tier: Number(e.target.value) })}
          >
            <option value={0}>None</option>
            <option value={1}>1 (Most Important)</option>
            <option value={2}>2</option>
            <option value={3}>3</option>
            <option value={4}>4</option>
          </select>
        </Field>
        <Field label="Folder">
          <select
            value={s.folderId}
            onChange={(e) => set({ folderId: e.target.value })}
          >
            <option value="">General</option>
            {(folders.data ?? []).map((f) => (
              <option key={f.id} value={f.id}>
                {f.title}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Runbook" hint="A web address, added to its alerts.">
          <input
            value={s.runbookUrl ?? ""}
            placeholder="https://example.com/runbook"
            maxLength={2000}
            onChange={(e) => set({ runbookUrl: e.target.value })}
          />
        </Field>
      </div>
      <Field label="Description">
        <textarea
          rows={2}
          value={s.description}
          maxLength={2000}
          onChange={(e) => set({ description: e.target.value })}
        />
      </Field>
      <fieldset className="ox-checks">
        <legend>Alerts</legend>
        <BurnAlert
          label="Alert on a Fast Burn"
          on={s.alerting.fastBurn}
          burn={s.alerting.fast}
          initial={defaultBurn.fast}
          windowDays={s.windowDays}
          onToggle={(fastBurn) => alerting({ fastBurn })}
          onChange={(fast) => alerting({ fast })}
        />
        <BurnAlert
          label="Alert on a Slow Burn"
          on={s.alerting.slowBurn}
          burn={s.alerting.slow}
          initial={defaultBurn.slow}
          windowDays={s.windowDays}
          onToggle={(slowBurn) => alerting({ slowBurn })}
          onChange={(slow) => alerting({ slow })}
        />
      </fieldset>
      <label className="check">
        <input
          type="checkbox"
          checked={s.public ?? false}
          onChange={(e) => set({ public: e.target.checked })}
        />
        Allow on Public Status Pages
      </label>
      {s.public && (
        <p className="small" role="note">
          Anyone can read its name, target and result on status pages that show
          it, and on its badge.
        </p>
      )}
    </>
  );
}

const hours: Record<string, number> = {
  "5m": 1 / 12,
  "15m": 0.25,
  "30m": 0.5,
  "1h": 1,
  "2h": 2,
  "6h": 6,
  "1d": 24,
  "3d": 72,
};

/** burnWords says what a burn alert means: how much of the budget is gone
 * when it fires. */
export const burnWords = (b: Burn, windowDays: number) =>
  `Fires while the budget burns ${b.factor}× too fast over ${b.long} and ${b.short}: ${+((b.factor * hours[b.long] * 100) / (windowDays * 24)).toFixed(1)}% of it is spent in ${b.long}.`;

export function BurnAlert({
  label,
  on,
  burn,
  initial,
  windowDays,
  onToggle,
  onChange,
}: {
  label: string;
  on: boolean;
  burn?: Burn;
  initial: Burn;
  windowDays: number;
  onToggle: (v: boolean) => void;
  onChange: (b: Burn | undefined) => void;
}) {
  const b = burn ?? initial;
  const change = (x: Partial<Burn>) => onChange({ ...b, ...x });
  return (
    <div className="slo-burn">
      <label className="check">
        <input
          type="checkbox"
          checked={on}
          onChange={(e) => onToggle(e.target.checked)}
        />
        {label}
      </label>
      {on && (
        <>
          <p className="ox-detail">{burnWords(b, windowDays)}</p>
          <details open={!!burn}>
            <summary>Tune This Alert</summary>
            <div className="ox-grid">
              {(["long", "short"] as const).map((k) => (
                <Field
                  key={k}
                  label={k === "long" ? "Long Window" : "Short Window"}
                >
                  <select
                    value={b[k]}
                    onChange={(e) => change({ [k]: e.target.value })}
                  >
                    {burnWindows.map((w) => (
                      <option key={w}>{w}</option>
                    ))}
                  </select>
                </Field>
              ))}
              <Field label="Times Too Fast">
                <input
                  type="number"
                  min={0.1}
                  max={1000}
                  step="any"
                  value={b.factor}
                  onChange={(e) => change({ factor: Number(e.target.value) })}
                />
              </Field>
              <Field label="For (Minutes)">
                <input
                  type="number"
                  min={0}
                  max={1440}
                  value={b.forMinutes}
                  onChange={(e) =>
                    change({ forMinutes: Number(e.target.value) })
                  }
                />
              </Field>
              <Field label="Severity">
                <select
                  value={b.severity}
                  onChange={(e) => change({ severity: e.target.value })}
                >
                  <option value="critical">Critical</option>
                  <option value="warning">Warning</option>
                  <option value="info">Info</option>
                </select>
              </Field>
            </div>
            {burn && (
              <button type="button" onClick={() => onChange(undefined)}>
                Use the Defaults
              </button>
            )}
          </details>
        </>
      )}
    </div>
  );
}
