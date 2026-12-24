// The steps, hosts and secrets of a journey monitor, and Test Journey.
import { useEffect, useState, type ReactNode } from "react";
import { ArrowDown, ArrowUp, Play, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { useList } from "../../lib/liststate";
import { serves, useEdition } from "../../lib/edition";
import type { ConnectionResource } from "../connections/Connections";
import { RunDetail } from "./JourneyRuns";
import {
  actions,
  blankStep,
  expectSources,
  exprExample,
  exprLabel,
  headersFrom,
  headerText,
  journeyOf,
  keys,
  move,
  needsElement,
  needsValue,
  operators,
  saveSources,
  secretRows,
  type ExpectRule,
  type Journey,
  type JourneyCredential,
  type JourneyRun,
  type SaveRule,
  type Step,
} from "./journey";

type Change<T> = (patch: Partial<T>) => void;
type Workspace = { id: string; name: string; default?: boolean };
type TestResult = JourneyRun & { image?: string };

const optionsOf = (list: [string, string][]) =>
  list.map(([v, l]) => (
    <option key={v} value={v}>
      {l}
    </option>
  ));
const linesOf = (text: string) =>
  text
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean);

/** Typed is a control whose text is read as something else (a list,
 * headers): what is typed stays as typed. */
function Typed({
  text,
  onText,
  ...props
}: {
  text: string;
  onText: (t: string) => void;
  rows?: number;
  placeholder?: string;
  id?: string;
}) {
  const [typed, setTyped] = useState(text);
  return (
    <textarea
      rows={2}
      spellCheck={false}
      autoCapitalize="off"
      {...props}
      value={typed}
      onChange={(e) => {
        setTyped(e.target.value);
        onText(e.target.value);
      }}
    />
  );
}

function RuleRows<T>({
  title,
  add,
  list,
  blank,
  onChange,
  children,
}: {
  title: string;
  add: string;
  list: T[];
  blank: T;
  onChange: (l: T[]) => void;
  children: (rule: T, set: Change<T>) => ReactNode;
}) {
  return (
    <fieldset className="jy-rules">
      <legend>{title}</legend>
      {list.map((rule, i) => (
        <div className="jy-rule" key={i}>
          {children(rule, (patch) =>
            onChange(list.map((x, n) => (n === i ? { ...x, ...patch } : x))),
          )}
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${title} ${i + 1}`}
            onClick={() => onChange(list.filter((_, n) => n !== i))}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      <button type="button" onClick={() => onChange([...list, blank])}>
        <Plus size={16} aria-hidden="true" /> {add}
      </button>
    </fieldset>
  );
}

function Expression({
  rule,
  set,
}: {
  rule: { from: string; expr?: string; attribute?: string };
  set: Change<{ expr: string; attribute: string }>;
}) {
  const label = exprLabel(rule.from);
  return (
    <>
      {label && (
        <Field label={label}>
          <input
            required
            className="mono"
            spellCheck={false}
            value={rule.expr ?? ""}
            placeholder={exprExample(rule.from)}
            onChange={(e) => set({ expr: e.target.value })}
          />
        </Field>
      )}
      {rule.from === "css" && (
        <Field label="Attribute" hint="Empty takes its text" keepHint>
          <input
            spellCheck={false}
            value={rule.attribute ?? ""}
            placeholder="value"
            onChange={(e) => set({ attribute: e.target.value })}
          />
        </Field>
      )}
    </>
  );
}

export function StepFields({
  step,
  browser,
  set,
}: {
  step: Step;
  browser: boolean;
  set: Change<Step>;
}) {
  const action = step.action ?? "open";
  const address = !browser || action === "open";
  const methods = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];
  return (
    <>
      <div className="form-grid">
        <Field label="Step Name" required>
          <input
            required
            maxLength={80}
            value={step.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        {browser ? (
          <Field label="Action">
            <select
              value={action}
              onChange={(e) => {
                const to = e.target.value;
                set({
                  action: to,
                  url: to === "open" ? (step.url ?? "") : undefined,
                  selector: needsElement(to) ? step.selector : undefined,
                  value: to === "press" ? "Enter" : undefined,
                });
              }}
            >
              {optionsOf(actions)}
            </select>
          </Field>
        ) : (
          <Field label="Method">
            <select
              value={step.method ?? "GET"}
              onChange={(e) => set({ method: e.target.value })}
            >
              {optionsOf(methods.map((m) => [m, m]))}
            </select>
          </Field>
        )}
        {address && (
          <div className="st-wide">
            <Field label="URL" required>
              <input
                required
                spellCheck={false}
                value={step.url ?? ""}
                placeholder="https://shop.example.com/api/orders/{{order}}"
                onChange={(e) => set({ url: e.target.value })}
              />
            </Field>
          </div>
        )}
        {browser && needsElement(action) && (
          <Field label="CSS Selector" required>
            <input
              required
              className="mono"
              spellCheck={false}
              value={step.selector ?? ""}
              placeholder="#sign-in"
              onChange={(e) => set({ selector: e.target.value })}
            />
          </Field>
        )}
        {browser && (action === "fill" || action === "select") && (
          <Field
            label={action === "fill" ? "Text" : "Option"}
            hint="Write {{NAME}} for a secret or saved value"
            keepHint
          >
            <input
              spellCheck={false}
              autoComplete="off"
              value={step.value ?? ""}
              onChange={(e) => set({ value: e.target.value })}
            />
          </Field>
        )}
        {browser && action === "press" && (
          <Field label="Key">
            <select
              value={step.value ?? "Enter"}
              onChange={(e) => set({ value: e.target.value })}
            >
              {optionsOf(keys.map((k) => [k, k]))}
            </select>
          </Field>
        )}
        {!browser && (
          <>
            <Field
              label="Headers"
              hint="One per line. Write {{NAME}} for a secret"
              keepHint
            >
              <Typed
                text={headerText(step.headers)}
                placeholder="Authorization: Bearer {{TOKEN}}"
                onText={(t) => set({ headers: headersFrom(t) })}
              />
            </Field>
            <Field label="Body">
              <textarea
                rows={2}
                className="mono"
                spellCheck={false}
                value={step.body ?? ""}
                onChange={(e) => set({ body: e.target.value })}
              />
            </Field>
            <Field label="Body Encoding">
              <select
                value={step.bodyEncoding ?? "json"}
                onChange={(e) => set({ bodyEncoding: e.target.value })}
              >
                {optionsOf([
                  ["json", "JSON"],
                  ["form", "Form"],
                  ["xml", "XML"],
                  ["raw", "Raw"],
                ])}
              </select>
            </Field>
          </>
        )}
        {address && (
          <Field label="Accepted Status Codes">
            <input
              value={(step.acceptedStatusCodes ?? ["200-299"]).join(", ")}
              onChange={(e) =>
                set({
                  acceptedStatusCodes: e.target.value
                    .split(",")
                    .map((x) => x.trim()),
                })
              }
            />
          </Field>
        )}
        <Field label="Step Timeout (Seconds)">
          <input
            type="number"
            min={1}
            max={120}
            value={step.timeoutMs ? step.timeoutMs / 1000 : ""}
            onChange={(e) =>
              set({ timeoutMs: Number(e.target.value) * 1000 || undefined })
            }
          />
        </Field>
        <Field
          label="Retries"
          hint="Only for a step that can safely be sent twice"
          keepHint
        >
          <input
            type="number"
            min={0}
            max={3}
            value={step.retries ?? 0}
            onChange={(e) => set({ retries: Number(e.target.value) })}
          />
        </Field>
      </div>
      {!browser && (
        <label className="check">
          <input
            type="checkbox"
            checked={!!step.noRedirects}
            onChange={(e) => set({ noRedirects: e.target.checked })}
          />
          Take a redirect as the answer
        </label>
      )}
      <RuleRows<ExpectRule>
        title="Expect"
        add="Add Expectation"
        list={step.expects ?? []}
        blank={
          browser
            ? { from: "css", expr: "", operator: "exists" }
            : { from: "json", expr: "", operator: "==", value: "" }
        }
        onChange={(expects) => set({ expects })}
      >
        {(rule, setRule) => (
          <>
            <Field label="Check">
              <select
                value={rule.from}
                onChange={(e) =>
                  setRule({ from: e.target.value, expr: "", attribute: "" })
                }
              >
                {optionsOf(expectSources(browser))}
              </select>
            </Field>
            <Expression rule={rule} set={setRule} />
            <Field label="Compare">
              <select
                value={rule.operator}
                onChange={(e) => setRule({ operator: e.target.value })}
              >
                {optionsOf(operators)}
              </select>
            </Field>
            {needsValue(rule.operator) && (
              <Field label="Value">
                <input
                  spellCheck={false}
                  value={rule.value ?? ""}
                  onChange={(e) => setRule({ value: e.target.value })}
                />
              </Field>
            )}
          </>
        )}
      </RuleRows>
      <RuleRows<SaveRule>
        title="Save for Later Steps"
        add="Save a Value"
        list={step.save ?? []}
        blank={{ name: "", from: browser ? "css" : "json", expr: "" }}
        onChange={(save) => set({ save })}
      >
        {(rule, setRule) => (
          <>
            <Field label="Name">
              <input
                required
                pattern="[A-Za-z][A-Za-z0-9_]*"
                maxLength={40}
                spellCheck={false}
                value={rule.name}
                placeholder="order"
                onChange={(e) => setRule({ name: e.target.value })}
              />
            </Field>
            <Field label="From">
              <select
                value={rule.from}
                onChange={(e) =>
                  setRule({ from: e.target.value, expr: "", attribute: "" })
                }
              >
                {optionsOf(saveSources(browser))}
              </select>
            </Field>
            <Expression rule={rule} set={setRule} />
          </>
        )}
      </RuleRows>
    </>
  );
}

export default function JourneyFields({
  type,
  spec,
  stored,
  monitorId = "",
  proxyId,
  clearSecrets,
  readOnly,
  onChange,
}: {
  type: string;
  spec: Record<string, any>;
  /** Names of the stored secrets. */
  stored: string[];
  monitorId?: string;
  proxyId: string;
  clearSecrets: string[];
  readOnly: boolean;
  onChange: (path: string, value: unknown) => void;
}) {
  const browser = type === "browser-journey";
  const journey = journeyOf(spec, browser);
  const edition = useEdition();
  const steps = journey.steps;
  const set = (patch: Partial<Journey>) =>
    onChange("journey", { ...journey, ...patch });
  const setStep = (i: number, patch: Partial<Step>) =>
    set({ steps: steps.map((s, n) => (n === i ? { ...s, ...patch } : s)) });
  const [open, setOpen] = useState(0);
  const shift = (from: number, to: number) => {
    set({ steps: move(steps, from, to) });
    setOpen(to);
  };
  const [result, setResult] = useState<TestResult | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const test = () => {
    setBusy(true);
    setError("");
    setResult(null);
    api<TestResult>("/uptime/journeys/test", "POST", {
      monitorId,
      type,
      spec: { ...spec, journey },
      proxyId: proxyId || null,
      clearSecrets,
    })
      .then(setResult)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };

  return (
    <div className="jy-fields">
      <HelpTip doc="journeys" className="st-quiet">
        Steps run in order and stop at the first that fails. Each run starts
        without cookies.
      </HelpTip>
      <ol className="jy-steps">
        {steps.map((step, i) => (
          <li key={i}>
            <button
              type="button"
              className="text-button jy-step-name"
              aria-expanded={open === i}
              onClick={() => setOpen(open === i ? -1 : i)}
            >
              {i + 1}. {step.name || "Unnamed Step"}
            </button>
            {open === i && (
              <div className="jy-step">
                <StepFields
                  step={step}
                  browser={browser}
                  set={(patch) => setStep(i, patch)}
                />
                <div className="button-row">
                  <button
                    type="button"
                    disabled={i === 0}
                    onClick={() => shift(i, i - 1)}
                  >
                    <ArrowUp size={16} aria-hidden="true" /> Move Up
                  </button>
                  <button
                    type="button"
                    disabled={i === steps.length - 1}
                    onClick={() => shift(i, i + 1)}
                  >
                    <ArrowDown size={16} aria-hidden="true" /> Move Down
                  </button>
                  <button
                    type="button"
                    disabled={steps.length === 1}
                    onClick={() => {
                      set({ steps: steps.filter((_, n) => n !== i) });
                      setOpen(-1);
                    }}
                  >
                    <Trash2 size={16} aria-hidden="true" /> Remove Step
                  </button>
                </div>
              </div>
            )}
          </li>
        ))}
      </ol>
      <div className="button-row">
        <button
          type="button"
          disabled={steps.length >= 30}
          onClick={() => {
            set({ steps: [...steps, blankStep(browser, steps.length + 1)] });
            setOpen(steps.length);
          }}
        >
          <Plus size={16} aria-hidden="true" /> Add Step
        </button>
      </div>

      <h3 className="st-subhead">Hosts</h3>
      <Field
        label="Allowed Hosts"
        hint="One per line, such as *.example.com. Empty allows only the hosts in the steps."
        keepHint
      >
        <Typed
          text={(journey.hosts ?? []).join("\n")}
          onText={(t) => set({ hosts: linesOf(t) })}
        />
      </Field>

      <h3 className="st-subhead">Secrets</h3>
      <HelpTip doc="journeys" className="st-quiet">
        Steps use a secret as {"{{NAME}}"}. Secrets are stored encrypted and
        hidden in results.
      </HelpTip>
      <Secrets
        rows={secretRows(journey, stored)}
        stored={stored}
        onChange={(secrets) => set({ secrets })}
      />
      {serves(edition, "connresources") && (
        <CredentialRows
          list={journey.credentials ?? []}
          onChange={(credentials) => set({ credentials })}
        />
      )}

      {browser && (
        <>
          <h3 className="st-subhead">Screenshots</h3>
          <label className="check">
            <input
              type="checkbox"
              checked={!!journey.screenshot}
              onChange={(e) =>
                set({
                  screenshot: e.target.checked,
                  screenshotDays: e.target.checked
                    ? journey.screenshotDays || 7
                    : undefined,
                })
              }
            />
            Keep a screenshot when a step fails
          </label>
          {journey.screenshot && (
            <>
              <p className="jy-warning" role="note">
                A screenshot shows what the page shows. Known secrets are
                covered, other personal data is not: use a test account.
              </p>
              <Field label="Keep Screenshots for (Days)">
                <input
                  type="number"
                  min={1}
                  max={30}
                  value={journey.screenshotDays ?? 7}
                  onChange={(e) =>
                    set({ screenshotDays: Number(e.target.value) })
                  }
                />
              </Field>
            </>
          )}
        </>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={!!spec.ignoreTls}
          onChange={(e) => onChange("ignoreTls", e.target.checked)}
        />
        Ignore certificate errors
      </label>
      {!readOnly && (
        <>
          <div className="button-row">
            <button type="button" disabled={busy} onClick={test}>
              <Play size={16} aria-hidden="true" />{" "}
              {busy ? "Testing…" : "Test Journey"}
            </button>
          </div>
          <ErrorBox error={error} />
          <div aria-live="polite">
            {result && (
              <RunDetail
                run={result}
                picture={
                  result.image && "data:image/jpeg;base64," + result.image
                }
              />
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Secrets({
  rows,
  stored,
  onChange,
}: {
  rows: Record<string, string>;
  stored: string[];
  onChange: (rows: Record<string, string>) => void;
}) {
  const [name, setName] = useState("");
  const good = /^[A-Za-z][A-Za-z0-9_]{0,39}$/.test(name) && !(name in rows);
  const add = () => {
    onChange({ ...rows, [name]: "" });
    setName("");
  };
  const without = (n: string) =>
    Object.fromEntries(Object.entries(rows).filter(([k]) => k !== n));
  return (
    <>
      {Object.entries(rows).map(([n, value]) => (
        <div className="jy-rule" key={n}>
          <Field label={n} required={!stored.includes(n)}>
            <input
              type="password"
              autoComplete="new-password"
              required={!stored.includes(n)}
              value={value}
              placeholder={
                stored.includes(n) ? "Stored; leave empty to keep it" : ""
              }
              onChange={(e) => onChange({ ...rows, [n]: e.target.value })}
            />
          </Field>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove Secret ${n}`}
            onClick={() => onChange(without(n))}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      <div className="jy-rule">
        <Field label="New Secret Name">
          <input
            spellCheck={false}
            maxLength={40}
            value={name}
            placeholder="PASSWORD"
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              e.preventDefault();
              if (good) add();
            }}
          />
        </Field>
        <button type="button" disabled={!good} onClick={add}>
          <Plus size={16} aria-hidden="true" /> Add Secret
        </button>
      </div>
    </>
  );
}

/** CredentialRows fill secrets from the Credentials store. */
function CredentialRows({
  list,
  onChange,
}: {
  list: JourneyCredential[];
  onChange: (l: JourneyCredential[]) => void;
}) {
  const [asked, setAsked] = useState(false);
  const spaces = useList<Workspace[]>(
    asked || list.length ? "/workspaces" : null,
  ).data;
  const home = spaces?.find((w) => w.default)?.id ?? spaces?.[0]?.id ?? "";
  useEffect(() => {
    if (!asked || !home) return;
    setAsked(false);
    onChange([
      ...list,
      { name: "", workspaceId: home, credentialId: "", field: "" },
    ]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked, home]);
  return (
    <>
      {list.map((c, i) => (
        <CredentialRow
          key={i}
          value={c}
          spaces={spaces ?? []}
          set={(patch) =>
            onChange(list.map((x, n) => (n === i ? { ...x, ...patch } : x)))
          }
          onRemove={() => onChange(list.filter((_, n) => n !== i))}
        />
      ))}
      <div className="button-row">
        <button type="button" onClick={() => setAsked(true)}>
          <Plus size={16} aria-hidden="true" /> Use a Credential
        </button>
      </div>
    </>
  );
}

function CredentialRow({
  value,
  spaces,
  set,
  onRemove,
}: {
  value: JourneyCredential;
  spaces: Workspace[];
  set: Change<JourneyCredential>;
  onRemove: () => void;
}) {
  const list =
    useList<ConnectionResource[]>(
      value.workspaceId
        ? "/connection-resources?workspaceId=" +
            encodeURIComponent(value.workspaceId)
        : null,
    ).data ?? [];
  // Core does not hand out the keys of AI providers.
  const usable = list.filter((c) => !c.type.startsWith("ai_"));
  const chosen = usable.find((c) => c.id === value.credentialId);
  const fields = chosen
    ? [...new Set([...chosen.secrets, ...Object.keys(chosen.value)])]
    : value.field
      ? [value.field]
      : [];
  return (
    <div className="jy-rule">
      <Field label="Secret Name">
        <input
          required
          pattern="[A-Za-z][A-Za-z0-9_]*"
          maxLength={40}
          spellCheck={false}
          value={value.name}
          placeholder="PASSWORD"
          onChange={(e) => set({ name: e.target.value })}
        />
      </Field>
      <Field label="Workspace">
        <select
          value={value.workspaceId}
          onChange={(e) =>
            set({ workspaceId: e.target.value, credentialId: "", field: "" })
          }
        >
          {!spaces.some((w) => w.id === value.workspaceId) && (
            <option value={value.workspaceId}>Another Workspace</option>
          )}
          {optionsOf(spaces.map((w) => [w.id, w.name]))}
        </select>
      </Field>
      <Field label="Credential">
        <select
          required
          value={value.credentialId}
          onChange={(e) => {
            const c = usable.find((x) => x.id === e.target.value);
            set({ credentialId: e.target.value, field: c?.secrets[0] ?? "" });
          }}
        >
          <option value="">Choose…</option>
          {value.credentialId && !chosen && (
            <option value={value.credentialId}>Not Visible to You</option>
          )}
          {optionsOf(usable.map((c) => [c.id, c.name]))}
        </select>
      </Field>
      <Field label="Credential Field">
        <select
          required
          value={value.field}
          onChange={(e) => set({ field: e.target.value })}
        >
          <option value="">Choose…</option>
          {optionsOf(fields.map((f) => [f, f]))}
        </select>
      </Field>
      <button
        type="button"
        className="icon-button"
        aria-label={`Remove Credential ${value.name}`}
        onClick={onRemove}
      >
        <Trash2 size={16} aria-hidden="true" />
      </button>
    </div>
  );
}
