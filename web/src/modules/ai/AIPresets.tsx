// The AI role presets: what each allows, side by side, and applying one to
// everyone or a group after a preview of the rules it changes.
import { useCallback, useEffect, useState } from "react";
import { Check, Minus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import "../../components/section-filter.css";
import type { PreviewTool } from "./access";
import {
  effectLabels,
  nodeTitle,
  ruleKey,
  type RuleDiff,
  type RuleList,
  type Tree,
} from "./model";

/** RuleChanges lists what a set of rules would change. */
export function RuleChanges({
  tree,
  changes,
  names = {},
}: {
  tree: Tree;
  changes: RuleDiff[];
  names?: Record<string, string>;
}) {
  if (changes.length === 0) return <p>Nothing would change.</p>;
  return (
    <ul className="ai-diff">
      {changes.map((d) => (
        <li key={ruleKey(d)}>
          <strong>
            {nodeTitle(tree, d.node)}
            {d.itemKind &&
              ": " +
                (names[d.itemKind + ":" + d.itemId] ??
                  d.itemKind + " " + d.itemId)}
          </strong>
          ,{" "}
          {tree.capabilities.find((c) => c.id === d.capability)?.title ??
            d.capability}
          : {effectLabels[d.before]} → {effectLabels[d.effect]}
          {d.overridden.length > 0 && (
            <small className="muted ai-sub">
              Pages below keep their own rule: {d.overridden.join("; ")}
            </small>
          )}
        </li>
      ))}
    </ul>
  );
}

const purpose: Record<string, string> = {
  off: "AI does nothing.",
  explain: "Explains what a page shows. Reads no more than that.",
  read: "Answers questions from settings, state and metrics.",
  troubleshoot: "Also reads logs and helps with errors.",
  operator: "Also proposes and runs changes, each after an Approval.",
};

/** presetTools counts the tools a preset leaves an AI client. */
export const presetTools = (capabilities: string[], tools: PreviewTool[]) =>
  capabilities.includes("available")
    ? tools.filter((t) => t.capability && capabilities.includes(t.capability))
        .length
    : 0;

export function AIPresets({
  tools,
  onChange,
}: {
  tools: PreviewTool[];
  onChange: () => void;
}) {
  const [tree, setTree] = useState<Tree | null>(null);
  const [target, setTarget] = useState("instance:");
  const [review, setReview] = useState<{
    id: string;
    title: string;
    changes: RuleDiff[];
    version: number;
  } | null>(null);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const t = await api<Tree>("/ai/permissions/tree");
      setTree(t);
      if (!t.canInstance && t.groups[0]) setTarget("group:" + t.groups[0].id);
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  if (!tree) return <ErrorBox error={error} />;
  if (!tree.canInstance && !(tree.canGroups && tree.groups.length)) return null;
  const at = target.indexOf(":");
  const layer = target.slice(0, at);
  const subject = target.slice(at + 1);
  const who =
    layer === "instance"
      ? "Everyone"
      : (tree.groups.find((g) => g.id === subject)?.name ?? "the group");

  async function preview(p: Tree["presets"][number]) {
    setBusy(true);
    setNote("");
    setError("");
    try {
      const [r, rules] = await Promise.all([
        api<{ changes?: RuleDiff[] }>("/ai/permissions/preset", "POST", {
          layer,
          subject,
          preset: p.id,
          apply: false,
        }),
        api<RuleList>(
          `/ai/permissions/rules?layer=${layer}&subject=${encodeURIComponent(subject)}`,
        ),
      ]);
      setReason("");
      setReview({
        id: p.id,
        title: p.title,
        changes: r.changes ?? [],
        version: rules.version,
      });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function apply() {
    if (!review) return;
    setBusy(true);
    setError("");
    try {
      await api("/ai/permissions/preset", "POST", {
        layer,
        subject,
        preset: review.id,
        apply: true,
        reason: reason.trim(),
        version: review.version,
      });
      setNote(`${review.title} applied to ${who}.`);
      setReview(null);
      onChange();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Role Presets">
      <HelpTip doc="ai" section="Permissions">
        A starting point for the AI permission rules of everyone or a group, set
        on every workspace. Nothing changes until you review it. A person&apos;s
        own access still limits what AI may do for them.
      </HelpTip>
      {!review && <ErrorBox error={error} />}
      {note && <p role="status">{note}</p>}
      <Field label="Apply To">
        <select value={target} onChange={(e) => setTarget(e.target.value)}>
          {tree.canInstance && <option value="instance:">Everyone</option>}
          {tree.canGroups && tree.groups.length > 0 && (
            <optgroup label="Groups">
              {tree.groups.map((g) => (
                <option key={g.id} value={"group:" + g.id}>
                  {g.name}
                </option>
              ))}
            </optgroup>
          )}
        </select>
      </Field>
      <TableWrap label="What each preset allows" className="ai-presets">
        <table>
          <thead>
            <tr>
              <th scope="col">Capability</th>
              {tree.presets.map((p) => (
                <th key={p.id} scope="col">
                  {p.title}
                  <small className="muted">{purpose[p.id]}</small>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {tree.capabilities.map((c) => (
              <tr key={c.id}>
                <th scope="row">{c.title}</th>
                {tree.presets.map((p) => {
                  const on = p.capabilities.includes(c.id);
                  const Icon = on ? Check : Minus;
                  return (
                    <td key={p.id} data-label={p.title}>
                      <Icon size={16} aria-hidden="true" />
                      <span className="sr-only">
                        {on ? "Allowed" : "Not allowed"}
                      </span>
                    </td>
                  );
                })}
              </tr>
            ))}
            <tr>
              <th scope="row">Tools for an AI Client</th>
              {tree.presets.map((p) => (
                <td key={p.id} data-label={p.title}>
                  Up to {presetTools(p.capabilities, tools)}
                </td>
              ))}
            </tr>
            <tr>
              <th scope="row">
                <span className="sr-only">Actions</span>
              </th>
              {tree.presets.map((p) => (
                <td key={p.id} data-label={p.title}>
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={`Preview ${p.title}`}
                    onClick={() => void preview(p)}
                  >
                    Preview
                  </button>
                </td>
              ))}
            </tr>
          </tbody>
        </table>
      </TableWrap>
      {review && (
        <Modal
          title={`${review.title} for ${who}`}
          onClose={() => setReview(null)}
          medium
        >
          <ErrorBox error={error} />
          <RuleChanges tree={tree} changes={review.changes} />
          {review.changes.length > 0 && (
            <Field label="Reason (optional)">
              <input
                value={reason}
                maxLength={400}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setReview(null)}>
              Cancel
            </button>
            {review.changes.length > 0 && (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => void apply()}
              >
                Apply Preset
              </button>
            )}
          </div>
        </Modal>
      )}
    </Panel>
  );
}
