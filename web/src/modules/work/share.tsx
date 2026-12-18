import { useEffect, useState } from "react";
import { Field } from "../../components/ui";
import { workApi, type Principal, type Share } from "./model";

/** ShareEditor chooses who may open a saved filter or dashboard: only
 * the owner, everyone signed in, or chosen people and groups. Sharing
 * never shares issues: each person sees only what they may browse. */
export function ShareEditor({
  shares,
  onChange,
}: {
  shares: Share[];
  onChange: (s: Share[]) => void;
}) {
  const everyone = shares.some((s) => s.kind === "everyone");
  const [mode, setMode] = useState(
    everyone ? "everyone" : shares.length ? "chosen" : "me",
  );
  const [q, setQ] = useState("");
  const [found, setFound] = useState<{
    people: Principal[];
    groups: Principal[];
  }>({ people: [], groups: [] });
  const [names, setNames] = useState<Record<string, string>>({});
  useEffect(() => {
    if (mode !== "chosen" || q.trim().length < 2) {
      setFound({ people: [], groups: [] });
      return;
    }
    const t = setTimeout(() => {
      void workApi
        .principals(q.trim())
        .then(setFound)
        .catch(() => setFound({ people: [], groups: [] }));
    }, 200);
    return () => clearTimeout(t);
  }, [q, mode]);
  const chosen = shares.filter((s) => s.kind !== "everyone");
  const add = (kind: "user" | "group", p: Principal) => {
    setNames({ ...names, [p.id]: p.name });
    if (!chosen.some((s) => s.id === p.id))
      onChange([...chosen, { kind, id: p.id }]);
  };
  return (
    <fieldset className="work-fieldset">
      <legend>Sharing</legend>
      <p className="help-text">
        Sharing shares the query, not issues: everyone sees only the issues they
        may browse.
      </p>
      <div className="work-radios" role="radiogroup" aria-label="Shared With">
        {[
          ["me", "Only Me"],
          ["everyone", "Everyone"],
          ["chosen", "Chosen People and Groups"],
        ].map(([k, l]) => (
          <label key={k}>
            <input
              type="radio"
              name="share-mode"
              checked={mode === k}
              onChange={() => {
                setMode(k);
                onChange(
                  k === "everyone"
                    ? [{ kind: "everyone", id: "" }]
                    : k === "me"
                      ? []
                      : chosen,
                );
              }}
            />{" "}
            {l}
          </label>
        ))}
      </div>
      {mode === "chosen" && (
        <>
          <ul className="work-chips" aria-label="Shared With">
            {chosen.map((s) => (
              <li key={s.id}>
                {s.kind === "group" ? "Group: " : ""}
                {names[s.id] ?? s.id}
                <button
                  type="button"
                  className="small"
                  aria-label={`Stop sharing with ${names[s.id] ?? s.id}`}
                  onClick={() => onChange(chosen.filter((x) => x.id !== s.id))}
                >
                  Remove
                </button>
              </li>
            ))}
          </ul>
          <Field label="Find People or Groups">
            <input
              value={q}
              maxLength={100}
              onChange={(e) => setQ(e.target.value)}
            />
          </Field>
          <ul className="work-pick-list">
            {found.people.map((p) => (
              <li key={p.id}>
                <button type="button" onClick={() => add("user", p)}>
                  Add {p.name}
                </button>
              </li>
            ))}
            {found.groups.map((g) => (
              <li key={g.id}>
                <button type="button" onClick={() => add("group", g)}>
                  Add Group {g.name}
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
    </fieldset>
  );
}

export function shareSummary(shares: Share[]) {
  if (shares.some((s) => s.kind === "everyone")) return "Everyone";
  if (shares.length === 0) return "Only You";
  return `${shares.length} ${shares.length === 1 ? "Person or Group" : "People and Groups"}`;
}
