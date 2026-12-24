import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field } from "../../components/ui";
import { can, type Issue } from "./model";

type Participant = { id: string; name: string; addedAt: string };

/** Participants are the people beside the reporter who follow a request on
 * the support portal. */
export function Participants({ issue }: { issue: Issue }) {
  const [list, setList] = useState<Participant[]>([]);
  const [person, setPerson] = useState("");
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const path = `/work/issues/${encodeURIComponent(issue.key)}/participants`;
  const editable = can(issue, "edit") && !issue.archived && !issue.deletedAt;
  useEffect(() => {
    setSaid("");
    api<Participant[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [path]);
  async function change(run: () => Promise<Participant[]>, done: string) {
    setError("");
    setSaid("");
    try {
      setList(await run());
      setSaid(done);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  }
  if (!editable && list.length === 0) return null;
  return (
    <>
      <h3 className="work-small-title">Participants</h3>
      {list.length > 0 && (
        <ul className="work-list">
          {list.map((p) => (
            <li key={p.id}>
              <span className="work-summary">{p.name}</span>
              {editable && (
                <button
                  type="button"
                  aria-label={`Remove ${p.name}`}
                  onClick={() =>
                    void change(
                      () =>
                        api(path + "/" + encodeURIComponent(p.id), "DELETE"),
                      `Removed ${p.name}.`,
                    )
                  }
                >
                  Remove
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {editable && (
        <form className="work-form" onSubmit={(e) => e.preventDefault()}>
          <Field label="Add Participant" hint="Username or email address.">
            <input
              value={person}
              maxLength={254}
              autoComplete="off"
              onChange={(e) => setPerson(e.target.value)}
            />
          </Field>
          <div>
            <Button
              disabled={!person.trim()}
              onClick={async () => {
                if (
                  await change(
                    () => api(path, "POST", { person }),
                    `Added ${person.trim()}.`,
                  )
                )
                  setPerson("");
              }}
            >
              Add
            </Button>
          </div>
        </form>
      )}
      <p className="sr-only" role="status">
        {said}
      </p>
      <ErrorBox error={error} />
    </>
  );
}
