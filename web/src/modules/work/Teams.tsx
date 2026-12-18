// Teams and absences (WK7, Work Settings): who plans together, their hours
// a week, the time they are away, and each team's capacity.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  addDays,
  isoDate,
  planApi,
  workApi,
  type Absence,
  type Principal,
  type Team,
  type TeamCapacity,
} from "./model";
import "./work.css";
import { CapacityTable } from "./Plans";

function TeamEditor({
  team,
  onSaved,
  onClose,
}: {
  team: Partial<Team>;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [t, setT] = useState<Partial<Team>>({ members: [], ...team });
  const [people, setPeople] = useState<Principal[]>([]);
  const [pick, setPick] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .principals()
      .then((r) => setPeople(r.people))
      .catch(() => {});
  }, []);
  const members = t.members ?? [];
  return (
    <Modal title={team.id ? "Edit Team" : "Add Team"} onClose={onClose}>
      <Field label="Name" required>
        <input
          value={t.name ?? ""}
          maxLength={120}
          onChange={(e) => setT({ ...t, name: e.target.value })}
        />
      </Field>
      <Field label="Description">
        <textarea
          value={t.description ?? ""}
          maxLength={2000}
          onChange={(e) => setT({ ...t, description: e.target.value })}
        />
      </Field>
      <fieldset className="work-checks">
        <legend>Members and Hours a Week</legend>
        {members.length === 0 && <p className="work-note">No members yet.</p>}
        {members.map((m, n) => (
          <div key={m.userId} className="work-filters">
            <Field label={m.name}>
              <input
                type="number"
                min={0}
                max={80}
                value={m.hoursPerWeek}
                onChange={(e) =>
                  setT({
                    ...t,
                    members: members.map((x, k) =>
                      k === n
                        ? { ...x, hoursPerWeek: Number(e.target.value) }
                        : x,
                    ),
                  })
                }
              />
            </Field>
            <button
              type="button"
              onClick={() =>
                setT({ ...t, members: members.filter((_, k) => k !== n) })
              }
            >
              Remove {m.name}
            </button>
          </div>
        ))}
        <div className="work-filters">
          <Field label="Add Member">
            <select value={pick} onChange={(e) => setPick(e.target.value)}>
              <option value="">Choose a Person</option>
              {people
                .filter((p) => !members.some((m) => m.userId === p.id))
                .map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
            </select>
          </Field>
          <Button
            disabled={!pick}
            onClick={() => {
              const p = people.find((x) => x.id === pick);
              if (!p) return;
              setT({
                ...t,
                members: [
                  ...members,
                  { userId: p.id, name: p.name, hoursPerWeek: 40 },
                ],
              });
              setPick("");
            }}
          >
            Add Member
          </Button>
        </div>
      </fieldset>
      {team.id && (
        <label className="check">
          <input
            type="checkbox"
            checked={!!t.archived}
            onChange={(e) => setT({ ...t, archived: e.target.checked })}
          />
          Archived
        </label>
      )}
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!t.name?.trim()}
          onClick={async () => {
            setError("");
            try {
              await planApi.saveTeam(t);
              onSaved();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save Team
        </Button>
      </div>
    </Modal>
  );
}

/** TeamsPanel lists teams and their capacity; administrators change them. */
export function TeamsPanel({ admin }: { admin: boolean }) {
  const [teams, setTeams] = useState<Team[] | null>(null);
  const [editing, setEditing] = useState<Partial<Team> | null>(null);
  const [capacity, setCapacity] = useState<TeamCapacity | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    planApi
      .teams(true)
      .then(setTeams)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  return (
    <Panel
      title="Teams"
      meta={teams ? String(teams.length) : undefined}
      action={admin && <Button onClick={() => setEditing({})}>Add Team</Button>}
    >
      <p className="help-text">
        Teams plan together: plans show their capacity, from each member&apos;s
        hours a week less their absences, against the open work assigned to
        them.
      </p>
      <ErrorBox error={error} />
      {!teams ? (
        <LoadingPlaceholder label="Loading teams" />
      ) : teams.length === 0 ? (
        <p className="work-note">No teams yet.</p>
      ) : (
        <ul className="work-list">
          {teams.map((t) => (
            <li key={t.id}>
              <span>
                <strong>{t.name}</strong>{" "}
                <span className="work-muted">
                  {t.members.length} members
                  {t.archived && " · archived"}
                </span>
              </span>
              <Button
                onClick={() => {
                  const from = isoDate(new Date());
                  planApi
                    .capacity(t.id, from, addDays(from, 13))
                    .then(setCapacity)
                    .catch((e) => setError(message(e)));
                }}
              >
                Capacity
              </Button>
              {admin && <Button onClick={() => setEditing(t)}>Edit</Button>}
            </li>
          ))}
        </ul>
      )}
      {capacity && <CapacityTable c={capacity} />}
      {editing && (
        <TeamEditor
          team={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

/** AbsencesPanel lists time off; people add their own, administrators
 * anyone's. */
export function AbsencesPanel({ admin }: { admin: boolean }) {
  const today = isoDate(new Date());
  const [me, setMe] = useState("");
  const [list, setList] = useState<Absence[] | null>(null);
  const [people, setPeople] = useState<Principal[]>([]);
  const [form, setForm] = useState({
    userId: "",
    from: today,
    to: today,
    note: "",
  });
  const [said, setSaid] = useState("");
  const [error, setError] = useState("");
  const load = () =>
    planApi
      .absences(addDays(today, -30), addDays(today, 330))
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    api<{ id: string }>("/me")
      .then((u) => {
        setMe(u.id);
        setForm((f) => ({ ...f, userId: f.userId || u.id }));
      })
      .catch(() => {});
    if (admin)
      workApi
        .principals()
        .then((r) => setPeople(r.people))
        .catch(() => {});
  }, []);
  return (
    <Panel title="Absences" meta={list ? String(list.length) : undefined}>
      <p className="help-text">
        Time away lowers capacity on plans. Notes are shown only to the person
        and to administrators.
      </p>
      <div className="work-filters">
        {admin && (
          <Field label="Person">
            <select
              value={form.userId}
              onChange={(e) => setForm({ ...form, userId: e.target.value })}
            >
              <option value={me}>Me</option>
              {people
                .filter((p) => p.id !== me)
                .map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
            </select>
          </Field>
        )}
        <Field label="From">
          <input
            type="date"
            value={form.from}
            onChange={(e) => setForm({ ...form, from: e.target.value })}
          />
        </Field>
        <Field label="To">
          <input
            type="date"
            value={form.to}
            min={form.from}
            onChange={(e) => setForm({ ...form, to: e.target.value })}
          />
        </Field>
        <Field label="Note">
          <input
            value={form.note}
            maxLength={200}
            onChange={(e) => setForm({ ...form, note: e.target.value })}
          />
        </Field>
        <Button
          onClick={async () => {
            setError("");
            try {
              await planApi.addAbsence(form);
              setSaid("Added the absence.");
              setForm({ ...form, note: "" });
              void load();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Add Absence
        </Button>
      </div>
      {said && <p role="status">{said}</p>}
      <ErrorBox error={error} />
      {!list ? (
        <LoadingPlaceholder label="Loading absences" />
      ) : list.length === 0 ? (
        <p className="work-note">No absences recorded.</p>
      ) : (
        <ul className="work-list">
          {list.map((a) => (
            <li key={a.id}>
              <span>
                <strong>{a.userName}</strong>{" "}
                <span className="work-muted">
                  {a.from === a.to ? a.from : `${a.from} to ${a.to}`}
                  {a.note && ` · ${a.note}`}
                </span>
              </span>
              {(a.mine || admin) && (
                <Button
                  onClick={async () => {
                    try {
                      await planApi.removeAbsence(a.id);
                      void load();
                    } catch (e) {
                      setError(message(e));
                    }
                  }}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
