// Advertising's Reports (#Advertising%20reports): ads, ad sets and
// campaigns with the columns people choose (docs/ADVERTISING.md).
import { useState } from "react";
import { ArrowDown, ArrowUp, Bookmark, Columns3, Download } from "lucide-react";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Modal, SectionTitle, TableWrap } from "../../components/ui";
import { Panel, Status, Tabs, Ago } from "../../components/workspace";
import { NetworkName } from "./SpendChart";
import {
  campaignStates,
  cell,
  count,
  many,
  pageHash,
  type CampaignState,
} from "./model";
import {
  EditDialog,
  Pick,
  Text,
  Thumb,
  Tick,
  blank,
  maxAge,
  networkChoices,
  removeKept,
  saveKept,
  useAddress,
  useMe,
  useSearch,
} from "./parts";
import type { Column, Report, View, ViewList } from "./types";
import "./advertising.css";

const by = [
  ["ad", "Ads"],
  ["set", "Ad Sets"],
  ["campaign", "Campaigns"],
  ["day", "Ads by Day"],
] as const;
const events = [
  ["results", "Results"],
  ["leads", "Leads"],
  ["purchases", "Purchases"],
] as const;
const days = [
  ["7", "Last 7 Days"],
  ["14", "Last 14 Days"],
  ["28", "Last 28 Days"],
  ["30", "Last 30 Days"],
  ["90", "Last 90 Days"],
  ["own", "Own Days"],
] as const;
const schedules = [
  ["", "Never"],
  ["daily", "Every Day"],
  ["weekly", "Every Monday"],
  ["monthly", "On the First of the Month"],
] as const;

type Range = { from: string; to: string };

export default function AdvertisingReports() {
  const at = useAddress("reports");
  const read = useList<ViewList>("/advertising/report/views", {
    maxAge: 60_000,
    isEmpty: () => false,
  });
  const views = read.data?.views ?? [],
    chosen = views.find((v) => v.id === at.get("view")) ?? views[0];
  return (
    <ListState read={read} loading="Loading reports…" empty={null}>
      {chosen && (
        <Table
          key={chosen.id + chosen.revision}
          start={chosen}
          list={read.data!}
          onView={(view) => at.set({ view })}
        />
      )}
    </ListState>
  );
}

function Table({
  start,
  list,
  onView,
}: {
  start: View;
  list: ViewList;
  onView: (id: string | undefined) => void;
}) {
  const me = useMe();
  const [v, setV] = useState(start),
    [range, setRange] = useState<Range | null>(null),
    [account, setAccount] = useState(""),
    [term, search, setTerm] = useSearch(),
    [limit, setLimit] = useState(100),
    [dialog, setDialog] = useState<"columns" | "save" | null>(null);
  const set = (change: Partial<View>) => setV((now) => ({ ...now, ...change }));
  const q = new URLSearchParams({
    by: v.by,
    sort: v.sort,
    dir: v.dir,
    state: v.state,
    event: v.event,
    columns: v.columns.join(","),
  });
  if (v.network) q.set("network", v.network);
  if (account) q.set("account", account);
  if (search) q.set("q", search);
  if (range) {
    q.set("from", range.from);
    q.set("to", range.to);
  } else q.set("days", String(v.days));
  const ready = !range || (range.from && range.to && range.from <= range.to);
  const read = useList<Report>(
    ready ? `/advertising/report?${q}&limit=${limit}` : null,
    {
      maxAge,
      keep: "advertising-report",
      isEmpty: (d) => d.rows.length === 0,
    },
  );
  const d = read.data;
  const sorted = (id: string, name: string, num: boolean) => (
    <th
      key={id}
      scope="col"
      className={num ? "num" : undefined}
      aria-sort={
        v.sort === id ? (v.dir === "asc" ? "ascending" : "descending") : "none"
      }
    >
      <button
        type="button"
        className="ad-sort"
        onClick={() =>
          set({
            sort: id,
            dir: v.sort === id && v.dir === "desc" ? "asc" : "desc",
          })
        }
      >
        {name}
        {v.sort === id &&
          (v.dir === "asc" ? (
            <ArrowUp size={14} aria-hidden="true" />
          ) : (
            <ArrowDown size={14} aria-hidden="true" />
          ))}
      </button>
    </th>
  );
  const text = (c: Column) => c.kind === "text" || c.kind === "time";
  const show = (c: Column, value: unknown, currency: string) => {
    if (c.id === "state" && typeof value === "string") {
      const s = campaignStates[value as CampaignState];
      return s ? <Status tone={s[0]}>{s[1]}</Status> : value;
    }
    if (c.id === "day" && value)
      return formatDate(value + "T00:00:00Z", {
        month: "short",
        day: "numeric",
        timeZone: "UTC",
      });
    if (c.kind === "time")
      return typeof value === "string" ? <Ago at={value} /> : "–";
    return cell(value, c.kind, currency);
  };
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Reports"
        description="Ads, ad sets and campaigns, with the columns you choose."
        action={
          <div className="ad-actions">
            <a
              className="button"
              href={ready ? `/api/advertising/report/export?${q}` : undefined}
              download
            >
              <Download size={16} aria-hidden="true" />
              Download CSV
            </a>
            {me.may("creator") && (
              <button
                type="button"
                className="primary"
                onClick={() => setDialog("save")}
              >
                <Bookmark size={16} aria-hidden="true" />
                Save View
              </button>
            )}
          </div>
        }
      />
      <Tabs
        label="Views"
        tabs={list.views.map((x) => ({ id: x.id, label: x.name }))}
        active={start.id}
        onChange={onView}
      >
        <div className="ad-bar" role="group" aria-label="What to show">
          <label className="ad-grow">
            <span>Search</span>
            <input
              type="search"
              maxLength={200}
              value={term}
              onChange={(e) => setTerm(e.target.value)}
            />
          </label>
          <Small
            label="Show"
            value={v.by}
            options={by}
            onChange={(x) => set({ by: x as View["by"] })}
          />
          <Small
            label="Period"
            value={range ? "own" : String(v.days)}
            options={days}
            onChange={(x) => {
              if (x === "own")
                setRange({ from: d?.since ?? "", to: d?.until ?? "" });
              else {
                setRange(null);
                set({ days: Number(x) });
              }
            }}
          />
          {range && (
            <>
              {(["from", "to"] as const).map((k) => (
                <label key={k}>
                  <span>{k === "from" ? "First Day" : "Last Day"}</span>
                  <input
                    type="date"
                    value={range[k]}
                    onChange={(e) =>
                      setRange({ ...range, [k]: e.target.value })
                    }
                  />
                </label>
              ))}
            </>
          )}
          <Small
            label="Count"
            value={v.event}
            options={events}
            onChange={(event) => set({ event })}
          />
          <Small
            label="Network"
            value={v.network}
            options={networkChoices}
            onChange={(n) => set({ network: n as View["network"] })}
          />
          {me.accounts.length > 1 && (
            <Small
              label="Account"
              value={account}
              options={[
                ["", "All Accounts"],
                ...me.accounts.map((a) => [a.id, a.name] as const),
              ]}
              onChange={setAccount}
            />
          )}
          <Small
            label="State"
            value={v.state}
            options={[
              ["all", "All States"],
              ...(Object.keys(campaignStates) as CampaignState[]).map(
                (s) => [s, campaignStates[s][1]] as const,
              ),
            ]}
            onChange={(state) => set({ state })}
          />
          <button type="button" onClick={() => setDialog("columns")}>
            <Columns3 size={16} aria-hidden="true" />
            Columns
          </button>
        </div>
        <ListState
          read={read}
          loading="Working out the report…"
          empty={
            <Empty title="Nothing in This Report">
              No ad had a day in this period that fits these filters.
            </Empty>
          }
        >
          {d && (
            <Panel
              title={start.name}
              detail={start.about}
              meta={many(d.total, "row")}
              flush
            >
              <TableWrap label={start.name} className="ad-table ad-report">
                <table>
                  <thead>
                    <tr>
                      {sorted(
                        "name",
                        by
                          .find(([k]) => k === v.by)![1]
                          .replace(/s( by Day)?$/, ""),
                        false,
                      )}
                      {d.columns.map((c) => sorted(c.id, c.name, !text(c)))}
                    </tr>
                  </thead>
                  <tbody>
                    {d.rows.map((r) => (
                      <tr key={r.accountId + r.id + (r.values.day ?? "")}>
                        <th scope="row">
                          <span className="ad-open">
                            {(v.by === "ad" || v.by === "day") && (
                              <Thumb id={r.assetId} alt="" />
                            )}
                            <span>
                              {r.assetId ? (
                                <a
                                  href={pageHash("library", {
                                    asset: r.assetId,
                                  })}
                                >
                                  {r.name}
                                </a>
                              ) : (
                                r.name
                              )}
                              <small>
                                {v.by === "campaign" ? r.account : r.campaign}
                              </small>
                              {r.wornOut && (
                                <Status tone="warn">Wearing Out</Status>
                              )}
                              {!v.network && (
                                <small>
                                  <NetworkName network={r.network} />
                                </small>
                              )}
                            </span>
                          </span>
                        </th>
                        {d.columns.map((c) => (
                          <td
                            key={c.id}
                            className={text(c) ? undefined : "num"}
                          >
                            {show(c, r.values[c.id], r.currency)}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                  <tbody className="ad-totals">
                    {d.totals.map((t) => (
                      <tr key={t.currency}>
                        <th scope="row">
                          {many(t.count, "row")}
                          <small>In {t.currency}</small>
                        </th>
                        {d.columns.map((c) => (
                          <td
                            key={c.id}
                            className={text(c) ? undefined : "num"}
                          >
                            {text(c)
                              ? ""
                              : cell(t.values[c.id], c.kind, t.currency)}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
              {d.total > d.rows.length && (
                <div className="ad-more">
                  <p className="muted small" role="status">
                    Showing {d.rows.length} of {count(d.total)}
                  </p>
                  {limit < 1000 && (
                    <button type="button" onClick={() => setLimit(1000)}>
                      Show More
                    </button>
                  )}
                </div>
              )}
            </Panel>
          )}
        </ListState>
        <p className="muted small">
          Each currency has its own total, never one mixed sum. A dash is a
          number this network does not give.
        </p>
      </Tabs>
      {dialog === "columns" && (
        <ColumnsDialog
          columns={list.columns}
          chosen={v.columns}
          onChange={(columns) => set({ columns })}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "save" && (
        <EditDialog
          title={start.ready ? "Save as a New View" : "Save " + start.name}
          start={
            {
              ...v,
              ...(start.ready ? { ...blank, name: "", about: "" } : {}),
              ready: false,
            } as View
          }
          save={async (x) => onView((await saveKept("views", x)).id)}
          remove={
            start.ready
              ? undefined
              : {
                  label: "Delete View",
                  body: "The numbers stay. Only this choice of columns goes, for everyone.",
                  run: async () => {
                    await removeKept("views", start.id);
                    onView(undefined);
                  },
                }
          }
          onClose={() => setDialog(null)}
        >
          {(x, put) => (
            <>
              <Text
                label="Name"
                required
                max={80}
                value={x.name}
                onChange={(name) => put({ name })}
              />
              <Text
                label="What It Is For"
                value={x.about}
                onChange={(about) => put({ about })}
              />
              {list.schedule && (
                <Pick
                  label="Send It"
                  value={x.schedule}
                  options={schedules}
                  onChange={(schedule) => put({ schedule })}
                  hint="Its first 10 rows and totals go to the channels that get Advertising Report alerts. It covers every account."
                />
              )}
            </>
          )}
        </EditDialog>
      )}
    </>
  );
}

function Small<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, string])[];
  onChange: (v: T) => void;
}) {
  return (
    <label>
      <span>{label}</span>
      <select value={value} onChange={(e) => onChange(e.target.value as T)}>
        {options.map(([k, name]) => (
          <option key={k} value={k}>
            {name}
          </option>
        ))}
      </select>
    </label>
  );
}

function ColumnsDialog({
  columns,
  chosen,
  onChange,
  onClose,
}: {
  columns: Column[];
  chosen: string[];
  onChange: (ids: string[]) => void;
  onClose: () => void;
}) {
  const [ids, setIds] = useState(chosen),
    [term, setTerm] = useState("");
  const groups = [...new Set(columns.map((c) => c.group))],
    find = term.trim().toLowerCase();
  return (
    <Modal title="Columns" onClose={onClose} wide>
      <label className="ad-bar">
        <span className="sr-only">Find a column</span>
        <input
          type="search"
          placeholder="Find a column"
          value={term}
          onChange={(e) => setTerm(e.target.value)}
        />
      </label>
      <div className="ad-columns">
        {groups.map((g) => {
          const list = columns.filter(
            (c) => c.group === g && c.name.toLowerCase().includes(find),
          );
          return (
            list.length > 0 && (
              <fieldset key={g}>
                <legend>{g}</legend>
                {list.map((c) => (
                  <Tick
                    key={c.id}
                    label={c.name}
                    checked={ids.includes(c.id)}
                    onChange={(on) =>
                      setIds(
                        on ? [...ids, c.id] : ids.filter((x) => x !== c.id),
                      )
                    }
                  />
                ))}
              </fieldset>
            )
          );
        })}
      </div>
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={!ids.length}
          onClick={() => {
            onChange(ids);
            onClose();
          }}
        >
          Show {many(ids.length, "Column")}
        </button>
      </div>
    </Modal>
  );
}
