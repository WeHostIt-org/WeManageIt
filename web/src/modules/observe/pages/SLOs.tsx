import { LoadingPlaceholder } from "../../../components/Skeleton";
// SLOs (#observe/slos): objectives with their target, what was achieved,
// the error budget left and burn rates; a wizard creates one from a ratio
// of good to total events or a threshold on a gauge.
import { useState } from "react";
import { Plus } from "lucide-react";
import { allows, api, message, type User } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import {
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../../components/workspace";
import { loadFolders, percent, type Folder } from "./api";
import { Code, LiveForm, useLiveForm, useLoad } from "./common";

type SLI = {
  type: "ratio" | "threshold";
  good?: string;
  total?: string;
  query?: string;
  op?: string;
  threshold?: number;
};
type SLOInput = {
  name: string;
  description: string;
  folderId: string;
  sli: SLI;
  target: number;
  windowDays: number;
  alerting: {
    fastBurn: boolean;
    slowBurn: boolean;
    labels: Record<string, string>;
    annotations: Record<string, string>;
  };
  labels: Record<string, string>;
  version?: number;
};
type SLO = SLOInput & {
  id: string;
  createdBy: string;
  updatedAt: string;
  rules: string[];
};
type Report = {
  sli: SLI;
  target: number;
  window: string;
  achieved: number | null;
  budgetRemaining: number | null;
  burnRates: Record<string, number | null>;
  errors?: string[];
};

function budgetTone(b: number | null): [Tone, string] {
  if (b === null) return ["unknown", "Unknown"];
  if (b <= 0) return ["bad", "Exhausted"];
  if (b < 0.25) return ["warn", "Running low"];
  return ["good", "Healthy"];
}

export default function SLOs({ user }: { user: User }) {
  const canWrite = allows(user.role, "operator");
  const slos = useLoad(() => api<SLO[]>("/observe/slos"), [], {
    keys: ["api:/observe/slos"],
  });
  const folders = useLoad(loadFolders, [], {
    keys: ["api:/dashboard-folders"],
  });
  const [editing, setEditing] = useState<SLO | "new" | null>(null);
  const [error, setError] = useState("");
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "SLOs" }]}
        title="Service Level Objectives"
        meta="Targets for how often a service is good, and how fast the error budget burns"
        actions={
          canWrite && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing("new")}
            >
              <Plus size={16} aria-hidden="true" /> New SLO
            </button>
          )
        }
      />
      <ErrorBox error={error || slos.error} />
      {slos.loading && !slos.data && (
        <LoadingPlaceholder label="Loading SLOs…" />
      )}
      {slos.data && slos.data.length === 0 && (
        <Empty
          title="No SLOs Yet"
          action={
            canWrite ? (
              <button type="button" onClick={() => setEditing("new")}>
                New SLO
              </button>
            ) : undefined
          }
        >
          An SLO measures an indicator, such as the share of successful
          requests, against a target over 7 to 30 days, and can alert when the
          budget burns too fast.
        </Empty>
      )}
      {slos.data && slos.data.length > 0 && (
        <Panel title="Objectives" meta={String(slos.data.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="SLOs"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">SLO</th>
                  <th scope="col" className="num">
                    Target
                  </th>
                  <th scope="col" className="num">
                    Achieved
                  </th>
                  <th scope="col">Error budget left</th>
                  <th scope="col">Burn rate (1 h · 6 h · 1 d · 3 d)</th>
                  <th scope="col">Alerting</th>
                  {canWrite && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {slos.data.map((s) => (
                  <SLORow
                    key={s.id}
                    slo={s}
                    canWrite={canWrite}
                    onEdit={() => setEditing(s)}
                    onDelete={async () => {
                      if (
                        await confirmAction({
                          title: `Delete SLO “${s.name}”?`,
                          body: "Its alert rules are deleted too.",
                          confirmLabel: "Delete SLO",
                          danger: true,
                        })
                      )
                        api(`/observe/slos/${s.id}`, "DELETE")
                          .then(() => slos.reload())
                          .catch((e) => setError(message(e)));
                    }}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <SLOWizard
          slo={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : slos.data?.find((x) => x.id === editing.id)
          }
          folders={folders.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void slos.reload();
          }}
        />
      )}
    </div>
  );
}

function SLORow({
  slo,
  canWrite,
  onEdit,
  onDelete,
}: {
  slo: SLO;
  canWrite: boolean;
  onEdit: () => void;
  onDelete: () => void;
}) {
  // Its burn rules publish the SLO when their state changes.
  const report = useLoad(
    () => api<Report>(`/observe/slos/${slo.id}/report`),
    [slo.id, slo.version],
    {
      keys: [`api:/observe/slos/${slo.id}`],
      poll: 60_000,
    },
  );
  const r = report.data;
  const [tone, word] = budgetTone(r?.budgetRemaining ?? null);
  const burn = (k: string) => {
    const v = r?.burnRates?.[k];
    return v === null || v === undefined ? "Unknown" : v.toFixed(2) + "×";
  };
  const fast = (r?.burnRates?.["1h"] ?? 0) > 14.4;
  return (
    <tr>
      <th scope="row">
        {slo.name}
        <span className="ox-detail">
          {slo.sli.type === "ratio"
            ? "Good ÷ total"
            : `Threshold ${slo.sli.op} ${slo.sli.threshold}`}{" "}
          · {slo.windowDays} days
          {slo.description ? ` · ${slo.description}` : ""}
        </span>
      </th>
      <td className="num">{percent(slo.target, 2)}</td>
      <td className="num">
        {report.loading && !r ? "…" : percent(r?.achieved, 3)}
      </td>
      <td>
        {report.error ? (
          <Status tone="unknown">Not measured: {report.error}</Status>
        ) : (
          <Status tone={tone}>
            {percent(r?.budgetRemaining, 1)} · {word}
          </Status>
        )}
        {r?.errors?.map((e) => (
          <span className="ox-detail" key={e}>
            {e}
          </span>
        ))}
      </td>
      <td>
        {burn("1h")} · {burn("6h")} · {burn("1d")} · {burn("3d")}
        {fast && <Status tone="bad">Fast burn</Status>}
      </td>
      <td>
        {slo.alerting.fastBurn || slo.alerting.slowBurn ? (
          <Status tone="good">
            {[slo.alerting.fastBurn && "Fast", slo.alerting.slowBurn && "Slow"]
              .filter(Boolean)
              .join(" and ")}{" "}
            burn
          </Status>
        ) : (
          <Status tone="neutral">Off</Status>
        )}
      </td>
      {canWrite && (
        <td>
          <div className="button-row">
            <button type="button" onClick={onEdit}>
              Edit
            </button>
            <button type="button" onClick={onDelete}>
              Delete
            </button>
          </div>
        </td>
      )}
    </tr>
  );
}

function SLOWizard({
  slo,
  latest,
  folders,
  onClose,
  onSaved,
}: {
  slo: SLO | null;
  latest: SLO | null | undefined;
  folders: Folder[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [step, setStep] = useState(1);
  const [s, setS] = useState<SLOInput>(
    () =>
      slo ?? {
        name: "",
        description: "",
        folderId: "",
        sli: { type: "ratio", good: "", total: "" },
        target: 0.995,
        windowDays: 28,
        alerting: {
          fastBurn: true,
          slowBurn: true,
          labels: {},
          annotations: {},
        },
        labels: {},
      },
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const live = useLiveForm(latest, {
    values: s,
    init: (x: SLO) => x as SLOInput,
    apply: setS,
    version: (x) => x.version,
  });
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
  const steps = ["Indicator", "Target and window", "Name and alerting"];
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
        {step === 1 && (
          <>
            <fieldset className="segmented">
              <legend>The indicator (SLI)</legend>
              <label>
                <input
                  type="radio"
                  name="sli"
                  checked={s.sli.type === "ratio"}
                  onChange={() =>
                    setS({
                      ...s,
                      sli: {
                        type: "ratio",
                        good: s.sli.good ?? "",
                        total: s.sli.total ?? "",
                      },
                    })
                  }
                />
                Ratio of good to total events
              </label>
              <label>
                <input
                  type="radio"
                  name="sli"
                  checked={s.sli.type === "threshold"}
                  onChange={() =>
                    setS({
                      ...s,
                      sli: {
                        type: "threshold",
                        query: s.sli.query ?? "",
                        op: "lt",
                        threshold: 0.5,
                      },
                    })
                  }
                />
                Threshold on a measurement
              </label>
            </fieldset>
            {s.sli.type === "ratio" ? (
              <>
                <p className="muted">
                  Counters (wrapped in rate() for you) or PromQL that may use
                  $__window.
                </p>
                <Field label="Good events">
                  <div>
                    <Code
                      value={s.sli.good ?? ""}
                      onChange={(v) =>
                        setS({ ...s, sli: { ...s.sli, good: v } })
                      }
                      language="promql"
                      label="Good events query"
                    />
                  </div>
                </Field>
                <Field label="All events">
                  <div>
                    <Code
                      value={s.sli.total ?? ""}
                      onChange={(v) =>
                        setS({ ...s, sli: { ...s.sli, total: v } })
                      }
                      language="promql"
                      label="All events query"
                    />
                  </div>
                </Field>
              </>
            ) : (
              <>
                <Field label="Measurement (a gauge)">
                  <div>
                    <Code
                      value={s.sli.query ?? ""}
                      onChange={(v) =>
                        setS({ ...s, sli: { ...s.sli, query: v } })
                      }
                      language="promql"
                      label="Measurement query"
                    />
                  </div>
                </Field>
                <div className="ox-grid">
                  <Field label="A sample is good when it is">
                    <select
                      value={s.sli.op}
                      onChange={(e) =>
                        setS({ ...s, sli: { ...s.sli, op: e.target.value } })
                      }
                    >
                      <option value="lt">below</option>
                      <option value="le">at most</option>
                      <option value="gt">above</option>
                      <option value="ge">at least</option>
                    </select>
                  </Field>
                  <Field label="Threshold">
                    <input
                      type="number"
                      step="any"
                      value={s.sli.threshold ?? 0}
                      onChange={(e) =>
                        setS({
                          ...s,
                          sli: { ...s.sli, threshold: Number(e.target.value) },
                        })
                      }
                    />
                  </Field>
                </div>
              </>
            )}
          </>
        )}
        {step === 2 && (
          <div className="ox-grid">
            <Field
              label="Target (percent good)"
              hint="99.5 leaves an error budget of 0.5% of the window."
            >
              <input
                type="number"
                min={50}
                max={99.999}
                step="any"
                value={+(s.target * 100).toFixed(4)}
                onChange={(e) =>
                  setS({ ...s, target: Number(e.target.value) / 100 })
                }
              />
            </Field>
            <fieldset className="segmented">
              <legend>Window</legend>
              {[7, 28, 30].map((d) => (
                <label key={d}>
                  <input
                    type="radio"
                    name="window"
                    checked={s.windowDays === d}
                    onChange={() => setS({ ...s, windowDays: d })}
                  />
                  {d} days
                </label>
              ))}
            </fieldset>
          </div>
        )}
        {step === 3 && (
          <>
            <div className="ox-grid">
              <Field label="Name">
                <input
                  value={s.name}
                  onChange={(e) => setS({ ...s, name: e.target.value })}
                  required
                  maxLength={120}
                />
              </Field>
              <Field label="Folder">
                <select
                  value={s.folderId}
                  onChange={(e) => setS({ ...s, folderId: e.target.value })}
                >
                  <option value="">General</option>
                  {folders.map((f) => (
                    <option key={f.id} value={f.id}>
                      {f.title}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <Field label="Description">
              <textarea
                rows={2}
                value={s.description}
                onChange={(e) => setS({ ...s, description: e.target.value })}
              />
            </Field>
            <fieldset className="ox-checks">
              <legend>Alerting</legend>
              <label className="check">
                <input
                  type="checkbox"
                  checked={s.alerting.fastBurn}
                  onChange={(e) =>
                    setS({
                      ...s,
                      alerting: { ...s.alerting, fastBurn: e.target.checked },
                    })
                  }
                />
                Alert on a fast burn (2% of the budget in an hour)
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={s.alerting.slowBurn}
                  onChange={(e) =>
                    setS({
                      ...s,
                      alerting: { ...s.alerting, slowBurn: e.target.checked },
                    })
                  }
                />
                Alert on a slow burn (10% of the budget in three days)
              </label>
            </fieldset>
          </>
        )}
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
                  ? "Save the SLO"
                  : "Create the SLO"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
