// The form of one deploy policy: its rules with a mode each, and what it
// covers.
import { useState, type FormEvent } from "react";
import { api, message, type Environment } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  listOf,
  modes,
  policyInput,
  withRule,
  type Mode,
  type Policy,
  type Rule,
  type RuleInfo,
  type Scope,
} from "./model";

export function PolicyDialog({
  policy,
  rules,
  environments,
  admin,
  onClose,
  onSaved,
}: {
  policy: Policy;
  rules: RuleInfo[];
  environments: Environment[];
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [p, setP] = useState(policy);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    api(
      "/deploy-policies" + (p.id ? "/" + p.id : ""),
      p.id ? "PUT" : "POST",
      policyInput(p),
    )
      .then(onSaved)
      .catch((x) => setError(message(x)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={p.id ? `Edit ${policy.name}` : "New Policy"}
      wide
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <Field label="Name" required>
          <input
            required
            maxLength={100}
            value={p.name}
            onChange={(e) => setP({ ...p, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            maxLength={500}
            value={p.description}
            onChange={(e) => setP({ ...p, description: e.target.value })}
          />
        </Field>
        <h3>Rules</h3>
        <RuleEditor
          rules={p.rules}
          infos={rules}
          onChange={(next) => setP({ ...p, rules: next })}
        />
        <h3>What It Covers</h3>
        <ScopeEditor
          scope={p.scope}
          environments={environments}
          admin={admin}
          onChange={(scope) => setP({ ...p, scope })}
        />
        <label className="check">
          <input
            type="checkbox"
            checked={p.enabled}
            onChange={(e) => setP({ ...p, enabled: e.target.checked })}
          />
          Policy is on
        </label>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : p.id ? "Save Policy" : "Create Policy"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function RuleEditor({
  rules,
  infos,
  onChange,
}: {
  rules: Rule[];
  infos: RuleInfo[];
  onChange: (r: Rule[]) => void;
}) {
  const set = (id: string, over: Partial<Rule>) =>
    onChange(rules.map((r) => (r.rule === id ? { ...r, ...over } : r)));
  return (
    <ul className="dp-rules">
      {infos.map((info) => {
        const rule = rules.find((r) => r.rule === info.id);
        return (
          <li key={info.id}>
            <span>
              <strong>{info.name}</strong>
              <span className="dp-detail">
                {info.description}
                {!info.running && " Only checked before a deployment."}
              </span>
            </span>
            <select
              aria-label={`Mode of ${info.name}`}
              value={rule?.mode ?? "off"}
              onChange={(e) =>
                onChange(withRule(rules, info, e.target.value as Mode))
              }
            >
              {modes.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </select>
            {rule && info.values && (
              <Field
                label={info.values}
                required={info.required}
                hint="One per line"
              >
                <Lines
                  key={rule.rule}
                  value={rule.values ?? []}
                  required={!!info.required}
                  onChange={(values) => set(info.id, { values })}
                />
              </Field>
            )}
            {rule && info.max && (
              <Field label={info.max} required>
                <input
                  type="number"
                  required
                  min={0}
                  max={1000}
                  value={rule.max ?? 0}
                  onChange={(e) =>
                    set(info.id, { max: Math.trunc(Number(e.target.value)) })
                  }
                />
              </Field>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** Lines edits a list, one entry per line, keeping what is typed. */
function Lines({
  value,
  onChange,
  ...rest
}: {
  value: string[];
  onChange: (v: string[]) => void;
  required?: boolean;
  id?: string;
}) {
  const [text, setText] = useState(value.join("\n"));
  return (
    <textarea
      {...rest}
      rows={Math.min(6, Math.max(2, value.length))}
      spellCheck={false}
      value={text}
      onChange={(e) => {
        setText(e.target.value);
        onChange(listOf(e.target.value));
      }}
    />
  );
}

type Named = { id: string | number; name: string };

export function ScopeEditor({
  scope,
  environments,
  admin,
  onChange,
}: {
  scope: Scope;
  environments: Environment[];
  admin: boolean;
  onChange: (s: Scope) => void;
}) {
  const groups = useList<Named[]>("/fleets/groups").data ?? [];
  const tenants = useList<Named[]>(admin ? "/tenants" : null).data ?? [];
  const toggle = <T,>(list: T[] | undefined, id: T, on: boolean) =>
    on ? [...(list ?? []), id] : (list ?? []).filter((x) => x !== id);
  const pick = (
    legend: string,
    items: Named[],
    has: (id: Named["id"]) => boolean,
    set: (id: Named["id"], on: boolean) => void,
  ) =>
    items.length > 0 && (
      <fieldset>
        <legend>{legend}</legend>
        <div className="dp-servers">
          {items.map((i) => (
            <label key={i.id} className="check">
              <input
                type="checkbox"
                checked={has(i.id)}
                onChange={(e) => set(i.id, e.target.checked)}
              />
              {i.name}
            </label>
          ))}
        </div>
      </fieldset>
    );
  return (
    <>
      <p className="help-text">
        Leave everything empty to cover every server. What you fill in must all
        match.
      </p>
      {pick(
        "Servers",
        environments.filter((e) => e.kind === "docker"),
        (id) => !!scope.environments?.includes(String(id)),
        (id, on) =>
          onChange({
            ...scope,
            environments: toggle(scope.environments, String(id), on),
          }),
      )}
      {pick(
        "Server Groups",
        groups,
        (id) => !!scope.groups?.includes(String(id)),
        (id, on) =>
          onChange({ ...scope, groups: toggle(scope.groups, String(id), on) }),
      )}
      <div className="dp-pair">
        <Field label="Server Tags" hint="One per line">
          <Lines
            value={scope.tags ?? []}
            onChange={(tags) => onChange({ ...scope, tags })}
          />
        </Field>
        <Field label="Service Labels" hint="NAME or NAME=value" keepHint>
          <Lines
            value={scope.labels ?? []}
            onChange={(labels) => onChange({ ...scope, labels })}
          />
        </Field>
      </div>
      <Field label="Tenants">
        <select
          value={scope.tenants ?? ""}
          onChange={(e) =>
            onChange({
              ...scope,
              tenants: e.target.value as Scope["tenants"],
              tenantIds: [],
            })
          }
        >
          <option value="">Only Your Own Stacks and Containers</option>
          <option value="all">Every Tenant Too</option>
          <option value="chosen">Chosen Tenants</option>
        </select>
      </Field>
      {scope.tenants === "chosen" &&
        pick(
          "Chosen Tenants",
          tenants.length
            ? tenants
            : (scope.tenantIds ?? []).map((id) => ({
                id,
                name: `Tenant ${id}`,
              })),
          (id) => !!scope.tenantIds?.includes(Number(id)),
          (id, on) =>
            onChange({
              ...scope,
              tenantIds: toggle(scope.tenantIds, Number(id), on),
            }),
        )}
      {scope.tenants && (
        <p role="note">
          A tenant’s workloads always keep their own built-in limits. A policy
          only adds to them. Tenants see which rule their work breaks, never
          this policy’s name.
        </p>
      )}
    </>
  );
}
