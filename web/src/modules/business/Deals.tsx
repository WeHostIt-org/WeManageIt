// Business's Deals (#Business%20deals): what you are selling, by stage, the
// leads that may become one, and what to expect of them.
import { useState } from "react";
import { Plus, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Tabs } from "../../components/workspace";
import { DealDialog, dealWorth, inputOf, useDeals } from "./DealPanel";
import Forecast from "./Forecast";
import Leads, { useLeads } from "./Leads";
import {
  money,
  pageHash,
  stages,
  worth,
  type CompanyList,
  type Deal,
  type Settings,
  type Stage,
} from "./model";
import {
  EditDialog,
  NoRight,
  Text,
  changed,
  maxAge,
  useAddress,
  useMe,
} from "./parts";
import "./business.css";

export default function BusinessDeals() {
  const me = useMe(),
    at = useAddress("deals"),
    view = at.get("view") || "board",
    waiting = useLeads(),
    may = me.data?.customers === "manage",
    read = useDeals(),
    companies = useList<CompanyList>(
      may ? "/business/companies?limit=500" : null,
      { maxAge },
    );
  const [editing, setEditing] = useState<Deal | "new" | null>(null),
    [currency, setCurrency] = useState(false),
    [error, setError] = useState(""),
    [moving, setMoving] = useState("");
  const move = async (d: Deal, stage: Stage) => {
    setError("");
    setMoving(d.id);
    try {
      await api("/business/deals/" + d.id, "PUT", { ...inputOf(d), stage });
    } catch (e) {
      setError(message(e));
    } finally {
      setMoving("");
      changed();
    }
  };
  if (me.data?.customers === "")
    return (
      <>
        <Title />
        <NoRight what="Deals" right="Read customers" />
      </>
    );
  const sum = (deals: Deal[]) => {
    const w = worth(deals),
      c = read.data?.currency ?? "USD";
    return (
      [
        w.monthly > 0n && money(w.monthly, c) + " a month",
        w.once > 0n && money(w.once, c) + " once",
      ]
        .filter(Boolean)
        .join(", ") || "—"
    );
  };
  return (
    <>
      <Title
        action={
          may && (
            <div className="bz-actions">
              <button type="button" onClick={() => setCurrency(true)}>
                <Settings2 size={16} aria-hidden="true" />
                Currency
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setEditing("new")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Deal
              </button>
            </div>
          )
        }
      />
      <ErrorBox error={error} />
      <Tabs
        label="Deals"
        active={view}
        onChange={(v) => at.set({ view: v === "board" ? "" : v, state: "" })}
        tabs={[
          { id: "board", label: "Board" },
          {
            id: "leads",
            label: "Leads",
            badge: waiting.data?.waiting || undefined,
          },
          { id: "forecast", label: "Forecast" },
        ]}
      >
        {view === "leads" ? (
          <Leads me={me.data} />
        ) : (
          <ListState
            read={read}
            loading="Loading deals…"
            empty={
              <Empty title="No Deals Yet">
                Add one for each thing you are selling, with its next step.
              </Empty>
            }
          >
            {view === "forecast" && read.data ? (
              <Forecast data={read.data} may={may} />
            ) : (
              <>
                <div
                  className="bz-board"
                  tabIndex={0}
                  role="region"
                  aria-label="Deals by stage"
                >
                  {stages.map(([stage, label]) => {
                    const list =
                      read.data?.deals.filter((d) => d.stage === stage) ?? [];
                    if (stage === "lost" && !list.length) return null;
                    return (
                      <section key={stage} aria-label={label}>
                        <header>
                          <h2>{label}</h2>
                          <span>{sum(list)}</span>
                        </header>
                        {list.map((d) => (
                          <article key={d.id}>
                            <h3>
                              {may ? (
                                <button
                                  type="button"
                                  className="text-button"
                                  onClick={() => setEditing(d)}
                                >
                                  {d.name}
                                </button>
                              ) : (
                                d.name
                              )}
                            </h3>
                            <a
                              href={pageHash("companies", {
                                company: d.companyId,
                              })}
                            >
                              {d.company}
                            </a>
                            <span>{dealWorth(d, read.data!.currency)}</span>
                            {d.nextStep && <small>{d.nextStep}</small>}
                            {may && (
                              <select
                                aria-label={"Stage of " + d.name}
                                value={d.stage}
                                disabled={moving === d.id}
                                onChange={(e) =>
                                  void move(d, e.target.value as Stage)
                                }
                              >
                                {stages.map(([s, name]) => (
                                  <option key={s} value={s}>
                                    {name}
                                  </option>
                                ))}
                              </select>
                            )}
                          </article>
                        ))}
                        {!list.length && (
                          <p className="muted small">Nothing here</p>
                        )}
                      </section>
                    );
                  })}
                </div>
                <p className="muted small">
                  Agreed and lost deals leave the board after 90 days.
                </p>
              </>
            )}
          </ListState>
        )}
      </Tabs>
      {editing && (
        <DealDialog
          deal={editing === "new" ? null : editing}
          companies={companies.data?.companies ?? []}
          currency={read.data?.currency ?? ""}
          me={me.data}
          onClose={() => setEditing(null)}
        />
      )}
      {currency && <CurrencyDialog onClose={() => setCurrency(false)} />}
    </>
  );
}

const Title = ({ action }: { action?: React.ReactNode }) => (
  <SectionTitle
    helpDoc="business"
    eyebrow="BUSINESS"
    title="Deals"
    description="What you are selling, and the next step for each."
    action={action}
  />
);

function CurrencyDialog({ onClose }: { onClose: () => void }) {
  const read = useList<Settings>("/business/settings", {
    maxAge: 0,
    isEmpty: () => false,
  });
  if (!read.data) return null;
  return (
    <EditDialog
      title="Currency of Deals"
      start={read.data}
      save={(v) =>
        api("/business/settings", "PUT", {
          ...v,
          currency: v.currency.trim().toUpperCase(),
        })
      }
      onClose={onClose}
    >
      {(v, set) => (
        <Text
          label="Currency"
          required
          max={3}
          value={v.currency}
          onChange={(currency) => set({ currency })}
          hint="Three letters, such as CAD. Amounts keep their number: nothing is converted."
        />
      )}
    </EditDialog>
  );
}
