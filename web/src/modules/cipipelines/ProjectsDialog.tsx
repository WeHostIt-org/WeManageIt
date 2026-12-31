// Which projects the CI Pipelines page opens with, for one person.
import { useMemo, useState } from "react";
import { message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  providerName,
  usernames,
  type Preferences,
  type Problem,
  type Project,
} from "./model";

const most = 50;

export default function ProjectsDialog({
  preferences,
  onSave,
  onClose,
}: {
  preferences: Preferences;
  onSave: (p: Preferences) => Promise<void>;
  onClose: () => void;
}) {
  const read = useList<{ projects: Project[]; problems: Problem[] }>(
    "/ci-pipelines/projects",
    { isEmpty: (d) => !d.projects.length },
  );
  const [chosen, setChosen] = useState(() => new Set(preferences.projects)),
    [q, setQ] = useState(""),
    [names, setNames] = useState(preferences.names.join(", ")),
    [follow, setFollow] = useState(preferences.follow),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  // The chosen ones first, in the order the dialog opened with.
  const list = useMemo(() => {
    const first = new Set(preferences.projects),
      all = read.data?.projects ?? [];
    return [
      ...all.filter((p) => first.has(p.key)),
      ...all.filter((p) => !first.has(p.key)),
    ];
  }, [read.data, preferences.projects]);
  const shown = list.filter((p) =>
    p.name.toLowerCase().includes(q.trim().toLowerCase()),
  );
  async function save() {
    setBusy(true);
    setError("");
    // A project that is gone leaves the choice, unless its account could
    // not be read just now.
    const known = new Set(list.map((p) => p.key));
    const keep = !read.data || read.data.problems.length > 0;
    try {
      await onSave({
        ...preferences,
        projects: [...chosen].filter((k) => keep || known.has(k)),
        names: usernames(names),
        follow,
      });
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Choose Your Projects" onClose={onClose} medium>
      <form
        className="ci-choose"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <p className="muted">
          This page opens with the projects you tick, or with all of them when
          none is ticked. Only you see this choice, and it follows you to every
          device.
        </p>
        <ListState
          read={read}
          loading="Loading projects…"
          empty={
            <p className="muted">
              The connected accounts show no projects. Check that their tokens
              may read the API.
            </p>
          }
        >
          <input
            type="search"
            aria-label="Search projects"
            placeholder="Search projects"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
          <div className="ci-projects" role="group" aria-label="Projects">
            {shown.map((p) => (
              <label key={p.key} className="check">
                <input
                  type="checkbox"
                  checked={chosen.has(p.key)}
                  disabled={!chosen.has(p.key) && chosen.size >= most}
                  onChange={(e) => {
                    const next = new Set(chosen);
                    if (e.target.checked) next.add(p.key);
                    else next.delete(p.key);
                    setChosen(next);
                  }}
                />
                <span>
                  {p.name}
                  <small>
                    {providerName(p.provider)} · {p.account}
                  </small>
                </span>
              </label>
            ))}
            {!shown.length && <p className="muted">No project matches.</p>}
          </div>
          <p className="muted" role="status">
            {chosen.size} of at most {most} chosen
          </p>
        </ListState>
        <label className="check">
          <input
            type="checkbox"
            checked={follow}
            onChange={(e) => setFollow(e.target.checked)}
          />
          <span>
            Add projects by themselves when I start a pipeline in them
          </span>
        </label>
        {follow && (
          <Field label="Your Usernames on GitLab and GitHub">
            <input
              value={names}
              onChange={(e) => setNames(e.target.value)}
              placeholder="ana, ana-dev"
              autoCapitalize="none"
              spellCheck={false}
              required
            />
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            Save as My Default
          </button>
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
