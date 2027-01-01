// Sections: which workspaces and pages a person sees. SectionsPreferences
// is the person's own Show or Hide for each (Your Account);
// SectionPolicies is the administrator's master control (Identity &
// Access): Always Shown, Always Hidden or User's Choice for the instance,
// a group or a person. Both read the catalogue from lib/sections.ts.
// Hiding is a preference, not a permission.
import { Fragment, useEffect, useMemo, useState } from "react";
import { EyeOff, Lock, PanelLeftClose } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  isOptional,
  lockOf,
  lockReason,
  offeredPages,
  saveSections,
  sectionCatalogue,
  useSectionView,
  visible,
  withSection,
  type SectionMode,
  type SectionPolicy,
  type SectionView,
} from "../../lib/sections";
import {
  areaTitle,
  copyTitle,
  navTitle,
  type Page,
} from "../../lib/workspaces";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { HelpTip } from "../../components/HelpTip";
import { SectionFilter } from "../../components/SectionFilter";
import { filterSections } from "../../lib/sectionFilter";

type Choices = { hidden: string[]; added: string[] };

// A tab's name as its own workspace's sidebar shows it.
const entryTitle = (p: { page: Page; copy?: boolean }) =>
  p.copy ? copyTitle(p.page) : navTitle(p.page);

// The catalogue for the pages this person's navigation offers; every page
// when App has not said (Settings opened before the app drew).
function useCatalogue() {
  return useMemo(() => {
    const pages = offeredPages();
    return sectionCatalogue(pages.length ? pages : undefined);
  }, []);
}

// SectionSwitch is one Show or Hide switch, locked when an administrator
// decided.
function SectionSwitch({
  label,
  shown,
  locked,
  onChange,
}: {
  label: string;
  shown: boolean;
  locked?: string;
  onChange: (shown: boolean) => void;
}) {
  return (
    <label className={"section-switch" + (locked ? " locked" : "")}>
      <input
        type="checkbox"
        role="switch"
        checked={shown}
        disabled={!!locked}
        aria-describedby={undefined}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className="section-name">{label}</span>
      <span className="section-state">
        {locked && <Lock size={14} aria-hidden="true" />}
        {shown ? "Shown" : "Hidden"}
      </span>
      {locked && <span className="section-lock muted">{locked}</span>}
    </label>
  );
}

/** SectionsPreferences is the person's own sections, saved as they
 * switch. */
export function SectionsPreferences() {
  const view = useSectionView();
  const catalogue = useCatalogue();
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [undo, setUndo] = useState<Choices | null>(null);
  useSettingsCard("sections", ["api:/me/sections"], () => {}, false);
  const choices: Choices = { hidden: view.hidden, added: view.added ?? [] };
  async function save(next: Choices, note: string, previous?: Choices) {
    setError("");
    try {
      await saveSections({ ...next, sidebarCollapsed: view.sidebarCollapsed });
      setStatus(note);
      setUndo(previous ?? null);
    } catch (e) {
      setError(message(e));
    }
  }
  function toggle(key: string, name: string, show: boolean) {
    void save(
      withSection(view, key, show),
      (show ? "Showing " : "Hidden: ") + name + ".",
      choices,
    );
  }
  const lockText = (key: string) => {
    const l = lockOf(view, key);
    return l ? lockReason(l) : undefined;
  };
  // A tab that is off until it is turned on is not a hidden section.
  const hiddenNow = catalogue.some(
    (e) =>
      !visible(view, e.key) ||
      e.pages.some((p) => !isOptional(p.key) && !visible(view, p.key)),
  );
  return (
    <section className="panel sections-settings" aria-labelledby="sections">
      <h3 id="sections">
        <EyeOff size={20} aria-hidden="true" />
        Sections
      </h3>
      <HelpTip doc="settings.sections" className="muted">
        Hidden workspaces and pages leave the sidebar, search, widgets and
        notifications. Critical alerts sent to you still arrive. Links to a
        hidden page still open it.
      </HelpTip>
      <ErrorBox error={error} />
      <div className="sections-actions">
        <span className="muted" role="status">
          {status}
        </span>
        {undo && (
          <button
            type="button"
            onClick={() => void save(undo, "Undone.", undefined)}
          >
            Undo
          </button>
        )}
        <button
          type="button"
          disabled={!view.hidden.length}
          onClick={() =>
            void save(
              { ...choices, hidden: [] },
              "Every section you hid is shown again.",
              choices,
            )
          }
        >
          Show All Sections
        </button>
      </div>
      {!hiddenNow && <p className="muted">Nothing is hidden.</p>}
      <div className="sections-list">
        {catalogue.map((e) => {
          const wsShown = visible(view, e.key);
          return (
            <fieldset key={e.key} className="sections-workspace">
              <legend>
                <SectionSwitch
                  label={areaTitle(e.area)}
                  shown={wsShown}
                  locked={lockText(e.key)}
                  onChange={(show) => toggle(e.key, areaTitle(e.area), show)}
                />
              </legend>
              {wsShown && (
                <div className="sections-pages">
                  {[false, true].map((copies) => {
                    const pages = e.pages.filter((p) => !!p.copy === copies);
                    return (
                      <Fragment key={String(copies)}>
                        {copies && pages.length > 0 && (
                          <p className="sections-related">
                            Related Activity: this workspace's part of pages
                            that live in another
                          </p>
                        )}
                        {pages.map((p) => {
                          const name = entryTitle(p);
                          return (
                            <SectionSwitch
                              key={p.key}
                              label={name}
                              shown={visible(view, p.key)}
                              locked={lockText(p.key)}
                              onChange={(show) => toggle(p.key, name, show)}
                            />
                          );
                        })}
                      </Fragment>
                    );
                  })}
                </div>
              )}
            </fieldset>
          );
        })}
      </div>
      <HelpTip doc="settings.sections" className="muted">
        <PanelLeftClose size={14} aria-hidden="true" /> The button at the top
        left collapses the sidebar to icons on every page.
      </HelpTip>
    </section>
  );
}

export type Target = { scope: "instance" | "group" | "user"; id: string };

/** AppliesTo picks who an administrator setting is for: everyone, a group
 * or a person, each with how many settings it has. Sections and default
 * favourites share it. */
export function AppliesTo({
  target,
  groups,
  people,
  counts,
  onChange,
}: {
  target: Target;
  groups: { id: string; name: string }[];
  people: { id: string; username: string }[];
  counts: (scope: string, id: string) => number;
  onChange: (t: Target) => void;
}) {
  const setNote = (n: number) => (n ? ` (${n} Set)` : "");
  return (
    <Field label="Applies To">
      <select
        value={target.scope + ":" + target.id}
        onChange={(e) => {
          const [scope, id] = e.target.value.split(/:(.*)/s);
          onChange({ scope: scope as Target["scope"], id: id ?? "" });
        }}
      >
        <option value="instance:">
          Everyone (Instance Default){setNote(counts("instance", ""))}
        </option>
        {groups.length > 0 && (
          <optgroup label="Groups">
            {groups.map((g) => (
              <option key={g.id} value={"group:" + g.id}>
                {g.name}
                {setNote(counts("group", g.id))}
              </option>
            ))}
          </optgroup>
        )}
        <optgroup label="People">
          {people.map((u) => (
            <option key={u.id} value={"user:" + u.id}>
              {u.username}
              {setNote(counts("user", u.id))}
            </option>
          ))}
        </optgroup>
      </select>
    </Field>
  );
}

const modeNames: [SectionMode, string][] = [
  ["choice", "User's Choice"],
  ["shown", "Always Shown"],
  ["hidden", "Always Hidden"],
];

/** SectionPolicies is the administrator's master control over sections,
 * for the instance, a group or a person. */
export function SectionPolicies({
  people,
}: {
  people: { id: string; username: string }[];
}) {
  const catalogue = useMemo(() => sectionCatalogue(), []);
  const [policies, setPolicies] = useState<SectionPolicy[] | null>(null);
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [target, setTarget] = useState<Target>({ scope: "instance", id: "" });
  const [form, setForm] = useState<Record<string, SectionMode>>({});
  const [effective, setEffective] = useState<SectionView | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [filter, setFilter] = useState({
    query: "",
    workspace: "",
    only: false,
  });
  const sections = useMemo(
    () =>
      catalogue.map((e) => ({
        key: e.key,
        title: areaTitle(e.area),
        pages: e.pages.map((p) => ({
          key: p.key,
          title: entryTitle(p),
        })),
      })),
    [catalogue],
  );
  const saved = useMemo(() => {
    const out: Record<string, SectionMode> = {};
    for (const p of policies ?? [])
      if (p.scope === target.scope && (p.scopeId ?? "") === target.id)
        out[p.section] = p.mode;
    return out;
  }, [policies, target]);
  const changed = Object.keys(form).filter(
    (k) => (form[k] ?? "choice") !== (saved[k] ?? "choice"),
  );
  async function load() {
    const [p, g] = await Promise.all([
      api<{ policies: SectionPolicy[] }>("/sections/policies"),
      api<{ id: string; name: string }[]>("/iam/groups").catch(() => []),
    ]);
    setPolicies(p.policies ?? []);
    setGroups(g.map(({ id, name }) => ({ id, name })));
  }
  useEffect(() => {
    void load().catch((e) => setError(message(e)));
  }, []);
  useEffect(() => setForm(saved), [saved]);
  // For a person, what they see now, with every level applied.
  useEffect(() => {
    setEffective(null);
    if (target.scope !== "user" || !target.id) return;
    void api<SectionView>("/sections/people/" + target.id)
      .then(setEffective)
      .catch(() => {});
  }, [target, policies]);
  async function save() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const modes: Record<string, SectionMode> = {};
      for (const k of changed) modes[k] = form[k] ?? "choice";
      const p = await api<{ policies: SectionPolicy[] }>(
        "/sections/policies",
        "PUT",
        { scope: target.scope, scopeId: target.id, modes },
      );
      setPolicies(p.policies ?? []);
      setNotice("Saved.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const counts = (scope: string, id: string) =>
    (policies ?? []).filter((p) => p.scope === scope && p.scopeId === id)
      .length;
  const pick = (
    <AppliesTo
      target={target}
      groups={groups}
      people={people}
      counts={counts}
      onChange={(t) => {
        setTarget(t);
        setNotice("");
      }}
    />
  );
  // Set here, saved or not: a row being changed stays while it is changed.
  const isSet = (key: string) =>
    (form[key] ?? "choice") !== "choice" || changed.includes(key);
  const shown = filterSections(
    sections,
    filter.query,
    filter.workspace,
    filter.only ? isSet : undefined,
  );
  // A page is named with its workspace: several workspaces have a page of
  // the same name.
  const row = (key: string, label: string, workspace?: string) => {
    const value = form[key] ?? "choice";
    const sees = effective ? visible(effective, key) : undefined;
    const lock = effective ? lockOf(effective, key) : undefined;
    return (
      <tr
        key={key}
        className={workspace ? "section-page-row" : "section-ws-row"}
      >
        <th scope="row">
          {label}
          <small className="section-in">
            {workspace ? "In " + workspace : "Whole workspace"}
          </small>
        </th>
        <td>
          <select
            aria-label={workspace ? `${label} in ${workspace}` : label}
            value={value}
            onChange={(e) =>
              setForm({ ...form, [key]: e.target.value as SectionMode })
            }
          >
            {modeNames.map(([m, name]) => (
              <option key={m} value={m}>
                {name}
              </option>
            ))}
          </select>
        </td>
        {effective && (
          <td className="muted">
            {sees ? "Sees it" : "Does not see it"}
            {lock && lock.source !== "user" && (
              <>
                {" · "}
                {lockReason(lock)
                  .replace(" for you", "")
                  .replace("your group", "group")
                  .replace("your groups", "groups")}
              </>
            )}
          </td>
        )}
      </tr>
    );
  };
  return (
    <section className="panel sections-policies" aria-labelledby="policies">
      <h3 id="policies">
        <Lock size={20} aria-hidden="true" />
        Sections
      </h3>
      <HelpTip doc="settings.sections" className="muted">
        A person's setting beats their groups', which beat the instance's. When
        groups disagree, Always Shown wins. Hiding is not a permission: links
        and the API still work for people who have access.
      </HelpTip>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {pick}
      <SectionFilter
        {...filter}
        workspaces={sections}
        onlyLabel="Only what is set"
        shown={shown.reduce((n, e) => n + 1 + e.pages.length, 0)}
        onChange={(next) => setFilter({ ...filter, ...next })}
      />
      {policies === null ? (
        <p className="muted">Loading…</p>
      ) : (
        <TableWrap label="Sections">
          <table className="sections-table">
            <thead>
              <tr>
                <th scope="col">Section</th>
                <th scope="col">Setting</th>
                {effective && <th scope="col">Result</th>}
              </tr>
            </thead>
            <tbody>
              {shown.map((e) => (
                <Fragment key={e.key}>
                  {row(e.key, e.title)}
                  {e.pages.map((p) => row(p.key, p.title, e.title))}
                </Fragment>
              ))}
              {shown.length === 0 && (
                <tr>
                  <td colSpan={effective ? 3 : 2}>No section matches.</td>
                </tr>
              )}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="sections-actions">
        <button
          className="primary"
          type="button"
          disabled={busy || changed.length === 0}
          onClick={() => void save()}
        >
          Save Sections
        </button>
        {changed.length > 0 && (
          <span className="muted">{changed.length} changed</span>
        )}
      </div>
    </section>
  );
}
