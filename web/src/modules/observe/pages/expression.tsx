// ExpressionEditor edits one server-side expression (math, reduce,
// threshold, resample or a classic condition) over other queries' results.
// Alert rules and dashboard panels both use it.
import { Trash2 } from "lucide-react";
import type { Target } from "./api";

export const EXPR = "__expr__";
const reducers = ["last", "mean", "min", "max", "sum", "count"];
const evaluators: [string, string][] = [
  ["gt", "is above"],
  ["lt", "is below"],
  ["within_range", "is within"],
  ["outside_range", "is outside"],
];

export function ExpressionEditor({
  q,
  refIds,
  onChange,
  onRemove,
}: {
  q: Target;
  refIds: string[];
  onChange: (q: Target) => void;
  onRemove: () => void;
}) {
  const type = String(q.type ?? "math");
  type Cond = {
    evaluator: { type: string; params: number[] };
    operator?: { type: string };
    query?: { params: string[] };
    reducer?: { type: string };
  };
  const conds = (q.conditions as Cond[] | undefined) ?? [];
  const ev = conds[0]?.evaluator ?? { type: "gt", params: [0] };
  const setEv = (e: { type: string; params: number[] }) =>
    onChange({
      ...q,
      conditions: [{ ...(conds[0] ?? {}), evaluator: e }, ...conds.slice(1)],
    });
  const settings =
    (q.settings as { mode?: string; replaceWithValue?: number } | undefined) ??
    {};
  return (
    <section className="ox-query ox-expr" aria-label={`Expression ${q.refId}`}>
      <header>
        <strong>{q.refId}</strong>
        <label>
          Expression
          <select
            value={type}
            onChange={(e) =>
              onChange({
                refId: q.refId,
                datasource: q.datasource,
                type: e.target.value,
                expression: e.target.value === "math" ? "" : (refIds[0] ?? ""),
                ...(e.target.value === "reduce" ? { reducer: "last" } : {}),
                ...(e.target.value === "threshold"
                  ? { conditions: [{ evaluator: { type: "gt", params: [0] } }] }
                  : {}),
                ...(e.target.value === "resample"
                  ? { window: "1m", downsampler: "mean", upsampler: "fillna" }
                  : {}),
                ...(e.target.value === "classic_conditions"
                  ? {
                      conditions: [
                        {
                          evaluator: { type: "gt", params: [0] },
                          operator: { type: "and" },
                          query: { params: [refIds[0] ?? "A"] },
                          reducer: { type: "last" },
                        },
                      ],
                    }
                  : {}),
              })
            }
          >
            <option value="math">Math</option>
            <option value="reduce">Reduce</option>
            <option value="threshold">Threshold</option>
            <option value="resample">Resample</option>
            <option value="classic_conditions">Classic condition</option>
          </select>
        </label>
        <button
          type="button"
          className="icon-button"
          aria-label={`Remove expression ${q.refId}`}
          onClick={onRemove}
        >
          <Trash2 size={16} />
        </button>
      </header>
      <div className="ox-options">
        {type === "math" && (
          <label className="ox-wide">
            Formula
            <input
              value={String(q.expression ?? "")}
              placeholder="$A / $B * 100"
              onChange={(e) => onChange({ ...q, expression: e.target.value })}
            />
          </label>
        )}
        {type !== "math" && type !== "classic_conditions" && (
          <label>
            Input
            <select
              value={String(q.expression ?? "")}
              onChange={(e) => onChange({ ...q, expression: e.target.value })}
            >
              {refIds.map((id) => (
                <option key={id}>{id}</option>
              ))}
            </select>
          </label>
        )}
        {type === "reduce" && (
          <>
            <label>
              Function
              <select
                value={String(q.reducer ?? "last")}
                onChange={(e) => onChange({ ...q, reducer: e.target.value })}
              >
                {reducers.map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </label>
            <label>
              Non-numbers
              <select
                value={settings.mode ?? ""}
                onChange={(e) =>
                  onChange({
                    ...q,
                    settings: { ...settings, mode: e.target.value },
                  })
                }
              >
                <option value="">Keep (strict)</option>
                <option value="dropNN">Drop</option>
                <option value="replaceNN">Replace with a value</option>
              </select>
            </label>
            {settings.mode === "replaceNN" && (
              <label>
                Replace with
                <input
                  type="number"
                  value={settings.replaceWithValue ?? 0}
                  onChange={(e) =>
                    onChange({
                      ...q,
                      settings: {
                        ...settings,
                        replaceWithValue: Number(e.target.value),
                      },
                    })
                  }
                />
              </label>
            )}
          </>
        )}
        {(type === "threshold" || type === "classic_conditions") && (
          <>
            {type === "classic_conditions" && (
              <>
                <label>
                  When
                  <select
                    value={conds[0]?.reducer?.type ?? "last"}
                    onChange={(e) =>
                      onChange({
                        ...q,
                        conditions: [
                          {
                            ...(conds[0] ?? { evaluator: ev }),
                            reducer: { type: e.target.value },
                          },
                        ],
                      })
                    }
                  >
                    {reducers.map((x) => (
                      <option key={x}>{x}</option>
                    ))}
                  </select>
                </label>
                <label>
                  Of
                  <select
                    value={conds[0]?.query?.params?.[0] ?? refIds[0]}
                    onChange={(e) =>
                      onChange({
                        ...q,
                        conditions: [
                          {
                            ...(conds[0] ?? { evaluator: ev }),
                            query: { params: [e.target.value] },
                          },
                        ],
                      })
                    }
                  >
                    {refIds.map((id) => (
                      <option key={id}>{id}</option>
                    ))}
                  </select>
                </label>
              </>
            )}
            <label>
              Fires when the input
              <select
                value={ev.type}
                onChange={(e) =>
                  setEv({
                    type: e.target.value,
                    params: e.target.value.includes("range")
                      ? [ev.params[0] ?? 0, ev.params[1] ?? 100]
                      : [ev.params[0] ?? 0],
                  })
                }
              >
                {evaluators.map(([v, w]) => (
                  <option key={v} value={v}>
                    {w}
                  </option>
                ))}
              </select>
            </label>
            <label>
              {ev.type.includes("range") ? "From" : "Value"}
              <input
                type="number"
                step="any"
                value={ev.params[0] ?? 0}
                onChange={(e) =>
                  setEv({
                    ...ev,
                    params: [Number(e.target.value), ...ev.params.slice(1)],
                  })
                }
              />
            </label>
            {ev.type.includes("range") && (
              <label>
                To
                <input
                  type="number"
                  step="any"
                  value={ev.params[1] ?? 0}
                  onChange={(e) =>
                    setEv({
                      ...ev,
                      params: [ev.params[0] ?? 0, Number(e.target.value)],
                    })
                  }
                />
              </label>
            )}
          </>
        )}
        {type === "resample" && (
          <>
            <label>
              Window
              <input
                value={String(q.window ?? "1m")}
                onChange={(e) => onChange({ ...q, window: e.target.value })}
              />
            </label>
            <label>
              Downsample with
              <select
                value={String(q.downsampler ?? "mean")}
                onChange={(e) =>
                  onChange({ ...q, downsampler: e.target.value })
                }
              >
                {["mean", "min", "max", "sum", "last"].map((x) => (
                  <option key={x}>{x}</option>
                ))}
              </select>
            </label>
            <label>
              Upsample with
              <select
                value={String(q.upsampler ?? "fillna")}
                onChange={(e) => onChange({ ...q, upsampler: e.target.value })}
              >
                <option value="fillna">Leave gaps</option>
                <option value="pad">Repeat the last value</option>
                <option value="backfilling">Use the next value</option>
              </select>
            </label>
          </>
        )}
      </div>
    </section>
  );
}
