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
import { api, message, type Environment } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { targetTitle } from "../../lib/target";
import {
  lines,
  outcomeLabels,
  outcomeTones,
  ruleText,
  type Decision,
  type Root,
  type Rule,
} from "./model";

const blankRule: Rule = {
  id: "",
  name: "",
  enabled: true,
  mode: "warn",
  images: [],
  environmentIds: [],
  signers: [],
  repositories: [],
};
const blankRoot = {
  id: "",
  kind: "key" as Root["kind"],
  name: "",
  content: "",
  logs: "",
  version: 0,
};

// RulesPanel holds who is trusted, what must be signed before it is
// deployed, and what the rules decided.
export default function RulesPanel({
  admin,
  onChanged,
}: {
  admin: boolean;
  onChanged: () => void;
}) {
  const roots = useList<Root[]>("/supply-chain/roots"),
    rules = useList<Rule[]>("/supply-chain/rules"),
    decisions = useList<Decision[]>("/supply-chain/decisions"),
    servers = useList<Environment[]>("/environments");
  const [rule, setRule] = useState<{ index: number; rule: Rule } | null>(null),
    [root, setRoot] = useState<typeof blankRoot | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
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
      void roots.retry();
      void rules.retry();
      onChanged();
    }
  }
  const list = rules.data ?? [];
  const waiting = list.filter((r) => r.needsSigners && r.enabled);
  const save = (next: Rule[]) =>
    act(() => api("/supply-chain/rules", "PUT", { rules: next }));
  const addRoot = admin && (
    <button
      type="button"
      onClick={() => {
        setError("");
        setRoot({ ...blankRoot });
      }}
    >
      <Plus size={16} aria-hidden="true" />
      Trust Signer
    </button>
  );
  const addRule = admin && (
    <button
      type="button"
      disabled={!roots.data?.length}
      title={
        roots.data?.length ? undefined : "Trust a key or an authority first"
      }
      onClick={() => {
        setError("");
        setRule({ index: -1, rule: { ...blankRule } });
      }}
    >
      <Plus size={16} aria-hidden="true" />
      Add Rule
    </button>
  );
  return (
    <>
      {!rule && !root && <ErrorBox error={error} />}
      {root && (
        <RootDialog
          root={root}
          busy={busy}
          error={error}
          onClose={() => setRoot(null)}
          onSave={async (r) => {
            const { id, ...body } = r;
            if (
              await act(() =>
                api(
                  "/supply-chain/roots" + (id ? "/" + id : ""),
                  id ? "PUT" : "POST",
                  body,
                ),
              )
            )
              setRoot(null);
          }}
        />
      )}
      {rule && (
        <RuleDialog
          rule={rule.rule}
          roots={roots.data ?? []}
          servers={servers.data ?? []}
          busy={busy}
          error={error}
          onClose={() => setRule(null)}
          onSave={async (r) => {
            const next =
              rule.index < 0
                ? [...list, r]
                : list.map((x, i) => (i === rule.index ? r : x));
            if (await save(next)) setRule(null);
          }}
        />
      )}
      <section className="panel" aria-label="Trusted signers">
        <div className="panel-heading">
          <h2>Trusted Signers</h2>
          {!!roots.data?.length && addRoot}
        </div>
        <HelpTip doc="supplychain" section="Trusted Signers">
          Signatures count only when they come from a key here, or from an
          identity an authority here vouches for.
        </HelpTip>
        <ListState
          read={roots}
          loading="Loading trusted signers"
          empty={
            <Empty title="Nobody Is Trusted Yet" action={addRoot || undefined}>
              Add the public key your images are signed with, or the authority
              that vouches for your pipelines.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Trusted signers">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Fingerprint</th>
                  <th>Added</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {roots.data?.map((r) => (
                  <tr key={r.id}>
                    <td>
                      <strong>{r.name}</strong>
                      <small>
                        {r.kind === "key" ? "Public key" : "Authority"}
                      </small>
                    </td>
                    <td className="mono">{r.fingerprint.slice(0, 16)}</td>
                    <td>
                      {formatDate(r.createdAt)}
                      <small>{r.createdBy}</small>
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={r.name}
                          main={[
                            {
                              label: "Edit",
                              onSelect: () => {
                                setError("");
                                setRoot(r);
                              },
                            },
                          ]}
                          more={[
                            {
                              label: "Stop Trusting",
                              danger: true,
                              disabled: busy,
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: targetTitle("Stop Trusting", {
                                      kind: "Signer",
                                      names: [r.name],
                                    }),
                                    body: "Images only it signed count as not trusted from now on.",
                                    confirmLabel: "Stop Trusting",
                                    danger: true,
                                  })
                                )
                                  void act(() =>
                                    api(
                                      "/supply-chain/roots/" + r.id,
                                      "DELETE",
                                    ),
                                  );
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
      <section className="panel" aria-label="Deployment rules">
        <div className="panel-heading">
          <h2>Deployment Rules</h2>
          {list.length > 0 && addRule}
        </div>
        <HelpTip doc="supplychain" section="Deployment Rules">
          Every rule that covers an image must be met. An image that cannot be
          checked does not meet a rule.
        </HelpTip>
        {waiting.length > 0 && (
          <p className="notice" role="alert">
            <strong>Not enforced:</strong>{" "}
            {waiting.map((r) => r.name).join(", ")}. An authority vouches for
            anyone, so these rules must say who may sign. Edit them and choose
            the signers.
          </p>
        )}
        <ListState
          read={rules}
          loading="Loading rules"
          empty={
            <Empty title="No Rules" action={addRule || undefined}>
              Any image may be deployed, signed or not.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Deployment rules">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Images</th>
                  <th>If Not Met</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {list.map((r, i) => (
                  <tr key={r.id}>
                    <td>
                      <strong>{r.name}</strong>
                      <small>{ruleText(r, roots.data ?? [])}</small>
                    </td>
                    <td>
                      <span className="mono">{r.images.join(", ")}</span>
                      <small>
                        {r.environmentIds.length
                          ? r.environmentIds
                              .map(
                                (id) =>
                                  servers.data?.find((e) => e.id === id)
                                    ?.name ?? "A removed Server",
                              )
                              .join(", ")
                          : "Every Server"}
                      </small>
                    </td>
                    <td>
                      {r.enabled && r.needsSigners ? (
                        <Badge tone="warn">Needs Signers</Badge>
                      ) : r.enabled ? (
                        <Badge tone={r.mode === "block" ? "bad" : "warn"}>
                          {r.mode === "block" ? "Block" : "Warn"}
                        </Badge>
                      ) : (
                        <Badge>Off</Badge>
                      )}
                    </td>
                    <td>
                      {admin && (
                        <ActionGroup
                          target={r.name}
                          main={[
                            {
                              label: "Edit",
                              onSelect: () => {
                                setError("");
                                setRule({ index: i, rule: r });
                              },
                            },
                          ]}
                          more={[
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
                                      names: [r.name],
                                    }),
                                    body: "Images it covered may be deployed without meeting it.",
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
      <section className="panel" aria-label="Decisions">
        <div className="panel-heading">
          <h2>Decisions</h2>
        </div>
        <ListState
          read={decisions}
          loading="Loading decisions"
          empty={
            <Empty title="Nothing Decided Yet">
              Once there are rules, every deployment is listed here, with why.
            </Empty>
          }
        >
          <TableWrap>
            <table aria-label="Decisions">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Deployment</th>
                  <th>Result</th>
                </tr>
              </thead>
              <tbody>
                {decisions.data?.map((d) => (
                  <tr key={d.id}>
                    <td>{formatDateTime(d.at)}</td>
                    <td>
                      {d.subject}
                      <small>{d.environment}</small>
                    </td>
                    <td>
                      <Badge tone={outcomeTones[d.outcome]}>
                        {outcomeLabels[d.outcome]}
                      </Badge>
                      {d.reasons.map((r) => (
                        <small key={r}>{r}</small>
                      ))}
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

function RootDialog({
  root,
  busy,
  error,
  onClose,
  onSave,
}: {
  root: typeof blankRoot;
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (r: typeof blankRoot) => void;
}) {
  const [r, setRoot] = useState({
    id: root.id,
    kind: root.kind,
    name: root.name,
    content: root.content,
    logs: root.logs,
    version: root.version,
  });
  const set = (p: Partial<typeof blankRoot>) =>
    setRoot((old) => ({ ...old, ...p }));
  return (
    <Modal title={root.id ? "Edit Signer" : "Trust Signer"} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSave(r);
        }}
      >
        <ErrorBox error={error} />
        <Field label="Trust">
          <select
            value={r.kind}
            disabled={!!root.id}
            onChange={(e) => set({ kind: e.target.value as Root["kind"] })}
          >
            <option value="key">A Public Key</option>
            <option value="authority">An Authority</option>
          </select>
        </Field>
        <Field label="Name">
          <input
            required
            maxLength={100}
            placeholder={r.kind === "key" ? "Release Key" : "Pipelines"}
            value={r.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field
          label={r.kind === "key" ? "Public Key" : "Certificates"}
          hint={
            r.kind === "key"
              ? "PEM, never the private key."
              : "PEM certificates of the authority that names your pipelines."
          }
        >
          <textarea
            required
            className="mono"
            rows={7}
            placeholder={
              r.kind === "key"
                ? "-----BEGIN PUBLIC KEY-----"
                : "-----BEGIN CERTIFICATE-----"
            }
            value={r.content}
            onChange={(e) => set({ content: e.target.value })}
          />
        </Field>
        {r.kind === "authority" && (
          <Field
            label="Transparency Log Keys"
            hint="PEM public keys. The log proves when something was signed."
          >
            <textarea
              required
              className="mono"
              rows={5}
              value={r.logs}
              onChange={(e) => set({ logs: e.target.value })}
            />
          </Field>
        )}
        <div className="button-row">
          <button className="primary" type="submit" disabled={busy}>
            Save Signer
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RuleDialog({
  rule,
  roots,
  servers,
  busy,
  error,
  onClose,
  onSave,
}: {
  rule: Rule;
  roots: Root[];
  servers: Environment[];
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (r: Rule) => void;
}) {
  const [r, setRule] = useState(rule),
    [images, setImages] = useState(rule.images.join("\n")),
    [repositories, setRepositories] = useState(rule.repositories.join("\n"));
  const set = (p: Partial<Rule>) => setRule((old) => ({ ...old, ...p }));
  // An authority alone would accept anyone it vouches for.
  const mustName = roots.some((x) => x.kind === "authority");
  const [unnamed, setUnnamed] = useState(false);
  const signer = (id: string) => r.signers.find((s) => s.root === id);
  const change = (
    id: string,
    p: Partial<{ subject: string; issuer: string }>,
  ) =>
    set({
      signers: r.signers.map((s) => (s.root === id ? { ...s, ...p } : s)),
    });
  return (
    <Modal title={rule.id ? "Edit Rule" : "Add Rule"} onClose={onClose} medium>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          setUnnamed(mustName && !r.signers.length);
          if (mustName && !r.signers.length) return;
          onSave({
            ...r,
            images: lines(images),
            repositories: lines(repositories),
          });
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={100}
            placeholder="Our Own Images"
            value={r.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="Images" hint="One per line. * stands for anything.">
          <textarea
            required
            className="mono"
            rows={3}
            placeholder="registry.example.com/team/*"
            value={images}
            onChange={(e) => setImages(e.target.value)}
          />
        </Field>
        <Field label="If Not Met">
          <select
            value={r.mode}
            onChange={(e) => set({ mode: e.target.value as Rule["mode"] })}
          >
            <option value="warn">Warn and Deploy</option>
            <option value="block">Block the Deployment</option>
          </select>
        </Field>
        <fieldset>
          <legend>Signed By</legend>
          <p className="muted">
            {mustName
              ? "Choose at least one. An authority vouches for anyone, so name the identity too."
              : "Any trusted key, when none is chosen."}
          </p>
          {unnamed && (
            <ErrorBox error="Choose who must have signed the images." />
          )}
          {roots.map((x) => {
            const s = signer(x.id);
            return (
              <div key={x.id}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!s}
                    onChange={(e) =>
                      set({
                        signers: e.target.checked
                          ? [
                              ...r.signers,
                              { root: x.id, subject: "", issuer: "" },
                            ]
                          : r.signers.filter((o) => o.root !== x.id),
                      })
                    }
                  />
                  {x.name}
                </label>
                {s && x.kind === "authority" && (
                  <div className="form-grid">
                    <Field
                      label="Identity"
                      hint="The pipeline or person. * stands for anything."
                    >
                      <input
                        required
                        className="mono"
                        maxLength={500}
                        placeholder="https://git.example.com/team/*"
                        value={s.subject}
                        onChange={(e) =>
                          change(x.id, { subject: e.target.value })
                        }
                      />
                    </Field>
                    <Field label="Issuer" hint="Who signed them in, exactly.">
                      <input
                        required
                        className="mono"
                        maxLength={300}
                        placeholder="https://git.example.com"
                        value={s.issuer}
                        onChange={(e) =>
                          change(x.id, { issuer: e.target.value })
                        }
                      />
                    </Field>
                  </div>
                )}
              </div>
            );
          })}
        </fieldset>
        <Field
          label="Built From"
          hint="Source repositories, one per line. Leave empty to accept any."
        >
          <textarea
            className="mono"
            rows={2}
            placeholder="https://git.example.com/team/*"
            value={repositories}
            onChange={(e) => setRepositories(e.target.value)}
          />
        </Field>
        {servers.length > 0 && (
          <fieldset>
            <legend>Servers</legend>
            <p className="muted">Every Server, when none is chosen.</p>
            {servers.map((e) => (
              <label className="check" key={e.id}>
                <input
                  type="checkbox"
                  checked={r.environmentIds.includes(e.id)}
                  onChange={(x) =>
                    set({
                      environmentIds: x.target.checked
                        ? [...r.environmentIds, e.id]
                        : r.environmentIds.filter((id) => id !== e.id),
                    })
                  }
                />
                {e.name}
              </label>
            ))}
          </fieldset>
        )}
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
