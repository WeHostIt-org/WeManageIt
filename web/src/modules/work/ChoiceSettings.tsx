import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { differs, SettingScope } from "../../components/SettingsSection";
import {
  applyChoices,
  choicesPath,
  type Choice,
  type Choices,
} from "./choices";

type Kind = "priorities" | "resolutions";

/** ChoiceSettings lets administrators rename, order, archive and add
 * priorities and resolutions. */
export function ChoiceSettings({ admin }: { admin: boolean }) {
  const [saved, setSaved] = useState<Choices | null>(null);
  const [form, setForm] = useState<Choices | null>(null);
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  useEffect(() => {
    api<Choices>(choicesPath)
      .then((c) => {
        setSaved(c);
        setForm(c);
      })
      .catch((e) => setError(message(e)));
  }, []);
  if (!form)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading priorities and resolutions" />
    );
  const set = (kind: Kind, list: Choice[]) => {
    setSaid("");
    setForm({ ...form, [kind]: list });
  };
  async function save() {
    setError("");
    setSaid("");
    try {
      const c = await api<Choices>(choicesPath, "PUT", form);
      applyChoices(c);
      setSaved(c);
      setForm(c);
      setSaid("Saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <SettingScope
        scope="workspace"
        detail="in every Work project"
        changed={differs(form, saved)}
      />
      <p className="help-text">
        Archived ones stay on the issues that use them and are no longer
        offered. Queries and rules keep working after a rename.
      </p>
      <ChoiceList
        title="Priorities"
        one="Priority"
        list={form.priorities}
        admin={admin}
        onChange={(l) => set("priorities", l)}
      />
      <ChoiceList
        title="Resolutions"
        one="Resolution"
        list={form.resolutions}
        admin={admin}
        onChange={(l) => set("resolutions", l)}
      />
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {said}
      </p>
      {admin && (
        <div className="form-actions">
          <button
            type="button"
            disabled={form === saved}
            onClick={() => setForm(saved)}
          >
            Undo Changes
          </button>
          <Button className="primary" disabled={form === saved} onClick={save}>
            Save Changes
          </Button>
        </div>
      )}
    </>
  );
}

function ChoiceList({
  title,
  one,
  list,
  admin,
  onChange,
}: {
  title: string;
  one: string;
  list: Choice[];
  admin: boolean;
  onChange: (l: Choice[]) => void;
}) {
  const move = (i: number, by: number) => {
    const l = [...list];
    [l[i], l[i + by]] = [l[i + by], l[i]];
    onChange(l);
  };
  const put = (i: number, p: Partial<Choice>) =>
    onChange(list.map((c, x) => (x === i ? { ...c, ...p } : c)));
  return (
    <Panel
      title={title}
      meta={String(list.filter((c) => !c.archived).length)}
      action={
        admin &&
        list.length < 20 && (
          <button
            type="button"
            onClick={() =>
              onChange([
                ...list,
                { id: "", name: "", archived: false, builtIn: false },
              ])
            }
          >
            Add {one}
          </button>
        )
      }
    >
      <ol className="work-list work-choices">
        {list.map((c, i) => {
          const name = c.name || `New ${one}`;
          return (
            <li key={c.id || "new" + i}>
              {admin ? (
                <input
                  value={c.name}
                  maxLength={40}
                  aria-label={`Name of ${one} ${i + 1}`}
                  onChange={(e) => put(i, { name: e.target.value })}
                />
              ) : (
                <strong>{c.name}</strong>
              )}
              {c.archived && <Badge>Archived</Badge>}
              {admin && (
                <span className="work-actions">
                  <button
                    type="button"
                    disabled={i === 0}
                    aria-label={`Move ${name} Up`}
                    onClick={() => move(i, -1)}
                  >
                    Up
                  </button>
                  <button
                    type="button"
                    disabled={i === list.length - 1}
                    aria-label={`Move ${name} Down`}
                    onClick={() => move(i, 1)}
                  >
                    Down
                  </button>
                  {c.id ? (
                    <button
                      type="button"
                      aria-label={`${c.archived ? "Restore" : "Archive"} ${name}`}
                      onClick={() => put(i, { archived: !c.archived })}
                    >
                      {c.archived ? "Restore" : "Archive"}
                    </button>
                  ) : (
                    <button
                      type="button"
                      aria-label={`Remove ${name}`}
                      onClick={() => onChange(list.filter((_, x) => x !== i))}
                    >
                      Remove
                    </button>
                  )}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </Panel>
  );
}
