// Node details for plugin nodes (plugin API 7, docs/design/plugin-api-7.md
// §11): the Resource and Operation selects, choices the service loads as
// you type, the plugin's connections as credentials, and a webhook
// trigger's URL.
import { useEffect, useMemo, useState } from "react";
import { Copy, KeyRound, RefreshCw } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { resources, type Choice, type NodeSpec, type ParamSpec } from "./graph";
import { HelpTip } from "../../../components/HelpTip";

// OperationPicker chooses a plugin node's operation: a Resource, when the
// operations have several, then one of its operations.
export function OperationPicker({
  id,
  spec,
  param,
  value,
  onChange,
}: {
  id: string;
  spec: NodeSpec;
  param: ParamSpec;
  value: string;
  onChange: (operation: string) => void;
}) {
  const ops = spec.operations ?? [];
  const groups = resources(spec);
  const current = ops.find((o) => o.id === value);
  const [resource, setResource] = useState(
    current?.resource ?? groups[0] ?? "",
  );
  useEffect(() => {
    if (current?.resource) setResource(current.resource);
  }, [current?.resource]);
  const shown =
    groups.length > 1 ? ops.filter((o) => o.resource === resource) : ops;
  const choices = param.choices ?? [];
  return (
    <>
      {groups.length > 1 && (
        <div className="field nd-param">
          <label htmlFor={id + "-resource"}>Resource</label>
          <select
            id={id + "-resource"}
            value={resource}
            onChange={(e) => {
              setResource(e.target.value);
              const first = ops.find((o) => o.resource === e.target.value);
              if (first) onChange(first.id);
            }}
          >
            {groups.map((g) => (
              <option key={g} value={g}>
                {g}
              </option>
            ))}
          </select>
        </div>
      )}
      <div className="field nd-param">
        <label htmlFor={id}>Operation</label>
        <select
          id={id}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        >
          {!current && (
            <option value={value}>{value || "Choose an operation"}</option>
          )}
          {shown.map((o) => (
            <option key={o.id} value={o.id}>
              {choices.find((c) => c.value === o.id)?.label ?? o.title}
            </option>
          ))}
        </select>
        {current?.description && (
          <HelpTip as="small" doc="flows.builder">
            {current.description}
          </HelpTip>
        )}
        {current?.action === "infra" && (
          <small className="status-text warn">
            Changes infrastructure: every run waits for an approval.
          </small>
        )}
      </div>
    </>
  );
}

// LoadAt is what loading a parameter's choices needs: the node as it is
// being edited.
export type LoadAt = {
  workspaceId: string;
  flowId?: string;
  type: string;
  parameters: Record<string, unknown>;
  credentials?: Record<string, string>;
};

// LoadedOptions is a choice the service knows: loaded as the user, with
// the node's credential and the parameters it depends on, searched as you
// type when the parameter says so. Any value may still be typed.
export function LoadedOptions({
  id,
  spec,
  value,
  at,
  onChange,
}: {
  id: string;
  spec: ParamSpec;
  value: string;
  at: LoadAt;
  onChange: (v: string | undefined) => void;
}) {
  const [options, setOptions] = useState<Choice[] | null>(null);
  const [error, setError] = useState("");
  const [search, setSearch] = useState("");
  const [tick, setTick] = useState(0);
  // Only what the choices depend on reloads them.
  const depends = JSON.stringify([
    at.credentials ?? {},
    (spec.dependsOn ?? []).map((d) => at.parameters[d]),
    at.parameters.operation,
  ]);
  useEffect(() => {
    let live = true;
    const t = setTimeout(
      () => {
        setError("");
        api<{ options: Choice[] }>("/flows/node-options", "POST", {
          workspaceId: at.workspaceId,
          flowId: at.flowId ?? "",
          type: at.type,
          parameter: spec.name,
          parameters: at.parameters,
          credentials: at.credentials ?? {},
          search: spec.search ? search : "",
        })
          .then((r) => live && setOptions(r.options))
          .catch((e) => {
            if (!live) return;
            setOptions([]);
            setError(message(e));
          });
      },
      spec.search && search ? 300 : 0,
    );
    return () => {
      live = false;
      clearTimeout(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [depends, search, tick, at.type, spec.name]);
  const listId = id + "-choices";
  const chosen = options?.find((o) => o.value === value);
  return (
    <>
      <div className="nd-loaded-row">
        <input
          id={id}
          list={listId}
          value={spec.search && search ? search : value}
          placeholder={
            spec.placeholder ||
            (options ? "Choose or type a value" : "Loading…")
          }
          onChange={(e) => {
            const v = e.target.value;
            const hit = options?.find((o) => o.label === v || o.value === v);
            if (spec.search) setSearch(hit ? "" : v);
            onChange(hit ? hit.value : v || undefined);
          }}
        />
        <button
          type="button"
          title="Load the choices again"
          aria-label={"Load the choices for " + spec.label + " again"}
          onClick={() => setTick((n) => n + 1)}
        >
          <RefreshCw size={14} aria-hidden="true" />
        </button>
      </div>
      <datalist id={listId}>
        {(options ?? []).map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </datalist>
      {chosen && chosen.label !== chosen.value && (
        <small className="muted">{chosen.label}</small>
      )}
      {error && <small className="status-text bad">{error}</small>}
    </>
  );
}

type ConnectionChoice = { id: string; name: string; workspace: string };

// ConnectionPicker chooses one of a plugin's connections, set up under
// Integrations, as a node's credential: connection:<id>.
export function ConnectionPicker({
  id,
  plugin,
  label,
  workspaceId,
  value,
  onChange,
}: {
  id: string;
  plugin: string;
  label: string;
  workspaceId: string;
  value: string;
  onChange: (v: string) => void;
}) {
  const [list, setList] = useState<ConnectionChoice[] | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    api<ConnectionChoice[]>(
      `/plugins/${encodeURIComponent(plugin)}/node-connections?workspaceId=${encodeURIComponent(workspaceId)}`,
    )
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => {
        setList([]);
        setError(message(e));
      });
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [plugin, workspaceId]);
  useLive([`api:/plugins/${plugin}`], load);
  const options = useMemo(
    () =>
      (list ?? []).map((c) => ({ value: "connection:" + c.id, name: c.name })),
    [list],
  );
  const isConn = value.startsWith("connection:");
  const missing =
    isConn && list !== null && !options.some((o) => o.value === value);
  return (
    <div className="field cr-picker">
      <label htmlFor={id}>
        <span className="field-label">
          <KeyRound size={14} aria-hidden="true" />
          {label}
        </span>
      </label>
      <select
        id={id}
        value={isConn && !missing ? value : ""}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">{list ? "Choose a connection" : "Loading…"}</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.name}
          </option>
        ))}
      </select>
      {missing && (
        <small className="status-text bad">
          The chosen connection is gone, or you may not use it here.
        </small>
      )}
      {list?.length === 0 && !error && (
        <small className="muted">
          No connection of this plugin is set up for this workspace.
        </small>
      )}
      {error && <small className="status-text bad">{error}</small>}
    </div>
  );
}

type Hook = { url: string; state: string; error?: string; secret?: string };

// HookInfo shows a saved plugin webhook trigger's URL and whether the
// service has it, and makes its secret again on request, shown once.
export function HookInfo({ flowId, node }: { flowId: string; node: string }) {
  const [hook, setHook] = useState<Hook | null>(null);
  const [secret, setSecret] = useState("");
  const [error, setError] = useState("");
  const path = `/flows/${encodeURIComponent(flowId)}/nodes/${encodeURIComponent(node)}/hook`;
  const load = () =>
    api<Hook>(path)
      .then((h) => {
        setHook(h);
        setError("");
      })
      .catch(() => setHook(null));
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path]);
  useLive([`api:/flows/${flowId}`], load);
  if (!hook) return null;
  const state: Record<string, string> = {
    subscribe: "Registering with the service…",
    subscribed: "Registered with the service.",
  };
  return (
    <div className="field nd-hook">
      <span className="field-label">Webhook URL</span>
      <code>{hook.url}</code>
      <div className="nd-loaded-row">
        <button
          type="button"
          onClick={() => void navigator.clipboard?.writeText(hook.url)}
        >
          <Copy size={14} aria-hidden="true" /> Copy URL
        </button>
        <button
          type="button"
          onClick={() =>
            api<Hook>(path + "/secret", "POST")
              .then((h) => {
                setSecret(h.secret ?? "");
                setHook({ ...h, secret: undefined });
              })
              .catch((e) => setError(message(e)))
          }
        >
          New Secret
        </button>
      </div>
      {state[hook.state] && (
        <small className="muted">{state[hook.state]}</small>
      )}
      {hook.error && <small className="status-text bad">{hook.error}</small>}
      {secret && (
        <small>
          The new secret, shown once: <code>{secret}</code>
        </small>
      )}
      {error && <small className="status-text bad">{error}</small>}
    </div>
  );
}
