// Which Service Level Objectives a status page shows. Only SLOs marked
// Allow on Public Status Pages are offered; the page tells their name,
// target and result (docs/STATUS-PAGES.md).
import { ListState, ReadStatus } from "../../components/ListState";
import { useList } from "../../lib/liststate";
import { share, sloHref, type SLO } from "../observe/pages/slo";

export const maxPageSLOs = 20;

export function PageSLOs({
  value,
  onChange,
}: {
  value: string[];
  onChange: (ids: string[]) => void;
}) {
  const read = useList<SLO[]>("/observe/slos", {
    isEmpty: (l) => !l.some((s) => s.public) && !value.length,
  });
  return (
    <>
      <h3 className="st-subhead">Service Levels</h3>
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading SLOs…"
        empty={
          <p className="st-quiet">
            No SLO may be shown publicly. Edit one under{" "}
            <a href={sloHref()}>SLOs</a> and choose Allow on Public Status
            Pages.
          </p>
        }
      >
        <SLOChoices list={read.data ?? []} value={value} onChange={onChange} />
      </ListState>
    </>
  );
}

export function SLOChoices({
  list,
  value,
  onChange,
}: {
  list: SLO[];
  value: string[];
  onChange: (ids: string[]) => void;
}) {
  // One that is no longer public can only be taken off.
  const gone = value.filter((id) => !list.some((s) => s.id === id && s.public));
  return (
    <fieldset className="ox-checks">
      <legend>Shown on the Page</legend>
      {list
        .filter((s) => s.public)
        .map((s) => (
          <label key={s.id} className="check">
            <input
              type="checkbox"
              checked={value.includes(s.id)}
              disabled={!value.includes(s.id) && value.length >= maxPageSLOs}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value, s.id]
                    : value.filter((id) => id !== s.id),
                )
              }
            />
            {s.name} (target {share(s.target)})
          </label>
        ))}
      {gone.map((id) => (
        <label key={id} className="check">
          <input
            type="checkbox"
            checked
            onChange={() => onChange(value.filter((x) => x !== id))}
          />
          {list.find((s) => s.id === id)?.name ?? "An SLO you may not see"} (no
          longer public, not shown)
        </label>
      ))}
    </fieldset>
  );
}
