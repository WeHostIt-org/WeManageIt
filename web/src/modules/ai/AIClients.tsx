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
  scopeText,
  tierTitle,
  type AccessKey,
  type AccessView,
  type Grant,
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
                          : "OAuth"}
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
                        Workspaces: {scopeText(item.workspaces, "All")}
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
