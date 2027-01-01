// The Forecast tab of Deals: what open deals may bring, by month.
import { useState } from "react";
import { SlidersHorizontal } from "lucide-react";
import { api } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Empty, Field, TableWrap } from "../../components/ui";
import { ListState } from "../../components/ListState";
import {
  money,
  stages,
  type Chances,
  type DealList,
  type Settings,
} from "./model";
import { EditDialog } from "./parts";
import { chanceOf, forecast, localDay, monthName } from "./sales";

export default function Forecast({
  data,
  may,
}: {
  data: DealList;
  may: boolean;
}) {
  const [asking, setAsking] = useState(false),
    rows = forecast(data.deals, data.chances, localDay(new Date())),
    most = rows.reduce((n, r) => (r.monthly > n ? r.monthly : n), 0n),
    total = (key: "monthly" | "expected" | "once" | "expectedOnce") =>
      rows.reduce((n, r) => n + r[key], 0n),
    show = (n: bigint) => money(n, data.currency),
    share = (n: bigint) => (most ? Number((n * 1000n) / most) / 10 : 0),
    more = (n: bigint) => (n > 0n ? <small>and {show(n)} once</small> : null);
  if (!rows.length)
    return (
      <Empty title="No Deals to Count">
        Add deals on the board, with their value and the day they may be agreed.
      </Empty>
    );
  return (
    <>
      <div className="bz-bar">
        <dl className="bz-sums">
          <div>
            <dt>Expected</dt>
            <dd>
              {show(total("expected"))} a month
              {more(total("expectedOnce"))}
            </dd>
          </div>
          <div>
            <dt>If Every Deal Closes</dt>
            <dd>
              {show(total("monthly"))} a month
              {more(total("once"))}
            </dd>
          </div>
        </dl>
        {may && (
          <div className="bz-actions bz-end">
            <button type="button" onClick={() => setAsking(true)}>
              <SlidersHorizontal size={16} aria-hidden="true" />
              Chance per Stage
            </button>
          </div>
        )}
      </div>
      <TableWrap label="Forecast" className="bz-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Month</th>
              <th scope="col">Deals</th>
              <th scope="col">Expected of All</th>
              <th scope="col" className="num">
                Expected
              </th>
              <th scope="col" className="num">
                If All Close
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.month}>
                <th scope="row">{monthName(r.month)}</th>
                <td>
                  {r.deals.map((d) => (
                    <span key={d.id} className="bz-part">
                      {d.name}
                      <small>
                        {d.company}, {stages.find(([s]) => s === d.stage)?.[1]},{" "}
                        {chanceOf(d, data.chances)}%
                      </small>
                    </span>
                  ))}
                </td>
                <td>
                  <div
                    className="bz-meter"
                    role="img"
                    aria-label={`${show(r.expected)} of ${show(r.monthly)} a month`}
                  >
                    <i style={{ inlineSize: share(r.monthly) + "%" }} />
                    <b style={{ inlineSize: share(r.expected) + "%" }} />
                  </div>
                </td>
                <td className="num">
                  {show(r.expected)}
                  {more(r.expectedOnce)}
                </td>
                <td className="num">
                  {show(r.monthly)}
                  {more(r.once)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted small">
        Expected is each deal&rsquo;s value times the chance of its stage. A
        yearly value counts for a twelfth each month.
      </p>
      {asking && (
        <ChanceDialog
          suggested={data.suggested}
          onClose={() => setAsking(false)}
        />
      )}
    </>
  );
}

function ChanceDialog({
  suggested,
  onClose,
}: {
  suggested: Chances | null;
  onClose: () => void;
}) {
  const read = useList<Settings>("/business/settings", {
    maxAge: 0,
    isEmpty: () => false,
  });
  if (!read.data)
    return (
      <ListState read={read} loading="Loading…" empty={null}>
        {null}
      </ListState>
    );
  return (
    <EditDialog
      title="Chance per Stage"
      start={read.data}
      save={(v) => api("/business/settings", "PUT", v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            How often a deal in each stage is agreed in the end, in percent.
          </p>
          <div className="form-grid">
            {stages.map(([s, label]) =>
              s === "lost" ? null : (
                <Field key={s} label={label}>
                  <input
                    type="number"
                    min={0}
                    max={100}
                    required
                    value={v.chances[s]}
                    onChange={(e) =>
                      set({
                        chances: { ...v.chances, [s]: Number(e.target.value) },
                      })
                    }
                  />
                </Field>
              ),
            )}
          </div>
          {suggested ? (
            <button type="button" onClick={() => set({ chances: suggested })}>
              Use Your Own Results: {suggested.new}%, {suggested.talking}%,{" "}
              {suggested.quote}%, {suggested.agreed}%
            </button>
          ) : (
            <p className="muted small">
              After 20 closed deals, WeManageIt suggests these numbers from your
              own results.
            </p>
          )}
        </>
      )}
    </EditDialog>
  );
}
