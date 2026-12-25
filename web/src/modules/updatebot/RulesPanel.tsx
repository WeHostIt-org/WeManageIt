import { useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import { reaches, type Ignore, type Rule, type Source } from "./model";

const blank: Rule = {
  id: "",
  sourceId: "",
  image: "",
  reach: "",
  pin: "",
  allow: "",
  group: "",
  enabled: true,
};

/** ruleText says what a rule does. */
export function ruleText(r: Rule) {
  const parts = [
    r.reach &&
      (r.reach === "none"
        ? "No updates"
        : reaches.find(([v]) => v === r.reach)?.[1]),
    r.pin && (r.pin === "digest" ? "Pin digests" : "Keep digests as written"),
    r.allow && `Tags like ${r.allow}`,
    r.group && `Together as ${r.group}`,
  ].filter(Boolean);
  return parts.join(" · ") || "Same as its source";
}

// RulesPanel holds the exceptions: how matching images are updated, and
// which are left out for now.
export default function RulesPanel({
  admin,
  sources,
}: {
  admin: boolean;
  sources: Source[];
}) {
  const rules = useList<Rule[]>("/update-bot/rules"),
    ignores = useList<Ignore[]>("/update-bot/ignores");
  const [edit, setEdit] = useState<{ index: number; rule: Rule } | null>(null),
    [ignoring, setIgnoring] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function act(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
      void rules.retry();
      void ignores.retry();
    }
  }
  const save = (list: Rule[]) =>
    act(() => api("/update-bot/rules", "PUT", { rules: list }));
  const list = rules.data ?? [];
  const move = (i: number, by: number) => {
    const next = [...list];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    void save(next);
  };
  const addRule = admin && (
    <button
      type="button"
      onClick={() => setEdit({ index: -1, rule: { ...blank } })}
    >
      <Plus size={16} aria-hidden="true" />
      Add Rule
    </button>
  );
  const addIgnore = admin && (
    <button type="button" onClick={() => setIgnoring(true)}>
      <Plus size={16} aria-hidden="true" />
      Ignore Image
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      {edit && (
        <RuleDialog
          rule={edit.rule}
          sources={sources}
          busy={busy}
          error={error}
          onClose={() => setEdit(null)}
          onSave={async (rule) => {
            const next =
              edit.index < 0
                ? [...list, rule]
                : list.map((r, i) => (i === edit.index ? rule : r));
            if (await save(next)) setEdit(null);
          }}
        />
      )}
      {ignoring && (
        <IgnoreDialog
          busy={busy}
          error={error}
          onClose={() => setIgnoring(false)}
          onSave={async (body) => {
            if (await act(() => api("/update-bot/ignores", "POST", body)))
              setIgnoring(false);
          }}
        />
      )}
      <section className="panel" aria-label="Rules">
        <div className="panel-heading">
          <h2>Rules</h2>
          {list.length > 0 && addRule}
        </div>
        <HelpTip doc="updatebot" section="Rules">
          The first rule that matches an image wins. What it leaves empty comes
          from the source.
        </HelpTip>
        <ListState
          read={rules}
          loading="Loading rules"
          empty={
            <Empty title="No Rules" action={addRule || undefined}>
              Every image follows its source's policy.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Rules">
              <thead>
                <tr>
                  <th>IMAGE</th>
                  <th>DOES</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {list.map((r, i) => (
                  <tr key={r.id}>
                    <td>
                      <strong className="mono">{r.image}</strong>
                      <small>
                        {r.sourceId
                          ? (sources.find((s) => s.id === r.sourceId)?.name ??
                            "One source")
                          : "Every source"}
                      </small>
                    </td>
                    <td>
                      {ruleText(r)}
                      {!r.enabled && (
                        <>
                          {" "}
                          <Badge>Off</Badge>
                        </>
                      )}
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={r.image}
                          main={[
                            {
                              label: "Edit",
                              onSelect: () => setEdit({ index: i, rule: r }),
                            },
                          ]}
                          more={[
                            {
                              label: "Move Up",
                              disabled: busy || i === 0,
                              onSelect: () => move(i, -1),
                            },
                            {
                              label: "Move Down",
                              disabled: busy || i === list.length - 1,
                              onSelect: () => move(i, 1),
                            },
                            {
                              label: r.enabled ? "Turn Off" : "Turn On",
                              disabled: busy,
                              onSelect: () =>
                                void save(
                                  list.map((x) =>
                                    x === r ? { ...r, enabled: !r.enabled } : x,
                                  ),
                                ),
                            },
                            {
                              label: "Remove Rule",
                              danger: true,
                              disabled: busy,
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: targetTitle("Remove", {
                                      kind: "Rule",
                                      names: [r.image],
                                    }),
                                    body: "Matching images follow the next rule, or their source.",
                                    confirmLabel: "Remove Rule",
                                    danger: true,
                                  })
                                )
                                  void save(list.filter((x) => x !== r));
                              },
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </section>
      <section className="panel" aria-label="Ignored images">
        <div className="panel-heading">
          <h2>Ignored Images</h2>
          {!!ignores.data?.length && addIgnore}
        </div>
        <ListState
          read={ignores}
          loading="Loading ignored images"
          empty={
            <Empty title="Nothing Ignored" action={addIgnore || undefined}>
              Leave out an image, or one version of it, with a reason.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Ignored images">
              <thead>
                <tr>
                  <th>IMAGE</th>
                  <th>REASON</th>
                  <th>UNTIL</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {ignores.data?.map((x) => (
                  <tr key={x.id}>
                    <td>
                      <strong className="mono">{x.image}</strong>
                      <small>{x.tag ? `Only ${x.tag}` : "Every version"}</small>
                    </td>
                    <td>
                      {x.reason}
                      <small>
                        {x.createdBy}, {formatDate(x.createdAt)}
                      </small>
                    </td>
                    <td>
                      {x.expired ? (
                        <Badge>Ended</Badge>
                      ) : x.expiresAt ? (
                        formatDate(x.expiresAt)
                      ) : (
                        "No end"
                      )}
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={x.image}
                          main={[
                            {
                              label: "Stop Ignoring",
                              disabled: busy,
                              onSelect: () =>
                                void act(() =>
                                  api("/update-bot/ignores/" + x.id, "DELETE"),
                                ),
                            },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </section>
    </>
  );
}

function RuleDialog({
  rule,
  sources,
  busy,
  error,
  onClose,
  onSave,
}: {
  rule: Rule;
  sources: Source[];
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (r: Rule) => void;
}) {
  const [r, setRule] = useState(rule);
  const set = (p: Partial<Rule>) => setRule((old) => ({ ...old, ...p }));
  return (
    <Modal title={rule.id ? "Edit Rule" : "Add Rule"} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSave(r);
        }}
      >
        <ErrorBox error={error} />
        <Field label="Image" hint="* stands for anything">
          <input
            required
            maxLength={200}
            placeholder="ghcr.io/team/*"
            value={r.image}
            onChange={(e) => set({ image: e.target.value })}
          />
        </Field>
        <Field label="Source">
          <select
            value={r.sourceId}
            onChange={(e) => set({ sourceId: e.target.value })}
          >
            <option value="">Every Source</option>
            {sources.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-grid">
          <Field label="Updates">
            <select
              value={r.reach}
              onChange={(e) => set({ reach: e.target.value as Rule["reach"] })}
            >
              <option value="">As the Source</option>
              {reaches.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Digests">
            <select
              value={r.pin}
              onChange={(e) => set({ pin: e.target.value as Rule["pin"] })}
            >
              <option value="">As the Source</option>
              <option value="keep">Only Where One Is Written</option>
              <option value="digest">Pin Every Image</option>
            </select>
          </Field>
        </div>
        <Field
          label="Allowed Tags"
          hint="A regular expression the whole new tag must match, such as 1\.4\..* to stay on one version line."
        >
          <input
            className="mono"
            maxLength={200}
            value={r.allow}
            onChange={(e) => set({ allow: e.target.value })}
          />
        </Field>
        <Field
          label="Group"
          hint="Images with the same group name share one proposal, such as an app and its worker."
        >
          <input
            maxLength={60}
            value={r.group}
            onChange={(e) => set({ group: e.target.value })}
          />
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save Rule
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function IgnoreDialog({
  busy,
  error,
  onClose,
  onSave,
}: {
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (b: {
    image: string;
    tag: string;
    reason: string;
    days: number;
  }) => void;
}) {
  const [b, setBody] = useState({ image: "", tag: "", reason: "", days: 90 });
  return (
    <Modal title="Ignore Image" onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSave(b);
        }}
      >
        <ErrorBox error={error} />
        <Field label="Image" hint="* stands for anything">
          <input
            required
            maxLength={200}
            placeholder="postgres"
            value={b.image}
            onChange={(e) => setBody({ ...b, image: e.target.value })}
          />
        </Field>
        <Field label="Only This Version" hint="Every version when empty">
          <input
            maxLength={128}
            placeholder="17.0"
            value={b.tag}
            onChange={(e) => setBody({ ...b, tag: e.target.value })}
          />
        </Field>
        <Field label="Reason">
          <input
            required
            maxLength={300}
            value={b.reason}
            onChange={(e) => setBody({ ...b, reason: e.target.value })}
          />
        </Field>
        <Field label="For">
          <select
            value={b.days}
            onChange={(e) => setBody({ ...b, days: Number(e.target.value) })}
          >
            <option value={30}>30 Days</option>
            <option value={90}>90 Days</option>
            <option value={365}>1 Year</option>
            <option value={0}>No End</option>
          </select>
        </Field>
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Ignore Image
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
