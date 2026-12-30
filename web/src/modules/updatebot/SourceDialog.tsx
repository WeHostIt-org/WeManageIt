import { useState, type FormEvent } from "react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import {
  changeLabels,
  commas,
  defaultPolicy,
  kindLabels,
  reaches,
  weekdays,
  type Change,
  type Policy,
  type Source,
  type SourceKind,
  type Window,
} from "./model";
import OwnerReviewers from "./OwnerReviewers";

type Named = { id: string; name: string; kind?: string };
const lists: Record<SourceKind, string> = {
  repository: "/git/repositories",
  stack: "/stacks",
  server: "/environments",
};
const intervals: [number, string][] = [
  [60, "Every Hour"],
  [360, "Every 6 Hours"],
  [720, "Every 12 Hours"],
  [1440, "Every Day"],
  [10080, "Every Week"],
];

function WindowFields({
  legend,
  value,
  onChange,
}: {
  legend: string;
  value: Window;
  onChange: (w: Window) => void;
}) {
  return (
    <fieldset className="update-window">
      <legend>{legend}</legend>
      <div className="update-days">
        {weekdays.map(([d, name]) => (
          <label className="check" key={d}>
            <input
              type="checkbox"
              checked={value.days.length === 0 || value.days.includes(d)}
              onChange={(e) => {
                const all = value.days.length
                  ? value.days
                  : weekdays.map(([x]) => x);
                const days = e.target.checked
                  ? [...all, d]
                  : all.filter((x) => x !== d);
                // No day at all would mean every day.
                if (days.length)
                  onChange({ ...value, days: days.length === 7 ? [] : days });
              }}
            />
            {name}
          </label>
        ))}
      </div>
      <div className="form-grid">
        <Field label="From">
          <input
            type="time"
            required
            value={value.start}
            onChange={(e) => onChange({ ...value, start: e.target.value })}
          />
        </Field>
        <Field label="Until" hint="Same as From: all day">
          <input
            type="time"
            required
            value={value.end}
            onChange={(e) => onChange({ ...value, end: e.target.value })}
          />
        </Field>
      </div>
      <Field label="Time Zone">
        <input
          required
          value={value.timezone}
          onChange={(e) => onChange({ ...value, timezone: e.target.value })}
        />
      </Field>
    </fieldset>
  );
}

// SourceDialog adds or changes one place the bot follows, with its policy.
export default function SourceDialog({
  source,
  kinds,
  onClose,
  onSaved,
}: {
  source: Source | null;
  kinds: SourceKind[];
  onClose: () => void;
  onSaved: (s: Source, added: boolean) => void;
}) {
  const [kind, setKind] = useState<SourceKind>(source?.kind ?? kinds[0]),
    [targetId, setTarget] = useState(source?.targetId ?? ""),
    [name, setName] = useState(source?.name ?? ""),
    [branch, setBranch] = useState(source?.branch ?? ""),
    [environmentId, setEnvironment] = useState(
      source && source.kind === "repository" ? source.environmentId : "",
    ),
    [include, setInclude] = useState(source?.include.join(", ") ?? ""),
    [exclude, setExclude] = useState(source?.exclude.join(", ") ?? ""),
    [enabled, setEnabled] = useState(source?.enabled ?? true),
    [interval, setInterval] = useState(source?.intervalMinutes ?? 1440),
    [policy, setPolicy] = useState<Policy>(source?.policy ?? defaultPolicy()),
    [labels, setLabels] = useState(source?.policy.labels.join(", ") ?? ""),
    [reviewers, setReviewers] = useState(
      source?.policy.reviewers.join(", ") ?? "",
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const targets = useList<Named[]>(source ? null : lists[kind]);
  const servers = useList<Named[]>(
    kind === "repository" ? "/environments" : null,
  );
  const set = (p: Partial<Policy>) => setPolicy((old) => ({ ...old, ...p }));
  const git = kind === "repository";
  const choices =
    targets.data?.filter((t) => kind !== "server" || t.kind !== "kubernetes") ??
    [];
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const saved = await api<Source>(
        "/update-bot/sources" + (source ? "/" + source.id : ""),
        source ? "PUT" : "POST",
        {
          name:
            name.trim() || choices.find((t) => t.id === targetId)?.name || "",
          kind,
          targetId,
          environmentId: git ? environmentId : "",
          branch: git ? branch.trim() : "",
          include: commas(include),
          exclude: commas(exclude),
          enabled,
          intervalMinutes: interval,
          policy: {
            ...policy,
            labels: commas(labels),
            reviewers: commas(reviewers),
          },
          version: source?.version ?? 0,
        },
      );
      onSaved(saved, !source);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={source ? `Edit ${source.name}` : "Add Update Source"}
      onClose={onClose}
      medium
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {!source && (
          <div className="form-grid">
            <Field label="Follow">
              <select
                value={kind}
                onChange={(e) => {
                  setKind(e.target.value as SourceKind);
                  setTarget("");
                }}
              >
                {kinds.map((k) => (
                  <option key={k} value={k}>
                    {kindLabels[k]}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label={kindLabels[kind]}
              error={targets.error ? message(targets.error) : undefined}
            >
              <select
                required
                value={targetId}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="">
                  {targets.phase === "loading"
                    ? "Loading…"
                    : choices.length
                      ? "Choose"
                      : "None saved yet"}
                </option>
                {choices.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
        )}
        <div className="form-grid">
          <Field label="Name" hint="Its own name when empty">
            <input
              value={name}
              maxLength={100}
              required={!!source}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Scan">
            <select
              value={interval}
              onChange={(e) => setInterval(Number(e.target.value))}
            >
              {!intervals.some(([v]) => v === interval) && (
                <option value={interval}>Every {interval} Minutes</option>
              )}
              {intervals.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          {git && (
            <>
              <Field label="Branch" hint="The repository's own when empty">
                <input
                  value={branch}
                  disabled={!!source}
                  onChange={(e) => setBranch(e.target.value)}
                />
              </Field>
              <Field
                label="Registry Credentials"
                hint="Which saved registry accounts are used to look up versions: those for every Server, or those of one Server as well."
              >
                <select
                  value={environmentId}
                  onChange={(e) => setEnvironment(e.target.value)}
                >
                  <option value="">For Every Server</option>
                  {servers.data?.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          )}
          {kind !== "stack" && (
            <>
              <Field
                label={git ? "Only These Paths" : "Only These Containers"}
                hint="Separate with commas. * stands for anything."
              >
                <input
                  value={include}
                  placeholder={git ? "stacks/*" : "web-*"}
                  onChange={(e) => setInclude(e.target.value)}
                />
              </Field>
              <Field label={git ? "Skip These Paths" : "Skip These Containers"}>
                <input
                  value={exclude}
                  placeholder={git ? "examples/*" : "test-*"}
                  onChange={(e) => setExclude(e.target.value)}
                />
              </Field>
            </>
          )}
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          Scan on this schedule
        </label>

        <h3>What Is Proposed</h3>
        <div className="form-grid">
          <Field label="Updates">
            <select
              value={policy.reach}
              onChange={(e) =>
                set({ reach: e.target.value as Policy["reach"] })
              }
            >
              {reaches.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Digests"
            hint="A digest names one exact build, so the same version cannot change underneath you."
          >
            <select
              value={policy.pin}
              onChange={(e) => set({ pin: e.target.value as Policy["pin"] })}
            >
              <option value="keep">Only Where One Is Written</option>
              <option value="digest">Pin Every Image</option>
            </select>
          </Field>
          {kind !== "server" && (
            <Field label="One Proposal For">
              <select
                value={policy.grouping}
                onChange={(e) =>
                  set({ grouping: e.target.value as Policy["grouping"] })
                }
              >
                <option value="image">Each Image</option>
                {git && <option value="file">Each File</option>}
                <option value="source">Everything Together</option>
              </select>
            </Field>
          )}
          <Field label="Open at Once">
            <input
              type="number"
              min={1}
              max={100}
              required
              value={policy.maxOpen}
              onChange={(e) => set({ maxOpen: Number(e.target.value) })}
            />
          </Field>
          <Field label="New per Day">
            <input
              type="number"
              min={1}
              max={100}
              required
              value={policy.maxPerDay}
              onChange={(e) => set({ maxPerDay: Number(e.target.value) })}
            />
          </Field>
        </div>
        {kind !== "server" && (
          <label className="check">
            <input
              type="checkbox"
              checked={policy.separateMajor}
              onChange={(e) => set({ separateMajor: e.target.checked })}
            />
            Keep major updates in a proposal of their own
          </label>
        )}
        <WindowFields
          legend="When New Proposals Open"
          value={policy.proposeWindow}
          onChange={(proposeWindow) => set({ proposeWindow })}
        />

        {git && (
          <details>
            <summary>Request in Git</summary>
            <div className="form-grid">
              <Field label="Branch Prefix">
                <input
                  required
                  value={policy.branchPrefix}
                  onChange={(e) => set({ branchPrefix: e.target.value })}
                />
              </Field>
              <Field
                label="Title"
                hint="Use {summary}, {image}, {from}, {to}, {change}, {count} or {source}."
              >
                <input
                  required
                  maxLength={200}
                  value={policy.title}
                  onChange={(e) => set({ title: e.target.value })}
                />
              </Field>
              <Field label="Labels" hint="Separate with commas">
                <input
                  value={labels}
                  onChange={(e) => setLabels(e.target.value)}
                />
              </Field>
              <Field label="Reviewers" hint="User names, with commas">
                <input
                  value={reviewers}
                  onChange={(e) => setReviewers(e.target.value)}
                />
              </Field>
            </div>
            <OwnerReviewers
              value={policy.ownerReviewers}
              onChange={(ownerReviewers) => set({ ownerReviewers })}
            />
            <Field
              label="Commit Message"
              hint="{title} is the request's title."
            >
              <textarea
                required
                rows={3}
                maxLength={2000}
                value={policy.message}
                onChange={(e) => set({ message: e.target.value })}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.autoRebase}
                onChange={(e) => set({ autoRebase: e.target.checked })}
              />
              Bring the branch up to date when its files change
            </label>
          </details>
        )}

        <h3>Who Applies Them</h3>
        <label className="check">
          <input
            type="checkbox"
            checked={policy.auto}
            onChange={(e) => set({ auto: e.target.checked })}
          />
          Apply updates automatically
        </label>
        {policy.auto && (
          <>
            <p className="notice" role="note">
              {git
                ? "Requests merge without a person, once their checks pass. Whatever deploys from the branch then restarts."
                : "Containers restart without a person asking. WeManageIt puts the previous version back when the new one is not healthy."}
            </p>
            <Field label="No Bigger Than">
              <select
                value={policy.autoReach}
                onChange={(e) => set({ autoReach: e.target.value as Change })}
              >
                {Object.entries(changeLabels).map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            {git && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={policy.autoWithoutChecks}
                  onChange={(e) => set({ autoWithoutChecks: e.target.checked })}
                />
                Also merge requests that have no checks
              </label>
            )}
            <WindowFields
              legend="When Updates Are Applied"
              value={policy.applyWindow}
              onChange={(applyWindow) => set({ applyWindow })}
            />
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={policy.requireBackup}
            onChange={(e) => set({ requireBackup: e.target.checked })}
          />
          Apply only after a recent backup
        </label>
        {git && (
          <>
            <Field label="Watch Health After a Merge" hint="Minutes, 1 to 1440">
              <input
                type="number"
                min={1}
                max={1440}
                required
                value={policy.watchMinutes}
                onChange={(e) => set({ watchMinutes: Number(e.target.value) })}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.revertOnFailure}
                onChange={(e) => set({ revertOnFailure: e.target.checked })}
              />
              Propose a revert when a Stack turns unhealthy
            </label>
          </>
        )}
        <div className="button-row sticky-actions">
          <button className="primary" type="submit" disabled={busy}>
            {source ? "Save Source" : "Add Source"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
