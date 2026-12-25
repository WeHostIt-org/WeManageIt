// Major-incident mode (WMI-1877), beside an incident: declare it, keep
// the timeline and the status page, then end it with a postmortem.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { docsLink } from "./markdownEdit";
import { can, type Issue } from "./model";
import { usePeople } from "./ui";

type MajorEntry = { at: string; by: string; kind: string; text: string };

export type MajorIncident = {
  active: boolean;
  commanderId: string;
  commander: string;
  declaredBy: string;
  declaredAt: string;
  endedBy?: string;
  endedAt?: string;
  status?: { incidentId: string; title: string; state: string };
  postmortem?: { id: string; title: string; link: string };
  timeline: MajorEntry[];
};

export type MajorView = {
  eligible: boolean;
  major: MajorIncident | null;
  warnings?: string[];
};

type Named = { id: string; name?: string; title?: string };

const states: [string, string][] = [
  ["investigating", "Investigating"],
  ["identified", "Identified"],
  ["monitoring", "Monitoring"],
];

const stateLabel = (s: string) =>
  states.find(([k]) => k === s)?.[1] ?? (s === "gone" ? "Removed" : "Resolved");

const majorPath = (key: string) =>
  `/work/issues/${encodeURIComponent(key)}/major`;

/** MajorIncidentPanel runs major-incident mode on an incident. Other
 * issues show nothing. */
export function MajorIncidentPanel({
  issue,
  writable,
}: {
  issue: Issue;
  writable: boolean;
}) {
  const people = usePeople(issue.projectKey);
  const [view, setView] = useState<MajorView | null>(null);
  const [form, setForm] = useState<
    "" | "declare" | "confirm" | "status" | "end"
  >("");
  const [commanderId, setCommanderId] = useState("");
  const [pages, setPages] = useState<Named[] | null>(null);
  const [pageIds, setPageIds] = useState<string[]>([]);
  const [spaces, setSpaces] = useState<Named[] | null>(null);
  const [spaceId, setSpaceId] = useState("");
  const [state, setState] = useState("investigating");
  const [title, setTitle] = useState("");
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
  const pageName = (id: string) => {
    const p = pages?.find((x) => x.id === id);
    return p?.title || p?.name || id;
  };

  async function run(path: string, body: unknown) {
    setBusy(true);
    setError("");
    try {
      setView(await api<MajorView>(majorPath(issue.key) + path, "POST", body));
      setForm("");
      setText("");
      setTitle("");
      setNote("");
      setCommanderId("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function open(next: "declare" | "status" | "end") {
    setError("");
    setText("");
    setCommanderId("");
    setForm(next);
    if (next === "declare" && pages === null)
      api<Named[]>("/uptime/pages")
        .then(setPages)
        .catch(() => setPages([]));
    if (next === "end" && spaces === null)
      api<Named[]>("/docs/spaces")
        .then(setSpaces)
        .catch(() => setSpaces([]));
  }
  const declare = () =>
    run("", {
      commanderId,
      statusPageIds: pageIds,
      statusTitle: title,
      statusMessage: text,
    });
  const commanderPicker = (label: string, hint: string) => (
    <Field label={label} hint={hint}>
      <select
        value={commanderId}
        onChange={(e) => setCommanderId(e.target.value)}
      >
        <option value="">{label === "Commander" ? "Me" : "No Change"}</option>
        {people.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </Field>
  );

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
              Status page: {mi.status.title} ({stateLabel(mi.status.state)})
            </p>
          )}
          {mi.postmortem && (
            <p>
              Postmortem:{" "}
              <a href={docsLink(mi.postmortem.link)}>{mi.postmortem.title}</a>
            </p>
          )}
          <ol className="work-timeline">
            {mi.timeline.map((e, i) => (
              <li key={i}>
                <span className="work-muted">
                  {formatDateTime(e.at)} {e.by}:
                </span>{" "}
                {e.kind === "warning" ? <strong>{e.text}</strong> : e.text}
              </li>
            ))}
          </ol>
        </div>
      )}
      {(view.warnings?.length ?? 0) > 0 && (
        <div className="work-warning" role="alert">
          {view.warnings!.map((w) => (
            <p key={w}>{w}</p>
          ))}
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
          <Field label="Note" hint="Add to the timeline.">
            <textarea
              rows={2}
              maxLength={2000}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          {commanderPicker("New Commander", "Hand over command.")}
          <Button
            onClick={() =>
              run("/notes", {
                text: note,
                commanderId: commanderId === mi.commanderId ? "" : commanderId,
              })
            }
            busy={busy}
          >
            Add to Timeline
          </Button>{" "}
          {mi.status && states.some(([k]) => k === mi.status?.state) && (
            <Button onClick={() => open("status")}>Update Status Page</Button>
          )}{" "}
          <Button onClick={() => open("end")}>End Major Incident</Button>
        </div>
      )}
      {form === "declare" && (
        <div>
          {commanderPicker(
            "Commander",
            "A person who may see this project leads the response.",
          )}
          <Field
            label="Status Pages"
            hint="Opens a public incident on the pages you tick."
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
                  {p.title || p.name}
                </label>
              ))}
              {pages?.length === 0 && (
                <span className="work-muted">No status pages you can use.</span>
              )}
            </div>
          </Field>
          {pageIds.length > 0 && (
            <>
              <Field
                label="Public Title"
                required
                hint="Shown on the status pages. The issue's summary is not used."
              >
                <input
                  maxLength={200}
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </Field>
              <Field label="Public Message" required>
                <textarea
                  rows={2}
                  maxLength={2000}
                  value={text}
                  onChange={(e) => setText(e.target.value)}
                />
              </Field>
            </>
          )}
          <ErrorBox error={error} />
          <Button
            className="primary"
            busy={busy}
            disabled={pageIds.length > 0 && (!title.trim() || !text.trim())}
            onClick={() =>
              pageIds.length > 0 ? setForm("confirm") : declare()
            }
          >
            Declare Major Incident
          </Button>{" "}
          <Button onClick={() => setForm("")}>Cancel</Button>
        </div>
      )}
      {form === "confirm" && (
        <div>
          <p className="work-warning" role="alert">
            This is public. Visitors of {pageIds.map(pageName).join(", ")} will
            see:
          </p>
          <p>
            <strong>{title}</strong>
          </p>
          <p className="work-pre">{text}</p>
          <ErrorBox error={error} />
          <Button className="primary" busy={busy} onClick={declare}>
            Publish and Declare
          </Button>{" "}
          <Button onClick={() => setForm("declare")}>Back</Button>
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
          <Field
            label="Public Update"
            required
            hint="Shown on the status pages."
          >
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
          {mi?.status && states.some(([k]) => k === mi.status?.state) && (
            <Field
              label="Public Resolution Message"
              hint="Shown on the status pages."
            >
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
          {spaceId && (
            <p className="work-warning" role="note">
              Everyone who may read that space will see the whole timeline, with
              every note and who wrote it.
            </p>
          )}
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
