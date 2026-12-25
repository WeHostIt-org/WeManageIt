import { useState } from "react";
import { Empty, Modal } from "../../components/ui";
import { ListState } from "../../components/ListState";
import { Status } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import { dayList, kindLabel, levels, when } from "./routesModel";
import {
  reachesText,
  recipientNow,
  subscriberKind,
  type FullAudience,
  type Recipient,
} from "./subscribersModel";

const time = (at: string) => when(at);

// ReachesNow is the Audiences list's Reaches Now: how many, opening who and
// how (docs/NOTIFICATIONS.md#the-subscribers-page).
export function ReachesNow({ audience }: { audience: FullAudience }) {
  const [open, setOpen] = useState(false);
  const text = reachesText(audience);
  return (
    <>
      <button
        type="button"
        className="link-button"
        aria-label={`${text || "Preview"}: who ${audience.name} reaches now`}
        onClick={() => setOpen(true)}
      >
        {text || "Preview"}
      </button>
      {open && (
        <Modal
          title={`Who ${audience.name} Reaches Now`}
          onClose={() => setOpen(false)}
        >
          <AudiencePreview id={audience.id} />
        </Modal>
      )}
    </>
  );
}

export function AudiencePreview({ id }: { id: string }) {
  const read = useList<Recipient[]>(`/notify/audiences/${id}/resolve`);
  return (
    <ListState
      read={read}
      loading="Working out who it reaches…"
      empty={
        <Empty title="Nobody Now">
          A Send step to this audience is skipped until it reaches someone.
        </Empty>
      }
    >
      <p className="help-text">
        For event types without preferences of their own. Critical events pass
        quiet hours.
      </p>
      <ul className="notify-reach">
        {(read.data ?? []).map((r) => (
          <RecipientRow key={r.subscriberId} r={r} />
        ))}
      </ul>
    </ListState>
  );
}

export function RecipientRow({ r }: { r: Recipient }) {
  const now = recipientNow(r, time);
  const used = r.contacts.filter((c) => !c.off),
    off = r.contacts.filter((c) => c.off);
  return (
    <li>
      <div className="notify-reach-head">
        <a
          className="notify-name"
          href={`#Subscribers?subscriber=${encodeURIComponent(r.subscriberId)}`}
        >
          {r.name}
        </a>
        <span className="update-chip">{subscriberKind(r)}</span>
        <Status tone={now.tone}>{now.text}</Status>
      </div>
      <dl>
        <dt>Reached Through</dt>
        <dd>
          {[
            ...(r.inbox ? ["Inbox"] : []),
            ...used.map((c) => contactName(c)),
          ].join(", ") || "Nothing"}
          {off.map((c, i) => (
            <div key={i} className="muted">
              {contactName(c)}:{" "}
              {c.off === "unsubscribed"
                ? "unsubscribed"
                : "off in their preferences"}
            </div>
          ))}
        </dd>
        <dt>Levels</dt>
        <dd>
          {r.minLevel === "critical"
            ? "Critical only"
            : `${levels.find(([l]) => l === r.minLevel)?.[1] ?? r.minLevel} and above`}
          {r.exceptions > 0 && (
            <span className="muted">
              {" "}
              (different for {r.exceptions} event{" "}
              {r.exceptions === 1 ? "type" : "types"})
            </span>
          )}
        </dd>
        <dt>Quiet Hours</dt>
        <dd>
          {r.quietHours
            ? `${r.quietHours.start} to ${r.quietHours.end}, ${dayList(r.quietHours.days)}, ${r.quietHours.timezone || "UTC"}`
            : "None"}
        </dd>
      </dl>
    </li>
  );
}

// contactName leaves out the label when it only repeats the kind.
function contactName(c: { kind: string; label: string }) {
  const kind = kindLabel(c.kind);
  return !c.label || c.label === kind ? kind : `${kind} (${c.label})`;
}
