import { useState, type FormEvent } from "react";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Signed } from "./fields";
import type { Card, Offer, Offers } from "./types";

const words = (o: Offer) =>
  o.mode === "none"
    ? "No apps"
    : o.mode === "official"
      ? "The official apps"
      : o.apps.length === 1
        ? "1 app"
        : `${o.apps.length} apps`;

// Tenants says which apps tenants may install as their own Stacks.
export default function Tenants({ apps }: { apps: Card[] }) {
  const read = useList<Offers>("/app-catalog/tenants", {
    isEmpty: () => false,
  });
  const [editing, setEditing] = useState<Offer | null>(null);
  const all = useList<{ id: number; name: string }[]>("/tenants");
  const offers = read.data;
  const own = (id: number) => offers?.tenants.find((o) => o.tenantId === id);
  const rows = Array.isArray(all.data) ? all.data : [];
  return (
    <section className="rpanel" aria-labelledby="catalog-tenants-title">
      <header>
        <h2 id="catalog-tenants-title">Apps for Tenants</h2>
      </header>
      <div className="rpanel-body">
        <HelpTip doc="appcatalog">
          Tenants install these as Stacks of their own, inside their limits. An
          app that needs a risk accepted is never offered to a tenant.
        </HelpTip>
      </div>
      <ListState read={read} loading="Loading…" empty={null}>
        {offers && (
          <TableWrap label="Apps for tenants">
            <table>
              <thead>
                <tr>
                  <th scope="col">Tenant</th>
                  <th scope="col">May Install</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <th scope="row">Every Tenant</th>
                  <td>
                    {words(offers.default)}
                    {offers.allowUnsigned && (
                      <span className="row-detail">
                        <Status tone="warn">Unsigned Apps Allowed</Status>
                      </span>
                    )}
                  </td>
                  <td>
                    <button
                      type="button"
                      aria-label="Edit every tenant"
                      onClick={() => setEditing(offers.default)}
                    >
                      Edit
                    </button>
                  </td>
                </tr>
                {rows.map((t) => {
                  const o = own(t.id);
                  return (
                    <tr key={t.id}>
                      <th scope="row">{t.name}</th>
                      <td>
                        {o
                          ? words(o)
                          : `As every tenant: ${words(offers.default).toLowerCase()}`}
                      </td>
                      <td>
                        <button
                          type="button"
                          aria-label={"Edit " + t.name}
                          onClick={() =>
                            setEditing(
                              o ?? {
                                ...offers.default,
                                tenantId: t.id,
                                tenant: t.name,
                              },
                            )
                          }
                        >
                          Edit
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </ListState>
      {editing && (
        <OfferDialog
          offer={editing}
          apps={apps}
          allowUnsigned={!!offers?.allowUnsigned}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void read.retry();
          }}
        />
      )}
    </section>
  );
}

function OfferDialog({
  offer,
  apps,
  allowUnsigned,
  onClose,
  onSaved,
}: {
  offer: Offer;
  apps: Card[];
  allowUnsigned: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [mode, setMode] = useState<string>(offer.mode),
    [chosen, setChosen] = useState(offer.apps),
    [unsigned, setUnsigned] = useState(allowUnsigned),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/app-catalog/tenants", "PUT", {
        tenantId: offer.tenantId,
        mode,
        apps: chosen,
        ...(offer.tenantId === 0 ? { allowUnsigned: unsigned } : {}),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={"Apps For " + (offer.tenant || "Every Tenant")}
      onClose={onClose}
    >
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="May Install">
          <select value={mode} onChange={(e) => setMode(e.target.value)}>
            {offer.tenantId !== 0 && (
              <option value="default">As Every Tenant</option>
            )}
            <option value="none">No Apps</option>
            <option value="official">The Official Apps</option>
            <option value="listed">Chosen Apps</option>
          </select>
        </Field>
        {mode === "listed" && (
          <fieldset className="fleet-rules">
            <legend>Apps</legend>
            {apps
              .filter((a) => a.warnings === 0 && (a.signed || unsigned))
              .map((a) => {
                const key = a.source + "/" + a.id;
                return (
                  <label className="check" key={key}>
                    <input
                      type="checkbox"
                      checked={chosen.includes(key)}
                      onChange={(e) =>
                        setChosen(
                          e.target.checked
                            ? [...chosen, key]
                            : chosen.filter((x) => x !== key),
                        )
                      }
                    />
                    {a.name}
                    {a.source !== "official" && ` (${a.catalog})`}
                    {!a.signed && <Signed signed={false} />}
                  </label>
                );
              })}
          </fieldset>
        )}
        {offer.tenantId === 0 && (
          <>
            <label className="check">
              <input
                type="checkbox"
                checked={unsigned}
                onChange={(e) => setUnsigned(e.target.checked)}
              />
              Allow apps that are not signed
            </label>
            <p className="help-text">
              This counts for every tenant. Nothing proves who wrote an unsigned
              app, or that it is what they published.
            </p>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
