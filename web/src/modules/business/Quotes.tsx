// Business's Quotes (#Business%20quotes): what customers are offered, the
// editor with what the customer sees, and what became of each one
// (docs/BUSINESS.md).
import { useEffect, useRef, useState } from "react";
import {
  Check as Tick,
  Copy,
  Download,
  Plus,
  Send,
  Settings2,
  Trash2,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { setLeaveGuard } from "../../lib/leave-guard";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Facts,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { day, money, pageHash, type Overview } from "./model";
import {
  cash,
  cost,
  exact,
  isDraft,
  plain,
  quoteStates,
  sumUp,
  type Quote,
  type QuoteInput,
  type QuotePage,
  type QuotePaper,
  type SoldLine,
} from "./money";
import { CompanyField, LinesEditor, useCompany } from "./moneyparts";
import { useDeals } from "./DealPanel";
import { CopyLine } from "./Leads";
import {
  EditDialog,
  NoRight,
  Text,
  changed,
  maxAge,
  saveFile,
  useAddress,
  useMe,
} from "./parts";
import { SettingsDialog } from "./Services";
import { SoldTable } from "./SoldTable";
import { sendTo, useAct, type Act } from "./staffparts";
import "./business.css";

type QuoteList = { quotes: Quote[]; currency: string };
export const useQuotes = (query = "", on = true) =>
  useList<QuoteList>(on ? "/business/quotes" + query : null, {
    maxAge,
    isEmpty: (d) => d.quotes.length === 0,
  });

/** newQuote starts a draft and opens it. */
export async function newQuote(
  v: Partial<QuoteInput> & Pick<QuoteInput, "companyId" | "name">,
) {
  const q = await sendTo<QuotePage>("quotes", {
    contactId: "",
    dealId: "",
    renewsId: "",
    intro: "",
    lines: [],
    discount: "0",
    startsOn: "",
    months: 12,
    hours: 0,
    validUntil: "",
    revision: 0,
    ...v,
  });
  changed();
  location.hash = pageHash("quotes", { quote: q.id });
}

type Address = ReturnType<typeof useAddress>;

export default function BusinessQuotes() {
  const me = useMe(),
    at = useAddress("quotes"),
    id = at.get("quote");
  // Whoever is asked to approve a quote may open that one.
  return id && me.data ? (
    <OneQuote key={id} id={id} me={me.data} at={at} />
  ) : (
    <List me={me.data} at={at} />
  );
}

const shows: Record<string, (q: Quote) => boolean> = {
  "": () => true,
  open: (q) => isDraft(q.state) || q.state === "sent",
  sent: (q) => q.state === "sent",
  accepted: (q) => q.state === "accepted",
  closed: (q) => !isDraft(q.state) && !["sent", "accepted"].includes(q.state),
};

function List({ me, at }: { me?: Overview; at: Address }) {
  const may = me?.contracts === "manage",
    read = useQuotes("", !!me?.contracts),
    [open, setOpen] = useState<"add" | "settings" | "">(""),
    show = at.get("show") in shows ? at.get("show") : "",
    search = at.get("q").toLowerCase(),
    d = read.data,
    list = (d?.quotes ?? [])
      .filter(shows[show])
      .filter((q) =>
        [q.number, q.company, q.name].join("\n").toLowerCase().includes(search),
      );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Quotes"
        description="What you offered, and what came of it."
        action={
          may && (
            <div className="bz-actions">
              <button type="button" onClick={() => setOpen("settings")}>
                <Settings2 size={16} aria-hidden="true" />
                Numbers and Terms
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setOpen("add")}
              >
                <Plus size={16} aria-hidden="true" />
                Write Quote
              </button>
            </div>
          )
        }
      />
      {me?.contracts === "" ? (
        <NoRight what="Quotes" right="Read contracts and quotes" />
      ) : (
        <ListState
          read={read}
          loading="Loading quotes…"
          empty={
            <Empty
              title="No Quotes Yet"
              action={
                may && (
                  <button type="button" onClick={() => setOpen("add")}>
                    Write Quote
                  </button>
                )
              }
            >
              Choose services, send a private link, and the customer accepts it
              there.
            </Empty>
          }
        >
          <div className="bz-bar">
            <input
              type="search"
              aria-label="Search quotes"
              placeholder="Search number, customer or name"
              value={at.get("q")}
              onChange={(e) => at.set({ q: e.target.value })}
            />
            <select
              aria-label="Show"
              value={show}
              onChange={(e) => at.set({ show: e.target.value })}
            >
              <option value="">All Quotes</option>
              <option value="open">Still Open</option>
              <option value="sent">Wait for the Customer</option>
              <option value="accepted">Accepted</option>
              <option value="closed">Declined or Over</option>
            </select>
          </div>
          {list.length === 0 ? (
            <Empty title="No Matches">Nothing fits what you chose.</Empty>
          ) : (
            <TableWrap label="Quotes" className="bz-table">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Quote</th>
                    <th scope="col">Customer</th>
                    <th scope="col" className="num">
                      Value
                    </th>
                    <th scope="col">Valid Until</th>
                    <th scope="col">State</th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((q) => (
                    <tr key={q.id}>
                      <th scope="row">
                        <a href={pageHash("quotes", { quote: q.id })}>
                          {q.number || q.name}
                        </a>
                        <small>{q.number ? q.name : "No number yet"}</small>
                      </th>
                      <td>{q.company}</td>
                      <td className="num">
                        <Worth of={q} currency={d!.currency} />
                      </td>
                      <td>{q.validUntil ? day(q.validUntil) : "—"}</td>
                      <td>
                        <QuoteStatus of={q} />
                        {q.asking && (
                          <small>
                            <Status tone="warn">They Asked Something</Status>
                          </small>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </ListState>
      )}
      {open === "add" && <NewDialog onClose={() => setOpen("")} />}
      {open === "settings" && <SettingsDialog onClose={() => setOpen("")} />}
    </>
  );
}

function QuoteStatus({ of: q }: { of: Pick<Quote, "state"> }) {
  const [tone, words] = quoteStates[q.state];
  return <Status tone={tone}>{words}</Status>;
}

function Worth({ of: q, currency }: { of: Quote; currency: string }) {
  const parts = [
    [q.sums.month, "a month"],
    [q.sums.year, "a year"],
    [q.sums.once, "once"],
  ].filter(([v]) => cash(v) > 0n);
  if (!parts.length) return <>—</>;
  return (
    <>
      {cost(parts[0][0], currency)} {parts[0][1]}
      {parts.slice(1).map(([v, per]) => (
        <small key={per}>
          {cost(v, currency)} {per}
        </small>
      ))}
    </>
  );
}

function NewDialog({ onClose }: { onClose: () => void }) {
  return (
    <EditDialog
      title="Write Quote"
      saveLabel="Start Draft"
      start={{ companyId: "", name: "" }}
      save={newQuote}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <CompanyField
            label="For"
            required
            hint="A customer or a prospect."
            value={v.companyId}
            onChange={(companyId) => set({ companyId })}
          />
          <Text
            label="What It Is For"
            required
            placeholder="Managed hosting for 12 months"
            value={v.name}
            onChange={(name) => set({ name })}
          />
        </>
      )}
    </EditDialog>
  );
}

const inputOf = (q: Quote): QuoteInput => ({
  companyId: q.companyId,
  contactId: q.contactId,
  dealId: q.dealId,
  renewsId: q.renewsId,
  name: q.name,
  intro: q.intro,
  lines: q.lines.map((l): SoldLine => ({
    ...l,
    quantity: plain(l.quantity),
    price: plain(l.price),
    cost: plain(l.cost),
  })),
  discount: plain(q.discount),
  startsOn: q.startsOn,
  months: q.months,
  hours: q.hours,
  validUntil: q.validUntil,
  revision: q.revision,
});

type Ask = "send" | "answer" | "close" | "refuse" | "";

function OneQuote({ id, me, at }: { id: string; me: Overview; at: Address }) {
  const read = useList<QuotePage>("/business/quotes/" + id, {
      maxAge: 0,
      isEmpty: () => false,
    }),
    act = useAct(),
    q = read.data,
    may = me.contracts === "manage",
    [draft, setDraft] = useState<QuoteInput | null>(null),
    [ask, setAsk] = useState<Ask>(""),
    v = draft ?? (q && inputOf(q)),
    writing = !!q && may && isDraft(q.state);

  const dirty = useRef(false);
  dirty.current = !!draft;
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirty.current ? ["This Quote"] : []),
        ask: async (_, proceed, stay) =>
          (await confirmAction({
            title: "Leave Without Saving?",
            body: "What you changed in this quote is lost.",
            confirmLabel: "Leave",
            danger: true,
          }))
            ? proceed()
            : stay(),
      }),
    [],
  );

  /** saved saves the draft first when it was changed. */
  const saved = async () => {
    if (!draft) return;
    await sendTo("quotes/" + id, draft, "PUT");
    dirty.current = false;
    setDraft(null);
  };
  const open = (x: QuotePage) => {
    changed();
    at.go({ quote: x.id });
  };
  const copy = (correct: boolean) =>
    act.run(async () =>
      open(await sendTo<QuotePage>(`quotes/${id}/copy`, { correct })),
    );
  const over = !!q && !!v && needsApproval(q, v);

  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Business" },
          { label: "Quotes", onClick: () => at.go({}) },
          { label: q?.number || q?.name || "Quote" },
        ]}
        title={q ? (q.number ? "Quote " + q.number : q.name) : "Quote"}
        kind={q?.company}
        meta={
          q && (
            <span className="bz-meta">
              {q.number && <span>{q.name}</span>}
              <QuoteStatus of={q} />
              {q.corrects && <span>Replaces {q.corrects}</span>}
              {draft && <span>Not saved yet</span>}
            </span>
          )
        }
        actions={
          q && (
            <>
              {q.canAnswer && (
                <>
                  <button
                    type="button"
                    disabled={act.busy}
                    onClick={() => setAsk("refuse")}
                  >
                    Refuse
                  </button>
                  <button
                    type="button"
                    className="primary"
                    disabled={act.busy}
                    onClick={() =>
                      void act.run(
                        () =>
                          sendTo(`quotes/${id}/answer`, {
                            approve: true,
                            note: "",
                          }),
                        "The discount is approved.",
                      )
                    }
                  >
                    <Tick size={16} aria-hidden="true" />
                    Approve Discount
                  </button>
                </>
              )}
              {writing && (
                <>
                  <button
                    type="button"
                    disabled={!draft || act.busy}
                    onClick={() => void act.run(saved, "The draft is saved.")}
                  >
                    Save Draft
                  </button>
                  {over && !(q.state === "approved" && !draft) ? (
                    <button
                      type="button"
                      className="primary"
                      disabled={act.busy || (q.state === "asked" && !draft)}
                      onClick={() =>
                        void act.run(async () => {
                          await saved();
                          await sendTo(`quotes/${id}/ask`);
                        }, "The discount was sent for approval.")
                      }
                    >
                      Ask for Approval
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="primary"
                      disabled={act.busy || !v?.lines.length}
                      onClick={() =>
                        void act.run(async () => {
                          await saved();
                          setAsk("send");
                        })
                      }
                    >
                      <Send size={16} aria-hidden="true" />
                      Send Quote
                    </button>
                  )}
                </>
              )}
              {may && (q.state === "sent" || q.state === "expired") && (
                <button type="button" onClick={() => setAsk("close")}>
                  Record an Answer
                </button>
              )}
              {may && q.state === "sent" && (
                <button type="button" onClick={() => setAsk("send")}>
                  <Send size={16} aria-hidden="true" />
                  Send Again
                </button>
              )}
              {!!me.contracts && (
                <RowMenu
                  label={"More actions for " + (q.number || q.name)}
                  actions={[
                    {
                      label: "Download PDF",
                      icon: Download,
                      onSelect: () =>
                        act.run(async () => {
                          await saved();
                          await saveFile(`/business/quotes/${id}/pdf`);
                        }),
                    },
                    ...(may
                      ? [
                          {
                            label: "Copy to a New Draft",
                            icon: Copy,
                            onSelect: () => copy(false),
                          },
                        ]
                      : []),
                    ...(may &&
                    ["sent", "expired", "declined", "withdrawn"].includes(
                      q.state,
                    )
                      ? [
                          {
                            label: "Correct",
                            onSelect: () => copy(true),
                          },
                        ]
                      : []),
                    ...(writing
                      ? [
                          {
                            label: "Delete Draft",
                            icon: Trash2,
                            danger: true,
                            onSelect: async () => {
                              if (
                                await confirmAction({
                                  title: "Delete This Draft?",
                                  body: "It was never sent, so no number is lost.",
                                  confirmLabel: "Delete Draft",
                                  danger: true,
                                })
                              )
                                void act.run(async () => {
                                  await sendTo(
                                    "quotes/" + id,
                                    undefined,
                                    "DELETE",
                                  );
                                  dirty.current = false;
                                  setDraft(null);
                                  at.go({});
                                });
                            },
                          },
                        ]
                      : []),
                  ]}
                />
              )}
            </>
          )
        }
      />
      {act.says}
      <ListState read={read} loading="Loading the quote…" empty={null}>
        {q && v && (
          <>
            {q.approvalNote && isDraft(q.state) && (
              <p className="notice warn" role="status">
                {q.approver || "The approver"} said: {q.approvalNote}
              </p>
            )}
            {q.state === "asked" && !q.canAnswer && (
              <p className="notice" role="status">
                It waits for {q.approver || "approval"}. A change asks again.
              </p>
            )}
            {writing ? (
              <Editor
                q={q}
                v={v}
                me={me}
                set={(change) => setDraft({ ...v, ...change })}
              />
            ) : (
              <Sent
                q={q}
                may={may}
                act={act}
                onReply={() => setAsk("answer")}
              />
            )}
          </>
        )}
      </ListState>
      {q && ask === "send" && <SendDialog q={q} onClose={() => setAsk("")} />}
      {q && ask === "refuse" && (
        <EditDialog
          title="Refuse the Discount"
          saveLabel="Refuse"
          start={{ approve: false, note: "" }}
          save={(x) => sendTo(`quotes/${id}/answer`, x)}
          onClose={() => setAsk("")}
        >
          {(x, set) => (
            <Text
              label="Why"
              required
              rows={3}
              max={1000}
              value={x.note}
              onChange={(note) => set({ note })}
            />
          )}
        </EditDialog>
      )}
      {q && ask === "answer" && (
        <EditDialog
          title="Answer Their Question"
          saveLabel="Send Answer"
          start={{ body: "" }}
          save={(x) => sendTo(`quotes/${id}/reply`, x)}
          onClose={() => setAsk("")}
        >
          {(x, set) => (
            <Text
              label="Answer"
              required
              rows={4}
              max={4000}
              hint="It shows on their page."
              value={x.body}
              onChange={(body) => set({ body })}
            />
          )}
        </EditDialog>
      )}
      {q && ask === "close" && <CloseDialog q={q} onClose={() => setAsk("")} />}
    </>
  );
}

/** needsApproval says whether what is written now is above the limit. The
 * server says so for what is saved. */
const needsApproval = (q: QuotePage, v: QuoteInput) =>
  cash(v.discount) === cash(q.discount)
    ? q.over
    : cash(v.discount) > cash(q.mostDiscount);

function Editor({
  q,
  v,
  me,
  set,
}: {
  q: QuotePage;
  v: QuoteInput;
  me: Overview;
  set: (change: Partial<QuoteInput>) => void;
}) {
  const company = useCompany(me.customers ? q.companyId : ""),
    deals = useDeals(q.companyId, !!me.customers),
    currency = q.paper.currency,
    s = sumUp(v.lines, v.discount),
    people = company.data?.people ?? [],
    open = deals.data?.deals ?? [],
    paper: QuotePaper = {
      ...q.paper,
      name: v.name,
      intro: v.intro,
      startsOn: v.startsOn,
      months: v.months,
      hours: v.hours,
      validUntil: v.validUntil || q.paper.validUntil,
      contact: people.find((p) => p.id === v.contactId)?.name ?? "",
      discount: v.discount,
      month: exact(s.month),
      year: exact(s.year),
      once: exact(s.once),
      lines: v.lines.map((l) => ({ ...l, total: "" })),
    },
    over = needsApproval(q, v);
  return (
    <div className="bz-two even">
      <div className="bz-stack">
        <Panel title="Services">
          <LinesEditor
            lines={v.lines}
            currency={currency}
            onChange={(lines) => set({ lines })}
          />
        </Panel>
        <Panel title="Price">
          <Text
            label="Discount, %"
            max={6}
            hint={`Over ${plain(q.mostDiscount)}% needs approval.`}
            value={v.discount}
            onChange={(discount) => set({ discount })}
          />
          <Facts
            items={[
              ["Each Month", s.month ? money(s.month, currency) : undefined],
              ["Each Year", s.year ? money(s.year, currency) : undefined],
              ["Once", s.once ? money(s.once, currency) : undefined],
              [
                "Cost to You",
                [
                  s.monthCost && money(s.monthCost, currency) + " a month",
                  s.yearCost && money(s.yearCost, currency) + " a year",
                  s.onceCost && money(s.onceCost, currency) + " once",
                ]
                  .filter(Boolean)
                  .join(", ") || "Nothing yet",
              ],
              [
                "Margin",
                s.margin === null ? "Nothing yet" : Math.round(s.margin) + "%",
              ],
            ]}
          />
          {over ? (
            q.state === "approved" && cash(v.discount) === cash(q.discount) ? (
              <Status tone="good">{"Approved by " + q.approvedBy}</Status>
            ) : (
              <Status tone="warn">Needs Approval</Status>
            )
          ) : s.margin !== null && s.margin < q.leastMargin ? (
            <Status tone="warn">{`Margin Is Under ${q.leastMargin}%`}</Status>
          ) : (
            s.margin !== null && <Status tone="good">Within Your Rules</Status>
          )}
          <p className="muted small">The customer never sees cost or margin.</p>
        </Panel>
        <Panel title="Details">
          <Text
            label="What It Is For"
            required
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <Text
            label="Introduction"
            rows={3}
            max={4000}
            value={v.intro}
            onChange={(intro) => set({ intro })}
          />
          <div className="form-grid">
            {people.length > 0 && (
              <Field label="Contact">
                <Choice
                  value={v.contactId}
                  options={[
                    { value: "", label: "Nobody" },
                    ...people.map((p) => ({
                      value: p.id,
                      label: p.name,
                      detail: p.title || p.email,
                    })),
                  ]}
                  onChange={(contactId) => set({ contactId })}
                />
              </Field>
            )}
            {open.length > 0 && (
              <Field label="Deal" hint="Agreed once they accept.">
                <Choice
                  value={v.dealId}
                  options={[
                    { value: "", label: "None" },
                    ...open.map((x) => ({ value: x.id, label: x.name })),
                  ]}
                  onChange={(dealId) => set({ dealId })}
                />
              </Field>
            )}
            <Text
              label="Contract Starts"
              type="date"
              required
              value={v.startsOn}
              onChange={(startsOn) => set({ startsOn })}
            />
            <Field label="Runs for, Months" hint="0 is until someone ends it.">
              <input
                type="number"
                min={0}
                max={120}
                value={v.months}
                onChange={(e) => set({ months: Number(e.target.value) })}
              />
            </Field>
            <Field label="Hours Included a Month">
              <input
                type="number"
                min={0}
                max={10000}
                value={v.hours}
                onChange={(e) => set({ hours: Number(e.target.value) })}
              />
            </Field>
            <Text
              label="Can Be Accepted Until"
              type="date"
              hint="Empty is the usual time."
              value={v.validUntil}
              onChange={(validUntil) => set({ validUntil })}
            />
          </div>
        </Panel>
      </div>
      <div className="bz-stack bz-stay">
        <Paper of={paper} />
      </div>
    </div>
  );
}

/** Paper is the quote as the customer sees it. */
function Paper({ of: p }: { of: QuotePaper }) {
  return (
    <Panel title="What the Customer Sees">
      <article className="bz-paper">
        <header>
          <div>
            <h3>{p.number ? "Quote " + p.number : "Quote"}</h3>
            <p>
              For <b>{p.legalName || p.company}</b>
              {p.contact && ", " + p.contact}
            </p>
          </div>
          <div>
            <b>{p.sender || "Your Company"}</b>
            <p>Valid until {day(p.validUntil)}</p>
          </div>
        </header>
        <p>{p.name}</p>
        {p.intro && <p className="bz-notes">{p.intro}</p>}
        {p.startsOn && (
          <p>
            Contract from {day(p.startsOn)}
            {p.months
              ? `, for ${p.months} ${p.months === 1 ? "month" : "months"}`
              : ", until someone ends it"}
            .{!!p.hours && ` ${p.hours} hours a month are included.`}
          </p>
        )}
        <SoldTable
          label="What the quote offers"
          lines={p.lines}
          discount={p.discount}
          sums={p}
          currency={p.currency}
        />
        {p.terms && (
          <p>
            Terms: <b>{p.terms}</b>
          </p>
        )}
      </article>
    </Panel>
  );
}

function Sent({
  q,
  may,
  act,
  onReply,
}: {
  q: QuotePage;
  may: boolean;
  act: Act;
  onReply: () => void;
}) {
  const when = (at: string | null) =>
    at ? formatDateTime(at, { dateStyle: "medium", timeStyle: "short" }) : "";
  return (
    <div className="bz-two">
      <div className="bz-stack">
        <Paper of={q.paper} />
        {(q.talk.length > 0 || q.state === "sent") && (
          <Panel
            title="Questions"
            action={
              may &&
              q.state === "sent" &&
              q.talk.length > 0 && (
                <button type="button" disabled={act.busy} onClick={onReply}>
                  Answer
                </button>
              )
            }
          >
            {q.talk.length === 0 ? (
              <p className="muted">They have not asked anything.</p>
            ) : (
              <ul className="bz-rows">
                {q.talk.map((t, i) => (
                  <li key={i}>
                    <div>
                      <small>
                        {t.name}
                        {t.ours && ", for you"}, {when(t.at)}
                      </small>
                      <p className="bz-notes">{t.body}</p>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        )}
      </div>
      <div className="bz-stack">
        <Panel title="What Became of It">
          <Facts
            items={[
              [
                "Sent",
                q.sentAt ? `${when(q.sentAt)}, by ${q.sentBy}` : undefined,
              ],
              ["Sent To", q.sentAt ? q.sentTo || "By link only" : undefined],
              ["Opened", q.sentAt ? when(q.openedAt) || "Not yet" : undefined],
              ["Discount Approved By", q.approvedBy || undefined],
              [
                quoteStates[q.state][1],
                q.closedAt ? when(q.closedAt) : undefined,
              ],
              ["Answered By", q.answeredBy || undefined],
              ["From Address", q.answeredFrom || undefined],
              ["Their Order Number", q.orderNumber || undefined],
              ["Note", q.answerNote || undefined],
              [
                "Fingerprint",
                q.digest ? <code>{q.digest.slice(0, 16)}</code> : undefined,
              ],
            ]}
          />
          {q.contractId && (
            <p>
              <a href={pageHash("contracts", { contract: q.contractId })}>
                Open the Contract
              </a>
            </p>
          )}
        </Panel>
        {q.costs && (
          <Panel title="Only You See This">
            <Facts
              items={[
                [
                  "Discount",
                  cash(q.discount) ? plain(q.discount) + "%" : "None",
                ],
                [
                  "Cost to You",
                  [
                    cash(q.sums.monthCost) &&
                      cost(q.sums.monthCost, q.paper.currency) + " a month",
                    cash(q.sums.yearCost) &&
                      cost(q.sums.yearCost, q.paper.currency) + " a year",
                    cash(q.sums.onceCost) &&
                      cost(q.sums.onceCost, q.paper.currency) + " once",
                  ]
                    .filter(Boolean)
                    .join(", ") || "Nothing",
                ],
                [
                  "Margin",
                  q.sums.margin
                    ? Math.round(Number(q.sums.margin)) + "%"
                    : "Unknown",
                ],
              ]}
            />
          </Panel>
        )}
      </div>
    </div>
  );
}

function SendDialog({ q, onClose }: { q: QuotePage; onClose: () => void }) {
  const [sent, setSent] = useState<{ url: string; mailed: boolean } | null>(
      null,
    ),
    [v, setV] = useState({
      email: q.canMail ? q.sentTo || q.email : "",
      message: "",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  if (sent)
    return (
      <Modal
        title="The Quote Is Out"
        onClose={onClose}
        medium
        closeOnBackdrop={false}
      >
        <p>
          {sent.mailed
            ? `The email went to ${v.email}.`
            : v.email
              ? "The email could not be sent. Send the address yourself."
              : "Send this address to the customer yourself."}{" "}
          It opens without an account and is shown only once.
        </p>
        <CopyLine label="Private Address" value={sent.url} />
        <div className="form-actions">
          <button type="button" className="primary" onClick={onClose}>
            Done
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal
      title={q.state === "sent" ? "Send Again" : "Send Quote"}
      onClose={onClose}
      medium
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            setSent(await sendTo(`quotes/${q.id}/send`, v));
            changed();
          } catch (x) {
            setError(message(x));
          }
          setBusy(false);
        }}
      >
        <p>
          {q.state === "sent"
            ? "This makes a new private address. The one before stops working."
            : "They get a private page to read it, ask a question, accept or decline. After this the quote does not change any more."}
        </p>
        {q.canMail ? (
          <>
            <Text
              label="Email Address"
              type="email"
              max={254}
              hint="Empty only makes the address."
              value={v.email}
              onChange={(email) => setV({ ...v, email })}
            />
            {v.email && (
              <Text
                label="Message"
                rows={3}
                max={4000}
                placeholder="Here is our quote."
                value={v.message}
                onChange={(text) => setV({ ...v, message: text })}
              />
            )}
          </>
        ) : (
          <p className="muted">
            WeManageIt cannot send email yet, so you get an address to send
            yourself.
          </p>
        )}
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="submit" className="primary" disabled={busy}>
            {v.email ? "Send Quote" : "Make the Address"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function CloseDialog({ q, onClose }: { q: QuotePage; onClose: () => void }) {
  return (
    <EditDialog
      title={"Answer to " + q.number}
      saveLabel="Record Answer"
      start={{
        state: "accepted",
        name: q.contact,
        orderNumber: "",
        note: "",
      }}
      save={(v) => sendTo(`quotes/${q.id}/close`, v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Field label="What Happened">
            <select
              value={v.state}
              onChange={(e) => set({ state: e.target.value })}
            >
              <option value="accepted">They Accepted</option>
              <option value="declined">They Declined</option>
              <option value="withdrawn">You Withdraw It</option>
            </select>
          </Field>
          {v.state !== "withdrawn" && (
            <Text
              label="Who Answered"
              required={v.state === "accepted"}
              value={v.name}
              onChange={(name) => set({ name })}
            />
          )}
          {v.state === "accepted" && (
            <Text
              label="Their Order Number"
              max={60}
              value={v.orderNumber}
              onChange={(orderNumber) => set({ orderNumber })}
            />
          )}
          <Text
            label={v.state === "accepted" ? "How They Accepted" : "Why"}
            required={v.state === "accepted"}
            rows={2}
            max={1000}
            placeholder={
              v.state === "accepted" ? "Signed on paper, by phone" : undefined
            }
            value={v.note}
            onChange={(note) => set({ note })}
          />
          {v.state === "accepted" && (
            <p className="muted small">This makes the contract.</p>
          )}
        </>
      )}
    </EditDialog>
  );
}
