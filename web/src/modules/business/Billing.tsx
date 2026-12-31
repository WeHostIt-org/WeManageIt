// A company's billing details: what its quotes and invoices need.
import { useState, type ReactNode } from "react";
import { Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { ErrorBox, Field } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import {
  day,
  type Billing,
  type Company,
  type CompanyInput,
  type TaxNumber,
} from "./model";
import { EditDialog, Text, changed } from "./parts";
import {
  schemeName,
  schemes,
  taxNumberText,
  termsText,
  usualTerms,
} from "./ownfields";

export default function BillingPanel({
  company: c,
  input,
  may,
}: {
  company: Company;
  /** input is the company as it is sent back. */
  input: CompanyInput;
  may: boolean;
}) {
  const b = c.billing,
    [editing, setEditing] = useState(false),
    [asking, setAsking] = useState(""),
    [error, setError] = useState("");
  const check = async (scheme: string) => {
    setAsking(scheme);
    setError("");
    try {
      await api(`/business/companies/${c.id}/tax-check`, "POST", { scheme });
      changed();
    } catch (e) {
      setError(message(e));
    } finally {
      setAsking("");
    }
  };
  return (
    <Panel
      title="Billing Details"
      action={
        may && (
          <button type="button" onClick={() => setEditing(true)}>
            Edit
          </button>
        )
      }
    >
      <ErrorBox error={error} />
      <Facts
        items={[
          ["Legal Name", b.legalName || c.name],
          ...b.taxNumbers.map((n): [string, ReactNode] => [
            schemeName(n.scheme),
            <span key={n.scheme + n.number} className="bz-tax">
              {taxNumberText(n.scheme, n.number)}
              <TaxState number={n} />
              {may && n.scheme.startsWith("eu-") && (
                <button
                  type="button"
                  disabled={!!asking}
                  onClick={() => void check(n.scheme)}
                >
                  {asking === n.scheme
                    ? "Asking…"
                    : n.checkedAt
                      ? "Check Again"
                      : "Check With the EU"}
                </button>
              )}
            </span>,
          ]),
          [
            "Tax",
            b.exempt
              ? `Pays none: ${b.exemptReason}${b.exemptUntil ? `, certificate until ${day(b.exemptUntil)}` : ""}`
              : b.taxNumbers.length
                ? undefined
                : "No tax number yet",
          ],
          ["Payment Terms", termsText(b.terms)],
          [
            "Order Number",
            b.orderNumber ? "Needed on every invoice" : "Not needed",
          ],
          ["Tax on Invoices", b.exempt ? undefined : b.tax || undefined],
          ["Reminders", b.noReminders ? "Never by themselves" : undefined],
          [
            "Invoices Go To",
            b.email ? <a href={"mailto:" + b.email}>{b.email}</a> : "Not set",
          ],
        ]}
      />
      {editing && (
        <BillingDialog
          company={c}
          input={input}
          onClose={() => setEditing(false)}
        />
      )}
    </Panel>
  );
}

function TaxState({ number: n }: { number: TaxNumber }) {
  if (n.checkedAt)
    return (
      <Status tone={n.registered ? "good" : "bad"}>
        {n.registered ? "Registered" : "Not Registered"} in the EU,{" "}
        {formatDate(n.checkedAt)}
      </Status>
    );
  return n.scheme === "other" ? null : (
    <Status tone="neutral">Written Correctly</Status>
  );
}

function BillingDialog({
  company: c,
  input,
  onClose,
}: {
  company: Company;
  input: CompanyInput;
  onClose: () => void;
}) {
  return (
    <EditDialog<Billing & { another: boolean }>
      title="Billing Details"
      start={{ ...c.billing, another: !usualTerms.includes(c.billing.terms) }}
      save={({ another: _, ...billing }) =>
        // Own fields are left out: they stay as they are.
        api("/business/companies/" + c.id, "PUT", {
          ...input,
          fields: undefined,
          billing: {
            ...billing,
            taxNumbers: billing.taxNumbers.filter((n) => n.number.trim()),
          },
        })
      }
      onClose={onClose}
    >
      {(v, set) => {
        const change = (i: number, to: Partial<TaxNumber>) =>
            set({
              taxNumbers: v.taxNumbers.map((n, j) =>
                j === i ? { ...n, ...to } : n,
              ),
            }),
          used = v.taxNumbers.map((n) => n.scheme),
          free = schemes.filter(
            (s) => s.id === "other" || !used.includes(s.id),
          );
        return (
          <>
            <Text
              label="Legal Name"
              max={200}
              placeholder={c.name}
              value={v.legalName}
              onChange={(legalName) => set({ legalName })}
            />
            <fieldset className="bz-steps">
              <legend>Tax Numbers</legend>
              {v.taxNumbers.map((n, i) => (
                <div key={i}>
                  <select
                    aria-label={`Country and kind of number ${i + 1}`}
                    value={n.scheme}
                    onChange={(e) => change(i, { scheme: e.target.value })}
                  >
                    {schemes
                      .filter((s) => s.id === n.scheme || free.includes(s))
                      .map((s) => (
                        <option key={s.id} value={s.id}>
                          {s.name}
                        </option>
                      ))}
                  </select>
                  <input
                    aria-label={"Number, " + schemeName(n.scheme)}
                    maxLength={60}
                    placeholder={
                      schemes.find((s) => s.id === n.scheme)?.example
                    }
                    value={n.number}
                    onChange={(e) => change(i, { number: e.target.value })}
                  />
                  <button
                    type="button"
                    aria-label={"Remove " + schemeName(n.scheme)}
                    onClick={() =>
                      set({
                        taxNumbers: v.taxNumbers.filter((_, j) => j !== i),
                      })
                    }
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </div>
              ))}
              <button
                type="button"
                onClick={() =>
                  set({
                    taxNumbers: [
                      ...v.taxNumbers,
                      {
                        scheme: free[0].id,
                        number: "",
                        checkedAt: null,
                        registered: false,
                      },
                    ],
                  })
                }
              >
                <Plus size={16} aria-hidden="true" />
                Add Tax Number
              </button>
              <p className="muted small">
                WeManageIt checks that a number is written correctly. Once it is
                saved, Check With the EU asks the EU&rsquo;s VIES service about
                an EU number, and sends only the number.
              </p>
            </fieldset>
            <label className="check">
              <input
                type="checkbox"
                checked={v.exempt}
                onChange={(e) => set({ exempt: e.target.checked })}
              />
              Pays no tax
            </label>
            {v.exempt && (
              <div className="form-grid">
                <Text
                  label="Why"
                  required
                  max={300}
                  placeholder="Public school"
                  value={v.exemptReason}
                  onChange={(exemptReason) => set({ exemptReason })}
                />
                <Text
                  label="Certificate Until"
                  type="date"
                  value={v.exemptUntil}
                  onChange={(exemptUntil) => set({ exemptUntil })}
                  hint="Whoever looks after them hears of it 30 days before."
                />
              </div>
            )}
            <div className="form-grid">
              <Field label="Payment Terms">
                <select
                  value={v.another ? "another" : v.terms}
                  onChange={(e) =>
                    e.target.value === "another"
                      ? set({ another: true })
                      : set({ another: false, terms: Number(e.target.value) })
                  }
                >
                  {usualTerms.map((n) => (
                    <option key={n} value={n}>
                      {termsText(n)}
                    </option>
                  ))}
                  <option value="another">Another Number of Days</option>
                </select>
              </Field>
              {v.another && (
                <Field label="Days to Pay" required>
                  <input
                    type="number"
                    min={0}
                    max={365}
                    required
                    value={v.terms}
                    onChange={(e) => set({ terms: Number(e.target.value) })}
                  />
                </Field>
              )}
              <Text
                label="Invoices Go To"
                type="email"
                max={254}
                value={v.email}
                onChange={(email) => set({ email })}
              />
              {!v.exempt && (
                <Text
                  label="Tax on Invoices"
                  max={60}
                  placeholder="The usual one"
                  hint="The name of a tax in Accounting. Empty is the usual one."
                  value={v.tax}
                  onChange={(tax) => set({ tax })}
                />
              )}
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={v.orderNumber}
                onChange={(e) => set({ orderNumber: e.target.checked })}
              />
              An order number is needed on every invoice
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={v.noReminders}
                onChange={(e) => set({ noReminders: e.target.checked })}
              />
              Never remind them of late invoices by itself
            </label>
          </>
        );
      }}
    </EditDialog>
  );
}
