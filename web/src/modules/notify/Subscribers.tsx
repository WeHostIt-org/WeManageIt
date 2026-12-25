import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useMemo, useRef, useState } from "react";
import { Plus, Send, X } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { setLeaveGuard } from "../../lib/leave-guard";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { AddContact, Verify } from "../incidents/Manage";
import { type ContactMethod } from "../incidents/model";
import {
  AddRow,
  LevelDigestHeader,
  PreferenceLine,
  QuietHoursField,
} from "./MyNotifications";
import { CellStack } from "../../components/StackedCell";
import { ReachesNow } from "./AudiencePreview";
import {
  digestLabels,
  formats,
  formatsOf,
  levelLabels,
  newRow,
  samePreferences,
  type Preferences,
  type PreferenceRow,
} from "./myModel";
import { kindLabel, when } from "./routesModel";
import {
  audienceKindName,
  audienceKinds,
  audienceProblem,
  contactsText,
  deliveryStateLabel,
  deliveryTone,
  followsText,
  matches,
  refFor,
  subscriberKind,
  subscriberState,
  usedBy,
  type AudienceKind,
  type AudienceRef,
  type FullAudience,
  type RouteUse,
  type Subscriber,
  type SubscriberDelivery,
  type SubscriberSummary,
  type Unsubscribe,
} from "./subscribersModel";
import "./notify.css";
import { currentEdition, serves } from "../../lib/edition";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// Subscribers is the Notifications workspace's people page
// (docs/NOTIFICATIONS.md#subscribers): People (people with accounts and
// external subscribers) and Audiences, and each subscriber's own page.

type Hash = { tab: string; subscriber: string; sub: string };
function fromHash(): Hash {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return {
    tab: q.get("tab") ?? "",
    subscriber: q.get("subscriber") ?? "",
    sub: q.get("view") ?? "",
  };
}
export function subscriberHref(id: string, view = "") {
  return `#Subscribers?subscriber=${encodeURIComponent(id)}${view ? "&view=" + view : ""}`;
}
const clock = (at: string) => when(at);

export function Subscribers({ user }: { user: User }) {
  const [hash, setHash] = useState(fromHash);
  useEffect(() => {
    const on = () => setHash(fromHash());
    addEventListener("hashchange", on);
    addEventListener("popstate", on);
    return () => {
      removeEventListener("hashchange", on);
      removeEventListener("popstate", on);
    };
  }, []);
  if (hash.subscriber)
    return (
      <SubscriberPage
        key={hash.subscriber}
        id={hash.subscriber}
        view={hash.sub}
        user={user}
      />
    );
  return <SubscriberList user={user} tab={hash.tab} />;
}

// ---- list ------------------------------------------------------------------

function SubscriberList({ user, tab }: { user: User; tab: string }) {
  const admin = user.role === "admin";
  const active = tab === "audiences" ? "audiences" : "people";
  const [counts, setCounts] = useState<{ people?: number; audiences?: number }>(
    {},
  );
  const [adding, setAdding] = useState(false);
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Subscribers"
        actions={
          admin && (
            <button className="primary" onClick={() => setAdding(true)}>
              <Plus size={17} />
              {active === "people" ? "Add External Subscriber" : "Add Audience"}
            </button>
          )
        }
      />
      <Tabs
        label="Subscribers"
        tabs={[
          { id: "people", label: "People", badge: counts.people },
          { id: "audiences", label: "Audiences", badge: counts.audiences },
        ]}
        active={active}
        onChange={(id) =>
          (location.hash =
            id === "people" ? "#Subscribers" : "#Subscribers?tab=audiences")
        }
      >
        {active === "people" ? (
          <PeopleTab
            admin={admin}
            adding={adding}
            onAdded={() => setAdding(false)}
            onCount={(n) => setCounts((c) => ({ ...c, people: n }))}
          />
        ) : (
          <AudiencesTab
            admin={admin}
            adding={adding}
            onAdded={() => setAdding(false)}
            onCount={(n) => setCounts((c) => ({ ...c, audiences: n }))}
          />
        )}
      </Tabs>
    </div>
  );
}

function PeopleTab({
  admin,
  adding,
  onAdded,
  onCount,
}: {
  admin: boolean;
  adding: boolean;
  onAdded: () => void;
  onCount: (n: number) => void;
}) {
  const [list, setList] = useState<Subscriber[] | null>(null),
    [sums, setSums] = useState<Record<string, SubscriberSummary>>({}),
    [text, setText] = useState(""),
    [kind, setKind] = useState<"" | "user" | "external">(""),
    [trash, setTrash] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [l, s] = await Promise.all([
        api<Subscriber[]>("/notify/subscribers" + (trash ? "?trash=1" : "")),
        api<Record<string, SubscriberSummary>>("/notify/subscriber-summaries"),
      ]);
      setList(l);
      setSums(s);
      if (!trash) onCount(l.length);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setList(null);
    void load();
  }, [trash]);
  const shown = (list ?? []).filter((s) => matches(s, text, kind));
  async function restore(s: Subscriber) {
    try {
      await api(`/notify/subscribers/${s.id}/restore`, "POST");
      setNotice(`${s.name} is restored.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="toolbar notify-filters">
        <label>
          Search{" "}
          <input
            type="search"
            placeholder="Search by name or reference"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </label>
        <label>
          Kind{" "}
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as typeof kind)}
          >
            <option value="">All Kinds</option>
            <option value="user">People</option>
            <option value="external">External</option>
          </select>
        </label>
        <label>
          State{" "}
          <select
            value={trash ? "trash" : "active"}
            onChange={(e) => setTrash(e.target.value === "trash")}
          >
            <option value="active">Active</option>
            <option value="trash">In Trash</option>
          </select>
        </label>
        <span className="muted notify-count">
          {list
            ? `${shown.length} ${shown.length === 1 ? "subscriber" : "subscribers"}`
            : ""}
        </span>
      </div>
      <Panel title={trash ? "Trash" : "People"} flush>
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : shown.length === 0 ? (
          <p className="notify-pad">
            {trash
              ? "Trash is empty."
              : list.length === 0
                ? "No subscribers yet."
                : "No subscribers match the filters."}
          </p>
        ) : (
          <TableWrap>
            <table className="notify-table notify-rows" aria-label="People">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Contact Methods</th>
                  <th>Quiet Hours</th>
                  <th>Audiences</th>
                  <th>State</th>
                  {trash && admin && (
                    <th>
                      <span className="notify-sr">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => {
                  const sum = sums[s.id];
                  const st = subscriberState(s, sum, clock);
                  return (
                    <tr key={s.id}>
                      <td>
                        <CellStack
                          primary={
                            <a
                              className="notify-name"
                              href={subscriberHref(s.id)}
                            >
                              {s.name || "Unnamed"}
                            </a>
                          }
                          lines={[
                            { label: "Kind", value: subscriberKind(s) },
                            { label: "Reference", value: s.reference },
                          ]}
                        />
                      </td>
                      <td>{contactsText(s, sum)}</td>
                      <td className={sum?.quietHours ? "" : "muted"}>
                        {sum?.quietHours || "None"}
                      </td>
                      <td className="muted">
                        {sum?.audiences.length ? sum.audiences.join(", ") : "—"}
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                      </td>
                      {trash && admin && (
                        <td>
                          <Button
                            busyLabel="Restoring…"
                            className="small"
                            onClick={() => restore(s)}
                          >
                            Restore
                          </Button>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {adding && (
        <SubscriberDialog
          onClose={onAdded}
          onSaved={(s) => {
            onAdded();
            location.hash = subscriberHref(s.id);
          }}
        />
      )}
    </>
  );
}

// SubscriberDialog adds an external subscriber, or edits one's details.
function SubscriberDialog({
  current,
  onClose,
  onSaved,
}: {
  current?: Subscriber;
  onClose: () => void;
  onSaved: (s: Subscriber) => void;
}) {
  const [name, setName] = useState(current?.name ?? ""),
    [reference, setReference] = useState(current?.reference ?? ""),
    [locale, setLocale] = useState(current?.locale ?? ""),
    [timezone, setTimezone] = useState(current?.timezone ?? ""),
    [lists, setLists] = useState<FullAudience[]>([]),
    [chosen, setChosen] = useState<string[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    if (current) return;
    api<FullAudience[]>("/notify/audiences")
      .then((l) => setLists(l.filter((a) => a.kind === "list")))
      .catch(() => setLists([]));
  }, []);
  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        reference,
        locale,
        timezone,
        version: current?.version ?? 0,
      };
      const s = current
        ? await api<Subscriber>(
            `/notify/subscribers/${current.id}`,
            "PUT",
            body,
          )
        : await api<Subscriber>("/notify/subscribers", "POST", body);
      for (const id of chosen) {
        const a = await api<FullAudience>(`/notify/audiences/${id}`);
        await api(`/notify/audiences/${id}`, "PUT", {
          name: a.name,
          description: a.description,
          kind: a.kind,
          ref: a.ref,
          members: [...a.members, s.id],
          version: a.version,
        });
      }
      onSaved(s);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const free = lists.filter((a) => !chosen.includes(a.id));
  return (
    <Modal
      title={current ? "Edit External Subscriber" : "Add External Subscriber"}
      onClose={onClose}
    >
      <form className="notify-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="notify"
          label="Reference"
          hint="Optional. Your own ID for them, such as a customer number. Search finds it."
        >
          <input
            maxLength={200}
            value={reference}
            onChange={(e) => setReference(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="notify"
          label="Language"
          hint="Optional. A language tag such as en-GB, kept with the subscriber."
        >
          <input
            maxLength={20}
            value={locale}
            onChange={(e) => setLocale(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="notify"
          label="Time Zone"
          hint="For their quiet hours and daily digests. Default UTC."
        >
          <input
            maxLength={64}
            placeholder="Europe/Amsterdam"
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
          />
        </Field>
        {!current && (
          <Field label="Audiences" hint="Lists to add them to.">
            <div className="notify-chipline">
              <span className="chips">
                {chosen.map((id) => (
                  <span className="update-chip" key={id}>
                    List · {lists.find((a) => a.id === id)?.name}{" "}
                    <button
                      type="button"
                      className="icon-button"
                      aria-label="Remove"
                      onClick={() => setChosen(chosen.filter((x) => x !== id))}
                    >
                      <X size={12} />
                    </button>
                  </span>
                ))}
              </span>
              {free.length > 0 && (
                <select
                  aria-label="Add to list"
                  value=""
                  onChange={(e) =>
                    e.target.value && setChosen([...chosen, e.target.value])
                  }
                >
                  <option value="">+ Add To List</option>
                  {free.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              )}
            </div>
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {current ? "Save" : "Add Subscriber"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ---- audiences ---------------------------------------------------------------

function AudiencesTab({
  admin,
  adding,
  onAdded,
  onCount,
}: {
  admin: boolean;
  adding: boolean;
  onAdded: () => void;
  onCount: (n: number) => void;
}) {
  const [list, setList] = useState<FullAudience[] | null>(null),
    [routes, setRoutes] = useState<RouteUse[]>([]),
    [text, setText] = useState(""),
    [kind, setKind] = useState(""),
    [trash, setTrash] = useState(false),
    [editing, setEditing] = useState<FullAudience | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const l = await api<FullAudience[]>(
        "/notify/audiences" + (trash ? "?trash=1" : ""),
      );
      setList(l);
      if (!trash) onCount(l.length);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setList(null);
    void load();
  }, [trash]);
  useEffect(() => {
    api<RouteUse[]>("/notify/routes")
      .then(setRoutes)
      .catch(() => setRoutes([]));
  }, []);
  const shown = (list ?? []).filter(
    (a) =>
      (!kind || a.kind === kind) &&
      (!text.trim() ||
        a.name.toLowerCase().includes(text.trim().toLowerCase())),
  );
  async function restore(a: FullAudience) {
    try {
      await api(`/notify/audiences/${a.id}/restore`, "POST");
      setNotice(`${a.name} is restored.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="toolbar notify-filters">
        <label>
          Search{" "}
          <input
            type="search"
            placeholder="Search audiences"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </label>
        <label>
          Kind{" "}
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">All Kinds</option>
            {audienceKinds.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        </label>
        <label>
          State{" "}
          <select
            value={trash ? "trash" : "active"}
            onChange={(e) => setTrash(e.target.value === "trash")}
          >
            <option value="active">Active</option>
            <option value="trash">In Trash</option>
          </select>
        </label>
      </div>
      <Panel title={trash ? "Trash" : "Audiences"} flush>
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : shown.length === 0 ? (
          <p className="notify-pad">
            {trash
              ? "Trash is empty."
              : list.length === 0
                ? "No audiences yet."
                : "No audiences match the filters."}
          </p>
        ) : (
          <TableWrap>
            <table className="notify-table notify-rows" aria-label="Audiences">
              <thead>
                <tr>
                  <th>Audience</th>
                  <th>Kind</th>
                  <th>Follows</th>
                  <th>Reaches Now</th>
                  <th>Used By</th>
                  {trash && admin && (
                    <th>
                      <span className="notify-sr">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {shown.map((a) => {
                  const users = usedBy(a.id, routes);
                  return (
                    <tr key={a.id}>
                      <td>
                        {admin && !trash ? (
                          <button
                            type="button"
                            className="link-button notify-name"
                            onClick={() => setEditing(a)}
                          >
                            {a.name}
                          </button>
                        ) : (
                          <strong>{a.name}</strong>
                        )}
                        {a.description && (
                          <div className="muted notify-small">
                            {a.description}
                          </div>
                        )}
                      </td>
                      <td>
                        <span className="update-chip">
                          {audienceKindName(a.kind)}
                        </span>
                      </td>
                      <td className={a.kind === "list" ? "muted" : ""}>
                        {followsText(a)}
                      </td>
                      <td>{trash ? "—" : <ReachesNow audience={a} />}</td>
                      <td className={users.length ? "" : "muted"}>
                        {users.length
                          ? users.map((r, i) => (
                              <span key={r.id}>
                                {i > 0 && ", "}
                                <a
                                  href={`#Routes?route=${encodeURIComponent(r.id)}`}
                                >
                                  {r.name}
                                </a>
                              </span>
                            ))
                          : "Not used"}
                      </td>
                      {trash && admin && (
                        <td>
                          <Button
                            busyLabel="Restoring…"
                            className="small"
                            onClick={() => restore(a)}
                          >
                            Restore
                          </Button>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {(adding || editing) && (
        <AudienceDialog
          current={editing ?? undefined}
          routes={routes}
          onClose={() => {
            setEditing(null);
            onAdded();
          }}
          onSaved={(text) => {
            setEditing(null);
            onAdded();
            setNotice(text);
            void load();
          }}
        />
      )}
    </>
  );
}

type Named = { id: string; name: string };

function AudienceDialog({
  current,
  routes,
  onClose,
  onSaved,
}: {
  current?: FullAudience;
  routes: RouteUse[];
  onClose: () => void;
  onSaved: (notice: string) => void;
}) {
  const [name, setName] = useState(current?.name ?? ""),
    [description, setDescription] = useState(current?.description ?? ""),
    [kind, setKind] = useState<AudienceKind>(current?.kind ?? "list"),
    [ref, setRef] = useState<AudienceRef>(current?.ref ?? {}),
    [members, setMembers] = useState<string[]>(current?.members ?? []),
    [people, setPeople] = useState<Subscriber[]>([]),
    [groups, setGroups] = useState<Named[] | null>(null),
    [schedules, setSchedules] = useState<Named[] | null>(null),
    [resourceKinds, setResourceKinds] = useState<
      { name: string; label: string }[]
    >([]),
    [confirmTrash, setConfirmTrash] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Subscriber[]>("/notify/subscribers")
      .then(setPeople)
      .catch(() => setPeople([]));
    api<Named[]>("/iam/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
    // On-call schedules belong to Incidents (docs/EDITIONS.md).
    if (serves(currentEdition(), "incidents"))
      api<Named[]>("/oncall/schedules")
        .then(setSchedules)
        .catch(() => setSchedules([]));
    api<{ kinds: { name: string; label: string }[] }>("/iam/catalog")
      .then((c) => setResourceKinds(c.kinds))
      .catch(() => setResourceKinds([]));
  }, []);
  const byId = useMemo(
    () => Object.fromEntries(people.map((p) => [p.id, p])),
    [people],
  );
  const problem = audienceProblem({ name, kind, ref });
  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    try {
      const body = {
        name,
        description,
        kind,
        ref: refFor(kind, ref),
        members: kind === "list" ? members : [],
        version: current?.version ?? 0,
      };
      if (current) await api(`/notify/audiences/${current.id}`, "PUT", body);
      else await api("/notify/audiences", "POST", body);
      onSaved(current ? `${name} is saved.` : `${name} is added.`);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function trash() {
    if (!current) return;
    try {
      await api(`/notify/audiences/${current.id}`, "DELETE");
      onSaved(`${current.name} is in Trash.`);
    } catch (err) {
      setError(message(err));
    }
  }
  const users = current ? usedBy(current.id, routes) : [];
  const free = people.filter((p) => !members.includes(p.id) && !p.deletedAt);
  return (
    <Modal title={current ? "Edit Audience" : "Add Audience"} onClose={onClose}>
      <form className="notify-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <fieldset className="notify-choice notify-inline">
          <legend>Kind</legend>
          {audienceKinds.map((k) => (
            <label key={k.id}>
              <input
                type="radio"
                name="audience-kind"
                checked={kind === k.id}
                onChange={() => setKind(k.id)}
              />{" "}
              {k.label}
            </label>
          ))}
        </fieldset>
        {kind === "list" && (
          <Field
            label="Members"
            hint="People and external subscribers. Up to 1000."
          >
            <div className="notify-chipline">
              <span className="chips">
                {members.slice(0, 12).map((id) => (
                  <span className="update-chip" key={id}>
                    {byId[id]?.name ?? "Missing"}{" "}
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`Remove ${byId[id]?.name ?? "member"}`}
                      onClick={() =>
                        setMembers(members.filter((x) => x !== id))
                      }
                    >
                      <X size={12} />
                    </button>
                  </span>
                ))}
                {members.length > 12 && (
                  <span className="muted notify-small">
                    and {members.length - 12} more
                  </span>
                )}
              </span>
              {free.length > 0 && members.length < 1000 && (
                <select
                  aria-label="Add members"
                  value=""
                  onChange={(e) =>
                    e.target.value && setMembers([...members, e.target.value])
                  }
                >
                  <option value="">+ Add Members</option>
                  {free.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                      {p.kind === "external" ? " (External)" : ""}
                    </option>
                  ))}
                </select>
              )}
            </div>
          </Field>
        )}
        {kind === "group" && (
          <Field
            helpDoc="notify"
            label="Group"
            hint={`Everyone in the ${currentEdition().product} group.`}
          >
            <select
              value={ref.groupId ?? ""}
              onChange={(e) => setRef({ ...ref, groupId: e.target.value })}
            >
              <option value="">
                {groups === null ? "Loading…" : "Choose a group"}
              </option>
              {(groups ?? []).map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kind === "oncall" && (
          <Field
            helpDoc="notify"
            label="Schedule"
            hint="Whoever is on call when an event arrives."
          >
            <select
              value={ref.scheduleId ?? ""}
              onChange={(e) => setRef({ ...ref, scheduleId: e.target.value })}
            >
              <option value="">
                {schedules === null ? "Loading…" : "Choose a schedule"}
              </option>
              {(schedules ?? []).map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kind === "resource" && (
          <>
            <Field label="Resource Kind">
              <select
                value={ref.resourceKind ?? ""}
                onChange={(e) =>
                  setRef({ ...ref, resourceKind: e.target.value })
                }
              >
                <option value="">Choose a kind</option>
                {resourceKinds.map((k) => (
                  <option key={k.name} value={k.name}>
                    {k.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Resource"
              keepHint
              hint="The resource's ID, as on the Access page."
            >
              <input
                className="notify-mono"
                value={ref.resourceId ?? ""}
                onChange={(e) => setRef({ ...ref, resourceId: e.target.value })}
              />
            </Field>
          </>
        )}
        <Field label="Description" hint="Optional.">
          <input
            maxLength={500}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {confirmTrash && (
          <p className="notify-small" role="alert">
            {users.length
              ? `Send steps of ${users.map((r) => r.name).join(", ")} will skip it. `
              : ""}
            Move {current?.name} to Trash? It can be restored.{" "}
            <button
              type="button"
              className="small danger"
              onClick={() => void trash()}
            >
              Move to Trash
            </button>
          </p>
        )}
        <div className="form-actions">
          {current && !confirmTrash && (
            <button
              type="button"
              className="notify-left"
              onClick={() => setConfirmTrash(true)}
            >
              Move to Trash
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {current ? "Save Audience" : "Add Audience"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ---- one subscriber ------------------------------------------------------------

type Method = ContactMethod & { lastSentAt?: string | null };

function SubscriberPage({
  id,
  view,
  user,
}: {
  id: string;
  view: string;
  user: User;
}) {
  const admin = user.role === "admin";
  const [sub, setSub] = useState<Subscriber | null>(null),
    [sum, setSum] = useState<SubscriberSummary | undefined>(),
    [editing, setEditing] = useState(false),
    [confirmTrash, setConfirmTrash] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [s, sums] = await Promise.all([
        api<Subscriber>(`/notify/subscribers/${id}`),
        api<Record<string, SubscriberSummary>>("/notify/subscriber-summaries"),
      ]);
      setSub(s);
      setSum(sums[id]);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => void load(), [id]);
  const external = sub?.kind === "external";
  const editable = admin && external && !sub?.deletedAt;
  const tab = ["preferences", "deliveries"].includes(view) ? view : "contacts";
  async function trash() {
    try {
      await api(`/notify/subscribers/${id}`, "DELETE");
      setConfirmTrash(false);
      setNotice(`${sub?.name} is in Trash. They get nothing until restored.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function restore() {
    try {
      await api(`/notify/subscribers/${id}/restore`, "POST");
      setNotice(`${sub?.name} is restored.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const st = sub ? subscriberState(sub, sum, clock) : null;
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        crumbs={[
          {
            label: "Subscribers",
            onClick: () => (location.hash = "#Subscribers"),
          },
          { label: external ? "External Subscriber" : "Person" },
        ]}
        title={sub?.name ?? "Subscriber"}
        meta={
          sub && st ? (
            <>
              <span className="update-chip">{subscriberKind(sub)}</span>
              {sub.reference && <> · {sub.reference}</>} ·{" "}
              <Status tone={st.tone}>{st.text}</Status>
            </>
          ) : undefined
        }
        actions={
          sub &&
          (external
            ? admin &&
              (sub.deletedAt ? (
                <Button busyLabel="Restoring…" onClick={() => restore()}>
                  Restore
                </Button>
              ) : (
                <>
                  <button onClick={() => setEditing(true)}>Edit</button>
                  <button onClick={() => setConfirmTrash(true)}>
                    Move to Trash
                  </button>
                </>
              ))
            : admin &&
              sub.userId && (
                <a className="button" href="#Users">
                  Open User
                </a>
              ))
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {sub && (
        <Tabs
          label={sub.name}
          tabs={[
            { id: "contacts", label: "Contact Methods" },
            { id: "preferences", label: "Preferences" },
            { id: "deliveries", label: "Deliveries" },
          ]}
          active={tab}
          onChange={(t) =>
            (location.hash = subscriberHref(id, t === "contacts" ? "" : t))
          }
        >
          <div className="notify-subscriber">
            <div>
              {tab === "contacts" &&
                (external ? (
                  <ExternalMethods sub={sub} editable={editable} />
                ) : (
                  <PersonMethods sub={sub} admin={admin} />
                ))}
              {tab === "preferences" && (
                <SubscriberPreferences
                  sub={sub}
                  editable={editable}
                  onSaved={() => setNotice("Changes saved.")}
                />
              )}
              {tab === "deliveries" && <Deliveries sub={sub} />}
            </div>
            <Panel title="Details">
              <Facts
                className="notify-facts"
                items={[
                  ["Reference", external ? sub.reference || "—" : undefined],
                  ["Language", external ? sub.locale || "—" : undefined],
                  ["Time Zone", sub.timezone || "UTC"],
                  ["Quiet Hours", sum?.quietHours || "None"],
                  [
                    "Audiences",
                    sum?.audiences.length ? sum.audiences.join(", ") : "None",
                  ],
                  [
                    "Added",
                    formatDate(sub.createdAt, {
                      day: "numeric",
                      month: "short",
                      year: "numeric",
                    }),
                  ],
                ]}
              />
            </Panel>
          </div>
        </Tabs>
      )}
      {editing && sub && (
        <SubscriberDialog
          current={sub}
          onClose={() => setEditing(false)}
          onSaved={(s) => {
            setEditing(false);
            setSub(s);
            setNotice("Changes saved.");
          }}
        />
      )}
      {confirmTrash && sub && (
        <Modal title="Move to Trash?" onClose={() => setConfirmTrash(false)}>
          <p>
            {sub.name} will get no notifications while in Trash. You can restore
            them from the People tab's In Trash filter.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirmTrash(false)}>Cancel</button>
            <button className="danger" onClick={() => void trash()}>
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

// ExternalMethods are an external subscriber's contact methods, which
// administrators add, verify, test, remove and resubscribe.
function ExternalMethods({
  sub,
  editable,
}: {
  sub: Subscriber;
  editable: boolean;
}) {
  const base = `/notify/subscribers/${sub.id}/contact-methods`;
  const [methods, setMethods] = useState<Method[] | null>(null),
    [unsubs, setUnsubs] = useState<Unsubscribe[]>([]),
    [adding, setAdding] = useState(false),
    [verifying, setVerifying] = useState<Method | null>(null),
    [resubscribing, setResubscribing] = useState<{
      method: Method;
      at: string;
    } | null>(null),
    [removing, setRemoving] = useState<Method | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [m, u] = await Promise.all([
        api<Method[]>(base),
        api<Unsubscribe[]>(`/notify/subscribers/${sub.id}/unsubscribes`),
      ]);
      setMethods(m);
      setUnsubs(u);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => void load(), [sub.id]);
  async function test(c: Method) {
    try {
      const r = await api<{ ok: boolean; message: string; codeSent: boolean }>(
        `${base}/${c.id}/test`,
        "POST",
        {},
      );
      setNotice(
        r.codeSent
          ? `A code was sent to ${c.label}. Ask ${sub.name} for it to verify.`
          : r.ok
            ? "Test sent."
            : "Test failed: " + r.message,
      );
      if (r.codeSent) setVerifying(c);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function resubscribe(c: Method) {
    try {
      await api(
        `/notify/subscribers/${sub.id}/unsubscribes/${c.id}/undo`,
        "POST",
      );
      setResubscribing(null);
      setNotice(`${c.label} gets notifications again.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(c: Method) {
    try {
      await api(`${base}/${c.id}`, "DELETE");
      setRemoving(null);
      setNotice(`${c.label} is removed.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const unsubAt = (c: Method) =>
    unsubs.find((u) => u.contactMethodId === c.id)?.at;
  return (
    <Panel
      title="Contact Methods"
      flush
      action={
        editable && (
          <button className="small" onClick={() => setAdding(true)}>
            <Plus size={14} aria-hidden="true" /> Add Contact Method
          </button>
        )
      }
    >
      <ErrorBox error={error} />
      {notice && (
        <p className="success notify-pad" role="status">
          {notice}
        </p>
      )}
      {!methods ? (
        <LoadingPlaceholder label="Loading…" inset />
      ) : methods.length === 0 ? (
        <p className="notify-pad">No contact methods yet.</p>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Contact methods">
            <thead>
              <tr>
                <th>Method</th>
                <th>Sends To</th>
                <th>State</th>
                <th>Last Sent</th>
                {editable && (
                  <th>
                    <span className="notify-sr">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {methods.map((c) => {
                const off = unsubAt(c);
                return (
                  <tr key={c.id}>
                    <td>
                      <strong>{c.label}</strong>
                      <div className="muted notify-small">
                        {kindLabel(c.kind)}
                      </div>
                    </td>
                    <td className="notify-mono">{c.hint || "—"}</td>
                    <td>
                      {off ? (
                        <Status tone="unknown">
                          Unsubscribed{" "}
                          {formatDate(off, {
                            day: "numeric",
                            month: "short",
                          })}
                        </Status>
                      ) : (
                        <Status tone={c.verified ? "good" : "warn"}>
                          {c.verified ? "Verified" : "Not Verified"}
                        </Status>
                      )}
                    </td>
                    <td className="muted">
                      {c.lastSentAt ? <Ago at={c.lastSentAt} /> : "—"}
                    </td>
                    {editable && (
                      <td className="notify-actions">
                        {off ? (
                          <button
                            className="small"
                            onClick={() =>
                              setResubscribing({ method: c, at: off })
                            }
                          >
                            Resubscribe
                          </button>
                        ) : c.verified ? (
                          <Button
                            busyLabel="Sending…"
                            className="small"
                            onClick={() => test(c)}
                          >
                            <Send size={14} aria-hidden="true" /> Send Test
                          </Button>
                        ) : (
                          <Button
                            busyLabel="Verifying…"
                            className="small"
                            onClick={() => test(c)}
                          >
                            Verify
                          </Button>
                        )}{" "}
                        <button
                          className="small"
                          aria-label={`Remove ${c.label}`}
                          onClick={() => setRemoving(c)}
                        >
                          Remove
                        </button>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <HelpTip doc="notify" className="muted notify-small notify-pad">
        Only a masked hint of each address is shown. Messages to {sub.name} end
        with an Unsubscribe link for the method they went to.
      </HelpTip>
      {adding && (
        <AddContact
          base={base}
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            setNotice("Added. Send Test or Verify to start sending to it.");
            void load();
          }}
        />
      )}
      {verifying && (
        <Verify
          base={base}
          method={verifying}
          onClose={() => setVerifying(null)}
          onSaved={() => {
            setVerifying(null);
            setNotice("Verified.");
            void load();
          }}
        />
      )}
      {resubscribing && (
        <Modal title="Resubscribe?" onClose={() => setResubscribing(null)}>
          <p>
            {sub.name} unsubscribed {resubscribing.method.label} themselves on{" "}
            {formatDate(resubscribing.at, {
              day: "numeric",
              month: "short",
            })}
            . Send to it again?
          </p>
          <div className="form-actions">
            <button onClick={() => setResubscribing(null)}>Cancel</button>
            <button
              className="primary"
              onClick={() => void resubscribe(resubscribing.method)}
            >
              Resubscribe
            </button>
          </div>
        </Modal>
      )}
      {removing && (
        <Modal title="Remove Contact Method?" onClose={() => setRemoving(null)}>
          <p>
            {removing.label} will get no more notifications. Adding it again
            needs verifying again.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <Button
              busyLabel="Removing…"
              className="danger"
              onClick={() => remove(removing)}
            >
              Remove
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

// PersonMethods are a person's contact methods, read-only: they manage
// them on My Notifications and My On-Call.
function PersonMethods({ sub, admin }: { sub: Subscriber; admin: boolean }) {
  const [methods, setMethods] = useState<ContactMethod[] | null>(null);
  useEffect(() => {
    if (!admin || !sub.userId) return;
    if (!serves(currentEdition(), "incidents")) return setMethods([]);
    api<{ methods: ContactMethod[] }>(`/users/${sub.userId}/contact-summary`)
      .then((s) => setMethods(s.methods))
      .catch(() => setMethods([]));
  }, [sub.userId, admin]);
  return (
    <Panel title="Contact Methods" flush>
      {!admin ? (
        <p className="notify-pad muted">
          Administrators can see which contact methods {sub.name} has.
        </p>
      ) : !methods ? (
        <LoadingPlaceholder label="Loading…" inset />
      ) : methods.length === 0 ? (
        <p className="notify-pad">
          {sub.name} has no contact methods. They are reached by the Inbox.
        </p>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Contact methods">
            <thead>
              <tr>
                <th>Method</th>
                <th>Kind</th>
                <th>State</th>
              </tr>
            </thead>
            <tbody>
              {methods.map((c) => (
                <tr key={c.id}>
                  <td>
                    <strong>{c.label}</strong>
                  </td>
                  <td>{kindLabel(c.kind)}</td>
                  <td>
                    <Status tone={c.verified ? "good" : "warn"}>
                      {c.verified ? "Verified" : "Not Verified"}
                    </Status>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <HelpTip doc="notify" className="muted notify-small notify-pad">
        {sub.name} sets these on My Notifications and My On-Call.
      </HelpTip>
    </Panel>
  );
}

// SubscriberPreferences is the preferences table: editable for an
// external subscriber by administrators, read-only otherwise.
function SubscriberPreferences({
  sub,
  editable,
  onSaved,
}: {
  sub: Subscriber;
  editable: boolean;
  onSaved: () => void;
}) {
  const [saved, setSaved] = useState<Preferences | null>(null),
    [draft, setDraft] = useState<Preferences | null>(null),
    [addingRow, setAddingRow] = useState(false),
    [editingQuiet, setEditingQuiet] = useState(false),
    [leaving, setLeaving] = useState<{
      proceed: () => void;
      stay: () => void;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const path = `/notify/subscribers/${sub.id}/preferences`;
  useEffect(() => {
    api<Preferences>(path)
      .then((p) => {
        setSaved(p);
        setDraft(p);
      })
      .catch((e) => setError(message(e)));
  }, [sub.id]);
  const dirty = !!saved && !!draft && !samePreferences(saved, draft);
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;
  useEffect(() => {
    if (!editable) return;
    return setLeaveGuard({
      dirty: () => (dirtyRef.current ? [`${sub.name}'s preferences`] : []),
      ask: (_n, proceed, stay) => setLeaving({ proceed, stay }),
    });
  }, [editable]);
  async function save() {
    if (!draft) return;
    setBusy(true);
    try {
      const p = await api<Preferences>(path, "PUT", draft);
      setSaved(p);
      setDraft(p);
      setError("");
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!draft || !saved) return <ErrorBox error={error} />;
  if (!editable)
    return (
      <Panel title="Preferences" flush>
        <ReadOnlyPreferences prefs={saved} />
        <p className="muted notify-small notify-pad">
          <HelpTip as="span" doc="notify">
            {sub.kind === "user"
              ? `${sub.name} sets these on My Notifications.`
              : "Only administrators change an external subscriber's preferences."}{" "}
          </HelpTip>
          Quiet Hours:{" "}
          {saved.quietHours
            ? `${saved.quietHours.start}–${saved.quietHours.end}`
            : "none"}
          .
          {saved.mutedUntil && new Date(saved.mutedUntil) > new Date()
            ? ` Muted until ${clock(saved.mutedUntil)}.`
            : ""}
        </p>
      </Panel>
    );
  return (
    <Panel
      title="Preferences"
      flush
      action={
        <>
          <button
            className="small"
            disabled={draft.types.length >= 100}
            onClick={() => setAddingRow(true)}
          >
            <Plus size={14} aria-hidden="true" /> Add Row
          </button>{" "}
          <Button
            busyLabel="Saving…"
            className="small primary"
            disabled={!dirty || busy}
            onClick={() => save()}
          >
            Save
          </Button>
        </>
      }
    >
      <ErrorBox error={error} />
      {dirty && (
        <p className="muted notify-small notify-pad">
          Unsaved changes. Nothing applies until Save.
        </p>
      )}
      <TableWrap>
        <table className="notify-matrix" data-grid>
          <caption className="sr-only">
            Which formats and levels reach {sub.name}, by event type
          </caption>
          <thead>
            <tr>
              <th scope="col">Event Types</th>
              <LevelDigestHeader />
              {formats
                .filter((f) => f.id !== "inbox")
                .map((f) => (
                  <th scope="col" key={f.id} title={f.about}>
                    {f.label}
                  </th>
                ))}
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            <PreferenceLine
              row={draft.default}
              def={draft.default}
              reachable={["email", "chat", "push", "sms"]}
              isDefault
              noInbox
              onChange={(row) => setDraft({ ...draft, default: row })}
            />
            {draft.types.map((row, i) => (
              <PreferenceLine
                key={row.eventType}
                row={row}
                def={draft.default}
                reachable={["email", "chat", "push", "sms"]}
                noInbox
                onChange={(r) =>
                  setDraft({
                    ...draft,
                    types: draft.types.map((x, j) => (j === i ? r : x)),
                  })
                }
                onRemove={() =>
                  setDraft({
                    ...draft,
                    types: draft.types.filter((_, j) => j !== i),
                  })
                }
              />
            ))}
          </tbody>
        </table>
      </TableWrap>
      <div className="notify-pad">
        <QuietHoursField
          value={draft.quietHours}
          editing={editingQuiet}
          onEdit={() => setEditingQuiet(true)}
          onChange={(q) => setDraft({ ...draft, quietHours: q })}
        />
      </div>
      {addingRow && (
        <AddRow
          taken={draft.types.map((t) => t.eventType)}
          onClose={() => setAddingRow(false)}
          onAdd={(t) => {
            setDraft({
              ...draft,
              types: [...draft.types, newRow(t, draft.default)],
            });
            setAddingRow(false);
          }}
        />
      )}
      {leaving && (
        <Modal
          title="Discard Changes?"
          onClose={() => {
            leaving.stay();
            setLeaving(null);
          }}
        >
          <p>{sub.name}'s preferences have changes that are not saved.</p>
          <div className="form-actions">
            <button
              onClick={() => {
                leaving.stay();
                setLeaving(null);
              }}
            >
              Keep Editing
            </button>
            <button
              className="danger"
              onClick={() => {
                const go = leaving.proceed;
                setLeaving(null);
                dirtyRef.current = false;
                go();
              }}
            >
              Discard Changes
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function ReadOnlyPreferences({ prefs }: { prefs: Preferences }) {
  const line = (row: PreferenceRow, isDefault: boolean) => {
    const on = formatsOf(row, prefs.default);
    return (
      <tr key={row.eventType}>
        <th scope="row">
          {isDefault ? (
            <strong>Default</strong>
          ) : (
            <span className="notify-mono">{row.eventType}</span>
          )}
        </th>
        <td>{row.minLevel ? levelLabels[row.minLevel] : "Default"}</td>
        {formats.map((f) => (
          <td key={f.id} className={on.includes(f.id) ? "" : "muted"}>
            {on.includes(f.id) ? "✓" : "—"}
          </td>
        ))}
        <td>{row.digest ? digestLabels[row.digest] : "Default"}</td>
      </tr>
    );
  };
  return (
    <TableWrap>
      <table className="notify-matrix" data-grid>
        <thead>
          <tr>
            <th scope="col">Event Types</th>
            <th scope="col">Minimum Level</th>
            {formats.map((f) => (
              <th scope="col" key={f.id}>
                {f.label}
              </th>
            ))}
            <th scope="col">Digest</th>
          </tr>
        </thead>
        <tbody>
          {line(prefs.default, true)}
          {prefs.types.map((t) => line(t, false))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function Deliveries({ sub }: { sub: Subscriber }) {
  const [list, setList] = useState<SubscriberDelivery[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<SubscriberDelivery[]>(`/notify/subscribers/${sub.id}/deliveries`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [sub.id]);
  return (
    <Panel title="Deliveries" flush>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading…" inset />
      ) : list.length === 0 ? (
        <p className="notify-pad">Nothing has been sent to {sub.name} yet.</p>
      ) : (
        <TableWrap>
          <table className="notify-table" aria-label="Deliveries">
            <thead>
              <tr>
                <th>When</th>
                <th>Event</th>
                <th>Sent To</th>
                <th>State</th>
              </tr>
            </thead>
            <tbody>
              {list.map((d) => (
                <tr key={d.id}>
                  <td className="muted">{clock(d.createdAt)}</td>
                  <td>
                    {d.eventId ? (
                      <a
                        href={`#Notification%20events?event=${d.eventId}&tab=deliveries`}
                      >
                        {d.title || `Event ${d.eventId}`}
                      </a>
                    ) : (
                      d.title
                    )}
                  </td>
                  <td>
                    {d.target}
                    {d.targetKind && (
                      <span className="muted">
                        {" "}
                        · {kindLabel(d.targetKind)}
                      </span>
                    )}
                  </td>
                  <td>
                    <Status tone={deliveryTone(d.state)}>
                      {deliveryStateLabel[d.state] ?? d.state}
                    </Status>
                    {d.lastError && d.state !== "sent" && (
                      <div className="muted notify-small">{d.lastError}</div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <HelpTip doc="notify" className="muted notify-small notify-pad">
        The last 200 messages to {sub.name}'s contact methods. Inbox messages
        are on their bell.
      </HelpTip>
    </Panel>
  );
}
