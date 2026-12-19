// Major-incident mode (WMI-1877), beside an incident: declare it, keep
// the timeline and the status page, then end it with a postmortem.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { can, type Issue } from "./model";

type MajorEntry = { at: string; by: string; kind: string; text: string };

export type MajorIncident = {
  active: boolean;
  commander: string;
  declaredBy: string;
  declaredAt: string;
  endedBy?: string;
  endedAt?: string;
  status?: { incidentId: string; title: string; state: string };
  postmortem?: { id: string; title: string; link: string };
  timeline: MajorEntry[];
};

export type MajorView = { eligible: boolean; major: MajorIncident | null };

type Named = { id: string; name?: string; title?: string };

const states: [string, string][] = [
  ["investigating", "Investigating"],
  ["identified", "Identified"],
  ["monitoring", "Monitoring"],
];

const majorPath = (key: string) =>
  `/api/work/issues/${encodeURIComponent(key)}/major`;

/** MajorIncidentPanel runs major-incident mode on an incident. Other
 * issues show nothing. */
export function MajorIncidentPanel({
  issue,
  writable,
}: {
  issue: Issue;
  writable: boolean;
}) {
  const [view, setView] = useState<MajorView | null>(null);
  const [form, setForm] = useState<"" | "declare" | "status" | "end">("");
  const [commander, setCommander] = useState("");
  const [pages, setPages] = useState<Named[] | null>(null);
  const [pageIds, setPageIds] = useState<string[]>([]);
  const [spaces, setSpaces] = useState<Named[] | null>(null);
  const [spaceId, setSpaceId] = useState("");
  const [state, setState] = useState("investigating");
  const [text, setText] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    api<MajorView>(majorPath(issue.key))
      .then(setView)
      .catch(() => setView(null));
  }, [issue.key]);
  if (!view?.eligible) return null;
  const mayEdit = writable && can(issue, "edit");
  const mi = view.major;

  async function run(path: string, body: unknown) {
    setBusy(true);
    setError("");
    try {
      setView(await api<MajorView>(majorPath(issue.key) + path, "POST", body));
      setForm("");
      setText("");
      setNote("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function open(next: "declare" | "status" | "end") {
    setError("");
    setText("");
    setForm(next);
    if (next === "declare" && pages === null)
      api<Named[]>("/api/uptime/pages")
        .then(setPages)
        .catch(() => setPages([]));
    if (next === "end" && spaces === null)
      api<Named[]>("/api/docs/spaces")
        .then(setSpaces)
        .catch(() => setSpaces([]));
  }

  return (
    <Panel title="Major Incident">
      {mi && (
        <div>
          <Badge tone={mi.active ? "bad" : "neutral"}>
            {mi.active ? "Major Incident" : "Ended"}
          </Badge>
          <p className="work-muted">
            Commander: {mi.commander}. Declared by {mi.declaredBy},{" "}
            {formatDateTime(mi.declaredAt)}
            {mi.endedAt &&
              `; ended by ${mi.endedBy}, ${formatDateTime(mi.endedAt)}`}
          </p>
          {mi.status && (
            <p className="work-muted">
              Status page: {mi.status.title} (
              {states.find(([k]) => k === mi.status?.state)?.[1] ?? "Resolved"})
            </p>
          )}
          {mi.postmortem && (
            <p>
              Postmortem: <a href={mi.postmortem.link}>{mi.postmortem.title}</a>
            </p>
          )}
          <ol className="work-timeline">
            {mi.timeline.map((e, i) => (
              <li key={i}>
                <span className="work-muted">
                  {formatDateTime(e.at)} {e.by}:
                </span>{" "}
                {e.text}
              </li>
            ))}
          </ol>
        </div>
      )}
      {!mi && (
        <p className="help-text">
          Declare a major incident to name a commander, keep a timeline and post
          to the status page.
        </p>
      )}
      {mayEdit && mi?.active && form === "" && (
        <div>
          <Field label="Note" hint="Add to the timeline, or hand over command.">
            <textarea
              rows={2}
              maxLength={2000}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <Field label="New Commander">
            <input
              maxLength={100}
              value={commander}
              onChange={(e) => setCommander(e.target.value)}
            />
          </Field>
          <Button
            onClick={() =>
              run("/notes", {
                text: note,
                commander: commander.trim() === mi.commander ? "" : commander,
              })
            }
            busy={busy}
          >
            Add to Timeline
          </Button>{" "}
          {mi.status && mi.status.state !== "resolved" && (
            <Button onClick={() => open("status")}>Update Status Page</Button>
          )}{" "}
          <Button onClick={() => open("end")}>End Major Incident</Button>
        </div>
      )}
      {form === "declare" && (
        <div>
          <Field label="Commander" hint="Leave empty to command it yourself.">
            <input
              maxLength={100}
              value={commander}
              onChange={(e) => setCommander(e.target.value)}
            />
          </Field>
          <Field
            label="Status Pages"
            hint="Opens a status page incident on the pages you tick."
          >
            <div>
              {(pages ?? []).map((p) => (
                <label key={p.id} className="checkbox">
                  <input
                    type="checkbox"
                    checked={pageIds.includes(p.id)}
                    onChange={(e) =>
                      setPageIds(
                        e.target.checked
                          ? [...pageIds, p.id]
                          : pageIds.filter((x) => x !== p.id),
                      )
                    }
                  />{" "}
                  {p.name || p.title}
                </label>
              ))}
              {pages?.length === 0 && (
                <span className="work-muted">No status pages you can use.</span>
              )}
            </div>
          </Field>
          {pageIds.length > 0 && (
            <Field label="Status Message">
              <textarea
                rows={2}
                maxLength={2000}
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
            </Field>
          )}
          <ErrorBox error={error} />
          <Button
            className="primary"
            busy={busy}
            onClick={() =>
              run("", {
                commander,
                statusPageIds: pageIds,
                statusMessage: text,
              })
            }
          >
            Declare Major Incident
          </Button>{" "}
          <Button onClick={() => setForm("")}>Cancel</Button>
        </div>
      )}
      {form === "status" && (
        <div>
          <Field label="State" required>
            <select value={state} onChange={(e) => setState(e.target.value)}>
              {states.map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Update" required>
            <textarea
              rows={3}
              maxLength={2000}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </Field>
          <ErrorBox error={error} />
          <Button
            className="primary"
            busy={busy}
            onClick={() => run("/status", { state, message: text })}
          >
            Post Update
          </Button>{" "}
          <Button onClick={() => setForm("")}>Cancel</Button>
        </div>
      )}
      {form === "end" && (
        <div>
          {mi?.status && (
            <Field label="Resolution Message">
              <textarea
                rows={2}
                maxLength={2000}
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
            </Field>
          )}
          <Field
            label="Postmortem Space"
            hint="Starts a postmortem page there with the timeline."
          >
            <select
              value={spaceId}
              onChange={(e) => setSpaceId(e.target.value)}
            >
              <option value="">No Postmortem</option>
              {(spaces ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name || s.title}
                </option>
              ))}
            </select>
          </Field>
          <ErrorBox error={error} />
          <Button
            className="primary"
            busy={busy}
            onClick={() =>
              run("/end", { message: text, postmortemSpaceId: spaceId })
            }
          >
            End Major Incident
          </Button>{" "}
          <Button onClick={() => setForm("")}>Cancel</Button>
        </div>
      )}
      {form === "" && <ErrorBox error={error} />}
      {mayEdit && !mi?.active && form === "" && (
        <Button onClick={() => open("declare")}>Declare Major Incident</Button>
      )}
    </Panel>
  );
}
