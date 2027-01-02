// What installed plugins add outside their own pages: panels on
// containers, tabs under Identity & access, Procedure steps, containment
// for vulnerability mitigations and alert types. Each is drawn from the
// plugin's handlers by Core.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ViewBlocks } from "./Blocks";
import {
  FieldInputs,
  initial,
  missing,
  toArgs,
  type Options,
  type Values,
} from "./Fields";
import { call } from "./parts";
import type { Contribution } from "./types";
import { currentEdition, serves } from "../../lib/edition";

let cached: Promise<Contribution[]> | null = null;
if (typeof window !== "undefined")
  window.addEventListener("wmi-plugins-changed", () => (cached = null));

// contributions lists what installed plugins add, read once until plugins
// change. A standalone app without plugins (docs/EDITIONS.md) has none.
export function contributions() {
  if (!serves(currentEdition(), "plugins")) return Promise.resolve([]);
  cached ??= api<Contribution[]>("/plugins/contributions").catch((e) => {
    cached = null;
    throw e;
  });
  return cached;
}

export function useContributions(kind?: Contribution["kind"]) {
  const [list, setList] = useState<Contribution[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const load = () =>
      contributions()
        .then(
          (all) =>
            live && setList(kind ? all.filter((c) => c.kind === kind) : all),
        )
        .catch((e) => live && setError(message(e)));
    void load();
    window.addEventListener("wmi-plugins-changed", load);
    return () => {
      live = false;
      window.removeEventListener("wmi-plugins-changed", load);
    };
  }, [kind]);
  return { list, error };
}

// ContainerPanels draws every plugin's panel for a container, once per
// connection. Inline, they sit in the container's page; otherwise in a
// dialog opened from the container's actions.
export function ContainerPanels({
  environmentId,
  container,
  inline,
  onClose,
}: {
  environmentId: string;
  container: string;
  inline?: boolean;
  onClose?: () => void;
}) {
  const { list } = useContributions("containerPanel");
  if (!list || list.length === 0) {
    if (!inline && list) {
      return (
        <Modal title="Plugins" onClose={onClose ?? (() => {})}>
          <p className="muted">
            No installed plugin adds a panel to containers.
          </p>
        </Modal>
      );
    }
    return null;
  }
  const panels = list.flatMap((c) =>
    (c.connections.length ? c.connections : [{ id: "", name: c.name }]).map(
      (conn) => (
        <ViewBlocks
          key={c.plugin + "/" + conn.id}
          title={
            c.connections.length > 1 ? `${c.label} · ${conn.name}` : c.label
          }
          load={() =>
            api<{ result?: unknown; error?: string }>(
              `/environments/${encodeURIComponent(environmentId)}/plugin-panels/${encodeURIComponent(c.plugin)}`,
              "POST",
              { connection: conn.id, args: { container } },
            ).then((r) => {
              if (r.error) throw new Error(r.error);
              return r.result;
            })
          }
          run={(handler, args) => call(c.plugin, handler, args, conn.id)}
          options={(handler, input) =>
            call(c.plugin, handler, input, conn.id) as Promise<
              { value: string; label: string }[]
            >
          }
          deps={[environmentId, container, c.plugin, conn.id]}
        />
      ),
    ),
  );
  if (inline) return <>{panels}</>;
  return (
    <Modal
      title={
        list.length === 1
          ? `${list[0].label}: ${container}`
          : `Plugins: ${container}`
      }
      onClose={onClose ?? (() => {})}
    >
      <div className="plugin-contributed">{panels}</div>
    </Modal>
  );
}

// IssuePanels draws every plugin's panel for a Work issue (plugin API 13),
// once per connection. Core runs it for the person looking, who must be
// able to browse the issue, and only for plugins an administrator granted
// a panel in a project that shows them. Nothing shows otherwise.
export function IssuePanels({ issueKey }: { issueKey: string }) {
  const { list } = useContributions("workIssuePanel");
  const [allowed, setAllowed] = useState<string[] | null>(null);
  const any = !!list && list.length > 0;
  useEffect(() => {
    if (!any) return;
    let live = true;
    api<{ plugins: string[] }>(
      `/work/issues/${encodeURIComponent(issueKey)}/plugin-panels`,
    )
      .then((r) => live && setAllowed(r.plugins ?? []))
      .catch(() => live && setAllowed([]));
    return () => {
      live = false;
    };
  }, [issueKey, any]);
  const shown = (list ?? []).filter((c) => allowed?.includes(c.plugin));
  if (shown.length === 0) return null;
  return (
    <div className="plugin-contributed">
      {shown.flatMap((c) =>
        (c.connections.length ? c.connections : [{ id: "", name: c.name }]).map(
          (conn) => (
            <ViewBlocks
              key={c.plugin + "/" + conn.id}
              title={
                c.connections.length > 1 ? `${c.label} · ${conn.name}` : c.label
              }
              load={() =>
                api<{ result?: unknown; error?: string }>(
                  `/work/issues/${encodeURIComponent(issueKey)}/plugin-panels/${encodeURIComponent(c.plugin)}`,
                  "POST",
                  { connection: conn.id },
                ).then((r) => {
                  if (r.error) throw new Error(r.error);
                  return r.result;
                })
              }
              run={(handler, args) => call(c.plugin, handler, args, conn.id)}
              options={(handler, input) =>
                call(c.plugin, handler, input, conn.id) as Promise<
                  { value: string; label: string }[]
                >
              }
              deps={[issueKey, c.plugin, conn.id]}
            />
          ),
        ),
      )}
    </div>
  );
}

// CustomerPanels draws what each plugin granted customer context knows about
// whoever raised a service desk request (plugin API 24). They only show
// information.
export function CustomerPanels({
  issueKey,
  plugins,
  load,
}: {
  issueKey: string;
  plugins: string[];
  load: (plugin: string) => Promise<unknown>;
}) {
  const { list } = useContributions("workCustomer");
  const shown = (list ?? []).filter((c) => plugins.includes(c.plugin));
  if (shown.length === 0) return null;
  return (
    <div className="plugin-contributed">
      {shown.map((c) => (
        <ViewBlocks
          key={c.plugin}
          title={c.label}
          load={() => load(c.plugin)}
          run={() =>
            Promise.reject(
              new Error("Customer context only shows information."),
            )
          }
          deps={[issueKey, c.plugin]}
        />
      ))}
    </div>
  );
}

// IdentityTab draws a plugin's Identity & access tab for one of its
// connections.
export function IdentityTab({
  contribution: c,
}: {
  contribution: Contribution;
}) {
  const [conn, setConn] = useState(c.connections[0]?.id ?? "");
  if (c.connections.length === 0)
    return (
      <Panel title={c.label}>
        <p className="muted">Connect {c.name} under Integrations first.</p>
      </Panel>
    );
  return (
    <div className="plugin-contributed">
      {c.connections.length > 1 && (
        <div className="toolbar">
          <select
            aria-label="Connection"
            value={conn}
            onChange={(e) => setConn(e.target.value)}
          >
            {c.connections.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </div>
      )}
      <ViewBlocks
        key={conn}
        load={() =>
          api<{ result?: unknown; error?: string }>(
            `/plugins/${encodeURIComponent(c.plugin)}/identity-tab`,
            "POST",
            {
              connection: conn,
              args: {},
            },
          ).then((r) => {
            if (r.error) throw new Error(r.error);
            return r.result;
          })
        }
        run={(handler, args) => call(c.plugin, handler, args, conn)}
        options={(handler, input) =>
          call(c.plugin, handler, input, conn) as Promise<
            { value: string; label: string }[]
          >
        }
        deps={[c.plugin, conn]}
      />
    </div>
  );
}

// PersonPanels draws what each plugin adds to one person's page (plugin API
// 28), once per connection, for administrators. A plugin that has nothing
// about the person shows nothing.
export function PersonPanels({ userId }: { userId: string }) {
  const { list } = useContributions("personPanel");
  if (!list) return null;
  return (
    <>
      {list.flatMap((c) =>
        c.connections.map((conn) => (
          <ViewBlocks
            key={c.plugin + "/" + conn.id}
            hideEmpty
            title={
              c.connections.length > 1 ? `${c.label} · ${conn.name}` : c.label
            }
            load={() =>
              api<{ result?: unknown; error?: string }>(
                `/plugins/${encodeURIComponent(c.plugin)}/person-panel`,
                "POST",
                { connection: conn.id, userId },
              ).then((r) => {
                if (r.error) throw new Error(r.error);
                return r.result;
              })
            }
            run={(handler, args) => call(c.plugin, handler, args, conn.id)}
            options={(handler, input) =>
              call(c.plugin, handler, input, conn.id) as Promise<
                { value: string; label: string }[]
              >
            }
            deps={[userId, c.plugin, conn.id]}
          />
        )),
      )}
    </>
  );
}

// ContainmentSpec is what a mitigation stores: the plugin restricting
// access, its connection and the values its fields asked for.
export type ContainmentSpec = {
  plugin: string;
  connection: string;
  values: Record<string, unknown>;
};

// ContainmentFields lets a restrict-network mitigation restrict access
// through a plugin that can, such as Pangolin. It shows nothing when no
// installed plugin contributes containment.
export function ContainmentFields({
  onChange,
}: {
  onChange: (spec: ContainmentSpec | null, restoreWhen: string) => void;
}) {
  const { list } = useContributions("containment");
  const [enabled, setEnabled] = useState(false),
    [choice, setChoice] = useState(""),
    [values, setValues] = useState<Values>({}),
    [restoreWhen, setRestoreWhen] = useState("expiry");
  const options = (list ?? []).flatMap((c) =>
    c.connections.map((conn) => ({ key: c.plugin + "|" + conn.id, c, conn })),
  );
  const current = options.find((o) => o.key === choice) ?? options[0];
  const fields = current?.c.fields ?? [];
  const load = useCallback<Options>(
    (handler, input) =>
      current
        ? (call(current.c.plugin, handler, input, current.conn.id) as Promise<
            { value: string; label: string }[]
          >)
        : Promise.resolve([]),
    [current?.key],
  );
  useEffect(() => {
    setValues(initial(fields));
  }, [current?.key]);
  useEffect(() => {
    onChange(
      enabled && current && !missing(fields, values)
        ? {
            plugin: current.c.plugin,
            connection: current.conn.id,
            values: toArgs(fields, values),
          }
        : null,
      restoreWhen,
    );
  }, [enabled, current?.key, values, restoreWhen]);
  if (!current) return null;
  return (
    <fieldset className="plugin-containment">
      <legend>Restrict access while it lasts</legend>
      <label className="plugin-check">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
        />
        {current.c.label}
      </label>
      {enabled && (
        <>
          {options.length > 1 && (
            <Field label="Through">
              <select
                value={current.key}
                onChange={(e) => setChoice(e.target.value)}
              >
                {options.map((o) => (
                  <option key={o.key} value={o.key}>
                    {o.c.name}
                    {o.c.connections.length > 1 ? ` · ${o.conn.name}` : ""}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <FieldInputs
            key={current.key}
            fields={fields}
            values={values}
            onChange={setValues}
            options={load}
          />
          <Field label="Restore access">
            <select
              value={restoreWhen}
              onChange={(e) => setRestoreWhen(e.target.value)}
            >
              <option value="expiry">When the mitigation ends</option>
              <option value="fixed">When rescans resolve its findings</option>
            </select>
          </Field>
          <p className="muted">
            Approving the mitigation restricts access through {current.c.name}{" "}
            and checks it took effect. It is restored when the mitigation is
            revoked, rejected or expires
            {restoreWhen === "fixed" ? ", or once the findings are fixed" : ""}.
          </p>
        </>
      )}
    </fieldset>
  );
}

// containmentName names the plugin a stored containment restricts access
// through.
export function useContainmentName(
  spec: { plugin?: string } | null | undefined,
) {
  const { list } = useContributions("containment");
  if (!spec?.plugin) return "";
  return list?.find((c) => c.plugin === spec.plugin)?.name ?? spec.plugin;
}
