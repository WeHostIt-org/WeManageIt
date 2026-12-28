import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { Panel, Status } from "../../components/workspace";
import type { IdentityProvider } from "./identityTypes";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// SCIM provisioning connectors (see docs/AUTHENTICATION.md#scim-provisioning).

type Connector = {
  id: string;
  name: string;
  providerId: string;
  provider: string;
  identityClaim: string;
  deprovision: "suspend" | "offboard";
  enabled: boolean;
  lastUsed: string | null;
  lastError: string;
  users: number;
  groups: number;
  version: number;
  token?: string;
};
type Report = {
  users: Record<string, number>;
  groups: number;
  drift: string[];
};

export function ScimConnectors({
  providers,
}: {
  providers: IdentityProvider[];
}) {
  const [list, setList] = useState<Connector[]>([]),
    [editing, setEditing] = useState<Connector | null>(null),
    [token, setToken] = useState(""),
    [report, setReport] = useState<{ name: string; report: Report } | null>(
      null,
    ),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Connector[]>("/iam/scim"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  const base = location.origin + "/scim/v2";
  return (
    <Panel
      title="SCIM Provisioning"
      meta={
        <HelpTip as="span" doc="auth">
          Identity providers create, update, deactivate and group accounts
          through SCIM 2.0.
        </HelpTip>
      }
      action={
        <button
          onClick={() =>
            setEditing({
              id: "",
              name: "",
              providerId: "",
              provider: "",
              identityClaim: "",
              deprovision: "suspend",
              enabled: true,
              lastUsed: null,
              lastError: "",
              users: 0,
              groups: 0,
              version: 0,
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> New Connector
        </button>
      }
    >
      <ErrorBox error={error} />
      <p className="muted">
        Tenant URL: <code className="mono">{base}</code>.{" "}
        <HelpTip as="span" doc="auth">
          Each connector sees only the accounts and groups it created.
        </HelpTip>
      </p>
      {token && (
        <div className="success" role="status">
          Copy the secret token now; it is not shown again:{" "}
          <code className="mono">{token}</code>
        </div>
      )}
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>Connector</th>
              <th>Manages</th>
              <th>State</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((c) => (
              <tr key={c.id}>
                <td>
                  <strong>{c.name}</strong>
                  <br />
                  <small className="muted">
                    {c.provider
                      ? `Signs in with ${c.provider}`
                      : "No sign-in provider"}
                    {c.identityClaim && `, linked by ${c.identityClaim}`} ·
                    deactivation {c.deprovision}s
                  </small>
                </td>
                <td>
                  {c.users} accounts, {c.groups} groups
                </td>
                <td>
                  {!c.enabled ? (
                    <Status tone="neutral">off</Status>
                  ) : c.lastError ? (
                    <Status tone="warn">{c.lastError}</Status>
                  ) : (
                    <Status tone="good">
                      {c.lastUsed
                        ? "used " + formatDateTime(c.lastUsed)
                        : "waiting"}
                    </Status>
                  )}
                </td>
                <td className="button-row">
                  <button
                    onClick={() =>
                      void api<Report>(`/iam/scim/${c.id}/report`)
                        .then((r) => setReport({ name: c.name, report: r }))
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Compare
                  </button>
                  <button
                    onClick={async () => {
                      if (
                        await confirmAction({
                          title: `Replace the Token for “${c.name}”?`,
                          body: "The provider must be given the new one.",
                          confirmLabel: "Replace Token",
                          danger: true,
                        })
                      )
                        void api<{ token: string }>(
                          `/iam/scim/${c.id}/token`,
                          "POST",
                        )
                          .then((r) => setToken(r.token))
                          .catch((e) => setError(message(e)));
                    }}
                  >
                    <RefreshCw size={14} aria-hidden="true" /> New Token
                  </button>
                  <button onClick={() => setEditing(c)}>Edit</button>
                  <button
                    className="danger"
                    onClick={async () => {
                      if (
                        await confirmAction({
                          title: `Remove “${c.name}”?`,
                          body: "Its accounts stay; its groups become manual.",
                          confirmLabel: "Remove",
                          danger: true,
                        })
                      )
                        void api(`/iam/scim/${c.id}`, "DELETE")
                          .then(load)
                          .catch((e) => setError(message(e)));
                    }}
                  >
                    Remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {editing && (
        <ConnectorForm
          connector={editing}
          providers={providers}
          onClose={() => setEditing(null)}
          onSaved={(c) => {
            setEditing(null);
            if (c.token) setToken(c.token);
            void load();
          }}
        />
      )}
      {report && (
        <Modal
          title={`${report.name} Compared`}
          onClose={() => setReport(null)}
        >
          <p>
            Accounts:{" "}
            {Object.entries(report.report.users)
              .map(([k, v]) => `${v} ${k}`)
              .join(", ") || "none"}
            . Groups: {report.report.groups}.
          </p>
          {report.report.drift.length === 0 ? (
            <p className="muted">
              Everything matches what the provider last sent.
            </p>
          ) : (
            <ul>
              {report.report.drift.map((d) => (
                <li key={d}>{d}</li>
              ))}
            </ul>
          )}
        </Modal>
      )}
    </Panel>
  );
}

function ConnectorForm({
  connector,
  providers,
  onClose,
  onSaved,
}: {
  connector: Connector;
  providers: IdentityProvider[];
  onClose: () => void;
  onSaved: (c: Connector) => void;
}) {
  const [c, setC] = useState(connector),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const body = {
        name: c.name,
        providerId: c.providerId,
        identityClaim: c.identityClaim,
        deprovision: c.deprovision,
        enabled: c.enabled,
        version: c.version,
      };
      onSaved(
        await api<Connector>(
          c.id ? `/iam/scim/${c.id}` : "/iam/scim",
          c.id ? "PUT" : "POST",
          body,
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={c.id ? `Edit ${c.name}` : "New SCIM Connector"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={c.name}
            required
            maxLength={80}
            onChange={(e) => setC({ ...c, name: e.target.value })}
          />
        </Field>
        <Field
          label="Sign-in provider"
          hint="The provider these accounts sign in with"
        >
          <select
            value={c.providerId}
            onChange={(e) => setC({ ...c, providerId: e.target.value })}
          >
            <option value="">None</option>
            {providers.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          helpDoc="auth"
          label="Identity claim (optional)"
          hint="The provider's claim that carries the SCIM externalId, such as oid for Entra ID. Links a provisioned account at its first sign-in."
        >
          <input
            value={c.identityClaim}
            onChange={(e) => setC({ ...c, identityClaim: e.target.value })}
          />
        </Field>
        <Field label="When the provider deactivates or deletes an account">
          <select
            value={c.deprovision}
            onChange={(e) =>
              setC({
                ...c,
                deprovision: e.target.value as Connector["deprovision"],
              })
            }
          >
            <option value="suspend">Suspend it (reactivation lifts it)</option>
            <option value="offboard">
              Offboard it (only an administrator can reactivate)
            </option>
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={c.enabled}
            onChange={(e) => setC({ ...c, enabled: e.target.checked })}
          />
          Enabled
        </label>
        <div className="button-row">
          <button className="primary" type="submit">
            Save Connector
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
