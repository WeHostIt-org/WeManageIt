import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { useList } from "../../lib/liststate";
import { commas, type Policy } from "./model";

type Value = Policy["ownerReviewers"];

/** OwnerReviewers names the people at the Git provider who review for a
 * team, when the team owns something an update restarts. */
export default function OwnerReviewers({
  value,
  onChange,
}: {
  value: Value;
  onChange: (value: Value) => void;
}) {
  const groups = useList<{ id: string; name: string }[]>("/iam/groups");
  // The text as typed: a comma at its end is not lost while typing.
  const [texts, setTexts] = useState(() =>
    value.map((v) => v.reviewers.join(", ")),
  );
  const change = (i: number, v: Partial<Value[number]>) =>
    onChange(value.map((x, n) => (n === i ? { ...x, ...v } : x)));
  const free = (groups.data ?? []).filter(
    (g) => !value.some((v) => v.groupId === g.id),
  );
  return (
    <fieldset className="owner-reviewers">
      <legend>Reviewers by Owner</legend>
      <p className="muted small">
        Asked too when their team owns a Stack the update restarts. Owners are
        set in Inventory.
      </p>
      {value.map((v, i) => (
        <div className="button-row" key={v.groupId}>
          <select
            aria-label={`Team ${i + 1}`}
            value={v.groupId}
            onChange={(e) => change(i, { groupId: e.target.value })}
          >
            {(groups.data ?? [])
              .filter((g) => g.id === v.groupId || free.includes(g))
              .map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            {!groups.data?.some((g) => g.id === v.groupId) && (
              <option value={v.groupId}>Removed team</option>
            )}
          </select>
          <input
            required
            aria-label={`Reviewers of team ${i + 1}`}
            placeholder="User names, with commas"
            value={texts[i] ?? ""}
            onChange={(e) => {
              setTexts(texts.map((t, n) => (n === i ? e.target.value : t)));
              change(i, { reviewers: commas(e.target.value) });
            }}
          />
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove team ${i + 1}`}
            onClick={() => {
              setTexts(texts.filter((_, n) => n !== i));
              onChange(value.filter((_, n) => n !== i));
            }}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      <button
        type="button"
        disabled={free.length === 0}
        onClick={() => {
          setTexts([...texts, ""]);
          onChange([...value, { groupId: free[0].id, reviewers: [] }]);
        }}
      >
        <Plus size={16} aria-hidden="true" />
        Add Team
      </button>
    </fieldset>
  );
}
