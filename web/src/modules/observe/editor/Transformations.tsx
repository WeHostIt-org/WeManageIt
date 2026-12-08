// The transformations tab: an ordered list of steps that can be added,
// turned off, reordered and removed, each with its options and a debug
// view of its input and output.
import { useState } from "react";
import { ArrowDown, ArrowUp, Bug, Plus, Trash2 } from "lucide-react";
import type { Frame } from "../lib/frames";
import {
  transformers,
  type TransformationConfig,
} from "../lib/transformations";
import { JsonOpt } from "./controls";
import FramesTable from "./FramesTable";
import { move } from "./OptionsPane";
import { HelpTip } from "../../../components/HelpTip";

export default function Transformations({
  value,
  onChange,
  input,
  steps,
}: {
  value: TransformationConfig[];
  onChange: (t: TransformationConfig[]) => void;
  // input is the query frames; steps each step's output (debug).
  input: Frame[];
  steps?: Frame[][];
}) {
  const [adding, setAdding] = useState(false);
  const [q, setQ] = useState("");
  const [debug, setDebug] = useState<number | null>(null);
  const list = Object.entries(transformers).filter(
    ([, t]) =>
      !q ||
      (t.name + " " + t.description).toLowerCase().includes(q.toLowerCase()),
  );
  const set = (i: number, t: TransformationConfig) =>
    onChange(value.map((x, j) => (j === i ? t : x)));
  return (
    <div className="oe-transforms">
      {value.length === 0 && (
        <p className="dg-note">
          No transformations.{" "}
          <HelpTip as="span" doc="observe">
            They change the query results before the panel draws them.
          </HelpTip>
        </p>
      )}
      <ol>
        {value.map((t, i) => {
          const info = transformers[t.id];
          const name = info?.name ?? t.id;
          return (
            <li key={i} className={t.disabled ? "off" : undefined}>
              <header>
                <strong>
                  {i + 1}. {name}
                </strong>
                {t.disabled && (
                  <span className="status-text unknown">Turned off</span>
                )}
                {!info && (
                  <span className="status-text warn">
                    Not supported: data passes through unchanged
                  </span>
                )}
                <div className="oe-actions">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={!t.disabled}
                      onChange={(e) =>
                        set(i, {
                          ...t,
                          disabled: !e.target.checked || undefined,
                        })
                      }
                    />
                    On
                  </label>
                  <button
                    type="button"
                    aria-pressed={debug === i}
                    onClick={() => setDebug(debug === i ? null : i)}
                  >
                    <Bug size={15} aria-hidden="true" /> Debug
                  </button>
                  <button
                    type="button"
                    aria-label={`Move ${name} up`}
                    disabled={i === 0}
                    onClick={() => onChange(move(value, i, -1))}
                  >
                    <ArrowUp size={15} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    aria-label={`Move ${name} down`}
                    disabled={i === value.length - 1}
                    onClick={() => onChange(move(value, i, 1))}
                  >
                    <ArrowDown size={15} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    aria-label={`Remove ${name}`}
                    onClick={() => onChange(value.filter((_, j) => j !== i))}
                  >
                    <Trash2 size={15} aria-hidden="true" /> Remove
                  </button>
                </div>
              </header>
              {info && (
                <HelpTip doc="observe" className="dg-note">
                  {info.description}
                </HelpTip>
              )}
              <JsonOpt
                label={`${name} options`}
                value={t.options ?? {}}
                onChange={(o) =>
                  set(i, { ...t, options: o as Record<string, unknown> })
                }
                rows={4}
                hint="Grafana's option names"
              />
              {debug === i && (
                <div className="oe-debug">
                  <section>
                    <h4>Input</h4>
                    <FramesTable
                      frames={i === 0 ? input : (steps?.[i - 1] ?? [])}
                      label={`Input of ${name}`}
                      max={50}
                    />
                  </section>
                  <section>
                    <h4>Output</h4>
                    {steps ? (
                      <FramesTable
                        frames={steps[i] ?? []}
                        label={`Output of ${name}`}
                        max={50}
                      />
                    ) : (
                      <p className="dg-note">
                        Run the queries to see the output.
                      </p>
                    )}
                  </section>
                </div>
              )}
            </li>
          );
        })}
      </ol>
      {adding ? (
        <div className="oe-add">
          <label>
            <span className="sr-only">Search transformations</span>
            <input
              type="search"
              placeholder="Search transformations"
              value={q}
              onChange={(e) => setQ(e.target.value)}
              autoFocus
            />
          </label>
          <ul>
            {list.map(([id, t]) => (
              <li key={id}>
                <button
                  type="button"
                  onClick={() => {
                    onChange([...value, { id, options: {} }]);
                    setAdding(false);
                    setQ("");
                  }}
                >
                  <strong>{t.name}</strong>
                  <span>{t.description}</span>
                </button>
              </li>
            ))}
          </ul>
          <button type="button" onClick={() => setAdding(false)}>
            Cancel
          </button>
        </div>
      ) : (
        <button type="button" onClick={() => setAdding(true)}>
          <Plus size={15} aria-hidden="true" /> Add Transformation
        </button>
      )}
    </div>
  );
}
