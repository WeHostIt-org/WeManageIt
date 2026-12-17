// AI clients a person connected (docs/MCP.md): their AI keys and the OAuth
// clients they approved, with tier, scopes, last use and a revoke button.
// My AI shows a person's own; AI Tools and Access shows everyone's to
// administrators.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { Button } from "../../components/Button";
import { formatDateTime } from "../../lib/datetime";
import {
  clientState,
  grantSource,
  scopeText,
  tierTitle,
  workspaceScope,
  type AccessKey,
  type AccessView,
  type Grant,
  type OAuthClient,
} from "./access";
import "./ai.css";

type Row = { kind: "key" | "grant"; item: AccessKey | Grant };

export function AIClients({
  view,
  onChange,
  everyone = false,
  me,
}: {
  view: AccessView;
  onChange: () => void;
  everyone?: boolean;
  me: string;
}) {
  const [revoking, setRevoking] = useState<Row | null>(null);
  const rows: Row[] = [
    ...view.grants.map((g) => ({ kind: "grant" as const, item: g })),
    ...view.keys.map((k) => ({ kind: "key" as const, item: k })),
  ];
  return (
    <Panel title={everyone ? "Everyone's AI Clients" : "Connected Clients"}>
      {!everyone && view.paused && rows.length > 0 && (
        <p className="notice" role="note">
          Your AI clients are paused: you no longer hold the Use AI and Connect
          AI Clients rights, so each one is refused at its next call. Nothing
          was deleted; they work again once an administrator gives you the
          rights back.
        </p>
      )}
      {rows.length === 0 ? (
        <Empty title="No AI Clients">
          <span className="help-text">
            Clients connected with an AI key or approved with OAuth appear here,
            with what they may do and when they last called.
          </span>
        </Empty>
      ) : (
        <TableWrap label="AI clients">
          <table>
            <thead>
              <tr>
                <th scope="col">Client</th>
                {everyone && <th scope="col">Person</th>}
                <th scope="col">Tier</th>
                <th scope="col">Scopes</th>
                <th scope="col">Last Used</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ kind, item }) => {
                const s = clientState(item.state);
                const name =
                  kind === "key"
                    ? (item as AccessKey).name
                    : (item as Grant).client;
                return (
                  <tr key={kind + item.id}>
                    <th scope="row" data-label="Client">
                      {name}
                      <small className="muted ai-sub">
                        {kind === "key"
                          ? `AI key ending ${(item as AccessKey).hint}${item.client ? ` · ${item.client}` : ""}`
                          : grantSource(item as Grant)}
                      </small>
                    </th>
                    {everyone && (
                      <td data-label="Person">
                        {item.username || item.userId}
                      </td>
                    )}
                    <td data-label="Tier">{tierTitle(item.tier)}</td>
                    <td data-label="Scopes">
                      <span className="ai-sub">
                        Domains: {scopeText(item.domains, "All")}
                      </span>
                      <span className="ai-sub">
                        Workspaces: {workspaceScope(item)}
                      </span>
                      {kind === "key" &&
                        (item as AccessKey).ipAllow.length > 0 && (
                          <span className="ai-sub">
                            Addresses: {(item as AccessKey).ipAllow.join(", ")}
                          </span>
                        )}
                    </td>
                    <td data-label="Last Used">
                      {item.lastUsedAt ? <Ago at={item.lastUsedAt} /> : "Never"}
                      {item.lastIp && (
                        <small className="muted ai-sub">{item.lastIp}</small>
                      )}
                    </td>
                    <td data-label="State">
                      <Status tone={s.tone}>{s.text}</Status>
                      <small className="muted ai-sub">
                        {item.state === "revoked"
                          ? `By ${item.revokedBy || "someone"}${item.revokeReason ? `: ${item.revokeReason}` : ""}`
                          : `Until ${formatDateTime(item.expiresAt)}`}
                      </small>
                    </td>
                    <td data-label="Actions" className="row-actions">
                      {item.state === "active" &&
                        (item.userId === me || view.canEdit) && (
                          <button
                            type="button"
                            className="danger"
                            onClick={() => setRevoking({ kind, item })}
                          >
                            Revoke
                          </button>
                        )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {revoking && (
        <RevokeDialog
          row={revoking}
          other={revoking.item.userId !== me}
          onClose={() => setRevoking(null)}
          onDone={() => {
            setRevoking(null);
            onChange();
          }}
        />
      )}
    </Panel>
  );
}

function RevokeDialog({
  row,
  other,
  onClose,
  onDone,
}: {
  row: Row;
  other: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  async function revoke() {
    try {
      await api(
        `/ai/access/${row.kind === "key" ? "keys" : "grants"}/${row.item.id}/revoke`,
        "POST",
        { reason },
      );
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Revoke This AI Client?" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void revoke();
        }}
      >
        <p>
          It stops working at once
          {row.kind === "grant"
            ? ", with every token it holds. The client must be approved again to reconnect."
            : ". Make a new key to reconnect it."}
        </p>
        <ErrorBox error={error} />
        <Field
          label="Reason"
          required={other}
          hint={
            other
              ? "Required: the person sees why their client was revoked."
              : "Optional."
          }
        >
          <input
            value={reason}
            minLength={other ? 3 : undefined}
            required={other}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <Button type="submit" className="danger" busyLabel="Revoking…">
            Revoke
          </Button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** Registered and metadata OAuth clients, for administrators: delete one
 * to revoke every grant people gave it. */
export function OAuthClients({
  clients,
  onChange,
}: {
  clients: OAuthClient[];
  onChange: () => void;
}) {
  const [deleting, setDeleting] = useState<OAuthClient | null>(null);
  return (
    <Panel title="OAuth Clients">
      <p className="help-text">
        Clients that registered themselves or were named by a metadata document.
        A registered client chose its own name: no one checked it. One no one
        approves within 24 hours is removed by itself.
      </p>
      {clients.length === 0 ? (
        <Empty title="No OAuth Clients">
          <span className="help-text">
            Hosted clients appear here once they register or sign in.
          </span>
        </Empty>
      ) : (
        <TableWrap label="OAuth clients">
          <table>
            <thead>
              <tr>
                <th scope="col">Client</th>
                <th scope="col">Redirects To</th>
                <th scope="col">Approved By</th>
                <th scope="col">Last Used</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {clients.map((c) => (
                <tr key={c.id}>
                  <th scope="row" data-label="Client">
                    {c.name}
                    <small className="muted ai-sub">
                      {c.kind === "registered"
                        ? "Registered · name chosen by the client"
                        : "Metadata document"}
                    </small>
                  </th>
                  <td data-label="Redirects To">
                    <span className="ai-sub mono">
                      {c.redirectUris.join(", ")}
                    </span>
                  </td>
                  <td data-label="Approved By">
                    {c.grants === 1 ? "1 person" : `${c.grants} people`}
                  </td>
                  <td data-label="Last Used">
                    {c.lastUsedAt ? <Ago at={c.lastUsedAt} /> : "Never"}
                  </td>
                  <td data-label="Actions" className="row-actions">
                    <button
                      type="button"
                      className="danger"
                      onClick={() => setDeleting(c)}
                    >
                      Delete
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {deleting && (
        <DeleteClientDialog
          client={deleting}
          onClose={() => setDeleting(null)}
          onDone={() => {
            setDeleting(null);
            onChange();
          }}
        />
      )}
    </Panel>
  );
}

function DeleteClientDialog({
  client,
  onClose,
  onDone,
}: {
  client: OAuthClient;
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  async function remove() {
    try {
      await api(
        `/ai/access/clients/${encodeURIComponent(client.id)}/delete`,
        "POST",
        { reason },
      );
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Delete This OAuth Client?" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void remove();
        }}
      >
        <p>
          Every approval people gave it is revoked and its tokens stop at once.
          It may register again later, and people must approve it again.
        </p>
        <ErrorBox error={error} />
        <Field
          label="Reason"
          required
          hint="Required: it is kept in the audit trail."
        >
          <input
            value={reason}
            minLength={3}
            required
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <Button type="submit" className="danger" busyLabel="Deleting…">
            Delete
          </Button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
