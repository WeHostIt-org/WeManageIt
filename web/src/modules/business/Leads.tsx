// The Leads tab of Deals: people who asked about your services and are not
// a deal yet, the form they write on, and who gets them.
import { useState } from "react";
import { Copy, FileText, Plus, Trash2, Users } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import type { Lead, LeadForm, LeadList, Overview } from "./model";
import { EditDialog, Text, changed, maxAge, useAddress } from "./parts";

export const useLeads = (state = "new") =>
  useList<LeadList>("/business/leads?state=" + state, {
    maxAge,
    keep: "business-leads",
    isEmpty: (d) => d.leads.length === 0,
  });

export default function Leads({ me }: { me?: Overview }) {
  const at = useAddress("deals"),
    unfit = at.get("state") === "unfit",
    read = useLeads(unfit ? "unfit" : "new"),
    may = me?.customers === "manage",
    [dialog, setDialog] = useState<"form" | "share" | "add" | "">(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState("");
  const run = async (l: Lead, work: () => Promise<unknown>, said: string) => {
    setBusy(l.id);
    setError("");
    setNotice("");
    try {
      await work();
      setNotice(said);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
      changed();
    }
  };
  const change = (l: Lead, to: Partial<Lead>, said: string) =>
    run(
      l,
      () =>
        api("/business/leads/" + l.id, "PUT", {
          ownerId: l.ownerId,
          state: l.state,
          ...to,
        }),
      said,
    );
  return (
    <>
      <div className="bz-bar">
        <label className="check">
          <input
            type="checkbox"
            checked={unfit}
            onChange={(e) => at.set({ state: e.target.checked ? "unfit" : "" })}
          />
          Not a fit
        </label>
        {may && (
          <div className="bz-actions bz-end">
            <button type="button" onClick={() => setDialog("form")}>
              <FileText size={16} aria-hidden="true" />
              Lead Form
            </button>
            <button type="button" onClick={() => setDialog("share")}>
              <Users size={16} aria-hidden="true" />
              Who Gets New Leads
            </button>
            <button type="button" onClick={() => setDialog("add")}>
              <Plus size={16} aria-hidden="true" />
              Add Lead
            </button>
          </div>
        )}
      </div>
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading leads…"
        empty={
          <Empty title={unfit ? "Nothing Here" : "No Leads Waiting"}>
            {unfit
              ? "Leads that you mark as not a fit wait here until they are deleted."
              : "New ones from your website form appear here."}
          </Empty>
        }
      >
        <ul className="bz-leads">
          {read.data?.leads.map((l) => (
            <li key={l.id}>
              <div>
                <h3>{l.name}</h3>
                <p className="muted small">
                  {l.person && l.person !== l.name && l.person + ", "}
                  <Ago at={l.createdAt} />,{" "}
                  {l.source === "form" ? "website form" : "added by hand"}
                </p>
                {l.message && <p className="bz-notes">{l.message}</p>}
                <p className="bz-reach">
                  {l.email && <a href={"mailto:" + l.email}>{l.email}</a>}
                  {l.phone && <span>{l.phone}</span>}
                  {l.newsAt && (
                    <span className="muted">
                      Agreed to news on {formatDate(l.newsAt)}
                    </span>
                  )}
                </p>
              </div>
              <div className="bz-lead-do">
                {l.spam && <Status tone="warn">Looks Like Spam</Status>}
                {may && !unfit ? (
                  <Choice
                    aria-label={"Who gets " + l.name}
                    value={l.ownerId}
                    options={[
                      { value: "", label: "For Nobody Yet" },
                      ...(me?.owners ?? []).map((o) => ({
                        value: o.id,
                        label: "For " + o.name,
                      })),
                    ]}
                    onChange={(ownerId) =>
                      void change(l, { ownerId }, `${l.name} was handed over.`)
                    }
                  />
                ) : (
                  <span className="muted">
                    {l.owner ? "For " + l.owner : "For nobody yet"}
                  </span>
                )}
                {may && (
                  <div className="bz-actions">
                    {unfit ? (
                      <button
                        type="button"
                        disabled={busy === l.id}
                        onClick={() =>
                          void change(
                            l,
                            { state: "new" },
                            `${l.name} is a lead again.`,
                          )
                        }
                      >
                        Bring Back
                      </button>
                    ) : (
                      <>
                        <button
                          type="button"
                          disabled={busy === l.id}
                          aria-label={l.name + ": not a fit"}
                          onClick={() =>
                            void change(
                              l,
                              { state: "unfit" },
                              `${l.name} was marked as not a fit.`,
                            )
                          }
                        >
                          Not a Fit
                        </button>
                        <button
                          type="button"
                          disabled={busy === l.id}
                          aria-label={"Make a deal of " + l.name}
                          onClick={() =>
                            void run(
                              l,
                              () => api(`/business/leads/${l.id}/deal`, "POST"),
                              `${l.name} is now a deal, and a company under Companies.`,
                            )
                          }
                        >
                          Make Deal
                        </button>
                      </>
                    )}
                    <RowMenu
                      label={"More actions for " + l.name}
                      actions={[
                        {
                          label: "Delete Lead",
                          icon: Trash2,
                          danger: true,
                          onSelect: async () => {
                            if (
                              await confirmAction({
                                title: `Delete ${l.name}?`,
                                body: "What they wrote is deleted for good.",
                                confirmLabel: "Delete Lead",
                                danger: true,
                              })
                            )
                              void run(
                                l,
                                () => api("/business/leads/" + l.id, "DELETE"),
                                `${l.name} was deleted.`,
                              );
                          },
                        },
                      ]}
                    />
                  </div>
                )}
              </div>
            </li>
          ))}
        </ul>
      </ListState>
      {dialog === "add" && <AddLead me={me} onClose={() => setDialog("")} />}
      {(dialog === "form" || dialog === "share") && (
        <FormDialog what={dialog} me={me} onClose={() => setDialog("")} />
      )}
    </>
  );
}

function AddLead({ me, onClose }: { me?: Overview; onClose: () => void }) {
  return (
    <EditDialog
      title="Add Lead"
      saveLabel="Add Lead"
      start={{
        name: "",
        person: "",
        email: "",
        phone: "",
        message: "",
        ownerId: "",
      }}
      save={(v) => api("/business/leads", "POST", v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <div className="form-grid">
            <Text
              label="Company or Name"
              required
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <Text
              label="Who You Spoke With"
              value={v.person}
              onChange={(person) => set({ person })}
            />
            <Text
              label="Email"
              type="email"
              max={254}
              value={v.email}
              onChange={(email) => set({ email })}
            />
            <Text
              label="Phone"
              type="tel"
              max={60}
              value={v.phone}
              onChange={(phone) => set({ phone })}
            />
          </div>
          <Text
            label="What They Need"
            rows={3}
            max={5000}
            value={v.message}
            onChange={(message) => set({ message })}
          />
          <Field label="Who Gets It">
            <Choice
              value={v.ownerId}
              options={[
                { value: "", label: "As Set Under Who Gets New Leads" },
                ...(me?.owners ?? []).map((o) => ({
                  value: o.id,
                  label: o.name,
                })),
              ]}
              onChange={(ownerId) => set({ ownerId })}
            />
          </Field>
        </>
      )}
    </EditDialog>
  );
}

function FormDialog({
  what,
  me,
  onClose,
}: {
  what: "form" | "share";
  me?: Overview;
  onClose: () => void;
}) {
  const read = useList<LeadForm>("/business/lead-form", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    title = what === "form" ? "Lead Form" : "Who Gets New Leads";
  if (!read.data)
    return (
      <Modal title={title} onClose={onClose} medium>
        <ListState read={read} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  const { url, ...start } = read.data,
    owners = me?.owners ?? [];
  return (
    <EditDialog<Omit<LeadForm, "url">>
      title={title}
      start={start}
      save={(v) => api("/business/lead-form", "PUT", v)}
      onClose={onClose}
    >
      {(v, set) =>
        what === "form" ? (
          <>
            <p>
              Anyone can write to you on this form. It asks for a name, an email
              address and what they need, and whether you may email them news.
              That box is off to begin with, and the answer is kept with the
              contact.
            </p>
            <label className="check">
              <input
                type="checkbox"
                checked={v.open}
                onChange={(e) => set({ open: e.target.checked })}
              />
              The form is open
            </label>
            <Text
              label="Title"
              required
              value={v.title}
              onChange={(title) => set({ title })}
            />
            <Text
              label="What It Says Afterwards"
              max={300}
              value={v.thanks}
              onChange={(thanks) => set({ thanks })}
            />
            {url ? (
              <>
                <CopyLine label="Address" value={url} />
                <CopyLine
                  label="Code for a Page of Your Website"
                  value={`<iframe src="${url}" title="${v.title.replace(/[&<>"]/g, "")}" width="100%" height="720" style="border:0"></iframe>`}
                />
              </>
            ) : (
              <p className="muted">
                Its address appears here once you have saved it.
              </p>
            )}
            <Field
              label="Delete Leads That Are Not a Fit After, in Days"
              required
            >
              <input
                type="number"
                min={1}
                max={730}
                required
                value={v.keepDays}
                onChange={(e) => set({ keepDays: Number(e.target.value) })}
              />
            </Field>
          </>
        ) : (
          <>
            <fieldset className="bz-share">
              <legend className="sr-only">Who gets new leads</legend>
              {(
                [
                  ["turns", "Take Turns", "People who left are skipped."],
                  [
                    "rules",
                    "By Rule",
                    "The first rule whose words a lead mentions decides.",
                  ],
                  ["nobody", "Nobody", "Leads wait until someone takes them."],
                ] as const
              ).map(([share, label, hint]) => (
                <label key={share}>
                  <input
                    type="radio"
                    name="share"
                    checked={v.share === share}
                    onChange={() => set({ share })}
                  />
                  <span>
                    <b>{label}</b>
                    <small>{hint}</small>
                  </span>
                </label>
              ))}
            </fieldset>
            {v.share === "turns" && (
              <fieldset className="bz-share">
                <legend>Who Takes Turns</legend>
                {owners.map((o) => (
                  <label key={o.id}>
                    <input
                      type="checkbox"
                      checked={v.people.includes(o.id)}
                      onChange={(e) =>
                        set({
                          people: e.target.checked
                            ? [...v.people, o.id]
                            : v.people.filter((id) => id !== o.id),
                        })
                      }
                    />
                    <span>{o.name}</span>
                  </label>
                ))}
                {!owners.length && (
                  <p className="muted">Add people to the directory first.</p>
                )}
              </fieldset>
            )}
            {v.share === "rules" && (
              <fieldset className="bz-steps">
                <legend>Rules</legend>
                {v.rules.map((r, i) => {
                  const rule = (change: Partial<typeof r>) =>
                    set({
                      rules: v.rules.map((x, n) =>
                        n === i ? { ...x, ...change } : x,
                      ),
                    });
                  return (
                    <div key={i}>
                      <input
                        aria-label={`Words of rule ${i + 1}`}
                        placeholder="Hamilton, Burlington"
                        required
                        maxLength={200}
                        value={r.words}
                        onChange={(e) => rule({ words: e.target.value })}
                      />
                      <select
                        aria-label={`Who gets rule ${i + 1}`}
                        required
                        value={r.personId}
                        onChange={(e) => rule({ personId: e.target.value })}
                      >
                        <option value="">Choose who</option>
                        {owners.map((o) => (
                          <option key={o.id} value={o.id}>
                            {o.name}
                          </option>
                        ))}
                      </select>
                      <button
                        type="button"
                        className="icon"
                        aria-label={`Remove rule ${i + 1}`}
                        onClick={() =>
                          set({ rules: v.rules.filter((_, n) => n !== i) })
                        }
                      >
                        <Trash2 size={16} aria-hidden="true" />
                      </button>
                    </div>
                  );
                })}
                <button
                  type="button"
                  onClick={() =>
                    set({ rules: [...v.rules, { words: "", personId: "" }] })
                  }
                >
                  <Plus size={16} aria-hidden="true" />
                  Add Rule
                </button>
              </fieldset>
            )}
          </>
        )
      }
    </EditDialog>
  );
}

/** CopyLine is a value to copy. */
export function CopyLine({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <Field label={label}>
      <div className="bz-copy">
        <input
          readOnly
          aria-label={label}
          value={value}
          onFocus={(e) => e.target.select()}
        />
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(value)
              .then(() => setCopied(true))
              .catch(() => {})
          }
        >
          <Copy size={16} aria-hidden="true" />
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
    </Field>
  );
}
