// Business's Budgets (#Business%20budgets): what was planned, what was spent
// and where the period will end (docs/BUSINESS.md, Budgets).
import { useState } from "react";
import { Plus } from "lucide-react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { MetricStrip, Status } from "../../components/workspace";
import {
  amount,
  budgetFor,
  budgetKinds,
  budgetPers,
  exactly,
  periodText,
  signed,
  type Budget,
  type BudgetInput,
  type BudgetKind,
  type BudgetList,
  type BudgetPer,
} from "./bookkeeping";
import { Lacking, RefField } from "./Margin";
import { plain } from "./money";
import { EditDialog, NoRight, Text, maxAge, useAddress, useMe } from "./parts";
import { Check, sendTo } from "./staffparts";
import "./business.css";

export default function BusinessBudgets() {
  const me = useMe(),
    at = useAddress("budgets"),
    reads = !!me.data?.money,
    may = me.data?.money === "manage",
    read = useList<BudgetList>(reads ? "/business/budgets" : null, {
      maxAge,
      isEmpty: (d) => d.budgets.length === 0,
    }),
    [adding, setAdding] = useState(false),
    d = read.data,
    open = d?.budgets.find((b) => b.id === at.get("budget")),
    show = (s: string) => amount(s, d?.currency ?? "USD"),
    many = (state: Budget["state"]) =>
      d?.budgets.filter((b) => b.state === state).length ?? 0;
  if (me.data && !reads)
    return (
      <>
        <SectionTitle
          helpDoc="business"
          eyebrow="BUSINESS"
          title="Budgets"
          description=""
        />
        <NoRight what="Budgets" right="Read invoices, margin and budgets" />
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Budgets"
        description="What you planned, what was spent, and where the period will end."
        action={
          may && (
            <button
              type="button"
              className="primary"
              disabled={!d}
              onClick={() => setAdding(true)}
            >
              <Plus size={16} aria-hidden="true" />
              Add Budget
            </button>
          )
        }
      />
      <ListState
        read={read}
        loading="Adding up budgets…"
        empty={
          <Empty title="No Budgets Yet">
            Plan an amount for purchases, expenses, servers, a project or a cost
            centre. Whoever answers for it hears when it runs out.
          </Empty>
        }
      >
        {d && (
          <>
            <MetricStrip
              label="Budgets"
              items={[
                { label: "Budgets", value: String(d.budgets.length) },
                {
                  label: "Over",
                  value: String(many("over")),
                  ...(many("over")
                    ? { level: "critical" as const, note: "Over budget" }
                    : {}),
                },
                {
                  label: "Will Go Over",
                  value: String(many("ahead")),
                  ...(many("ahead")
                    ? { level: "warning" as const, note: "Look at these" }
                    : {}),
                },
              ]}
            />
            <TableWrap label="Budgets" className="bz-table bz-metrics">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Budget</th>
                    <th scope="col">Period</th>
                    <th scope="col" className="num">
                      Budget
                    </th>
                    <th scope="col" className="num">
                      Spent
                    </th>
                    <th scope="col">Used</th>
                    <th scope="col" className="num">
                      Expected
                    </th>
                    <th scope="col">State</th>
                  </tr>
                </thead>
                <tbody>
                  {d.budgets.map((b) => (
                    <tr key={b.id}>
                      <th scope="row">
                        {may ? (
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => at.set({ budget: b.id })}
                          >
                            {b.name}
                          </button>
                        ) : (
                          b.name
                        )}
                        <small>
                          {budgetFor(b)}
                          {b.person && ". " + b.person}
                        </small>
                      </th>
                      <td>{periodText(b)}</td>
                      <td className="num">{show(b.amount)}</td>
                      <td className="num">{show(b.spent)}</td>
                      <td>
                        <div
                          className="bz-meter"
                          role="img"
                          aria-label={`${b.percent}% used`}
                        >
                          <i style={{ inlineSize: "100%" }} />
                          <b
                            className={b.state === "over" ? "over" : undefined}
                            style={{
                              inlineSize: Math.min(100, b.percent) + "%",
                            }}
                          />
                        </div>
                        <small>{b.percent}%</small>
                      </td>
                      <td className="num">{b.expected && show(b.expected)}</td>
                      <td>
                        {b.state === "over" ? (
                          <Status tone="bad">
                            {show(exactly(signed(b.spent) - signed(b.amount))) +
                              " Over"}
                          </Status>
                        ) : b.state === "ahead" ? (
                          <Status tone="warn">Will Go Over</Status>
                        ) : b.state === "warn" ? (
                          <Status tone="warn">Nearly Used</Status>
                        ) : (
                          <Status tone="good">Within Budget</Status>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
            <p className="muted small">
              Purchases count when they are ordered, expenses on the day the
              money was spent, and hours when they are logged. Server costs come
              from Costs.
            </p>
            <Lacking
              costs={d.costs || !d.budgets.some((b) => b.kind === "servers")}
              missing={d.missing}
            />
          </>
        )}
      </ListState>
      {d && may && (adding || open) && (
        <BudgetDialog
          key={open?.id}
          budget={open}
          list={d}
          onClose={() => {
            setAdding(false);
            at.set({ budget: "" });
          }}
        />
      )}
    </>
  );
}

function BudgetDialog({
  budget: b,
  list,
  onClose,
}: {
  budget?: Budget;
  list: BudgetList;
  onClose: () => void;
}) {
  return (
    <EditDialog<BudgetInput>
      title={b ? "Budget" : "Add Budget"}
      saveLabel="Save Budget"
      start={{
        name: b?.name ?? "",
        kind: b?.kind ?? "purchases",
        of: b?.of ?? "",
        category: b?.category ?? "",
        per: b?.per ?? "year",
        amount: b ? plain(b.amount) : "",
        warn: b?.warn ?? 80,
        ahead: b?.ahead ?? true,
        personId: b?.personId ?? "",
        revision: b?.revision ?? 0,
      }}
      save={(v) =>
        b ? sendTo("budgets/" + b.id, v, "PUT") : sendTo("budgets", v)
      }
      remove={
        b && {
          label: "Remove Budget",
          body: "What was spent stays where it is.",
          run: () => sendTo("budgets/" + b.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="Name"
            required
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <div className="form-grid">
            <Field label="What Counts">
              <select
                value={v.kind}
                onChange={(e) =>
                  set({
                    kind: e.target.value as BudgetKind,
                    of: "",
                    category: "",
                  })
                }
              >
                {budgetKinds
                  .filter(
                    ([k]) => k !== "servers" || list.costs || v.kind === k,
                  )
                  .map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
              </select>
            </Field>
            {(v.kind === "purchases" || v.kind === "expenses") && (
              <Field label="Team">
                <select
                  value={v.of}
                  onChange={(e) => set({ of: e.target.value })}
                >
                  <option value="">All Teams</option>
                  {v.of && !list.teams.includes(v.of) && (
                    <option>{v.of}</option>
                  )}
                  {list.teams.map((t) => (
                    <option key={t}>{t}</option>
                  ))}
                </select>
              </Field>
            )}
            {(v.kind === "project" || v.kind === "centre") && (
              <RefField
                label={v.kind === "project" ? "Project" : "Cost Centre"}
                none="Choose one"
                required
                list={v.kind === "project" ? list.projects : list.centres}
                keep={
                  b && b.kind === v.kind
                    ? { id: b.of, name: b.ofName }
                    : undefined
                }
                value={v.of}
                onChange={(of) => set({ of })}
              />
            )}
            {v.kind === "expenses" && (
              <Field label="Category">
                <select
                  value={v.category}
                  onChange={(e) => set({ category: e.target.value })}
                >
                  <option value="">All Categories</option>
                  {v.category && !list.categories.includes(v.category) && (
                    <option>{v.category}</option>
                  )}
                  {list.categories.map((c) => (
                    <option key={c}>{c}</option>
                  ))}
                </select>
              </Field>
            )}
            <Text
              label={"Amount in " + list.currency}
              required
              max={12}
              value={v.amount}
              onChange={(amount) => set({ amount })}
            />
            <Field label="Each">
              <select
                value={v.per}
                onChange={(e) => set({ per: e.target.value as BudgetPer })}
              >
                {budgetPers.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Warn At, %" required>
              <input
                type="number"
                required
                min={1}
                max={100}
                value={v.warn || ""}
                onChange={(e) => set({ warn: Number(e.target.value) })}
              />
            </Field>
            <RefField
              label="Answers for It"
              none="Nobody"
              list={list.people}
              keep={{ id: b?.personId ?? "", name: b?.person ?? "" }}
              value={v.personId}
              onChange={(personId) => set({ personId })}
            />
          </div>
          {v.per !== "once" && (
            <Check
              label="Also warn when it is expected to go over"
              detail="Once a fifth of the period has passed."
              checked={v.ahead}
              onChange={(ahead) => set({ ahead })}
            />
          )}
          <p className="muted small">
            A purchase or an expense that goes over its budget says so to
            whoever approves it.
          </p>
        </>
      )}
    </EditDialog>
  );
}
