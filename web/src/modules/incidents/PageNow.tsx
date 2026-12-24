import { useState, type FormEvent } from "react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { api, message } from "../../lib/api";
import {
  incidentHash,
  type Policy,
  type PolicyTest,
  type Schedule,
} from "./model";

type Named = { id: string; name: string };

/** pageBody is what Page On-Call sends: exactly one of a policy, a schedule
 * and a person, chosen as "kind:id". */
export function pageBody(
  whom: string,
  title: string,
  summary: string,
  severity: number,
) {
  const cut = whom.indexOf(":");
  const id = whom.slice(cut + 1);
  const field = {
    policy: "escalationPolicyId",
    schedule: "scheduleId",
    user: "userId",
  }[whom.slice(0, cut)];
  if (!field || !id) return null;
  return { title: title.trim(), summary, severity, [field]: id };
}

/** PageNow opens an incident and pages someone about it at once. */
export function PageNow({
  policies,
  schedules,
  users,
  onClose,
}: {
  policies: Policy[];
  schedules: Schedule[];
  users: Named[];
  onClose: () => void;
}) {
  const [whom, setWhom] = useState(
    policies[0]
      ? "policy:" + policies[0].id
      : schedules[0]
        ? "schedule:" + schedules[0].id
        : "",
  );
  const [title, setTitle] = useState("");
  const [summary, setSummary] = useState("");
  const [severity, setSeverity] = useState(2);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    const body = pageBody(whom, title, summary, severity);
    if (!body) return setError("Choose whom to page.");
    setBusy(true);
    try {
      const r = await api<{ incident: { number: number } }>(
        "/oncall/page",
        "POST",
        body,
      );
      onClose();
      location.hash = incidentHash(r.incident.number);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const group = (label: string, kind: string, list: Named[]) =>
    list.length > 0 && (
      <optgroup label={label}>
        {list.map((x) => (
          <option key={x.id} value={`${kind}:${x.id}`}>
            {x.name}
          </option>
        ))}
      </optgroup>
    );
  return (
    <Modal title="Page On-Call" onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <HelpTip doc="incidents">
          This opens an incident. An escalation policy keeps paging until
          someone acknowledges; a schedule or a person is paged once.
        </HelpTip>
        <Field label="Whom">
          <select
            required
            value={whom}
            onChange={(e) => setWhom(e.target.value)}
          >
            <option value="">Choose…</option>
            {group("Escalation Policies", "policy", policies)}
            {group("On Call Now", "schedule", schedules)}
            {group("People", "user", users)}
          </select>
        </Field>
        <Field label="What is wrong">
          <input
            required
            maxLength={200}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="Details">
          <textarea
            rows={3}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
          />
        </Field>
        <Field label="Severity">
          <select
            value={severity}
            onChange={(e) => setSeverity(Number(e.target.value))}
          >
            {[1, 2, 3, 4].map((n) => (
              <option key={n} value={n}>
                SEV-{n}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Page Now
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** testLine says how one message of a test page went. */
export function testLine(r: PolicyTest["results"][number]) {
  const kind = r.kind === "webpush" ? "push" : r.kind;
  const who = r.alerter ? `${r.alerter} (${kind})` : `${r.username}, ${kind}`;
  return r.ok ? `${who}: sent` : `${who}: failed, ${r.message}`;
}
