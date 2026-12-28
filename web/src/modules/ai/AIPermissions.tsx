// AI Permissions (docs/AI.md): what AI may do on each workspace and page,
// capability by capability, for everyone (administrators), a group
// (administrators and Manage AI holders) or yourself (only narrowing).
// Nothing is allowed until a rule allows it; a deny anywhere wins.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { SectionFilter } from "../../components/SectionFilter";
import { filterSections } from "../../lib/sectionFilter";
import {
  effectLabels,
  nextEffect,
  pageEffect,
  ruleKey,
  tallyOf,
  tallyText,
  type Effect,
  type Effective,
  type Layer,
  type Rule,
  type RuleDiff,
  type RuleList,
  type Tally,
  type Tree,
} from "./model";
import { Overrides, type Change } from "./AIOverrides";
import { RuleChanges } from "./AIPresets";
import "./ai.css";

const layerLabels: Record<Layer, string> = {
  instance: "Everyone",
  group: "A Group",
  user: "Only Me",
};

// WorkspaceState is what the rules shown do across a workspace's pages, in
// words and as a bar.
function WorkspaceState({ tally }: { tally: Tally }) {
  const total = tally.allow + tally.deny + tally.unset;
  const share = (n: number) => ({ width: `${(n / total) * 100}%` });
  return (
    <span className="ai-tally">
      <small>{tallyText(tally)}</small>
      {(tally.allow > 0 || tally.deny > 0) && (
        <span className="ai-tally-bar" aria-hidden="true">
          <span className="allow" style={share(tally.allow)} />
          <span className="deny" style={share(tally.deny)} />
        </span>
      )}
    </span>
  );
}

export default function AIPermissions({ admin }: { admin: boolean }) {
  const [tree, setTree] = useState<Tree | null>(null);
  const [layer, setLayer] = useState<Layer>("user");
  const [group, setGroup] = useState("");
  const [rules, setRules] = useState<Rule[]>([]);
  // The rules version every change names, so a stale page cannot overwrite
  // someone else's change.
  const [version, setVersion] = useState(0);
  const [pending, setPending] = useState<Record<string, Change>>({});
  const [open, setOpen] = useState<string[]>([]);
  const [reason, setReason] = useState("");
  const [preview, setPreview] = useState<RuleDiff[] | null>(null);
  const [preset, setPreset] = useState("");
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  // Names of items picked for overrides, for the list and the review.
  const [names, setNames] = useState<Record<string, string>>({});
  const fileRef = useRef<HTMLInputElement>(null);
  const [filter, setFilter] = useState({
    query: "",
    workspace: "",
    only: false,
  });

  useEffect(() => {
    api<Tree>("/ai/permissions/tree")
      .then((t) => {
        setTree(t);
        setLayer(t.layers[0]);
        setGroup(t.groups[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
  }, []);
  const subject = layer === "group" ? group : "";
  const load = useCallback(async () => {
    if (!tree || (layer === "group" && !group)) {
      setRules([]);
      return;
    }
    try {
      const list = await api<RuleList>(
        `/ai/permissions/rules?layer=${layer}&subject=${encodeURIComponent(subject)}`,
      );
      setRules(list.rules);
      setVersion(list.version);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [tree, layer, group, subject]);
  useEffect(() => {
    setPending({});
    void load();
  }, [load]);
  useLive(["api:/ai"], load);

  const current = useMemo(() => {
    const m: Record<string, Effect> = {};
    for (const r of rules) if (!r.itemKind) m[ruleKey(r)] = r.effect;
    return m;
  }, [rules]);
  const effectAt = (node: string, capability: string): Effect => {
    const k = ruleKey({ node, capability });
    return pending[k]?.effect ?? current[k] ?? "inherit";
  };
  function press(node: string, capability: string) {
    const k = ruleKey({ node, capability });
    const next = nextEffect(layer, effectAt(node, capability));
    setPending((p) => {
      const out = { ...p };
      if (next === (current[k] ?? "inherit")) delete out[k];
      else out[k] = { node, capability, effect: next };
      return out;
    });
  }
  const changes = Object.values(pending);
  const body = (list: Change[]) => ({
    layer,
    subject,
    changes: list,
    reason: reason.trim(),
    version,
  });

  async function showPreview() {
    try {
      setPreview(
        await api<RuleDiff[]>("/ai/permissions/preview", "POST", body(changes)),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function save() {
    try {
      const r = await api<{ changed: number }>(
        "/ai/permissions/rules",
        "PUT",
        body(changes),
      );
      setPending({});
      setPreview(null);
      setReason("");
      setNote(`${r.changed} ${r.changed === 1 ? "rule" : "rules"} saved.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function applyPreset(apply: boolean) {
    try {
      const r = await api<{ changes?: RuleDiff[]; changed?: number }>(
        "/ai/permissions/preset",
        "POST",
        { layer, subject, preset, apply, reason, version },
      );
      if (!apply) setPreview(r.changes ?? []);
      else {
        setPreview(null);
        setPreset("");
        setNote(`Preset applied: ${r.changed ?? 0} rules changed.`);
        void load();
      }
    } catch (e) {
      setError(message(e));
    }
  }
  async function exportRules() {
    try {
      const def = await api<unknown>("/ai/permissions/export");
      const url = URL.createObjectURL(
        new Blob([JSON.stringify(def, null, 2)], { type: "application/json" }),
      );
      const a = document.createElement("a");
      a.href = url;
      a.download = "ai-permissions.json";
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      setError(message(e));
    }
  }
  async function importRules(file: File) {
    try {
      const definition = JSON.parse(await file.text());
      const r = await api<{ changed: number }>(
        "/ai/permissions/import",
        "POST",
        { definition, replace: false, version },
      );
      setNote(`Imported: ${r.changed} rules changed.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }

  const caps = tree?.capabilities ?? [];
  const shown = filterSections(
    tree?.categories ?? [],
    filter.query,
    filter.workspace,
    filter.only
      ? (node) => caps.some((c) => effectAt(node, c.id) !== "inherit")
      : undefined,
  );
  // Matching pages are shown without opening their workspace first.
  const filtering = !!(filter.query.trim() || filter.only);
  // A page's cells show what is in force there: its own rule or, marked as
  // inherited, its workspace's.
  const cell = (node: string, title: string, workspace?: string) =>
    caps.map((c) => {
      const own = effectAt(node, c.id);
      const {
        effect: e,
        inherited,
        overruled,
      } = pageEffect(own, workspace ? effectAt(workspace, c.id) : "inherit");
      const changed = !!pending[ruleKey({ node, capability: c.id })];
      const why = overruled
        ? ", inherited: the workspace's Deny wins over this page's Allow"
        : inherited
          ? ", inherited"
          : "";
      return (
        <td key={c.id} data-label={c.title} className="ai-cell">
          <button
            type="button"
            className={
              "ai-effect " +
              e +
              (inherited ? " inherited" : "") +
              (changed ? " changed" : "")
            }
            aria-label={`${c.title} on ${title}: ${effectLabels[e]}${why}${changed ? ", not saved" : ""}`}
            title={
              overruled
                ? "This page's own Allow has no effect: its workspace's Deny wins"
                : undefined
            }
            onClick={() => press(node, c.id)}
          >
            <span>
              {e === "inherit" ? "–" : effectLabels[e]}
              {changed && <span aria-hidden="true"> *</span>}
            </span>
            {inherited && (
              <small aria-hidden="true">
                {overruled ? "Overrules Allow" : "Inherited"}
              </small>
            )}
          </button>
        </td>
      );
    });

  return (
    <section className="page ai-permissions">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="AI Permissions"
        description="What AI may read and do on each workspace and page. Nothing is allowed until a rule allows it."
      />
      <ErrorBox error={error} />
      {note && (
        <p className="muted small" role="status">
          {note}
        </p>
      )}
      {tree && (
        <>
          <div className="toolbar ai-layer">
            <Field label="Rules For">
              <select
                value={layer}
                onChange={(e) => setLayer(e.target.value as Layer)}
              >
                {tree.layers.map((l) => (
                  <option key={l} value={l}>
                    {layerLabels[l]}
                  </option>
                ))}
              </select>
            </Field>
            {layer === "group" && (
              <Field label="Group">
                <select
                  value={group}
                  onChange={(e) => setGroup(e.target.value)}
                >
                  {tree.groups.length === 0 && (
                    <option value="">No groups</option>
                  )}
                  {tree.groups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {layer !== "user" && (
              <Field label="Preset">
                <select
                  value={preset}
                  onChange={(e) => setPreset(e.target.value)}
                >
                  <option value="">Choose a preset</option>
                  {tree.presets.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.title}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {layer !== "user" && preset && (
              <button type="button" onClick={() => void applyPreset(false)}>
                Preview Preset
              </button>
            )}
            {admin && (
              <>
                <button type="button" onClick={() => void exportRules()}>
                  Export
                </button>
                <button type="button" onClick={() => fileRef.current?.click()}>
                  Import
                </button>
                <input
                  ref={fileRef}
                  type="file"
                  hidden
                  aria-label="Import rules file"
                  accept="application/json"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) void importRules(f);
                    e.target.value = "";
                  }}
                />
              </>
            )}
          </div>
          <HelpTip doc="ai" section="Permissions">
            {layer === "user"
              ? "Your own rules only narrow what AI may do for you: set Deny where you want it to stay out. They never widen what your administrator allowed."
              : "Press a cell to move it between Inherit (–), Allow and Deny. A page inherits its workspace's rule and shows it as Inherited; a Deny anywhere, for anyone the rule reaches, wins over every Allow. The counts under a workspace cover its pages, for the rules shown here."}
          </HelpTip>
          <SectionFilter
            {...filter}
            workspaces={tree.categories}
            onlyLabel="Only what has a rule"
            shown={shown.reduce((n, c) => n + 1 + c.pages.length, 0)}
            onChange={(next) => setFilter({ ...filter, ...next })}
          />
          <TableWrap label="AI permission rules" className="ai-matrix">
            <table>
              <thead>
                <tr>
                  <th scope="col">Workspace or Page</th>
                  {caps.map((c) => (
                    <th key={c.id} scope="col">
                      {c.title}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown.length === 0 && (
                  <tr>
                    <td colSpan={caps.length + 1}>No section matches.</td>
                  </tr>
                )}
                {shown.map((cat) => {
                  const expanded = filtering || open.includes(cat.key);
                  return [
                    <tr key={cat.key} className="ai-category">
                      <th scope="row">
                        <button
                          type="button"
                          className="link-button ai-toggle"
                          aria-expanded={expanded}
                          disabled={filtering}
                          onClick={() =>
                            setOpen(
                              expanded
                                ? open.filter((k) => k !== cat.key)
                                : [...open, cat.key],
                            )
                          }
                        >
                          {expanded ? (
                            <ChevronDown size={16} aria-hidden="true" />
                          ) : (
                            <ChevronRight size={16} aria-hidden="true" />
                          )}
                          {cat.title}
                        </button>
                        <WorkspaceState
                          tally={tallyOf(
                            tree.categories.find((x) => x.key === cat.key) ??
                              cat,
                            caps,
                            effectAt,
                          )}
                        />
                      </th>
                      {cell(cat.key, cat.title)}
                    </tr>,
                    ...(expanded
                      ? cat.pages.map((p) => (
                          <tr key={p.key} className="ai-page">
                            <th scope="row">
                              {p.title}
                              <small className="section-in">
                                In {cat.title}
                              </small>
                            </th>
                            {cell(p.key, `${p.title} in ${cat.title}`, cat.key)}
                          </tr>
                        ))
                      : []),
                  ];
                })}
              </tbody>
            </table>
          </TableWrap>
          {changes.length > 0 && (
            <div className="toolbar ai-save">
              <Field label="Reason">
                <input
                  value={reason}
                  maxLength={500}
                  placeholder="Why this changes"
                  onChange={(e) => setReason(e.target.value)}
                />
              </Field>
              <button type="button" onClick={() => setPending({})}>
                Discard
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => void showPreview()}
              >
                Review {changes.length}{" "}
                {changes.length === 1 ? "Change" : "Changes"}
              </button>
            </div>
          )}
          <Overrides
            tree={tree}
            layer={layer}
            rules={rules}
            pending={pending}
            names={names}
            onStage={(c, name) => {
              if (name && c.itemKind)
                setNames((n) => ({
                  ...n,
                  [c.itemKind + ":" + c.itemId]: name,
                }));
              setPending((p) => ({ ...p, [ruleKey(c)]: c }));
            }}
            onUnstage={(k) =>
              setPending((p) => {
                const out = { ...p };
                delete out[k];
                return out;
              })
            }
          />
          <EffectiveView tree={tree} admin={admin} />
        </>
      )}
      {preview && (
        <Modal title="Review Changes" onClose={() => setPreview(null)} medium>
          <RuleChanges tree={tree!} changes={preview} names={names} />
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Cancel
            </button>
            {preview.length > 0 && (
              <button
                type="button"
                className="primary"
                onClick={() =>
                  void (changes.length ? save() : applyPreset(true))
                }
              >
                {changes.length ? "Save Changes" : "Apply Preset"}
              </button>
            )}
          </div>
        </Modal>
      )}
    </section>
  );
}

// EffectiveView answers "what may AI do here": for you, or for anyone else
// when an administrator tests as them.
function EffectiveView({ tree, admin }: { tree: Tree; admin: boolean }) {
  const [node, setNode] = useState(tree.categories[0]?.key ?? "");
  const [users, setUsers] = useState<{ id: string; username: string }[]>([]);
  const [user, setUser] = useState("");
  const [e, setE] = useState<Effective | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (admin)
      api<{ id: string; username: string }[]>("/users")
        .then(setUsers)
        .catch(() => setUsers([]));
  }, [admin]);
  useEffect(() => {
    if (!node) return;
    api<Effective>(
      `/ai/permissions/effective?node=${encodeURIComponent(node)}${user ? "&userId=" + encodeURIComponent(user) : ""}`,
    )
      .then((x) => {
        setE(x);
        setError("");
      })
      .catch((err) => setError(message(err)));
  }, [node, user]);
  return (
    <Panel title="What AI May Do Here">
      <div className="toolbar">
        <Field label="Workspace or Page">
          <select value={node} onChange={(ev) => setNode(ev.target.value)}>
            {tree.categories.map((c) => (
              <optgroup key={c.key} label={c.title}>
                <option value={c.key}>{c.title} (whole workspace)</option>
                {c.pages.map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.title}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
        </Field>
        {admin && users.length > 0 && (
          <Field label="Test As">
            <select value={user} onChange={(ev) => setUser(ev.target.value)}>
              <option value="">Me</option>
              {users.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.username}
                </option>
              ))}
            </select>
          </Field>
        )}
      </div>
      <ErrorBox error={error} />
      {e && (
        <>
          <p>
            <strong>{e.summary}</strong>
            {user && <span className="muted"> for {e.username}</span>}
          </p>
          <TableWrap label="Decisions">
            <table>
              <thead>
                <tr>
                  <th scope="col">Capability</th>
                  <th scope="col">Decision</th>
                  <th scope="col">Why</th>
                </tr>
              </thead>
              <tbody>
                {tree.capabilities.map((c) => {
                  const d = e.decisions[c.id];
                  if (!d) return null;
                  return (
                    <tr key={c.id}>
                      <th scope="row" data-label="Capability">
                        {c.title}
                      </th>
                      <td data-label="Decision">
                        <Status tone={d.allowed ? "good" : "neutral"}>
                          {d.allowed ? "Allowed" : "Denied"}
                        </Status>
                      </td>
                      <td data-label="Why">{d.reason}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
    </Panel>
  );
}
