import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Field } from "../../components/ui";
import type { Connection } from "./Pangolin";
import type { Inventory } from "./Inventory";

export type ContainmentSpec = {
  connectionId: string;
  resourceId: number;
  restriction: "block" | "sign-in";
  roleIds: number[];
};

// ContainmentFields chooses a Pangolin resource to restrict while a
// mitigation lasts. It shows nothing when Pangolin is not connected or the
// viewer may not read its connections.
export function ContainmentFields({
  onChange,
}: {
  onChange: (spec: ContainmentSpec | null, restoreWhen: string) => void;
}) {
  const [conns, setConns] = useState<Connection[]>([]),
    [enabled, setEnabled] = useState(false),
    [conn, setConn] = useState(""),
    [inv, setInv] = useState<Inventory | null>(null),
    [resourceId, setResourceId] = useState(""),
    [restriction, setRestriction] = useState<"block" | "sign-in">("block"),
    [roleIds, setRoleIds] = useState<number[]>([]),
    [restoreWhen, setRestoreWhen] = useState("expiry");
  useEffect(() => {
    void api<Connection[]>("/pangolin/connections")
      .then((list) => {
        setConns(list);
        if (list[0]) setConn(list[0].id);
      })
      .catch(() => setConns([]));
  }, []);
  useEffect(() => {
    setInv(null);
    if (!conn) return;
    void api<Inventory>(`/pangolin/connections/${conn}/inventory`)
      .then((i) => {
        setInv(i);
        setResourceId(String(i.resources[0]?.resourceId ?? ""));
      })
      .catch(() => {});
  }, [conn]);
  useEffect(() => {
    onChange(
      enabled && conn && resourceId
        ? {
            connectionId: conn,
            resourceId: Number(resourceId),
            restriction,
            roleIds: restriction === "sign-in" ? roleIds : [],
          }
        : null,
      restoreWhen,
    );
  }, [enabled, conn, resourceId, restriction, roleIds, restoreWhen]);
  if (conns.length === 0) return null;
  return (
    <fieldset aria-label="Pangolin containment">
      <label className="check">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
        />
        Restrict access in Pangolin while this lasts
      </label>
      {enabled && (
        <div className="form-grid">
          <Field label="Pangolin connection">
            <select value={conn} onChange={(e) => setConn(e.target.value)}>
              {conns.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Resource">
            <select
              value={resourceId}
              onChange={(e) => setResourceId(e.target.value)}
            >
              {inv?.resources.map((r) => (
                <option key={r.resourceId} value={r.resourceId}>
                  {r.name} ({r.address})
                </option>
              ))}
            </select>
          </Field>
          <Field label="Restriction">
            <select
              value={restriction}
              onChange={(e) =>
                setRestriction(e.target.value as "block" | "sign-in")
              }
            >
              <option value="block">Block all access</option>
              <option value="sign-in">Require Pangolin sign-in</option>
            </select>
          </Field>
          {restriction === "sign-in" && inv && (
            <Field label="Roles allowed" hint="None: any signed-in member.">
              <select
                multiple
                value={roleIds.map(String)}
                onChange={(e) =>
                  setRoleIds(
                    Array.from(e.target.selectedOptions).map((o) =>
                      Number(o.value),
                    ),
                  )
                }
              >
                {inv.roles
                  .filter((r) => !r.isAdmin)
                  .map((r) => (
                    <option key={r.roleId} value={r.roleId}>
                      {r.name}
                    </option>
                  ))}
              </select>
            </Field>
          )}
          <Field
            label="Restore access"
            hint="The previous policy returns then; until it does, the finding is mitigated, not fixed."
          >
            <select
              value={restoreWhen}
              onChange={(e) => setRestoreWhen(e.target.value)}
            >
              <option value="expiry">When the mitigation ends</option>
              <option value="fixed">When rescans resolve its findings</option>
            </select>
          </Field>
        </div>
      )}
    </fieldset>
  );
}
