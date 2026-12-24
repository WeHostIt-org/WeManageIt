import { Button } from "../../components/Button";
import { useCallback, useEffect, useRef, useState } from "react";
import { Plus, Send, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { setLeaveGuard } from "../../lib/leave-guard";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import { AddContact, Verify } from "../incidents/Manage";
import { kindWord, type ContactMethod } from "../incidents/model";
import { PushPanel } from "./PushPanel";
import {
  categories,
  categoryOf,
  dayNames,
  digestLabels,
  formats,
  formatsOf,
  levelLabels,
  muteChoices,
  muteUntil,
  mutedNow,
  newRow,
  quietText,
  samePreferences,
  toggleFormat,
  validType,
  type Digest,
  type Level,
  type MyPreferences,
  type PreferenceRow,
  type Preferences,
  type QuietHours,
} from "./myModel";
import "./notify.css";
import { currentEdition, serves } from "../../lib/edition";
import { formatDateTime, inWeekOrder, shownZone } from "../../lib/datetime";
import { sectionView, visible } from "../../lib/sections";
import { HelpTip } from "../../components/HelpTip";

// MyNotifications is everyone's own page (docs/NOTIFICATIONS.md#the-inbox-and-my-notifications):
// contact methods (the same as My On-call's), quiet hours, preferences by
// event type, and Mute.
export function MyNotifications() {
  const [saved, setSaved] = useState<MyPreferences | null>(null),
    [draft, setDraft] = useState<Preferences | null>(null),
    [methods, setMethods] = useState<ContactMethod[] | null>(null),
    [adding, setAdding] = useState(false),
    [addingRow, setAddingRow] = useState(false),
    [verifying, setVerifying] = useState<ContactMethod | null>(null),
    [editingQuiet, setEditingQuiet] = useState(false),
    [muteOpen, setMuteOpen] = useState(false),
    [leaving, setLeaving] = useState<{
      proceed: () => void;
      stay: () => void;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const dirty = !!saved && !!draft && !samePreferences(saved, draft);
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;

  const load = useCallback(async () => {
    try {
      const p = await api<MyPreferences>("/me/notify/preferences");
      setSaved(p);
      // Keep unsaved edits when the page refreshes itself.
      setDraft((d) => (d && dirtyRef.current ? d : p));
      setError("");
    } catch (e) {
      setError(message(e));
    }
    // Contact methods belong to Incidents, which a standalone app may leave
    // out (docs/EDITIONS.md).
    if (!serves(currentEdition(), "incidents")) return setMethods([]);
    api<ContactMethod[]>("/me/contact-methods")
      .then(setMethods)
      .catch(() => setMethods([]));
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/me/notify", "api:/me/contact-methods"], load, {
    dirty: () => dirtyRef.current,
  });
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () =>
          dirtyRef.current ? ["your notification preferences"] : [],
        ask: (_names, proceed, stay) => setLeaving({ proceed, stay }),
      }),
    [],
  );
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [dirty]);

  async function save() {
    if (!draft) return;
    setBusy(true);
    try {
      const p = await api<MyPreferences>(
        "/me/notify/preferences",
        "PUT",
        draft,
      );
      setSaved(p);
      setDraft(p);
      setNotice("Changes saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function mute(until: Date | null) {
    setMuteOpen(false);
    try {
      const p = await api<MyPreferences>("/me/notify/mute", "PUT", {
        until: until ? until.toISOString() : null,
      });
      setSaved((s) => (s ? { ...s, mutedUntil: p.mutedUntil } : p));
      setDraft((d) => (d ? { ...d, mutedUntil: p.mutedUntil } : d));
    } catch (e) {
      setError(message(e));
    }
  }
  async function test(c: ContactMethod) {
    try {
      const r = await api<{ ok: boolean; message: string; codeSent: boolean }>(
        `/me/contact-methods/${c.id}/test`,
        "POST",
        {},
      );
      setNotice(
        r.codeSent
          ? "A code was sent; enter it to verify."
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

  const muted = mutedNow(saved);
  const setRow = (i: number, row: PreferenceRow) =>
    draft &&
    setDraft({
      ...draft,
      types: draft.types.map((x, j) => (j === i ? row : x)),
    });
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="My Notifications"
        actions={
          <>
            {muted && saved?.mutedUntil && (
              <Status tone="warn">
                Muted until{" "}
                {formatDateTime(saved.mutedUntil, {
                  weekday: "short",
                  hour: "2-digit",
                  minute: "2-digit",
                })}
              </Status>
            )}
            {muted ? (
              <button type="button" onClick={() => void mute(null)}>
                Unmute
              </button>
            ) : (
              <MuteMenu
                open={muteOpen}
                onToggle={() => setMuteOpen(!muteOpen)}
                onClose={() => setMuteOpen(false)}
                onPick={(until) => void mute(until)}
              />
            )}
            <Button
              busyLabel="Saving…"
              type="button"
              className="primary"
              disabled={!dirty || busy}
              onClick={() => save()}
            >
              Save
            </Button>
          </>
        }
      />
      <ErrorBox error={error} />
      {dirty ? (
        <p className="muted notify-small">
          Unsaved changes. Nothing applies until Save.
        </p>
      ) : (
        notice && <p role="status">{notice}</p>
      )}
      <PushPanel onChange={() => void load()} />
      {draft && saved && (
        <div className="notify-my">
          <Panel
            title="Contact Methods"
            action={
              <button
                type="button"
                className="small"
                onClick={() => setAdding(true)}
              >
                <Plus size={14} aria-hidden="true" /> Add
              </button>
            }
          >
            <div className="notify-my-methods">
              {methods?.length === 0 && (
                <p className="muted">
                  No contact methods yet. Your inbox works without one.
                </p>
              )}
              {methods?.map((c) => (
                <div className="notify-my-method" key={c.id}>
                  <span className="update-chip">{kindWord(c.kind)}</span>
                  <span className="notify-my-hint">
                    {c.label}
                    {c.hint && <small className="muted"> · {c.hint}</small>}
                  </span>
                  <Status tone={c.verified ? "good" : "warn"}>
                    {c.verified ? "Verified" : "Not Verified"}
                  </Status>
                  <Button
                    busyLabel="Testing…"
                    type="button"
                    className="small"
                    onClick={() => test(c)}
                    aria-label={`Test ${c.label}`}
                  >
                    <Send size={14} aria-hidden="true" /> Test
                  </Button>
                </div>
              ))}
              <HelpTip doc="notify" className="muted notify-small">
                The same contact methods page you about incidents; remove or set
                their paging on My On-Call.
              </HelpTip>
            </div>
            <QuietHoursField
              value={draft.quietHours}
              editing={editingQuiet}
              onEdit={() => setEditingQuiet(true)}
              onChange={(q) => setDraft({ ...draft, quietHours: q })}
            />
          </Panel>
          <Panel
            title="Preferences"
            action={
              <button
                type="button"
                className="small"
                disabled={draft.types.length >= 100}
                onClick={() => setAddingRow(true)}
              >
                <Plus size={14} aria-hidden="true" /> Add Row
              </button>
            }
            flush
          >
            <TableWrap>
              <table className="notify-matrix" data-grid>
                <caption className="sr-only">
                  Which formats and levels reach you, by event type
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Event Types</th>
                    <LevelDigestHeader />
                    {formats.map((f) => (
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
                    reachable={saved.reachable}
                    isDefault
                    onChange={(row) => setDraft({ ...draft, default: row })}
                  />
                  {draft.types.map((row, i) => (
                    <PreferenceLine
                      key={row.eventType}
                      row={row}
                      def={draft.default}
                      reachable={saved.reachable}
                      onChange={(r) => setRow(i, r)}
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
            <div
              className="notify-categories"
              role="group"
              aria-label="Set a category apart"
            >
              {categories
                .filter(
                  (c) => !draft.types.some((t) => t.eventType === c.eventType),
                )
                .map((c) => (
                  <button
                    key={c.eventType}
                    type="button"
                    className="small"
                    onClick={() =>
                      setDraft({
                        ...draft,
                        types: [
                          ...draft.types,
                          newRow(c.eventType, draft.default),
                        ],
                      })
                    }
                  >
                    <Plus size={14} aria-hidden="true" /> {c.label}
                  </button>
                ))}
            </div>
            <HelpTip
              doc="notify"
              keep={saved.requiredRoutes.length > 0}
              className="muted notify-small notify-my-foot"
            >
              <HelpTip as="span" doc="notify">
                Critical events are never held for a digest or quiet hours.
              </HelpTip>
              {saved.requiredRoutes.length > 0 && (
                <>
                  {" "}
                  Routes marked Required (now:{" "}
                  <strong>{saved.requiredRoutes.join(", ")}</strong>) reach you
                  past your minimum level and mute, by the methods you tick.
                </>
              )}
            </HelpTip>
          </Panel>
        </div>
      )}
      {adding && (
        <AddContact
          onClose={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            void load();
          }}
        />
      )}
      {verifying && (
        <Verify
          method={verifying}
          onClose={() => setVerifying(null)}
          onSaved={() => {
            setVerifying(null);
            void load();
          }}
        />
      )}
      {addingRow && draft && (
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
          <p>Your notification preferences have changes that are not saved.</p>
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
    </div>
  );
}

/** LevelDigestHeader heads the column that stacks a row's Minimum Level
 * select over its Digest select (PreferenceLine), in that order. */
export function LevelDigestHeader() {
  return (
    <th scope="col" aria-label="Minimum Level and Digest">
      <span className="stacked-header">
        <span>Minimum Level</span>
        <span>Digest</span>
      </span>
    </th>
  );
}

export function PreferenceLine({
  row,
  def,
  reachable,
  isDefault = false,
  noInbox = false,
  onChange,
  onRemove,
}: {
  row: PreferenceRow;
  def: PreferenceRow;
  reachable: string[];
  isDefault?: boolean;
  /** noInbox leaves out the Inbox column, for external subscribers. */
  noInbox?: boolean;
  onChange: (row: PreferenceRow) => void;
  onRemove?: () => void;
}) {
  const on = formatsOf(row, def);
  const name = isDefault ? "Default" : row.eventType;
  return (
    <tr>
      <th scope="row">
        {isDefault ? (
          <>
            <strong>Default</strong>
            <div className="muted notify-small">Everything without a row</div>
          </>
        ) : (
          <>
            {categoryOf(row.eventType) && (
              <strong>{categoryOf(row.eventType)}</strong>
            )}
            <div className="notify-mono">{row.eventType}</div>
          </>
        )}
      </th>
      <td>
        <span className="cell-stack notify-level-digest">
          <select
            aria-label={`Minimum level for ${name}`}
            value={row.minLevel}
            onChange={(e) =>
              onChange({ ...row, minLevel: e.target.value as Level | "" })
            }
          >
            {!isDefault && <option value="">Default</option>}
            {(Object.keys(levelLabels) as Level[]).map((l) => (
              <option key={l} value={l}>
                {levelLabels[l]}
              </option>
            ))}
          </select>
          <select
            aria-label={`Digest for ${name}`}
            value={row.digest}
            onChange={(e) =>
              onChange({ ...row, digest: e.target.value as Digest | "" })
            }
          >
            {!isDefault && <option value="">Default</option>}
            {(Object.keys(digestLabels) as Digest[]).map((d) => (
              <option key={d} value={d}>
                {digestLabels[d]}
              </option>
            ))}
          </select>
        </span>
      </td>
      {formats
        .filter((f) => !noInbox || f.id !== "inbox")
        .map((f) => {
          const missing = !reachable.includes(f.id);
          return (
            <td key={f.id} className="notify-matrix-box">
              <input
                type="checkbox"
                aria-label={`${f.label} for ${name}`}
                title={missing ? "Add a contact method" : undefined}
                className={missing ? "notify-dim" : undefined}
                checked={on.includes(f.id)}
                onChange={() => onChange(toggleFormat(row, def, f.id))}
              />
            </td>
          );
        })}
      <td>
        {onRemove && (
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove the row for ${name}`}
            onClick={onRemove}
          >
            <X size={14} />
          </button>
        )}
      </td>
    </tr>
  );
}

export function QuietHoursField({
  value,
  editing,
  onEdit,
  onChange,
}: {
  value: QuietHours | null;
  editing: boolean;
  onEdit: () => void;
  onChange: (q: QuietHours | null) => void;
}) {
  const zone = shownZone() || "UTC";
  if (!editing)
    return (
      <div className="notify-my-quiet">
        <div>
          <strong>Quiet Hours</strong>
          <div>{quietText(value)}</div>
          <HelpTip doc="notify" className="muted notify-small">
            Critical notifications still arrive unless a route says otherwise.
          </HelpTip>
        </div>
        <button type="button" className="small" onClick={onEdit}>
          Edit
        </button>
      </div>
    );
  const q = value ?? {
    timezone: zone,
    days: [0, 1, 2, 3, 4, 5, 6],
    start: "22:00",
    end: "07:00",
  };
  return (
    <div className="notify-my-quiet notify-form">
      <label>
        <input
          type="checkbox"
          checked={!!value}
          onChange={(e) => onChange(e.target.checked ? q : null)}
        />{" "}
        Quiet Hours
      </label>
      {value && (
        <>
          <div className="notify-two">
            <Field label="From">
              <input
                type="time"
                value={value.start}
                onChange={(e) => onChange({ ...value, start: e.target.value })}
              />
            </Field>
            <Field label="Until">
              <input
                type="time"
                value={value.end}
                onChange={(e) => onChange({ ...value, end: e.target.value })}
              />
            </Field>
          </div>
          <div className="field">
            <span className="field-label">Days</span>
            <div className="notify-days" role="group" aria-label="Days">
              {inWeekOrder(dayNames).map(([d, i]) => (
                <label key={d} className="notify-day">
                  <input
                    type="checkbox"
                    checked={value.days.includes(i)}
                    onChange={(e) =>
                      onChange({
                        ...value,
                        days: e.target.checked
                          ? [...value.days, i].sort()
                          : value.days.filter((x) => x !== i),
                      })
                    }
                  />{" "}
                  {d}
                </label>
              ))}
            </div>
          </div>
          <Field
            helpDoc="notify"
            label="Time Zone"
            hint="Messages are held until the quiet hours end, then sent. Critical notifications still arrive."
          >
            <input
              list="notify-my-zones"
              value={value.timezone}
              onChange={(e) => onChange({ ...value, timezone: e.target.value })}
            />
          </Field>
          <ZoneList />
        </>
      )}
    </div>
  );
}

let zones: string[] | null = null;
function ZoneList() {
  if (!zones) {
    const intl = Intl as unknown as {
      supportedValuesOf?: (k: string) => string[];
    };
    zones = intl.supportedValuesOf?.("timeZone") ?? ["UTC"];
  }
  return (
    <datalist id="notify-my-zones">
      {zones.map((z) => (
        <option key={z} value={z} />
      ))}
    </datalist>
  );
}

function MuteMenu({
  open,
  onToggle,
  onClose,
  onPick,
}: {
  open: boolean;
  onToggle: () => void;
  onClose: () => void;
  onPick: (until: Date) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) onClose();
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);
  return (
    <div className="notify-step-menu" ref={ref}>
      <button type="button" aria-expanded={open} onClick={onToggle}>
        Mute…
      </button>
      {open && (
        <div className="notify-menu right" role="menu">
          {muteChoices.map((c) => (
            <button
              type="button"
              role="menuitem"
              key={c.id}
              onClick={() => onPick(muteUntil(c.id, new Date()))}
            >
              {c.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function AddRow({
  taken,
  onClose,
  onAdd,
}: {
  taken: string[];
  onClose: () => void;
  onAdd: (eventType: string) => void;
}) {
  const [value, setValue] = useState(""),
    [types, setTypes] = useState<string[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    // Types from sections the person does not see are not offered
    // (lib/sections.ts); only their critical events reach them.
    api<{ key: string; section?: string }[]>("/notify/event-types")
      .then((list) =>
        setTypes(
          list
            .filter((t) => visible(sectionView(), t.section ?? ""))
            .map((t) => t.key),
        ),
      )
      .catch(() => setTypes([]));
  }, []);
  return (
    <Modal title="Add Row" onClose={onClose}>
      <form
        className="notify-form"
        onSubmit={(e) => {
          e.preventDefault();
          const why = validType(value, taken);
          if (why) return setError(why);
          onAdd(value.trim().toLowerCase());
        }}
      >
        <Field
          label="Event Types"
          keepHint
          hint="An event type such as gitlab.pipeline.failed, or a glob such as gitlab.*."
        >
          <input
            className="notify-mono"
            list="notify-my-types"
            autoFocus
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
              setError("");
            }}
          />
        </Field>
        <datalist id="notify-my-types">
          {types.map((t) => (
            <option key={t} value={t} />
          ))}
        </datalist>
        <ErrorBox error={error} />
        <HelpTip doc="notify" className="muted notify-small">
          The new row starts as a copy of Default, so nothing changes until a
          box is changed.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Add Row
          </button>
        </div>
      </form>
    </Modal>
  );
}
