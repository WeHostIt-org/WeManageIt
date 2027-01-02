// Find Duplicates: issues that look like the same one, in groups, each with
// the copy to keep chosen. Cleaning up moves the extra copies to the trash or
// closes them, and can be undone (docs/WORK.md).
import { useEffect, useRef, useState } from "react";
import {
  CircleCheck,
  Equal,
  GitBranch,
  MessageSquare,
  Paperclip,
  TextSearch,
  type LucideIcon,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  duplicateApi,
  type DuplicateGroup,
  type DuplicateIssue,
  type DuplicateKind,
  type Duplicates,
} from "./model";
import { copies, extrasOf, groupId, ticked } from "./duplicateGroups";
import { PersonMark, TypeMark } from "./marks";
import { useWorkProjects } from "./store";
import { IssueKey, StatusBadge } from "./ui";
import "./work.css";

const kinds: Record<DuplicateKind, [string, LucideIcon, string]> = {
  source: ["Same Source", GitBranch, "Imported from the same issue"],
  title: ["Same Title", Equal, "The titles are the same"],
  text: ["Similar Text", TextSearch, "The titles or descriptions are close"],
};

const shownAtOnce = 50;

/** Done is what the last clean-up did, and how to take it back. */
type Done = { text: string; undo: () => Promise<string[]> };

export function FindDuplicates() {
  const projects = (useWorkProjects() ?? []).filter((p) => !p.archivedAt);
  const [project, setProject] = useState("");
  const [found, setFound] = useState<Duplicates | null>(null);
  const [kind, setKind] = useState<DuplicateKind | "">("");
  const [most, setMost] = useState(shownAtOnce);
  // The copy to keep, where it is not the suggested one, and the groups
  // whose tick was turned.
  const [keeps, setKeeps] = useState<Record<string, string>>({});
  const [turned, setTurned] = useState<string[]>([]);
  const [cleaning, setCleaning] = useState<DuplicateGroup[] | null>(null);
  const [done, setDone] = useState<Done | null>(null);
  const [problems, setProblems] = useState<string[]>([]);
  const [error, setError] = useState("");
  const latest = useRef(0);

  async function load() {
    const n = ++latest.current;
    try {
      const d = await duplicateApi.find(project);
      if (n !== latest.current) return;
      setFound(d);
      setError("");
    } catch (e) {
      if (n === latest.current) setError(message(e));
    }
  }
  useEffect(() => {
    setFound(null);
    setMost(shownAtOnce);
    void load();
  }, [project]);

  const groups = found?.groups ?? [];
  const listed = groups.filter((g) => !kind || g.kind === kind);
  const shown = listed.slice(0, most);
  // Only what is on the page is cleaned up.
  const chosen = shown.filter((g) => ticked(g, turned));
  const extra = chosen.reduce((n, g) => n + g.issues.length - 1, 0);
  const keepOf = (g: DuplicateGroup) => {
    const k = keeps[groupId(g)];
    return g.issues.some((x) => x.id === k) ? k : g.keepId;
  };
  const turn = (list: DuplicateGroup[]) => {
    const ids = list.map(groupId);
    setTurned((was) => [
      ...was.filter((x) => !ids.includes(x)),
      ...ids.filter((x) => !was.includes(x)),
    ]);
  };
  async function apart(g: DuplicateGroup) {
    const ids = g.issues.map((x) => x.id);
    setProblems([]);
    try {
      await duplicateApi.not(ids);
      setDone({
        text: "Marked as not duplicates. They are not shown together again.",
        undo: () => duplicateApi.not(ids, true).then(() => []),
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <div className="work-page">
      <nav className="work-dup-path" aria-label="Breadcrumb">
        <a href="#Work filters">Filters</a>
      </nav>
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Find Duplicates"
        description="Issues that look like the same one. Keep one copy of each and clean up the others; nothing is erased, and it can be undone."
      />
      <ErrorBox error={error} />
      <div className="work-toolbar work-dup-tools">
        <fieldset className="segmented" aria-label="Kind of Match">
          {(["", "source", "title", "text"] as const).map((k) => (
            <label key={k}>
              <input
                type="radio"
                name="duplicate-kind"
                checked={kind === k}
                onChange={() => {
                  setKind(k);
                  setMost(shownAtOnce);
                }}
              />
              {k ? kinds[k][0] : "All"}{" "}
              <span className="work-muted">
                {groups.filter((g) => !k || g.kind === k).length}
              </span>
            </label>
          ))}
        </fieldset>
        <Field label="Project">
          <select value={project} onChange={(e) => setProject(e.target.value)}>
            <option value="">All Projects</option>
            {projects.map((p) => (
              <option key={p.id} value={p.key}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <div role="status">
        {done && (
          <div className="work-dup-done">
            <CircleCheck size={18} aria-hidden="true" />
            <span>{done.text}</span>
            <Button
              onClick={async () => {
                const undo = done.undo;
                setDone(null);
                try {
                  setProblems(await undo());
                } catch (e) {
                  setError(message(e));
                }
                await load();
              }}
            >
              Undo
            </Button>
          </div>
        )}
        {problems.length > 0 && (
          <ul className="warn work-dup-problems">
            {problems.slice(0, 10).map((p, i) => (
              <li key={i}>{p}</li>
            ))}
            {problems.length > 10 && <li>And {problems.length - 10} more.</li>}
          </ul>
        )}
      </div>
      {!found ? (
        !error && <LoadingPlaceholder label="Looking for duplicates" />
      ) : listed.length === 0 ? (
        <Empty title={kind || project ? "Nothing Here" : "No Duplicates"}>
          {kind || project
            ? "Nothing matches this filter. Choose All and All Projects to be sure."
            : "No two issues you may see look like the same one."}
        </Empty>
      ) : (
        <>
          <div className="work-dup-act">
            <label className="check">
              <input
                type="checkbox"
                checked={chosen.length === shown.length}
                ref={(el) => {
                  if (el)
                    el.indeterminate =
                      chosen.length > 0 && chosen.length < shown.length;
                }}
                onChange={() =>
                  turn(
                    chosen.length === shown.length
                      ? shown
                      : shown.filter((g) => !ticked(g, turned)),
                  )
                }
              />
              {chosen.length
                ? `${chosen.length} ${chosen.length === 1 ? "group" : "groups"} ticked, ${copies(extra)}`
                : "Tick Every Group"}
            </label>
            <button
              type="button"
              className="primary"
              disabled={!chosen.length}
              onClick={() => setCleaning(chosen)}
            >
              Clean Up Ticked
            </button>
          </div>
          {shown.map((g) => (
            <Group
              key={groupId(g)}
              group={g}
              keep={keepOf(g)}
              on={ticked(g, turned)}
              onTick={() => turn([g])}
              onKeep={(id) => setKeeps({ ...keeps, [groupId(g)]: id })}
              onApart={() => apart(g)}
            />
          ))}
          {listed.length > shown.length && (
            <div className="form-actions">
              <button type="button" onClick={() => setMost(most + shownAtOnce)}>
                Show More
              </button>
              <span className="work-note">
                {shown.length} of {listed.length} groups
              </span>
            </div>
          )}
          {found.truncated && (
            <p className="work-note">
              There is more than one list can hold. Clean these up, or choose a
              project, to see the rest.
            </p>
          )}
        </>
      )}
      {cleaning && (
        <CleanUp
          groups={cleaning}
          keepOf={keepOf}
          onClose={() => setCleaning(null)}
          onDone={(d, left) => {
            setCleaning(null);
            setDone(d);
            setProblems(left);
            void load();
          }}
        />
      )}
    </div>
  );
}

function Group({
  group: g,
  keep,
  on,
  onTick,
  onKeep,
  onApart,
}: {
  group: DuplicateGroup;
  keep: string;
  on: boolean;
  onTick: () => void;
  onKeep: (id: string) => void;
  onApart: () => Promise<void>;
}) {
  const [, Icon, why] = kinds[g.kind];
  const first = g.issues[0];
  return (
    <section className="work-dup" aria-label={first.summary}>
      <header>
        <input
          type="checkbox"
          checked={on}
          onChange={onTick}
          aria-label={`Clean up the copies of ${first.summary}`}
        />
        <Icon size={16} aria-hidden="true" />
        <span className="work-dup-why">
          {why}{" "}
          {g.source &&
            (/^https?:\/\//.test(g.sourceUrl ?? "") ? (
              <a href={g.sourceUrl} target="_blank" rel="noreferrer">
                {g.source}
              </a>
            ) : (
              <strong>{g.source}</strong>
            ))}
        </span>
        <Button onClick={onApart}>Not Duplicates</Button>
      </header>
      <ul>
        {g.issues.map((x) => (
          <Copy
            key={x.id}
            issue={x}
            name={"keep-" + first.id}
            kept={x.id === keep}
            onKeep={() => onKeep(x.id)}
          />
        ))}
      </ul>
    </section>
  );
}

function Copy({
  issue: x,
  name,
  kept,
  onKeep,
}: {
  issue: DuplicateIssue;
  name: string;
  kept: boolean;
  onKeep: () => void;
}) {
  return (
    <li className={kept ? "is-kept" : undefined}>
      <label className="work-dup-keep">
        <input type="radio" name={name} checked={kept} onChange={onKeep} />
        Keep<span className="sr-only"> {x.key}</span>
      </label>
      <TypeMark icon={x.typeIcon} name={x.typeName} />
      <IssueKey issueKey={x.key} />
      <span className="work-dup-name">{x.summary}</span>
      <StatusBadge row={x} />
      <span className="work-dup-count" title="Comments">
        <MessageSquare size={15} aria-hidden="true" />
        {x.comments}
        <span className="sr-only"> comments</span>
      </span>
      <span className="work-dup-count" title="Files">
        <Paperclip size={15} aria-hidden="true" />
        {x.files}
        <span className="sr-only"> files</span>
      </span>
      <span className="work-dup-date" title="Last Change">
        {formatDate(x.updatedAt)}
      </span>
      <PersonMark id={x.assigneeId} name={x.assigneeName} />
    </li>
  );
}

/** CleanUp asks what becomes of the extra copies, then cleans up one group
 * after another: a refusal is listed and the rest goes on. */
function CleanUp({
  groups,
  keepOf,
  onClose,
  onDone,
}: {
  groups: DuplicateGroup[];
  keepOf: (g: DuplicateGroup) => string;
  onClose: () => void;
  onDone: (d: Done | null, problems: string[]) => void;
}) {
  const [how, setHow] = useState<"trash" | "close">("trash");
  const [copy, setCopy] = useState(true);
  const [at, setAt] = useState(-1);
  const stop = useRef(false);
  const extra = groups.flatMap((g) => extrasOf(g, keepOf(g)));
  const children = extra.reduce((n, x) => n + x.children, 0);
  const many = copies(extra.length);
  async function clean() {
    const ids: string[][] = [],
      left: string[] = [];
    let gone = 0;
    for (const [i, g] of groups.entries()) {
      if (stop.current) break;
      setAt(i);
      const keep = keepOf(g);
      try {
        const r = await duplicateApi.clean({
          keepId: keep,
          extraIds: extrasOf(g, keep).map((x) => x.id),
          how,
          copy,
        });
        if (r.ids.length) ids.push(r.ids);
        gone += r.cleaned.length;
        left.push(...r.failed.map((f) => `${f.key}: ${f.message}`));
      } catch (e) {
        left.push(`${g.issues[0].summary}: ${message(e)}`);
      }
    }
    onDone(
      gone
        ? {
            text: `${copies(gone)} ${how === "trash" ? "moved to the trash" : "closed as duplicate"}.`,
            undo: async () => {
              const problems: string[] = [];
              // Last first, so that parents return before what they held.
              for (const list of ids.reverse())
                problems.push(
                  ...(await duplicateApi.undo(list.reverse())).problems,
                );
              return problems;
            },
          }
        : null,
      left,
    );
  }
  const option = (value: "trash" | "close", label: string, text: string) => (
    <label className="work-dup-option">
      <input
        type="radio"
        name="clean-up-how"
        checked={how === value}
        disabled={at >= 0}
        onChange={() => setHow(value)}
      />
      <span>
        <strong>{label}</strong>
        {text}
      </span>
    </label>
  );
  return (
    <Modal
      title={`Clean Up ${many.replace("extra cop", "Extra Cop")}?`}
      onClose={() => (at >= 0 ? (stop.current = true) : onClose())}
      unsaved={() => false}
    >
      <p>
        {groups.length === 1
          ? "The copy you chose stays."
          : `In each of the ${groups.length} groups, the copy you chose stays.`}
      </p>
      <fieldset className="work-dup-options">
        <legend>Extra Copies</legend>
        {option(
          "trash",
          "Move to Trash",
          "Hidden everywhere. People with Delete Issues can restore them.",
        )}
        {option(
          "close",
          "Close as Duplicate",
          "Stay in Work as done, linked to the copy that is kept.",
        )}
      </fieldset>
      <label className="work-dup-option">
        <input
          type="checkbox"
          checked={copy}
          disabled={at >= 0}
          onChange={(e) => setCopy(e.target.checked)}
        />
        <span>
          <strong>Bring Over What Is Missing</strong>
          Comments, files, links and watchers that only an extra copy has go to
          the copy that is kept. The comments become internal.
        </span>
      </label>
      {children > 0 && (
        <p className="work-note">
          {children === 1 ? "1 child issue" : `${children} child issues`} of the
          extra copies {children === 1 ? "moves" : "move"} to the copy that is
          kept.
        </p>
      )}
      <details>
        <summary>
          Show the {extra.length === 1 ? "Issue" : `${extra.length} Issues`}
        </summary>
        <ul className="work-dup-into">
          {groups.map((g) => {
            const keep = keepOf(g);
            return (
              <li key={groupId(g)}>
                <span className="mono">
                  {extrasOf(g, keep)
                    .map((x) => x.key)
                    .join(", ")}
                </span>{" "}
                into{" "}
                <span className="mono">
                  {g.issues.find((x) => x.id === keep)?.key}
                </span>
              </li>
            );
          })}
        </ul>
      </details>
      <p className="work-note" role="status">
        {at >= 0 && `Cleaning up group ${at + 1} of ${groups.length}.`}
      </p>
      <div className="form-actions">
        <button
          type="button"
          onClick={() => (at >= 0 ? (stop.current = true) : onClose())}
        >
          {at >= 0 ? "Stop" : "Cancel"}
        </button>
        <Button className="primary" onClick={clean} busyLabel="Cleaning Up…">
          {how === "trash" ? "Move to Trash" : "Close as Duplicate"}
        </Button>
      </div>
    </Modal>
  );
}
