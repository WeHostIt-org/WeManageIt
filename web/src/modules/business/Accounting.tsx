// The accounting system: which one, how it is connected, where income goes,
// taxes and reminders (docs/BUSINESS.md, Invoices).
import { useState } from "react";
import { Plus, X } from "lucide-react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Field, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import {
  providerName,
  type Books,
  type BooksChoices,
  type MoneySettings,
  type Provider,
} from "./bookkeeping";
import { CopyLine } from "./Leads";
import type { Ref } from "./model";
import { plain } from "./money";
import { EditDialog, Text } from "./parts";
import { Check, sendTo, useAct } from "./staffparts";

export const useBooks = (on = true) =>
  useList<Books>(on ? "/business/books" : null, {
    maxAge: 0,
    isEmpty: () => false,
  });

const choices: readonly (readonly [Provider, string])[] = [
  ["quickbooks", "QuickBooks Online"],
  ["xero", "Xero"],
  ["file", "A CSV File"],
];

export function AccountingDialog({ onClose }: { onClose: () => void }) {
  const read = useBooks(),
    act = useAct(),
    [chosen, setChosen] = useState<Provider | null>(null),
    b = read.data,
    now = chosen ?? b?.settings.provider ?? "file",
    connected = now === b?.provider && b?.state === "connected";
  if (b && (now === "file" || connected))
    return (
      <SettingsDialog
        key={now}
        books={b}
        provider={now}
        onChoose={setChosen}
        onClose={onClose}
      />
    );
  return (
    <Modal title="Accounting" onClose={onClose} medium>
      <ListState read={read} loading="Loading accounting…" empty={null}>
        {b && (
          <>
            <Choose books={b} value={now} onChange={setChosen} />
            {act.says}
            {b.redirectUrl ? (
              <AppForm
                key={now}
                books={b}
                provider={now as "quickbooks" | "xero"}
              />
            ) : (
              <p>
                WeManageIt has no public address yet, and {providerName(now)}{" "}
                has to return to it. An administrator sets it in Identity &
                Access, under Sign-In.
              </p>
            )}
          </>
        )}
      </ListState>
    </Modal>
  );
}

function Choose({
  books: b,
  value,
  onChange,
}: {
  books: Books;
  value: Provider;
  onChange: (p: Provider) => void;
}) {
  return (
    <fieldset className="bz-share bz-radio">
      <legend>Where Invoices Go</legend>
      {choices.map(([k, label]) => (
        <label key={k}>
          <input
            type="radio"
            name="provider"
            checked={value === k}
            onChange={() => onChange(k)}
          />
          <span>
            {label}
            <small>
              {k === "file"
                ? "You add it to any other system yourself."
                : b.provider === k && b.state === "connected"
                  ? "Connected as " + b.org
                  : b.provider === k && b.state === "signin"
                    ? "Someone has to sign in again."
                    : "Not connected."}
            </small>
          </span>
        </label>
      ))}
    </fieldset>
  );
}

/** AppForm keeps the app of an accounting system, then signs in with it. */
function AppForm({
  books: b,
  provider,
}: {
  books: Books;
  provider: "quickbooks" | "xero";
}) {
  const act = useAct(),
    same = b.provider === provider,
    [clientId, setClientId] = useState(same ? b.clientId : ""),
    [clientSecret, setSecret] = useState(""),
    name = providerName(provider);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void act.run(async () => {
          if (!same || clientSecret || clientId !== b.clientId)
            await sendTo(
              "books/app",
              { provider, clientId, clientSecret, revision: b.revision },
              "PUT",
            );
          const { url } = await sendTo<{ url: string }>("books/sign-in");
          if (!/^https?:\/\//.test(url)) throw new Error("No address to open.");
          location.assign(url);
        });
      }}
    >
      <ol className="bz-how">
        <li>
          Make an app of your own at{" "}
          {provider === "xero" ? (
            <a
              href="https://developer.xero.com/app/manage"
              target="_blank"
              rel="noreferrer"
            >
              developer.xero.com
            </a>
          ) : (
            <a
              href="https://developer.intuit.com/app/developer/dashboard"
              target="_blank"
              rel="noreferrer"
            >
              developer.intuit.com
            </a>
          )}
          , so that nobody stands between you and your accounting.
        </li>
        <li>
          Add the return address below to it, exactly as it is written here.
        </li>
        <li>Paste its client ID and secret here, then sign in.</li>
      </ol>
      <CopyLine label="Return Address" value={b.redirectUrl} />
      <Text
        label="Client ID"
        required
        max={200}
        value={clientId}
        onChange={setClientId}
      />
      <Text
        label="Client Secret"
        type="password"
        required={!same}
        max={500}
        hint={same ? "Empty keeps the saved one." : "It is stored sealed."}
        value={clientSecret}
        onChange={setSecret}
      />
      {act.says}
      <div className="form-actions">
        <button type="submit" className="primary" disabled={act.busy}>
          Sign In to {name}
        </button>
      </div>
    </form>
  );
}

function SettingsDialog({
  books: b,
  provider,
  onChoose,
  onClose,
}: {
  books: Books;
  provider: Provider;
  onChoose: (p: Provider) => void;
  onClose: () => void;
}) {
  const linked = provider !== "file",
    read = useList<BooksChoices>(linked ? "/business/books/choices" : null, {
      maxAge: 60_000,
      isEmpty: () => false,
    }),
    c = read.data,
    name = providerName(provider);
  return (
    <EditDialog<MoneySettings>
      title="Accounting"
      start={{
        ...b.settings,
        provider,
        taxes: b.settings.taxes.map((t) => ({
          ...t,
          percent: plain(t.percent),
        })),
      }}
      save={(v) => sendTo("books/settings", v, "PUT")}
      remove={
        linked
          ? {
              label: "Disconnect",
              body: `WeManageIt forgets its access to ${name}. Invoices stay on both sides, and payments are no longer read.`,
              run: () => sendTo("books", undefined, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Choose books={b} value={provider} onChange={onChoose} />
          {linked && !c && (
            <ListState read={read} loading={`Asking ${name}…`} empty={null}>
              {null}
            </ListState>
          )}
          {linked && c && (
            <div className="form-grid">
              {(
                [
                  ["services", "Services Go To", c.income],
                  ["hours", "Hours and Projects Go To", c.income],
                  ["other", "Everything Else Goes To", c.income],
                  ["bills", "Bills Go To", c.expenses],
                ] as const
              ).map(([k, label, list]) => (
                <Pick
                  key={k}
                  label={label}
                  list={list}
                  required={k !== "bills"}
                  value={v[k]}
                  onChange={(id) => set({ [k]: id })}
                />
              ))}
            </div>
          )}
          <fieldset className="bz-steps bz-taxes">
            <legend>Taxes</legend>
            {v.taxes.map((t, i) => {
              const put = (change: Partial<typeof t>) =>
                set({
                  taxes: v.taxes.map((x, at) =>
                    at === i ? { ...x, ...change } : x,
                  ),
                });
              return (
                <div
                  key={i}
                  role="group"
                  aria-label={t.name || "tax " + (i + 1)}
                >
                  <input
                    aria-label={`Name of tax ${i + 1}`}
                    required
                    maxLength={60}
                    placeholder="HST"
                    value={t.name}
                    onChange={(e) => put({ name: e.target.value })}
                  />
                  <label>
                    Percent
                    <input
                      inputMode="decimal"
                      aria-label={"Percent of " + (t.name || "tax " + (i + 1))}
                      required
                      maxLength={6}
                      value={t.percent}
                      onChange={(e) => put({ percent: e.target.value })}
                    />
                  </label>
                  {linked && c && (
                    <select
                      aria-label={`${t.name || "Tax " + (i + 1)} in ${name}`}
                      value={t.code}
                      onChange={(e) => put({ code: e.target.value })}
                    >
                      <option value="">Choose in {name}</option>
                      {c.taxes.map((x) => (
                        <option key={x.id} value={x.id}>
                          {x.name}
                        </option>
                      ))}
                    </select>
                  )}
                  <button
                    type="button"
                    className="icon"
                    aria-label={"Remove " + (t.name || "tax " + (i + 1))}
                    title="Remove"
                    onClick={() =>
                      set({ taxes: v.taxes.filter((_, at) => at !== i) })
                    }
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </div>
              );
            })}
            <button
              type="button"
              onClick={() =>
                set({
                  taxes: [...v.taxes, { name: "", percent: "", code: "" }],
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              Add Tax
            </button>
            <p className="muted small">
              The first is the usual one. Choose another for a customer in their
              billing details.
              {linked && " " + name + " works out the tax that counts."}
            </p>
          </fieldset>
          {linked && c && (
            <Pick
              label="For Customers Who Pay No Tax"
              list={c.taxes}
              value={v.noTax}
              onChange={(noTax) => set({ noTax })}
            />
          )}
          <Check
            label="Bill services before the month they are for"
            detail="December’s invoice then has January’s services, with December’s hours."
            checked={v.ahead}
            onChange={(ahead) => set({ ahead })}
          />
          {linked && (
            <Check
              label="Send approved bills too"
              detail="From now on. Bills you approved before stay where they are."
              checked={v.sendBills}
              disabled={!v.bills}
              onChange={(sendBills) => set({ sendBills })}
            />
          )}
          <p className="muted small">
            {linked
              ? `Drafts arrive as drafts. ${name} numbers and sends the invoice. Payments are read back every hour.`
              : "Nothing leaves WeManageIt. You download a month’s invoices, and note here what was paid."}
          </p>
        </>
      )}
    </EditDialog>
  );
}

function Pick({
  label,
  list,
  value,
  required,
  onChange,
}: {
  label: string;
  list: Ref[];
  value: string;
  required?: boolean;
  onChange: (id: string) => void;
}) {
  return (
    <Field label={label} required={required}>
      <select
        required={required}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">Choose one</option>
        {value && !list.some((x) => x.id === value) && (
          <option value={value}>No longer there</option>
        )}
        {list.map((x) => (
          <option key={x.id} value={x.id}>
            {x.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

export function RemindersDialog({ onClose }: { onClose: () => void }) {
  const read = useBooks(),
    b = read.data;
  if (!b)
    return (
      <Modal title="Reminders" onClose={onClose} medium>
        <ListState read={read} loading="Loading reminders…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  return (
    <EditDialog<MoneySettings>
      title="Reminders"
      start={b.settings}
      save={(v) => sendTo("books/settings", v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Check
            label="Remind customers of late invoices"
            detail="On working days, one email for every step."
            checked={v.remind}
            onChange={(remind) => set({ remind })}
          />
          {!b.mail && (
            <p>
              <Status tone="warn">Email Is Not Set Up</Status> Nothing goes out
              until an administrator sets it up in Settings.
            </p>
          )}
          <fieldset className="bz-steps bz-reminders">
            <legend>Emails</legend>
            {v.reminders.map((s, i) => {
              const put = (change: Partial<typeof s>) =>
                  set({
                    reminders: v.reminders.map((x, at) =>
                      at === i ? { ...x, ...change } : x,
                    ),
                  }),
                n = i + 1;
              return (
                <details key={i}>
                  <summary>
                    {s.days || "?"} days after the date to pay
                    <small>{s.subject}</small>
                  </summary>
                  <Field label={"Days for Reminder " + n} required>
                    <input
                      type="number"
                      required
                      min={1}
                      max={365}
                      value={s.days || ""}
                      onChange={(e) => put({ days: Number(e.target.value) })}
                    />
                  </Field>
                  <Text
                    label={"Subject of Reminder " + n}
                    required
                    max={200}
                    value={s.subject}
                    onChange={(subject) => put({ subject })}
                  />
                  <Text
                    label={"Message of Reminder " + n}
                    required
                    rows={6}
                    max={4000}
                    value={s.body}
                    onChange={(body) => put({ body })}
                  />
                  <button
                    type="button"
                    onClick={() =>
                      set({
                        reminders: v.reminders.filter((_, at) => at !== i),
                      })
                    }
                  >
                    Remove Reminder {n}
                  </button>
                </details>
              );
            })}
            <button
              type="button"
              onClick={() =>
                set({
                  reminders: [
                    ...v.reminders,
                    {
                      days: Math.min(
                        365,
                        Math.max(0, ...v.reminders.map((s) => s.days)) + 14,
                      ),
                      subject: "Invoice {invoice} is {days} days late",
                      body: "Hello,\n\nInvoice {invoice} for {amount} was due on {date}.\n\nThank you",
                    },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              Add Reminder
            </button>
          </fieldset>
          <p className="muted small">
            {"{company}, {invoice}, {amount}, {date} and {days}"} are filled in.
            After the last one, whoever looks after the customer hears of it.
            Turn reminders off for one customer in their billing details.
          </p>
        </>
      )}
    </EditDialog>
  );
}
